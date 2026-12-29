# ADR-0096: 技能管理台与定时闲置清理

- 状态：Accepted（2026-12-29）
- 相关：ADR-0092 / 0093 / 0094 / 0095、`docs/product/2026-12-29-skill-import-roadmap.md`

## 背景

S1~S3 把技能包的导入、受限执行、审批卡与受控 git 编排都打通了，但设置页「技能包」仍把导入、每个技能的四个平铺按钮、路径输入、审批表、进度表、报告文本框全部堆在同一区块：路径输入框在 `flex-wrap` 行里被挤到约 130px，无法选择文件/目录；卸载没有二次确认；没有列表筛选、批量维护，也没有清理闲置技能包的机制。随着导入的技能包增多，管理台本身成为可用性瓶颈。

## 决策

1. **布局与可操作性**
   - 所有表单字段改为带 `<label>` 的两列网格（`minmax(260px, 1fr)`，窄屏单列），不再把多个输入框和按钮塞进同一行。
   - 工作簿路径与工作区根目录新增原生「浏览…」按钮，通过 `PickPath` 绑定调用桌面文件/目录选择器；`Picker` 接口扩展为 `(title, filter, pattern, dir)`。
   - 审批卡表格放在横向滚动容器内；报告文本框带可见标签；审批与报告区块可折叠，排在列表与清理策略之后。
   - 危险操作（逐个卸载、批量清理、授权脚本执行、按策略清理）必须二次确认，且卸载/清理按钮有视觉区分。

2. **技能管理台（列表展示与维护）**
   - 列表展示名称、版本、启用与脚本授权状态、SHA256 前缀、上次使用时间；支持搜索、状态筛选、全选与逐项勾选。
   - 新增批量启用 / 停用 / 撤销脚本授权 / 清理（`SkillBulkAction`），一次最多 100 个技能包。

3. **可选定时闲置清理（默认关闭）**
   - schema v40：`skills.last_used_at`（在选中装载 `skillBodyBlock` 与 `SkillRunScript` 时更新）+ `skill_cleanup_log` 审计表。
   - 配置键 `skill_cleanup_policy`（JSON，默认 `{"enabled":false,"idle_days":30,"only_disabled":true,"interval_hours":24,"whitelist":[]}`）。仅当 `enabled` 为 true 时，后台每小时 tick 且按 `interval_hours` 节流执行；白名单与「仅清理已停用」规则同时生效。
   - 预览（`PreviewSkillCleanup`）为只读，关闭开关时也可预览影响范围；清理前把包目录移到 `<dataDir>/skills-trash/<timestamp>/<name>`，再删元数据并写审计，**从不硬删除**。用户可从回收站手动恢复。
   - 定时开关永不因导入技能包或批准计划而隐式打开。

4. **权限面**
   - 新增 7 条 `SurfaceDesktopOnly` 绑定（`PickPath`, `GetSkillCleanupPolicy`, `SetSkillCleanupPolicy`, `PreviewSkillCleanup`, `CleanupUnusedSkills`, `SkillBulkAction`, `ListSkillCleanupLog`）；3 条写操作进入 `bindingWrites`。MCP 工具面与 `CoreVersion` 不变。

## 后果

- 设置页首屏聚焦技能列表与维护，审批/报告按需展开，路径不再靠手工抄写。
- 自动清理的默认安全姿态与 S2/S3 一致：默认关、白名单、本地回收站、全量审计；误删可通过 `skills-trash` 恢复。
- schema 升至 v40；旧版客户端打开升级后的 live DB 会因版本高于自身拒绝写入，需在升级前保留备份。
