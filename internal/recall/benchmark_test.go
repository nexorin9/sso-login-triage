package recall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sso-login-triage/internal/answer"
	"sso-login-triage/tests/gold"
)

const minTopKHitRate = 0.80

// benchmarkDocs 从历史工单导出构造召回语料（只用于鲁棒性/命中率回放，不进金标准）。
func benchmarkDocs(t *testing.T) []Doc {
	t.Helper()
	path := filepath.Join("..", "..", "tests", "fixtures", "tickets_export_10rows.csv")
	res, err := answer.ParseTicketExport(path)
	if err != nil {
		t.Fatal(err)
	}
	docs := []Doc{}
	for i, tk := range res.Tickets {
		text := tk.SymptomText + " " + strings.Join(tk.Keywords, " ") + " " + strings.Join(tk.ResolutionSteps, " ")
		docs = append(docs, Doc{
			ID: fmt.Sprintf("bd%d", i), Text: text, TicketID: tk.TicketID,
			SymptomClass: tk.SymptomClass, SecurityClass: securityOf(tk.SymptomClass),
			Timestamp: "2026-11-19T08:00:00+08:00",
		})
	}
	return docs
}

func securityOf(class string) string {
	switch class {
	case "account_locked", "credential_misuse", "unauthorized":
		return class
	default:
		return ""
	}
}

// hitAtTopK 判断 topK 候选中是否含期望症状类的文档。
func hitAtTopK(cands []Candidate, wantClass string) bool {
	for _, c := range cands {
		if c.Doc.SymptomClass == wantClass {
			return true
		}
	}
	return false
}

func TestBenchmark(t *testing.T) {
	cases, err := gold.LoadCases(filepath.Join("..", "..", "tests", "gold", "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	// 取 20 个正例回放（source_class = audit_log / audit_plus_ticket）。
	replay := []gold.Case{}
	for _, c := range cases {
		if !c.IsNegative && len(replay) < 20 {
			replay = append(replay, c)
		}
	}
	if len(replay) < 20 {
		t.Fatalf("回放用例不足：%d", len(replay))
	}
	docs := benchmarkDocs(t)

	eventCodes := []string{"PASSWORD_MISMATCH", "CAS_TICKET_EXPIRED", "ACCOUNT_LOCKED", "CREDENTIAL_MISUSE", "UNAUTHORIZED_ACCESS"}
	idx := &RecallIndex{
		Docs:    docs,
		BM25:    NewBM25Index(docs, DefaultBM25Params()),
		Literal: NewLiteralTable(docs, eventCodes),
		// 无真实 embedding：向量路标 unavailable，验证「一路不可用不拖累其它路」。
		Vector: UnavailableVectorIndex("测试环境无 embedding 端点"),
	}
	topK := 4
	batchTime, _ := time.Parse(time.RFC3339, "2026-11-19T08:00:00+08:00")

	bmHits, fuseHits := 0, 0
	var bmMissed, fuseMissed []string
	for _, c := range replay {
		query := c.Input.RawSay + " " + c.Input.Event.RawMessage
		// 配置 A：纯 BM25。
		bmTop := SliceFromHits(idx.BM25.Search(query, topK), docs)
		if hitAtTopK(bmTop, c.ExpectedCluster) {
			bmHits++
		} else {
			bmMissed = append(bmMissed, c.CaseID)
		}
		// 配置 B：三路 RRF 融合（向量路不可用，BM25 + literal 参与）。
		res := Execute(idx, query, ExecutorOptions{TopKPerRoute: 10, QueryCodes: []string{c.Input.Event.EventCode}})
		Fuse(res, 60)
		Rank(res, DefaultRankWeights(), batchTime)
		top := Slice(res, topK)
		if hitAtTopK(top.Candidates, c.ExpectedCluster) {
			fuseHits++
		} else {
			fuseMissed = append(fuseMissed, c.CaseID)
		}
	}

	bmRate := float64(bmHits) / float64(len(replay))
	fuseRate := float64(fuseHits) / float64(len(replay))
	if fuseRate < minTopKHitRate {
		t.Errorf("三路融合 topK 命中率 %.3f < %.2f，未命中：%v", fuseRate, minTopKHitRate, fuseMissed)
	}

	writeBenchmarkReport(t, len(replay), bmRate, fuseRate, bmHits, fuseHits, bmMissed, fuseMissed)
}

// SliceFromHits 把 BM25 命中转成 Candidate（供纯 BM25 基线对比）。
func SliceFromHits(hits []BM25Hit, docs []Doc) []Candidate {
	out := []Candidate{}
	for _, h := range hits {
		out = append(out, Candidate{Doc: h.Doc, Scores: map[string]float64{"bm25": h.Score}})
	}
	return out
}

func writeBenchmarkReport(t *testing.T, n int, bmRate, fuseRate float64, bmHits, fuseHits int, bmMissed, fuseMissed []string) {
	t.Helper()
	dir := filepath.Join("..", "..", "reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("# 召回质量 benchmark\n\n")
	fmt.Fprintf(&b, "回放集：金标准正例 %d 例（tests/gold/cases.jsonl，人工标注）；语料：历史工单 10 条。\n", n)
	fmt.Fprintf(&b, "stress 生成数据不参与本判定。topK=4。\n\n")
	b.WriteString("| 配置 | topK 命中数 | 命中率 | 门槛 |\n|---|---|---|---|\n")
	fmt.Fprintf(&b, "| 仅 BM25 基线 | %d/%d | %.3f | 参考 |\n", bmHits, n, bmRate)
	fmt.Fprintf(&b, "| 三路 RRF 融合 | %d/%d | %.3f | ≥ %.2f |\n\n", fuseHits, n, fuseRate, minTopKHitRate)
	fmt.Fprintf(&b, "命中率差：%.3f（融合 - BM25）。\n\n", fuseRate-bmRate)
	fmt.Fprintf(&b, "BM25 未命中 case_id：%s\n\n", strings.Join(bmMissed, "、"))
	fmt.Fprintf(&b, "融合未命中 case_id：%s\n", strings.Join(fuseMissed, "、"))
	// 写独立召回段，eval_test 会把它合并进 gold-matrix.md（两个包并行跑，避免互相覆盖）。
	rbPath := filepath.Join(dir, "recall-benchmark.md")
	if err := os.WriteFile(rbPath, []byte("## 召回质量 benchmark\n\n"+strings.TrimPrefix(b.String(), "# 召回质量 benchmark\n\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	// 同时保留一份独立完整报告，便于单独查阅。
	if err := os.WriteFile(filepath.Join(dir, "gold-matrix.md"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
