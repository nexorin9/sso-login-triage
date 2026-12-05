package gold

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sso-login-triage/internal/classify"
	"sso-login-triage/internal/ingest"
)

// 夹具路径：go test 的工作目录是本包目录。
const (
	casesPath    = "cases.jsonl"
	snapshotPath = "archived_export_2026-11-19.csv"
	mapPath      = "../../configs/cluster_map.yaml"
)

// concurrentWindow 并发共用的判定时间窗（与映射表里由信息科填写的阈值同量级）。
const concurrentWindow = 10 * time.Minute

func loadFixture(t *testing.T) []Case {
	t.Helper()
	cases, err := LoadCases(casesPath)
	if err != nil {
		t.Fatalf("载入金标准夹具失败：%v", err)
	}
	return cases
}

// TestGoldFixtureStructure 规模、负样本占比、必填字段、case_id 唯一性。
// 缺任一条即失败：这条是整个金标准的地基。
func TestGoldFixtureStructure(t *testing.T) {
	cases := loadFixture(t)

	if err := Validate(cases); err != nil {
		t.Fatalf("金标准夹具校验未通过：%v", err)
	}

	if len(cases) < MinCases {
		t.Fatalf("金标准规模 %d < 门槛 %d", len(cases), MinCases)
	}

	negatives := 0
	for _, c := range cases {
		if c.IsNegative {
			negatives++
		}
	}
	ratio := float64(negatives) / float64(len(cases))
	if ratio < MinNegativeRatio {
		t.Fatalf("负样本占比 %.3f < 门槛 %.2f（%d/%d）", ratio, MinNegativeRatio, negatives, len(cases))
	}
	t.Logf("金标准 %d 例：正例 %d，负例 %d（占比 %.1f%%）", len(cases), len(cases)-negatives, negatives, ratio*100)

	// 必填字段逐条点名，便于改标注时定位。
	for _, c := range cases {
		if strings.TrimSpace(c.CaseID) == "" {
			t.Fatal("存在 case_id 为空的样例")
		}
		if strings.TrimSpace(c.Input.Event.Timestamp) == "" {
			t.Fatalf("%s：input.event.timestamp 为空", c.CaseID)
		}
		if strings.TrimSpace(c.Input.Event.EventCode) == "" {
			t.Fatalf("%s：input.event.event_code 为空", c.CaseID)
		}
		if strings.TrimSpace(c.Input.RawSay) == "" {
			t.Fatalf("%s：input.一线原话 为空", c.CaseID)
		}
		if strings.TrimSpace(c.ExpectedBasis) == "" {
			t.Fatalf("%s：expected_basis 为空", c.CaseID)
		}
		if strings.TrimSpace(c.Annotator) == "" || strings.TrimSpace(c.Agreement) == "" {
			t.Fatalf("%s：annotator / agreement 为空", c.CaseID)
		}
	}

	// case_id 唯一。
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.CaseID] {
			t.Fatalf("case_id 重复：%s", c.CaseID)
		}
		seen[c.CaseID] = true
	}
}

// TestGoldNegativeKinds 负样本六类收录标准的条数下限。
func TestGoldNegativeKinds(t *testing.T) {
	cases := loadFixture(t)
	counts := KindCounts(cases)

	for _, kind := range SortKinds(counts) {
		t.Logf("负样本子类 %-28s %d 条", kind, counts[kind])
	}
	for kind, min := range kindMinimum {
		if counts[kind] < min {
			t.Fatalf("负样本子类 %q 只有 %d 条，门槛 %d 条", kind, counts[kind], min)
		}
	}
}

// TestGoldSnapshotIntegrity 每条标注的 source_line_no 必须点回归档快照的同一行。
// 这是 R6「答复引用必须点得回原始记录」在金标准层的地基。
func TestGoldSnapshotIntegrity(t *testing.T) {
	cases := loadFixture(t)
	rows, err := LoadSnapshot(snapshotPath)
	if err != nil {
		t.Fatalf("载入归档快照失败：%v", err)
	}
	byLine := map[int]SnapshotRow{}
	for _, row := range rows {
		byLine[row.LineNo] = row
	}

	for _, c := range cases {
		row, ok := byLine[c.Input.Event.SourceLineNo]
		if !ok {
			t.Fatalf("%s：source_line_no=%d 在归档快照里不存在", c.CaseID, c.Input.Event.SourceLineNo)
		}
		ev := c.Input.Event
		mismatch := []string{}
		if row.Event.Timestamp != ev.Timestamp {
			mismatch = append(mismatch, "timestamp")
		}
		if row.Event.AccountID != ev.AccountID {
			mismatch = append(mismatch, "account_id")
		}
		if row.Event.ClientIP != ev.ClientIP {
			mismatch = append(mismatch, "client_ip")
		}
		if row.Event.TerminalID != ev.TerminalID {
			mismatch = append(mismatch, "terminal_id")
		}
		if row.Event.EventCode != ev.EventCode {
			mismatch = append(mismatch, "event_code")
		}
		if row.Event.Outcome != ev.Outcome {
			mismatch = append(mismatch, "outcome")
		}
		if row.Event.RawMessage != ev.RawMessage {
			mismatch = append(mismatch, "raw_message")
		}
		if len(mismatch) > 0 {
			t.Fatalf("%s：第 %d 行与标注不一致，字段差异 %s",
				c.CaseID, ev.SourceLineNo, strings.Join(mismatch, "、"))
		}
	}
	t.Logf("行号锚点核对通过：%d 条标注全部点得回归档快照", len(cases))
}

// TestGoldTerminalBinding 同终端多账号只应出现在专门的拒判样例上。
func TestGoldTerminalBinding(t *testing.T) {
	cases := loadFixture(t)
	rows, err := LoadSnapshot(snapshotPath)
	if err != nil {
		t.Fatalf("载入归档快照失败：%v", err)
	}
	accounts := AccountsOnTerminal(rows)

	for _, c := range cases {
		term := c.Input.Event.TerminalID
		n := len(accounts[term])
		switch c.NegativeKind {
		case KindMultiAcctOnTerm:
			if n < 2 {
				t.Fatalf("%s：判为同终端多账号，但终端 %s 在快照里只有 %d 个账号",
					c.CaseID, term, n)
			}
		default:
			if n > 1 {
				t.Fatalf("%s：终端 %s 在快照里有 %d 个账号，但该样例并非同终端多账号拒判样例",
					c.CaseID, term, n)
			}
		}
	}
}

// TestGoldConcurrentEvidence 并发共用样例必须在快照里能找到窗口内的多终端成功认证。
func TestGoldConcurrentEvidence(t *testing.T) {
	cases := loadFixture(t)
	rows, err := LoadSnapshot(snapshotPath)
	if err != nil {
		t.Fatalf("载入归档快照失败：%v", err)
	}

	// account_id → 成功认证的 (终端, 时间) 列表。
	type hit struct {
		term string
		at   time.Time
	}
	success := map[string][]hit{}
	for _, row := range rows {
		if !strings.EqualFold(strings.TrimSpace(row.Event.Outcome), "SUCCESS") {
			continue
		}
		at, err := ingest.ParseTimestamp(row.Event.Timestamp)
		if err != nil {
			t.Fatalf("归档快照第 %d 行时间戳无法解析：%v", row.LineNo, err)
		}
		acct := strings.TrimSpace(row.Event.AccountID)
		success[acct] = append(success[acct], hit{term: row.Event.TerminalID, at: at})
	}

	found := 0
	for _, c := range cases {
		if c.NegativeKind != KindConcurrentShare {
			continue
		}
		found++
		at, err := ingest.ParseTimestamp(c.Input.Event.Timestamp)
		if err != nil {
			t.Fatalf("%s：时间戳无法解析：%v", c.CaseID, err)
		}
		terms := map[string]bool{}
		for _, h := range success[c.Input.Event.AccountID] {
			if h.at.Sub(at) > concurrentWindow || at.Sub(h.at) > concurrentWindow {
				continue
			}
			terms[h.term] = true
		}
		if len(terms) < 2 {
			t.Fatalf("%s：判为跨终端并发共用，但窗口 %s 内只找到 %d 个终端的成功认证",
				c.CaseID, concurrentWindow, len(terms))
		}
	}
	if found == 0 {
		t.Fatal("夹具里没有并发共用样例，收录标准未覆盖")
	}
	t.Logf("并发共用证据核对通过：%d 条样例在窗口内均有 ≥2 个终端的成功认证", found)
}

// TestGoldEventCodeAlignment 事件码与院内映射表的关系必须与标注一致：
// 应判不出的样例其事件码确实不在映射表里；可判定的样例其事件码确实在映射表里。
func TestGoldEventCodeAlignment(t *testing.T) {
	cases := loadFixture(t)
	lookup, err := classify.LoadLookup(mapPath)
	if err != nil {
		t.Fatalf("载入事件码映射表失败：%v", err)
	}

	for _, c := range cases {
		_, ok := lookup.Lookup(c.Input.Event.EventCode)
		switch c.NegativeKind {
		case KindUnmapped:
			if ok {
				t.Fatalf("%s：判为未映射事件码，但 %s 已在映射表 %s 里，请改标注或改映射表",
					c.CaseID, c.Input.Event.EventCode, lookup.Version())
			}
		case KindNormalMixedIn:
			// 正常登录的判据是 outcome=SUCCESS，与事件码是否登记无关。
			if !strings.EqualFold(strings.TrimSpace(c.Input.Event.Outcome), "SUCCESS") {
				t.Fatalf("%s：判为正常登录，但 outcome=%s", c.CaseID, c.Input.Event.Outcome)
			}
		default:
			if !ok {
				t.Fatalf("%s：期望可判定，但事件码 %s 不在映射表 %s 里",
					c.CaseID, c.Input.Event.EventCode, lookup.Version())
			}
		}
	}
	t.Logf("事件码对齐核对通过（映射表 %s，%d 条）", lookup.Version(), lookup.Size())
}

// TestGoldValidatorRejects 校验器必须真的会拒：规模不足、负样本占比不足、必填字段为空，
// 三类坏夹具都要报错，不给「差不多齐了」的假通过。
func TestGoldValidatorRejects(t *testing.T) {
	cases := loadFixture(t)

	t.Run("规模不足", func(t *testing.T) {
		err := Validate(cases[:MinCases-1])
		if err == nil {
			t.Fatal("规模不足的夹具竟通过了校验")
		}
		if !strings.Contains(err.Error(), "规模不足") {
			t.Fatalf("报错未点名规模：%v", err)
		}
	})

	t.Run("负样本占比不足", func(t *testing.T) {
		var positives []Case
		for _, c := range cases {
			if !c.IsNegative {
				positives = append(positives, c)
			}
		}
		bad := make([]Case, 0, MinCases)
		for i := 0; i < MinCases; i++ {
			c := positives[i%len(positives)]
			c.CaseID = fmt.Sprintf("BAD-POSITIVE-%04d", i+1)
			bad = append(bad, c)
		}
		err := Validate(bad)
		if err == nil {
			t.Fatal("负样本占比不足的夹具竟通过了校验")
		}
		if !strings.Contains(err.Error(), "负样本占比不足") {
			t.Fatalf("报错未点名负样本占比：%v", err)
		}
	})

	t.Run("必填字段为空", func(t *testing.T) {
		for _, field := range []string{"timestamp", "event_code", "say", "basis"} {
			bad := append([]Case(nil), cases...)
			switch field {
			case "timestamp":
				bad[0].Input.Event.Timestamp = ""
			case "event_code":
				bad[0].Input.Event.EventCode = ""
			case "say":
				bad[0].Input.RawSay = ""
			case "basis":
				bad[0].ExpectedBasis = ""
			}
			err := Validate(bad)
			if err == nil {
				t.Fatalf("%s 为空的夹具竟通过了校验", field)
			}
			if !strings.Contains(err.Error(), "为空") {
				t.Fatalf("%s 为空的报错未点名字段：%v", field, err)
			}
		}
	})

	t.Run("case_id 重复", func(t *testing.T) {
		bad := append([]Case(nil), cases...)
		bad[1].CaseID = bad[0].CaseID
		err := Validate(bad)
		if err == nil {
			t.Fatal("case_id 重复的夹具竟通过了校验")
		}
		if !strings.Contains(err.Error(), "重复") {
			t.Fatalf("报错未点名重复：%v", err)
		}
	})

	t.Run("负样本子类条数不足", func(t *testing.T) {
		bad := make([]Case, 0, len(cases))
		dropped := false
		for _, c := range cases {
			// 只少一条，保证先触发的是「子类条数不足」而不是占比不足。
			if !dropped && c.NegativeKind == KindUnmapped {
				dropped = true
				continue
			}
			bad = append(bad, c)
		}
		err := Validate(bad)
		if err == nil {
			t.Fatal("负样本子类条数不足的夹具竟通过了校验")
		}
		if !strings.Contains(err.Error(), "负样本子类") {
			t.Fatalf("报错未点名负样本子类：%v", err)
		}
	})
}

// TestGoldFixtureNotGeneratedByRules 夹具里不能出现「由规则生成器自产」的痕迹：
// 标注必须是人写的判据——每条都要写明依据，且负样本必须写清为什么不判。
func TestGoldFixtureNotGeneratedByRules(t *testing.T) {
	cases := loadFixture(t)
	for _, c := range cases {
		if c.ExpectedBasis == "" {
			t.Fatalf("%s：缺 expected_basis", c.CaseID)
		}
		if c.IsNegative && len(c.ExpectedBasis) < 12 {
			t.Fatalf("%s：负样本的 expected_basis 过短 %q，未写清为什么不判",
				c.CaseID, c.ExpectedBasis)
		}
	}
}

// TestGoldFilesExist 夹具文件必须在（发布前清理不得误删金标准）。
func TestGoldFilesExist(t *testing.T) {
	for _, name := range []string{casesPath, snapshotPath, "README.md", "baseline.md"} {
		if _, err := os.Stat(filepath.Clean(name)); err != nil {
			t.Fatalf("金标准目录缺少文件 %s：%v", name, err)
		}
	}
}
