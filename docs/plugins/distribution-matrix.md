# Cinder 渠道覆盖矩阵与 JetBrains 上架链路分析

> 调研日期：2026-12-30。仓库 `sky-jiangcheng/cinder`。
> 本文回答两个问题：**① 各端渠道的覆盖范围、投入成本与优先级；② JetBrains Marketplace 上架链路断在哪、怎么修。**
> 研究性文档，不进手册镜像。事实来自仓库源码、GitHub Actions 历史与 Marketplace 页面直取；推断与待核实项均显式标注。

## 一、结论先行

1. **内核 / MCP / headless 是所有端的地基，杠杆最高**；桌面 App 是主产品形态；VS Code 是性价比最高的外部渠道；JetBrains 守住 Java/后端存量，维持最低维护；OpenIDEA 等新轻量编辑器暂不写原生插件，优先以 MCP 被接入。
2. **JetBrains 上架链路实测结论（2026-12-30）**：手动补发路径是通的——token 非空、`publishPlugin` 真正上传、版本经审核队列后已上架。自动流水线原先被跳过的断点已定位并修复：两个 publish job 的 `if` 缺 `!cancelled()`，被 skipped 的 VS Code 打包 job 沿依赖图级联挂起；已补上，待下个正式 tag 验证放行。账号/审核侧未见异常，不存在被拒或下架；签名 secret 未配置（非阻断，只缺 verified vendor 标记）。
3. **Marketplace 实际版本（2026-12-30 复查）**：最新公开版本 **2.59.0**（12-30 手动补发上传，已 approved + listed，下载 0）；前一版本 **2.57.1**（12-28，approved/listed，11 次下载）。

## 二、渠道覆盖矩阵

### 2.1 有专属代码的端

| 渠道 | 形态 | 代码量（本地实测） | 技术栈 | 发布渠道 | 当前上架状态 |
|---|---|---|---|---|---|
| **桌面 App** | 主产品完整 UI：对话台、知识页、设置、技能管理台、右栏 | 前端 web **45.2k LOC** / 216 文件；复用后端内核 | Wails v2 + React 19 + TS | Release 三平台 dmg/zip/tar.gz、brew cask、install.sh/ps1、Scoop | 随 Release 正常出包 |
| **共享内核 / MCP / headless** | 无专属 UI，所有端的地基：记忆、检索、工具循环、MCP 工具面、server、capture | internal **108.5k LOC** / 493 文件；cmd **11k LOC**；MCP 工具在 `cmd/mcp` | Go | 三平台 `cinder-mcp` / `cinder-server` / `cinder-capture` 二进制、brew formula、Scoop、随桌面包分发 | 随 Release 正常出包 |
| **VS Code 扩展** | webview 对话面板 + 命令 + 一键起服务/诊断/注册 MCP | 生产 11 个 ts + 17 个测试，面板约 14k LOC（含测试） | TypeScript / webview | VS Code Marketplace + Release vsix；兼容 Cursor/Windsurf/Trae 等 VS Code 系 | 市场 **2.50.1**（12-14）；近期 Release 无 vsix |
| **JetBrains 插件** | Swing 工具窗对话面板 + 补丁应用器（独有）+ 设置页 | 生产 23 个 kt + 17 个测试，约 16.7k LOC（含测试） | Kotlin / Swing / IntelliJ Platform | JetBrains Marketplace + Release zip；**无命令行升级通道** | 市场最新公开 **2.59.0**（approved/listed，12-30）；前一版 2.57.1（11 次下载） |
| **DSH harness 插件** | cordis overlay，接入 DSH 会话捕捉 | **154 LOC** / 3 文件 | TypeScript | 本地 patch / npm 包 | 本地 overlay |

### 2.2 零专属代码、靠 MCP 配置 + SessionEnd hook 接入

Claude Code、Codex、Cursor、Windsurf、Trae、Qoder、WorkBuddy、Gemini CLI、Copilot CLI 等——agentinit 写 MCP 配置，`repotory-capture` 走 SessionEnd hook。**无面板代码，边际维护成本≈0**，跟随内核/MCP 服务直接受益。

### 2.3 投入 / 覆盖 / 杠杆对照（1–5，5 最高）

| 渠道 | 独立维护量 | 受众盘子 | 可复用性 | 去 IDE 战略契合 | 单位投入杠杆 | 综合 |
|---|---|---|---|---|---|---|
| 内核 / MCP / headless | 5（最重，但被全员复用） | 5（所有 agent 客户端） | 5 | 5（承接 AI Agent 脱离 IDE） | 5 | **地基，最高优先** |
| 桌面 App | 5（前端独立演进、设计系统、打包签名） | 3（本机用户） | 2 | 3 | 2 | 主产品，按产品价值排期 |
| VS Code 扩展 | 2（thin client，逻辑在 MCP） | 5（通用大盘 + VS Code 系 AI 编辑器） | 4（一个包覆盖 Cursor/Windsurf/Trae） | 4 | 4 | **第二优先渠道** |
| JetBrains 插件 | 3（独立 Kotlin/Swing 栈、平台兼容维护、双版本验证） | 2（Java/后端高价值但盘子窄） | 2 | 2 | 2 | **维持最低维护，守存量** |
| DSH 插件 | 1 | 1 | 1 | 2 | 2 | 低维护 |
| 纯 MCP 配置接入 | 0 | 4（CLI/独立 app agent） | 5 | 5 | 5 | 跟随内核自动受益 |

### 2.4 市场背景（决定渠道权重的外部事实）

- **通用开发者大盘**（Stack Overflow 2026，n=13193）：VS Code 71%、IntelliJ IDEA 24%、Cursor 15%。
- **Java/后端仍是 IDEA 基本盘**：Perforce JRebel 2025 为 84%（2024 年 71%，不降反升），VS Code 31%，Eclipse 28%；Joker State of Java 2026 为 IDEA 83.2%、VS Code 29.8%。
- **真正分流 IDE 的是 AI Agent 脱离 IDE 与 AI-native 编辑器**，不是单个开源复刻项目；JetBrains 2026-12-01 启动自愿离职计划、重心转向跨 IDE 的 JetBrains Air。
- OpenIDEA（`l0ng-ai/openidea`，Rust 核心 + Tauri，建仓 2026-10-21，Apache-2.0）：17.9k star / 1.8k fork / 733 open issues，最新 release v0.1.64（2026-12-29，nightly 频仍），仍 0.1.x。插件是自研 **WASM 组件**（wasmtime + component model + WASI preview 2，WIT `openidea:plugin@1.26.0`，官方仍标 Preview），**不能复用**现有 VS Code 扩展或 JetBrains 插件；语言分析走 LSP/jdtls（非自研 PSI），大型多模块与 Java 深度不成熟。短期不构成对 IDEA 的替代盘面，暂不投入原生插件，先以标准 MCP server 被其内嵌 agent 接入（详见第五节）。

## 三、JetBrains 上架链路：逐环节拆解

链路顺序：**打包 → 兼容性验证 → 触发上架 job → 取 token → 上传 → 审核 → 签名（可选）**。

| # | 环节 | 现状 | 证据 | 判定 |
|---|---|---|---|---|
| 1 | 打包 `buildPlugin` | 正常 | 各 Release "Package JetBrains plugin" success；本地产出 zip | ✓ 正常 |
| 2 | 兼容性验证 `verifyPlugin`（钉 2024.2 底线 242） | 正常 | 12-28 manual run verifyPlugin success，IC-242 判定 Compatible | ✓ 正常 |
| 3 | 触发上架 job（release.yml / publish-jetbrains.yml） | **断点 A（历史，已修）** | 历史上上架 job gated 在 `detect-ide-changes` 的 diff 上，纯版本 bump 被判 unchanged → skip；v2.51.0 … v2.56.5 全部 skipped。提交 `24e6b38`（12-24）已去掉 JetBrains 侧门禁，改 `needs: [create-release]` | ◐ 代码已修，需验证后续 Release 是否放行 |
| 4 | 取 token：`secrets.JETBRAINS_MARKETPLACE_TOKEN` → env → gradle `publishing.token` | ✓ 已确认非空 | 实测 run 的 env 段显示 `JETBRAINS_MARKETPLACE_TOKEN: ***`（打码非空）；env 名与 `build.gradle.kts` 的 `providers.environmentVariable("JETBRAINS_MARKETPLACE_TOKEN")` 一致。日志里 "token is not set" 文本是脚本源码回显，不代表空 | ✓ 链路正确，token 有效 |
| 5 | `publishPlugin` 上传 | **断点 B（自动流水线，根因已定位并已修）** | 手动补发路径（`publish-jetbrains.yml`）已实测：2.59.0 `publishPlugin` 执行并上传落地（见 3.3）。自动路径上，release.yml 的 `publish-jetbrains-marketplace` / `publish-marketplace` 两个 job 的 `if` **缺少 `!cancelled()`**，被 skipped 的上游 VS Code 打包 job 沿依赖图级联挂起，即使 create-release 已是 success，表现为 0 steps、瞬间 skipped（与 fill-sha256 早期 v2.52.0–v2.55.0 踩过的是同一个坑）。已在两个 job 的 if 补上 `!cancelled()`，对齐 fill-sha256 / create-release 写法 | ◐ 代码已修，待下次 tag release 验证自动 job 放行 |
| 6 | JetBrains 审核 / 账号侧 | ✓ 正常，无封禁 | 2.57.1、2.59.0 上传后均 approved + listed（下载 11 / 0），说明审核流程能走通、账号未被拒/下架；`isBlocked=False`、`isHidden=False`。记录级 `approve`/`hasUnapprovedUpdate` 字段与 updates 条目不完全同步，以 updates 列表的 `approve/listed` 为准 | ✓ 已正常上架 |
| 7 | 插件签名（可选） | 未配置，非阻断 | secret 列表无 `JETBRAINS_CERTIFICATE_CHAIN` / `JETBRAINS_PRIVATE_KEY` / `JETBRAINS_PRIVATE_KEY_PASSWORD`；以未签名上传，Marketplace 接受，仅缺 verified vendor 标记 | ◐ 不阻断上架 |

### 3.1 已确认的事实

- **Marketplace 公开版本序列（API `/api/plugins/35396/updates`，2026-12-30 复查）**：2.59.0 `approve=true`、`listed=true`（12-30，下载 0）；2.57.1 为前一版（12-28 06:18 UTC，11 次下载）；2.50.1 不在公开列表。
- **插件记录状态**：`id=35396`，`xmlId=dev.repotory.jetbrains`，`name=Cinder Memory`，`isBlocked=False`、`isHidden=False`；记录级 `hasUnapprovedUpdate`/`approve` 字段与 updates 条目不同步，判定某版本是否可安装以 updates 列表的 `approve/listed` 为准。
- **VSCode 侧对照**：`publish-marketplace` job 的 if 仍要求 `vscode_changed == 'true'`（`release.yml` 1036 行）；近期 VSCode 源码无实质改动，故打包与上架一并 skipped，属预期门禁行为，不是故障。
- **断点 B 根因（已定位）**：两个 publish job 的 `if` 原先都没有 `!cancelled()`。GitHub 的跳过级联会沿依赖图把被 skip 的上游 job 状态传下去——`Package VS Code extension` 被 detect 门禁判 skipped 后，下游两个 publish job 即便 `create-release` success 也被一起挂起，0 steps、瞬间 skipped。这与 fill-sha256 在 v2.52.0–v2.55.0 踩过的坑相同（release.yml 1189–1200 注释已记载该模式）。修复：两个 publish job 的 if 改为 `if: ${{ !cancelled() && startsWith(...) && needs.create-release.result == 'success' && ... }}`，与 fill-sha256 / create-release 对齐。
- **后置校验使用数字插件 id `35396`**（`release.yml` 1164 行），slug 为 `dev.repotory.jetbrains`。

### 3.2 剩余待验证项

1. **下次 tag release 验证自动 job 放行**：代码已补上 `!cancelled()`，下一个正式 tag 触发时，确认 `Publish to JetBrains Marketplace`（以及有改动时的 VS Code 上架 job）不再被级联 skip、steps 正常执行。手动补发路径（`publish-jetbrains.yml`）不受此问题影响，已验证可上传。

### 3.3 本次实测（2026-12-30，run 52669800095）

- **动作**：`publish-jetbrains.yml` workflow_dispatch，`tag=v2.59.0`、`dry_run=false`。
- **结果**：版本一致性校验通过 → verifyPlugin（IC-242）success → `publishPlugin` BUILD SUCCESSFUL（4s），job success。
- **落地判定**：上传当时（03:20 UTC）记录 `hasUnapprovedUpdate=True`、2.59.0 尚不在公开 updates 列表，属 pending approval；当日复查 updates 列表，2.59.0 `approve=true`、`listed=true`，已正式上架（下载 0）。
- **token 状态**：env 段 `JETBRAINS_MARKETPLACE_TOKEN: ***` 非空；签名三 secret 为空（未签名上传，Marketplace 接受）。
- **后续观察**：新版本是否都能在审核后正常进入公开列表；手动补发路径已补后置三态校验（见 P0-3）。

## 四、修复步骤（按优先级）

### P0 — 先打通现有代码的触达通道，再谈新功能

1. **自动流水线 skip 断点（已修）**：根因是两个 publish job 的 `if` 缺 `!cancelled()`，被 skipped 的 VS Code 打包 job 沿依赖图级联挂起；已在 release.yml 两处补上，对齐 fill-sha256 / create-release。待下一个正式 tag 验证自动 job 正常放行。
2. **2.59.0 审核结果（已关闭）**：2.59.0 已 approved + listed，无需再盯；后续版本留意是否都能在审核后进入公开列表，若出现被拒再到作者后台看驳回理由。
3. **补发路径后置校验（已补）**：`publish-jetbrains.yml` 的 Build and publish 步骤在 `publishPlugin` 后追加了与 release.yml 1165–1178 一致的三态判断（listed / pending approval / not appear），以 updates 列表 + 记录 cdate 判定，避免 "job 绿了但没落地"。

### P1 — 上架后再考虑的增强

5. **签名（可选）**：配置三个签名 secret，拿到 verified vendor 标记；未配置不影响上架。
6. **VSCode 市场版本对齐**：当 VSCode 扩展有实质改动时，detect 门禁会判 changed；若只想推版本号，可手动触发一次 `publish-marketplace`。

### P2 — 渠道策略

7. JetBrains 端维持 thin client 最低维护，不追桌面端 UI 对齐；补丁应用器是其独有差异化能力，保留。
8. OpenIDEA / 新轻量编辑器挂观察清单：等 1.0、插件 API 脱离 Preview、第三方生态成规模后再评估；优先以标准 MCP server 被接入，不写原生面板。

## 五、OpenIDEA 是否值得发原生插件（2026-12-30 评估）

### 5.1 结论：现阶段不发原生插件，走标准 MCP 接入

**不投入 OpenIDEA WASM 原生插件**。当前边际成本≈0 的路径是把现有 Cinder MCP server（`cmd/mcp`）通过 OpenIDEA 本体的外部 MCP 面板登记（已实测，见 5.5），或由内嵌 agent（Claude Code / Codex / OpenCode，走 ACP）的标准 MCP 配置（`.mcp.json` / `.cursor/mcp.json` / `.vscode/mcp.json`）接入，复用已有 MCP 渠道，不新建第三套前端栈。

### 5.2 两条路径对照

| 路径 | 做什么 | 成本 | 当前判断 |
|---|---|---|---|
| **A. 标准 MCP 接入（推荐，已实测通过）** | 在 OpenIDEA 本体的外部 MCP 面板登记现有 `cinder-mcp`（stdio），让所有 agent 消费 Cinder 的记忆/知识/上下文工具；也可由内嵌 agent 的 `.mcp.json` / `.cursor/mcp.json` / `.vscode/mcp.json` 接入 | 边际成本≈0，复用现有 MCP server 与工具面 | **采用**；本机 0.1.63 实测：本体原生支持外部 stdio MCP，测试连接列出 26 个工具（见 5.5） |
| **B. WASM 原生插件（暂缓）** | 写一个 WASM 组件（Rust/Python/Go via componentize），用 WIT `plugin` world 贡献工具窗口/命令，或通过 `mcpTools`/`mcp-provider.call` 把工具挂到 IDE 内置 MCP server | 第三套独立技术栈（非 TS webview、非 Kotlin Swing）；要学 WIT API、跟 Preview 演进；插件市场导流价值低 | **暂缓**，挂观察清单 |

### 5.3 不做原生插件的理由（事实）

- **版本与 API 不成熟**：0.1.64，插件 API 仍 Preview，WIT 版本已从 1.4 到 1.26.0，演进快、有 breaking change 风险；733 open issues 反映成熟度不足。
- **技术栈不可复用**：WASM 组件模型与现有 VS Code（TS webview）、JetBrains（Kotlin Swing）互不通用，等于再维护一套客户端。
- **渠道盘子早期**：star 多为关注/尝鲜，缺真实装机与留存数据；市场第三方内容以主题、图标、语言示例为主。
- **Cinder 价值主要由 MCP tools 承载**，内嵌面板是 thin client；OpenIDEA 用户先用 MCP 拿到核心能力即可，面板跟随其他 IDE 渠道节奏。

### 5.4 重启原生插件的触发信号（6–12 个月复核）

- 版本进入 1.0，插件 API 脱离 Preview 且连续若干版本无 breaking change；
- 插件市场出现成规模第三方插件、真实装机/DAU 与 Java 企业项目案例；
- WASM 工具链有稳定 SDK，且能复用现有客户端/内核逻辑；
- OpenIDEA 在 Java/后端群体形成稳定留存（届时可考虑把 JetBrains 端策略平移或替换过去）。

### 5.5 本机实测记录（OpenIDEA 0.1.63，2026-12-30）

**结论：路径 A 可行，OpenIDEA 本体原生支持外部 stdio MCP server，无需写原生插件。**

- **入口**：设置 › 智能体 › MCP › 外部服务器；分「已安装」「注册表」两个视图，配置范围可切换全局 / 此项目。
- **持久化三层**（与官方文档一致）：全局写 `~/Library/Application Support/ai.l0ng.openidea/settings.toml`；项目写 `.openidea/settings.toml`（外部写入的项目服务器在批准启用前保持关闭）；会话级 `/mcp` 开关。
- **自动发现**：面板会从 `~/.claude.json`、`~/.codex/config.toml`、`~/.cursor/mcp.json`、`~/.gemini/settings.json`、`~/.jetbrains/mcp/mcp.json`、`.mcp.json`、`.vscode/mcp.json`、`~/.copilot/mcp-config.json` 等读取，未导入的列在「从 Agent 配置检测到」分组，可一键「导入到全局 / 项目」。
- **实测结果**：把检测到的 `repotory`（来源 Claude Code，`~/.claude.json`，命令 `repotory-mcp`，stdio）导入全局后点「测试连接」，**45 ms 返回 26 个工具**，serverInfo `repotory-mcp v2.6.0`；工具含 `repotory_context`、`repotory_ask`、`repotory_notes_search`、`repotory_wiki_search`、`repotory_projects_list`、`repotory_scan` 等，与命令行冒烟一致。
- **持久化格式**（全局 `settings.toml`，紧凑 TOML 表）：

  ```toml
  [agents]
  mcpServers = { repotory = { command = "repotory-mcp", enabled = true, transport = "stdio" } }
  ```

- **本机别名现状**：`/usr/local/bin/repotory-mcp` 是指向 `cinder-mcp` 的符号链接，二者同一二进制；serverInfo 名与工具前缀仍为 `repotory_*`（实现层标识保留，见产品记忆约定）。接入侧无需区分，走 `repotory-mcp` 或 `cinder-mcp` 均可。
- **遗留待清理**：本机个人 IDE 工作区的三份未跟踪 MCP 样例（`.mcp.json`、`.cursor/mcp.json`、`.vscode/mcp.json`）命令仍写旧 `repotory-mcp` / `build/bin/repotory-mcp` 路径；当前因符号别名可用，后续品牌收尾时一并改为主名 `cinder-mcp`。它们不进 git，不影响交付物。

## 附录：关键代码与配置位置

- 版本同步：`scripts/bump-version.sh`；漂移门禁：`scripts/check-version-drift.mjs`；版本 SSOT：`wails.json`。
- 发布工作流：`.github/workflows/release.yml`（`publish-jetbrains-marketplace` 1093 行；`publish-marketplace` VSCode 1032 行；`detect-ide-changes` 113 行）。
- 手动补发：`.github/workflows/publish-jetbrains.yml`（`workflow_dispatch`，输入 tag / dry_run）。
- Gradle 发布配置：`ide/jetbrains/build.gradle.kts`（`publishing.token` 126 行；签名 134–145 行；验证底线 116 行）。
- 两端源码对应：`ide/vscode/src/*` ↔ `ide/jetbrains/src/main/kotlin/dev/repotory/jetbrains/*`。
