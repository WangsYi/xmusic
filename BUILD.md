# XMusic 源码编译指南 (v0.4.0)

本源码包已内置预编译前端 `web/dist`，**无需安装 Node.js** 即可直接用 Go 编译全部服务端与原生客户端（若需修改 Web 前端源码，再进入 `web/` 执行 `npm ci && npm run build`）。

## 环境要求

| 目标平台 | 所需工具 |
| :--- | :--- |
| **NAS 服务端 / 桌面端 (Win/macOS/Linux)** | Go `1.27+`（零 CGO，`CGO_ENABLED=0`） |
| **Windows 安装包 (`-setup-.exe`)** | Go `1.27+` + `mygo` CLI（自动下载 NSIS，也可自行安装 NSIS） |
| **Android 本地版 / 远端版 APK** | Go `1.27+` + JDK 17 + Android SDK (`platforms;android-36`, `build-tools;36.0.0`) + NDK (`27.2.12479018`) + `mygo` CLI |

> 安装 `mygo` CLI：
> ```bash
> go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.16
> ```
> 国内网络建议先设置：`GOPROXY=https://goproxy.cn,direct`。

---

## 1. NAS / 服务端版（含 Web PWA）

```bash
# Linux amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o build/xmusic-nas-linux-amd64 ./cmd/xmusic

# 当前平台直接运行
CGO_ENABLED=0 go run ./cmd/xmusic
```

## 2. 桌面原生本地版（内嵌 SQLite + 抓取器，零 WebView）

```bash
# Windows amd64 免安装版
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags mygo_nowebview -trimpath -ldflags "-s -w -H=windowsgui" -o build/XMusic.exe ./cmd/xmusic-desktop

# macOS arm64 / Linux amd64
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -tags mygo_nowebview -trimpath -ldflags "-s -w" -o build/xmusic-native-darwin-arm64 ./cmd/xmusic-desktop
CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build -tags mygo_nowebview -trimpath -ldflags "-s -w" -o build/xmusic-native-linux-amd64 ./cmd/xmusic-desktop

# Windows NSIS 安装包（在仓库根目录执行，读取 mygo.json）
CGO_ENABLED=0 GOFLAGS="-tags=mygo_nowebview" mygo build -platform windows/amd64 -skip-build-command
```

## 3. 桌面原生远端版（直连服务器，零 SQLite、零 WebView，体积减半）

```bash
# Windows amd64 免安装版
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags "mygo_nowebview,xmusic_remote" -trimpath -ldflags "-s -w -H=windowsgui" -o "build/XMusic Remote.exe" ./cmd/xmusic-remote

# Windows NSIS 安装包
cd cmd/xmusic-remote
CGO_ENABLED=0 GOFLAGS="-tags=mygo_nowebview,xmusic_remote" mygo build -platform windows/amd64 -skip-build-command
```

## 4. Android 原生 APK（纯 Go + Media3 ExoPlayer，零 WebView）

设置环境变量后执行（Linux / macOS 示例）：

```bash
export ANDROID_HOME=/path/to/android-sdk
export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.2.12479018
export JAVA_HOME=/path/to/jdk-17

# 完全本地版（io.xmusic.local）
cd cmd/xmusic-mobile
GOFLAGS="-tags=mygo_nowebview" mygo build -platform android -skip-build-command

# 远端服务器版（io.xmusic.remote）
cd ../xmusic-remote-mobile
GOFLAGS="-tags=mygo_nowebview,xmusic_remote" mygo build -platform android -skip-build-command
```

> 默认使用 debug 签名；如需发布正式包，请在对应的 `mygo.json` 中配置 `android.keystore` 与 `android.keyAlias`。

## 5. 一键构建脚本（Windows PowerShell）

```powershell
.\scripts\build-all.ps1 -Mode nas            # NAS 服务端
.\scripts\build-all.ps1 -Mode desktop        # 桌面三端原生二进制
.\scripts\build-all.ps1 -Mode installer      # Windows NSIS 安装包
.\scripts\build-all.ps1 -Mode mobile-android # Android APK（需 ANDROID_HOME）
.\scripts\build-all.ps1 -Mode all
```

## 6. 单元测试

```bash
# 本地模式
CGO_ENABLED=0 go test -tags mygo_nowebview ./internal/audioplayer/... ./internal/nativeapp/... ./internal/nativeui/...

# 远端模式
CGO_ENABLED=0 go test -tags "mygo_nowebview,xmusic_remote" ./internal/nativeapp/...
```

## 目录说明

- `cmd/xmusic/`：NAS 服务端入口
- `cmd/xmusic-desktop/`：桌面本地版入口（含首次启动数据目录选择）
- `cmd/xmusic-remote/`：桌面远端版入口
- `cmd/xmusic-mobile/`：Android 本地版入口
- `cmd/xmusic-remote-mobile/`：Android 远端版入口
- `internal/audioplayer/`：音频引擎抽象（桌面 `ffmpeg + oto/v3`，Android `Media3 ExoPlayer` 原生插件）
- `internal/nativeapp/`：桌面/移动控制器、封面缓存、LRC 解析（`-tags xmusic_remote` 切换纯 HTTP 远端实现）
- `internal/nativeui/`：100% 共用的纯 Go GPU 原生界面（桌面 + 手机响应式底栏）
- `internal/remoteclient/`：远端服务器 HTTP/HTTPS REST 客户端
- `web/`：嵌入式 React/TS/Tailwind Web 前端（已附带预编译 `web/dist/`）
- `docs/plugin-development.md`：运行时 JS 插件、受控 `yt-dlp` 通用提取器与全部管理 API 开发指南
- `skills/xmusic-plugin/`：面向 AI 编程助手的插件编写与配置 Skill（含 `SKILL.md` 与完整模板 `assets/plugin-template.js`）
