package gateway

import "sso-login-triage/internal/model"

// 错误分类常量别名：沿用 model 包口径，gateway 包内用短名。
const (
	ErrClassUnreachable = model.ErrClassUnreachable
	ErrClassTimeout     = model.ErrClassTimeout
	ErrClassProtocol    = model.ErrClassProtocol
	ErrClassSchema      = model.ErrClassSchema
	ErrClassNone        = model.ErrClassNone
)
