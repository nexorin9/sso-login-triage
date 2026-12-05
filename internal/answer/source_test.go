package answer

import (
	"path/filepath"
	"strings"
	"testing"
)

func fixtureTickets() string {
	return filepath.Join("..", "..", "tests", "fixtures", "tickets_export_10rows.csv")
}

func TestSourceParse(t *testing.T) {
	res, err := ParseTicketExport(fixtureTickets())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tickets) != 10 {
		t.Fatalf("工单数 %d，期望 10", len(res.Tickets))
	}
	if res.SkippedTitleRows < 1 {
		t.Error("合并标题行应被跳过并计数")
	}

	// 多行处置步骤被完整解析为步骤数组。
	t1 := res.Tickets[0]
	if t1.TicketID != "TK-000123" {
		t.Errorf("首条工单号 %q", t1.TicketID)
	}
	if len(t1.ResolutionSteps) != 3 {
		t.Errorf("多行处置步骤应为 3 步，实际 %d：%v", len(t1.ResolutionSteps), t1.ResolutionSteps)
	}

	// 空处置步骤被计数而非报错。
	if res.EmptySteps < 1 {
		t.Errorf("空处置步骤应计数，实际 %d", res.EmptySteps)
	}
}

func TestSourceBOMAndLeadingZero(t *testing.T) {
	res, err := ParseTicketExport(fixtureTickets())
	if err != nil {
		t.Fatal(err)
	}
	// BOM 被剥掉：首条工单号不含 BOM。
	for _, tk := range res.Tickets {
		if strings.Contains(tk.TicketID, "\ufeff") {
			t.Errorf("工单号不应含 BOM：%q", tk.TicketID)
		}
	}
	// 前导零工单号：展示值保留原样，规范化键去前导零。
	var found bool
	for _, tk := range res.Tickets {
		if tk.TicketID == "000125" {
			found = true
			if tk.TicketKey != "125" {
				t.Errorf("规范化键应去前导零，实际 %q", tk.TicketKey)
			}
		}
	}
	if !found {
		t.Error("前导零工单号 000125 应保留展示值")
	}
}

func TestNormalizeTicketKey(t *testing.T) {
	cases := map[string]string{
		"TK-000123": "123",
		"000125":    "125",
		"TK-00125":  "125",
		"INC-0009":  "9",
	}
	for in, want := range cases {
		if got := NormalizeTicketKey(in); got != want {
			t.Errorf("NormalizeTicketKey(%q)=%q，期望 %q", in, got, want)
		}
	}
}

func TestTicketsToDocs(t *testing.T) {
	res, _ := ParseTicketExport(fixtureTickets())
	docs := TicketsToDocs(res.Tickets)
	if len(docs) == 0 {
		t.Error("应产出可灌索引的证据文档")
	}
	for _, d := range docs {
		if d.TicketID == "" {
			t.Error("每条证据都应绑定 ticket_id")
		}
	}
}
