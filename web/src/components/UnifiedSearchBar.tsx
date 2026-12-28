import React, { useEffect, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  HardDrive,
  ListMusic,
  Loader2,
  Play,
  Search,
  Sparkles,
  X,
} from 'lucide-react';
import {
  api,
  BiliSearchItem,
  coverUrl,
  formatTime,
  Playlist,
  SearchStreamSource,
  SemanticTrackHit,
  streamSearch,
  TrackView,
} from '../api/client';
import { CoverArt } from './CoverArt';
import { usePlayer } from '../store/playerStore';

interface UnifiedSearchBarProps {
  onOpenPlaylist?: (playlist: Playlist) => void;
  placeholder?: string;
  className?: string;
  autoFocus?: boolean;
  onClose?: () => void;
}

interface SourceStatus {
  id: string;
  name: string;
  state: 'loading' | 'done' | 'error';
  count: number;
  error?: string;
}

interface SourceGroup {
  id: string;
  name: string;
  items: BiliSearchItem[];
  visibleCount: number;
  page: number;
  hasMore: boolean;
  loadingMore: boolean;
  loadError?: string;
  expandedOnce: boolean;
}

export const UnifiedSearchBar: React.FC<UnifiedSearchBarProps> = ({
  onOpenPlaylist,
  placeholder = '搜歌名、歌手或心情...',
  className = '',
  autoFocus = false,
  onClose,
}) => {
  const { playTrack, currentTrack } = usePlayer();
  const [query, setQuery] = useState('');
  const [activeQuery, setActiveQuery] = useState('');
  const [panelOpen, setPanelOpen] = useState(false);
  const [searching, setSearching] = useState(false);
  const [localDone, setLocalDone] = useState(false);
  const [cachedTracks, setCachedTracks] = useState<TrackView[]>([]);
  const [libraryTracks, setLibraryTracks] = useState<TrackView[]>([]);
  const [semanticHits, setSemanticHits] = useState<SemanticTrackHit[]>([]);
  const [playlists, setPlaylists] = useState<Playlist[]>([]);
  const [sourceStatuses, setSourceStatuses] = useState<SourceStatus[]>([]);
  const [sourceGroups, setSourceGroups] = useState<SourceGroup[]>([]);
  const [activeSourceFilter, setActiveSourceFilter] = useState<string>('all');
  const [semanticExpanded, setSemanticExpanded] = useState(false);
  const [playingKey, setPlayingKey] = useState<string | null>(null);
  const [searchError, setSearchError] = useState('');

  const abortRef = useRef<AbortController | null>(null);
  const debounceRef = useRef<number | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const reqIdRef = useRef(0);

  const cancelInflight = () => {
    if (debounceRef.current !== null) {
      window.clearTimeout(debounceRef.current);
      debounceRef.current = null;
    }
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
    }
  };

  useEffect(() => () => cancelInflight(), []);

  useEffect(() => {
    if (autoFocus) {
      inputRef.current?.focus();
    }
  }, [autoFocus]);

  const resetResults = () => {
    setLocalDone(false);
    setCachedTracks([]);
    setLibraryTracks([]);
    setSemanticHits([]);
    setPlaylists([]);
    setSourceStatuses([]);
    setSourceGroups([]);
    setActiveSourceFilter('all');
    setSemanticExpanded(false);
    setSearchError('');
  };

  const runSearch = (rawQuery: string) => {
    const q = rawQuery.trim();
    cancelInflight();
    if (!q) {
      setActiveQuery('');
      setPanelOpen(false);
      setSearching(false);
      resetResults();
      return;
    }

    const reqId = ++reqIdRef.current;
    const ctrl = new AbortController();
    abortRef.current = ctrl;

    setActiveQuery(q);
    setPanelOpen(true);
    setSearching(true);
    resetResults();

    void streamSearch(
      q,
      {
        onStart: ({ sources }) => {
          if (reqId !== reqIdRef.current) return;
          setSourceStatuses(
            (sources || []).map((s: SearchStreamSource) => ({
              id: s.id,
              name: s.name,
              state: 'loading',
              count: 0,
            }))
          );
        },
        onLocal: (data) => {
          if (reqId !== reqIdRef.current) return;
          setLocalDone(true);
          setCachedTracks(data.cached_tracks || []);
          setLibraryTracks(data.library_tracks || []);
          setPlaylists(data.playlists || []);
        },
        onSemantic: (data) => {
          if (reqId !== reqIdRef.current) return;
          setSemanticHits(data.items || []);
        },
        onSource: (data) => {
          if (reqId !== reqIdRef.current) return;
          const items = data.items || [];
          setSourceStatuses((prev) => {
            const exists = prev.some((s) => s.id === data.source_id);
            const nextStatus: SourceStatus = {
              id: data.source_id,
              name: data.source_name,
              state: 'done',
              count: items.length,
            };
            return exists
              ? prev.map((s) => (s.id === data.source_id ? nextStatus : s))
              : [...prev, nextStatus];
          });
          if (items.length > 0) {
            setSourceGroups((prev) => {
              const filtered = prev.filter((g) => g.id !== data.source_id);
              return [
                ...filtered,
                {
                  id: data.source_id,
                  name: data.source_name,
                  items,
                  visibleCount: Math.min(6, items.length),
                  page: data.page || 1,
                  hasMore: Boolean(data.has_more),
                  loadingMore: false,
                  expandedOnce: false,
                },
              ];
            });
          }
        },
        onSourceError: (data) => {
          if (reqId !== reqIdRef.current) return;
          setSourceStatuses((prev) => {
            const exists = prev.some((s) => s.id === data.source_id);
            const nextStatus: SourceStatus = {
              id: data.source_id,
              name: data.source_name,
              state: 'error',
              count: 0,
              error: data.error,
            };
            return exists
              ? prev.map((s) => (s.id === data.source_id ? nextStatus : s))
              : [...prev, nextStatus];
          });
        },
        onDone: () => {
          if (reqId !== reqIdRef.current) return;
          setSearching(false);
          setLocalDone(true);
          setSourceStatuses((prev) =>
            prev.map((s) => (s.state === 'loading' ? { ...s, state: 'done' } : s))
          );
        },
      },
      ctrl.signal,
      10
    ).catch((err) => {
      if (ctrl.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
        return;
      }
      if (reqId !== reqIdRef.current) return;
      setSearching(false);
      setSearchError(err instanceof Error ? err.message : '搜索失败，请稍后重试');
    });
  };

  const handleChange = (val: string) => {
    setQuery(val);
    if (debounceRef.current !== null) {
      window.clearTimeout(debounceRef.current);
      debounceRef.current = null;
    }
    if (!val.trim()) {
      runSearch('');
      return;
    }
    debounceRef.current = window.setTimeout(() => {
      runSearch(val);
    }, 280);
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    runSearch(query);
  };

  const handleClear = () => {
    setQuery('');
    runSearch('');
    inputRef.current?.focus();
  };

  const handlePlayPlaylist = async (pl: Playlist) => {
    if (onOpenPlaylist) {
      onOpenPlaylist(pl);
      return;
    }
    const key = `pl:${pl.id}`;
    setPlayingKey(key);
    try {
      const res = await api.getPlaylist(pl.id);
      if (res.tracks && res.tracks.length > 0) {
        playTrack(res.tracks[0], res.tracks);
      } else {
        setSearchError(`歌单「${pl.name}」暂无曲目`);
      }
    } catch (err) {
      setSearchError(err instanceof Error ? err.message : '加载歌单失败');
    } finally {
      setPlayingKey((cur) => (cur === key ? null : cur));
    }
  };

  const handlePlayExternal = async (item: BiliSearchItem) => {
    const key = `${item.source_id}:${item.external_id}`;
    setPlayingKey(key);
    setSearchError('');
    try {
      const res = await api.playSearchItem({
        source_id: item.source_id,
        external_id: item.external_id,
        title: item.title,
        author: item.author,
        cover_url: item.cover_url,
        duration_ms: item.duration_ms,
      });
      playTrack(res.track, res.tracks?.length ? res.tracks : [res.track]);
    } catch (err) {
      setSearchError(err instanceof Error ? err.message : '播放失败，请稍后重试');
    } finally {
      setPlayingKey((cur) => (cur === key ? null : cur));
    }
  };

  const handleLoadMoreSource = async (groupId: string) => {
    const group = sourceGroups.find((g) => g.id === groupId);
    if (!group || group.loadingMore) return;
    const reqId = reqIdRef.current;
    const q = activeQuery;

    // Reveal buffered items first with 0ms latency when plenty remain.
    if (group.items.length - group.visibleCount >= 6) {
      setSourceGroups((prev) =>
        prev.map((g) =>
          g.id === groupId
            ? {
                ...g,
                visibleCount: Math.min(g.items.length, g.visibleCount + 10),
                expandedOnce: true,
                loadError: undefined,
              }
            : g
        )
      );
      return;
    }

    if (group.hasMore) {
      setSourceGroups((prev) =>
        prev.map((g) =>
          g.id === groupId
            ? {
                ...g,
                visibleCount: g.items.length,
                loadingMore: true,
                loadError: undefined,
                expandedOnce: true,
              }
            : g
        )
      );
      try {
        const nextPage = group.page + 1;
        const res = await api.unifiedSearch(group.id, q, nextPage);
        if (reqId !== reqIdRef.current) return;
        const incoming = res.items || [];
        let updatedCount = 0;
        setSourceGroups((prev) =>
          prev.map((g) => {
            if (g.id !== groupId) return g;
            const seen = new Set(g.items.map((it) => it.external_id));
            const appended = incoming.filter((it) => {
              if (!it.external_id || seen.has(it.external_id)) return false;
              seen.add(it.external_id);
              return true;
            });
            const nextItems = [...g.items, ...appended];
            updatedCount = nextItems.length;
            return {
              ...g,
              items: nextItems,
              visibleCount: nextItems.length,
              page: res.page || nextPage,
              hasMore: Boolean(res.has_more) && appended.length > 0,
              loadingMore: false,
              loadError: undefined,
              expandedOnce: true,
            };
          })
        );
        if (updatedCount > 0) {
          setSourceStatuses((prev) =>
            prev.map((s) => (s.id === groupId ? { ...s, count: updatedCount } : s))
          );
        }
      } catch (err) {
        if (reqId !== reqIdRef.current) return;
        setSourceGroups((prev) =>
          prev.map((g) =>
            g.id === groupId
              ? {
                  ...g,
                  loadingMore: false,
                  loadError: err instanceof Error ? err.message : '加载更多失败，请重试',
                }
              : g
          )
        );
      }
      return;
    }

    if (group.items.length > group.visibleCount) {
      setSourceGroups((prev) =>
        prev.map((g) =>
          g.id === groupId
            ? {
                ...g,
                visibleCount: g.items.length,
                expandedOnce: true,
                loadError: undefined,
              }
            : g
        )
      );
    }
  };

  const localTracksAll = [...cachedTracks, ...libraryTracks];
  const localIdSet = new Set(localTracksAll.map((t) => t.id));
  const filteredSemanticHits = semanticHits.filter((h) => !localIdSet.has(h.track.id));
  const visibleSemanticHits =
    activeSourceFilter === 'semantic' || semanticExpanded
      ? filteredSemanticHits
      : filteredSemanticHits.slice(0, 6);
  const localCount = cachedTracks.length + libraryTracks.length + playlists.length;
  const totalExternal = sourceGroups.reduce((sum, g) => sum + g.items.length, 0);
  const showLocalSection = activeSourceFilter === 'all' || activeSourceFilter === 'local';
  const showSemanticSection =
    filteredSemanticHits.length > 0 &&
    (activeSourceFilter === 'all' || activeSourceFilter === 'semantic');
  const visibleSourceGroups = sourceGroups.filter(
    (g) => activeSourceFilter === 'all' || activeSourceFilter === g.id
  );
  const allEmpty =
    !searching &&
    localDone &&
    localCount === 0 &&
    filteredSemanticHits.length === 0 &&
    totalExternal === 0 &&
    !searchError;

  return (
    <div className={`min-w-0 space-y-3 ${className}`}>
      <form onSubmit={handleSubmit} className="relative min-w-0">
        <Search className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-white/40" />
        <input
          ref={inputRef}
          type="search"
          value={query}
          onChange={(e) => handleChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              if (panelOpen || query) {
                handleClear();
              } else if (onClose) {
                onClose();
              }
            }
          }}
          placeholder={placeholder}
          aria-label={placeholder}
          className="h-10 w-full rounded-full border border-white/[0.11] bg-[#16161B]/95 pl-10 pr-10 text-[13.5px] text-[#F5F5F7] placeholder:text-white/40 transition focus:border-white/25 focus:bg-[#1C1C23] focus:outline-none [&::-webkit-search-cancel-button]:hidden"
        />
        {(query || searching || onClose) && (
          <div className="absolute right-2 top-1/2 flex -translate-y-1/2 items-center gap-1">
            {searching && <Loader2 className="h-4 w-4 animate-spin text-white/45" />}
            {(query || onClose) && (
              <button
                type="button"
                onClick={() => {
                  if (query) {
                    handleClear();
                  } else if (onClose) {
                    onClose();
                  }
                }}
                aria-label={query ? '清除搜索' : '收起搜索'}
                className="flex h-8 w-8 items-center justify-center rounded-full text-white/50 transition hover:bg-white/[0.08] hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            )}
          </div>
        )}
      </form>

      {panelOpen && activeQuery && (
        <section
          aria-live="polite"
          className="min-w-0 space-y-5 rounded-2xl border border-white/[0.1] bg-[#141418]/96 p-4 shadow-[0_24px_64px_rgba(0,0,0,0.55)] sm:p-5"
        >
          {/* Live clickable per-source streaming filter chips */}
          <div className="flex items-center justify-between gap-2">
            <div className="no-scrollbar flex min-w-0 flex-1 items-center gap-1.5 overflow-x-auto pb-0.5">
              {(sourceStatuses.length > 0 || filteredSemanticHits.length > 0) && (
                <button
                  type="button"
                  onClick={() => setActiveSourceFilter('all')}
                  className={`inline-flex shrink-0 items-center rounded-full border px-2.5 py-1 text-[11px] font-medium transition ${
                    activeSourceFilter === 'all'
                      ? 'border-white bg-white text-black'
                      : 'border-white/[0.1] bg-white/[0.04] text-white/65 hover:bg-white/[0.09] hover:text-white'
                  }`}
                >
                  全部
                </button>
              )}
              <button
                type="button"
                onClick={() => setActiveSourceFilter('local')}
                className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition ${
                  activeSourceFilter === 'local'
                    ? 'border-white bg-white text-black'
                    : localDone
                      ? 'border-white/[0.12] bg-white/[0.08] text-[#F5F5F7] hover:bg-white/[0.14]'
                      : 'border-white/[0.08] bg-white/[0.04] text-white/55'
                }`}
              >
                {localDone ? (
                  <Check
                    className={`h-3 w-3 ${
                      activeSourceFilter === 'local' ? 'text-black' : 'text-[#FA2D48]'
                    }`}
                  />
                ) : (
                  <Loader2 className="h-3 w-3 animate-spin" />
                )}
                <span>{localDone ? `本地 · ${localCount}` : '本地搜索中…'}</span>
              </button>
              {filteredSemanticHits.length > 0 && (
                <button
                  type="button"
                  onClick={() => setActiveSourceFilter('semantic')}
                  className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition ${
                    activeSourceFilter === 'semantic'
                      ? 'border-white bg-white text-black'
                      : 'border-[#FA2D48]/30 bg-[#FA2D48]/10 text-[#FF9DAA] hover:bg-[#FA2D48]/20'
                  }`}
                >
                  <Sparkles className="h-3 w-3" />
                  <span>AI 语义 · {filteredSemanticHits.length}</span>
                </button>
              )}
              {sourceStatuses.map((s) => {
                const isSelected = activeSourceFilter === s.id;
                return (
                  <button
                    key={s.id}
                    type="button"
                    title={s.error || undefined}
                    onClick={() => {
                      if (s.state === 'done' && s.count > 0) setActiveSourceFilter(s.id);
                    }}
                    disabled={s.state === 'error'}
                    className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition ${
                      isSelected
                        ? 'border-white bg-white text-black'
                        : s.state === 'done'
                          ? 'border-white/[0.12] bg-white/[0.08] text-[#F5F5F7] hover:bg-white/[0.14]'
                          : s.state === 'error'
                            ? 'cursor-not-allowed border-white/[0.06] bg-white/[0.03] text-white/35'
                            : 'border-white/[0.08] bg-white/[0.04] text-white/55'
                    }`}
                  >
                    {s.state === 'loading' ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : s.state === 'done' ? (
                      <Check
                        className={`h-3 w-3 ${isSelected ? 'text-black' : 'text-white/80'}`}
                      />
                    ) : null}
                    <span>
                      {s.state === 'loading'
                        ? `${s.name} 搜索中…`
                        : s.state === 'done'
                          ? `${s.name} · ${s.count}`
                          : `${s.name} 暂不可用`}
                    </span>
                  </button>
                );
              })}
            </div>
            <button
              type="button"
              onClick={handleClear}
              aria-label="收起搜索结果"
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-white/45 transition hover:bg-white/[0.08] hover:text-white"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {searchError && (
            <div className="rounded-xl border border-[#FA2D48]/35 bg-[#FA2D48]/10 px-3.5 py-2 text-[12px] text-[#F5F5F7]">
              {searchError}
            </div>
          )}

          {/* 1. Local cached (instant play) */}
          {showLocalSection && cachedTracks.length > 0 && (
            <div className="space-y-2">
              <div className="flex items-center gap-1.5 text-[12px] font-medium text-white/60">
                <HardDrive className="h-3.5 w-3.5 text-[#FA2D48]" />
                <span>本地已缓存（秒播）</span>
                <span className="tabular-nums text-white/35">{cachedTracks.length}</span>
              </div>
              <div className="divide-y divide-white/[0.05]">
                {cachedTracks.map((tr) => {
                  const active = currentTrack?.id === tr.id;
                  return (
                    <button
                      key={tr.id}
                      type="button"
                      onClick={() => playTrack(tr, localTracksAll)}
                      className="group flex min-h-[52px] w-full items-center gap-3 rounded-xl px-2 py-2 text-left transition hover:bg-white/[0.06]"
                    >
                      <CoverArt
                        src={coverUrl(tr.cover_url)}
                        title={tr.title}
                        seed={tr.id}
                        rounded="lg"
                        className="h-10 w-10 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div
                          className={`truncate text-[13.5px] font-medium ${
                            active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                          }`}
                        >
                          {tr.title}
                        </div>
                        <div className="truncate text-[12px] text-white/45">
                          {tr.artist || '未知歌手'}
                          {tr.album ? ` · ${tr.album}` : ''}
                        </div>
                      </div>
                      <span className="hidden shrink-0 rounded-full bg-white/[0.08] px-2 py-0.5 text-[10.5px] text-white/70 sm:inline">
                        秒播
                      </span>
                      <span className="shrink-0 text-[11px] tabular-nums text-white/35">
                        {formatTime(tr.duration_ms)}
                      </span>
                      <Play className="h-4 w-4 shrink-0 text-white/35 transition group-hover:text-white" />
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* 2. Remaining library tracks & playlists */}
          {showLocalSection && (libraryTracks.length > 0 || playlists.length > 0) && (
            <div className="space-y-2">
              <div className="flex items-center gap-1.5 text-[12px] font-medium text-white/55">
                <ListMusic className="h-3.5 w-3.5 text-white/50" />
                <span>曲库与歌单</span>
                <span className="tabular-nums text-white/35">
                  {libraryTracks.length + playlists.length}
                </span>
              </div>
              <div className="divide-y divide-white/[0.05]">
                {playlists.map((pl) => {
                  const busy = playingKey === `pl:${pl.id}`;
                  return (
                    <button
                      key={`pl-${pl.id}`}
                      type="button"
                      disabled={busy}
                      onClick={() => void handlePlayPlaylist(pl)}
                      className="group flex min-h-[52px] w-full items-center gap-3 rounded-xl px-2 py-2 text-left transition hover:bg-white/[0.06] disabled:opacity-60"
                    >
                      <CoverArt
                        src={pl.cover_url ? coverUrl(pl.cover_url) : undefined}
                        title={pl.name}
                        seed={pl.id}
                        rounded="lg"
                        className="h-10 w-10 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[13.5px] font-medium text-[#F5F5F7]">
                          {pl.name}
                        </div>
                        <div className="truncate text-[12px] text-white/45">
                          歌单 · {pl.track_count} 首曲目
                        </div>
                      </div>
                      {busy ? (
                        <Loader2 className="h-4 w-4 shrink-0 animate-spin text-white/60" />
                      ) : (
                        <Play className="h-4 w-4 shrink-0 text-white/35 transition group-hover:text-white" />
                      )}
                    </button>
                  );
                })}
                {libraryTracks.map((tr) => {
                  const active = currentTrack?.id === tr.id;
                  return (
                    <button
                      key={tr.id}
                      type="button"
                      onClick={() => playTrack(tr, localTracksAll)}
                      className="group flex min-h-[52px] w-full items-center gap-3 rounded-xl px-2 py-2 text-left transition hover:bg-white/[0.06]"
                    >
                      <CoverArt
                        src={coverUrl(tr.cover_url)}
                        title={tr.title}
                        seed={tr.id}
                        rounded="lg"
                        className="h-10 w-10 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div
                          className={`truncate text-[13.5px] font-medium ${
                            active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                          }`}
                        >
                          {tr.title}
                        </div>
                        <div className="truncate text-[12px] text-white/45">
                          {tr.artist || '未知歌手'}
                          {tr.collection_title ? ` · ${tr.collection_title}` : ''}
                        </div>
                      </div>
                      <span className="shrink-0 text-[11px] tabular-nums text-white/35">
                        {formatTime(tr.duration_ms)}
                      </span>
                      <Play className="h-4 w-4 shrink-0 text-white/35 transition group-hover:text-white" />
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* 3. RAG Semantic Search Matches */}
          {showSemanticSection && (
            <div className="space-y-2">
              <div className="flex items-center gap-1.5 text-[12px] font-medium text-white/70">
                <Sparkles className="h-3.5 w-3.5 text-[#FA2D48]" />
                <span>AI 语义匹配</span>
                <span className="tabular-nums text-white/35">{filteredSemanticHits.length}</span>
              </div>
              <div className="divide-y divide-white/[0.05]">
                {visibleSemanticHits.map((hit) => {
                  const tr = hit.track;
                  const active = currentTrack?.id === tr.id;
                  const list = filteredSemanticHits.map((h) => h.track);
                  return (
                    <button
                      key={`sem:${tr.id}`}
                      type="button"
                      onClick={() => playTrack(tr, list)}
                      className="group flex min-h-[52px] w-full items-center gap-3 rounded-xl px-2 py-2 text-left transition hover:bg-white/[0.06]"
                    >
                      <CoverArt
                        src={coverUrl(tr.cover_url)}
                        title={tr.title}
                        seed={tr.id}
                        rounded="lg"
                        className="h-10 w-10 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div
                          className={`truncate text-[13.5px] font-medium ${
                            active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                          }`}
                        >
                          {tr.title}
                        </div>
                        <div className="truncate text-[12px] text-white/45">
                          {tr.artist || '未知歌手'}
                          {tr.ai_summary ? ` · ${tr.ai_summary}` : ''}
                        </div>
                      </div>
                      <span className="hidden shrink-0 rounded-full border border-[#FA2D48]/25 bg-[#FA2D48]/10 px-2 py-0.5 text-[10.5px] text-[#FF8A9A] sm:inline">
                        {hit.reason}
                      </span>
                      <span className="shrink-0 text-[11px] tabular-nums text-white/35">
                        {formatTime(tr.duration_ms)}
                      </span>
                      <Play className="h-4 w-4 shrink-0 text-white/35 transition group-hover:text-white" />
                    </button>
                  );
                })}
              </div>
              {activeSourceFilter !== 'semantic' &&
                !semanticExpanded &&
                filteredSemanticHits.length > 6 && (
                  <button
                    type="button"
                    onClick={() => setSemanticExpanded(true)}
                    className="flex min-h-[38px] w-full items-center justify-center gap-1.5 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-[12.5px] font-medium text-white/75 transition hover:bg-white/[0.08] hover:text-white"
                  >
                    <span>展开全部 {filteredSemanticHits.length} 条</span>
                    <ChevronDown className="h-3.5 w-3.5" />
                  </button>
                )}
            </div>
          )}

          {/* 4. External sources streaming in as each finishes */}
          {visibleSourceGroups.map((group) => {
            const visibleItems =
              activeSourceFilter === group.id
                ? group.items
                : group.items.slice(0, group.visibleCount);
            const canLoadMore = visibleItems.length < group.items.length || group.hasMore;
            return (
              <div key={group.id} className="space-y-2">
                <div className="flex items-center gap-2 text-[12px] font-medium text-white/55">
                  <span>{group.name}</span>
                  <span className="tabular-nums text-white/35">
                    {group.items.length}
                    {group.hasMore ? '+' : ''}
                  </span>
                </div>
                <div className="divide-y divide-white/[0.05]">
                  {visibleItems.map((item) => {
                    const key = `${item.source_id}:${item.external_id}`;
                    const busy = playingKey === key;
                    return (
                      <button
                        key={key}
                        type="button"
                        disabled={busy}
                        onClick={() => void handlePlayExternal(item)}
                        className="group flex min-h-[54px] w-full items-center gap-3 rounded-xl px-2 py-2 text-left transition hover:bg-white/[0.06] disabled:opacity-70"
                      >
                        <CoverArt
                          src={coverUrl(item.cover_url)}
                          title={item.title}
                          seed={key}
                          rounded="lg"
                          className="h-10 w-10 shrink-0"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="truncate text-[13.5px] font-medium text-[#F5F5F7]">
                            {item.title}
                          </div>
                          <div className="truncate text-[12px] text-white/45">
                            {item.author || group.name}
                          </div>
                        </div>
                        {item.duration_ms > 0 && (
                          <span className="shrink-0 text-[11px] tabular-nums text-white/35">
                            {formatTime(item.duration_ms)}
                          </span>
                        )}
                        {busy ? (
                          <Loader2 className="h-4 w-4 shrink-0 animate-spin text-[#FA2D48]" />
                        ) : (
                          <Play className="h-4 w-4 shrink-0 text-white/35 transition group-hover:text-white" />
                        )}
                      </button>
                    );
                  })}
                </div>
                {canLoadMore ? (
                  <button
                    type="button"
                    disabled={group.loadingMore}
                    onClick={() => void handleLoadMoreSource(group.id)}
                    className="flex min-h-[40px] w-full items-center justify-center gap-1.5 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-[12.5px] font-medium text-white/75 transition hover:bg-white/[0.09] hover:text-white disabled:opacity-60"
                  >
                    {group.loadingMore ? (
                      <>
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        <span>加载中…</span>
                      </>
                    ) : group.loadError ? (
                      <span className="text-[#FF9DAA]">加载失败，点击重试</span>
                    ) : (
                      <>
                        <span>查看更多</span>
                        <ChevronDown className="h-3.5 w-3.5" />
                      </>
                    )}
                  </button>
                ) : group.expandedOnce ? (
                  <div className="pt-0.5 text-center text-[11px] text-white/35">
                    已显示全部结果
                  </div>
                ) : null}
              </div>
            );
          })}

          {/* Initial subtle skeleton while local has not answered yet */}
          {!localDone && searching && (
            <div className="divide-y divide-white/[0.04]" aria-hidden="true">
              {Array.from({ length: 3 }).map((_, i) => (
                <div key={i} className="flex items-center gap-3 py-2.5">
                  <div className="h-10 w-10 shrink-0 animate-pulse rounded-lg bg-white/[0.06]" />
                  <div className="min-w-0 flex-1 space-y-1.5">
                    <div className="h-3.5 w-2/5 animate-pulse rounded bg-white/[0.07]" />
                    <div className="h-3 w-1/4 animate-pulse rounded bg-white/[0.04]" />
                  </div>
                </div>
              ))}
            </div>
          )}

          {allEmpty && (
            <div className="py-8 text-center text-[13px] text-white/45">
              未找到与「{activeQuery}」相关的曲目
            </div>
          )}
        </section>
      )}
    </div>
  );
};
