package normalize

import (
	"strings"
	"testing"
)

func TestTokenizerScanVariants(t *testing.T) {
	variants := []string{"扫码", "扫 码", "扫码枪", "扫码没反应"}
	// 四种写法切分后至少共享一个共同 token。
	base := Tokenize(variants[0]).Tokens
	baseSet := map[string]bool{}
	for _, tok := range base {
		baseSet[tok] = true
	}
	for _, v := range variants[1:] {
		found := false
		for _, tok := range Tokenize(v).Tokens {
			if baseSet[tok] {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%q 与 %q 无共同 token", v, variants[0])
		}
	}
	if !SharedToken("扫码", "扫 码") || !SharedToken("扫码", "扫码枪") {
		t.Error("SharedToken 应识别扫码变体")
	}
}

func TestTokenizerTermAtomic(t *testing.T) {
	r := Tokenize("账号 zhangsan2026 的 CAS ticket 校验失败 SSO 登录")
	joined := strings.Join(r.Tokens, " ")
	for _, atom := range []string{"zhangsan2026", "sso"} {
		if !strings.Contains(joined, atom) {
			t.Errorf("英文术语 %q 应作原子 token，实际：%v", atom, r.Tokens)
		}
	}
	// atom 里不应出现被拆散的单字母。
	for _, tok := range r.Tokens {
		if tok == "z" || tok == "s" {
			t.Errorf("英文术语被拆散：%v", r.Tokens)
		}
	}
}

func TestTokenizerDegrade(t *testing.T) {
	r := Tokenize("用户扫码")
	if !r.Degraded || r.JiebaPresent {
		t.Errorf("jieba 不可得应标降级：%+v", r)
	}
	rep := DivergenceReport("扫码没反应")
	if !strings.Contains(rep, "词级") || !strings.Contains(rep, "降级") {
		t.Errorf("doctor 报告不可读：%s", rep)
	}
}
