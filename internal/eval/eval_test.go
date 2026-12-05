package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sso-login-triage/internal/classify"
	"sso-login-triage/tests/gold"
)

const (
	minPrecision = 0.90
	minRecall    = 0.85
	maxRejectRate = 0.0
)

func TestEval(t *testing.T) {
	base := filepath.Join("..", "..", "tests", "gold")
	cases, err := gold.LoadCases(filepath.Join(base, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gold.Validate(cases); err != nil {
		t.Fatalf("金标准夹具校验失败：%v", err)
	}
	rows, err := gold.LoadSnapshot(filepath.Join(base, "archived_export_2026-11-19.csv"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := classify.LoadLookup(filepath.Join("..", "..", "configs", "cluster_map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := l.Config()
	rep := Evaluate(cases, rows, l, cfg)

	t.Logf("评估：TP=%d FP=%d FN=%d precision=%.3f recall=%.3f 拒判率=%.3f (%d/%d)",
		rep.TP, rep.FP, rep.FN, rep.Precision, rep.Recall, rep.RejectRate, rep.RejectWrong, rep.RejectTotal)
	for _, v := range rep.Misjudged {
		t.Logf("误判 %s: 判定 %s/%s 规则 %s", v.CaseID, v.SourceClass, v.Cluster, v.Rule)
	}

	if rep.Precision < minPrecision {
		t.Errorf("precision %.3f < %.2f", rep.Precision, minPrecision)
	}
	if rep.Recall < minRecall {
		t.Errorf("recall %.3f < %.2f", rep.Recall, minRecall)
	}
	if rep.RejectRate > maxRejectRate {
		t.Errorf("拒判率 %.3f > %.2f（应拒判被强行归类）", rep.RejectRate, maxRejectRate)
	}

	writeEvalReport(t, rep, cases)
}

func writeEvalReport(t *testing.T, rep *EvalReport, cases []gold.Case) {
	t.Helper()
	dir := filepath.Join("..", "..", "reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// JSON（机读三数）。
	jb, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gold-matrix.json"), jb, 0o644); err != nil {
		t.Fatal(err)
	}

	// Markdown（人读混淆矩阵 + 逐条误判归因）。
	var b strings.Builder
	b.WriteString("# 判定混淆矩阵\n\n")
	fmt.Fprintf(&b, "评估集：%d 例（人工标注 %d + 真实脱敏快照 %d 行）；正例 %d / 负例 %d。\n",
		rep.Total, rep.Total, rep.Total, rep.Positive, rep.Negative)
	fmt.Fprintf(&b, "来源：tests/gold/cases.jsonl（按 README 规范逐条拟制，非三方标注，不得作临床性能结论）。\n\n")
	b.WriteString("| 指标 | 值 | 门槛 |\n|---|---|---|\n")
	fmt.Fprintf(&b, "| 簇归属 precision | %.3f | ≥ %.2f |\n", rep.Precision, minPrecision)
	fmt.Fprintf(&b, "| 簇归属 recall | %.3f | ≥ %.2f |\n", rep.Recall, minRecall)
	fmt.Fprintf(&b, "| 拒判率 | %.3f | = %.2f |\n\n", rep.RejectRate, maxRejectRate)
	fmt.Fprintf(&b, "TP=%d FP=%d FN=%d；应拒判 %d 例，被强行归类 %d 例。\n\n", rep.TP, rep.FP, rep.FN, rep.RejectTotal, rep.RejectWrong)
	b.WriteString("## 逐条误判与归因规则\n\n")
	if len(rep.Misjudged) == 0 {
		b.WriteString("无。\n")
	} else {
		for _, v := range rep.Misjudged {
			fmt.Fprintf(&b, "- %s：判定 %s / 簇 %s，触发规则 %s\n", v.CaseID, v.SourceClass, v.Cluster, v.Rule)
		}
	}
	// 合并召回 benchmark 段（若存在）。
	benchPath := filepath.Join(dir, "recall-benchmark.md")
	if rb, err := os.ReadFile(benchPath); err == nil {
		b.WriteString("\n---\n\n")
		b.Write(rb)
	}
	if err := os.WriteFile(filepath.Join(dir, "gold-matrix.md"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
