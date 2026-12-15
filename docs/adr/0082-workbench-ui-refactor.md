# ADR-0082：桌面端外壳与设计系统转向中性高密度工作台

- **状态**：Accepted（2026-12-15）
- **日期**：2026-12-15
- **关联**：ADR-0034（三栏外壳）、ADR-0038（桌面信息架构）、ADR-0042（页壳）、ADR-0050（家族设计标准）、ADR-0080 / 0081（同批未触碰的插件与收尾链路）

## 背景

桌面端的形态停留在 ADR-0034 的三栏：72px 图标轨 + 内容区 + 288px 上下文轨，顶部只有一条拖拽带，状态栏只存在于仪表盘的页脚。设计语言来自 ADR-0050 的暖墨 editorial 家族：衬线标题、8/12/18/24 圆角、以颜色区分层级。组件与页面已经积累约 12.3k 行 CSS，字号、行高、控件高散落在各处字面量里。

问题不是某个控件难看，而是**结构**落后：主导航只有图标没有分组，面包屑与全局搜索没有固定落点，右栏随时占着 288px，密度无法整体调节。用户要求「跟上主流工作台风格」，并在原型评审后逐项拍板：accent 改中性石墨蓝、品牌标记保留原样、紧凑密度进设置、ADR-0050 暖墨体系保留为一个主题而不是推翻。

本次范围经确认限定为**桌面端外壳 + 设计系统**。JetBrains 插件与 VS Code webview 不在本批实施内——它们沿用既有形态，不因为桌面换了皮而被迫同批迁移。

## 决策

### 一、三个正交轴，三个属性

| 属性 | 取值 | 管什么 |
|---|---|---|
| `data-palette` | `graphite`（默认）/ `warm` | 颜色、标题字体、圆角 |
| `data-theme` | `light` / `dark` | 明暗模式 |
| `data-density` | `comfortable` / `compact` | 行高、控件高 |

保留 `data-theme` 这个名字与「模式」语义：17 处选择器、`useTheme()` 与两份 CSS 守门测试已经在读它，改名是纯 churn。四值单属性（`light|dark|warm|warm-dark`）被否决——每加一个色板就要翻倍枚举；三轴让第三个色板只多一个块。

**Token 名冻结，值可动。** 12.3k 行 CSS 消费现有名字；改名会把「换个颜色」变成全应用重写。ADR-0050 的暖墨值按原名原值整个搬进 `data-palette="warm"`，从「唯一色板」降级为「一个色板」，选择它的用户什么都不丢。

- 石墨蓝（graphite）：线条 `--accent` 浅 `#4C5F73` / 深 `#93A8C0`；填充 `--accent-fill` 浅 `#4C5F73` / 深 `#55697F`。
- 暖纸（warm）：`#34322D` 墨 + `#F7F4EE` 纸 + `#A2441A` Ember + IBM Plex Serif 标题 + 8/12/18/24 圆角，全部保留。
- 品牌标记不参加主题：仍然从 `build/icon.svg` 母图派生，`--brand-ink` / `--brand-paper` 只在 `:root` 声明一次，任何 palette 和 mode 都不得重声明。

**accent 的线条色与填充色必须分成两个 token。** 暗色下线要亮才读得出，实心按钮要够深才托得住白字；一个值无法同时满足，历史上「暗色按钮看不清」正是这么来的。同理，`--border-default` 是控件边界（WCAG 1.4.11 ≥3:1），`--border-subtle` 是装饰发丝线；两者不同色，才既能做出安静的界面又不丢控件边界。

### 二、五区外壳

| 区域 | 尺寸 | 内容 |
|---|---|---|
| 左轨 | 216px（可折 52px） | 分组文字导航（工作区 / 审查 / 系统）、主题切换、语言切换 |
| 顶栏 | 40px | 面包屑 + ⌘K 搜索入口 + 检查器开关；macOS 上兼作拖拽带 |
| 主区 | 自适应 | 路由页面，维持 ADR-0042 的固定头 + 独立滚动体 |
| 检查器 | 300px（可折 30px） | 原上下文轨的两块内容，折叠把手移到顶栏 |
| 状态栏 | 24px | 从仪表盘页脚提到 app 级，所有页面共用 |

左轨的图标-only 形态保留为折叠态，不再作为默认态。`SideRail` 与 `ContextRail` 的折叠状态仍落在 localStorage（`repotory:rail-collapsed` / `repotory:context-rail-collapsed`）。新增 `TopBar`，并把检查器开关集中到顶栏——两个折叠把手不再各占一块栏头。

### 三、密度是设置，不是编译期常数

`--row-h` / `--control-h` / `--control-h-sm` 是密度的唯一来源。共享按钮、输入、分段控件、表格行高全部从这三个 token 取值：标准 32/28/24，紧凑 26/24/20。 prose 面（`--text-prose` / `--leading-prose`，16px / 1.7）**不随密度收缩**——紧凑压的是 chrome，不是用户正在读的内容。

新增表格与分段控件基元（`.data-table*` / `.filter-toggle` / `.filter-btn`）并让审计表接入，避免每个页面自己发明一套行高。静止面板用发丝线分层，阴影只留给真正浮起的层（菜单、弹窗、toast）。

### 四、偏好存取与画布重绘

`repotory-theme` 保持原键与 `gitboard-theme` 迁移逻辑不变；新增 `repotory-palette` / `repotory-density`。`useAppearanceKey()` 订阅 `data-theme` / `data-palette` / `data-density` 三个属性——`TrendChart` 与 `GoalRing` 用 canvas 绘制，读的是解析后的 token 值，只监听 `data-theme` 时切换色板不会触发重绘。

### 五、守门测试

`brandTokens.test.ts` 从 light/dark 两块扩到四块 palette×mode：断言对比度**属性**（AA 4.5:1 / 1.4.11 的 3:1）而非魔数，并校验预览目录的 20 个 `--preview-*` 与真实 token 逐值相等。另有三份 CSS 文本守门（`semanticInk` / `selectArrow` / `proseSurface`）保持原有契约：选择器双写、select 的 inline SVG + `no-repeat`、阅读面的衬线 ramp 都不能在本轮迁移中悄悄丢失。

## 后果

- **正面**：换色改 token 即可，12.3k 行 CSS 不需要逐行迁移；紧凑密度一次开关覆盖所有页面；五区外壳给出面包屑与全局搜索的固定位置；暖纸主题无损失。
- **代价**：新增 3 个 localStorage 键与 1 个 hook；`StatusBar` 从仪表盘提升到 app 级；`shared.css` 的固定高度改为 token 驱动后，依赖旧 34px/28px 局部覆盖的页面需要回归检查。
- **不变**：数据库 schema、`CoreVersion`、MCP 工具面、品牌母图、`data-theme` 作为模式属性的名字与语义；JetBrains / VS Code 插件 UI 本批不动。
- **已验证**：`tsc --noEmit`、`eslint src`、全量 vitest（75 文件 / 584 测试）、`vite build`、`check-brand` 全绿。
