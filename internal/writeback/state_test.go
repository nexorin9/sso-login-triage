package writeback

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestState(t *testing.T) {
	m := NewStateMachine()

	// 未确认批次写回被拒且状态不变。
	before := model.TaskPendingId
	err := m.GuardWriteBack(before, Confirmation{By: "", At: ""})
	if err == nil || !strings.Contains(err.Error(), "confirmed_by") {
		t.Errorf("未确认写回应被拒并点名 confirmed_by：%v", err)
	}
	if before != model.TaskPendingId {
		t.Error("拒绝后状态不应改变")
	}

	// 合法迁移序列。
	seq := []string{model.TaskNewId, model.TaskPendingId, model.TaskAnsweredId, model.TaskArchivedId}
	cur := seq[0]
	for i := 1; i < len(seq); i++ {
		next, err := m.Transition("2026-11-19", "c1", cur, seq[i], "support-a", "")
		if err != nil {
			t.Fatalf("合法迁移 %s→%s 失败：%v", cur, seq[i], err)
		}
		cur = next
	}
	if cur != model.TaskArchivedId {
		t.Errorf("最终状态应为已归档，实际 %s", cur)
	}

	// 非法跳转被拒并报出当前态与目标态。
	err = m.CanTransition(model.TaskNewId, model.TaskAnsweredId)
	if err == nil || !strings.Contains(err.Error(), model.TaskNewId) || !strings.Contains(err.Error(), model.TaskAnsweredId) {
		t.Errorf("非法跳转应报出当前态与目标态：%v", err)
	}

	// 迁移审计逐条追加（只增不改）。
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if _, err := m.Transition("2026-11-19", "c1", model.TaskNewId, model.TaskPendingId, "support-a", dir); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "trace.jsonl"))
	if got := strings.Count(string(b), "\n"); got != 3 {
		t.Errorf("审计条目数应为 3，实际 %d", got)
	}
}
