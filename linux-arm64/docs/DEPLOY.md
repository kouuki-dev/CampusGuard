# CampusGuard 部署指南（Linux amd64/arm64 与 macOS arm64）

CampusGuard 是一个单文件 Go 二进制程序，用于在校园网（SZTU / SZTU-student）环境中自动检测并登录深澜门户。本文档覆盖 Linux（`amd64`/`arm64`）与 macOS Apple Silicon（`darwin/arm64`）的安装、开机自启、CLI/Web 配置、Wi-Fi SSID 权限、升级与卸载，以及凭据加密与威胁模型说明。源码目录保持为仓库中的 `linux-arm64/`。

> 安全提示：门户为纯 HTTP，程序无法验证门户服务器身份。网关、网卡、SSID、门户特征与 IP 校验只能降低误登录风险，不能抵御同网段中间人攻击。请仅在可信校园网中保存凭据并登录。

## 1. 交付文件

发布包 / 仓库中与本服务相关的文件：

| 文件 | 说明 |
| --- | --- |
| `release/campusguard-linux-arm64` | Linux ARM64 静态可执行文件 |
| `release/campusguard-linux-amd64` | Linux AMD64 静态可执行文件 |
| `release/campusguard-darwin-arm64` | macOS Apple Silicon 可执行文件 |
| `deploy/campusguard.service` | Linux systemd 服务单元 |
| `deploy/com.campusguard.plist` | macOS LaunchAgent 模板 |
| `deploy/config.example.json` | 示例配置（不含任何敏感明文值） |
| `deploy/install.sh` | Linux 一键安装 / 卸载脚本 |
| `deploy/install-macos.sh` | macOS 一键安装 / 卸载脚本 |
| `docs/DEPLOY.md` | 本部署文档 |

构建发布产物：

```bash
bash scripts/build-all.sh
file release/campusguard-linux-arm64         # ELF ARM aarch64, statically linked
file release/campusguard-linux-amd64         # ELF x86-64, statically linked
file release/campusguard-darwin-arm64        # Mach-O 64-bit arm64
```

仓库根目录预编译包：

- `release/CampusGuard-linux-arm64.tar.gz`
- `release/CampusGuard-linux-amd64.tar.gz`
- `release/CampusGuard-darwin-arm64.tar.gz`

## 2. 安装（Linux amd64 / arm64）

### 2.0 一键安装（推荐）

发布包解压后执行（按架构选择对应压缩包）：

```bash
tar -xzf CampusGuard-linux-arm64.tar.gz && cd CampusGuard-linux-arm64 && sudo bash install.sh
# 或
tar -xzf CampusGuard-linux-amd64.tar.gz && cd CampusGuard-linux-amd64 && sudo bash install.sh
```

脚本会检查架构（`x86_64`/`amd64` 或 `aarch64`/`arm64`），并读取二进制的 ELF 头确认与本机一致；混用 amd64/arm64 包时会在做任何修改前报错退出，不会覆盖已安装的程序。随后创建 `campusguard` 系统用户与目录、安装二进制和 systemd 单元，并执行 `systemctl enable campusguard` 与 `systemctl restart campusguard`，确保升级后新二进制立即生效。已有 `/etc/campusguard/config.json` 不会被覆盖。安装完成后可在本机打开 `http://127.0.0.1:17219`。

仓库内也可从源码目录安装（需先构建二进制）：

```bash
bash linux-arm64/scripts/build-all.sh
sudo bash linux-arm64/deploy/install.sh
```

同时存在多个平台的构建产物时，脚本会选择与本机架构一致的那个。非 amd64/arm64 架构仅测试安装流程时可加 `--force`，它不会跳过 amd64 与 arm64 之间的二进制校验。卸载：

```bash
sudo bash install.sh --uninstall
# 同时删除 /etc/campusguard 中的配置与凭据：
sudo bash install.sh --uninstall --purge
```

以下小节给出与脚本等价的手工步骤。Linux 路径约定见后文；macOS 用户级路径见第 2.5 节。

### 2.5 安装（macOS Apple Silicon）

macOS 以当前用户 LaunchAgent 运行，无需 root。默认目录为 `~/Library/Application Support/CampusGuard`。

```bash
tar -xzf CampusGuard-darwin-arm64.tar.gz && cd CampusGuard-darwin-arm64 && bash install-macos.sh
```

升级时脚本会替换二进制，并通过 `launchctl bootout` / `bootstrap` 与 `launchctl kickstart -k` 重启服务。卸载：

```bash
bash install-macos.sh --uninstall
bash install-macos.sh --uninstall --purge
```

网卡类型（有线/无线）以 `networksetup -listallhardwareports` 的硬件端口为准。SSID 读取依次尝试 `networksetup -getairportnetwork <iface>` 与 `ipconfig getsummary <iface>`。macOS Sonoma/Sequoia 若未向命令行授予定位权限，系统可能返回 `<redacted>`，此时无线模式会跳过本轮并报告权限不足。接口绑定使用源 IPv4 与 `IP_BOUND_IF`，不使用 Linux 的 `SO_BINDTODEVICE`。

### 2.1 安装二进制

```bash
sudo install -m 0755 release/campusguard-linux-arm64 /usr/local/bin/campusguard
sudo /usr/local/bin/campusguard version
```

### 2.2 创建专用系统用户与目录

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin campusguard
sudo install -d -o campusguard -g campusguard -m 0700 /etc/campusguard
sudo install -d -o campusguard -g campusguard -m 0700 /var/lib/campusguard
sudo install -d -o campusguard -g campusguard -m 0750 /var/log/campusguard
```

目录与文件权限约定（程序启动/写入时也会自动收敛）：

| 路径 | 权限 | 说明 |
| --- | --- | --- |
| `/etc/campusguard` | `0700` | 配置与凭据目录 |
| `/etc/campusguard/config.json` | `0600` | 非敏感配置（含用户名，不含密码） |
| `/etc/campusguard/credentials.enc` | `0600` | AES-256-GCM 加密凭据 |
| `/var/lib/campusguard/state.json` | `0600` | 暂停状态与最近检测结果 |
| `/var/log/campusguard` | `0750` | 日志目录 |
| `/var/log/campusguard/campusguard.log(.1)` | `0640` | 脱敏日志及一个轮转历史 |
| `/run/campusguard/control.sock` | `0600` | CLI 控制套接字（同 UID 可访问） |

可选：将示例配置复制为正式配置（默认监听仅回环，无需令牌）：

```bash
sudo install -o campusguard -g campusguard -m 0600 \
  deploy/config.example.json /etc/campusguard/config.json
```

示例配置内容均为占位/默认值，不含密码、令牌或其它敏感值。`username`、`interface_mac`、`bound_gateway` 由首次保存配置时自动写入。

### 2.3 安装并启动 systemd 服务

```bash
sudo install -m 0644 deploy/campusguard.service /etc/systemd/system/campusguard.service
sudo systemctl daemon-reload
sudo systemctl enable --now campusguard
sudo systemctl status campusguard
```

服务单元要点：

- `Type=simple`、`ExecStart=/usr/local/bin/campusguard serve`、`Restart=on-failure`、`RestartSec=5s`。
- 以 `campusguard:campusguard` 系统用户运行，`UMask=0077`。
- 启用 `NoNewPrivileges=yes`、`PrivateTmp=yes`、`PrivateDevices=yes`、`ProtectSystem=strict`、`ProtectHome=yes` 等加固项。
- `CapabilityBoundingSet=` 与 `AmbientCapabilities=` 为空，默认不授予任何 capability。
- 暂停状态持久化在 `/var/lib/campusguard/state.json`，服务重启不会绕过暂停状态。
- 日志同时写入 `/var/log/campusguard/campusguard.log` 并输出到 journald：

```bash
sudo journalctl -u campusguard -f
sudo -u campusguard /usr/local/bin/campusguard logs --lines 100
```

### 2.4 非 systemd / 容器前台运行

```bash
sudo -u campusguard /usr/local/bin/campusguard serve
```

收到 `SIGTERM`/`SIGINT` 后会关闭监听与日志并有序退出。非 systemd 方式需要自行保证目录、权限与控制套接字目录存在。

## 3. 配置方式

### 3.1 CLI 配置（推荐）

CLI 通过 Unix 控制套接字 `/run/campusguard/control.sock` 与守护进程通信，需以 `campusguard` 用户或 root 执行：

```bash
# 查看可用网卡、类型、当前 IPv4 / 网关 / SSID
sudo -u campusguard campusguard interfaces

# 查看当前配置（不含密码，仅 password_saved）
sudo -u campusguard campusguard config show

# 保存配置（密码仅从 stdin 读取，不提供 --password 参数）
printf '%s\n' 'YOUR_PASSWORD' | sudo -u campusguard campusguard config set \
  --mode wired --iface eth0 --user 'YOUR_USERNAME' --password-stdin --save-and-login
```

无线模式示例（SSID 必须与模式名称逐字节一致，区分大小写）：

```bash
printf '%s\n' 'YOUR_PASSWORD' | sudo -u campusguard campusguard config set \
  --mode SZTU --iface wlan0 --user 'YOUR_USERNAME' --password-stdin --save-and-login
```

其它常用参数：

- `--mode wired|SZTU|SZTU-student`
- `--interval N`：检测间隔，范围 10–300 秒，默认 30 秒
- `--listen ADDR`：Web 监听地址，默认 `127.0.0.1:17219`（修改后需重启服务）
- `--save-and-login`：保存后立即执行一轮检测并返回结果
- 密码留空（交互式回车或 stdin 为空）会沿用同一用户名的已保存凭据；修改用户名时必须重新输入密码

常用运行控制：

```bash
sudo -u campusguard campusguard status
sudo -u campusguard campusguard check
sudo -u campusguard campusguard pause --reason "维护中"
sudo -u campusguard campusguard resume
sudo -u campusguard campusguard logs --lines 100
sudo -u campusguard campusguard clear --yes   # 清除凭据与日志
```

### 3.2 Web 面板配置

守护进程默认监听 `http://127.0.0.1:17219`，在运行服务的同一台机器上可通过浏览器访问，或使用 SSH 端口转发：

```bash
ssh -L 17219:127.0.0.1:17219 user@arm64-host
# 然后在本机浏览器打开 http://127.0.0.1:17219/
```

面板功能：查看状态/网络快照、保存配置（网卡、模式、用户名、密码）、立即检测、暂停/恢复、查看脱敏日志、清除凭据。静态资源（`index.html`、`style.css`、`app.js`）已编译进二进制，不加载任何外链资源。

非回环监听：

- `listen_addr` 默认为回环地址，无需认证。
- 若改为非回环地址（如 `0.0.0.0:17219`），必须先在 `/etc/campusguard/config.json` 的 `auth_token_hash` 中写入访问令牌的 SHA-256 十六进制摘要，然后重启服务；否则保存/启动会被拒绝（`LISTEN_AUTH_REQUIRED`）。
- 非回环访问需在请求头携带 `Authorization: Bearer <令牌>`。请通过安全通道传输令牌，并配合防火墙限制来源。
- 写操作受同源校验与 CSRF 保护；请勿将未启用令牌的面板暴露到公网。

修改监听地址后需重启服务生效：

```bash
sudo systemctl restart campusguard
```

## 4. Wi-Fi SSID 读取与权限说明

无线模式下必须读取当前关联的完整 SSID 并与配置的模式字符串逐字节比较（区分大小写，不做前缀/模糊匹配）；读取失败时跳过本轮，不会在未知网络状态下尝试登录。

SSID 读取降级链：

1. `iw dev <iface> link`
2. `iwgetid -r <iface>`
3. `nmcli`

请确保系统已安装对应工具（`iw`/`iwgetid` 来自 `iw`/`wireless-tools`，`nmcli` 来自 NetworkManager），且服务用户可执行。

如果目标发行版因内核/驱动限制需要额外权限才能读取 SSID，有两种受控方案（按需二选一，不要同时盲目放宽）：

1. 为所需工具授予能力（推荐最小范围）：

   ```bash
   sudo setcap cap_net_admin=ep "$(command -v iw)"
   ```

   注意：`setcap` 会使 `iw` 对系统上所有用户具备该能力，请评估主机上其它用户的影响；升级 `iw` 包后能力可能被覆盖，需要重新设置。

2. 将 `campusguard` 加入可读取无线信息的用户组（例如 `netdev`），并在 systemd 单元中增加 `SupplementaryGroups=netdev`，然后执行 `systemctl daemon-reload && systemctl restart campusguard`。

默认 systemd 单元**不授予** `CAP_NET_ADMIN`。若无法提供上述权限，应使用有线模式，或接受无线模式下 `SKIP_SSID_UNAVAILABLE` 的跳过结果。

另外，按网卡发送请求时程序会优先使用 `SO_BINDTODEVICE`，无权限时自动回退为绑定所选网卡源 IPv4 地址；不会修改路由或系统网络设置。

## 5. 升级

升级必须保留现有配置、凭据与暂停状态，不得意外删除用户凭据：

```bash
# 1) 备份（可选但推荐）
sudo systemctl stop campusguard
sudo tar -C / -czf /root/campusguard-backup-$(date +%Y%m%d).tgz \
  etc/campusguard var/lib/campusguard

# 2) 替换二进制（原子替换）
sudo install -m 0755 release/campusguard-linux-arm64 /usr/local/bin/campusguard.new
sudo mv /usr/local/bin/campusguard.new /usr/local/bin/campusguard

# 3) 如服务单元有更新，替换并重载
sudo install -m 0644 deploy/campusguard.service /etc/systemd/system/campusguard.service
sudo systemctl daemon-reload

# 4) 启动并验证
sudo systemctl start campusguard
sudo systemctl status campusguard
sudo -u campusguard campusguard version
sudo -u campusguard campusguard status
```

升级说明：

- `/etc/campusguard/config.json`、`/etc/campusguard/credentials.enc`、`/var/lib/campusguard/state.json` 均被保留；暂停状态在升级重启后仍然生效，需显式 `resume`。
- 密码留空沿用规则在升级后同样适用：用户名未变时保存配置可留空密码沿用已保存凭据；用户名变化必须重新输入密码。
- 若从旧版（同名配置/凭据但字段或路径不同）迁移：
  1. 备份旧目录后，将旧配置中的非敏感字段（`network_mode`、`interface`、`username`、`listen_addr`、`interval_seconds` 等）手工整理为当前 `config.json` 格式；
  2. 旧凭据若无法被当前格式解密，请删除旧 `credentials.enc` 并使用 `campusguard config set ... --password-stdin` 重新保存（无法自动迁移时不会回退明文）；
  3. 重新执行 `--save-and-login` 完成网关与门户特征绑定校验；
  4. 确认 `campusguard status` 与 `campusguard logs` 正常。
- 回滚：将备份中的 `campusguard` 二进制与 `/etc/campusguard`、`/var/lib/campusguard` 恢复后重启服务。

## 6. 卸载

卸载默认**保留**配置与凭据，避免误删；只有用户显式执行清除命令时才删除凭据。

一键卸载（保留 `/etc/campusguard`）：

```bash
sudo bash install.sh --uninstall
```

同时删除配置与凭据目录：

```bash
sudo bash install.sh --uninstall --purge
```

手工卸载：

```bash
# 停止并禁用服务
sudo systemctl disable --now campusguard
sudo rm -f /etc/systemd/system/campusguard.service
sudo systemctl daemon-reload

# 如确认不再需要数据，可显式清除（不可恢复）：
# 方式一：服务停止前使用 CLI 清除凭据与日志
#   sudo -u campusguard campusguard clear --yes
# 方式二：停止后手工删除目录
# sudo rm -rf /etc/campusguard /var/lib/campusguard /var/log/campusguard
# 控制套接字目录 /run/campusguard 会随 RuntimeDirectory 清理

# 移除二进制与系统用户（可选）
sudo rm -f /usr/local/bin/campusguard
sudo userdel campusguard 2>/dev/null || true
```

## 7. 凭据加密与威胁模型

### 7.1 凭据存储与密钥派生

- 密码不会写入 `config.json`，仅存入 `/etc/campusguard/credentials.enc`（`0600`，目录 `0700`）。
- 加密算法：AES-256-GCM；每次保存生成随机 12 字节 nonce；文件包含 `version`、`alg`、`nonce`、`ciphertext`。
- 密钥派生：

  ```
  ikm  = /etc/machine-id（去首尾空白；缺失时回退 /var/lib/dbus/machine-id）
  key  = HKDF-SHA256(ikm, salt="campusguard-cred-v1", info="credential-key", len=32)
  AAD  = "campusguard-credential-v1:" + username
  ```

- 密文认证失败（文件被篡改、用户名与配置不匹配、格式损坏）会返回 `CREDENTIAL_CORRUPT`/`CRED_CORRUPT` 并拒绝登录，不回退明文。
- 文件权限在使用时收敛到 `0600`；无法收敛则拒绝使用（`CREDENTIAL_PERMISSION`）。写入使用临时文件 + `fsync` + `rename` 原子替换。

### 7.2 能抵御什么

- 凭据文件被单独复制到另一台机器：因 `machine-id` 不同而无法解密。
- 备份、日志、API、CLI 输出泄漏：不出现密码、challenge、hmac、Cookie；日志写入前统一脱敏，读取时再次脱敏并截断。
- 同机其它普通用户读取：目录 `0700`、文件 `0600`、控制套接字 `0600` 且校验同 UID。
- 明文配置/状态被篡改：状态与配置损坏时安全降级；凭据密文篡改会被 GCM 检测拒绝。

### 7.3 不能抵御什么

- 已获得 `campusguard` 运行用户或 `root` 权限的攻击者：可以读取 `machine-id` 并解密凭据，也可直接调用控制套接字或读取进程内存。
- 同网段中间人/伪造门户：门户为纯 HTTP，特征/网关/SSID/IP 校验只能降低误登概率，不能证明服务器身份。
- 物理接触/离线磁盘取证：若无全盘加密，攻击者取得磁盘与 `machine-id` 后可解密凭据（密钥绑定机器而非秘密）。
- 系统级键盘记录、恶意软件或提权漏洞。

因此请遵循最小权限原则：仅运行必要的服务、限制 `/etc/campusguard` 访问、使用强密码、不要将面板直接暴露到公网，并定期检查 `campusguard logs` 与 systemd 单元权限。

## 8. 常见问题

- 服务启动失败 `LISTEN_ADDR_INVALID`：检查 `config.json` 的 `listen_addr` 是否为合法的 `host:port`。
- 保存配置返回 `SSID_UNAVAILABLE`：请检查 `iw`/`iwgetid`/`nmcli` 是否存在以及第四节中的权限方案。
- 保存配置返回 `PORTAL_SIGNATURE_MISMATCH`：当前网络不是可信校园网门户，或门户被劫持；请切换到可信网络后重新保存绑定。
- 状态长期 `PAUSED`：查看 `campusguard status` 中的暂停原因；修复后执行 `campusguard resume`。凭据类暂停在重新保存凭据后会自动解除。
- 日志中出现 `SKIP_GATEWAY_MISMATCH` / `SKIP_SSID_MISMATCH`：说明当前网络环境与绑定的可信校园网不一致，程序已跳过登录以防误登。
