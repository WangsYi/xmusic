import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  BookmarkPlus,
  Check,
  Download,
  Globe,
  Heart,
  ListMusic,
  Play,
  Plus,
  Shuffle,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { api, coverUrl, Playlist, SmartRule, TrackView } from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { ImportPlaylistModal } from '../components/ImportPlaylistModal';
import { TrackRow } from '../components/TrackRow';
import { usePlayer } from '../store/playerStore';
import { getSWRCache, invalidateSWRCache, setSWRCache } from '../utils/swrCache';

interface PlaylistDetailCache {
  playlist: Playlist;
  tracks: TrackView[];
}

type PlaylistCategory = 'all' | 'mine' | 'imported' | 'public';

const isFavoritesPlaylist = (pl: Playlist) => pl.source_origin === 'system:favorites';

interface PlaylistsViewProps {
  isVisibleTab?: boolean;
}

export const PlaylistsView: React.FC<PlaylistsViewProps> = ({ isVisibleTab = true }) => {
  const { playTrack, setPlayMode, updateTrackInQueue } = usePlayer();

  // Synchronously seed playlists & active detail from SWR cache for 0ms instant paint
  const [initialCache] = useState(() => {
    const list = getSWRCache<Playlist[]>('playlists:list') || [];
    const firstId = list[0]?.id || '';
    const detail = firstId
      ? getSWRCache<PlaylistDetailCache>(`playlists:detail:${firstId}`)
      : null;
    return { list, firstId, detail };
  });

  const [playlists, setPlaylists] = useState<Playlist[]>(initialCache.list);
  const [category, setCategory] = useState<PlaylistCategory>('all');
  const [selectedId, setSelectedId] = useState<string>(initialCache.firstId);
  const [selectedDetail, setSelectedDetail] = useState<Playlist | null>(
    initialCache.detail?.playlist ?? initialCache.list[0] ?? null
  );
  const [tracks, setTracks] = useState<TrackView[]>(initialCache.detail?.tracks ?? []);
  const [loading, setLoading] = useState<boolean>(initialCache.list.length === 0);
  const [loadingDetail, setLoadingDetail] = useState(false);

  const [newName, setNewName] = useState('');
  const [createSmart, setCreateSmart] = useState(false);
  const [ruleStarred, setRuleStarred] = useState(true);
  const [ruleCached, setRuleCached] = useState(false);
  const [ruleGenre, setRuleGenre] = useState('');
  const [ruleTag, setRuleTag] = useState('');
  const [ruleSort, setRuleSort] = useState('affinity_desc');
  const [cloningId, setCloningId] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [toast, setToast] = useState('');

  const detailReqIdRef = useRef(0);
  const prefetchedIds = useRef<Set<string>>(new Set());
  const inflightIds = useRef<Set<string>>(new Set());
  const toastTimerRef = useRef<number | null>(null);

  const myPlaylists = useMemo(
    () => playlists.filter((p) => p.is_owner !== false),
    [playlists],
  );
  const importedPlaylists = useMemo(
    () => playlists.filter((p) => p.is_owner !== false && p.kind === 'imported'),
    [playlists],
  );
  const publicPlaylists = useMemo(
    () => playlists.filter((p) => p.is_public && p.is_owner === false),
    [playlists],
  );
  const savedOriginSet = useMemo(
    () => new Set(myPlaylists.map((p) => p.source_origin).filter(Boolean) as string[]),
    [myPlaylists],
  );

  const categoryTabs = useMemo(() => {
    const tabs: Array<{ id: PlaylistCategory; label: string; count: number }> = [
      { id: 'all', label: '全部', count: playlists.length },
      { id: 'mine', label: '我的', count: myPlaylists.length },
    ];
    if (importedPlaylists.length > 0) {
      tabs.push({ id: 'imported', label: '导入', count: importedPlaylists.length });
    }
    if (publicPlaylists.length > 0) {
      tabs.push({ id: 'public', label: '公共合集', count: publicPlaylists.length });
    }
    return tabs;
  }, [playlists.length, myPlaylists.length, importedPlaylists.length, publicPlaylists.length]);

  const filteredPlaylists = useMemo(() => {
    switch (category) {
      case 'mine':
        return myPlaylists;
      case 'imported':
        return importedPlaylists;
      case 'public':
        return publicPlaylists;
      default:
        return playlists;
    }
  }, [category, playlists, myPlaylists, importedPlaylists, publicPlaylists]);

  const selected = useMemo(() => {
    if (filteredPlaylists.length === 0) return null;
    const fromList =
      filteredPlaylists.find((p) => p.id === selectedId) || filteredPlaylists[0] || null;
    if (fromList && selectedDetail && selectedDetail.id === fromList.id) {
      return { ...fromList, ...selectedDetail, track_count: fromList.track_count };
    }
    return fromList;
  }, [filteredPlaylists, selectedId, selectedDetail]);

  const showToast = useCallback((msg: string) => {
    setToast(msg);
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setToast(''), 2800);
  }, []);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    };
  }, []);

  const prefetchPlaylist = useCallback((plId: string) => {
    if (!plId) return;
    if (prefetchedIds.current.has(plId) || inflightIds.current.has(plId)) return;
    inflightIds.current.add(plId);
    void api
      .getPlaylist(plId)
      .then((res) => {
        const next: PlaylistDetailCache = { playlist: res.playlist, tracks: res.tracks || [] };
        setSWRCache(`playlists:detail:${plId}`, next, true);
        prefetchedIds.current.add(plId);
      })
      .catch(() => {
        // silent background prefetch
      })
      .finally(() => {
        inflightIds.current.delete(plId);
      });
  }, []);

  const loadPlaylistDetail = useCallback(async (plId: string) => {
    if (!plId) {
      setSelectedDetail(null);
      setTracks([]);
      setLoadingDetail(false);
      return;
    }
    const reqId = ++detailReqIdRef.current;
    const key = `playlists:detail:${plId}`;
    const cached = getSWRCache<PlaylistDetailCache>(key);
    if (cached) {
      setSelectedDetail(cached.playlist);
      setTracks(cached.tracks || []);
      setLoadingDetail(false);
    } else {
      setTracks((prev) => (selectedDetail?.id === plId ? prev : []));
      setLoadingDetail(true);
    }
    try {
      const res = await api.getPlaylist(plId);
      const next: PlaylistDetailCache = { playlist: res.playlist, tracks: res.tracks || [] };
      setSWRCache(key, next, true);
      prefetchedIds.current.add(plId);
      if (reqId === detailReqIdRef.current) {
        setSelectedDetail(next.playlist);
        setTracks(next.tracks);
      }
    } catch {
      // Keep cached playlist detail visible on transient revalidation failure
    } finally {
      if (reqId === detailReqIdRef.current) {
        setLoadingDetail(false);
      }
    }
  }, [selectedDetail?.id]);

  const loadPlaylists = useCallback(async (preferId?: string) => {
    const cached = getSWRCache<Playlist[]>('playlists:list');
    if (!cached) {
      setLoading(true);
    }
    try {
      const res = await api.listPlaylists();
      const next = res.playlists || [];
      setPlaylists(next);
      setSWRCache('playlists:list', next, true);
      setSelectedId((prev) => {
        if (preferId && next.some((p) => p.id === preferId)) return preferId;
        if (prev && next.some((p) => p.id === prev)) return prev;
        return next[0]?.id || '';
      });
    } catch {
      // Keep cached playlists visible on transient revalidation failure
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (isVisibleTab) {
      void loadPlaylists();
    }
  }, [isVisibleTab, loadPlaylists]);

  // Keep selected playlist aligned with active category filter
  useEffect(() => {
    if (filteredPlaylists.length === 0) return;
    if (!filteredPlaylists.some((p) => p.id === selectedId)) {
      setSelectedId(filteredPlaylists[0].id);
    }
  }, [filteredPlaylists, selectedId]);

  // Load tracks whenever selectedId changes (and revalidate when tab becomes visible)
  useEffect(() => {
    if (!isVisibleTab || !selectedId) return;
    void loadPlaylistDetail(selectedId);
  }, [isVisibleTab, selectedId, loadPlaylistDetail]);

  // Quietly prefetch the first 3 playlists into SWR cache for 0ms switching
  useEffect(() => {
    if (filteredPlaylists.length === 0) return;
    for (const p of filteredPlaylists.slice(0, 3)) {
      if (p.id === selectedId) continue;
      prefetchPlaylist(p.id);
    }
  }, [filteredPlaylists, selectedId, prefetchPlaylist]);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newName.trim()) return;
    let created: Playlist | undefined;
    if (createSmart) {
      const rules: SmartRule[] = [];
      if (ruleStarred) rules.push({ field: 'is_starred', op: 'eq', value: true });
      if (ruleCached) rules.push({ field: 'cached', op: 'eq', value: true });
      if (ruleGenre.trim()) rules.push({ field: 'genre', op: 'eq', value: ruleGenre.trim() });
      if (ruleTag.trim()) rules.push({ field: 'tag', op: 'in', value: [ruleTag.trim()] });
      const spec = JSON.stringify({ match: 'all', rules, sort: ruleSort, limit: 100 });
      created = await api.createPlaylist(newName.trim(), '动态智能歌单', false, 'smart', spec);
    } else {
      created = await api.createPlaylist(newName.trim());
    }
    setNewName('');
    setRuleGenre('');
    setRuleTag('');
    setCreateOpen(false);
    setCategory('all');
    await loadPlaylists(created?.id);
    if (created?.id) {
      showToast(`已创建歌单「${created.name}」`);
    }
  };

  const handleDelete = async (id: string) => {
    if (!confirm('确认删除该歌单？')) return;
    await api.deletePlaylist(id);
    invalidateSWRCache(`playlists:detail:${id}`);
    prefetchedIds.current.delete(id);
    setPlaylists((list) => {
      const next = list.filter((p) => p.id !== id);
      setSWRCache('playlists:list', next, true);
      if (selectedId === id) {
        setSelectedId(next[0]?.id || '');
      }
      return next;
    });
    await loadPlaylists();
  };

  const handleRemoveTrack = async (trackId: string) => {
    if (!selected) return;
    await api.removePlaylistTrack(selected.id, trackId);
    if (isFavoritesPlaylist(selected)) {
      updateTrackInQueue(trackId, { is_starred: false });
    }
    setTracks((list) => {
      const next = list.filter((t) => t.id !== trackId);
      setSWRCache(`playlists:detail:${selected.id}`, { playlist: selected, tracks: next }, true);
      return next;
    });
    await loadPlaylistDetail(selected.id);
    await loadPlaylists(selected.id);
  };

  const handleTrackStarChange = (trackId: string, starred: boolean) => {
    if (selected && isFavoritesPlaylist(selected) && !starred) {
      setTracks((list) => {
        const next = list.filter((t) => t.id !== trackId);
        setSWRCache(`playlists:detail:${selected.id}`, { playlist: selected, tracks: next }, true);
        return next;
      });
    }
    void loadPlaylists(selected?.id);
  };

  const handleClone = async (pl: Playlist) => {
    if (cloningId) return;
    setCloningId(pl.id);
    try {
      const res = await api.clonePlaylist(pl.id);
      if (res.already_saved) {
        showToast(`「${pl.name}」已在我的歌单中`);
      } else {
        showToast(`已加入我的歌单（${res.added} 首）`);
      }
      await loadPlaylists(selected?.id);
    } catch (err) {
      showToast(err instanceof Error ? err.message : '加入歌单失败');
    } finally {
      setCloningId(null);
    }
  };

  const handleAddSingleTrack = async (playlistId: string, trackId: string) => {
    try {
      await api.addPlaylistTrack(playlistId, trackId);
      invalidateSWRCache(`playlists:detail:${playlistId}`);
      prefetchedIds.current.delete(playlistId);
      showToast('已添加到我的歌单');
      await loadPlaylists(selected?.id);
    } catch {
      showToast('添加失败');
    }
  };

  const shortKind = (pl: Playlist) => {
    if (isFavoritesPlaylist(pl)) return '收藏';
    if (pl.is_public && pl.is_owner === false) return '公共';
    if (pl.is_public) return '公共';
    if (pl.kind === 'smart') return '智能';
    if (pl.kind === 'imported') return '导入';
    return '自建';
  };

  const kindLabel = (pl: Playlist) => {
    if (isFavoritesPlaylist(pl)) return '默认收藏歌单';
    if (pl.is_public && pl.is_owner === false) return '公共合集歌单';
    if (pl.is_public) return '公共合集歌单 · 我管理的';
    if (pl.kind === 'smart') return '动态智能歌单';
    if (pl.kind === 'imported') return '导入歌单';
    return '个人歌单';
  };

  const totalSongs = useMemo(
    () => playlists.reduce((sum, p) => sum + (p.track_count || 0), 0),
    [playlists],
  );

  return (
    <div className="min-w-0 space-y-4 overflow-x-hidden pb-6 sm:space-y-5">
      {/* Compact Single-Row Top Bar (matching DiscoverView) */}
      <header className="flex h-10 items-center justify-between gap-2">
        <div className="flex min-w-0 items-baseline gap-2.5">
          <h1 className="text-[22px] font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
            歌单
          </h1>
          {playlists.length > 0 && (
            <span className="truncate rounded-full border border-white/[0.08] bg-white/[0.05] px-2.5 py-0.5 text-[11px] text-white/55 tabular-nums">
              {playlists.length} 个 · {totalSongs.toLocaleString()} 首
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            onClick={() => setCreateOpen((v) => !v)}
            aria-expanded={createOpen}
            className={`flex h-9 items-center gap-1 rounded-full border px-3 text-xs font-medium transition active:scale-[0.97] ${
              createOpen
                ? 'border-white/25 bg-white/[0.15] text-white'
                : 'border-white/[0.1] bg-[#16161B]/92 text-white/80 hover:bg-white/[0.12] hover:text-white'
            }`}
          >
            <Plus className="h-3.5 w-3.5" />
            新建
          </button>
          <button
            type="button"
            onClick={() => setImportOpen(true)}
            className="flex h-9 items-center gap-1.5 rounded-full bg-white px-3.5 text-xs font-semibold text-black transition hover:bg-white/90 active:scale-[0.97]"
          >
            <Download className="h-3.5 w-3.5" />
            导入
          </button>
        </div>
      </header>

      {/* Collapsible Create Playlist Panel */}
      {createOpen && (
        <form
          onSubmit={handleCreate}
          className="space-y-3 rounded-2xl border border-white/[0.09] bg-[#141418]/95 p-3.5 sm:p-4"
        >
          <div className="flex gap-2">
            <input
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder={createSmart ? '智能歌单名称' : '新建歌单名称'}
              className="min-w-0 flex-1 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
            />
            <button
              type="submit"
              disabled={!newName.trim()}
              className="flex shrink-0 items-center gap-1 rounded-xl bg-white px-3.5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              <Plus className="h-3.5 w-3.5" />
              创建
            </button>
          </div>

          <label className="flex cursor-pointer select-none items-center gap-2 text-[11px] text-white/55 hover:text-white/80">
            <input
              type="checkbox"
              checked={createSmart}
              onChange={(e) => setCreateSmart(e.target.checked)}
              className="rounded accent-[#FA2D48]"
            />
            <Sparkles className="h-3.5 w-3.5 text-white/45" />
            动态智能歌单（按规则自动生成）
          </label>

          {createSmart && (
            <div className="space-y-2.5 border-t border-white/[0.07] pt-3 text-[11px]">
              <div className="flex flex-wrap gap-4">
                <label className="flex cursor-pointer items-center gap-1.5 text-white/60">
                  <input
                    type="checkbox"
                    checked={ruleStarred}
                    onChange={(e) => setRuleStarred(e.target.checked)}
                    className="rounded accent-[#FA2D48]"
                  />
                  仅红心收藏
                </label>
                <label className="flex cursor-pointer items-center gap-1.5 text-white/60">
                  <input
                    type="checkbox"
                    checked={ruleCached}
                    onChange={(e) => setRuleCached(e.target.checked)}
                    className="rounded accent-[#FA2D48]"
                  />
                  仅已缓存
                </label>
              </div>
              <div className="grid grid-cols-2 gap-2">
                <input
                  value={ruleGenre}
                  onChange={(e) => setRuleGenre(e.target.value)}
                  placeholder="曲风（可选）"
                  className="rounded-lg border border-white/[0.08] bg-white/[0.04] px-2.5 py-1.5 text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                />
                <input
                  value={ruleTag}
                  onChange={(e) => setRuleTag(e.target.value)}
                  placeholder="标签（可选）"
                  className="rounded-lg border border-white/[0.08] bg-white/[0.04] px-2.5 py-1.5 text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                />
              </div>
              <select
                value={ruleSort}
                onChange={(e) => setRuleSort(e.target.value)}
                className="w-full rounded-lg border border-white/[0.08] bg-[#141417] px-2.5 py-1.5 text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              >
                <option value="affinity_desc">排序：亲和度优先</option>
                <option value="play_count_desc">排序：播放最多</option>
                <option value="recent_desc">排序：最近播放</option>
                <option value="random">排序：随机打散</option>
              </select>
            </div>
          )}
        </form>
      )}

      {toast && (
        <div className="flex items-center gap-1.5 rounded-xl border border-white/[0.08] bg-[#16161B]/95 px-3 py-1.5 text-[12px] text-white/85">
          <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#22C55E]" />
          {toast}
        </div>
      )}

      {/* Category Filter Pills (matching DiscoverView platform pills) */}
      {categoryTabs.length > 1 && (
        <div className="no-scrollbar -mx-1 flex gap-1.5 overflow-x-auto px-1 pb-0.5">
          {categoryTabs.map((tab) => {
            const active = category === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => setCategory(tab.id)}
                className={`h-8 shrink-0 whitespace-nowrap rounded-full px-3.5 text-[12.5px] transition active:scale-[0.97] ${
                  active
                    ? 'bg-white font-medium text-black'
                    : 'border border-white/[0.07] bg-white/[0.04] text-white/60 hover:bg-white/[0.09] hover:text-[#F5F5F7]'
                }`}
              >
                {tab.label}
                <span
                  className={`ml-1.5 text-[11px] tabular-nums ${
                    active ? 'text-black/55' : 'text-white/35'
                  }`}
                >
                  {tab.count}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {/* Compact Playlist Cover Shelf: Horizontal Scroll on Mobile, Tight Grid on Desktop */}
      {loading && playlists.length === 0 ? (
        <div className="no-scrollbar -mx-1 flex gap-2.5 overflow-x-auto px-1 pb-1 sm:mx-0 sm:grid sm:grid-cols-5 sm:gap-3 sm:overflow-visible sm:px-0 sm:pb-0 lg:grid-cols-7 xl:grid-cols-8">
          {Array.from({ length: 6 }).map((_, i) => (
            <div key={i} className="w-[92px] shrink-0 animate-pulse sm:w-auto sm:min-w-0">
              <div className="aspect-square w-full rounded-xl bg-white/[0.06]" />
              <div className="mt-1.5 h-3 w-4/5 rounded bg-white/[0.06]" />
              <div className="mt-1 h-2.5 w-1/2 rounded bg-white/[0.04]" />
            </div>
          ))}
        </div>
      ) : filteredPlaylists.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-white/[0.07] bg-white/[0.02] py-12 text-center">
          <ListMusic className="h-6 w-6 text-white/25" />
          <p className="text-[13px] text-white/45">还没有歌单，点击右上角「新建」或「导入」</p>
        </div>
      ) : (
        <div className="no-scrollbar -mx-1 flex snap-x gap-2.5 overflow-x-auto px-1 pb-1 sm:mx-0 sm:grid sm:grid-cols-5 sm:gap-3 sm:overflow-visible sm:px-0 sm:pb-0 lg:grid-cols-7 xl:grid-cols-8">
          {filteredPlaylists.map((pl) => {
            const isSelected = pl.id === selected?.id;
            const isFav = isFavoritesPlaylist(pl);
            return (
              <button
                key={pl.id}
                type="button"
                onClick={() => setSelectedId(pl.id)}
                onPointerEnter={() => prefetchPlaylist(pl.id)}
                onFocus={() => prefetchPlaylist(pl.id)}
                className="group flex w-[92px] shrink-0 snap-start flex-col text-left focus:outline-none sm:w-auto sm:min-w-0"
              >
                <div
                  className={`relative aspect-square w-full overflow-hidden rounded-xl transition duration-200 ${
                    isSelected
                      ? 'ring-2 ring-[#FA2D48] shadow-[0_8px_22px_rgba(250,45,72,0.2)]'
                      : 'ring-1 ring-white/[0.08] group-hover:ring-white/25'
                  }`}
                >
                  {isFav ? (
                    <div className="flex h-full w-full items-center justify-center bg-gradient-to-br from-[#FA2D48]/45 via-[#9E1B32]/45 to-[#16161B]">
                      <Heart className="h-8 w-8 fill-[#FA2D48] text-[#FA2D48] transition duration-300 group-hover:scale-105" />
                    </div>
                  ) : (
                    <CoverArt
                      src={pl.cover_url ? coverUrl(pl.cover_url) : undefined}
                      title={pl.name}
                      seed={pl.id || pl.name}
                      rounded="xl"
                      className="h-full w-full transition duration-300 group-hover:scale-[1.03]"
                    />
                  )}
                  {pl.is_public && (
                    <span className="absolute right-1.5 top-1.5 flex h-5 w-5 items-center justify-center rounded-full bg-black/55 text-white/80">
                      <Globe className="h-3 w-3" />
                    </span>
                  )}
                  {pl.kind === 'smart' && (
                    <span className="absolute right-1.5 top-1.5 flex h-5 w-5 items-center justify-center rounded-full bg-black/55 text-white/85">
                      <Sparkles className="h-3 w-3" />
                    </span>
                  )}
                </div>
                <div className="mt-1.5 min-w-0">
                  <div
                    className={`truncate text-[12px] font-medium transition ${
                      isSelected ? 'text-[#FA2D48]' : 'text-white/85 group-hover:text-[#F5F5F7]'
                    }`}
                  >
                    {pl.name}
                  </div>
                  <div className="truncate text-[10.5px] text-white/40 tabular-nums">
                    {pl.kind === 'smart'
                      ? '智能规则'
                      : `${shortKind(pl)} · ${pl.track_count}首`}
                  </div>
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Selected Playlist Compact Header Bar + Borderless Track List */}
      {selected && (
        <section className="min-w-0 space-y-2 border-t border-white/[0.08] pt-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-2">
                <h2 className="truncate text-[16px] font-semibold tracking-tight text-[#F5F5F7] sm:text-[18px]">
                  {selected.name}
                </h2>
                <span className="shrink-0 text-[11px] text-white/45 tabular-nums">
                  {tracks.length || selected.track_count} 首
                </span>
              </div>
              <div className="flex items-center gap-1 truncate text-[11px] text-white/40">
                {selected.is_public && <Globe className="h-3 w-3 shrink-0" />}
                <span className="truncate">
                  {kindLabel(selected)}
                  {selected.description ? ` · ${selected.description}` : ''}
                </span>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-1.5">
              {tracks.length > 0 && (
                <>
                  <button
                    type="button"
                    onClick={() => playTrack(tracks[0], tracks)}
                    className="flex h-8 items-center justify-center gap-1.5 rounded-full bg-white px-3.5 text-[12px] font-semibold text-black transition hover:bg-white/90 active:scale-[0.97]"
                  >
                    <Play className="h-3 w-3 fill-current" />
                    播放全部
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setPlayMode('shuffle');
                      const pick = tracks[Math.floor(Math.random() * tracks.length)];
                      playTrack(pick, tracks);
                    }}
                    title="随机播放"
                    aria-label="随机播放"
                    className="flex h-8 w-8 items-center justify-center rounded-full border border-white/[0.1] bg-white/[0.06] text-white/80 transition hover:bg-white/[0.14] hover:text-white active:scale-[0.96]"
                  >
                    <Shuffle className="h-3.5 w-3.5" />
                  </button>
                </>
              )}
              {selected.is_public && selected.is_owner === false && (
                <button
                  type="button"
                  onClick={() => void handleClone(selected)}
                  disabled={cloningId === selected.id}
                  className="flex h-8 items-center gap-1 rounded-full border border-white/[0.12] bg-white/[0.08] px-3 text-[12px] font-medium text-white transition hover:bg-white/[0.14] disabled:opacity-50"
                >
                  {savedOriginSet.has(`cloned:${selected.id}`) ? (
                    <>
                      <Check className="h-3.5 w-3.5 text-[#22C55E]" />
                      已加入
                    </>
                  ) : (
                    <>
                      <BookmarkPlus className="h-3.5 w-3.5" />
                      {cloningId === selected.id ? '加入中...' : '收藏歌单'}
                    </>
                  )}
                </button>
              )}
              {selected.is_owner !== false && !isFavoritesPlaylist(selected) && (
                <button
                  type="button"
                  onClick={() => void handleDelete(selected.id)}
                  title="删除歌单"
                  aria-label="删除歌单"
                  className="flex h-8 w-8 items-center justify-center rounded-full border border-white/[0.08] bg-white/[0.05] text-white/55 transition hover:bg-white/[0.12] hover:text-[#FA2D48]"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
          </div>

          {loadingDetail && tracks.length === 0 ? (
            <div className="mt-2 divide-y divide-white/[0.04]" aria-busy="true">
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
                </div>
              ))}
            </div>
          ) : tracks.length === 0 ? (
            <div className="py-14 text-center text-[13px] text-white/40">
              歌单暂无曲目
            </div>
          ) : (
            <div className="mt-2 divide-y divide-white/[0.04]">
              {tracks.map((tr, i) => (
                <TrackRow
                  key={tr.id}
                  track={tr}
                  list={tracks}
                  index={i}
                  playlists={myPlaylists}
                  onAddToPlaylist={handleAddSingleTrack}
                  onStarChange={handleTrackStarChange}
                  extraAction={
                    selected.is_owner !== false && selected.kind !== 'smart' ? (
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleRemoveTrack(tr.id);
                        }}
                        className="rounded-lg p-1.5 text-white/35 transition hover:bg-white/[0.08] hover:text-[#FA2D48]"
                        title="移出歌单"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    ) : undefined
                  }
                />
              ))}
            </div>
          )}
        </section>
      )}

      <ImportPlaylistModal
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onImported={(firstPl, msg) => {
          invalidateSWRCache('playlists:');
          prefetchedIds.current.clear();
          if (msg) showToast(msg);
          setCategory('all');
          void loadPlaylists(firstPl?.id);
          if (firstPl?.id) {
            setSelectedId(firstPl.id);
            void loadPlaylistDetail(firstPl.id);
          }
        }}
      />
    </div>
  );
};
