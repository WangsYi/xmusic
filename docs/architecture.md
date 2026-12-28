# XMusic 系统架构与数据模型设计文档

> **版本**：v1.0（设计评审稿）  
> **定位**：面向 NAS 自托管的多源流媒体音乐服务端与全平台播放系统（Go 单二进制 + 内嵌 Web/PWA + OpenSubsonic 协议兼容）  
> **灵感参考**：[AprDeci/bili-music](https://github.com/AprDeci/bili-music)（在其纯本地客户端基础上升级为 NAS 服务端化、合集虚拟分轨、多级缓存、插件沙箱与 AI/RAG 增强架构）

---

## 目录

1. [项目愿景与设计原则](#1-项目愿景与设计原则)
2. [整体系统架构](#2-整体系统架构)
3. [自定义音源与插件沙箱设计](#3-自定义音源与插件沙箱设计)
4. [合集全形态索引与虚拟分轨引擎](#4-合集全形态索引与虚拟分轨引擎)
5. [多级存储、混合流媒体与无损切片缓存](#5-多级存储混合流媒体与无损切片缓存)
6. [行业顶级播放体验设计](#6-行业顶级播放体验设计)
7. [曲库体系、行为遥测与汽水式 N 种推荐引擎](#7-曲库体系行为遥测与汽水式-n-种推荐引擎)
8. [跨平台歌单导入与防风控自动缓存](#8-跨平台歌单导入与防风控自动缓存)
9. [LLM 与 RAG 增强架构](#9-llm-与-rag-增强架构)
10. [完整数据模型、目录结构与分阶段路线图](#10-完整数据模型目录结构与分阶段路线图)

---

## 1. 项目愿景与设计原则

XMusic 解决纯本地 B 站音乐播放器在多设备场景下的核心瓶颈：**无法共享曲库、无法深度索引长合集里的具体歌曲、缺乏服务端缓存与响度标准化、无法接入成熟的第三方播放器生态**。

### 核心设计原则

1. **逻辑曲目与物理音源解耦**：一首逻辑歌曲（`Track`）可关联多个物理音源（`TrackSource`），同一源失效时自动容灾回退，跨平台歌单导入也能平滑落地到同一曲库实体。
2. **合集单曲化（虚拟分轨）**：引入物理媒体容器 `MediaAsset` 与逻辑时间段 `Track (start_ms, end_ms)` 两层抽象，让 B 站单 P 长串烧里的每一首歌都拥有独立标题、歌词、收藏、推荐权重与可检索性。
3. **缓存优先与无感回源**：命中本地缓存走 HTTP `206 Partial Content` 毫秒级起播；未命中由 Go 服务端代理回源并支持边播边存、无损切片与固定保护（Pinned 永不淘汰）。
4. **多级存储，按需演进**：默认单容器零配置 SQLite（WAL + FTS5 + 向量索引），面向大曲库、高并发与深度 RAG 可平滑切换至 PostgreSQL 16+（`pgvector` + `pg_trgm`），并支持 L1/L2/L3 三级缓存分层。
5. **可插拔自定义源**：第一步内置 Go 原生高质量 B 站源；同时内置纯 Go 嵌入式 JS 沙箱（`goja`），兼容类 MusicFree 插件协议，零 Node.js 依赖即可通过 JS 插件热扩展新音源。
6. **AI/RAG 可选增强**：所有核心播放、索引、推荐、搜索功能在零 LLM 依赖下完整可用；启用 OpenAI 兼容模型（本地 Ollama/vLLM 或云端 Gemini/DeepSeek/OpenAI）后解锁时间轴抽取、自动打标、自然语言混合检索与消歧。

---

## 2. 整体系统架构

```mermaid
flowchart TB
    subgraph Clients["客户端层"]
        PWA["自研 Web / PWA (桌面+移动端)"]
        OS["OpenSubsonic 生态 (音流 / Symfonium / Feishin / Amperfy / CarPlay)"]
    end

    subgraph Gateway["接入与协议层 (Go HTTP Server)"]
        REST["REST API (/api/v1/*)"]
        SSE["SSE / WebSocket (任务进度与实时状态)"]
        SUB["OpenSubsonic API (/rest/*.view)"]
        STR["统一流媒体网关 (/api/v1/stream/:trackId)"]
    end

    subgraph Domain["核心领域服务层"]
        SRC["音源引擎 (SourceManager + Bilibili Native + Goja JS Sandbox)"]
        IDX["合集索引与时间轴解析器 (Indexer)"]
        CACHE["混合流媒体与切片缓存引擎 (Stream & Cache Engine)"]
        LIB["曲库与歌单管理 (Library)"]
        IMP["歌单导入与智能匹配流水线 (Importer)"]
        REC["行为遥测与汽水式推荐引擎 (Recommender)"]
        AI["可选 AI / RAG 引擎 (AI & Vector Engine)"]
    end

    subgraph Storage["多级存储与缓存层"]
        DB["元数据与检索 (Tier 1: SQLite WAL+FTS5 / Tier 2: PostgreSQL+pgvector+pg_trgm)"]
        L1["L1 内存热缓存 (或可选 Redis: 临时直链 / WBI Key / 热推荐)"]
        L2["L2 SSD 热缓存 (音频 / 切片 .m4a / 响度 / 波形 / 封面)"]
        L3["L3 NAS HDD 冷库 (或 WebDAV / S3: 归档无损与导入歌单)"]
    end

    PWA --> REST
    PWA --> SSE
    PWA --> STR
    OS --> SUB
    OS --> STR

    REST --> LIB
    REST --> IDX
    REST --> IMP
    REST --> REC
    REST --> AI
    REST --> SRC
    SUB --> LIB
    SUB --> REC
    SUB --> STR
    STR --> CACHE
    SSE --> IMP
    SSE --> CACHE

    IDX --> SRC
    IDX --> AI
    IMP --> SRC
    IMP --> CACHE
    IMP --> AI
    REC --> LIB
    REC --> AI
    CACHE --> SRC

    LIB --> DB
    IDX --> DB
    REC --> DB
    AI --> DB
    SRC --> L1
    CACHE --> L1
    CACHE --> L2
    CACHE --> L3
```

### 关键通信链路说明

- **自研 Web/PWA** 使用 REST 管理曲库、合集时间轴微调与插件，使用 SSE 订阅歌单导入与缓存任务进度，使用 `stream` 网关配合 Web Audio API 实现响度均衡与无缝预缓冲。
- **第三方 OpenSubsonic 客户端** 直接挂载 `/rest/*.view` 与 `/api/v1/stream/:id`，无需安装额外插件即可享受合集单曲化、ReplayGain 标签与汽水虚拟电台。
- **内嵌前端交付**：构建产物通过 Go `embed.FS` 打包进单个二进制文件，NAS 用户仅需挂载 `/data`（数据库、插件、配置）和 `/cache`（SSD 热缓存）/`/archive`（HDD 冷库）即可运行。

---

## 3. 自定义音源与插件沙箱设计

### 3.1 Go 核心 `SourceProvider` 接口抽象

所有内置源与动态 JS 插件均适配为统一的 `SourceProvider` 接口，屏蔽不同平台的数据差异：

```go
package source

import "context"

type Capability uint64

const (
    CapSearch           Capability = 1 << iota // 搜索单曲/合集
    CapResolveItem                             // 解析单曲链接/ID
    CapResolveCollection                       // 解析多P/合集/系列/收藏夹
    CapTimelineEvidence                        // 提供章节/简介/热评等时间轴证据
    CapStream                                  // 获取音频流 URL 与请求头
    CapLyrics                                  // 获取歌词或 CC 字幕
    CapAccountAuth                             // 支持扫码/Cookie 鉴权
)

type SourceProvider interface {
    ID() string
    Name() string
    Capabilities() Capability

    Search(ctx context.Context, req SearchRequest) (*SearchResult, error)
    ResolveItem(ctx context.Context, ref SourceRef) (*MediaItem, error)
    ResolveCollection(ctx context.Context, ref SourceRef) (*CollectionBundle, error)
    GetStreamInfo(ctx context.Context, ref SourceRef, opt StreamOption) (*StreamInfo, error)
    GetLyrics(ctx context.Context, ref SourceRef) ([]LyricCandidate, error)
    GetTimelineEvidence(ctx context.Context, ref SourceRef) (*TimelineEvidence, error)
}
```

关键结构体约定：
- `SourceRef`：`{SourceID, ExternalID, SubID, ExtraJSON}`（在 B 站中分别为 `"bilibili"`, `bvid`, `cid`, 分 P/合集上下文）。
- `StreamInfo`：`{URL, BackupURLs, Format, Codec, BitrateKbps, SampleRate, BitDepth, Headers, ExpiresAt, SizeBytes, IsDashAudio}`。
- `TimelineEvidence`：包含官方章节 `ViewPoints`、视频简介 `Description`、置顶/高赞时间轴评论 `TopComments` 及 CC 字幕索引，供合集解析器消费。

### 3.2 可插拔内置扩展驱动（`internal/ext` + `-tags xmusic_ext`）

| 能力模块 | 技术设计 |
| --- | --- |
| **鉴权与会话** | 由外部扩展模块按需实现扫码登录或 Cookie 导入；敏感凭据统一使用服务端主密钥 **AES-256-GCM** 加密落库，核心仓库不含任何第三方平台鉴权实现。 |
| **接口注册与装配** | 公开仓仅保留 `internal/ext` 抽象接口与用户可配置 HTTP 接口（`Lyrics URL` / `Cover URL` / `Catalog URL` / `Charts URL` / `Import URL` / `RefererRules`）；私有扩展仓通过 `-tags xmusic_ext` 在编译期静态注册实现。 |
| **纯音频提取** | 支持通过 `SourceProvider.GetStreamInfo` 返回音频直链、编码格式与请求头；流代理统一执行范围续传与防盗链规则匹配。 |
| **风控防护** | 通用 `source_guard` 令牌桶限速、冷却退避与闲时缓存窗口，熔断状态通过 SSE 与管理 API 对外暴露。 |
| **URL 缓存与防盗链** | 播放直链 TTL 缓存至 L1（提前 5 分钟过期）；回源请求按扩展注册或界面配置的 `RefererRules` 动态注入 `Referer`。 |

### 3.3 动态自定义源：Goja JS 沙箱插件引擎

为实现“用户丢一个 JS 文件即可新增音源”的灵活度，同时保持单二进制零外部运行时部署：

- **执行引擎**：采用纯 Go 嵌入式 ECMAScript 引擎 `github.com/dop251/goja`（零 CGO、无需安装 Node.js 或 Python）。
- **协议兼容层**：提供 **类 MusicFree 插件协议适配层**（兼容 `platform`, `version`, `search`, `getMediaSource`, `getLyric`, `getTopLists`, `importMusicSheet` 等导出方法），并在未来支持 `xmusic-plugin/v1` 扩展字段（如 `resolveCollection` 与 `getTimelineEvidence`）。
- **内置安全垫片（Shims）**：
  - `http` / `axios` 精简实现（受 Go `http.Client` 托管）。
  - `cheerio` / HTML 解析垫片（底层基于 `goquery`）。
  - `crypto`（MD5 / SHA1 / SHA256 / HMAC / Base64 / AES，由 Go `crypto` 提供）。
  - `dayjs` / URL 编解码等常用工具函数。
- **沙箱安全边界**：
  1. **超时控制**：单次 JS 函数调用通过 `context.WithTimeout` + `vm.Interrupt()` 硬限制（默认搜索 10s、流解析 15s）。
  2. **内存与并发隔离**：插件 VM 实例池化复用或按调用隔离，限制最大堆分配与请求体大小（如 8MB），防止死循环或内存泄漏拖垮 NAS。
  3. **SSRF 防护**：自定义 `net.Dialer.Control` 默认拦截插件访问 RFC1918 内网段、Loopback（`127.0.0.0/8`、`::1`）、链路本地与云元数据地址（`169.254.169.254`），仅当管理员在设置中显式配置白名单时放行。
  4. **热加载机制**：监听 `/data/plugins/*.js`（或通过 Web UI 粘贴 URL / 上传文件安装），自动计算 SHA-256 指纹、校验元信息、记录至 `source_plugins` 表并热替换注册表。

### 3.4 多源绑定与自动容灾（Failover）

- 一首逻辑 `Track` 通过 `track_sources` 关联 1..N 个音源，维护字段：`priority`（用户/系统优先级）、`quality_score`（音质分）、`health_score`（成功率滑动窗口评分）、`fail_count`、`last_error`、`last_checked_at`。
- 流解析顺序：`本地可用缓存` → `最高健康度在线源` → `次优备用源`。
- 某音源连续失败（如稿件删除 `-404` / 版权下架 `62002`）自动降低 `health_score` 并在后台发起“延迟重匹配任务”尝试补充新音源，保障歌单长期可听。

---

## 4. 合集全形态索引与虚拟分轨引擎

B 站音乐资源的一大痛点是大量优质曲目藏在**多 P 搬运、UGC 合集、甚至 2 小时单 P 串烧**中。XMusic 通过 `MediaAsset`（物理音视频）与 `Track`（逻辑曲目 + 时间切片）分离模型解决这一问题。

### 4.1 覆盖的 4 种 B 站资源形态

| 形态 | 识别方式 | 映射模型 |
| --- | --- | --- |
| **单曲视频** | 单 P，时长通常 < 10min | 1 `MediaAsset` → 1 `Track`（`start_ms=0, end_ms=duration_ms`） |
| **多 P 视频（`pagelist`）** | `pages.length > 1` | 1 `Collection` → N `MediaAsset`（每 P 独立 `cid`）→ N `Track` |
| **UGC 合集 / 系列 / 收藏夹** | `season_id` / `series_id` / `media_id` | 1 `Collection` → N `MediaAsset` → N `Track`（支持增量同步新增稿件） |
| **单 P 超长串烧 / 歌单合集** | 单 P 且时长 ≥ 10min，或命中时间轴关键词 | 1 `MediaAsset` → M 虚拟 `Track`（共享同一 `asset_id`，各自拥有精确 `[start_ms, end_ms]`） |

### 4.2 单 P 串烧四级时间轴解析流水线

```mermaid
flowchart LR
    A["单 P 合集视频 / MediaAsset"] --> S1["Level 1: 官方章节 (view_points, 置信度 0.98)"]
    S1 -->|无章节| S2["Level 2: 视频简介正则解析 (置信度 0.85)"]
    S2 -->|未命中或条数过少| S3["Level 3: 置顶/高赞时间轴评论挖掘 (置信度 0.78)"]
    S3 -->|杂乱文本/未命中| S4["Level 4: 可选 LLM 结构化抽取 (置信度 0.70)"]
    S1 --> V["单调递增与时长越界校验 + 歌手/歌名清洗"]
    S2 --> V
    S3 --> V
    S4 --> V
    V --> M["生成虚拟 Track (start_ms, end_ms) + 写入 FTS 索引"]
    M --> UI["Web UI 波形微调面板 (手动锁定 is_manual_locked=true 防覆盖)"]
```

#### 解析与校验细节
1. **Level 1 官方章节**：直接读取 B 站播放器 `view_points`（`from`, `to`, `content`），跳过“片头/结语/废话”等非歌曲标记（或标记为 `skip_segment`）。
2. **Level 2 简介正则解析**：
   - 支持时间格式：`01:23`、`1:02:30`、`00:00-03:45`、`[04:12]`、`（12:30）`。
   - 支持常见分隔：`序号. 时间 歌手 - 歌名`、`时间 | 歌名 / 歌手`、`P1 歌名 00:00`。
   - 自动清理修饰符（如 `【Hi-Res】`、`「无损」`、`4K`、`Lyrics`）。
3. **Level 3 评论区挖掘**：拉取置顶评论 + 热评前 30 条，筛选包含 ≥ 3 个时间戳且**严格单调递增**、末段时间戳不超过视频总时长 105% 的候选评论，综合赞数、UP 主回复、条数密度打分选出最佳列表。
4. **Level 4 可选 LLM 抽取**：当规则解析失败或置信度低时，将简介 + 候选评论 + 字幕片段送入 LLM，要求输出严格 JSON Schema（`[{start_ms, end_ms, title, artist, confidence}]`），仍需经过单调性与时长校验。
5. **人工锁定保护**：用户在 Web UI 波形时间轴面板修改起止点或修正歌名后，将 `is_manual_locked` 置为 `true`，后续定时重新索引**永不覆盖人工修正结果**。

### 4.3 全文检索设计（秒级定位合集歌曲）

- **Tier 1（SQLite）**：维护 `tracks_fts` 虚拟表（FTS5），索引 `title`, `artist`, `album`, `collection_title`, `source_title`, `tags_text`。针对中文检索无空格问题，采用 `trigram` tokenizer（或混合应用层双字切分）确保“晴天”“周杰伦”“深夜日系”均可精确召回。
- **Tier 2（PostgreSQL）**：采用 `pg_trgm` GIN 索引配合 `tsvector` 复合索引。
- **检索展示结果**：若命中虚拟分轨，API 直接返回所属合集信息与时间偏移（例如：`出自合集「2025 华语怀旧精选 30 首」 · 42:15 - 46:08`），点击即可直达该位置起播。

---

## 5. 多级存储、混合流媒体与无损切片缓存

### 5.1 多级数据库方案（Repository 抽象 + 统一迁移）

通过 Go `internal/repo` 定义统一接口，支持配置项 `db.driver = sqlite | postgres` 平滑切换，并提供 `xmusic db migrate` 与 `xmusic db export/import` 跨引擎迁移工具：

| 档位 | 数据库引擎 | 检索与向量能力 | 适用场景 |
| --- | --- | --- | --- |
| **Tier 1（默认）** | **SQLite**（纯 Go **`modernc.org/sqlite`**，`CGO_ENABLED=0`，无 CGO 依赖；开启 `WAL`、`busy_timeout=5000`、`foreign_keys=ON`） | FTS5 全文检索 + 独立向量存储适配（单容器轻量模式采用纯 Go 嵌入式向量库如 `chromem-go`/内存 HNSW，进阶模式对接外部专用向量库 Qdrant 或 PostgreSQL `pgvector`） | NAS 单容器部署、零外部依赖、交叉编译极简、单文件快照备份、曲库 < 10 万首 |
| **Tier 2（进阶）** | **PostgreSQL 16+** | `pg_trgm` 模糊检索 + `tsvector` + 原生 **`pgvector` HNSW** 向量索引 | Docker Compose 部署、多用户高并发、大规模 LLM/RAG 知识库（10 万+ 曲目） |

### 5.2 三级缓存分层（L1 / L2 / L3）

| 层级 | 存储介质 | 存放内容 | 淘汰与保护策略 |
| --- | --- | --- | --- |
| **L1 内存层** | 进程内 LRU（多实例可接可选 Redis） | B 站播放直链（TTL）、WBI Key、插件配置、推荐候选池、热点歌词 | 按 TTL 与最大内存条目自动淘汰 |
| **L2 热缓存层** | NAS SSD 路径（`/cache`） | 近期播放的整曲/切片 `.m4a`/`.flac`、临时边播边存文件、响度 JSON、波形峰值、封面缩略图（256px/512px/原图） | 配额上限（如 20GB / 100GB）+ LRU/LFU 自动淘汰；**`is_pinned = true`（收藏/指定缓存歌单）永不淘汰** |
| **L3 冷归档层** | NAS HDD 路径（`/archive`）或可选 WebDAV / S3 兼容存储 | 跨平台导入歌单永久归档音频、手动“永久缓存”的整张合集与高码率 Hi-Res 文件 | 仅按人工操作或归档策略管理；回读时可按需回填 L2 |

### 5.3 双模式播放与流代理状态机

```mermaid
sequenceDiagram
    participant C as 客户端 (PWA / OpenSubsonic)
    participant G as 流媒体网关 (/api/v1/stream/:trackId)
    participant L2 as L2/L3 本地缓存
    participant FF as ffmpeg (无损切片 -c copy)
    participant SRC as 上游源 (Bilibili DASH)

    C->>G: GET /stream/:id (Range: bytes=0-...)
    G->>L2: 查询该 Track 是否存在独立切片缓存?
    alt 命中独立单曲缓存
        L2-->>G: 返回本地文件路径
        G-->>C: HTTP 206 Partial Content (秒播)
    else 命中所属合集完整 MediaAsset 缓存
        G->>FF: 零重编码切片 (-ss start -to end -c copy -movflags +faststart)
        FF-->>L2: 写入独立单曲 .m4a (原子 rename)
        G-->>C: HTTP 206 Partial Content (毫秒级完成)
    else 未命中任何本地缓存 (在线回源模式)
        G->>SRC: 解析并拉取 DASH 纯音频流 (注入 Referer/Cookie)
        SRC-->>G: 返回音频字节流
        alt 策略 = cache_on_play (边播边存)
            G-->>C: 透明流式透传 (Range/Chunked)
            G->>L2: Tee Stream 异步写入 .part -> 校验完成原子 rename
        else 策略 = direct_only 或 cache_pinned_only
            G-->>C: 纯代理透传，不落盘
        end
    end
```

#### 关键工程细节
- **三档缓存策略**（支持全局默认 + 单歌单/单合集覆盖）：
  - `cache_on_play`（默认）：边播边存，完整播完自动落盘，下次秒播。
  - `cache_pinned_only`：仅缓存收藏、手动下载或导入歌单的歌曲，其余全部直连透传，严控磁盘占用。
  - `direct_only`：纯代理回源，不写入任何音频缓存。
- **可选“客户端直连”开关**：在局域网或移动端流量节省场景下，允许自研 Web/App 请求签名后的直链（若当前源无需服务端注入受限 Cookie 或支持带参数直连）。由于 B 站防盗链与浏览器跨域限制，默认推荐**服务端透明代理**。
- **虚拟分轨对 OpenSubsonic 的透明兼容**：
  - 自研 Web/PWA：若整合集未缓存，可直接按 `start_ms`/`end_ms` 对在线流进行精准 seek 播放，减少服务端 CPU 开销。
  - 第三方 OpenSubsonic 客户端（音流/Symfonium/CarPlay）：无法理解“一个 URL 只播其中一段”，因此网关自动调用 `ffmpeg -ss <start> -to <end> -i <url/file> -c copy -f mp4 -movflags frag_keyframe+empty_moov pipe:1` 流式无损输出，让第三方播放器将其视为原生独立单曲无缝播放。
- **原子写入与防并发重复拉取**：缓存文件先写入 `<hash>.part`，校验大小与 `moov` 完整性后原子 `os.Rename`；使用 `singleflight` 确保同一时间多个客户端请求同一未缓存歌曲时只向 B 站拉取一次。

---

## 6. 行业顶级播放体验设计

### 6.1 音频引擎核心能力

| 体验特性 | 解决方案 |
| --- | --- |
| **响度均衡（EBU R128 / ReplayGain）** | 解决 B 站不同 UP 主投稿音量差异巨大的最大痛点。文件缓存落盘后，后台异步执行 `ffmpeg -af ebur128=framelog=verbose -f null -` 提取 `loudness_lufs`、`true_peak_db`、`replaygain_track_db`（基准 `-14 LUFS`）。自研 Web/PWA 通过 Web Audio API `GainNode` 进行平滑增益与防削波限幅（Limiter）；OpenSubsonic 响应透传标准 ReplayGain 元数据。 |
| **Gapless 无缝切歌** | 双音频管线（Dual Audio/Buffer）设计：当前曲目结束前 15 秒，播放器提前预解析下一曲流地址并预拉取首包缓冲，实现切歌首帧延迟 **< 150ms**、无卡顿空白。 |
| **智能 Crossfade** | 支持 0–8 秒可调淡入淡出。当检测到下一曲与当前曲属于**同一合集/专辑且序号连续**时（如 Live 演唱会或连续串烧），自动关闭 Crossfade 保持原始衔接感。 |
| **波形进度条** | 音频落盘后异步生成 120 点轻量归一化峰值数组（JSON 存入 `media_assets`），拖动进度条即时预览。 |
| **音质自适应** | 移动端蜂窝网络下支持自动选择省流档（64K/132K 或服务端可选 Opus 转码），Wi-Fi 与桌面端优先 Hi-Res / 192K。 |

### 6.2 歌词与视听交互

- **多源歌词聚合管道**：`本地手工上传/校准` → `B 站 CC 字幕转换` → `LRCLIB` → `网易云/QQ 音乐接口回退`（通过插件或内置歌词提供者）。
- **歌词格式支持**：逐行 LRC、逐字 YRC/QRC/ELRC、双语翻译与罗马音切换；支持单曲级 `offset_ms` 毫秒微调（专门解决搬运视频片头长度不一导致的歌词快慢偏移）。
- **沉浸式视觉与系统集成**：
  - 基于封面主色提取的流体渐变背景（Canvas/CSS 动态模糊，低 GPU 消耗）。
  - 完整接入 **MediaSession API**（系统锁屏封面、进度条拖拽、耳机/车载蓝牙上一曲下一曲线控）。
  - 桌面端 PWA 支持全局键盘快捷键（空格播停、方向键快进快退/音量、`L` 收藏、`N` 切歌）。

### 6.3 OpenSubsonic 协议兼容矩阵

路径前缀：`/rest/*.view`（兼容 Token+Salt 与明文/Hex 密码认证，返回 JSON/XML 双格式）。

- **系统与发现**：`ping`、`getLicense`、`getMusicFolders`、`getIndexes`、`getGenres`
- **曲库与专辑**：`getAlbumList2`、`getAlbum`（映射合集/专辑）、`getSong`、`getArtists`、`getArtist`
- **歌单与搜索**：`getPlaylists`、`getPlaylist`、`createPlaylist`、`updatePlaylist`、`deletePlaylist`、`search3`
- **流媒体与元数据**：`stream`（支持 Range 与 `maxBitRate`）、`download`、`getCoverArt`（支持 `size` 参数动态缩放并缓存）、`getLyrics`、`getLyricsBySongId`
- **互动与推荐**：`star`/`unstar`（同步收藏）、`setRating`、`scrobble`（同步 `play_events` 驱动汽水推荐）、`getRandomSongs`、`getSimilarSongs2`、`getStarred2`
- **汽水模式映射**：将“私人漫游 / 熟悉模式 / 探索模式 / 深夜电台”暴露为只读动态虚拟歌单，让音流/Symfonium 用户也能一键开启。

---

## 7. 曲库体系、行为遥测与汽水式 N 种推荐引擎

### 7.1 分类、Tag、收藏与智能歌单

- **结构化多维维度**：`genre`（曲风）、`mood`（情绪）、`scene`（场景）、`language`（语种）、`era`（年代）。
- **自由多对多 Tag 系统**：每条关联 `track_tags` 记录 `source`（`user` 人工 / `source` 原站 / `llm` AI 抽取 / `audio` 声学分析）与 `weight`（0–1 置信权重），人工标签优先级高于自动标签。
- **用户状态（`user_track_states`）**：收藏星标（`is_starred`）、拉黑屏蔽（`is_disliked`）、1–5 星评分、播放次数、跳过次数、累计收听时长与时间衰减亲和度 `affinity_score`。
- **智能歌单（Smart Playlists）**：通过声明式 JSON 规则动态生成曲单，示例：
  ```json
  {
    "match": "all",
    "rules": [
      { "field": "tag", "op": "in", "value": ["日系", "爵士"] },
      { "field": "is_starred", "op": "eq", "value": true },
      { "field": "is_disliked", "op": "eq", "value": false },
      { "field": "last_played_days", "op": "gte", "value": 7 }
    ],
    "sort": "affinity_score DESC",
    "limit": 50
  }
  ```

### 7.2 行为遥测与实时亲和度更新

每次播放（含自研端与 OpenSubsonic `scrobble`）上报 `play_events`，核心字段包括：
- `played_ms`、`completion_ratio`（播放完成度）
- `end_reason`：
  - `completed`（完播：强正反馈）
  - `repeat`（单曲循环：极强正反馈）
  - `early_skip`（前 15 秒切歌：**强负反馈**）
  - `mid_skip`（中途切歌：弱负反馈）
  - `pause_exit`（中性退出）
- `hour_of_day` / `weekday`（时段偏好建模，如深夜常听纯音乐/Lo-Fi）
- `mode_context`（来自哪个推荐模式，用于离线评估各模式效果）

### 7.3 汽水式推荐管道与 N 种模式

```
多路召回 (协同/标签/相似向量/收藏回流/冷门挖掘)
    → 特征打分 (亲和度 + 时段匹配 + 模式权重 + 新鲜度 - 近期曝光衰减)
    → MMR 最大边际相关性打散 (防止同一曲风/同一专辑连播)
    → 业务护栏 (过滤拉黑、同歌手间隔 ≥ 3 首、24h 不重复除非熟悉模式)
    → 滚动缓冲队列 (每次下发 20 首，边听边动态重排后续曲目)
```

内置 **6 种核心模式**（支持用户自定义模式参数预设）：

| 模式名称 | 召回与权重偏向 | 典型体验 |
| --- | --- | --- |
| **私人漫游（默认）** | 50% 熟悉高亲和 + 35% 同曲风扩展 + 15% 跨界探索 | 平衡耐听与新鲜感 |
| **熟悉模式** | 85% 收藏 / 高完播率 / 历史高亲和 + 15% 久未听老歌回流 | 闭眼听全是喜欢的 |
| **探索发现** | 低播放次数 / 新入库 / 未听过的合集虚拟分轨 / 向量邻近冷门曲 | 主动挖宝，避免信息茧房 |
| **场景 / 情绪频道** | 按 `scene`/`mood` Tag + 当前时段过滤（深夜、专注、运动、通勤、怀旧、BGM） | 匹配当下状态 |
| **单曲相似漫游** | 以种子歌曲的 Tag 重叠 + 同合集共现 + Embedding 余弦相似度召回 | 喜欢一首歌就无限延展 |
| **AI 心情电台（Phase 4）** | 自然语言描述（如“适合周五晚开车吹风的复古 City Pop”）驱动混合检索 | 一句话生成专属电台 |

---

## 8. 跨平台歌单导入与防风控自动缓存

### 8.1 多源歌单导入适配器

通过统一的 `PlaylistImporter` 接口解析外部歌单，转换为标准待匹配清单 `[{title, artists, album, duration_ms, external_id, order_index}]`：
- **国内平台**：网易云音乐（歌单链接/ID）、QQ 音乐（歌单链接/ID）、酷狗/酷我（歌单解析或分享码）。
- **国际与通用格式**：Spotify / Apple Music（CSV 导出、链接）、标准 `.m3u` / `.m3u8` / JSON（兼容 `bili-music` 导出格式）。
- **站内导入**：B 站收藏夹、UGC 合集/系列、UP 主投稿列表（**直接建库免模糊匹配**，效率最高）。
- **纯文本粘贴**：支持每行 `歌名 - 歌手` 或 `歌手 - 歌名` 批量粘贴。

### 8.2 多因子匹配打分算法（0–100 分）

外部平台歌曲在 B 站（或自定义 JS 插件源）搜索时，返回候选列表 Top-10，按以下公式综合打分：

$$Score = 35 \cdot S_{title} + 20 \cdot S_{artist} + 20 \cdot S_{duration} + 15 \cdot S_{version} + 10 \cdot S_{quality}$$

| 维度 | 权重 | 评分规则 |
| --- | --- | --- |
| **标题相似度** ($S_{title}$) | 35% | 归一化（转小写、去括号后缀、繁简统一）后计算 Levenshtein + Token Jaccard 相似度 |
| **歌手匹配** ($S_{artist}$) | 20% | 检查标题/UP 主/简介中是否包含主歌手或合唱歌手名 |
| **时长偏差惩罚** ($S_{duration}$) | 20% | `|Δt| ≤ 3s` 满分；`≤ 10s` 0.7 分；`≤ 30s` 0.3 分；`> 30s` 0 分（**精准剔除 10 小时鬼畜循环、30 秒片段与串烧合集**） |
| **版本偏好** ($S_{version}$) | 15% | 命中 `官方/MV/原版/Hi-Res/无损/FLAC` 加分；未显式要求时命中 `鬼畜/伴奏/消音/8D/慢放/翻唱/Remix` 明显降权 |
| **热度与音质** ($S_{quality}$) | 10% | 综合播放量对数归一化、认证音乐人 UP 主与预估码率 |

### 8.3 分级流转与人工核对队列

- **`Score ≥ 80`（高置信度）**：自动绑定最佳音源并加入歌单；若开启自动缓存，推送至后台防风控缓存队列。
- **`55 ≤ Score < 80`（待核对）**：标记为 `review`，在 Web UI 集中展示 Top-5 候选（支持**一键试听前 15 秒** + 一键确认/切换源）。Phase 4 可选调用 LLM 对此区间进行二次语义消歧。
- **`Score < 55`（未匹配）**：标记为 `unmatched`，支持用户修改搜索词重试、切换 JS 插件源或粘贴指定 BV 号。

### 8.4 防风控缓存调度器

批量缓存整张数百首的大歌单极易触发 B 站风控，调度器内置多重保护：
- **并发与限速**：默认并发 `1`（最大可设 `2`），每首完成后强制随机冷却 `2–8 秒`。
- **闲时窗口**：支持配置仅在指定时段（例如 `01:00–07:00`）执行批量缓存队列。
- **失败退避与断点续传**：任务状态持久化于 `cache_jobs` 表，重启 NAS 自动恢复；遇到 `-412`/`429` 自动暂停全局批量队列并发送通知，防止封禁风险。
- **去重复用**：若某首歌已存在于本地 L2/L3 缓存，直接复用引用计数，零重复下载。

---

## 9. LLM 与 RAG 增强架构

AI 能力作为完全解耦的增强层（`internal/ai`），配置项默认关闭，**不影响核心音乐服务运行**。

### 9.1 Provider 无关抽象

支持任意 **OpenAI 兼容接口**，用户可按成本与隐私自由组合：
- **本地/局域网私有部署**：Ollama / vLLM / LM Studio（如 `qwen2.5` + `bge-m3`）。
- **云端高性价比 API**：Gemini / DeepSeek / OpenAI 等。
- 分别独立配置 `chat`（推理抽取）与 `embedding`（向量化）模型与速率限制。

### 9.2 向量索引抽象（`VectorStore`）

```go
type VectorStore interface {
    Upsert(ctx context.Context, items []EmbeddingItem) error
    Search(ctx context.Context, queryVec []float32, filter VectorFilter, topK int) ([]VectorHit, error)
    Delete(ctx context.Context, trackIDs []string) error
}
```
- **Tier 1（无 CGO 单容器）**：不使用 CGO 扩展（如 `sqlite-vec`）；向量以紧凑 `float32` BLOB 存入 `track_embeddings` 表作为持久化源，检索层通过纯 Go 嵌入式向量库（如 `chromem-go` / 内存 HNSW）或独立外部向量库（**Qdrant**）提供高性能近似最近邻检索。
- **Tier 2（PostgreSQL 进阶）**：直接使用原生 `pgvector` HNSW 索引与元数据过滤联合查询，或同样对接 Qdrant。

### 9.3 四大核心落地场景

1. **杂乱合集时间轴结构化抽取**：针对正则与评论规则失败的长视频，结合简介、评论与字幕片段，让 LLM 抽取准确的分轨歌单 JSON。
2. **B 站非标曲目自动打标与语义摘要**：为每首曲目生成结构化标签（曲风/情绪/场景/语种/乐器）和一段 50–120 字的语义描述文本，拼接歌词摘要后做 Embedding，解决“B 站投稿标题写得很抽象导致搜不到”的问题。
3. **自然语言 RAG 搜歌与智能歌单**：
   - 采用 **混合检索（Hybrid Search）**：`FTS BM25` + `Vector 余弦相似度` 经 **RRF（Reciprocal Rank Fusion）** 融合排序，叠加 SQL 结构化过滤（收藏状态、时长、语种等）。
   - 示例查询：“*找我收藏里适合下雨天写代码的日系爵士，不要太吵*” → LLM 提取硬过滤条件（`is_starred=true`, `language=ja`）+ 生成语义向量检索 → 返回匹配曲目并支持一键存为歌单。
4. **歌单导入语义消歧**：对 `55–79` 分低置信度候选（如中英文译名混用、Live/Remaster 别名差异），由 LLM 辅助判断是否为同一首歌曲，大幅减少人工核对量。

---

## 10. 完整数据模型、目录结构与分阶段路线图

### 10.1 核心实体关系图（ER Diagram）

```mermaid
erDiagram
    users ||--o{ playlists : owns
    users ||--o{ user_track_states : rates
    users ||--o{ play_events : logs
    users ||--o{ import_jobs : starts
    source_plugins ||--o{ source_accounts : configures
    source_plugins ||--o{ track_sources : serves
    collections ||--o{ media_assets : contains
    media_assets ||--o{ tracks : slices_into
    tracks ||--o{ track_sources : binds
    tracks ||--o{ lyrics : has
    tracks ||--o{ track_tags : tagged
    tags ||--o{ track_tags : links
    playlists ||--o{ playlist_tracks : includes
    tracks ||--o{ playlist_tracks : placed_in
    tracks ||--o{ user_track_states : tracked_by
    tracks ||--o{ play_events : played_in
    tracks ||--o| track_embeddings : embedded_as
    import_jobs ||--o{ import_items : contains
    tracks ||--o{ cache_jobs : caches
```

### 10.2 核心表结构规范（18 张表）

> **SQLite / PostgreSQL 双端兼容约定**：
> - 主键统一使用应用层生成的 **ULID / UUIDv7（`TEXT`）**，便于有序索引与跨库迁移。
> - 时间戳统一使用 UTC ISO8601 `TEXT` 或 Unix 毫秒 `INTEGER`（推荐统一 `INTEGER` Unix ms 减少解析差异与方言分歧）。
> - JSON 字段在 SQLite 使用 `TEXT`，PostgreSQL 迁移脚本映射为 `JSONB`。
> - 向量字段在 SQLite 使用 `BLOB`（Little-Endian float32），PostgreSQL 映射为 `vector(dim)`。

| # | 表名 | 关键字段 | 主键 / 关键索引与说明 |
| --- | --- | --- | --- |
| 1 | `users` | `id`, `username`, `password_hash`, `subsonic_token_salt`, `role`, `prefs_json`, `created_at` | `PK(id)`, `UNIQUE(username)`；支持多用户共享同一台 NAS |
| 2 | `source_plugins` | `id`, `name`, `kind` (`native`/`js`), `version`, `enabled`, `file_path`, `sha256`, `config_json`, `capabilities`, `updated_at` | `PK(id)`；记录内置 B 站源与所有动态 JS 插件元信息 |
| 3 | `source_accounts` | `id`, `user_id`, `source_id`, `label`, `credentials_enc` (AES-256-GCM), `is_default`, `status`, `expires_at`, `updated_at` | `PK(id)`, `IDX(source_id, user_id)`；加密存储 B 站 Cookie/Refresh Token |
| 4 | `collections` | `id`, `source_id`, `external_id`, `kind` (`multi_p`/`season`/`series`/`fav`/`compilation`/`album`), `title`, `cover_url`, `description`, `uploader_name`, `uploader_id`, `track_count`, `sync_enabled`, `last_synced_at` | `PK(id)`, `UNIQUE(source_id, external_id)` |
| 5 | `media_assets` | `id`, `collection_id`, `source_id`, `external_id` (`bvid`), `sub_id` (`cid`), `title`, `duration_ms`, `cover_url`, `description`, `parse_method` (`single`/`view_points`/`desc`/`comment`/`llm`/`manual`), `parse_confidence`, `raw_evidence_json`, `cache_tier` (`none`/`l2`/`l3`), `cache_path`, `cache_size_bytes`, `waveform_json`, `last_accessed_at` | `PK(id)`, `UNIQUE(source_id, external_id, sub_id)`；代表物理音视频容器 |
| 6 | `tracks` | `id`, `asset_id`, `collection_id`, `track_no`, `title`, `artist`, `album`, `duration_ms`, `start_ms`, `end_ms`, `is_virtual_slice`, `is_manual_locked`, `genre`, `mood`, `scene`, `language`, `era`, `loudness_lufs`, `true_peak_db`, `replaygain_db`, `slice_cache_tier`, `slice_cache_path`, `slice_size_bytes`, `is_pinned`, `cover_url`, `summary_text`, `created_at`, `updated_at` | `PK(id)`, `IDX(asset_id, start_ms)`, `IDX(collection_id, track_no)`, `IDX(is_pinned)`；逻辑单曲实体，与 `tracks_fts` 同步 |
| 7 | `track_sources` | `id`, `track_id`, `source_id`, `external_id`, `sub_id`, `source_title`, `source_duration_ms`, `extra_json`, `priority`, `quality_score`, `health_score`, `fail_count`, `last_error`, `last_checked_at` | `PK(id)`, `IDX(track_id, priority DESC, health_score DESC)`；多源绑定与容灾核心表 |
| 8 | `lyrics` | `id`, `track_id`, `provider`, `format` (`lrc`/`yrc`/`qrc`/`elrc`/`txt`), `content`, `translation`, `romaji`, `offset_ms`, `is_selected`, `updated_at` | `PK(id)`, `IDX(track_id, is_selected)` |
| 9 | `tags` | `id`, `name`, `category` (`genre`/`mood`/`scene`/`language`/`era`/`custom`), `color` | `PK(id)`, `UNIQUE(name, category)` |
| 10 | `track_tags` | `track_id`, `tag_id`, `source` (`user`/`source`/`llm`/`audio`), `weight`, `created_at` | `PK(track_id, tag_id, source)`, `IDX(tag_id)` |
| 11 | `playlists` | `id`, `user_id`, `name`, `description`, `cover_url`, `kind` (`normal`/`smart`/`imported`/`system_mode`), `smart_rules_json`, `cache_policy` (`inherit`/`cache_on_play`/`cache_pinned_only`/`direct_only`), `is_pinned`, `source_origin`, `track_count`, `created_at`, `updated_at` | `PK(id)`, `IDX(user_id, kind)` |
| 12 | `playlist_tracks` | `playlist_id`, `track_id`, `position`, `added_at` | `PK(playlist_id, track_id)`, `IDX(playlist_id, position)` |
| 13 | `user_track_states` | `user_id`, `track_id`, `is_starred`, `is_disliked`, `rating` (0–5), `play_count`, `skip_count`, `total_played_ms`, `affinity_score`, `last_played_at`, `updated_at` | `PK(user_id, track_id)`, `IDX(user_id, is_starred)`, `IDX(user_id, affinity_score DESC)` |
| 14 | `play_events` | `id`, `user_id`, `track_id`, `started_at`, `played_ms`, `completion_ratio`, `end_reason` (`completed`/`repeat`/`early_skip`/`mid_skip`/`pause_exit`), `mode_context`, `hour_of_day`, `weekday`, `client_type` | `PK(id)`, `IDX(user_id, started_at DESC)`, `IDX(track_id, started_at DESC)` |
| 15 | `import_jobs` | `id`, `user_id`, `platform`, `source_url_or_name`, `target_playlist_id`, `auto_cache`, `status` (`pending`/`parsing`/`matching`/`caching`/`done`/`failed`), `total_count`, `matched_count`, `review_count`, `unmatched_count`, `error_msg`, `created_at`, `finished_at` | `PK(id)`, `IDX(user_id, created_at DESC)` |
| 16 | `import_items` | `id`, `job_id`, `order_index`, `raw_title`, `raw_artist`, `raw_album`, `raw_duration_ms`, `status` (`pending`/`auto_matched`/`review`/`manual_matched`/`unmatched`/`skipped`), `best_score`, `selected_track_id`, `candidates_json` (Top-5 候选), `updated_at` | `PK(id)`, `IDX(job_id, status)` |
| 17 | `cache_jobs` | `id`, `asset_id`, `track_id`, `target_tier` (`l2`/`l3`), `priority`, `quality_pref`, `status` (`queued`/`running`/`paused`/`done`/`failed`), `progress_pct`, `attempts`, `next_retry_at`, `last_error`, `created_at`, `updated_at` | `PK(id)`, `IDX(status, priority DESC, next_retry_at)` |
| 18 | `track_embeddings` | `track_id`, `model_name`, `dim`, `text_hash`, `vector` (`BLOB`/`vector`), `updated_at` | `PK(track_id, model_name)`；文本变更时通过 `text_hash` 增量重算向量 |

### 10.3 代码仓库目录结构（Go + Web Monorepo）

```text
xmusic/
├── cmd/
│   └── xmusic/
│       └── main.go                  # CLI 入口 (serve / migrate / export / import)
├── internal/
│   ├── config/                      # 配置加载 (YAML + 环境变量)
│   ├── domain/                      # 核心实体结构体与业务错误码
│   ├── repo/                        # Repository 接口定义
│   │   ├── sqlite/                  # SQLite + FTS5 + 迁移脚本实现
│   │   └── postgres/                # PostgreSQL + pgvector + pg_trgm 实现
│   ├── source/                      # 音源引擎
│   │   ├── registry.go              # SourceManager 与容灾调度
│   │   ├── bilibili/                # B 站原生驱动 (扫码/WBI/DASH/评论/风控)
│   │   └── jsplugin/                # Goja 沙箱引擎 + MusicFree 协议适配 + SSRF 防护
│   ├── indexer/                     # 合集解析与四级时间轴提取流水线
│   ├── stream/                      # 流媒体网关、Range 代理、ffmpeg 无损切片、响度/波形任务
│   ├── cache/                       # L1/L2/L3 缓存分层、配额淘汰、防风控后台队列
│   ├── library/                     # 曲库、歌单、智能歌单规则引擎、Tag、歌词聚合
│   ├── importer/                    # 跨平台歌单导入器与多因子打分引擎
│   ├── recommender/                 # 行为遥测、亲和度计算与汽水式 N 种模式推荐
│   ├── ai/                          # OpenAI 兼容客户端、Embedding、VectorStore、RAG 混合检索
│   ├── api/
│   │   ├── rest/                    # /api/v1/* + SSE 进度推送 + 鉴权中间件
│   │   └── subsonic/                # OpenSubsonic /rest/*.view 兼容层
│   └── pkg/                         # 加密、限速、ULID、日志、HTTP SSRF 安全拨号器
├── web/                             # React + TypeScript + Vite + Tailwind PWA 前端
│   ├── src/
│   │   ├── audio/                   # Web Audio API (ReplayGain/Gapless/Crossfade/MediaSession)
│   │   ├── pages/                   # 漫游 / 曲库 / 合集详情与时间轴微调 / 导入核对 / 插件 / 设置
│   │   └── components/              # 播放器底栏、全屏歌词、动态背景、波形条
│   └── embed.go                     # go:embed dist 打包进 Go 二进制
├── deploy/
│   ├── Dockerfile                   # 多阶段构建 (含静态 ffmpeg，轻量 Alpine)
│   ├── docker-compose.yml           # 单容器 SQLite 默认版
│   └── docker-compose.pg.yml        # PostgreSQL + pgvector 进阶版
└── docs/
    └── architecture.md              # 本文档
```

### 10.4 分阶段实施路线图

| 阶段 | 核心交付范围 | 验收标准（DoD） |
| --- | --- | --- |
| **Phase 1：MVP 闭环** | Go 工程骨架、Tier 1 SQLite + FTS5 迁移、B 站原生源（扫码登录/WBI/DASH 纯音频）、合集解析 L1–L3 + 虚拟分轨、L2 缓存与双模式流代理 + `ffmpeg` 无损切片、基础 React/PWA 播放器（播放队列/搜歌/定位合集时间点/收藏/基础歌单） | Docker 单容器启动；输入 B 站多 P 与单 P 串烧链接能自动索引出单曲；搜歌名可直达合集对应秒数起播；缓存命中秒播、未命中边播边存 |
| **Phase 2：体验升级、插件与生态** | Goja JS 插件沙箱（支持热加载与 SSRF 防护）、多源容灾、EBU R128 响度均衡 + Gapless + Crossfade + 波形进度条、多源歌词与毫秒偏移微调、动态封面与 MediaSession、**OpenSubsonic 完整兼容层**、L3 冷库与配额 LRU 淘汰 | 音流 / Symfonium 能直连曲库并把合集单曲当作独立歌曲无缝播放；不同 UP 主歌曲音量听感一致；放入一个兼容 JS 插件即可搜索播放 |
| **Phase 3：歌单导入与汽水推荐** | 跨平台歌单导入（网易云/QQ/B站收藏夹/M3U/CSV/文本）+ 多因子打分与 UI 核对队列、防风控闲时自动缓存队列、多维 Tag 与智能歌单、行为遥测（完播/早跳/亲和度）+ **汽水式 6 种推荐模式**、Tier 2 PostgreSQL 适配 | 导入 200 首网易云歌单能自动高置信匹配并静默按限速缓存；低置信度可一键试听切换候选；切换“熟悉/探索/深夜”模式推荐结果显著不同 |
| **Phase 4：LLM 与 RAG 智能增强** | OpenAI 兼容 Provider 接入、杂乱合集时间轴 LLM 抽取、自动打标与语义摘要、SQLite/pgvector 混合检索（BM25 + Vector RRF）、自然语言智能歌单与 AI 心情电台、导入低置信候选语义消歧 | 输入自然语言心情描述可召回高度契合的曲库歌曲；无规则时间轴的长串烧经 LLM 抽取后可在 UI 微调并锁定 |

---

## 附录：关键设计风险与缓解措施

| 风险 | 影响 | 缓解设计 |
| --- | --- | --- |
| **B 站风控（`-412`/`429`）** | 批量索引或缓存失败 | 独立账号令牌桶限速、随机抖动、单并发闲时队列、熔断告警与游客降级 |
| **B 站 API / WBI 规则变更** | 解析或取流异常 | B 站驱动高度内聚于 `internal/source/bilibili/`，可独立快速热修；支持 JS 插件应急替代 |
| **单 P 串烧时间轴不准确** | 切歌偏移或漏曲 | 四级解析 + 置信度展示 + Web UI 波形微调 + `is_manual_locked` 锁定保护 + 歌词/播放偏移微调 |
| **恶意或 Bug JS 插件** | 拖垮 NAS 或探测内网 | Goja 超时中断、内存上限、默认拦截内网与云元数据 IP 的 SSRF 拨号器 |
| **NAS 磁盘爆满** | 服务不可用 | L2 SSD 配额上限 + LRU/LFU 自动淘汰 + 仅 Pinned 曲目免淘汰 + `cache_pinned_only` 省空间模式 |
