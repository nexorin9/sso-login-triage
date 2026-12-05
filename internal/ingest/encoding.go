// Package ingest 负责把三种真实取数形态洗成统一的 model.AuditEvent。
//
// 本文件解决「文件投递」形态的第一层问题：编码探测。
// 院内 SSO/CAS 审计导出常见 GB18030，终端与文件服务器编码设置不一致时同一批次里
// UTF-8 与 GB18030 混编；编码判不出来时必须报错让人指定，绝不猜。
package ingest

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const (
	// EncodingUTF8 UTF-8 编码。
	EncodingUTF8 = "utf-8"
	// EncodingGB18030 GB18030 编码（国标汉字编码，院内导出常见）。
	EncodingGB18030 = "gb18030"
)

// ErrEncodingUnknown 编码不可判定。调用方必须显式指定编码，不得按默认值硬解。
var ErrEncodingUnknown = errors.New("无法判定文件编码")

// DetectAndDecode 探测文件编码并解码为 UTF-8 文本。
//
// 判定顺序：
//  1. 显式指定（forced 非空）时按指定编码解，失败即报错，不回落；
//  2. 字节是合法 UTF-8 → 按 UTF-8 解（先剥 BOM）；
//  3. 否则试 GB18030，解码结果若仍是合法 UTF-8 才算成立；
//  4. 都不成立 → 返回 ErrEncodingUnknown，提示用 --encoding 指定。
func DetectAndDecode(raw []byte, forced string) (text string, encoding string, err error) {
	switch forced {
	case "":
		// 走自动探测。
	case EncodingUTF8:
		text = stripBOM(string(raw))
		if !utf8.ValidString(text) {
			return "", "", fmt.Errorf("已指定 --encoding utf-8，但文件不是合法 UTF-8")
		}
		return text, EncodingUTF8, nil
	case EncodingGB18030:
		text, err = decodeGB18030(raw)
		if err != nil {
			return "", "", fmt.Errorf("已指定 --encoding gb18030，但解码失败：%w", err)
		}
		return text, EncodingGB18030, nil
	default:
		return "", "", fmt.Errorf("不支持的编码 %q（可选：%s / %s）", forced, EncodingUTF8, EncodingGB18030)
	}

	payload := stripBOMBytes(raw)
	if utf8.Valid(payload) {
		return string(payload), EncodingUTF8, nil
	}
	text, err = decodeGB18030(raw)
	if err != nil {
		return "", "", fmt.Errorf("%w：%v；请用 --encoding 指定编码", ErrEncodingUnknown, err)
	}
	return text, EncodingGB18030, nil
}

// decodeGB18030 用 GB18030 解码器解到 UTF-8，并校验结果是合法 UTF-8。
// 解码器遇到非法字节会替换为 U+FFFD 而不报错；出现替换字符说明原始字节
// 不是合法 GB18030，必须按「编码不可判」处理，绝不把替换后的乱码当成成功解码。
func decodeGB18030(raw []byte) (string, error) {
	out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), raw)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(out) {
		return "", fmt.Errorf("GB18030 解码结果不是合法 UTF-8")
	}
	if strings.ContainsRune(string(out), utf8.RuneError) {
		return "", fmt.Errorf("GB18030 解码出现非法字节（替换符 U+FFFD）")
	}
	return string(out), nil
}

// stripBOM 去掉 UTF-8 BOM（Excel 导出的 CSV 常见）。
func stripBOM(s string) string {
	return strings.TrimPrefix(s, "\ufeff")
}

// stripBOMBytes 去掉 UTF-8 BOM 字节前缀。
func stripBOMBytes(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}
