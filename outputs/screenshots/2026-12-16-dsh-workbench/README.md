# ADR-0084 落地证据：桌面工作台按 DSH 比例二次校准（2026-12-16）

1440×900，Chrome 无头渲染 `web/`（`scripts/dev.sh` 起的前端 + 真实后端数据），
存储态预置 `repotory-theme` / `repotory-palette` 以固定亮暗与色板。

| 文件 | 页面 | 模式 |
|---|---|---|
| 01-home-dark.png | 首页 / 知识库对话台 | dark |
| 02-dashboard-dark.png | 仪表盘 | dark |
| 03-knowledge-dark.png | 知识库 | dark |
| 04-review-dark.png | 审核 | dark |
| 05-inbox-dark.png | 待办收件箱 | dark |
| 06-settings-dark.png | 设置 · 扫描目录（196px 分节导航 + 面板，卡片无同名标题）| dark |
| 07-dashboard-light.png | 仪表盘 | light |
| 08-knowledge-light.png | 知识库 | light |
| 09-settings-light-appearance.png | 设置 · 外观（分节标题已去重，直入"配色风格"）| light |
| 10-settings-narrow.png | 设置 · 外观（820px 窄窗，导航折成横排 + 两端渐隐）| light |
| 11-settings-review-light.png | 设置 · 每日审查（无同名标题，隐私说明保留）| light |
| 12-dashboard-dark-segmented.png | 仪表盘（"昨日 / 今日"并入分段控件）| dark |
| 14-settings-ai-dark.png | 设置 · AI（卡内块标题统一 h3 / 15px）| dark |
| 15-settings-plugins-light.png | 设置 · 插件（分组标题 h3，视觉不变）| light |
| 16-topbar-rail-folded-dark.png | 检查器折叠：顶栏只剩 ⌘K，右缘把手是唯一的面板图标 | dark |
| 17-topbar-rail-folded-light.png | 同上 | light |
| 18-topbar-rail-open-dark.png | 检查器展开：顶栏开关是唯一入口，右缘无把手 | dark |

对照点（详见 ADR-0084）：

- 侧栏 240/56、行高 34、选中为填充面 + accent 图标，品牌行带 wordmark，底部署语言与折叠（主题切换已移入设置 → 外观）。
- 顶栏 48、只印一次页面名（`navEntries.titleKey`），右侧 ⌘K 快捷键胶囊 + 检查器开关，无面包屑；**检查器开关只在展开时出现**——折叠时顶栏留 30px 空槽，右缘把手接班，同一条线上永远只有一个面板图标。
- 圆角 6/8/12/16、控件 30/26、tab 40 双像素下划线；按钮四档（primary / surface / ghost / danger），不再有描边按钮；分段控件只有一种（槽 + 选中段，无投影）。
- 三档内容宽度：数据 1180 / 阅读 820 / 表单 880（收件箱与设置面板落在 880）。
- 设置页为左侧 196px 分节导航 + 右侧限宽面板，导航跟随滚动（sticky），≤900px 折回横排。
- 首页输入卡与推荐区同 900 宽、发送钮圆形；仪表盘 hero 1:1.5、工具栏为上下发丝线的控制带；知识库四行筛选合成一个 filterBar，"132 条笔记"与写动作并成一行；收件箱五卡合一表。

截图是渲染证据，不是设计稿；真实数据会随日期变化。
