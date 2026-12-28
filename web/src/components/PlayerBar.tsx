import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeftRight,
  Cast,
  ChevronDown,
  Disc3,
  Edit3,
  Heart,
  Image as ImageIcon,
  ImagePlus,
  ListMusic,
  ListOrdered,
  Loader2,
  Lock,
  Maximize2,
  MessageSquareText,
  Pause,
  PictureInPicture2,
  Play,
  Radio,
  Repeat,
  Repeat1,
  Save,
  Shuffle,
  SkipBack,
  SkipForward,
  SlidersHorizontal,
  Sparkles,
  Volume1,
  Volume2,
  VolumeX,
  X,
} from 'lucide-react';
import { api, formatTime, LyricRecord, PlayMode } from '../api/client';
import { useAuth } from '../store/authStore';
import {
  clearCachedLyrics,
  getCachedLyrics,
  PLAY_MODE_LABELS,
  PLAY_MODE_ORDER,
  setCachedLyrics,
  subscribeLyricsCache,
  usePlayer,
} from '../store/playerStore';
import { extractCoverPalette, getTrackAmbientPalette } from '../utils/ambientColor';
import { CoverArt } from './CoverArt';
import { CastSheet } from './CastSheet';
import { WaveformBar } from './WaveformBar';

interface ParsedLine {
  timeMS: number;
  text: string;
  translation?: string;
}

function parseLRC(raw: string): ParsedLine[] {
  const out: ParsedLine[] = [];
  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    const m = line.match(/^\[(\d{1,2}):(\d{2})(?:\.(\d{1,3}))?\](.*)$/);
    if (m) {
      const min = Number(m[1]);
      const sec = Number(m[2]);
      const fracRaw = m[3] || '0';
      const ms = Number(fracRaw.padEnd(3, '0').slice(0, 3));
      const text = m[4].trim();
      if (text) {
        out.push({ timeMS: (min * 60 + sec) * 1000 + ms, text });
      }
    } else if (line.trim() && !line.trim().startsWith('[')) {
      out.push({ timeMS: -1, text: line.trim() });
    }
  }
  return out;
}

function mergeLyricsWithTranslation(content?: string, translation?: string): ParsedLine[] {
  const base = content ? parseLRC(content) : [];
  if (base.length === 0 || !translation?.trim()) return base;
  const trans = parseLRC(translation);
  if (trans.length === 0) return base;

  const baseSynced = base.some((l) => l.timeMS >= 0);
  const transSynced = trans.some((l) => l.timeMS >= 0);

  if (baseSynced && transSynced) {
    let j = 0;
    return base.map((line) => {
      if (line.timeMS < 0) return line;
      while (j + 1 < trans.length && trans[j].timeMS < line.timeMS - 600) {
        j++;
      }
      let bestIdx = -1;
      let bestDiff = 601;
      for (let k = Math.max(0, j - 1); k < Math.min(trans.length, j + 3); k++) {
        if (trans[k].timeMS < 0) continue;
        const diff = Math.abs(trans[k].timeMS - line.timeMS);
        if (diff < bestDiff) {
          bestDiff = diff;
          bestIdx = k;
        }
      }
      if (bestIdx >= 0 && trans[bestIdx].text && trans[bestIdx].text !== line.text) {
        return { ...line, translation: trans[bestIdx].text };
      }
      return line;
    });
  }

  if (base.length === trans.length) {
    return base.map((line, i) => ({
      ...line,
      translation: trans[i].text !== line.text ? trans[i].text : undefined,
    }));
  }

  return base;
}

const PLAY_MODE_SHORT_LABELS: Record<PlayMode, string> = {
  list_loop: '列表',
  single_loop: '单曲',
  shuffle: '随机',
  sequence: '顺序',
  roam: '漫游',
};

function renderPlayModeIcon(mode: PlayMode, className: string) {
  switch (mode) {
    case 'single_loop':
      return <Repeat1 className={className} />;
    case 'shuffle':
      return <Shuffle className={className} />;
    case 'sequence':
      return <ListOrdered className={className} />;
    case 'roam':
      return <Radio className={className} />;
    case 'list_loop':
    default:
      return <Repeat className={className} />;
  }
}

export interface PlayerBarProps {
  hideMiniBar?: boolean;
  openFullRequest?: { seq: number; view?: 'cover' | 'lyrics' } | null;
}

export const PlayerBar: React.FC<PlayerBarProps> = ({
  hideMiniBar = false,
  openFullRequest = null,
}) => {
  const { isAdmin } = useAuth();
  const {
    currentTrack,
    queue,
    isPlaying,
    currentMS,
    durationMS,
    volume,
    playMode,
    playModeLabel,
    shuffle,
    replayGain,
    crossfadeSec,
    awaitingGesture,
    errorMsg,
    isDesktop,
    desktopOverlay,
    playTrack,
    togglePlay,
    next,
    prev,
    seek,
    setVolume,
    setPlayMode,
    cyclePlayMode,
    toggleShuffle,
    toggleReplayGain,
    setCrossfadeSec,
    toggleStarCurrent,
    toggleDesktopLyrics,
    toggleMiniPlayer,
    updateTrackInQueue,
    syncFromCast,
    resumeFromCast,
    clearError,
  } = usePlayer();

  const [showQueue, setShowQueue] = useState(false);
  const [showFull, setShowFull] = useState(false);
  const [mobileView, setMobileView] = useState<'cover' | 'lyrics'>('cover');
  const [stageVisual, setStageVisual] = useState<'cover' | 'vinyl'>(() => {
    try {
      return window.localStorage.getItem('xmusic_stage_visual_v1') === 'vinyl' ? 'vinyl' : 'cover';
    } catch {
      return 'cover';
    }
  });
  const [showFullPopover, setShowFullPopover] = useState(false);
  const [showBarAudioPopover, setShowBarAudioPopover] = useState(false);
  const [showCastSheet, setShowCastSheet] = useState(false);
  const [castActive, setCastActive] = useState(false);
  const [modeToast, setModeToast] = useState<string | null>(null);
  const modeToastTimerRef = useRef<number | null>(null);

  // Desktop bottom progress rail hover-scrub tooltip & drag state
  const railRef = useRef<HTMLDivElement | null>(null);
  const railDraggingRef = useRef(false);
  const [railHoverRatio, setRailHoverRatio] = useState<number | null>(null);
  const [railDragRatio, setRailDragRatio] = useState<number | null>(null);

  // Scroll-wheel volume HUD readout
  const [volHudVisible, setVolHudVisible] = useState(false);
  const volHudTimerRef = useRef<number | null>(null);

  const toggleStageVisual = (mode: 'cover' | 'vinyl') => {
    setStageVisual(mode);
    try {
      window.localStorage.setItem('xmusic_stage_visual_v1', mode);
    } catch {
      // ignore storage errors
    }
  };

  const flashVolHud = () => {
    setVolHudVisible(true);
    if (volHudTimerRef.current !== null) {
      window.clearTimeout(volHudTimerRef.current);
    }
    volHudTimerRef.current = window.setTimeout(() => {
      setVolHudVisible(false);
      volHudTimerRef.current = null;
    }, 1100);
  };

  const handleVolumeWheel = (e: React.WheelEvent) => {
    e.preventDefault();
    const delta = e.deltaY < 0 ? 0.05 : -0.05;
    const nextVol = Math.max(0, Math.min(1, Number((volume + delta).toFixed(2))));
    setVolume(nextVol);
    flashVolHud();
  };

  const computeRailRatio = (clientX: number): number => {
    const el = railRef.current;
    if (!el) return 0;
    const rect = el.getBoundingClientRect();
    if (rect.width <= 0) return 0;
    return Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
  };

  useEffect(() => {
    if (!openFullRequest || openFullRequest.seq <= 0) return;
    if (openFullRequest.view) {
      setMobileView(openFullRequest.view);
    }
    setShowBarAudioPopover(false);
    setShowQueue(false);
    setShowFull(true);
  }, [openFullRequest]);

  useEffect(() => {
    if (hideMiniBar && !showFull) {
      setShowBarAudioPopover(false);
      setShowQueue(false);
    }
  }, [hideMiniBar, showFull]);

  const flashModeToast = (mode: PlayMode) => {
    if (modeToastTimerRef.current !== null) {
      window.clearTimeout(modeToastTimerRef.current);
    }
    setModeToast(PLAY_MODE_LABELS[mode]);
    modeToastTimerRef.current = window.setTimeout(() => {
      setModeToast(null);
      modeToastTimerRef.current = null;
    }, 1500);
  };

  useEffect(
    () => () => {
      if (modeToastTimerRef.current !== null) {
        window.clearTimeout(modeToastTimerRef.current);
      }
      if (volHudTimerRef.current !== null) {
        window.clearTimeout(volHudTimerRef.current);
      }
    },
    [],
  );

  const handleCyclePlayMode = () => {
    const nextMode = cyclePlayMode();
    flashModeToast(nextMode);
  };

  const handleSelectPlayMode = (mode: PlayMode) => {
    setPlayMode(mode);
    flashModeToast(mode);
  };

  const handleToggleShuffle = () => {
    const nextMode: PlayMode = playMode === 'shuffle' ? 'roam' : 'shuffle';
    toggleShuffle();
    flashModeToast(nextMode);
  };

  const [ambient, setAmbient] = useState<[string, string, string]>(() =>
    getTrackAmbientPalette('xmusic'),
  );

  const [lyric, setLyric] = useState<LyricRecord | null>(null);
  const [loadingLyric, setLoadingLyric] = useState(false);
  const [editingLyric, setEditingLyric] = useState(false);
  const [draftLyric, setDraftLyric] = useState('');
  const [lyricMsg, setLyricMsg] = useState('');
  const [scrapingCover, setScrapingCover] = useState(false);
  const [coverMsg, setCoverMsg] = useState('');
  const [swappingMeta, setSwappingMeta] = useState(false);
  const [metaMsg, setMetaMsg] = useState('');
  const activeLineRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!currentTrack) return;
    setAmbient(getTrackAmbientPalette(currentTrack.id));
    let cancelled = false;
    void extractCoverPalette(currentTrack.cover_url, currentTrack.id).then((pal) => {
      if (!cancelled) setAmbient(pal);
    });
    return () => {
      cancelled = true;
    };
  }, [currentTrack?.id, currentTrack?.cover_url]);

  useEffect(() => {
    if (!currentTrack) {
      setLyric(null);
      setCoverMsg('');
      setMetaMsg('');
      return;
    }
    setEditingLyric(false);
    setLyricMsg('');
    setCoverMsg('');
    setMetaMsg('');

    const trackId = currentTrack.id;
    const unsub = subscribeLyricsCache((changedId, rec) => {
      if (changedId === trackId && rec !== undefined) {
        setLyric(rec);
      }
    });

    const cached = getCachedLyrics(trackId);
    if (cached !== undefined) {
      setLyric(cached);
      return unsub;
    }

    let cancelled = false;
    void api
      .getLyrics(trackId)
      .then((r) => {
        setCachedLyrics(trackId, r.lyrics);
        if (!cancelled) setLyric(r.lyrics);
      })
      .catch(() => {
        if (!cancelled) setLyric(null);
      });
    return () => {
      cancelled = true;
      unsub();
    };
  }, [currentTrack?.id]);

  useEffect(() => {
    if (!showFull) {
      setShowFullPopover(false);
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (showQueue) setShowQueue(false);
        else if (showFullPopover) setShowFullPopover(false);
        else if (editingLyric) setEditingLyric(false);
        else setShowFull(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [showFull, showQueue, showFullPopover, editingLyric]);

  const parsedLines = useMemo(
    () => mergeLyricsWithTranslation(lyric?.content, lyric?.translation),
    [lyric?.content, lyric?.translation],
  );
  const isSynced = parsedLines.some((l) => l.timeMS >= 0);

  const activeIndex = useMemo(() => {
    if (!isSynced) return -1;
    const adjusted = currentMS + (lyric?.offset_ms || 0);
    let idx = -1;
    for (let i = 0; i < parsedLines.length; i++) {
      if (parsedLines[i].timeMS >= 0 && parsedLines[i].timeMS <= adjusted) {
        idx = i;
      }
    }
    return idx;
  }, [isSynced, parsedLines, currentMS, lyric?.offset_ms]);

  useEffect(() => {
    if (
      showFull &&
      !editingLyric &&
      activeLineRef.current &&
      (mobileView === 'lyrics' || window.innerWidth >= 1024)
    ) {
      activeLineRef.current.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  }, [activeIndex, showFull, editingLyric, mobileView]);

  const handleFetchLyrics = async () => {
    if (!currentTrack) return;
    setLoadingLyric(true);
    setLyricMsg('');
    try {
      const res = await api.fetchLyrics(currentTrack.id);
      if (res.lyrics) {
        setCachedLyrics(currentTrack.id, res.lyrics);
        setLyric(res.lyrics);
        setLyricMsg(`已匹配 · ${res.lyrics.provider}`);
      } else {
        setCachedLyrics(currentTrack.id, null);
        setLyricMsg(res.message || '未找到匹配歌词');
      }
    } catch (e) {
      setLyricMsg(e instanceof Error ? e.message : '歌词匹配失败');
    } finally {
      setLoadingLyric(false);
    }
  };

  const handleShiftOffset = async (deltaMS: number) => {
    if (!currentTrack || !lyric) return;
    const nextOffset = (lyric.offset_ms || 0) + deltaMS;
    try {
      const res = await api.saveLyrics(currentTrack.id, { offset_ms: nextOffset });
      setCachedLyrics(currentTrack.id, res.lyrics);
      setLyric(res.lyrics);
      setLyricMsg(`偏移 ${nextOffset >= 0 ? '+' : ''}${nextOffset}ms`);
    } catch (e) {
      setLyricMsg(e instanceof Error ? e.message : '偏移保存失败');
    }
  };

  const handleSaveManualLyrics = async () => {
    if (!currentTrack) return;
    const res = await api.saveLyrics(currentTrack.id, {
      content: draftLyric,
      offset_ms: lyric?.offset_ms || 0,
    });
    setCachedLyrics(currentTrack.id, res.lyrics);
    setLyric(res.lyrics);
    setEditingLyric(false);
    setLyricMsg('歌词已保存');
  };

  const handleScrapeCover = async () => {
    if (!currentTrack) return;
    setScrapingCover(true);
    setCoverMsg('');
    try {
      const res = await api.scrapeTrackCover(currentTrack.id);
      if (res.ok && res.cover_url) {
        updateTrackInQueue(currentTrack.id, { cover_url: res.cover_url });
        setCoverMsg(`封面已更新 · ${res.source}`);
      } else {
        setCoverMsg('未找到可用高清封面');
      }
    } catch (e) {
      setCoverMsg(e instanceof Error ? e.message : '刮削失败');
    } finally {
      setScrapingCover(false);
    }
  };

  const handleSwapArtistTitle = async () => {
    if (!currentTrack || swappingMeta) return;
    setSwappingMeta(true);
    setMetaMsg('');
    setCoverMsg('');
    setLyricMsg('');
    const trackId = currentTrack.id;
    try {
      const res = await api.swapTrackArtistTitle(trackId);
      if (res.ok && res.track) {
        updateTrackInQueue(trackId, {
          title: res.track.title,
          artist: res.track.artist,
          cover_url: res.track.cover_url,
          album: res.track.album,
        });
        clearCachedLyrics(trackId);
        setMetaMsg(`已互换：${res.track.title}`);
        void api
          .getLyrics(trackId)
          .then((lr) => {
            setCachedLyrics(trackId, lr.lyrics);
            setLyric(lr.lyrics);
          })
          .catch(() => {});
      }
    } catch (e) {
      setMetaMsg(e instanceof Error ? e.message : '互换失败');
    } finally {
      setSwappingMeta(false);
    }
  };

  const VolumeIcon = volume <= 0.01 ? VolumeX : volume < 0.5 ? Volume1 : Volume2;
  const volBg = `linear-gradient(to right, rgba(255,255,255,0.88) 0%, rgba(255,255,255,0.88) ${
    volume * 100
  }%, rgba(255,255,255,0.2) ${volume * 100}%, rgba(255,255,255,0.2) 100%)`;

  if (!currentTrack) {
    return (
      <div className="pointer-events-none fixed bottom-4 left-[240px] right-5 z-30 hidden md:block">
        <div className="liquid-glass-pill pointer-events-auto mx-auto flex h-14 max-w-4xl items-center justify-between gap-3 rounded-[22px] px-5 text-xs text-white/55">
          <span className="truncate">尚未播放曲目 · 前往「漫游电台」或按 Ctrl+K 搜索开始聆听</span>
          {isDesktop && (
            <div className="flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                onClick={() => void toggleDesktopLyrics()}
                aria-pressed={desktopOverlay.lyrics_visible}
                title={desktopOverlay.lyrics_visible ? '关闭桌面歌词' : '开启桌面歌词'}
                className={`flex h-7 items-center gap-1 rounded-full px-2.5 text-[12px] font-semibold transition ${
                  desktopOverlay.lyrics_visible
                    ? 'xm-overlay-active'
                    : 'text-white/55 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                <span>词</span>
              </button>
              <button
                type="button"
                onClick={() => void toggleMiniPlayer()}
                aria-pressed={desktopOverlay.mini_visible}
                title={desktopOverlay.mini_visible ? '关闭迷你播放器' : '开启迷你播放器'}
                className={`flex h-7 w-7 items-center justify-center rounded-full transition ${
                  desktopOverlay.mini_visible
                    ? 'xm-overlay-active'
                    : 'text-white/55 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                <PictureInPicture2 className="h-3.5 w-3.5" />
              </button>
            </div>
          )}
        </div>
      </div>
    );
  }

  const pct =
    currentMS <= 0 || durationMS <= 0
      ? 0
      : Math.max(0, Math.min(100, (currentMS / durationMS) * 100));

  const cacheLabel =
    currentTrack.slice_cache_tier === 'l3'
      ? 'L3 永久归档'
      : currentTrack.cached
        ? '本地缓存'
        : '在线回源';

  const fullMetaParts: string[] = [];
  if (currentTrack.is_virtual_slice) {
    fullMetaParts.push(`合集分轨 ${formatTime(currentTrack.start_ms)}–${formatTime(currentTrack.end_ms)}`);
  }
  fullMetaParts.push(cacheLabel);
  const fullMetaLine = fullMetaParts.join(' · ');

  const renderAudioSection = () => (
    <div className="space-y-4">
      <div>
        <div className="mb-2 flex items-center justify-between text-[11px] text-white/60">
          <span>智能淡入淡出</span>
          <span className="tabular-nums text-white/85">{crossfadeSec === 0 ? '关闭' : `${crossfadeSec} 秒`}</span>
        </div>
        <div className="grid grid-cols-4 gap-1 rounded-xl bg-white/[0.07] p-1">
          {[0, 2, 4, 6].map((sec) => (
            <button
              key={sec}
              type="button"
              onClick={() => setCrossfadeSec(sec)}
              className={`rounded-lg py-1.5 text-[11px] font-medium transition ${
                crossfadeSec === sec
                  ? 'bg-white text-black shadow-sm'
                  : 'text-white/65 hover:bg-white/[0.09] hover:text-white'
              }`}
            >
              {sec === 0 ? '关' : `${sec}s`}
            </button>
          ))}
        </div>
      </div>

      <div className="flex items-center justify-between border-t border-white/[0.1] pt-3">
        <div>
          <div className="text-[12px] font-medium text-[#F5F5F7]">响度均衡 (ReplayGain)</div>
          <div className="mt-0.5 text-[11px] tabular-nums text-white/48">
            {currentTrack.replaygain_db != null
              ? `EBU R128 ${currentTrack.replaygain_db >= 0 ? '+' : ''}${currentTrack.replaygain_db.toFixed(1)} dB`
              : '未检测到响度元数据'}
          </div>
        </div>
        <button
          type="button"
          onClick={toggleReplayGain}
          aria-pressed={replayGain}
          className={`relative h-6 w-11 shrink-0 rounded-full transition-colors ${
            replayGain ? 'bg-[#FA2D48]' : 'bg-white/[0.18]'
          }`}
        >
          <span
            className={`absolute left-0 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${
              replayGain ? 'translate-x-[22px]' : 'translate-x-0.5'
            }`}
          />
        </button>
      </div>

      <div className="flex items-center justify-between border-t border-white/[0.1] pt-2.5 text-[11px] text-white/50">
        <span>播放来源</span>
        <span className="text-white/78">{cacheLabel}</span>
      </div>
    </div>
  );

  const renderMetadataSection = () => (
    <div className="space-y-2.5">
      <div className="text-[11px] font-medium tracking-wide text-white/50">封面与元数据</div>
      <div className="grid grid-cols-2 gap-2">
        <button
          type="button"
          disabled={scrapingCover}
          onClick={() => void handleScrapeCover()}
          className="flex min-h-[40px] items-center justify-center gap-1.5 rounded-xl bg-white/[0.1] px-2.5 py-2 text-[11.5px] font-medium text-[#F5F5F7] transition hover:bg-white/[0.18] disabled:opacity-50"
        >
          {scrapingCover ? (
            <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
          ) : (
            <ImagePlus className="h-3.5 w-3.5 shrink-0" />
          )}
          <span className="truncate">{scrapingCover ? '刮削中...' : '重新刮削封面'}</span>
        </button>
        <button
          type="button"
          disabled={swappingMeta}
          onClick={() => void handleSwapArtistTitle()}
          className="flex min-h-[40px] items-center justify-center gap-1.5 rounded-xl bg-white/[0.1] px-2.5 py-2 text-[11.5px] font-medium text-[#F5F5F7] transition hover:bg-white/[0.18] disabled:opacity-50"
        >
          {swappingMeta ? (
            <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
          ) : (
            <ArrowLeftRight className="h-3.5 w-3.5 shrink-0" />
          )}
          <span className="truncate">{swappingMeta ? '互换中...' : '互换歌名/歌手'}</span>
        </button>
      </div>
      {(coverMsg || metaMsg) && (
        <div className="text-center text-[11px] text-white/65">{coverMsg || metaMsg}</div>
      )}
    </div>
  );

  const renderLyricsSection = () => (
    <div className="space-y-2.5">
      <div className="flex items-center justify-between">
        <span className="text-[11px] font-medium tracking-wide text-white/50">歌词与时间轴</span>
        {lyric && (
          <span className="text-[11px] tabular-nums text-white/50">
            {lyric.provider ? `${lyric.provider} · ` : ''}
            {(lyric.offset_ms || 0) >= 0 ? '+' : ''}
            {lyric.offset_ms || 0}ms
          </span>
        )}
      </div>
      {lyric && !editingLyric && (
        <div className="grid grid-cols-2 gap-2">
          <button
            type="button"
            onClick={() => void handleShiftOffset(-200)}
            className="min-h-[38px] rounded-xl bg-white/[0.09] py-1.5 text-xs tabular-nums text-white/88 transition hover:bg-white/[0.16]"
            title="歌词提前 200ms"
          >
            -200ms
          </button>
          <button
            type="button"
            onClick={() => void handleShiftOffset(200)}
            className="min-h-[38px] rounded-xl bg-white/[0.09] py-1.5 text-xs tabular-nums text-white/88 transition hover:bg-white/[0.16]"
            title="歌词延后 200ms"
          >
            +200ms
          </button>
        </div>
      )}
      <div className="grid grid-cols-2 gap-2">
        <button
          type="button"
          disabled={loadingLyric}
          onClick={() => void handleFetchLyrics()}
          className="flex min-h-[40px] items-center justify-center gap-1.5 rounded-xl bg-white py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-60"
        >
          {loadingLyric ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Sparkles className="h-3.5 w-3.5" />
          )}
          重新匹配歌词
        </button>
        <button
          type="button"
          onClick={() => {
            setDraftLyric(lyric?.content || '');
            setEditingLyric((e) => !e);
            setMobileView('lyrics');
            setShowFullPopover(false);
          }}
          className="flex min-h-[40px] items-center justify-center gap-1.5 rounded-xl bg-white/[0.1] py-2 text-xs font-medium text-white transition hover:bg-white/[0.18]"
        >
          <Edit3 className="h-3.5 w-3.5" />
          {editingLyric ? '完成编辑' : '编辑歌词'}
        </button>
      </div>
      {lyricMsg && <div className="text-center text-[11px] text-white/65">{lyricMsg}</div>}
    </div>
  );

  const renderLyricsCanvas = (isMobileLyrics: boolean) => {
    if (editingLyric) {
      return (
        <div className="flex flex-1 min-h-0 flex-col gap-3 py-2">
          <textarea
            value={draftLyric}
            onChange={(e) => setDraftLyric(e.target.value)}
            placeholder="[00:00.00] 粘贴 LRC 或纯文本歌词..."
            className="min-h-[240px] flex-1 resize-none rounded-2xl border border-white/[0.14] bg-black/55 p-4 font-mono text-sm leading-relaxed text-[#F5F5F7] placeholder:text-white/30 focus:border-white/30 focus:outline-none sm:p-5"
          />
          <div className="flex shrink-0 justify-end gap-2.5">
            <button
              type="button"
              onClick={() => setEditingLyric(false)}
              className="rounded-xl bg-white/[0.1] px-4 py-2 text-xs font-medium text-white/85 transition hover:bg-white/[0.16]"
            >
              取消
            </button>
            <button
              type="button"
              onClick={() => void handleSaveManualLyrics()}
              className="flex items-center gap-1.5 rounded-xl bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90"
            >
              <Save className="h-3.5 w-3.5" />
              保存歌词
            </button>
          </div>
        </div>
      );
    }

    if (parsedLines.length === 0) {
      return (
        <div className="flex flex-1 flex-col items-center justify-center gap-4 px-4 text-center lg:items-start lg:pl-8 lg:text-left">
          <div>
            <p className="text-2xl font-semibold tracking-tight text-white/80">暂无歌词</p>
            <p className="mt-1.5 text-sm text-white/45">
              自动多源匹配时间轴歌词，或在右上角菜单手动编辑
            </p>
          </div>
          <div className="flex items-center gap-2.5">
            <button
              type="button"
              disabled={loadingLyric}
              onClick={() => void handleFetchLyrics()}
              className="flex min-h-[42px] items-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-60"
            >
              {loadingLyric ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Sparkles className="h-3.5 w-3.5" />
              )}
              重新匹配歌词
            </button>
            <button
              type="button"
              onClick={() => {
                setDraftLyric('');
                setEditingLyric(true);
              }}
              className="liquid-glass-btn min-h-[42px] rounded-full px-4 py-2 text-xs font-medium text-white/90"
            >
              手动编辑
            </button>
          </div>
          {lyricMsg && <p className="text-xs text-white/60">{lyricMsg}</p>}
        </div>
      );
    }

    return (
      <div
        className={`lyrics-fade-mask no-scrollbar flex-1 overflow-y-auto overflow-x-hidden ${
          isMobileLyrics ? 'px-5 py-12' : 'pl-6 pr-4 py-[26vh]'
        }`}
      >
        <div
          className={
            isMobileLyrics
              ? 'space-y-6 text-center'
              : 'space-y-6 text-left'
          }
        >
          {parsedLines.map((line, i) => {
            const isActive = i === activeIndex;
            const dist = activeIndex >= 0 ? Math.abs(i - activeIndex) : 2;
            let lineStyle =
              'text-[19px] sm:text-[21px] lg:text-[22px] font-medium text-white/[0.24] hover:text-white/55';
            if (!isSynced) {
              lineStyle =
                'text-[19px] sm:text-[22px] font-medium text-white/75 leading-relaxed';
            } else if (isActive) {
              lineStyle =
                'text-[26px] sm:text-[32px] lg:text-[36px] font-bold text-white tracking-tight';
            } else if (dist === 1) {
              lineStyle =
                'text-[21px] sm:text-[24px] lg:text-[26px] font-semibold text-white/[0.52] hover:text-white/78';
            } else if (dist === 2) {
              lineStyle =
                'text-[19px] sm:text-[22px] lg:text-[24px] font-semibold text-white/[0.36] hover:text-white/65';
            }

            return (
              <div
                key={i}
                ref={isActive ? activeLineRef : null}
                onClick={() => {
                  if (line.timeMS >= 0) {
                    seek(Math.max(0, line.timeMS - (lyric?.offset_ms || 0)));
                  }
                }}
                className={`xm-lyric-line break-words leading-snug ${
                  isMobileLyrics ? 'origin-center' : 'origin-left'
                } ${
                  isSynced && isActive ? 'scale-[1.03] opacity-100' : 'scale-100'
                } ${line.timeMS >= 0 ? 'cursor-pointer' : ''}`}
              >
                <div
                  className={lineStyle}
                  style={
                    isSynced && isActive
                      ? { textShadow: '0 4px 24px rgba(255, 255, 255, 0.22)' }
                      : undefined
                  }
                >
                  {line.text}
                </div>
                {line.translation && (
                  <div
                    className={`mt-1 transition-colors duration-200 ${
                      isActive
                        ? 'text-[15px] font-medium text-white/75 sm:text-[17px] lg:text-[18px]'
                        : dist === 1
                          ? 'text-[13.5px] font-normal text-white/44 sm:text-[15px]'
                          : 'text-[13px] font-normal text-white/28 sm:text-[14px]'
                    }`}
                  >
                    {line.translation}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    );
  };

  return (
    <>
      {modeToast && (
        <div
          role="status"
          aria-live="polite"
          className={`pointer-events-none fixed left-1/2 z-[65] -translate-x-1/2 transition-[bottom] duration-200 ${
            showFull
              ? 'top-[calc(4.5rem+env(safe-area-inset-top))]'
              : hideMiniBar
                ? 'bottom-[calc(5.4rem+env(safe-area-inset-bottom))] md:bottom-6'
                : 'bottom-[calc(9.5rem+env(safe-area-inset-bottom))] md:bottom-[92px]'
          }`}
        >
          <div className="liquid-glass-pill flex items-center gap-2 rounded-full px-4 py-1.5 text-[12px] font-medium text-[#F5F5F7] shadow-lg">
            {renderPlayModeIcon(playMode, 'h-3.5 w-3.5 text-[#FA2D48]')}
            <span>{modeToast}</span>
          </div>
        </div>
      )}

      {awaitingGesture && !errorMsg && (
        <div
          role="status"
          aria-live="polite"
          className={`pointer-events-none fixed left-1/2 z-[55] -translate-x-1/2 transition-[bottom] duration-200 ${
            showFull
              ? 'top-[calc(4rem+env(safe-area-inset-top))]'
              : hideMiniBar
                ? 'bottom-[calc(5.4rem+env(safe-area-inset-bottom))] md:bottom-6'
                : 'bottom-[calc(9.5rem+env(safe-area-inset-bottom))] md:bottom-[92px]'
          }`}
        >
          <div className="liquid-glass-pill flex items-center gap-2 rounded-full px-4 py-1.5 text-[12px] font-medium text-[#F5F5F7] shadow-lg">
            <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" aria-hidden="true" />
            <span>轻触任意处立即出声</span>
          </div>
        </div>
      )}

      {errorMsg && (
        <div
          role="status"
          aria-live="polite"
          className={`fixed left-3 right-3 z-50 flex items-center gap-2.5 rounded-2xl border border-[#FA2D48]/35 bg-[#1c1315]/95 px-3.5 py-2.5 text-xs text-white/90 shadow-2xl transition-[bottom] duration-200 md:left-auto md:right-5 md:max-w-md ${
            hideMiniBar
              ? 'bottom-[calc(5.2rem+env(safe-area-inset-bottom))] md:bottom-6'
              : 'bottom-[calc(9.4rem+env(safe-area-inset-bottom))] md:bottom-24'
          }`}
        >
          <span className="min-w-0 flex-1 break-words leading-snug">{errorMsg}</span>
          {queue.length > 1 && (
            <button
              type="button"
              onClick={next}
              className="shrink-0 rounded-lg bg-white px-2.5 py-1.5 text-[11px] font-medium text-black transition hover:bg-white/90"
            >
              立即下一首
            </button>
          )}
          <button
            type="button"
            onClick={clearError}
            aria-label="关闭提示"
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-white/55 transition hover:bg-white/[0.08] hover:text-white"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      )}

      {/* Fullscreen Now Playing Modal — Scheme A + Liquid Glass */}
      {showFull && (
        <div
          className="xm-stage-enter fixed inset-x-0 bottom-0 z-50 flex flex-col overflow-hidden bg-[#0D0D0F] text-[#F5F5F7]"
          style={{
            top: 'var(--xm-titlebar-h, 0px)',
            height: 'calc(100dvh - var(--xm-titlebar-h, 0px))',
          }}
        >
          {/* Static Multi-Stop Radial Gradient Backdrop (Zero GPU Blur Filters) */}
          <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
            <div
              className="xm-ambient-layer absolute inset-0 opacity-85"
              style={{
                background: `radial-gradient(circle at 18% 20%, ${ambient[0]} 0%, transparent 56%), radial-gradient(circle at 82% 78%, ${ambient[1]} 0%, transparent 58%), ${ambient[2]}`,
              }}
            />
            <div className="absolute inset-0 bg-gradient-to-b from-black/26 via-black/20 to-black/58" />
          </div>

          {/* Minimal Top Bar */}
          <div className="relative z-20 flex shrink-0 items-center justify-between px-5 pb-2 pt-[calc(0.75rem+env(safe-area-inset-top))] sm:px-10 sm:py-5">
            <div className="flex min-w-0 items-center gap-2.5 pr-4">
              {isPlaying && (
                <div className="flex h-3.5 shrink-0 items-end gap-[2px]" aria-hidden="true">
                  <span className="xm-eq-smooth-1 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
                  <span className="xm-eq-smooth-2 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
                  <span className="xm-eq-smooth-3 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
                </div>
              )}
              <span className="min-w-0 truncate text-[13px] font-medium tracking-wide text-white/75">
                {currentTrack.collection_title || '正在播放'}
              </span>
            </div>
            <div className="relative flex shrink-0 items-center gap-2">
              {/* Cover / Vinyl Visual Mode Toggle */}
              <div
                role="group"
                aria-label="视觉舞台模式"
                className="liquid-glass-btn flex items-center rounded-full p-0.5 text-[11.5px]"
              >
                <button
                  type="button"
                  onClick={() => toggleStageVisual('cover')}
                  title="封面视图"
                  className={`flex h-7 items-center gap-1 rounded-full px-2.5 font-medium transition ${
                    stageVisual === 'cover'
                      ? 'bg-white text-black shadow-sm'
                      : 'text-white/65 hover:text-white'
                  }`}
                >
                  <ImageIcon className="h-3 w-3" />
                  <span className="hidden sm:inline">封面</span>
                </button>
                <button
                  type="button"
                  onClick={() => toggleStageVisual('vinyl')}
                  title="黑胶唱片视图"
                  className={`flex h-7 items-center gap-1 rounded-full px-2.5 font-medium transition ${
                    stageVisual === 'vinyl'
                      ? 'bg-white text-black shadow-sm'
                      : 'text-white/65 hover:text-white'
                  }`}
                >
                  <Disc3 className="h-3 w-3" />
                  <span className="hidden sm:inline">黑胶</span>
                </button>
              </div>

              {/* Desktop Overlay Triggers in Fullscreen Stage */}
              {isDesktop && (
                <>
                  <button
                    type="button"
                    onClick={() => void toggleDesktopLyrics()}
                    aria-pressed={desktopOverlay.lyrics_visible}
                    title={desktopOverlay.lyrics_visible ? '关闭桌面歌词' : '开启桌面歌词'}
                    className={`flex h-10 items-center gap-1 rounded-full px-3.5 text-[13px] font-semibold transition ${
                      desktopOverlay.lyrics_visible
                        ? 'xm-overlay-active'
                        : 'liquid-glass-btn text-white/90'
                    }`}
                  >
                    <span>词</span>
                    {desktopOverlay.lyrics_visible && desktopOverlay.lyrics_locked && (
                      <Lock className="h-3 w-3" />
                    )}
                  </button>
                  <button
                    type="button"
                    onClick={() => void toggleMiniPlayer()}
                    aria-pressed={desktopOverlay.mini_visible}
                    title={desktopOverlay.mini_visible ? '关闭迷你播放器' : '开启迷你播放器'}
                    className={`flex h-10 w-10 items-center justify-center rounded-full transition ${
                      desktopOverlay.mini_visible
                        ? 'xm-overlay-active'
                        : 'liquid-glass-btn text-white/90'
                    }`}
                  >
                    <PictureInPicture2 className="h-4 w-4" />
                  </button>
                </>
              )}

              {/* LAN DLNA Cast Button (小爱音箱 / 电视) */}
              <button
                type="button"
                onClick={() => {
                  setShowCastSheet(true);
                  setShowFullPopover(false);
                  setShowQueue(false);
                }}
                aria-label="投放到音箱"
                title="投放到音箱 / 电视"
                className={`flex h-10 w-10 items-center justify-center rounded-full transition ${
                  castActive
                    ? 'bg-[#FA2D48] text-white shadow-md'
                    : 'liquid-glass-btn text-white/90'
                }`}
              >
                <Cast className="h-4 w-4" />
              </button>

              {/* Consolidated Liquid Glass Utility Menu */}
              <div className="relative">
                <button
                  type="button"
                  onClick={() => {
                    setShowFullPopover((v) => !v);
                    setShowQueue(false);
                  }}
                  aria-label="歌词、封面与音频设置"
                  title="歌词、封面与音频设置"
                  className={`flex h-10 w-10 items-center justify-center rounded-full transition ${
                    showFullPopover
                      ? 'bg-white text-black shadow-md'
                      : 'liquid-glass-btn text-white/90'
                  }`}
                >
                  <SlidersHorizontal className="h-4 w-4" />
                </button>
                {showFullPopover && (
                  <div className="liquid-glass-sheet fixed right-4 top-[calc(4rem+env(safe-area-inset-top))] z-50 max-h-[74dvh] w-[min(308px,calc(100vw-2rem))] space-y-4 overflow-y-auto rounded-[24px] p-4 sm:absolute sm:right-0 sm:top-12">
                    {renderLyricsSection()}
                    {isAdmin && (
                      <div className="border-t border-white/[0.1] pt-3.5">
                        {renderMetadataSection()}
                      </div>
                    )}
                    <div className="border-t border-white/[0.1] pt-3.5">
                      {renderAudioSection()}
                    </div>
                  </div>
                )}
              </div>

              {/* Collapse Button */}
              <button
                type="button"
                onClick={() => {
                  setShowQueue(false);
                  setShowFullPopover(false);
                  setShowFull(false);
                }}
                aria-label="收起播放页"
                title="收起播放页 (Esc)"
                className="liquid-glass-btn flex h-10 w-10 items-center justify-center rounded-full text-white/90"
              >
                <ChevronDown className="h-5 w-5" />
              </button>
            </div>
          </div>

          {/* Mobile (< lg) Single-Viewport Fullscreen Layout */}
          <div
            onClick={() => {
              if (showFullPopover) setShowFullPopover(false);
            }}
            className="relative z-10 flex flex-1 min-h-0 flex-col lg:hidden"
          >
            {mobileView === 'cover' ? (
              <div className="flex flex-1 min-h-0 flex-col items-center justify-between px-6 pb-[calc(1rem+env(safe-area-inset-bottom))] pt-1">
                {/* Centered Square Cover Art OR Vinyl Turntable Disc */}
                <div className="flex flex-1 min-h-0 w-full items-center justify-center py-2">
                  {stageVisual === 'vinyl' ? (
                    <div className="relative aspect-square w-full max-w-[min(300px,78vw,37dvh)]">
                      <div
                        className={`xm-vinyl-spin relative flex h-full w-full items-center justify-center rounded-full border border-white/[0.14] shadow-[0_28px_64px_rgba(0,0,0,0.68)] ${
                          isPlaying ? '' : 'xm-vinyl-spin-paused'
                        }`}
                        style={{
                          background:
                            'repeating-radial-gradient(circle at center, #141418 0px, #141418 3px, #1e1e24 3.5px, #121216 6px)',
                        }}
                      >
                        <div
                          aria-hidden="true"
                          className="pointer-events-none absolute inset-0 rounded-full opacity-30"
                          style={{
                            background:
                              'conic-gradient(from 40deg, transparent 0deg, rgba(255,255,255,0.22) 32deg, transparent 64deg, transparent 180deg, rgba(255,255,255,0.16) 212deg, transparent 246deg)',
                          }}
                        />
                        <div className="relative h-[58%] w-[58%] overflow-hidden rounded-full border-[3px] border-[#0c0c0f] shadow-xl">
                          <CoverArt
                            src={currentTrack.cover_url}
                            title={currentTrack.title}
                            seed={currentTrack.id}
                            rounded="2xl"
                            className="h-full w-full !rounded-full"
                          />
                          <div className="pointer-events-none absolute left-1/2 top-1/2 h-5 w-5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white/25 bg-[#121216]" />
                        </div>
                      </div>
                    </div>
                  ) : (
                    <CoverArt
                      src={currentTrack.cover_url}
                      title={currentTrack.title}
                      seed={currentTrack.id}
                      rounded="2xl"
                      className={`aspect-square w-full max-w-[min(328px,84vw,40dvh)] border border-white/[0.16] shadow-[0_28px_64px_rgba(0,0,0,0.58)] transition-transform duration-500 ${
                        isPlaying ? 'scale-[1.01]' : 'scale-100'
                      }`}
                    />
                  )}
                </div>

                {/* Controls Stack */}
                <div className="w-full max-w-[348px] shrink-0">
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <h2 className="truncate text-[22px] font-bold leading-tight tracking-tight text-[#F5F5F7]">
                        {currentTrack.title}
                      </h2>
                      <p className="mt-1 truncate text-[15px] font-medium text-white/65">
                        {currentTrack.artist || '未知歌手'}
                      </p>
                      <p className="mt-1 truncate text-[11.5px] text-white/42">{fullMetaLine}</p>
                    </div>
                    <button
                      type="button"
                      onClick={() => void toggleStarCurrent()}
                      aria-label={currentTrack.is_starred ? '取消收藏' : '收藏'}
                      className={`mt-0.5 flex h-11 w-11 shrink-0 items-center justify-center rounded-full transition ${
                        currentTrack.is_starred
                          ? 'text-[#FA2D48]'
                          : 'text-white/50 hover:bg-white/[0.1] hover:text-white'
                      }`}
                    >
                      <Heart className={`h-5 w-5 ${currentTrack.is_starred ? 'fill-current' : ''}`} />
                    </button>
                  </div>

                  {/* Waveform Progress */}
                  <div className="mt-3.5">
                    <WaveformBar
                      key={currentTrack.id}
                      waveformJSON={currentTrack.waveform_json}
                      seed={currentTrack.id}
                      progressPct={pct}
                      durationMS={durationMS}
                      currentMS={currentMS}
                      onSeekPct={(ratio) => seek(ratio * durationMS)}
                    />
                    <div className="mt-1 flex justify-between text-[11px] tabular-nums text-white/48">
                      <span>{formatTime(currentMS)}</span>
                      <span>{formatTime(durationMS)}</span>
                    </div>
                  </div>

                  {/* Large Tactile Transport Controls */}
                  <div className="mt-3 flex items-center justify-between px-1">
                    <button
                      type="button"
                      onClick={handleToggleShuffle}
                      aria-label="随机播放"
                      className={`relative flex h-11 w-11 items-center justify-center rounded-full transition ${
                        shuffle ? 'text-white' : 'text-white/48 hover:text-white/85'
                      }`}
                    >
                      <Shuffle className="h-[18px] w-[18px]" />
                      {shuffle && (
                        <span className="absolute bottom-1.5 left-1/2 h-1 w-1 -translate-x-1/2 rounded-full bg-[#FA2D48]" />
                      )}
                    </button>

                    <button
                      type="button"
                      onClick={prev}
                      aria-label="上一首"
                      className="flex h-12 w-12 items-center justify-center rounded-full text-white/88 transition hover:text-white active:scale-95"
                    >
                      <SkipBack className="h-7 w-7 fill-current" />
                    </button>

                    <button
                      type="button"
                      onClick={togglePlay}
                      aria-label={isPlaying ? '暂停' : '播放'}
                      className="flex h-[62px] w-[62px] items-center justify-center rounded-full bg-white text-[#121214] shadow-[0_12px_32px_rgba(0,0,0,0.4)] transition hover:scale-105 active:scale-95"
                    >
                      {isPlaying ? (
                        <Pause className="h-7 w-7 fill-current" />
                      ) : (
                        <Play className="ml-0.5 h-7 w-7 fill-current" />
                      )}
                    </button>

                    <button
                      type="button"
                      onClick={next}
                      aria-label="下一首"
                      className="flex h-12 w-12 items-center justify-center rounded-full text-white/88 transition hover:text-white active:scale-95"
                    >
                      <SkipForward className="h-7 w-7 fill-current" />
                    </button>

                    <button
                      type="button"
                      onClick={handleCyclePlayMode}
                      aria-label={`播放模式：${playModeLabel}`}
                      title={`播放模式：${playModeLabel}（点击切换）`}
                      className={`relative flex h-11 w-11 items-center justify-center rounded-full transition ${
                        playMode !== 'sequence' ? 'text-white' : 'text-white/48 hover:text-white/85'
                      }`}
                    >
                      {renderPlayModeIcon(playMode, 'h-[18px] w-[18px]')}
                      {playMode !== 'sequence' && (
                        <span className="absolute bottom-1.5 left-1/2 h-1 w-1 -translate-x-1/2 rounded-full bg-[#FA2D48]" />
                      )}
                    </button>
                  </div>

                  {/* Bottom Liquid Glass Action Row (Mobile Cover View) */}
                  <div className="mt-5 grid grid-cols-3 gap-2.5">
                    <button
                      type="button"
                      onClick={() => setMobileView('lyrics')}
                      className="liquid-glass-btn flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium text-white/90"
                    >
                      <MessageSquareText className="h-4 w-4" />
                      歌词
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setShowQueue((s) => !s);
                        setShowFullPopover(false);
                      }}
                      className={`flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium transition ${
                        showQueue
                          ? 'bg-white text-black'
                          : 'liquid-glass-btn text-white/90'
                      }`}
                    >
                      <ListMusic className="h-4 w-4" />
                      播放队列
                    </button>
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        setShowFullPopover((v) => !v);
                        setShowQueue(false);
                      }}
                      className={`flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium transition ${
                        showFullPopover
                          ? 'bg-white text-black'
                          : 'liquid-glass-btn text-white/90'
                      }`}
                    >
                      <SlidersHorizontal className="h-4 w-4" />
                      调音/更多
                    </button>
                  </div>
                </div>
              </div>
            ) : (
              /* Mobile Full-Bleed Borderless Lyrics View */
              <div className="flex flex-1 min-h-0 flex-col">
                {/* Compact Floating Liquid Glass Mini-Header */}
                <div className="liquid-glass-pill mx-4 mb-1 flex shrink-0 items-center gap-3 rounded-2xl p-2">
                  <button
                    type="button"
                    onClick={() => setMobileView('cover')}
                    aria-label="返回封面视图"
                    className="shrink-0 rounded-lg focus:outline-none"
                  >
                    <CoverArt
                      src={currentTrack.cover_url}
                      title={currentTrack.title}
                      seed={currentTrack.id}
                      rounded="md"
                      className="h-11 w-11 shadow-md"
                    />
                  </button>
                  <button
                    type="button"
                    onClick={() => setMobileView('cover')}
                    className="min-w-0 flex-1 text-left"
                  >
                    <div className="truncate text-[14px] font-semibold text-[#F5F5F7]">
                      {currentTrack.title}
                    </div>
                    <div className="truncate text-[12px] text-white/60">
                      {currentTrack.artist || '未知歌手'}
                    </div>
                  </button>
                  <button
                    type="button"
                    onClick={togglePlay}
                    aria-label={isPlaying ? '暂停' : '播放'}
                    className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-white text-[#121214] shadow-sm transition active:scale-95"
                  >
                    {isPlaying ? (
                      <Pause className="h-4 w-4 fill-current" />
                    ) : (
                      <Play className="ml-0.5 h-4 w-4 fill-current" />
                    )}
                  </button>
                </div>

                {/* Borderless Open-Canvas Lyrics (ZERO inline pill bar) */}
                {renderLyricsCanvas(true)}

                {/* Bottom Liquid Glass Toggle Row (Mobile Lyrics View) */}
                <div className="mx-6 mb-[calc(1rem+env(safe-area-inset-bottom))] mt-2 grid shrink-0 grid-cols-3 gap-2.5">
                  <button
                    type="button"
                    onClick={() => setMobileView('cover')}
                    className="liquid-glass-btn flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium text-white/90"
                  >
                    <Disc3 className="h-4 w-4" />
                    封面
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setShowQueue((s) => !s);
                      setShowFullPopover(false);
                    }}
                    className={`flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium transition ${
                      showQueue
                        ? 'bg-white text-black'
                        : 'liquid-glass-btn text-white/90'
                    }`}
                  >
                    <ListMusic className="h-4 w-4" />
                    播放队列
                  </button>
                  <button
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      setShowFullPopover((v) => !v);
                      setShowQueue(false);
                    }}
                    className={`flex h-11 items-center justify-center gap-1.5 rounded-full text-[13px] font-medium transition ${
                      showFullPopover
                        ? 'bg-white text-black'
                        : 'liquid-glass-btn text-white/90'
                    }`}
                  >
                    <SlidersHorizontal className="h-4 w-4" />
                    调音/更多
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Desktop (>= lg) Two-Column Open-Canvas Layout */}
          <div
            onClick={() => {
              if (showFullPopover) setShowFullPopover(false);
            }}
            className="relative z-10 mx-auto hidden w-full max-w-[1200px] flex-1 min-h-0 grid-cols-12 items-center gap-14 overflow-hidden px-10 pb-12 pt-2 lg:grid"
          >
            {/* Left Column (~42%): Cover / Vinyl, Meta, Waveform, Transport, Volume */}
            <div className="col-span-5 flex flex-col items-start">
              <div className="w-full max-w-[388px]">
                {stageVisual === 'vinyl' ? (
                  <div className="relative mx-auto aspect-square w-full max-w-[356px] p-2">
                    {/* Turntable Vinyl Disc */}
                    <div
                      className={`xm-vinyl-spin relative flex h-full w-full items-center justify-center rounded-full border border-white/[0.14] shadow-[0_32px_72px_rgba(0,0,0,0.68)] ${
                        isPlaying ? '' : 'xm-vinyl-spin-paused'
                      }`}
                      style={{
                        background:
                          'repeating-radial-gradient(circle at center, #131317 0px, #131317 3px, #202027 3.8px, #111115 7px)',
                      }}
                    >
                      <div
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-0 rounded-full opacity-35"
                        style={{
                          background:
                            'conic-gradient(from 38deg, transparent 0deg, rgba(255,255,255,0.24) 28deg, transparent 62deg, transparent 180deg, rgba(255,255,255,0.16) 210deg, transparent 248deg)',
                        }}
                      />
                      <div className="relative h-[58%] w-[58%] overflow-hidden rounded-full border-[4px] border-[#0c0c10] shadow-[0_10px_28px_rgba(0,0,0,0.65)]">
                        <CoverArt
                          src={currentTrack.cover_url}
                          title={currentTrack.title}
                          seed={currentTrack.id}
                          rounded="2xl"
                          className="h-full w-full !rounded-full"
                        />
                        <div className="pointer-events-none absolute left-1/2 top-1/2 h-6 w-6 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white/25 bg-[#121216] shadow-inner" />
                      </div>
                    </div>

                    {/* Sleek Pivoting Metallic Tonearm */}
                    <svg
                      viewBox="0 0 110 175"
                      aria-hidden="true"
                      className={`xm-tonearm pointer-events-none absolute -right-3 -top-2 h-[170px] w-[108px] drop-shadow-[0_6px_14px_rgba(0,0,0,0.6)] ${
                        isPlaying ? 'xm-tonearm-playing' : 'xm-tonearm-paused'
                      }`}
                    >
                      <circle cx="84" cy="22" r="14" fill="#23232a" stroke="rgba(255,255,255,0.28)" strokeWidth="1.5" />
                      <circle cx="84" cy="22" r="5" fill="#e5e5ea" />
                      <path
                        d="M84 22 L66 112 L42 146"
                        fill="none"
                        stroke="rgba(245,245,247,0.82)"
                        strokeWidth="4.5"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                      />
                      <rect
                        x="31"
                        y="141"
                        width="14"
                        height="22"
                        rx="3"
                        transform="rotate(34 38 152)"
                        fill="#f5f5f7"
                      />
                    </svg>
                  </div>
                ) : (
                  <CoverArt
                    src={currentTrack.cover_url}
                    title={currentTrack.title}
                    seed={currentTrack.id}
                    rounded="2xl"
                    className={`aspect-square w-full border border-white/[0.16] shadow-[0_28px_64px_rgba(0,0,0,0.58)] transition-transform duration-500 ${
                      isPlaying ? 'scale-[1.01]' : 'scale-100'
                    }`}
                  />
                )}

                <div className="mt-6 flex items-start justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <h2 className="truncate text-[26px] font-bold leading-tight tracking-tight text-[#F5F5F7]">
                      {currentTrack.title}
                    </h2>
                    <p className="mt-1 truncate text-[15px] font-medium text-white/62">
                      {currentTrack.artist || '未知歌手'}
                    </p>
                    <p className="mt-1.5 truncate text-[12px] text-white/40">{fullMetaLine}</p>
                  </div>
                  <button
                    type="button"
                    onClick={() => void toggleStarCurrent()}
                    aria-label={currentTrack.is_starred ? '取消收藏' : '收藏'}
                    className={`mt-1 flex h-11 w-11 shrink-0 items-center justify-center rounded-full transition ${
                      currentTrack.is_starred
                        ? 'text-[#FA2D48]'
                        : 'text-white/40 hover:bg-white/[0.08] hover:text-white/85'
                    }`}
                  >
                    <Heart className={`h-5 w-5 ${currentTrack.is_starred ? 'fill-current' : ''}`} />
                  </button>
                </div>

                <div className="mt-5">
                  <WaveformBar
                    key={currentTrack.id}
                    waveformJSON={currentTrack.waveform_json}
                    seed={currentTrack.id}
                    progressPct={pct}
                    durationMS={durationMS}
                    currentMS={currentMS}
                    onSeekPct={(ratio) => seek(ratio * durationMS)}
                  />
                  <div className="mt-1.5 flex justify-between text-[11px] tabular-nums text-white/45">
                    <span>{formatTime(currentMS)}</span>
                    <span>{formatTime(durationMS)}</span>
                  </div>
                </div>

                <div className="mt-5 flex items-center justify-between px-1">
                  <button
                    type="button"
                    onClick={handleToggleShuffle}
                    aria-label="随机播放"
                    className={`relative p-2 transition ${
                      shuffle ? 'text-white' : 'text-white/45 hover:text-white/85'
                    }`}
                  >
                    <Shuffle className="h-[18px] w-[18px]" />
                    {shuffle && (
                      <span className="absolute bottom-0.5 left-1/2 h-1 w-1 -translate-x-1/2 rounded-full bg-[#FA2D48]" />
                    )}
                  </button>
                  <button
                    type="button"
                    onClick={prev}
                    aria-label="上一首"
                    className="p-2 text-white/85 transition hover:text-white active:scale-95"
                  >
                    <SkipBack className="h-6 w-6 fill-current" />
                  </button>
                  <button
                    type="button"
                    onClick={togglePlay}
                    aria-label={isPlaying ? '暂停' : '播放'}
                    className="flex h-14 w-14 items-center justify-center rounded-full bg-white text-[#121214] shadow-[0_8px_28px_rgba(0,0,0,0.35)] transition hover:scale-105 active:scale-95"
                  >
                    {isPlaying ? (
                      <Pause className="h-6 w-6 fill-current" />
                    ) : (
                      <Play className="ml-0.5 h-6 w-6 fill-current" />
                    )}
                  </button>
                  <button
                    type="button"
                    onClick={next}
                    aria-label="下一首"
                    className="p-2 text-white/85 transition hover:text-white active:scale-95"
                  >
                    <SkipForward className="h-6 w-6 fill-current" />
                  </button>
                  <button
                    type="button"
                    onClick={handleCyclePlayMode}
                    aria-label={`播放模式：${playModeLabel}`}
                    title={`播放模式：${playModeLabel}（点击切换）`}
                    className={`relative p-2 transition ${
                      playMode !== 'sequence' ? 'text-white' : 'text-white/45 hover:text-white/85'
                    }`}
                  >
                    {renderPlayModeIcon(playMode, 'h-[18px] w-[18px]')}
                    {playMode !== 'sequence' && (
                      <span className="absolute bottom-0.5 left-1/2 h-1 w-1 -translate-x-1/2 rounded-full bg-[#FA2D48]" />
                    )}
                  </button>
                </div>

                {/* Desktop-Only Horizontal Volume Slider (with scroll-wheel adjust) */}
                <div
                  onWheel={handleVolumeWheel}
                  className="mt-5 hidden items-center gap-3 px-1 lg:flex"
                >
                  <button
                    type="button"
                    onClick={() => setVolume(volume > 0.01 ? 0 : 0.75)}
                    aria-label="静音切换"
                    className="text-white/50 transition hover:text-white/85"
                  >
                    <VolumeIcon className="h-4 w-4" />
                  </button>
                  <input
                    type="range"
                    aria-label="音量"
                    min={0}
                    max={1}
                    step={0.01}
                    value={volume}
                    onChange={(e) => {
                      setVolume(Number(e.target.value));
                      flashVolHud();
                    }}
                    style={{ background: volBg }}
                    className="xm-slider flex-1"
                  />
                  <span className="w-8 shrink-0 text-right text-[11px] tabular-nums text-white/45">
                    {Math.round(volume * 100)}%
                  </span>
                </div>
              </div>
            </div>

            {/* Right Column (~58%): Completely Uncluttered Borderless Floating Lyrics */}
            <div className="col-span-7 flex h-[76vh] min-h-0 flex-col">
              {renderLyricsCanvas(false)}
            </div>
          </div>
        </div>
      )}

      {/* Liquid Glass Queue Drawer (floats cleanly above fullscreen OR mini player) */}
      {showQueue && (
        <div
          className={`liquid-glass-sheet fixed z-[60] max-h-[58dvh] overflow-hidden rounded-[24px] ${
            showFull
              ? 'inset-x-3 bottom-[calc(4.75rem+env(safe-area-inset-bottom))] sm:inset-x-auto sm:right-6 sm:w-[340px]'
              : 'bottom-[calc(9.4rem+env(safe-area-inset-bottom))] right-3 w-[min(340px,calc(100vw-1.5rem))] md:bottom-[88px] md:right-5'
          }`}
        >
          <div className="space-y-2.5 border-b border-white/[0.1] px-4 py-3">
            <div className="flex items-center justify-between">
              <span className="text-[13px] font-semibold text-[#F5F5F7]">
                播放队列 <span className="font-normal text-white/45">({queue.length})</span>
              </span>
              <button
                type="button"
                onClick={() => setShowQueue(false)}
                aria-label="关闭队列"
                className="rounded-full p-1 text-white/50 transition hover:bg-white/[0.1] hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div
              role="group"
              aria-label="播放模式"
              className="grid grid-cols-5 gap-1 rounded-xl bg-white/[0.06] p-1"
            >
              {PLAY_MODE_ORDER.map((mode) => {
                const active = playMode === mode;
                return (
                  <button
                    key={mode}
                    type="button"
                    onClick={() => handleSelectPlayMode(mode)}
                    title={PLAY_MODE_LABELS[mode]}
                    className={`flex min-h-[30px] items-center justify-center rounded-lg px-1 text-[11px] font-medium transition ${
                      active
                        ? 'bg-white text-black shadow-sm'
                        : 'text-white/60 hover:bg-white/[0.08] hover:text-white'
                    }`}
                  >
                    {PLAY_MODE_SHORT_LABELS[mode]}
                  </button>
                );
              })}
            </div>
          </div>
          <div className="max-h-[calc(58dvh-96px)] space-y-0.5 overflow-y-auto p-2">
            {queue.map((t) => {
              const isCurrent = t.id === currentTrack.id;
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => playTrack(t, queue, { preserveRoam: true })}
                  className={`flex w-full items-center gap-3 rounded-xl px-2.5 py-2 text-left transition ${
                    isCurrent ? 'bg-white/[0.12]' : 'hover:bg-white/[0.06]'
                  }`}
                >
                  <CoverArt src={t.cover_url} title={t.title} seed={t.id} rounded="md" className="h-9 w-9" />
                  <div className="min-w-0 flex-1">
                    <div
                      className={`flex items-center gap-1.5 truncate text-[13px] font-medium ${
                        isCurrent ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                      }`}
                    >
                      {isCurrent && isPlaying && (
                        <span className="inline-flex h-3 shrink-0 items-end gap-[2px]" aria-hidden="true">
                          <span className="xm-eq-smooth-1 h-full w-[2px] rounded-full bg-[#FA2D48]" />
                          <span className="xm-eq-smooth-2 h-full w-[2px] rounded-full bg-[#FA2D48]" />
                          <span className="xm-eq-smooth-3 h-full w-[2px] rounded-full bg-[#FA2D48]" />
                        </span>
                      )}
                      <span className="truncate">{t.title}</span>
                    </div>
                    <div className="truncate text-[11px] text-white/48">{t.artist || '未知歌手'}</div>
                  </div>
                  <span className="shrink-0 text-[11px] tabular-nums text-white/38">
                    {formatTime(t.duration_ms)}
                  </span>
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* Collapsed Bar Liquid Glass Audio Settings Popover */}
      {showBarAudioPopover && !showFull && (
        <div className="liquid-glass-sheet fixed bottom-[calc(9.4rem+env(safe-area-inset-bottom))] right-3 z-40 w-[min(290px,calc(100vw-1.5rem))] space-y-4 rounded-[24px] p-4 md:bottom-[88px] md:right-5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-semibold text-[#F5F5F7]">音频与封面</span>
            <button
              type="button"
              onClick={() => setShowBarAudioPopover(false)}
              className="text-white/50 hover:text-white"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
          {renderAudioSection()}
          {isAdmin && (
            <div className="border-t border-white/[0.1] pt-3">
              {renderMetadataSection()}
            </div>
          )}
        </div>
      )}

      {/* Floating Liquid Glass Mini Player Bar (slides down cleanly when Home Roam card controls are in view) */}
      <footer
        aria-hidden={hideMiniBar && !showFull}
        className={`fixed bottom-[calc(4.9rem+env(safe-area-inset-bottom))] left-3 right-3 z-30 transition-[transform,opacity] duration-250 ease-out md:bottom-4 md:left-[240px] md:right-5 ${
          hideMiniBar && !showFull
            ? 'pointer-events-none translate-y-[135%] opacity-0'
            : 'translate-y-0 opacity-100'
        }`}
      >
        <div className="liquid-glass-pill relative mx-auto max-w-5xl rounded-[22px]">
          {/* Razor-thin inset progress rail with hover timestamp scrub tooltip & drag support */}
          <div className="px-6 pt-1.5">
            <div
              ref={railRef}
              role="slider"
              aria-label="播放进度"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.round(railDragRatio !== null ? railDragRatio * 100 : pct)}
              onPointerDown={(e) => {
                railDraggingRef.current = true;
                e.currentTarget.setPointerCapture(e.pointerId);
                const ratio = computeRailRatio(e.clientX);
                setRailHoverRatio(ratio);
                setRailDragRatio(ratio);
                seek(ratio * durationMS);
              }}
              onPointerMove={(e) => {
                const ratio = computeRailRatio(e.clientX);
                setRailHoverRatio(ratio);
                if (railDraggingRef.current) {
                  setRailDragRatio(ratio);
                  seek(ratio * durationMS);
                }
              }}
              onPointerUp={(e) => {
                railDraggingRef.current = false;
                setRailDragRatio(null);
                if (e.currentTarget.hasPointerCapture(e.pointerId)) {
                  e.currentTarget.releasePointerCapture(e.pointerId);
                }
              }}
              onPointerCancel={() => {
                railDraggingRef.current = false;
                setRailDragRatio(null);
              }}
              onPointerLeave={() => {
                if (!railDraggingRef.current) {
                  setRailHoverRatio(null);
                }
              }}
              className="group relative flex h-3 -mt-1 cursor-pointer items-center select-none touch-none"
            >
              {/* Floating hover timestamp scrub tooltip */}
              {railHoverRatio !== null && durationMS > 0 && (
                <div
                  aria-hidden="true"
                  className="xm-scrub-tooltip pointer-events-none absolute -top-7 z-20 -translate-x-1/2 rounded-lg px-2 py-0.5 text-[10.5px] font-medium tabular-nums text-[#F5F5F7]"
                  style={{
                    left: `${Math.max(4, Math.min(96, railHoverRatio * 100))}%`,
                  }}
                >
                  {formatTime(railHoverRatio * durationMS)}
                </div>
              )}

              <div className="relative h-[2.5px] w-full overflow-hidden rounded-full bg-white/[0.12] transition-[height] duration-150 group-hover:h-[4px]">
                {railHoverRatio !== null && (
                  <div
                    aria-hidden="true"
                    className="absolute inset-y-0 left-0 rounded-full bg-white/25"
                    style={{ width: `${railHoverRatio * 100}%` }}
                  />
                )}
                <div
                  className={`relative h-full rounded-full bg-white/95 ${
                    railDragRatio !== null || pct === 0 ? '' : 'transition-[width] duration-150'
                  }`}
                  style={{
                    width: `${railDragRatio !== null ? railDragRatio * 100 : pct}%`,
                  }}
                />
              </div>

              {/* Scrub thumb dot on hover/drag */}
              {(railHoverRatio !== null || railDragRatio !== null) && (
                <span
                  aria-hidden="true"
                  className="pointer-events-none absolute top-1/2 h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-white shadow-[0_1px_5px_rgba(0,0,0,0.6)]"
                  style={{
                    left: `${railDragRatio !== null ? railDragRatio * 100 : pct}%`,
                  }}
                />
              )}
            </div>
          </div>

          <div className="flex h-16 items-center justify-between gap-2 px-2.5 sm:h-[60px] sm:gap-3 sm:px-4">
            {/* Left: Cover + Title/Artist + Star */}
            <div className="flex min-w-0 flex-1 items-center gap-2.5 sm:gap-3">
              <button
                type="button"
                onClick={() => setShowFull(true)}
                aria-label="展开全屏播放页"
                className="flex min-h-[44px] min-w-[44px] shrink-0 items-center justify-center rounded-md focus:outline-none sm:min-h-0 sm:min-w-0"
              >
                <CoverArt
                  src={currentTrack.cover_url}
                  title={currentTrack.title}
                  seed={currentTrack.id}
                  rounded="md"
                  className="h-10 w-10 shadow-md"
                />
              </button>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => setShowFull(true)}
                    className="min-w-0 truncate text-left text-[13.5px] font-medium text-[#F5F5F7] transition hover:text-white"
                  >
                    {currentTrack.title}
                  </button>
                  <button
                    type="button"
                    onClick={() => void toggleStarCurrent()}
                    aria-label={currentTrack.is_starred ? '取消收藏' : '收藏'}
                    className={`hidden shrink-0 transition sm:inline-flex ${
                      currentTrack.is_starred
                        ? 'text-[#FA2D48]'
                        : 'text-white/38 hover:text-white/85'
                    }`}
                  >
                    <Heart className={`h-3.5 w-3.5 ${currentTrack.is_starred ? 'fill-current' : ''}`} />
                  </button>
                </div>
                <div className="truncate text-[11.5px] text-white/52">
                  {currentTrack.artist || '未知歌手'}
                  {currentTrack.is_virtual_slice && (
                    <span className="hidden text-white/35 sm:inline">
                      {' · '}
                      {formatTime(currentTrack.start_ms)}–{formatTime(currentTrack.end_ms)}
                    </span>
                  )}
                </div>
              </div>
            </div>

            {/* Center: Transport Controls */}
            <div className="flex shrink-0 items-center gap-0.5 sm:gap-3.5">
              <span className="hidden text-[11px] tabular-nums text-white/40 lg:inline">
                {formatTime(currentMS)}
              </span>
              <button
                type="button"
                onClick={handleToggleShuffle}
                aria-label="随机播放"
                title={shuffle ? '关闭随机播放' : '随机播放'}
                className={`hidden transition sm:block ${
                  shuffle ? 'text-[#FA2D48]' : 'text-white/48 hover:text-white/85'
                }`}
              >
                <Shuffle className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={prev}
                aria-label="上一首"
                className="flex h-11 w-11 items-center justify-center rounded-full text-white/85 transition hover:text-white active:scale-95 sm:h-auto sm:w-auto"
              >
                <SkipBack className="h-[18px] w-[18px] fill-current" />
              </button>
              <button
                type="button"
                onClick={togglePlay}
                aria-label={isPlaying ? '暂停' : '播放'}
                className="flex h-11 w-11 items-center justify-center rounded-full bg-white text-[#121214] shadow-sm transition hover:scale-105 active:scale-95 sm:h-9 sm:w-9"
              >
                {isPlaying ? (
                  <Pause className="h-4 w-4 fill-current" />
                ) : (
                  <Play className="ml-0.5 h-4 w-4 fill-current" />
                )}
              </button>
              <button
                type="button"
                onClick={next}
                aria-label="下一首"
                className="flex h-11 w-11 items-center justify-center rounded-full text-white/85 transition hover:text-white active:scale-95 sm:h-auto sm:w-auto"
              >
                <SkipForward className="h-[18px] w-[18px] fill-current" />
              </button>
              <button
                type="button"
                onClick={handleCyclePlayMode}
                aria-label={`播放模式：${playModeLabel}`}
                title={`播放模式：${playModeLabel}（点击切换）`}
                className={`hidden transition sm:block ${
                  playMode !== 'sequence' ? 'text-[#FA2D48]' : 'text-white/48 hover:text-white/85'
                }`}
              >
                {renderPlayModeIcon(playMode, 'h-3.5 w-3.5')}
              </button>
              <span className="hidden text-[11px] tabular-nums text-white/40 lg:inline">
                {formatTime(durationMS)}
              </span>
            </div>

            {/* Right: Desktop Overlays, Audio Popover, Volume (wheel), Queue, Cast, Expand */}
            <div className="hidden flex-1 items-center justify-end gap-1.5 sm:flex">
              {isDesktop && (
                <>
                  <button
                    type="button"
                    onClick={() => void toggleDesktopLyrics()}
                    aria-pressed={desktopOverlay.lyrics_visible}
                    aria-label={desktopOverlay.lyrics_visible ? '关闭桌面歌词' : '开启桌面歌词'}
                    title={
                      desktopOverlay.lyrics_visible
                        ? desktopOverlay.lyrics_locked
                          ? '桌面歌词已锁定 · 点击关闭'
                          : '关闭桌面歌词 (Ctrl+Alt+L)'
                        : '开启桌面歌词 (Ctrl+Alt+L)'
                    }
                    className={`flex h-7 items-center gap-0.5 rounded-full px-2 text-[12px] font-semibold transition active:scale-95 ${
                      desktopOverlay.lyrics_visible
                        ? 'xm-overlay-active'
                        : 'text-white/55 hover:bg-white/[0.09] hover:text-white'
                    }`}
                  >
                    <span className="leading-none">词</span>
                    {desktopOverlay.lyrics_visible && desktopOverlay.lyrics_locked && (
                      <Lock className="h-2.5 w-2.5" />
                    )}
                  </button>

                  <button
                    type="button"
                    onClick={() => void toggleMiniPlayer()}
                    aria-pressed={desktopOverlay.mini_visible}
                    aria-label={desktopOverlay.mini_visible ? '关闭迷你播放器' : '开启迷你播放器'}
                    title={
                      desktopOverlay.mini_visible
                        ? '关闭迷你播放器 (Ctrl+Alt+M)'
                        : '开启迷你播放器 (Ctrl+Alt+M)'
                    }
                    className={`rounded-full p-1.5 transition active:scale-95 ${
                      desktopOverlay.mini_visible
                        ? 'xm-overlay-active'
                        : 'text-white/55 hover:bg-white/[0.09] hover:text-white'
                    }`}
                  >
                    <PictureInPicture2 className="h-4 w-4" />
                  </button>
                </>
              )}

              <button
                type="button"
                onClick={() => {
                  setShowBarAudioPopover((s) => !s);
                  setShowQueue(false);
                }}
                aria-label="音频设置"
                title="音频与封面设置"
                className={`rounded-full p-1.5 transition ${
                  showBarAudioPopover
                    ? 'bg-white/[0.16] text-white'
                    : 'text-white/50 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                <SlidersHorizontal className="h-4 w-4" />
              </button>

              <div
                onWheel={handleVolumeWheel}
                title="滚动鼠标滚轮调节音量"
                className="relative hidden items-center gap-1.5 md:flex"
              >
                {volHudVisible && (
                  <div
                    aria-hidden="true"
                    className="xm-scrub-tooltip pointer-events-none absolute -top-8 left-1/2 z-20 -translate-x-1/2 rounded-lg px-2 py-0.5 text-[10.5px] font-medium tabular-nums text-[#F5F5F7]"
                  >
                    {Math.round(volume * 100)}%
                  </div>
                )}
                <button
                  type="button"
                  onClick={() => {
                    setVolume(volume > 0.01 ? 0 : 0.75);
                    flashVolHud();
                  }}
                  aria-label="静音切换"
                  className="text-white/50 transition hover:text-white"
                >
                  <VolumeIcon className="h-4 w-4" />
                </button>
                <input
                  type="range"
                  aria-label="音量"
                  min={0}
                  max={1}
                  step={0.01}
                  value={volume}
                  onChange={(e) => {
                    setVolume(Number(e.target.value));
                    flashVolHud();
                  }}
                  style={{ background: volBg }}
                  className="xm-slider w-20"
                />
              </div>

              <button
                type="button"
                onClick={() => {
                  setShowQueue((s) => !s);
                  setShowBarAudioPopover(false);
                }}
                aria-label="播放队列"
                title="播放队列"
                className={`rounded-full p-1.5 transition ${
                  showQueue
                    ? 'bg-white/[0.16] text-white'
                    : 'text-white/50 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                <ListMusic className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={() => {
                  setShowCastSheet(true);
                  setShowBarAudioPopover(false);
                  setShowQueue(false);
                }}
                aria-label="投放到音箱"
                title="投放到音箱 / 电视"
                className={`rounded-full p-1.5 transition ${
                  castActive
                    ? 'bg-[#FA2D48]/20 text-[#FA2D48]'
                    : 'text-white/50 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                <Cast className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={() => setShowFull(true)}
                aria-label="展开歌词与播放页"
                title="展开歌词与播放页"
                className="rounded-full p-1.5 text-white/50 transition hover:bg-white/[0.09] hover:text-white"
              >
                <Maximize2 className="h-4 w-4" />
              </button>
            </div>
          </div>
        </div>
      </footer>

      <CastSheet
        open={showCastSheet}
        onClose={() => setShowCastSheet(false)}
        currentTrack={currentTrack}
        queue={queue}
        onPauseLocal={() => {
          if (isPlaying) togglePlay();
        }}
        onStatusChange={(st) => setCastActive(Boolean(st.active))}
        onSyncCastTrack={syncFromCast}
        onResumeLocalFromCast={resumeFromCast}
      />
    </>
  );
};
