// Package api implements the local HTTP/Unix control API and static panel
// serving for CampusGuard, following docs/API.md.
package api

import (
	"context"
	"fmt"

	"campusguard/internal/network"
)

// Error is the API error object.
type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// ErrorResponse is the uniform error envelope.
type ErrorResponse struct {
	Error Error `json:"error"`
}

// APIError is an error carrying an API code and HTTP status.
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
	Details    map[string]any
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError builds an APIError. Details may be nil.
func NewError(status int, code, message string, details map[string]any) *APIError {
	if details == nil {
		details = map[string]any{}
	}
	return &APIError{HTTPStatus: status, Code: code, Message: message, Details: details}
}

// PauseInfo describes the pause state (nulls when not paused).
type PauseInfo struct {
	Kind       *string `json:"kind"`
	ReasonCode *string `json:"reason_code"`
	Reason     *string `json:"reason"`
	At         *string `json:"at"`
}

// EmptyPauseInfo returns an all-null PauseInfo.
func EmptyPauseInfo() PauseInfo { return PauseInfo{} }

// CheckResult is the structured result of a single detection round.
type CheckResult struct {
	Outcome    string `json:"outcome"`
	ReasonCode string `json:"reason_code"`
	Message    string `json:"message"`
	At         string `json:"at"`
	DurationMS int64  `json:"duration_ms"`
}

// Status is GET /api/v1/status payload.
type Status struct {
	Version             string       `json:"version"`
	ServerTime          string       `json:"server_time"`
	State               string       `json:"state"`
	Configured          bool         `json:"configured"`
	Online              *bool        `json:"online"`
	Checking            bool         `json:"checking"`
	NetworkMode         *string      `json:"network_mode"`
	Interface           *string      `json:"interface"`
	BoundGateway        *string      `json:"bound_gateway"`
	CurrentGateway      *string      `json:"current_gateway"`
	CurrentIPv4         []string     `json:"current_ipv4"`
	CurrentSSID         *string      `json:"current_ssid"`
	Username            string       `json:"username"`
	PasswordSaved       bool         `json:"password_saved"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	FailureThreshold    int          `json:"failure_threshold"`
	Paused              bool         `json:"paused"`
	Pause               PauseInfo    `json:"pause"`
	LastResult          *CheckResult `json:"last_result"`
	LastCheckAt         *string      `json:"last_check_at"`
	NextCheckAt         *string      `json:"next_check_at"`
	IntervalSeconds     int          `json:"interval_seconds"`
	CSRFToken           string       `json:"csrf_token"`
}

// ConfigView is GET /api/v1/config payload (never contains a password).
type ConfigView struct {
	Configured      bool   `json:"configured"`
	NetworkMode     string `json:"network_mode"`
	Interface       string `json:"interface"`
	InterfaceMAC    string `json:"interface_mac"`
	BoundGateway    string `json:"bound_gateway"`
	Username        string `json:"username"`
	PasswordSaved   bool   `json:"password_saved"`
	ListenAddr      string `json:"listen_addr"`
	IntervalSeconds int    `json:"interval_seconds"`
	AuthEnabled     bool   `json:"auth_enabled"`
}

// SaveConfigRequest is the PUT /api/v1/config request body.
type SaveConfigRequest struct {
	NetworkMode     *string `json:"network_mode"`
	Interface       *string `json:"interface"`
	Username        *string `json:"username"`
	Password        *string `json:"password"`
	SaveAndLogin    bool    `json:"save_and_login"`
	ListenAddr      *string `json:"listen_addr"`
	IntervalSeconds *int    `json:"interval_seconds"`
}

// SaveConfigResponse is the PUT /api/v1/config response body.
type SaveConfigResponse struct {
	Config          ConfigView   `json:"config"`
	Status          Status       `json:"status"`
	Login           *CheckResult `json:"login"`
	RestartRequired bool         `json:"restart_required"`
}

// ClearedInfo reports which resources were cleared.
type ClearedInfo struct {
	Credentials bool `json:"credentials"`
	Logs        bool `json:"logs"`
}

// ClearResponse is the DELETE /api/v1/config response.
type ClearResponse struct {
	Cleared ClearedInfo `json:"cleared"`
	Status  Status      `json:"status"`
}

// CheckResponse is the POST /api/v1/check response.
type CheckResponse struct {
	Result              CheckResult `json:"result"`
	Coalesced           bool        `json:"coalesced"`
	State               string      `json:"state"`
	Online              *bool       `json:"online"`
	ConsecutiveFailures int         `json:"consecutive_failures"`
	Paused              bool        `json:"paused"`
	Pause               PauseInfo   `json:"pause"`
}

// LogsResponse is the GET /api/v1/logs response.
type LogsResponse struct {
	Lines      []string `json:"lines"`
	Count      int      `json:"count"`
	Limit      int      `json:"limit"`
	HasMore    bool     `json:"has_more"`
	TotalBytes int64    `json:"total_bytes"`
}

// InterfacesResponse is the GET /api/v1/interfaces response.
type InterfacesResponse struct {
	Interfaces []network.Interface `json:"interfaces"`
	ServerTime string              `json:"server_time"`
}

// Daemon is the control surface consumed by the API layer.
type Daemon interface {
	Status() Status
	Config() ConfigView
	SaveConfig(req SaveConfigRequest) (SaveConfigResponse, error)
	Clear() (ClearResponse, error)
	Check(ctx context.Context) (CheckResponse, error)
	Pause(reason string) (Status, error)
	Resume(ctx context.Context) (Status, error)
	Logs(limit int) (LogsResponse, error)
	Interfaces() (InterfacesResponse, error)
	AuthTokenHash() string
}
