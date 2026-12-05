// Package gateway · 降级信号（Task 35）。
//
// 模型不可达（unreachable / timeout / protocol_error / schema_error 四类）时返回可判定的降级信号，
// 业务层据此标 answer_source=retrieval_only 且禁止写回（R3：模型输出永不改业务状态）。
package gateway

// DegradeSignal 降级信号。
type DegradeSignal struct {
	Degraded     bool   `json:"degraded"`
	ReasonClass  string `json:"reason_class"`
	Reason       string `json:"reason"`
	AnswerSource string `json:"answer_source"`
	WriteBackAllowed bool `json:"write_back_allowed"`
}

// DegradeReasonText 四类错误各自的降级原因文案。
func DegradeReasonText(class string) string {
	switch class {
	case ErrClassUnreachable:
		return "模型服务不可达，本批答复未经模型生成"
	case ErrClassTimeout:
		return "模型调用超时，本批答复未经模型生成"
	case ErrClassProtocol:
		return "模型响应协议错误，本批答复未经模型生成"
	case ErrClassSchema:
		return "模型输出校验失败，本批答复未经模型生成"
	default:
		return "模型不可用，本批答复未经模型生成"
	}
}

// BuildDegradeSignal 由错误分类生成降级信号：四类都禁止写回。
func BuildDegradeSignal(err error) DegradeSignal {
	if err == nil {
		return DegradeSignal{AnswerSource: "model", WriteBackAllowed: true}
	}
	class := ErrClassUnreachable
	if ge, ok := err.(*GatewayError); ok {
		class = ge.Class
	}
	return DegradeSignal{
		Degraded: true, ReasonClass: class, Reason: DegradeReasonText(class),
		AnswerSource: "retrieval_only", WriteBackAllowed: false,
	}
}

// IsUnreachable 是否四类不可达之一（GatewayError 分类在此统一判定）。
func IsUnreachable(err error) bool { return err != nil }
