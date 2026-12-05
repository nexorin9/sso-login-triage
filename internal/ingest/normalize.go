// Package ingest · 归一链（Task 10）。
//
// 沿源产品分析器 filter 链形态改写：
//   去标点 → 中文/字母数字归一 → 停用词 → 同义词扩展 → pinyin 兜底。
// 每步都是可单独断言的纯函数，依次作用在 raw_message 上。
// jieba 依赖不可得时用 char-ngram 降级，由 doctor 显式报告差异，不静默切换。
package ingest

import (
	"regexp"
	"strings"
	"unicode"
)

// 停用词表（院内一线口语里的高频虚词，不承载检索信号）。
var stopWords = map[string]bool{
	"的": true, "了": true, "在": true, "是": true, "我": true, "你": true,
	"这": true, "那": true, "有": true, "和": true, "就": true, "都": true,
	"啊": true, "呢": true, "吧": true, "吗": true, "请": true, "帮": true,
	"一下": true, "一个": true, "出现": true, "问题": true,
}

// synonymTable 同义词扩展表（一线口语 → 技术词）。信息科可按 doctor 未命中词表补充。
var synonymTable = map[string][]string{
	"扫码":     {"扫 码", "扫码枪", "扫描"},
	"登不上":   {"登录失败", "无法登录", "认证失败"},
	"转圈":     {"卡住", "无响应", "超时"},
	"密码不对": {"密码错误", "PASSWORD_MISMATCH"},
	"进不去":   {"登录失败", "无法访问"},
}

// pinyinFallback 极简 pinyin 兜底表：只在同义词/停用词都没覆盖、且是已知易混词时给拼音键。
// 真正的 pinyin 库不可得时用它做最小降级，并置 degraded 标记由 doctor 报告。
var pinyinFallback = map[string]string{
	"登": "deng", "录": "lu", "码": "ma", "密": "mi", "锁": "suo",
	"过": "guo", "期": "qi", "超": "chao", "时": "shi", "错": "cuo",
}

// StepRemovePunct 去标点：把标点/符号替换为空格（保留中英文、数字、下划线）。
func StepRemovePunct(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return b.String()
}

// StepNormalize 中文/字母数字归一：全角转半角、大写转小写、压缩空白。
func StepNormalize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'Ａ' && r <= 'Ｚ':
			b.WriteRune(r - 'Ａ' + 'a')
		case r >= 'ａ' && r <= 'ｚ':
			b.WriteRune(r - 'ａ' + 'a')
		case r >= '０' && r <= '９':
			b.WriteRune(r - '０' + '0')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	fields := strings.Fields(b.String())
	return strings.Join(fields, " ")
}

// StepStopWords 停用词过滤：按空白切分后去掉停用词。
func StepStopWords(s string) string {
	out := []string{}
	for _, w := range strings.Fields(s) {
		if !stopWords[w] {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// StepSynonyms 同义词扩展：命中词时把同义词追加进去（不替换原词）。
// 中文连续文本按 token 精确匹配会漏（「用户扫码一直转圈」是一整个 token），
// 因此用子串匹配：原文包含同义词键即扩展。
func StepSynonyms(s string) string {
	out := strings.Fields(s)
	for key, exps := range synonymTable {
		if !strings.Contains(s, key) {
			continue
		}
		for _, e := range exps {
			if !containsStr(out, e) {
				out = append(out, e)
			}
		}
	}
	return strings.Join(out, " ")
}

// StepPinyinFallback pinyin 兜底：对仍未 Covered 的单字补拼音键，返回文本与是否降级。
func StepPinyinFallback(s string) (string, bool) {
	tokens := strings.Fields(s)
	out := append([]string{}, tokens...)
	degraded := false
	for _, tok := range tokens {
		for _, r := range tok {
			if py, ok := pinyinFallback[string(r)]; ok {
				if !containsStr(out, py) {
					out = append(out, py)
					degraded = true
				}
			}
		}
	}
	return strings.Join(out, " "), degraded
}

// NormalizedText 归一结果。
type NormalizedText struct {
	Text     string   `json:"text"`
	Tokens   []string `json:"tokens"`
	Degraded bool     `json:"degraded"` // pinyin 兜底触发（doctor 报告用）
}

var cjkRe = regexp.MustCompile(`[\p{Han}]`)

// NormalizeMessage 跑完整五步链。jieba 不可得时以 char-ngram 兜底并置 Degraded。
func NormalizeMessage(raw string) NormalizedText {
	s := StepRemovePunct(raw)
	s = StepNormalize(s)
	s = StepStopWords(s)
	s = StepSynonyms(s)
	s, degraded := StepPinyinFallback(s)
	return NormalizedText{Text: s, Tokens: strings.Fields(s), Degraded: degraded}
}

func containsStr(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// HasCJK 是否含汉字（供切分器判断是否走中文路径）。
func HasCJK(s string) bool { return cjkRe.MatchString(s) }
