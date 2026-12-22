# ADR-0086：代码意图走服务端预取，不让模型在笔记检索上空转

- **状态**：Accepted（2026-12-22）
- **日期**：2026-12-22
- **关联**：ADR-0079（对话读源码 + 接地闸门，本篇是它"工具造好了但模型不用"那一半的续篇）、ADR-0074（统计问题用结构信号前置分流）、`cinder-stats-prefetch-design`（同型方案：服务端替模型做并注入权威数据）

## 背景

ADR-0079 给对话台造齐了 `grep_code` / `read_source_file` / `list_repo_files` 三个读代码工具，**只注册在服务内部、不进 MCP 面**。工具在，但一次真实提问暴露了另一半问题。

2026-12-22：用户在 CBiUnion 项目问「FaceIdController 里获取人脸核验 token 的逻辑在哪」。那段代码是当天 13:58 刚 push 的提交（`709c4fe`，fix-union 分支），当前工作树上有。结果 AI 回答「我这边查不到，原因很可能是工具看到的是另一个分支的工作副本」，并附上 429 配额报错。核查发现：当时的 checkout 分支、合并状态、磁盘落盘**全都正常**——`grep_code` 对同一问题当场就能返回真实文件路径与行号。AI 那句"另一个分支的工作副本"不是工具返回的事实，是检索笔记无结果、轮数耗尽后的一句推测。

这与 ADR-0079 背景里记录、以及 `cinder-stats-prefetch-design` 早已实锤的失败同构：**配置的模型（尤其免费推理模型）不保证调用工具**。统计类提问早有服务端预取兜底，代码类提问没有——工具造好了，用不用全凭模型，于是"问代码"在 `search_notes` 上空转、耗完轮数、编一句"查不到"。

同期对"代码检索是否该换更现代方案"做过评估：LSP 要每种语言一个 language server（Java 大仓 jdtls 尤其重，桌面端分发难）、tree-sitter 引 CGO、向量索引与零外发定位冲突且新鲜度差（本机 codegraph 索引就因 `sourceDir` 失效冻结了近两个月）。结论是**分层增强、不换引擎**：实时 `grep_code` 继续做 ground truth，代码意图在服务端预取注入，符号层复用现成 codegraph，不上 LSP/tree-sitter/向量。本篇落地其中的"预取注入"一层。

## 决策

### 一、代码意图由服务端预取，仿 stats 预取

新增 `internal/service/ai_code_prefetch.go`，与 `ai_stats_prefetch.go` 同构：

- `looksLikeCodeQuestion()`：**代码意图信号**（这段/实现/定义/调用/哪里…中英说法）AND **符号样 token** 双门才触发；元问题（"这个问题怎么问比较好"）与统计问题不误触发。比 stats 严，因为全仓 grep 比 git 统计贵。
- `extractCodeTokens()`：按反引号 → 文件名 → 限定名 → camelCase → snake_case 顺序抽取；做**子串去重**（`FaceIdController.java` 不再额外抽出 `FaceIdController` 白占名额，这是测试暴露后补的），最多 3 个 token。
- `prefetchCodeBlock()`：只对 `projectID > 0` 预取（无作用域时仓库上百，全仓 grep 扛不住）；复用 `repoRoots`（与统计工具、代码工具同口径）逐仓库实时 grep，渲染成 `Live source hits` 权威块，**每条命中带仓库名前缀**（如 `pay-portal/src/main/java/...:40`），让模型知道命中落在哪个子仓库。

### 二、拒绝索引，新鲜度优先

预取命中来自实时工作树遍历，**不查任何索引**。理由：索引会冻结（本机 codegraph 因 `sourceDir` 指向已不存在的旧目录，索引停在 10/24，直到 12/22 才发现），而提问要的是"刚 push 的代码立刻可查"。grep 是唯一"磁盘上有什么就能查到什么"的方案。任何索引式增强只做加速，结论仍以实时工作树为准。

### 三、三档硬 cap 控制上下文与耗时

3 token × 每 token 8 命中 × 全块 4KB。实测 14 子仓库全仓 grep 约 1.3s，收紧触发 + cap 后开销可接受。命中是 verbatim 原文，模型要完整函数可用 `read_source_file` 按行区间读。

### 四、单点接线，不重复跑

`wiki_evidence.go` 新增 `prefetchBlock()` 把 stats + code 两个预取合成**一次计算**，三个调用点（`evidenceMessages`、`AskAIWithEvidence`、`AskAIWithEvidenceStream`）各只换一处函数名；`groundingTail` 签名不动。`toolHeader()` 补一句：`Live source hits` 已存在时直接读命中行，别重复调 `grep_code`。

## 后果

- **问代码不再靠模型自觉。** 服务端先把真实命中注入 system prompt，模型的活从"正确操作 grep_code"降级为"把命中读出来"——与 ADR-0074 统计分流、stats 预取同一思路，弱模型也能做对。
- **真机验证通过。** 用装进 app 的同一套后端代码连 live 数据库（只读）跑真实项目 ID=37，`FaceIdController` 问题产出带真实路径行号的权威块，正是之前"查不到"的那个符号。
- **只覆盖有作用域的提问。** 无项目上下文时跳过代码预取，仍靠模型自主调工具；这是全仓 grep 成本的硬约束，不是遗漏。
- **code grounding gate 留作第二版。** ADR-0079 的接地闸门目前只管"统计数字有没有依据"；扩展到代码断言（模型说"没找到符号"但预取块里明明有）识别容易误标，等真出现该类案例再上。本轮不做。
- **MCP 工具面、`CoreVersion`（2.6.0）、i18n 全部不变**：预取只在服务内部拼 prompt，不新增对外工具，无前端文案。
- 代价：代码提问的 system prompt 变长（有 cap 兜底）；"代码意图 + 符号"双门是启发式，可能漏掉不带符号名的宽泛提问（这类仍走模型自主调工具）。
