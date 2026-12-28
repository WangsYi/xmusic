import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronRight,
  Clock,
  Compass,
  Disc3,
  Globe,
  Hash,
  Heart,
  LayoutGrid,
  Loader2,
  Mic2,
  Music2,
  Play,
  Radio,
  RotateCcw,
  Search,
  Shuffle,
  Tag as TagIcon,
  ThumbsDown,
  X,
} from 'lucide-react';
import {
  api,
  LibraryBrowseParams,
  LibraryBrowseResponse,
  LibraryFacetItem,
  LibraryFacets,
  Playlist,
  TrackView,
} from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { TrackRow } from '../components/TrackRow';
import { usePlayer } from '../store/playerStore';
import { getSWRCache, invalidateSWRCache, setSWRCache } from '../utils/swrCache';

interface LibraryViewProps {
  onSimilarRoam?: (track: TrackView) => void;
}

type ScopeTabKey = 'all' | 'local' | 'starred' | 'cached';
type DimensionKey =
  | 'overview'
  | 'artists'
  | 'languages'
  | 'genres'
  | 'moods'
  | 'scenes'
  | 'eras'
  | 'tags'
  | 'collections';
type SortKey = 'popular' | 'recent' | 'title';

interface ActiveFilters {
  artist: string;
  artist_prefix: string;
  language: string;
  genre: string;
  mood: string;
  scene: string;
  era: string;
  tag: string;
  collection_id: string;
  collection_name: string;
}

const EMPTY_FILTERS: ActiveFilters = {
  artist: '',
  artist_prefix: '',
  language: '',
  genre: '',
  mood: '',
  scene: '',
  era: '',
  tag: '',
  collection_id: '',
  collection_name: '',
};

const PAGE_SIZE = 60;

const SINGER_INDEX_LETTERS = [
  '热门',
  'A',
  'B',
  'C',
  'D',
  'E',
  'F',
  'G',
  'H',
  'I',
  'J',
  'K',
  'L',
  'M',
  'N',
  'O',
  'P',
  'Q',
  'R',
  'S',
  'T',
  'U',
  'V',
  'W',
  'X',
  'Y',
  'Z',
  '#',
] as const;

const DIMENSIONS: Array<{
  key: DimensionKey;
  label: string;
  icon: React.FC<{ className?: string }>;
}> = [
  { key: 'overview', label: '点歌总览', icon: LayoutGrid },
  { key: 'artists', label: '按歌手', icon: Mic2 },
  { key: 'languages', label: '语种', icon: Globe },
  { key: 'genres', label: '曲风', icon: Music2 },
  { key: 'moods', label: '情绪', icon: Heart },
  { key: 'scenes', label: '场景', icon: Compass },
  { key: 'eras', label: '年代', icon: Clock },
  { key: 'tags', label: '标签', icon: Hash },
  { key: 'collections', label: '合集', icon: Disc3 },
];

const SORT_OPTIONS: Array<{ key: SortKey; label: string }> = [
  { key: 'popular', label: '热门' },
  { key: 'recent', label: '最新' },
  { key: 'title', label: '歌名' },
];

function scopeTabToParams(tab: ScopeTabKey): {
  scope: 'all' | 'local';
  filter: 'all' | 'starred' | 'cached';
} {
  if (tab === 'all') return { scope: 'all', filter: 'all' };
  if (tab === 'local') return { scope: 'local', filter: 'all' };
  if (tab === 'starred') return { scope: 'local', filter: 'starred' };
  return { scope: 'local', filter: 'cached' };
}

function facetsCacheKey(scope: 'all' | 'local'): string {
  return `library:facets:${scope}`;
}

function browseCacheKey(
  scope: 'all' | 'local',
  filter: 'all' | 'starred' | 'cached',
  sort: SortKey
): string {
  return `library:browse:${scope}:${filter}:${sort}`;
}

export const LibraryView: React.FC<LibraryViewProps> = ({ onSimilarRoam }) => {
  const { playTrack, setPlayMode } = usePlayer();

  // Primary navigation & search state
  const [scopeTab, setScopeTab] = useState<ScopeTabKey>('all');
  const [dimension, setDimension] = useState<DimensionKey>('overview');
  const [sort, setSort] = useState<SortKey>('popular');
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [filters, setFilters] = useState<ActiveFilters>(EMPTY_FILTERS);
  const [showAllSingers, setShowAllSingers] = useState(false);

  const { scope, filter } = useMemo(() => scopeTabToParams(scopeTab), [scopeTab]);

  // Facets state (hydrated immediately from SWR preload in App.tsx)
  const [facets, setFacets] = useState<LibraryFacets | null>(
    () => getSWRCache<LibraryFacets>(facetsCacheKey('all')) ?? null
  );
  const [facetsLoading, setFacetsLoading] = useState<boolean>(
    () => !getSWRCache<LibraryFacets>(facetsCacheKey('all'))
  );

  // Paginated song list state
  const initialBrowse = getSWRCache<LibraryBrowseResponse>(browseCacheKey('all', 'all', 'popular'));
  const [items, setItems] = useState<TrackView[]>(() => initialBrowse?.items ?? []);
  const [total, setTotal] = useState<number>(() => initialBrowse?.total ?? 0);
  const [hasMore, setHasMore] = useState<boolean>(() => initialBrowse?.has_more ?? false);
  const [loading, setLoading] = useState<boolean>(() => !initialBrowse);
  const [loadingMore, setLoadingMore] = useState(false);

  // Playlists & toast
  const [playlists, setPlaylists] = useState<Playlist[]>(
    () => getSWRCache<Playlist[]>('playlists:list') ?? []
  );
  const [toast, setToast] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const toastTimerRef = useRef<number | null>(null);
  const browseReqIdRef = useRef(0);
  const facetsReqIdRef = useRef(0);
  const songListAnchorRef = useRef<HTMLDivElement | null>(null);

  // Taxonomy & Tag editor modal state (local non-cat_ tracks only)
  const [editing, setEditing] = useState<TrackView | null>(null);
  const [taxForm, setTaxForm] = useState({
    genre: '',
    mood: '',
    scene: '',
    language: '',
    era: '',
  });
  const [newTagName, setNewTagName] = useState('');
  const [savingTax, setSavingTax] = useState(false);

  const showToast = useCallback((msg: string) => {
    setToast(msg);
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setToast(''), 2200);
  }, []);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    };
  }, []);

  // Debounce search query (~180ms)
  useEffect(() => {
    const t = window.setTimeout(() => {
      setDebouncedQuery(query.trim());
    }, 180);
    return () => window.clearTimeout(t);
  }, [query]);

  // Load playlists once for "Add to Playlist" action
  useEffect(() => {
    void api
      .listPlaylists()
      .then((r) => {
        const next = r.playlists || [];
        setPlaylists(next);
        setSWRCache('playlists:list', next, true);
      })
      .catch(() => {});
  }, []);

  // Load facets whenever scope changes
  const fetchFacets = useCallback(async (targetScope: 'all' | 'local', forceSilent = false) => {
    const reqId = ++facetsReqIdRef.current;
    const key = facetsCacheKey(targetScope);
    if (!forceSilent) {
      const cached = getSWRCache<LibraryFacets>(key);
      if (cached) {
        setFacets(cached);
        setFacetsLoading(false);
      } else {
        setFacetsLoading(true);
      }
    }
    try {
      const res = await api.libraryFacets(targetScope);
      setSWRCache(key, res, true);
      if (reqId === facetsReqIdRef.current) {
        setFacets(res);
      }
    } catch {
      // Keep cached facets visible on transient error
    } finally {
      if (reqId === facetsReqIdRef.current) {
        setFacetsLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void fetchFacets(scope);
  }, [scope, fetchFacets]);

  const hasActiveFilters = useMemo(() => {
    return Boolean(
      debouncedQuery ||
        filters.artist ||
        filters.artist_prefix ||
        filters.language ||
        filters.genre ||
        filters.mood ||
        filters.scene ||
        filters.era ||
        filters.tag ||
        filters.collection_id
    );
  }, [debouncedQuery, filters]);

  const buildBrowseParams = useCallback(
    (offset: number): LibraryBrowseParams => ({
      scope,
      filter,
      artist: filters.artist || undefined,
      artist_prefix: filters.artist_prefix || undefined,
      language: filters.language || undefined,
      genre: filters.genre || undefined,
      mood: filters.mood || undefined,
      scene: filters.scene || undefined,
      era: filters.era || undefined,
      tag: filters.tag || undefined,
      collection_id: filters.collection_id || undefined,
      q: debouncedQuery || undefined,
      sort,
      limit: PAGE_SIZE,
      offset,
    }),
    [scope, filter, filters, debouncedQuery, sort]
  );

  // Fetch first page whenever query/scope/filter/dimensions/sort change
  useEffect(() => {
    const reqId = ++browseReqIdRef.current;
    const isDefaultUnfiltered = !hasActiveFilters;
    const cKey = browseCacheKey(scope, filter, sort);

    if (isDefaultUnfiltered) {
      const cached = getSWRCache<LibraryBrowseResponse>(cKey);
      if (cached) {
        setItems(cached.items || []);
        setTotal(cached.total || 0);
        setHasMore(Boolean(cached.has_more));
        setLoading(false);
      } else {
        setLoading(true);
      }
    } else {
      setLoading(true);
    }

    setLoadingMore(false);

    void api
      .libraryBrowse(buildBrowseParams(0))
      .then((res) => {
        if (reqId !== browseReqIdRef.current) return;
        const nextItems = res.items || [];
        const nextTotal = res.total ?? nextItems.length;
        const nextHasMore = Boolean(res.has_more);
        setItems(nextItems);
        setTotal(nextTotal);
        setHasMore(nextHasMore);
        if (isDefaultUnfiltered) {
          setSWRCache(
            cKey,
            { items: nextItems, total: nextTotal, has_more: nextHasMore },
            true
          );
        }
      })
      .catch(() => {
        // Keep previous state on transient network failure
      })
      .finally(() => {
        if (reqId === browseReqIdRef.current) {
          setLoading(false);
        }
      });
  }, [scope, filter, sort, hasActiveFilters, buildBrowseParams]);

  // Paginated load more
  const handleLoadMore = async () => {
    if (loadingMore || !hasMore) return;
    const reqId = browseReqIdRef.current;
    setLoadingMore(true);
    try {
      const res = await api.libraryBrowse(buildBrowseParams(items.length));
      if (reqId !== browseReqIdRef.current) return;
      const incoming = res.items || [];
      setItems((prev) => {
        const seen = new Set(prev.map((x) => x.id));
        const merged = [...prev];
        for (const tr of incoming) {
          if (!seen.has(tr.id)) {
            seen.add(tr.id);
            merged.push(tr);
          }
        }
        return merged;
      });
      setTotal(res.total ?? items.length + incoming.length);
      setHasMore(Boolean(res.has_more));
    } catch {
      showToast('加载更多失败，请重试');
    } finally {
      if (reqId === browseReqIdRef.current) {
        setLoadingMore(false);
      }
    }
  };

  // Multi-dimension filter helpers
  const toggleFilter = (
    key: 'artist' | 'language' | 'genre' | 'mood' | 'scene' | 'era' | 'tag',
    value: string
  ) => {
    setFilters((prev) => {
      const nextVal = prev[key] === value ? '' : value;
      if (key === 'artist') {
        return { ...prev, artist: nextVal, artist_prefix: nextVal ? '' : prev.artist_prefix };
      }
      return { ...prev, [key]: nextVal };
    });
  };

  const selectSingerLetter = (letter: string) => {
    setShowAllSingers(false);
    if (letter === '热门') {
      setFilters((prev) => ({ ...prev, artist_prefix: '', artist: '' }));
    } else {
      setFilters((prev) => ({
        ...prev,
        artist_prefix: prev.artist_prefix === letter ? '' : letter,
        artist: '',
      }));
    }
  };

  const toggleCollection = (item: LibraryFacetItem) => {
    const colId = item.id || item.name;
    setFilters((prev) => {
      if (prev.collection_id === colId) {
        return { ...prev, collection_id: '', collection_name: '' };
      }
      return { ...prev, collection_id: colId, collection_name: item.name };
    });
  };

  const resetAllFilters = () => {
    setQuery('');
    setDebouncedQuery('');
    setFilters(EMPTY_FILTERS);
  };

  // Active chips list
  const activeChips = useMemo(() => {
    const chips: Array<{ key: string; label: string; onRemove: () => void }> = [];
    if (filters.artist) {
      chips.push({
        key: 'artist',
        label: `歌手: ${filters.artist}`,
        onRemove: () => setFilters((p) => ({ ...p, artist: '' })),
      });
    }
    if (filters.artist_prefix) {
      chips.push({
        key: 'artist_prefix',
        label: `首字母: ${filters.artist_prefix}`,
        onRemove: () => setFilters((p) => ({ ...p, artist_prefix: '' })),
      });
    }
    if (filters.language) {
      chips.push({
        key: 'language',
        label: `语种: ${filters.language}`,
        onRemove: () => setFilters((p) => ({ ...p, language: '' })),
      });
    }
    if (filters.genre) {
      chips.push({
        key: 'genre',
        label: `曲风: ${filters.genre}`,
        onRemove: () => setFilters((p) => ({ ...p, genre: '' })),
      });
    }
    if (filters.mood) {
      chips.push({
        key: 'mood',
        label: `情绪: ${filters.mood}`,
        onRemove: () => setFilters((p) => ({ ...p, mood: '' })),
      });
    }
    if (filters.scene) {
      chips.push({
        key: 'scene',
        label: `场景: ${filters.scene}`,
        onRemove: () => setFilters((p) => ({ ...p, scene: '' })),
      });
    }
    if (filters.era) {
      chips.push({
        key: 'era',
        label: `年代: ${filters.era}`,
        onRemove: () => setFilters((p) => ({ ...p, era: '' })),
      });
    }
    if (filters.tag) {
      chips.push({
        key: 'tag',
        label: `标签: ${filters.tag}`,
        onRemove: () => setFilters((p) => ({ ...p, tag: '' })),
      });
    }
    if (filters.collection_id) {
      chips.push({
        key: 'collection',
        label: `合集: ${filters.collection_name || filters.collection_id}`,
        onRemove: () => setFilters((p) => ({ ...p, collection_id: '', collection_name: '' })),
      });
    }
    if (debouncedQuery) {
      chips.push({
        key: 'q',
        label: `搜索: ${debouncedQuery}`,
        onRemove: () => {
          setQuery('');
          setDebouncedQuery('');
        },
      });
    }
    return chips;
  }, [filters, debouncedQuery]);

  // Singer hall derived lists
  const availableSingerLetters = useMemo(() => {
    const set = new Set<string>();
    (facets?.artists || []).forEach((a) => {
      if (a.initial) set.add(a.initial.toUpperCase());
    });
    return set;
  }, [facets?.artists]);

  const activeSingerLetter = filters.artist_prefix || '热门';

  const filteredSingers = useMemo(() => {
    const all = facets?.artists || [];
    if (!filters.artist_prefix) return all;
    const target = filters.artist_prefix.toUpperCase();
    return all.filter((a) => (a.initial || '#').toUpperCase() === target);
  }, [facets?.artists, filters.artist_prefix]);

  const visibleSingers = useMemo(() => {
    if (showAllSingers || filters.artist_prefix) return filteredSingers;
    return filteredSingers.slice(0, 36);
  }, [filteredSingers, showAllSingers, filters.artist_prefix]);

  // Track actions
  const handleAddToPlaylist = async (playlistId: string, trackId: string) => {
    try {
      await api.addPlaylistTrack(playlistId, trackId);
      invalidateSWRCache(`playlists:detail:${playlistId}`);
      void api
        .listPlaylists()
        .then((r) => {
          const next = r.playlists || [];
          setPlaylists(next);
          setSWRCache('playlists:list', next, true);
        })
        .catch(() => {});
      showToast('已添加到歌单');
    } catch {
      showToast('添加到歌单失败');
    }
  };

  const handleStarChange = (trackId: string, starred: boolean) => {
    invalidateSWRCache('library:');
    setItems((prev) => {
      if (filter === 'starred' && !starred) {
        return prev.filter((x) => x.id !== trackId);
      }
      return prev.map((x) => (x.id === trackId ? { ...x, is_starred: starred } : x));
    });
    if (filter === 'starred' && !starred) {
      setTotal((t) => Math.max(0, t - 1));
    }
    setFacets((prev) =>
      prev
        ? {
            ...prev,
            totals: {
              ...prev.totals,
              starred: Math.max(0, prev.totals.starred + (starred ? 1 : -1)),
            },
          }
        : prev
    );
  };

  const handleDislike = async (tr: TrackView) => {
    try {
      await api.dislikeTrack(tr.id, true);
      invalidateSWRCache('roam:');
      invalidateSWRCache('library:');
      setItems((list) => list.filter((x) => x.id !== tr.id));
      setTotal((t) => Math.max(0, t - 1));
      showToast(`已标记不再推荐「${tr.title}」`);
    } catch {
      showToast('操作失败，请重试');
    }
  };

  // Taxonomy & Tag editor modal actions (local non-cat_ tracks only)
  const openEditor = (tr: TrackView) => {
    if (tr.id.startsWith('cat_')) return;
    setEditing(tr);
    setTaxForm({
      genre: tr.genre || '',
      mood: tr.mood || '',
      scene: tr.scene || '',
      language: tr.language || '',
      era: tr.era || '',
    });
    setNewTagName('');
  };

  const saveTaxonomy = async () => {
    if (!editing || savingTax) return;
    setSavingTax(true);
    try {
      const updated = await api.updateTaxonomy(editing.id, taxForm);
      setEditing(updated);
      setItems((list) => list.map((x) => (x.id === updated.id ? updated : x)));
      invalidateSWRCache('library:');
      void fetchFacets(scope, true);
      showToast('分类信息已保存');
    } catch {
      showToast('保存分类失败');
    } finally {
      setSavingTax(false);
    }
  };

  const addTag = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editing || !newTagName.trim()) return;
    try {
      const res = await api.addTrackTag(editing.id, newTagName.trim(), 'custom');
      const updated = { ...editing, tags: res.tags };
      setEditing(updated);
      setItems((list) => list.map((x) => (x.id === editing.id ? updated : x)));
      setNewTagName('');
      invalidateSWRCache('library:facets:');
      void fetchFacets(scope, true);
    } catch {
      showToast('添加标签失败');
    }
  };

  const removeTag = async (tagId: string) => {
    if (!editing) return;
    try {
      const res = await api.removeTrackTag(editing.id, tagId);
      const updated = { ...editing, tags: res.tags };
      setEditing(updated);
      setItems((list) => list.map((x) => (x.id === editing.id ? updated : x)));
      invalidateSWRCache('library:facets:');
      void fetchFacets(scope, true);
    } catch {
      showToast('移除标签失败');
    }
  };

  // Helper to render tactile KTV category cards for languages/genres/moods/scenes/eras
  const renderFacetGrid = (
    facetList: LibraryFacetItem[],
    filterKey: 'language' | 'genre' | 'mood' | 'scene' | 'era',
    emptyText: string
  ) => {
    if (facetsLoading && facetList.length === 0) {
      return (
        <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5">
          {Array.from({ length: 10 }).map((_, idx) => (
            <div
              key={idx}
              className="h-[68px] rounded-xl border border-white/[0.06] bg-white/[0.03]"
            />
          ))}
        </div>
      );
    }
    if (facetList.length === 0) {
      return (
        <div className="rounded-2xl border border-white/[0.06] bg-[#141417] py-10 text-center text-[13px] text-white/40">
          {emptyText}
        </div>
      );
    }
    const maxCount = Math.max(1, ...facetList.map((x) => x.count));
    const currentValue = filters[filterKey];
    return (
      <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5">
        {facetList.map((item) => {
          const active = currentValue === item.name;
          const pct = Math.max(8, Math.round((item.count / maxCount) * 100));
          return (
            <button
              key={item.name}
              type="button"
              onClick={() => toggleFilter(filterKey, item.name)}
              className={`group relative flex flex-col justify-between overflow-hidden rounded-xl border p-3.5 text-left transition-colors ${
                active
                  ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14] text-white'
                  : 'border-white/[0.08] bg-[#141417] text-[#F5F5F7] hover:border-white/[0.18] hover:bg-white/[0.06]'
              }`}
            >
              <div className="flex items-baseline justify-between gap-2">
                <span className="truncate text-[14px] font-semibold tracking-tight">
                  {item.name}
                </span>
                <span
                  className={`shrink-0 text-[11px] tabular-nums ${
                    active ? 'text-[#FA2D48]' : 'text-white/45'
                  }`}
                >
                  {item.count.toLocaleString()}
                </span>
              </div>
              <div className="mt-2.5 h-[3px] w-full overflow-hidden rounded-full bg-white/[0.06]">
                <div
                  className={`h-full rounded-full ${
                    active ? 'bg-[#FA2D48]' : 'bg-white/25 group-hover:bg-white/40'
                  }`}
                  style={{ width: `${pct}%` }}
                />
              </div>
            </button>
          );
        })}
      </div>
    );
  };

  const totals = facets?.totals;
  const scopeTabs: Array<{ key: ScopeTabKey; label: string; count?: number }> = [
    { key: 'all', label: '全部曲库', count: totals?.all },
    { key: 'local', label: '本地曲库', count: totals?.local },
    { key: 'starred', label: '红心收藏', count: totals?.starred },
    { key: 'cached', label: '已缓存', count: totals?.cached },
  ];

  const remainingCount = Math.max(0, total - items.length);
  const showSearchInput = searchOpen || Boolean(query);

  return (
    <div className="min-w-0 space-y-3.5 pb-8 sm:space-y-4">
      {/* Compact Single-Row Top Bar: Title + Totals + Play/Shuffle + Collapsible Search Icon */}
      <header className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-baseline gap-2.5">
            <h1 className="text-[22px] font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
              曲库
            </h1>
            <span className="truncate rounded-full border border-white/[0.08] bg-white/[0.05] px-2.5 py-0.5 text-[11px] text-white/55 tabular-nums">
              {totals ? (
                <>
                  {totals.all.toLocaleString()} 首
                  <span className="hidden sm:inline">
                    {' '}· 本地 {totals.local.toLocaleString()} · 云端 {totals.catalog.toLocaleString()}
                  </span>
                </>
              ) : (
                `${total.toLocaleString()} 首`
              )}
            </span>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {items.length > 0 && (
              <>
                <button
                  type="button"
                  onClick={() => {
                    setPlayMode('shuffle');
                    const pick = items[Math.floor(Math.random() * items.length)];
                    playTrack(pick, items);
                  }}
                  title="随机播放当前列表"
                  aria-label="随机播放"
                  className="flex h-9 w-9 items-center justify-center rounded-full border border-white/[0.1] bg-[#16161B]/92 text-white/80 transition hover:bg-white/[0.12] hover:text-white active:scale-[0.95] sm:w-auto sm:gap-1.5 sm:px-3.5"
                >
                  <Shuffle className="h-3.5 w-3.5" />
                  <span className="hidden text-[12.5px] font-medium sm:inline">随机</span>
                </button>
                <button
                  type="button"
                  onClick={() => playTrack(items[0], items)}
                  className="flex h-9 items-center gap-1 rounded-full bg-white px-3.5 text-[12.5px] font-semibold text-black transition hover:bg-white/90 active:scale-[0.97]"
                >
                  <Play className="h-3.5 w-3.5 fill-current" />
                  <span>播放</span>
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => {
                if (showSearchInput) {
                  setQuery('');
                  setDebouncedQuery('');
                  setSearchOpen(false);
                } else {
                  setSearchOpen(true);
                  window.setTimeout(() => searchInputRef.current?.focus(), 40);
                }
              }}
              aria-label={showSearchInput ? '收起曲库搜索' : '搜索曲库'}
              aria-expanded={showSearchInput}
              className={`flex h-9 w-9 items-center justify-center rounded-full border transition active:scale-[0.95] ${
                showSearchInput
                  ? 'border-white/25 bg-white text-black'
                  : 'border-white/[0.1] bg-[#16161B]/92 text-white/80 hover:bg-white/[0.12] hover:text-white'
              }`}
            >
              {showSearchInput ? <X className="h-4 w-4" /> : <Search className="h-4 w-4" />}
            </button>
          </div>
        </div>

        {/* Collapsible Search Input */}
        {showSearchInput && (
          <div className="relative">
            <Search className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-white/40" />
            <input
              ref={searchInputRef}
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  setQuery('');
                  setDebouncedQuery('');
                  setSearchOpen(false);
                }
              }}
              placeholder="搜索歌名、歌手、专辑..."
              className="h-10 w-full rounded-full border border-white/[0.11] bg-[#16161B]/95 pl-10 pr-10 text-[13.5px] text-[#F5F5F7] placeholder-white/35 transition focus:border-white/25 focus:outline-none"
            />
            {query && (
              <button
                type="button"
                onClick={() => {
                  setQuery('');
                  setDebouncedQuery('');
                }}
                aria-label="清空搜索"
                className="absolute right-2.5 top-1/2 -translate-y-1/2 rounded-full p-1 text-white/45 transition hover:bg-white/[0.08] hover:text-white"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        )}

        {/* Scope Tabs with Live Total Badges */}
        <div className="no-scrollbar flex items-center gap-5 overflow-x-auto border-b border-white/[0.07] pb-px sm:gap-7">
          {scopeTabs.map((t) => {
            const active = scopeTab === t.key;
            return (
              <button
                key={t.key}
                type="button"
                onClick={() => setScopeTab(t.key)}
                className={`relative flex shrink-0 items-center gap-1.5 pb-3 text-[14px] font-medium transition-colors ${
                  active ? 'text-[#F5F5F7]' : 'text-white/45 hover:text-white/80'
                }`}
              >
                <span>{t.label}</span>
                {typeof t.count === 'number' && (
                  <span
                    className={`rounded-full px-1.5 py-0.5 text-[11px] tabular-nums leading-none ${
                      active
                        ? 'bg-[#FA2D48]/20 text-[#FA2D48]'
                        : 'bg-white/[0.06] text-white/45'
                    }`}
                  >
                    {t.count.toLocaleString()}
                  </span>
                )}
                {active && (
                  <span className="absolute inset-x-0 bottom-0 h-[2px] rounded-full bg-[#FA2D48]" />
                )}
              </button>
            );
          })}
        </div>

        {/* KTV Dimension Switcher (Horizontal Scrollable Pill Bar) */}
        <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
          {DIMENSIONS.map(({ key, label, icon: Icon }) => {
            const active = dimension === key;
            const hasDimFilter =
              (key === 'artists' && Boolean(filters.artist || filters.artist_prefix)) ||
              (key === 'languages' && Boolean(filters.language)) ||
              (key === 'genres' && Boolean(filters.genre)) ||
              (key === 'moods' && Boolean(filters.mood)) ||
              (key === 'scenes' && Boolean(filters.scene)) ||
              (key === 'eras' && Boolean(filters.era)) ||
              (key === 'tags' && Boolean(filters.tag)) ||
              (key === 'collections' && Boolean(filters.collection_id));

            return (
              <button
                key={key}
                type="button"
                onClick={() => setDimension(key)}
                className={`relative flex shrink-0 items-center gap-1.5 rounded-full border px-3.5 py-1.5 text-[12.5px] font-medium transition-colors ${
                  active
                    ? 'border-[#FA2D48]/60 bg-[#FA2D48] text-white'
                    : hasDimFilter
                      ? 'border-[#FA2D48]/45 bg-[#FA2D48]/12 text-white'
                      : 'border-white/[0.08] bg-white/[0.04] text-white/65 hover:border-white/[0.16] hover:bg-white/[0.08] hover:text-white'
                }`}
              >
                <Icon className="h-3.5 w-3.5 shrink-0" />
                <span>{label}</span>
                {hasDimFilter && !active && (
                  <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" aria-hidden="true" />
                )}
              </button>
            );
          })}
        </div>
      </header>

      {/* KTV Dimension Showcase / Selector Panel */}
      {!debouncedQuery && (
        <section aria-label="KTV 多维点歌面板" className="space-y-4">
          {/* 1. 点歌总览 (Overview) */}
          {dimension === 'overview' && (
            <div className="space-y-4">
              {/* Hot Artists Strip */}
              {(facets?.artists?.length || 0) > 0 && (
                <div className="rounded-2xl border border-white/[0.07] bg-[#141417] p-4">
                  <div className="mb-3 flex items-center justify-between">
                    <div className="flex items-center gap-2">
                      <Mic2 className="h-4 w-4 text-[#FA2D48]" />
                      <h2 className="text-[14px] font-semibold text-[#F5F5F7]">热门歌手</h2>
                      <span className="text-[11px] tabular-nums text-white/35">
                        {facets!.artists.length}+ 位
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={() => setDimension('artists')}
                      className="flex items-center gap-0.5 text-[12px] text-white/50 transition-colors hover:text-white"
                    >
                      <span>全部歌手</span>
                      <ChevronRight className="h-3.5 w-3.5" />
                    </button>
                  </div>
                  <div className="flex gap-2.5 overflow-x-auto pb-1">
                    {facets!.artists.slice(0, 16).map((artist) => {
                      const active = filters.artist === artist.name;
                      return (
                        <button
                          key={artist.name}
                          type="button"
                          onClick={() => toggleFilter('artist', artist.name)}
                          className={`group flex w-[84px] shrink-0 flex-col items-center rounded-xl border p-2 text-center transition-colors sm:w-[92px] ${
                            active
                              ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14]'
                              : 'border-white/[0.06] bg-white/[0.025] hover:border-white/[0.15] hover:bg-white/[0.06]'
                          }`}
                        >
                          <div
                            className={`h-14 w-14 overflow-hidden rounded-full ring-2 transition-colors ${
                              active ? 'ring-[#FA2D48]' : 'ring-white/[0.08] group-hover:ring-white/25'
                            }`}
                          >
                            <CoverArt
                              src={artist.cover_url}
                              title={artist.name}
                              seed={`artist:${artist.name}`}
                              rounded="2xl"
                              className="h-full w-full"
                            />
                          </div>
                          <div className="mt-2 w-full truncate text-[12px] font-medium text-[#F5F5F7]">
                            {artist.name}
                          </div>
                          <div className="mt-0.5 text-[10.5px] tabular-nums text-white/40">
                            {artist.count} 首
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Quick KTV Cards: Languages + Genres */}
              {((facets?.languages?.length || 0) > 0 || (facets?.genres?.length || 0) > 0) && (
                <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                  {/* Languages */}
                  {(facets?.languages?.length || 0) > 0 && (
                    <div className="rounded-2xl border border-white/[0.07] bg-[#141417] p-4">
                      <div className="mb-3 flex items-center justify-between">
                        <div className="flex items-center gap-2">
                          <Globe className="h-4 w-4 text-[#FA2D48]" />
                          <h2 className="text-[14px] font-semibold text-[#F5F5F7]">语种点歌</h2>
                        </div>
                        <button
                          type="button"
                          onClick={() => setDimension('languages')}
                          className="flex items-center gap-0.5 text-[12px] text-white/50 transition-colors hover:text-white"
                        >
                          <span>全部</span>
                          <ChevronRight className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      <div className="grid grid-cols-3 gap-2">
                        {facets!.languages.slice(0, 6).map((lang) => {
                          const active = filters.language === lang.name;
                          return (
                            <button
                              key={lang.name}
                              type="button"
                              onClick={() => toggleFilter('language', lang.name)}
                              className={`flex flex-col justify-between rounded-xl border px-3 py-2.5 text-left transition-colors ${
                                active
                                  ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14] text-white'
                                  : 'border-white/[0.07] bg-white/[0.03] text-[#F5F5F7] hover:border-white/[0.16] hover:bg-white/[0.06]'
                              }`}
                            >
                              <span className="truncate text-[13.5px] font-semibold">
                                {lang.name}
                              </span>
                              <span
                                className={`mt-1 text-[11px] tabular-nums ${
                                  active ? 'text-[#FA2D48]' : 'text-white/40'
                                }`}
                              >
                                {lang.count.toLocaleString()} 首
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  )}

                  {/* Genres */}
                  {(facets?.genres?.length || 0) > 0 && (
                    <div className="rounded-2xl border border-white/[0.07] bg-[#141417] p-4">
                      <div className="mb-3 flex items-center justify-between">
                        <div className="flex items-center gap-2">
                          <Music2 className="h-4 w-4 text-[#FA2D48]" />
                          <h2 className="text-[14px] font-semibold text-[#F5F5F7]">热门曲风</h2>
                        </div>
                        <button
                          type="button"
                          onClick={() => setDimension('genres')}
                          className="flex items-center gap-0.5 text-[12px] text-white/50 transition-colors hover:text-white"
                        >
                          <span>全部</span>
                          <ChevronRight className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                        {facets!.genres.slice(0, 8).map((g) => {
                          const active = filters.genre === g.name;
                          return (
                            <button
                              key={g.name}
                              type="button"
                              onClick={() => toggleFilter('genre', g.name)}
                              className={`flex flex-col justify-between rounded-xl border px-3 py-2 text-left transition-colors ${
                                active
                                  ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14] text-white'
                                  : 'border-white/[0.07] bg-white/[0.03] text-[#F5F5F7] hover:border-white/[0.16] hover:bg-white/[0.06]'
                              }`}
                            >
                              <span className="truncate text-[13px] font-medium">{g.name}</span>
                              <span
                                className={`mt-0.5 text-[11px] tabular-nums ${
                                  active ? 'text-[#FA2D48]' : 'text-white/40'
                                }`}
                              >
                                {g.count.toLocaleString()}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </div>
              )}

              {/* Quick Mood & Scene Pills */}
              {((facets?.moods?.length || 0) > 0 || (facets?.scenes?.length || 0) > 0) && (
                <div className="flex flex-wrap items-center gap-1.5 rounded-2xl border border-white/[0.07] bg-[#141417] px-4 py-3">
                  <span className="mr-1 text-[11.5px] font-medium text-white/40">情绪 · 场景</span>
                  {(facets?.moods || []).slice(0, 6).map((m) => {
                    const active = filters.mood === m.name;
                    return (
                      <button
                        key={`mood:${m.name}`}
                        type="button"
                        onClick={() => toggleFilter('mood', m.name)}
                        className={`rounded-full border px-2.5 py-1 text-[12px] transition-colors ${
                          active
                            ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.16] font-medium text-white'
                            : 'border-white/[0.07] bg-white/[0.04] text-white/70 hover:border-white/[0.16] hover:text-white'
                        }`}
                      >
                        {m.name}
                        <span className="ml-1 text-[10.5px] tabular-nums text-white/40">
                          {m.count}
                        </span>
                      </button>
                    );
                  })}
                  {(facets?.moods?.length || 0) > 0 && (facets?.scenes?.length || 0) > 0 && (
                    <span className="mx-1 h-3.5 w-px bg-white/[0.1]" aria-hidden="true" />
                  )}
                  {(facets?.scenes || []).slice(0, 6).map((s) => {
                    const active = filters.scene === s.name;
                    return (
                      <button
                        key={`scene:${s.name}`}
                        type="button"
                        onClick={() => toggleFilter('scene', s.name)}
                        className={`rounded-full border px-2.5 py-1 text-[12px] transition-colors ${
                          active
                            ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.16] font-medium text-white'
                            : 'border-white/[0.07] bg-white/[0.04] text-white/70 hover:border-white/[0.16] hover:text-white'
                        }`}
                      >
                        {s.name}
                        <span className="ml-1 text-[10.5px] tabular-nums text-white/40">
                          {s.count}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* 2. 按歌手 (KTV Singer Hall) */}
          {dimension === 'artists' && (
            <div className="space-y-3.5 rounded-2xl border border-white/[0.07] bg-[#141417] p-4">
              {/* A-Z Quick Index Bar */}
              <div className="flex flex-wrap items-center gap-1">
                {SINGER_INDEX_LETTERS.map((letter) => {
                  const active = activeSingerLetter === letter;
                  const hasHit = letter === '热门' || availableSingerLetters.has(letter);
                  return (
                    <button
                      key={letter}
                      type="button"
                      onClick={() => selectSingerLetter(letter)}
                      className={`min-w-[28px] rounded-lg px-2 py-1 text-[12px] font-medium transition-colors ${
                        active
                          ? 'bg-[#FA2D48] text-white'
                          : hasHit
                            ? 'bg-white/[0.04] text-white/75 hover:bg-white/[0.1] hover:text-white'
                            : 'bg-transparent text-white/25 hover:bg-white/[0.05] hover:text-white/55'
                      }`}
                    >
                      {letter}
                    </button>
                  );
                })}
              </div>

              {/* Singer Card Grid */}
              {facetsLoading && visibleSingers.length === 0 ? (
                <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6">
                  {Array.from({ length: 12 }).map((_, i) => (
                    <div
                      key={i}
                      className="h-14 rounded-xl border border-white/[0.05] bg-white/[0.03]"
                    />
                  ))}
                </div>
              ) : visibleSingers.length === 0 ? (
                <div className="py-8 text-center text-[13px] text-white/40">
                  热门榜中暂无「{activeSingerLetter}」开头歌手，下方曲目列表仍会按全库首字母检索
                </div>
              ) : (
                <>
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6">
                    {visibleSingers.map((artist) => {
                      const active = filters.artist === artist.name;
                      return (
                        <button
                          key={artist.name}
                          type="button"
                          onClick={() => {
                            toggleFilter('artist', artist.name);
                            if (filters.artist !== artist.name) {
                              songListAnchorRef.current?.scrollIntoView({
                                behavior: 'smooth',
                                block: 'nearest',
                              });
                            }
                          }}
                          className={`group flex items-center gap-2.5 rounded-xl border p-2 text-left transition-colors ${
                            active
                              ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14]'
                              : 'border-white/[0.07] bg-white/[0.025] hover:border-white/[0.16] hover:bg-white/[0.06]'
                          }`}
                        >
                          <div className="h-10 w-10 shrink-0 overflow-hidden rounded-full ring-1 ring-white/[0.08]">
                            <CoverArt
                              src={artist.cover_url}
                              title={artist.name}
                              seed={`artist:${artist.name}`}
                              rounded="2xl"
                              className="h-full w-full"
                            />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[13px] font-medium text-[#F5F5F7]">
                              {artist.name}
                            </div>
                            <div
                              className={`text-[11px] tabular-nums ${
                                active ? 'text-[#FA2D48]' : 'text-white/40'
                              }`}
                            >
                              {artist.count} 首
                            </div>
                          </div>
                        </button>
                      );
                    })}
                  </div>
                  {!filters.artist_prefix && filteredSingers.length > 36 && (
                    <div className="pt-1 text-center">
                      <button
                        type="button"
                        onClick={() => setShowAllSingers((v) => !v)}
                        className="rounded-full border border-white/[0.09] bg-white/[0.04] px-4 py-1.5 text-[12px] text-white/70 transition-colors hover:bg-white/[0.09] hover:text-white"
                      >
                        {showAllSingers
                          ? '收起歌手列表'
                          : `展开全部热门歌手（共 ${filteredSingers.length} 位）`}
                      </button>
                    </div>
                  )}
                </>
              )}
            </div>
          )}

          {/* 3. 语种 */}
          {dimension === 'languages' &&
            renderFacetGrid(facets?.languages || [], 'language', '暂无语种分类数据')}

          {/* 4. 曲风 */}
          {dimension === 'genres' &&
            renderFacetGrid(facets?.genres || [], 'genre', '暂无曲风分类数据')}

          {/* 5. 情绪 */}
          {dimension === 'moods' &&
            renderFacetGrid(facets?.moods || [], 'mood', '暂无情绪分类数据')}

          {/* 6. 场景 */}
          {dimension === 'scenes' &&
            renderFacetGrid(facets?.scenes || [], 'scene', '暂无场景分类数据')}

          {/* 7. 年代 */}
          {dimension === 'eras' &&
            renderFacetGrid(facets?.eras || [], 'era', '暂无年代分类数据')}

          {/* 8. 标签 */}
          {dimension === 'tags' && (
            <div className="rounded-2xl border border-white/[0.07] bg-[#141417] p-4">
              {(facets?.tags || []).length === 0 ? (
                <div className="py-8 text-center text-[13px] text-white/40">暂无标签数据</div>
              ) : (
                <div className="flex flex-wrap gap-2">
                  {(facets?.tags || []).map((tg) => {
                    const active = filters.tag === tg.name;
                    return (
                      <button
                        key={tg.name}
                        type="button"
                        onClick={() => toggleFilter('tag', tg.name)}
                        className={`flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-[12.5px] transition-colors ${
                          active
                            ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.16] font-medium text-white'
                            : 'border-white/[0.08] bg-white/[0.04] text-white/75 hover:border-white/[0.18] hover:bg-white/[0.08] hover:text-white'
                        }`}
                      >
                        <span className="text-white/35">#</span>
                        <span>{tg.name}</span>
                        <span
                          className={`text-[11px] tabular-nums ${
                            active ? 'text-[#FA2D48]' : 'text-white/40'
                          }`}
                        >
                          {tg.count}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* 9. 合集 */}
          {dimension === 'collections' && (
            <div>
              {(facets?.collections || []).length === 0 ? (
                <div className="rounded-2xl border border-white/[0.07] bg-[#141417] py-10 text-center text-[13px] text-white/40">
                  暂无本地合集
                </div>
              ) : (
                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                  {(facets?.collections || []).map((col) => {
                    const colId = col.id || col.name;
                    const active = filters.collection_id === colId;
                    return (
                      <button
                        key={colId}
                        type="button"
                        onClick={() => toggleCollection(col)}
                        className={`flex items-center gap-3 rounded-xl border p-3 text-left transition-colors ${
                          active
                            ? 'border-[#FA2D48]/65 bg-[#FA2D48]/[0.14]'
                            : 'border-white/[0.08] bg-[#141417] hover:border-white/[0.18] hover:bg-white/[0.06]'
                        }`}
                      >
                        <CoverArt
                          src={col.cover_url}
                          title={col.name}
                          seed={`col:${colId}`}
                          rounded="lg"
                          className="h-12 w-12"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="truncate text-[13.5px] font-medium text-[#F5F5F7]">
                            {col.name}
                          </div>
                          <div className="mt-0.5 flex items-center gap-1.5 text-[11.5px] text-white/45">
                            <span className="tabular-nums">{col.count} 首</span>
                            {col.source && (
                              <>
                                <span className="text-white/25">·</span>
                                <span className="truncate uppercase">{col.source}</span>
                              </>
                            )}
                          </div>
                        </div>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </section>
      )}

      {/* Multi-Dimension Active Filter Bar & Sort Toolbar */}
      <div ref={songListAnchorRef} className="space-y-2.5">
        {activeChips.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-white/[0.08] bg-white/[0.03] px-3 py-2">
            <span className="mr-1 text-[11.5px] text-white/40">已选条件</span>
            {activeChips.map((chip) => (
              <span
                key={chip.key}
                className="inline-flex items-center gap-1 rounded-full border border-[#FA2D48]/45 bg-[#FA2D48]/[0.14] px-2.5 py-0.5 text-[12px] font-medium text-white"
              >
                <span>{chip.label}</span>
                <button
                  type="button"
                  onClick={chip.onRemove}
                  aria-label={`移除 ${chip.label}`}
                  className="rounded-full p-0.5 text-white/65 transition-colors hover:bg-white/[0.14] hover:text-white"
                >
                  <X className="h-3 w-3" />
                </button>
              </span>
            ))}
            <button
              type="button"
              onClick={resetAllFilters}
              className="ml-auto inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[12px] text-white/55 transition-colors hover:bg-white/[0.08] hover:text-white"
            >
              <RotateCcw className="h-3 w-3" />
              <span>重置筛选</span>
            </button>
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-white/[0.07] pb-2.5">
          <div className="flex items-center gap-2 text-[13px] text-white/55 tabular-nums">
            <span>
              共 <span className="font-semibold text-[#F5F5F7]">{total.toLocaleString()}</span> 首
            </span>
            {items.length > 0 && items.length < total && (
              <span className="text-[12px] text-white/35">
                （已加载 {items.length.toLocaleString()}）
              </span>
            )}
            {loading && items.length > 0 && (
              <Loader2 className="h-3.5 w-3.5 animate-spin text-white/45" />
            )}
          </div>

          <div className="flex items-center rounded-full border border-white/[0.08] bg-[#141417] p-0.5">
            {SORT_OPTIONS.map((opt) => {
              const active = sort === opt.key;
              return (
                <button
                  key={opt.key}
                  type="button"
                  onClick={() => setSort(opt.key)}
                  className={`rounded-full px-3 py-1 text-[12px] font-medium transition-colors ${
                    active
                      ? 'bg-white text-black'
                      : 'text-white/55 hover:text-white'
                  }`}
                >
                  {opt.label}
                </button>
              );
            })}
          </div>
        </div>
      </div>

      {toast && (
        <div className="rounded-xl border border-white/[0.1] bg-[#161619] px-4 py-2 text-[13px] text-white/85">
          {toast}
        </div>
      )}

      {/* Paginated Song List */}
      {loading && items.length === 0 ? (
        <div className="divide-y divide-white/[0.04]" aria-busy="true" aria-label="加载曲库">
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="flex items-center gap-3 py-3">
              <div className="h-10 w-10 shrink-0 rounded-lg bg-white/[0.05]" />
              <div className="min-w-0 flex-1 space-y-1.5">
                <div className="h-3.5 w-2/5 rounded bg-white/[0.06]" />
                <div className="h-3 w-1/4 rounded bg-white/[0.035]" />
              </div>
              <div className="h-3 w-10 shrink-0 rounded bg-white/[0.035]" />
            </div>
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="rounded-2xl border border-white/[0.06] bg-[#141417]/70 py-20 text-center">
          <div className="text-[14px] text-white/50">暂无匹配曲目</div>
          {hasActiveFilters && (
            <button
              type="button"
              onClick={resetAllFilters}
              className="mt-3 rounded-full border border-white/[0.12] bg-white/[0.06] px-4 py-1.5 text-[12.5px] text-white/85 transition-colors hover:bg-white/[0.12]"
            >
              清空筛选条件
            </button>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          <div className="divide-y divide-white/[0.04]">
            {items.map((tr, i) => {
              const isLocalTrack = !tr.id.startsWith('cat_');
              return (
                <TrackRow
                  key={tr.id}
                  track={tr}
                  list={items}
                  index={i}
                  playlists={playlists}
                  onAddToPlaylist={handleAddToPlaylist}
                  onStarChange={handleStarChange}
                  extraAction={
                    <div
                      className="hidden items-center gap-0.5 sm:flex"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {isLocalTrack && (
                        <button
                          type="button"
                          onClick={() => openEditor(tr)}
                          title="编辑分类与标签"
                          className="rounded-full p-1.5 text-white/35 opacity-0 transition-colors hover:bg-white/[0.08] hover:text-[#F5F5F7] group-hover:opacity-100 focus:opacity-100"
                        >
                          <TagIcon className="h-3.5 w-3.5" />
                        </button>
                      )}
                      {onSimilarRoam && (
                        <button
                          type="button"
                          onClick={() => onSimilarRoam(tr)}
                          title="以此曲相似漫游"
                          className="rounded-full p-1.5 text-white/35 opacity-0 transition-colors hover:bg-white/[0.08] hover:text-[#F5F5F7] group-hover:opacity-100 focus:opacity-100"
                        >
                          <Radio className="h-3.5 w-3.5" />
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => void handleDislike(tr)}
                        title="不再推荐"
                        className="rounded-full p-1.5 text-white/35 opacity-0 transition-colors hover:bg-white/[0.08] hover:text-[#FA2D48] group-hover:opacity-100 focus:opacity-100"
                      >
                        <ThumbsDown className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  }
                />
              );
            })}
          </div>

          {/* Load More Pagination */}
          {hasMore ? (
            <div className="flex justify-center pt-2">
              <button
                type="button"
                disabled={loadingMore}
                onClick={() => void handleLoadMore()}
                className="inline-flex items-center gap-2 rounded-full border border-white/[0.12] bg-[#141417] px-6 py-2.5 text-[13px] font-medium text-[#F5F5F7] transition-colors hover:border-white/[0.24] hover:bg-white/[0.07] disabled:opacity-50"
              >
                {loadingMore ? (
                  <>
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    <span>加载中...</span>
                  </>
                ) : (
                  <span>
                    加载更多（还有 {remainingCount.toLocaleString()} 首）
                  </span>
                )}
              </button>
            </div>
          ) : (
            total > PAGE_SIZE && (
              <div className="pt-2 text-center text-[12px] tabular-nums text-white/30">
                已显示全部 {total.toLocaleString()} 首曲目
              </div>
            )
          )}
        </div>
      )}

      {/* Taxonomy & Tag Modal (Local non-cat_ tracks only, zero backdrop-blur) */}
      {editing && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
          onClick={() => setEditing(null)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-md space-y-5 rounded-2xl border border-white/[0.12] bg-[#161619] p-6 shadow-[0_28px_80px_rgba(0,0,0,0.75)]"
          >
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0">
                <h3 className="text-[16px] font-semibold text-[#F5F5F7]">分类与标签</h3>
                <p className="mt-0.5 truncate text-[12px] text-white/45">
                  {editing.title} · {editing.artist || '未知歌手'}
                </p>
              </div>
              <button
                type="button"
                onClick={() => setEditing(null)}
                className="rounded-full p-1.5 text-white/45 transition-colors hover:bg-white/[0.08] hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="grid grid-cols-2 gap-3 text-[12px]">
              {(
                [
                  ['language', '语种', '如 国语 / 粤语 / 英语'],
                  ['genre', '曲风', '如 流行 / 摇滚 / 爵士'],
                  ['mood', '情绪', '如 伤感 / 治愈 / 怀旧'],
                  ['scene', '场景', '如 深夜 / 开车 / 通勤'],
                  ['era', '年代', '如 2000s / 2010s'],
                ] as const
              ).map(([key, label, placeholder]) => (
                <div key={key} className={key === 'era' ? 'col-span-2' : ''}>
                  <label className="text-[11px] text-white/45">{label}</label>
                  <input
                    value={taxForm[key]}
                    placeholder={placeholder}
                    onChange={(e) => setTaxForm({ ...taxForm, [key]: e.target.value })}
                    className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-[13px] text-[#F5F5F7] placeholder-white/25 focus:border-white/25 focus:outline-none"
                  />
                </div>
              ))}
            </div>
            <button
              type="button"
              disabled={savingTax}
              onClick={() => void saveTaxonomy()}
              className="w-full rounded-full bg-white py-2 text-[13px] font-semibold text-black transition-colors hover:bg-white/90 disabled:opacity-60"
            >
              {savingTax ? '保存中...' : '保存分类'}
            </button>

            <div className="space-y-3 border-t border-white/[0.08] pt-4">
              <div className="text-[12px] text-white/45">自定义标签</div>
              {(editing.tags || []).length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {(editing.tags || []).map((tg) => (
                    <span
                      key={tg.id}
                      className="flex items-center gap-1 rounded-full border border-white/[0.08] bg-white/[0.06] px-2.5 py-0.5 text-[12px] text-white/80"
                    >
                      {tg.name}
                      <button
                        type="button"
                        onClick={() => void removeTag(tg.id)}
                        className="text-white/40 transition-colors hover:text-white"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </span>
                  ))}
                </div>
              )}
              <form onSubmit={addTag} className="flex gap-2">
                <input
                  value={newTagName}
                  onChange={(e) => setNewTagName(e.target.value)}
                  placeholder="输入标签名（如 雨天）..."
                  className="flex-1 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-[13px] text-[#F5F5F7] placeholder-white/25 focus:border-white/25 focus:outline-none"
                />
                <button
                  type="submit"
                  className="shrink-0 rounded-full border border-white/[0.1] bg-white/[0.08] px-4 py-2 text-[12px] font-medium text-[#F5F5F7] transition-colors hover:bg-white/[0.15]"
                >
                  添加
                </button>
              </form>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
