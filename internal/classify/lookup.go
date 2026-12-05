// Package classify 把统一身份登录事件归到技术症状类。
//
// 本文件只做「事件码查表」这一层：读院内维护的映射表 configs/cluster_map.yaml，
// 命中即给症状类与处置建议，未命中不丢弃而是交人工（R10）。
package classify

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"sso-login-triage/internal/model"
)

// EventCodeEntry 映射表里的一条事件码定义。
type EventCodeEntry struct {
	EventCode string `yaml:"event_code" json:"event_code"`
	// SymptomClass 技术症状类，簇归并的分组键之一。
	SymptomClass string `yaml:"symptom_class" json:"symptom_class"`
	// SecurityClass 安全类标记；非空表示不得与 password_error 合并（R1）。
	SecurityClass string `yaml:"security_class" json:"security_class"`
	// Advice 处置建议要点，一句话。
	Advice string `yaml:"advice" json:"advice"`
}

// Family 事件码族定义：族名 = symptom_class，带处置建议与安全互斥组。
type Family struct {
	Name          string `yaml:"name" json:"name"`
	SecurityGroup string `yaml:"security_group" json:"security_group"`
	Advice        string `yaml:"advice" json:"advice"`
}

// RankWeights 排序三因子权重（Task 23）。
type RankWeights struct {
	Severity float64 `yaml:"severity" json:"severity"`
	Hits     float64 `yaml:"hits" json:"hits"`
	Recency  float64 `yaml:"recency" json:"recency"`
}

// TunableConfig 院内可调阈值（Task 23/24/26/28/34/17 共用），全部从映射表读，不硬编码。
type TunableConfig struct {
	ConcurrentWindowMinutes int          `yaml:"concurrent_window_minutes" json:"concurrent_window_minutes"`
	ConcurrentMinTerminals  int          `yaml:"concurrent_min_terminals" json:"concurrent_min_terminals"`
	ClusterWindowMinutes    int          `yaml:"cluster_window_minutes" json:"cluster_window_minutes"`
	DefaultTopK             int          `yaml:"default_top_k" json:"default_top_k"`
	RRFK                    int          `yaml:"rrf_k" json:"rrf_k"`
	UncertainConfidence     float64      `yaml:"uncertain_confidence" json:"uncertain_confidence"`
	MaxRawMessage           int          `yaml:"max_raw_message" json:"max_raw_message"`
	RankWeights             RankWeights  `yaml:"rank_weights" json:"rank_weights"`
}

// Mapping 映射表整体，带版本与更新时间（可热更）。
type Mapping struct {
	Version    string           `yaml:"version" json:"version"`
	UpdatedAt  string           `yaml:"updated_at" json:"updated_at"`
	EventCodes []EventCodeEntry `yaml:"event_codes" json:"event_codes"`
	Families   []Family         `yaml:"families" json:"families"`
	Config     TunableConfig    `yaml:"config" json:"config"`
}

// Lookup 事件码查表器。
type Lookup struct {
	mapping Mapping
	index   map[string]EventCodeEntry
}

// LoadLookup 载入映射表。表结构变化（缺 version / updated_at / event_codes）即报错，
// 不给「半张表也能跑」的假成功。
func LoadLookup(path string) (*Lookup, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取事件码映射表失败 %q：%w", path, err)
	}
	var m Mapping
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析事件码映射表失败 %q：%w", path, err)
	}
	if strings.TrimSpace(m.Version) == "" {
		return nil, fmt.Errorf("事件码映射表 %q 缺少 version 字段", path)
	}
	if strings.TrimSpace(m.UpdatedAt) == "" {
		return nil, fmt.Errorf("事件码映射表 %q 缺少 updated_at 字段", path)
	}
	if len(m.EventCodes) == 0 {
		return nil, fmt.Errorf("事件码映射表 %q 的 event_codes 为空", path)
	}
	l := &Lookup{mapping: m, index: make(map[string]EventCodeEntry, len(m.EventCodes))}
	for _, e := range m.EventCodes {
		key := model.NormalizeEventCode(e.EventCode)
		if key == "" {
			continue
		}
		l.index[key] = e
	}
	return l, nil
}

// Mapping 返回底层映射表（只读用途：族定义、处置建议、安全互斥标记）。
func (l *Lookup) Mapping() Mapping { return l.mapping }

// Version 映射表版本号。
func (l *Lookup) Version() string { return l.mapping.Version }

// UpdatedAt 映射表更新时间。
func (l *Lookup) UpdatedAt() string { return l.mapping.UpdatedAt }

// Lookup 查一个事件码。事件码写法差异（CAS-TICKET-EXPIRED / cas_ticket_expired）
// 由归一化抹平；未命中返回 false，调用方进 unmapped 桶，不丢弃。
func (l *Lookup) Lookup(eventCode string) (EventCodeEntry, bool) {
	e, ok := l.index[model.NormalizeEventCode(eventCode)]
	return e, ok
}

// Config 院内可调阈值（缺省时给出安全默认值，避免零值导致除零/空结果）。
func (l *Lookup) Config() TunableConfig {
	c := l.mapping.Config
	if c.ConcurrentWindowMinutes <= 0 {
		c.ConcurrentWindowMinutes = 10
	}
	if c.ConcurrentMinTerminals <= 0 {
		c.ConcurrentMinTerminals = 2
	}
	if c.ClusterWindowMinutes <= 0 {
		c.ClusterWindowMinutes = 30
	}
	if c.DefaultTopK <= 0 {
		c.DefaultTopK = 8
	}
	if c.RRFK <= 0 {
		c.RRFK = 60
	}
	if c.UncertainConfidence <= 0 {
		c.UncertainConfidence = 0.60
	}
	if c.MaxRawMessage <= 0 {
		c.MaxRawMessage = 4096
	}
	return c
}

// Size 映射表条目数。
func (l *Lookup) Size() int { return len(l.index) }

// UnmappedCodes 汇总一批事件里未映射的事件码（去重、排序），供 doctor 清单使用。
func UnmappedCodes(events []model.AuditEvent, l *Lookup) []string {
	seen := map[string]bool{}
	var out []string
	for _, ev := range events {
		key := model.NormalizeEventCode(ev.EventCode)
		if key == "" || seen[key] {
			continue
		}
		if _, ok := l.Lookup(key); ok {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
