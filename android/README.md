# 校园网守护 CampusGuard · Android

深技大北区联通（`@cucc`）校园网原生 Android 客户端。使用 Kotlin 与系统 View，通过 SRun4000 纯 HTTP 认证，不依赖 WebView。

## 安装

1. 将 `release/CampusGuard-android.apk` 拷到手机，允许“安装未知应用”后直接安装。本包为可旁路安装的调试签名包。
2. 打开应用，授予**定位权限**。Android 读取当前 Wi-Fi 名称（SSID）需要该权限，应用不会收集或上传位置。
3. Android 13 及以上如需后台守护通知，请同时允许通知权限。
4. 先连接 **SZTU** 或 **SZTU-student**，选择对应网络，填写学号（无需 `@cucc`）和密码，按需打开自动守护，点击“检测并登录”。密码留空则沿用已保存密码。

## 使用说明

- 手动按钮会立即检测：先经当前 Wi-Fi 探测外网，外网可用则判定在线；外网不可用时校验 `http://172.19.0.5` 后再登录。
- 打开“掉线时自动登录”后，应用以前台服务保持低优先级常驻通知，Wi-Fi 连接变化或每 30 秒检测一次。通知栏或页面上的“停止”可结束守护。
- “清除配置”会删除本机密文账号、密码和界面日志。

## 安全设计

- 凭据使用 Android Keystore 中的 `AES/GCM/NoPadding` 密钥加密，不明文保存密码，日志不记录密码或认证哈希。
- `android:allowBackup="false"`，并通过 `dataExtractionRules` 排除云备份与设备迁移中的应用数据。
- 全局禁止明文 HTTP，仅允许 `172.19.0.5`、`www.msftconnecttest.com`、`detectportal.firefox.com`。
- 发送凭据前必须同时满足：当前 SSID 与所选网络完全一致，且门户返回 `SRunFlag` 或 `Srun-Server`（含 `SRun`）以及北区联通 `@cucc` 页面特征。门户重定向只跟随 `172.19.0.5`。
- 所有门户与连通性请求通过 `Network.openConnection` 绑定当前 Wi-Fi，避免系统在校园网无外网时改走蜂窝网络。
- 学校门户为 HTTP，无法验证服务器真实身份。请只在本人信任的校园网保存账号。

## 从源码构建

需要 JDK 17+ 与 Android SDK（`platforms;android-34`、`build-tools;34.0.0`）。

```bash
cd android
echo "sdk.dir=$ANDROID_HOME" > local.properties
./gradlew test
./gradlew assembleDebug
```

单元测试覆盖 SRun4000 的 xencode、自定义 Base64、HMAC-MD5、SHA1 校验、JSONP 解析、门户签名与重定向，以及 `speed_limit_error` 软失败回退。

调试 APK 位于 `app/build/outputs/apk/debug/app-debug.apk`。发布副本为仓库中的 `release/CampusGuard-android.apk`。
