// Package normalize 提供中文切分双路：jieba 词级 + char-group 字符级（Task 12）。
//
// 源产品切分能力多路并存（tantivy analyzer/tokenizers/mod.rs:12-18 的
// JiebaTokenizer / CharGroupTokenizer / NgramTokenizerWithChars）。本项目同形态改写：
// 词级保证术语精度，char-group 保证未登录词/错别字可召回，两路并集进倒排索引。
// jieba 依赖不可得时降级 char-ngram，并置 Degraded 标记由 doctor 报告，不静默切换。
package normalize

import (
	"regexp"
	"strings"
	"unicode"
)

// TermPattern 英文/数字术语原子模式：账号、工单号、CAS ticket、SSO 等整段保留。
var termPattern = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_\-#\.]*|\d{4,}`)

// dictWords 内置词级词典（jieba 不可得时的最小词表；覆盖院内常见术语与口语）。
// 真 jieba 接入后本表作为补充专有词，不替换 jieba 结果。
var dictWords = []string{
	"扫码", "扫 码", "扫码枪", "扫码没反应", "扫描", "转圈", "登录", "登录失败", "认证", "认证失败",
	"密码", "密码错误", "账号", "账号锁定", "锁定", "验证码", "会话", "会话超时", "超时", "工牌",
	"凭证", "终端", "授权", "权限", "信息安全", "重新登录", "刷新", "前置机", "单据", "处理",
}

// TokenizeResult 切分结果。
type TokenizeResult struct {
	Tokens       []string `json:"tokens"`
	WordLevel    []string `json:"word_level"`
	CharLevel    []string `json:"char_level"`
	Degraded     bool     `json:"degraded"`      // jieba 不可得，降级 char-ngram
	JiebaPresent bool     `json:"jieba_present"` // 是否用了真 jieba（本实现为 false）
}

// Tokenize 双路切分并取并集：英文术语原子保留，中文走词级 + char-group。
func Tokenize(text string) TokenizeResult {
	res := TokenizeResult{Degraded: true, JiebaPresent: false} // 未引入 jieba → 降级
	seen := map[string]bool{}
	add := func(tok string) {
		tok = strings.TrimSpace(strings.ToLower(tok))
		if tok == "" || seen[tok] {
			return
		}
		seen[tok] = true
		res.Tokens = append(res.Tokens, tok)
	}

	// 先抽英文/数字原子 token，并替换为占位以免被中文切分拆散。
	placeholders := map[string]string{}
	work := text
	for i, m := range termPattern.FindAllString(text, -1) {
		ph := "\x00TERM" + string(rune('A'+i%26)) + "\x00"
		placeholders[ph] = m
		work = strings.Replace(work, m, ph, 1)
		add(m)
	}

	// 词级：词典最长匹配（jieba 降级实现）。
	wordLevel := []string{}
	for _, w := range dictWords {
		if strings.Contains(work, w) {
			wordLevel = append(wordLevel, w)
			add(w)
		}
	}
	// 字符级：char-group —— 每个汉字单字 token（char-ngram 的 1-gram）。
	charLevel := []string{}
	for _, r := range work {
		if unicode.Is(unicode.Han, r) {
			charLevel = append(charLevel, string(r))
			add(string(r))
		}
	}
	// 还原占位符（英文原子已在上面 add）。
	for ph, term := range placeholders {
		work = strings.ReplaceAll(work, ph, term)
	}

	res.WordLevel = wordLevel
	res.CharLevel = charLevel
	return res
}

// SharedToken 判断两段文本的切分结果是否共享至少一个 token（一致性检查用）。
func SharedToken(a, b string) bool {
	set := map[string]bool{}
	for _, t := range Tokenize(a).Tokens {
		set[t] = true
	}
	for _, t := range Tokenize(b).Tokens {
		if set[t] {
			return true
		}
	}
	return false
}

// DivergenceReport 两路切分差异（供 doctor 判断是否补词表）。
func DivergenceReport(text string) string {
	r := Tokenize(text)
	var b strings.Builder
	b.WriteString("词级: ")
	b.WriteString(strings.Join(r.WordLevel, " "))
	b.WriteString(" | 字符级: ")
	b.WriteString(strings.Join(r.CharLevel, " "))
	if r.Degraded {
		b.WriteString(" | 降级: jieba 不可得，已用 char-ngram")
	}
	return b.String()
}
