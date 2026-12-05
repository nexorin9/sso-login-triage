// Package pipeline 是九段串行管道：ingest → normalize → cluster → recall → fuse
// → rank → slice → answer → writeback。每段实现 Node 契约，串行推进，节点报错即停，
// 阶段耗时超阈值产出 stall 记录（不中断流程，写入 trace）。
//
// 形态参考源产品主路径的可组合节点与 process() 串行推进 + 停滞检测，
// 改写为本项目九段。pipeline 不依赖任何下游产物即可单独跑通并产出 trace。
package pipeline

import (
	"fmt"
	"time"
)

// StageNames 九段固定顺序。trace 键名、doctor 清单与测试断言均以此为准。
var StageNames = []string{
	"ingest", "normalize", "cluster", "recall", "fuse",
	"rank", "slice", "answer", "writeback",
}

// Msg 节点间传递的消息：批次号 + 阶段上下文 + 阶段元数据 + 错误。
// Payload 用 map 承载，避免 pipeline 包反向依赖 classify / recall / answer 各包
// 造成循环依赖；具体类型由各节点写入与读取，键名约定见各节点实现。
type Msg struct {
	// Batch 批次日期 YYYY-MM-DD，贯穿九段。
	Batch string `json:"batch"`
	// Payload 阶段产物（键名由节点约定，如 events / clusters / candidates）。
	Payload map[string]any `json:"payload,omitempty"`
	// Meta 阶段元数据（行数、命中数由执行器填充）。
	Meta map[string]any `json:"meta,omitempty"`
	// Err 节点错误；非 nil 时执行器停止推进。
	Err error `json:"-"`
}

// NewMsg 构造一条消息，保证 Payload / Meta 非 nil。
func NewMsg(batch string) Msg {
	return Msg{Batch: batch, Payload: map[string]any{}, Meta: map[string]any{}}
}

// Set 写一个载荷键。
func (m *Msg) Set(key string, value any) {
	if m.Payload == nil {
		m.Payload = map[string]any{}
	}
	m.Payload[key] = value
}

// Get 读一个载荷键，不存在返回 nil。
func (m Msg) Get(key string) any { return m.Payload[key] }

// Fail 标记节点错误（执行器据此停止）。
func (m *Msg) Fail(err error) { m.Err = err }

// Node 单段节点契约。
type Node interface {
	// Name 段名，须为 StageNames 之一（执行器校验）。
	Name() string
	// Operate 处理消息并返回；返回的 Msg.Err 非 nil 时执行器停止。
	Operate(in Msg) Msg
	// Close 释放节点资源（可空实现）。
	Close() error
}

// FuncNode 用函数包装一个节点，便于测试与轻量装配。
type FuncNode struct {
	Stage   string
	Fn      func(Msg) Msg
	CloseFn func() error
}

func (n FuncNode) Name() string      { return n.Stage }
func (n FuncNode) Operate(in Msg) Msg { return n.Fn(in) }
func (n FuncNode) Close() error {
	if n.CloseFn != nil {
		return n.CloseFn()
	}
	return nil
}

// Stall 一条阶段停滞记录。
type Stall struct {
	Stage     string        `json:"stage"`
	Elapsed   time.Duration `json:"elapsed"`
	Threshold time.Duration `json:"threshold"`
	Batch     string        `json:"batch"`
}

func (s Stall) String() string {
	return fmt.Sprintf("stall: stage=%s elapsed=%s threshold=%s batch=%s",
		s.Stage, s.Elapsed, s.Threshold, s.Batch)
}

// StallSink 停滞记录 sink（可接 trace）。
type StallSink interface {
	OnStall(Stall)
}

// Executor 串行推进器。
type Executor struct {
	nodes     []Node
	threshold time.Duration
	sink      StallSink
	stalls    []Stall
	// tracer 可选，逐节点留痕（Task 42）。
	tracer TraceWriter
}

// TraceWriter 与 trace.go 的解耦接口：执行器每段完成后写入一条记录。
type TraceWriter interface {
	Append(rec TraceRecord) error
}

// NewExecutor 构造执行器。threshold <= 0 时不产出 stall 记录。
func NewExecutor(nodes []Node, threshold time.Duration, sink StallSink) (*Executor, error) {
	seen := map[string]bool{}
	for _, n := range nodes {
		if n == nil {
			return nil, fmt.Errorf("管道节点为空")
		}
		valid := false
		for _, s := range StageNames {
			if n.Name() == s {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("管道节点段名非法：%q（须为九段之一）", n.Name())
		}
		if seen[n.Name()] {
			return nil, fmt.Errorf("管道节点段名重复：%q", n.Name())
		}
		seen[n.Name()] = true
	}
	return &Executor{nodes: nodes, threshold: threshold, sink: sink}, nil
}

// SetTraceWriter 注入 trace 写入器（Task 42）。
func (e *Executor) SetTraceWriter(w TraceWriter) { e.tracer = w }

// Run 按注册顺序串行推进。节点报错停止并把错误上抛，不静默继续。
// 即使某节点报错，已执行段的 trace 与 stall 记录仍保留。
func (e *Executor) Run(in Msg) (Msg, error) {
	cur := in
	if cur.Payload == nil {
		cur.Payload = map[string]any{}
	}
	if cur.Meta == nil {
		cur.Meta = map[string]any{}
	}
	for _, n := range e.nodes {
		start := time.Now()
		cur = n.Operate(cur)
		elapsed := time.Since(start)

		// stall 检测：超阈值只记录，不中断。
		if e.threshold > 0 && elapsed > e.threshold {
			s := Stall{Stage: n.Name(), Elapsed: elapsed, Threshold: e.threshold, Batch: cur.Batch}
			e.stalls = append(e.stalls, s)
			if e.sink != nil {
				e.sink.OnStall(s)
			}
		}

		// 逐节点留痕（输入/输出行数、命中数由 Meta 提供，缺省 0）。
		if e.tracer != nil {
			rec := TraceRecord{
				Batch: cur.Batch, Stage: n.Name(),
				InputRows:  metaInt(cur.Meta, "input_rows"),
				OutputRows: metaInt(cur.Meta, "output_rows"),
				Hits:       metaInt(cur.Meta, "hits"),
				ElapsedMS:  elapsed.Milliseconds(),
				Status:     "ok",
			}
			if cur.Err != nil {
				rec.Status = "error"
			}
			_ = e.tracer.Append(rec)
		}

		if cur.Err != nil {
			return cur, fmt.Errorf("管道在 %s 段停止：%w", n.Name(), cur.Err)
		}
	}
	return cur, nil
}

// Stalls 返回本次执行累计的停滞记录。
func (e *Executor) Stalls() []Stall { return append([]Stall{}, e.stalls...) }

// Close 关闭全部节点。
func (e *Executor) Close() error {
	var first error
	for _, n := range e.nodes {
		if err := n.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func metaInt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}
