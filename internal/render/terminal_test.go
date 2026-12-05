package render

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func alwaysRenderer(t *testing.T) *Renderer {
	t.Helper()
	r, err := New(ModeAlways)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func plainRenderer(t *testing.T) *Renderer {
	t.Helper()
	r, err := New(ModeNever)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSixTerminalStates(t *testing.T) {
	r := alwaysRenderer(t)
	cases := []struct {
		state TerminalState
		want  string
	}{
		{StateNormal, "正常"},
		{StateEmpty, "本批次无登录失败流水"},
		{StateError, "缺失列名"},
		{StateDegraded, "本批答复未经模型生成"},
		{StatePending, "待勾选"},
		{StateWritten, "已拿到回执"},
	}
	for _, tc := range cases {
		t.Run(string(tc.state), func(t *testing.T) {
			v := View{
				State: tc.state, Batch: "2026-11-19", EventCount: 12, ClusterCount: 3,
				RouteCounts: map[string]int{"cluster": 3},
				MissingColumns: []string{"timestamp"}, ActualColumns: []string{"user", "ip"},
				DegradedReason: "model unreachable", PendingCount: 3, ReceiptCount: 2,
			}
			got := RenderState(r, v)
			if !strings.Contains(got, tc.want) {
				t.Errorf("状态 %s 缺少文案 %q：%s", tc.state, tc.want, got)
			}
		})
	}
	if len(TerminalStates) != 6 {
		t.Errorf("六态应齐备：%v", TerminalStates)
	}
}

func TestEmptyAndErrorGiveNextAction(t *testing.T) {
	r := plainRenderer(t)
	empty := RenderState(r, View{State: StateEmpty, Batch: "2026-11-19"})
	if !strings.Contains(empty, "下一步") || !strings.Contains(empty, "--date") {
		t.Errorf("空态应给下一步动作：%s", empty)
	}
	errOut := RenderState(r, View{State: StateError, Batch: "2026-11-19",
		MissingColumns: []string{"timestamp"}, ActualColumns: []string{"user", "ip"}})
	if !strings.Contains(errOut, "下一步") || !strings.Contains(errOut, "--encoding") {
		t.Errorf("错态应给下一步动作与编码建议：%s", errOut)
	}
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestNoColorOutputsNoANSI(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	r, err := NewFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range TerminalStates {
		out := RenderState(r, View{State: st, Batch: "2026-11-19", PendingCount: 2, ReceiptCount: 2})
		if ansiPattern.MatchString(out) {
			t.Errorf("NO_COLOR 下状态 %s 不应有 ANSI 转义：%q", st, out)
		}
	}
	// 纯文本标记仍保留（状态可辨，不靠颜色单独承载含义）。
	if got := RenderState(r, View{State: StateWritten, Batch: "b", ReceiptCount: 1}); !strings.Contains(got, "已写回") {
		t.Errorf("无色终端应保留文本标记：%s", got)
	}
}

func TestSemanticColorViaTokens(t *testing.T) {
	r := alwaysRenderer(t)
	// 错态走 danger 角色，正常态走 success 角色；两者 ANSI 码应不同且非空。
	errOut := RenderState(r, View{State: StateError, Batch: "b"})
	okOut := RenderState(r, View{State: StateNormal, Batch: "b"})
	if !ansiPattern.MatchString(errOut) || !ansiPattern.MatchString(okOut) {
		t.Fatalf("着色模式应输出 ANSI：err=%q ok=%q", errOut, okOut)
	}
	e := ansiPattern.FindString(errOut)
	o := ansiPattern.FindString(okOut)
	if e == o {
		t.Errorf("错态与正常态应使用不同语义色令牌：%s vs %s", e, o)
	}
}

func TestTableWidths(t *testing.T) {
	r := plainRenderer(t)
	headers := []string{"账号", "终端", "事件码", "症状类", "答复摘要"}
	rows := [][]string{
		{"zhangsan", "TERM-0001", "PASSWORD_ERROR_LOCKED", "密码错误", "连续五次密码错误触发账号锁定，请重置密码后重试；终端侧同时出现多条同类告警，历史工单记载需信息科重置域账号后方可恢复登录"},
		{"lisi", "TERM-0002", "CAS_TICKET_EXPIRED", "票据过期", "票据已过期"},
	}
	for _, width := range SupportedWidths {
		out := RenderTable(r, headers, rows, width)
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if utf8.RuneCountInString(line) > width {
				t.Errorf("宽度 %d 下表格溢出：%d 列 %q", width, utf8.RuneCountInString(line), line)
			}
		}
		if !strings.Contains(out, "…") && width == 80 {
			t.Errorf("80 列下长文本应截断加省略号：%s", out)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("abcdef", 4); got != "abc…" {
		t.Errorf("截断应保留 limit-1 字符加省略号：%q", got)
	}
	if got := truncateRunes("中文测试超长文本", 5); utf8.RuneCountInString(got) > 5 {
		t.Errorf("中文截断不应按字节：%q", got)
	}
	if got := truncateRunes("短", 8); got != "短" {
		t.Errorf("未超长不应改动：%q", got)
	}
}

func TestRouteLine(t *testing.T) {
	got := routeLine(View{RouteCounts: map[string]int{
		"cluster": 3, "rejected": 1, "unmapped": 2, "normal": 6,
	}})
	if !strings.Contains(got, "簇 3") || !strings.Contains(got, "拒判 1") ||
		!strings.Contains(got, "未映射 2") || !strings.Contains(got, "正常 6") {
		t.Errorf("四路分流计数不全：%s", got)
	}
}
