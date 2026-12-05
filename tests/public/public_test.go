package public_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func root(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// TestCorpusIsolation 公开语料只进 tests/public/，不得混入 tests/gold/（准确率夹具）。
func TestCorpusIsolation(t *testing.T) {
	r := root(t)
	publicDir := filepath.Join(r, "tests", "public")
	goldDir := filepath.Join(r, "tests", "gold")
	for _, name := range []string{"loghub_auth_slice.log", "msft_security_slice.csv"} {
		p := filepath.Join(publicDir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			t.Errorf("缓存切片应存在且非空：%s %v", p, err)
		}
		if _, err := os.Stat(filepath.Join(goldDir, name)); !os.IsNotExist(err) {
			t.Errorf("公开语料不得出现在 tests/gold/：%s", name)
		}
	}
	// 报告写明数据规模。
	b, err := os.ReadFile(filepath.Join(r, "reports", "public-corpora.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, token := range []string{"数据规模", "2 个文件", "offline="} {
		if !strings.Contains(text, token) {
			t.Errorf("公开语料报告缺 %s", token)
		}
	}
}

// TestOfflineCorpusUsable 离线缓存切片可用于鲁棒性校验（自由文本 + 字面码表）。
func TestOfflineCorpusUsable(t *testing.T) {
	r := root(t)
	b, err := os.ReadFile(filepath.Join(r, "tests", "public", "loghub_auth_slice.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 5 {
		t.Fatalf("离线自由文本语料不足：%d 行", len(lines))
	}
	if !strings.Contains(string(b), "PASSWORD_ERROR") || !strings.Contains(string(b), "CAS_TICKET_EXPIRED") {
		t.Error("离线切片应含可查的事件码")
	}
	csv, err := os.ReadFile(filepath.Join(r, "tests", "public", "msft_security_slice.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(csv), "PASSWORD_ERROR") {
		t.Error("离线 CSV 应含字面查表样本")
	}
	// 重复投递形态存在（同一 user + event + terminal 出现两次）。
	if strings.Count(string(csv), "user01,PASSWORD_ERROR,FAIL,TERM-A") < 2 {
		t.Error("离线 CSV 应含重复投递形态供去重校验")
	}
}
