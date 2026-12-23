# CampusGuard arm64 Linux 系统架构设计

| 项目 | 内容 |
| --- | --- |
| 文档版本 | v1.0 |
| 日期 | 2026-12-23 |
| 作者 | 架构师（Architect） |
| 适用版本 | CampusGuard v1.0.0（linux/arm64） |
| 输入 | `docs/PRD.md` v1.0 |
| 配套契约 | `docs/API.md`（本地 HTTP / Unix Socket 控制 API） |

> 本文档固定技术选型、目录与文件所有权、核心模块设计、状态机、持久化布局、安全边界、构建发布路径与并行实施计划。字段、原因码、API 细节以 `docs/API.md` 为准；若两者冲突，以 `docs/API.md` 的字段定义为准并应回改本文档。

---

## 1. 架构总览

```
                    ┌──────────────────────────────────────────────┐
                    │            campusguard (单文件 ELF)          │
                    │                                              │
  浏览器 ──HTTP──▶  │  internal/api  ──▶  internal/daemon          │
  (127.0.0.1:17219) │   (HTTP+CSRF)        (状态机/串行执行/持久化) │
                    │       ▲                    │                 │
  CLI ──Unix sock──▶│       │                    ▼                 │
  (control.sock)    │  web/embed.FS      internal/network          │
                    │  (HTML/CSS/JS)     internal/srun             │
                    │                    internal/config           │
                    │                    internal/logstore          │
                    └───────────┬──────────────────┬───────────────┘
                                │                  │
                         /etc/campusguard   /var/lib/campusguard   /var/log/campusguard
                         config.json        state.json            campusguard.log(.1)
                         credentials.enc
```

- 运行形态：单一静态链接的 Go 可执行文件，无任何运行时依赖。
- 守护进程（`campusguard serve`）是唯一的所有者：内部状态机按 30 秒节拍检测；同时提供：
  - 本地 HTTP API + 内嵌 Web 面板，默认监听 `127.0.0.1:17219`；
  - 本地 Unix Domain Socket 控制通道 `/run/campusguard/control.sock`（0600），供 CLI 使用。
- CLI 不直接读写配置/状态文件，统一通过 Unix Socket 调用与 Web 相同的 API，避免多进程竞态（满足 FR-CLI-06）。
- Web 静态资源（`web/index.html`、`web/style.css`、`web/app.js`）通过 `embed.FS` 编译进二进制；无 CDN、无外部字体、无外链请求。

---

## 2. 技术栈选型与理由

| 层 | 选型 | 理由 |
| --- | --- | --- |
| 语言/工具链 | **Go 1.27.3**，`CGO_ENABLED=0 GOOS=linux GOARCH=arm64` | `go build` 原生交叉编译为静态、零依赖的 aarch64 ELF；无 libc/运行时依赖；交叉编译不需要目标机工具链；内存占用低（空闲 RSS 远低于 30 MiB 目标）。 |
| 标准库优先 | `net/http`、`net`、`encoding/json`、`crypto/aes`、`crypto/cipher`、`crypto/hmac`、`crypto/sha1`、`crypto/sha256`、`crypto/hkdf`（Go 1.24+ 标准库 `crypto/hkdf`）、`embed`、`log/slog`、`os/signal`、`context` | 满足全部需求，尽量零第三方依赖，降低 arm64 供应链与 CVE 风险；构建可离线复现。 |
| 第三方依赖 | **无**（`go.mod` 仅声明 module 与 go 版本） | 所有协议、加密、配置、日志轮转均可标准库实现。若后续必须引入，需新增 ADR 并固定版本。 |
| Web UI | **原生 HTML + CSS + Vanilla JS**，`//go:embed` 内嵌 | 首屏小、无框架构建链、前端与后端可完全并行开发（前端只产出 3 个静态文件 + 约定 API）。 |
| 深澜协议 | **纯 HTTP**：`get_challenge` → `srun_portal`；`xEncode`（自定义 Base64 字母表 + 位运算混淆）、`HMAC-MD5`、`SHA1` 校验和；运营商后缀 `@cucc`；状态判定用 `/cgi-bin/rad_user_info` | 替代 Windows 版 WebView2；不依赖浏览器内核；协议字段集中在 `internal/srun` 便于回归。 |
| 凭据加密 | **AES-256-GCM**，密钥由 `/etc/machine-id` 经 HKDF-SHA256 派生，非随机 12 字节 nonce，附加认证数据（AAD）绑定版本与用户名；文件 0600、目录 0700、写入原子化 | 满足 FR-CRED-01~03/07；无外部密钥管理依赖；能防备份/日志/其他普通用户泄漏，不宣称抵御 root。 |
| 日志 | 自研 `internal/logstore`：单行结构化文本，活动文件达到 **131072 字节** 轮转为 `campusguard.log.1`（保留 1 份），写操作互斥 + `O_APPEND` | 满足 FR-LOG-01~06；总占用 ≤ 约 256 KiB。 |
| 守护/部署 | **systemd** `Type=simple`，专用用户 `campusguard`，`Restart=on-failure` | 满足 FR-DEPLOY；最小权限加固项。 |
| 测试 | Go `testing` + 可注入接口（时钟、HTTP transport、网络状态读取器、日志 writer） | 满足 NFR-08；测试在 `tests/` 目录，使用 httptest 模拟门户/外网探测。 |

### 2.1 关键决策摘要（ADR 索引）

| ADR | 标题 | 决策 |
| --- | --- | --- |
| `docs/adr/0001-go-single-binary.md` | 单文件静态 Go 二进制 + 内嵌前端 | 采用 Go 1.27 + embed.FS，无第三方依赖 |
| `docs/adr/0002-paths-and-identity.md` | 固定路径与服务用户 | `/etc/campusguard`、`/var/lib/campusguard`、`/var/log/campusguard`、`/run/campusguard`；用户 `campusguard` |
| `docs/adr/0003-credential-encryption.md` | 凭据加密 | AES-256-GCM + machine-id 派生密钥 + 原子写 + 0600；拒绝篡改密文 |
| `docs/adr/0004-local-control-channel.md` | 本地控制通道 | 守护进程提供 HTTP(loopback) 与 Unix Socket 两套监听、同一 Handler；CLI 走 Unix Socket |
| `docs/adr/0005-srun-protocol.md` | 深澜协议实现 | 纯 HTTP，固定门户 `http://172.19.0.5`，禁止跨主机重定向 |

> 以上 ADR 文件由架构师在 `docs/adr/` 下补充；开发以本文档为准即可开工。

---

## 3. 目录结构与文件所有权

> **并行开发铁律**：每个角色只修改自己拥有的文件；跨边界需求通过文档/接口变更走架构师更新契约，不直接改动他人文件。

```
.
├── go.mod                                   [backend]
├── go.sum                                   [backend，若引入依赖；V1 应为空/不存在]
├── .gitignore                               [backend]  忽略 release/、*.test、tmp 等
├── cmd/
│   └── campusguard/
│       └── main.go                          [backend]  CLI 入口：serve/check/status/pause/resume/config/clear/version/help
├── internal/
│   ├── config/
│   │   ├── paths.go                         [backend]  固定路径 + 环境变量覆盖（仅供测试）
│   │   ├── config.go                        [backend]  config.json 读写、校验、原子写
│   │   └── credentials.go                   [backend]  AES-256-GCM 凭据存储
│   ├── network/
│   │   ├── interface.go                     [backend]  接口枚举、IPv4/MAC/operstate
│   │   ├── gateway.go                       [backend]  /proc/net/route 解析、唯一默认网关判定
│   │   ├── ssid.go                          [backend]  SSID 读取降级链（iw → iwgetid → nmcli）
│   │   ├── dialer.go                        [backend]  绑定网卡/源地址的 HTTP Transport
│   │   └── probe.go                         [backend]  外网探测（Microsoft/Mozilla）
│   ├── srun/
│   │   ├── xencode.go                       [backend]  xEncode 混淆
│   │   ├── base64.go                        [backend]  深澜自定义 Base64 字母表
│   │   ├── protocol.go                      [backend]  参数组装、HMAC-MD5、SHA1 chksum、URL 构造
│   │   ├── client.go                        [backend]  get_challenge / srun_portal HTTP 调用
│   │   └── errors.go                        [backend]  拒绝码 → 中文说明/可重试性映射
│   ├── daemon/
│   │   ├── daemon.go                        [backend]  生命周期、30s 节拍、信号处理、监听启动
│   │   ├── state.go                         [backend]  运行状态、暂停/失败计数、state.json 持久化
│   │   ├── checker.go                       [backend]  单轮检测编排（防误登校验链路）
│   │   └── control.go                       [backend]  Unix Socket 监听 + SO_PEERCRED 校验
│   ├── api/
│   │   ├── server.go                        [backend]  路由、静态资源、监听（TCP/UDS）
│   │   ├── handlers.go                      [backend]  /api/v1/* 处理
│   │   ├── middleware.go                    [backend]  请求体上限、Origin/CSRF、认证令牌、安全响应头
│   │   └── types.go                         [backend]  API DTO（与 docs/API.md 一一对应）
│   └── logstore/
│       ├── logstore.go                      [backend]  写日志、读取最近 N 行
│       ├── rotate.go                        [backend]  128 KiB 轮转
│       └── redact.go                        [backend]  脱敏
├── web/
│   ├── embed.go                             [backend]  //go:embed index.html style.css app.js
│   ├── index.html                           [frontend]
│   ├── style.css                            [frontend]
│   └── app.js                               [frontend]
├── deploy/
│   └── campusguard.service                  [backend]  systemd 单元
├── scripts/
│   └── build-arm64.sh                       [backend]  交叉编译 + SHA256 → release/
├── tests/                                   [qa]
│   ├── unit_*_test.go                       [qa]
│   ├── integration_*_test.go                [qa]
│   ├── fixtures/                            [qa]  模拟门户/外网探测样本
│   └── ...
├── docs/
│   ├── PRD.md                               [pm]
│   ├── ARCHITECTURE.md                      [architect，本文档]
│   ├── API.md                               [architect]
│   ├── DEPLOY.md                            [backend/architect，部署与安全说明]
│   ├── adr/                                 [architect]
│   ├── plans/                               [architect]
│   └── qa/TEST_REPORT.md                    [qa]
└── release/                                 [构建产物，.gitignore 忽略]
    ├── campusguard-linux-arm64
    └── campusguard-linux-arm64.sha256
```

### 3.1 所有权矩阵（严格）

| 角色 | 拥有并可写入 | 禁止修改 |
| --- | --- | --- |
| **backend** | `go.mod`、`go.sum`、`cmd/campusguard/main.go`、`internal/config/`、`internal/network/`、`internal/srun/`、`internal/daemon/`、`internal/api/`、`internal/logstore/`、`web/embed.go`、`deploy/campusguard.service`、`scripts/build-arm64.sh`、`.gitignore`、`docs/DEPLOY.md` | `web/index.html`、`web/style.css`、`web/app.js`、`tests/`、`docs/PRD.md`、`docs/ARCHITECTURE.md`、`docs/API.md` |
| **frontend** | `web/index.html`、`web/style.css`、`web/app.js` | 任意 `.go` / `go.mod` / `scripts/` / `tests/`（前端不得新增静态资源文件；如需图片用内联 SVG/Data URI） |
| **qa** | `tests/**`（所有 `*_test.go`、fixtures、辅助包）、`docs/qa/TEST_REPORT.md` | 业务源码、`web/`、`go.mod`（测试所需依赖必须由 backend 引入并写入 `go.mod`，或仅用标准库） |
| **architect** | `docs/ARCHITECTURE.md`、`docs/API.md`、`docs/adr/`、`docs/design/`、`docs/plans/`、`openapi.yaml` | 业务源码、前端文件、测试 |

**接口冻结规则**：
- `web/*.html|css|js` 与 `internal/api/**` 之间只通过 `docs/API.md` 的 HTTP 契约交互；双方可并行开发，互不修改对方文件。
- `web/embed.go` 的嵌入路径固定为 `web/index.html`、`web/style.css`、`web/app.js` 三个文件；backend 不得改动前端文件名与 URL 路径，frontend 不得改名或新增文件。
- `internal/*` 内部包边界由 backend 自决，但对 qa 暴露的可测试注入点见 §7。
- 若前端发现 API 字段缺口，只能向架构师提出契约变更，不得要求 backend 私自加字段。

---

## 4. 固定路径、端口与部署布局

| 项 | 默认值 | 覆盖方式（仅测试/开发） |
| --- | --- | --- |
| 配置目录 | `/etc/campusguard`（0700） | 环境变量 `CAMPUSGUARD_CONFIG_DIR` |
| 配置文件 | `/etc/campusguard/config.json`（0600） | 同上 |
| 凭据文件 | `/etc/campusguard/credentials.enc`（0600） | 同上 |
| 数据目录 | `/var/lib/campusguard`（0700） | `CAMPUSGUARD_DATA_DIR` |
| 状态文件 | `/var/lib/campusguard/state.json`（0600） | 同上 |
| 日志目录 | `/var/log/campusguard`（0750） | `CAMPUSGUARD_LOG_DIR` |
| 活动日志 | `/var/log/campusguard/campusguard.log`（0640） | 同上 |
| 轮转日志 | `/var/log/campusguard/campusguard.log.1` | 同上 |
| 运行目录/控制套接字 | `/run/campusguard/control.sock`（目录 0755，套接字 0600） | `CAMPUSGUARD_SOCKET` |
| Web 监听 | `127.0.0.1:17219`（持久化在 config.json 的 `listen_addr`） | 配置 `listen_addr` / 环境变量 `CAMPUSGUARD_LISTEN`（仅覆盖本次进程） |
| 服务用户/组 | `campusguard:campusguard`（系统用户） | systemd 单元固定 |
| 安装路径 | `/usr/local/bin/campusguard` | 文档说明 |

- 不依赖 `HOME` 与当前工作目录（FR-RUN-04）。
- 所有 JSON 写入（config/state）使用 `写临时文件 → fsync → rename → fsync(目录)` 原子替换；凭据文件同理。
- 日志使用 `O_APPEND|O_CREATE|O_WRONLY`，单进程内互斥写入，避免半行交错。

---

## 5. 核心模块设计

### 5.1 数据模型（磁盘）

#### `config.json`（非敏感配置，可含用户名）

```json
{
  "version": 1,
  "network_mode": "wired",
  "interface": "eth0",
  "interface_mac": "b8:27:eb:12:34:56",
  "bound_gateway": "172.19.0.1",
  "username": "20230001",
  "listen_addr": "127.0.0.1:17219",
  "interval_seconds": 30,
  "auth_token_hash": ""
}
```

- `network_mode` ∈ `wired` | `SZTU` | `SZTU-student`。
- `bound_gateway` 仅在“保存并绑定”成功时写入（§5.4）。
- `auth_token_hash`：仅在允许非回环监听时使用（SHA-256(令牌)）；V1 若未配置令牌而 `listen_addr` 非回环，保存/启动均拒绝（`LISTEN_AUTH_REQUIRED`）。V1 面板默认不暴露设置令牌入口，可由配置文件手工写入。
- 密码**不在**本文件中。

#### `credentials.enc`（密文信封，0600）

```json
{
  "version": 1,
  "alg": "AES-256-GCM",
  "nonce": "<base64, 12 bytes>",
  "ciphertext": "<base64，含 16 字节 GCM tag>"
}
```

- 明文载荷：`{"username":"...","password":"...","saved_at":"RFC3339"}`。
- 密钥派生：`key = HKDF-SHA256(ikm = machine-id 原始字节(去空白), salt = "campusguard-cred-v1", info = "credential-key", len = 32)`；`machine-id` 依次读取 `/etc/machine-id`、`/var/lib/dbus/machine-id`；两者均不可读则拒绝保存/使用凭据（`CRED_KEY_UNAVAILABLE`）。
- AAD = `"campusguard-credential-v1:" + username`。用户名与配置不一致/密文被改 → GCM 认证失败 → 返回 `CRED_CORRUPT`，**不得**回退明文或尝试登录。
- 权限：加载时若文件模式 `& 0o077 != 0`，尝试 `chmod 0600` 并记录警告；chmod 失败 → `CRED_PERMISSION` 拒绝使用。目录模式同理收敛到 0700。
- 密码留空沿用规则：`PUT /api/v1/config` 的 `password == ""` 且存在可解密旧凭据且用户名未改变 → 复用旧密码；若用户名变化且密码为空 → 422 `PASSWORD_REQUIRED_FOR_NEW_USERNAME`（采用 PRD FR-CRED-08 的严格策略，避免旧密码误用于新账号）。若无旧凭据且密码为空 → 422 `PASSWORD_REQUIRED`。
- 清除凭据：删除 `credentials.enc`、清空 `config.username`、重写 config，状态转为 `UNCONFIGURED`。

#### `state.json`（跨重启持久化，0600）

```json
{
  "version": 1,
  "paused": true,
  "pause_kind": "auto_failures",
  "pause_reason_code": "CONSECUTIVE_FAILURES",
  "pause_reason": "连续 3 次检测/登录失败",
  "paused_at": "2026-12-23T10:00:00+08:00",
  "consecutive_failures": 3,
  "last_result": {
    "outcome": "failure",
    "reason_code": "FAIL_PORTAL_UNREACHABLE",
    "message": "门户不可达",
    "at": "2026-12-23T09:59:30+08:00"
  }
}
```

- 规则：**暂停状态必须持久化**；失败计数在暂停时一并持久化；未暂停的正常重启后失败计数归零（保守，避免历史失败累积导致重启即暂停）。
- 每次状态迁移（暂停/恢复/自动暂停/每轮结果）后原子写 `state.json`。
- `state.json` 损坏时：若无法解析，视为未暂停、失败计数 0，并记录 `WARN`（不阻断启动）；若其中内容不可信但字段类型错误同样降级。

### 5.2 守护状态机

状态集合：`UNCONFIGURED`、`RUNNING`、`PAUSED`。

```
                 save config 成功(且已绑定/有凭据)
  UNCONFIGURED ─────────────────────────────────▶ RUNNING
        ▲                                           │  ▲
        │ 清除凭据 / 配置失效                        │  │ resume（重置失败计数，立即触发一轮）
        │                                           ▼  │
        └──────────────────────────────────────  PAUSED
                         （manual / auto_failures / credential）
```

- **UNCONFIGURED**：`config.username == ""` 或缺少 `bound_gateway` 或 `credentials.enc` 不存在。定时器空转（不发起任何网络请求），`status.state = "UNCONFIGURED"`，`next_check_at = null`。`POST /check` → 409 `NOT_CONFIGURED`。
- **RUNNING**：
  - 固定节拍：`tick = max(interval, 10s)`，默认 30s；以“轮次启动时间”对齐（`next = roundStart + interval`，若本轮耗时超过 interval 则下一轮立即开始，但始终保证轮内耗时上限 §5.3），满足平均间隔 30s ± 1s。
  - 每轮在单一互斥执行槽（`roundMu`）内串行执行，定时与手动请求不并发（FR-DAEMON-08）。
- **PAUSED**：
  - 手动暂停（`kind=manual`, `reason_code=USER_PAUSED`）
  - 连续失败达 3 次（`kind=auto_failures`, `reason_code=CONSECUTIVE_FAILURES`）
  - 凭据类不可重试拒绝（`kind=credential`, `reason_code=USER_MUST_MODIFY_PASSWORD` 或 `LOGIN_AUTH_UNSUPPORTED`），立即暂停（FR-LOGIN-06/09）
  - 暂停期间不发起任何门户/外网/登录请求；`POST /check` → 409 `PAUSED`；`pause` 幂等返回当前状态；`resume` 清除暂停、失败计数归零、**立即触发一轮检测**（不等下一节拍），下一次节拍从该轮结束重新计算。
- **失败计数规则**（FR-DAEMON-05）：
  - `login_success` / `online` → 0；
  - `failure` → +1（达 3 → 自动暂停）；
  - `skip` → 不变；
  - 手动 `resume` → 0。
- **每轮结果（`CheckResult`）**：`outcome ∈ {online, login_success, skip, failure}` + `reason_code` + 中文 `message` + `at`（RFC3339 带本地时区偏移，统一使用 `time.Local` 格式化；若系统时区不可得则 UTC 并带 `Z`）。
- **登录成功判定**：仅以 `srun_portal` 明确成功字段为准；成功后 `online=true`、失败计数清零、记录事件；不在同一轮做二次确认，下一轮由 `rad_user_info` 自然确认（PRD 开放问题 3 的决策）。

### 5.3 单轮检测与防误登校验链路

严格按顺序执行，**任一步骤不满足即短路返回 skip/failure，绝不进入后续步骤，绝不发送账号密码或 challenge**：

| # | 步骤 | 通过条件 | 失败/不满足时结果 |
| --- | --- | --- | --- |
| 0 | 暂停/配置检查 | 非 PAUSED 且已配置 | 已暂停：`PAUSED` 拒绝（不产生轮次）；未配置：`SKIP_NOT_CONFIGURED` |
| 1 | 接口存在且链路可用 | `net.InterfaceByName(iface)` 存在，`Flags&FlagUp != 0`，有 IPv4 | `SKIP_INTERFACE_MISSING` / `SKIP_INTERFACE_DOWN` / `SKIP_NO_IPV4`（skip） |
| 2 | MAC 绑定（P1，已采用硬阻断） | 配置 `interface_mac` 为空或与当前一致（大小写不敏感归一化） | `SKIP_INTERFACE_CHANGED`（要求重新保存） |
| 3 | 无线 SSID 精确匹配 | 模式为 `SZTU`/`SZTU-student` 时，读到的 SSID 与模式字符串**逐字节相等**（区分大小写，无前缀/模糊） | `SKIP_SSID_MISMATCH`；读不到 → `SKIP_SSID_UNAVAILABLE` |
| 4 | 网关匹配 | 所选网卡默认 IPv4 网关唯一且 == `bound_gateway` | 不等 → `SKIP_GATEWAY_MISMATCH`；多个/读不到 → `SKIP_GATEWAY_AMBIGUOUS` |
| 5 | 门户可达 + 特征校验 | 请求 `http://172.19.0.5/`（绑定网卡，禁跨主机重定向）；响应头 `SRunFlag`、`Srun-Server` 均存在且匹配深澜特征（大小写不敏感头名，值经归一化校验） | 不可达 → `FAIL_PORTAL_UNREACHABLE`（failure，+1）；头缺失/不匹配 → `SKIP_PORTAL_SIGNATURE`；重定向到非 `172.19.0.5` → `SKIP_PORTAL_REDIRECT` |
| 6 | 客户端 IP 一致性（登录前第一处） | 门户页面/`rad_user_info` 返回的客户端 IP ∈ 所选网卡当前 IPv4 集合；无法获取 → 不通过 | `SKIP_CLIENT_IP_MISMATCH` |
| 7 | 离线判定 `rad_user_info` | 响应可解析且为“明确离线”（返回码/字段表示未登录） | 明确在线 → `outcome=online`，重置失败，结束本轮；超时/解析失败/错误码/模糊 → `FAIL_RAD_USER_INFO_INVALID`（failure，+1），**不得**视为离线 |
| 8 | 外网探测 | 经所选网卡分别请求 Microsoft 与 Mozilla 两个探测 URL；**两者均失败**才继续 | 任一成功 → `SKIP_EXTRANET_REACHABLE`；探测结果细节写入日志（`extranet_ms`/`extranet_mozilla`） |
| 9 | 登录前第二处 IP 校验 | 再次确认网卡 IPv4 与 challenge 返回 IP 一致 | 不一致 → `SKIP_CLIENT_IP_MISMATCH`，中止 |
| 10 | `get_challenge` | 返回 challenge 非空且 IP 与网卡一致 | 失败 → `FAIL_GET_CHALLENGE`（failure，+1）；IP 不一致 → `SKIP_CLIENT_IP_MISMATCH` |
| 11 | `srun_portal` | 明确成功字段 | 成功 → `login_success`（重置失败，0）；凭据类不可重试 → `FAIL_LOGIN_REJECTED` + 立即 `PAUSED(credential)`；其他拒绝/未知 → `FAIL_LOGIN_REJECTED` / `FAIL_LOGIN_UNKNOWN`（failure，+1） |

- 结果 `skip` 不改变失败计数；`failure` 计入连续失败；`online`/`login_success` 清零。
- **超时预算**：单请求 TCP 连接 4s、整体请求 8s（`http.Client.Timeout`），单个探测总超时 6s；单轮总预算 20s（`context.WithTimeout`），超预算立即结束本轮并按当前步骤归类失败/跳过；保证不拖垮下一节拍（NFR-03）。
- **外网探测地址（契约固定）**：
  - Microsoft：`http://www.msftconnecttest.com/connecttest.txt`（期望内容包含 `Microsoft Connect Test`；成功 = HTTP 200 且内容匹配）
  - Mozilla：`http://detectportal.firefox.com/success.txt`（期望内容为 `success`；成功 = HTTP 200 且内容匹配）
  - 任一满足“HTTP 200 且内容匹配”即视为外网可达；连接失败、超时、非 200、内容不匹配、被劫持（内容不符）均视为该探测失败。每个探测不重试，超时 6s。
- **门户特征值**：`SRunFlag` 与 `Srun-Server` 的匹配常量（例如 `SRunFlag` 以 `srun` 开头/包含特征值，`Srun-Server` 含深澜版本标识）集中定义于 `internal/network/probe.go` 的 `portalSignature`，并需用真实抓包样本在测试中固化；缺失或值不匹配一律 skip。`ac_id` 从门户首页隐藏字段解析，缺省回退 `"1"`（并记录日志）。
- **客户端 IP 提取**：优先使用 `rad_user_info` 响应中的 `online_ip`/`user_ip`/`client_ip` 字段，其次 challenge 响应 `client_ip`；均缺失则该步骤不通过。`srun_portal` 响应若返回的 IP 与所选网卡不一致，立即中止并 `SKIP_CLIENT_IP_MISMATCH`。

### 5.4 保存/绑定流程（`PUT /api/v1/config`，`save_and_login=true` 时）

1. 基础校验：`network_mode` 合法、`interface` 存在且属于匹配类型（`wired` 需 `FlagBroadcast` 且非 `FlagLoopback`；无线模式需接口可读 SSID）、`interval_seconds ∈ [10,300]`、`listen_addr` 合法（默认回环，非回环需已配置 `auth_token_hash`）。
2. 凭据：按 §5.1 规则解析密码（留空沿用/用户名变更要求重输/无旧凭据要求输入），成功则加密写入 `credentials.enc`，并更新 `config.username`。
3. 绑定网关：读取所选网卡唯一默认 IPv4 网关；不唯一或不存在 → 422 `GATEWAY_UNAVAILABLE`，**不保存绑定**。
4. 门户特征校验：经所选网卡请求 `http://172.19.0.5/`，要求 `SRunFlag`/`Srun-Server` 校验通过；不通过 → 422 `PORTAL_SIGNATURE_MISMATCH`，不保存绑定与凭据（回滚）。
5. 记录 `bound_gateway`、`interface_mac`，原子写 `config.json`；写入后若处于 `PAUSED(manual/auto_failures)` 则**不自动解暂停**（需要显式 resume），但会清除 `credential` 类暂停（因为用户已重新保存凭据）；若 `save_and_login=true` 且当前未暂停，则立即串行触发一轮检测并把结果作为 `login` 字段返回。
6. 若 `save_and_login=false` 且不满足绑定（例如用户仅修改监听地址），允许仅保存非绑定字段，但不更新 `bound_gateway`；状态保持未配置直至绑定成功。

### 5.5 网络环境检测（Linux）

- **接口枚举**：`net.Interfaces()`；IPv4 用 `Interface.Addrs()` + `net.ParseCIDR` 过滤 `To4()`。
- **默认网关**：解析 `/proc/net/route`（无需 root），字段 `Iface Destination Gateway Flags RefCnt Use Metric Mask ...`；`Destination == 00000000`、`Flags & RTF_UP(0x1)`、`Mask == 00000000` 的条目视为该接口默认路由；把十六进制小端换算为 IPv4 点分十进制。**仅统计所选接口**：恰好 1 条 → 唯一网关；0 条或多条（不同网关） → “无法确定/不匹配”，返回 `GATEWAY_AMBIGUOUS`/MISMATCH。多条同网关也视为唯一（按去重后集合判断数量）。
- **SSID 读取降级链**（按顺序，命中即停；均失败返回 `ssid_error` 原因）：
  1. `iw dev <iface> link` → 解析 `SSID: <name>`（按行截取完整字符串，保留空格与大小写；`Not connected.` → 未连接错误）
  2. `iwgetid -r <iface>`（stdout 精确字符串，去除仅末尾换行）
  3. `nmcli -t -f GENERAL.CONNECTION dev show <iface>`（解析 `GENERAL.CONNECTION:`；若为 `--` 或空 → 失败；再可选 `nmcli -t -f ACTIVE,SSID dev wifi` 匹配）
  - 外部命令使用 `exec.CommandContext`，超时 3s；命令不存在/非零退出/输出为空 → 尝试下一个；**绝不**把未知 SSID 当作匹配。若 `iw` 因权限失败，日志记录 `WARN ssid=permission_denied` 并继续降级；全部失败 → skip `SKIP_SSID_UNAVAILABLE`。
  - 也可读取 `/proc/net/wireless` 判断接口是否为无线，仅用于 `GET /api/v1/interfaces` 分类提示，不用于 SSID 判定。
- **绑定网卡发送请求**（`internal/network/dialer.go`）：
  - 构造 `net.Dialer{Timeout: 4s, Control: ...}`，在 socket 创建后调用 `syscall.SetsockoptString(fd, SOL_SOCKET, SO_BINDTODEVICE, iface)`；若无权限（EPERM）则回退为 `LocalAddr = &net.TCPAddr{IP: 所选接口首个 IPv4}` 绑定源地址；若源地址绑定仍失败 → 该轮 `FAIL_NETWORK_BIND`（failure），不发出请求。两种方式都保证流量不无条件走其它接口。
  - 所有 HTTP Client 禁用自动跳转跨主机：`CheckRedirect` 只允许 `http://172.19.0.5` 同主机；否则返回错误并归类 `SKIP_PORTAL_REDIRECT`。
  - 禁止使用系统代理：`Transport.Proxy = nil`；设置 `DisableKeepAlives` 可按需；响应体 `io.LimitReader(body, 256 KiB)`（FR-SEC-03），超限按解析失败处理。

### 5.6 深澜协议模块（`internal/srun`）

- 常量：门户基址 `http://172.19.0.5`；路径 `/cgi-bin/get_challenge`、`/cgi-bin/srun_portal`、`/cgi-bin/rad_user_info`；运营商后缀 `@cucc`；`n=200`、`type=1`、`os=Linux`、`name=<hostname>`（截断 64 字符）。
- `get_challenge` 请求：`callback=<callback>&username=<urlencode(username@cucc)>&ip=<ip>&double_stack=0&_=<ms>`；返回解析 JSONP `callback({...})` 中的 `challenge`、`client_ip`、`error`/`res`。
- `srun_portal` 请求（GET，参数 URL 编码，顺序固定为 `callback, action=login, username, password, ac_id, ip, chksum, info, n, type, os, name, double_stack, _`）：
  - `hmac_md5 = HMAC-MD5(key = token(challenge), msg = password)` → 小写 hex。
  - `info_json = {"username": username, "password": password, "ip": ip, "acid": ac_id, "enc_ver": "srun_bx1"}`（紧凑、键序同此）。
  - `info = "{SRBX1}" + customBase64(xEncode(info_json, token))`。
  - `chksum = SHA1(token + username + hmac_md5 + token + ip + token + ac_id + token + info + token)` → 小写 hex。
  - `password` 参数值为 `"{MD5}" + hmac_md5`。
  - `callback` 为 `jQuery` + 时间戳样式字符串（固定生成规则，回显解析用）。
- **自定义 Base64 字母表**：深澜私有 64 字符表，集中在 `internal/srun/base64.go` 常量 `srunAlphabet`；实现前必须以真实门户/抓包样本核对字母表顺序与 `xEncode` 位运算实现，并用测试向量固化（不得凭记忆臆造）。`xEncode` 采用经典 JS `xEncode(str, key)` 语义（`encodeURIComponent` → UTF-8 → 字节数组，`s`/`m` 混合网络，`m2 = 0x86014019 | 0x183639A0`，`mask = 0xFFFFFFFF`，每轮 `c` 步进 `m` 并与 `m2` 按位与；整体按 32 位无符号处理，对应 Go 的 `uint32`/`int64` 运算），实现后与 JS 参考实现逐字节比对。
- 响应解析：`srun_portal` 返回 JSONP 中 `error` 字段为 `"ok"`/`"ok"` 时成功（`res=ok` 或 `error=ok`，二者以真实样本确认并在测试向量固化）；失败时取 `error`/`ecode`/`res` 与 `error_msg`。
- 拒绝码映射（`internal/srun/errors.go`）：`user_must_modify_password` → 需修改密码，不可重试，立即暂停；`user_not_found`/`account_not_found` → 账号不存在；`password_error`/`user_password_error` → 密码错误；`user_disabled`/`user_removed` → 用户被禁用/已注销；`user_online_count_exceeded`/`logout_fail` 等 → 已达在线设备上限；包含验证码/二次认证语义（`captcha`、`verify`、`sms`、`二次`、`验证码`）→ `LOGIN_AUTH_UNSUPPORTED`，不可重试，立即暂停；其余 → 保留原始码，`FAIL_LOGIN_UNKNOWN`（可重试计数）。
- 安全：日志与错误中只保留状态码/拒绝码/截断摘要（≤ 120 字节），**绝不**记录密码、`hmac_md5`、challenge、完整 URL 参数、Cookie 或响应原文。

### 5.7 日志（`internal/logstore`）

- 行格式（单行）：`<RFC3339 本地时间> <LEVEL> event=<event> code=<reason_code> msg="<转义后的摘要>" [k=v ...]`，例如
  `2026-12-23T10:00:01+08:00 INFO event=check outcome=login_success code=OK_LOGIN_SUCCESS detail="登录成功" duration_ms=1234`
- 事件至少覆盖：`start`、`stop`、`config_saved`、`config_cleared`、`check`（每轮一条）、`login`、`pause`、`resume`、`error`、`rotate`。
- 轮转（`rotate.go`）：写入前加锁检查 `size + len(line) > 131072` → 关闭当前文件 → `os.Rename(log, log+".1")`（覆盖旧历史）→ 以 `0640` 重新打开 → 写入；轮转失败时记录到 stderr 并继续尝试写当前文件（不丢主流程）。保留 1 个历史文件，总占用 ≤ ~256 KiB。
- 读取（`GET /api/v1/logs`）：若当前文件行数不足 `limit`，从 `.log.1` 补齐（先历史后当前，按时间顺序取最后 `limit` 行）；返回前经 `redact` 过滤（正则替换 `password=...`、`token=...`、`challenge=...`、`Cookie:` 等为 `***`）；单行截断 ≤ 1024 字节；默认 `limit=200`，最大 1000。
- 同时镜像关键事件到 stdout（systemd journal），不镜像敏感字段。
- 文件描述符在 `SIGTERM` 时关闭、缓冲 flush。

### 5.8 API 与 Web 服务（`internal/api`）

- 两套监听共用同一 `http.Handler`：
  - TCP：`listen_addr`（默认 `127.0.0.1:17219`）；非回环监听必须已配置 `auth_token_hash`，否则启动失败退出码非 0（`LISTEN_AUTH_REQUIRED`）。
  - Unix Socket：`/run/campusguard/control.sock`（`0600`），仅同用户可连；在此监听到的请求跳过 CSRF 与 Bearer 令牌校验（以 `SO_PEERCRED` 确认连接 uid == 进程 uid），供 CLI 使用。
- API 路由与字段严格遵循 `docs/API.md`。
- 中间件链：recover → 请求日志（脱敏）→ 请求体限制（64 KiB，`http.MaxBytesReader`）→ 安全响应头（`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Content-Security-Policy: default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'`、`Cache-Control: no-store`）→ 认证（仅非回环 Bearer）→ CSRF（仅写方法、仅 TCP 且同源）→ handler。
- CSRF 方案（FR-WEB-06）：服务端在任意 GET 时确保 cookie `cg_csrf`（32 字节随机 hex，`SameSite=Strict; Path=/; HttpOnly=false; Secure=false`——HTTP 本机场景不能加 Secure）存在，并在 `GET /api/v1/status` 响应体中回显 `csrf_token`；所有写方法必须满足：`X-CSRF-Token` 请求头 == `cg_csrf` cookie，且 `Origin` 缺失或等于 `http://<Host>`（精确匹配，含端口）；`Content-Type` 必须为 `application/json`。不满足 → 403 `CSRF_FAILED`。
- 静态资源：`GET /` → `index.html`；`/style.css`、`/app.js` 对应嵌入文件；仅白名单这三个路径，其余 404（`/api/*` 返回 JSON 错误，其它返回纯文本 404）。不使用 `http.FileServer` 目录列表。
- 并发连接：`http.Server` 设置 `ReadHeaderTimeout=5s`、`ReadTimeout=10s`、`WriteTimeout=30s`（`/check` 可能阻塞需 ≥ 30s：写超时设 45s）、`IdleTimeout=60s`、`MaxHeaderBytes=16 KiB`；`ConnState` 统计活跃连接上限 64，超限拒绝。
- 监听地址/端口变更（`PUT /api/v1/config` 修改 `listen_addr`）：持久化后在下次启动生效（V1 不做热切换），响应中 `restart_required: true` 提示。

### 5.9 CLI（`cmd/campusguard`）

| 子命令 | 行为 | 通信 |
| --- | --- | --- |
| `campusguard serve`（别名 `daemon`） | 前台运行守护进程：加载配置/状态、启动 UDS 与 HTTP 监听、进入 30s 循环；`SIGTERM/SIGINT` 有序退出（关闭监听、写 stop 日志、释放 socket，退出码 0） | — |
| `campusguard status [--json]` | 展示运行状态/配置摘要/暂停/下次检测；文本中文，`--json` 输出与 `GET /api/v1/status` 一致结构（精简版可只输出 status 对象） | UDS `GET /api/v1/status` |
| `campusguard check [--json]` | 立即检测；暂停时输出“当前已暂停，请先恢复”并退出码 3 | UDS `POST /api/v1/check` |
| `campusguard pause [--reason "..."]` | 手动暂停 | UDS `POST /api/v1/pause` |
| `campusguard resume` | 恢复并立即触发一轮检测 | UDS `POST /api/v1/resume` |
| `campusguard config show [--json]` | 显示配置（不含密码，仅 `password_saved`） | UDS `GET /api/v1/config` |
| `campusguard config set --mode <wired\|SZTU\|SZTU-student> --iface <name> --user <username> [--password-stdin] [--save-and-login] [--interval N] [--listen ADDR]` | 保存配置；密码仅从 stdin 读取（隐藏输入 tty 或管道），**不提供 `--password` 参数**（FR-CLI-08） | UDS `PUT /api/v1/config` |
| `campusguard config clear` / `campusguard clear` | 清除凭据与日志（等价 `DELETE /api/v1/config`），需 `--yes` 或交互确认 | UDS `DELETE /api/v1/config` |
| `campusguard logs [--lines N] [--json]` | 显示最近脱敏日志 | UDS `GET /api/v1/logs?limit=N` |
| `campusguard interfaces [--json]` | 列出可用接口（P1 增强） | UDS `GET /api/v1/interfaces` |
| `campusguard version` / `--version` | 输出版本、架构、Go 版本 | — |
| `campusguard help` / `--help` | 列出全部子命令 | — |

- 退出码：`0` 成功；`1` 一般错误；`2` 用法/参数错误；`3` 守护进程未运行或连接失败；`4` 被拒绝（如暂停状态下 `check`、绑定失败）；`5` 配置/凭据校验失败。错误信息写 stderr，`--json` 输出稳定 JSON（字段英文，参见 API）。
- 子命令名与 PRD 的差异：PRD 建议 `daemon`，本架构以 `serve` 为主并保留 `daemon` 别名；`clear` 为 `config clear` 的顶层快捷方式，二者等价。

### 5.10 systemd 单元（`deploy/campusguard.service`）

```ini
[Unit]
Description=CampusGuard campus network auto-login daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=campusguard
Group=campusguard
ExecStart=/usr/local/bin/campusguard serve
Restart=on-failure
RestartSec=5s
RuntimeDirectory=campusguard
RuntimeDirectoryMode=0755
StateDirectory=campusguard
StateDirectoryMode=0700
LogsDirectory=campusguard
LogsDirectoryMode=0750
ConfigurationDirectory=campusguard
ConfigurationDirectoryMode=0700
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
ReadWritePaths=/etc/campusguard /var/lib/campusguard /var/log/campusguard /run/campusguard
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0077

[Install]
WantedBy=multi-user.target
```

- 不授予 `CAP_NET_ADMIN`：接口/Wi-Fi SSID 读取依赖设备节点与 `iw`/`nmcli` 的既有权限；若目标系统要求提权读取 SSID，则按 `docs/DEPLOY.md` 的说明以 `setcap cap_net_admin+ep` 或 `SupplementaryGroups` 调整，且必须记录在部署文档（PRD 开放问题 6）。
- systemd 的 `ConfigurationDirectory`/`StateDirectory`/`LogsDirectory` 会创建目录并归属服务用户；`/etc/campusguard` 在首次 `config set` 时由守护进程创建（0700）。
- 暂停状态持久化在 `state.json`，服务重启不会绕过（FR-DEPLOY-02）。

---

## 6. 构建与发布

### 6.1 `scripts/build-arm64.sh`（backend 所有权）

```bash
#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-1.0.0}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
mkdir -p release
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
  -o release/campusguard-linux-arm64 ./cmd/campusguard
( cd release && sha256sum campusguard-linux-arm64 > campusguard-linux-arm64.sha256 )
file release/campusguard-linux-arm64 || true
```

- 输出路径固定：`release/campusguard-linux-arm64`（附 `.sha256`）。**禁止**使用 `dist/`、`build/`、`out/` 等易失目录，也禁止把产物写入 `docs/` 或 `web/`。
- 开发机本地快速验证（非发布）：`go build ./cmd/campusguard`（host 架构）；测试：`go test ./...`。
- 验收辅助：`file` 应显示 `ARM aarch64`；`ldd` 应显示 `not a dynamic executable`；`release/` 已加入 `.gitignore`。
- arm64 实机冒烟（可选）：`qemu-aarch64-static ./release/campusguard-linux-arm64 --version`（若开发机有 binfmt）。
- 发布包内容建议：`release/campusguard-linux-arm64`、`deploy/campusguard.service`、示例配置与 `docs/DEPLOY.md`（由 backend 在 `scripts/package-arm64.sh` 中组装，同样输出到 `release/`；该脚本归 backend）。

### 6.2 构建期约束

- `go.mod` 的 `go` 指令固定为 `go 1.27`（或本机 1.27.3 对应写法 `go 1.27.3` 由 backend 按工具链确认）；无第三方 require。
- 禁止 `import "C"`；禁止使用 cgo 依赖（sqlite、libpcap 等）；禁止在构建脚本中使用 `-tags netgo` 之外的平台特定 tag（`netgo` 可加）。
- `web/embed.go` 使用 `//go:embed index.html style.css app.js`，因此 frontend 三个文件必须始终存在（初始可为占位，但需保证可编译；frontend 交付后覆盖）。

---

## 7. 可测试性与注入边界（供 backend 实现、qa 使用）

为满足 NFR-08 与 AC 系列，backend 需在包内提供以下可注入点（不暴露为生产配置）：

| 边界 | 接口/变量（建议） | 说明 |
| --- | --- | --- |
| 时钟 | `daemon.Clock`（`Now() time.Time`、`After(d) <-chan time.Time`、`NewTimer`） | 测试用假时钟驱动 30s 节拍 |
| 门户基址 | `srun.Client.PortalBaseURL` / `network.PortalURL`（仅包内可设，默认 `http://172.19.0.5`） | 集成测试用 `httptest.Server` 指向模拟门户；**不得**从 config.json 或 API 读取 |
| HTTP Transport | `network.NewBoundTransport(iface, ip)` 可被替换；`srun.Client.HTTPClient` | 测试可替换为指向模拟服务的 transport 并断言目标主机与请求顺序 |
| 网络状态读取 | `network.SystemReader` 接口：`Interfaces()`、`DefaultGateway(iface)`、`SSID(iface)`、`IPv4(iface)`；生产实现 `LinuxReader` | 测试注入假网卡/假网关/假 SSID |
| 外网探测 | `network.Prober` 接口（`Check(ctx) (reachable bool, detail string)`），URL 常量在 `probe.go` | 测试注入假探测结果 |
| 路由表 | `network.RouteTablePath`（默认 `/proc/net/route`） | 测试可写临时路由文件验证解析 |
| 机器 ID | `config.MachineIDPath`（默认 `/etc/machine-id`） | 测试用临时文件派生密钥 |
| 路径根 | `config.RootDir`/环境变量 `CAMPUSGUARD_CONFIG_DIR` 等 | 测试隔离到 `t.TempDir()` |
| API 服务器 | `api.New(deps)` 返回 `http.Handler`，deps 中 `Daemon` 为接口 | 集成测试可 `httptest.NewServer`，也可注入 fake daemon |

测试布局（qa）：`tests/` 下 `package tests`，通过模块路径 `campusguard/internal/...` 导入；HTTP 级测试用真实 `api` + 真实 `daemon`（假时钟/假网络/模拟门户）；协议测试使用固定向量（含 `xEncode`、`chmod 0600`、轮转、CSRF、暂停持久化）。

---

## 8. 安全边界与威胁模型

- **信任边界**：门户为纯 HTTP，无法验证服务器身份；网关/IP/SSID/门户特征校验只降低误登录风险，不能抵御同网段中间人。界面与文档必须显著提示（FR-WEB-10）。
- **凭据密钥**：machine-id 派生（非秘密）只能防止凭据文件被单独复制到其他机器或备份/日志泄漏；对已取得 `campusguard` 用户或 root 权限的攻击者无防护。该边界写入 `docs/DEPLOY.md` 与 `docs/adr/0003-credential-encryption.md`。
- **文件权限**：配置/凭据 0600、目录 0700、日志 0640、socket 0600；进程 umask 0077。加载时收敛并校验。
- **最小暴露面**：默认仅回环监听；非回环必须 Bearer 令牌；写操作 CSRF + Origin 校验；请求体 64 KiB；响应体 256 KiB 上限；静态资源白名单 3 个文件。
- **不出站泄漏**：不跟随跨主机重定向；不向非 `172.19.0.5` 发送登录参数；禁用代理环境变量；日志/API/CLI 永不返回密码、challenge、hmac、Cookie、请求原文。
- **暂停保护**：暂停状态持久化，任何入口（CLI/Web/重启）都不能绕过；`check` 在暂停时直接拒绝且不产生网络请求。

---

## 9. 并行实施计划（worktree 拆分）

| 工作流 | 负责 | 文件范围 | 依赖 | 验证方式 |
| --- | --- | --- | --- | --- |
| W1 基础骨架 | backend | `go.mod`、`cmd/campusguard/main.go`、`internal/config/`、`internal/logstore/`、`web/embed.go`（含最小静态占位）、`scripts/build-arm64.sh`、`deploy/campusguard.service` | 无 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build` 成功；`--version/--help` 可跑；凭据加解密与轮转单测（临时目录） |
| W2 网络与协议 | backend | `internal/network/`、`internal/srun/` | W1 的 config 类型（可先按本文档字段建骨架） | 路由解析/网关唯一性/SSID 降级/绑定 dialer 单测；xEncode/Base64/chksum 向量；模拟门户 httptest 顺序断言 |
| W3 守护与 API | backend | `internal/daemon/`、`internal/api/`、CLI 子命令接线 | W1、W2 接口 | 假时钟 30s 节拍、3 次失败自动暂停、暂停持久化、串行化、API 全端点、CSRF/Bearer |
| W4 Web 面板 | frontend | `web/index.html`、`web/style.css`、`web/app.js` | 仅 `docs/API.md`（可与 W1–W3 完全并行） | 对照 API.md mock（如浏览器 fetch 拦截或临时 json 桩）；无外链；响应式；页面状态与按钮语义完整 |
| W5 测试与验收 | qa | `tests/**`、`docs/qa/TEST_REPORT.md` | W1–W3 的导出接口（见 §7）；W4 完成后做面板静态/接口级验证 | `go test ./...` 覆盖 AC-01~AC-48 可自动化部分；生成测试报告 |
| W6 部署文档与发布校验 | backend/architect | `docs/DEPLOY.md`、发布包、校验构建产物 | W1–W5 | `scripts/build-arm64.sh` 产出 `release/campusguard-linux-arm64`；`file`/`ldd`/sha256 检查 |

**并行无冲突保证**：
- frontend 只写 `web/{index.html,style.css,app.js}`，不触碰任何 `.go`；API 路径/字段在 `docs/API.md` 已冻结，前端可先按契约 + 本地 stub 开发。
- backend 不修改前端三文件；`web/embed.go` 只按固定文件名嵌入。
- qa 只写 `tests/**` 与 `docs/qa/TEST_REPORT.md`；若测试发现契约缺口，提交给架构师修订 `docs/API.md` 后再由 backend 实现。

---

## 10. 待确认问题（不阻塞开发，已有默认决策）

1. **深澜特征头/拒绝码精确值**：`SRunFlag`/`Srun-Server` 的匹配常量、`srun_portal` 成功字段名、Base64 字母表与 `xEncode` 需以真实门户抓包样本固化（默认实现按 §5.6，样本到位后仅改 `internal/srun` 常量）。
2. **`ac_id` 来源**：默认为门户首页隐藏字段，缺失回退 `"1"`；若实测为固定值（如 `1`/`2`）需更新文档。
3. **用户名变更 + 密码留空**：已采用严格策略（422 `PASSWORD_REQUIRED_FOR_NEW_USERNAME`），如 PM 确认允许沿用可改回。
4. **失败计数是否跨重启**：已决定“暂停时保留、未暂停重启归零”。
5. **非回环监听令牌管理**：V1 仅支持在 `config.json` 手工写 `auth_token_hash`（SHA-256），面板不提供设置入口；如需完整流程列入 V1.1。
6. **SSID 读取权限**：若目标发行版 `iw` 需要 `CAP_NET_ADMIN`，需在部署文档明确 `setcap` 方案并评估 systemd 最小权限。

---

*文档结束。任何接口或字段变更须同步更新 `docs/API.md` 与本文档，并通知 backend / frontend / qa。*
