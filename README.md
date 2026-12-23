# 校园网守护 CampusGuard

Windows 校园网自动登录工具（1.3.0），适配深澜北区联通页面。每 30 秒检测一次，网关与首次保存时一致、学校明确返回离线且所选网卡外网探测失败时，才会尝试登录。

## 下载与使用

[下载最新版 ZIP](./CampusGuard-win-x64.zip)

1. 在 Windows 10 或 11 x64 上解压到固定目录，运行 `CampusGuard.exe`。需要 .NET Framework 4.8 和 [WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。
2. 先在 Windows 中接入校园网，在“网络”里选择 **有线网络**、**SZTU** 或 **SZTU-student**，再输入自己的账号和密码，按需勾选开机启动和自动重连，点击“保存并登录”。已经在线时不会验证密码。
3. 关闭窗口后程序留在系统托盘。右键可立即检测、查看日志、暂停、显示下一次登录页面或退出。

从旧版升级时先在托盘退出旧程序，再启动新版并保存一次以更新开机启动路径。原有密码留空可沿用。详见[使用说明](使用说明.txt)。

## 网络选择

一次保存一个网络。旧配置默认为有线。无线模式只匹配所选 Wi-Fi 的完整名称，不会自动切换 Wi-Fi。若系统拒绝读取名称，请检查 Windows 定位权限。更换网关后需要重新保存。登录页返回的 IP 必须与所选网卡一致。

无线模式沿用北区联通登录页，尚未在两个校园 Wi-Fi 上实测。如认证地址、页面或运营商不同，程序会跳过。

## 适配与隐私

- 仅适配 `http://172.19.0.5/` 的北区联通页面。网卡或网关变化后需要在可信校园网重新保存。
- 学校登录页使用 HTTP，页面有被篡改的风险。网关匹配不能验证服务器身份。请勿在不可信网络配置。
- 程序用当前 Windows 用户的 DPAPI 加密保存凭据。为兼容旧版，本地目录仍为 `%LOCALAPPDATA%\CampusLinkCUCC`。请勿分享此目录。
- 连通性检测会请求 Microsoft 和 Mozilla 的探测地址。程序通过 WebView2 操作学校页面，不支持验证码或二次认证。
- 发布的 EXE 未做代码签名。报告问题时请勿提交账号、密码、认证请求、完整页面截图或配置文件。

## 从源码构建

在装有 .NET Framework 4.8 的 Windows x64 系统中，使用 PowerShell 在仓库根目录执行：

```powershell
.\build.ps1
```

首次构建从 NuGet 下载指定版本的 WebView2 SDK 并校验 SHA-256。产物为 `CampusGuard.exe`。微软组件的许可和声明见 [WebView2-LICENSE.txt](WebView2-LICENSE.txt) 和 [WebView2-NOTICE.txt](WebView2-NOTICE.txt)，仅适用于对应第三方组件。

## Linux / macOS 版本

纯 Go 实现，源码位于 [`linux-arm64/`](linux-arm64/)，支持 `linux/arm64`、`linux/amd64` 与 `darwin/arm64`（Apple Silicon）。程序以无头守护进程运行，提供 CLI，并内嵌本地 Web 管理界面，默认地址为 `http://127.0.0.1:17219`。Linux 使用 systemd，macOS 使用当前用户 LaunchAgent。无需桌面环境、.NET 或 WebView2。

预编译包：

- [CampusGuard-linux-arm64.tar.gz](release/CampusGuard-linux-arm64.tar.gz)（SHA-256：`3fbfc54574d4d6829072c3038428b3da7e03887fd20937406ca0fe53125f9f3f`）
- [CampusGuard-linux-amd64.tar.gz](release/CampusGuard-linux-amd64.tar.gz)（SHA-256：`33f655b22b012e80586734cdd8ab9f3ca0d6b19595b5ea1fc5a9d8c580123293`）
- [CampusGuard-darwin-arm64.tar.gz](release/CampusGuard-darwin-arm64.tar.gz)（SHA-256：`91a2b8adddb1e4ce1fc75db2d504c372c1d1216470a57cf065756bbe8a75ecc4`）

部署步骤见包内 `DEPLOY.md` 或 [`linux-arm64/docs/DEPLOY.md`](linux-arm64/docs/DEPLOY.md)。

Linux 一键安装并设置 systemd 开机自启（升级时会 `restart` 以加载新二进制）：

```bash
tar -xzf CampusGuard-linux-arm64.tar.gz && cd CampusGuard-linux-arm64 && sudo bash install.sh
tar -xzf CampusGuard-linux-amd64.tar.gz && cd CampusGuard-linux-amd64 && sudo bash install.sh
```

macOS Apple Silicon 用户级安装（无需 root）：

```bash
tar -xzf CampusGuard-darwin-arm64.tar.gz && cd CampusGuard-darwin-arm64 && bash install-macos.sh
```

安装完成后，本机 Web 管理界面为 `http://127.0.0.1:17219`。卸载：

```bash
sudo bash install.sh --uninstall
bash install-macos.sh --uninstall
```

从源码交叉编译三个平台：

```bash
bash linux-arm64/scripts/build-all.sh
```

