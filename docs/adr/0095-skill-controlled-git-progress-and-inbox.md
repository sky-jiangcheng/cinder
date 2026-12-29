# ADR-0095：Skill 受控 git 更新、跨仓库进度与收件箱接入（S3 #11-#13）

- **状态**：Accepted（2026-12-29）
- **日期**：2026-12-29
- **关联**：[ADR-0094](0094-skill-plan-approval-and-report.md)、[ADR-0093](0093-skill-restricted-execution.md)、[ADR-0091](0091-inbox-unified-queues.md)、[2026-12-29 Skill 导入路线图](../product/2026-12-29-skill-import-roadmap.md)

## 背景

ADR-0094 用审批卡锁住了 Skill 的脚本执行与报告落盘，但仓库级动态事实仍由调用方手工传入，`manifest.json` 里多为 `unknown`；大范围跨仓库审查也缺少进度与中断恢复；审查报告完成后没有统一入口承接后续待办。

## 决策

1. **受控 git 原语（schema v39，S3 #11）**：`internal/core/git.Provider` 增 `ControlledFetch` / `ControlledCheckout`。分支名先经 `git check-ref-format --branch` 校验，命令直调 `git` 参数切片不经 shell，仅操作已确认卡中的 `local_path`；`Fetch` 只拉 `origin` 上审批通过的单个分支到 `refs/remotes/origin/<branch>`（`--no-tags`，无 `--force`/prune）；`Checkout` 先查 `git status --porcelain`，工作区有本地修改直接拒绝，绝不 `reset --hard`、`clean` 或 `checkout -f`，失败也不回退 `master/main`。服务层全局开关 `skill_git_updates` 默认关闭（仅 `"1"` 开启），且只接受审批卡 `decision_json.branches` 中该仓库的 `approved_branch`。每次尝试写入 `skill_git_updates` 审计表；失败时把 `skill_plan_repos.update_status` 标为 `blocked`，并把原因写回审计与状态字段。
2. **跨仓库进度与中断恢复（S3 #12）**：`skill_plan_repos` 以 `(plan_id, repo)` 为主键保存每仓库当前的 `review_status`（`pending/in_progress/reviewed/blocked`）、`update_status`、`commit_sha` 与备注，审批卡仓库清单补齐默认行，保证覆盖矩阵始终展示全部仓库。`SkillSetProgress` / `SkillResumePlan` 只读写这张表，恢复摘要列出剩余仓库、批准分支与阻塞项，绝不自动执行 git 或源码审查。有进度记录时 `SkillWriteReport` 的 `coverage.csv` 仅从 `skill_plan_repos` 派生并做 CSV 公式转义，`index.html` 同源渲染覆盖矩阵，不再接受第二份手写覆盖数据。
3. **报告接入收件箱（S3 #13）**：`SkillSendReportToInbox` 只对已写报告的已批准卡生效，调用既有 `CreateTodo` / `HasTodoWithTitle` 写入 `project_todos`，标题含审批卡号、项目与报告目录名；重复调用返回空不重复建单。不复制收件箱写入逻辑（ADR-0091 单一归属）。
4. **绑定面**：新增 `SkillGitUpdatesEnabled` / `SetSkillGitUpdatesEnabled` / `RunSkillControlledUpdate` / `ListSkillGitUpdates` / `ListSkillProgress` / `SetSkillProgress` / `ResumeSkillPlan` / `SendSkillReportToInbox` 八个绑定，全部 `SurfaceDesktopOnly`，其中四个写操作登记在 `bindingWrites`；不新增 MCP 工具，`CoreVersion` 不变。设置页「技能包」提供默认关闭的总开关、逐仓库拉取/切换按钮、进度状态表、恢复摘要与报告入收件箱入口。

## 后果

- 正向：受控 git 只能在全局 opt-in + 单卡批准 + 单仓库批准分支三重条件下执行；本地修改与历史分支不会被覆盖；进度与覆盖矩阵同源，中断后可按剩余清单续跑；报告可直接落进收件箱统一队列。
- 代价：schema 从 v38 升到 v39，运行中的旧桌面需重启迁移；受控更新只处理 `origin` 上已确认分支，SSH 凭据沿用本机 git 环境。
- 明确不做：自动批量执行审查、自动 stash 或合并本地修改、把任何 git 写能力暴露给 MCP 或模型工具面。
