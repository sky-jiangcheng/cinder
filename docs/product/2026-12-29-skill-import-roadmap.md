# Cinder 桌面导入外部 zip Skill 并由 Cinder 自执行 —— 分阶段路线图

> 状态：S1 已落地（2026-12-29，ADR-0092）；S2 全部 #7~#10 已落地（2026-12-29，ADR-0093 / ADR-0094）；S3 全部 #11~#13 已落地（2026-12-29，ADR-0095）；S4 已落地（ADR-0096）；S5 已落地（ADR-0097）；S6 已落地（2026-12-29，ADR-0098）
> 范围：仅 Cinder 仓库。目标是把 `codex-security-review` 这类标准 Agent Skills 包（`SKILL.md` 的 YAML frontmatter + 正文 + 相对路径的 `scripts/`、`references/`）导入桌面，在 Cinder 对话台内跑通「读清单 → 用户确认 → 审查 → 报告」。
> 方向决策：由 **Cinder 自己运行**导入的 Skill，而不是导入后分发给其他 Agent 运行。

## 贯穿边界

- 新增工具全部**服务内部注册，不进 MCP 面**（延续 ADR-0079 的代码读取工具边界）。
- frontmatter 里的 `allowed-tools` 只是写给模型的说明，**不是沙箱**；权限全部在 Go binding 层强制。
- 解包 / 脚本执行 / git 更新 / 报告写盘四件事**各自独立 opt-in**，不与「导入成功」绑定。
- 不碰用户业务工作树：禁止 `reset --hard` / `clean -fd`；审查期间不改业务源码。

---

## S1 · 导入与装载（零执行权限）✅ 已落地（2026-12-29，ADR-0092）

| # | Todo | 验收标准 |
|---|---|---|
| 1 | `internal/db/skills.go` 元数据表 + `~/Library/Application Support/Cinder/skills/<name>/` 资产目录 | SQLite 只存元数据，文件不进库，延续现有分层 |
| 2 | Wails `runtime.OpenFileDialog` 选 zip + 安全解包：防 zip-slip（绝对路径 / `..` / 符号链接）、文件数与解压体积上限、后缀白名单（`.md/.py/.json/.yaml/.csv/.html/.txt`，禁 `.sh/.exe/.dylib`）、frontmatter `name` 与顶层目录一致、记录 SHA256 | 恶意/畸形 zip 被拒且有明确报错，导入可追溯可升级 |
| 3 | `ImportSkillZip` / `ListSkills` / `ToggleSkill` / `UninstallSkill` Wails 绑定（1–3 行委托 `internal/service`） | 导入、启停、卸载闭环 |
| 4 | 设置页「记忆与集成」下新增「技能包」区块（保持 ADR-0090 的 7 项结构不膨胀） | 可见已导入包、版本、启用状态、卸载入口 |
| 5 | 对话台「选用技能」chip + `evidenceMessagesWithPrefetch` 渐进注入（`name + description` 常驻，选中才注入 `SKILL.md`，相对链接改写为包内路径说明） | 不把几百行清单常驻 prompt，符合目标 skill「按需加载参考、不无差别加载」的要求 |
| 6 | 服务内部工具 `skill_list_files` / `skill_read_file`（限包根目录内、大小封顶、越界拒绝） | 能按需读 `references/*.md`，**无任何脚本执行** |

**S1 完成态**：导入这份 zip 后，Cinder 能列出 `SKILL.md`、`scripts/`、`references/`；对话台选中后能按它的方法论问答、按需读参考文档；零执行风险。

**落地记录（2026-12-29）**：schema v36 `skills` 表 + `<dataDir>/skills/<name>/`（冻结标识 `repotory` 目录，不新造 `Cinder` 目录）；`Picker` 注入延续 `WithEmitter` / `WithOpener`，`internal/app` 不 import Wails runtime；四条绑定全部 `SurfaceDesktopOnly`，无 MCP 工具与 `CoreVersion` 变更；`skill_list_files` / `skill_read_file` 仅服务内部注册。验证：`go test ./...`、前端 85 文件 675 例 + build + lint、8 个门禁脚本全绿。

---

## S2 · 受限脚本 + 用户确认闸门 ✅ 已落地（2026-12-29，ADR-0093 / ADR-0094）

| # | Todo | 验收标准 |
|---|---|---|
| 7 ✅ | `skill_run_script`：默认关闭、逐 skill opt-in；`exec.Command` 直调 `python3` + 脚本绝对路径 + 参数切片（不经 shell）、cwd 锁在 skill 根、超时与输出上限、最小环境变量（**不继承 AI API Key**）、审计日志 | `python scripts/branch_plan.py --project pay` 能真实跑出项目行与工作簿 SHA256 |
| 8 ✅ | `ConfirmSkillPlan` UI 审批卡：项目 / 仓库路径 / 清单分支 vs 实际分支差异 / 拟审分支 / 是否拉取 / 工作区状态 / 保存方式；未确认前只许只读清单脚本，禁止 git 与源码审查 | 对应该 SKILL 第一节「不可跳过的用户确认」硬要求；交互语言与现有审批闸门同构 |
| 9 ✅ | Cinder 生成 `manifest.json`（工作簿路径与哈希、确认摘要、来源 URL、批准分支、完整提交 SHA、拉取结果、工作区补丁哈希） | 不依赖模型手写，版本可追溯 |
| 10 ✅ | 报告落盘白名单（`index.html / findings.json / coverage.csv / manifest.json`），时间戳独立目录不覆盖历史，敏感值脱敏；机器明细与 HTML 同源 | 对应 SKILL 第六节结束条件 |

**#7 落地记录（2026-12-29）**：真实 `codex-security-review.zip` 实测直接导入（扁平根 + `__MACOSX` 兼容）；schema v37 `skills.allow_scripts` 默认关、导入/升级不覆盖，`skill_runs` 记录每次执行；`SkillRunScript` 仅 `scripts/*.py`、无 shell、不继承 API Key、60s 超时；设置页「记忆与集成 → 技能包」提供授权开关、文件浏览、运行面板与审计列表。实测授权后 `branch_plan.py --workbook … --workspace … --project pay` 输出项目行、`workbook_sha256` 与分支差异，未授权时拒绝。

**#8~#10 落地记录（2026-12-29）**：schema v38 `skill_plans` 存 `branch_plan.py` 原始输出与一次性人工决定；服务层在最新审批卡 `approved` 前锁定除 `branch_plan.py` 外的全部包内脚本。设置页提供审批卡（分支差异显式确认、拟审分支、是否拉取、工作区状态、保存方式、确认摘要）与报告生成面板。`SkillWriteReport` 从已批准卡派生 `manifest.json`，仅写四个白名单文件到时间戳独立目录，脱敏敏感值，HTML 与 `findings.json` 同源。真实 zip 端到端实测通过。受控 git 事实采集与更新仍属 S3，当前缺失的仓库级动态事实在 manifest 中标 `unknown` 且 `repo_facts_complete=false`。

---

## S3 · 受控 git 更新与编排 ✅ 已落地（2026-12-29，ADR-0095）

| # | Todo | 验收标准 |
|---|---|---|
| 11 ✅ | `internal/core/git` Provider 增受控 `Fetch / Checkout`，默认关闭；只拉确认过的分支、保留本地修改、失败标阻塞不回退 master/main | 守住目标 SKILL 自身红线 |
| 12 ✅ | 跨仓库审查进度（覆盖矩阵 / `coverage.csv` 可视化）与中断恢复 | 大范围可分批，但每批保留总进度 |
| 13 ✅ | 审查报告可选接入收件箱待处理项 | 与现有收件箱体系衔接，不复制写入逻辑 |

**S3 落地记录（2026-12-29）**：schema v39 `skill_plan_repos`（每仓库当前进度：审查状态 / 更新状态 / 提交 / 备注）与 `skill_git_updates`（每次受控 git 操作审计）；配置键 `skill_git_updates` 默认 `"0"`，仅 `"1"` 开启，且仅允许审批卡中该仓库的 `approved_branch`。`ControlledFetch` 只拉 `origin` 单分支到 `refs/remotes/origin/<branch>`，`ControlledCheckout` 遇脏工作区硬拒绝，全程无 `reset --hard` / `clean` / `-f`、失败不回退 master/main 并标 `blocked`。`SkillWriteReport` 在存在进度行时从 `skill_plan_repos` 唯一派生 `coverage.csv`（CSV 公式转义）与 HTML 覆盖矩阵；`SkillResumePlan` 输出剩余与阻塞仓库。`SkillSendReportToInbox` 复用 `CreateTodo` / `HasTodoWithTitle` 写入收件箱。新增八条桌面专属绑定，MCP 面与 `CoreVersion` 不变；真实本地 git 仓库与服务层端到端测试通过。

---

## S4 · 技能管理台与闲置清理 ✅ 已落地（2026-12-29，ADR-0096）

| # | 目标 | 验收 |
|---|---|---|
| 14 ✅ | 设置页表单与按钮可用性重排（带标签网格、路径选择、危险操作确认、审批区可折叠） | 所有路径可浏览选择，无挤成一行的小输入框 |
| 15 ✅ | 技能列表展示与维护（状态、上次使用、搜索筛选、全选、批量启停/撤销脚本/清理） | 多包维护无需逐个重复点击 |
| 16 ✅ | 可选定时闲置清理（默认关、闲置天数、周期、仅停用、白名单、预览、回收站与审计） | 误清理可从 `skills-trash` 恢复，自动清理永不隐式开启 |

---

## S5 · 独立设置 Tab 与对话台技能入口 ✅ 已落地（2026-12-29，ADR-0097）

| # | 目标 | 验收 |
|---|---|---|
| 17 ✅ | 技能管理从「记忆与集成」拆出为独立设置 Tab | 设置导航里有自己的位置，维护不再依赖记忆 Tab 的滚动位置 |
| 18 ✅ | 对话输入框提供可发现的技能选择入口 | 输入框内可见可点，已选包名显示在按钮上，选中包随提问提交 |

**S5 落地记录（2026-12-29）**：新增 TabKey `skills`（位于「记忆与集成」与「模型与检索」之间），`SkillsSection` 更名 `SkillsTab` 并从 `.settings-group` 提升为顶层 `.settings-section` 卡片（删去与 Tab 导航项重复的分组标题），「记忆与集成」不再渲染技能区块；后端绑定、MCP 工具面、`CoreVersion` 与 schema 均不变。对话台新增 `SkillPicker`：触发按钮置于输入框内、发送按钮左侧，点击展开固定定位面板（已启用包 + 描述 + 脚本授权徽标 + 跳转设置入口），旧页脚 chip 组与样式删除，选中包名随 `skill_name` 提交。另修受限脚本执行的 Windows 编码问题：子进程环境增 `PYTHONIOENCODING=utf-8` / `PYTHONUTF8=1`，消除 cp1252 代码页下中文输出的 `UnicodeEncodeError`（`windows-latest` CI 判红根因）。

---

## S6 · 对话台技能工作区、报告生成与上下文压缩 ✅ 已落地（2026-12-29，ADR-0098）

| # | 目标 | 验收 |
|---|---|---|
| 19 ✅ | 信息压缩能力：技能工作区（写/读/列）+ `skill_read_file` 行窗口 + 工具结果自动压缩 | 长材料沉淀为工作区文件，单结果 >12 KiB 压成头尾、累计 >48 KiB 收紧旧结果，`MaxRounds` 8→12 |
| 20 ✅ | 文件生成能力：`skill_write_file` 与 `skill_write_report`（复用 `SkillWriteReport` 白名单/脱敏/服务端 manifest），`skill_prepare_plan` 在对话里建 pending 审批卡 | 报告四文件真实落盘到 `<dataDir>/skill-reports/…`，审批卡未批准时拒绝；产物随 `done` 载荷透传到对话台展示 |
| 21 ✅ | 提示词与 UI：`skillBodyBlock` / `toolHeader` 注入文件沉淀指引；对话台「生成文件」区与技能工具过程行名称 | 选中技能后模型知道用文件承载压缩信息与报告，回答下方可见生成文件路径 |

**S6 落地记录（2026-12-29）**：新增 `<dataDir>/skill-workspaces/<skill>/`（路径拒绝 `..`/盘符、文本扩展名白名单、单文件 256 KiB、工作区 8 MiB / 200 文件、原子写、卸载清理）与 `skill_write_file` / `skill_read_workspace_file` / `skill_list_workspace_files`；`skill_prepare_plan` 复用 `SkillPreparePlan` 建 pending 卡但不批准；`skill_write_report` 复用 `SkillWriteReport` 且要求最新审批卡为 `approved`。`aitools` 循环新增 `MaxToolResultBytes=12 KiB` 头尾压缩与 `MaxToolContextBytes=48 KiB` 旧结果收缩，`MaxRounds=12`，golden 夹具重生成。`EvidenceAnswer.Artifacts` 随 Wails 事件与 HTTP SSE `done` 透传，对话台新增 `ArtifactsList` 与技能工具名 i18n；schema、绑定、MCP 工具面与 `CoreVersion` 不变。

---

## S7 · 声明式能力清单与通用审批/进度模型（进行中，ADR-0099）

> 背景：S1~S6 围绕 `codex-security-review` 单包落地，把 `branch_plan.py` 入口、xlsx 工作簿、仓库×分支、fetch/checkout、四件套报告等示例语义写进了通用后端骨架。本阶段把通用机制与单包业务语义分层，避免第二个不同形态的 skill 只能再加一层同名约定。详见 [ADR-0099](../adr/0099-declarative-skill-manifest-and-generic-approval-model.md)。

| # | 目标 | 验收 | 状态 |
|---|---|---|---|
| 22 | frontmatter `cinder` 声明解析（gate 入口/入参/计划字段、external、进度标签与阶段、报告白名单），缺省退化为无闸门 + 默认值 | 声明可解析、缺省安全、非法 JSON 报错；单测覆盖 | ✅ P1 |
| 23 | schema v41 通用三表：`skill_approvals` / `skill_approval_items` / `skill_external_audits`，旧 v38/v39 表保留不 DROP、无行回填 | 迁移幂等、旧测试不破坏 | ✅ P1 |
| 24 | 服务层接线：闸门识别与入口脚本由 manifest 驱动，Prepare/Confirm/进度/审计/报告切新表；清理旧表函数与旧方法 | 旧夹具升级到 cinder 声明，新表闭环，go test 绿 | ✅ P1/P2-a/P2-b/P3-2 |
| 25 | 前端表单/进度/报告面板、类型、endpoints、i18n、模型提示词去示例词，按声明渲染 | 前端 test/build/lint 绿，文案不再出现 `branch_plan.py`/分支清单专用词 | ◐ P3-1 文案/提示词/注释中性化；P3-2 后端类型/方法名/JSON 字段通用化，前端 types/endpoints/面板契约同步。剩余：表单仍按当前包固定三输入收集，进度/报告未读 manifest `progress`/`report.files` 声明，PlanRepo/PlanData 仍是样本 plan_json 过渡类型 |
| 26 | 门禁全绿 + 真实 `codex-security-review` 包端到端回归 | 后端/前端/脚本门禁通过，真实包闭环可跑 | ✅ P4 |

**P1 落地记录（2026-12-29）**：新增 `internal/service/skill_manifest.go` 解析 frontmatter 内联 JSON 声明（标准库 JSON，不引 YAML），`SkillManifest` 提供 `HasGate/EntryScript/ReportFiles/Stages/ItemLabel` 默认值；新增 `internal/db/skill_approvals.go` 通用三表 record 与 CRUD，迁移登记 v41；`internal/service/skill_approvals.go` 落通用审批方法骨架（`PrepareSkillApproval/ListSkillApprovals/ConfirmSkillApproval/hasApprovedApproval/latestApprovedApproval`），**暂未接线**。旧 v38/v39 表、旧 service 方法与旧闸门判定保留，行为不变。

**P2-a 落地记录（2026-12-29）**：闸门识别由 `skillHasBranchPlan` 改为读 manifest `HasGate()`；`SkillPreparePlan` 的入口脚本取 `manifest.EntryScript()`；工具/提示词描述去掉 `branch_plan.py` 示例词；测试夹具补 `cinder` 声明，golden 快照 `tool_loop_golden.json` 同步。后端 build/vet/test 绿。

**P2-b 落地记录（2026-12-29）**：db 层旧三表函数整块切到 v41 通用表——审批卡落 `skill_approvals`、进度项落 `skill_approval_items`、外部审计落 `skill_external_audits`；`internal/db/skills_plans.go` / `skill_plan_repos.go` 旧函数实现改为调用新 CRUD，字段经适配层往返：`Project←Title`，`Workbook/WorkbookSHA256` 从 `PlanJSON` 解析回填，`Repo←ItemKey`，`ReviewStatus←Status`，`Note←Detail`，`UpdateStatus/UpdateDetail/CommitSHA←PayloadJSON`（payload 合并、空值不清旧值），`Branch←Target`，审计 `Provider="git"`。旧 v38/v39 表 DDL 保留不 DROP、无行回填。旧 DTO 类型与 service/binding 方法名本轮过渡保留（JSON 字段名未变，前端 types 不破）；service 内样本语义（repositories/branches/approved_branch）与方法名/DTO 字段通用化、前端同步并入 P3。后端 `go build/vet/test` 与 docs-mirror / i18n-keys / skill-package 门禁绿。

**P3-1 落地记录（2026-12-29）**：面向用户与模型的示例词清除——`skill_prepare_plan` / `skill_write_report` 工具描述与入参描述去掉 branch workbook / per-repo / plan card 等样本措辞；`surface.go` 绑定能力描述中性化；bindings / types / endpoints / 面板注释去 branch-plan、per-repository 字样；service 错误信息改 "gate result / work item" 中性表述；中英 i18n 文案（标题、工作项/目标项/实际项/确认项、受控外部更新、执行进度等）同步中性化，key 名保留待 P3-2 重命名。`tool_loop_golden.json` 按新工具描述重生成。后端 build/vet/test、前端 tsc + 688 例、i18n-keys/interpolation、docs-mirror、skill-package 门禁绿。剩余 P3-2：后端 DTO 类型/binding 方法名/JSON 字段换通用名，面板按 plan_json 不透明数据渲染，去样本语义硬校验。

**P3-2 落地记录（2026-12-29）**：后端 DTO 与对外契约整块换通用名。db 层删除旧 DTO 与旧适配函数（`SkillPlanRecord/SkillRepoProgress/SkillGitUpdateRecord` 及其 CRUD），service 直接用新 record `SkillApprovalRecord/SkillApprovalItem/SkillExternalAudit`；审批主流程切 `PrepareSkillApproval/ListSkillApprovals/ConfirmSkillApproval`，decision 为通用 JSON 透传，去掉旧的 branches/ack_differences/summary/save_mode 强制校验；报告 `SkillWriteReport` 的 manifest 改为 approval_id/plan_snapshot/plan_sha256/decision/progress，HTML 进度表渲染通用 item_key/status/detail，coverage.csv 列名通用化；进度/审计/受控更新/resume 全部切通用 record 与方法名。`surface.go` 两处方法名集合（能力描述表 + 可调用白名单）同步；前端 `types.ts` / `endpoints.ts` / 面板契约与两个测试 mock 同步。一处行为修正：`hasApprovedApproval` 改为取最新一条卡判定其 status（旧批准卡不能覆盖更新的待决/拒绝卡）。过渡保留：前端表单仍按当前包固定三输入收集，进度/报告未读 manifest `progress`/`report.files` 声明，`PlanRepo/PlanData` 仍是样本 plan_json 形状；后端 `planItemKeys/gitApprovedTarget` 仍从 plan_json 的 `repositories[]` 与 decision 的 `branches`（兼容 `targets`）读取，待第二个不同形态样本出现后以 manifest 声明的路径替换。验证：后端 `go build/vet/test`、前端 tsc + 88 文件 688 例 + vite build、全部脚本门禁（i18n-keys/interpolation、docs-mirror、skill-package、packaging-manifests、version-drift、brand/brand-copy、agent-init-contract）绿；`tool_loop_golden.json` 随工具描述变更再次重生成。

**P4 落地记录（2026-12-29）**：真实 `codex-security-review` 包端到端回归。门禁基线：后端 `go build/vet/test`（service 包含真实脚本实跑）、前端 88 文件 688 例 + vite build + eslint、全部脚本门禁（i18n-keys/interpolation、docs-mirror、skill-package、packaging-manifests、version-drift、brand/brand-copy、agent-init-contract）全绿。新增 `internal/service/skill_real_package_e2e_test.go`，真实 `branch_plan.py` 快照入 `internal/service/testdata/`（与本地已装包逐字一致），在服务层跑通两条路径：① **无声明退化**——老包缺 `cinder` 键时 manifest 为空、`HasGate()=false`，`PrepareSkillApproval` 拒绝合成闸门；脚本授权后经通用脚本通道（python3、`--key value`、cwd 锁包根、最小环境、60s 超时）实跑真实脚本，输出 `status/network_accessed/repositories` 契约完整；② **补声明完整闸门**——注入 ADR-0099 示例声明后，Prepare 出 pending 卡并锁定入口外脚本、Confirm 批准后解锁、进度项落 `skill_approval_items`、报告落四件套且敏感值脱敏，manifest 含 `approval_id/plan_snapshot/plan_sha256`。本地已装包 `SKILL.md` 补入同一份 `cinder` 声明（manifest 实时读文件，无需重启即生效）；该声明需随源 zip 固化，否则下次重新导入会被旧包覆盖。过渡保留项不变：前端表单固定三输入、进度/报告未读 manifest `progress`/`report.files` 声明、`PlanRepo/PlanData` 样本 plan_json 形状，后端 `planItemKeys/gitApprovedTarget` 仍读 `repositories[]` 与 decision `branches`（兼容 `targets`），待第二个不同形态样本出现后替换。

**P5 落地记录（2026-12-29）**：自动探测本机其他 agent 已安装的 skill 包并供勾选安装。扫描路径表内置 claude/codex/workbuddy/dsh/opencode/cursor/trae/qoder 各自 `~/.<agent>/skills`，只读扫顶层含 `SKILL.md` 的包，不递归 plugin/marketplace 嵌套目录；按 frontmatter `name` 解析，排除 Cinder/Warden 自身的 `repotory` 包，同名多来源取首个并去重。新增 `internal/service/skill_discovery.go`：`DiscoverLocalSkills()`（只读，标注已安装）与 `InstallLocalSkill(sourcePath)`（复制进 Cinder 自己的 skills 目录，与 zip 模型一致，脱离源目录、不改动源文件）。抽取 `installSkillPackage` 共用落库核心，zip 入口与目录入口复用同一套安全校验：扩展名白名单、文件数/解压体积上限、路径越界与符号链接/特殊文件拒绝；脚本默认关闭（`allow_scripts=0`），不执行第三方脚本；同名已安装包拒绝覆盖。溯源：`skills` 表新增 `source`（agent 标识）/ `source_path`（本地源目录）两列，schema v42 `EnsureSkillsSource` 防御性 ALTER，`ExpectedSchemaVersion` 同步 42。绑定层仅桌面专属：`ListLocalSkills`（只读，不入 `bindingWrites`）、`InstallLocalSkill`（写入，入 `bindingWrites`）；不新增 MCP 工具、`CoreVersion` 不变。前端设置页新增"发现本机已安装的技能"折叠区，手动触发扫描（不随打开页面自动扫 HOME），候选展示名称/版本/来源/描述，已安装置灰并禁用安装；中英 i18n 补齐。验证：后端 `go build/vet/test`、前端 tsc + 88 文件 689 例 + vite build + eslint、全部脚本门禁（i18n-keys/interpolation、docs-mirror、skill-package、packaging-manifests、version-drift、brand/brand-copy、agent-init-contract）绿。

---

- 本规划只记录 Cinder 侧改动；其他项目自身的体验改进各自归其仓库，不在此互相夹带。
- 每阶段完成后按 Cinder 既有约定补 ADR 与中英 i18n / 门禁验证；阶段开始以真实 zip 到手与 S1 验收为前提。
