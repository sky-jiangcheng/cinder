# ADR-0099：声明式 Skill 能力清单与通用审批 / 进度模型（去单包硬编码）

- **状态**：Accepted（2026-12-29）
- **日期**：2026-12-29
- **关联**：[ADR-0092](0092-skill-import-stage1.md)、[ADR-0093](0093-skill-restricted-execution.md)、[ADR-0094](0094-skill-plan-approval-and-report.md)、[ADR-0095](0095-skill-controlled-git-progress-and-inbox.md)、[ADR-0098](0098-skill-workspace-and-report-generation.md)、ADR-0079（工具边界）

## 背景

ADR-0092~0098 是围绕 `codex-security-review` 这一个示例包跑通的，落地时把它的工作流语义写进了通用后端骨架：

- **闸门入口按文件名识别**：服务层遍历包内文件，看到 `scripts/branch_plan.py` 就判定"这是需要审批闸门的包"；闸门放行规则、提示词、工具描述都写死这个脚本名。
- **计划入参与输出固化**：`SkillPreparePlan` 写死 `workbook / workspace / project` 三个参数，并校验输出 JSON 必须含 `status=awaiting_user_confirmation`、`network_accessed`、`workbook_sha256`、`repositories[]` 及其 `repo/local_path/target_branch/listed_actual_branch/branch_difference/branch_missing/git_exists` 全套字段。
- **DB 列固化示例语义**：`skill_plans` 有 `workbook / workbook_sha256` 专用列；`skill_plan_repos` 按 `(plan_id, repo)` 存 `review_status / update_status / commit_sha`；`skill_git_updates` 存 `repo / branch / action(fetch|checkout)`。
- **前端与文案绑定分支语义**：审批卡表单按"仓库 × 拟审分支 × 差异确认"绘制；进度表是跨仓库覆盖矩阵；i18n 与模型提示词直接出现 `branch_plan.py`、"分支清单"、"拟审分支"等示例词。

后果：换一个不读 xlsx、不碰 git、输出结构不同的 skill，整条链路无法复用，只能再加一层同名约定——骨架被第一个示例锁死。本 ADR 把通用机制与单包业务语义分层。

## 决策

1. **声明式能力清单（frontmatter，标准做法）**：`SKILL.md` frontmatter 在既有 `name / description / version` 之外，新增可选 `cinder` 键，值为内联 JSON 字符串（Go 标准库 `encoding/json` 解析到强类型 `SkillManifest`，不引入第三方 YAML 依赖，延续现有手写 frontmatter 扫描）。缺省 = 无闸门、无外部操作、默认进度阶段、默认报告四件套。

   ```yaml
   ---
   name: codex-security-review
   description: ...
   version: 1.0.0
   cinder: '{"gate":{"entry_script":"scripts/branch_plan.py","inputs":[{"key":"workbook","label":"分支清单工作簿","type":"file","required":true},{"key":"workspace","label":"本地工作区根目录","type":"dir","required":true},{"key":"project","label":"项目名","type":"text","required":true}],"plan_fields":["status","network_accessed","repositories"]},"external":"git","progress":{"item_label":"仓库","stages":["pending","in_progress","reviewed","blocked"]},"report":{"files":["index.html","findings.json","coverage.csv","manifest.json"]}}'
   ---
   ```

   - `gate.entry_script`：预检（只读）脚本相对包根路径；**无 `gate` 声明的包不设审批闸门**。
   - `gate.inputs`：预检脚本入参声明（`file / dir / text`），通用层据此收集入参与渲染表单，不写死键名。
   - `gate.plan_fields`：仅做"字段存在"校验；不再强制示例字段的形状与取值。
   - `external`：声明需要的受控外部操作（当前仅 `"git"`）；缺省则不出现外部操作面板与绑定。
   - `progress.item_label / stages`：进度项标签与状态集合。
   - `report.files`：报告落盘白名单；缺省沿用四件套。

2. **通用审批闸门（新表 `skill_approvals`，替代 `skill_plans`）**：通用状态机 `pending → approved / rejected`，一卡只决定一次，新一轮任务新建卡。
   - `inputs_json`：预检入参（通用键值，不再有 `workbook` 专用列）。
   - `plan_json`：预检脚本原始输出快照；`plan_sha256` 存快照哈希。
   - `decision_json`：人的决定（结构由声明驱动，通用 JSON 对象）。
   - `report_dir`：绑定的报告目录。不再保留 `workbook / workbook_sha256` 专用列。

3. **通用进度项（新表 `skill_approval_items`，替代 `skill_plan_repos`）**：`(approval_id, item_key)` 为主键，存 `status / detail / payload_json / updated_at`。item 类型不预设为仓库——可以是仓库、文件、条目或任意工作单元；状态集合读 `progress.stages`，默认 `pending / in_progress / reviewed / blocked`。`commit_sha` 等示例事实下沉进 `payload_json`。

4. **外部操作审计（新表 `skill_external_audits`，替代 `skill_git_updates`）**：`provider`（当前仅 `"git"`）、`item_key`、`action`、`target`、`status / detail / created_at`。git 是 external provider 之一，其仓库/分支语义留在 provider 层，不进入通用表结构。

5. **服务层去硬编码**：
   - 闸门判定读 `manifest.gate.entry_script`，不再扫描包内文件名；未声明闸门的包脚本授权后即可运行。
   - 计划校验只保证：输出为可解析 JSON、`plan_fields` 声明的键存在、未报告联网；不校验示例仓库字段形状。
   - 审批决策、进度项、报告产物清单由 manifest 驱动；`repositories / branches / target_branch` 等示例键只作为某份 plan_json 里的数据，不升格为服务层固定结构。

6. **安全底线（全部保留，不因通用化放宽）**：脚本默认关闭、逐包 opt-in、`exec.Command` 直调不经 shell、最小环境变量不继承 API Key、60s 超时与输出封顶、全程审计；人工闸门模型不能自批；报告白名单、敏感值脱敏、manifest 由服务端派生、时间戳独立目录不覆盖历史；受控 git 仍需全局 opt-in + 单卡批准 + 单项目标三重条件，脏工作区硬拒绝，禁止 `reset --hard / clean / -f`，失败不回退 master/main。

7. **迁移与兼容**：schema v41 建新三表；本地及老库旧 v38/v39 表当前无业务行（`skill_plans / skill_plan_repos / skill_git_updates` 均为 0 行），不做行回填；旧表保留不 `DROP`（可逆，留待后续版本确认无回退后再清理）。

8. **绑定与工具面**：绑定改为通用名（`PrepareSkillApproval / ListSkillApprovals / ConfirmSkillApproval` 等），前端同步；仍全部 `SurfaceDesktopOnly`，不新增 MCP 工具、不涨 `CoreVersion`。

## 后果

- 正向：闸门入口、入参、输出校验、进度项、报告产物都由包声明驱动；接入第二个不同形态的 skill 不需要在通用骨架里加同名约定；示例业务词退出通用层代码、DB 结构、类型与文案。
- 代价：schema 升到 v41；frontmatter 多一个 `cinder` JSON 键，老包无此键时行为退化为"无闸门 + 默认值"；服务层与前端需要一轮通用化改造。
- 明确不做：不引入第三方 YAML 解析；不把 git 写能力开放给 MCP 或模型自批；不自动批量执行审查、自动 stash/合并本地修改。

## 分阶段落地

- **P1**：`SkillManifest` 声明解析 + db 新三表 + v41 迁移（旧表保留）。
- **P2**：服务层通用化（闸门 / 审批 / 进度 / 报告 / external provider）+ 单测。
- **P3**：前端表单、进度与报告面板、类型、endpoints、i18n、模型提示词通用化 + 前端测试。
- **P4**：go test、前端 test/build/lint、门禁脚本全绿；更新 ADR 索引与路线图；真实 `codex-security-review` 包端到端回归（已完成 2026-12-29：真实脚本快照入 testdata，无声明退化与补声明完整闸门两条路径在服务层跑通）。

## 过渡保留项（P3 收尾后的现状）

通用骨架与单包语义已在后端类型、DB 结构、方法名、JSON 字段与可见文案分层；以下两处仍停留在当前样本包的形状，待第二个不同形态的样本出现后再以 manifest 声明路径替换，不在本轮强行抽象：

- 前端表单仍按当前包固定三输入收集，进度表与报告面板尚未读取 `progress.item_label / stages`、`report.files` 声明；面板内 `PlanRepo / PlanData` 仍是样本 `plan_json` 的过渡类型。
- 后端 `planItemKeys / gitApprovedTarget` 仍从 `plan_json` 的 `repositories[]` 与 decision 的 `branches`（兼容 `targets`）读取；这些键作为某份 plan_json 里的数据处理，未升格为服务层固定结构。
