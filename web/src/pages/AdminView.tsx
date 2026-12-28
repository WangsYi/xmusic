import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  Disc3,
  Download,
  Heart,
  ImagePlus,
  Link2,
  ListMusic,
  Loader2,
  Lock,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
  UserPlus,
} from 'lucide-react';
import {
  AdminOverview,
  AdminScheduleItem,
  AdminUser,
  api,
  BiliGuardStatus,
  CacheJob,
  CatalogStatus,
  coverUrl,
  formatBytes,
  IndexResult,
  LogEntry,
  UserActivityItem,
} from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { useAuth } from '../store/authStore';
import { usePlayer } from '../store/playerStore';
import { CollectionsView } from './CollectionsView';
import { ImportView } from './ImportView';
import { PluginsView } from './PluginsView';
import { SettingsView } from './SettingsView';
import { AIAdminTab } from './AIAdminTab';

type SubTab = 'overview' | 'content' | 'sources' | 'ai' | 'jobs' | 'users';
type ContentSub = 'indexer' | 'collections' | 'import';
type SourcesSub = 'settings' | 'plugins';

const methodLabel: Record<string, string> = {
  view_points: '官方章节',
  desc: '简介时间轴',
  comment: '热评时间轴',
  multi_p: '多 P 合集',
  playlist: '歌单合集',
  single: '单曲',
};

function isYouTubeUrl(raw: string): boolean {
  return /(?:youtube\.com|youtu\.be|music\.youtube\.com)/i.test(raw);
}

function formatRelativeTime(ms?: number): string {
  if (!ms || ms <= 0) return '暂无活动';
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return '刚刚';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin} 分钟前`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr} 小时前`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 7) return `${diffDay} 天前`;
  const d = new Date(ms);
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function clientBadgeLabel(c?: string): string {
  switch ((c || '').toLowerCase()) {
    case 'android':
      return 'Android';
    case 'subsonic':
      return 'Subsonic';
    case 'web':
      return 'Web';
    default:
      return c || '';
  }
}

function formatUptime(sec: number): string {
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  return `${h}h ${m}m ${s}s`;
}

function jobDotColor(status: string): string {
  if (status === 'done') return 'bg-[#22C55E]';
  if (status === 'failed') return 'bg-[#FA2D48]';
  return 'bg-[#EAB308]';
}

function roleBadgeMeta(role: string): { label: string; className: string } {
  if (role === 'admin') {
    return {
      label: '管理员',
      className: 'border-[#FA2D48]/30 bg-[#FA2D48]/[0.12] text-[#FF8A9A]',
    };
  }
  if (role === 'guest') {
    return {
      label: '游客',
      className: 'border-white/[0.08] bg-white/[0.04] text-white/50',
    };
  }
  return {
    label: '用户',
    className: 'border-[#22C55E]/25 bg-[#22C55E]/[0.1] text-[#86EFAC]',
  };
}

export const AdminView: React.FC = () => {
  const { isAdmin, loading: authLoading } = useAuth();
  const { playTrack } = usePlayer();

  const [sub, setSub] = useState<SubTab>('overview');
  const [contentSub, setContentSub] = useState<ContentSub>('indexer');
  const [sourcesSub, setSourcesSub] = useState<SourcesSub>('settings');
  const [selectedCollectionId, setSelectedCollectionId] = useState<string | null>(null);

  const [overview, setOverview] = useState<AdminOverview | null>(null);
  const [schedules, setSchedules] = useState<AdminScheduleItem[]>([]);
  const [jobs, setJobs] = useState<CacheJob[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [activities, setActivities] = useState<UserActivityItem[]>([]);
  const [activityUserId, setActivityUserId] = useState('');
  const [activityKind, setActivityKind] = useState<'all' | 'play' | 'star' | 'playlist' | 'import'>('all');
  const [activityLoading, setActivityLoading] = useState(false);
  const activitySectionRef = useRef<HTMLDivElement | null>(null);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [logLevel, setLogLevel] = useState('ALL');
  const logLevelRef = useRef('ALL');
  const [loading, setLoading] = useState(true);
  const [msg, setMsg] = useState('');

  // Idle window state
  const [idleEnabled, setIdleEnabled] = useState(false);
  const [idleStart, setIdleStart] = useState(1);
  const [idleEnd, setIdleEnd] = useState(7);

  // Create user state
  const [newUser, setNewUser] = useState('');
  const [newPass, setNewPass] = useState('');
  const [newRole, setNewRole] = useState('user');
  const [pingResult, setPingResult] = useState<{ ok: boolean; text: string } | null>(null);

  // Overview ops state
  const [refreshingCharts, setRefreshingCharts] = useState(false);
  const [precachingCharts, setPrecachingCharts] = useState(false);
  const [scrapingCovers, setScrapingCovers] = useState(false);
  const [opsStatus, setOpsStatus] = useState<{ ok: boolean; text: string } | null>(null);
  const [catalogStatus, setCatalogStatus] = useState<CatalogStatus | null>(null);
  const [syncingCatalog, setSyncingCatalog] = useState(false);

  // Moved URL/BV/YouTube indexer state
  const [urlInput, setUrlInput] = useState('');
  const [forceTimeline, setForceTimeline] = useState(false);
  const [indexing, setIndexing] = useState(false);
  const [indexRes, setIndexRes] = useState<IndexResult | null>(null);
  const [indexErr, setIndexErr] = useState('');
  const [guard, setGuard] = useState<BiliGuardStatus | null>(null);
  const [resettingGuard, setResettingGuard] = useState(false);

  const loadGuard = useCallback(async () => {
    try {
      const g = await api.biliGuard();
      setGuard(g);
    } catch {
      // ignore
    }
  }, []);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [ov, jb, us, lg, cs, sc, act] = await Promise.all([
        api.adminOverview(),
        api.adminJobs(),
        api.adminUsers(),
        api.adminLogs(logLevelRef.current, 150),
        api.adminCatalogStatus().catch(() => null),
        api.adminSchedules().catch(() => null),
        api.adminActivity('', 'all', 80).catch(() => null),
      ]);
      setOverview(ov);
      setJobs(jb.jobs || []);
      setUsers(us.users || []);
      setLogs(lg.logs || []);
      if (cs) setCatalogStatus(cs);
      if (sc) setSchedules(sc.schedules || []);
      if (act) setActivities(act.activities || []);
      setGuard(ov.bili_guard);
      setIdleEnabled(Boolean(ov.bili_guard.cache_idle_window_enabled));
      setIdleStart(ov.bili_guard.cache_idle_start_hour ?? 1);
      setIdleEnd(ov.bili_guard.cache_idle_end_hour ?? 7);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!isAdmin) return;
    void loadAll();
  }, [isAdmin, loadAll]);

  useEffect(() => {
    const anyRunning =
      Boolean(catalogStatus?.running) || schedules.some((s) => s.status === 'running');
    if (!isAdmin || !anyRunning) return;
    const timer = window.setInterval(() => {
      void api
        .adminCatalogStatus()
        .then((st) => setCatalogStatus(st))
        .catch(() => {});
      void api
        .adminSchedules()
        .then((sc) => setSchedules(sc.schedules || []))
        .catch(() => {});
    }, 4000);
    return () => window.clearInterval(timer);
  }, [isAdmin, catalogStatus?.running, schedules]);

  const runScheduleAction = async (action?: string) => {
    try {
      if (action === 'refresh_charts') {
        await api.refreshCharts(undefined, true);
        flash('已触发热门榜单后台更新');
      } else if (action === 'precache_charts') {
        const res = await api.precacheCharts();
        flash(`热门榜单预缓存已排队 ${res.queued} 首`);
      } else if (action === 'sync_catalog') {
        await api.adminCatalogSync();
        flash('已触发云端发现曲库同步');
      } else if (action === 'enrich_catalog') {
        await api.adminEnrichCatalogAI({ force: false, fetch_lyrics: true });
        flash('已触发云端歌词 / AI 打标 / 向量追平');
      } else if (action === 'scrape_covers') {
        const res = await api.adminScrapeCovers(false);
        flash(`封面自动补全已排队 ${res.queued} 首`);
      } else if (action === 'toggle_cache_pause') {
        await togglePause();
        return;
      }
      const sc = await api.adminSchedules().catch(() => null);
      if (sc) setSchedules(sc.schedules || []);
    } catch (err) {
      flash(err instanceof Error ? err.message : '执行计划任务失败');
    }
  };

  const triggerCatalogSync = async () => {
    if (syncingCatalog || catalogStatus?.running) return;
    setSyncingCatalog(true);
    try {
      const res = await api.adminCatalogSync();
      flash(res.started ? '已启动发现曲库后台更新' : '发现曲库正在更新中');
      const st = await api.adminCatalogStatus();
      setCatalogStatus(st);
    } catch (err) {
      flash(err instanceof Error ? err.message : '启动曲库更新失败');
    } finally {
      setSyncingCatalog(false);
    }
  };

  const updateCatalogSchedule = async (patch: { sync_enabled?: boolean; interval_hours?: number }) => {
    try {
      const st = await api.adminUpdateCatalogConfig(patch);
      setCatalogStatus(st);
      flash('发现曲库定时更新设置已保存');
    } catch (err) {
      flash(err instanceof Error ? err.message : '保存设置失败');
    }
  };

  const flash = (text: string) => {
    setMsg(text);
    setTimeout(() => setMsg(''), 3000);
  };

  const handleResetGuard = async () => {
    setResettingGuard(true);
    try {
      const g = await api.resetBiliGuard();
      setGuard(g);
      flash('已手动重置风控冷却');
    } finally {
      setResettingGuard(false);
    }
  };

  const handleIndex = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = urlInput.trim();
    if (!trimmed) return;
    const isYT = isYouTubeUrl(trimmed);
    setIndexing(true);
    setIndexErr('');
    setIndexRes(null);
    try {
      const res = await api.indexInput(trimmed, forceTimeline);
      setIndexRes(res);
      setUrlInput('');
      flash(`已索引「${res.collection.title}」（${res.tracks.length} 首）`);
      if (!isYT) void loadGuard();
    } catch (err) {
      setIndexErr(err instanceof Error ? err.message : '索引失败');
      if (!isYT) void loadGuard();
    } finally {
      setIndexing(false);
    }
  };

  const retryFailed = async () => {
    const res = await api.adminRetryFailedJobs();
    flash(`已重新排队 ${res.retried} 个失败任务`);
    await loadAll();
  };

  const clearDone = async () => {
    const res = await api.adminClearDoneJobs();
    flash(`已清理 ${res.deleted} 条已完成任务记录`);
    await loadAll();
  };

  const triggerEvict = async () => {
    const res = await api.cacheEvict();
    flash(`LRU 清理完成，释放 ${formatBytes(res.freed_bytes)}`);
    await loadAll();
  };

  const triggerRefreshCharts = async () => {
    if (refreshingCharts) return;
    setRefreshingCharts(true);
    setOpsStatus(null);
    try {
      const res = await api.refreshCharts(undefined, false);
      const text =
        typeof res.refreshed === 'number'
          ? `热门榜单已更新（刷新 ${res.refreshed} 个榜单）`
          : '热门榜单已开始更新';
      setOpsStatus({ ok: true, text });
      flash(text);
    } catch (err) {
      setOpsStatus({
        ok: false,
        text: err instanceof Error ? err.message : '更新热门榜单失败',
      });
    } finally {
      setRefreshingCharts(false);
    }
  };

  const triggerPrecacheCharts = async () => {
    if (precachingCharts) return;
    setPrecachingCharts(true);
    setOpsStatus(null);
    try {
      const res = await api.precacheCharts();
      const text = `热门榜单预缓存已启动（排队 ${res.queued} 首）`;
      setOpsStatus({ ok: true, text });
      flash(text);
    } catch (err) {
      setOpsStatus({
        ok: false,
        text: err instanceof Error ? err.message : '启动榜单预缓存失败',
      });
    } finally {
      setPrecachingCharts(false);
    }
  };

  const triggerScrapeCovers = async () => {
    if (scrapingCovers) return;
    setScrapingCovers(true);
    setOpsStatus(null);
    try {
      const res = await api.adminScrapeCovers(true);
      const text = `全量重扫刮削封面已排队（待处理 ${res.queued} 首，含缩略图与错配纠错）`;
      setOpsStatus({ ok: true, text });
      flash(text);
    } catch (err) {
      setOpsStatus({
        ok: false,
        text: err instanceof Error ? err.message : '触发封面刮削失败',
      });
    } finally {
      setScrapingCovers(false);
    }
  };

  const togglePause = async () => {
    if (!overview) return;
    await api.updateTrafficConfig({ cache_paused: !overview.bili_guard.cache_paused });
    await loadAll();
  };

  const saveIdleWindow = async () => {
    await api.updateTrafficConfig({
      cache_idle_window_enabled: idleEnabled,
      cache_idle_start_hour: Number(idleStart),
      cache_idle_end_hour: Number(idleEnd),
    });
    flash(`闲时批量缓存窗口已${idleEnabled ? `开启 (${idleStart}:00 - ${idleEnd}:00)` : '关闭'}`);
    await loadAll();
  };

  const createUser = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newUser.trim() || !newPass.trim()) return;
    await api.adminCreateUser({
      username: newUser.trim(),
      subsonic_password: newPass.trim(),
      role: newRole,
    });
    setNewUser('');
    setNewPass('');
    flash('已创建新用户');
    await loadAll();
  };

  const toggleUser = async (u: AdminUser) => {
    await api.adminToggleUser(u.id, !u.enabled);
    await loadAll();
  };

  const deleteUser = async (u: AdminUser) => {
    if (!confirm(`确认删除用户「${u.username}」？`)) return;
    await api.adminDeleteUser(u.id);
    await loadAll();
  };

  const testUserPing = async (u: AdminUser) => {
    const res = await fetch(
      `/rest/ping.view?u=${encodeURIComponent(u.username)}&p=${encodeURIComponent(u.subsonic_password)}&v=1.16.1&c=admin-qa&f=json`
    );
    const data = await res.json();
    const ok = data?.['subsonic-response']?.status === 'ok';
    setPingResult({
      ok,
      text: ok ? `${u.username} OpenSubsonic 登录测试通过` : `${u.username} 登录失败`,
    });
  };

  const refreshActivity = useCallback(
    async (nextUid = activityUserId, nextKind = activityKind) => {
      setActivityUserId(nextUid);
      setActivityKind(nextKind);
      setActivityLoading(true);
      try {
        const res = await api.adminActivity(nextUid, nextKind, 80);
        setActivities(res.activities || []);
      } finally {
        setActivityLoading(false);
      }
    },
    [activityUserId, activityKind],
  );

  const refreshLogs = async (lvl: string) => {
    logLevelRef.current = lvl;
    setLogLevel(lvl);
    const res = await api.adminLogs(lvl, 150);
    setLogs(res.logs || []);
  };

  if (authLoading) {
    return (
      <div className="flex justify-center py-24 text-white/35">
        <Loader2 className="h-5 w-5 animate-spin" />
      </div>
    );
  }

  if (!isAdmin) {
    return (
      <div className="mx-auto flex max-w-md flex-col items-center justify-center rounded-2xl border border-white/[0.08] bg-[#141417]/92 px-6 py-16 text-center">
        <div className="flex h-12 w-12 items-center justify-center rounded-full border border-white/[0.1] bg-white/[0.06] text-white/75">
          <Lock className="h-5 w-5" />
        </div>
        <h1 className="mt-4 text-lg font-semibold tracking-tight text-[#F5F5F7]">
          需要管理员身份登录
        </h1>
        <p className="mt-2 text-xs leading-relaxed text-white/45">
          管理后台包含链接索引、音源凭据、插件热加载、缓存队列与用户权限等运维能力，请前往「我的账号」使用管理员账号登录后访问。
        </p>
      </div>
    );
  }

  if (loading && !overview) {
    return (
      <div className="flex justify-center py-24 text-white/35">
        <Loader2 className="h-5 w-5 animate-spin" />
      </div>
    );
  }

  const maxBytes = (overview?.cache.max_l2_mb || 20480) * 1024 * 1024;
  const usedPct = Math.min(100, ((overview?.cache.total_bytes || 0) / maxBytes) * 100);
  const guardRatePct = overview?.bili_guard.cache_max_per_hour
    ? Math.min(
        100,
        ((overview.bili_guard.cache_jobs_last_hour || 0) / overview.bili_guard.cache_max_per_hour) *
          100
      )
    : 0;

  return (
    <div className="min-w-0 space-y-5 pb-8">
      {/* Consolidated Console Header */}
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-[22px] font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
              管理后台
            </h1>
            {overview && (
              <span className="flex items-center gap-1.5 text-[11px] text-white/45 tabular-nums">
                <span
                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                    overview.bili_guard.circuit_open ? 'bg-[#FA2D48]' : 'bg-[#22C55E]'
                  }`}
                />
                v{overview.version} · {formatUptime(overview.uptime_sec)}
              </span>
            )}
          </div>
          <p className="mt-1 text-xs text-white/40">
            系统总览 · 内容与解析 · 音源与插件 · 缓存队列 · 用户与日志
          </p>
        </div>

        <div className="flex items-center gap-2">
          <a
            href="/api/v1/admin/export"
            className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white/[0.07] px-3.5 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.13] sm:min-h-[34px]"
          >
            <Download className="h-3.5 w-3.5 text-white/60" />
            导出备份
          </a>
          <button
            type="button"
            onClick={() => void loadAll()}
            className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white/[0.07] px-3.5 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.13] sm:min-h-[34px]"
          >
            <RefreshCw className={`h-3.5 w-3.5 text-white/60 ${loading ? 'animate-spin' : ''}`} />
            刷新
          </button>
        </div>
      </header>

      {/* Underline Sub-nav */}
      <nav className="flex flex-wrap items-center justify-between gap-3 border-b border-white/[0.07]">
        <div className="no-scrollbar flex gap-5 overflow-x-auto sm:gap-6">
          {(
            [
              ['overview', '系统总览'],
              ['content', '内容与解析'],
              ['sources', '音源与设置'],
              ['ai', 'AI 智能'],
              ['jobs', '计划任务与队列'],
              ['users', '用户与日志'],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              onClick={() => setSub(id)}
              className={`min-h-[44px] whitespace-nowrap border-b-[1.5px] pb-2.5 text-xs transition sm:min-h-0 sm:pb-3 ${
                sub === id
                  ? 'border-white font-medium text-[#F5F5F7]'
                  : 'border-transparent text-white/40 hover:text-white/75'
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        {msg && (
          <div className="mb-2 flex items-center gap-2 text-xs text-white/80">
            <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
            {msg}
          </div>
        )}
      </nav>

      {/* Overview Tab */}
      {sub === 'overview' && overview && (
        <div className="min-w-0 space-y-5">
          {/* Flat KPI strip */}
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <MetricPanel
              label="曲目 / 虚拟分轨"
              value={`${overview.counts.tracks} / ${overview.counts.virtual_slices}`}
            />
            <MetricPanel
              label="合集 / 歌单"
              value={`${overview.counts.collections} / ${overview.counts.playlists}`}
            />
            <MetricPanel
              label="标签 / 导入任务"
              value={`${overview.counts.tags} / ${overview.counts.imports}`}
            />
            <MetricPanel
              label="用户 / 24h 播放"
              value={`${overview.counts.users} / ${overview.counts.play_events_24h}`}
            />
          </div>

          {/* Storage & Bilibili Traffic Guard bars */}
          <div className="grid gap-4 lg:grid-cols-2">
            <div className="min-w-0 space-y-4 rounded-xl border border-white/[0.07] bg-white/[0.025] p-5">
              <div className="flex items-baseline justify-between gap-2">
                <span className="text-xs font-medium text-[#F5F5F7]">L2 SSD 缓存存储</span>
                <span className="font-mono text-xs text-white/50 tabular-nums">
                  {formatBytes(overview.cache.total_bytes)} / {overview.cache.max_l2_mb} MB
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.07]">
                <div
                  className={`h-full rounded-full transition-all ${
                    usedPct >= 90 ? 'bg-[#FA2D48]' : 'bg-[#F5F5F7]/85'
                  }`}
                  style={{ width: `${usedPct}%` }}
                />
              </div>
              <div className="flex flex-wrap justify-between gap-2 text-[11px] text-white/40 tabular-nums">
                <span>策略 {overview.cache.policy}</span>
                <span>固定保护 {overview.cache.pinned_count} 首</span>
                <span>
                  排队 {overview.cache.queued_jobs} · 失败 {overview.cache.failed_jobs}
                </span>
              </div>
            </div>

            <div className="min-w-0 space-y-4 rounded-xl border border-white/[0.07] bg-white/[0.025] p-5">
              <div className="flex items-baseline justify-between gap-2">
                <span className="flex items-center gap-2 text-xs font-medium text-[#F5F5F7]">
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${
                      overview.bili_guard.circuit_open ? 'bg-[#FA2D48]' : 'bg-[#22C55E]'
                    }`}
                  />
                  音源流控速率
                </span>
                <span className="font-mono text-xs text-white/50 tabular-nums">
                  {overview.bili_guard.cache_jobs_last_hour} /{' '}
                  {overview.bili_guard.cache_max_per_hour} hr⁻¹
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.07]">
                <div
                  className={`h-full rounded-full transition-all ${
                    overview.bili_guard.circuit_open || guardRatePct >= 90
                      ? 'bg-[#FA2D48]'
                      : 'bg-[#F5F5F7]/85'
                  }`}
                  style={{ width: `${guardRatePct}%` }}
                />
              </div>
              <div className="flex flex-wrap justify-between gap-2 text-[11px] text-white/40 tabular-nums">
                <span>1h API {overview.bili_guard.requests_last_hour}</span>
                <span>并发上限 {overview.bili_guard.max_concurrency}</span>
                <span>
                  限速{' '}
                  {overview.bili_guard.download_limit_kbps
                    ? `${overview.bili_guard.download_limit_kbps} KB/s`
                    : '不限'}
                </span>
              </div>
            </div>
          </div>

          {/* Runtime Strip */}
          <div className="grid grid-cols-2 divide-y divide-white/[0.06] rounded-xl border border-white/[0.07] bg-white/[0.025] sm:grid-cols-3 sm:divide-x sm:divide-y-0 lg:grid-cols-6">
            <RuntimeCell label="Go 版本" value={overview.go_version} />
            <RuntimeCell label="内存分配" value={`${overview.mem_alloc_mb.toFixed(1)} MB`} mono />
            <RuntimeCell label="Goroutines" value={String(overview.goroutines)} mono />
            <RuntimeCell label="数据库" value={overview.db_driver} />
            <RuntimeCell
              label="ffmpeg"
              value={overview.ffmpeg_available ? '已就绪' : '未安装'}
              dot={overview.ffmpeg_available ? 'bg-[#22C55E]' : 'bg-[#EAB308]'}
            />
            <RuntimeCell
              label="队列状态"
              value={overview.bili_guard.cache_paused ? '已暂停' : '运行中'}
              dot={overview.bili_guard.cache_paused ? 'bg-[#EAB308]' : 'bg-[#22C55E]'}
            />
          </div>

          {/* Compact Schedules Summary Strip */}
          {schedules.length > 0 && (
            <div className="space-y-2 rounded-xl border border-white/[0.07] bg-white/[0.025] p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-medium text-[#F5F5F7]">后台计划任务概览</span>
                <button
                  type="button"
                  onClick={() => setSub('jobs')}
                  className="text-[11px] text-[#FF8A9A] transition hover:text-[#FA2D48]"
                >
                  查看全部计划任务 ({schedules.length}) →
                </button>
              </div>
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                {schedules.map((sc) => (
                  <button
                    key={sc.id}
                    type="button"
                    onClick={() => setSub('jobs')}
                    className="rounded-xl border border-white/[0.06] bg-white/[0.02] px-3 py-2 text-left transition hover:bg-white/[0.06]"
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="truncate text-[11px] font-medium text-white/85">{sc.name}</span>
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                          sc.status === 'running'
                            ? 'bg-[#FA2D48]'
                            : sc.status === 'paused'
                              ? 'bg-[#EAB308]'
                              : sc.status === 'disabled'
                                ? 'bg-white/25'
                                : 'bg-[#22C55E]'
                        }`}
                      />
                    </div>
                    <div className="mt-1 truncate text-[10px] text-white/45">{sc.cadence}</div>
                  </button>
                ))}
              </div>
            </div>
          )}

          {/* Content Operations Controls */}
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-white/[0.07] bg-white/[0.03] px-5 py-3.5">
            <div className="min-w-0">
              <div className="text-xs font-medium text-[#F5F5F7]">内容运维</div>
              <div className="mt-0.5 text-[11px] text-white/40">
                {opsStatus ? (
                  <span
                    className={`inline-flex items-center gap-1.5 ${
                      opsStatus.ok ? 'text-white/75' : 'text-[#FF8A9A]'
                    }`}
                  >
                    <span
                      className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                        opsStatus.ok ? 'bg-[#22C55E]' : 'bg-[#FA2D48]'
                      }`}
                    />
                    {opsStatus.text}
                  </span>
                ) : (
                  '手动触发多平台榜单刷新、预缓存与曲库封面全量重扫纠错'
                )}
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={refreshingCharts}
                onClick={() => void triggerRefreshCharts()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white px-4 py-1.5 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-50 sm:min-h-[34px]"
              >
                {refreshingCharts ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <ListMusic className="h-3.5 w-3.5" />
                )}
                更新热门榜单
              </button>
              <button
                type="button"
                disabled={precachingCharts}
                onClick={() => void triggerPrecacheCharts()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.06] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.12] disabled:opacity-50 sm:min-h-[34px]"
              >
                {precachingCharts ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Download className="h-3.5 w-3.5 text-white/65" />
                )}
                缓存热门榜单
              </button>
              <button
                type="button"
                disabled={scrapingCovers}
                onClick={() => void triggerScrapeCovers()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.06] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.12] disabled:opacity-50 sm:min-h-[34px]"
              >
                {scrapingCovers ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <ImagePlus className="h-3.5 w-3.5 text-white/65" />
                )}
                批量刮削封面
              </button>
            </div>
          </div>

          {/* Discovery Catalog Scheduler Card */}
          {catalogStatus && (
            <div className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-white/[0.07] bg-white/[0.03] px-5 py-4">
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs font-medium text-[#F5F5F7]">发现推荐曲库</span>
                  <span className="rounded-full bg-white/[0.08] px-2 py-0.5 text-[11px] font-medium tabular-nums text-white/80">
                    总计 {catalogStatus.stats.total_songs} 首 · 已匹配落地{' '}
                    {catalogStatus.stats.materialized_songs} 首
                  </span>
                  {catalogStatus.running && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-[#FA2D48]/15 px-2 py-0.5 text-[10.5px] text-[#FF9DAA]">
                      <Loader2 className="h-3 w-3 animate-spin" />
                      正在拉取更新…
                    </span>
                  )}
                </div>
                <div className="text-[11px] text-white/45 tabular-nums">
                  {catalogStatus.last_sync_at > 0
                    ? `上次更新 ${new Date(catalogStatus.last_sync_at).toLocaleString('zh-CN', { hour12: false })}（+${catalogStatus.last_added} 新歌 / 更新 ${catalogStatus.last_updated}）`
                    : '尚未同步过扩展曲库，后台将自动拉取多品类歌曲元数据（播放时按需下载）'}
                  {catalogStatus.last_error ? ` · ${catalogStatus.last_error}` : ''}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2.5">
                <label className="flex cursor-pointer items-center gap-1.5 text-xs text-white/70">
                  <input
                    type="checkbox"
                    checked={catalogStatus.sync_enabled}
                    onChange={(e) => void updateCatalogSchedule({ sync_enabled: e.target.checked })}
                    className="rounded accent-[#FA2D48]"
                  />
                  定时自动更新
                </label>
                <select
                  value={catalogStatus.interval_hours}
                  disabled={!catalogStatus.sync_enabled}
                  onChange={(e) =>
                    void updateCatalogSchedule({ interval_hours: Number(e.target.value) })
                  }
                  className="h-8 rounded-lg border border-white/[0.09] bg-[#141417] px-2.5 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none disabled:opacity-45"
                >
                  <option value={2}>每 2 小时</option>
                  <option value={4}>每 4 小时</option>
                  <option value={6}>每 6 小时</option>
                  <option value={12}>每 12 小时</option>
                  <option value={24}>每 24 小时</option>
                  <option value={72}>每 3 天</option>
                </select>
                <button
                  type="button"
                  disabled={syncingCatalog || catalogStatus.running}
                  onClick={() => void triggerCatalogSync()}
                  className="flex min-h-[36px] items-center gap-1.5 rounded-full bg-white px-4 py-1.5 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-50"
                >
                  {syncingCatalog || catalogStatus.running ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <RefreshCw className="h-3.5 w-3.5" />
                  )}
                  立即更新曲库
                </button>
              </div>
            </div>
          )}

          {/* Telemetry table */}
          <div className="min-w-0 rounded-xl border border-white/[0.07] bg-white/[0.025]">
            <div className="border-b border-white/[0.07] px-5 py-3.5 text-xs font-medium text-[#F5F5F7]">
              最近收听遥测
            </div>
            {overview.recent_events.length === 0 ? (
              <div className="py-10 text-center text-xs text-white/35">暂无收听事件</div>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-white/[0.06] text-[11px] font-normal text-white/40">
                    <tr>
                      <th className="px-5 py-2.5 font-normal">时间</th>
                      <th className="px-3 py-2.5 font-normal">Track ID</th>
                      <th className="px-3 py-2.5 font-normal">结束原因</th>
                      <th className="px-3 py-2.5 font-normal text-right">完成度</th>
                      <th className="px-5 py-2.5 font-normal text-right">客户端</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-white/[0.05] text-white/75">
                    {overview.recent_events.map((ev) => (
                      <tr key={ev.id} className="transition hover:bg-white/[0.025]">
                        <td className="whitespace-nowrap px-5 py-2.5 font-mono text-[11px] text-white/45 tabular-nums">
                          {new Date(ev.started_at).toLocaleString()}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] text-[#F5F5F7]">
                          {ev.track_id}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 text-[11px] text-white/55">
                          {ev.end_reason}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 text-right font-mono text-[11px] tabular-nums">
                          {Math.round(ev.completion_ratio * 100)}%
                        </td>
                        <td className="whitespace-nowrap px-5 py-2.5 text-right text-[11px] text-white/45">
                          {ev.client_type}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </div>
      )}

      {/* Content & Indexing Tab */}
      {sub === 'content' && (
        <div className="min-w-0 space-y-5">
          <div className="no-scrollbar flex gap-2 overflow-x-auto pb-1">
            {(
              [
                ['indexer', '链接解析与索引'],
                ['collections', '合集分轨编辑'],
                ['import', '歌单导入'],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setContentSub(id)}
                className={`min-h-[44px] shrink-0 whitespace-nowrap rounded-full px-4 text-xs transition sm:min-h-[34px] ${
                  contentSub === id
                    ? 'bg-white font-medium text-black'
                    : 'border border-white/[0.08] bg-white/[0.03] text-white/55 hover:bg-white/[0.08] hover:text-[#F5F5F7]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          {contentSub === 'indexer' && (
            <div className="min-w-0 space-y-4">
              {guard?.circuit_open && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.08] px-4 py-3 text-[13px]">
                  <div className="flex min-w-0 items-center gap-2.5 text-white/85">
                    <span className="h-2 w-2 shrink-0 rounded-full bg-[#FA2D48]" />
                    <span className="break-words">
                      音源风控冷却中 · 剩余{' '}
                      <span className="font-medium tabular-nums text-[#F5F5F7]">
                        {guard.remaining_sec}s
                      </span>
                      {guard.last_risk_msg ? ` · ${guard.last_risk_msg}` : ''}
                    </span>
                  </div>
                  <button
                    type="button"
                    disabled={resettingGuard}
                    onClick={() => void handleResetGuard()}
                    className="flex min-h-[44px] shrink-0 items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.08] px-3.5 py-1.5 text-[12px] text-white/90 transition hover:bg-white/[0.14] disabled:opacity-50 sm:min-h-[36px]"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    手动重置
                  </button>
                </div>
              )}

              <section className="min-w-0 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5 backdrop-blur-2xl sm:p-6">
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-[15px] font-semibold text-[#F5F5F7]">
                      链接解析与合集索引
                    </h2>
                    <p className="mt-0.5 text-[12px] text-white/40">
                      支持单曲 · 多 P 合集 · 歌单 · MV · 官方章节 / 简介 / 热评时间轴
                    </p>
                  </div>
                  {guard && !guard.circuit_open && (
                    <span className="flex items-center gap-1.5 text-[11px] text-white/45 tabular-nums">
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                          guard.cache_paused ? 'bg-amber-400' : 'bg-[#22C55E]'
                        }`}
                      />
                      {guard.cache_paused ? '后台缓存已暂停' : '音源通道正常'} ·{' '}
                      {guard.requests_last_hour} 次/时
                    </span>
                  )}
                </div>

                <form
                  onSubmit={handleIndex}
                  className="flex flex-col gap-3 sm:flex-row sm:items-center"
                >
                  <div className="relative min-w-0 flex-1">
                    <Link2 className="absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-white/35" />
                    <input
                      type="text"
                      value={urlInput}
                      onChange={(e) => setUrlInput(e.target.value)}
                      placeholder="粘贴已配置音源或插件支持的链接（单曲、多 P 合集、歌单或 source_id:id）"
                      className="min-h-[44px] w-full rounded-xl border border-white/[0.08] bg-white/[0.04] py-2.5 pl-10 pr-4 text-[14px] text-[#F5F5F7] placeholder-white/30 backdrop-blur-xl transition focus:border-white/25 focus:bg-white/[0.06] focus:outline-none sm:min-h-0"
                    />
                  </div>
                  <label className="flex min-h-[44px] cursor-pointer select-none items-center gap-2 px-1 text-[12px] text-white/50 hover:text-white/80 sm:min-h-[36px]">
                    <input
                      type="checkbox"
                      checked={forceTimeline}
                      onChange={(e) => setForceTimeline(e.target.checked)}
                      className="h-4 w-4 rounded accent-[#FA2D48] sm:h-3.5 sm:w-3.5"
                    />
                    强制解析时间轴
                  </label>
                  <button
                    type="submit"
                    disabled={indexing || !urlInput.trim()}
                    className="flex min-h-[44px] shrink-0 items-center justify-center gap-1.5 rounded-full bg-white px-5 py-2.5 text-[13px] font-semibold text-black transition hover:bg-white/90 disabled:opacity-40 sm:min-h-0"
                  >
                    {indexing ? (
                      <Loader2 className="h-4 w-4 animate-spin" />
                    ) : (
                      <Plus className="h-4 w-4" />
                    )}
                    智能索引
                  </button>
                </form>

                {indexErr && (
                  <div className="mt-3 break-words rounded-xl border border-[#FA2D48]/20 bg-[#FA2D48]/10 px-3.5 py-2 text-[12px] text-[#FF8A9A]">
                    {indexErr}
                  </div>
                )}

                {indexRes && (
                  <div className="mt-4 flex flex-wrap items-center justify-between gap-4 border-t border-white/[0.07] pt-4">
                    <div className="flex min-w-0 items-center gap-3.5">
                      <CoverArt
                        src={coverUrl(indexRes.collection.cover_url)}
                        title={indexRes.collection.title}
                        seed={indexRes.collection.id || indexRes.collection.title}
                        rounded="lg"
                        className="h-12 w-12 shrink-0"
                      />
                      <div className="min-w-0">
                        <div className="truncate text-[14px] font-medium text-[#F5F5F7]">
                          {indexRes.collection.title}
                        </div>
                        <div className="mt-0.5 text-[12px] text-white/45">
                          已入库 {indexRes.tracks.length} 首 ·{' '}
                          {indexRes.collection.source_id ? `${indexRes.collection.source_id} · ` : ''}
                          {methodLabel[indexRes.parse_method] || indexRes.parse_method}
                        </div>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      {indexRes.tracks.length > 0 && (
                        <button
                          type="button"
                          onClick={() => playTrack(indexRes.tracks[0], indexRes.tracks)}
                          className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white px-4 py-1.5 text-[12px] font-semibold text-black transition hover:bg-white/90 sm:min-h-[34px]"
                        >
                          <Play className="h-3.5 w-3.5 fill-current" />
                          立即播放
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => {
                          setSelectedCollectionId(indexRes.collection.id);
                          setContentSub('collections');
                        }}
                        className="flex min-h-[44px] items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.06] px-3.5 py-1.5 text-[12px] font-medium text-white/85 transition hover:bg-white/[0.12] sm:min-h-[34px]"
                      >
                        <Disc3 className="h-3.5 w-3.5" />
                        查看分轨
                      </button>
                    </div>
                  </div>
                )}
              </section>
            </div>
          )}

          {contentSub === 'collections' && (
            <div className="min-w-0">
              <CollectionsView
                selectedId={selectedCollectionId}
                onSelect={setSelectedCollectionId}
              />
            </div>
          )}

          {contentSub === 'import' && (
            <div className="min-w-0">
              <ImportView />
            </div>
          )}
        </div>
      )}

      {/* Sources & Settings Tab */}
      {sub === 'sources' && (
        <div className="min-w-0 space-y-5">
          <div className="no-scrollbar flex gap-2 overflow-x-auto pb-1">
            {(
              [
                ['settings', '音源与系统设置'],
                ['plugins', '自定义 JS 插件'],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setSourcesSub(id)}
                className={`min-h-[44px] shrink-0 whitespace-nowrap rounded-full px-4 text-xs transition sm:min-h-[34px] ${
                  sourcesSub === id
                    ? 'bg-white font-medium text-black'
                    : 'border border-white/[0.08] bg-white/[0.03] text-white/55 hover:bg-white/[0.08] hover:text-[#F5F5F7]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          {sourcesSub === 'settings' ? (
            <div className="min-w-0">
              <SettingsView />
            </div>
          ) : (
            <div className="min-w-0">
              <PluginsView />
            </div>
          )}
        </div>
      )}

      {/* Jobs & Schedules Tab */}
      {sub === 'jobs' && overview && (
        <div className="min-w-0 space-y-5">
          {/* Background Schedules Dashboard */}
          <section className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="text-sm font-semibold text-[#F5F5F7]">后台计划任务看板</h2>
                <p className="mt-0.5 text-[11px] text-white/45">
                  统一查看榜单更新、预缓存、云端曲库同步、歌词 / AI 打标 / 向量自动追平的执行节奏与下次时间
                </p>
              </div>
              <button
                type="button"
                onClick={() => void api.adminSchedules().then((sc) => setSchedules(sc.schedules || [])).catch(() => {})}
                className="inline-flex min-h-[34px] items-center gap-1.5 rounded-full bg-white/[0.07] px-3.5 text-xs text-white/80 transition hover:bg-white/[0.13]"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                刷新状态
              </button>
            </div>
            <div className="grid gap-3 md:grid-cols-2">
              {schedules.map((sc) => {
                const badgeMap: Record<string, { label: string; cls: string }> = {
                  running: { label: '运行中', cls: 'bg-[#FA2D48]/15 text-[#FF9DAA]' },
                  scheduled: { label: '定时待命', cls: 'bg-[#22C55E]/15 text-[#86EFAC]' },
                  completed: { label: '已完成', cls: 'bg-white/[0.09] text-white/75' },
                  paused: { label: '已暂停', cls: 'bg-[#EAB308]/15 text-[#FDE047]' },
                  disabled: { label: '未启用', cls: 'bg-white/[0.06] text-white/45' },
                };
                const badge = badgeMap[sc.status] || badgeMap.scheduled;
                const fmtTs = (ts: number) => {
                  if (!ts || ts <= 0) return '—';
                  const d = new Date(ts);
                  const hh = String(d.getHours()).padStart(2, '0');
                  const mm = String(d.getMinutes()).padStart(2, '0');
                  return `${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
                };
                const fmtNext = (ts: number) => {
                  if (!ts || ts <= 0) return '实时 / 手动';
                  const diffMin = Math.round((ts - Date.now()) / 60000);
                  if (diffMin <= 0) return '即将执行';
                  if (diffMin < 60) return `${diffMin} 分钟后 (${fmtTs(ts)})`;
                  return `${Math.floor(diffMin / 60)}h ${diffMin % 60}m 后 (${fmtTs(ts)})`;
                };
                return (
                  <div
                    key={sc.id}
                    className="flex flex-col justify-between gap-3 rounded-2xl border border-white/[0.08] bg-[#141417]/80 p-4"
                  >
                    <div className="space-y-1.5">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="truncate text-[13.5px] font-semibold text-[#F5F5F7]">
                            {sc.name}
                          </div>
                          <div className="text-[11px] text-white/45">{sc.cadence}</div>
                        </div>
                        <span className={`shrink-0 rounded-full px-2.5 py-0.5 text-[10.5px] font-medium ${badge.cls}`}>
                          {badge.label}
                        </span>
                      </div>
                      <div className="font-mono text-[11.5px] tabular-nums text-white/85">
                        {sc.progress}
                      </div>
                      {sc.pct > 0 && (
                        <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.08]">
                          <div className="h-full rounded-full bg-[#FA2D48] transition-all" style={{ width: `${Math.min(100, sc.pct)}%` }} />
                        </div>
                      )}
                      <div className="text-[11px] text-white/48">{sc.detail}</div>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-white/[0.06] pt-2.5 text-[10.5px] text-white/45 tabular-nums">
                      <div className="space-x-3">
                        <span>上次：{fmtTs(sc.last_run_at)}</span>
                        <span>下次：{fmtNext(sc.next_run_at)}</span>
                      </div>
                      {sc.action && (
                        <button
                          type="button"
                          onClick={() => void runScheduleAction(sc.action)}
                          className="rounded-full bg-white/[0.08] px-3 py-1 text-[11px] font-medium text-[#F5F5F7] transition hover:bg-white/[0.16]"
                        >
                          {sc.action === 'toggle_cache_pause'
                            ? overview.bili_guard.cache_paused
                              ? '恢复'
                              : '暂停'
                            : '立即执行'}
                        </button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          </section>

          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <h3 className="text-xs font-semibold text-white/70">L2 音频缓存任务队列</h3>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => void togglePause()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14] sm:min-h-[34px]"
              >
                {overview.bili_guard.cache_paused ? (
                  <Play className="h-3.5 w-3.5" />
                ) : (
                  <Pause className="h-3.5 w-3.5" />
                )}
                {overview.bili_guard.cache_paused ? '恢复队列' : '暂停队列'}
              </button>
              <button
                type="button"
                onClick={() => void retryFailed()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white px-4 py-1.5 text-xs font-medium text-black transition hover:bg-white/90 sm:min-h-[34px]"
              >
                <RotateCcw className="h-3.5 w-3.5" />
                重试失败任务
              </button>
              <button
                type="button"
                onClick={() => void clearDone()}
                className="flex min-h-[44px] items-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14] sm:min-h-[34px]"
              >
                <Trash2 className="h-3.5 w-3.5 text-white/55" />
                清理已完成
              </button>
              <button
                type="button"
                onClick={() => void triggerEvict()}
                className="min-h-[44px] rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14] sm:min-h-[34px]"
              >
                触发 LRU 清理
              </button>
            </div>
          </div>

          {/* Idle window */}
          <div className="flex flex-wrap items-center gap-4 rounded-xl border border-white/[0.07] bg-white/[0.025] px-4 py-3 text-xs">
            <label className="flex min-h-[36px] cursor-pointer items-center gap-2 text-white/75">
              <input
                type="checkbox"
                checked={idleEnabled}
                onChange={(e) => setIdleEnabled(e.target.checked)}
                className="rounded accent-[#FA2D48]"
              />
              闲时批量缓存窗口（仅限制低优先级导入任务）
            </label>
            <div className="flex items-center gap-1.5 text-white/55 tabular-nums">
              <input
                type="number"
                min={0}
                max={23}
                value={idleStart}
                onChange={(e) => setIdleStart(Number(e.target.value))}
                className="w-14 rounded-lg border border-white/[0.08] bg-white/[0.04] px-2 py-1 font-mono text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              />
              <span>:00 —</span>
              <input
                type="number"
                min={0}
                max={23}
                value={idleEnd}
                onChange={(e) => setIdleEnd(Number(e.target.value))}
                className="w-14 rounded-lg border border-white/[0.08] bg-white/[0.04] px-2 py-1 font-mono text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              />
              <span>:00</span>
            </div>
            <button
              type="button"
              onClick={() => void saveIdleWindow()}
              className="min-h-[40px] rounded-full bg-white/[0.09] px-3.5 py-1 text-xs text-[#F5F5F7] transition hover:bg-white/[0.16] sm:min-h-[32px]"
            >
              保存窗口
            </button>
          </div>

          {/* Jobs Table */}
          <div className="overflow-x-auto rounded-xl border border-white/[0.07] bg-white/[0.025]">
            {jobs.length === 0 ? (
              <div className="py-12 text-center text-xs text-white/35">缓存任务队列为空</div>
            ) : (
              <table className="w-full text-left text-xs">
                <thead className="border-b border-white/[0.06] text-[11px] font-normal text-white/40">
                  <tr>
                    <th className="px-5 py-2.5 font-normal">状态</th>
                    <th className="px-3 py-2.5 font-normal">Track / Asset</th>
                    <th className="px-3 py-2.5 font-normal">优先级</th>
                    <th className="px-3 py-2.5 font-normal">重试</th>
                    <th className="px-5 py-2.5 font-normal">错误信息</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-white/[0.05] text-white/75">
                  {jobs.map((j) => (
                    <tr key={j.id} className="transition hover:bg-white/[0.025]">
                      <td className="whitespace-nowrap px-5 py-2.5">
                        <span className="inline-flex items-center gap-2 font-mono text-[11px] text-[#F5F5F7]">
                          <span className={`h-1.5 w-1.5 rounded-full ${jobDotColor(j.status)}`} />
                          {j.status}
                        </span>
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px]">
                        {j.track_id || j.asset_id}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] text-white/55 tabular-nums">
                        {j.priority}
                      </td>
                      <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] text-white/55 tabular-nums">
                        {j.attempts}
                      </td>
                      <td className="px-5 py-2.5 text-[11px] text-white/45">
                        {j.last_error ? (
                          <span className="text-[#FA2D48]/85">{j.last_error}</span>
                        ) : (
                          '—'
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        </div>
      )}

      {/* Users & Logs Tab */}
      {sub === 'ai' && <AIAdminTab />}

      {sub === 'users' && (
        <div className="min-w-0 space-y-6">
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-sm font-semibold text-[#F5F5F7]">用户与权限</h2>
              <span className="text-[11px] text-white/40 tabular-nums">
                共 {users.length} 个账号
              </span>
            </div>

            <form
              onSubmit={createUser}
              className="grid gap-2.5 rounded-xl border border-white/[0.07] bg-white/[0.025] p-4 sm:grid-cols-4"
            >
              <input
                value={newUser}
                onChange={(e) => setNewUser(e.target.value)}
                placeholder="用户名（如 alice）"
                className="min-h-[44px] min-w-0 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none sm:min-h-0"
              />
              <input
                value={newPass}
                onChange={(e) => setNewPass(e.target.value)}
                placeholder="OpenSubsonic 密码"
                className="min-h-[44px] min-w-0 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none sm:min-h-0"
              />
              <select
                value={newRole}
                onChange={(e) => setNewRole(e.target.value)}
                className="min-h-[44px] min-w-0 rounded-xl border border-white/[0.08] bg-[#141417] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none sm:min-h-0"
              >
                <option value="user">普通用户 (user)</option>
                <option value="admin">管理员 (admin)</option>
              </select>
              <button
                type="submit"
                disabled={!newUser.trim() || !newPass.trim()}
                className="flex min-h-[44px] items-center justify-center gap-1.5 rounded-full bg-white px-4 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40 sm:min-h-0"
              >
                <UserPlus className="h-3.5 w-3.5" />
                添加用户
              </button>
            </form>

            {pingResult && (
              <div className="flex items-center gap-2 px-1 text-xs text-white/80">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    pingResult.ok ? 'bg-[#22C55E]' : 'bg-[#FA2D48]'
                  }`}
                />
                {pingResult.text}
              </div>
            )}

            <div className="overflow-x-auto rounded-xl border border-white/[0.07] bg-white/[0.025]">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-white/[0.06] text-[11px] font-normal text-white/40">
                  <tr>
                    <th className="px-4 py-2.5 font-normal">用户名</th>
                    <th className="px-3 py-2.5 font-normal">角色</th>
                    <th className="px-3 py-2.5 font-normal">近期活跃与统计</th>
                    <th className="px-3 py-2.5 font-normal">状态</th>
                    <th className="px-4 py-2.5 font-normal text-right">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-white/[0.05] text-[#F5F5F7]">
                  {users.map((u) => {
                    const badge = roleBadgeMeta(u.role);
                    const isFiltered = activityUserId === u.id;
                    return (
                      <tr
                        key={u.id}
                        className={`transition ${isFiltered ? 'bg-white/[0.06]' : 'hover:bg-white/[0.025]'}`}
                      >
                        <td className="whitespace-nowrap px-4 py-3 font-medium">
                          {u.username}
                          <div className="font-mono text-[10px] font-normal text-white/30">
                            {u.id}
                          </div>
                        </td>
                        <td className="whitespace-nowrap px-3 py-3">
                          <span
                            className={`inline-flex items-center rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${badge.className}`}
                          >
                            {badge.label}
                          </span>
                        </td>
                        <td className="px-3 py-3">
                          <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-white/75">
                            <span>{formatRelativeTime(u.last_active_at)}</span>
                            {u.last_client && (
                              <span className="rounded bg-white/[0.08] px-1.5 py-0.5 text-[10px] text-white/60">
                                {clientBadgeLabel(u.last_client)}
                              </span>
                            )}
                          </div>
                          <div className="mt-0.5 text-[10.5px] text-white/45 tabular-nums">
                            播放 {u.play_count ?? 0} · 红心 {u.starred_count ?? 0} · 歌单{' '}
                            {u.playlist_count ?? 0}
                            {(u.import_count ?? 0) > 0 ? ` · 导入 ${u.import_count}` : ''}
                          </div>
                          {u.last_track_title && (
                            <div className="mt-0.5 max-w-[220px] truncate text-[10.5px] text-white/40">
                              最近：{u.last_track_title}
                              {u.last_track_artist ? ` - ${u.last_track_artist}` : ''}
                            </div>
                          )}
                        </td>
                        <td className="whitespace-nowrap px-3 py-3">
                          <span className="inline-flex items-center gap-1.5 text-[11px] text-white/60">
                            <span
                              className={`h-1.5 w-1.5 rounded-full ${
                                u.enabled ? 'bg-[#22C55E]' : 'bg-white/25'
                              }`}
                            />
                            {u.enabled ? '启用' : '禁用'}
                          </span>
                        </td>
                        <td className="whitespace-nowrap px-4 py-3 text-right space-x-1.5">
                          <button
                            type="button"
                            onClick={() => {
                              const nextUid = isFiltered ? '' : u.id;
                              void refreshActivity(nextUid, activityKind);
                              if (nextUid) {
                                activitySectionRef.current?.scrollIntoView({
                                  behavior: 'smooth',
                                  block: 'start',
                                });
                              }
                            }}
                            className={`rounded-lg px-2.5 py-1 text-[11px] transition ${
                              isFiltered
                                ? 'bg-[#FA2D48]/20 text-[#FF8A9A]'
                                : 'bg-white/[0.07] text-white/80 hover:bg-white/[0.14]'
                            }`}
                          >
                            {isFiltered ? '全部活动' : '看活动'}
                          </button>
                          <button
                            type="button"
                            onClick={() => void testUserPing(u)}
                            className="rounded-lg bg-white/[0.07] px-2.5 py-1 text-[11px] text-white/80 transition hover:bg-white/[0.14]"
                          >
                            Subsonic
                          </button>
                          <button
                            type="button"
                            onClick={() => void toggleUser(u)}
                            className="rounded-lg bg-white/[0.07] px-2.5 py-1 text-[11px] text-white/80 transition hover:bg-white/[0.14]"
                          >
                            {u.enabled ? '禁用' : '启用'}
                          </button>
                          <button
                            type="button"
                            onClick={() => void deleteUser(u)}
                            className="rounded-lg px-2.5 py-1 text-[11px] text-white/40 transition hover:bg-white/[0.07] hover:text-[#FA2D48]"
                          >
                            删除
                          </button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>

          {/* Recent User Activity Timeline */}
          <div ref={activitySectionRef} className="space-y-3 border-t border-white/[0.07] pt-5">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex flex-wrap items-center gap-2.5">
                <div className="flex items-center gap-2">
                  <Activity className="h-4 w-4 text-[#FA2D48]" />
                  <h2 className="text-sm font-semibold text-[#F5F5F7]">用户近期活动</h2>
                </div>
                {activityUserId && (
                  <button
                    type="button"
                    onClick={() => void refreshActivity('', activityKind)}
                    className="inline-flex items-center gap-1 rounded-full border border-[#FA2D48]/35 bg-[#FA2D48]/15 px-2.5 py-0.5 text-[11px] text-[#FF8A9A] hover:bg-[#FA2D48]/25"
                  >
                    仅看：{users.find((x) => x.id === activityUserId)?.username || activityUserId} ×
                  </button>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {(
                  [
                    ['all', '全部'],
                    ['play', '听歌'],
                    ['star', '收藏'],
                    ['playlist', '歌单'],
                    ['import', '导入'],
                  ] as const
                ).map(([k, label]) => (
                  <button
                    key={k}
                    type="button"
                    onClick={() => void refreshActivity(activityUserId, k)}
                    className={`rounded-full px-3 py-1 text-[11px] transition ${
                      activityKind === k
                        ? 'bg-white/[0.16] font-medium text-[#F5F5F7]'
                        : 'text-white/45 hover:bg-white/[0.06] hover:text-white/80'
                    }`}
                  >
                    {label}
                  </button>
                ))}
                <button
                  type="button"
                  disabled={activityLoading}
                  onClick={() => void refreshActivity(activityUserId, activityKind)}
                  className="inline-flex items-center gap-1 rounded-full border border-white/[0.08] bg-white/[0.05] px-2.5 py-1 text-[11px] text-white/75 transition hover:bg-white/[0.12] disabled:opacity-50"
                >
                  <RefreshCw className={`h-3 w-3 ${activityLoading ? 'animate-spin' : ''}`} />
                  刷新
                </button>
              </div>
            </div>

            <div className="max-h-[26rem] divide-y divide-white/[0.05] overflow-y-auto rounded-xl border border-white/[0.07] bg-white/[0.025]">
              {activityLoading && activities.length === 0 ? (
                <div className="flex items-center justify-center py-10 text-xs text-white/40">
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  加载中…
                </div>
              ) : activities.length === 0 ? (
                <div className="py-10 text-center text-xs text-white/35">暂无用户活动记录</div>
              ) : (
                activities.map((act) => {
                  const uBadge = roleBadgeMeta(act.user_role);
                  const iconBox =
                    act.kind === 'star'
                      ? 'bg-[#FA2D48]/15 text-[#FA2D48]'
                      : act.kind === 'playlist'
                        ? 'bg-sky-500/15 text-sky-300'
                        : act.kind === 'import'
                          ? 'bg-emerald-500/15 text-emerald-300'
                          : 'bg-white/[0.08] text-white/80';
                  return (
                    <div
                      key={act.id}
                      className="flex items-center justify-between gap-3 px-4 py-2.5 text-xs transition hover:bg-white/[0.03]"
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <div
                          className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${iconBox}`}
                        >
                          {act.kind === 'star' ? (
                            <Heart className="h-3.5 w-3.5 fill-current" />
                          ) : act.kind === 'playlist' ? (
                            <ListMusic className="h-3.5 w-3.5" />
                          ) : act.kind === 'import' ? (
                            <Download className="h-3.5 w-3.5" />
                          ) : (
                            <Play className="ml-0.5 h-3.5 w-3.5 fill-current" />
                          )}
                        </div>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => void refreshActivity(act.user_id, activityKind)}
                              className="font-medium text-[#F5F5F7] hover:underline"
                            >
                              {act.username}
                            </button>
                            <span
                              className={`rounded-full border px-1.5 py-0 text-[9.5px] ${uBadge.className}`}
                            >
                              {uBadge.label}
                            </span>
                            <span className="truncate text-white/85">{act.title}</span>
                            {act.subtitle && (
                              <span className="truncate text-[11px] text-white/45">
                                · {act.subtitle}
                              </span>
                            )}
                          </div>
                          <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[10.5px] text-white/45">
                            <span>{act.detail}</span>
                            {act.client_type && (
                              <span className="rounded bg-white/[0.06] px-1.5 py-0 text-[10px] text-white/55">
                                {clientBadgeLabel(act.client_type)}
                              </span>
                            )}
                          </div>
                        </div>
                      </div>
                      <div
                        className="shrink-0 text-right text-[11px] text-white/40 tabular-nums"
                        title={new Date(act.timestamp).toLocaleString()}
                      >
                        {formatRelativeTime(act.timestamp)}
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          </div>

          {/* Live Logs Section */}
          <div className="space-y-3 border-t border-white/[0.07] pt-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-3">
                <h2 className="text-sm font-semibold text-[#F5F5F7]">实时运行日志</h2>
                <div className="flex gap-1.5">
                  {['ALL', 'INFO', 'WARN', 'ERROR'].map((lvl) => (
                    <button
                      key={lvl}
                      type="button"
                      onClick={() => void refreshLogs(lvl)}
                      className={`rounded-full px-3.5 py-1 font-mono text-[11px] transition ${
                        logLevel === lvl
                          ? 'bg-white/[0.14] font-medium text-[#F5F5F7]'
                          : 'text-white/40 hover:bg-white/[0.06] hover:text-white/75'
                      }`}
                    >
                      {lvl}
                    </button>
                  ))}
                </div>
              </div>
              <div className="flex items-center gap-3">
                <span className="font-mono text-[11px] text-white/35 tabular-nums">
                  {logs.length} lines
                </span>
                <a
                  href="/api/v1/admin/export"
                  className="inline-flex items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.05] px-3 py-1 text-[11px] text-white/80 transition hover:bg-white/[0.12]"
                >
                  <Download className="h-3 w-3" />
                  导出备份
                </a>
              </div>
            </div>

            <div className="max-h-[28rem] overflow-auto rounded-xl border border-white/[0.07] bg-[#09090B] p-4 font-mono text-[11px] leading-relaxed">
              {logs.length === 0 ? (
                <div className="py-8 text-center text-white/30">暂无日志</div>
              ) : (
                logs.map((l, i) => (
                  <div
                    key={i}
                    className="whitespace-pre-wrap break-all border-b border-white/[0.04] py-1.5 last:border-b-0"
                  >
                    <span className="text-white/30 tabular-nums">{l.time}</span>{' '}
                    <span
                      className={
                        l.level === 'ERROR'
                          ? 'text-[#FA2D48]'
                          : l.level === 'WARN'
                            ? 'text-[#EAB308]'
                            : 'text-[#22C55E]'
                      }
                    >
                      {l.level.padEnd(5, ' ')}
                    </span>{' '}
                    <span className="text-[#F5F5F7]/90">{l.msg}</span>
                    {l.attrs && <span className="ml-2 text-white/35">{l.attrs}</span>}
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

const MetricPanel: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div className="min-w-0 rounded-xl border border-white/[0.07] bg-white/[0.025] p-4">
    <div className="text-[11px] text-white/40">{label}</div>
    <div className="mt-1.5 truncate text-xl font-semibold tracking-tight text-[#F5F5F7] tabular-nums">
      {value}
    </div>
  </div>
);

const RuntimeCell: React.FC<{ label: string; value: string; mono?: boolean; dot?: string }> = ({
  label,
  value,
  mono,
  dot,
}) => (
  <div className="min-w-0 px-4 py-3">
    <div className="text-[10px] tracking-wide text-white/35">{label}</div>
    <div
      className={`mt-1 flex items-center gap-1.5 text-xs text-[#F5F5F7] ${
        mono ? 'font-mono tabular-nums' : ''
      }`}
    >
      {dot && <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dot}`} />}
      <span className="truncate">{value}</span>
    </div>
  </div>
);
