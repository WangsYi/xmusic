import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ChevronDown, Loader2, ListMusic, Play, Search, X } from 'lucide-react';
import {
  api,
  BiliSearchItem,
  coverUrl,
  formatTime,
  PlatformChart,
  PlatformChartDetail,
  PlatformChartItem,
  Playlist,
  SourceInfo,
  TrackView,
} from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { usePlayer } from '../store/playerStore';
import { getSWRCache, setSWRCache } from '../utils/swrCache';

interface DiscoverViewProps {
  onOpenCollection?: (id: string) => void;
}

const PLATFORM_TABS: Array<{ id: string; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'netease', label: '网易云' },
  { id: 'qq', label: 'QQ音乐' },
  { id: 'douyin', label: '抖音' },
  { id: 'apple', label: 'Apple Music' },
  { id: 'bilibili', label: 'B站' },
];

const PLATFORM_LABEL: Record<string, string> = {
  netease: '网易云音乐',
  qq: 'QQ音乐',
  douyin: '抖音',
  apple: 'Apple Music',
  bilibili: 'B站音乐',
};

const PLATFORM_SHORT: Record<string, string> = {
  netease: '网易云',
  qq: 'QQ音乐',
  douyin: '抖音',
  apple: 'Apple Music',
  bilibili: 'B站',
};

function formatUpdatedAt(ms?: number): string {
  if (!ms || ms <= 0) return '尚未更新';
  const diffSec = Math.floor((Date.now() - ms) / 1000);
  if (diffSec < 60) return '刚刚更新';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin} 分钟前更新`;
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) return `${diffHour} 小时前更新`;
  const d = new Date(ms);
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  const dd = String(d.getDate()).padStart(2, '0');
  const hh = String(d.getHours()).padStart(2, '0');
  const mi = String(d.getMinutes()).padStart(2, '0');
  return `${mm}-${dd} ${hh}:${mi} 更新`;
}

export const DiscoverView: React.FC<DiscoverViewProps> = () => {
  const { playTrack, currentTrack } = usePlayer();

  // Synchronously seed charts & active detail from SWR cache for 0ms instant paint
  const [initialCache] = useState(() => {
    const list = getSWRCache<PlatformChart[]>('charts:list') || [];
    const firstId = list[0]?.id || '';
    const detail = firstId
      ? getSWRCache<PlatformChartDetail>(`charts:detail:${firstId}`)
      : null;
    return { list, firstId, detail };
  });

  // Multi-platform hot charts state
  const [charts, setCharts] = useState<PlatformChart[]>(initialCache.list);
  const [chartsLoading, setChartsLoading] = useState(initialCache.list.length === 0);
  const [chartPlatform, setChartPlatform] = useState('all');
  const [selectedChartId, setSelectedChartId] = useState<string>(initialCache.firstId);
  const [chartDetail, setChartDetail] = useState<PlatformChartDetail | null>(initialCache.detail);
  const [detailLoading, setDetailLoading] = useState(false);
  const [chartErr, setChartErr] = useState('');
  const [chartNotice, setChartNotice] = useState('');
  const [chartPlayErr, setChartPlayErr] = useState('');
  const [playingItemId, setPlayingItemId] = useState<string | null>(null);
  const chartDetailReqSeq = useRef(0);
  const prefetchedChartIds = useRef<Set<string>>(new Set());
  const inflightChartIds = useRef<Set<string>>(new Set());
  const noticeTimerRef = useRef<number | null>(null);

  // Unified listener search state (local library + enabled sources/plugins)
  const [sources, setSources] = useState<SourceInfo[]>([]);
  const [activeSource, setActiveSource] = useState<string>('local');
  const [searchOpen, setSearchOpen] = useState(false);
  const [keyword, setKeyword] = useState('');
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const [searching, setSearching] = useState(false);
  const [hasSearched, setHasSearched] = useState(false);
  const [results, setResults] = useState<BiliSearchItem[]>([]);
  const [searchPage, setSearchPage] = useState(1);
  const [searchHasMore, setSearchHasMore] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [loadMoreErr, setLoadMoreErr] = useState('');
  const [localTracks, setLocalTracks] = useState<TrackView[]>([]);
  const [localPlaylists, setLocalPlaylists] = useState<Playlist[]>([]);
  const [searchErr, setSearchErr] = useState('');
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const showChartNotice = useCallback((text: string) => {
    setChartNotice(text);
    if (noticeTimerRef.current) window.clearTimeout(noticeTimerRef.current);
    noticeTimerRef.current = window.setTimeout(() => setChartNotice(''), 3500);
  }, []);

  useEffect(() => {
    return () => {
      if (noticeTimerRef.current) window.clearTimeout(noticeTimerRef.current);
    };
  }, []);

  const prefetchChart = useCallback((chartId: string) => {
    if (!chartId) return;
    if (prefetchedChartIds.current.has(chartId) || inflightChartIds.current.has(chartId)) return;
    inflightChartIds.current.add(chartId);
    void api
      .getChart(chartId)
      .then((detail) => {
        setSWRCache(`charts:detail:${chartId}`, detail, true);
        prefetchedChartIds.current.add(chartId);
      })
      .catch(() => {
        // silent background prefetch
      })
      .finally(() => {
        inflightChartIds.current.delete(chartId);
      });
  }, []);

  const loadChartDetail = useCallback(async (chartId: string) => {
    if (!chartId) {
      setChartDetail(null);
      setDetailLoading(false);
      return;
    }
    const seq = ++chartDetailReqSeq.current;
    const cached = getSWRCache<PlatformChartDetail>(`charts:detail:${chartId}`);
    if (cached) {
      setChartDetail(cached);
      setDetailLoading(false);
    } else {
      setChartDetail((prev) => (prev?.chart.id === chartId ? prev : null));
      setDetailLoading(true);
    }
    setChartPlayErr('');
    try {
      const detail = await api.getChart(chartId);
      setSWRCache(`charts:detail:${chartId}`, detail, true);
      prefetchedChartIds.current.add(chartId);
      if (seq === chartDetailReqSeq.current) {
        setChartDetail(detail);
      }
    } catch (err) {
      if (seq === chartDetailReqSeq.current) {
        setChartPlayErr(err instanceof Error ? err.message : '加载榜单详情失败');
      }
    } finally {
      if (seq === chartDetailReqSeq.current) {
        setDetailLoading(false);
      }
    }
  }, []);

  const loadCharts = useCallback(async (preferId?: string) => {
    setChartErr('');
    try {
      const res = await api.listCharts();
      const list = res.charts || [];
      setSWRCache('charts:list', list, true);
      setCharts(list);
      setSelectedChartId((prev) => {
        if (preferId && list.some((c) => c.id === preferId)) return preferId;
        if (prev && list.some((c) => c.id === prev)) return prev;
        return list[0]?.id || '';
      });
    } catch (err) {
      setChartErr(err instanceof Error ? err.message : '获取热门榜单失败');
    } finally {
      setChartsLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadCharts();
    void api
      .listSources()
      .then((r) => {
        if (r.sources?.length) setSources(r.sources);
      })
      .catch(() => {});
  }, [loadCharts]);

  // Quietly prefetch the first 3 charts into SWR cache for 0ms switching
  useEffect(() => {
    if (charts.length === 0) return;
    for (const c of charts.slice(0, 3)) {
      if (c.id === selectedChartId) continue;
      prefetchChart(c.id);
    }
  }, [charts, selectedChartId, prefetchChart]);

  const filteredCharts = useMemo(() => {
    if (chartPlatform === 'all') return charts;
    return charts.filter((c) => c.platform === chartPlatform);
  }, [charts, chartPlatform]);

  const platformCounts = useMemo(() => {
    const counts: Record<string, number> = { all: charts.length };
    for (const c of charts) {
      counts[c.platform] = (counts[c.platform] || 0) + 1;
    }
    return counts;
  }, [charts]);

  // Keep selected chart aligned with the active platform filter
  useEffect(() => {
    if (filteredCharts.length === 0) {
      return;
    }
    if (!filteredCharts.some((c) => c.id === selectedChartId)) {
      setSelectedChartId(filteredCharts[0].id);
    }
  }, [filteredCharts, selectedChartId]);

  useEffect(() => {
    if (!selectedChartId) {
      setChartDetail(null);
      return;
    }
    void loadChartDetail(selectedChartId);
  }, [selectedChartId, loadChartDetail]);

  const latestUpdatedAt = useMemo(() => {
    return charts.reduce((max, c) => (c.updated_at > max ? c.updated_at : max), 0);
  }, [charts]);

  const selectedChart = useMemo(() => {
    if (filteredCharts.length === 0) return null;
    return (
      filteredCharts.find((c) => c.id === selectedChartId) ||
      filteredCharts[0] ||
      null
    );
  }, [filteredCharts, selectedChartId]);

  const handlePlayChartItem = async (item: PlatformChartItem) => {
    if (playingItemId) return;
    setPlayingItemId(item.id);
    setChartPlayErr('');
    try {
      const res = await api.playChartItem(item.id);
      const updatedItems = detailItems.map((row) =>
        row.id === item.id ? { ...row, matched_track_id: res.track.id } : row,
      );
      setChartDetail((prev) => {
        if (!prev || prev.chart.id !== item.chart_id) return prev;
        const next: PlatformChartDetail = {
          ...prev,
          items: prev.items.map((row) =>
            row.id === item.id ? { ...row, matched_track_id: res.track.id } : row
          ),
        };
        setSWRCache(`charts:detail:${item.chart_id}`, next, true);
        return next;
      });
      const chartQueue = res.queue_tracks && res.queue_tracks.length > 0
        ? res.queue_tracks
        : [res.track];
      playTrack(res.track, chartQueue, {
        chartContext: {
          chartId: item.chart_id,
          items: updatedItems.length > 0 ? updatedItems : [item],
        },
      });
      const totalCount = updatedItems.length || chartQueue.length;
      if (res.reused_local) {
        showChartNotice(`已加入榜单队列（${chartQueue.length}/${totalCount} 首已就绪，其余自动匹配续播）`);
      } else {
        showChartNotice(`已从 ${res.source} 匹配 · 榜单队列 ${chartQueue.length}/${totalCount} 首已就绪`);
      }
    } catch (err) {
      setChartPlayErr(
        err instanceof Error ? err.message : '未匹配到可用音源，请稍后重试'
      );
    } finally {
      setPlayingItemId(null);
    }
  };

  const searchPills = useMemo(() => {
    const pills: Array<{ id: string; label: string }> = [{ id: 'local', label: '曲库' }];
    for (const s of sources) {
      if (pills.some((p) => p.id === s.id)) continue;
      pills.push({
        id: s.id,
        label: s.name || s.id,
      });
    }
    return pills;
  }, [sources]);

  const activeSourceLabel = useMemo(() => {
    return searchPills.find((p) => p.id === activeSource)?.label || activeSource;
  }, [searchPills, activeSource]);

  const runSearch = useCallback(async (sourceId: string, qRaw: string) => {
    const q = qRaw.trim();
    if (!q) return;
    setSearching(true);
    setHasSearched(true);
    setSearchErr('');
    setLoadMoreErr('');
    setSearchPage(1);
    setSearchHasMore(false);
    try {
      if (sourceId === 'local') {
        const [trackRes, playlistRes] = await Promise.all([
          api.localSearch(q),
          api.listPlaylists().catch(() => ({ playlists: getSWRCache<Playlist[]>('playlists:list') || [] })),
        ]);
        const lower = q.toLowerCase();
        setLocalTracks(trackRes.tracks || []);
        setLocalPlaylists(
          (playlistRes.playlists || []).filter(
            (p) =>
              p.name.toLowerCase().includes(lower) ||
              (p.description || '').toLowerCase().includes(lower)
          )
        );
        setResults([]);
        return;
      }

      const res = await api.unifiedSearch(sourceId, q, 1);
      setResults(res.items || []);
      setSearchPage(res.page || 1);
      setSearchHasMore(Boolean(res.has_more));
      setLocalTracks([]);
      setLocalPlaylists([]);
    } catch (err) {
      setSearchErr(err instanceof Error ? err.message : '搜索失败，请稍后重试');
    } finally {
      setSearching(false);
    }
  }, []);

  const handleLoadMoreResults = useCallback(async () => {
    const q = keyword.trim();
    if (!q || activeSource === 'local' || loadingMore || !searchHasMore) return;
    setLoadingMore(true);
    setLoadMoreErr('');
    try {
      const nextPage = searchPage + 1;
      const res = await api.unifiedSearch(activeSource, q, nextPage);
      const incoming = res.items || [];
      let appendedCount = 0;
      setResults((prev) => {
        const seen = new Set(prev.map((it) => it.external_id));
        const next = incoming.filter((it) => {
          if (!it.external_id || seen.has(it.external_id)) return false;
          seen.add(it.external_id);
          return true;
        });
        appendedCount = next.length;
        return [...prev, ...next];
      });
      setSearchPage(res.page || nextPage);
      setSearchHasMore(Boolean(res.has_more) && appendedCount > 0);
    } catch (err) {
      setLoadMoreErr(err instanceof Error ? err.message : '加载更多失败，请重试');
    } finally {
      setLoadingMore(false);
    }
  }, [activeSource, keyword, loadingMore, searchHasMore, searchPage]);

  const handleSearchSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    await runSearch(activeSource, keyword);
  };

  const handleSelectSource = (nextId: string) => {
    setActiveSource(nextId);
    setResults([]);
    setSearchPage(1);
    setSearchHasMore(false);
    setLoadMoreErr('');
    setLocalTracks([]);
    setLocalPlaylists([]);
    setSearchErr('');
    if (keyword.trim()) {
      void runSearch(nextId, keyword);
    } else {
      setHasSearched(false);
    }
  };

  const handleClearSearch = () => {
    setKeyword('');
    setResults([]);
    setSearchPage(1);
    setSearchHasMore(false);
    setLoadMoreErr('');
    setLocalTracks([]);
    setLocalPlaylists([]);
    setSearchErr('');
    setHasSearched(false);
  };

  const handlePlaySearchResult = async (item: BiliSearchItem) => {
    const itemSource = item.source_id || activeSource;
    const key = `${itemSource}:${item.external_id}`;
    if (busyKey) return;
    setBusyKey(key);
    setSearchErr('');
    try {
      const res = await api.playSearchItem({
        source_id: itemSource,
        external_id: item.external_id,
        title: item.title,
        author: item.author,
        cover_url: item.cover_url,
        duration_ms: item.duration_ms,
      });
      const queue = res.tracks?.length ? res.tracks : [res.track];
      playTrack(res.track, queue);
    } catch (err) {
      setSearchErr(err instanceof Error ? err.message : '播放失败，请稍后重试');
    } finally {
      setBusyKey(null);
    }
  };

  const handlePlayLocalPlaylist = async (playlist: Playlist) => {
    const key = `pl:${playlist.id}`;
    if (busyKey) return;
    setBusyKey(key);
    setSearchErr('');
    try {
      const detail = await api.getPlaylist(playlist.id);
      if (detail.tracks?.length) {
        playTrack(detail.tracks[0], detail.tracks);
      } else {
        setSearchErr(`歌单「${playlist.name}」暂无曲目`);
      }
    } catch (err) {
      setSearchErr(err instanceof Error ? err.message : '打开歌单失败');
    } finally {
      setBusyKey(null);
    }
  };

  const detailItems =
    chartDetail && selectedChart && chartDetail.chart.id === selectedChart.id
      ? chartDetail.items || []
      : [];

  const totalSearchMatches =
    activeSource === 'local' ? localTracks.length + localPlaylists.length : results.length;

  const totalChartSongs = useMemo(
    () => charts.reduce((sum, c) => sum + (c.track_count || 0), 0),
    [charts],
  );

  const showSearchBox = searchOpen || searching || hasSearched || Boolean(keyword.trim());

  return (
    <div className="min-w-0 space-y-4 pb-6 sm:space-y-6">
      {/* Compact Single-Row Top Bar */}
      <header className="flex h-10 items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-2.5">
          <h1 className="text-[22px] font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
            发现
          </h1>
          {charts.length > 0 && (
            <span className="truncate rounded-full border border-white/[0.08] bg-white/[0.05] px-2.5 py-0.5 text-[11px] text-white/55 tabular-nums">
              {charts.length} 榜 · {totalChartSongs.toLocaleString()} 首
            </span>
          )}
        </div>
        <button
          type="button"
          onClick={() => {
            if (showSearchBox) {
              handleClearSearch();
              setSearchOpen(false);
            } else {
              setSearchOpen(true);
              window.setTimeout(() => searchInputRef.current?.focus(), 40);
            }
          }}
          aria-label={showSearchBox ? '收起搜索' : '全网搜歌'}
          aria-expanded={showSearchBox}
          className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-full border transition active:scale-[0.95] ${
            showSearchBox
              ? 'border-white/25 bg-white text-black'
              : 'border-white/[0.1] bg-[#16161B]/92 text-white/80 hover:bg-white/[0.12] hover:text-white'
          }`}
        >
          {showSearchBox ? <X className="h-4 w-4" /> : <Search className="h-4 w-4" />}
        </button>
      </header>

      {/* Collapsible Multi-Source Listener Search Panel */}
      {showSearchBox && (
      <section className="min-w-0 space-y-3">
        <div className="rounded-2xl border border-white/[0.09] bg-[#141418]/95 p-3 sm:p-4">
          <form onSubmit={handleSearchSubmit} className="flex min-w-0 items-center gap-2">
            <div className="relative min-w-0 flex-1">
              <Search className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-white/40" />
              <input
                ref={searchInputRef}
                type="text"
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') {
                    handleClearSearch();
                    setSearchOpen(false);
                  }
                }}
                placeholder={
                  activeSource === 'local'
                    ? '搜索曲库歌曲、歌手或歌单...'
                    : `在 ${activeSourceLabel} 搜索歌曲、现场或歌单...`
                }
                className="min-h-[40px] w-full rounded-full border border-white/[0.08] bg-white/[0.04] py-2 pl-10 pr-10 text-[13.5px] text-[#F5F5F7] placeholder-white/35 transition focus:border-white/25 focus:bg-white/[0.07] focus:outline-none"
              />
              {(keyword || hasSearched) && (
                <button
                  type="button"
                  onClick={handleClearSearch}
                  aria-label="清除搜索"
                  className="absolute right-2 top-1/2 flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-full text-white/45 transition hover:bg-white/[0.08] hover:text-white/90"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
            <button
              type="submit"
              disabled={searching || !keyword.trim()}
              className="flex min-h-[40px] shrink-0 items-center justify-center rounded-full bg-white px-4 text-[12.5px] font-semibold text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {searching ? <Loader2 className="h-4 w-4 animate-spin" /> : '搜索'}
            </button>
          </form>

          {/* Source Filter Pills */}
          <div className="no-scrollbar -mx-0.5 mt-2.5 flex gap-1.5 overflow-x-auto px-0.5 pb-0.5">
            {searchPills.map((pill) => {
              const active = activeSource === pill.id;
              return (
                <button
                  key={pill.id}
                  type="button"
                  onClick={() => handleSelectSource(pill.id)}
                  className={`h-8 shrink-0 whitespace-nowrap rounded-full px-3.5 text-[12px] transition ${
                    active
                      ? 'bg-white font-medium text-black'
                      : 'border border-white/[0.07] bg-white/[0.03] text-white/55 hover:bg-white/[0.08] hover:text-[#F5F5F7]'
                  }`}
                >
                  {pill.label}
                </button>
              );
            })}
          </div>
        </div>

        {searchErr && (
          <div className="break-words rounded-xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.08] px-3.5 py-2.5 text-[12px] text-[#FF8A9A]">
            {searchErr}
          </div>
        )}

        {/* Active Search Results Panel */}
        {(searching || hasSearched) && (
          <div className="min-w-0 space-y-5 rounded-2xl border border-white/[0.08] bg-[#141418]/96 p-4 sm:p-5">
            <div className="flex items-center justify-between gap-2">
              <div className="text-[13px] font-medium text-[#F5F5F7]">
                {activeSourceLabel}搜索结果
                {!searching && (
                  <span className="ml-2 text-[12px] font-normal text-white/40 tabular-nums">
                    {totalSearchMatches} 项
                  </span>
                )}
              </div>
              <button
                type="button"
                onClick={handleClearSearch}
                className="min-h-[36px] rounded-full px-3 text-[12px] text-white/45 transition hover:bg-white/[0.06] hover:text-white/85"
              >
                收起
              </button>
            </div>

            {searching ? (
              <div className="flex items-center justify-center py-10 text-white/40">
                <Loader2 className="h-5 w-5 animate-spin" />
              </div>
            ) : totalSearchMatches === 0 ? (
              <div className="py-10 text-center text-[13px] text-white/40">
                未在「{activeSourceLabel}」找到匹配内容，可切换其他音源继续搜索
              </div>
            ) : activeSource === 'local' ? (
              <div className="space-y-5">
                {localPlaylists.length > 0 && (
                  <div className="space-y-2.5">
                    <div className="text-[11px] font-medium tracking-wide text-white/40">歌单</div>
                    <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                      {localPlaylists.map((pl) => {
                        const busy = busyKey === `pl:${pl.id}`;
                        return (
                          <button
                            key={pl.id}
                            type="button"
                            disabled={Boolean(busyKey)}
                            onClick={() => void handlePlayLocalPlaylist(pl)}
                            className="group flex min-h-[64px] min-w-0 items-center gap-3 rounded-xl border border-white/[0.06] bg-white/[0.03] p-2.5 text-left transition hover:bg-white/[0.07] disabled:opacity-60"
                          >
                            <div className="relative h-12 w-12 shrink-0 overflow-hidden rounded-lg">
                              <CoverArt
                                src={pl.cover_url ? coverUrl(pl.cover_url) : undefined}
                                title={pl.name}
                                seed={`pl-${pl.id}`}
                                rounded="lg"
                                className="h-full w-full"
                              />
                            </div>
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-[13px] font-medium text-[#F5F5F7]">
                                {pl.name}
                              </div>
                              <div className="mt-0.5 flex items-center gap-1 text-[11px] text-white/45 tabular-nums">
                                <ListMusic className="h-3 w-3 shrink-0" />
                                <span>{pl.track_count} 首歌曲</span>
                              </div>
                            </div>
                            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-white/[0.08] text-white/80 transition group-hover:bg-white group-hover:text-black">
                              {busy ? (
                                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                              ) : (
                                <Play className="ml-0.5 h-3.5 w-3.5 fill-current" />
                              )}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}

                {localTracks.length > 0 && (
                  <div className="space-y-1">
                    <div className="mb-2 text-[11px] font-medium tracking-wide text-white/40">
                      歌曲
                    </div>
                    <div className="divide-y divide-white/[0.04]">
                      {localTracks.map((track) => {
                        const isCurrent = currentTrack?.id === track.id;
                        return (
                          <button
                            key={track.id}
                            type="button"
                            onClick={() => playTrack(track, localTracks)}
                            className={`group flex min-h-[58px] w-full min-w-0 items-center gap-3 px-1.5 py-2 text-left transition hover:bg-white/[0.04] sm:gap-4 sm:px-2.5 ${
                              isCurrent ? 'bg-white/[0.04]' : ''
                            }`}
                          >
                            <CoverArt
                              src={track.cover_url ? coverUrl(track.cover_url) : undefined}
                              title={track.title}
                              seed={track.id}
                              rounded="md"
                              className="h-11 w-11 shrink-0"
                            />
                            <div className="min-w-0 flex-1">
                              <div
                                className={`truncate text-[14px] font-medium leading-snug ${
                                  isCurrent ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                                }`}
                              >
                                {track.title}
                              </div>
                              <div className="mt-0.5 truncate text-[12px] text-white/50">
                                {track.artist || '未知艺人'}
                                {track.album ? (
                                  <span className="hidden text-white/35 sm:inline">
                                    {' '}
                                    · {track.album}
                                  </span>
                                ) : null}
                              </div>
                            </div>
                            {track.duration_ms > 0 && (
                              <span className="hidden w-12 shrink-0 text-right font-mono text-[12px] tabular-nums text-white/35 sm:block">
                                {formatTime(track.duration_ms)}
                              </span>
                            )}
                            <span
                              className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-full transition sm:h-9 sm:w-9 ${
                                isCurrent
                                  ? 'bg-white text-black'
                                  : 'text-white/55 group-hover:bg-white group-hover:text-black'
                              }`}
                            >
                              <Play className="ml-0.5 h-3.5 w-3.5 fill-current" />
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}
              </div>
            ) : (
              <div>
                <div className="grid gap-x-5 gap-y-6 sm:grid-cols-2 lg:grid-cols-3">
                {results.map((item) => {
                  const itemSource = item.source_id || activeSource;
                  const busy = busyKey === `${itemSource}:${item.external_id}`;
                  const sourceTag =
                    itemSource === 'youtube'
                      ? 'YouTube'
                      : itemSource === 'bilibili'
                        ? 'Bilibili'
                        : activeSourceLabel;
                  return (
                    <button
                      key={`${itemSource}-${item.external_id}`}
                      type="button"
                      disabled={Boolean(busyKey)}
                      onClick={() => void handlePlaySearchResult(item)}
                      className="group flex min-w-0 flex-col text-left transition disabled:opacity-65"
                    >
                      <div className="relative aspect-video w-full overflow-hidden rounded-xl shadow-[0_12px_30px_rgba(0,0,0,0.35)]">
                        <CoverArt
                          src={coverUrl(item.cover_url)}
                          title={item.title}
                          seed={item.external_id || item.title}
                          rounded="xl"
                          className="h-full w-full transition duration-500 group-hover:scale-[1.03]"
                        />
                        {item.duration_ms > 0 && (
                          <span className="absolute bottom-2.5 right-2.5 rounded-md bg-black/60 px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-white/90 backdrop-blur-md">
                            {formatTime(item.duration_ms)}
                          </span>
                        )}
                        <span
                          className={`absolute inset-0 flex items-center justify-center bg-black/35 transition duration-300 ${
                            busy ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                          }`}
                        >
                          <span className="flex h-11 w-11 items-center justify-center rounded-full bg-white/95 text-black shadow-xl">
                            {busy ? (
                              <Loader2 className="h-4 w-4 animate-spin" />
                            ) : (
                              <Play className="ml-0.5 h-4 w-4 fill-current" />
                            )}
                          </span>
                        </span>
                      </div>
                      <div className="mt-2.5 min-w-0">
                        <h3 className="line-clamp-2 text-[14px] font-medium leading-snug text-[#F5F5F7] group-hover:text-white">
                          {item.title}
                        </h3>
                        <p className="mt-1 truncate text-[12px] text-white/45">
                          {item.author || sourceTag} · {sourceTag}
                        </p>
                      </div>
                    </button>
                  );
                })}
                </div>
                {searchHasMore && (
                  <div className="mt-6 flex flex-col items-center gap-2">
                    <button
                      type="button"
                      disabled={loadingMore}
                      onClick={() => void handleLoadMoreResults()}
                      className="flex min-h-[42px] min-w-[180px] items-center justify-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.05] px-6 py-2 text-[13px] font-medium text-white/80 transition hover:bg-white/[0.1] hover:text-white disabled:opacity-60"
                    >
                      {loadingMore ? (
                        <>
                          <Loader2 className="h-4 w-4 animate-spin" />
                          <span>加载中…</span>
                        </>
                      ) : loadMoreErr ? (
                        <span className="text-[#FF9DAA]">加载失败，点击重试</span>
                      ) : (
                        <>
                          <span>查看更多</span>
                          <ChevronDown className="h-4 w-4" />
                        </>
                      )}
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </section>
      )}

      {/* Flagship Editorial Section: 20 Multi-Platform Hot Charts */}
      <section className="min-w-0 space-y-4 sm:space-y-5">
        {chartNotice && (
          <div className="flex items-center gap-1.5 rounded-xl border border-white/[0.08] bg-[#16161B]/95 px-3 py-1.5 text-[12px] text-white/80">
            <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#22C55E]" />
            {chartNotice}
          </div>
        )}

        {/* Platform Filter Tabs */}
        <div className="flex items-center justify-between gap-2">
        <div className="no-scrollbar -mx-1 flex flex-1 gap-1.5 overflow-x-auto px-1 pb-0.5">
          {PLATFORM_TABS.map((tab) => {
            const active = chartPlatform === tab.id;
            const count = platformCounts[tab.id] || 0;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => setChartPlatform(tab.id)}
                className={`h-8 shrink-0 whitespace-nowrap rounded-full px-3.5 text-[12.5px] transition active:scale-[0.97] ${
                  active
                    ? 'bg-white font-medium text-black'
                    : 'border border-white/[0.07] bg-white/[0.04] text-white/60 hover:bg-white/[0.09] hover:text-[#F5F5F7]'
                }`}
              >
                {tab.label}
                {charts.length > 0 && (
                  <span
                    className={`ml-1.5 text-[11px] tabular-nums ${
                      active ? 'text-black/55' : 'text-white/35'
                    }`}
                  >
                    {count}
                  </span>
                )}
              </button>
            );
          })}
        </div>
        {latestUpdatedAt > 0 && (
          <span className="hidden shrink-0 text-[11px] text-white/40 sm:inline">
            {formatUpdatedAt(latestUpdatedAt)}
          </span>
        )}
        </div>

        {chartErr && (
          <div className="rounded-xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.08] px-3.5 py-2.5 text-[12px] text-[#FF8A9A]">
            {chartErr}
          </div>
        )}

        {/* Compact Chart Shelf: Horizontal Scroll on Mobile, Tight Responsive Grid on Desktop */}
        {chartsLoading && charts.length === 0 ? (
          <div className="no-scrollbar -mx-1 flex gap-2.5 overflow-x-auto px-1 pb-1 sm:mx-0 sm:grid sm:grid-cols-5 sm:gap-3 sm:overflow-visible sm:px-0 sm:pb-0 lg:grid-cols-7 xl:grid-cols-8">
            {Array.from({ length: 8 }).map((_, i) => (
              <div key={i} className="w-[92px] shrink-0 animate-pulse sm:w-auto sm:min-w-0">
                <div className="aspect-square w-full rounded-xl bg-white/[0.06]" />
                <div className="mt-1.5 h-3 w-4/5 rounded bg-white/[0.06]" />
                <div className="mt-1 h-2.5 w-1/2 rounded bg-white/[0.04]" />
              </div>
            ))}
          </div>
        ) : filteredCharts.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-2xl border border-white/[0.07] bg-white/[0.03] py-12 text-center">
            <p className="text-[13px] text-white/45">当前筛选下暂无榜单数据</p>
          </div>
        ) : (
          <div className="no-scrollbar -mx-1 flex snap-x gap-2.5 overflow-x-auto px-1 pb-1 sm:mx-0 sm:grid sm:grid-cols-5 sm:gap-3 sm:overflow-visible sm:px-0 sm:pb-0 lg:grid-cols-7 xl:grid-cols-8">
            {filteredCharts.map((chart) => {
              const selected = chart.id === selectedChart?.id;
              return (
                <button
                  key={chart.id}
                  type="button"
                  onClick={() => setSelectedChartId(chart.id)}
                  onPointerEnter={() => prefetchChart(chart.id)}
                  onFocus={() => prefetchChart(chart.id)}
                  className="group flex w-[92px] shrink-0 snap-start flex-col text-left focus:outline-none sm:w-auto sm:min-w-0"
                >
                  <div
                    className={`relative aspect-square w-full overflow-hidden rounded-xl transition duration-200 ${
                      selected
                        ? 'ring-2 ring-[#FA2D48] shadow-[0_8px_22px_rgba(250,45,72,0.2)]'
                        : 'ring-1 ring-white/[0.08] group-hover:ring-white/25'
                    }`}
                  >
                    <CoverArt
                      src={chart.cover_url ? coverUrl(chart.cover_url) : undefined}
                      title={chart.name}
                      seed={`${chart.platform}-${chart.id}`}
                      rounded="xl"
                      className="h-full w-full transition duration-300 group-hover:scale-[1.03]"
                    />
                  </div>
                  <div className="mt-1.5 min-w-0">
                    <div
                      className={`truncate text-[12px] font-medium transition ${
                        selected ? 'text-[#FA2D48]' : 'text-white/85 group-hover:text-[#F5F5F7]'
                      }`}
                    >
                      {chart.name}
                    </div>
                    <div className="truncate text-[10.5px] text-white/40 tabular-nums">
                      {PLATFORM_SHORT[chart.platform] || chart.platform} · {chart.track_count}首
                    </div>
                  </div>
                </button>
              );
            })}
          </div>
        )}

        {/* Selected Chart Compact Header Bar + Borderless Ranked List */}
        {selectedChart && (
          <div className="min-w-0 space-y-2 border-t border-white/[0.08] pt-3.5">
            <div className="flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="flex items-baseline gap-2">
                  <h3 className="truncate text-[16px] font-semibold tracking-tight text-[#F5F5F7] sm:text-[18px]">
                    {selectedChart.name}
                  </h3>
                  <span className="shrink-0 text-[11px] text-white/45 tabular-nums">
                    {detailItems.length || selectedChart.track_count} 首
                  </span>
                </div>
                <div className="truncate text-[11px] text-white/40">
                  {PLATFORM_LABEL[selectedChart.platform] || selectedChart.platform}
                  {selectedChart.updated_at ? ` · ${formatUpdatedAt(selectedChart.updated_at)}` : ''}
                </div>
              </div>

              {detailItems.length > 0 && (
                <button
                  type="button"
                  disabled={Boolean(playingItemId)}
                  onClick={() => void handlePlayChartItem(detailItems[0])}
                  className="flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full bg-white px-3.5 text-[12px] font-semibold text-black transition hover:bg-white/90 active:scale-[0.97] disabled:opacity-50"
                >
                  {playingItemId === detailItems[0].id ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Play className="h-3 w-3 fill-current" />
                  )}
                  播放全部
                </button>
              )}
            </div>

            {chartPlayErr && (
              <div className="rounded-xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.08] px-3.5 py-2 text-[12px] text-[#FF8A9A]">
                {chartPlayErr}
              </div>
            )}

            {/* Borderless Ranked List */}
            {detailLoading && detailItems.length === 0 ? (
              <div className="mt-2 divide-y divide-white/[0.04]" aria-label="正在加载榜单曲目">
                {Array.from({ length: 8 }).map((_, i) => (
                  <div
                    key={i}
                    className="flex min-h-[58px] animate-pulse items-center gap-3 px-1.5 py-2 sm:gap-4 sm:px-2.5"
                  >
                    <div className="h-3.5 w-6 shrink-0 rounded bg-white/[0.06]" />
                    <div className="h-11 w-11 shrink-0 rounded-md bg-white/[0.06]" />
                    <div className="min-w-0 flex-1 space-y-2">
                      <div className="h-3.5 w-2/5 rounded bg-white/[0.07]" />
                      <div className="h-3 w-1/4 rounded bg-white/[0.04]" />
                    </div>
                    <div className="hidden h-3 w-10 shrink-0 rounded bg-white/[0.05] sm:block" />
                    <div className="h-9 w-9 shrink-0 rounded-full bg-white/[0.05]" />
                  </div>
                ))}
              </div>
            ) : detailItems.length === 0 ? (
              <div className="py-14 text-center text-[13px] text-white/40">
                该榜单暂无曲目，请稍后回来查看
              </div>
            ) : (
              <div className="mt-2 divide-y divide-white/[0.04]">
                {detailItems.map((item) => {
                  const isBusy = playingItemId === item.id;
                  const isCurrent =
                    Boolean(item.matched_track_id) && currentTrack?.id === item.matched_track_id;
                  const rankStr = String(item.rank_no).padStart(2, '0');
                  return (
                    <button
                      key={item.id}
                      type="button"
                      disabled={Boolean(playingItemId)}
                      onClick={() => void handlePlayChartItem(item)}
                      className={`group flex min-h-[58px] w-full items-center gap-3 px-1.5 py-2 text-left transition hover:bg-white/[0.04] disabled:opacity-65 sm:gap-4 sm:px-2.5 ${
                        isCurrent ? 'bg-white/[0.04]' : ''
                      }`}
                    >
                      <span
                        className={`w-6 shrink-0 text-center font-mono text-[13px] font-medium tabular-nums ${
                          isCurrent || item.rank_no <= 3 ? 'text-[#FA2D48]' : 'text-white/35'
                        }`}
                      >
                        {rankStr}
                      </span>

                      <CoverArt
                        src={item.cover_url ? coverUrl(item.cover_url) : undefined}
                        title={item.title}
                        seed={`${item.chart_id}-${item.rank_no}-${item.title}`}
                        rounded="md"
                        className="h-11 w-11 shrink-0"
                      />

                      <div className="min-w-0 flex-1">
                        <div
                          className={`truncate text-[14px] font-medium leading-snug ${
                            isCurrent ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                          }`}
                        >
                          {item.title}
                        </div>
                        <div className="mt-0.5 truncate text-[12px] text-white/50">
                          {item.artist || '未知艺人'}
                          {item.album ? (
                            <span className="hidden text-white/35 sm:inline"> · {item.album}</span>
                          ) : null}
                          {item.matched_track_id ? (
                            <span className="text-white/40 sm:hidden"> · 已就绪</span>
                          ) : null}
                        </div>
                      </div>

                      {item.matched_track_id && (
                        <span className="hidden shrink-0 items-center gap-1.5 whitespace-nowrap text-[11px] text-white/45 sm:inline-flex">
                          <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]/80" />
                          已就绪
                        </span>
                      )}

                      {item.duration_ms > 0 && (
                        <span className="hidden w-12 shrink-0 text-right font-mono text-[12px] tabular-nums text-white/35 sm:block">
                          {formatTime(item.duration_ms)}
                        </span>
                      )}

                      <span
                        className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-full transition sm:h-9 sm:w-9 ${
                          isCurrent || isBusy
                            ? 'bg-white text-black'
                            : 'text-white/55 group-hover:bg-white group-hover:text-black'
                        }`}
                        aria-hidden="true"
                      >
                        {isBusy ? (
                          <Loader2 className="h-4 w-4 animate-spin" />
                        ) : (
                          <Play className="ml-0.5 h-3.5 w-3.5 fill-current" />
                        )}
                      </span>
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </section>
    </div>
  );
};
