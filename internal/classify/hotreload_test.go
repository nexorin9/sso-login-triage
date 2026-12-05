package classify

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMappingHotReload 映射表带 version / updated_at，运行时重读即可生效，不需重编。
func TestMappingHotReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cluster_map.yaml")
	write := func(version string) {
		t.Helper()
		yaml := fmt.Sprintf(`version: %q
updated_at: "2026-11-19T08:00:00+08:00"
event_codes:
  - event_code: PASSWORD_ERROR
    symptom_class: password_error
    security_class: ""
    advice: 初始建议
`, version)
		if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("v1")
	l1, err := LoadLookup(path)
	if err != nil {
		t.Fatal(err)
	}
	if l1.Version() != "v1" {
		t.Errorf("首次加载版本应为 v1：%s", l1.Version())
	}
	// 运行时改表，重新 LoadLookup 即生效（不重编二进制）。
	write("v2")
	l2, err := LoadLookup(path)
	if err != nil {
		t.Fatal(err)
	}
	if l2.Version() != "v2" {
		t.Errorf("热更后版本应为 v2：%s", l2.Version())
	}
	if l1.Version() != "v1" {
		t.Error("旧 Lookup 不应被就地修改")
	}
}
