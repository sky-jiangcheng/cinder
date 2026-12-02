// Minimal MCP stdio client — just enough for repotory-mcp: initialize
// handshake + tools/call. Speaks newline-delimited JSON-RPC 2.0 over stdio,
// which is the MCP stdio transport. Thin-client rule (ADR-0009): this file
// evolves only with the MCP wire contract, never with Cinder internals.
import { spawn, type ChildProcess } from "node:child_process";

export interface McpOptions {
  command: string;
  args?: string[];
  /**
   * Extra environment for the child.
   *
   * Production leaves this unset: the MCP server must inherit the user's
   * environment so it finds the same Cinder data directory the app does.
   * The end-to-end gate (scripts/e2e-gate-c.sh) sets a temp HOME instead,
   * because a gate that writes into the user's real database is not a gate.
   */
  env?: Record<string, string>;
}

interface Pending {
  resolve: (value: unknown) => void;
  reject: (err: Error) => void;
}

/**
 * The notification the ask tool emits while it answers.
 *
 * A tool call is one JSON-RPC response; the answer it carries is the whole
 * reply. Waiting for that one response means a multi-second model call shows
 * nothing until it is finished. The ask tool streams the reply as
 * `notifications/repotory/ask-delta` notifications addressed to the request
 * that started it, so the panel can paint the answer as it forms. The final
 * `tools/call` response is still the authoritative answer (sources included) —
 * the notifications are a preview, never a replacement.
 */
export const ASK_DELTA_METHOD = "notifications/repotory/ask-delta";

/** A server-initiated JSON-RPC notification. */
export interface McpNotification {
  method: string;
  params: Record<string, unknown>;
}

// Tool calls (repotory_context, handoff writes) are second-scale against the
// local service; 60s is generous headroom while still bounding a hang.
const REQUEST_TIMEOUT_MS = 60_000;

// The ask tool answers through an external AI endpoint, so its wait is the
// provider's, not the local service's: a slow model legitimately takes
// minutes, and cutting it at the tool-call ceiling aborted answers that were
// about to arrive.
const AI_REQUEST_TIMEOUT_MS = 180_000;
const AI_TOOL = "repotory_ask";

export class McpStdioClient {
  private proc: ChildProcess | null = null;
  private buffer = "";
  private nextId = 1;
  private readonly pending = new Map<number, Pending>();
  /**
   * Delta sinks, keyed by the JSON-RPC id of the request that started the
   * stream. Registered before the request is written, so a fast server cannot
   * deliver a delta between the write and the registration.
   */
  private readonly deltas = new Map<number, (delta: string) => void>();

  /**
   * Server-initiated notifications the client does not own.
   *
   * The ask-delta notification is routed internally to the request that
   * started it; everything else is handed here (progress, status).
   */
  onNotification?: (notification: McpNotification) => void;

  constructor(
    private readonly opts: McpOptions,
    private readonly onStderr: (line: string) => void = () => {},
  ) {}

  async start(): Promise<void> {
    const proc = spawn(this.opts.command, this.opts.args ?? [], {
      stdio: ["pipe", "pipe", "pipe"],
      env: this.opts.env ? { ...process.env, ...this.opts.env } : process.env,
    });
    this.proc = proc;
    proc.stdout?.on("data", (chunk: Buffer) => this.onData(chunk.toString("utf8")));
    proc.stderr?.on("data", (chunk: Buffer) =>
      chunk.toString("utf8").split(/\r?\n/).filter(Boolean).forEach(this.onStderr),
    );
    proc.on("exit", (code) => {
      this.proc = null;
      this.rejectAll(new Error(`repotory-mcp exited (code ${code ?? "?"})`));
    });
    await this.request("initialize", {
      protocolVersion: "2024-11-05",
      capabilities: {},
      clientInfo: { name: "repotory-vscode", version: "0.1.0" },
    });
    this.notify("notifications/initialized", {});
  }

  stop(): void {
    this.proc?.kill();
    this.proc = null;
    this.rejectAll(new Error("repotory-mcp client stopped"));
  }

  /**
   * Call a tool and return its text content concatenated.
   *
   * The plain form for the tools whose answer arrives as one response. Ask
   * (the model call) goes through [callToolTracked], which also streams.
   */
  async callTool(name: string, args: Record<string, unknown> = {}): Promise<string> {
    const { text } = await this.callToolTracked(name, args);
    return text;
  }

  /**
   * Call a tool and return both its text and the request id.
   *
   * `onDelta` receives the incremental text of an answer as the server emits
   * `notifications/repotory/ask-delta` for THIS request. The correlation token
   * travels in `params._meta.requestId` and comes back on each delta, so two
   * overlapping asks cannot be mistaken for one another. The returned id is
   * what [cancel] addresses.
   */
  async callToolTracked(
    name: string,
    args: Record<string, unknown> = {},
    onDelta?: (delta: string) => void,
    onStart?: (id: number) => void,
  ): Promise<{ id: number; text: string }> {
    const timeout = name === AI_TOOL ? AI_REQUEST_TIMEOUT_MS : REQUEST_TIMEOUT_MS;
    // Reserve the id and register the sink BEFORE the request is written: a
    // fast server can emit the first delta between the write and any later
    // registration, and a dropped delta would leave the stream looking empty.
    const id = this.nextId++;
    this.deltas.set(id, onDelta ?? (() => {}));
    // Hand the id out before the call is awaited, so a cancellation can be
    // sent while the tool is still running rather than only afterwards.
    onStart?.(id);
    // Carry the correlation token in _meta, which MCP reserves for caller
    // metadata: mcp-go does not expose the JSON-RPC id to a tool handler, so
    // this is how the server learns which ask to tag on every delta. A server
    // that ignores it simply omits the field, and the sink falls back to the
    // single in-flight ask.
    const params: Record<string, unknown> = {
      name,
      arguments: args,
      _meta: { requestId: String(id) },
    };
    try {
      const { result } = await this.request("tools/call", params, timeout, id);
      const res = result as {
        content?: Array<{ type?: string; text?: string }>;
      };
      const content = res?.content;
      if (Array.isArray(content)) {
        const text = content
          .filter((part) => part?.type === "text" && typeof part.text === "string")
          .map((part) => part.text)
          .join("\n");
        return { id, text };
      }
      return { id, text: JSON.stringify(res) };
    } finally {
      this.deltas.delete(id);
    }
  }

  /**
   * Cancel an in-flight request.
   *
   * Sends the JSON-RPC `notifications/cancelled` for the id, which is what
   * the server's cancellation map keys on. The request's own promise still
   * settles — with an error when the server honours the cancellation — so the
   * caller always gets a result to render, never a silent hang.
   */
  cancel(id: number): void {
    this.notify("notifications/cancelled", { requestId: id });
  }

  /**
   * Send one request and resolve with its id and result.
   *
   * The id is returned because the caller may need to cancel the request, and
   * because the streaming notification carries it back.
   */
  private request(
    method: string,
    params: unknown,
    timeoutMs = REQUEST_TIMEOUT_MS,
    id?: number,
  ): Promise<{ id: number; result: unknown }> {
    const proc = this.proc;
    if (!proc?.stdin) {
      return Promise.reject(new Error("repotory-mcp is not running"));
    }
    const requestId = id ?? this.nextId++;
    const body = JSON.stringify({ jsonrpc: "2.0", id: requestId, method, params });
    return new Promise((resolve, reject) => {
      // Bound every request: a wedged or half-dead server process used to
      // leave the promise (and the withProgress spinner) pending forever.
      const timer = setTimeout(() => {
        this.pending.delete(requestId);
        reject(new Error(`repotory-mcp request timed out: ${method}`));
      }, timeoutMs);
      timer.unref?.();
      this.pending.set(requestId, {
        resolve: (v: unknown) => { clearTimeout(timer); resolve({ id: requestId, result: v }); },
        reject: (e: Error) => { clearTimeout(timer); reject(e); },
      });
      proc.stdin?.write(body + "\n");
    });
  }

  /**
   * Send a notification.
   *
   * Best-effort by definition: a notification has no reply, so a write that
   * fails must not surface from whatever action triggered it. "Stop" on a
   * server that just died has nothing left to stop, and turning that into a
   * thrown error would leave the click looking broken — the tool call that
   * still cares about the dead pipe reports it on its own.
   */
  private notify(method: string, params: unknown): void {
    try {
      this.proc?.stdin?.write(JSON.stringify({ jsonrpc: "2.0", method, params }) + "\n");
    } catch {
      /* best-effort: see the comment above */
    }
  }

  private onData(chunk: string): void {
    this.buffer += chunk;
    for (;;) {
      const nl = this.buffer.indexOf("\n");
      if (nl < 0) return;
      const line = this.buffer.slice(0, nl).trim();
      this.buffer = this.buffer.slice(nl + 1);
      if (line) this.dispatch(line);
    }
  }

  private dispatch(line: string): void {
    let msg: {
      id?: number;
      method?: string;
      params?: { requestId?: number; delta?: string };
      error?: { message?: string };
      result?: unknown;
    };
    try {
      msg = JSON.parse(line);
    } catch {
      return;
    }
    // A response settles the request it answers.
    if (typeof msg.id === "number" && this.pending.has(msg.id)) {
      const pending = this.pending.get(msg.id);
      this.pending.delete(msg.id);
      if (!pending) return;
      if (msg.error) {
        pending.reject(new Error(msg.error.message ?? "MCP error"));
      } else {
        pending.resolve(msg.result);
      }
      return;
    }
    // A notification has no id. The ask-delta is routed to the request that
    // started the stream (its sink was registered before the request was
    // written); every other notification goes to the caller's hook.
    if (typeof msg.method === "string") {
      if (msg.method === ASK_DELTA_METHOD) {
        const delta = msg.params?.delta;
        if (typeof delta !== "string") return;
        // The server echoes the `_meta.requestId` we sent, as a string. Older
        // servers omit it; then fall back to the single in-flight ask — the
        // panel asks one question at a time — and drop the delta if two are
        // running rather than paint it on the wrong turn.
        const raw = msg.params?.requestId;
        const requestId = typeof raw === "number" ? raw : typeof raw === "string" ? Number(raw) : NaN;
        const keyed = Number.isFinite(requestId) ? this.deltas.get(requestId) : undefined;
        const only = this.deltas.size === 1 ? this.deltas.values().next().value : undefined;
        (keyed ?? only)?.(delta);
        return;
      }
      this.onNotification?.({ method: msg.method, params: msg.params ?? {} });
    }
    // Server-initiated requests this skeleton does not answer are ignored.
  }

  private rejectAll(err: Error): void {
    for (const pending of this.pending.values()) pending.reject(err);
    this.pending.clear();
  }
}
