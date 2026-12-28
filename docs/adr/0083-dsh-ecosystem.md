# ADR-0083：DSH（DeepSeek Harness）生态接入与 agentinit 的 DSH 注册

- **状态**：Accepted（2026-12-15）
- **日期**：2026-12-15
- **关联**：ADR-0066（SessionStart/End hook）、ADR-0043（指令块）、ADR-0058（单写者）、dsh-plugin-repotory/README（插件与 headless 服务）

## 背景

Cinder 的 agent 生态有五条接入线：项目指令块（AGENTS.md 受管块）、会话导入（importers/agents）、MCP server 注册（agentinit）、DSH 工具插件（dsh-plugin-repotory + headless server）、Claude 专用 hook。DSH 在其中两条已有代码：会话导入（parseDSH）与插件本体，但 agentinit 不认识 DSH——桌面"连接 AI 客户端"的清单里没有它，MCP 注册面从未覆盖。

DSH 与其余四个客户端的根本差异：**它没有 MCP 配置文件**。它的扩展点是 cordis 插件体系——`~/.dsh/profiles/<profile>/cordis.patch.yml` 是官方声明的用户编辑层（"Edit cordis.patch.yml, not this file"），插件通过 `insert` 条目以绝对路径加载 TypeScript 入口，原生无构建。

## 决策

1. **注册面 = cordis.patch.yml 的 insert 条目**，而不是发明新配置。agentinit 的 DSH 分支对每个 profile（`~/.dsh/profiles/<name>/`，以 cordis.yml 为 profile 根标志）追加：

   ```yaml
   - insert:
     - id: repotory
       name: '<插件目录>/src/index.ts'
   ```

2. **合并是文本级追加，不是 YAML round-trip**。patch 文件是用户手编文档，可能带注释与 `!!js` 表达式，解析重写会静默丢弃两者。幂等键是字面 `id: repotory`：已存在即 unchanged——用户手工指向别的路径的条目是他们的，不去搬动。
3. **插件本体复用 dsh-plugin-repotory 仓库版，零逻辑复制**。agentinit 不生成内联插件（生成的无依赖模块解析不了 `@deepseek-ai/dsh-tools`，且与仓库版构成第三份实现）。插件目录来源：`Options.DSHPluginDir` → `REPOTORY_DSH_PLUGIN_DIR` 环境变量；两者皆空且确有 profile 待注册时报 failed-with-guidance（全部已注册时报 unchanged，不因未配置路径而失败）。
4. **服务生命周期沿用插件既有的自启契约**：`REPOTORY_SERVER_BIN` 指向 `cinder-server`（headless，127.0.0.1 默认 18765）时插件 spawn 并托管；GUI 启动的 DSH 靠 `launchctl setenv` 继承该变量。顺手修复插件 spawn 参数 bug（曾传 `server` 位置参数使 Go flag 停止解析，`--port` 被静默丢弃）。
5. **unregister 只删自己格式的块**（注释头 + `"- insert:"` 且后两行内含 `id: repotory`），其余内容逐字节保留；手工安装的条目报告为未触碰。

## 验证（2026-12-15 本机全链路）

- headless server 三端点冒烟通过（health / search / ai_context）。
- `cinder-capture --agent dsh --cwd <项目>` 对真实 DSH 会话成功产出 handoff note 290（经 ADR-0058 writer 转发）——parseDSH 首次用真实成功会话验证，"written against the event schema" 的保留意见已撤销。
- agentinit 注册/幂等/注销/无路径指导四组测试钉住文本级契约。

## 后果

- 桌面"连接 AI 客户端"自动多出 DSH 选项（清单由 `AllClients` 下发）；CLI `init/unregister` 同步生效。
- DSH 拿到三个模型可见工具（ai_context / repo_overview / search）+ AGENTS.md 记忆层指引；会话捕获双端闭环。
- 代价：DSH 注册比 MCP 客户端多一个外部依赖（插件目录路径）；未配置时表现为明确失败而非静默跳过，符合"注册不猜测"的原则。

## 补注（2026-12-28）：随桌面安装包分发，消除外部路径依赖

上面的"代价"已由 `scripts/stage-dsh-bundle.sh` 收口，注册原则（不猜测、不覆盖显式配置）不变：

- **分发**：`release.yml` 在三平台打包阶段把 `dsh-plugin-repotory/src/index.ts`、`package.json`、`cordis.yml` 和 `cinder-server` 随桌面产物一起发出。macOS 放 `Contents/Resources/dsh-plugin-repotory` + `Contents/MacOS/cinder-server`（后者由 `sign-macos.sh` 随包签名，避免 `codesign --deep --strict` 因 Resources 下的未签名 Mach-O 失败）；Linux/Windows 放可执行文件同级的 `dsh-plugin-repotory/` 与 `cinder-server[.exe]`。
- **发现**：`agentinit.resolveDSHPluginDir` 优先级保持 `Options.DSHPluginDir` → `REPOTORY_DSH_PLUGIN_DIR` → 就近已验证目录（新增 macOS `.app/Contents/Resources` 布局）。已安装桌面用户无需 checkout 或环境变量，点一次「连接 AI 客户端」即可注册。
- **服务自启**：`dsh-plugin-repotory/src/index.ts` 在未设 `REPOTORY_SERVER_BIN` 时按自身入口位置自动定位随包 `cinder-server`，沿用 `ADR-0058` 单写者契约；显式环境变量仍优先。
- **未变**：`cordis.patch.yml` 仍是文本级追加、幂等键仍是 `id: repotory`；已手工注册的路径不会被自动发现覆盖。
