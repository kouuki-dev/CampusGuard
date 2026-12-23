package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"campusguard/internal/api"
	"campusguard/internal/config"
)

const (
	stateVersion = 1

	FailureThreshold = 3
)

// persistedState is the on-disk state.json structure.
type persistedState struct {
	Version             int              `json:"version"`
	Paused              bool             `json:"paused"`
	PauseKind           string           `json:"pause_kind,omitempty"`
	PauseReasonCode     string           `json:"pause_reason_code,omitempty"`
	PauseReason         string           `json:"pause_reason,omitempty"`
	PausedAt            string           `json:"paused_at,omitempty"`
	ConsecutiveFailures int              `json:"consecutive_failures"`
	LastResult          *api.CheckResult `json:"last_result,omitempty"`
}

func loadPersistedState(logWarn func(string)) persistedState {
	st := persistedState{Version: stateVersion}
	data, err := os.ReadFile(config.StatePath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && logWarn != nil {
			logWarn("读取状态文件失败，使用默认状态: " + err.Error())
		}
		return st
	}
	if strings.TrimSpace(string(data)) == "" {
		return st
	}
	var parsed persistedState
	if err := json.Unmarshal(data, &parsed); err != nil {
		if logWarn != nil {
			logWarn("状态文件损坏，已降级为未暂停/失败计数 0: " + err.Error())
		}
		return st
	}
	parsed.Version = stateVersion
	if parsed.ConsecutiveFailures < 0 {
		parsed.ConsecutiveFailures = 0
	}
	if !parsed.Paused {
		// Rule: failure count is reset on normal (non-paused) restart.
		parsed.ConsecutiveFailures = 0
		parsed.PauseKind = ""
		parsed.PauseReasonCode = ""
		parsed.PauseReason = ""
		parsed.PausedAt = ""
	}
	return parsed
}

func (d *Daemon) persistStateLocked() error {
	ps := persistedState{
		Version:             stateVersion,
		Paused:              d.state.Paused,
		PauseKind:           d.state.PauseKind,
		PauseReasonCode:     d.state.PauseReasonCode,
		PauseReason:         d.state.PauseReason,
		PausedAt:            d.state.PausedAt,
		ConsecutiveFailures: d.state.ConsecutiveFailures,
		LastResult:          d.state.LastResult,
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := config.EnsureDir(config.DataDir(), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(config.StatePath(), data, 0o600)
}

func formatTime(t time.Time) string {
	return t.In(time.Local).Format(time.RFC3339)
}

func optionalTimeString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := formatTime(*t)
	return &s
}

func parseTime(s string) *time.Time {
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

func (d *Daemon) pauseInfoLocked() api.PauseInfo {
	if !d.state.Paused {
		return api.EmptyPauseInfo()
	}
	kind := d.state.PauseKind
	code := d.state.PauseReasonCode
	reason := d.state.PauseReason
	at := d.state.PausedAt
	return api.PauseInfo{
		Kind:       &kind,
		ReasonCode: &code,
		Reason:     &reason,
		At:         &at,
	}
}

func (d *Daemon) clearPauseLocked() {
	d.state.Paused = false
	d.state.PauseKind = ""
	d.state.PauseReasonCode = ""
	d.state.PauseReason = ""
	d.state.PausedAt = ""
}
