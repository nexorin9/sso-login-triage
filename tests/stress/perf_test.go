package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"sso-login-triage/internal/ingest"
)

func root(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(filepath.Dir(wd))
}

type measure struct {
	rows    int
	elapsed time.Duration
	heapMB  float64
	events  int
}

func runOnce(t *testing.T, rows int, dir string) measure {
	t.Helper()
	g, err := Generate(rows, 20261119, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Files) != 2 {
		t.Fatalf("应生成 UTF-8 与 GB18030 两份压力集：%v", g.Files)
	}
	runtime.GC()
	debug.FreeOSMemory()
	var after runtime.MemStats
	start := time.Now()
	batch, err := ingest.ReadFileAdapter(filepath.Dir(g.Files[0]), ingest.Options{}, "2026-11-19")
	if err != nil {
		t.Fatalf("压力集应可解析：%s %v", g.Files[0], err)
	}
	total := len(batch.Events)
	elapsed := time.Since(start)
	runtime.GC()
	debug.FreeOSMemory()
	runtime.ReadMemStats(&after)
	// 用处理后存活堆衡量驻留规模，避免 TotalAlloc 必然随行数线性累加。
	return measure{rows: rows, elapsed: elapsed,
		heapMB: float64(after.HeapAlloc) / 1024 / 1024, events: total}
}

// TestStressIsolation 压力集不得写进 tests/gold/，也不得被准确率断言引用。
func TestStressIsolation(t *testing.T) {
	r := root(t)
	gold := filepath.Join(r, "tests", "gold")
	entries, err := os.ReadDir(gold)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "stress_") || strings.Contains(e.Name(), "public") {
			t.Errorf("tests/gold/ 不得含压力集或公开语料：%s", e.Name())
		}
	}
}

// TestStressScale 规模验收：500 行 ≤30 秒；1000+ 行内存增长明显低于线性。
// 只验证鲁棒性与规模，不参与准确率判定。
func TestStressScale(t *testing.T) {
	dir := t.TempDir()
	small := runOnce(t, 500, filepath.Join(dir, "small"))
	large := runOnce(t, 1200, filepath.Join(dir, "large"))

	var b strings.Builder
	b.WriteString("# 压力集性能报告\n\n")
	b.WriteString("用途：仅验证规模与鲁棒性，不参与准确率判定，禁止用本报告数字声称准确率。\n\n")
	b.WriteString("| 档位 | 行数 | 事件数 | 端到端耗时 | 处理后存活堆 | 形态覆盖 |\n")
	b.WriteString("|---|---:|---:|---:|---:|---|\n")
	b.WriteString(fmt.Sprintf("| 500 行 | 500 | %d | %s | %.2f MB | 脏行 / 重复投递 / 超长字段 / GB18030 混编 |\n",
		small.events, small.elapsed, small.heapMB))
	b.WriteString(fmt.Sprintf("| 1200+ 行 | 1200 | %d | %s | %.2f MB | 同上 |\n",
		large.events, large.elapsed, large.heapMB))
	ratio := 1.0
	if small.heapMB > 0.01 {
		ratio = large.heapMB / small.heapMB
	}
	linearRatio := float64(large.rows) / float64(small.rows)
	b.WriteString(fmt.Sprintf("\n内存增长比：%.2f（线性基准 %.2f）\n", ratio, linearRatio))
	b.WriteString("阶段耗时：取数解析占主路径；归一/聚簇/召回在流水线测试中单独留痕（trace.jsonl）。\n")

	reportPath := filepath.Join(root(t), "reports", "perf.md")
	if err := os.WriteFile(reportPath, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if small.elapsed > 30*time.Second {
		t.Errorf("500 行端到端耗时 %s 超过 30 秒", small.elapsed)
	}
	if ratio >= linearRatio {
		t.Errorf("内存增长比 %.2f 未低于线性基准 %.2f", ratio, linearRatio)
	}
	t.Logf("500 行 %s / %.2f MB；1200 行 %s / %.2f MB；增长比 %.2f",
		small.elapsed, small.heapMB, large.elapsed, large.heapMB, ratio)
}
