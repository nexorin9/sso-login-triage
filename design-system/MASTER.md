# 设计系统主文件 · 统一身份登录故障检索

> 令牌真源：[`tokens.json`](tokens.json)（机器可读，Go 端 `go:embed` 引入）
> 令牌副本：[`tokens.css`](tokens.css)（人类可读，导出包样式层）
> 硬约束：`uis/UI_BASELINE.md`（冲突时以基线为准）
> 本轮形态：**批处理 CLI + 导出包，无浏览器界面**——界面层的视觉决策全部落在终端与 Markdown 导出上

---

## 一、三条不可谈判（UI_BASELINE 第一节）

1. **令牌先行**：颜色、字号、间距、圆角、阴影、动效时长一律以令牌定义；代码里除 `0` / `1px` / `100%` 外不得出现裸色值。
   - 机检：`go test ./internal/render/... -run NoRawColorValues`（扫描 `internal/` 下所有 `.go` 文件，除 `internal/render/tokens.go` 的色值解析正则外不得出现十六进制色值）。
2. **一屏一个主角**：终端摘要每屏只有一个主任务——「这批流水归成了几类、哪些要人工看」。导出包每份答复只讲一个症状簇。
3. **七态齐备**（映射到 CLI 形态）：默认（正常输出）/ 悬停（不适用，终端无指针）/ 按下（不适用）/ 焦点可见（终端焦点即当前行，用「弱化」反衬）/ 禁用（不适用）/ **加载态**（批次跑批时输出分阶段提示，不静默等待）/ **空态**（批次无流水时给下一步动作）/ **错态**（失败必须点名原因）。

## 二、色彩

| 层 | 取值来源 | 说明 |
|----|----------|------|
| 中性层 | `color.background` / `card` / `muted` / `border` / `text-primary` / `text-secondary` / `text-placeholder` | 浅底长时不刺眼；正文不用纯黑 |
| 主色 | `color.primary` | **全库只有一个主色**，只用于主操作语义位、关键数字 |
| 语义四色 | `status-danger` / `status-warning` / `status-success` / `status-info` | 状态专用，不得挪用为装饰 |
| 降级态 | `status-degraded` | 单列，不计入语义四色；只标注 `answer_source=retrieval_only` |

**不靠颜色单独承载含义**：状态一律「色 + 文字标签」双编码（WCAG 1.4.1）。例：终端里写「未映射事件码（交人工，不进症状簇）」而不是只涂一个黄色。

## 三、终端语义角色（`tokens.json → terminal.roles`）

| 角色 | 用途 | ANSI 槽位 | 属性 | 令牌出处 |
|------|------|-----------|------|----------|
| `normal` | 正文、批次摘要主句 | default（不覆盖终端前景色） | — | `color.text-primary` |
| `info` | 映射统计、口径说明 | blue | — | `color.status-info` |
| `warning` | 未映射事件码、降级行、待人工确认 | yellow | — | `color.status-warning` |
| `danger` | 失败、必须处理 | red | bold | `color.status-danger` |
| `success` | 导出完成、已拿到回执 | green | — | `color.status-success` |
| `muted` | 来源、时间、路径、次要说明 | default | dim | `color.text-secondary` |

**为什么用标准 ANSI 槽位而不是真彩**：标准槽位跟随终端主题（浅底 / 深底）自适应，语义四色在任何主题下都保持可读；十六进制真彩在深色终端上偏暗反而更难读。
真彩仅在显式要求时启用（`SSO_COLOR_MODE=truecolor`），且只对语义色生效，正文色仍交给终端默认前景色。

## 四、排版与间距

| 项 | 令牌 | 值 |
|----|------|----|
| 正文字号 | `fontSize.base` | 14px（导出包 HTML 片段用；终端由终端字体决定） |
| 字号阶梯 | `fontSize.2xs → 3xl` | 11 / 12 / 13 / 14 / 16 / 20 / 26 / 32 |
| 行高 | `lineHeight.body` / `table` | 1.5 / 1.35 |
| 字重 | `fontWeight.regular → semibold` | 400 / 500 / 600（700 以上中文发糊，不用） |
| 中文字体 | `font.sans` | 系统栈，**不联网加载**（院内网出不去） |
| 等宽字体 | `font.mono` | 终端与导出包统一等宽，`tabular-nums` 对齐数值列 |
| 间距栅格 | `space.1 → space.10` | 4 / 8 / 12 / 16 / 20 / 24 / 32 / 40 |

## 五、圆角、阴影、动效

| 项 | 令牌 | 值 | 本轮用途 |
|----|------|----|----------|
| 圆角 | `radius.none / sm / md / lg` | 0 / 2 / 4 / 6px | 导出包内嵌 HTML 片段的卡片与按钮 |
| 阴影 | `shadow.none / raised / overlay` | — / 轻浮起 / 浮层 | 导出包浮层（模态确认） |
| 动效 | `duration.1 → 4` | 120 / 180 / 240 / 320ms | 导出包 HTML 片段的过渡 |
| 焦点环 | `ring.width / offset` | 2px / 2px | 可交互元素的 `:focus-visible` 描边 |

动效只用在三处：按钮按下位移 1px、面板进出 240ms、视图切换 320ms；其余保持静态。
导出包样式带 `@media (prefers-reduced-motion: reduce)` 降级块。

## 六、图标

**禁止 emoji 当图标**（这是「像 demo」的最强信号）。CLI 形态没有图标位：终端用文字标签承担语义（「未映射」「降级」「已写回」）。
后续若导出包引入 SVG 图标，只用图标库（Lucide / Phosphor / Material Symbols），与文字并排时留 `space.1`（4px）。

## 七、改令牌的流程

1. 改 `tokens.json`（唯一真源）。
2. 同步 `tokens.css`（同源副本）。
3. 跑 `go test ./internal/render/...`：其中 `TestTokensCSSMirror` 会校验两份文件不漂移，`TestNoRawColorValuesOutsideTokens` 会校验渲染层以外没有裸色值。
4. 终端配色改动不需要重新编译二进制：设 `SSO_TOKENS_FILE` 指向新的 `tokens.json` 即可热更。

## 八、与生成器初稿的差异（留痕）

`cf_ui_ref.py --design-system` 的初稿是深色终端配色，与 UI_BASELINE 的浅色中性层不一致，已按基线改写：

| 项 | 生成器初稿 | 本项目采用 | 依据 |
|----|------------|------------|------|
| 主色 | `#0F172A` | `#1E40AF` | 基线第四节：主色只取一个，机构识别色（深蓝） |
| 背景 | `#020617`（深） | `#F7F8F8`（浅） | 基线第四节中性色表；深色模式须走独立令牌 |
| 正文色 | `#F8FAFC` | `#1A1F24` | 基线第四节「主文字，不用纯黑」 |
| 语义四色 | 仅 destructive | danger / warning / success / info 四色齐全 | 基线第四节语义四色表 |
| 降级态 | 无 | `status-degraded` 单列 | 只标注 `answer_source=retrieval_only` |
| 字体 | JetBrains Mono（联网加载） | 中文系统栈 + 系统等宽 | 基线第二节「不引入需要联网加载的中文字体」 |
| 间距 | 2 / 4 / 8 / 12 / 16 / 24 / 32 | 4 / 8 / 12 / 16 / 20 / 24 / 32 / 40 | 基线第三节 4 基数、8 主格 |
| 终端角色 | 无 | 六类语义角色 + ANSI 槽位 | 本轮形态为终端 + 导出包 |
