package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"campusguard/internal/api"
	"campusguard/internal/config"
	"campusguard/internal/logstore"
	"campusguard/internal/network"
	"campusguard/internal/srun"
)

// Clock is the injectable time boundary used by the daemon scheduler.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Options configures a Daemon. Zero values are replaced with production defaults.
type Options struct {
	Version             string
	Clock               Clock
	Reader              network.SystemReader
	LogStore            *logstore.Store
	PortalClientFactory func(iface string, ip net.IP) *srun.Client
	ExtranetFactory     func(iface string, ip net.IP) []network.Prober
}

type roundHandle struct {
	done   chan struct{}
	resp   api.CheckResponse
	err    error
	cancel context.CancelFunc
}

// Daemon owns all runtime state, the serial detection slot and the listeners.
type Daemon struct {
	version string
	clock   Clock
	reader  network.SystemReader
	log     *logstore.Store

	mu                  sync.Mutex
	cfg                 config.Config
	state               persistedState
	online              *bool
	lastCheckAt         *time.Time
	nextCheckAt         *time.Time
	checking            bool
	inflight            *roundHandle
	roundMu             sync.Mutex
	saveMu              sync.Mutex
	portalClientFactory func(iface string, ip net.IP) *srun.Client
	extranetFactory     func(iface string, ip net.IP) []network.Prober

	stopOnce sync.Once
	stopCh   chan struct{}
	wakeCh   chan struct{}
	loopDone chan struct{}

	srvMu   sync.Mutex
	servers []*http.Server
	lns     []net.Listener
	socket  string
	started bool
}

// New loads configuration and persisted state and prepares the daemon.
func New(opts Options) (*Daemon, error) {
	version := opts.Version
	if version == "" {
		version = "1.0.0"
	}
	clock := opts.Clock
	if clock == nil {
		clock = realClock{}
	}
	reader := opts.Reader
	if reader == nil {
		reader = network.DefaultReader
	}
	store := opts.LogStore
	if store == nil {
		var err error
		store, err = logstore.New(config.LogDir())
		if err != nil {
			return nil, fmt.Errorf("打开日志失败: %w", err)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	cfg.Normalize()

	d := &Daemon{
		version:  version,
		clock:    clock,
		reader:   reader,
		log:      store,
		cfg:      cfg,
		stopCh:   make(chan struct{}),
		wakeCh:   make(chan struct{}, 1),
		loopDone: make(chan struct{}),
	}
	d.portalClientFactory = opts.PortalClientFactory
	if d.portalClientFactory == nil {
		d.portalClientFactory = defaultPortalClientFactory
	}
	d.extranetFactory = opts.ExtranetFactory
	if d.extranetFactory == nil {
		d.extranetFactory = defaultExtranetFactory
	}

	d.state = loadPersistedState(func(msg string) {
		d.log.Warn("error", "STATE_DEGRADED", msg)
	})
	if d.state.LastResult != nil {
		online := d.state.LastResult.Outcome == "online" || d.state.LastResult.Outcome == "login_success"
		d.online = &online
		if t := parseTime(d.state.LastResult.At); t != nil {
			d.lastCheckAt = t
		}
	}
	if d.configuredLocked() && !d.state.Paused && d.nextCheckAt == nil {
		t := d.clock.Now().Add(time.Duration(d.intervalLocked()) * time.Second)
		d.nextCheckAt = &t
	}
	return d, nil
}

func portalHostForClient() string {
	base := strings.TrimSpace(srun.PortalBaseURL)
	if base == "" || base == network.DefaultPortalBase {
		base = strings.TrimSpace(network.PortalURL)
	}
	if base == "" {
		base = network.DefaultPortalBase
	}
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Host
}

func defaultPortalClientFactory(iface string, ip net.IP) *srun.Client {
	client := network.NewBoundHTTPClient(iface, ip, 8*time.Second, portalHostForClient())
	return &srun.Client{HTTPClient: client}
}

func defaultExtranetFactory(iface string, ip net.IP) []network.Prober {
	client := network.NewBoundHTTPClient(iface, ip, 8*time.Second, "")
	return network.DefaultExtranetProbers(client)
}

func (d *Daemon) intervalLocked() int {
	iv := d.cfg.IntervalSeconds
	if iv < config.MinInterval || iv > config.MaxInterval {
		iv = 30
	}
	return iv
}

func (d *Daemon) configuredLocked() bool {
	return d.cfg.Username != "" && d.cfg.BoundGateway != "" && config.CredentialsExist()
}

func (d *Daemon) stateStringLocked() string {
	if d.state.Paused {
		return "PAUSED"
	}
	if !d.configuredLocked() {
		return "UNCONFIGURED"
	}
	return "RUNNING"
}

func (d *Daemon) wake() {
	select {
	case d.wakeCh <- struct{}{}:
	default:
	}
}

// AuthTokenHash returns the configured bearer token hash (never the token).
func (d *Daemon) AuthTokenHash() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.AuthTokenHash
}

// Status implements api.Daemon.
func (d *Daemon) Status() api.Status {
	d.mu.Lock()
	cfg := d.cfg
	configured := d.configuredLocked()
	state := d.stateStringLocked()
	online := d.online
	if online != nil {
		v := *online
		online = &v
	}
	lastResult := d.state.LastResult
	if lastResult != nil {
		r := *lastResult
		lastResult = &r
	}
	var lastCheckAt *time.Time
	if d.lastCheckAt != nil {
		t := *d.lastCheckAt
		lastCheckAt = &t
	}
	nextCheckAt := d.nextCheckAt
	paused := d.state.Paused
	pause := d.pauseInfoLocked()
	failures := d.state.ConsecutiveFailures
	checking := d.checking
	d.mu.Unlock()

	var modePtr, ifacePtr, gwPtr *string
	if configured || cfg.Username != "" || cfg.BoundGateway != "" || cfg.Interface != "" {
		m := cfg.NetworkMode
		modePtr = &m
		if cfg.Interface != "" {
			i := cfg.Interface
			ifacePtr = &i
		}
		if cfg.BoundGateway != "" {
			g := cfg.BoundGateway
			gwPtr = &g
		}
	}

	var currentGW *string
	ips := []string{}
	var currentSSID *string
	if cfg.Interface != "" {
		currentGW, ips, currentSSID = d.networkSnapshot(cfg.Interface, cfg.NetworkMode)
	}

	interval := cfg.IntervalSeconds
	if interval <= 0 {
		interval = 30
	}
	var nextPtr *string
	if !paused && configured && nextCheckAt != nil {
		nextPtr = optionalTimeString(nextCheckAt)
	}

	return api.Status{
		Version:             d.version,
		ServerTime:          formatTime(d.clock.Now()),
		State:               state,
		Configured:          configured,
		Online:              online,
		Checking:            checking,
		NetworkMode:         modePtr,
		Interface:           ifacePtr,
		BoundGateway:        gwPtr,
		CurrentGateway:      currentGW,
		CurrentIPv4:         ips,
		CurrentSSID:         currentSSID,
		Username:            cfg.Username,
		PasswordSaved:       config.CredentialsExist(),
		ConsecutiveFailures: failures,
		FailureThreshold:    FailureThreshold,
		Paused:              paused,
		Pause:               pause,
		LastResult:          lastResult,
		LastCheckAt:         optionalTimeString(lastCheckAt),
		NextCheckAt:         nextPtr,
		IntervalSeconds:     interval,
		CSRFToken:           "",
	}
}

func (d *Daemon) networkSnapshot(iface, mode string) (*string, []string, *string) {
	type result struct {
		gw   *string
		ips  []string
		ssid *string
	}
	ch := make(chan result, 1)
	go func() {
		r := result{ips: []string{}}
		if v, err := d.reader.IPv4(iface); err == nil && len(v) > 0 {
			r.ips = v
		}
		if g, ambiguous, err := d.reader.DefaultGateway(iface); err == nil && !ambiguous && g != "" {
			gg := g
			r.gw = &gg
		}
		if config.IsWirelessMode(mode) {
			if s, err := d.reader.SSID(iface); err == nil {
				ss := s
				r.ssid = &ss
			}
		}
		ch <- r
	}()
	select {
	case r := <-ch:
		if r.ips == nil {
			r.ips = []string{}
		}
		return r.gw, r.ips, r.ssid
	case <-time.After(time.Second):
		return nil, []string{}, nil
	}
}

// Config implements api.Daemon.
func (d *Daemon) Config() api.ConfigView {
	d.mu.Lock()
	cfg := d.cfg
	configured := d.configuredLocked()
	d.mu.Unlock()
	mode := cfg.NetworkMode
	if mode == "" {
		mode = config.ModeWired
	}
	listen := cfg.ListenAddr
	if listen == "" {
		listen = config.DefaultListen
	}
	interval := cfg.IntervalSeconds
	if interval <= 0 {
		interval = 30
	}
	return api.ConfigView{
		Configured:      configured,
		NetworkMode:     mode,
		Interface:       cfg.Interface,
		InterfaceMAC:    cfg.InterfaceMAC,
		BoundGateway:    cfg.BoundGateway,
		Username:        cfg.Username,
		PasswordSaved:   config.CredentialsExist(),
		ListenAddr:      listen,
		IntervalSeconds: interval,
		AuthEnabled:     cfg.AuthTokenHash != "",
	}
}

func credAPIError(err error) *api.APIError {
	switch {
	case errors.Is(err, config.ErrCredKeyUnavailable):
		return api.NewError(422, "CREDENTIAL_KEY_UNAVAILABLE", "无法读取机器标识以派生凭据密钥", nil)
	case errors.Is(err, config.ErrCredPermission):
		return api.NewError(422, "CREDENTIAL_PERMISSION", "凭据文件权限不安全且无法收敛到 0600", nil)
	case errors.Is(err, config.ErrCredCorrupt):
		return api.NewError(422, "CREDENTIAL_CORRUPT", "凭据密文损坏或被篡改，请重新保存凭据", nil)
	case errors.Is(err, config.ErrCredNotFound):
		return api.NewError(422, "PASSWORD_REQUIRED", "未找到已保存凭据，请重新输入密码", map[string]any{"field": "password"})
	default:
		return api.NewError(503, "STATE_WRITE_FAILED", "凭据保存失败", map[string]any{"reason": "credentials"})
	}
}

func stateWriteError(reason string) *api.APIError {
	return api.NewError(503, "STATE_WRITE_FAILED", "状态或配置写入失败", map[string]any{"reason": reason})
}

func validationError(field, msg string) *api.APIError {
	return api.NewError(400, "VALIDATION_ERROR", msg, map[string]any{"field": field})
}

// SaveConfig implements api.Daemon.
func (d *Daemon) SaveConfig(req api.SaveConfigRequest) (api.SaveConfigResponse, error) {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()

	d.mu.Lock()
	oldCfg := d.cfg
	d.mu.Unlock()

	oldUsername := oldCfg.Username
	newCfg := oldCfg
	newCfg.Normalize()

	if req.NetworkMode != nil {
		mode := *req.NetworkMode
		if !config.ValidNetworkMode(mode) {
			return api.SaveConfigResponse{}, validationError("network_mode", "网络模式无效，应为 wired、SZTU 或 SZTU-student")
		}
		newCfg.NetworkMode = mode
	}
	if newCfg.NetworkMode == "" {
		newCfg.NetworkMode = config.ModeWired
	}

	if req.Interface != nil {
		iface := strings.TrimSpace(*req.Interface)
		if iface == "" {
			return api.SaveConfigResponse{}, validationError("interface", "网卡名称不能为空")
		}
		newCfg.Interface = iface
	}

	newUsername := oldUsername
	usernameProvided := req.Username != nil
	if usernameProvided {
		newUsername = strings.TrimSpace(*req.Username)
	}
	reqPass := ""
	passProvided := false
	if req.Password != nil {
		passProvided = true
		reqPass = *req.Password
	}
	_ = passProvided

	// Explicit username="" + empty password with existing credentials clears them.
	if usernameProvided && newUsername == "" && reqPass == "" {
		if oldUsername != "" || config.CredentialsExist() {
			return d.clearCredentialsOnlyLockedSave()
		}
	}

	restartRequired := false
	if req.ListenAddr != nil {
		la := strings.TrimSpace(*req.ListenAddr)
		if err := config.ValidateListenAddr(la); err != nil {
			return api.SaveConfigResponse{}, validationError("listen_addr", err.Error())
		}
		if la != oldCfg.ListenAddr {
			restartRequired = true
		}
		newCfg.ListenAddr = la
	}
	if newCfg.ListenAddr == "" {
		newCfg.ListenAddr = config.DefaultListen
	}
	if !config.IsLoopbackListen(newCfg.ListenAddr) && newCfg.AuthTokenHash == "" {
		return api.SaveConfigResponse{}, api.NewError(422, "LISTEN_AUTH_REQUIRED", "非回环监听地址需要先配置访问令牌", map[string]any{"listen_addr": newCfg.ListenAddr})
	}

	if req.IntervalSeconds != nil {
		iv := *req.IntervalSeconds
		if iv < config.MinInterval || iv > config.MaxInterval {
			return api.SaveConfigResponse{}, validationError("interval_seconds", "检测间隔必须在 10 到 300 秒之间")
		}
		newCfg.IntervalSeconds = iv
	}
	if newCfg.IntervalSeconds < config.MinInterval || newCfg.IntervalSeconds > config.MaxInterval {
		newCfg.IntervalSeconds = 30
	}

	newCfg.Username = newUsername
	if newCfg.Interface == "" {
		return api.SaveConfigResponse{}, validationError("interface", "请选择网络接口")
	}

	// Credential resolution.
	passwordToSave := ""
	needSaveCreds := false
	oldCredExists := config.CredentialsExist()
	if reqPass != "" {
		if newUsername == "" {
			return api.SaveConfigResponse{}, validationError("username", "用户名不能为空")
		}
		passwordToSave = reqPass
		needSaveCreds = true
	} else {
		if oldCredExists {
			if newUsername != oldUsername {
				return api.SaveConfigResponse{}, api.NewError(422, "PASSWORD_REQUIRED_FOR_NEW_USERNAME", "用户名已修改，请重新输入密码以确认身份", map[string]any{"field": "password"})
			}
			if newUsername == "" {
				return api.SaveConfigResponse{}, api.NewError(422, "PASSWORD_REQUIRED", "请输入密码", map[string]any{"field": "password"})
			}
			pw, err := config.LoadCredentials(newUsername)
			if err != nil {
				if errors.Is(err, config.ErrCredNotFound) {
					return api.SaveConfigResponse{}, api.NewError(422, "PASSWORD_REQUIRED", "请输入密码", map[string]any{"field": "password"})
				}
				return api.SaveConfigResponse{}, credAPIError(err)
			}
			passwordToSave = pw
		} else {
			return api.SaveConfigResponse{}, api.NewError(422, "PASSWORD_REQUIRED", "请输入密码", map[string]any{"field": "password"})
		}
	}

	// Binding validation when establishing/updating the binding.
	needsBinding := newCfg.BoundGateway == "" || newCfg.InterfaceMAC == "" ||
		newCfg.Interface != oldCfg.Interface || newCfg.NetworkMode != oldCfg.NetworkMode ||
		(req.SaveAndLogin && (oldCfg.BoundGateway == "" || oldCfg.InterfaceMAC == ""))
	if needsBinding {
		info, err := network.InterfaceCheck(d.reader, newCfg.Interface)
		if err != nil {
			return api.SaveConfigResponse{}, api.NewError(422, "INTERFACE_INVALID", "网卡不存在、链路不可用或缺少 IPv4 地址", map[string]any{"interface": newCfg.Interface})
		}
		if newCfg.NetworkMode == config.ModeWired {
			if info.Type != "wired" {
				return api.SaveConfigResponse{}, api.NewError(422, "INTERFACE_INVALID", "所选网卡类型与有线模式不匹配", map[string]any{"interface": newCfg.Interface})
			}
		} else if config.IsWirelessMode(newCfg.NetworkMode) {
			if info.Type != "wireless" {
				return api.SaveConfigResponse{}, api.NewError(422, "INTERFACE_INVALID", "所选网卡类型与无线模式不匹配", map[string]any{"interface": newCfg.Interface})
			}
			if _, err := d.reader.SSID(newCfg.Interface); err != nil {
				return api.SaveConfigResponse{}, api.NewError(422, "SSID_UNAVAILABLE", "无法读取当前 Wi-Fi SSID，无法完成保存校验", map[string]any{"interface": newCfg.Interface, "reason": network.SSIDReason(err)})
			}
		}
		gw, ambiguous, err := d.reader.DefaultGateway(newCfg.Interface)
		if err != nil || ambiguous || gw == "" {
			return api.SaveConfigResponse{}, api.NewError(422, "GATEWAY_UNAVAILABLE", "所选网卡没有唯一默认 IPv4 网关", map[string]any{"interface": newCfg.Interface})
		}
		ip := net.ParseIP(info.IPv4[0])
		client := d.portalClientFactory(newCfg.Interface, ip)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		_, perr := client.ProbePortal(ctx)
		cancel()
		if perr != nil {
			reason := "unreachable"
			var pe *network.ProbeError
			switch {
			case errors.Is(perr, network.ErrCrossHostRedirect):
				reason = "redirect"
			case errors.As(perr, &pe):
				switch pe.Reason {
				case "signature":
					reason = "signature"
				case "redirect":
					reason = "redirect"
				default:
					reason = "unreachable"
				}
			}
			return api.SaveConfigResponse{}, api.NewError(422, "PORTAL_SIGNATURE_MISMATCH", "未通过门户特征校验，请在可信校园网环境下重新保存并绑定", map[string]any{"reason": reason})
		}
		newCfg.BoundGateway = gw
		newCfg.InterfaceMAC = info.MAC
	}

	if needSaveCreds {
		if err := config.SaveCredentials(newUsername, passwordToSave); err != nil {
			return api.SaveConfigResponse{}, credAPIError(err)
		}
	}
	if err := config.Save(newCfg); err != nil {
		return api.SaveConfigResponse{}, stateWriteError("config")
	}

	clearedCredPause := false
	var persistErr error
	d.mu.Lock()
	d.cfg = newCfg
	if d.state.Paused && d.state.PauseKind == "credential" && needSaveCreds {
		d.clearPauseLocked()
		clearedCredPause = true
		persistErr = d.persistStateLocked()
	}
	if d.configuredLocked() && !d.state.Paused {
		if d.nextCheckAt == nil {
			t := d.clock.Now().Add(time.Duration(d.intervalLocked()) * time.Second)
			d.nextCheckAt = &t
		}
	} else {
		d.nextCheckAt = nil
	}
	d.mu.Unlock()

	d.log.Info("config_saved", "CONFIG_SAVED", "配置已保存",
		logstore.F("mode", newCfg.NetworkMode),
		logstore.F("interface", newCfg.Interface),
		logstore.F("username", newCfg.Username))
	if clearedCredPause {
		d.log.Info("resume", "USER_RESUMED", "凭据已更新，自动解除凭据类暂停")
	}
	if persistErr != nil {
		return api.SaveConfigResponse{}, stateWriteError("state")
	}

	var login *api.CheckResult
	d.mu.Lock()
	paused := d.state.Paused
	configured := d.configuredLocked()
	d.mu.Unlock()
	if req.SaveAndLogin && configured && !paused {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		resp, err := d.executeRound(ctx, true)
		cancel()
		if err == nil {
			r := resp.Result
			login = &r
		}
	} else {
		d.wake()
	}

	return api.SaveConfigResponse{
		Config:          d.Config(),
		Status:          d.Status(),
		Login:           login,
		RestartRequired: restartRequired,
	}, nil
}

func (d *Daemon) clearCredentialsOnlyLockedSave() (api.SaveConfigResponse, error) {
	if err := config.DeleteCredentials(); err != nil {
		return api.SaveConfigResponse{}, stateWriteError("credentials")
	}
	d.mu.Lock()
	newCfg := d.cfg
	newCfg.Username = ""
	d.mu.Unlock()
	if err := config.Save(newCfg); err != nil {
		return api.SaveConfigResponse{}, stateWriteError("config")
	}
	var persistErr error
	d.mu.Lock()
	d.cfg = newCfg
	d.state.ConsecutiveFailures = 0
	d.state.LastResult = nil
	d.clearPauseLocked()
	d.lastCheckAt = nil
	d.online = nil
	d.nextCheckAt = nil
	persistErr = d.persistStateLocked()
	d.mu.Unlock()
	if persistErr != nil {
		return api.SaveConfigResponse{}, stateWriteError("state")
	}
	d.log.Info("config_cleared", "CONFIG_CLEARED", "已清除凭据")
	d.wake()
	return api.SaveConfigResponse{
		Config:          d.Config(),
		Status:          d.Status(),
		Login:           nil,
		RestartRequired: false,
	}, nil
}

// Clear implements api.Daemon.
func (d *Daemon) Clear() (api.ClearResponse, error) {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()

	if err := config.DeleteCredentials(); err != nil {
		return api.ClearResponse{}, stateWriteError("credentials")
	}
	d.mu.Lock()
	newCfg := d.cfg
	newCfg.Username = ""
	d.mu.Unlock()
	if err := config.Save(newCfg); err != nil {
		return api.ClearResponse{}, stateWriteError("config")
	}

	logsCleared := true
	if d.log != nil {
		if err := d.log.Clear(); err != nil {
			logsCleared = false
		}
	}

	d.mu.Lock()
	d.cfg = newCfg
	d.state.ConsecutiveFailures = 0
	d.state.LastResult = nil
	d.clearPauseLocked()
	d.lastCheckAt = nil
	d.online = nil
	d.nextCheckAt = nil
	persistErr := d.persistStateLocked()
	d.mu.Unlock()
	if persistErr != nil {
		return api.ClearResponse{}, stateWriteError("state")
	}
	d.log.Info("config_cleared", "CONFIG_CLEARED", "已清除凭据与日志",
		logstore.F("credentials", true),
		logstore.F("logs", logsCleared))
	d.wake()
	return api.ClearResponse{
		Cleared: api.ClearedInfo{Credentials: true, Logs: logsCleared},
		Status:  d.Status(),
	}, nil
}

// Check implements api.Daemon.
func (d *Daemon) Check(ctx context.Context) (api.CheckResponse, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	d.mu.Lock()
	if !d.configuredLocked() {
		d.mu.Unlock()
		return api.CheckResponse{}, api.NewError(409, "NOT_CONFIGURED", "尚未完成配置，无法执行检测", nil)
	}
	if d.state.Paused {
		details := map[string]any{
			"pause_kind":  d.state.PauseKind,
			"reason_code": d.state.PauseReasonCode,
			"paused_at":   d.state.PausedAt,
		}
		d.mu.Unlock()
		return api.CheckResponse{}, api.NewError(409, "PAUSED", "当前已暂停，请先恢复后再执行检测", details)
	}
	d.mu.Unlock()
	return d.executeRound(cctx, true)
}

func (d *Daemon) executeRound(ctx context.Context, coalesce bool) (api.CheckResponse, error) {
	for {
		d.mu.Lock()
		if h := d.inflight; h != nil {
			d.mu.Unlock()
			if coalesce {
				select {
				case <-h.done:
					if h.err != nil {
						return api.CheckResponse{}, h.err
					}
					resp := h.resp
					resp.Coalesced = true
					return resp, nil
				case <-ctx.Done():
					return api.CheckResponse{}, api.NewError(409, "CHECK_TIMEOUT", "等待检测完成超时", nil)
				}
			}
			select {
			case <-h.done:
				if h.err != nil {
					return api.CheckResponse{}, h.err
				}
				continue
			case <-ctx.Done():
				return api.CheckResponse{}, api.NewError(409, "CHECK_TIMEOUT", "等待检测完成超时", nil)
			}
		}
		rctx, rcancel := context.WithCancel(ctx)
		h := &roundHandle{done: make(chan struct{}), cancel: rcancel}
		d.inflight = h
		d.checking = true
		d.mu.Unlock()

		d.roundMu.Lock()
		outcome, roundErr := d.performRound(rctx)
		d.roundMu.Unlock()
		rcancel()

		if roundErr != nil {
			d.mu.Lock()
			h.err = roundErr
			d.inflight = nil
			d.checking = false
			if d.configuredLocked() && !d.state.Paused {
				t := d.clock.Now().Add(time.Duration(d.intervalLocked()) * time.Second)
				d.nextCheckAt = &t
			} else {
				d.nextCheckAt = nil
			}
			close(h.done)
			d.mu.Unlock()
			return api.CheckResponse{}, roundErr
		}

		resp := d.applyRoundResult(outcome)

		d.mu.Lock()
		h.resp = resp
		h.resp.Coalesced = false
		d.inflight = nil
		d.checking = false
		if d.configuredLocked() && !d.state.Paused {
			t := d.clock.Now().Add(time.Duration(d.intervalLocked()) * time.Second)
			d.nextCheckAt = &t
		} else {
			d.nextCheckAt = nil
		}
		close(h.done)
		d.mu.Unlock()
		d.wake()
		return resp, nil
	}
}

// Pause implements api.Daemon.
func (d *Daemon) Pause(reason string) (api.Status, error) {
	if utf8.RuneCountInString(reason) > 200 {
		return api.Status{}, validationError("reason", "暂停说明最长 200 个字符")
	}
	d.mu.Lock()
	if d.state.Paused {
		d.mu.Unlock()
		return d.Status(), nil
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "用户手动暂停"
	}
	d.state.Paused = true
	d.state.PauseKind = "manual"
	d.state.PauseReasonCode = "USER_PAUSED"
	d.state.PauseReason = reason
	d.state.PausedAt = formatTime(d.clock.Now())
	d.nextCheckAt = nil
	// Cancel any in-flight round so it cannot start new network requests after
	// Pause returns.
	if d.inflight != nil && d.inflight.cancel != nil {
		d.inflight.cancel()
	}
	err := d.persistStateLocked()
	d.mu.Unlock()
	if err != nil {
		return api.Status{}, stateWriteError("state")
	}
	d.log.Warn("pause", "USER_PAUSED", reason, logstore.F("kind", "manual"))
	d.wake()
	return d.Status(), nil
}

// Resume implements api.Daemon.
func (d *Daemon) Resume(ctx context.Context) (api.Status, error) {
	d.mu.Lock()
	d.clearPauseLocked()
	d.state.ConsecutiveFailures = 0
	err := d.persistStateLocked()
	configured := d.configuredLocked()
	if !configured {
		d.nextCheckAt = nil
	}
	d.mu.Unlock()
	if err != nil {
		return api.Status{}, stateWriteError("state")
	}
	d.log.Info("resume", "USER_RESUMED", "已恢复自动检测")
	if configured {
		rctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		_, _ = d.executeRound(rctx, false)
		cancel()
	} else {
		d.wake()
	}
	return d.Status(), nil
}

// Logs implements api.Daemon.
func (d *Daemon) Logs(limit int) (api.LogsResponse, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	if d.log == nil {
		return api.LogsResponse{Lines: []string{}, Count: 0, Limit: limit, TotalBytes: 0}, nil
	}
	res := d.log.Read(limit)
	lines := res.Lines
	if lines == nil {
		lines = []string{}
	}
	return api.LogsResponse{
		Lines:      lines,
		Count:      res.Count,
		Limit:      res.Limit,
		HasMore:    res.HasMore,
		TotalBytes: res.TotalBytes,
	}, nil
}

// Interfaces implements api.Daemon.
func (d *Daemon) Interfaces() (api.InterfacesResponse, error) {
	list, err := d.reader.Interfaces()
	if err != nil {
		return api.InterfacesResponse{}, api.NewError(500, "INTERNAL_ERROR", "读取网络接口失败", nil)
	}
	if list == nil {
		list = []network.Interface{}
	}
	d.mu.Lock()
	selected := d.cfg.Interface
	d.mu.Unlock()
	for i := range list {
		if list[i].IPv4 == nil {
			list[i].IPv4 = []string{}
		}
		list[i].Selected = selected != "" && list[i].Name == selected
	}
	return api.InterfacesResponse{
		Interfaces: list,
		ServerTime: formatTime(d.clock.Now()),
	}, nil
}

// Start validates the listen configuration and starts TCP, UDS and scheduler.
func (d *Daemon) Start() error {
	d.saveMu.Lock()
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		d.saveMu.Unlock()
		return nil
	}
	cfg := d.cfg
	d.mu.Unlock()
	d.saveMu.Unlock()

	addr := cfg.ListenAddr
	if addr == "" {
		addr = config.DefaultListen
	}
	if env := strings.TrimSpace(config.ListenEnvOverride()); env != "" {
		addr = env
	}
	if err := config.ValidateListenAddr(addr); err != nil {
		return fmt.Errorf("LISTEN_ADDR_INVALID: %v", err)
	}
	if !config.IsLoopbackListen(addr) && cfg.AuthTokenHash == "" {
		return fmt.Errorf("LISTEN_AUTH_REQUIRED: 非回环监听地址 %s 需要先在配置中设置 auth_token_hash", addr)
	}

	apiSrv := api.New(api.Deps{
		Daemon:     d,
		Version:    d.version,
		ListenAddr: addr,
	})
	tcpSrv := apiSrv.HTTPServer(apiSrv.TCPHandler())
	udsSrv := apiSrv.HTTPServer(apiSrv.UDSHandler())

	tcpLn, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}

	socket := config.SocketPath()
	if err := d.prepareSocketPath(socket); err != nil {
		_ = tcpLn.Close()
		return err
	}
	udsLn, err := net.Listen("unix", socket)
	if err != nil {
		_ = tcpLn.Close()
		return fmt.Errorf("监听控制套接字 %s 失败: %w", socket, err)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = udsLn.Close()
		_ = tcpLn.Close()
		_ = os.Remove(socket)
		return fmt.Errorf("设置控制套接字权限失败: %w", err)
	}
	guarded := &peerCredListener{Listener: udsLn, uid: uint32(os.Getuid())}

	d.srvMu.Lock()
	d.servers = append(d.servers, tcpSrv, udsSrv)
	d.lns = append(d.lns, tcpLn, guarded)
	d.socket = socket
	d.srvMu.Unlock()

	d.mu.Lock()
	d.started = true
	d.mu.Unlock()

	go func() {
		if err := tcpSrv.Serve(tcpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.log.Error("error", "HTTP_SERVE_FAILED", "HTTP 监听退出: "+err.Error())
		}
	}()
	go func() {
		if err := udsSrv.Serve(guarded); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.log.Error("error", "UDS_SERVE_FAILED", "控制套接字监听退出: "+err.Error())
		}
	}()
	go d.schedulerLoop()

	d.log.Info("start", "STARTED", "CampusGuard 守护进程已启动",
		logstore.F("listen", addr),
		logstore.F("socket", socket),
		logstore.F("version", d.version))
	d.wake()
	return nil
}

func (d *Daemon) prepareSocketPath(socket string) error {
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建运行目录失败: %w", err)
	}
	if fi, err := os.Lstat(socket); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("控制套接字路径已存在且不是套接字: %s", socket)
		}
		if err := os.Remove(socket); err != nil {
			return fmt.Errorf("清理旧控制套接字失败: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Stop gracefully shuts down listeners, scheduler and log store.
func (d *Daemon) Stop() error {
	d.stopOnce.Do(func() {
		close(d.stopCh)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.srvMu.Lock()
	servers := append([]*http.Server(nil), d.servers...)
	socket := d.socket
	d.srvMu.Unlock()
	var firstErr error
	for _, s := range servers {
		if err := s.Shutdown(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if socket != "" {
		_ = os.Remove(socket)
	}
	d.log.Info("stop", "STOPPED", "CampusGuard 守护进程已停止")
	if d.log != nil {
		if err := d.log.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (d *Daemon) schedulerLoop() {
	defer close(d.loopDone)
	for {
		d.mu.Lock()
		configured := d.configuredLocked()
		paused := d.state.Paused
		if !configured || paused {
			d.nextCheckAt = nil
			d.mu.Unlock()
			select {
			case <-d.stopCh:
				return
			case <-d.wakeCh:
				continue
			}
		}
		if d.nextCheckAt == nil {
			t := d.clock.Now().Add(time.Duration(d.intervalLocked()) * time.Second)
			d.nextCheckAt = &t
		}
		next := *d.nextCheckAt
		d.mu.Unlock()

		wait := next.Sub(d.clock.Now())
		if wait < 0 {
			wait = 0
		}
		select {
		case <-d.stopCh:
			return
		case <-d.wakeCh:
			continue
		case <-d.clock.After(wait):
		}

		d.mu.Lock()
		ready := d.configuredLocked() && !d.state.Paused
		d.mu.Unlock()
		if !ready {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, _ = d.executeRound(ctx, true)
		cancel()
	}
}
