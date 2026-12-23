package srun

import (
	"fmt"
	"strings"
)

// Rejection describes how a portal login rejection is interpreted.
type Rejection struct {
	// Code is the raw error code returned by the portal (or "unknown").
	Code string
	// ReasonCode is the CheckResult reason_code (FAIL_LOGIN_REJECTED or FAIL_LOGIN_UNKNOWN).
	ReasonCode string
	// Message is a Chinese user-facing explanation including the raw code.
	Message string
	// Retryable reports whether the rejection counts as an ordinary failure.
	Retryable bool
	// PauseCredential indicates an immediate credential-type pause.
	PauseCredential bool
	// PauseReasonCode is USER_MUST_MODIFY_PASSWORD or LOGIN_AUTH_UNSUPPORTED.
	PauseReasonCode string
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	if cut <= 0 {
		cut = max
	}
	return s[:cut] + "…"
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// ClassifyLoginError maps a portal error code/message to a stable rejection.
func ClassifyLoginError(code, errorMsg string) Rejection {
	rawCode := strings.TrimSpace(code)
	if rawCode == "" {
		rawCode = "unknown"
	}
	lowerCode := strings.ToLower(rawCode)
	combined := strings.ToLower(rawCode + " " + errorMsg)

	// Credential-type non-retryable: must modify password.
	if lowerCode == "user_must_modify_password" ||
		strings.Contains(combined, "user_must_modify_password") ||
		strings.Contains(combined, "must_modify_password") ||
		strings.Contains(combined, "修改密码") {
		return Rejection{
			Code:            rawCode,
			ReasonCode:      "FAIL_LOGIN_REJECTED",
			Message:         fmt.Sprintf("登录被拒绝：需修改密码 (%s)，请先在门户修改密码后重新保存凭据并恢复", rawCode),
			Retryable:       false,
			PauseCredential: true,
			PauseReasonCode: "USER_MUST_MODIFY_PASSWORD",
		}
	}
	// Captcha / secondary authentication is unsupported: pause immediately.
	if containsAny(combined, "captcha", "verify_code", "verification", "sms", "二次", "验证码", "动态码", "otp") {
		return Rejection{
			Code:            rawCode,
			ReasonCode:      "FAIL_LOGIN_REJECTED",
			Message:         fmt.Sprintf("登录被拒绝：需要验证码或二次认证，当前不支持 (%s)", rawCode),
			Retryable:       false,
			PauseCredential: true,
			PauseReasonCode: "LOGIN_AUTH_UNSUPPORTED",
		}
	}
	// Common readable rejections.
	switch lowerCode {
	case "user_not_found", "account_not_found", "user_not_exist", "not_found":
		return Rejection{
			Code:       rawCode,
			ReasonCode: "FAIL_LOGIN_REJECTED",
			Message:    fmt.Sprintf("登录被拒绝：账号不存在 (%s)", rawCode),
			Retryable:  true,
		}
	case "password_error", "user_password_error", "password_wrong", "wrong_password":
		return Rejection{
			Code:       rawCode,
			ReasonCode: "FAIL_LOGIN_REJECTED",
			Message:    fmt.Sprintf("登录被拒绝：密码错误 (%s)", rawCode),
			Retryable:  true,
		}
	case "user_disabled", "user_removed", "user_cancelled", "user_not_active":
		return Rejection{
			Code:       rawCode,
			ReasonCode: "FAIL_LOGIN_REJECTED",
			Message:    fmt.Sprintf("登录被拒绝：用户被禁用或已注销 (%s)", rawCode),
			Retryable:  true,
		}
	case "user_online_count_exceeded", "logout_fail", "online_count_exceeded", "user_online_exceeded":
		return Rejection{
			Code:       rawCode,
			ReasonCode: "FAIL_LOGIN_REJECTED",
			Message:    fmt.Sprintf("登录被拒绝：已达在线设备上限 (%s)", rawCode),
			Retryable:  true,
		}
	}
	msg := truncateBytes(strings.TrimSpace(errorMsg), 120)
	if msg != "" {
		return Rejection{
			Code:       rawCode,
			ReasonCode: "FAIL_LOGIN_UNKNOWN",
			Message:    fmt.Sprintf("登录失败：未知错误码 %s (%s)", rawCode, msg),
			Retryable:  true,
		}
	}
	return Rejection{
		Code:       rawCode,
		ReasonCode: "FAIL_LOGIN_UNKNOWN",
		Message:    fmt.Sprintf("登录失败：未知错误码 %s", rawCode),
		Retryable:  true,
	}
}
