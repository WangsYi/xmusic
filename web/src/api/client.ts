import { invalidateSWRCache } from '../utils/swrCache';

export interface TrackView {
  id: string;
  asset_id: string;
  collection_id: string;
  track_no: number;
  title: string;
  artist: string;
  album: string;
  duration_ms: number;
  start_ms: number;
  end_ms: number;
  is_virtual_slice: boolean;
  is_manual_locked: boolean;
  genre?: string;
  mood?: string;
  scene?: string;
  language?: string;
  era?: string;
  loudness_lufs?: number;
  true_peak_db?: number;
  replaygain_db?: number;
  slice_cache_tier: string;
  slice_size_bytes: number;
  is_pinned: boolean;
  cover_url: string;
  ai_summary?: string;
  ai_version_tag?: string;
  waveform_json?: string;
  collection_title: string;
  collection_kind: string;
  primary_source_id: string;
  external_id: string;
  sub_id: string;
  cached: boolean;
  asset_cached: boolean;
  is_starred: boolean;
  is_disliked?: boolean;
  rating?: number;
  play_count: number;
  skip_count: number;
  affinity_score: number;
  last_played_at?: number;
  tags?: Tag[];
}

export interface Tag {
  id: string;
  name: string;
  category: string;
  color: string;
  source?: string;
}

export interface SmartRule {
  field: string;
  op: string;
  value: unknown;
}

export interface SmartPlaylistRules {
  match: 'all' | 'any';
  rules: SmartRule[];
  sort: string;
  limit: number;
}

export interface RecommendedTrack extends TrackView {
  score: number;
  reason: string;
}

export interface RecommendResult {
  mode: string;
  vibe?: string;
  tracks: RecommendedTrack[];
}

export interface ImportCandidate {
  source_id: string;
  external_id: string;
  title: string;
  artist: string;
  cover_url: string;
  duration_ms: number;
  score: number;
  local_track_id?: string;
  is_local?: boolean;
  score_detail?: string;
}

export interface ImportItem {
  id: string;
  job_id: string;
  order_index: number;
  raw_title: string;
  raw_artist: string;
  raw_album: string;
  raw_duration_ms: number;
  status: string;
  best_score: number;
  selected_track_id: string;
  candidates: ImportCandidate[];
}

export interface ImportJob {
  id: string;
  platform: string;
  source_url_or_name: string;
  target_playlist_id: string;
  source_id: string;
  auto_cache: boolean;
  status: string;
  total_count: number;
  matched_count: number;
  review_count: number;
  unmatched_count: number;
  error_msg?: string;
  created_at: number;
}

export interface ImportJobDetail {
  job: ImportJob;
  items: ImportItem[];
}

export interface NetEasePlaylistSummary {
  id: string;
  name: string;
  cover_url: string;
  track_count: number;
  creator: string;
  subscribed: boolean;
  is_favorites: boolean;
}

export interface NetEaseQRCreateResponse {
  session_id: string;
  qr_url: string;
  expires_at: number;
}

export interface NetEaseQRPollResponse {
  status: 'waiting' | 'scanned' | 'confirmed' | 'expired';
  message: string;
  uid?: number;
  nickname?: string;
  avatar_url?: string;
  playlists?: NetEasePlaylistSummary[];
}

export interface BatchImportPlaylistResult {
  playlist?: Playlist;
  source_id: string;
  name: string;
  track_count: number;
  added_count: number;
  error?: string;
}

export interface BatchImportResponse {
  playlists: BatchImportPlaylistResult[];
  total_tracks: number;
  success_count: number;
  fail_count: number;
}

export interface AdminUser {
  id: string;
  username: string;
  subsonic_password: string;
  role: 'admin' | 'user' | 'guest';
  is_guest?: boolean;
  enabled: boolean;
  created_at: number;
  last_active_at?: number;
  play_count?: number;
  starred_count?: number;
  playlist_count?: number;
  import_count?: number;
  last_track_title?: string;
  last_track_artist?: string;
  last_client?: string;
}

export interface UserActivityItem {
  id: string;
  user_id: string;
  username: string;
  user_role: string;
  kind: 'play' | 'star' | 'playlist' | 'import';
  title: string;
  subtitle?: string;
  detail?: string;
  client_type?: string;
  timestamp: number;
}

export interface CacheJob {
  id: string;
  asset_id: string;
  track_id: string;
  target_tier: string;
  priority: number;
  quality_pref: string;
  status: string;
  progress_pct: number;
  attempts: number;
  last_error: string;
  updated_at: number;
}

export interface LogEntry {
  time: string;
  level: string;
  msg: string;
  attrs?: string;
}

export interface PlayEventRecord {
  id: string;
  track_id: string;
  started_at: number;
  played_ms: number;
  completion_ratio: number;
  end_reason: string;
  client_type: string;
}

export interface AdminOverview {
  version: string;
  go_version: string;
  uptime_sec: number;
  mem_alloc_mb: number;
  goroutines: number;
  ffmpeg_available: boolean;
  db_driver: string;
  db_path: string;
  cache_dir: string;
  archive_dir: string;
  counts: {
    tracks: number;
    virtual_slices: number;
    collections: number;
    playlists: number;
    tags: number;
    users: number;
    imports: number;
    play_events_24h: number;
  };
  cache: CacheStats;
  bili_guard: BiliGuardStatus;
  recent_events: PlayEventRecord[];
}

export interface Collection {
  id: string;
  source_id: string;
  external_id: string;
  kind: string;
  title: string;
  cover_url: string;
  description: string;
  uploader_name: string;
  uploader_id: string;
  track_count: number;
  sync_enabled: boolean;
  last_synced_at: number;
}

export interface MediaAsset {
  id: string;
  collection_id: string;
  source_id: string;
  external_id: string;
  sub_id: string;
  title: string;
  duration_ms: number;
  cover_url: string;
  description: string;
  parse_method: string;
  parse_confidence: number;
  cache_tier: string;
  cache_size_bytes: number;
}

export interface CollectionDetail {
  collection: Collection;
  assets: MediaAsset[];
  tracks: TrackView[];
}

export interface Playlist {
  id: string;
  user_id?: string;
  name: string;
  description: string;
  cover_url: string;
  kind: string;
  smart_rules_json?: string;
  source_origin?: string;
  cache_policy: string;
  is_pinned: boolean;
  is_public?: boolean;
  is_owner?: boolean;
  track_count: number;
  created_at: number;
  updated_at: number;
}

export interface BiliSearchItem {
  source_id: string;
  external_id: string;
  title: string;
  author: string;
  author_id: string;
  cover_url: string;
  duration_ms: number;
  description: string;
  play_count: number;
}

export interface BiliAccount {
  is_login: boolean;
  mid: number;
  username: string;
  face: string;
  vip_status: number;
  vip_label: string;
}

export interface YouTubeStatus {
  enabled: boolean;
  ytdlp_available: boolean;
  ytdlp_path?: string;
  js_runtime?: string;
  has_cookies: boolean;
  proxy_url?: string;
}

export interface AuthUser {
  id: string;
  username: string;
  role: 'guest' | 'user' | 'admin';
  is_guest: boolean;
}

export type PlayMode = 'list_loop' | 'single_loop' | 'shuffle' | 'sequence' | 'roam';

export const GUEST_ID_STORAGE_KEY = 'xmusic_guest_id';

export interface SearchStreamSource {
  id: string;
  name: string;
}

export interface SearchStreamLocalPayload {
  cached_tracks: TrackView[];
  library_tracks: TrackView[];
  playlists: Playlist[];
}

export interface SearchStreamSourcePayload {
  source_id: string;
  source_name: string;
  items: BiliSearchItem[];
  page?: number;
  has_more?: boolean;
}

export interface SearchStreamErrorPayload {
  source_id: string;
  source_name: string;
  error: string;
}

export interface SemanticTrackHit {
  track: TrackView;
  score: number;
  reason: string;
}

export interface SearchStreamSemanticPayload {
  items: SemanticTrackHit[];
}

export interface SearchStreamCallbacks {
  onStart?: (data: { query: string; sources: SearchStreamSource[] }) => void;
  onLocal?: (data: SearchStreamLocalPayload) => void;
  onSemantic?: (data: SearchStreamSemanticPayload) => void;
  onSource?: (data: SearchStreamSourcePayload) => void;
  onSourceError?: (data: SearchStreamErrorPayload) => void;
  onDone?: (data: { elapsed_ms: number }) => void;
}

export interface AIStatus {
  enabled: boolean;
  semantic_ready: boolean;
  dj_ready: boolean;
  indexed_count: number;
  total_count: number;
}

export interface AIConfigPublic {
  enabled: boolean;
  base_url: string;
  has_api_key: boolean;
  chat_model: string;
  embedding_model: string;
  embedding_dim: number;
  auto_clean_on_index: boolean;
  auto_tag_on_index: boolean;
  auto_embed_on_index: boolean;
}

export interface AITestResult {
  chat_ok: boolean;
  chat_ms: number;
  chat_error?: string;
  embedding_ok: boolean;
  embedding_ms: number;
  embedding_dim: number;
  embed_error?: string;
}

export interface AIRenameDiff {
  track_id: string;
  old_title: string;
  old_artist: string;
  new_title: string;
  new_artist: string;
  version_tag?: string;
  tags?: string[];
  summary?: string;
  changed: boolean;
  locked: boolean;
  updated_at: number;
}

export interface AIJobState {
  running: boolean;
  kind: string;
  total: number;
  processed: number;
  updated: number;
  skipped: number;
  failed: number;
  last_error?: string;
  started_at?: number;
  finished_at?: number;
  recent_diffs?: AIRenameDiff[];
}

export interface AIEmbeddingStats {
  model: string;
  dim: number;
  total_tracks: number;
  indexed_tracks: number;
  cleaned_tracks: number;
  tagged_tracks: number;
}

export interface DJTrackSuggestion {
  track: TrackView;
  reason: string;
}

export interface DJExternalSuggestion {
  query: string;
  reason: string;
}

export interface DJPlaylistResult {
  name: string;
  description: string;
  tracks: DJTrackSuggestion[];
  external_suggestions: DJExternalSuggestion[];
}

export interface CatalogScheduleInfo {
  auto_enabled: boolean;
  interval_minutes: number;
  batch_size: number;
  next_run_at: number;
  last_run_at: number;
  remaining_lyrics: number;
  remaining_tag: number;
  remaining_vector: number;
}

export interface AdminScheduleItem {
  id: string;
  name: string;
  cadence: string;
  status: 'running' | 'scheduled' | 'completed' | 'paused' | 'disabled';
  progress: string;
  detail: string;
  last_run_at: number;
  next_run_at: number;
  action?: string;
  pct: number;
}

export interface CatalogJobState {
  running: boolean;
  kind: string;
  phase: string;
  total: number;
  lyrics_fetched: number;
  tagged: number;
  embedded: number;
  failed: number;
  last_error?: string;
  started_at?: number;
  finished_at?: number;
}

export interface CastDevice {
  id: string;
  name: string;
  manufacturer: string;
  model: string;
  host: string;
  location: string;
  last_seen_at: number;
  via?: 'phone' | 'nas';
}

export interface CastStatus {
  active: boolean;
  device?: CastDevice;
  state: string;
  track?: TrackView;
  queue_index: number;
  queue_length: number;
  position_sec: number;
  duration_sec: number;
  volume: number;
  last_error?: string;
  via?: 'phone' | 'nas';
}

export interface LibraryFacetItem {
  name: string;
  count: number;
  cover_url?: string;
  initial?: string;
  id?: string;
  source?: string;
}

export interface LibraryTotals {
  all: number;
  local: number;
  catalog: number;
  starred: number;
  cached: number;
}

export interface LibraryFacets {
  scope: string;
  totals: LibraryTotals;
  artists: LibraryFacetItem[];
  languages: LibraryFacetItem[];
  genres: LibraryFacetItem[];
  moods: LibraryFacetItem[];
  scenes: LibraryFacetItem[];
  eras: LibraryFacetItem[];
  tags: LibraryFacetItem[];
  collections: LibraryFacetItem[];
}

export interface LibraryBrowseParams {
  scope?: 'all' | 'local' | 'catalog';
  filter?: 'all' | 'starred' | 'cached';
  artist?: string;
  artist_prefix?: string;
  language?: string;
  genre?: string;
  mood?: string;
  scene?: string;
  era?: string;
  tag?: string;
  collection_id?: string;
  q?: string;
  sort?: 'popular' | 'recent' | 'title';
  limit?: number;
  offset?: number;
}

export interface LibraryBrowseResponse {
  items: TrackView[];
  total: number;
  has_more: boolean;
}

export interface CatalogStatus {
  sync_enabled: boolean;
  interval_hours: number;
  next_offset: number;
  last_sync_at: number;
  last_added: number;
  last_updated: number;
  last_error?: string;
  running: boolean;
  next_sync_at: number;
  stats: {
    total_songs: number;
    materialized_songs: number;
    unlinked_songs: number;
    failed_songs: number;
    lyrics_count?: number;
    ai_tagged_songs?: number;
    indexed_songs?: number;
    by_genre?: Record<string, number>;
    by_language?: Record<string, number>;
  };
}

export interface AndroidReleaseInfo {
  available: boolean;
  version_name?: string;
  version_code?: number;
  size_bytes?: number;
  sha256?: string;
  download_url?: string;
  release_notes?: string;
  updated_at?: number;
}

export interface CacheStats {
  policy: string;
  max_l2_mb: number;
  asset_count: number;
  asset_bytes: number;
  slice_count: number;
  slice_bytes: number;
  total_bytes: number;
  pinned_count: number;
  queued_jobs: number;
  running_jobs: number;
  failed_jobs: number;
}

export interface BiliGuardStatus {
  circuit_open: boolean;
  cooldown_until: number;
  remaining_sec: number;
  consecutive_hits: number;
  last_risk_code: number;
  last_risk_msg: string;
  requests_last_hour: number;
  max_concurrency: number;
  cache_paused: boolean;
  cache_jobs_last_hour: number;
  cache_max_per_hour: number;
  download_limit_kbps: number;
  cache_idle_window_enabled?: boolean;
  cache_idle_start_hour?: number;
  cache_idle_end_hour?: number;
}

export interface HealthInfo {
  status: string;
  version: string;
  go_version: string;
  ffmpeg_available: boolean;
  db_driver: string;
  db_path: string;
  cache_dir: string;
  cache: CacheStats;
  bili_guard?: BiliGuardStatus;
  archive_dir?: string;
  subsonic_enabled?: boolean;
}

export interface SourceInfo {
  id: string;
  name: string;
  kind: 'native' | 'js';
  capabilities: number;
}

export interface SourcePlugin {
  id: string;
  name: string;
  kind: string;
  version: string;
  author: string;
  enabled: boolean;
  allow_extractor?: boolean;
  sha256?: string;
  capabilities: number;
  updated_at?: number;
}

export interface ExtractorSourceConfig {
  id: string;
  name: string;
  enabled: boolean;
  search_prefix: string;
  allowed_domains: string[];
  proxy_url: string;
  referer: string;
  rate_limit_rps: number;
  max_concurrency: number;
  has_cookies?: boolean;
  cookies_txt?: string;
}

export interface ExtractorFullStatus {
  runner: {
    available: boolean;
    binary_path?: string;
    js_runtime?: string;
  };
  sources: ExtractorSourceConfig[];
}

export interface LyricRecord {
  id: string;
  track_id: string;
  provider: string;
  format: 'lrc' | 'txt';
  content: string;
  translation: string;
  romaji: string;
  offset_ms: number;
  updated_at: number;
}

export interface SubsonicConfig {
  enabled: boolean;
  username: string;
  password: string;
}

export interface IndexResult {
  collection: Collection;
  tracks: TrackView[];
  parse_method: string;
  skipped_locked: number;
}

export interface PlatformChart {
  id: string;
  platform: string; // 'netease' | 'qq' | 'apple' | 'bilibili'
  name: string;
  description: string;
  cover_url: string;
  track_count: number;
  updated_at: number;
  last_error?: string;
}

export interface PlatformChartItem {
  id: string;
  chart_id: string;
  rank_no: number;
  title: string;
  artist: string;
  album: string;
  duration_ms: number;
  cover_url: string;
  matched_track_id?: string;
}

export interface PlatformChartDetail {
  chart: PlatformChart;
  items: PlatformChartItem[];
}

export function coverUrl(raw?: string): string {
  if (!raw) return '/icon.svg';
  const trimmed = raw.trim();
  if (!trimmed) return '/icon.svg';
  if (trimmed.startsWith('http://') || trimmed.startsWith('https://')) {
    return `/api/v1/proxy/image?url=${encodeURIComponent(trimmed)}`;
  }
  return trimmed;
}

export function streamUrl(track: TrackView): string {
  const base = `/api/v1/stream/${encodeURIComponent(track.id)}`;
  if (track.is_virtual_slice && !track.cached) {
    return `${base}?slice=1`;
  }
  if (track.cached || (track.asset_cached && !track.is_virtual_slice)) {
    const ver = track.slice_size_bytes && track.slice_size_bytes > 0 ? track.slice_size_bytes : 1;
    return `${base}?v=c${ver}`;
  }
  return `${base}?live=1`;
}

export function formatTime(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '00:00';
  const totalSec = Math.floor(ms / 1000);
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  }
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  let n = bytes;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${units[i]}`;
}

export function parseTimeToMS(raw: string): number {
  const parts = raw.trim().split(':').map((p) => Number(p));
  if (parts.some((n) => Number.isNaN(n) || n < 0)) return 0;
  if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
  if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
  return 0;
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  };
  try {
    const guestId = window.localStorage.getItem(GUEST_ID_STORAGE_KEY);
    if (guestId) {
      headers['X-XMusic-Guest-ID'] = guestId;
    }
  } catch {
    // ignore storage access errors
  }
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers: {
      ...headers,
      ...(init?.headers || {}),
    },
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore
    }
    throw new Error(msg);
  }
  return res.json();
}

export async function streamSearch(
  q: string,
  callbacks: SearchStreamCallbacks,
  signal?: AbortSignal,
  limit = 10
): Promise<void> {
  const headers: Record<string, string> = {
    Accept: 'text/event-stream',
  };
  try {
    const guestId = window.localStorage.getItem(GUEST_ID_STORAGE_KEY);
    if (guestId) {
      headers['X-XMusic-Guest-ID'] = guestId;
    }
  } catch {
    // ignore storage access errors
  }

  const res = await fetch(
    `/api/v1/search/stream?q=${encodeURIComponent(q)}&limit=${limit}`,
    {
      method: 'GET',
      credentials: 'same-origin',
      headers,
      signal,
    }
  );
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore
    }
    throw new Error(msg);
  }
  if (!res.body) {
    throw new Error('当前浏览器不支持流式搜索响应');
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';

  const dispatchBlock = (block: string) => {
    const normalized = block.replace(/\r/g, '');
    if (!normalized.trim()) return;
    let event = 'message';
    const dataLines: string[] = [];
    for (const line of normalized.split('\n')) {
      if (!line || line.startsWith(':')) continue;
      const idx = line.indexOf(':');
      const field = idx === -1 ? line : line.slice(0, idx);
      const rawVal = idx === -1 ? '' : line.slice(idx + 1);
      const val = rawVal.startsWith(' ') ? rawVal.slice(1) : rawVal;
      if (field === 'event') event = val;
      else if (field === 'data') dataLines.push(val);
    }
    if (dataLines.length === 0) return;
    let parsed: unknown;
    try {
      parsed = JSON.parse(dataLines.join('\n'));
    } catch {
      return;
    }
    if (event === 'start') {
      callbacks.onStart?.(parsed as { query: string; sources: SearchStreamSource[] });
    } else if (event === 'local') {
      callbacks.onLocal?.(parsed as SearchStreamLocalPayload);
    } else if (event === 'semantic') {
      callbacks.onSemantic?.(parsed as SearchStreamSemanticPayload);
    } else if (event === 'source') {
      callbacks.onSource?.(parsed as SearchStreamSourcePayload);
    } else if (event === 'source_error') {
      callbacks.onSourceError?.(parsed as SearchStreamErrorPayload);
    } else if (event === 'done') {
      callbacks.onDone?.(parsed as { elapsed_ms: number });
    }
  };

  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    let sepIdx: number;
    while ((sepIdx = buffer.search(/\r?\n\r?\n/)) !== -1) {
      const match = buffer.slice(sepIdx).match(/^\r?\n\r?\n/);
      const sepLen = match ? match[0].length : 2;
      const block = buffer.slice(0, sepIdx);
      buffer = buffer.slice(sepIdx + sepLen);
      dispatchBlock(block);
    }
  }
  buffer += decoder.decode();
  if (buffer.trim()) dispatchBlock(buffer);
}

export const api = {
  authMe: () => req<{ user: AuthUser }>('/api/v1/auth/me'),
  authRegister: (username: string, password: string) =>
    req<{ user: AuthUser }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  authLogin: (username: string, password: string, merge_guest = true) =>
    req<{ user: AuthUser }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password, merge_guest }),
    }),
  authLogout: () => req<{ user: AuthUser }>('/api/v1/auth/logout', { method: 'POST' }),
  playSearchItem: async (payload: {
    source_id: string;
    external_id: string;
    title?: string;
    author?: string;
    cover_url?: string;
    duration_ms?: number;
  }) => {
    const res = await req<{ track: TrackView; tracks: TrackView[] }>('/api/v1/sources/play', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
    if ((res.tracks?.length || 0) >= 2) {
      invalidateSWRCache('playlists:');
    }
    return res;
  },

  health: () => req<HealthInfo>('/api/v1/health'),
  updateCacheConfig: (policy: string, max_l2_mb: number) =>
    req<{ policy: string; max_l2_mb: number }>('/api/v1/config/cache', {
      method: 'PUT',
      body: JSON.stringify({ policy, max_l2_mb }),
    }),
  biliGuard: () => req<BiliGuardStatus>('/api/v1/sources/bilibili/guard'),
  resetBiliGuard: () =>
    req<BiliGuardStatus>('/api/v1/sources/bilibili/guard/reset', { method: 'POST' }),
  updateTrafficConfig: (patch: {
    cache_paused?: boolean;
    cache_max_per_hour?: number;
    download_limit_kbps?: number;
    cache_idle_window_enabled?: boolean;
    cache_idle_start_hour?: number;
    cache_idle_end_hour?: number;
  }) =>
    req<BiliGuardStatus>('/api/v1/config/traffic', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),

  biliAccount: () => req<BiliAccount>('/api/v1/sources/bilibili/account'),
  biliQRGenerate: () =>
    req<{ url: string; qrcode_key: string }>('/api/v1/sources/bilibili/qr/generate', { method: 'POST' }),
  biliQRPoll: (key: string) =>
    req<{ status: string; message: string }>(`/api/v1/sources/bilibili/qr/poll?key=${encodeURIComponent(key)}`),
  biliSaveCookie: (sessdata: string, bili_jct = '', dede_user_id = '') =>
    req<BiliAccount>('/api/v1/sources/bilibili/cookie', {
      method: 'POST',
      body: JSON.stringify({ sessdata, bili_jct, dede_user_id }),
    }),
  biliLogout: () => req<{ ok: boolean }>('/api/v1/sources/bilibili/account', { method: 'DELETE' }),
  biliSearch: (q: string, page = 1) =>
    req<{ items: BiliSearchItem[]; page: number; has_more: boolean }>(
      `/api/v1/sources/bilibili/search?q=${encodeURIComponent(q)}&page=${page}`
    ),
  youtubeSearch: (q: string, page = 1) =>
    req<{ items: BiliSearchItem[]; page: number; has_more: boolean }>(
      `/api/v1/sources/youtube/search?q=${encodeURIComponent(q)}&page=${page}`
    ),
  youtubeStatus: () => req<YouTubeStatus>('/api/v1/sources/youtube/status'),
  youtubeSaveCookies: (cookies_txt: string) =>
    req<YouTubeStatus>('/api/v1/sources/youtube/cookies', {
      method: 'POST',
      body: JSON.stringify({ cookies_txt }),
    }),
  youtubeClearCookies: () =>
    req<YouTubeStatus>('/api/v1/sources/youtube/cookies', { method: 'DELETE' }),
  updateYouTubeConfig: (patch: { enabled?: boolean; proxy_url?: string }) =>
    req<YouTubeStatus>('/api/v1/config/youtube', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),

  indexInput: async (input: string, force_timeline = false) => {
    const res = await req<IndexResult>('/api/v1/index', {
      method: 'POST',
      body: JSON.stringify({ input, force_timeline }),
    });
    invalidateSWRCache('playlists:');
    return res;
  },
  localSearch: (q: string) =>
    req<{ tracks: TrackView[]; query: string }>(`/api/v1/search?q=${encodeURIComponent(q)}`),

  listCollections: () => req<{ collections: Collection[] }>('/api/v1/collections'),
  getCollection: (id: string) => req<CollectionDetail>(`/api/v1/collections/${encodeURIComponent(id)}`),
  deleteCollection: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/collections/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  updateAssetTracks: (
    assetId: string,
    tracks: Array<{ id?: string; title: string; artist: string; start_ms: number; end_ms: number }>
  ) =>
    req<{ tracks: TrackView[] }>(`/api/v1/assets/${encodeURIComponent(assetId)}/tracks`, {
      method: 'PUT',
      body: JSON.stringify({ tracks }),
    }),

  listTracks: (opts?: { starred?: boolean; cached?: boolean; limit?: number; offset?: number }) => {
    const p = new URLSearchParams();
    if (opts?.starred) p.set('starred', '1');
    if (opts?.cached) p.set('cached', '1');
    if (opts?.limit) p.set('limit', String(opts.limit));
    if (opts?.offset && opts.offset > 0) p.set('offset', String(opts.offset));
    return req<{ tracks: TrackView[]; total?: number; has_more?: boolean }>(
      `/api/v1/tracks?${p.toString()}`
    );
  },
  libraryFacets: (scope: 'all' | 'local' | 'catalog' = 'all') =>
    req<LibraryFacets>(`/api/v1/library/facets?scope=${encodeURIComponent(scope)}`),
  libraryBrowse: (params: LibraryBrowseParams = {}) => {
    const p = new URLSearchParams();
    if (params.scope) p.set('scope', params.scope);
    if (params.filter && params.filter !== 'all') p.set('filter', params.filter);
    if (params.artist) p.set('artist', params.artist);
    if (params.artist_prefix) p.set('artist_prefix', params.artist_prefix);
    if (params.language) p.set('language', params.language);
    if (params.genre) p.set('genre', params.genre);
    if (params.mood) p.set('mood', params.mood);
    if (params.scene) p.set('scene', params.scene);
    if (params.era) p.set('era', params.era);
    if (params.tag) p.set('tag', params.tag);
    if (params.collection_id) p.set('collection_id', params.collection_id);
    if (params.q?.trim()) p.set('q', params.q.trim());
    if (params.sort) p.set('sort', params.sort);
    if (params.limit) p.set('limit', String(params.limit));
    if (params.offset && params.offset > 0) p.set('offset', String(params.offset));
    return req<LibraryBrowseResponse>(`/api/v1/library/browse?${p.toString()}`);
  },
  starTrack: async (id: string, starred: boolean) => {
    const res = await req<{ ok: boolean; starred: boolean }>(
      `/api/v1/tracks/${encodeURIComponent(id)}/star`,
      {
        method: 'POST',
        body: JSON.stringify({ starred }),
      }
    );
    invalidateSWRCache('playlists:');
    return res;
  },
  pinTrack: (id: string, pinned: boolean) =>
    req<{ ok: boolean; pinned: boolean }>(`/api/v1/tracks/${encodeURIComponent(id)}/pin`, {
      method: 'POST',
      body: JSON.stringify({ pinned }),
    }),
  cacheTrack: (id: string) =>
    req<{ queued: boolean; track_id: string }>(`/api/v1/tracks/${encodeURIComponent(id)}/cache`, {
      method: 'POST',
    }),

  listPlaylists: () => req<{ playlists: Playlist[] }>('/api/v1/playlists'),
  createPlaylist: (
    name: string,
    description = '',
    is_pinned = false,
    kind = 'normal',
    smart_rules_json = ''
  ) =>
    req<Playlist>('/api/v1/playlists', {
      method: 'POST',
      body: JSON.stringify({ name, description, is_pinned, kind, smart_rules_json }),
    }),
  getPlaylist: (id: string) =>
    req<{ playlist: Playlist; tracks: TrackView[] }>(`/api/v1/playlists/${encodeURIComponent(id)}`),
  clonePlaylist: (id: string) =>
    req<{ playlist: Playlist; added: number; already_saved: boolean }>(
      `/api/v1/playlists/${encodeURIComponent(id)}/clone`,
      { method: 'POST' },
    ),
  deletePlaylist: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/playlists/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  addPlaylistTrack: (playlistId: string, track_id: string) =>
    req<{ ok: boolean }>(`/api/v1/playlists/${encodeURIComponent(playlistId)}/tracks`, {
      method: 'POST',
      body: JSON.stringify({ track_id }),
    }),
  removePlaylistTrack: (playlistId: string, trackId: string) =>
    req<{ ok: boolean }>(`/api/v1/playlists/${encodeURIComponent(playlistId)}/tracks/${encodeURIComponent(trackId)}`, {
      method: 'DELETE',
    }),

  recordPlayEvent: (ev: {
    track_id: string;
    played_ms: number;
    completion_ratio: number;
    end_reason: string;
    mode_context?: string;
    client_type?: string;
  }) =>
    req<{ ok: boolean }>('/api/v1/events/play', {
      method: 'POST',
      body: JSON.stringify(ev),
    }),

  cacheStats: () => req<CacheStats>('/api/v1/cache/stats'),
  cacheEvict: () => req<{ freed_bytes: number }>('/api/v1/cache/evict', { method: 'POST' }),

  listSources: () => req<{ sources: SourceInfo[] }>('/api/v1/sources'),
  unifiedSearch: (source: string, q: string, page = 1) =>
    req<{ items: BiliSearchItem[]; page: number; has_more: boolean }>(
      `/api/v1/sources/search?source=${encodeURIComponent(source)}&q=${encodeURIComponent(q)}&page=${page}`
    ),
  importPluginTrack: (item: {
    source_id: string;
    external_id: string;
    title: string;
    artist: string;
    cover_url: string;
    duration_ms: number;
  }) =>
    req<{ track: TrackView }>('/api/v1/sources/track/import', {
      method: 'POST',
      body: JSON.stringify(item),
    }),

  listPlugins: () => req<{ plugins: SourcePlugin[]; plugins_dir?: string }>('/api/v1/plugins'),
  installPlugin: (payload: { code?: string; url?: string }) =>
    req<{ plugin: SourcePlugin }>('/api/v1/plugins', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  togglePlugin: (id: string, enabled: boolean) =>
    req<{ ok: boolean; enabled: boolean }>(`/api/v1/plugins/${encodeURIComponent(id)}/enable`, {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),
  deletePlugin: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/plugins/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  getLyrics: (trackId: string) =>
    req<{ lyrics: LyricRecord | null }>(`/api/v1/tracks/${encodeURIComponent(trackId)}/lyrics`),
  saveLyrics: (
    trackId: string,
    payload: { content?: string; translation?: string; offset_ms?: number }
  ) =>
    req<{ lyrics: LyricRecord }>(`/api/v1/tracks/${encodeURIComponent(trackId)}/lyrics`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  fetchLyrics: (trackId: string) =>
    req<{ lyrics: LyricRecord | null; message?: string }>(
      `/api/v1/tracks/${encodeURIComponent(trackId)}/lyrics/fetch`,
      { method: 'POST' }
    ),

  archiveTrack: (trackId: string) =>
    req<{ ok: boolean; tier: string }>(`/api/v1/tracks/${encodeURIComponent(trackId)}/archive`, {
      method: 'POST',
    }),

  getSubsonicConfig: () => req<SubsonicConfig>('/api/v1/config/subsonic'),
  updateSubsonicConfig: (cfg: SubsonicConfig) =>
    req<SubsonicConfig>('/api/v1/config/subsonic', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),

  recommend: (opts: {
    mode: string;
    vibe?: string;
    seed_track_id?: string;
    limit?: number;
    exclude_ids?: string[];
    refresh?: boolean;
  }) => {
    const p = new URLSearchParams({ mode: opts.mode });
    if (opts.vibe) p.set('vibe', opts.vibe);
    if (opts.seed_track_id) p.set('seed_track_id', opts.seed_track_id);
    if (opts.limit) p.set('limit', String(opts.limit));
    if (opts.exclude_ids && opts.exclude_ids.length > 0) {
      p.set('exclude', opts.exclude_ids.slice(-80).join(','));
    }
    if (opts.refresh) p.set('refresh', '1');
    return req<RecommendResult>(`/api/v1/recommend?${p.toString()}`);
  },
  updateTaxonomy: (
    id: string,
    payload: { genre: string; mood: string; scene: string; language: string; era: string }
  ) =>
    req<TrackView>(`/api/v1/tracks/${encodeURIComponent(id)}/taxonomy`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  dislikeTrack: (id: string, disliked: boolean) =>
    req<{ ok: boolean; disliked: boolean }>(`/api/v1/tracks/${encodeURIComponent(id)}/dislike`, {
      method: 'POST',
      body: JSON.stringify({ disliked }),
    }),
  listTags: () => req<{ tags: Tag[] }>('/api/v1/tags'),
  addTrackTag: (trackId: string, name: string, category = 'custom') =>
    req<{ tags: Tag[] }>(`/api/v1/tracks/${encodeURIComponent(trackId)}/tags`, {
      method: 'POST',
      body: JSON.stringify({ name, category }),
    }),
  removeTrackTag: (trackId: string, tagId: string) =>
    req<{ tags: Tag[] }>(`/api/v1/tracks/${encodeURIComponent(trackId)}/tags/${encodeURIComponent(tagId)}`, {
      method: 'DELETE',
    }),

  listImports: () => req<{ jobs: ImportJob[] }>('/api/v1/imports'),
  startImport: (payload: {
    platform?: string;
    playlist_name?: string;
    input: string;
    source_id?: string;
    auto_cache?: boolean;
    match_immediately?: boolean;
  }) =>
    req<{ job: ImportJob; playlist?: Playlist }>('/api/v1/imports', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  neteaseQRCreate: () =>
    req<NetEaseQRCreateResponse>('/api/v1/imports/netease/qr/create', { method: 'POST' }),
  neteaseQRPoll: (sessionId: string) =>
    req<NetEaseQRPollResponse>(
      `/api/v1/imports/netease/qr/poll?session_id=${encodeURIComponent(sessionId)}`
    ),
  neteaseQRBatchImport: (session_id: string, playlist_ids: string[]) =>
    req<BatchImportResponse>('/api/v1/imports/netease/qr/import', {
      method: 'POST',
      body: JSON.stringify({ session_id, playlist_ids }),
    }),
  neteaseQRDelete: (sessionId: string) =>
    req<{ ok: boolean }>(
      `/api/v1/imports/netease/qr?session_id=${encodeURIComponent(sessionId)}`,
      { method: 'DELETE' }
    ),
  getImport: (id: string) => req<ImportJobDetail>(`/api/v1/imports/${encodeURIComponent(id)}`),
  selectImportCandidate: (jobId: string, itemId: string, candidate_index: number, track_id = '') =>
    req<{ item: ImportItem }>(
      `/api/v1/imports/${encodeURIComponent(jobId)}/items/${encodeURIComponent(itemId)}/select`,
      { method: 'POST', body: JSON.stringify({ candidate_index, track_id }) }
    ),

  adminOverview: () => req<AdminOverview>('/api/v1/admin/overview'),
  adminSchedules: () => req<{ schedules: AdminScheduleItem[] }>('/api/v1/admin/schedules'),
  adminJobs: () => req<{ jobs: CacheJob[] }>('/api/v1/admin/jobs'),
  adminRetryFailedJobs: () => req<{ retried: number }>('/api/v1/admin/jobs/retry-failed', { method: 'POST' }),
  adminClearDoneJobs: () => req<{ deleted: number }>('/api/v1/admin/jobs/clear-done', { method: 'POST' }),
  adminLogs: (level = 'ALL', limit = 150) =>
    req<{ logs: LogEntry[] }>(`/api/v1/admin/logs?level=${encodeURIComponent(level)}&limit=${limit}`),
  adminUsers: () => req<{ users: AdminUser[] }>('/api/v1/admin/users'),
  adminActivity: (userId = '', kind = 'all', limit = 80) => {
    const p = new URLSearchParams();
    if (userId) p.set('user_id', userId);
    if (kind && kind !== 'all') p.set('kind', kind);
    p.set('limit', String(limit));
    return req<{ activities: UserActivityItem[] }>(`/api/v1/admin/activity?${p.toString()}`);
  },
  adminCreateUser: (payload: { username: string; subsonic_password: string; role: string }) =>
    req<{ user: AdminUser }>('/api/v1/admin/users', { method: 'POST', body: JSON.stringify(payload) }),
  adminToggleUser: (id: string, enabled: boolean) =>
    req<{ ok: boolean }>(`/api/v1/admin/users/${encodeURIComponent(id)}/enable`, {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),
  adminDeleteUser: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/admin/users/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  listCharts: () => req<{ charts: PlatformChart[] }>('/api/v1/charts'),
  getChart: (chartId: string) => req<PlatformChartDetail>('/api/v1/charts/' + encodeURIComponent(chartId)),
  refreshCharts: (chart_id?: string, asyncMode = false) =>
    req<{ ok: boolean; refreshed?: number; refreshing?: boolean }>(
      `/api/v1/charts/refresh${asyncMode ? '?async=1' : ''}`,
      {
        method: 'POST',
        body: JSON.stringify(chart_id ? { chart_id } : {}),
      }
    ),
  playChartItem: (itemId: string) =>
    req<{
      track: TrackView;
      source: string;
      reused_local: boolean;
      chart_id?: string;
      rank_no?: number;
      queue_tracks?: TrackView[];
    }>(
      '/api/v1/charts/items/' + encodeURIComponent(itemId) + '/play',
      { method: 'POST' },
    ),
  prefetchTracks: (track_ids: string[]) =>
    req<{ ok: boolean; queued: number }>('/api/v1/playback/prefetch', {
      method: 'POST',
      body: JSON.stringify({ track_ids }),
    }),
  scrapeTrackCover: (trackId: string) =>
    req<{ ok: boolean; cover_url: string; source: string }>(
      '/api/v1/tracks/' + encodeURIComponent(trackId) + '/scrape-cover',
      { method: 'POST' },
    ),
  swapTrackArtistTitle: (trackId: string) =>
    req<{ ok: boolean; track: TrackView }>(
      `/api/v1/tracks/${encodeURIComponent(trackId)}/swap-artist-title`,
      { method: 'POST' },
    ),
  adminScrapeCovers: (retryFallback = false) =>
    req<{ ok: boolean; queued: number }>(
      `/api/v1/admin/scrape-covers${retryFallback ? '?retry_fallback=1' : ''}`,
      { method: 'POST' }
    ),
  precacheCharts: () =>
    req<{ ok: boolean; queued: number }>('/api/v1/charts/precache', { method: 'POST' }),
  playbackBootstrap: (exclude_ids?: string[]) => {
    const q =
      exclude_ids && exclude_ids.length > 0
        ? `?exclude=${encodeURIComponent(exclude_ids.slice(-40).join(','))}`
        : '';
    return req<{ tracks: TrackView[]; first_lyrics: LyricRecord | null }>(
      `/api/v1/playback/bootstrap${q}`,
    );
  },
  getAppVersion: () =>
    req<{ android: AndroidReleaseInfo }>('/api/v1/app/version'),

  // AI & RAG semantic search
  getAIStatus: () => req<AIStatus>('/api/v1/ai/status'),
  semanticSearch: (q: string, limit = 15) =>
    req<{ items: SemanticTrackHit[]; ready: boolean }>(
      `/api/v1/search/semantic?q=${encodeURIComponent(q)}&limit=${limit}`
    ),
  generateAIDJ: (prompt: string, limit = 15) =>
    req<DJPlaylistResult>('/api/v1/ai/dj', {
      method: 'POST',
      body: JSON.stringify({ prompt, limit }),
    }),
  adminGetAIConfig: () => req<{ config: AIConfigPublic }>('/api/v1/admin/ai/config'),
  adminUpdateAIConfig: (payload: Partial<AIConfigPublic> & { api_key?: string; clear_api_key?: boolean }) =>
    req<{ config: AIConfigPublic }>('/api/v1/admin/ai/config', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  adminListAIModels: () => req<{ models: string[] }>('/api/v1/admin/ai/models'),
  adminTestAI: () => req<AITestResult>('/api/v1/admin/ai/test', { method: 'POST' }),
  adminRunAIClean: (payload: { track_id?: string; all?: boolean; dry_run?: boolean; force?: boolean }) =>
    req<{ ok?: boolean; started?: boolean; diff?: AIRenameDiff }>('/api/v1/admin/ai/clean', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  adminReindexAI: (force = false) =>
    req<{ ok: boolean; started: boolean }>('/api/v1/admin/ai/reindex', {
      method: 'POST',
      body: JSON.stringify({ force }),
    }),
  adminGetAIStatus: () =>
    req<{
      job: AIJobState;
      stats: AIEmbeddingStats;
      catalog_job?: CatalogJobState;
      catalog_stats?: CatalogStatus['stats'];
      catalog_schedule?: CatalogScheduleInfo;
    }>('/api/v1/admin/ai/status'),
  adminEnrichCatalogAI: (payload: { force?: boolean; fetch_lyrics?: boolean }) =>
    req<{ ok: boolean; started: boolean }>('/api/v1/admin/ai/catalog/enrich', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  adminReindexCatalogAI: (force = false) =>
    req<{ ok: boolean; started: boolean }>('/api/v1/admin/ai/catalog/reindex', {
      method: 'POST',
      body: JSON.stringify({ force }),
    }),
  castDevices: (refresh = false) =>
    req<{ devices: CastDevice[] }>(`/api/v1/cast/devices${refresh ? '?refresh=1' : ''}`),
  castStatus: () => req<CastStatus>('/api/v1/cast/status'),
  castPlay: (payload: { device_id: string; track_id: string; queue_ids?: string[] }) =>
    req<CastStatus>('/api/v1/cast/play', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  castControl: (action: string, value = 0) =>
    req<CastStatus>('/api/v1/cast/control', {
      method: 'POST',
      body: JSON.stringify({ action, value }),
    }),
  castPrepare: (trackId: string) =>
    req<{ track: TrackView; track_id: string }>('/api/v1/cast/prepare', {
      method: 'POST',
      body: JSON.stringify({ track_id: trackId }),
    }),
  adminCatalogStatus: () => req<CatalogStatus>('/api/v1/admin/catalog/status'),
  adminCatalogSync: () =>
    req<{ ok: boolean; started: boolean }>('/api/v1/admin/catalog/sync', { method: 'POST' }),
  adminUpdateCatalogConfig: (patch: { sync_enabled?: boolean; interval_hours?: number }) =>
    req<CatalogStatus>('/api/v1/admin/catalog/config', {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  extensionsStatus: () =>
    req<{
      builtin_sources: string[];
      has_builtin_importer: boolean;
      has_builtin_catalog: boolean;
      has_builtin_charts: boolean;
      has_builtin_lyrics: boolean;
      has_builtin_cover: boolean;
      has_auth_routes: boolean;
      has_media_guard: boolean;
      config: {
        referer_rules: Array<{ host_suffix: string; referer: string }>;
        endpoints: {
          lyrics_url: string;
          cover_url: string;
          catalog_url: string;
          charts_url: string;
          import_url: string;
        };
      };
    }>('/api/v1/extensions/status'),
  adminUpdateExtensions: (config: {
    referer_rules: Array<{ host_suffix: string; referer: string }>;
    endpoints: {
      lyrics_url: string;
      cover_url: string;
      catalog_url: string;
      charts_url: string;
      import_url: string;
    };
  }) =>
    req<{
      builtin_sources: string[];
      config: {
        referer_rules: Array<{ host_suffix: string; referer: string }>;
        endpoints: {
          lyrics_url: string;
          cover_url: string;
          catalog_url: string;
          charts_url: string;
          import_url: string;
        };
      };
    }>('/api/v1/admin/extensions', {
      method: 'PUT',
      body: JSON.stringify(config),
    }),
  extractorsStatus: () => req<ExtractorFullStatus>('/api/v1/extractors/status'),
  adminUpsertExtractor: (payload: ExtractorSourceConfig & { update_cookies?: boolean }) =>
    req<ExtractorFullStatus>('/api/v1/admin/extractors', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  adminDeleteExtractor: (id: string) =>
    req<ExtractorFullStatus>(`/api/v1/admin/extractors/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  adminSetPluginExtractorPerm: (id: string, allow: boolean) =>
    req<{ ok: boolean; id: string; allow_extractor: boolean }>(
      `/api/v1/admin/plugins/${encodeURIComponent(id)}/extractor-perm`,
      {
        method: 'PUT',
        body: JSON.stringify({ allow }),
      }
    ),
  adminReloadPlugins: () =>
    req<{ ok: boolean; loaded: number; plugins_dir: string }>('/api/v1/admin/plugins/reload', {
      method: 'POST',
    }),
  adminGetPluginCode: (id: string) =>
    req<{ id: string; name: string; version: string; author: string; enabled: boolean; file_path: string; code: string }>(
      `/api/v1/admin/plugins/${encodeURIComponent(id)}/code`
    ),
  adminUpdatePlugin: (id: string, code: string) =>
    req<{ plugin: SourcePlugin }>(`/api/v1/admin/plugins/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify({ code }),
    }),
};
