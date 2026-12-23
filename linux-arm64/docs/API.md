# CampusGuard 本地 API 契约（v1）

| 项目 | 内容 |
| --- | --- |
| 文档版本 | v1.0 |
| 日期 | 2026-12-23 |
| 作者 | 架构师（Architect） |
| 适用范围 | 守护进程 `campusguard serve` 暴露的本地 HTTP API 与 Unix Socket 控制 API |
| 配套文档 | `docs/ARCHITECTURE.md`、`docs/PRD.md` |

> 本文件是 frontend / backend / qa 的共同契约：**路径、方法、字段名、类型、状态码、错误码、CSRF 规则**均以本文档为准。任何变更必须先修订本文档。

---

## 1. 基础约定

### 1.1 监听与入口

| 入口 | 地址 | 用途 | 鉴权 |
| --- | --- | --- | --- |
| HTTP（TCP） | `127.0.0.1:17219`（可配置 `listen_addr`） | 浏览器访问 Web 面板 + 本机工具调用 API | 回环监听默认无令牌；非回环监听必须携带 `Authorization: Bearer <token>` |
| Unix Domain Socket | `/run/campusguard/control.sock`（mode 0600） | CLI 与控制脚本 | 内核 `SO_PEERCRED` 校验连接 uid == 进程 uid；免 CSRF 与 Bearer |

- 两个入口由同一 `http.Handler` 提供，**路径、字段、状态码完全一致**。
- 默认仅监听 `127.0.0.1`；不得默认监听 `0.0.0.0` / `::`。配置中的 `listen_addr` 为非回环地址且未配置访问令牌时：保存返回 422 `LISTEN_AUTH_REQUIRED`；若进程启动时读到该配置则启动失败（非 0 退出码，stderr 输出同样错误码）。

### 1.2 数据格式

- 所有 API 请求与响应体为 UTF-8 JSON：`Content-Type: application/json; charset=utf-8`。
- 写方法（`POST`/`PUT`/`DELETE`）**必须**带 `Content-Type: application/json`（`DELETE` 请求体可为空，仍建议带该头）。否则返回 415 `UNSUPPORTED_MEDIA_TYPE`。
- 时间字段为 RFC3339 字符串，使用服务器本地时区并带偏移（如 `2026-12-23T10:00:00+08:00`）；系统时区不可用时使用 UTC（`...Z`）。
- 布尔、整数、字符串严格按类型返回，不返回 `null` 的字符串字段除非显式标注可为 `null`。
- 未知请求字段：**忽略**（向前兼容），但类型错误返回 400。
- 响应体大小限制：请求体最大 **64 KiB**（超过 → 413 `BODY_TOO_LARGE`）；门户/外网响应体解析上限 256 KiB（服务端内部实现，非本 API）。
- 响应头：所有响应带 `X-Content-Type-Options: nosniff`、`Cache-Control: no-store`（静态资源可带 `Cache-Control: no-cache`）。
- API 版本前缀固定 `/api/v1`。

### 1.3 错误格式

所有错误响应统一为：

```json
{
  "error": {
    "code": "PAUSED",
    "message": "当前已暂停，请先恢复",
    "details": {}
  }
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `error.code` | string | 稳定英文大写错误码（见 §2.2），供前端/CLI/测试判断 |
| `error.message` | string | 面向用户的简体中文可操作说明（不含敏感信息） |
| `error.details` | object | 可为 `{}`；附加机读字段（如 `field`、`reason_code`、`retryable`） |

### 1.4 HTTP 状态码约定

| 状态码 | 含义 |
| --- | --- |
| 200 OK | 成功 |
| 400 Bad Request | JSON 语法错误、字段类型错误、缺少必填字段 |
| 401 Unauthorized | 非回环监听且缺少/错误的 Bearer 令牌（`AUTH_REQUIRED`） |
| 403 Forbidden | CSRF / Origin 校验失败（`CSRF_FAILED`） |
| 404 Not Found | 路径不存在 |
| 405 Method Not Allowed | 方法不支持（响应带 `Allow` 头） |
| 409 Conflict | 状态冲突：已暂停（`PAUSED`）、未配置（`NOT_CONFIGURED`）、正在检测超时（`CHECK_TIMEOUT`） |
| 413 Payload Too Large | 请求体超过 64 KiB（`BODY_TOO_LARGE`） |
| 415 Unsupported Media Type | 写请求 `Content-Type` 非 `application/json` |
| 422 Unprocessable Entity | 语义/校验失败：密码缺失、用户名变更需重输、网关不可用、门户特征不匹配、监听需令牌（`*_REQUIRED`、`GATEWAY_UNAVAILABLE`、`PORTAL_SIGNATURE_MISMATCH` 等） |
| 500 Internal Server Error | 内部错误（`INTERNAL_ERROR`），响应中不含堆栈/敏感数据 |
| 503 Service Unavailable | 依赖不可用（如状态持久化失败 `STATE_WRITE_FAILED`） |

### 1.5 CSRF 与 Origin 校验（仅 TCP 入口的写方法）

- 服务端在任意 GET 请求时若不存在 cookie `cg_csrf`，则 `Set-Cookie: cg_csrf=<64位hex>; Path=/; SameSite=Strict`（`HttpOnly=false`，允许前端 JS 读取）。`GET /api/v1/status` 响应体的 `csrf_token` 字段与该 cookie 值一致（若请求带了 cookie 则回显该值）。
- 所有写方法（`POST` / `PUT` / `DELETE`）必须同时满足：
  1. 请求头 `X-CSRF-Token` == cookie `cg_csrf`（非空，常量时间比较）；
  2. 若存在 `Origin` 头，必须严格等于 `http://<Host>`（`<Host>` 为请求的 Host 头，含端口；如 `http://127.0.0.1:17219`）；`Origin` 缺失时也可通过；
  3. `Host` 必须匹配回环名或 `listen_addr` 的 hosts（防 DNS rebinding：`Host` 主机部分必须是 `127.0.0.1`、`localhost`、`[::1]` 或配置中显式监听的地址）。
- 不满足 → 403，错误码 `CSRF_FAILED`，不产生任何状态变更。
- 通过 Unix Socket 入口的请求免于以上校验；通过非回环 TCP 入口的请求仍须 Bearer 令牌 + CSRF。

### 1.6 认证（仅非回环监听）

- 请求头 `Authorization: Bearer <token>`；服务端与配置中的 `auth_token_hash = SHA-256(token)` 做常量时间比较。
- 缺失/错误 → 401 `AUTH_REQUIRED`。
- 回环监听（`127.0.0.1` / `::1` / `localhost`）不要求令牌。

### 1.7 调用示例前缀

下文 `BASE = http://127.0.0.1:17219`。

---

## 2. 枚举与公共模型

### 2.1 枚举

| 名称 | 取值 |
| --- | --- |
| `network_mode` | `wired`、`SZTU`、`SZTU-student`（精确匹配，大小写敏感） |
| `state` | `UNCONFIGURED`、`RUNNING`、`PAUSED` |
| `outcome` | `online`、`login_success`、`skip`、`failure` |
| `pause.kind` | `manual`、`auto_failures`、`credential`（未暂停时为 `null`） |
| `interface.type` | `wired`、`wireless`、`other` |

**状态机语义提醒**：`UNCONFIGURED` = 缺用户名/凭据/绑定网关；`PAUSED` 优先于 `RUNNING` 判断。

### 2.2 错误码表

| `error.code` | HTTP | 触发场景 | `details` 典型字段 |
| --- | --- | --- | --- |
| `VALIDATION_ERROR` | 400/422 | 字段缺失/类型错误/取值非法 | `field` |
| `BODY_TOO_LARGE` | 413 | 请求体 > 64 KiB | — |
| `UNSUPPORTED_MEDIA_TYPE` | 415 | 写请求非 JSON | — |
| `CSRF_FAILED` | 403 | CSRF Token 或 Origin 校验失败 | `reason` ∈ `missing_token`、`token_mismatch`、`origin_mismatch`、`host_mismatch` |
| `AUTH_REQUIRED` | 401 | 非回环监听缺少/错误 Bearer 令牌 | — |
| `NOT_FOUND` | 404 | 路径不存在 | — |
| `METHOD_NOT_ALLOWED` | 405 | 方法不支持 | — |
| `PAUSED` | 409 | 暂停状态下调用 `POST /check` | `pause_kind`、`reason_code`、`paused_at` |
| `NOT_CONFIGURED` | 409 | 未完成配置时调用 `POST /check` | — |
| `CHECK_TIMEOUT` | 409 | 等待串行检测槽超过 30s | — |
| `PASSWORD_REQUIRED` | 422 | 无已保存凭据且密码为空 | `field: "password"` |
| `PASSWORD_REQUIRED_FOR_NEW_USERNAME` | 422 | 用户名变更且密码为空（不沿用旧密码） | `field: "password"` |
| `CREDENTIAL_CORRUPT` | 422 | 凭据密文被篡改/无法解密/用户名不匹配 | — |
| `CREDENTIAL_PERMISSION` | 422 | 凭据文件权限无法收敛到 0600 | — |
| `CREDENTIAL_KEY_UNAVAILABLE` | 422 | 无法读取 machine-id 派生密钥 | — |
| `GATEWAY_UNAVAILABLE` | 422 | 所选网卡无唯一默认 IPv4 网关 | `interface` |
| `PORTAL_SIGNATURE_MISMATCH` | 422 | 保存绑定时门户特征校验失败/不可达 | `reason` ∈ `unreachable`、`signature`、`redirect` |
| `INTERFACE_INVALID` | 422 | 网卡不存在/类型不匹配/链路不可用 | `interface` |
| `SSID_UNAVAILABLE` | 422 | 无线模式下无法读取当前 SSID（无法完成保存校验） | `interface`、`reason` |
| `LISTEN_AUTH_REQUIRED` | 422 | 非回环 `listen_addr` 但未配置访问令牌 | `listen_addr` |
| `STATE_WRITE_FAILED` | 503 | 配置/状态/凭据落盘失败 | `reason` |
| `INTERNAL_ERROR` | 500 | 未预期内部错误 | — |

### 2.3 结果对象 `CheckResult`

```json
{
  "outcome": "login_success",
  "reason_code": "OK_LOGIN_SUCCESS",
  "message": "登录成功",
  "at": "2026-12-23T10:00:05+08:00",
  "duration_ms": 1234
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `outcome` | string | `online` / `login_success` / `skip` / `failure` |
| `reason_code` | string | 稳定原因码，见 §2.4 |
| `message` | string | 中文可读说明 |
| `at` | string | 本轮结果产生时间 |
| `duration_ms` | int | 本轮耗时（毫秒），可选字段（历史持久化结果可能省略），默认 0 |

### 2.4 原因码（`reason_code`）

| 分类 | `reason_code` | outcome | 中文 message 示例 |
| --- | --- | --- | --- |
| 在线 | `OK_ONLINE` | `online` | 已在线，无需登录 |
| 登录 | `OK_LOGIN_SUCCESS` | `login_success` | 登录成功 |
| 跳过 | `SKIP_NOT_CONFIGURED` | `skip` | 尚未保存配置，未执行检测 |
| 跳过 | `SKIP_PAUSED` | `skip` | 当前已暂停，未执行检测（仅用于日志/历史，不通过 `POST /check` 返回） |
| 跳过 | `SKIP_INTERFACE_MISSING` | `skip` | 所选网卡不存在 |
| 跳过 | `SKIP_INTERFACE_DOWN` | `skip` | 所选网卡未启用或链路断开 |
| 跳过 | `SKIP_NO_IPV4` | `skip` | 所选网卡没有有效 IPv4 地址 |
| 跳过 | `SKIP_INTERFACE_CHANGED` | `skip` | 网卡链路标识已变化，请重新保存绑定 |
| 跳过 | `SKIP_SSID_MISMATCH` | `skip` | 当前 Wi-Fi SSID 与配置不一致 |
| 跳过 | `SKIP_SSID_UNAVAILABLE` | `skip` | 无法读取当前 Wi-Fi SSID |
| 跳过 | `SKIP_GATEWAY_MISMATCH` | `skip` | 默认网关已变化，请在可信校园网重新保存绑定 |
| 跳过 | `SKIP_GATEWAY_AMBIGUOUS` | `skip` | 无法确定唯一默认网关，按不匹配处理 |
| 跳过 | `SKIP_PORTAL_SIGNATURE` | `skip` | 门户特征校验未通过，跳过登录 |
| 跳过 | `SKIP_PORTAL_REDIRECT` | `skip` | 门户重定向到非预期主机，跳过登录 |
| 跳过 | `SKIP_CLIENT_IP_MISMATCH` | `skip` | 门户返回的客户端 IP 与所选网卡不一致 |
| 跳过 | `SKIP_EXTRANET_REACHABLE` | `skip` | 外网探测可达，跳过登录以防误登 |
| 失败 | `FAIL_INTERFACE_BIND` | `failure` | 无法绑定到所选网卡发送请求 |
| 失败 | `FAIL_PORTAL_UNREACHABLE` | `failure` | 门户不可达 |
| 失败 | `FAIL_RAD_USER_INFO_INVALID` | `failure` | 无法确定在线状态（响应异常/超时） |
| 失败 | `FAIL_GET_CHALLENGE` | `failure` | 获取登录挑战失败 |
| 失败 | `FAIL_LOGIN_REJECTED` | `failure` | 登录被门户拒绝（`message` 含原因码与中文说明） |
| 失败 | `FAIL_LOGIN_UNKNOWN` | `failure` | 登录失败（未知错误码，保留原始码） |
| 失败 | `FAIL_CREDENTIAL` | `failure` | 凭据不可用（缺失/损坏/权限错误），不尝试登录 |

> `srun_portal` 拒绝属于“明确凭据类/不可重试”（`user_must_modify_password`、验证码/二次认证）时，结果仍为 `outcome=failure`，但随后立即进入 `PAUSED(kind=credential)`，`pause.reason_code` 为 `USER_MUST_MODIFY_PASSWORD` 或 `LOGIN_AUTH_UNSUPPORTED`；不再累积到 3 次。

### 2.5 暂停对象 `PauseInfo`

```json
{
  "kind": null,
  "reason_code": null,
  "reason": null,
  "at": null
}
```

暂停时示例：

```json
{
  "kind": "auto_failures",
  "reason_code": "CONSECUTIVE_FAILURES",
  "reason": "连续 3 次检测/登录失败",
  "at": "2026-12-23T10:02:00+08:00"
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `kind` | string\|null | `manual` / `auto_failures` / `credential` |
| `reason_code` | string\|null | 暂停原因码：`USER_PAUSED`、`CONSECUTIVE_FAILURES`、`USER_MUST_MODIFY_PASSWORD`、`LOGIN_AUTH_UNSUPPORTED` |
| `reason` | string\|null | 中文可读原因 |
| `at` | string\|null | 进入暂停的时间 |

### 2.6 状态对象 `Status`（`GET /api/v1/status` 响应）

```json
{
  "version": "1.0.0",
  "server_time": "2026-12-23T10:00:10+08:00",
  "state": "RUNNING",
  "configured": true,
  "online": true,
  "checking": false,
  "network_mode": "wired",
  "interface": "eth0",
  "bound_gateway": "172.19.0.1",
  "current_gateway": "172.19.0.1",
  "current_ipv4": ["172.19.3.21"],
  "current_ssid": null,
  "username": "20230001",
  "password_saved": true,
  "consecutive_failures": 0,
  "failure_threshold": 3,
  "paused": false,
  "pause": { "kind": null, "reason_code": null, "reason": null, "at": null },
  "last_result": {
    "outcome": "login_success",
    "reason_code": "OK_LOGIN_SUCCESS",
    "message": "登录成功",
    "at": "2026-12-23T10:00:05+08:00",
    "duration_ms": 1234
  },
  "last_check_at": "2026-12-23T10:00:05+08:00",
  "next_check_at": "2026-12-23T10:00:35+08:00",
  "interval_seconds": 30,
  "csrf_token": "3f2a...（64 位 hex，与 cg_csrf cookie 一致）"
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `version` | string | 程序版本号（如 `1.0.0`） |
| `server_time` | string | 服务器当前时间 |
| `state` | string | `UNCONFIGURED` / `RUNNING` / `PAUSED` |
| `configured` | bool | 是否已配置（有用户名、有效凭据、绑定网关） |
| `online` | bool\|null | 最近判定的在线状态；未知为 `null` |
| `checking` | bool | 当前是否有一轮检测正在执行 |
| `network_mode` | string\|null | 未配置可为 `null` |
| `interface` | string\|null | 所选网卡，未配置可为 `null` |
| `bound_gateway` | string\|null | 绑定的默认网关，未配置为 `null` |
| `current_gateway` | string\|null | 当前瞬时读取到的所选网卡默认网关；读取失败/未配置为 `null` |
| `current_ipv4` | string[] | 当前所选网卡 IPv4 列表；无/未配置为 `[]` |
| `current_ssid` | string\|null | 当前 SSID（无线模式时读取，读取失败或有线模式为 `null`） |
| `username` | string | 已保存用户名；未配置为 `""`。**永不返回密码** |
| `password_saved` | bool | 是否存在可用凭据（密码已加密保存） |
| `consecutive_failures` | int | 当前连续失败次数（0..3） |
| `failure_threshold` | int | 自动暂停阈值，固定 `3` |
| `paused` | bool | 是否暂停（等价于 `state == "PAUSED"` 或 `pause.kind != null`） |
| `pause` | object | `PauseInfo` |
| `last_result` | object\|null | 最近一轮 `CheckResult`；从未检测为 `null` |
| `last_check_at` | string\|null | 最近一轮完成时间 |
| `next_check_at` | string\|null | 下次自动检测时间；`UNCONFIGURED` 或 `PAUSED` 时为 `null` |
| `interval_seconds` | int | 检测间隔（默认 30） |
| `csrf_token` | string | 当前 CSRF Token（仅 TCP 入口返回；UDS 入口也返回同值便于复用实现，可为 `""`） |

> 读取瞬时网络信息（`current_gateway`/`current_ipv4`/`current_ssid`）不应阻塞超过 1s；读取失败这些字段为 `null`/`[]`，不影响状态返回。

### 2.7 配置对象 `ConfigView`（`GET /api/v1/config` 响应）

```json
{
  "configured": true,
  "network_mode": "wired",
  "interface": "eth0",
  "interface_mac": "b8:27:eb:12:34:56",
  "bound_gateway": "172.19.0.1",
  "username": "20230001",
  "password_saved": true,
  "listen_addr": "127.0.0.1:17219",
  "interval_seconds": 30,
  "auth_enabled": false
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `configured` | bool | 是否完整可运行 |
| `network_mode` | string | `wired` / `SZTU` / `SZTU-student`；未配置时默认 `wired` |
| `interface` | string | 所选网卡名；未配置为 `""` |
| `interface_mac` | string | 绑定时记录的接口 MAC；未绑定为 `""` |
| `bound_gateway` | string | 绑定网关；未绑定为 `""` |
| `username` | string | 用户名；未配置为 `""` |
| `password_saved` | bool | 是否有已保存密码（**永不返回密码或其任何可逆形式**） |
| `listen_addr` | string | Web 监听地址，默认 `127.0.0.1:17219` |
| `interval_seconds` | int | 检测间隔（10–300，默认 30） |
| `auth_enabled` | bool | 是否配置了访问令牌（`auth_token_hash != ""`）；不返回令牌 |

### 2.8 检测结果响应 `CheckResponse`（`POST /api/v1/check`）

```json
{
  "result": {
    "outcome": "login_success",
    "reason_code": "OK_LOGIN_SUCCESS",
    "message": "登录成功",
    "at": "2026-12-23T10:00:05+08:00",
    "duration_ms": 1234
  },
  "coalesced": false,
  "state": "RUNNING",
  "online": true,
  "consecutive_failures": 0,
  "paused": false,
  "pause": { "kind": null, "reason_code": null, "reason": null, "at": null }
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `result` | `CheckResult` | 本轮检测结果 |
| `coalesced` | bool | `true` 表示本次请求等待并复用了正在进行的那一轮结果（未额外发起新轮次，FR-DAEMON-08） |
| `state` | string | 检测结束后状态（若本轮触发自动暂停可能为 `PAUSED`） |
| `online` | bool\|null | 检测后在线状态 |
| `consecutive_failures` | int | 检测后连续失败次数 |
| `paused` | bool | 检测后是否暂停 |
| `pause` | `PauseInfo` | 检测后暂停信息 |

---

## 3. 端点契约

### 3.1 `GET /api/v1/status`

- 用途：面板首屏、CLI `status`。返回 `Status`（§2.6）。
- 请求：无参数、无请求体。
- 响应：`200 OK`，`Content-Type: application/json`，body 为 `Status`。
- 副作用：若 TCP 入口且请求未带 `cg_csrf` cookie，则设置该 cookie；`csrf_token` 与 cookie 一致。
- 错误：`AUTH_REQUIRED`(401)、`INTERNAL_ERROR`(500)。

**curl 示例**

```bash
curl -s http://127.0.0.1:17219/api/v1/status | jq .
```

**未配置时示例（节选）**

```json
{
  "version": "1.0.0",
  "server_time": "2026-12-23T10:00:10+08:00",
  "state": "UNCONFIGURED",
  "configured": false,
  "online": null,
  "checking": false,
  "network_mode": null,
  "interface": null,
  "bound_gateway": null,
  "current_gateway": null,
  "current_ipv4": [],
  "current_ssid": null,
  "username": "",
  "password_saved": false,
  "consecutive_failures": 0,
  "failure_threshold": 3,
  "paused": false,
  "pause": { "kind": null, "reason_code": null, "reason": null, "at": null },
  "last_result": null,
  "last_check_at": null,
  "next_check_at": null,
  "interval_seconds": 30,
  "csrf_token": "…"
}
```

---

### 3.2 `GET /api/v1/config`

- 用途：读取当前配置（脱敏；只展示 `password_saved`），CLI `config show`。
- 请求：无参数、无请求体。
- 响应：`200 OK`，body 为 `ConfigView`（§2.7）。
- 错误：`AUTH_REQUIRED`(401)、`INTERNAL_ERROR`(500)。

> 注意：本端点**不是**信封结构，`ConfigView` 字段位于顶层。

**示例**

```bash
curl -s http://127.0.0.1:17219/api/v1/config | jq .
```

```json
{
  "configured": true,
  "network_mode": "SZTU",
  "interface": "wlan0",
  "interface_mac": "dc:a6:32:01:02:03",
  "bound_gateway": "172.19.0.1",
  "username": "20230001",
  "password_saved": true,
  "listen_addr": "127.0.0.1:17219",
  "interval_seconds": 30,
  "auth_enabled": false
}
```

---

### 3.3 `PUT /api/v1/config`

- 用途：保存配置（网络模式、网卡、用户名、密码留空沿用、监听地址、间隔），可选“保存并绑定/登录”。
- 写方法，需要 CSRF（TCP 入口）与 `Content-Type: application/json`。
- 请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `network_mode` | string | 否 | `wired` / `SZTU` / `SZTU-student`；省略表示保持当前值（首次保存时若无当前值则必填） |
| `interface` | string | 否 | 网卡名；省略表示保持当前值（首次保存必填） |
| `username` | string | 否 | 用户名；省略表示保持当前值。传 `""` 与密码为空且已有凭据 → 视为清空凭据（等价于 `DELETE /api/v1/config` 的凭据部分，会进入未配置） |
| `password` | string | 否 | 明文密码（仅本请求内使用，不落盘明文、不回显、不记录日志）。`""` 或省略 = 沿用已保存密码。仅当用户名未变且有旧凭据时允许留空；否则见错误码 |
| `save_and_login` | bool | 否 | 默认 `false`。`true` 且保存成功后：若当前未暂停则立即执行一轮检测（串行），并把结果放入响应 `login` 字段；若当前 `PAUSED(kind=manual|auto_failures)` 则不解暂停，`login` 为 `null` 并在响应 `restart_recommended` 之外由 `status.paused` 反映；若为 `PAUSED(kind=credential)` 且本次已成功更新凭据，则自动解除该暂停并执行一轮检测 |
| `listen_addr` | string | 否 | `host:port`；省略保持当前值。非回环地址且 `auth_enabled=false` → 422 `LISTEN_AUTH_REQUIRED`。修改后在下次启动生效，响应 `restart_required=true` |
| `interval_seconds` | int | 否 | 10–300，省略保持当前值；就地生效（无需重启） |

- 处理顺序（与 `ARCHITECTURE.md` §5.4 一致）：
  1. 字段校验（`VALIDATION_ERROR` 400/422）；
  2. 凭据解析（缺失/用户名变化 → 422 `PASSWORD_REQUIRED` / `PASSWORD_REQUIRED_FOR_NEW_USERNAME`；旧凭据损坏 → 422 `CREDENTIAL_CORRUPT`）；
  3. 绑定校验（仅在需要建立/更新绑定时：首次绑定，或 `network_mode`/`interface` 发生变化，或 `save_and_login=true` 且当前无绑定）：
     - 网卡存在/类型匹配/有 IPv4/（无线）SSID 可读 → 否则 `INTERFACE_INVALID` / `SSID_UNAVAILABLE`；
     - 所选网卡唯一默认网关 → 否则 422 `GATEWAY_UNAVAILABLE`；
     - 经该网卡校验门户特征 → 否则 422 `PORTAL_SIGNATURE_MISMATCH`（`details.reason` = `unreachable` / `signature` / `redirect`）；
     - 记录 `bound_gateway`、`interface_mac`。
  4. 原子写入 `credentials.enc`（有密码时）与 `config.json`；
  5. 更新运行态（重算 `configured`/`state`；若此前 `UNCONFIGURED` → `RUNNING`）；
  6. 若 `save_and_login=true` 且可用：立即触发一轮检测（遵守暂停保护与串行化）；
  7. 返回响应。
- 响应：`200 OK`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `config` | `ConfigView` | 保存后的配置 |
| `status` | `Status` | 保存后的状态（含 `restart_required` 信息? 见下） |
| `login` | `CheckResult`\|null | `save_and_login=true` 且实际执行了检测时的结果；否则 `null` |
| `restart_required` | bool | `listen_addr` 是否变化并需重启进程生效 |

> `status` 为 §2.6 完整 `Status`（可含 `csrf_token`）。响应顶层不含 `csrf_token` 要求（由 `GET /status` 提供）。

**请求示例 1：首次保存并绑定登录（有线）**

```bash
curl -s -X PUT http://127.0.0.1:17219/api/v1/config \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $TOKEN" \
  -H "Cookie: cg_csrf=$TOKEN" \
  -d '{
    "network_mode": "wired",
    "interface": "eth0",
    "username": "20230001",
    "password": "your-password",
    "save_and_login": true
  }' | jq .
```

响应示例：

```json
{
  "config": {
    "configured": true,
    "network_mode": "wired",
    "interface": "eth0",
    "interface_mac": "b8:27:eb:12:34:56",
    "bound_gateway": "172.19.0.1",
    "username": "20230001",
    "password_saved": true,
    "listen_addr": "127.0.0.1:17219",
    "interval_seconds": 30,
    "auth_enabled": false
  },
  "status": { "...": "见 §2.6 Status" },
  "login": {
    "outcome": "login_success",
    "reason_code": "OK_LOGIN_SUCCESS",
    "message": "登录成功",
    "at": "2026-12-23T10:05:00+08:00",
    "duration_ms": 1543
  },
  "restart_required": false
}
```

**请求示例 2：密码留空沿用（仅改监听端口）**

```json
{
  "username": "20230001",
  "password": "",
  "listen_addr": "127.0.0.1:18080"
}
```

响应中 `restart_required: true`，`password_saved: true`。

**错误响应示例：用户名变更但密码为空**

```http
HTTP/1.1 422 Unprocessable Entity
Content-Type: application/json

{
  "error": {
    "code": "PASSWORD_REQUIRED_FOR_NEW_USERNAME",
    "message": "用户名已修改，请重新输入密码以确认身份",
    "details": { "field": "password" }
  }
}
```

**错误响应示例：门户特征不匹配**

```json
{
  "error": {
    "code": "PORTAL_SIGNATURE_MISMATCH",
    "message": "未通过门户特征校验，请在可信校园网环境下重新保存并绑定",
    "details": { "reason": "signature" }
  }
}
```

**该端点不返回**：密码、密码哈希、密文、challenge、Cookie、认证请求原文。

---

### 3.4 `DELETE /api/v1/config`

- 用途：一键清除凭据与日志（对应面板“清除凭据/重置”，CLI `campusguard clear` / `campusguard config clear --yes`）。
- 写方法，需要 CSRF（TCP）与 `Content-Type: application/json`。
- 请求：无参数；请求体可为空，若提供则必须为 `{}`（未知字段忽略）。
- 行为（原子/按序执行，失败回滚到可报告状态）：
  1. 删除 `/etc/campusguard/credentials.enc`（不存在视为成功）；
  2. 清空 `config.json` 中的 `username`；
  3. 删除日志活动文件与 `.log.1`（关闭后重新打开空文件；删除失败则截断为 0 字节）；
  4. 将运行状态置为 `UNCONFIGURED`：清空 `consecutive_failures`、`last_result`、`last_check_at`，并**清除部分暂停**（`manual`/`auto_failures`/`credential` 均解除，因为已无凭据可登录）；`next_check_at=null`；
  5. 保留 `network_mode`、`interface`、`bound_gateway`、`interface_mac`、`listen_addr`、`interval_seconds`（便于用户重新输入凭据后直接复用绑定）；
  6. 记录 `config_cleared` 日志。
- 响应：`200 OK`

```json
{
  "cleared": {
    "credentials": true,
    "logs": true
  },
  "status": { "...": "见 §2.6 Status，state=UNCONFIGURED，username=''，password_saved=false" }
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `cleared.credentials` | bool | 是否成功清除凭据文件（不存在也算 `true`） |
| `cleared.logs` | bool | 是否成功清除日志 |
| `status` | `Status` | 清除后的状态 |

- 错误：`CSRF_FAILED`(403)、`STATE_WRITE_FAILED`(503)、`INTERNAL_ERROR`(500)。
- 幂等：重复调用返回 `200`，`cleared` 均为 `true`。

**curl 示例**

```bash
curl -s -X DELETE http://127.0.0.1:17219/api/v1/config \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $TOKEN" \
  -H "Cookie: cg_csrf=$TOKEN" \
  -d '{}' | jq .
```

---

### 3.5 `POST /api/v1/check`

- 用途：立即检测（必要时按正常链路登录）；CLI `check`、面板“立即检测”。
- 写方法，需要 CSRF（TCP）与 `application/json`；请求体为空或 `{}`（不支持任何绕过暂停的参数）。
- 行为：
  - 若 `state == UNCONFIGURED` → 409 `NOT_CONFIGURED`，不发起任何网络请求；
  - 若 `state == PAUSED` → 409 `PAUSED`，不发起任何网络请求（不绕过暂停，FR-DAEMON-02/07）；
  - 若有一轮检测正在执行：请求**等待**该轮结束并返回其结果（`coalesced: true`），不并发执行新一轮；等待上限 30s，超过 → 409 `CHECK_TIMEOUT`；
  - 否则立即在串行槽执行一轮检测（完整防误登链路），返回 `CheckResponse`。
- 响应：`200 OK`，body 为 `CheckResponse`（§2.8）。

**成功示例**

```bash
curl -s -X POST http://127.0.0.1:17219/api/v1/check \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $TOKEN" \
  -H "Cookie: cg_csrf=$TOKEN" \
  -d '{}' | jq .
```

```json
{
  "result": {
    "outcome": "skip",
    "reason_code": "SKIP_EXTRANET_REACHABLE",
    "message": "外网探测可达，跳过登录以防误登",
    "at": "2026-12-23T10:06:00+08:00",
    "duration_ms": 820
  },
  "coalesced": false,
  "state": "RUNNING",
  "online": false,
  "consecutive_failures": 0,
  "paused": false,
  "pause": { "kind": null, "reason_code": null, "reason": null, "at": null }
}
```

**暂停时错误示例**

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "error": {
    "code": "PAUSED",
    "message": "当前已暂停，请先恢复后再执行检测",
    "details": {
      "pause_kind": "auto_failures",
      "reason_code": "CONSECUTIVE_FAILURES",
      "paused_at": "2026-12-23T10:02:00+08:00"
    }
  }
}
```

**登录成功后自动暂停示例**（连续第 3 次失败）

```json
{
  "result": {
    "outcome": "failure",
    "reason_code": "FAIL_PORTAL_UNREACHABLE",
    "message": "门户不可达",
    "at": "2026-12-23T10:09:30+08:00",
    "duration_ms": 8012
  },
  "coalesced": false,
  "state": "PAUSED",
  "online": false,
  "consecutive_failures": 3,
  "paused": true,
  "pause": {
    "kind": "auto_failures",
    "reason_code": "CONSECUTIVE_FAILURES",
    "reason": "连续 3 次检测/登录失败",
    "at": "2026-12-23T10:09:30+08:00"
  }
}
```

---

### 3.6 `POST /api/v1/pause`

- 用途：手动暂停自动检测与登录；CLI `pause`。
- 写方法，需要 CSRF（TCP）与 `application/json`。
- 请求体（可省略或 `{}`）：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `reason` | string | 否 | 用户自定义暂停说明，最长 200 字符，存入 `pause.reason`（缺省为“用户手动暂停”） |

- 行为：
  - 置 `PAUSED`，`pause.kind="manual"`，`pause.reason_code="USER_PAUSED"`，`pause.at=now`，`pause.reason=请求中的 reason 或默认文案`；
  - 持久化 `state.json`（含当前 `consecutive_failures` 与 `last_result`）；
  - 不再安排 `next_check_at`（`null`）；正在进行的检测允许完成并落盘其结果（不得中途发新请求）；
  - 幂等：若已暂停，保持原暂停信息不覆盖（除非原因为空且新请求显式携带 `reason`？——本契约规定：**已暂停时幂等返回当前状态，不修改已有暂停信息**）。
- 响应：`200 OK`，body 为 `Status`（§2.6）。
- 错误：`CSRF_FAILED`(403)、`VALIDATION_ERROR`(400，reason 超长)、`STATE_WRITE_FAILED`(503)。

**curl 示例**

```bash
curl -s -X POST http://127.0.0.1:17219/api/v1/pause \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $TOKEN" \
  -H "Cookie: cg_csrf=$TOKEN" \
  -d '{"reason":"临时维护网络"}' | jq '.state, .paused, .pause'
```

---

### 3.7 `POST /api/v1/resume`

- 用途：恢复自动检测（手动/自动/凭据类暂停均可恢复；凭据类暂停恢复后若凭据仍不可用，下一轮会再次失败并可能重新暂停）；CLI `resume`。
- 写方法，需要 CSRF（TCP）与 `application/json`；请求体为空或 `{}`。
- 行为：
  - 清除暂停信息（`pause` 全字段归 `null`），`consecutive_failures = 0`；
  - 状态恢复：若 `configured == true` → `RUNNING`；否则 `UNCONFIGURED`；
  - **立即触发一轮检测**（不等下一节拍；若未配置则不发起任何请求，仅返回 `UNCONFIGURED` 状态）；下一节拍从该轮结束后重新计算；
  - 若已有检测在进行，等待其完成后串行执行本轮（遵守单槽互斥）；
  - 持久化 `state.json`。
- 响应：`200 OK`，body 为 `Status`（§2.6）。`online`/`last_result` 反映本次触发的检测结果（若执行了）。
- 幂等：未暂停时调用同样返回 `200`（重置失败计数、立即触发一轮检测）。
- 错误：`CSRF_FAILED`(403)、`STATE_WRITE_FAILED`(503)。

**curl 示例**

```bash
curl -s -X POST http://127.0.0.1:17219/api/v1/resume \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $TOKEN" \
  -H "Cookie: cg_csrf=$TOKEN" \
  -d '{}' | jq '.state, .paused, .consecutive_failures, .next_check_at'
```

---

### 3.8 `GET /api/v1/logs`

- 用途：读取最近脱敏日志；面板日志区、CLI `logs`。
- 请求参数（query）：

| 参数 | 类型 | 默认 | 约束 | 说明 |
| --- | --- | --- | --- | --- |
| `limit` | int | `200` | 1–1000；非法值 → 400 `VALIDATION_ERROR`（`field: "limit"`）；超过 1000 自动截到 1000（不报错） | 返回最近 `limit` 行（包含轮转历史 `.log.1` 与本文件，按时间升序取尾部） |

- 响应：`200 OK`

```json
{
  "lines": [
    "2026-12-23T09:59:30+08:00 INFO event=check outcome=skip code=SKIP_EXTRANET_REACHABLE detail=\"外网探测可达，跳过登录以防误登\" duration_ms=640",
    "2026-12-23T10:00:00+08:00 INFO event=pause code=USER_PAUSED detail=\"用户手动暂停\""
  ],
  "count": 2,
  "limit": 200,
  "has_more": false,
  "total_bytes": 12345
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `lines` | string[] | 脱敏后的日志行，按时间从旧到新排列；单行 ≤ 1024 字节（超出截断并以 `…` 结尾）；空日志为 `[]` |
| `count` | int | 本次返回行数（`== lines.length`） |
| `limit` | int | 实际生效的 limit（可能被截到 1000） |
| `has_more` | bool | 是否还有更早的日志未返回（`true` 表明可用更大 limit 或后续迭代支持翻页） |
| `total_bytes` | int | 当前日志文件（活动 + 历史）总字节数（用于展示占用与 128 KiB 轮转状态） |

- 脱敏：任何形如 `password=...`、`challenge=...`、`token=...`、`Authorization: ...`、`Cookie: ...` 的片段替换为 `***`；永不包含密码明文、challenge、完整 Cookie、认证请求原文。
- 错误：`VALIDATION_ERROR`(400)、`AUTH_REQUIRED`(401)、`INTERNAL_ERROR`(500)。

**curl 示例**

```bash
curl -s 'http://127.0.0.1:17219/api/v1/logs?limit=50' | jq '.count, .has_more'
```

---

### 3.9 `GET /api/v1/interfaces`

- 用途：列出本机可用有线/无线接口及当前网关/IP/SSID，供面板配置表单与 CLI `interfaces` 使用（FR-NET-07）。
- 请求：无参数、无请求体。
- 响应：`200 OK`

```json
{
  "interfaces": [
    {
      "name": "eth0",
      "type": "wired",
      "operstate": "up",
      "mac": "b8:27:eb:12:34:56",
      "ipv4": ["172.19.3.21"],
      "gateway": "172.19.0.1",
      "gateway_ambiguous": false,
      "ssid": null,
      "ssid_error": null,
      "selected": true
    },
    {
      "name": "wlan0",
      "type": "wireless",
      "operstate": "up",
      "mac": "dc:a6:32:01:02:03",
      "ipv4": ["192.168.43.10"],
      "gateway": "192.168.43.1",
      "gateway_ambiguous": false,
      "ssid": "SZTU",
      "ssid_error": null,
      "selected": false
    },
    {
      "name": "lo",
      "type": "other",
      "operstate": "up",
      "mac": "",
      "ipv4": ["127.0.0.1"],
      "gateway": null,
      "gateway_ambiguous": false,
      "ssid": null,
      "ssid_error": null,
      "selected": false
    }
  ],
  "server_time": "2026-12-23T10:00:10+08:00"
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `name` | string | 接口名 |
| `type` | string | `wired` / `wireless` / `other`（按接口能力/`/proc/net/wireless`/常见命名判定；`lo` 归 `other`） |
| `operstate` | string | `up` / `down` / `unknown`（依据 `net.Flags` 与 `/sys/class/net/<if>/operstate`，读不到用 `unknown`） |
| `mac` | string | MAC 地址（小写冒号分隔）；无则 `""` |
| `ipv4` | string[] | 当前 IPv4 列表；无关 `[]` |
| `gateway` | string\|null | 该接口唯一默认 IPv4 网关；无/多条冲突为 `null` |
| `gateway_ambiguous` | bool | 是否存在多个不同默认网关（无法确定唯一值） |
| `ssid` | string\|null | 仅无线接口尝试读取；读取失败或非无线为 `null`（**不回显错误为成功**） |
| `ssid_error` | string\|null | 无线接口 SSID 读取失败原因码：`permission_denied` / `not_connected` / `tool_unavailable` / `timeout` / `unknown` |
| `selected` | bool | 是否当前配置所选接口（未配置时全部 `false`） |
| `server_time` | string | 服务器当前时间 |

- 说明：`lo` 等回环/虚拟接口也可出现在列表末尾，但前端只应把 `type=wired|wireless` 作为可选候选展示；后端对 `wired`/无线模式分别校验接口类型。列表按 `wired`、`wireless`、`other` 排序，同类按名称字典序。
- 单个接口读取失败不影响其他接口；整体耗时上限约 3s（SSID 读取使用 1.5s 超时，按降级链优先）。
- 错误：`AUTH_REQUIRED`(401)、`INTERNAL_ERROR`(500)。

**curl 示例**

```bash
curl -s http://127.0.0.1:17219/api/v1/interfaces | jq '.interfaces[] | {name, type, ssid, gateway}'
```

---

## 4. 静态资源（Web 面板）

| 方法与路径 | 响应 | 说明 |
| --- | --- | --- |
| `GET /` | `200 text/html; charset=utf-8` | `web/index.html` |
| `GET /index.html` | 同上（或 302 → `/`，二选一，建议直接 200） | 兼容直接访问 |
| `GET /style.css` | `200 text/css; charset=utf-8` | `web/style.css` |
| `GET /app.js` | `200 text/javascript; charset=utf-8` | `web/app.js` |
| 其他非 `/api/` 路径 | `404 text/plain; charset=utf-8` | 不存在目录浏览 |

- 安全响应头（静态资源同样适用）：`Content-Security-Policy: default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'`，`X-Frame-Options: DENY`，`X-Content-Type-Options: nosniff`，`Referrer-Policy: no-referrer`。
- 不允许内联 `<script>`/`<style>` 属性依赖（CSP 无 `unsafe-inline`）；如前端需要内联 SVG，使用 `<img src="data:...">` 或 CSS 背景（`img-src data:` 已允许）。
- 前端必须从 `GET /api/v1/status` 的 `csrf_token` 或 cookie `cg_csrf` 取得 Token，写请求带 `X-CSRF-Token` 头；`fetch` 使用同源相对路径（如 `/api/v1/status`）。

---

## 5. CLI ↔ API 映射与退出码

| CLI 命令 | 调用 API | 成功输出 | 失败映射 |
| --- | --- | --- | --- |
| `campusguard status [--json]` | `GET /api/v1/status` | 中文摘要；`--json` 输出 `Status` | 连接失败退出码 3 |
| `campusguard config show [--json]` | `GET /api/v1/config` | 中文摘要；`--json` 输出 `ConfigView` | 3 / 1 |
| `campusguard config set ...` | `PUT /api/v1/config` | 保存结果摘要；`--json` 输出完整响应 | 422 → 5；400 → 2；409/暂停 → 4 |
| `campusguard clear` / `config clear` | `DELETE /api/v1/config` | 清除结果；`--json` 输出完整响应 | 5 / 1 |
| `campusguard check [--json]` | `POST /api/v1/check` | 结果摘要（outcome/reason/message）；`--json` 输出 `CheckResponse` | `PAUSED` → 4；`NOT_CONFIGURED` → 4；其它 409 → 4 |
| `campusguard pause [--reason R]` | `POST /api/v1/pause` | 状态摘要；`--json` 输出 `Status` | 1 / 3 |
| `campusguard resume [--json]` | `POST /api/v1/resume` | 状态摘要；`--json` 输出 `Status` | 1 / 3 |
| `campusguard logs [--lines N] [--json]` | `GET /api/v1/logs?limit=N` | 日志行；`--json` 输出完整响应 | 1 / 3 |
| `campusguard interfaces [--json]` | `GET /api/v1/interfaces` | 接口表；`--json` 输出完整响应 | 1 / 3 |

- CLI 通过 Unix Socket 发送 HTTP/1.1 请求（`http.Client` + 自定义 `Transport.DialContext` 连接 `/run/campusguard/control.sock`），请求头 `Host: localhost`，不要求 CSRF 头。
- 退出码：`0` 成功；`1` 一般错误；`2` 用法/参数错误；`3` 守护进程未运行/控制套接字连接失败；`4` 请求被状态拒绝（暂停/未配置/冲突）；`5` 配置或凭据校验失败（422）。错误文本写 `stderr`；`--json` 模式下错误也输出为 `{"error":{"code":"...","message":"...","details":{}}}` 到 `stderr`（退出码仍按上表）。
- `config set` 的密码只能经 stdin 传入（`--password-stdin` 或交互式隐藏输入），CLI 不提供 `--password` 参数，也不得回显密码。

---

## 6. 与 Web 面板的字段使用约定（frontend 参考）

| 面板展示/操作 | 数据来源 / 调用 |
| --- | --- |
| 状态卡片（运行态、在线、失败次数、暂停原因） | `GET /api/v1/status` |
| 下次检测倒计时 | `status.next_check_at` 与本地时钟差；轮询间隔建议 3–5s（页面不可见时暂停轮询） |
| 网络模式/网卡选择 | `GET /api/v1/interfaces` 的 `interfaces[]`（`type` 过滤；无线候选展示 `ssid`，读不到时提示原因） |
| 配置表单初值 | `GET /api/v1/config`（`password_saved=true` 时密码框 placeholder 显示“已保存，留空沿用”，**不填充**值） |
| 保存 / 保存并登录 | `PUT /api/v1/config`（`save_and_login` 对应按钮语义：普通保存 `false`，保存并登录 `true`） |
| 立即检测 | `POST /api/v1/check`；`409 PAUSED` 时展示“已暂停，请先恢复” |
| 暂停 / 恢复 | `POST /api/v1/pause`（可带 `reason`）/ `POST /api/v1/resume` |
| 清除凭据与日志 | `DELETE /api/v1/config`，需二次确认 |
| 日志 | `GET /api/v1/logs?limit=200`（可提供“加载更多”仅增大 limit 请求，本版本无 offset 翻页） |
| CSRF | 读取 status 的 `csrf_token` 或 cookie `cg_csrf`；写请求头 `X-CSRF-Token` |
| 错误展示 | 解析 `error.code` + `error.message`；`PAUSED`/`NOT_CONFIGURED`/`CSRF_FAILED` 分别给出对应文案 |

- 面板不得展示密码、密文或 challenge；`password_saved` 仅用于显示“已保存/未保存”。
- 面板需显著提示（FR-WEB-10）：门户为 HTTP、存在页面篡改风险；网关匹配不能验证服务器身份；请勿在不可信网络配置。

---

## 7. 契约测试要点（qa 参考）

1. 每个端点的 200 响应字段/类型与本文档一致（含 `null` 与空数组约定）。
2. 错误格式统一为 `{"error":{"code","message","details"}}`，状态码映射与 §1.4/§2.2 一致。
3. `GET /api/v1/status` 永远不包含 `password` 或明文凭据；`GET /api/v1/config` 仅 `password_saved`。
4. 写方法缺/错 `X-CSRF-Token`、跨源 `Origin` → 403 `CSRF_FAILED`，且配置/凭据/状态未变（AC-42）。
5. `PAUSED` 下 `POST /check` → 409，且不产生任何门户/外网/登录请求（AC-27、AC-43）；`POST /check` 并发时最多执行一轮登录（`coalesced` 语义，AC-31）。
6. `PUT /api/v1/config`：密码留空且有旧凭据 → 200；无旧凭据 → 422 `PASSWORD_REQUIRED`；用户名变更+空密码 → 422 `PASSWORD_REQUIRED_FOR_NEW_USERNAME`；网关不唯一 → 422 `GATEWAY_UNAVAILABLE`；门户特征失败 → 422 `PORTAL_SIGNATURE_MISMATCH` 且未写入新绑定（AC-10、AC-11、AC-14、AC-33）。
7. `DELETE /api/v1/config` 后 `state=UNCONFIGURED`、`password_saved=false`、凭据文件不存在、日志清空（AC-34）。
8. `GET /api/v1/logs`：`limit` 默认 200、最大 1000；非法值 400；输出已脱敏（AC-37）。
9. `GET /api/v1/interfaces`：返回 `eth0`/`wlan0`/`lo` 等；无线读取失败时 `ssid=null` 且 `ssid_error` 非空。
10. 静态资源 3 个路径均可访问，响应头含 CSP；未知路径 404；页面无外部链接（AC-44）。

---

*文档结束。接口字段或原因码若需调整，请先更新本文件并同步 `docs/ARCHITECTURE.md`，再通知 backend / frontend / qa。*
