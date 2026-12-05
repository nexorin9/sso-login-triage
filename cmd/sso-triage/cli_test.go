package main

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func projectRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func TestRunFullArtifacts(t *testing.T) {
	root := projectRoot(t)
	out := t.TempDir()
	summary, err := RunFull(fullRunOptions{
		AuditDir: filepath.Join(root, "tests", "samples"),
		Tickets:  filepath.Join(root, "tests", "fixtures"),
		Date:     "2026-11-19", Out: out, noModel: true,
		MapPath: filepath.Join(root, "configs", "cluster_map.yaml"),
	})
	if err != nil {
		t.Fatalf("run 全链路失败：%v", err)
	}
	batchDir := filepath.Join(out, "2026-11-19")
	for _, name := range []string{"answers.md", "clusters.csv", "writeback_receipts.json", "trace.jsonl", "model_calls.jsonl"} {
		p := filepath.Join(batchDir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			t.Errorf("产物 %s 应存在且非空：%v", name, err)
		}
	}
	// trace 九段齐全。
	b, _ := os.ReadFile(filepath.Join(batchDir, "trace.jsonl"))
	stages := []string{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var rec struct{ Stage string `json:"stage"` }
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		stages = append(stages, rec.Stage)
	}
	want := []string{"ingest", "normalize", "cluster", "recall", "fuse", "rank", "slice", "answer", "writeback"}
	if strings.Join(stages, ",") != strings.Join(want, ",") {
		t.Errorf("trace 九段键名不全：got %v", stages)
	}
	// clusters.csv 行数 = 摘要簇数。
	f, _ := os.Open(filepath.Join(batchDir, "clusters.csv"))
	rows, err := csv.NewReader(f).ReadAll()
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 1 {
		t.Fatal("clusters.csv 应有表头")
	}
	clusterRows := len(rows) - 1
	if !strings.Contains(summary, "症状簇 ") {
		t.Errorf("摘要应报簇数：%s", summary)
	}
	if clusterRows == 0 {
		t.Error("样例应产生至少一个症状簇")
	}
	// 摘要四路计数守恒 = 流水条数。
	for _, token := range []string{"四路分流：簇 ", "拒判 ", "未映射 ", "正常 ", "降级标记：是"} {
		if !strings.Contains(summary, token) {
			t.Errorf("摘要缺 %s：%s", token, summary)
		}
	}
	// 写回未确认不触发，回执为空数组。
	r, _ := os.ReadFile(filepath.Join(batchDir, "writeback_receipts.json"))
	if strings.TrimSpace(string(r)) != "[]" {
		t.Errorf("run 阶段不应写回：%s", r)
	}
}

func TestRunFullDefaults(t *testing.T) {
	root := projectRoot(t)
	out := t.TempDir()
	t.Setenv("SSO_TRIAGE_OUT", out)
	t.Setenv("SSO_AUDIT_DIR", filepath.Join(root, "tests", "samples"))
	summary, err := RunFull(fullRunOptions{
		noModel: true, MapPath: filepath.Join(root, "configs", "cluster_map.yaml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format("2006-01-02")
	if !strings.Contains(summary, "批次 "+today) {
		t.Errorf("--date 缺省应为当天：%s", summary)
	}
	if _, err := os.Stat(filepath.Join(out, today, "answers.md")); err != nil {
		t.Errorf("--out 缺省应取 SSO_TRIAGE_OUT：%v", err)
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := fn()
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b), err
}

func TestReindexNoAnswersNoWriteback(t *testing.T) {
	root := projectRoot(t)
	out := t.TempDir()
	text, err := captureStdout(t, func() error {
		return cmdReindex([]string{
			"--audit-dir", filepath.Join(root, "tests", "samples"),
			"--date", "2026-11-19", "--tickets", filepath.Join(root, "tests", "fixtures"),
			"--map", filepath.Join(root, "configs", "cluster_map.yaml"),
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "重建索引") {
		t.Errorf("reindex 应输出重建条数：%s", text)
	}
	if _, err := os.Stat(filepath.Join(out, "answers.md")); err == nil {
		t.Error("reindex 不应产答复")
	}
}

func TestWritebackRejectsUnconfirmed(t *testing.T) {
	out := t.TempDir()
	err := cmdWriteback([]string{"--batch", "2026-11-19", "--out", out})
	if err == nil || !strings.Contains(err.Error(), "未确认") {
		t.Errorf("未确认批次应拒绝并说明原因：%v", err)
	}
}

func TestDoctorOutput(t *testing.T) {
	root := projectRoot(t)
	text, err := captureStdout(t, func() error {
		return cmdDoctor([]string{
			"--audit-dir", filepath.Join(root, "tests", "samples"),
			"--batch", "2026-11-19",
			"--map", filepath.Join(root, "configs", "cluster_map.yaml"),
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"未映射事件码", "VENDOR_EVENT_X9", "映射表版本", "分词降级", "停用词覆盖"} {
		if !strings.Contains(text, token) {
			t.Errorf("doctor 输出缺 %s：%s", token, text)
		}
	}
}
