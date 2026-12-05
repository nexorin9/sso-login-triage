// Package classify 的内部结构映射层（Task 4）。
//
// 事件码映射表 configs/cluster_map.yaml 由信息科维护，带 version / updated_at，可热更。
// 本文件在 lookup.go 的查表器之上提供「事件码族」「安全互斥组」两个派生视图，
// 供簇归并（Task 26）与等保互斥约束（Task 27）共用，避免两处各写一份口径。
package classify

// securitySymptomClasses 安全类症状词表（R1：与 password_error 互斥，转信息安全岗）。
// 与 configs/cluster_map.yaml 里 security_class 非空的条目、以及金标准 SymptomClasses
// 的 security_class 列保持一致；在此单独列出避免 model 包反向依赖 gold 包。
var securitySymptomClasses = map[string]bool{
	"account_locked":        true,
	"credential_misuse":     true,
	"unauthorized":          true,
	"account_shared_suspect": true,
}

// SecurityGroup 安全互斥组：返回症状类所属的安全组。
// 非空表示该类属安全类（credential_misuse / unauthorized / account_anomaly），
// 依 R1 不得与 password_error 合并。password_error 自身归入 "password" 组，
// 两类组不同即构成互斥。
func SecurityGroup(symptomClass string) string {
	switch symptomClass {
	case "credential_misuse", "unauthorized", "account_anomaly", "account_locked", "account_shared_suspect":
		return symptomClass
	case "password_error":
		return "password"
	default:
		return ""
	}
}

// IsSecurityClass 判断症状类是否为安全类（R1：转信息安全岗，不输出处置建议）。
func IsSecurityClass(symptomClass string) bool {
	return securitySymptomClasses[symptomClass]
}

// FamilyOf 返回事件码所属的症状类族（族名即 symptom_class）。
// 查表未命中返回 ("", false)，调用方必须进 unmapped 桶，不猜族（R10）。
func FamilyOf(eventCode string, l *Lookup) (string, bool) {
	e, ok := l.Lookup(eventCode)
	if !ok {
		return "", false
	}
	return e.SymptomClass, true
}

// EntryByClass 返回某症状类在映射表里的首条定义（取处置建议要点用）。
func EntryByClass(symptomClass string, l *Lookup) (EventCodeEntry, bool) {
	for _, e := range l.Mapping().EventCodes {
		if e.SymptomClass == symptomClass {
			return e, true
		}
	}
	return EventCodeEntry{}, false
}
