# XMusic

纯 Go（零 CGO、零 WebView）的多平台自托管音乐中心。核心仓采用「**纯通用底座 + 运行时可热加载插件**」架构，内置 SQLite 曲库、缓存与响度管理、混合推荐引擎、OpenSubsonic 兼容服务、嵌入式 Web 前端，以及桌面端与 Android 原生客户端。

> 本仓库**不内置任何第三方商业音乐平台适配代码、域名或凭据**。所有外部音源、歌词、封面、榜单、发现区曲库与歌单导入均可通过 **JS 插件（`goja` 沙盒）** 或 **受控通用提取器（`yt-dlp`）** 在运行期自由配置与热重载。

---

## 核心特性

- **纯 Go 原生多端**
  - **服务端 / NAS**（`cmd/xmusic`）：零 CGO 单二进制，内嵌 Web 前端，支持 SQLite，可选 OpenSubsonic（兼容常见第三方音乐客户端）。
  - **桌面原生端**（`cmd/xmusic-desktop` / `cmd/xmusic-remote`）：GPU 原生渲染（零 WebView），提供完全本地模式与直连远端服务器模式。
  - **Android 原生端**（`cmd/xmusic-mobile` / `cmd/xmusic-remote-mobile`）：纯 Go + Media3 ExoPlayer，同样支持本地与远端双模式。
- **插件化扩展体系（无需重新编译）**
  - **通用提取器音源（`yt-dlp`）**：在管理页面直接配置搜索前缀、允许域名、代理、`Referer` 与加密 Cookies；严格参数白名单、无 shell 调用、`--` 参数分隔符，默认优先 `m4a`/`mp4a`（兼容 iOS / Safari）。
  - **沙盒 JS 插件（`goja`）**：支持 `search`、`resolveItem`、`resolveCollection`、`getTimelineEvidence`（章节 / 简介 / 热评自动切分长音频）、`getMediaSource`、`getLyric`（含译文）、`getCover`、`getCharts`/`getChartTracks`、`getCatalog`、`importPlaylist`、`matchInput` 与动态 `refererRules`。
  - **目录自动发现与在线编辑**：启动自动扫描 `plugins_dir/*.js`，管理后台支持源码弹窗编辑、校验热重载与「扫描重载」按钮。
  - **受控宿主桥（`xmusic.extractor`）**：默认关闭，需管理员按插件显式授权；Cookies 仅在服务端以 AES-256-GCM 加密存储并按域名自动继承，JS 沙盒始终接触不到明文凭据。
- **缓存、媒体与推荐**
  - L2 SSD 缓存配额与 LRU 清理、`cache_on_play` / `cache_pinned_only` / `direct_only` 策略。
  - 可选 `ffmpeg` 切片与响度标准化（EBU R128）。
  - 多模式推荐引擎、时间轴自动切歌、防盗链图片代理。

---

## 目录结构

```text
cmd/
  xmusic/               # NAS / 服务端入口（含嵌入式 Web UI）
  xmusic-desktop/       # 桌面原生本地版
  xmusic-remote/        # 桌面原生远端版
  xmusic-mobile/        # Android 原生本地版
  xmusic-remote-mobile/ # Android 原生远端版
internal/
  source/extractor/     # 受控通用 yt-dlp 提取器与加密 Cookie 管理
  source/jsplugin/      # 纯 Go goja 插件沙盒、目录发现与热重载
  api/rest/             # REST / OpenSubsonic / 流媒体与代理接口
  cache/ stream/        # 缓存队列、限流与音频流代理
  lyrics/ metadata/     # 歌词与封面服务（优先插件，回落公开接口/自定义端点）
  charts/ catalog/      # 榜单与发现区曲库调度（按插件持久化游标）
  importer/ indexer/    # 歌单导入与链接/合集索引（含时间轴切片）
  nativeapp/ nativeui/  # 桌面与 Android 共用控制器和 GPU 原生界面
web/                    # React + TypeScript + Tailwind 前端（构建产物 web/dist 不入库）
deploy/                 # Dockerfile 与 Compose 示例
docs/
  plugin-development.md # 插件与提取器完整开发指南
skills/
  xmusic-plugin/        # 面向 AI 编程助手的插件编写与配置 Skill
```

---

## 快速开始

### 1. 构建并运行服务端

要求 Go `1.27+` 与 Node.js `22+`（首次需编译前端 `web/dist`；若已预置 `web/dist` 则无需 Node）：

```bash
# 构建前端
cd web && npm ci && npm run build && cd ..

# 编译纯核心服务端（零 CGO）
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o build/xmusic ./cmd/xmusic

# 准备配置并启动
cp config.example.yaml config.yaml
./build/xmusic
```

也可以直接用环境变量覆盖核心参数：

| 环境变量 | 说明 | 示例 |
| :--- | :--- | :--- |
| `XMUSIC_ADDR` | 监听地址 | `127.0.0.1:8080` |
| `XMUSIC_DATA_DIR` | SQLite 与状态数据目录 | `./data` |
| `XMUSIC_CACHE_DIR` | 音频与封面缓存目录 | `./cache` |
| `XMUSIC_ARCHIVE_DIR` | 归档目录 | `./archive` |
| `XMUSIC_PLUGINS_DIR` | JS 插件自动发现目录 | `./plugins` |
| `XMUSIC_YTDLP_PATH` | 可选 `yt-dlp` 可执行文件路径 | `/usr/local/bin/yt-dlp` |
| `XMUSIC_YTDLP_PROXY` | 可选全局 `yt-dlp` 代理地址 | `http://127.0.0.1:7890` |

> **安全提示**：`config.example.yaml` 中的默认管理员账号密码为 `admin` / `xmusic`，公网部署前请务必修改。

### 2. Docker 与多端编译

- Docker / Compose 配置见 [`deploy/`](deploy/)。
- Windows / macOS / Linux 桌面原生版、NSIS 安装包及 Android APK 的完整构建步骤见 [`BUILD.md`](BUILD.md)。

### 3. 配置音源与插件

启动后打开 Web 界面左侧 **「音源与扩展配置」**：
- 若宿主机已安装 `yt-dlp`（建议同时安装 `node` / `deno` / `bun` 作为 JS 运行时），页面会显示 **`yt-dlp 就绪`**，可直接新增通用提取器源并加密保存 Cookies。
- 将编写好的 `*.js` 插件放入 `XMUSIC_PLUGINS_DIR` 后点击 **「扫描重载」**，或在页面内直接粘贴安装、点击铅笔图标在线编辑热重载。
- 调用 `xmusic.extractor` 的 JS 插件默认关闭该权限，需在卡片右上角点击盾牌图标显式授权；若同域名下已配置启用状态的通用提取器源，Go 侧会自动继承其加密 Cookies、代理与 `Referer`。

完整开发规范、沙盒约束、全部 11 项能力契约与 13 个管理 REST API 见 [`docs/plugin-development.md`](docs/plugin-development.md)。

---

## AI Skill 安装与使用（自动编写/配置插件）

仓库内置 [`skills/xmusic-plugin/`](skills/xmusic-plugin/) Skill（含 [`SKILL.md`](skills/xmusic-plugin/SKILL.md) 与通过真实沙盒单测验证的全能力模板 [`assets/plugin-template.js`](skills/xmusic-plugin/assets/plugin-template.js)）。安装后，可直接让 AI 编程助手按 XMusic 沙盒规范编写、安装、配置并冒烟测试插件。

### 安装方式

将 `skills/xmusic-plugin` 目录复制到对应 AI 工具的 Skills 目录即可：

**Antigravity（全局）**
```powershell
# Windows PowerShell
Copy-Item -Recurse -Force ".\skills\xmusic-plugin" "$HOME\.gemini\config\skills\xmusic-plugin"
```
```bash
# macOS / Linux
mkdir -p ~/.gemini/config/skills
cp -r ./skills/xmusic-plugin ~/.gemini/config/skills/xmusic-plugin
```

**Antigravity（当前工作区）**
```powershell
# Windows PowerShell
New-Item -ItemType Directory -Force ".\.agents\skills" | Out-Null
Copy-Item -Recurse -Force ".\skills\xmusic-plugin" ".\.agents\skills\xmusic-plugin"
```
```bash
# macOS / Linux
mkdir -p .agents/skills
cp -r ./skills/xmusic-plugin .agents/skills/xmusic-plugin
```

**Claude Code / 其他兼容 Skill 目录的助手**
```bash
# Claude Code 项目级（或改为 ~/.claude/skills/ 全局安装）
mkdir -p .claude/skills
cp -r ./skills/xmusic-plugin .claude/skills/xmusic-plugin
```

### 使用示例

安装完成后，直接向 AI 提问例如：
- *「使用 xmusic-plugin skill，帮我写一个对接 `https://api.example.org` 的纯 HTTP 搜索+歌词 JS 插件，并部署到 `http://127.0.0.1:8080` 做冒烟测试。」*
- *「使用 xmusic-plugin skill，帮我配置一个基于 `yt-dlp` 的通用提取器音源并验证搜索与 `206` 音频流。」*

---

## 安全与免责声明

- **默认安全**：JS 插件运行在受限 `goja` 沙盒内（单文件 `512 KB`、单次响应 `4 MB`、SSRF 防护阻断内网/回环地址）；`yt-dlp` 参数严格白名单且禁止 shell 执行。
- **凭据隔离**：请勿将个人 Cookie、Token 或私钥提交到任何代码仓库或写入 JS 插件源码中；请通过管理后台的加密字段或受控环境变量配置。
- **合规说明**：XMusic 仅作为通用本地与自托管媒体管理软件提供。使用第三方插件或提取器访问外部站点时，请遵守目标服务条款及当地法律法规。

---

## 单元测试

```bash
CGO_ENABLED=0 go test -count=1 ./internal/source/... ./internal/indexer/... ./internal/app/... ./internal/api/rest/... ./internal/nativeapp/...
```

## 协议

本项目采用 **MIT + NO CLAUDE License (MITNC-1.0)**（`SPDX-License-Identifier: LicenseRef-MITNC-1.0`，详见 [`LICENSE`](LICENSE)）。该协议属于 **source-available** 协议：对除 Excluded Party 以外的所有个人与实体按 MIT 等价条款自由授权，同时明确保留文本与数据挖掘权利并排除 Anthropic, PBC 及其相关模型与爬虫。
