// Package pipeline · 逐节点留痕（Task 42）。
//
// trace.jsonl 九段键名：ingest / normalize / cluster / recall / fuse / rank / slice /
// answer / writeback。每段记输入行数、输出行数、命中数、耗时毫秒、状态。
// 每条压成一行 JSON（字段顺序固定），只增不改；同批次重跑追加不覆盖历史，
// 不同批次各写各的文件（out/<batch>/trace.jsonl）。
package pipeline

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TraceRecord 一段的留痕。字段顺序即 JSON 行内顺序，固定不变（便于 grep 与人工翻阅）。
type TraceRecord struct {
	Batch      string `json:"batch"`
	Stage      string `json:"stage"`
	InputRows  int    `json:"input_rows"`
	OutputRows int    `json:"output_rows"`
	Hits       int    `json:"hits"`
	ElapsedMS  int64  `json:"elapsed_ms"`
	Status     string `json:"status"`
	TS         string `json:"ts"`
}

// Tracer append-only trace 写入器。
type Tracer struct {
	path string
	mu   sync.Mutex
}

// NewTracer 在 out/<batch>/ 下打开 trace.jsonl（不存在即创建）。
func NewTracer(outDir, batch string) (*Tracer, error) {
	if strings.TrimSpace(batch) == "" {
		return nil, fmt.Errorf("批次号为空，无法写 trace")
	}
	dir := filepath.Join(outDir, batch)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建 trace 目录失败：%w", err)
	}
	t := &Tracer{path: filepath.Join(dir, "trace.jsonl")}
	// 触摸文件，保证空批次也有文件可查。
	f, err := os.OpenFile(t.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	f.Close()
	return t, nil
}

// Path trace 文件路径。
func (t *Tracer) Path() string { return t.path }

// Append 追加一条记录。TS 缺省时补当前 UTC 时间戳。
// 单行 JSON、字段顺序固定、只增不改（O_APPEND）。
func (t *Tracer) Append(rec TraceRecord) error {
	if rec.TS == "" {
		rec.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := os.OpenFile(t.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开 trace 失败：%w", err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	if _, err := w.Write(append(b, '\n')); err != nil {
		return err
	}
	return w.Flush()
}

// ReadAll 按写入顺序读回全部 trace 记录（含历史重跑记录）。
func (t *Tracer) ReadAll() ([]TraceRecord, error) {
	b, err := os.ReadFile(t.path)
	if os.IsNotExist(err) {
		return []TraceRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []TraceRecord{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec TraceRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("trace 行解析失败：%w", err)
		}
		out = append(out, rec)
	}
	return out, nil
}

// Stages 返回本次文件中出现过的段名（按 StageNames 固定顺序去重）。
func (t *Tracer) Stages() []string {
	recs, err := t.ReadAll()
	if err != nil {
		return []string{}
	}
	seen := map[string]bool{}
	for _, r := range recs {
		seen[r.Stage] = true
	}
	out := []string{}
	for _, s := range StageNames {
		if seen[s] {
			out = append(out, s)
		}
	}
	return out
}
