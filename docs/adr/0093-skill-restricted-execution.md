# ADR-0093：Skill 包受限脚本执行与设置页管理（S2）

- **状态**：Accepted（2026-12-29）
- **日期**：2026-12-29
- **关联**：[ADR-0092](0092-skill-import-stage1.md)、[2026-12-29 Skill 导入路线图](../product/2026-12-29-skill-import-roadmap.md)、ADR-0079（代码读取工具边界）、ADR-0090（设置页 7 项结构）

## 背景

S1 能安全导入并渐进装载 `codex-security-review` 这类标准 Skill 包，但零执行权限：`scripts/branch_plan.py` 只能被当文本读取，无法跑出分支清单与工作簿 SHA256。真实 zip 同时暴露了两个导入兼容问题：包内 `SKILL.md` 位于归档根目录而非单一包装目录，且夹带 macOS Finder 生成的 `__MACOSX/` 与 `._*` AppleDouble 资源文件。为了让该 skill 在 Cinder 内真正跑通「读清单 → 人工确认 → 审查 → 报告」的第一步，S2 开放**受限、默认关闭、逐包授权、全程审计**的脚本执行，并把设置页的「技能包」区块扩展为完整管理面板。

## 决策

1. **导入兼容真实 zip**：跳过 `__MACOSX/` 与 `._*` 条目，同时接受「单一包装目录 `<name>/SKILL.md`」和「根目录平铺 `SKILL.md`」两种形态，以 frontmatter `name` 为唯一包名。保留 S1 的 zip-slip、绝对路径、反斜杠、符号链接、多真实顶层目录、后缀白名单、文件数与体积上限，以及暂存目录原子替换与 SHA256 记录。
2. **逐 skill 脚本 opt-in（schema v37）**：`skills` 增 `allow_scripts INTEGER NOT NULL DEFAULT 0`，新增 `skill_runs` 审计表。导入与升级都不改该标志；用户在设置页二次确认后才授权，撤销或停用立即生效。
3. **受限执行边界**：`SkillRunScript` 仅允许已启用且已授权包内的 `scripts/*.py`，`exec.CommandContext("python3", <absPath>, args...)` 直调、不经 shell；cwd 锁在包根目录；最小环境变量（`PATH` / `LANG` / `LC_ALL`，不继承 AI API Key 与代理凭据）；60 秒超时；stdout/stderr 各 256 KiB 封顶；参数数量与长度限制。非退出码错误与超时返回明确错误，脚本自身非零退出连同 stdout/stderr 一并回传，便于模型与用户判断阻塞原因。
4. **每次调用都审计**：`skill_runs` 记录包名、脚本、参数 JSON、退出码、输出摘要（≤4 KiB）、耗时与来源（`conversation` / `settings`），含被拒前之外的所有实际执行；设置页展示最近记录。
5. **工具面与 prompt 改写**：新增服务内部工具 `skill_run_script`（不进 MCP 面，`CoreVersion` 不变）；`SKILL.md` 中指向 `scripts/*.py` 的相对链接改写为「包内路径 + 用 `skill_run_script` 执行」，并提示不要直接调用 shell python 命令。新增绑定 `SetSkillScriptsAllowed` / `ListSkillFiles` / `RunSkillScript` / `ListSkillRuns` 全部 `SurfaceDesktopOnly`，其中授权与运行在 `bindingWrites` 中受 RPC 写门约束。
6. **设置页技能管理**：在「设置 → 记忆与集成」的「技能包」区块内完成导入、启停、脚本授权开关、包内文件浏览、受限脚本运行面板（脚本选择 + 参数 + 输出）与执行审计，保持 ADR-0090 的 7 项结构不膨胀。`codex-security-review` 的 `branch_plan.py` 可直接运行并输出项目行、工作簿 SHA256 与分支差异。

## 后果

- 正向：真实 `codex-security-review.zip` 无需手工重打包即可导入；授权后可真实执行 `branch_plan.py`，设置页提供可见、可撤销、可审计的管理闭环。
- 代价：schema 从 v36 升到 v37，旧版运行中的桌面需重启以应用迁移；脚本执行仍限于 Python 标准库/no-shell，复杂的 git 更新与报告编排留待 S3。
- 明确不做：`ConfirmSkillPlan` 审批卡、`manifest.json` 生成、报告落盘白名单、受控 git Fetch/Checkout（S3）；不碰业务工作树，禁止 `reset --hard` / `clean -fd`。
