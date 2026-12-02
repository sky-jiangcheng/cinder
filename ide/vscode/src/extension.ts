// Cinder for VS Code — thin client over Cinder (ADR-0009 step two / TODO M5).
//
// Commands: load session context, write the session handoff and ask the
// knowledge base; a status-bar item and the chat console make the product
// visible inside the IDE. Everything is delegated: read endpoints go to the
// loopback-only headless service when it is up, all tools go through
// repotory-mcp over stdio — zero logic duplication (thin-client discipline).
//
// The panel is a CONVERSATION (ADR-0036): a question goes in, a turn comes
// out, and the turns stay in the feed. The conversation model lives in
// chatSession.ts, the rendering in chatConsole.ts.
import * as vscode from "vscode";
import * as path from "node:path";
import * as os from "node:os";
import { accessSync, constants as fsConstants, existsSync, mkdirSync } from "node:fs";
import { execFile } from "node:child_process";
import { McpStdioClient } from "./mcpClient.js";
import { getJson, postJson } from "./headless.js";
import { RepotoryChatConsoleProvider } from "./chatConsole.js";
import { ChatSession, type Transport } from "./chatSession.js";
import { ChatHistoryStore } from "./chatHistory.js";
import { ServerLauncher, type StartOutcome } from "./serverLauncher.js";

const CONFIG_SECTION = "repotory";
const SERVER_URL_KEY = "serverUrl";
const MCP_PATH_KEY = "mcpPath";
const SERVER_BINARY_KEY = "serverBinary";
const MCP_ENV = "REPOTORY_MCP_BIN";
// `cinder-mcp` first, `repotory-mcp` second: the rename kept the old name as
// a symlink on every install (ADR-0049 补注), so an older machine still works.
const BINARY_NAMES = ["cinder-mcp", "cinder-mcp.exe", "repotory-mcp", "repotory-mcp.exe"];
const RELEASES_URL = "https://github.com/sky-jiangcheng/cinder/releases";
const AI_INTEGRATION_DOC =
  "https://github.com/sky-jiangcheng/cinder/blob/master/docs/features/ai-integration.md";
/** The webview view the chat console lives in. */
const CONSOLE_VIEW_ID = "repotory.notesSearch";

export let output: vscode.OutputChannel;
let mcp: McpStdioClient | null = null;
let extensionContext: vscode.ExtensionContext | undefined;
/** The optional `repotory-server` child process (ADR-0063 A-light). */
let serverLauncher: ServerLauncher | null = null;


function serverUrl(): string {
  return (
    vscode.workspace.getConfiguration(CONFIG_SECTION).get<string>(SERVER_URL_KEY) ??
    "http://127.0.0.1:18765"
  );
}

// workspacePath is the folder the session is actually standing in. It is the
// input the backend resolves into a project AND a repository, which is what makes
// opening `…/CBiPay/pay-common` behave differently from opening `…/CBiPay`.
function workspacePath(): string | undefined {
  const folder = vscode.workspace.workspaceFolders?.[0];
  return folder ? folder.uri.fsPath : undefined;
}

interface WorkspaceResolution {
  Project?: { id: number; name: string; root_path: string } | null;
  Repository?: { id: number; path: string } | null;
  MatchedOn?: string;
  Candidates?: unknown[];
}

type BinarySource = "setting" | "env" | "storage" | "path" | "common";

interface BinaryResolution {
  path?: string;
  source?: BinarySource;
  problem?: string;
}

function expandHome(value: string): string {
  if (value === "~") return os.homedir();
  if (value.startsWith("~/") || value.startsWith("~\\")) {
    return path.join(os.homedir(), value.slice(2));
  }
  return value;
}

function isExecutable(candidate: string): boolean {
  try {
    accessSync(candidate, fsConstants.X_OK);
    return true;
  } catch {
    // Windows does not honour X_OK for most files; existence is the best
    // signal there, and spawn will fail with a clear error if it is not.
    return process.platform === "win32" && existsSync(candidate);
  }
}

function commonBinaryDirs(): string[] {
  const home = os.homedir();
  if (process.platform === "darwin") {
    return [
      "/opt/homebrew/bin",
      "/usr/local/bin",
      "/usr/local/opt/cinder-mcp/bin",
      "/usr/local/opt/repotory-mcp/bin",
      path.join(home, ".local", "bin"),
    ];
  }
  if (process.platform === "win32") {
    const local = process.env.LOCALAPPDATA ?? path.join(home, "AppData", "Local");
    return [
      path.join(home, "scoop", "shims"),
      path.join(home, "scoop", "apps", "cinder-mcp", "current"),
      path.join(home, "scoop", "apps", "repotory-mcp", "current"),
      path.join(local, "Programs", "cinder-mcp"),
      path.join(local, "Programs", "repotory-mcp"),
      path.join(local, "cinder-mcp"),
      path.join(local, "repotory-mcp"),
    ];
  }
  return [
    "/usr/local/bin",
    "/usr/bin",
    path.join(home, ".local", "bin"),
    "/home/linuxbrew/.linuxbrew/bin",
  ];
}

function storageBinary(): string | undefined {
  const dir = extensionContext?.globalStorageUri.fsPath;
  if (!dir) return undefined;
  for (const name of BINARY_NAMES) {
    const candidate = path.join(dir, "bin", name);
    if (isExecutable(candidate)) return candidate;
  }
  return undefined;
}

/**
 * Resolve repotory-mcp without requiring it to be on PATH.
 *
 * Order: explicit setting -> env var -> extension storage -> PATH -> common
 * package-manager directories. A configured-but-missing path is reported as a
 * problem instead of silently falling through to PATH: the user pointed at a
 * file, and pretending otherwise would hide the mistake.
 */
export function resolveMcpBinary(): BinaryResolution {
  const configuredRaw =
    vscode.workspace.getConfiguration(CONFIG_SECTION).get<string>(MCP_PATH_KEY)?.trim() ?? "";
  if (configuredRaw) {
    const configured = expandHome(configuredRaw);
    return isExecutable(configured)
      ? { path: configured, source: "setting" }
      : { problem: `repotory.mcpPath 指向的文件不可执行：${configured}` };
  }

  const fromEnv = process.env[MCP_ENV]?.trim();
  if (fromEnv) {
    const expanded = expandHome(fromEnv);
    return isExecutable(expanded)
      ? { path: expanded, source: "env" }
      : { problem: `环境变量 ${MCP_ENV} 指向的文件不可执行：${expanded}` };
  }

  const stored = storageBinary();
  if (stored) return { path: stored, source: "storage" };

  const common = commonBinaryDirs();
  const seen = new Set<string>();
  for (const dir of [...(process.env.PATH ?? "").split(path.delimiter), ...common]) {
    if (!dir || seen.has(dir)) continue;
    seen.add(dir);
    for (const name of BINARY_NAMES) {
      const candidate = path.join(dir, name);
      if (isExecutable(candidate)) {
        return { path: candidate, source: common.includes(dir) ? "common" : "path" };
      }
    }
  }
  return {
    problem: "在 PATH、Homebrew / Scoop 常见目录和扩展存储中都没有找到 cinder-mcp",
  };
}

export function findBinary(): string | undefined {
  return resolveMcpBinary().path;
}

async function pickMcpBinary(): Promise<string | undefined> {
  const picked = await vscode.window.showOpenDialog({
    canSelectFiles: true,
    canSelectFolders: false,
    canSelectMany: false,
    openLabel: "使用此文件",
    title: "选择 cinder-mcp 可执行文件",
  });
  const file = picked?.[0];
  if (!file) return undefined;
  if (!isExecutable(file.fsPath)) {
    void vscode.window.showWarningMessage(`Cinder: 该文件不可执行：${file.fsPath}`);
    return undefined;
  }
  await vscode.workspace
    .getConfiguration(CONFIG_SECTION)
    .update(MCP_PATH_KEY, file.fsPath, vscode.ConfigurationTarget.Global);
  resetMcp();
  return file.fsPath;
}

function resetMcp(): void {
  mcp?.stop();
  mcp = null;
}

async function getMcp(): Promise<McpStdioClient> {
  if (mcp) return mcp;
  const resolved = resolveMcpBinary();
  if (!resolved.path) {
    const choice = await vscode.window.showErrorMessage(
      `Cinder: 未找到 cinder-mcp。${resolved.problem ?? ""}`,
      "定位可执行文件…",
      "打开下载页",
      "环境诊断",
    );
    if (choice === "定位可执行文件…") {
      const picked = await pickMcpBinary();
      if (picked) return getMcp();
    } else if (choice === "打开下载页") {
      void vscode.env.openExternal(vscode.Uri.parse(RELEASES_URL));
    } else if (choice === "环境诊断" && extensionContext) {
      await diagnose(extensionContext);
    }
    throw new Error(resolved.problem ?? "cinder-mcp not found");
  }
  const client = new McpStdioClient({ command: resolved.path }, (line: string) =>
    output?.appendLine(line),
  );
  await client.start();
  mcp = client;
  return client;
}

export async function callTool(name: string, args: Record<string, unknown>): Promise<string> {
  const client = await getMcp();
  try {
    return await client.callTool(name, args);
  } catch (err) {
    // A dead server must not wedge the extension: drop it so the next call restarts.
    mcp = null;
    client.stop();
    throw err;
  }
}

async function pingHeadless(): Promise<boolean> {
  try {
    await getJson(serverUrl(), "/health");
    return true;
  } catch {
    return false;
  }
}

/**
 * Report the MCP channel on the panel's status dot.
 *
 * The dot states a fact about a FILE on this machine, not about a channel
 * that answered: it resolves the same binary the first ask would, and never
 * spawns a process. Re-checked when the panel comes on screen and after the
 * mcpPath setting changes, so a binary located after the panel opened shows up
 * without a restart. The probe is cheap (existence checks) and runs off the
 * extension host's ready path, not on every message.
 */
function probeChannel(chatConsole: RepotoryChatConsoleProvider): void {
  chatConsole.post({ type: "channel", state: "checking" });
  void Promise.resolve()
    .then(() => resolveMcpBinary())
    .then((resolution) => {
      chatConsole.post(
        resolution.path
          ? { type: "channel", state: "online" }
          : { type: "channel", state: "offline", problem: resolution.problem },
      );
    })
    .catch(() =>
      chatConsole.post({ type: "channel", state: "offline", problem: "无法检查 MCP 通道" }),
    );
}

function serverLauncherFor(): ServerLauncher {
  if (!serverLauncher) {
    const logDir = extensionContext?.globalStorageUri.fsPath;
    if (logDir) mkdirSync(logDir, { recursive: true });
    serverLauncher = new ServerLauncher({
      logPath: logDir ? path.join(logDir, "cinder-server.log") : undefined,
    });
  }
  return serverLauncher;
}

async function pickServerBinary(): Promise<string | undefined> {
  const picked = await vscode.window.showOpenDialog({
    canSelectFiles: true,
    canSelectFolders: false,
    canSelectMany: false,
    openLabel: "使用此文件",
    title: "选择 repotory-server 可执行文件",
  });
  const file = picked?.[0];
  if (!file) return undefined;
  if (!isExecutable(file.fsPath)) {
    void vscode.window.showWarningMessage(`Cinder: 该文件不可执行：${file.fsPath}`);
    return undefined;
  }
  await vscode.workspace
    .getConfiguration(CONFIG_SECTION)
    .update(SERVER_BINARY_KEY, file.fsPath, vscode.ConfigurationTarget.Global);
  return file.fsPath;
}

/**
 * One-click local service start (ADR-0063 A-light).
 *
 * Ports the JetBrains `RepotoryServerManager` pattern: never fights a running
 * instance, only starts loopback, only from a binary the user already has,
 * and reports why it could not. The provider-configuration gap (the panel
 * cannot save an AI endpoint without a running service) becomes one click.
 */
async function startServerCommand(): Promise<void> {
  const launcher = serverLauncherFor();
  const settingGetter = () =>
    vscode.workspace.getConfiguration(CONFIG_SECTION).get<string>(SERVER_BINARY_KEY) ?? "";
  const outcome: StartOutcome = await withProgress("启动本地服务", () =>
    launcher.start(serverUrl(), settingGetter, (line) => output.appendLine(line)),
  );
  switch (outcome.kind) {
    case "alreadyRunning":
      void vscode.window.showInformationMessage(`Cinder: ${serverUrl()} 上已有服务在应答。`);
      return;
    case "started":
      if (outcome.healthy) {
        void vscode.window.showInformationMessage(`Cinder: 本地服务已就绪（${serverUrl()}）。`);
      } else {
        void vscode.window.showWarningMessage(
          `Cinder: 服务进程在运行，但 ${serverUrl()} 尚未应答。查看输出面板里的启动日志。`,
        );
      }
      return;
    case "binaryMissing": {
      const choice = await vscode.window.showErrorMessage(
        `Cinder: 未找到 repotory-server 可执行文件。已查找：\n${outcome.searched}`,
        "选择可执行文件…",
        "打开下载页",
      );
      if (choice === "选择可执行文件…") {
        await pickServerBinary();
        if (await pingHeadless()) {
          void vscode.window.showInformationMessage("Cinder: 本地服务已在运行。");
          return;
        }
        void startServerCommand();
      } else if (choice === "打开下载页") {
        void vscode.env.openExternal(vscode.Uri.parse(RELEASES_URL));
      }
      return;
    }
    case "failed":
      void vscode.window.showErrorMessage(`Cinder: ${outcome.message}`);
      return;
  }
}

function withProgress<T>(title: string, task: () => Promise<T>): Thenable<T> {
  return vscode.window.withProgress(
    { location: vscode.ProgressLocation.Notification, title: `Cinder: ${title}` },
    task,
  );
}

function showOutput(title: string, body: string): void {
  output.appendLine(`\n=== ${title} ===\n${body}`);
  output.show(true);
}

// ---------------------------------------------------------------- commands

async function loadContext(): Promise<void> {
  const args: Record<string, unknown> = {};
  // The workspace path is the only input: the backend resolves it into a project
  // AND a repository. There is no id to keep in sync and none to go stale.
  const dir = workspacePath();
  if (dir) args.path = dir;
  const text = await withProgress("loading session context", () =>
    callTool("repotory_context", args),
  );
  showOutput("Session context", text);
}

async function writeHandoff(): Promise<void> {
  // The project comes from the workspace path, resolved server-side. It used to
  // be that this command simply refused without a hand-typed number, which made
  // the primary write path of the product unusable out of the box.
  const dir = workspacePath();
  if (!dir) {
    void vscode.window.showErrorMessage(
      "Cinder: open a folder — the handoff record is attached to the project your workspace resolves to.",
    );
    return;
  }
  const summary = await vscode.window.showInputBox({
    prompt: "Cinder session handoff record — one paragraph: what was this session about?",
    placeHolder: "e.g. Wired the FTS5 rebuild path; tests green",
    ignoreFocusOut: true,
  });
  if (!summary) return;

  const askList = async (label: string): Promise<string[]> => {
    const raw = await vscode.window.showInputBox({
      prompt: `Cinder session handoff record — ${label} (comma-separated, empty to skip)`,
      ignoreFocusOut: true,
    });
    return raw
      ? raw
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean)
      : [];
  };
  const changes = await askList("changes");
  const nextSteps = await askList("next steps");

  const handoffArgs: Record<string, unknown> = {
    agent: "vscode-extension",
    summary,
    changes,
    next_steps: nextSteps,
    // The path is how the backend picks the project. There is no id to pin, so
    // none is sent — an explicit 0 would be a magic number meaning "unknown".
    path: dir,
  };

  const noteText = await withProgress("recording session handoff", () =>
    callTool("repotory_handoff", handoffArgs),
  );
  showOutput("Handoff record saved", noteText);
}

// `repotory-init` is private and is not installed globally, so a shipped VSIX
// cannot assume it exists in the user's project. Prefer the copy bundled into the
// extension itself (scripts/sync-init.mjs puts it there at compile time); fall
// back to a workspace copy so developing inside this repository still uses the
// live source.
async function findInitScript(
  context: vscode.ExtensionContext,
): Promise<vscode.Uri | undefined> {
  const folder = vscode.workspace.workspaceFolders?.[0];
  const candidates = [vscode.Uri.joinPath(context.extensionUri, "repotory-init", "index.mjs")];
  if (folder) {
    candidates.push(vscode.Uri.joinPath(folder.uri, "scripts", "repotory-init", "index.mjs"));
  }
  for (const candidate of candidates) {
    try {
      await vscode.workspace.fs.stat(candidate);
      return candidate;
    } catch {
      /* keep looking */
    }
  }
  return undefined;
}

/**
 * Run the bundled installer without opening a terminal.
 *
 * The extension host is Electron, so `process.execPath` is the editor binary;
 * ELECTRON_RUN_AS_NODE turns it into a plain Node runtime. Falling back to
 * `node` on PATH covers forks that disable that switch. Only a spawn failure
 * (ENOENT/EACCES) falls back — a non-zero exit is a real installer error and
 * must not be retried with a second runtime.
 */
function runInitScript(
  script: vscode.Uri,
  cwd: string,
  args: string[],
): Promise<void> {
  const attempt = (command: string, env: NodeJS.ProcessEnv): Promise<void> =>
    new Promise((resolve, reject) => {
      execFile(
        command,
        [script.fsPath, ...args],
        { cwd, env, timeout: 60_000, windowsHide: true },
        (err, stdout, stderr) => {
          if (stdout.trim()) output.appendLine(stdout.trim());
          if (stderr.trim()) output.appendLine(stderr.trim());
          if (err) reject(err);
          else resolve();
        },
      );
    });

  return attempt(process.execPath, { ...process.env, ELECTRON_RUN_AS_NODE: "1" }).catch(
    (err: NodeJS.ErrnoException) => {
      if (err.code !== "ENOENT" && err.code !== "EACCES") throw err;
      output.appendLine(`Electron-as-node unavailable (${err.code}); retrying with node on PATH.`);
      return attempt("node", process.env);
    },
  );
}

async function registerMcp(context: vscode.ExtensionContext): Promise<void> {
  const folder = vscode.workspace.workspaceFolders?.[0];
  if (!folder) {
    void vscode.window.showErrorMessage(
      "Cinder: 请先打开一个项目文件夹——MCP 注册会写入该项目的 .mcp.json / .vscode/mcp.json / .cursor/mcp.json。",
    );
    return;
  }
  const script = await findInitScript(context);
  if (!script) {
    const choice = await vscode.window.showWarningMessage(
      "Cinder: 扩展内没有找到 repotory-init，请重新安装扩展。",
      "打开文档",
    );
    if (choice === "打开文档") {
      void vscode.env.openExternal(vscode.Uri.parse(AI_INTEGRATION_DOC));
    }
    return;
  }

  const bin = findBinary();
  const args = ["--yes", "--with-hook"];
  if (bin) args.push("--bin", bin);

  await withProgress("registering MCP server", async () => {
    try {
      await runInitScript(script, folder.uri.fsPath, args);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      const choice = await vscode.window.showErrorMessage(
        `Cinder: 自动注册失败（${message}）。`,
        "查看日志",
        "在终端手动运行",
      );
      if (choice === "查看日志") output.show(true);
      if (choice === "在终端手动运行") {
        // Last-resort escape hatch, not the primary path: the terminal exists
        // only when the silent run could not complete.
        const terminal = vscode.window.createTerminal({ name: "repotory-init", cwd: folder.uri });
        terminal.sendText(
          `node "${script.fsPath}" ${args
            .map((arg) => (arg.includes(" ") ? `"${arg}"` : arg))
            .join(" ")}`,
        );
        terminal.show();
      }
      return;
    }
    const choice = await vscode.window.showInformationMessage(
      "Cinder: MCP 服务器已写入当前项目的客户端配置（Claude Code / Cursor / VS Code / Windsurf），重载窗口后生效。",
      "查看日志",
    );
    if (choice === "查看日志") output.show(true);
  });
}

function binarySourceLabel(source?: BinarySource): string {
  switch (source) {
    case "setting":
      return "设置 repotory.mcpPath";
    case "env":
      return `环境变量 ${MCP_ENV}`;
    case "storage":
      return "扩展存储";
    case "path":
      return "PATH";
    case "common":
      return "常见安装目录";
    default:
      return "";
  }
}

async function resolveWorkspaceForDiagnostics(): Promise<{
  reachable: boolean;
  resolution: WorkspaceResolution | null;
}> {
  const dir = workspacePath();
  if (!dir) return { reachable: true, resolution: null };
  try {
    const response = (await postJson(serverUrl(), "/api/rpc", {
      method: "ResolveWorkspacePath",
      args: [dir],
    })) as { result?: WorkspaceResolution | null };
    return { reachable: true, resolution: response.result ?? null };
  } catch {
    return { reachable: false, resolution: null };
  }
}

async function isMcpRegistered(dir: string | undefined): Promise<boolean> {
  const files = [
    ...(dir
      ? [".mcp.json", path.join(".vscode", "mcp.json"), path.join(".cursor", "mcp.json")]
      : []),
    path.join(os.homedir(), ".codeium", "windsurf", "mcp_config.json"),
  ];
  for (const rel of files) {
    const target = path.isAbsolute(rel) ? rel : path.join(dir ?? "", rel);
    try {
      const raw = await vscode.workspace.fs.readFile(vscode.Uri.file(target));
      if (/"repotory"\s*:/.test(Buffer.from(raw).toString("utf8"))) return true;
    } catch {
      /* missing or unreadable */
    }
  }
  return false;
}

interface DiagnosticAction extends vscode.QuickPickItem {
  run: () => Promise<void>;
}

/**
 * One place that answers "why does this not work?" and offers the fix inline.
 * Every row is clickable: binary missing -> file picker/releases; service down
 * -> re-check; workspace unmatched -> explanation; MCP not registered -> run
 * the bundled installer. This is the GUI replacement for the old
 * "install this, run that command" error dialogs.
 */
async function diagnose(context: vscode.ExtensionContext): Promise<void> {
  const binary = resolveMcpBinary();
  const serverOk = await pingHeadless();
  const dir = workspacePath();
  const workspaceState = await resolveWorkspaceForDiagnostics();
  const registered = await isMcpRegistered(dir);
  const repositoryName = workspaceState.resolution?.Repository?.path
    ? path.basename(workspaceState.resolution.Repository.path)
    : undefined;

  const items: DiagnosticAction[] = [
    {
      label: binary.path ? "$(check) cinder-mcp" : "$(error) cinder-mcp",
      description: binary.path ?? binary.problem ?? "未找到",
      detail: binary.path
        ? `来源：${binarySourceLabel(binary.source)}`
        : "点击选择可执行文件；取消后可改从 Releases 下载",
      run: async () => {
        if (binary.path) {
          output.appendLine(`cinder-mcp: ${binary.path}`);
          output.show(true);
          return;
        }
        const picked = await pickMcpBinary();
        if (!picked) {
          void vscode.env.openExternal(vscode.Uri.parse(RELEASES_URL));
          return;
        }
        await diagnose(context);
      },
    },
    {
      label: serverOk ? "$(check) 本地服务" : "$(warning) 本地服务",
      description: serverOk
        ? serverUrl()
        : `未连接到 ${serverUrl()}（搜索仍可经 cinder-mcp 完成）`,
      detail: serverOk
        ? "健康检查通过"
        : "点击一键启动本地服务（ADR-0063 A-light）；或在设置中修改 repotory.serverUrl",
      run: async () => {
        if (serverOk) {
          await diagnose(context);
          return;
        }
        await startServerCommand();
      },
    },
    {
      label: dir
        ? workspaceState.resolution?.Project
          ? "$(check) 工作区"
          : "$(warning) 工作区"
        : "$(circle-slash) 工作区",
      description: !dir
        ? "未打开文件夹"
        : !workspaceState.reachable
          ? "服务不可达，暂时无法解析"
          : workspaceState.resolution?.Project
            ? `${workspaceState.resolution.Project.name}${
                repositoryName ? ` · ${repositoryName}` : ""
              }`
            : "未匹配知识库项目",
      detail: dir ?? "",
      run: async () => {
        if (!dir) {
          void vscode.window.showWarningMessage("先打开一个项目文件夹。");
          return;
        }
        if (!workspaceState.reachable) {
          void vscode.window.showWarningMessage(
            "本地服务不可达，无法解析工作区；启动服务后再检测。",
          );
          return;
        }
        if (!workspaceState.resolution?.Project) {
          void vscode.window.showInformationMessage(
            "该文件夹还不在知识库中：先在 Cinder 桌面应用里扫描/导入；命令本身仍可用。",
          );
          return;
        }
        output.appendLine(
          `workspace: ${dir} -> ${workspaceState.resolution.Project.name}${
            workspaceState.resolution.Repository
              ? ` / ${workspaceState.resolution.Repository.path}`
              : ""
          }`,
        );
        output.show(true);
      },
    },
    {
      label: registered ? "$(check) MCP 客户端配置" : "$(circle-outline) MCP 客户端配置",
      description: registered ? "已写入 repotory 条目" : "当前项目尚未注册",
      detail: dir
        ? "写入 .mcp.json / .vscode/mcp.json / .cursor/mcp.json（后台执行，不打开终端）"
        : "需要先打开项目文件夹",
      run: async () => {
        if (!dir) {
          void vscode.window.showWarningMessage("先打开一个项目文件夹。");
          return;
        }
        await registerMcp(context);
        await diagnose(context);
      },
    },
  ];

  const picked = await vscode.window.showQuickPick(items, {
    title: "Cinder 环境诊断",
    placeHolder: "选择一项查看详情或修复",
  });
  if (picked) await picked.run();
}

// 首次安装引导：让新用户一眼看出这是 Cinder 扩展，并一步进入配置向导。
async function onboard(context: vscode.ExtensionContext): Promise<void> {
  const already = context.globalState.get<boolean>("repotory.onboarded");
  if (already) return;

  const choice = await vscode.window.showInformationMessage(
    "👋 欢迎使用 Cinder。\n\n" +
      "配置向导会自动检测 cinder-mcp、检查本地服务、并把 MCP 写入当前项目——" +
      "不需要手动敲命令。",
    "开始配置",
    "稍后再说",
  );

  if (choice === "开始配置") {
    await diagnose(context);
  }

  await context.globalState.update("repotory.onboarded", true);
}

// ---------------------------------------------------------------- lifecycle

export function activate(context: vscode.ExtensionContext): void {
  extensionContext = context;
  output = vscode.window.createOutputChannel("Cinder", { log: true });

  const chatConsole = new RepotoryChatConsoleProvider(context.extensionUri);
  const transport: Transport = {
    callTool,
    // The streaming form of the ask call: the panel paints the answer as the
    // model emits it. `onStart` hands the JSON-RPC id back before the call
    // settles, so a cancellation can address the request while it runs.
    callToolTracked: async (name, args, onDelta, onStart) => {
      const client = await getMcp();
      return client.callToolTracked(name, args, onDelta, onStart);
    },
    cancelRequest: (id) => {
      // The request is cancelled on the wire; its promise settles with an
      // error the session turns into a "stopped" turn.
      mcp?.cancel(id);
    },
    copy: (text) => {
      void vscode.env.clipboard.writeText(text);
    },
    // The headless RPC bridge: the one place MCP deliberately does not carry
    // (project resolution, moving a note between projects, the AI provider
    // settings). `timeoutMs` lets a model probe wait longer than a health ping.
    rpc: async (method, args, timeoutMs) => {
      const response = (await postJson(serverUrl(), "/api/rpc", { method, args }, timeoutMs)) as {
        result?: unknown;
        error?: string;
      } | null;
      if (response?.error) throw new Error(response.error);
      return response?.result ?? null;
    },
    serverUrl,
    workspacePath,
    // Deleting a conversation is permanent, so it is asked for with the
    // editor's own modal — a webview has no way to ask.
    confirm: async (message, okLabel) => {
      const choice = await vscode.window.showWarningMessage(message, { modal: true }, okLabel);
      return choice === okLabel;
    },
  };
  // The panel's own conversations: a file in the extension's storage, the
  // same shape the JetBrains plugin keeps in the IDE's system directory.
  const history = new ChatHistoryStore(
    vscode.Uri.joinPath(context.globalStorageUri, "chat-history.json").fsPath,
  );
  const session = new ChatSession(transport, (message) => chatConsole.post(message), history);
  // The one host-side action the panel still asks for: starting the local
  // service, which the announcement bar offers when a human-only write (moving
  // a note between projects) needs it. Everything else in the header is the
  // webview's own business.
  chatConsole.onMessage = async (msg) => {
    if (msg.type === "startServer") {
      await startServerCommand();
      return;
    }
    if (msg.type === "channelCheck") {
      probeChannel(chatConsole);
      return;
    }
    await session.handle(msg);
  };
  chatConsole.onReady = () => {
    session.init();
    session.setVisible(true);
    probeChannel(chatConsole);
  };
  chatConsole.onVisibilityChanged = visible => {
    session.setVisible(visible);
    // Re-check when the panel is shown again: the binary may have been located
    // in another window or by the installer while this one was hidden.
    if (visible) probeChannel(chatConsole);
  };
  context.subscriptions.push(session);
  void session.refreshScope();
  context.subscriptions.push(
    vscode.workspace.onDidChangeWorkspaceFolders(() => void session.refreshScope()),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (event.affectsConfiguration(`${CONFIG_SECTION}.${MCP_PATH_KEY}`)) {
        resetMcp();
        probeChannel(chatConsole);
      }
    }),
  );


  const register = (id: string, fn: () => Promise<void>) =>
    context.subscriptions.push(
      vscode.commands.registerCommand(id, async () => {
        try {
          await fn();
        } catch (err) {
          void vscode.window.showErrorMessage(
            `Cinder: ${err instanceof Error ? err.message : String(err)}`,
          );
        }
      }),
    );

  // A command APPENDS a turn to the conversation instead of replacing the
  // panel's content (ADR-0036): the panel is a history, and a command that
  // wiped it would make the history a lie.
  const askInConsole = async (mode: "ask" | "notes" | "pages", prompt: string): Promise<void> => {
    const query = await vscode.window.showInputBox({
      prompt,
      ignoreFocusOut: true,
    });
    if (!query) return;
    await session.run(query, mode);
    await vscode.commands.executeCommand(`${CONSOLE_VIEW_ID}.focus`);
  };

  register("repotory.loadContext", loadContext);
  register("repotory.handoff", writeHandoff);
  // The panel is the product, so reaching it is one keystroke: the command
  // focuses the webview (and reveals the activity-bar entry if it is hidden).
  register("repotory.openPanel", async () => {
    await vscode.commands.executeCommand(`${CONSOLE_VIEW_ID}.focus`);
  });
  register("repotory.ask", () =>
    askInConsole("ask", "Cinder — ask the knowledge base (answer with sources)"),
  );
  register("repotory.search", () =>
    askInConsole("notes", "Cinder — search notes & todos (FTS5)"),
  );
  register("repotory.searchWiki", () =>
    askInConsole("pages", "Cinder — search the approved knowledge pages"),
  );
  register("repotory.registerMcp", () => registerMcp(context));
  register("repotory.diagnose", () => diagnose(context));
  register("repotory.startServer", () => startServerCommand());
  register("repotory.setMcpPath", async () => {
    await pickMcpBinary();
  });

  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider(CONSOLE_VIEW_ID, chatConsole, {
      webviewOptions: { retainContextWhenHidden: true },
    }),
    { dispose: () => mcp?.stop() },
  );

  void onboard(context);
}

export function deactivate(): void {
  // Stop only the server this extension started (ADR-0063 A-light); a server
  // the user runs themselves is not ours to kill.
  serverLauncher?.stopOwned();
  mcp?.stop();
}
