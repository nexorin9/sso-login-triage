// Package render · 终端六态渲染（Task 44）。
//
// 六态：正常 / 空 / 错 / 降级 / 待确认 / 已写回。
// 颜色一律走 Renderer 的语义角色令牌；NO_COLOR / 非 TTY 输出纯文本标记。
// 空态与错态必须给下一步动作，不允许只做正常态。
// 终端宽度 80 / 100 / 120 三档，列宽不足截断并加省略号。
package render

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// TerminalState 六态枚举。
type TerminalState string

const (
	StateNormal   TerminalState = "normal"   // 有簇有答复
	StateEmpty    TerminalState = "empty"    // 无失败流水
	StateError    TerminalState = "error"    // 列名/编码/连接失败
	StateDegraded TerminalState = "degraded" // retrieval_only
	StatePending  TerminalState = "pending"  // 已生成待人工勾选
	StateWritten  TerminalState = "written"  // 已有回执号
)

// TerminalStates 六态稳定顺序（doctor 清单与测试断言用）。
var TerminalStates = []TerminalState{StateNormal, StateEmpty, StateError, StateDegraded, StatePending, StateWritten}

// View 终端视图输入。
type View struct {
	State      TerminalState
	Batch      string
	EventCount int
	ClusterCount int
	RouteCounts map[string]int
	ElapsedMS  int64
	OutDir     string
	// 错态字段。
	MissingColumns []string
	ActualColumns  []string
	EncodingHint   string
	ErrorDetail    string
	// 降级态字段。
	DegradedReason string
	// 待确认 / 已写回字段。
	PendingCount int
	ReceiptCount int
}

// RenderState 渲染六态视图。返回可直接打印的字符串（末尾带换行）。
func RenderState(r *Renderer, v View) string {
	if r == nil {
		r, _ = New(ModeNever)
	}
	var b strings.Builder
	switch v.State {
	case StateNormal:
		b.WriteString(r.Success("● 正常") + " " + headerLine(v) + "\n")
		b.WriteString(fmt.Sprintf("流水 %d 条 · 症状簇 %d 个 · 耗时 %dms\n",
			v.EventCount, v.ClusterCount, v.ElapsedMS))
		b.WriteString(routeLine(v) + "\n")
		if v.OutDir != "" {
			b.WriteString(r.Muted("产物目录："+v.OutDir) + "\n")
		}
	case StateEmpty:
		b.WriteString(r.Warning("○ 空态") + " " + headerLine(v) + "\n")
		b.WriteString("本批次无登录失败流水 → 检查 --date 与取数目录\n")
		b.WriteString(r.Info("下一步：核对 --date 是否为报障日期，确认 --audit-dir 指向当日审计流水") + "\n")
	case StateError:
		b.WriteString(r.Danger("✕ 错态") + " " + headerLine(v) + "\n")
		if v.ErrorDetail != "" {
			b.WriteString(v.ErrorDetail + "\n")
		}
		b.WriteString(fmt.Sprintf("缺失列名：%s\n", joinOrNone(v.MissingColumns)))
		b.WriteString(fmt.Sprintf("实际列名：%s\n", joinOrNone(v.ActualColumns)))
		b.WriteString(r.Info("下一步：补齐缺失列；编码无法判定时加 --encoding GB18030") + "\n")
		if v.EncodingHint != "" {
			b.WriteString(r.Muted("编码提示："+v.EncodingHint) + "\n")
		}
	case StateDegraded:
		b.WriteString(r.Warning("△ 降级") + " " + headerLine(v) + "\n")
		b.WriteString("本批答复未经模型生成（answer_source=retrieval_only），只出症状簇与 topK 原文，不写回。\n")
		if v.DegradedReason != "" {
			b.WriteString(r.Muted("降级原因："+v.DegradedReason) + "\n")
		}
		b.WriteString(r.Info("下一步：模型恢复后重跑 run；本批不触发 writeback") + "\n")
	case StatePending:
		b.WriteString(r.Warning("◐ 待确认") + " " + headerLine(v) + "\n")
		b.WriteString(fmt.Sprintf("待勾选 %d 条 · 系统建议未经人工确认，不得写回\n", v.PendingCount))
		b.WriteString(r.Info("下一步：人工核对答复与引用后，执行 writeback 子命令") + "\n")
	case StateWritten:
		b.WriteString(r.Success("✓ 已写回") + " " + headerLine(v) + "\n")
		b.WriteString(fmt.Sprintf("已拿到回执 %d 条 · 工单已建单\n", v.ReceiptCount))
		b.WriteString(r.Muted("回执明细见 out/<batch>/writeback_receipts.json") + "\n")
	default:
		b.WriteString(r.Danger("✕ 未知状态") + fmt.Sprintf(" %s\n", v.State))
		b.WriteString(r.Info("下一步：检查调用方传入的状态值") + "\n")
	}
	return b.String()
}

func headerLine(v View) string {
	if v.Batch == "" {
		return ""
	}
	return fmt.Sprintf("批次 %s", v.Batch)
}

func routeLine(v View) string {
	if len(v.RouteCounts) == 0 {
		return "四路分流：簇 0 / 拒判 0 / 未映射 0 / 正常 0"
	}
	return fmt.Sprintf("四路分流：簇 %d / 拒判 %d / 未映射 %d / 正常 %d",
		v.RouteCounts["cluster"], v.RouteCounts["rejected"],
		v.RouteCounts["unmapped"], v.RouteCounts["normal"])
}

func joinOrNone(xs []string) string {
	if len(xs) == 0 {
		return "无"
	}
	return strings.Join(xs, "、")
}

// SupportedWidths 终端宽度三档。
var SupportedWidths = []int{80, 100, 120}

// RenderTable 按宽度渲染表格。列宽不足时截断并加省略号，保证每行可见宽度 ≤ width。
// 数值列（表头含「数」「计」「耗时」）右对齐，其余左对齐。
func RenderTable(r *Renderer, headers []string, rows [][]string, width int) string {
	if r == nil {
		r, _ = New(ModeNever)
	}
	if width <= 0 {
		width = 80
	}
	n := len(headers)
	if n == 0 {
		return ""
	}
	// 先按内容自然宽度分配，再按可用宽度等比收缩。
	avail := width - 3*(n-1) // 列间分隔符 " │ " 各占 3 列
	if avail < n {
		avail = n
	}
	colWidths := make([]int, n)
	total := 0
	for i, h := range headers {
		w := utf8.RuneCountInString(h)
		for _, row := range rows {
			if i < len(row) && utf8.RuneCountInString(row[i]) > w {
				w = utf8.RuneCountInString(row[i])
			}
		}
		colWidths[i] = w
		total += w
	}
	if total > avail {
		// 收缩：按最大列优先裁减，直到总宽合规。
		for total > avail {
			maxIdx, maxW := 0, 0
			for i, w := range colWidths {
				if w > maxW {
					maxIdx, maxW = i, w
				}
			}
			if maxW <= 1 {
				break
			}
			colWidths[maxIdx]--
			total--
		}
	}
	var b strings.Builder
	b.WriteString(formatRow(r, headers, colWidths, true) + "\n")
	for _, row := range rows {
		b.WriteString(formatRow(r, row, colWidths, false) + "\n")
	}
	return b.String()
}

func formatRow(r *Renderer, cells []string, widths []int, header bool) string {
	parts := make([]string, len(widths))
	for i, w := range widths {
		s := ""
		if i < len(cells) {
			s = cells[i]
		}
		s = truncateRunes(s, w)
		pad := strings.Repeat(" ", w-utf8.RuneCountInString(s))
		numeric := !header && (strings.Contains(cellsAt(cells, i), "耗时") || isNumeric(s))
		if numeric {
			parts[i] = pad + s
		} else {
			parts[i] = s + pad
		}
	}
	line := r.Normal(strings.Join(parts, " │ "))
	return line
}

func cellsAt(cells []string, i int) string {
	if i < len(cells) {
		return cells[i]
	}
	return ""
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// truncateRunes 按 rune 截断，超长加省略号（…），结果 rune 数不超过 limit。
func truncateRunes(s string, limit int) string {
	rs := []rune(s)
	if len(rs) <= limit {
		return s
	}
	if limit <= 1 {
		return "…"[:min(3, len("…"))]
	}
	return string(rs[:limit-1]) + "…"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
