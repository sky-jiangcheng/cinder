# ADR-0081：一键刷新所有已收纳项目的 Agent 指令块

- **状态**：Accepted（2026-12-14）
- **日期**：2026-12-14
- **关联**：ADR-0043（指令块协议）、ADR-0058（单写契约）、ADR-0069（project-pages 显式投影的同构先例）、ADR-0080（同日 JetBrains 补丁应用）

## 背景

ADR-0043 让 Cinder 在每次扫描后、为每个已收纳（`collected`）项目把托管块写进 `AGENTS.md` / `CLAUDE.md`，并在块内附带当前协议版本——块本身就是版本载体。已有两条写入路径：

- **扫描时自动写**（`autoInstallAgentInstructions`）：只对本次扫描纳管的项目生效；关闭 `agent_instructions_auto=0` 后完全停写。
- **单项目一键补**（`InstallAgentInstructions` + 项目页横幅）：桌面端一次一个项目。

缺口由两个真实场景暴露：① 一个通过备份恢复到本机、桌面端从未打开过的库，没有任何扫描会触发它的写入；② 旧版本写入的块会随着协议升级而过期，但只有重新扫描对应项目才会替换——而 `agent_instructions_auto=0` 的用户主动关掉了这条路。换句话说，缺的不是写入能力，而是一个**显式的、覆盖全部已收纳项目的收敛动作**。

## 决策

新增 `RefreshAllAgentInstructions()`（service 层），遍历 `GetCollectedProjectIDs` 的全部项目，对每个项目补齐或替换托管块，返回结构化计数（`total` / `written` / `unchanged` / `skipped` / `failed`，四类互斥、和为 `total`）。两个入口共用这一个方法：

| 入口 | 形态 | 用途 |
|---|---|---|
| `cinder-capture refresh-agents` | CLI 子命令，打开数据库**只读**，不调模型、不碰 `claude_session_capture` | 脚本化 / 无 GUI / 备份恢复后的批量收敛 |
| 桌面仪表盘 **Update agent files** 按钮 | binding `RefreshAllAgentInstructions` + toast 回报四类计数 | 日常一键；结果说人话，不是「成功」二字 |

### 一、显式动作不受自动开关约束

`agent_instructions_auto=0` 只管后台自动化，**不能**取消一个用户刚刚发起的动作。这与 ADR-0069 的 `project-pages` 完全同构：那条命令也忽略 `pages_projection` kill switch——运行命令本身就是意图。回归测试钉死这一点：开关关闭时 `refresh-agents` 仍写入。

### 二、单项目逻辑只留一份

从 `autoInstallAgentInstructions` 中抽出 `installInstructionsForProject(id)`，返回 `written` / `unchanged` / `skipped` / `failed` 四态。自动路径与显式路径调用同一个函数，"当前"的判定因此一致：**比对完整渲染后的块文本**，而不只是 begin 标记——标记只能回答"写没写过"，回答不了"是不是旧协议"。

### 三、写入边界不放宽

- 目标项目必须 `collected=TRUE` 且通过 `refusalForProject`（容器、合成默认行被排除）；
- 目录不存在（未挂载卷）算 `skipped` 而非 `failed`，卷回来后下次收敛自然补上；
- 只碰标记区内的字节，标记外是用户内容，绝不重排；
- 单个项目失败只计数 + 记日志，不中断其余项目；`failed>0` 时 CLI 退出码 1。

### 四、不新增 MCP 工具、`CoreVersion` 不变

写入用户项目里的、被 Agent 自己读取的指令文件，是一次 setup 级动作——与 `InstallAgentInstructions` 同类，只是范围从单项目扩到全部。按 ADR-0058 的单写契约与 `bindingSurfaces` 的既有判断，`RefreshAllAgentInstructions` 标为 `SurfaceDesktopOnly` 且进 `bindingWrites`；Agent 不能经由 MCP 对自己执行"改写它稍后会读的指令"。CLI 是终端侧的对偶，不需要 MCP 表面。

## 后果

- **正面**：备份恢复 / 换机 / 关了自动开关的用户有了一条命令收敛全部项目；单项目与全量的"是否需要更新"判定统一，不会因两条路径各写一套而产生分歧。
- **代价**：新增一个 CLI 子命令 + 一个桌面绑定 + 一个前端按钮；`GetCollectedProjectIDs` 的项目数即写入次数上限，项目极多时是一次线性的 stat/写循环（每次仅两个文件，无模型调用）。
- **不变**：数据库 schema、`CoreVersion`、MCP 工具面、`agent_instructions_auto` 的默认值与语义均未改动。
