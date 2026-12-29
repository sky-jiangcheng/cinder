# ADR-0094：Skill 分支计划审批卡、manifest 与报告落盘白名单（S2 #8-#10）

- **状态**：Accepted（2026-12-29）
- **日期**：2026-12-29
- **关联**：[ADR-0093](0093-skill-restricted-execution.md)、[ADR-0092](0092-skill-import-stage1.md)、[2026-12-29 Skill 导入路线图](../product/2026-12-29-skill-import-roadmap.md)、ADR-0079（工具边界）、ADR-0090（设置页 IA）

## 背景

ADR-0093 让 Cinder 能在受控条件下运行 `scripts/branch_plan.py`，但「不可跳过的用户确认」尚未落到数据与权限层：模型可以直接调用后续脚本，分支差异与批准版本也无持久记录；报告文件与 `manifest.json` 若由模型手写，则版本不可追溯且可能夹带真实凭据或覆盖历史报告。

## 决策

1. **审批卡（schema v38，S2 #8）**：新增 `skill_plans` 表，`plan_json` 存 `branch_plan.py` 的原始输出（唯一事实来源），`decision_json` 只存人的决定，避免两份计划互相漂移。`SkillPreparePlan` 仅运行固定的 `scripts/branch_plan.py`，校验 `status=awaiting_user_confirmation`、`network_accessed=false`、64 位 `workbook_sha256` 与全部仓库行字段后写一张 `pending` 卡。`SkillConfirmPlan` 要求每仓库显式 `approved_branch`、确认摘要与保存方式；存在目标/实际分支差异或分支缺失时必须 `ack_differences=true`。一卡只能决定一次，拒绝后重来必须新建卡。
2. **权限闸门落在服务层**：对携带 `scripts/branch_plan.py` 的 Skill 包，`SkillRunScript` 仅允许 `scripts/branch_plan.py` 本身，直到**最新一张**审批卡为 `approved` 才放行其他 `scripts/*.py`；新生成的 `pending` 卡会重新锁住包，对应 SKILL「跨轮次新 review 重新确认」。同时 `skillBodyBlock` 提示模型不得在确认前执行 git 或源码审查。此闸门不限制不含 `branch_plan.py` 的其他 Skill 包。
3. **manifest 服务端生成（S2 #9）**：`SkillWriteReport` 只接受已批准的卡，从 `plan_json` 与 `decision_json` 派生工作簿路径与 SHA256、`branch_plan_sha256`、确认摘要、每仓库来源 URL / 清单分支 / 批准分支 / 完整提交 SHA 与提交时间 / 拉取结果 / 工作区状态 / 补丁哈希 / 审查路径，并记录生成时间与报告文件哈希。缺失的仓库级动态事实一律写 `unknown` 且 `repo_facts_complete=false`，绝不编造；不依赖模型手写 `manifest.json`。受控 git 事实采集属 S3，本阶段由已确认卡与可选 `repoFactsJSON` 提供。
4. **报告落盘白名单与脱敏（S2 #10）**：只允许 `index.html`、`findings.json`、`coverage.csv`、`manifest.json` 四个文件；写入 `<dataDir>/skill-reports/<project>/<YYYYMMDD-HHMMSS-n>/`，`os.Mkdir` + `O_EXCL` 保证每次独立目录不覆盖历史。`skillRedactSecrets` 对私钥块、Bearer token、键值型凭据、数据库 URL 密码与云访问密钥脱敏，保留位置与类型。`index.html` 从脱敏后的 `findings.json` 同源渲染并做 HTML 转义，机器明细与人工视图不会分叉。
5. **绑定面**：新增 `PrepareSkillPlan` / `ListSkillPlans` / `ConfirmSkillPlan` / `WriteSkillReport`，全部 `SurfaceDesktopOnly`；三个写操作登记在 `bindingWrites` 受 RPC 写门约束，不新增 MCP 工具、`CoreVersion` 不变。设置页在「记忆与集成 → 技能包」内增加审批卡表单与报告生成面板，保持 ADR-0090 的 7 项结构不膨胀。

## 后果

- 正向：SKILL 第一节的确认硬要求由数据与代码强制，而非仅靠提示词；分支差异、批准分支与报告版本全部可追溯；报告敏感值脱敏且历史目录不可覆盖。
- 代价：schema 从 v37 升到 v38，运行中的旧桌面需重启应用迁移；审批卡与报告生成目前从设置页驱动，对话台通过服务内部工具看到的仍是「需到设置页确认」的提示。
- 明确不做（S3）：受控 `git Fetch/Checkout`、跨仓库覆盖进度与中断恢复、审查报告接入收件箱。不碰业务工作树，禁止 `reset --hard` / `clean -fd`。
