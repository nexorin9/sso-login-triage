package config

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestMissingCredentialsNameVariableAndProvider(t *testing.T) {
	empty := func(string) string { return "" }
	c := Load(empty)
	err := c.ValidateWriteback()
	if err == nil || !strings.Contains(err.Error(), "ITSM_BASE_URL") || !strings.Contains(err.Error(), "管理员") {
		t.Errorf("缺 ITSM_BASE_URL 应点名变量与提供方：%v", err)
	}
	c.ITSMBaseURL = "http://itsm.invalid"
	err = c.ValidateWriteback()
	if err == nil || !strings.Contains(err.Error(), "ITSM_TOKEN") || !strings.Contains(err.Error(), "管理员") {
		t.Errorf("缺 ITSM_TOKEN 应点名变量与提供方：%v", err)
	}
	err = c.ValidateModel()
	if err == nil || !strings.Contains(err.Error(), "MODEL_BASE_URL") || !strings.Contains(err.Error(), "运维") {
		t.Errorf("缺 MODEL_BASE_URL 应点名变量与提供方：%v", err)
	}
}

func TestValidateAdapter(t *testing.T) {
	c := Load(func(string) string { return "" })
	for _, tc := range []struct{ mode, want string }{
		{"file", "SSO_AUDIT_DIR"}, {"dbview", "SSO_DB_DSN"}, {"api", "SSO_API_BASE_URL"},
	} {
		err := c.ValidateAdapter(tc.mode)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("模式 %s 应缺 %s：%v", tc.mode, tc.want, err)
		}
	}
	if err := c.ValidateAdapter("bogus"); err == nil {
		t.Error("未知取数形态应报错")
	}
}

func TestEnvExampleMatchesCodeVars(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", ".env.example")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^([A-Z][A-Z0-9_]*)=`)
	got := []string{}
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		got = append(got, m[1])
	}
	want := append([]string{}, EnvVars...)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf(".env.example 与代码读取集合不一致：example=%v code=%v", got, want)
	}
	for _, v := range want {
		if EnvProvider[v] == "" {
			t.Errorf("变量 %s 缺提供方提示", v)
		}
	}
}

func TestTimeoutFallback(t *testing.T) {
	c := Config{}
	if c.Timeout().Milliseconds() != 30000 {
		t.Errorf("空超时应回退 30 秒：%v", c.Timeout())
	}
	c.ModelTimeoutMS = "5000"
	if c.Timeout().Milliseconds() != 5000 {
		t.Errorf("应按毫秒解析：%v", c.Timeout())
	}
}
