# CampusGuard arm64 自动化测试报告

| 项目 | 内容 |
| --- | --- |
| 测试角色 | QA（测试工程师） |
| 日期 | 2026-12-23 |
| 仓库 | `campusguard-arm64` |
| 依据文档 | `docs/PRD.md`、`docs/API.md`、`docs/ARCHITECTURE.md` |
| 测试目录 | `tests/`（以下文件均为新增） |
| 执行环境 | Go 1.27.3，linux/amd64 测试宿主；构建目标 linux/arm64 |

## 1. 测试文件清单

| 文件 | 覆盖范围 |
| --- | --- |
| `tests/helpers_test.go` | 测试环境隔离（临时 config/data/log/socket 与临时 machine-id）、内存版 `network.SystemReader`、可注入 Mock 深澜门户（`httptest.NewServer`）、假外网探测器、Daemon 构造辅助 |
| `tests/config_credentials_test.go` | AES-256-GCM 凭据落盘、0600/0700 权限、密文不含明文/Base64/Hex、AAD 用户名绑定、篡改检测、权限自动收敛、配置原子保存、密码留空沿用、用户名变更需重输、清除凭据/保留绑定 |
| `tests/logstore_test.go` | 128 KiB 轮转、历史份数上限 1、活动日志不超阈值、轮转后继续写入、limit 默认/上限、脱敏（password/challenge/token/Authorization/Cookie/JSON）、单行截断、清空日志 |
| `tests/srun_protocol_test.go` | HMAC-MD5、SHA1 chksum、`@cucc` 后缀、`BuildLoginParams`/`BuildChallengeQuery`、自定义 Base64 字母表、xEncode 长度与确定性、JSONP 解析、拒绝原因分类 |
| `tests/portal_mock_test.go` | `SRunFlag`/`Srun-Server` 缺失/伪造/合法校验、跨主机重定向拒绝、`rad_user_info` 在线/离线/模糊/异常解析、完整 `get_challenge` → `srun_portal` 请求顺序与签名、`user_must_modify_password`/未知码/HTTP 200 非成功判定 |
| `tests/daemon_state_test.go` | 网关变化/歧义跳过、门户特征失败跳过、重定向跳过、客户端 IP 不一致（门户页面与 challenge 两处）跳过、外网探测成功跳过、双探测失败才登录、在线不登录、`rad_user_info` 异常计失败、`user_must_modify_password` 立即暂停、连续 3 次失败自动暂停、恢复重置、跳过不改变失败计数、无线 SSID 精确匹配、手动暂停阻断检测 |
| `tests/api_test.go` | 状态/配置/检测/暂停/恢复/日志/接口端点完整生命周期、CSRF/Origin/Host/Content-Type/请求体上限/错误信封、静态内嵌面板、`/embed.go` 等源码路径 404、日志 limit 校验与截断 |

## 2. 验收项覆盖矩阵

| 验收项 | 主要用例 | 结果 |
| --- | --- | --- |
| 1. 配置加密与权限（AES-256-GCM、0600、密码留空沿用、清除） | `TestCredentialEncryptionAtRestPermissionsAndRoundTrip`、`TestCredentialTamperDetected`、`TestCredentialPermissionsConverge`、`TestConfigSaveLoadPermissions`、`TestSaveConfigPasswordBlankReuseAndClear` | PASS |
| 2. 日志存储（128 KB 轮转、limit 查询） | `TestLogStoreWriteRotationAndLimitRead`、`TestLogStoreRedaction`、`TestLogStoreClear` | PASS |
| 3. 深澜 Srun3K 协议与 Mock 门户 | `TestPortalSignatureHeaderValidation`、`TestPortalProbeRejectsCrossHostRedirect`、`TestClientGetUserInfoClassification`、`TestMockPortalFullLoginFlowAndRequestOrder`、`TestClientLoginRejectionParsing`、`TestSrunCryptoAndSignaturePrimitives`、`TestSrunBase64AlphabetAndXEncode`、`TestClassifyLoginError` | PASS |
| 3a. `/index_1.html` 登录页 IP 一致性校验 | `TestDaemonClientIPMismatchSkipsBeforeLogin/portal_index_page_ip_mismatch`（Mock 门户同时提供 `/` 与 `/index_1.html` 登录页内容，页面返回外网/其他 IP 时跳过且未发送 challenge/login） | PASS |
| 4. 守护状态机防误登与容错 | `TestDaemonGatewayMismatchSkipsLogin`、`TestDaemonPortalSignatureFailureSkipsBeforeLogin`、`TestDaemonClientIPMismatchSkipsBeforeLogin`、`TestDaemonExtranetProbeGatesLogin`、`TestDaemonUserMustModifyPasswordImmediatelyPauses`、`TestDaemonThreeFailuresAutoPauseAndResumeResets`、`TestDaemonSkipDoesNotChangeFailureCounter`、`TestDaemonOnlineDoesNotLogin`、`TestDaemonRadUserInfoInvalidIsFailure`、`TestDaemonWirelessSSIDExactMatch`、`TestDaemonManualPauseBlocksCheckWithoutNetwork` | PASS |
| 5. 本地 HTTP API 与内嵌前端 | `TestAPIStatusConfigCheckPauseResumeLogsInterfacesLifecycle`、`TestAPICSRFContentTypeAndErrorContract`、`TestAPIStaticEmbeddedPanelAndEmbedGoBlocked` | PASS |
| 6. 交叉编译 arm64 静态产物 | `bash scripts/build-arm64.sh && file release/campusguard-linux-arm64` | PASS |

关键断言补充说明：

- 所有“跳过/暂停/未配置”场景均断言未发出 `get_challenge`、`srun_portal`，部分场景进一步断言未访问门户（网关/SSID 不一致）。
- 登录请求断言顺序为 `get_challenge` 在前、`srun_portal` 在后；`srun_portal` 查询串含 `username=20230001@cucc`、`password={MD5}<hmac-md5>`、`ac_id`、`ip`、`n=200`、`type=1`、`os=Linux`、`double_stack=0`、`chksum`、`{SRBX1}` 前缀 `info`，且不泄漏明文密码。
- 登录成功/失败后检查日志与 API 响应均不含明文密码与 challenge 值。
- 凭据文件检查了明文、标准 Base64、Raw Base64、Hex 均不出现在密文文件中；文件权限 `0600`，目录 `0700`。

## 3. 实际执行结果

### 3.1 自动化测试

执行命令：

```bash
go test -v ./tests/...
```

实际结果：

```text
PASS
ok  	campusguard/tests	0.146s
```

统计：顶层测试函数 32 个，含子测试共 60 项 PASS，0 项 FAIL，退出码 0。

### 3.2 arm64 静态构建

执行命令：

```bash
bash scripts/build-arm64.sh && file release/campusguard-linux-arm64
```

实际关键输出：

```text
release/campusguard-linux-arm64: ELF 64-bit LSB executable, ARM aarch64, version 1 (SYSV), statically linked, Go BuildID=..., stripped
```

产物校验值（`release/campusguard-linux-arm64.sha256`）：

```text
2d68f860cf794e0714ad6f611e38ff3a28898a64e911dab5921bc832f536adfd  campusguard-linux-arm64
```

产物大小：约 7.06 MiB（7,405,728 字节），满足单文件静态 arm64 产物要求。

## 4. 缺陷报告

本次自动化测试范围内 **未发现 P0/P1 缺陷**（所有用例通过，无失败或阻塞项）。

### 观察项（非缺陷，不阻塞验收）

| 编号 | 观察内容 | 影响/说明 |
| --- | --- | --- |
| OBS-01 | 门户探测实现请求门户根路径 `GET /` 并从首页提取 `ac_id`/客户端 IP；未单独请求 `/index_1.html` | 与 `docs/ARCHITECTURE.md` §5.3 的“请求门户首页”一致。Mock 门户同时提供 `/` 与 `/index_1.html` 登录页内容，IP 一致性校验链路已覆盖；若后续真实门户仅在 `/index_1.html` 返回客户端 IP，可按需追加根路径重定向或页面路径适配。 |
| OBS-02 | 向静态路径（如 `POST /`）发送无 CSRF 的写请求会在中间件层返回 403 `CSRF_FAILED`，而非进入静态路由返回 405 | 符合 `docs/API.md` §1.5“所有写方法必须通过 CSRF 校验”的全局约定；携带合法 CSRF 后静态路由正确返回 405。 |

## 5. 风险与后续建议

1. 建议在真实 arm64 设备或 QEMU 上执行一次 `release/campusguard-linux-arm64 --version` / `daemon` 冒烟，以覆盖系统接口真实读取路径（测试中使用了可注入的系统状态替身）。
2. 建议后续补充“保存配置时门户特征失败回滚不写绑定/凭据”“并发 `POST /check` 最多一轮登录（coalesced）”的时序测试（当前核心单槽逻辑已通过代码审查与既有行为验证，但受测试时钟/并发复杂度限制未单独固化）。
