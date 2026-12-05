// Package classify · 等保互斥约束 R1（Task 27）。
//
// 依据：domain/corpus/records/core_systems_18_医疗质量安全核心制度要点18项全文.html
// （国卫医发〔2018〕8号）「落实信息安全等级保护等有关要求」。
// 认证失败 / 越权 / 账号异常类不得与「密码输错」合并为同一症状簇，须单列并标「转信息安全岗」。
package classify

import (
	"fmt"

	"sso-login-triage/internal/model"
)

// MutexConflict 一次被拒的合并。
type MutexConflict struct {
	ClusterID     string   `json:"cluster_id"`
	Members       []string `json:"members"`
	LeftSecurity  string   `json:"left_security"`
	RightSecurity string   `json:"right_security"`
	Reason        string   `json:"reason"`
}

// TryMerge 尝试把两个症状类合并；违反 R1 时拒绝并返回冲突记录。
// 安全类与 password_error 互斥；两个不同安全类之间也不合并（各自单列）。
func TryMerge(id string, a, b model.Cluster) (model.Cluster, *MutexConflict) {
	ga, gb := SecurityGroup(a.SymptomClass), SecurityGroup(b.SymptomClass)
	if ga != "" || gb != "" {
		// 同组（含两个都是 password_error）可合并；组不同且至少一边非空即冲突。
		conflict := ga != gb
		if conflict {
			members := []string{}
			members = append(members, accountList(a)...)
			members = append(members, accountList(b)...)
			return model.Cluster{}, &MutexConflict{
				ClusterID: id, Members: members, LeftSecurity: ga, RightSecurity: gb,
				Reason: fmt.Sprintf("R1 等保互斥：安全组 %q 与 %q 不得合并为同一症状簇", ga, gb),
			}
		}
	}
	// 允许合并：以 a 为基础，安全类标签取非空者。
	merged := a
	merged.Members = append(append([]model.AuditEvent{}, a.Members...), b.Members...)
	merged.Count = len(merged.Members)
	if merged.SecurityClass == "" {
		merged.SecurityClass = b.SecurityClass
	}
	return merged, nil
}

func accountList(c model.Cluster) []string {
	out := []string{}
	for _, ev := range c.Members {
		out = append(out, ev.AccountID)
	}
	return out
}

// SecurityAdvice 安全类簇的呈现文案：只输出「转信息安全岗」，不输出处置建议（R1）。
func SecurityAdvice(c model.Cluster) string {
	if IsSecurityClass(c.SymptomClass) || c.SecurityClass != "" {
		return "转信息安全岗核实；本类不输出自动处置建议。"
	}
	return ""
}
