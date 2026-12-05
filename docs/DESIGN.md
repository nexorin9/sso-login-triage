# 设计说明 · 统一身份登录故障检索

> 形态：**批处理 CLI + 导出包**（无浏览器界面、无 HTTP 服务面、无常驻端口、单二进制）
> 视觉硬约束：`uis/UI_BASELINE.md`；令牌真源：[`../design-system/tokens.json`](../design-system/tokens.json)
> 令牌主文件：[`../design-system/MASTER.md`](../design-system/MASTER.md)

本轮没有浏览器界面，视觉决策落在两处：**终端摘要**（一线早班当场看）与 **Markdown / HTML 导出包**（粘进企业微信群与早会材料）。
下面写清「用了哪些令牌、各自管什么、哪些效果做不出来」。

---

## 一、令牌表

令牌只有一处出处：`design-system/tokens.json`。Go 端 `go:embed` 随二进制打包，终端渲染与导出包样式共用同一份值。

### 色彩（中性层 + 主色 + 语义四色 + 降级态）

| 令牌 | 值 | 用途 |
|------|----|------|
| `color.background` | `#F7F8F8` | 页面背景（导出包 HTML 片段） |
| `color.card` | `#FFFFFF` | 卡片背景 |
| `color.muted` / `color.surface-sunken` | `#F0F2F4` | 引用块底、代码块底 |
| `color.border` / `color.border-subtle` | `#E3E7EA` | 1px 分隔线 |
| `color.border-strong` | `#C9D1D8` | 表头下沿、引用块左边线 |
| `color.text-primary` | `#1A1F24` | 主文字 |
| `color.text-secondary` | `#5B6670` | 说明、时间、来源 |
| `color.text-placeholder` | `#98A2AC` | 仅占位与禁用态 |
| `color.primary` | `#1E40AF` | 全库唯一主色：主操作语义位、关键数字 |
| `color.status-danger` | `#B42318` | 失败、必须处理 |
| `color.status-warning` | `#B54708` | 待人工确认、未映射、降级 |
| `color.status-success` | `#067647` | 已导出、已闭环、已拿回执 |
| `color.status-info` | `#175CD3` | 口径说明、统计 |
| `color.status-degraded` | `#6941C6` | 降级态单列（`answer_source=retrieval_only`），不计入语义四色 |

### 字体 / 字号 / 行高 / 字重

| 令牌 | 值 | 用途 |
|------|----|------|
| `font.sans` | 系统中文栈 | 说明性文案 |
| `font.mono` | `ui-monospace` + 中文等宽兜底 | 终端与导出包正文统一等宽，数值列 `tabular-nums` |
| `fontSize.base` | 14px | 正文 |
| `fontSize.xs` / `sm` | 12 / 13px | 表头、紧凑列表 |
| `fontSize.lg` / `xl` | 16 / 20px | 区块标题 |
| `lineHeight.body` / `table` | 1.5 / 1.35 | 正文 / 表格 |
| `fontWeight.regular` / `medium` / `semibold` | 400 / 500 / 600 | 不用 700 以上（中文会糊） |

### 间距 / 圆角 / 阴影 / 动效 / 焦点环

| 组 | 令牌 | 值 |
|----|------|----|
| 间距 | `space.1 → space.10` | 4 / 8 / 12 / 16 / 20 / 24 / 32 / 40（4 基数，8 主格） |
| 圆角 | `radius.none / sm / md / lg` | 0 / 2 / 4 / 6px |
| 阴影 | `shadow.none / raised / overlay` | 无 / 轻浮起 / 浮层 |
| 动效 | `duration.1 → 4` | 120 / 180 / 240 / 320ms |
| 缓动 | `easing.enter / exit / move` | `cubic-bezier(.2,.8,.2,1)` / `cubic-bezier(.4,0,1,1)` / `ease-in-out` |
| 焦点环 | `ring.width / offset` | 2px / 2px |

---

## 二、语义色用途

| 语义 | 什么时候用 | 什么时候**不**用 |
|------|------------|------------------|
| 正常 | 批次摘要主句、判定正文 | 不拿它当「已完成」标记 |
| 提示 | 映射统计、版本与口径说明 | 不拿它装饰标题 |
| 警告 | 未映射事件码、降级行、待人工确认 | 不拿它表示「已通过」 |
| 错误 | 取数失败、写回失败、必须处理的簇 | 不拿它表示「已拒判」（拒判用文字说明） |
| 成功 | 导出完成、写回拿到回执 | 不拿它表示「判定可信」（可信度看依据） |
| 弱化 | 来源文件、时间、行号、次要说明 | 不拿它承载状态 |

**状态一律「色 + 文字标签」双编码**（WCAG 1.4.1）：色盲用户看不出红绿差别，导出包与终端摘要都同时写文字（如「未映射事件码（交人工，不进症状簇）」）。

---

## 三、六类终端状态配色

| 角色 | ANSI 槽位 | 属性 | 实际序列示例 | 落在哪 |
|------|-----------|------|--------------|--------|
| `normal` | default（不覆盖终端前景色） | — | 原文 | 批次摘要主句、判定正文 |
| `info` | blue | — | `\x1b[34m…\x1b[0m` | 映射统计行 |
| `warning` | yellow | — | `\x1b[33m…\x1b[0m` | 未映射事件码行、降级行 |
| `danger` | red | bold | `\x1b[31;1m…\x1b[0m` | 取数失败、写回失败 |
| `success` | green | — | `\x1b[32m…\x1b[0m` | 导出完成、拿到回执 |
| `muted` | default | dim | `\x1b[2m…\x1b[0m` | 路径、时间、来源 |

**用标准 ANSI 槽位而不是真彩**：标准槽位跟随终端主题（浅底 / 深底）自适应，语义四色在任何主题下都保持可读；十六进制真彩在深色终端上偏暗反而更难读。
真彩仅在 `SSO_COLOR_MODE=truecolor` 时启用，且只对语义色生效（正文色仍交给终端默认前景色）。

**降级规则**（不是「有颜色才有信息」）：

| 场景 | 表现 | 处理方式 |
|------|------|----------|
| `NO_COLOR` 非空 | 纯文本 | 不输出任何转义序列 |
| `FORCE_COLOR` / `CLICOLOR_FORCE` 非空 | 强制着色 | 管道里也着色 |
| `TERM=dumb` | 纯文本 | 不着色 |
| 输出重定向到文件 | 纯文本 | 导出包内容不受终端主题影响 |
| 令牌文件不可用 | 纯文本 + stderr 提示 | 降级不静默，`stderr` 写明原因 |

---

## 四、留白与密度

- **信息密度**：高。终端摘要每屏给全「取数行数 / 脏行 / 降级 / 映射 / 未映射 / 导出路径」六项，导出包每份答复给全「症状 → 三个原因 → 一句回复 → 引用」。
- **留白**：终端用空行分段（摘要块之间 1 行、答复条目之间 1 行），导出包用 `space.4`（16px）分块、`space.2`（8px）分条目、`space.1`（4px）分隔图标与文字。
- **一屏一个主角**：终端摘要的主角是「这批流水归成了几类、哪些要人工看」；导出包的主角是「这个症状簇最可能的原因 + 下一步动作」。
- **表格**（`clusters.csv` / `writeback_receipts.json` 的表形态）：表头 40px 高、数据行 36px（紧凑 32px）、数值列右对齐 + `tabular-nums`、长文本截断并保留原值可展开。

---

## 五、必须可达的约束

本轮**不画**现有依赖做不出的效果。以下是明确划出的边界：

| 做得到 | 做不到（本轮不做） |
|--------|-------------------|
| 终端 ANSI 语义色（标准 16 色槽位 + bold/dim） | 终端真彩渐变、终端图形化表格边框 |
| 导出包 Markdown：标题层级、表格、引用块 | 导出包内嵌动画图表（无图表库依赖） |
| 导出包内嵌 HTML 片段：卡片、表格、状态标签、焦点环 | 单页应用、路由、组件库交互 |
| 令牌驱动的间距、圆角、阴影、动效四档 | WebGL / 3D 场景、玻璃拟态、霓虹描边 |
| 图片引用：`docs/screenshots/` 真实截图 | 生成式概念图冒充实测截图 |

**图标**：CLI 形态没有图标位，语义由文字标签承担（不使用 emoji）。若后续导出包引入图标，只用图标库并与文字并排留 4px。

---

## 六、验收

```bash
cd sso-login-triage

# 令牌层测试：角色、引用解析、无色降级、TTY/非 TTY 稳定性、CSS 镜像、裸色值扫描
go test ./internal/render/... -v

# 非终端输出必须无转义序列；终端输出按语义着色
go run ./cmd/sso-triage run --audit-dir tests/samples --date 2026-11-19 --out out/2026-11-19/ | cat -v | grep -c '\^\['   # 期望 0
FORCE_COLOR=1 go run ./cmd/sso-triage run --audit-dir tests/samples --date 2026-11-19 --out out/2026-11-19/ | cat -v | grep -c '\^\['  # 期望 > 0

# UI 体检（参考库机检）
python3 ../cf_ui_ref.py --audit .
```
