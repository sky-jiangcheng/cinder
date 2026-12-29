# ADR-0092：桌面导入外部 Skill 包（S1 导入与装载，零执行权限）

- **状态**：Accepted（2026-12-29）
- **日期**：2026-12-29
- **关联**：[2026-12-29 Skill 导入路线图](../product/2026-12-29-skill-import-roadmap.md)、ADR-0079（代码读取工具边界）、ADR-0049（标识层冻结）、ADR-0090（设置页 7 项结构）

## 背景

要把 `codex-security-review` 这类标准 Agent Skill 包（`SKILL.md` frontmatter + 正文 + 相对路径的 `scripts/`、`references/`）导入 Cinder，由 Cinder 自己按包内方法论运行，而不是导入后分发给其他 Agent。路线图把这件事拆成 S1（导入与装载）、S2（受限脚本与用户确认闸门）、S3（受控 git 更新与编排）。S1 必须先落地且**零执行权限**：能安全解包、能列出文件、能按需读参考、能把方法论注入对话台，但绝不运行包内脚本、绝不碰业务工作树。

## 决策

1. **元数据在 SQLite，资产在磁盘**：schema v36 新增 `skills(name PK, description, version, sha256, enabled, created_at, updated_at)`；资产解包到 `<dataDir>/skills/<name>/`。数据目录沿用冻结标识 `repotory`（ADR-0049），不新造 `Cinder` 目录，避免迁移用户数据。重复导入按 name 升级，保留 `enabled` 与 `created_at`。
2. **解包边界在 Go 服务层**：桌面通过注入的 `Picker`（延续 `WithEmitter` / `WithOpener` 的依赖注入，`internal/app` 不 import Wails runtime）调用 `runtime.OpenFileDialog` 选 zip。拒绝绝对路径、`..`、反斜杠、符号链接、多顶层目录、非白名单后缀（`.md/.py/.json/.yaml/.csv/.html/.txt`）、文件数 >300、压缩 >20 MiB / 解压 >50 MiB；`SKILL.md` frontmatter 的 `name` 必须与顶层目录一致，记录整包 SHA256；先解到暂存目录再原子替换，升级失败回滚旧包。
3. **绑定与权限面**：`ImportSkillZip` / `ListSkills` / `ToggleSkill` / `UninstallSkill` 四条绑定均为 1–3 行委托 `internal/service`，在 `surface.go` 登记为 `SurfaceDesktopOnly`（导入是人工决定，S1 不提供脚本执行）。**不新增 MCP 工具、不涨 `CoreVersion`**。
4. **渐进注入**：`evidenceMessagesWithPrefetch` 常驻已启用包的 `name + description` 目录（不把几百行 SKILL.md 塞进每次 prompt）；仅当对话台「选用技能」chip 选中某包时，才把该包 `SKILL.md` 注入 system 消息，并把其中的相对 markdown 链接改写为「包内路径 + 用 `skill_read_file` 读取」的说明。选中态随 `StartAskStream` / `/api/ai/ask-stream` 的 `skill_name` 传入，不由服务端记忆全局状态。
5. **读文件工具只进服务内部**：`skill_list_files` / `skill_read_file` 注册在 `aitools.Registry`（限包根目录内、单文件 ≤256 KiB、仅已启用包），不进 MCP 工具面（ADR-0079）。设置入口放在「设置 → 记忆与集成」，保持 ADR-0090 的 7 项结构不膨胀。

## 后果

- 正向：导入可追溯、可升级、可卸载；对话台能按选中技能的方法论问答并按需读 `references/`，无脚本执行风险。
- 代价：schema 从 v35 升到 v36，旧版运行中的桌面需重启以应用迁移；资产目录在用户数据盘上，卸载会删除该包文件。
- 明确不做：S2 的 `skill_run_script` / 确认闸门、S3 的受控 git 更新与报告落盘，均待真实 zip 到手后按路线图逐项 opt-in，禁止 `reset --hard` / `clean -fd` 与审查期改业务源码。
