package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"campusguard/internal/api"
	"campusguard/internal/config"
	"campusguard/internal/daemon"
)

var (
	version = "1.0.0"
	commit  = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printHelp()
		return 0
	}
	switch args[0] {
	case "serve", "daemon":
		return cmdServe()
	case "status":
		return cmdStatus(args[1:])
	case "check":
		return cmdCheck(args[1:])
	case "pause":
		return cmdPause(args[1:])
	case "resume":
		return cmdResume(args[1:])
	case "config":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "用法: campusguard config <show|set|clear> [选项]")
			return 2
		}
		switch args[1] {
		case "show":
			return cmdConfigShow(args[2:])
		case "set":
			return cmdConfigSet(args[2:])
		case "clear":
			return cmdClear(args[2:])
		default:
			fmt.Fprintf(os.Stderr, "未知 config 子命令: %s\n", args[1])
			return 2
		}
	case "clear":
		return cmdClear(args[1:])
	case "logs":
		return cmdLogs(args[1:])
	case "interfaces":
		return cmdInterfaces(args[1:])
	case "version", "--version", "-version":
		fmt.Printf("campusguard %s (commit %s, %s/%s, %s)\n", version, commit, runtime.GOOS, runtime.GOARCH, runtime.Version())
		return 0
	case "help", "--help", "-h":
		printHelp()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n", args[0])
		printHelp()
		return 2
	}
}

func printHelp() {
	fmt.Print(`CampusGuard - 校园网自动登录守护进程 (arm64 Linux)

用法:
  campusguard <子命令> [选项]

子命令:
  serve | daemon                 前台运行守护进程
  status [--json]                展示运行状态
  check [--json]                 立即检测
  pause [--reason "说明"]        手动暂停
  resume [--json]                恢复并立即触发一轮检测
  config show [--json]           显示配置（不含密码）
  config set --mode <wired|SZTU|SZTU-student> --iface <网卡> --user <用户名>
             [--password-stdin] [--save-and-login] [--interval N] [--listen ADDR]
  config clear [--yes] [--json]  清除凭据与日志
  clear [--yes] [--json]         等价于 config clear
  logs [--lines N] [--json]      显示最近脱敏日志
  interfaces [--json]            列出网络接口
  version                        输出版本信息
  help                           显示本帮助

退出码: 0 成功, 1 一般错误, 2 用法/参数错误, 3 守护进程未运行/连接失败,
        4 请求被状态拒绝(暂停/未配置/冲突), 5 配置或凭据校验失败
`)
}

func cmdServe() int {
	d, err := daemon.New(daemon.Options{Version: version})
	if err != nil {
		fmt.Fprintln(os.Stderr, "初始化失败:", err)
		return 1
	}
	if err := d.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	signal.Stop(sig)
	_ = d.Stop()
	return 0
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) bool {
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, "参数错误:", err)
		return false
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "参数错误: 存在多余的参数:", strings.Join(fs.Args(), " "))
		return false
	}
	return true
}

func unixHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", config.SocketPath())
			},
			DisableKeepAlives: true,
		},
	}
}

func doAPI(method, path string, body any, timeout time.Duration) (int, []byte, error) {
	var reader io.Reader
	if method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete || method == http.MethodPatch {
		if body == nil {
			body = map[string]any{}
		}
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://localhost"+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Host = "localhost"
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := unixHTTPClient(timeout).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

func printJSON(raw []byte) {
	trimmed := bytes.TrimSpace(raw)
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err == nil {
		fmt.Println(buf.String())
	} else {
		fmt.Println(string(trimmed))
	}
}

func failConnection(err error, jsonMode bool) int {
	if jsonMode {
		b, _ := json.Marshal(api.ErrorResponse{Error: api.Error{
			Code:    "DAEMON_UNAVAILABLE",
			Message: "守护进程未运行或无法连接控制套接字",
			Details: map[string]any{},
		}})
		fmt.Fprintln(os.Stderr, string(b))
	} else {
		fmt.Fprintln(os.Stderr, "无法连接守护进程（控制套接字不可用）:", err)
	}
	return 3
}

func failHTTP(status int, body []byte, jsonMode bool) int {
	var er api.ErrorResponse
	parsed := json.Unmarshal(body, &er) == nil && er.Error.Code != ""
	if !parsed {
		er = api.ErrorResponse{Error: api.Error{
			Code:    "HTTP_" + strconv.Itoa(status),
			Message: strings.TrimSpace(string(body)),
			Details: map[string]any{},
		}}
	}
	if jsonMode {
		b, _ := json.Marshal(er)
		fmt.Fprintln(os.Stderr, string(b))
	} else {
		fmt.Fprintf(os.Stderr, "错误 [%s]: %s\n", er.Error.Code, er.Error.Message)
	}
	switch status {
	case 400, 413, 415:
		return 2
	case 401, 403, 409:
		return 4
	case 422:
		return 5
	default:
		return 1
	}
}

func cmdStatus(args []string) int {
	fs := newFlagSet("status")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodGet, "/api/v1/status", nil, 10*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var st api.Status
	if err := json.Unmarshal(body, &st); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	printStatusSummary(st)
	return 0
}

func ptrStr(p *string) string {
	if p == nil || *p == "" {
		return "-"
	}
	return *p
}

func boolText(p *bool) string {
	if p == nil {
		return "未知"
	}
	if *p {
		return "是"
	}
	return "否"
}

func printStatusSummary(st api.Status) {
	stateText := st.State
	switch st.State {
	case "RUNNING":
		stateText += "（运行中）"
	case "PAUSED":
		stateText += "（已暂停）"
	case "UNCONFIGURED":
		stateText += "（未配置）"
	}
	fmt.Printf("状态: %s\n", stateText)
	fmt.Printf("已配置: %s\n", yesNo(st.Configured))
	fmt.Printf("在线: %s\n", boolText(st.Online))
	fmt.Printf("网络模式: %s  网卡: %s\n", ptrStr(st.NetworkMode), ptrStr(st.Interface))
	fmt.Printf("绑定网关: %s  当前网关: %s\n", ptrStr(st.BoundGateway), ptrStr(st.CurrentGateway))
	fmt.Printf("当前 IPv4: %s\n", strings.Join(st.CurrentIPv4, ", "))
	if st.CurrentSSID != nil {
		fmt.Printf("当前 SSID: %s\n", *st.CurrentSSID)
	}
	fmt.Printf("用户名: %s  密码已保存: %s\n", st.Username, yesNo(st.PasswordSaved))
	fmt.Printf("连续失败: %d/%d\n", st.ConsecutiveFailures, st.FailureThreshold)
	if st.Paused {
		fmt.Printf("暂停: %s (%s) %s @ %s\n", ptrStr(st.Pause.Kind), ptrStr(st.Pause.ReasonCode), ptrStr(st.Pause.Reason), ptrStr(st.Pause.At))
	}
	if st.LastResult != nil {
		fmt.Printf("最近结果: %s %s %s (%s)\n", st.LastResult.Outcome, st.LastResult.ReasonCode, st.LastResult.Message, st.LastResult.At)
	}
	fmt.Printf("下次检测: %s  间隔: %d 秒\n", ptrStr(st.NextCheckAt), st.IntervalSeconds)
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

func cmdCheck(args []string) int {
	fs := newFlagSet("check")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodPost, "/api/v1/check", nil, 45*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var resp api.CheckResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	fmt.Printf("检测结果: %s %s %s\n", resp.Result.Outcome, resp.Result.ReasonCode, resp.Result.Message)
	fmt.Printf("状态: %s  在线: %s  连续失败: %d/%d  已暂停: %s\n",
		resp.State, boolText(resp.Online), resp.ConsecutiveFailures, 3, yesNo(resp.Paused))
	if resp.Coalesced {
		fmt.Println("（复用进行中的检测结果）")
	}
	return 0
}

func cmdPause(args []string) int {
	fs := newFlagSet("pause")
	reason := fs.String("reason", "", "")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodPost, "/api/v1/pause", map[string]any{"reason": *reason}, 10*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var st api.Status
	if err := json.Unmarshal(body, &st); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	fmt.Printf("已暂停: %s (%s) %s\n", ptrStr(st.Pause.Kind), ptrStr(st.Pause.ReasonCode), ptrStr(st.Pause.Reason))
	return 0
}

func cmdResume(args []string) int {
	fs := newFlagSet("resume")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodPost, "/api/v1/resume", nil, 60*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var st api.Status
	if err := json.Unmarshal(body, &st); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	printStatusSummary(st)
	return 0
}

func printConfigView(c api.ConfigView) {
	fmt.Printf("已配置: %s\n", yesNo(c.Configured))
	fmt.Printf("网络模式: %s  网卡: %s  MAC: %s\n", c.NetworkMode, c.Interface, c.InterfaceMAC)
	fmt.Printf("绑定网关: %s\n", c.BoundGateway)
	fmt.Printf("用户名: %s  密码已保存: %s\n", c.Username, yesNo(c.PasswordSaved))
	fmt.Printf("监听地址: %s  检测间隔: %d 秒  令牌认证: %s\n", c.ListenAddr, c.IntervalSeconds, yesNo(c.AuthEnabled))
}

func cmdConfigShow(args []string) int {
	fs := newFlagSet("config show")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodGet, "/api/v1/config", nil, 10*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var c api.ConfigView
	if err := json.Unmarshal(body, &c); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	printConfigView(c)
	return 0
}

func cmdConfigSet(args []string) int {
	fs := newFlagSet("config set")
	mode := fs.String("mode", "", "")
	iface := fs.String("iface", "", "")
	user := fs.String("user", "", "")
	passwordStdin := fs.Bool("password-stdin", false, "")
	saveAndLogin := fs.Bool("save-and-login", false, "")
	interval := fs.Int("interval", 0, "")
	listen := fs.String("listen", "", "")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["mode"] {
		if !config.ValidNetworkMode(*mode) {
			fmt.Fprintln(os.Stderr, "参数错误: --mode 必须为 wired、SZTU 或 SZTU-student")
			return 2
		}
	}
	req := api.SaveConfigRequest{SaveAndLogin: *saveAndLogin}
	if set["mode"] {
		v := *mode
		req.NetworkMode = &v
	}
	if set["iface"] {
		v := *iface
		req.Interface = &v
	}
	if set["user"] {
		v := *user
		req.Username = &v
	}
	if set["interval"] {
		v := *interval
		req.IntervalSeconds = &v
	}
	if set["listen"] {
		v := *listen
		req.ListenAddr = &v
	}
	if *passwordStdin {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "读取密码失败:", err)
			return 1
		}
		pw := strings.TrimRight(string(data), "\r\n")
		req.Password = &pw
	} else if isTerminal(os.Stdin) {
		pw := readHiddenPassword("请输入密码（留空则沿用已保存密码）: ")
		req.Password = &pw
	}

	status, body, err := doAPI(http.MethodPut, "/api/v1/config", req, 45*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var resp api.SaveConfigResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	fmt.Println("配置已保存：")
	printConfigView(resp.Config)
	if resp.Login != nil {
		fmt.Printf("立即检测结果: %s %s %s\n", resp.Login.Outcome, resp.Login.ReasonCode, resp.Login.Message)
	}
	if resp.RestartRequired {
		fmt.Println("提示: 监听地址已修改，需要重启守护进程后生效")
	}
	if resp.Status.Paused {
		fmt.Printf("当前处于暂停状态: %s (%s)\n", ptrStr(resp.Status.Pause.Kind), ptrStr(resp.Status.Pause.ReasonCode))
	}
	return 0
}

func cmdClear(args []string) int {
	fs := newFlagSet("clear")
	yes := fs.Bool("yes", false, "")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	if !*yes {
		if !isTerminal(os.Stdin) {
			fmt.Fprintln(os.Stderr, "需要 --yes 确认清除凭据与日志")
			return 2
		}
		if !confirmPrompt("确认清除凭据与日志? [y/N] ") {
			fmt.Fprintln(os.Stderr, "已取消")
			return 1
		}
	}
	status, body, err := doAPI(http.MethodDelete, "/api/v1/config", map[string]any{}, 10*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var resp api.ClearResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	fmt.Printf("已清除: 凭据=%s 日志=%s  当前状态=%s\n", yesNo(resp.Cleared.Credentials), yesNo(resp.Cleared.Logs), resp.Status.State)
	return 0
}

func cmdLogs(args []string) int {
	fs := newFlagSet("logs")
	lines := fs.Int("lines", 200, "")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	if *lines < 1 {
		fmt.Fprintln(os.Stderr, "参数错误: --lines 必须为正整数")
		return 2
	}
	path := "/api/v1/logs?limit=" + strconv.Itoa(*lines)
	status, body, err := doAPI(http.MethodGet, path, nil, 10*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var resp api.LogsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	for _, ln := range resp.Lines {
		fmt.Println(ln)
	}
	return 0
}

func cmdInterfaces(args []string) int {
	fs := newFlagSet("interfaces")
	jsonOut := fs.Bool("json", false, "")
	if !parseFlags(fs, args) {
		return 2
	}
	status, body, err := doAPI(http.MethodGet, "/api/v1/interfaces", nil, 15*time.Second)
	if err != nil {
		return failConnection(err, *jsonOut)
	}
	if status != http.StatusOK {
		return failHTTP(status, body, *jsonOut)
	}
	if *jsonOut {
		printJSON(body)
		return 0
	}
	var resp api.InterfacesResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		fmt.Fprintln(os.Stderr, "解析响应失败:", err)
		return 1
	}
	fmt.Printf("%-12s %-9s %-8s %-18s %-16s %-16s %s\n", "NAME", "TYPE", "STATE", "IPV4", "GATEWAY", "SSID", "SELECTED")
	for _, it := range resp.Interfaces {
		gw := "-"
		if it.Gateway != nil {
			gw = *it.Gateway
		} else if it.GatewayAmbiguous {
			gw = "ambiguous"
		}
		ssid := "-"
		if it.SSID != nil {
			ssid = *it.SSID
		} else if it.SSIDError != nil {
			ssid = "!" + *it.SSIDError
		}
		sel := ""
		if it.Selected {
			sel = "*"
		}
		fmt.Printf("%-12s %-9s %-8s %-18s %-16s %-16s %s\n",
			it.Name, it.Type, it.OperState, strings.Join(it.IPv4, ","), gw, ssid, sel)
	}
	return 0
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func readHiddenPassword(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	fd := os.Stdin.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&old))); errno != 0 {
		r := bufio.NewReader(os.Stdin)
		line, _ := r.ReadString('\n')
		return strings.TrimRight(line, "\r\n")
	}
	nt := old
	nt.Lflag &^= syscall.ECHO
	nt.Lflag |= syscall.ICANON | syscall.ISIG
	nt.Iflag |= syscall.ICRNL
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&nt)))
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&old)))
	fmt.Fprintln(os.Stderr)
	return strings.TrimRight(line, "\r\n")
}

func confirmPrompt(prompt string) bool {
	fmt.Fprint(os.Stderr, prompt)
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes" || ans == "是"
}
