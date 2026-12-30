package daemon

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"campusguard/internal/api"
	"campusguard/internal/config"
	"campusguard/internal/logstore"
	"campusguard/internal/network"
	"campusguard/internal/srun"
)

const roundBudget = 20 * time.Second

type roundOutcome struct {
	result          api.CheckResult
	pauseKind       string
	pauseReasonCode string
	pauseReason     string
}

func pauseReasonForCode(code string) string {
	switch code {
	case "USER_MUST_MODIFY_PASSWORD":
		return "需修改密码，请先在门户修改密码后重新保存凭据并恢复"
	case "LOGIN_AUTH_UNSUPPORTED":
		return "登录需要验证码或二次认证，当前不支持，已暂停自动登录"
	default:
		return "凭据类错误，已暂停自动登录"
	}
}

func credentialErrMessage(err error) string {
	switch {
	case errors.Is(err, config.ErrCredNotFound):
		return "未找到已保存的凭据，请重新保存配置"
	case errors.Is(err, config.ErrCredCorrupt):
		return "凭据损坏或无法解密，请重新保存凭据"
	case errors.Is(err, config.ErrCredPermission):
		return "凭据文件权限不安全且无法收敛，请修复权限后重试"
	case errors.Is(err, config.ErrCredKeyUnavailable):
		return "无法读取机器标识以派生凭据密钥"
	default:
		return "凭据不可用，请重新保存凭据"
	}
}

func ipAllowed(ip string, ips []string) bool {
	p := net.ParseIP(strings.TrimSpace(ip))
	if p == nil {
		return false
	}
	for _, s := range ips {
		if q := net.ParseIP(strings.TrimSpace(s)); q != nil && q.Equal(p) {
			return true
		}
	}
	return false
}

func (d *Daemon) pausedRoundErrorLocked() *api.APIError {
	return api.NewError(409, "PAUSED", "当前已暂停，请先恢复后再执行检测", map[string]any{
		"pause_kind":  d.state.PauseKind,
		"reason_code": d.state.PauseReasonCode,
		"paused_at":   d.state.PausedAt,
	})
}

// pausedRoundError re-checks the paused state under d.mu. It returns a PAUSED
// API error when the daemon is paused (or the round context was canceled by
// Pause), guaranteeing no network requests are started after Pause returns.
func (d *Daemon) pausedRoundError(ctx context.Context) error {
	d.mu.Lock()
	if d.state.Paused {
		err := d.pausedRoundErrorLocked()
		d.mu.Unlock()
		return err
	}
	d.mu.Unlock()
	if ctx.Err() != nil {
		return api.NewError(409, "CHECK_TIMEOUT", "检测已取消", nil)
	}
	return nil
}

func (d *Daemon) performRound(ctx context.Context) (roundOutcome, error) {
	realStart := time.Now()
	roundCtx, cancel := context.WithTimeout(ctx, roundBudget)
	defer cancel()

	d.mu.Lock()
	if d.state.Paused {
		err := d.pausedRoundErrorLocked()
		d.mu.Unlock()
		return roundOutcome{}, err
	}
	cfg := d.cfg
	d.mu.Unlock()

	finish := func(outcome, code, msg string) (roundOutcome, error) {
		return roundOutcome{
			result: api.CheckResult{
				Outcome:    outcome,
				ReasonCode: code,
				Message:    msg,
				At:         formatTime(d.clock.Now()),
				DurationMS: time.Since(realStart).Milliseconds(),
			},
		}, nil
	}

	// Credentials must be usable before any network activity.
	password, credErr := config.LoadCredentials(cfg.Username)
	if credErr != nil {
		d.log.Warn("error", "FAIL_CREDENTIAL", credentialErrMessage(credErr))
		return finish("failure", "FAIL_CREDENTIAL", credentialErrMessage(credErr))
	}

	// Step 1: interface existence/link/IPv4.
	info, err := network.InterfaceCheck(d.reader, cfg.Interface)
	if err != nil {
		switch {
		case errors.Is(err, network.ErrInterfaceDown):
			return finish("skip", "SKIP_INTERFACE_DOWN", "所选网卡未启用或链路断开")
		case errors.Is(err, network.ErrNoIPv4):
			return finish("skip", "SKIP_NO_IPV4", "所选网卡没有有效 IPv4 地址")
		default:
			return finish("skip", "SKIP_INTERFACE_MISSING", "所选网卡不存在")
		}
	}

	// Step 2: MAC binding.
	if cfg.InterfaceMAC != "" && !strings.EqualFold(cfg.InterfaceMAC, info.MAC) {
		return finish("skip", "SKIP_INTERFACE_CHANGED", "网卡链路标识已变化，请重新保存绑定")
	}

	// Step 3: wireless exact SSID match.
	if config.IsWirelessMode(cfg.NetworkMode) {
		ssid, err := d.reader.SSID(cfg.Interface)
		if err != nil {
			return finish("skip", "SKIP_SSID_UNAVAILABLE", "无法读取当前 Wi-Fi SSID（"+network.SSIDReason(err)+"）")
		}
		if ssid != cfg.NetworkMode {
			return finish("skip", "SKIP_SSID_MISMATCH", "当前 Wi-Fi SSID 与配置不一致")
		}
	}

	// Step 4: gateway binding.
	gw, ambiguous, err := d.reader.DefaultGateway(cfg.Interface)
	if ambiguous || errors.Is(err, network.ErrAmbiguousGateway) {
		return finish("skip", "SKIP_GATEWAY_AMBIGUOUS", "无法确定唯一默认网关，按不匹配处理")
	}
	if err != nil {
		return finish("skip", "SKIP_GATEWAY_AMBIGUOUS", "无法读取默认网关，按不匹配处理")
	}
	if gw != cfg.BoundGateway {
		return finish("skip", "SKIP_GATEWAY_MISMATCH", "默认网关已变化，请在可信校园网重新保存绑定")
	}

	// Re-check paused state immediately before any network activity.
	if err := d.pausedRoundError(roundCtx); err != nil {
		return roundOutcome{}, err
	}

	// Step 5: portal reachability + signature.
	ipStr := info.IPv4[0]
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return finish("skip", "SKIP_NO_IPV4", "所选网卡没有有效 IPv4 地址")
	}
	client := d.portalClientFactory(cfg.Interface, ip)
	probe, err := client.ProbePortal(roundCtx)
	if err != nil {
		if errors.Is(err, network.ErrBind) {
			return finish("failure", "FAIL_INTERFACE_BIND", "无法绑定到所选网卡发送请求")
		}
		if errors.Is(err, network.ErrCrossHostRedirect) {
			return finish("skip", "SKIP_PORTAL_REDIRECT", "门户重定向到非预期主机，跳过登录")
		}
		var pe *network.ProbeError
		if errors.As(err, &pe) {
			switch pe.Reason {
			case "redirect":
				return finish("skip", "SKIP_PORTAL_REDIRECT", "门户重定向到非预期主机，跳过登录")
			case "signature":
				return finish("skip", "SKIP_PORTAL_SIGNATURE", "门户特征校验未通过，跳过登录")
			case "bind":
				return finish("failure", "FAIL_INTERFACE_BIND", "无法绑定到所选网卡发送请求")
			}
		}
		return finish("failure", "FAIL_PORTAL_UNREACHABLE", "门户不可达")
	}
	acID := probe.ACID
	if acID == "" {
		acID = "1"
	}
	portalClientIP := probe.ClientIP

	// Step 6: prefer internet connectivity first. If either probe succeeds,
	// the host is already online and login must not be attempted.
	if err := d.pausedRoundError(roundCtx); err != nil {
		return roundOutcome{}, err
	}
	probers := d.extranetFactory(cfg.Interface, ip)
	var probeFields []logstore.Field
	reachable := false
	for i, p := range probers {
		ok, detail := p.Check(roundCtx)
		key := "extranet_probe"
		if i == 0 {
			key = "extranet_ms"
		} else if i == 1 {
			key = "extranet_mozilla"
		}
		probeFields = append(probeFields, logstore.F(key, detail))
		if ok {
			reachable = true
		}
	}
	if len(probeFields) > 0 {
		d.log.Info("extranet", "EXTRANET_PROBED", "外网探测完成", probeFields...)
	}
	if reachable {
		return finish("skip", "SKIP_EXTRANET_REACHABLE", "外网探测可达，跳过登录以防误登")
	}

	// Step 7: rad_user_info as a fallback after internet is confirmed down.
	// SZTU may return speed_limit_error at peak hours; treat that as a soft
	// signal and continue login instead of stalling.
	if err := d.pausedRoundError(roundCtx); err != nil {
		return roundOutcome{}, err
	}
	rad, err := client.GetUserInfo(roundCtx)
	if err != nil {
		return finish("failure", "FAIL_RAD_USER_INFO_INVALID", "无法确定在线状态（响应异常或超时）")
	}
	if rad.Status == srun.RadOnline {
		return finish("online", "OK_ONLINE", "已在线，无需登录")
	}
	if rad.Status != srun.RadOffline && rad.Status != srun.RadSpeedLimited {
		return finish("failure", "FAIL_RAD_USER_INFO_INVALID", "无法确定在线状态（响应异常或超时）")
	}
	if rad.Status == srun.RadSpeedLimited {
		d.log.Warn("check", "RAD_SPEED_LIMIT", "门户返回 speed_limit_error，外网不可达时继续尝试登录")
	}
	clientIP := rad.ClientIP
	if clientIP == "" {
		clientIP = portalClientIP
	}
	if clientIP == "" || !ipAllowed(clientIP, info.IPv4) {
		return finish("skip", "SKIP_CLIENT_IP_MISMATCH", "门户返回的客户端 IP 与所选网卡不一致")
	}

	// Step 9/10: get_challenge + second IP validation.
	if err := d.pausedRoundError(roundCtx); err != nil {
		return roundOutcome{}, err
	}
	ch, err := client.GetChallenge(roundCtx, cfg.Username, ipStr)
	if err != nil || ch.Challenge == "" {
		return finish("failure", "FAIL_GET_CHALLENGE", "获取登录挑战失败")
	}
	if ch.ClientIP != "" && !ipAllowed(ch.ClientIP, info.IPv4) {
		return finish("skip", "SKIP_CLIENT_IP_MISMATCH", "门户返回的客户端 IP 与所选网卡不一致")
	}

	// Step 11: srun_portal login.
	if err := d.pausedRoundError(roundCtx); err != nil {
		return roundOutcome{}, err
	}
	resp, err := client.Login(roundCtx, cfg.Username, password, ipStr, acID, ch.Challenge)
	if err != nil {
		d.log.Warn("login", "FAIL_LOGIN_UNKNOWN", "登录请求失败")
		return finish("failure", "FAIL_LOGIN_UNKNOWN", "登录请求失败（网络或响应异常）")
	}
	if resp.ClientIP != "" && !ipAllowed(resp.ClientIP, info.IPv4) {
		return finish("skip", "SKIP_CLIENT_IP_MISMATCH", "门户返回的客户端 IP 与所选网卡不一致")
	}
	if resp.Success {
		d.log.Info("login", "OK_LOGIN_SUCCESS", "登录成功")
		return finish("login_success", "OK_LOGIN_SUCCESS", "登录成功")
	}
	rej := srun.ClassifyLoginError(resp.ErrorCode, resp.ErrorMessage)
	out, _ := finish("failure", rej.ReasonCode, rej.Message)
	if rej.PauseCredential {
		out.pauseKind = "credential"
		out.pauseReasonCode = rej.PauseReasonCode
		out.pauseReason = pauseReasonForCode(rej.PauseReasonCode)
	}
	d.log.Warn("login", rej.Code, "登录被门户拒绝",
		logstore.F("reason_code", rej.ReasonCode),
		logstore.F("retryable", rej.Retryable))
	return out, nil
}

// applyRoundResult updates runtime state, persists it and builds the API response.
func (d *Daemon) applyRoundResult(o roundOutcome) api.CheckResponse {
	d.mu.Lock()
	defer d.mu.Unlock()

	res := o.result
	d.state.LastResult = &res
	if t := parseTime(res.At); t != nil {
		d.lastCheckAt = t
	}

	switch res.Outcome {
	case "online", "login_success":
		d.state.ConsecutiveFailures = 0
		online := true
		d.online = &online
	case "failure":
		online := false
		d.online = &online
		if d.state.ConsecutiveFailures < FailureThreshold {
			d.state.ConsecutiveFailures++
		}
		if !d.state.Paused {
			if o.pauseKind != "" {
				d.state.Paused = true
				d.state.PauseKind = o.pauseKind
				d.state.PauseReasonCode = o.pauseReasonCode
				d.state.PauseReason = o.pauseReason
				d.state.PausedAt = res.At
			} else if d.state.ConsecutiveFailures >= FailureThreshold {
				d.state.Paused = true
				d.state.PauseKind = "auto_failures"
				d.state.PauseReasonCode = "CONSECUTIVE_FAILURES"
				d.state.PauseReason = "连续 3 次检测/登录失败"
				d.state.PausedAt = res.At
			}
		}
	case "skip":
		online := false
		d.online = &online
		// skip never changes the failure counter
	}

	if err := d.persistStateLocked(); err != nil {
		d.log.Error("error", "STATE_WRITE_FAILED", "持久化状态失败: "+err.Error())
	}
	level := "INFO"
	if res.Outcome == "failure" {
		level = "WARN"
	}
	d.log.Log(level, "check", res.ReasonCode, res.Message,
		logstore.F("outcome", res.Outcome),
		logstore.F("duration_ms", res.DurationMS))
	if d.state.Paused {
		d.log.Log("WARN", "pause", d.state.PauseReasonCode, d.state.PauseReason,
			logstore.F("kind", d.state.PauseKind))
	}

	return d.buildCheckResponseLocked(res, false)
}

func (d *Daemon) buildCheckResponseLocked(res api.CheckResult, coalesced bool) api.CheckResponse {
	state := d.stateStringLocked()
	var online *bool
	if d.online != nil {
		v := *d.online
		online = &v
	}
	return api.CheckResponse{
		Result:              res,
		Coalesced:           coalesced,
		State:               state,
		Online:              online,
		ConsecutiveFailures: d.state.ConsecutiveFailures,
		Paused:              d.state.Paused,
		Pause:               d.pauseInfoLocked(),
	}
}
