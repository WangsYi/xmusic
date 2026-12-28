# XMusic 插件与通用提取器开发指南

XMusic 采用「**纯通用核心 + 运行时可热加载扩展**」架构。无需重新编译主程序，即可通过以下三种方式接入新音源、歌词、封面、榜单、发现区曲库与歌单导入能力：

1. **零代码通用提取器（`yt-dlp`）**：直接在「音源与扩展配置」页面填写搜索前缀、允许域名、代理、`Referer` 与加密 Cookies。
2. **纯 HTTP JS 插件（`goja` 沙盒）**：适合公开 JSON/API 接口，在 Windows / Linux NAS / Android 本地版均可直接运行。
3. **混合 JS 插件（JS + 受控 `xmusic.extractor` 桥）**：适合需要自定义 URL 识别或结果组装，同时借助宿主机 `yt-dlp` 提取音频流、播放列表、简介与章节的场景。

> 安全边界：核心仓不包含任何特定第三方平台的适配代码。插件运行在纯 Go `goja` 沙盒中，无 shell、无文件系统、无任意子进程；`xmusic.extractor` 默认关闭，须由管理员逐个插件授权；Cookies 仅在服务端以 AES-256-GCM 加密存储并自动按域名继承，JS 代码始终接触不到明文凭据。

---

## 一、运行环境与沙盒约束

- **引擎**：纯 Go `github.com/dop251/goja`（CommonJS `module.exports`）。
- **无状态调用**：每次调用插件函数都会创建全新 VM 并执行顶层脚本，函数之间**不要依赖全局变量缓存**。
- **同步 HTTP（重要）**：`axios.get` / `axios.post` / `axios.request` 直接返回普通对象 `{ status, data, headers }`，**不是 Promise，请勿对 `axios` 使用 `await`**（沙盒无事件循环与 `setTimeout`）。
- **语言特性**：建议使用稳妥的 ES5/ES6 写法（避免较冷门的新语法），不要使用 Node 内置模块（`fs`、`path`、`http`、`child_process`、`Buffer` 等均不可用）。
- **体积与大小限制**：
  - 单个插件 `.js` 文件上限：**512 KB**。
  - 单次 `axios` 响应体上限：**4 MB**（自动尝试 `JSON.parse`，否则返回字符串）。
  - SSRF 防护：默认禁止访问内网/回环/链路本地 IP（如 `127.0.0.1`、`10.x`、`169.254.169.254`）。
- **超时策略**（默认 `plugins.timeout_sec` 为 `10s`；当配置 `>= 1s` 时，批量/提取操作有更高下限）：
  - `matchInput`：`10s`
  - `search`：`plugins.timeout_sec`（默认 `10s`）
  - `getLyric` / `getCover`：`20s`
  - `getCharts`：`30s`
  - `resolveItem` / `getTimelineEvidence` / `getMediaSource` / `getChartTracks` / `getCatalog` / `importPlaylist`：`45s`
  - `resolveCollection`：`60s`
- **插件 ID 生成规则**：由导出的 `platform` 字段标准化生成：转小写 → 连续非 `[a-z0-9_-]` 替换为 `-` → 去除首尾 `-` → 加 `js-` 前缀（例如 `platform: "MySource"` → `js-mysource`；纯非 ASCII 名称取 SHA-256 前 4 字节 hex）。

---

## 二、沙盒内可用 API

### 1. 全局对象
- `module` / `exports`：CommonJS 导出。
- `console.log` / `console.warn` / `console.error`：输出到服务端 `DEBUG` 日志。
- `btoa(str)` / `atob(b64)`：Base64 编解码。
- `require(name)`：仅允许以下 4 个模块：`"axios"`、`"crypto-js"`、`"he"`、`"xmusic"`。

### 2. `axios`（SSRF 安全 HTTP 客户端）
```js
const axios = require("axios");

const r1 = axios.get("https://api.example.org/search", {
  params: { q: "hello", page: 1 },
  headers: { "User-Agent": "Mozilla/5.0", Referer: "https://media.example.org/" },
});

const r2 = axios.post(
  "https://api.example.org/detail",
  "id=123", // 传字符串按原样发送；传对象自动 JSON.stringify
  { headers: { "Content-Type": "application/x-www-form-urlencoded" } }
);

const r3 = axios.request({
  method: "GET",
  url: "https://api.example.org/info",
  params: { id: "1" },
  headers: {},
});
// 返回值：{ status: 200, data: <parsed JSON | string>, headers: { "content-type": "..." } }
// headers 的键已统一转为小写
```

### 3. `crypto-js`（精简子集）
```js
const cryptoJS = require("crypto-js");
cryptoJS.MD5("text");              // 返回小写 hex 字符串
cryptoJS.SHA1("text");             // 返回小写 hex 字符串
cryptoJS.SHA256("text");           // 返回小写 hex 字符串
cryptoJS.enc.Base64.stringify(s);  // UTF-8 -> Base64
cryptoJS.enc.Base64.parse(b64);    // Base64 -> UTF-8
```

### 4. `he`（HTML 实体解码）
```js
const he = require("he");
he.decode("&amp; &quot; &#39;");
```

### 5. `xmusic.extractor`（受控宿主提取器桥，默认关闭）
也可通过 `require("xmusic").extractor` 获取。调用前必须由管理员在插件页点击盾牌图标授权（或调用 `PUT /api/v1/admin/plugins/{id}/extractor-perm`）。

底层仅允许白名单参数（`--ignore-config`、`--no-warnings`、`--no-progress`、`--dump-single-json`、`--no-cache-dir`、`--flat-playlist` / `--no-playlist -f ...`、`--playlist-end`、`--js-runtimes`、`--proxy`、`--add-header Referer:...`、`--cookies <0600 临时文件>`），并强制使用 `--` 分隔符与无 shell 执行。

若管理员在「通用提取器音源（`yt-dlp`）」中配置了某条已启用记录，且其 `allowed_domains` 匹配本次目标 URL，`xmusic.extractor.resolve` / `probe` 会自动在 Go 侧继承该记录的加密 `cookies_txt`、`proxy_url` 和 `referer`。

- **音质格式选择**：默认优先 `m4a`/`mp4a`（兼容 iOS / Safari）：
  - `low`：`bestaudio[ext=m4a][abr<=96]/bestaudio[acodec^=mp4a][abr<=96]/bestaudio[abr<=96]/bestaudio/best`
  - `standard`：`bestaudio[ext=m4a][abr<=160]/bestaudio[acodec^=mp4a][abr<=160]/bestaudio[abr<=160]/bestaudio/best`
  - `high` / 默认：`bestaudio[ext=m4a]/bestaudio[acodec^=mp4a]/bestaudio/best`

方法签名：
```js
// 1. 搜索：prefix 必须符合 ^[a-z0-9]{2,20}search\d*:$ ，count 自动限制 1..30
const sr = xmusic.extractor.search("demosearch:", "keyword", 15);
// 返回：{ data: [{ id, title, artist, artwork, duration(秒) }], isEnd: true }

// 2. 提取音频直链
const stream = xmusic.extractor.resolve("https://media.example.org/watch?id=1", {
  quality: "high", // low | standard | high
  referer: "https://media.example.org/",
});
// 返回：{ url, format, codec, bitrate, headers }

// 3. 探测元信息、播放列表、章节与简介
const info = xmusic.extractor.probe("https://media.example.org/list?id=1", {
  flatPlaylist: true, // true 展开列表条目；false 解析单曲完整元信息/简介/章节
  quality: "high",
  referer: "",
});
// 返回：
// {
//   is_playlist, id, title, artist, cover_url, web_url,
//   entries: [{
//     id, title, artist, description, duration_ms,
//     cover_url, web_url, stream_url, format, codec, bitrate, headers,
//     chapters: [{ title, start_ms, end_ms }]
//   }]
// }
```

---

## 三、能力位与导出契约

插件至少需导出 `platform` 以及下列任意一项能力函数。系统在加载时自动计算能力位（`capabilities`）：

| 能力位值 | 常量 | 导出函数 / 属性 | 说明 |
| :---: | :--- | :--- | :--- |
| `1` | `CapSearch` | `search(query, page, type)` | 搜索单曲 |
| `2` | `CapResolveItem` | `resolveItem(ref)` | 解析单个媒体条目与分 P |
| `4` | `CapResolveCollection` | `resolveCollection(ref)` | 解析合集/歌单/多 P（未导出时自动退化为 `resolveItem` 单曲） |
| `8` | `CapTimelineEvidence` | `getTimelineEvidence(ref)` | 返回简介、官方章节、热评用于合集自动切歌 |
| `16` | `CapStream` | `getMediaSource(item, quality)` | 解析可播放音频流与请求头 |
| `32` | `CapLyrics` | `getLyric(item)` | 歌词查询（支持原文 + 译文，可跨源生效） |
| `128` | `CapCover` | `getCover(title, artist)` | 封面刮削（按插件 ID 顺序调用） |
| `256` | `CapCharts` | `getCharts()` **且** `getChartTracks(chartId)` | 榜单列表与曲目（需同时导出两个函数；调度器每 6 小时同步） |
| `512` | `CapCatalog` | `getCatalog(cursor, pageSize)` | 发现区曲库分页抓取（宿主按插件持久化游标） |
| `1024` | `CapImportPlaylist` | `importPlaylist(rawURL)` | 解析外部歌单链接并返回曲目列表 |
| `2048` | `CapMatchInput` | `matchInput(raw)` | 识别用户粘贴的 URL/ID 并路由到本插件 |
| — | `RefererRulesProvider` | `refererRules`（数组） | 动态向 `/api/v1/proxy/image` 与封面预加载注入防盗链 `Referer` |

### 元信息与动态防盗链字段
```js
module.exports = {
  platform: "ExampleSource", // 必填，决定插件 ID：js-examplesource
  version: "1.0.0",          // 可选，默认 "1.0.0"
  author: "YourName",        // 可选
  refererRules: [            // 可选，也兼容 host_suffix 字段名
    { hostSuffix: "cdn.example.org", referer: "https://media.example.org/" },
  ],
};
```

### 各函数精确入参与返回格式

1. **`matchInput(raw)`**
   - 返回 `{ external_id, sub_id?, extra? }`（兼容 `id`/`subId`），不匹配返回 `null`。
2. **`search(query, page, type)`**（`type` 固定 `"music"`）
   - 返回 `{ isEnd: bool, data: [{ id, title, artist, artwork, duration(秒) }] }`。
3. **`resolveItem(ref)`**（`ref` 为 `{ source_id, external_id, sub_id, extra }`）
   - 返回 `{ external_id, numeric_id?, title, description?, cover_url?, uploader_name?, uploader_id?, duration_ms?, season_id?, pages?: [{ sub_id, page_no, title, duration_ms }] }`。
   - 若省略 `pages`，宿主会自动补一条单 P `{ sub_id: "1", page_no: 1, title, duration_ms }`。
4. **`resolveCollection(ref)`**
   - 返回 `{ external_id, kind("single"|"multi_p"|"season"|"fav"|"playlist"), title, cover_url?, description?, uploader_name?, uploader_id?, items: [MediaItem...] }`。
5. **`getTimelineEvidence(ref)`**（时长 `>= 8 分钟` 或强制解析时间轴时调用）
   - 返回 `{ description?, view_points?: [{ title, start_ms, end_ms }], comments?: [{ content, is_pinned, likes }] }`。
   - 宿主按优先级「官方章节 `view_points` → 简介 `description` 时间戳 → 热评 `comments` → AI 时间轴」自动分割虚拟切片。
6. **`getMediaSource(item, quality)`**（`item` 含 `{ id, sub_id, platform, ...ref.Extra }`）
   - 返回 `{ url, format?, codec?, bitrate?, headers? }`（`format` 缺省按 `"mp3"`，`bitrate` 单位 kbps）。
7. **`getLyric(item)`**（`item` 含 `{ id, title, artist, duration(秒), platform }`）
   - 返回 `{ rawLrc, transLrc?, provider?, format? }` 或 `null`（同时兼容 `lrc`/`content` 与 `translation`/`tlyric`）。
8. **`getCover(title, artist)`**
   - 返回 `{ cover_url, source?, score? }` 或 `null`（`cover_url` 须以 `http://` 或 `https://` 开头；兼容 `url` 字段）。
9. **`getCharts()` & `getChartTracks(chartId)`**
   - `getCharts()` 返回 `[{ id, platform?, name, description?, cover_url? }]`。
   - `getChartTracks(chartId)` 返回 `[{ rank_no?, title, artist, album?, duration_ms?, cover_url?, external_id? }]`（兼容 `duration` 秒、`cover`/`artwork`、`id`）。
10. **`getCatalog(cursor, pageSize)`**
    - 返回 `{ items: [{ source_platform?, external_id?, title, artist, album?, duration_ms?, cover_url?, genre?, mood?, scene?, language?, era?, tags?: string[], popularity? }], next_cursor?, has_more }`。
    - 宿主每次同步最多连拉 3 页（每页 `100` 条）并持久化 `next_cursor`。
11. **`importPlaylist(rawURL)`**
    - 不匹配返回 `null`；匹配返回 `{ platform?, external_id?, source_origin?, name, cover_url?, tracks: [{ external_id?, title, artist, album?, duration_ms?, cover_url? }] }`。

> 注意：对于榜单与发现区抓取，建议插件侧自行过滤 `< 60s`（过短片段）和 `> 600s`（未切分的超长合集），避免脏数据污染推荐池。

---

## 四、部署、编辑与管理 API

### 方式 A：放入插件目录自动发现（推荐批量部署）
将 `.js` 文件放入服务端配置的 `plugins_dir`（环境变量 `XMUSIC_PLUGINS_DIR`），启动时自动扫描加载；运行期间修改或新增文件后，点击网页「音源与扩展配置 → 扫描重载」或调用：
```http
POST /api/v1/admin/plugins/reload
```
（自动发现的新插件默认 `enabled: true`、`allow_extractor: false`；已有插件保留其启停与授权状态。）

### 方式 B：通过管理页面 / REST API 在线安装与编辑
| 方法与路径 | 权限 | 用途 |
| :--- | :---: | :--- |
| `GET /api/v1/plugins` | 公开 | 列出插件、能力位、`allow_extractor` 与 `plugins_dir` |
| `POST /api/v1/plugins` | Admin | 安装插件：`{"code":"..."}` 或 `{"url":"https://..."}` |
| `GET /api/v1/admin/plugins/{id}/code` | Admin | 读取已安装插件源码 |
| `PUT /api/v1/admin/plugins/{id}` | Admin | 在线更新源码并热重载（禁止修改 `platform` 导致 ID 漂移） |
| `PUT /api/v1/plugins/{id}/enable` | Admin | 启停插件：`{"enabled":true\|false}` |
| `PUT /api/v1/admin/plugins/{id}/extractor-perm` | Admin | 提取器权限开关：`{"allow":true\|false}` |
| `POST /api/v1/admin/plugins/reload` | Admin | 扫描 `plugins_dir` 并热重载全部插件 |
| `DELETE /api/v1/plugins/{id}` | Admin | 卸载插件并清理权限记录 |
| `GET /api/v1/extractors/status` | 公开 | 查看 `yt-dlp` 可用性、JS 运行时与提取器源列表 |
| `POST /api/v1/admin/extractors` | Admin | 新增/编辑通用提取器源（`cookies_txt` 仅写入不回显） |
| `DELETE /api/v1/admin/extractors/{id}` | Admin | 删除通用提取器源及其加密 Cookies |
| `GET /api/v1/extensions/status` | 公开 | 查看扩展状态、`builtin_sources` 与自定义 HTTP 端点 |
| `PUT /api/v1/admin/extensions` | Admin | 保存自定义 `referer_rules` 与 HTTP `endpoints` |

### 通用提取器源 JSON 字段
```json
{
  "id": "ext-media",
  "name": "Example Media",
  "enabled": true,
  "search_prefix": "demosearch:",
  "allowed_domains": ["media.example.org"],
  "proxy_url": "",
  "referer": "https://media.example.org/",
  "rate_limit_rps": 0.5,
  "max_concurrency": 2,
  "cookies_txt": "",
  "update_cookies": false
}
```
- `search_prefix` 留空时仅用于 URL 解析及为同域名 JS 插件提供加密 Cookies/代理/Referer（不会产生重复搜索）。
- 编辑已有源时将 `cookies_txt` 留空且 `update_cookies: false`，会保留原有加密 Cookies。
- 可通过环境变量 `XMUSIC_YTDLP_PATH` 指定 `yt-dlp` 可执行文件路径，通过 `XMUSIC_YTDLP_PROXY` 指定全局默认代理。

---

## 五、最小验收清单

1. `GET /api/v1/plugins` 确认新插件 `enabled: true` 且 `capabilities` 位掩码与预期一致。
2. 如插件调用了 `xmusic.extractor`，先确认未授权时被拒绝，授权后恢复正常。
3. 搜索类：`GET /api/v1/search/stream?q=<关键词>` 看到对应 `source` 事件。
4. 播放类：`POST /api/v1/sources/play` 后请求 `GET /api/v1/stream/{trackId}`（带 `Range: bytes=0-4095`），确认返回 `206 Partial Content` 且 `Content-Type` 正确。
5. 防盗链图片：若声明了 `refererRules`，请求 `GET /api/v1/proxy/image?url=<encoded>` 确认返回 `200`。
6. 链接导入 / 索引：`POST /api/v1/index`（合集/长音频检查 `parse_method` 与虚拟切片）或 `POST /api/v1/imports`。
7. 榜单 / 发现区：`POST /api/v1/charts/refresh`、`GET /api/v1/charts` 或 `POST /api/v1/admin/catalog/sync`。
8. 若代码涉及修改 `xmusic-public`，保持核心仓零第三方平台域名与个人隐私信息。

完整单文件模板见 [plugin-template.js](../skills/xmusic-plugin/assets/plugin-template.js)，面向 AI 编程助手的自动化技能见 [SKILL.md](../skills/xmusic-plugin/SKILL.md)。
