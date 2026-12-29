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

## 归档约定

- 本规划只记录 Cinder 侧改动；其他项目自身的体验改进各自归其仓库，不在此互相夹带。
- 每阶段完成后按 Cinder 既有约定补 ADR 与中英 i18n / 门禁验证；阶段开始以真实 zip 到手与 S1 验收为前提。
