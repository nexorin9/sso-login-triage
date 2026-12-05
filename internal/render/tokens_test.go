package render

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// projectRoot 定位项目子目录根（测试文件位于 internal/render）。
func projectRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// TestDefaultTokensRoles 默认令牌必须给出六个终端语义角色，缺一即失败。
func TestDefaultTokensRoles(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	r, err := NewFromTokens(tokens, ModeAlways)
	if err != nil {
		t.Fatalf("构造渲染器失败：%v", err)
	}
	for _, name := range RoleOrder {
		role, ok := r.Role(name)
		if !ok {
			t.Fatalf("缺少终端角色：%s", name)
		}
		if role.Color.Token == "" {
			t.Errorf("角色 %s 未记录颜色令牌出处", name)
		}
	}
	if len(RoleOrder) != 6 {
		t.Errorf("终端语义角色应为六类，实际 %d 类", len(RoleOrder))
	}
}

// TestTokenReferenceResolution 令牌引用必须解析到最终取值，不留 {…} 字面量。
func TestTokenReferenceResolution(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	pairs := [][2]string{
		{"semantic.color.primary", "color.primary"},
		{"terminal.roles.danger.color", "color.status-danger"},
		{"terminal.roles.warning.color", "color.status-warning"},
		{"terminal.roles.success.color", "color.status-success"},
		{"terminal.roles.info.color", "color.status-info"},
		{"terminal.roles.muted.color", "color.text-secondary"},
	}
	for _, p := range pairs {
		got, err := tokens.Raw(p[0])
		if err != nil {
			t.Fatalf("读取令牌 %s 失败：%v", p[0], err)
		}
		want, err := tokens.Raw(p[1])
		if err != nil {
			t.Fatalf("读取令牌 %s 失败：%v", p[1], err)
		}
		if got != want {
			t.Errorf("令牌 %s 解析为 %q，与 %s 的 %q 不一致", p[0], got, p[1], want)
		}
		if strings.Contains(got, "{") {
			t.Errorf("令牌 %s 未解析引用，仍含 {…}：%q", p[0], got)
		}
	}
}

// TestTokenMissingIsNamed 令牌缺失必须点名，不静默用默认值。
func TestTokenMissingIsNamed(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	if _, err := tokens.Raw("color.not-exist"); err == nil {
		t.Fatal("缺失令牌应当报错")
	} else if !strings.Contains(err.Error(), "color.not-exist") {
		t.Errorf("缺失令牌错误文案未点名令牌路径：%v", err)
	}
}

// TestRenderPlainTextWhenNoColor 无色模式必须输出纯文本，不留转义序列。
func TestRenderPlainTextWhenNoColor(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	r, err := NewFromTokens(tokens, ModeNever)
	if err != nil {
		t.Fatalf("构造渲染器失败：%v", err)
	}
	if r.Enabled() {
		t.Fatal("无色模式下 Enabled 应为 false")
	}
	for _, fn := range []func(string) string{r.Normal, r.Info, r.Warning, r.Danger, r.Success, r.Muted} {
		got := fn("登录失败")
		if got != "登录失败" {
			t.Errorf("无色模式输出被改写：%q", got)
		}
		if strings.ContainsRune(got, 0x1b) {
			t.Errorf("无色模式仍输出转义序列：%q", got)
		}
	}
}

// TestRenderStableAcrossTTYAndNonTTY 同一令牌在终端与非终端下语义稳定：
// 载荷一致，非终端不落转义序列，终端落标准 ANSI 序列。
func TestRenderStableAcrossTTYAndNonTTY(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	tty, err := NewFromTokens(tokens, ModeAlways)
	if err != nil {
		t.Fatalf("构造终端渲染器失败：%v", err)
	}
	pipe, err := NewFromTokens(tokens, ModeNever)
	if err != nil {
		t.Fatalf("构造非终端渲染器失败：%v", err)
	}
	const payload = "CAS ticket 超时"
	pairs := [][2]func(string) string{
		{tty.Normal, pipe.Normal},
		{tty.Info, pipe.Info},
		{tty.Warning, pipe.Warning},
		{tty.Danger, pipe.Danger},
		{tty.Success, pipe.Success},
		{tty.Muted, pipe.Muted},
	}
	for _, p := range pairs {
		colored := p[0](payload)
		plain := p[1](payload)
		if stripANSI(colored) != plain {
			t.Errorf("着色与纯文本载荷不一致：%q vs %q", stripANSI(colored), plain)
		}
	}
	if !strings.Contains(tty.Danger(payload), "\x1b[") {
		t.Errorf("终端模式未输出 ANSI 序列：%q", tty.Danger(payload))
	}
	if strings.Contains(pipe.Danger(payload), "\x1b[") {
		t.Errorf("非终端模式输出了 ANSI 序列：%q", pipe.Danger(payload))
	}
}

// TestRoleSequences 六个角色的 ANSI 序列逐个钉死，避免改动悄悄漂移。
func TestRoleSequences(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	r, err := NewFromTokens(tokens, ModeAlways)
	if err != nil {
		t.Fatalf("构造渲染器失败：%v", err)
	}
	cases := []struct {
		name string
		fn   func(string) string
		want string
	}{
		{"normal", r.Normal, "登录失败"},
		{"info", r.Info, "\x1b[34m登录失败\x1b[0m"},
		{"warning", r.Warning, "\x1b[33m登录失败\x1b[0m"},
		{"danger", r.Danger, "\x1b[31;1m登录失败\x1b[0m"},
		{"success", r.Success, "\x1b[32m登录失败\x1b[0m"},
		{"muted", r.Muted, "\x1b[2m登录失败\x1b[0m"},
	}
	for _, c := range cases {
		if got := c.fn("登录失败"); got != c.want {
			t.Errorf("角色 %s 序列不符：得到 %q，期望 %q", c.name, got, c.want)
		}
	}
}

// TestTruecolorMode 真彩模式对语义色输出 24 位色值，正文色仍交给终端默认前景色。
func TestTruecolorMode(t *testing.T) {
	tokens, err := LoadDefaultTokens()
	if err != nil {
		t.Fatalf("载入默认令牌失败：%v", err)
	}
	r, err := NewFromTokens(tokens, ModeAlways)
	if err != nil {
		t.Fatalf("构造渲染器失败：%v", err)
	}
	r.truecolor = true
	if got := r.Info("提示"); !strings.Contains(got, "38;2;23;92;211") {
		t.Errorf("真彩模式未输出 24 位色值：%q", got)
	}
	if got := r.Normal("正文"); got != "正文" {
		t.Errorf("真彩模式下正文不应被着色：%q", got)
	}
}

// TestResolveMode 环境变量与是否为终端的判定顺序固定。
func TestResolveMode(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		isTTY bool
		want  Mode
	}{
		{"非终端不着色", map[string]string{}, false, ModeNever},
		{"终端着色", map[string]string{}, true, ModeAlways},
		{"NO_COLOR 优先", map[string]string{"NO_COLOR": "1", "FORCE_COLOR": "1"}, true, ModeNever},
		{"FORCE_COLOR 强制", map[string]string{"FORCE_COLOR": "1"}, false, ModeAlways},
		{"CLICOLOR_FORCE 强制", map[string]string{"CLICOLOR_FORCE": "1"}, false, ModeAlways},
		{"TERM=dumb 不着色", map[string]string{"TERM": "dumb"}, true, ModeNever},
	}
	for _, c := range cases {
		env := func(k string) string { return c.env[k] }
		if got := ResolveMode(env, c.isTTY); got != c.want {
			t.Errorf("%s：得到 %v，期望 %v", c.name, got, c.want)
		}
	}
}

// TestTokensCSSMirror tokens.json 与 tokens.css 不得漂移。
func TestTokensCSSMirror(t *testing.T) {
	root := projectRoot(t)
	tokens, err := LoadTokensFile(filepath.Join(root, "design-system", "tokens.json"))
	if err != nil {
		t.Fatalf("载入令牌失败：%v", err)
	}
	cssBytes, err := os.ReadFile(filepath.Join(root, "design-system", "tokens.css"))
	if err != nil {
		t.Fatalf("读取 tokens.css 失败：%v", err)
	}
	css := string(cssBytes)

	// 令牌路径 → CSS 自定义属性名；未列出的组不参与漂移检查。
	prefixes := map[string]string{
		"color":      "color",
		"fontSize":   "text",
		"fontWeight": "font-weight",
		"lineHeight": "line-height",
		"space":      "space",
		"radius":     "radius",
		"shadow":     "shadow",
		"duration":   "duration",
		"easing":     "easing",
		"ring":       "ring",
	}
	for _, group := range []string{"color", "fontSize", "fontWeight", "lineHeight", "space", "radius", "shadow", "duration", "easing", "ring"} {
		prefix := prefixes[group]
		for _, path := range tokens.Paths() {
			if !strings.HasPrefix(path, group+".") {
				continue
			}
			name := strings.TrimPrefix(path, group+".")
			value, err := tokens.Raw(path)
			if err != nil {
				t.Fatalf("读取令牌 %s 失败：%v", path, err)
			}
			want := "--" + prefix + "-" + name + ": " + value + ";"
			if !strings.Contains(css, want) {
				t.Errorf("tokens.css 缺少 %s（令牌 %s）", want, path)
			}
		}
	}
}

// TestNoRawColorValuesOutsideTokens 渲染层以外不得出现裸色值字面量。
// 色值只允许出现在 design-system/tokens.json 与 design-system/tokens.css。
func TestNoRawColorValuesOutsideTokens(t *testing.T) {
	root := projectRoot(t)
	// 模式本身不含色值字面量，故源码里不会出现裸色。
	pattern := regexp.MustCompile("#" + "[0-9a-fA-F]{6}")
	allowed := filepath.Join("internal", "render", "tokens.go")
	hits := []string{}
	err := filepath.Walk(filepath.Join(root, "internal"), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if rel == allowed {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for i, line := range strings.Split(string(data), "\n") {
			if pattern.MatchString(line) {
				hits = append(hits, rel+":"+strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 internal 目录失败：%v", err)
	}
	if len(hits) > 0 {
		t.Errorf("渲染层以外出现裸色值字面量：%s", strings.Join(hits, "、"))
	}
}

// stripANSI 去掉转义序列，用于比较载荷。
func stripANSI(s string) string {
	out := strings.Builder{}
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			i++
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}
