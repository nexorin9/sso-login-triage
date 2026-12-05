// Package writeback · 症状簇状态机（Task 38）。
//
// R3（依据 国卫办医发〔2018〕14号 第六条「应当由药师进行人工审核」机制同构迁移）：
// 系统建议必须经人工确认才生效，不得直接推进业务状态。
// 四态：新建 → 待确认 → 已答复 → 已归档；程序不得自动推进；模型输出永不改业务状态。
// 无 confirmed_by / confirmed_at 的写回被拒（4xx 语义错误），拒绝时状态不变。
package writeback

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sso-login-triage/internal/model"
)

// StateMachine 状态机与合法迁移表。
type StateMachine struct {
	allowed map[string]map[string]bool
	states  map[string]bool
}

// NewStateMachine 四态与合法迁移表。
func NewStateMachine() *StateMachine {
	return &StateMachine{
		states: map[string]bool{
			model.TaskNewId: true, model.TaskPendingId: true,
			model.TaskAnsweredId: true, model.TaskArchivedId: true,
		},
		allowed: map[string]map[string]bool{
			model.TaskNewId:      {model.TaskPendingId: true},
			model.TaskPendingId:  {model.TaskAnsweredId: true},
			model.TaskAnsweredId: {model.TaskArchivedId: true},
			model.TaskArchivedId: {},
		},
	}
}

// StateError 非法迁移或确认缺失错误。
type StateError struct {
	From   string
	To     string
	Reason string
}

func (e *StateError) Error() string {
	return fmt.Sprintf("状态迁移被拒：%s → %s（%s）", e.From, e.To, e.Reason)
}

// CanTransition 合法迁移检查。
func (m *StateMachine) CanTransition(from, to string) error {
	if !m.states[from] {
		return &StateError{From: from, To: to, Reason: "当前态非法"}
	}
	if !m.states[to] {
		return &StateError{From: from, To: to, Reason: "目标态非法"}
	}
	if !m.allowed[from][to] {
		return &StateError{From: from, To: to, Reason: "非合法迁移（只能按 新建→待确认→已答复→已归档 顺序推进）"}
	}
	return nil
}

// Confirmation 人工确认信息。
type Confirmation struct {
	By string
	At string
}

// Valid 人工确认是否齐全（两者都非空）。
func (c Confirmation) Valid() bool {
	return strings.TrimSpace(c.By) != "" && strings.TrimSpace(c.At) != ""
}

// GuardWriteBack 写回守卫：未带 confirmed_by + confirmed_at 直接拒绝（4xx 语义错误），状态不变。
func (m *StateMachine) GuardWriteBack(current string, conf Confirmation) error {
	if !conf.Valid() {
		return &StateError{From: current, To: model.TaskAnsweredId,
			Reason: "缺少 confirmed_by / confirmed_at，未确认批次不得写回（R3）"}
	}
	return m.CanTransition(current, model.TaskAnsweredId)
}

// Transition 执行迁移并写审计（只增不改）。返回新的状态。
func (m *StateMachine) Transition(batch, cluster, from, to, operator string, traceDir string) (string, error) {
	if err := m.CanTransition(from, to); err != nil {
		return from, err
	}
	if traceDir != "" {
		if err := appendTransition(traceDir, batch, cluster, from, to, operator); err != nil {
			return from, err
		}
	}
	return to, nil
}

// TransitionAudit 一条迁移审计（trace.jsonl 的一行）。
type TransitionAudit struct {
	Batch    string `json:"batch"`
	Cluster  string `json:"cluster_id"`
	From     string `json:"from"`
	To       string `json:"to"`
	Operator string `json:"operator"`
	TS       string `json:"ts"`
}

// appendTransition 追加迁移审计到 trace.jsonl（只增不改）。
func appendTransition(dir, batch, cluster, from, to, operator string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rec := TransitionAudit{Batch: batch, Cluster: cluster, From: from, To: to, Operator: operator,
		TS: time.Now().UTC().Format(time.RFC3339Nano)}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "trace.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}
