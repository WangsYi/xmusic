import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Calendar,
  Heart,
  Maximize2,
  MessageSquareText,
  Pause,
  Play,
  Radio,
  RefreshCw,
  Search,
  Shuffle,
  SkipBack,
  SkipForward,
  Sparkles,
  ThumbsDown,
  X,
} from 'lucide-react';
import { api, coverUrl, formatTime, RecommendedTrack } from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { TrackRow } from '../components/TrackRow';
import { UnifiedSearchBar } from '../components/UnifiedSearchBar';
import { AIDJInlinePanel } from '../components/AIDJPanel';
import { getRecentTrackIds, usePlayer } from '../store/playerStore';
import { useAuth } from '../store/authStore';
import { getTrackAmbientPalette } from '../utils/ambientColor';
import { getSWRCache, setSWRCache } from '../utils/swrCache';

interface RoamViewProps {
  isVisibleTab: boolean;
  seedTrackId: string | null;
  seedTitle?: string;
  onClearSeed: () => void;
  onOpenFullPlayer: (view?: 'cover' | 'lyrics') => void;
  onHideMiniBarChange: (hide: boolean) => void;
}

type HomeTab = 'roam' | 'daily' | 'dj';

const ROAM_FLAVORS = [
  { id: 'default', label: '默认' },
  { id: 'familiar', label: '熟悉' },
  { id: 'discovery', label: '探索' },
  { id: 'scene', label: '场景' },
  { id: 'recent_loved', label: '心动' },
] as const;

const VIBES = ['深夜', '专注', '运动', '通勤', '怀旧', '纯音乐', '治愈', '燃向'];

function todayKey(): string {
  const d = new Date();
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

function todayDisplayLabel(): string {
  const d = new Date();
  return `${d.getMonth() + 1}月${d.getDate()}日`;
}

function roamCacheKey(mode: string, vibe: string, seedTrackId: string | null): string {
  if (mode === 'scene') return `roam:scene:${vibe}`;
  if (mode === 'similar' && seedTrackId) return `roam:similar:${seedTrackId}`;
  return `roam:${mode}`;
}

export const RoamView: React.FC<RoamViewProps> = ({
  isVisibleTab,
  seedTrackId,
  seedTitle,
  onClearSeed,
  onOpenFullPlayer,
  onHideMiniBarChange,
}) => {
  const { loading: authLoading } = useAuth();
  const {
    playTrack,
    togglePlay,
    next,
    prev,
    seek,
    currentTrack,
    isPlaying,
    currentMS,
    durationMS,
    playMode,
    updateTrackInQueue,
  } = usePlayer();

  const [homeTab, setHomeTab] = useState<HomeTab>('roam');
  const initialFlavor = seedTrackId ? 'similar' : 'default';
  const initialRoamKey = roamCacheKey(initialFlavor, '深夜', seedTrackId);
  const dailyKey = `daily:${todayKey()}`;

  const [roamFlavor, setRoamFlavor] = useState<string>(initialFlavor);
  const [vibe, setVibe] = useState<string>('深夜');
  const [roamTracks, setRoamTracks] = useState<RecommendedTrack[]>(
    () => getSWRCache<RecommendedTrack[]>(initialRoamKey) ?? [],
  );
  const [roamLoading, setRoamLoading] = useState<boolean>(
    () => !getSWRCache<RecommendedTrack[]>(initialRoamKey),
  );
  const [flavorSwitching, setFlavorSwitching] = useState(false);

  const [dailyTracks, setDailyTracks] = useState<RecommendedTrack[]>(
    () => getSWRCache<RecommendedTrack[]>(dailyKey) ?? [],
  );
  const [dailyLoading, setDailyLoading] = useState<boolean>(
    () => !getSWRCache<RecommendedTrack[]>(dailyKey),
  );
  const [dailyRefreshing, setDailyRefreshing] = useState(false);

  const [toast, setToast] = useState('');
  const [djReady, setDjReady] = useState(true);
  const [searchOpen, setSearchOpen] = useState(false);

  const roamReqIdRef = useRef(0);
  const dailyReqIdRef = useRef(0);
  const toastTimerRef = useRef<number | null>(null);
  const stageControlsRef = useRef<HTMLDivElement | null>(null);
  const [stageControlsVisible, setStageControlsVisible] = useState(false);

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

  useEffect(() => {
    if (seedTrackId) {
      setHomeTab('roam');
      setRoamFlavor('similar');
    }
  }, [seedTrackId]);

  useEffect(() => {
    let cancelled = false;
    void api
      .getAIStatus()
      .then((res) => {
        if (!cancelled) setDjReady(Boolean(res?.dj_ready));
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const loadRoam = useCallback(
    async (
      m = roamFlavor,
      v = vibe,
      seed = seedTrackId,
      opts?: { autoTuneIfPlaying?: boolean },
    ) => {
      const key = roamCacheKey(m, v, seed);
      const cached = getSWRCache<RecommendedTrack[]>(key);
      const reqId = ++roamReqIdRef.current;

      if (cached) {
        setRoamTracks(cached);
        setRoamLoading(false);
      } else {
        setRoamLoading(true);
      }
      if (opts?.autoTuneIfPlaying) {
        setFlavorSwitching(true);
      }

      try {
        const res = await api.recommend({
          mode: m,
          vibe: m === 'scene' ? v : undefined,
          seed_track_id: m === 'similar' && seed ? seed : undefined,
          limit: 20,
          exclude_ids: getRecentTrackIds().slice(-25),
        });
        const list = res.tracks || [];
        setSWRCache(key, list, true);
        if (reqId === roamReqIdRef.current) {
          setRoamTracks(list);
          if (opts?.autoTuneIfPlaying && list.length > 0 && playMode === 'roam') {
            playTrack(list[0], list, {
              forceRoam: true,
              roamContext: {
                mode: m,
                vibe: m === 'scene' ? v : undefined,
                seedTrackId: m === 'similar' ? seed : null,
              },
            });
          }
        }
      } catch {
        // Keep cached tracks visible on transient network failure.
      } finally {
        if (reqId === roamReqIdRef.current) {
          setRoamLoading(false);
          setFlavorSwitching(false);
        }
      }
    },
    [roamFlavor, vibe, seedTrackId, playMode, playTrack],
  );

  const loadDaily = useCallback(
    async (manualRefresh = false) => {
      const cached = getSWRCache<RecommendedTrack[]>(dailyKey);
      const reqId = ++dailyReqIdRef.current;

      if (manualRefresh) {
        setDailyRefreshing(true);
        if (!cached) setDailyLoading(true);
      } else if (cached) {
        setDailyTracks(cached);
        setDailyLoading(false);
      } else {
        setDailyLoading(true);
      }

      try {
        const res = await api.recommend({
          mode: 'daily',
          limit: 20,
          refresh: manualRefresh,
        });
        const list = res.tracks || [];
        setSWRCache(dailyKey, list, true);
        if (reqId === dailyReqIdRef.current) {
          setDailyTracks(list);
        }
      } catch {
        // Keep cached list visible on transient network failure.
      } finally {
        if (reqId === dailyReqIdRef.current) {
          setDailyLoading(false);
          setDailyRefreshing(false);
        }
      }
    },
    [dailyKey],
  );

  useEffect(() => {
    if (authLoading) return;
    void loadRoam(roamFlavor, vibe, seedTrackId);
    // Only re-run when channel inputs change; switching via click handles autoTune.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [authLoading, roamFlavor, vibe, seedTrackId]);

  useEffect(() => {
    if (authLoading || homeTab !== 'daily') return;
    void loadDaily(false);
  }, [authLoading, homeTab, loadDaily]);

  const handleSelectFlavor = (nextFlavor: string) => {
    onClearSeed();
    setRoamFlavor(nextFlavor);
    if (playMode === 'roam') {
      void loadRoam(nextFlavor, vibe, null, { autoTuneIfPlaying: true });
    }
  };

  const handleSelectVibe = (nextVibe: string) => {
    setVibe(nextVibe);
    if (playMode === 'roam') {
      void loadRoam('scene', nextVibe, null, { autoTuneIfPlaying: true });
    }
  };

  const roamContext = useMemo(
    () => ({
      mode: roamFlavor,
      vibe: roamFlavor === 'scene' ? vibe : undefined,
      seedTrackId: roamFlavor === 'similar' ? seedTrackId : null,
    }),
    [roamFlavor, vibe, seedTrackId],
  );

  // In Roam stage, show the live active track whenever playing in roam mode;
  // otherwise preview the top track of the selected flavor.
  const stageTrack = useMemo(() => {
    if (playMode === 'roam' && currentTrack) {
      return currentTrack;
    }
    return roamTracks[0] ?? currentTrack ?? null;
  }, [playMode, currentTrack, roamTracks]);

  const stageReason = useMemo(() => {
    if (!stageTrack) return '';
    const match = roamTracks.find((t) => t.id === stageTrack.id);
    return match?.reason || '';
  }, [stageTrack, roamTracks]);

  const isStageActive =
    playMode === 'roam' && stageTrack != null && currentTrack?.id === stageTrack.id;
  const stageEffectiveDuration = isStageActive
    ? durationMS > 0
      ? durationMS
      : stageTrack?.duration_ms || 0
    : stageTrack?.duration_ms || 0;
  const stageProgressPct =
    isStageActive && stageEffectiveDuration > 0
      ? Math.max(0, Math.min(100, (currentMS / stageEffectiveDuration) * 100))
      : 0;

  useEffect(() => {
    const el = stageControlsRef.current;
    if (!isVisibleTab || homeTab !== 'roam' || !el) {
      setStageControlsVisible(false);
      return;
    }
    if (typeof IntersectionObserver === 'undefined') {
      setStageControlsVisible(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        setStageControlsVisible(Boolean(entry && entry.isIntersecting && entry.intersectionRatio >= 0.2));
      },
      { threshold: [0, 0.2, 0.5] },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [isVisibleTab, homeTab, stageTrack?.id]);

  const shouldHideMiniBar =
    isVisibleTab && homeTab === 'roam' && isStageActive && stageControlsVisible;

  useEffect(() => {
    onHideMiniBarChange(shouldHideMiniBar);
  }, [shouldHideMiniBar, onHideMiniBarChange]);

  useEffect(() => () => onHideMiniBarChange(false), [onHideMiniBarChange]);

  const handleOpenStageFullPlayer = (preferredView: 'cover' | 'lyrics' = 'lyrics') => {
    if (!stageTrack) return;
    if (!isStageActive) {
      playTrack(stageTrack, roamTracks.length > 0 ? roamTracks : [stageTrack], {
        forceRoam: true,
        roamContext,
      });
    }
    onOpenFullPlayer(preferredView);
  };

  const ambientPalette = useMemo(() => {
    const seed =
      homeTab === 'roam'
        ? stageTrack?.cover_url || stageTrack?.id || roamFlavor
        : dailyTracks[0]?.cover_url || dailyTracks[0]?.id || 'daily';
    return getTrackAmbientPalette(seed);
  }, [homeTab, stageTrack, roamFlavor, dailyTracks]);

  const flavorDescription = useMemo(() => {
    switch (roamFlavor) {
      case 'familiar':
        return '优先推送红心收藏与常听的高亲和曲目';
      case 'discovery':
        return '从曲库中挖掘较少听过的新鲜单曲';
      case 'scene':
        return `按「${vibe}」氛围精选匹配曲风`;
      case 'recent_loved':
        return '重温近期红心收藏的心动旋律';
      case 'similar':
        return `围绕「${seedTitle || '当前曲目'}」持续推送相似曲风`;
      default:
        return '结合听歌习惯与时段，持续推送下一首';
    }
  }, [roamFlavor, vibe, seedTitle]);

  const handleStagePlayToggle = () => {
    if (!stageTrack) return;
    if (isStageActive && playMode === 'roam') {
      togglePlay();
      return;
    }
    if (isStageActive) {
      playTrack(stageTrack, roamTracks.length > 0 ? roamTracks : [stageTrack], {
        forceRoam: true,
        roamContext,
      });
      return;
    }
    playTrack(stageTrack, roamTracks.length > 0 ? roamTracks : [stageTrack], {
      forceRoam: true,
      roamContext,
    });
  };

  const handleStageNext = () => {
    if (isStageActive && playMode === 'roam') {
      next();
      return;
    }
    const candidate =
      roamTracks.find((t) => t.id !== stageTrack?.id) || roamTracks[0] || stageTrack;
    if (!candidate) return;
    playTrack(candidate, roamTracks.length > 0 ? roamTracks : [candidate], {
      forceRoam: true,
      roamContext,
    });
  };

  const handleStageStar = async () => {
    if (!stageTrack) return;
    const nextStar = !stageTrack.is_starred;
    await api.starTrack(stageTrack.id, nextStar);
    updateTrackInQueue(stageTrack.id, { is_starred: nextStar });
    setRoamTracks((list) =>
      list.map((t) => (t.id === stageTrack.id ? { ...t, is_starred: nextStar } : t)),
    );
    showToast(nextStar ? '已加入「喜欢的歌曲」' : '已移出「喜欢的歌曲」');
  };

  const handleStageDislike = async () => {
    if (!stageTrack) return;
    const target = stageTrack;
    await api.dislikeTrack(target.id, true);
    const key = roamCacheKey(roamFlavor, vibe, seedTrackId);
    let nextList: RecommendedTrack[] = [];
    setRoamTracks((list) => {
      nextList = list.filter((x) => x.id !== target.id);
      setSWRCache(key, nextList, true);
      return nextList;
    });
    showToast(`已屏蔽「${target.title}」`);
    if (isStageActive) {
      next();
    } else if (nextList.length > 0) {
      playTrack(nextList[0], nextList, { forceRoam: true, roamContext });
    }
  };

  const handleDailyDislike = async (tr: RecommendedTrack) => {
    await api.dislikeTrack(tr.id, true);
    setDailyTracks((list) => {
      const nextList = list.filter((x) => x.id !== tr.id);
      setSWRCache(dailyKey, nextList, true);
      return nextList;
    });
    showToast(`已屏蔽「${tr.title}」`);
  };

  return (
    <div
      className={`relative isolate flex flex-1 flex-col gap-3 sm:gap-4 ${
        homeTab === 'roam' ? 'pb-1 sm:pb-4' : 'pb-4 sm:pb-6'
      }`}
    >
      {/* Soft album-tinted ambient glow (zero blur filter for minimal GPU) */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-[280px] opacity-35"
        style={{
          background: `radial-gradient(ellipse 65% 70% at 25% 10%, ${ambientPalette[0]} 0%, transparent 72%), radial-gradient(ellipse 55% 65% at 80% 10%, ${ambientPalette[1]} 0%, transparent 72%)`,
        }}
      />

      {/* Row 1: Single Ultra-Compact Bar — 3 Playback Modes Tab + Search Icon */}
      <div className="flex items-center justify-between gap-2">
        <div
          role="tablist"
          aria-label="播放模式"
          className="grid min-w-0 flex-1 grid-cols-3 gap-1 rounded-full border border-white/[0.08] bg-[#16161B]/92 p-1 sm:max-w-[360px]"
        >
          <button
            type="button"
            role="tab"
            aria-selected={homeTab === 'roam'}
            onClick={() => setHomeTab('roam')}
            className={`flex h-8 items-center justify-center gap-1 rounded-full text-[12.5px] font-medium transition ${
              homeTab === 'roam'
                ? 'bg-white text-black shadow-sm'
                : 'text-white/60 hover:text-white'
            }`}
          >
            <Radio className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">漫游</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={homeTab === 'daily'}
            onClick={() => setHomeTab('daily')}
            className={`flex h-8 items-center justify-center gap-1 rounded-full text-[12.5px] font-medium transition ${
              homeTab === 'daily'
                ? 'bg-white text-black shadow-sm'
                : 'text-white/60 hover:text-white'
            }`}
          >
            <Calendar className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">推荐</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={homeTab === 'dj'}
            onClick={() => setHomeTab('dj')}
            className={`flex h-8 items-center justify-center gap-1 rounded-full text-[12.5px] font-medium transition ${
              homeTab === 'dj'
                ? 'bg-white text-black shadow-sm'
                : 'text-white/60 hover:text-white'
            }`}
          >
            <Sparkles
              className={`h-3.5 w-3.5 shrink-0 ${homeTab === 'dj' ? 'text-[#FA2D48]' : 'text-[#FA2D48]/80'}`}
            />
            <span className="truncate">AI DJ</span>
          </button>
        </div>

        <button
          type="button"
          onClick={() => setSearchOpen((o) => !o)}
          aria-label={searchOpen ? '收起搜索' : '搜索歌曲'}
          title={searchOpen ? '收起搜索' : '搜索歌曲'}
          aria-expanded={searchOpen}
          className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-full border transition active:scale-[0.95] ${
            searchOpen
              ? 'border-white/25 bg-white text-black'
              : 'border-white/[0.1] bg-[#16161B]/92 text-white/80 hover:bg-white/[0.12] hover:text-white'
          }`}
        >
          {searchOpen ? <X className="h-4 w-4" /> : <Search className="h-4 w-4" />}
        </button>
      </div>

      {/* Expandable Search Bar (hidden until search icon clicked) */}
      {searchOpen && (
        <UnifiedSearchBar
          autoFocus
          onClose={() => setSearchOpen(false)}
        />
      )}

      {toast && (
        <div className="rounded-xl border border-white/[0.08] bg-[#161619]/95 px-3.5 py-2 text-[12.5px] text-white/85">
          {toast}
        </div>
      )}

      {homeTab === 'roam' ? (
        <div className="flex flex-1 flex-col gap-3">
          {/* Compact Sub-channel flavor pills */}
          <div className="space-y-1.5">
            <nav
              aria-label="漫游频道"
              className="no-scrollbar flex items-center gap-1.5 overflow-x-auto pb-0.5"
            >
              {ROAM_FLAVORS.map(({ id, label }) => {
                const active = roamFlavor === id;
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() => handleSelectFlavor(id)}
                    className={`inline-flex h-7 shrink-0 items-center gap-1 rounded-full px-3 text-[12px] transition active:scale-[0.97] ${
                      active
                        ? 'bg-[#FA2D48] font-semibold text-white'
                        : 'bg-white/[0.06] font-medium text-white/65 hover:bg-white/[0.11] hover:text-white'
                    }`}
                  >
                    {id === 'recent_loved' && (
                      <Heart className={`h-3 w-3 ${active ? 'fill-white text-white' : ''}`} />
                    )}
                    {label}
                  </button>
                );
              })}
            </nav>

            {roamFlavor === 'scene' && (
              <div className="no-scrollbar flex items-center gap-1.5 overflow-x-auto pb-0.5">
                {VIBES.map((v) => {
                  const active = vibe === v;
                  return (
                    <button
                      key={v}
                      type="button"
                      onClick={() => handleSelectVibe(v)}
                      className={`h-6 shrink-0 rounded-full px-2.5 text-[11px] font-medium transition ${
                        active
                          ? 'bg-white text-black'
                          : 'bg-white/[0.05] text-white/60 hover:bg-white/[0.1] hover:text-white'
                      }`}
                    >
                      {v}
                    </button>
                  );
                })}
              </div>
            )}

            {roamFlavor === 'similar' && seedTrackId && (
              <div className="flex items-center justify-between gap-2 rounded-full border border-white/[0.08] bg-white/[0.05] px-3 py-1 text-[11.5px] text-white/75">
                <span className="min-w-0 truncate">
                  相似漫游 · <span className="font-medium text-white">{seedTitle || seedTrackId}</span>
                </span>
                <button
                  type="button"
                  onClick={() => {
                    onClearSeed();
                    setRoamFlavor('default');
                  }}
                  aria-label="退出相似漫游"
                  className="shrink-0 rounded-full p-0.5 text-white/50 hover:text-white"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            )}
          </div>

          {/* Immersive Single-Track Radio Stage (auto-fills remaining height above bottom dock) */}
          {roamLoading && !stageTrack ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-4 rounded-3xl border border-white/[0.08] bg-white/[0.03] p-5">
              <div className="aspect-square w-[min(64vw,260px)] rounded-2xl bg-white/[0.07]" />
              <div className="h-5 w-40 rounded bg-white/[0.07]" />
              <div className="h-3.5 w-24 rounded bg-white/[0.05]" />
            </div>
          ) : !stageTrack ? (
            <div className="flex flex-1 items-center justify-center text-[14px] text-white/50">暂无可播曲目</div>
          ) : (
            <div
              role="button"
              tabIndex={0}
              aria-label={`打开「${stageTrack.title}」完整播放与歌词页`}
              onClick={() => handleOpenStageFullPlayer('lyrics')}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  handleOpenStageFullPlayer('lyrics');
                }
              }}
              className="group relative flex flex-1 cursor-pointer flex-col items-center justify-between overflow-hidden rounded-3xl border border-white/[0.1] bg-[#141418] px-5 py-5 shadow-[0_24px_60px_rgba(0,0,0,0.48)] transition-[border-color] hover:border-white/[0.18] focus:outline-none focus-visible:ring-2 focus-visible:ring-white/30 sm:min-h-[460px] sm:py-7"
            >
              {/* Zero-blur static radial gradient backdrop */}
              <div
                aria-hidden="true"
                className="pointer-events-none absolute inset-0 opacity-65"
                style={{
                  background: `radial-gradient(circle at 22% 18%, ${ambientPalette[0]} 0%, transparent 58%), radial-gradient(circle at 82% 80%, ${ambientPalette[1]} 0%, transparent 60%), ${ambientPalette[2]}`,
                }}
              />
              <div
                aria-hidden="true"
                className="pointer-events-none absolute inset-0 bg-gradient-to-b from-[#0D0D0F]/45 via-[#0D0D0F]/60 to-[#0D0D0F]/88"
              />

              <div className="relative z-10 flex w-full max-w-[360px] flex-1 flex-col items-center justify-between text-center">
                <div className="flex w-full items-center justify-between gap-2">
                  <div
                    className="inline-flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-black/45 px-2.5 py-1 text-[11px] font-medium text-white/75"
                    title={flavorDescription}
                  >
                    <span
                      className={`h-1.5 w-1.5 rounded-full ${
                        isStageActive && isPlaying
                          ? 'bg-[#FA2D48] shadow-[0_0_8px_rgba(250,45,72,0.85)]'
                          : 'bg-white/40'
                      }`}
                    />
                    {flavorSwitching
                      ? '切换频道中…'
                      : isStageActive && playMode === 'roam'
                        ? '正在漫游'
                        : '点击开始漫游'}
                  </div>

                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      handleOpenStageFullPlayer('lyrics');
                    }}
                    aria-label="展开歌词与完整播放页"
                    className="inline-flex items-center gap-1 rounded-full border border-white/[0.12] bg-black/45 px-2.5 py-1 text-[11px] font-medium text-white/75 transition hover:bg-white/[0.15] hover:text-white active:scale-[0.96]"
                  >
                    <MessageSquareText className="h-3 w-3" />
                    <span>歌词</span>
                    <Maximize2 className="h-2.5 w-2.5 opacity-70" />
                  </button>
                </div>

                <div className="my-auto flex w-full flex-col items-center py-4">
                  <CoverArt
                    src={coverUrl(stageTrack.cover_url)}
                    title={stageTrack.title}
                    seed={stageTrack.id}
                    rounded="2xl"
                    className="aspect-square w-[min(64vw,264px)] shadow-[0_20px_54px_rgba(0,0,0,0.6)] transition-transform duration-300 group-hover:scale-[1.015] sm:w-60"
                  />

                  <h2 className="mt-5 w-full truncate text-[21px] font-semibold tracking-tight text-white sm:text-[23px]">
                    {stageTrack.title}
                  </h2>
                  <p className="mt-1 w-full truncate text-[13.5px] text-white/60">
                    {stageTrack.artist || '未知歌手'}
                  </p>
                  {(stageReason || (stageTrack.id.startsWith('cat_') && !stageTrack.cached)) && (
                    <div className="mt-2 flex flex-wrap items-center justify-center gap-1.5">
                      {stageTrack.id.startsWith('cat_') && !stageTrack.cached && (
                        <span className="rounded-full border border-white/[0.12] bg-white/[0.08] px-2 py-0.5 text-[10.5px] text-white/70">
                          云端发现
                        </span>
                      )}
                      {stageReason && (
                        <p className="rounded-full bg-white/[0.08] px-2.5 py-0.5 text-[11px] text-white/55">
                          {stageReason}
                        </p>
                      )}
                    </div>
                  )}
                </div>

                <div className="w-full space-y-3">
                  {/* Compact interactive seek bar when this card is actively playing */}
                  {isStageActive && (
                    <div
                      className="w-full px-1"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div
                        role="slider"
                        aria-label="漫游播放进度"
                        aria-valuemin={0}
                        aria-valuemax={100}
                        aria-valuenow={Math.round(stageProgressPct)}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (stageEffectiveDuration <= 0) return;
                          const rect = e.currentTarget.getBoundingClientRect();
                          const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
                          seek(ratio * stageEffectiveDuration);
                        }}
                        className="group/rail relative flex h-5 w-full cursor-pointer items-center"
                      >
                        <div className="h-[3px] w-full overflow-hidden rounded-full bg-white/[0.16] transition-[height] group-hover/rail:h-[5px]">
                          <div
                            className={`h-full rounded-full bg-white/95 ${stageProgressPct === 0 ? '' : 'transition-[width] duration-150'}`}
                            style={{ width: `${stageProgressPct}%` }}
                          />
                        </div>
                      </div>
                      <div className="-mt-1 flex items-center justify-between text-[10.5px] tabular-nums text-white/45">
                        <span>{formatTime(currentMS)}</span>
                        <span>{formatTime(stageEffectiveDuration)}</span>
                      </div>
                    </div>
                  )}

                  {/* 5 Thumb-friendly radio controls (observed to auto-hide duplicate bottom mini-bar) */}
                  <div
                    ref={stageControlsRef}
                    onClick={(e) => e.stopPropagation()}
                    className="flex w-full items-center justify-center gap-4 pb-1 sm:gap-5"
                  >
                  <button
                    type="button"
                    onClick={() => void handleStageDislike()}
                    aria-label="不喜欢并切歌"
                    title="不喜欢并切歌"
                    className="flex h-11 w-11 items-center justify-center rounded-full border border-white/[0.09] bg-white/[0.09] text-white/65 transition hover:bg-white/[0.16] hover:text-[#FA2D48] active:scale-[0.94]"
                  >
                    <ThumbsDown className="h-4 w-4" />
                  </button>

                  <button
                    type="button"
                    onClick={() => prev()}
                    aria-label="上一首"
                    title="上一首"
                    className="flex h-11 w-11 items-center justify-center rounded-full border border-white/[0.09] bg-white/[0.09] text-white/80 transition hover:bg-white/[0.16] hover:text-white active:scale-[0.94]"
                  >
                    <SkipBack className="h-4 w-4 fill-current" />
                  </button>

                  <button
                    type="button"
                    onClick={handleStagePlayToggle}
                    aria-label={isStageActive && isPlaying && playMode === 'roam' ? '暂停' : '播放'}
                    className="flex h-14 w-14 items-center justify-center rounded-full bg-white text-black shadow-[0_12px_32px_rgba(255,255,255,0.18)] transition hover:scale-[1.04] active:scale-[0.95]"
                  >
                    {isStageActive && isPlaying && playMode === 'roam' ? (
                      <Pause className="h-6 w-6 fill-current" />
                    ) : (
                      <Play className="ml-0.5 h-6 w-6 fill-current" />
                    )}
                  </button>

                  <button
                    type="button"
                    onClick={handleStageNext}
                    aria-label="下一首"
                    title="下一首"
                    className="flex h-11 w-11 items-center justify-center rounded-full border border-white/[0.09] bg-white/[0.09] text-white/80 transition hover:bg-white/[0.16] hover:text-white active:scale-[0.94]"
                  >
                    <SkipForward className="h-4 w-4 fill-current" />
                  </button>

                  <button
                    type="button"
                    onClick={() => void handleStageStar()}
                    aria-label={stageTrack.is_starred ? '取消红心' : '红心收藏'}
                    title={stageTrack.is_starred ? '取消红心' : '红心收藏'}
                    className={`flex h-11 w-11 items-center justify-center rounded-full border border-white/[0.09] bg-white/[0.09] transition hover:bg-white/[0.16] active:scale-[0.94] ${
                      stageTrack.is_starred ? 'text-[#FA2D48]' : 'text-white/65 hover:text-white'
                    }`}
                  >
                    <Heart className={`h-4 w-4 ${stageTrack.is_starred ? 'fill-current' : ''}`} />
                  </button>
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>
      ) : homeTab === 'daily' ? (
        /* Tab 2: Today's 20 Recommended Songs */
        <div className="space-y-5 pb-20 md:pb-14">
          <div className="relative overflow-hidden rounded-2xl border border-white/[0.09] bg-[#16161A] p-4 shadow-[0_18px_48px_rgba(0,0,0,0.42)] sm:p-5">
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-0 opacity-55"
              style={{
                background: `radial-gradient(circle at 18% 25%, ${ambientPalette[0]} 0%, transparent 56%), radial-gradient(circle at 85% 75%, ${ambientPalette[1]} 0%, transparent 58%), ${ambientPalette[2]}`,
              }}
            />
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-0 bg-gradient-to-r from-[#0D0D0F]/75 via-[#0D0D0F]/65 to-[#0D0D0F]/85"
            />
            <div className="relative z-10 flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
              <div className="min-w-0 flex-1 space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <div className="inline-flex items-center gap-1.5 text-[11px] font-medium text-[#FF8A9A]">
                    <Calendar className="h-3 w-3 text-[#FA2D48]" />
                    {todayDisplayLabel()} · 今日 {dailyTracks.length || 20} 首
                  </div>
                  <button
                    type="button"
                    onClick={() => void loadDaily(true)}
                    disabled={dailyRefreshing}
                    aria-label="换一批"
                    title="换一批"
                    className="inline-flex h-7 shrink-0 items-center gap-1 rounded-full border border-white/[0.12] bg-black/35 px-2.5 text-[11px] font-medium text-white/80 transition hover:bg-white/[0.14] hover:text-white active:scale-[0.96] disabled:opacity-50"
                  >
                    <RefreshCw className={`h-3 w-3 ${dailyRefreshing ? 'animate-spin' : ''}`} />
                    换一批
                  </button>
                </div>
                <h2 className="text-[21px] font-semibold tracking-tight text-white sm:text-[24px]">
                  今日推荐
                </h2>
                <p className="text-[12.5px] text-white/55">
                  根据你的听歌习惯每日精选，共 {dailyTracks.length || 20} 首
                </p>
              </div>
              {dailyTracks.length > 0 && (
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() =>
                      playTrack(dailyTracks[0], dailyTracks, { forcePlayMode: 'list_loop' })
                    }
                    className="flex h-10 items-center justify-center gap-1.5 rounded-full bg-white px-5 text-[13px] font-semibold text-black transition hover:bg-white/90 active:scale-[0.97]"
                  >
                    <Play className="h-3.5 w-3.5 fill-current" />
                    播放全部
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      const pick = dailyTracks[Math.floor(Math.random() * dailyTracks.length)];
                      playTrack(pick, dailyTracks, { forcePlayMode: 'shuffle' });
                    }}
                    className="flex h-10 items-center justify-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.09] px-4 text-[13px] font-medium text-white/90 transition hover:bg-white/[0.15] active:scale-[0.97]"
                  >
                    <Shuffle className="h-3.5 w-3.5" />
                    随机播放
                  </button>
                </div>
              )}
            </div>
          </div>

          {dailyLoading && dailyTracks.length === 0 ? (
            <div className="divide-y divide-white/[0.04]" aria-busy="true">
              {Array.from({ length: 8 }).map((_, i) => (
                <div key={i} className="flex items-center gap-3 px-2 py-2.5">
                  <div className="h-3 w-5 rounded bg-white/[0.05]" />
                  <div className="h-10 w-10 rounded-md bg-white/[0.06]" />
                  <div className="flex-1 space-y-1.5">
                    <div className="h-3.5 w-2/5 rounded bg-white/[0.07]" />
                    <div className="h-3 w-1/4 rounded bg-white/[0.04]" />
                  </div>
                </div>
              ))}
            </div>
          ) : dailyTracks.length === 0 ? (
            <div className="py-16 text-center text-[13px] text-white/45">暂无今日推荐曲目</div>
          ) : (
            <div className="divide-y divide-white/[0.04]">
              {dailyTracks.map((tr, idx) => (
                <TrackRow
                  key={tr.id}
                  track={tr}
                  list={dailyTracks}
                  index={idx}
                  onPlay={(t, l) => playTrack(t, l, { forcePlayMode: 'list_loop' })}
                  extraAction={
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleDailyDislike(tr);
                      }}
                      title="不再推荐"
                      className="rounded-full p-1.5 text-white/35 opacity-0 transition hover:bg-white/[0.08] hover:text-[#FA2D48] group-hover:opacity-100 focus:opacity-100"
                    >
                      <ThumbsDown className="h-3.5 w-3.5" />
                    </button>
                  }
                />
              ))}
            </div>
          )}
        </div>
      ) : (
        /* Tab 3: AI DJ inline playback mode */
        <div className="pb-20 md:pb-14">
          <AIDJInlinePanel djReady={djReady} />
        </div>
      )}
    </div>
  );
};
