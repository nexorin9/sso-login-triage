package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// nineNodes 用轻量假节点构造九段串联管道。
func nineNodes(trace *[]string) []Node {
	nodes := make([]Node, 0, len(StageNames))
	for _, stage := range StageNames {
		s := stage
		nodes = append(nodes, FuncNode{Stage: s, Fn: func(in Msg) Msg {
			if trace != nil {
				*trace = append(*trace, s)
			}
			in.Set(s+"_done", true)
			in.Meta["input_rows"] = 12
			in.Meta["output_rows"] = 12
			in.Meta["hits"] = 3
			return in
		}})
	}
	return nodes
}

func TestNineStageChain(t *testing.T) {
	var order []string
	nodes := nineNodes(&order)
	ex, err := NewExecutor(nodes, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ex.Run(NewMsg("2026-11-19"))
	if err != nil {
		t.Fatalf("九节点串联应通过：%v", err)
	}
	if !reflect.DeepEqual(order, StageNames) {
		t.Errorf("执行顺序应为九段固定顺序：got %v want %v", order, StageNames)
	}
	for _, s := range StageNames {
		if v, ok := out.Get(s + "_done").(bool); !ok || !v {
			t.Errorf("段 %s 未执行", s)
		}
	}
}

func TestNodeErrorStopsPipeline(t *testing.T) {
	var order []string
	nodes := nineNodes(&order)
	// 第 4 段 recall 报错。
	nodes[3] = FuncNode{Stage: "recall", Fn: func(in Msg) Msg {
		order = append(order, "recall")
		in.Fail(errors.New("召回索引不可用"))
		return in
	}}
	ex, err := NewExecutor(nodes, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ex.Run(NewMsg("2026-11-19"))
	if err == nil || !strings.Contains(err.Error(), "recall") {
		t.Fatalf("节点报错应在该段停止并点名段名：%v", err)
	}
	if len(order) != 4 || order[3] != "recall" {
		t.Errorf("报错段之后不应执行：%v", order)
	}
}

type collectSink struct{ stalls []Stall }

func (c *collectSink) OnStall(s Stall) { c.stalls = append(c.stalls, s) }

func TestStallWatcher(t *testing.T) {
	sink := &collectSink{}
	nodes := []Node{
		FuncNode{Stage: "ingest", Fn: func(in Msg) Msg { time.Sleep(25 * time.Millisecond); return in }},
		FuncNode{Stage: "normalize", Fn: func(in Msg) Msg { return in }},
	}
	ex, err := NewExecutor(nodes, 10*time.Millisecond, sink)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Run(NewMsg("2026-11-19")); err != nil {
		t.Fatal(err)
	}
	if len(sink.stalls) != 1 || sink.stalls[0].Stage != "ingest" {
		t.Errorf("慢段应产出一条 stall：%+v", sink.stalls)
	}
	if len(ex.Stalls()) != 1 {
		t.Errorf("执行器应保留 stall 记录：%+v", ex.Stalls())
	}
	if !strings.Contains(sink.stalls[0].String(), "ingest") {
		t.Errorf("stall 文案应含段名：%s", sink.stalls[0].String())
	}
}

func TestTraceAppendOnlyAndNineKeys(t *testing.T) {
	dir := t.TempDir()
	tr, err := NewTracer(dir, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	// 首次跑九段。
	ex, _ := NewExecutor(nineNodes(nil), 0, nil)
	ex.SetTraceWriter(tr)
	if _, err := ex.Run(NewMsg("2026-11-19")); err != nil {
		t.Fatal(err)
	}
	recs, _ := tr.ReadAll()
	if len(recs) != 9 {
		t.Fatalf("九段应各写一条 trace，实际 %d", len(recs))
	}
	stages := tr.Stages()
	if !reflect.DeepEqual(stages, StageNames) {
		t.Errorf("九段键名应齐全且有序：got %v want %v", stages, StageNames)
	}
	for _, r := range recs {
		if r.InputRows != 12 || r.OutputRows != 12 || r.Hits != 3 || r.ElapsedMS < 0 || r.Status != "ok" {
			t.Errorf("trace 字段不全：%+v", r)
		}
	}
	// 同批次重跑：追加不覆盖。
	if _, err := ex.Run(NewMsg("2026-11-19")); err != nil {
		t.Fatal(err)
	}
	recs2, _ := tr.ReadAll()
	if len(recs2) != 18 {
		t.Errorf("同批次重跑应追加到 18 条，实际 %d", len(recs2))
	}
	// 不同批次各写各的文件。
	tr2, _ := NewTracer(dir, "2026-11-20")
	if tr2.Path() == tr.Path() {
		t.Error("不同批次应各写各的 trace 文件")
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-11-19", "trace.jsonl")); err != nil {
		t.Errorf("trace 文件应存在：%v", err)
	}
}

func TestTraceSingleLineFixedFieldOrder(t *testing.T) {
	dir := t.TempDir()
	tr, _ := NewTracer(dir, "2026-11-19")
	wantFields := []string{"batch", "stage", "input_rows", "output_rows", "hits", "elapsed_ms", "status", "ts"}
	if err := tr.Append(TraceRecord{Batch: "2026-11-19", Stage: "ingest"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(tr.Path())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("每条 trace 应压成一行：%d 行", len(lines))
	}
	line := lines[0]
	pos := -1
	for _, f := range wantFields {
		idx := strings.Index(line, `"`+f+`":`)
		if idx <= pos {
			t.Errorf("字段顺序错乱或缺失 %s：%s", f, line)
		}
		pos = idx
	}
	if strings.Contains(line, "\n") {
		t.Error("单行 JSON 不应含换行")
	}
}
