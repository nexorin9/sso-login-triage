package answer

import (
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestCitation(t *testing.T) {
	lines := BuildSourceLines([]model.AuditEvent{
		{SourceLineNo: 3, Timestamp: "2026-11-19T08:00:00+08:00"},
		{SourceLineNo: 7, Timestamp: "2026-11-19T08:05:00+08:00"},
	})
	tickets := BuildTicketSet([]string{"TK-001", "TK-002"})

	// 三来源齐全的答复通过。
	ans := model.Answer{
		ClusterID: "c1", Reasons: []string{"ticket 已过期"},
		Evidence: []model.Evidence{
			{TicketID: "TK-001", LineNo: 3, Snippet: "重新登录"},
			{TicketID: "TK-002", LineNo: 7, Snippet: "刷新工牌"},
		},
	}
	check := ValidateCitations(&ans, lines, tickets)
	if !check.Passed || !Renderable(check) || ans.CitationFailed {
		t.Errorf("合规答复应通过：%+v ans=%+v", check, ans)
	}

	// 伪造行号被拒并报出具体行号。
	bad := model.Answer{ClusterID: "c2", Reasons: []string{"原因"},
		Evidence: []model.Evidence{{TicketID: "TK-001", LineNo: 999, Snippet: "x"}}}
	check2 := ValidateCitations(&bad, lines, tickets)
	if check2.Passed || len(check2.BadLines) == 0 || check2.BadLines[0] != 999 {
		t.Errorf("伪造行号 999 应被拒并报出：%+v", check2)
	}
}

func TestCitationUnboundStepDropped(t *testing.T) {
	lines := map[int]SourceLine{3: {LineNo: 3, Timestamp: "2026-11-19T08:00"}}
	// 无证据绑定（Evidence 为空）→ 处置步骤被丢弃。
	ans := model.Answer{ClusterID: "c1", Reasons: []string{"自造步骤：重启服务器"}}
	check := ValidateCitations(&ans, lines, BuildTicketSet([]string{"TK-001"}))
	if check.Passed || check.DroppedSteps != 1 || !ans.CitationFailed {
		t.Errorf("未绑定处置步骤应被丢弃并计数：%+v", check)
	}
	if len(ans.Reasons) != 0 {
		t.Errorf("未绑定步骤应从答复里消失，实际：%v", ans.Reasons)
	}
	if !strings.Contains(check.Reason, "未绑定") {
		t.Errorf("应留痕原因：%s", check.Reason)
	}
}

func TestCitationUnknownTicket(t *testing.T) {
	lines := map[int]SourceLine{3: {LineNo: 3, Timestamp: "x"}}
	ans := model.Answer{ClusterID: "c1", Reasons: []string{"原因"},
		Evidence: []model.Evidence{{TicketID: "TK-FAKE", LineNo: 3, Snippet: "x"}}}
	check := ValidateCitations(&ans, lines, BuildTicketSet([]string{"TK-001"}))
	if check.Passed || check.DroppedSteps < 1 {
		t.Errorf("未知工单号应被拒：%+v", check)
	}
}
