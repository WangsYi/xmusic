import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  AlignCenter,
  AlignLeft,
  Lock,
  Pause,
  Play,
  SkipBack,
  SkipForward,
  Square,
  X,
} from 'lucide-react';
import {
  DEFAULT_LYRICS_PREFS,
  DesktopLyricsPrefs,
  DesktopLyricsTheme,
  DesktopPlaybackState,
  EMPTY_PLAYBACK_STATE,
  desktopBridge,
  isMyGoDesktop,
  normalizeLyricsPrefs,
} from '../utils/desktopBridge';
import { findActiveLyricState } from '../utils/lrcParser';

const DRAG_REGION_STYLE = { '--app-region': 'drag' } as React.CSSProperties;
const NO_DRAG_REGION_STYLE = { '--app-region': 'no-drag' } as React.CSSProperties;

interface ThemeSpec {
  id: DesktopLyricsTheme;
  label: string;
  swatch: string;
  activeGradient: string;
  baseColor: string;
  glow: string;
}

const THEME_LIST: ThemeSpec[] = [
  {
    id: 'rose',
    label: '绯红',
    swatch: 'linear-gradient(135deg, #ff7a99 0%, #fa2d48 58%, #e11d48 100%)',
    activeGradient: 'linear-gradient(90deg, #ff9ebb 0%, #ff4d73 50%, #fa2d48 100%)',
    baseColor: 'rgba(250, 250, 253, 0.92)',
    glow: 'rgba(250, 45, 72, 0.42)',
  },
  {
    id: 'amber',
    label: '琥珀',
    swatch: 'linear-gradient(135deg, #ffe599 0%, #fbbf24 55%, #f59e0b 100%)',
    activeGradient: 'linear-gradient(90deg, #fff3c4 0%, #fcd34d 50%, #f59e0b 100%)',
    baseColor: 'rgba(252, 250, 245, 0.92)',
    glow: 'rgba(245, 158, 11, 0.42)',
  },
  {
    id: 'cyan',
    label: '冰蓝',
    swatch: 'linear-gradient(135deg, #a5f3fc 0%, #38bdf8 55%, #06b6d4 100%)',
    activeGradient: 'linear-gradient(90deg, #cffafe 0%, #38bdf8 52%, #06b6d4 100%)',
    baseColor: 'rgba(245, 251, 255, 0.92)',
    glow: 'rgba(56, 189, 248, 0.42)',
  },
  {
    id: 'snow',
    label: '纯白',
    swatch: 'linear-gradient(135deg, #ffffff 0%, #cbd5e1 100%)',
    activeGradient: 'linear-gradient(90deg, #ffffff 0%, #f8fafc 55%, #e2e8f0 100%)',
    baseColor: 'rgba(198, 208, 222, 0.78)',
    glow: 'rgba(255, 255, 255, 0.36)',
  },
  {
    id: 'emerald',
    label: '翠绿',
    swatch: 'linear-gradient(135deg, #a7f3d0 0%, #34d399 55%, #10b981 100%)',
    activeGradient: 'linear-gradient(90deg, #d1fae5 0%, #34d399 52%, #10b981 100%)',
    baseColor: 'rgba(245, 253, 250, 0.92)',
    glow: 'rgba(52, 211, 153, 0.4)',
  },
];

const THEME_MAP: Record<DesktopLyricsTheme, ThemeSpec> = THEME_LIST.reduce(
  (acc, item) => {
    acc[item.id] = item;
    return acc;
  },
  {} as Record<DesktopLyricsTheme, ThemeSpec>,
);

const DEMO_LYRICS = [
  {
    time_ms: 12000,
    text: '故事的小黄花 从出生那年就飘着',
    trans: 'The little yellow flower of the story has been drifting since that year',
  },
  {
    time_ms: 19500,
    text: '童年的荡秋千 随记忆一直晃到现在',
    trans: 'The childhood swing keeps swaying with memories up to now',
  },
  {
    time_ms: 27000,
    text: '从前从前 有个人爱你很久',
    trans: 'Once upon a time, someone loved you for so long',
  },
  {
    time_ms: 34200,
    text: '但偏偏 风渐渐 把距离吹得好远',
    trans: 'Yet the wind softly blew the distance far apart',
  },
  {
    time_ms: 41600,
    text: '好不容易 又能再多爱一天',
    trans: 'Finally getting the chance to love for one more day',
  },
];

function buildDemoPlaybackState(): DesktopPlaybackState {
  const activeIdx = 2;
  const active = DEMO_LYRICS[activeIdx];
  const next = DEMO_LYRICS[activeIdx + 1];
  return {
    ...EMPTY_PLAYBACK_STATE,
    track_id: 'demo-sunny-day',
    title: '晴天',
    artist: '周杰伦',
    album: '叶惠美',
    cover_url: '',
    is_playing: true,
    current_ms: 31460,
    duration_ms: 269000,
    is_starred: true,
    current_line: active.text,
    current_trans: active.trans,
    next_line: next.text,
    line_progress: 0.62,
    active_line_index: activeIdx,
    lyrics: DEMO_LYRICS,
    queue: [],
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

function estimateLineSpanMs(state: DesktopPlaybackState): number {
  const idx = state.active_line_index;
  if (idx >= 0 && idx < state.lyrics.length) {
    const cur = state.lyrics[idx];
    const next = state.lyrics[idx + 1];
    if (next && next.time_ms > cur.time_ms) {
      return clamp(next.time_ms - cur.time_ms, 450, 15000);
    }
    if (state.duration_ms > cur.time_ms) {
      return clamp(Math.min(state.duration_ms - cur.time_ms, 8000), 600, 12000);
    }
  }
  return 4500;
}

const OVERLAY_STYLES = `
html, body, #root {
  background: transparent !important;
  background-color: transparent !important;
  overflow: hidden !important;
  margin: 0 !important;
  padding: 0 !important;
}
@keyframes xm-lyric-enter {
  0% {
    opacity: 0.16;
    transform: translateY(7px);
  }
  100% {
    opacity: 1;
    transform: translateY(0);
  }
}
.xm-lyric-line-enter {
  animation: xm-lyric-enter 240ms cubic-bezier(0.22, 1, 0.36, 1) both;
}
`;

export function DesktopLyricsWindow(): React.JSX.Element {
  const query = useMemo(() => new URLSearchParams(window.location.search), []);
  const isDemo = query.get('demo') === '1';
  const forceHoverControls = isDemo && query.get('hover') === '1';

  const [playback, setPlayback] = useState<DesktopPlaybackState>(() =>
    isDemo ? buildDemoPlaybackState() : EMPTY_PLAYBACK_STATE,
  );
  const [prefs, setPrefs] = useState<DesktopLyricsPrefs>(() => {
    const initial: Partial<DesktopLyricsPrefs> = { ...DEFAULT_LYRICS_PREFS };
    if (isDemo) {
      const themeParam = query.get('theme') as DesktopLyricsTheme | null;
      if (themeParam && themeParam in THEME_MAP) initial.theme = themeParam;
      if (query.get('backdrop') === '1') initial.backdrop = true;
      if (query.get('align') === 'left') initial.align = 'left';
      if (query.get('dual') === '0') initial.dual_line = false;
      if (query.get('trans') === '0') initial.show_translation = false;
    }
    return normalizeLyricsPrefs(initial);
  });
  const [locked, setLocked] = useState<boolean>(() => isDemo && query.get('locked') === '1');
  const [hovered, setHovered] = useState<boolean>(forceHoverControls);

  const fillRef = useRef<HTMLSpanElement | null>(null);
  const syncRef = useRef({
    baseProgress: isDemo ? 0.62 : 0,
    renderedProgress: isDemo ? 0.62 : 0,
    receivedAt: performance.now(),
    spanMs: 7200,
    lineKey: '',
    isPlaying: isDemo,
  });

  // Guarantee 100% transparent, scrollbar-free viewport
  useLayoutEffect(() => {
    document.title = 'XMusic 桌面歌词';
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

  // Hydrate initial desktop info/state and subscribe to live IPC updates
  useEffect(() => {
    let active = true;

    const hydrate = async () => {
      if (!isMyGoDesktop()) return;
      const [info, initialState] = await Promise.all([
        desktopBridge.getInfo(),
        desktopBridge.getState(),
      ]);
      if (!active) return;
      setLocked(info.lyrics_locked);
      setPrefs(normalizeLyricsPrefs(info.lyrics_prefs));
      if (initialState && (initialState.track_id || initialState.current_line || initialState.title)) {
        setPlayback(normalizePlaybackState(initialState));
      }
    };

    void hydrate();

    const offState = desktopBridge.onState((nextState) => {
      if (!active || !nextState) return;
      setPlayback(normalizePlaybackState(nextState));
    });

    const offOverlay = desktopBridge.onOverlayState((overlay) => {
      if (!active || !overlay) return;
      setLocked(overlay.lyrics_locked);
      setPrefs(normalizeLyricsPrefs(overlay.lyrics_prefs));
    });

    return () => {
      active = false;
      offState();
      offOverlay();
    };
  }, []);

  // Resolve displayed lines (with local parser fallback if current_line omitted)
  const resolved = useMemo(() => {
    let currentLine = (playback.current_line || '').trim();
    let currentTrans = (playback.current_trans || '').trim();
    let nextLine = (playback.next_line || '').trim();
    let lineProgress = Number.isFinite(playback.line_progress)
      ? clamp(playback.line_progress, 0, 1)
      : 0;
    let activeIdx = playback.active_line_index;

    if (!currentLine && playback.lyrics.length > 0) {
      const computed = findActiveLyricState(
        playback.lyrics,
        playback.current_ms,
        playback.duration_ms,
      );
      currentLine = computed.current_line;
      currentTrans = computed.current_trans;
      nextLine = computed.next_line;
      lineProgress = computed.line_progress;
      activeIdx = computed.active_line_index;
    }

    const hasTrack = Boolean(playback.title || playback.artist);
    const hasSyncedLyric = Boolean(currentLine);

    const primaryText = hasSyncedLyric
      ? currentLine
      : hasTrack
        ? playback.artist
          ? `${playback.title} — ${playback.artist}`
          : playback.title
        : 'XMusic · 等待播放';

    let secondaryText = '';
    let secondaryIsTrans = false;
    if (hasSyncedLyric) {
      if (prefs.show_translation && currentTrans) {
        secondaryText = currentTrans;
        secondaryIsTrans = true;
      } else if (prefs.dual_line && nextLine) {
        secondaryText = nextLine;
      }
    } else if (prefs.dual_line && nextLine) {
      secondaryText = nextLine;
    } else if (hasTrack && playback.album) {
      secondaryText = playback.album;
    }

    const transitionKey = `${playback.track_id}:${activeIdx}:${primaryText}`;

    return {
      primaryText,
      secondaryText,
      secondaryIsTrans,
      hasSyncedLyric,
      lineProgress: hasSyncedLyric ? lineProgress : 1,
      transitionKey,
      spanMs: estimateLineSpanMs({ ...playback, active_line_index: activeIdx }),
    };
  }, [playback, prefs.dual_line, prefs.show_translation]);

  const applyFillClip = useCallback((progress: number) => {
    const clamped = clamp(progress, 0, 1);
    syncRef.current.renderedProgress = clamped;
    if (fillRef.current) {
      const rightInset = ((1 - clamped) * 100).toFixed(2);
      fillRef.current.style.clipPath = `inset(-8px ${rightInset}% -8px -8px)`;
    }
  }, []);

  // Re-anchor karaoke progress whenever a new playback snapshot arrives
  useEffect(() => {
    const sync = syncRef.current;
    const lineChanged = sync.lineKey !== resolved.transitionKey;
    const seekJump = Math.abs(resolved.lineProgress - sync.renderedProgress) > 0.16;

    sync.lineKey = resolved.transitionKey;
    sync.spanMs = resolved.spanMs;
    sync.isPlaying = playback.is_playing;
    sync.receivedAt = performance.now();

    if (lineChanged || seekJump || !playback.is_playing || !resolved.hasSyncedLyric) {
      sync.baseProgress = resolved.lineProgress;
      applyFillClip(resolved.lineProgress);
    } else {
      // Smoothly follow incoming progress without backwards jitter
      sync.baseProgress = Math.max(sync.renderedProgress, resolved.lineProgress);
      applyFillClip(sync.baseProgress);
    }
  }, [
    resolved.transitionKey,
    resolved.lineProgress,
    resolved.spanMs,
    resolved.hasSyncedLyric,
    playback.is_playing,
    applyFillClip,
  ]);

  // Smooth rAF karaoke interpolation ONLY while playing AND visible (and not frozen demo snapshot)
  useEffect(() => {
    if (!playback.is_playing || !resolved.hasSyncedLyric) {
      applyFillClip(resolved.lineProgress);
      return;
    }

    // In ?demo=1 preview (outside MyGo desktop), gently advance from 0.62 over a slow cadence
    // so both live visual polish and initial screenshot framing stay in the sweet spot.
    let rafId = 0;
    let running = false;

    const tick = (now: number) => {
      if (!running) return;
      const sync = syncRef.current;
      const elapsed = Math.max(0, now - sync.receivedAt);
      const rate = isDemo && !isMyGoDesktop() ? sync.spanMs * 2.4 : sync.spanMs;
      let next = sync.baseProgress + elapsed / Math.max(400, rate);
      if (isDemo && !isMyGoDesktop() && next >= 1) {
        sync.baseProgress = 0.08;
        sync.receivedAt = now;
        next = 0.08;
      }
      applyFillClip(next);
      if (next < 1 || (isDemo && !isMyGoDesktop())) {
        rafId = window.requestAnimationFrame(tick);
      } else {
        running = false;
      }
    };

    const start = () => {
      if (running || document.hidden) return;
      running = true;
      syncRef.current.receivedAt = performance.now();
      syncRef.current.baseProgress = syncRef.current.renderedProgress;
      rafId = window.requestAnimationFrame(tick);
    };

    const stop = () => {
      running = false;
      if (rafId) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      }
    };

    const onVisibilityChange = () => {
      if (document.hidden) {
        stop();
      } else {
        start();
      }
    };

    document.addEventListener('visibilitychange', onVisibilityChange);
    start();

    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
      stop();
    };
  }, [playback.is_playing, resolved.hasSyncedLyric, resolved.transitionKey, resolved.lineProgress, isDemo, applyFillClip]);

  const commitPrefs = useCallback((patch: Partial<DesktopLyricsPrefs>) => {
    setPrefs((prev) => {
      const next = normalizeLyricsPrefs({ ...prev, ...patch });
      void desktopBridge.updateLyricsPrefs(next);
      return next;
    });
  }, []);

  const handleTogglePlay = useCallback(() => {
    if (isDemo && !isMyGoDesktop()) {
      setPlayback((prev) => ({ ...prev, is_playing: !prev.is_playing }));
      return;
    }
    void desktopBridge.sendCommand({ action: 'toggle' });
  }, [isDemo]);

  const handleStepDemoLine = useCallback(
    (delta: number) => {
      if (isDemo && !isMyGoDesktop()) {
        setPlayback((prev) => {
          const total = prev.lyrics.length;
          if (total === 0) return prev;
          const nextIdx = (prev.active_line_index + delta + total) % total;
          const cur = prev.lyrics[nextIdx];
          const nxt = prev.lyrics[(nextIdx + 1) % total];
          return {
            ...prev,
            active_line_index: nextIdx,
            current_line: cur.text,
            current_trans: cur.trans,
            next_line: nxt?.text ?? '',
            line_progress: 0.32,
          };
        });
        return;
      }
      void desktopBridge.sendCommand({ action: delta < 0 ? 'prev' : 'next' });
    },
    [isDemo],
  );

  const handleCycleTheme = useCallback(() => {
    const idx = THEME_LIST.findIndex((t) => t.id === prefs.theme);
    const nextTheme = THEME_LIST[(idx + 1) % THEME_LIST.length].id;
    commitPrefs({ theme: nextTheme });
  }, [prefs.theme, commitPrefs]);

  const handleLock = useCallback(() => {
    setHovered(false);
    setLocked(true);
    void desktopBridge.setLyricsLocked(true);
  }, []);

  const handleClose = useCallback(() => {
    void desktopBridge.hideDesktopLyrics();
  }, []);

  const theme = THEME_MAP[prefs.theme] ?? THEME_MAP.rose;
  const showControls = !locked && (hovered || forceHoverControls);
  const showHoverFrame = !locked && !prefs.backdrop && (hovered || forceHoverControls);

  const primaryFontSize = prefs.font_size;
  const primaryStrokePx = Number(clamp(primaryFontSize * 0.16, 2.8, 5.4).toFixed(2));
  const secondaryFontSize = Math.round(
    clamp(primaryFontSize * (resolved.secondaryIsTrans ? 0.54 : 0.62), 13, 22),
  );
  const secondaryStrokePx = Number(clamp(secondaryFontSize * 0.17, 2.2, 3.6).toFixed(2));

  const alignClass = prefs.align === 'left' ? 'items-start text-left' : 'items-center text-center';

  return (
    <div
      className={`relative w-screen h-screen overflow-hidden select-none flex flex-col justify-center px-3 py-1.5 bg-transparent ${
        locked ? 'pointer-events-none' : ''
      }`}
      style={locked ? NO_DRAG_REGION_STYLE : DRAG_REGION_STYLE}
      onMouseEnter={() => {
        if (!locked) setHovered(true);
      }}
      onMouseLeave={() => {
        if (!forceHoverControls) setHovered(false);
      }}
    >
      <style>{OVERLAY_STYLES}</style>

      {/* Main floating container (shows subtle frame only on unlocked hover, or sleek frosted pill when prefs.backdrop is on) */}
      <div
        className={`relative w-full h-full rounded-2xl flex flex-col justify-center transition-colors duration-200 px-5 ${
          prefs.backdrop
            ? 'bg-[#0c0d12]/74 border border-white/[0.12] shadow-[0_14px_38px_rgba(0,0,0,0.48)]'
            : showHoverFrame
              ? 'bg-[#0d0e14]/56 border border-white/[0.10] shadow-[0_10px_28px_rgba(0,0,0,0.34)]'
              : 'bg-transparent border border-transparent'
        }`}
      >
        {/* Hover-reveal floating mini control bar (completely hidden when locked) */}
        {!locked && (
          <div
            className={`absolute top-2 left-1/2 -translate-x-1/2 z-20 transition-all duration-200 ${
              showControls
                ? 'opacity-100 translate-y-0 pointer-events-auto'
                : 'opacity-0 -translate-y-1 pointer-events-none'
            }`}
            style={NO_DRAG_REGION_STYLE}
          >
            <div className="flex items-center gap-0.5 h-8 px-2 rounded-full bg-[#121319]/92 border border-white/[0.14] shadow-[0_8px_24px_rgba(0,0,0,0.52)] text-white/80">
              {/* Transport controls */}
              <button
                type="button"
                title="上一首"
                onClick={() => handleStepDemoLine(-1)}
                className="w-6 h-6 rounded-full flex items-center justify-center hover:bg-white/12 hover:text-white active:scale-95 transition"
              >
                <SkipBack className="w-3.5 h-3.5" />
              </button>
              <button
                type="button"
                title={playback.is_playing ? '暂停' : '播放'}
                onClick={handleTogglePlay}
                className="w-6 h-6 rounded-full flex items-center justify-center bg-white/14 hover:bg-white/22 text-white active:scale-95 transition"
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
                onClick={() => handleStepDemoLine(1)}
                className="w-6 h-6 rounded-full flex items-center justify-center hover:bg-white/12 hover:text-white active:scale-95 transition"
              >
                <SkipForward className="w-3.5 h-3.5" />
              </button>

              <span className="w-px h-3.5 bg-white/14 mx-1" />

              {/* Font size A- / A+ */}
              <button
                type="button"
                title={`缩小字号 (${prefs.font_size}px)`}
                disabled={prefs.font_size <= 18}
                onClick={() => commitPrefs({ font_size: prefs.font_size - 2 })}
                className="h-6 px-1.5 rounded-full text-[11px] font-semibold tracking-tight hover:bg-white/12 hover:text-white disabled:opacity-35 transition"
              >
                A-
              </button>
              <button
                type="button"
                title={`增大字号 (${prefs.font_size}px)`}
                disabled={prefs.font_size >= 48}
                onClick={() => commitPrefs({ font_size: prefs.font_size + 2 })}
                className="h-6 px-1.5 rounded-full text-[11px] font-semibold tracking-tight hover:bg-white/12 hover:text-white disabled:opacity-35 transition"
              >
                A+
              </button>

              {/* Theme color swatch cycler */}
              <button
                type="button"
                title={`切换配色：${theme.label}`}
                onClick={handleCycleTheme}
                className="w-6 h-6 rounded-full flex items-center justify-center hover:bg-white/12 transition"
              >
                <span
                  className="w-3.5 h-3.5 rounded-full ring-1 ring-white/50"
                  style={{
                    backgroundImage: theme.swatch,
                    boxShadow: `0 0 8px ${theme.glow}`,
                  }}
                />
              </button>

              <span className="w-px h-3.5 bg-white/14 mx-1" />

              {/* Dual-line toggle */}
              <button
                type="button"
                title={prefs.dual_line ? '切换为单行歌词' : '切换为双行歌词'}
                onClick={() => commitPrefs({ dual_line: !prefs.dual_line })}
                className={`h-6 px-1.5 rounded-full text-[11px] font-medium transition ${
                  prefs.dual_line
                    ? 'bg-white/18 text-white'
                    : 'text-white/55 hover:bg-white/10 hover:text-white'
                }`}
              >
                双
              </button>

              {/* Translation toggle */}
              <button
                type="button"
                title={prefs.show_translation ? '隐藏翻译' : '显示翻译'}
                onClick={() => commitPrefs({ show_translation: !prefs.show_translation })}
                className={`h-6 px-1.5 rounded-full text-[11px] font-medium transition ${
                  prefs.show_translation
                    ? 'bg-white/18 text-white'
                    : 'text-white/55 hover:bg-white/10 hover:text-white'
                }`}
              >
                译
              </button>

              {/* Frosted backdrop pill toggle */}
              <button
                type="button"
                title={prefs.backdrop ? '关闭磨砂底板' : '开启磨砂底板'}
                onClick={() => commitPrefs({ backdrop: !prefs.backdrop })}
                className={`w-6 h-6 rounded-full flex items-center justify-center transition ${
                  prefs.backdrop
                    ? 'bg-white/18 text-white'
                    : 'text-white/55 hover:bg-white/10 hover:text-white'
                }`}
              >
                <Square className={`w-3.5 h-3.5 ${prefs.backdrop ? 'fill-white/30' : ''}`} />
              </button>

              {/* Align toggle */}
              <button
                type="button"
                title={prefs.align === 'center' ? '切换为左对齐' : '切换为居中对齐'}
                onClick={() =>
                  commitPrefs({ align: prefs.align === 'center' ? 'left' : 'center' })
                }
                className="w-6 h-6 rounded-full flex items-center justify-center text-white/70 hover:bg-white/12 hover:text-white transition"
              >
                {prefs.align === 'center' ? (
                  <AlignCenter className="w-3.5 h-3.5" />
                ) : (
                  <AlignLeft className="w-3.5 h-3.5" />
                )}
              </button>

              <span className="w-px h-3.5 bg-white/14 mx-1" />

              {/* Lock (click-through) */}
              <button
                type="button"
                title="锁定桌面歌词（鼠标穿透，可从托盘或快捷键解锁）"
                onClick={handleLock}
                className="w-6 h-6 rounded-full flex items-center justify-center text-white/75 hover:bg-amber-400/20 hover:text-amber-300 transition"
              >
                <Lock className="w-3.5 h-3.5" />
              </button>

              {/* Close */}
              <button
                type="button"
                title="关闭桌面歌词"
                onClick={handleClose}
                className="w-6 h-6 rounded-full flex items-center justify-center text-white/70 hover:bg-rose-500/25 hover:text-rose-300 transition"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>
        )}

        {/* Lyrics Display Stage */}
        <div
          key={resolved.transitionKey}
          className={`xm-lyric-line-enter flex flex-col justify-center gap-1.5 w-full min-w-0 transition-[padding] duration-200 ${alignClass} ${
            showControls ? 'pt-12 pb-2' : 'py-1'
          }`}
          style={{ opacity: prefs.opacity }}
        >
          {/* Primary active lyric with 3-layer crisp outline + karaoke gradient fill */}
          <div className="max-w-full overflow-visible">
            <span
              className="relative inline-block max-w-full font-bold tracking-[0.015em] leading-[1.24] whitespace-nowrap align-top -my-2.5"
              style={{ fontSize: `${primaryFontSize}px` }}
            >
              {/* Layer 1: High-contrast outer dark outline + soft drop shadow backplate */}
              <span
                aria-hidden="true"
                className="block max-w-full truncate px-3.5 py-2.5"
                style={{
                  color: 'rgba(10, 11, 16, 0.94)',
                  WebkitTextStroke: `${primaryStrokePx}px rgba(10, 11, 16, 0.94)`,
                  paintOrder: 'stroke fill',
                  textShadow:
                    '0 2px 6px rgba(0, 0, 0, 0.84), 0 0 14px rgba(0, 0, 0, 0.50), 0 1px 2px rgba(0, 0, 0, 0.94)',
                }}
              >
                {resolved.primaryText}
              </span>

              {/* Layer 2: Unplayed crisp foreground text */}
              <span
                className="absolute inset-0 block px-3.5 py-2.5 max-w-full truncate pointer-events-none"
                style={{
                  color: theme.baseColor,
                }}
              >
                {resolved.primaryText}
              </span>

              {/* Layer 3: Sweeping karaoke theme gradient fill (pure glyph clip, zero rectangular glow box) */}
              <span
                ref={fillRef}
                aria-hidden="true"
                className="absolute inset-0 block px-3.5 py-2.5 max-w-full truncate pointer-events-none"
                style={{
                  backgroundImage: theme.activeGradient,
                  WebkitBackgroundClip: 'text',
                  backgroundClip: 'text',
                  color: 'transparent',
                  WebkitTextFillColor: 'transparent',
                  clipPath: `inset(-8px ${((1 - resolved.lineProgress) * 100).toFixed(2)}% -8px -8px)`,
                  willChange: playback.is_playing ? 'clip-path' : 'auto',
                }}
              >
                {resolved.primaryText}
              </span>
            </span>
          </div>

          {/* Secondary line: bilingual translation or next line (dual-line mode) */}
          {resolved.secondaryText && (
            <div className="max-w-full overflow-visible">
              <span
                className="relative inline-block max-w-full font-semibold tracking-[0.01em] leading-[1.3] whitespace-nowrap align-top -my-2"
                style={{ fontSize: `${secondaryFontSize}px` }}
              >
                <span
                  aria-hidden="true"
                  className="block max-w-full truncate px-3 py-2"
                  style={{
                    color: 'rgba(10, 11, 16, 0.90)',
                    WebkitTextStroke: `${secondaryStrokePx}px rgba(10, 11, 16, 0.90)`,
                    paintOrder: 'stroke fill',
                    textShadow:
                      '0 2px 5px rgba(0, 0, 0, 0.78), 0 0 10px rgba(0, 0, 0, 0.45)',
                  }}
                >
                  {resolved.secondaryText}
                </span>
                <span
                  className="absolute inset-0 block px-3 py-2 max-w-full truncate pointer-events-none"
                  style={{
                    color: resolved.secondaryIsTrans
                      ? 'rgba(244, 247, 252, 0.92)'
                      : 'rgba(226, 232, 240, 0.80)',
                  }}
                >
                  {resolved.secondaryText}
                </span>
              </span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

export default DesktopLyricsWindow;
