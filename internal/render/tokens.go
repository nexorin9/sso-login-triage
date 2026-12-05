// Package render 是呈现层：把设计令牌映射成终端 ANSI 序列与导出包样式。
//
// 纪律（uis/UI_BASELINE.md 第一节「令牌先行」）：
//   - 颜色只有一处出处：design-system/tokens.json；
//   - 本包内不出现裸色值字面量，唯一例外是解析十六进制色的正则本身（其源码不含色值）；
//   - 无色终端（NO_COLOR / 非 TTY）一律输出纯文本，不留半截转义序列；
//   - 状态不靠颜色单独承载含义：渲染层只负责着色，文案标签由调用方给出。
//
// 终端为什么用标准 ANSI 槽位而不是真彩：标准槽位跟随终端主题（浅底 / 深底）自适应，
// 语义四色在任何主题下都保持可读；十六进制真彩在深色终端上偏暗反而更难读。
// 真彩仅在显式要求时启用（SSO_COLOR_MODE=truecolor，且仅对语义色生效，
// 正文色仍交给终端默认前景色）。
package render

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	designsystem "sso-login-triage/design-system"
)

// 终端语义角色。名字与 design-system/tokens.json 的 terminal.roles 段一一对应。
const (
	// RoleNormal 正文：不覆盖终端默认前景色，保证浅底 / 深底都清晰。
	RoleNormal = "normal"
	// RoleInfo 提示：说明与统计口径。
	RoleInfo = "info"
	// RoleWarning 警告：待人工确认、计数偏高。
	RoleWarning = "warning"
	// RoleDanger 错误：失败、必须处理。
	RoleDanger = "danger"
	// RoleSuccess 成功：已闭环、已拿到回执。
	RoleSuccess = "success"
	// RoleMuted 弱化：来源、时间、次要说明。
	RoleMuted = "muted"
)

// RoleOrder 语义角色的稳定顺序，用于文档、doctor 清单与测试断言。
var RoleOrder = []string{RoleNormal, RoleInfo, RoleWarning, RoleDanger, RoleSuccess, RoleMuted}

// Mode 决定是否输出颜色转义序列。
type Mode int

const (
	// ModeAuto 依环境判定（默认）。
	ModeAuto Mode = iota
	// ModeAlways 强制着色。
	ModeAlways
	// ModeNever 强制纯文本。
	ModeNever
)

// Color 是从令牌解析出的颜色值。
type Color struct {
	// R / G / B 为 8 位色值分量。
	R, G, B uint8
	// Token 是该颜色的令牌路径，留痕与解释时用（例：color.status-danger）。
	Token string
}

// hexColorPattern 解析十六进制颜色值。源码里不含任何色值字面量。
var hexColorPattern = regexp.MustCompile("^#([0-9a-fA-F]{2})([0-9a-fA-F]{2})([0-9a-fA-F]{2})$")

// ParseColor 解析十六进制颜色值，格式非法即报错，不猜。
func ParseColor(s string) (Color, error) {
	m := hexColorPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Color{}, fmt.Errorf("颜色值格式非法：%q", s)
	}
	r, err := strconv.ParseUint(m[1], 16, 8)
	if err != nil {
		return Color{}, fmt.Errorf("颜色分量解析失败：%q", s)
	}
	g, err := strconv.ParseUint(m[2], 16, 8)
	if err != nil {
		return Color{}, fmt.Errorf("颜色分量解析失败：%q", s)
	}
	b, err := strconv.ParseUint(m[3], 16, 8)
	if err != nil {
		return Color{}, fmt.Errorf("颜色分量解析失败：%q", s)
	}
	return Color{R: uint8(r), G: uint8(g), B: uint8(b)}, nil
}

// Tokens 是从 design-system/tokens.json 读入并展平的令牌集合。
//
// 展平后每个叶子的路径形如 color.status-danger、terminal.roles.danger.ansi，
// 取值里的 {color.primary} 形式引用在读取时解析。
type Tokens struct {
	// leaves 令牌路径 → 原始取值。
	leaves map[string]string
}

// LoadTokens 解析令牌 JSON 文本。
func LoadTokens(data []byte) (*Tokens, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("解析设计令牌失败：%w", err)
	}
	t := &Tokens{leaves: map[string]string{}}
	collect(root, "", t)
	if len(t.leaves) == 0 {
		return nil, fmt.Errorf("设计令牌为空：未读到任何叶子令牌")
	}
	return t, nil
}

// LoadDefaultTokens 读入随二进制打包的默认令牌。
func LoadDefaultTokens() (*Tokens, error) {
	return LoadTokens(designsystem.TokensJSON)
}

// LoadTokensFile 从磁盘读入令牌文件（支持院内按批次热更令牌）。
func LoadTokensFile(path string) (*Tokens, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取令牌文件失败：%s：%w", path, err)
	}
	t, err := LoadTokens(data)
	if err != nil {
		return nil, fmt.Errorf("令牌文件 %s 不可用：%w", path, err)
	}
	return t, nil
}

// Paths 列出全部令牌路径，按字典序，便于 doctor 清单与漂移检查。
func (t *Tokens) Paths() []string {
	out := make([]string, 0, len(t.leaves))
	for p := range t.leaves {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Raw 读取令牌取值并解析引用。
func (t *Tokens) Raw(path string) (string, error) {
	return t.resolve(path, 0)
}

// Color 读取令牌中的颜色值。Color.Token 记录最终取值的令牌出处（引用展开后的路径），
// 便于留痕时回答「这个颜色是哪条令牌定的」。
func (t *Tokens) Color(path string) (Color, error) {
	raw, srcPath, err := t.resolvePath(path, 0)
	if err != nil {
		return Color{}, err
	}
	c, err := ParseColor(raw)
	if err != nil {
		return Color{}, fmt.Errorf("令牌 %s 不是合法颜色：%w", path, err)
	}
	c.Token = srcPath
	return c, nil
}

// resolve 解析令牌取值，含 {a.b} 形式的引用；引用层级过深即报错，不无限展开。
func (t *Tokens) resolve(path string, depth int) (string, error) {
	value, _, err := t.resolvePath(path, depth)
	return value, err
}

// resolvePath 解析令牌取值并同时返回引用展开后的出处路径。
func (t *Tokens) resolvePath(path string, depth int) (string, string, error) {
	if depth > 8 {
		return "", "", fmt.Errorf("设计令牌引用层级过深：%s", path)
	}
	v, ok := t.leaves[path]
	if !ok {
		return "", "", fmt.Errorf("设计令牌缺失：%s", path)
	}
	if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
		ref := strings.TrimSuffix(strings.TrimPrefix(v, "{"), "}")
		return t.resolvePath(ref, depth+1)
	}
	return v, path, nil
}

// collect 递归展平令牌树：带 $value 的节点作为叶子，其余按路径下钻。
func collect(node map[string]any, prefix string, t *Tokens) {
	if v, ok := node["$value"]; ok {
		if s, ok := v.(string); ok && prefix != "" {
			t.leaves[prefix] = s
		}
		return
	}
	for k, v := range node {
		if strings.HasPrefix(k, "$") {
			continue
		}
		child, ok := v.(map[string]any)
		if !ok {
			continue
		}
		p := k
		if prefix != "" {
			p = prefix + "." + k
		}
		collect(child, p, t)
	}
}

// Role 是一个终端语义角色的渲染约定。
type Role struct {
	// Name 角色名（normal / info / warning / danger / success / muted）。
	Name string
	// Color 该角色对应的颜色（来自令牌，供真彩模式与导出包使用）。
	Color Color
	// ANSISlot 标准 ANSI 前景色槽位名；default 表示不覆盖终端前景色。
	ANSISlot string
	// Attributes 附加属性（bold / dim / underline）。
	Attributes []string
}

// ansiSlots 标准 ANSI 前景色槽位 → SGR 色号。
// 用标准槽位而非真彩，是为了让终端主题自适应（见包注释）。
var ansiSlots = map[string]string{
	"default":       "",
	"black":         "30",
	"red":           "31",
	"green":         "32",
	"yellow":        "33",
	"blue":          "34",
	"magenta":       "35",
	"cyan":          "36",
	"white":         "37",
	"bright-black":  "90",
	"bright-red":    "91",
	"bright-green":  "92",
	"bright-yellow": "93",
	"bright-blue":   "94",
	"bright-cyan":   "96",
}

// ansiAttributes 附加属性 → SGR 属性码。
var ansiAttributes = map[string]string{
	"none":      "",
	"bold":      "1",
	"dim":       "2",
	"underline": "4",
}

// Renderer 按令牌渲染终端文本。
type Renderer struct {
	tokens *Tokens
	roles  map[string]Role
	mode   Mode
	// truecolor 为真时语义色改用令牌十六进制值的真彩序列。
	truecolor bool
}

// New 用随二进制打包的默认令牌构造渲染器。
func New(mode Mode) (*Renderer, error) {
	t, err := LoadDefaultTokens()
	if err != nil {
		return nil, err
	}
	return NewFromTokens(t, mode)
}

// NewFromTokens 用指定令牌构造渲染器。
func NewFromTokens(t *Tokens, mode Mode) (*Renderer, error) {
	if t == nil {
		return nil, fmt.Errorf("令牌集合为空，无法构造渲染器")
	}
	r := &Renderer{tokens: t, roles: map[string]Role{}, mode: mode}
	for _, name := range RoleOrder {
		base := "terminal.roles." + name
		color, err := t.Color(base + ".color")
		if err != nil {
			return nil, fmt.Errorf("终端角色 %s 缺颜色令牌：%w", name, err)
		}
		slot, err := t.Raw(base + ".ansi")
		if err != nil {
			return nil, fmt.Errorf("终端角色 %s 缺 ANSI 槽位令牌：%w", name, err)
		}
		if _, ok := ansiSlots[slot]; !ok {
			return nil, fmt.Errorf("终端角色 %s 的 ANSI 槽位非法：%q", name, slot)
		}
		raw, err := t.Raw(base + ".attributes")
		if err != nil {
			return nil, fmt.Errorf("终端角色 %s 缺属性令牌：%w", name, err)
		}
		var attrs []string
		for _, a := range strings.Split(raw, ",") {
			a = strings.TrimSpace(a)
			if a == "" || a == "none" {
				continue
			}
			if _, ok := ansiAttributes[a]; !ok {
				return nil, fmt.Errorf("终端角色 %s 的属性非法：%q", name, a)
			}
			attrs = append(attrs, a)
		}
		r.roles[name] = Role{Name: name, Color: color, ANSISlot: slot, Attributes: attrs}
	}
	return r, nil
}

// NewFromEnv 按环境变量构造渲染器。
//
// 取值约定：
//   - SSO_TOKENS_FILE：令牌文件路径，缺省用随二进制打包的令牌；
//   - SSO_COLOR_MODE：auto（默认）/ ansi / truecolor / none；
//   - NO_COLOR：非空即纯文本；FORCE_COLOR、CLICOLOR_FORCE：非空即强制着色；
//   - 其余按是否为终端判定（见 ResolveMode）。
func NewFromEnv() (*Renderer, error) {
	getenv := os.Getenv
	mode := ResolveMode(getenv, isTerminal(os.Stdout))
	truecolor := false
	switch strings.ToLower(strings.TrimSpace(getenv("SSO_COLOR_MODE"))) {
	case "", "auto":
	case "none", "plain", "off":
		mode = ModeNever
	case "ansi", "on":
		mode = ModeAlways
	case "truecolor", "24bit":
		mode = ModeAlways
		truecolor = true
	default:
		return nil, fmt.Errorf("SSO_COLOR_MODE 取值非法：可选 auto / ansi / truecolor / none")
	}
	t, err := LoadDefaultTokens()
	if path := strings.TrimSpace(getenv("SSO_TOKENS_FILE")); path != "" {
		t, err = LoadTokensFile(path)
	}
	if err != nil {
		return nil, err
	}
	r, err := NewFromTokens(t, mode)
	if err != nil {
		return nil, err
	}
	r.truecolor = truecolor
	return r, nil
}

// ResolveMode 依据环境变量与是否为终端判定着色模式。
// 判定顺序固定：NO_COLOR → FORCE_COLOR / CLICOLOR_FORCE → TERM=dumb → 是否终端。
func ResolveMode(getenv func(string) string, isTTY bool) Mode {
	if getenv("NO_COLOR") != "" {
		return ModeNever
	}
	if getenv("FORCE_COLOR") != "" || getenv("CLICOLOR_FORCE") != "" {
		return ModeAlways
	}
	if getenv("TERM") == "dumb" {
		return ModeNever
	}
	if isTTY {
		return ModeAlways
	}
	return ModeNever
}

// isTerminal 判断文件是否连着终端。
// 用 Stat 而不引外部依赖：字符设备即终端。
func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// Mode 返回当前着色模式。
func (r *Renderer) Mode() Mode { return r.mode }

// Enabled 是否会输出转义序列。
func (r *Renderer) Enabled() bool { return r.mode != ModeNever }

// Tokens 返回底层令牌集合，供导出包取样式变量。
func (r *Renderer) Tokens() *Tokens { return r.tokens }

// Role 取某个语义角色的渲染约定。
func (r *Renderer) Role(name string) (Role, bool) {
	role, ok := r.roles[name]
	return role, ok
}

// Normal 用正文角色渲染文本。
func (r *Renderer) Normal(s string) string { return r.render(RoleNormal, s) }

// Info 用提示角色渲染文本。
func (r *Renderer) Info(s string) string { return r.render(RoleInfo, s) }

// Warning 用警告角色渲染文本。
func (r *Renderer) Warning(s string) string { return r.render(RoleWarning, s) }

// Danger 用错误角色渲染文本。
func (r *Renderer) Danger(s string) string { return r.render(RoleDanger, s) }

// Success 用成功角色渲染文本。
func (r *Renderer) Success(s string) string { return r.render(RoleSuccess, s) }

// Muted 用弱化角色渲染文本。
func (r *Renderer) Muted(s string) string { return r.render(RoleMuted, s) }

// render 按角色着色。纯文本模式直接原样返回，不留半截转义序列。
func (r *Renderer) render(roleName, s string) string {
	if r.mode == ModeNever {
		return s
	}
	role, ok := r.roles[roleName]
	if !ok {
		return s
	}
	var codes []string
	if r.truecolor && role.ANSISlot != "default" {
		codes = append(codes, "38;2;"+strconv.Itoa(int(role.Color.R))+
			";"+strconv.Itoa(int(role.Color.G))+";"+strconv.Itoa(int(role.Color.B)))
	} else if fg := ansiSlots[role.ANSISlot]; fg != "" {
		codes = append(codes, fg)
	}
	for _, a := range role.Attributes {
		if c := ansiAttributes[a]; c != "" {
			codes = append(codes, c)
		}
	}
	if len(codes) == 0 {
		return s
	}
	return "\x1b[" + strings.Join(codes, ";") + "m" + s + "\x1b[0m"
}
