import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronUp,
  FileText,
  Heart,
  ListMusic,
  Maximize2,
  Pause,
  Pin,
  PinOff,
  Play,
  SkipBack,
  SkipForward,
  X,
} from 'lucide-react';
import { formatTime } from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { extractCoverPalette, getTrackAmbientPalette } from '../utils/ambientColor';
import {
  DEFAULT_OVERLAY_STATE,
  DesktopLyricLine,
  DesktopOverlayState,
  DesktopPlaybackState,
  DesktopQueueItem,
  EMPTY_PLAYBACK_STATE,
  desktopBridge,
  isMyGoDesktop,
  normalizeOverlayState,
} from '../utils/desktopBridge';
import { findActiveLyricState } from '../utils/lrcParser';

const DRAG_REGION_STYLE = { '--app-region': 'drag' } as React.CSSProperties;
const NO_DRAG_REGION_STYLE = { '--app-region': 'no-drag' } as React.CSSProperties;

type DrawerTab = 'lyrics' | 'queue';

const DEMO_QUEUE: DesktopQueueItem[] = [
  { id: 'demo-1', title: '晴天', artist: '周杰伦', cover_url: '', duration_ms: 269000 },
  { id: 'demo-2', title: '富士山下', artist: '陈奕迅', cover_url: '', duration_ms: 259000 },
  { id: 'demo-3', title: 'Lemon', artist: '米津玄師', cover_url: '', duration_ms: 255000 },
  { id: 'demo-4', title: '七里香', artist: '周杰伦', cover_url: '', duration_ms: 299000 },
  { id: 'demo-5', title: '夜曲', artist: '周杰伦', cover_url: '', duration_ms: 226000 },
  { id: 'demo-6', title: '红豆', artist: '王菲', cover_url: '', duration_ms: 259000 },
];

const DEMO_LYRICS: DesktopLyricLine[] = [
  { time_ms: 12000, text: '故事的小黄花 从出生那年就飘着', trans: 'The little yellow flower has drifted since that year' },
  { time_ms: 19500, text: '童年的荡秋千 随记忆一直晃到现在', trans: 'The childhood swing keeps swaying till today' },
  { time_ms: 27000, text: '吹着前奏望着天空 我想起花瓣试着掉落', trans: 'Looking up at the sky as petals softly fall' },
  { time_ms: 34500, text: '为你翘课的那一天 花落的那一天', trans: 'The day I skipped class for you, the day petals fell' },
  { time_ms: 42000, text: '从前从前 有个人爱你很久', trans: 'Once upon a time, someone loved you for so long' },
  { time_ms: 49500, text: '但偏偏 风渐渐 把距离吹得好远', trans: 'Yet the wind softly blew the distance far apart' },
  { time_ms: 57000, text: '好不容易 又能再多爱一天', trans: 'Finally able to love you for one more day' },
  { time_ms: 64500, text: '但故事的最后 你好像还是说了拜拜', trans: 'Yet at the end of the story, you still said goodbye' },
];

function buildDemoPlaybackState(): DesktopPlaybackState {
  const activeIdx = 4;
  return {
    ...EMPTY_PLAYBACK_STATE,
    track_id: DEMO_QUEUE[0].id,
    title: DEMO_QUEUE[0].title,
    artist: DEMO_QUEUE[0].artist,
    album: '叶惠美',
    cover_url: '',
    is_playing: true,
    current_ms: 46200,
    duration_ms: DEMO_QUEUE[0].duration_ms,
    volume: 0.82,
    play_mode: 'list_loop',
    is_starred: true,
    current_line: DEMO_LYRICS[activeIdx].text,
    current_trans: DEMO_LYRICS[activeIdx].trans,
    next_line: DEMO_LYRICS[activeIdx + 1].text,
    line_progress: 0.56,
    active_line_index: activeIdx,
    lyrics: DEMO_LYRICS,
    queue: DEMO_QUEUE,
    queue_index: 0,
    updated_at: Date.now(),
  };
}

function clamp(v: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, v));
}

function normalizePlaybackState(
  raw?: Partial<DesktopPlaybackState> | null,
): DesktopPlaybackState {
  if (!raw || typeof raw !== 'object') return EMPTY_PLAYBACK_STATE;
  return {
    ...EMPTY_PLAYBACK_STATE,
    ...raw,
    track_id: typeof raw.track_id === 'string' ? raw.track_id : '',
    title: typeof raw.title === 'string' ? raw.title : '',
    artist: typeof raw.artist === 'string' ? raw.artist : '',
    album: typeof raw.album === 'string' ? raw.album : '',
    cover_url: typeof raw.cover_url === 'string' ? raw.cover_url : '',
    is_playing: Boolean(raw.is_playing),
    current_ms:
      typeof raw.current_ms === 'number' && Number.isFinite(raw.current_ms)
        ? raw.current_ms
        : 0,
    duration_ms:
      typeof raw.duration_ms === 'number' && Number.isFinite(raw.duration_ms)
        ? raw.duration_ms
        : 0,
    volume:
      typeof raw.volume === 'number' && Number.isFinite(raw.volume) ? raw.volume : 0.85,
    play_mode: typeof raw.play_mode === 'string' ? raw.play_mode : 'roam',
    is_starred: Boolean(raw.is_starred),
    current_line: typeof raw.current_line === 'string' ? raw.current_line : '',
    current_trans: typeof raw.current_trans === 'string' ? raw.current_trans : '',
    next_line: typeof raw.next_line === 'string' ? raw.next_line : '',
    line_progress:
      typeof raw.line_progress === 'number' && Number.isFinite(raw.line_progress)
        ? clamp(raw.line_progress, 0, 1)
        : 0,
    active_line_index:
      typeof raw.active_line_index === 'number' && Number.isFinite(raw.active_line_index)
        ? raw.active_line_index
        : -1,
    lyrics: Array.isArray(raw.lyrics) ? raw.lyrics : [],
    queue: Array.isArray(raw.queue) ? raw.queue : [],
    queue_index:
      typeof raw.queue_index === 'number' && Number.isFinite(raw.queue_index)
        ? raw.queue_index
        : -1,
    updated_at:
      typeof raw.updated_at === 'number' && Number.isFinite(raw.updated_at)
        ? raw.updated_at
        : 0,
  };
}

const MINI_STYLES = `
html, body, #root {
  background: transparent !important;
  background-color: transparent !important;
  overflow: hidden !important;
  margin: 0 !important;
  padding: 0 !important;
}
@keyframes xm-mini-fade {
  0% {
    opacity: 0.25;
    transform: translateY(3px);
  }
  100% {
    opacity: 1;
    transform: translateY(0);
  }
}
.xm-mini-lyric-fade {
  animation: xm-mini-fade 220ms cubic-bezier(0.22, 1, 0.36, 1) both;
}
@keyframes xm-mini-drawer-in {
  0% {
    opacity: 0;
    transform: translateY(-4px);
  }
  100% {
    opacity: 1;
    transform: translateY(0);
  }
}
.xm-mini-drawer-in {
  animation: xm-mini-drawer-in 200ms cubic-bezier(0.22, 1, 0.36, 1) both;
}
`;

export function MiniPlayerWindow(): React.JSX.Element {
  const query = useMemo(() => new URLSearchParams(window.location.search), []);
  const isDemo = query.get('demo') === '1';
  const initialExpanded = query.get('expanded') === '1';
  const initialTab: DrawerTab = query.get('tab') === 'queue' ? 'queue' : 'lyrics';

  const [playback, setPlayback] = useState<DesktopPlaybackState>(() =>
    isDemo ? buildDemoPlaybackState() : EMPTY_PLAYBACK_STATE,
  );
  const [overlay, setOverlay] = useState<DesktopOverlayState>(() => ({
    ...DEFAULT_OVERLAY_STATE,
    mini_visible: true,
    mini_expanded: initialExpanded,
    mini_always_on_top: true,
    lyrics_visible: isDemo,
  }));
  const [activeTab, setActiveTab] = useState<DrawerTab>(initialTab);

  // Ambient palette derived from cover / track
  const trackSeed = playback.track_id || playback.title || 'xmusic-mini';
  const [ambient, setAmbient] = useState<[string, string, string]>(() =>
    getTrackAmbientPalette(trackSeed),
  );

  // Smooth progress & scrub state
  const [displayMs, setDisplayMs] = useState<number>(() => playback.current_ms);
  const [draggingMs, setDraggingMs] = useState<number | null>(null);
  const [scrubHoverRatio, setScrubHoverRatio] = useState<number | null>(null);
  const scrubRef = useRef<HTMLDivElement | null>(null);
  const playbackAnchorRef = useRef({
    baseMs: playback.current_ms,
    receivedAt: performance.now(),
    durationMs: playback.duration_ms,
  });

  // Auto-scroll lyrics ref + manual-scroll cooldown
  const lyricsContainerRef = useRef<HTMLDivElement | null>(null);
  const activeLyricItemRef = useRef<HTMLButtonElement | null>(null);
  const manualScrollUntilRef = useRef<number>(0);

  // Guarantee 100% transparent, scrollbar-free outer viewport
  useLayoutEffect(() => {
    document.title = 'XMusic 迷你播放器';
    document.documentElement.style.background = 'transparent';
    document.documentElement.style.backgroundColor = 'transparent';
    document.documentElement.style.overflow = 'hidden';
    document.body.classList.remove('bg-[#0D0D0F]');
    document.body.style.background = 'transparent';
    document.body.style.backgroundColor = 'transparent';
    document.body.style.overflow = 'hidden';
    document.body.style.margin = '0';
    const root = document.getElementById('root');
    if (root) {
      root.style.background = 'transparent';
      root.style.backgroundColor = 'transparent';
    }
  }, []);

  // Hydrate initial desktop info/state and subscribe to IPC updates
  useEffect(() => {
    let active = true;

    const hydrate = async () => {
      if (!isMyGoDesktop()) return;
      const [info, initialState] = await Promise.all([
        desktopBridge.getInfo(),
        desktopBridge.getState(),
      ]);
      if (!active) return;
      setOverlay(normalizeOverlayState(info));
      if (
        initialState &&
        (initialState.track_id ||
          initialState.title ||
          (Array.isArray(initialState.queue) && initialState.queue.length > 0))
      ) {
        setPlayback(normalizePlaybackState(initialState));
      }
    };

    void hydrate();

    const offState = desktopBridge.onState((nextState) => {
      if (!active || !nextState) return;
      setPlayback(normalizePlaybackState(nextState));
    });

    const offOverlay = desktopBridge.onOverlayState((nextOverlay) => {
      if (!active || !nextOverlay) return;
      setOverlay(normalizeOverlayState(nextOverlay));
    });

    return () => {
      active = false;
      offState();
      offOverlay();
    };
  }, []);

  // Extract dynamic ambient color palette whenever cover or track changes
  useEffect(() => {
    let cancelled = false;
    setAmbient(getTrackAmbientPalette(trackSeed));
    if (!playback.cover_url) return;
    void extractCoverPalette(playback.cover_url, trackSeed).then((palette) => {
      if (!cancelled) setAmbient(palette);
    });
    return () => {
      cancelled = true;
    };
  }, [playback.cover_url, trackSeed]);

  // Anchor smooth progress timer when playback state updates
  useEffect(() => {
    playbackAnchorRef.current = {
      baseMs: playback.current_ms,
      receivedAt: performance.now(),
      durationMs: playback.duration_ms,
    };
    setDisplayMs(playback.current_ms);
  }, [playback.current_ms, playback.duration_ms, playback.track_id, playback.updated_at]);

  // Smooth progress advance ONLY while playing, visible, and not dragging
  useEffect(() => {
    if (!playback.is_playing || draggingMs !== null || playback.duration_ms <= 0) {
      return;
    }

    let rafId = 0;
    let running = false;
    let lastEmit = 0;

    const tick = (now: number) => {
      if (!running) return;
      if (now - lastEmit >= 80) {
        lastEmit = now;
        const anchor = playbackAnchorRef.current;
        const elapsed = Math.max(0, now - anchor.receivedAt);
        const next = Math.min(anchor.durationMs, anchor.baseMs + elapsed);
        setDisplayMs(next);
      }
      rafId = window.requestAnimationFrame(tick);
    };

    const start = () => {
      if (running || document.hidden) return;
      running = true;
      rafId = window.requestAnimationFrame(tick);
    };

    const stop = () => {
      running = false;
      if (rafId) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      }
    };

    const onVisibility = () => {
      if (document.hidden) stop();
      else start();
    };

    document.addEventListener('visibilitychange', onVisibility);
    start();

    return () => {
      document.removeEventListener('visibilitychange', onVisibility);
      stop();
    };
  }, [playback.is_playing, playback.duration_ms, draggingMs]);

  const effectiveMs = draggingMs !== null ? draggingMs : displayMs;
  const durationMs = Math.max(0, playback.duration_ms || 0);
  const progressRatio = durationMs > 0 ? clamp(effectiveMs / durationMs, 0, 1) : 0;

  // Derive active lyric line + index (with parser fallback)
  const resolvedLyric = useMemo(() => {
    if (playback.lyrics.length > 0 && (draggingMs !== null || !playback.current_line)) {
      const snap = findActiveLyricState(playback.lyrics, effectiveMs, durationMs);
      return {
        activeIndex: snap.active_line_index,
        line: snap.current_line || playback.current_line || '',
      };
    }
    return {
      activeIndex: playback.active_line_index,
      line: playback.current_line || '',
    };
  }, [playback.lyrics, playback.current_line, playback.active_line_index, effectiveMs, durationMs, draggingMs]);

  // Auto-scroll active lyric line into center inside expanded drawer
  useEffect(() => {
    if (!overlay.mini_expanded || activeTab !== 'lyrics') return;
    if (Date.now() < manualScrollUntilRef.current) return;
    const container = lyricsContainerRef.current;
    const item = activeLyricItemRef.current;
    if (!container || !item) return;

    const targetTop =
      item.offsetTop - container.clientHeight / 2 + item.clientHeight / 2;
    container.scrollTo({
      top: Math.max(0, targetTop),
      behavior: 'smooth',
    });
  }, [overlay.mini_expanded, activeTab, resolvedLyric.activeIndex]);

  // Interactive scrub bar handlers (click + pointer-capture drag)
  const computeMsFromClientX = useCallback(
    (clientX: number): number => {
      const el = scrubRef.current;
      if (!el || durationMs <= 0) return 0;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0) return 0;
      const ratio = clamp((clientX - rect.left) / rect.width, 0, 1);
      return Math.round(ratio * durationMs);
    },
    [durationMs],
  );

  const commitSeek = useCallback(
    (targetMs: number) => {
      const clampedMs = clamp(Math.round(targetMs), 0, durationMs || targetMs);
      setDisplayMs(clampedMs);
      playbackAnchorRef.current = {
        baseMs: clampedMs,
        receivedAt: performance.now(),
        durationMs,
      };
      if (isDemo && !isMyGoDesktop()) {
        setPlayback((prev) => {
          const snap = findActiveLyricState(prev.lyrics, clampedMs, prev.duration_ms);
          return {
            ...prev,
            current_ms: clampedMs,
            active_line_index: snap.active_line_index,
            current_line: snap.current_line,
            current_trans: snap.current_trans,
            next_line: snap.next_line,
            line_progress: snap.line_progress,
            updated_at: Date.now(),
          };
        });
        return;
      }
      void desktopBridge.sendCommand({ action: 'seek', value: clampedMs });
    },
    [durationMs, isDemo],
  );

  const handleScrubPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (durationMs <= 0) return;
    e.preventDefault();
    e.stopPropagation();
    e.currentTarget.setPointerCapture(e.pointerId);
    setDraggingMs(computeMsFromClientX(e.clientX));
  };

  const handleScrubPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const el = scrubRef.current;
    if (el) {
      const rect = el.getBoundingClientRect();
      if (rect.width > 0) {
        setScrubHoverRatio(clamp((e.clientX - rect.left) / rect.width, 0, 1));
      }
    }
    if (draggingMs !== null) {
      setDraggingMs(computeMsFromClientX(e.clientX));
    }
  };

  const handleScrubPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    if (draggingMs === null) return;
    const finalMs = computeMsFromClientX(e.clientX);
    setDraggingMs(null);
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    commitSeek(finalMs);
  };

  // Control actions (work both via MyGo IPC and locally in ?demo=1 browser preview)
  const handleTogglePlay = () => {
    if (isDemo && !isMyGoDesktop()) {
      setPlayback((prev) => ({
        ...prev,
        is_playing: !prev.is_playing,
        current_ms: displayMs,
        updated_at: Date.now(),
      }));
      return;
    }
    void desktopBridge.sendCommand({ action: 'toggle' });
  };

  const handlePrev = () => {
    if (isDemo && !isMyGoDesktop()) {
      setPlayback((prev) => {
        if (!prev.queue.length) return prev;
        const nextIdx = (prev.queue_index - 1 + prev.queue.length) % prev.queue.length;
        const t = prev.queue[nextIdx];
        return {
          ...prev,
          track_id: t.id,
          title: t.title,
          artist: t.artist,
          duration_ms: t.duration_ms,
          current_ms: 0,
          queue_index: nextIdx,
          updated_at: Date.now(),
        };
      });
      return;
    }
    void desktopBridge.sendCommand({ action: 'prev' });
  };

  const handleNext = () => {
    if (isDemo && !isMyGoDesktop()) {
      setPlayback((prev) => {
        if (!prev.queue.length) return prev;
        const nextIdx = (prev.queue_index + 1) % prev.queue.length;
        const t = prev.queue[nextIdx];
        return {
          ...prev,
          track_id: t.id,
          title: t.title,
          artist: t.artist,
          duration_ms: t.duration_ms,
          current_ms: 0,
          queue_index: nextIdx,
          updated_at: Date.now(),
        };
      });
      return;
    }
    void desktopBridge.sendCommand({ action: 'next' });
  };

  const handleToggleStar = () => {
    if (isDemo && !isMyGoDesktop()) {
      setPlayback((prev) => ({ ...prev, is_starred: !prev.is_starred }));
      return;
    }
    void desktopBridge.sendCommand({ action: 'toggle_star' });
  };

  const handleTogglePin = () => {
    const next = !overlay.mini_always_on_top;
    setOverlay((prev) => ({ ...prev, mini_always_on_top: next }));
    void desktopBridge.setMiniAlwaysOnTop(next);
  };

  const handleToggleLyrics = () => {
    setOverlay((prev) => ({ ...prev, lyrics_visible: !prev.lyrics_visible }));
    void desktopBridge.toggleDesktopLyrics();
  };

  const handleToggleExpanded = () => {
    const next = !overlay.mini_expanded;
    setOverlay((prev) => ({ ...prev, mini_expanded: next }));
    void desktopBridge.setMiniExpanded(next);
  };

  const handlePlayQueueIndex = (index: number) => {
    if (isDemo && !isMyGoDesktop()) {
      const target = playback.queue[index];
      if (!target) return;
      setPlayback((prev) => ({
        ...prev,
        track_id: target.id,
        title: target.title,
        artist: target.artist,
        duration_ms: target.duration_ms,
        current_ms: 14000,
        queue_index: index,
        is_playing: true,
        updated_at: Date.now(),
      }));
      return;
    }
    void desktopBridge.sendCommand({ action: 'play_index', value: index });
  };

  const expanded = overlay.mini_expanded;
  const hasTrack = Boolean(playback.title || playback.track_id);
  const lyricPreview =
    resolvedLyric.line ||
    (hasTrack ? playback.album || '正在播放 · 点击封面返回主窗口' : '打开主窗口开始聆听');

  return (
    <div className="w-screen h-screen bg-transparent overflow-hidden select-none flex items-center justify-center">
      <style>{MINI_STYLES}</style>

      {/* Floating Rounded Glass Card (360x112 compact / 360x360 expanded) */}
      <div
        className={`group/mini relative w-[360px] max-w-full ${
          expanded ? 'h-[360px]' : 'h-[112px]'
        } max-h-full flex flex-col bg-[#121216]/94 border border-white/[0.12] rounded-2xl overflow-hidden text-[#f5f5f7] shadow-[inset_0_1px_0_rgba(255,255,255,0.14),0_16px_40px_rgba(0,0,0,0.58)] transition-[height] duration-200 ease-out`}
      >
        {/* Dynamic subtle ambient color glow derived from cover / track */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 transition-opacity duration-500"
          style={{
            backgroundImage: `radial-gradient(ellipse 68% 92% at 14% 22%, ${ambient[0]}58 0%, transparent 72%), radial-gradient(ellipse 56% 80% at 88% 82%, ${ambient[1]}3d 0%, transparent 70%)`,
          }}
        />
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-white/25 to-transparent"
        />

        {/* Compact Bar (360x112) */}
        <div
          className="relative z-10 shrink-0 h-[112px] flex flex-col justify-between"
          style={DRAG_REGION_STYLE}
        >
          <div className="flex-1 flex items-center gap-3 px-3 pt-2.5 pb-1.5 min-h-0">
            {/* Left: 68x68 rounded album cover — click restores & focuses Main Window */}
            <button
              type="button"
              title="返回主窗口"
              onClick={() => void desktopBridge.showMain()}
              style={NO_DRAG_REGION_STYLE}
              className="group/cover relative shrink-0 w-[68px] h-[68px] rounded-xl overflow-hidden ring-1 ring-white/15 shadow-[0_8px_20px_rgba(0,0,0,0.48)] focus:outline-none active:scale-[0.97] transition-transform"
            >
              <CoverArt
                src={playback.cover_url}
                title={playback.title || 'XMusic'}
                seed={trackSeed}
                rounded="xl"
                className="w-full h-full"
              />

              {/* Subtle playing equalizer badge */}
              {playback.is_playing && (
                <div
                  aria-hidden="true"
                  className="absolute right-1.5 bottom-1.5 px-1.5 py-1 rounded-full bg-black/65 border border-white/15 flex items-end gap-[2px] h-4"
                >
                  <span
                    className="xm-eq-bar w-[2px] h-2 rounded-full bg-[#fa2d48]"
                    style={{ animationDelay: '0ms' }}
                  />
                  <span
                    className="xm-eq-bar w-[2px] h-2.5 rounded-full bg-[#ff6b8b]"
                    style={{ animationDelay: '240ms' }}
                  />
                  <span
                    className="xm-eq-bar w-[2px] h-1.5 rounded-full bg-[#fa2d48]"
                    style={{ animationDelay: '480ms' }}
                  />
                </div>
              )}

              {/* Hover restore hint */}
              <div className="absolute inset-0 bg-black/48 opacity-0 group-hover/cover:opacity-100 transition-opacity flex items-center justify-center">
                <Maximize2 className="w-4 h-4 text-white drop-shadow" />
              </div>
            </button>

            {/* Right: Metadata + Utility icons + Synced lyric preview + Transport controls */}
            <div className="flex-1 min-w-0 h-[86px] flex flex-col justify-between">
              {/* Row 1: Track title + Top-right utility icons */}
              <div className="flex items-center gap-1.5 min-w-0 h-[20px]">
                <div className="flex-1 min-w-0 text-[13.5px] font-semibold tracking-tight text-white truncate leading-tight">
                  {playback.title || 'XMusic 迷你播放器'}
                </div>

                {/* Top-right utility icons */}
                <div
                  className="shrink-0 flex items-center gap-0.5 opacity-70 group-hover/mini:opacity-100 transition-opacity"
                  style={NO_DRAG_REGION_STYLE}
                >
                  <button
                    type="button"
                    title={overlay.mini_always_on_top ? '取消窗口置顶' : '窗口置顶'}
                    onClick={handleTogglePin}
                    className={`w-5 h-5 rounded-md flex items-center justify-center transition ${
                      overlay.mini_always_on_top
                        ? 'text-[#ff6b8b] bg-[#fa2d48]/16 hover:bg-[#fa2d48]/24'
                        : 'text-white/55 hover:text-white hover:bg-white/10'
                    }`}
                  >
                    {overlay.mini_always_on_top ? (
                      <Pin className="w-3 h-3" />
                    ) : (
                      <PinOff className="w-3 h-3" />
                    )}
                  </button>

                  <button
                    type="button"
                    title={overlay.lyrics_visible ? '关闭桌面歌词' : '打开桌面歌词'}
                    onClick={handleToggleLyrics}
                    className={`w-5 h-5 rounded-md flex items-center justify-center text-[10.5px] font-semibold leading-none transition ${
                      overlay.lyrics_visible
                        ? 'text-[#ff6b8b] bg-[#fa2d48]/18 ring-1 ring-[#fa2d48]/35'
                        : 'text-white/60 hover:text-white hover:bg-white/10'
                    }`}
                  >
                    词
                  </button>

                  <button
                    type="button"
                    title={expanded ? '收起歌词与队列' : '展开歌词与队列'}
                    onClick={handleToggleExpanded}
                    className={`w-5 h-5 rounded-md flex items-center justify-center transition ${
                      expanded
                        ? 'text-white bg-white/14'
                        : 'text-white/60 hover:text-white hover:bg-white/10'
                    }`}
                  >
                    {expanded ? (
                      <ChevronUp className="w-3.5 h-3.5" />
                    ) : (
                      <ChevronDown className="w-3.5 h-3.5" />
                    )}
                  </button>

                  <button
                    type="button"
                    title="还原主窗口"
                    onClick={() => void desktopBridge.showMain()}
                    className="w-5 h-5 rounded-md flex items-center justify-center text-white/60 hover:text-white hover:bg-white/10 transition"
                  >
                    <Maximize2 className="w-3 h-3" />
                  </button>

                  <button
                    type="button"
                    title="关闭迷你播放器"
                    onClick={() => void desktopBridge.hideMiniPlayer()}
                    className="w-5 h-5 rounded-md flex items-center justify-center text-white/60 hover:text-rose-300 hover:bg-rose-500/20 transition"
                  >
                    <X className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>

              {/* Row 2: Artist + compact elapsed/duration */}
              <div className="flex items-center justify-between gap-2 min-w-0 h-[15px]">
                <span className="text-[11px] text-white/55 truncate leading-none">
                  {playback.artist || '等待播放'}
                </span>
                {durationMs > 0 && (
                  <span className="shrink-0 tabular-nums text-[10px] text-white/38 leading-none">
                    {formatTime(effectiveMs)} / {formatTime(durationMs)}
                  </span>
                )}
              </div>

              {/* Row 3: Live synced single-line lyric preview */}
              <div className="h-[17px] min-w-0 flex items-center overflow-hidden">
                <p
                  key={lyricPreview}
                  className={`xm-mini-lyric-fade text-[11.5px] font-medium truncate leading-none ${
                    resolvedLyric.line ? 'text-[#ffa3b5]/92' : 'text-white/42'
                  }`}
                >
                  {lyricPreview}
                </p>
              </div>

              {/* Row 4: Heart + Prev / Play-Pause / Next */}
              <div
                className="flex items-center justify-between h-[28px] pt-0.5"
                style={NO_DRAG_REGION_STYLE}
              >
                <button
                  type="button"
                  title={playback.is_starred ? '取消收藏' : '收藏'}
                  onClick={handleToggleStar}
                  className={`w-6 h-6 rounded-full flex items-center justify-center active:scale-90 transition ${
                    playback.is_starred
                      ? 'text-[#fa2d48] hover:bg-[#fa2d48]/14'
                      : 'text-white/50 hover:text-white hover:bg-white/10'
                  }`}
                >
                  <Heart
                    className={`w-3.5 h-3.5 ${playback.is_starred ? 'fill-current' : ''}`}
                  />
                </button>

                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    title="上一首"
                    onClick={handlePrev}
                    className="w-6 h-6 rounded-full flex items-center justify-center text-white/75 hover:text-white hover:bg-white/10 active:scale-90 transition"
                  >
                    <SkipBack className="w-3.5 h-3.5 fill-current" />
                  </button>

                  <button
                    type="button"
                    title={playback.is_playing ? '暂停' : '播放'}
                    onClick={handleTogglePlay}
                    className="w-7 h-7 rounded-full bg-white text-[#121216] shadow-[0_4px_14px_rgba(255,255,255,0.22)] hover:scale-105 active:scale-95 transition flex items-center justify-center"
                  >
                    {playback.is_playing ? (
                      <Pause className="w-3.5 h-3.5 fill-current" />
                    ) : (
                      <Play className="w-3.5 h-3.5 fill-current ml-0.5" />
                    )}
                  </button>

                  <button
                    type="button"
                    title="下一首"
                    onClick={handleNext}
                    className="w-6 h-6 rounded-full flex items-center justify-center text-white/75 hover:text-white hover:bg-white/10 active:scale-90 transition"
                  >
                    <SkipForward className="w-3.5 h-3.5 fill-current" />
                  </button>
                </div>

                {/* Subtle spacer to balance playback cluster visually */}
                <div className="w-6 flex justify-end">
                  {scrubHoverRatio !== null && durationMs > 0 && (
                    <span className="tabular-nums text-[9.5px] text-white/55">
                      {formatTime(scrubHoverRatio * durationMs)}
                    </span>
                  )}
                </div>
              </div>
            </div>
          </div>

          {/* Interactive hover-expandable progress scrub bar along the bottom edge */}
          <div
            ref={scrubRef}
            role="slider"
            aria-label="播放进度"
            aria-valuemin={0}
            aria-valuemax={durationMs}
            aria-valuenow={Math.round(effectiveMs)}
            style={NO_DRAG_REGION_STYLE}
            onPointerDown={handleScrubPointerDown}
            onPointerMove={handleScrubPointerMove}
            onPointerUp={handleScrubPointerUp}
            onPointerCancel={() => setDraggingMs(null)}
            onPointerLeave={() => {
              if (draggingMs === null) setScrubHoverRatio(null);
            }}
            className="group/scrub relative h-[10px] w-full flex items-end cursor-pointer touch-none"
          >
            <div className="relative w-full h-[3px] group-hover/scrub:h-[5px] transition-[height] duration-150 bg-white/[0.10] overflow-visible">
              {/* Hover ghost preview */}
              {scrubHoverRatio !== null && durationMs > 0 && (
                <div
                  className="pointer-events-none absolute inset-y-0 left-0 bg-white/18"
                  style={{ width: `${(scrubHoverRatio * 100).toFixed(2)}%` }}
                />
              )}

              {/* Active progress fill */}
              <div
                className="relative h-full bg-gradient-to-r from-[#fa2d48] via-[#ff5c7c] to-[#ff85a2] transition-[width] duration-75"
                style={{ width: `${(progressRatio * 100).toFixed(2)}%` }}
              >
                <span
                  className={`absolute right-0 top-1/2 -translate-y-1/2 translate-x-1/2 w-2.5 h-2.5 rounded-full bg-white shadow-[0_0_8px_rgba(250,45,72,0.8)] transition-transform duration-150 ${
                    draggingMs !== null
                      ? 'scale-100'
                      : 'scale-0 group-hover/scrub:scale-100'
                  }`}
                />
              </div>
            </div>
          </div>
        </div>

        {/* Expanded Drawer (248px area below the 112px compact bar => total 360x360) */}
        {expanded && (
          <div
            style={NO_DRAG_REGION_STYLE}
            className="xm-mini-drawer-in relative z-10 flex-1 min-h-0 flex flex-col border-t border-white/[0.08] bg-black/22"
          >
            {/* 2-Tab Segmented Switcher */}
            <div className="shrink-0 h-9 px-3 flex items-center justify-between border-b border-white/[0.06]">
              <div className="inline-flex items-center p-0.5 rounded-lg bg-white/[0.06] border border-white/[0.06]">
                <button
                  type="button"
                  onClick={() => setActiveTab('lyrics')}
                  className={`inline-flex items-center gap-1 h-6 px-2.5 rounded-md text-[11.5px] font-medium transition ${
                    activeTab === 'lyrics'
                      ? 'bg-white/16 text-white shadow-sm'
                      : 'text-white/55 hover:text-white/85'
                  }`}
                >
                  <FileText className="w-3 h-3" />
                  <span>歌词</span>
                </button>
                <button
                  type="button"
                  onClick={() => setActiveTab('queue')}
                  className={`inline-flex items-center gap-1 h-6 px-2.5 rounded-md text-[11.5px] font-medium transition ${
                    activeTab === 'queue'
                      ? 'bg-white/16 text-white shadow-sm'
                      : 'text-white/55 hover:text-white/85'
                  }`}
                >
                  <ListMusic className="w-3 h-3" />
                  <span>队列</span>
                  {playback.queue.length > 0 && (
                    <span className="text-[10px] text-white/45 tabular-nums">
                      {playback.queue.length}
                    </span>
                  )}
                </button>
              </div>

              <span className="text-[10.5px] text-white/38 truncate max-w-[130px]">
                {activeTab === 'lyrics' ? '点击歌词跳转进度' : '点击曲目立即播放'}
              </span>
            </div>

            {/* Tab Panel: Lyrics */}
            {activeTab === 'lyrics' ? (
              <div
                ref={lyricsContainerRef}
                onWheel={() => {
                  manualScrollUntilRef.current = Date.now() + 2600;
                }}
                className="flex-1 min-h-0 overflow-y-auto px-3 py-3 lyrics-fade-mask"
              >
                {playback.lyrics.length === 0 ? (
                  <div className="h-full flex flex-col items-center justify-center text-center gap-1.5 text-white/42">
                    <FileText className="w-5 h-5 opacity-60" />
                    <span className="text-[12px]">
                      {hasTrack ? '暂无同步歌词，尽享纯粹旋律' : '播放歌曲后将在此同步展示歌词'}
                    </span>
                  </div>
                ) : (
                  <div className="flex flex-col gap-1.5 py-2">
                    {playback.lyrics.map((line, idx) => {
                      const isActive = idx === resolvedLyric.activeIndex;
                      const seekable = line.time_ms >= 0;
                      return (
                        <button
                          key={`${line.time_ms}-${idx}`}
                          ref={isActive ? activeLyricItemRef : undefined}
                          type="button"
                          disabled={!seekable}
                          onClick={() => {
                            if (seekable) commitSeek(line.time_ms);
                          }}
                          className={`w-full text-left px-2.5 py-1.5 rounded-lg transition-all duration-200 ${
                            isActive
                              ? 'bg-white/[0.08] text-white'
                              : seekable
                                ? 'text-white/46 hover:text-white/85 hover:bg-white/[0.04]'
                                : 'text-white/46 cursor-default'
                          }`}
                        >
                          <div
                            className={`leading-snug transition-all ${
                              isActive
                                ? 'text-[13.5px] font-semibold text-white'
                                : 'text-[12px] font-normal'
                            }`}
                          >
                            {line.text}
                          </div>
                          {line.trans && (
                            <div
                              className={`mt-0.5 leading-snug ${
                                isActive
                                  ? 'text-[11px] text-[#ffa3b5]/85'
                                  : 'text-[10.5px] text-white/35'
                              }`}
                            >
                              {line.trans}
                            </div>
                          )}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            ) : (
              /* Tab Panel: Queue */
              <div className="flex-1 min-h-0 overflow-y-auto px-2 py-2">
                {playback.queue.length === 0 ? (
                  <div className="h-full flex flex-col items-center justify-center text-center gap-1.5 text-white/42">
                    <ListMusic className="w-5 h-5 opacity-60" />
                    <span className="text-[12px]">当前播放队列为空</span>
                  </div>
                ) : (
                  <div className="flex flex-col gap-0.5">
                    {playback.queue.map((item, idx) => {
                      const isCurrent =
                        idx === playback.queue_index ||
                        (Boolean(playback.track_id) && item.id === playback.track_id);
                      return (
                        <button
                          key={`${item.id}-${idx}`}
                          type="button"
                          onClick={() => handlePlayQueueIndex(idx)}
                          className={`w-full flex items-center gap-2.5 px-2 py-1.5 rounded-xl text-left transition ${
                            isCurrent
                              ? 'bg-white/[0.09] border border-white/[0.09]'
                              : 'border border-transparent hover:bg-white/[0.05]'
                          }`}
                        >
                          {/* Index or animated equalizer indicator */}
                          <div className="w-5 shrink-0 flex items-center justify-center">
                            {isCurrent ? (
                              playback.is_playing ? (
                                <div className="flex items-end gap-[2px] h-3">
                                  <span
                                    className="xm-eq-bar w-[2px] h-2 rounded-full bg-[#fa2d48]"
                                    style={{ animationDelay: '0ms' }}
                                  />
                                  <span
                                    className="xm-eq-bar w-[2px] h-3 rounded-full bg-[#ff6b8b]"
                                    style={{ animationDelay: '220ms' }}
                                  />
                                  <span
                                    className="xm-eq-bar w-[2px] h-1.5 rounded-full bg-[#fa2d48]"
                                    style={{ animationDelay: '440ms' }}
                                  />
                                </div>
                              ) : (
                                <span className="w-1.5 h-1.5 rounded-full bg-[#fa2d48]" />
                              )
                            ) : (
                              <span className="text-[10.5px] tabular-nums text-white/35">
                                {idx + 1}
                              </span>
                            )}
                          </div>

                          <CoverArt
                            src={item.cover_url}
                            title={item.title}
                            seed={item.id || item.title}
                            rounded="md"
                            className="w-8 h-8 ring-1 ring-white/10"
                          />

                          <div className="flex-1 min-w-0">
                            <div
                              className={`text-[12.5px] truncate leading-tight ${
                                isCurrent
                                  ? 'font-semibold text-[#ff7c97]'
                                  : 'font-medium text-white/90'
                              }`}
                            >
                              {item.title}
                            </div>
                            <div className="text-[10.5px] text-white/48 truncate leading-tight mt-0.5">
                              {item.artist}
                            </div>
                          </div>

                          {item.duration_ms > 0 && (
                            <span className="shrink-0 tabular-nums text-[10.5px] text-white/38">
                              {formatTime(item.duration_ms)}
                            </span>
                          )}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

export default MiniPlayerWindow;
