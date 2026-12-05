package answer

import (
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestGenerate(t *testing.T) {
	topK := []model.Evidence{
		{TicketID: "TK-001", LineNo: 3, Snippet: "CAS ticket 已过期"},
		{TicketID: "TK-002", LineNo: 7, Snippet: "工牌状态未刷新"},
		{TicketID: "TK-003", LineNo: 9, Snippet: "客户端时间偏差"},
	}
	reasons := ReasonsFromCandidates(topK)
	g := Generate(GenInput{
		ClusterID: "c1", ClusterClass: "cas_ticket_expired",
		TopK: topK, Reasons: reasons, Reply: "请重新登录后再试。",
	})
	ans := g.Answer
	if len(ans.Reasons) != 3 {
		t.Errorf("应含三个原因，实际 %d", len(ans.Reasons))
	}
	if ans.Reply != "请重新登录后再试。" {
		t.Errorf("回复文本错误：%s", ans.Reply)
	}
	// 三个原因与排序前三候选一致。
	for i, e := range topK {
		if ans.Reasons[i] != e.Snippet {
			t.Errorf("原因 %d 与候选不一致：%q vs %q", i, ans.Reasons[i], e.Snippet)
		}
	}
	// 引用块每条带 ticket_id 与 line_no。
	for i, ev := range ans.Evidence {
		if ev.TicketID == "" || ev.LineNo <= 0 {
			t.Errorf("引用 %d 缺 ticket_id/line_no：%+v", i, ev)
		}
	}
}

func TestGenerateNoAgentWords(t *testing.T) {
	g := Generate(GenInput{
		ClusterID: "c1", Reasons: []string{"密码输错"},
		Reply: "系统认为应该重置密码，模型认为需要联系管理员。",
	})
	if strings.Contains(g.Answer.Reply, "系统认为") || strings.Contains(g.Answer.Reply, "模型认为") {
		t.Errorf("不应出现代称：%s", g.Answer.Reply)
	}
}

func TestGenerateTruncate(t *testing.T) {
	long := strings.Repeat("原", 200)
	g := Generate(GenInput{
		ClusterID: "c1", Reasons: []string{long}, Reply: strings.Repeat("答", 500),
	})
	if g.Truncated < 2 {
		t.Errorf("超长原因与回复应被截断并计数，实际 %d", g.Truncated)
	}
	if len([]rune(g.Answer.Reply)) > 301 {
		t.Error("回复超长未被截断")
	}
}
