---
name: xmusic-plugin
description: Author, edit, validate, configure, and smoke-test XMusic runtime JS plugins (goja sandbox) and generic yt-dlp extractor sources via REST API or plugins_dir. Use when asked to add a music source, lyrics provider, cover scraper, chart/catalog fetcher, playlist URL importer, or yt-dlp extractor configuration for XMusic.
---

# XMusic Plugin & Extractor Skill

Use this skill to design, write, install, update, configure, and verify XMusic runtime extensions without recompiling the core Go binary.

Before authoring code, read the full contract reference in [`docs/plugin-development.md`](../../docs/plugin-development.md) if you need edge-case details, and start from [`assets/plugin-template.js`](assets/plugin-template.js).

## 1. Pick the Right Extension Mode

1. **Zero-code generic `yt-dlp` extractor** (`POST /api/v1/admin/extractors`): best when `yt-dlp` natively supports the target site and no custom URL parsing/metadata mapping is required.
2. **Pure-HTTP JS plugin** (`axios` + `crypto-js` + `he`): best for JSON/HTTP APIs (lyrics, covers, charts, discovery catalog, playlist import, public audio APIs). Works on Windows, Linux NAS, and Android local builds (no `yt-dlp` required).
3. **Hybrid JS plugin + `xmusic.extractor`**: best when custom URL matching, playlist/collection normalization, or multi-step logic needs `yt-dlp` for search/resolve/probe. Note: requires `allow_extractor: true` granted by an admin after install.

## 2. Hard Sandbox Rules (Never Violate)

- **CommonJS only**: export an object via `module.exports = { platform, version?, author?, refererRules?, ... }`.
- **No `await` on `axios`**: `axios.get/post/request` execute synchronously in Go and return `{ status, data, headers }`. Do NOT rely on `setTimeout`, Promises with pending async tasks, or Node built-ins (`fs`, `http`, `path`, `child_process`, `Buffer`).
- **Stateless per call**: every invocation runs in a fresh `goja` VM. Do not cache tokens/cookies in module-level variables.
- **Allowed `require()` modules only**: `"axios"`, `"crypto-js"`, `"he"`, `"xmusic"`.
  - `crypto-js`: `MD5`, `SHA1`, `SHA256`, `enc.Base64.{stringify,parse}`.
  - `he`: `decode`.
  - `xmusic.extractor`: `search(prefix, query, count?)`, `resolve(url, { quality?, referer? }?)`, `probe(url, { flatPlaylist?, quality?, referer? }?)`.
- **Strict limits**: max plugin file size `512 KB`; max HTTP response `4 MB`; SSRF protection blocks private/loopback IPs.
- **Keep `platform` stable when editing**: `PUT /api/v1/admin/plugins/{id}` rejects changes that alter the normalized ID (`js-<slug>`).
- **Never hardcode or print secrets**: never embed user cookies in JS files or logs. Configure `cookies_txt` strictly through `POST /api/v1/admin/extractors` (encrypted via AES-256-GCM; automatically inherited in Go by `xmusic.extractor.resolve`/`probe` when `allowed_domains` matches).
- **Public repo hygiene**: never write third-party platform code, domains, real IPs, or personal identifiers into `xmusic-public`. Keep concrete platform plugins outside the public core repo.

## 3. Capability Mapping Cheatsheet

Export only the functions the plugin implements:

| Export | Bit | Return Shape |
| :--- | :---: | :--- |
| `search(query, page, type)` | `1` | `{ isEnd, data: [{ id, title, artist, artwork, duration }] }` (`duration` in **seconds**) |
| `resolveItem(ref)` | `2` | `{ external_id, numeric_id?, title, description?, cover_url?, uploader_name?, uploader_id?, duration_ms?, pages? }` |
| `resolveCollection(ref)` | `4` | `{ external_id, kind, title, cover_url?, description?, uploader_name?, uploader_id?, items: [...] }` |
| `getTimelineEvidence(ref)` | `8` | `{ description?, view_points?: [{ title, start_ms, end_ms }], comments?: [{ content, is_pinned, likes }] }` |
| `getMediaSource(item, quality)` | `16` | `{ url, format?, codec?, bitrate?, headers? }` (`item.id` = external ID, `item.sub_id` = page/sub ID) |
| `getLyric(item)` | `32` | `{ rawLrc, transLrc?, provider?, format? }` or `null` (`item` has `id, title, artist, duration, platform`) |
| `getCover(title, artist)` | `128` | `{ cover_url, source?, score? }` or `null` (must be `http`/`https`) |
| `getCharts()` + `getChartTracks(chartId)` | `256` | Both required. `[{ id, platform?, name, description?, cover_url? }]` and `[{ rank_no?, title, artist, album?, duration_ms?, cover_url?, external_id? }]` |
| `getCatalog(cursor, pageSize)` | `512` | `{ items: [{ source_platform?, external_id?, title, artist, album?, duration_ms?, cover_url?, genre?, mood?, scene?, language?, era?, tags?, popularity? }], next_cursor?, has_more }` |
| `importPlaylist(rawURL)` | `1024` | `{ platform?, external_id?, source_origin?, name, cover_url?, tracks: [{ external_id?, title, artist, album?, duration_ms?, cover_url? }] }` or `null` |
| `matchInput(raw)` | `2048` | `{ external_id, sub_id?, extra? }` or `null` |

Optional property: `refererRules: [{ hostSuffix: "cdn.example.org", referer: "https://media.example.org/" }]` so `/api/v1/proxy/image` injects the required `Referer` header automatically while enabled.

For long compilations (`>= 8 min`), always return `description` and `view_points` in `getTimelineEvidence(ref)` (and lazily fetch top `comments` only when both lack timestamps) so the core slicer can split tracks accurately. For charts/catalog plugins, filter out `< 60s` and `> 600s` entries.

## 4. Install, Edit & Configure Workflow

Check the running server first (`<BASE>` e.g. `http://127.0.0.1:18095`):

1. **Inspect runtime**:
   - `GET <BASE>/api/v1/plugins` → check existing plugins and `plugins_dir`.
   - `GET <BASE>/api/v1/extractors/status` → verify `runner.available` and `runner.js_runtime`.
2. **Authenticate as admin** (use cookie jar, never echo password in final output):
   - `POST <BASE>/api/v1/auth/login` with UTF-8 JSON `{"username":"...","password":"..."}`.
3. **Install or update JS plugin**:
   - New file drop: save `<name>.js` into `plugins_dir`, then `POST <BASE>/api/v1/admin/plugins/reload`.
   - API install: `POST <BASE>/api/v1/plugins` with `{"code":"..."}`.
   - In-place update: `GET <BASE>/api/v1/admin/plugins/{id}/code` → edit → `PUT <BASE>/api/v1/admin/plugins/{id}` with `{"code":"..."}`.
4. **Configure `yt-dlp` extractor source / cookies / proxy** (if needed):
   - `POST <BASE>/api/v1/admin/extractors` with `{ id, name, enabled, search_prefix, allowed_domains, proxy_url, referer, rate_limit_rps, max_concurrency, cookies_txt?, update_cookies? }`.
   - Leave `search_prefix: ""` when the entry only supplies encrypted cookies/proxy/referer for a JS plugin on matching `allowed_domains`.
   - When updating an existing entry without changing cookies, omit `cookies_txt` and set `update_cookies: false`.
   - For JS plugins calling `xmusic.extractor`, grant permission explicitly: `PUT <BASE>/api/v1/admin/plugins/{id}/extractor-perm` with `{"allow":true}`.
5. **Verify UTF-8 requests on Windows PowerShell 5.1**: write JSON payloads to a UTF-8 (no BOM) temp file and send via `curl.exe --data-binary @file` (avoid `Invoke-RestMethod` string bodies with non-ASCII text, which can corrupt titles to `??`).

## 5. Mandatory Smoke-Test Checklist

Verify only the capabilities your plugin implements:

- [ ] `GET /api/v1/plugins` shows `enabled: true` and exact expected `capabilities` bitmask.
- [ ] If using `xmusic.extractor`: verify denial before granting perm, success after granting perm.
- [ ] Search: `GET /api/v1/search/stream?q=<query>` emits a `source` event for `js-<id>` with valid items.
- [ ] Stream: `POST /api/v1/sources/play` + `GET /api/v1/stream/{trackId}` with `Range: bytes=0-4095` returns `206 Partial Content` and playable `Content-Type` (prefer `audio/mp4` for Safari/iOS compatibility).
- [ ] Referer proxy: `GET /api/v1/proxy/image?url=<encoded>` returns `200`.
- [ ] Index / timeline: `POST /api/v1/index` with a single/playlist/compilation URL succeeds.
- [ ] Lyrics / Cover: `POST /api/v1/tracks/{id}/lyrics/fetch` and `POST /api/v1/tracks/{id}/scrape-cover`.
- [ ] Charts / Catalog / Import: `POST /api/v1/charts/refresh`, `POST /api/v1/admin/catalog/sync`, or `POST /api/v1/imports`.
