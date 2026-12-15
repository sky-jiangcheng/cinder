# ADR-0080：JetBrains 插件从只读控制台到可选的程序补丁应用器

- **状态**：Accepted（2026-12-14）
- **日期**：2026-12-14
- **关联**：ADR-0027（JetBrains 插件立项，原文「不编译用户代码、不加载项目 JDK」）、ADR-0035（MCP 主通道）、ADR-0065 / 0073（人审默认形态）、ADR-0079（对话读源码的三个工具，明确「不把读源码做成通用代码浏览器」）

## 背景

排查事实（2026-12-14，逐条核实）：

- 插件侧（`ide/jetbrains`）此前没有任何代码写能力：`plugin.xml` 只声明 `com.intellij.modules.platform`，`WriteCommandAction` / `Document` / `VirtualFile` / `FileEditorManager` 一次都没用过；唯一的编辑器交互是打开一个虚拟的笔记草稿文件供人审阅后手动保存（AI Tidy）。
- 服务端侧的 `grep_code` / `read_source_file` / `list_repo_files`（ADR-0079）已让对话能读源码、回答能指到文件行号，但三个工具刻意不进 MCP 工具面，服务端的 `writerapi` 12 个方法写的全是 SQLite 记录，git 命令全只读，`go.mod` 无 diff/patch 库——**服务端写源码是零基础设施**（L4）。
- 对话答案是纯文本 Markdown，模型在读完源码后完全可以在答案里写一个 fenced `diff` 块。把这个块接进 IntelliJ 的编辑器写入只需要平台 API（`WriteCommandAction` / `Document` / `LocalFileSystem` / `FileEditorManager`），这些 API 从 `sinceBuild=242` 就有——**唯一有硬技术风险的是向下兼容验证，不是能力是否存在**。

因此四层里选 **L3：插件把补丁一键应用到编辑器**。L2（只给补丁文本、人工复制）把最后一步留在 IDE 之外；L4（服务端写文件 / MCP `apply_patch` 工具）要给所有 MCP 客户端承诺一个需要单独设计的任意文件写权限，与 ADR-0079「连读任意源码都刻意没放开」的方向相反。

## 决策

### 一、写发生在插件，不发生在服务端

服务端不新增任何工具、不涨 `CoreVersion`、不引入 patch 库、不执行 git 写命令。补丁是模型写在答案文本里的 fenced `diff` / `patch` 代码块，插件把它解析出来并应用到编辑器。MCP 契约零变化（ADR-0035 的唯一执行接口地位不动）。

### 二、核心逻辑与平台写入分离

新增两个文件：

| 文件 | 职责 | 测试 |
|---|---|---|
| `PatchText.kt` | 纯 Kotlin：提取 diff 代码块、解析 unified diff、校验路径和 hunk 计数、按旧文件坐标严格匹配上下文并生成新文本 | `PatchTextTest.kt`，无 IDE 依赖 |
| `PatchApplier.kt` | 唯一接触平台 API 的地方：解析项目根路径、加载 `Document`、一次 `WriteCommandAction` 写入、打开编辑器、汇总失败 | 由 IDE 自身验证 |

分离的理由与 ADR-0035 一致：一条只在运行中的 IDE 里才检查得到的规则，等于没人检查。「补丁是否合法」「应用后文本是什么」必须是可脱离 IDE 单测的纯函数。

### 三、写完不许保存

`WriteCommandAction` 写的是编辑器内存里的 `Document`，**不调 `FileDocumentManager.saveDocument`、不落盘、不碰 git**。结果是一个普通的未保存修改：人可以在编辑器里逐行看过再 Save，也可以一键 Undo 回到原样。这一步把 ADR-0065 / 0073 的「人审默认」从口号变成机制——系统的写到此为止，提交权留在人手里。

### 四、权限边界：四道门，缺一不可

| 门 | 规则 |
|---|---|
| 设置开关 | `Settings → Tools → Cinder → Code edits (opt-in)`，默认 **关**。关闭时答案只显示「Patch detected — code edits are off」和一个设置链接；连应用动作都不渲染 |
| 确认对话框 | 即使开关已开，每次点应用都要弹出列出**每个文件路径及其 +/− 行数**的 Yes/No 对话框，明确写出「unsaved editor buffers, nothing written to disk by Cinder」 |
| 路径边界 | 只接受带 `a/` / `b/` 前缀的相对路径，拒绝绝对路径、反斜杠、盘符、`.` / `..` 段；`canonicalFile` 解析 symlink/junction 后必须仍在 `project.basePath` 内；排除 `.git` / `.idea` / `node_modules` / `build` / `out` / `dist` / `target` |
| 补丁严格性 | hunk 行数必须与 header 声明一致；上下文必须在头文件坐标上逐行精确匹配，不匹配就整体拒绝，不做模糊搜索、不部分应用；不给新建/删除文件（`--- /dev/null` / `+++ /dev/null`）；大小与行数有上限（block 512KB、文件 2MB、单行 4KB、每文件 200 hunk、每 hunk 2000 行、最多 32 文件） |

第三、四道门是「不可绕过」的：确认对话框只决定要不要写，不能让一个越界或畸形的补丁写得进去。

### 五、修订 ADR-0027

ADR-0027 原文「插件是薄壳、只声明 `com.intellij.modules.platform`」继续成立——`WriteCommandAction` / `Document` / `LocalFileSystem` / `FileEditorManager` **全部是平台 API**，不需要新增 `<depends>`，不需要产品专属依赖，不需要改构建目标。该 ADR 当时说的「不编译用户代码、不加载项目 JDK」也继续成立：插件只做文本编辑，不编译、不解析 PSI。

变化的是产品定位：插件从「只读对话控制台」升级为「**可选的代码补丁应用器**」。这一条属于 ADR-0027 的明确保留项（原文「违反薄客户端纪律的子方案一律不入 MVP」针对的是逻辑复制，不是平台 API 的使用）：补丁解析与写入没有复制服务端任何逻辑，服务端根本没有这套逻辑。

## 后果

**换来的**：

- 「让 Cinder 帮我改代码」从复制粘贴变成 two-click（确认 + 应用），且结果落在编辑器缓冲区、可审查可撤销。
- 服务端契约零变化，VS Code 扩展、桌面端、agent 完全不受影响。
- 向下兼容性由 Plugin Verifier 对 **IDEA CE 2024.2（声明的 sinceBuild 底线）** 的检查背书；API 全在 242 就存在的平台层，`sinceBuild=242` 不动。验证过程中查出并修掉一个**既有的**真实缺陷：`RepotoryMcp.pluginVersion()` 经 `PluginId.getId` 编译后在 242 上引用了不存在的 `PluginId.Companion`（`NoSuchFieldError`），改为 `getPluginByClassName` + `getPlugin` 后 242 报 Compatible。另外发现同时声明两个 IDE 会被 Gradle 依赖冲突消解成只验证 252，因此验证目标固定为更严格的 242 底线。

**付出的**：

- `ide/jetbrains` 多一个 Kotlin 文件对（约 500 行含测试），双倍维护面按 ADR-0027 已知接受。
- 一套自己写的 unified diff 解析器。它只覆盖标准 git diff 的常见形态（fenced 块、`---`/`+++`、`@@` 头、` ` / `+` / `-` / `\` 行），不支持二进制补丁、重命名、新建/删除、fuzz 匹配；这些限制是刻意的安全选择，写进测试。
- 一次应用是所有目标文件的一个 Undo 步骤；视为一个原子动作，不能只撤销其中一个文件。

**明确没做**：

- 不动 MCP 工具面，`CoreVersion` 仍 2.6.0。
- 不在服务端落盘、不调 git、不做 patch 引擎。
- 不做 L4（服务端写文件 / MCP `write_file` / `apply_patch`）——那需要单独设计跨客户端的写权限边界。
- VS Code 扩展不随本轮扩围；它的 webview 没有 IntelliJ 的 `Document` / `WriteCommandAction`，要另立 ADR。
