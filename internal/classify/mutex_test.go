package classify

import (
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestMutex(t *testing.T) {
	pwd := model.Cluster{ID: "c-pwd", SymptomClass: "password_error", SecurityClass: "",
		Members: []model.AuditEvent{{AccountID: "u1"}, {AccountID: "u2"}}}
	unauth := model.Cluster{ID: "c-unauth", SymptomClass: "unauthorized", SecurityClass: "unauthorized",
		Members: []model.AuditEvent{{AccountID: "u3"}}}

	// 密码输错与越权合并应被拒并报冲突簇 id。
	_, conflict := TryMerge("c-merge", pwd, unauth)
	if conflict == nil {
		t.Fatal("R1 互斥合并应被拒")
	}
	if conflict.ClusterID != "c-merge" {
		t.Errorf("应报冲突簇 id，实际 %q", conflict.ClusterID)
	}
	if conflict.LeftSecurity != "password" || conflict.RightSecurity != "unauthorized" {
		t.Errorf("冲突记录应含两边 security_class：%+v", conflict)
	}
	if !strings.Contains(conflict.Reason, "R1") {
		t.Errorf("冲突原因应标注 R1：%s", conflict.Reason)
	}

	// 安全类成员独立成簇且带标注。
	if SecurityAdvice(unauth) == "" || !strings.Contains(SecurityAdvice(unauth), "信息安全岗") {
		t.Error("安全类簇应输出「转信息安全岗」")
	}
	if SecurityAdvice(pwd) != "" {
		t.Error("普通类不应输出安全岗提示")
	}

	// 两个普通类可合并。
	pwd2 := model.Cluster{ID: "c-pwd2", SymptomClass: "password_error", Members: []model.AuditEvent{{AccountID: "u4"}}}
	merged, c2 := TryMerge("c-ok", pwd, pwd2)
	if c2 != nil || merged.Count != 3 {
		t.Errorf("同类可合并，实际 conflict=%v count=%d", c2, merged.Count)
	}
}
