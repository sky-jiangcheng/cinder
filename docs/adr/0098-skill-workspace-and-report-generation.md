# ADR-0098：对话台技能工作区、报告生成工具与上下文压缩

- 状态：Accepted（2026-12-29）
- 相关：ADR-0079 / 0092 / 0093 / 0094 / 0095 / 0097、`docs/product/2026-12-29-skill-import-roadmap.md`

## 背景

在对话台选中 `codex-security-review` 执行最近一次技能任务时，模型一直在聊天窗口吐字，却没有按 SKILL.md §6 产出 `index.html` / `findings.json` / `coverage.csv` / `manifest.json`。排查后是四个基础能力缺口叠加：

1. **没有文件生成能力**：对话模型的工具面只有统计、代码读取与技能包只读工具（`query_daily_stats`、`grep_code`、`read_source_file`、`list_repo_files`、`skill_list_files`、`skill_read_file`、`skill_run_script`），没有任何写文件工具。SKILL.md 要求写成四份报告文件，模型只能把内容口述在聊天里。
2. **报告与审批工具只在设置页**：`SkillPreparePlan` / `SkillWriteReport` 是桌面专属绑定（ADR-0094），对话里模型既无法创建审批卡，也无法调用报告生成；被 gate 提示「去设置页确认」后只能继续说话。
3. **没有信息压缩能力**：工具结果原样进 message 列表（`skill_read_file` 单次可达 256 KiB），工具轮数上限 8、整体超时 5 分钟。真实审查任务要么撑爆上下文，要么轮数耗尽触发强制文本终答——模型把掌握的东西全部倒进聊天窗口。
4. **跨轮次只能靠聊天文字**：历史回答按 1600 字裁剪，没有持久工作文件，长任务的中间结论无法沉淀。

## 决策

1. **技能工作区（schema 不变）**：新增 `<dataDir>/skill-workspaces/<skill>/`，作为模型可写目录，配三个服务内部工具（不进 MCP 面）：
   - `skill_write_file`：写/追加文本文件；路径仅相对路径、拒绝任何 `..` 段与盘符、深度 ≤ 4，扩展名白名单 `.md/.json/.csv/.html/.txt/.log/.yaml`，单文件 ≤ 256 KiB、单工作区 ≤ 8 MiB、≤ 200 个文件，临时文件 + rename 原子落盘；卸载技能时一并清理。
   - `skill_read_workspace_file`：按行窗口回读（默认 400 行、上限 2000 行），支持跨轮次续读压缩后的笔记。
   - `skill_list_workspace_files`：列出工作区文件与大小。
   - 既有 `skill_read_file` 增加 `offset/limit` 行窗口参数，大参考文档可按页读，而不是被截断。
   - 写入成功的结果进入本问的「产物」列表（见第 5 条）。

2. **报告生成的对话工具 `skill_write_report`**：接受 `findings` 对象、可选 `coverage_csv` / `repo_facts` / `plan_id`；未指定 `plan_id` 时解析该技能最新审批卡，**仍要求最新卡为 `approved`**（延续 ADR-0094 的人工闸门，模型不能自批，`pending` 卡会被拒绝并提示去 设置 → 技能包 确认）。实际写盘完全复用 `SkillWriteReport`：四文件白名单、敏感值脱敏、`manifest.json` 从已批准卡服务端派生、HTML 与 `findings.json` 同源、时间戳独立目录不覆盖历史。报告落 `<dataDir>/skill-reports/<project>/<timestamp>/`，取代 SKILL.md 里写死的默认输出路径。

3. **审批卡创建的对话工具 `skill_prepare_plan`**：让对话里直接以 `workbook / workspace / project` 调用只读 `scripts/branch_plan.py` 并生成 `pending` 卡，返回卡 id 与解析后的计划供模型展示；不 fetch、不 checkout、不批准。确认动作仍是设置页里的人工操作。

4. **上下文压缩（`internal/aitools` 循环）**：
   - 单条工具结果超过 `MaxToolResultBytes = 12 KiB` 时压缩为「头 8 KiB + 尾 4 KiB + 明确标记（总字节数、已略去中间、可缩小范围重查或写入工作区）」，截断保持在 UTF-8 rune 边界。
   - 同一消息列表内工具结果累计超过 `MaxToolContextBytes = 48 KiB` 时，把除最新两条外的旧结果压到约 1 KiB 头部并加标记，模型可重跑工具或回读工作区文件。
   - `MaxRounds` 从 8 提高到 12：技能任务「读参考 → 查源码 → 写笔记 → 生成报告」需要更多步，压缩让额外轮数的上下文成本保持平稳。
   - `skillBodyBlock` 追加 `skillWorkspaceGuide`，`toolHeader` 增加「长文进文件、自动压缩」一句，明确告诉模型用文件承载压缩后的信息、终答只给摘要与文件路径。

5. **产物透传与展示**：`EvidenceAnswer` 增 `Artifacts`（`kind: file|report`，带 `skill / path / dir / files / bytes`）；Wails 流式 `done` 事件与 HTTP SSE `done` 帧同步携带 `artifacts`；对话台在回答下方渲染「生成文件」列表（工作区文件 + 目录；报告目录 + 四个文件名）。工具调用过程行补齐技能类工具的中英文名称与图标。

## 后果

- 正向：对话台选中技能后，模型能把长材料压缩进工作区文件、按 SKILL 描述生成四份报告文件并在回答里给出路径；「吐字不出报告」的缺口被补齐；大结果不再无界膨胀上下文；报告仍受脱敏、白名单与人工审批闸门约束。
- 代价：`internal/aitools` 的请求体（工具定义）变化，golden 夹具重新生成；工具结果超限时中段被压缩，模型需要更窄范围重查时多一轮调用。
- 明确不做：不引入 shell 或任意路径文件系统写权限；不放宽审批卡的人工确认；schema、桌面绑定、MCP 工具面与 `CoreVersion` 均不变（新工具全部服务内部注册）。
