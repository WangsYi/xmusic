import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { api, coverUrl, LyricRecord, PlatformChartItem, PlayMode, TrackView } from '../api/client';
import { AudioEngine } from '../audio/engine';
import {
  DEFAULT_OVERLAY_STATE,
  desktopBridge,
  DesktopCommand,
  DesktopInfo,
  DesktopLyricLine,
  DesktopOverlayState,
  DesktopPlaybackState,
  DesktopQueueItem,
  isMyGoDesktop,
  normalizeOverlayState,
} from '../utils/desktopBridge';
import { useAuth } from './authStore';

type RepeatMode = 'off' | 'all' | 'one';

export const PLAY_MODE_ORDER: PlayMode[] = [
  'roam',
  'list_loop',
  'single_loop',
  'shuffle',
  'sequence',
];

export const PLAY_MODE_LABELS: Record<PlayMode, string> = {
  roam: '漫游续播',
  list_loop: '列表循环',
  single_loop: '单曲循环',
  shuffle: '随机播放',
  sequence: '顺序播放',
};

const PLAY_MODE_KEY = 'xmusic_play_mode_v2';
const AUTO_PLAY_ON_OPEN_KEY = 'xmusic_auto_play_on_open';

export function getAutoPlayOnOpen(): boolean {
  try {
    return window.localStorage.getItem(AUTO_PLAY_ON_OPEN_KEY) !== '0';
  } catch {
    return true;
  }
}

export function setAutoPlayOnOpen(enabled: boolean): void {
  try {
    window.localStorage.setItem(AUTO_PLAY_ON_OPEN_KEY, enabled ? '1' : '0');
  } catch {
    // ignore storage errors
  }
}

function loadPlayMode(): PlayMode {
  try {
    const raw = window.localStorage.getItem(PLAY_MODE_KEY) as PlayMode | null;
    if (raw && PLAY_MODE_ORDER.includes(raw)) return raw;
  } catch {
    // ignore storage errors
  }
  return 'roam';
}

export interface RoamContext {
  mode: string;
  vibe?: string;
  seedTrackId?: string | null;
}

export interface ChartContext {
  chartId: string;
  items: PlatformChartItem[];
}

function savePlayMode(mode: PlayMode): void {
  try {
    window.localStorage.setItem(PLAY_MODE_KEY, mode);
  } catch {
    // ignore storage errors
  }
}

function buildShuffleBag(queue: TrackView[], excludeId?: string): string[] {
  const ids = queue.map((t) => t.id).filter((id) => id !== excludeId);
  for (let i = ids.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [ids[i], ids[j]] = [ids[j], ids[i]];
  }
  return ids;
}

const MAX_LYRIC_CACHE = 40;
const lyricsCache = new Map<string, LyricRecord | null>();
const lyricsCacheListeners = new Set<(trackId: string, lyric: LyricRecord | null | undefined) => void>();

export function subscribeLyricsCache(
  cb: (trackId: string, lyric: LyricRecord | null | undefined) => void,
): () => void {
  lyricsCacheListeners.add(cb);
  return () => {
    lyricsCacheListeners.delete(cb);
  };
}

export function getCachedLyrics(trackId: string): LyricRecord | null | undefined {
  return lyricsCache.has(trackId) ? lyricsCache.get(trackId) : undefined;
}

export function setCachedLyrics(trackId: string, lyric: LyricRecord | null): void {
  if (lyricsCache.has(trackId)) {
    lyricsCache.delete(trackId);
  } else if (lyricsCache.size >= MAX_LYRIC_CACHE) {
    const oldest = lyricsCache.keys().next().value;
    if (oldest !== undefined) lyricsCache.delete(oldest);
  }
  lyricsCache.set(trackId, lyric);
  for (const listener of lyricsCacheListeners) {
    try {
      listener(trackId, lyric);
    } catch {
      // ignore listener errors
    }
  }
}

export function clearCachedLyrics(trackId?: string): void {
  if (trackId) {
    lyricsCache.delete(trackId);
    for (const listener of lyricsCacheListeners) {
      try {
        listener(trackId, undefined);
      } catch {
        // ignore listener errors
      }
    }
  } else {
    lyricsCache.clear();
  }
}

function parseRawLRC(raw: string): Array<{ timeMS: number; text: string }> {
  const out: Array<{ timeMS: number; text: string }> = [];
  const tagRe = /\[(\d{1,2}):(\d{2})(?:[.:](\d{1,3}))?\]/g;
  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    const timestamps: number[] = [];
    let match: RegExpExecArray | null;
    tagRe.lastIndex = 0;
    while ((match = tagRe.exec(line)) !== null) {
      const min = Number(match[1]);
      const sec = Number(match[2]);
      const fracRaw = match[3] || '0';
      const ms = Number(fracRaw.padEnd(3, '0').slice(0, 3));
      timestamps.push((min * 60 + sec) * 1000 + ms);
    }
    const stripped = line.replace(tagRe, '').trim();
    if (timestamps.length > 0) {
      if (stripped) {
        for (const t of timestamps) {
          out.push({ timeMS: t, text: stripped });
        }
      }
    } else if (stripped && !stripped.startsWith('[')) {
      out.push({ timeMS: -1, text: stripped });
    }
  }
  if (out.some((l) => l.timeMS >= 0)) {
    out.sort((a, b) => a.timeMS - b.timeMS);
  }
  return out;
}

function parseLyricsForDesktop(lyric: LyricRecord | null | undefined): DesktopLyricLine[] {
  if (!lyric?.content) return [];
  const base = parseRawLRC(lyric.content);
  if (base.length === 0) return [];
  const offsetMS = lyric.offset_ms || 0;
  const trans = lyric.translation?.trim() ? parseRawLRC(lyric.translation) : [];
  const baseSynced = base.some((l) => l.timeMS >= 0);
  const transSynced = trans.some((l) => l.timeMS >= 0);

  if (trans.length > 0 && baseSynced && transSynced) {
    let j = 0;
    return base.map((line) => {
      const shifted = line.timeMS >= 0 ? Math.max(0, Math.round(line.timeMS - offsetMS)) : -1;
      if (line.timeMS < 0) return { time_ms: -1, text: line.text, trans: '' };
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
      const tr = bestIdx >= 0 && trans[bestIdx].text !== line.text ? trans[bestIdx].text : '';
      return { time_ms: shifted, text: line.text, trans: tr };
    });
  }

  if (trans.length > 0 && base.length === trans.length) {
    return base.map((line, i) => ({
      time_ms: line.timeMS >= 0 ? Math.max(0, Math.round(line.timeMS - offsetMS)) : -1,
      text: line.text,
      trans: trans[i].text !== line.text ? trans[i].text : '',
    }));
  }

  return base.map((line) => ({
    time_ms: line.timeMS >= 0 ? Math.max(0, Math.round(line.timeMS - offsetMS)) : -1,
    text: line.text,
    trans: '',
  }));
}

function computeDesktopLyricSnapshot(
  lines: DesktopLyricLine[],
  currentMS: number,
  durationMS: number,
): {
  active_line_index: number;
  current_line: string;
  current_trans: string;
  next_line: string;
  line_progress: number;
} {
  if (lines.length === 0) {
    return {
      active_line_index: -1,
      current_line: '',
      current_trans: '',
      next_line: '',
      line_progress: 0,
    };
  }
  const hasSynced = lines.some((l) => l.time_ms >= 0);
  if (!hasSynced) {
    return {
      active_line_index: 0,
      current_line: lines[0]?.text || '',
      current_trans: lines[0]?.trans || '',
      next_line: lines[1]?.text || '',
      line_progress: 0,
    };
  }
  let activeIdx = -1;
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].time_ms >= 0 && lines[i].time_ms <= currentMS) {
      activeIdx = i;
    } else if (lines[i].time_ms > currentMS) {
      break;
    }
  }
  if (activeIdx < 0) {
    return {
      active_line_index: -1,
      current_line: '',
      current_trans: '',
      next_line: lines[0]?.text || '',
      line_progress: 0,
    };
  }
  const cur = lines[activeIdx];
  const next = lines[activeIdx + 1];
  const start = cur.time_ms;
  let end = next && next.time_ms > start ? next.time_ms : Math.max(start + 4000, durationMS);
  if (end <= start) end = start + 4000;
  const progress = Math.max(0, Math.min(1, (currentMS - start) / Math.max(300, end - start)));
  return {
    active_line_index: activeIdx,
    current_line: cur.text,
    current_trans: cur.trans,
    next_line: next?.text || '',
    line_progress: Number(progress.toFixed(4)),
  };
}

const AUTO_SKIP_BACKOFF_SECS = [2, 4, 8, 16, 30] as const;
const MAX_CONSECUTIVE_FAILS = AUTO_SKIP_BACKOFF_SECS.length;
const SESSION_KEY = 'xmusic_last_session_v1';
const RECENT_IDS_KEY = 'xmusic_recent_ids_v1';

export function getRecentTrackIds(): string[] {
  try {
    const raw = window.localStorage.getItem(RECENT_IDS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed)
      ? parsed.filter((x): x is string => typeof x === 'string' && x.length > 0)
      : [];
  } catch {
    return [];
  }
}

function recordRecentTrackId(id: string): void {
  if (!id) return;
  try {
    const next = getRecentTrackIds().filter((x) => x !== id);
    next.push(id);
    if (next.length > 30) {
      next.splice(0, next.length - 30);
    }
    window.localStorage.setItem(RECENT_IDS_KEY, JSON.stringify(next));
  } catch {
    // ignore storage errors
  }
}

interface SavedSession {
  currentTrack: TrackView | null;
  queue: TrackView[];
}

function loadLastSession(): SavedSession | null {
  try {
    const raw = window.localStorage.getItem(SESSION_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<SavedSession>;
    const validQueue = Array.isArray(parsed.queue)
      ? parsed.queue.filter((t): t is TrackView => Boolean(t && typeof t.id === 'string' && t.id))
      : [];
    const cur =
      parsed.currentTrack && typeof parsed.currentTrack.id === 'string' && parsed.currentTrack.id
        ? parsed.currentTrack
        : null;
    if (!cur && validQueue.length === 0) return null;
    return { currentTrack: cur, queue: validQueue };
  } catch {
    return null;
  }
}

function saveLastSession(currentTrack: TrackView | null, queue: TrackView[]): void {
  if (!currentTrack) return;
  try {
    const curIdx = queue.findIndex((t) => t.id === currentTrack.id);
    const start = curIdx >= 0 ? Math.max(0, curIdx - 2) : 0;
    const windowQueue = queue.slice(start, start + 20);
    window.localStorage.setItem(
      SESSION_KEY,
      JSON.stringify({ currentTrack, queue: windowQueue }),
    );
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

function getUpcomingTracks(
  cur: TrackView | null,
  q: TrackView[],
  mode: PlayMode,
  count = 3,
): TrackView[] {
  if (!cur || q.length === 0) return [];
  const idx = q.findIndex((t) => t.id === cur.id);
  if (idx === -1) return q.filter((t) => t.id !== cur.id).slice(0, count);
  const out: TrackView[] = [];
  const seen = new Set<string>([cur.id]);
  for (let step = 1; step <= q.length && out.length < count; step++) {
    const nextIdx = idx + step;
    let candidate: TrackView | undefined;
    if (nextIdx >= q.length) {
      if (mode === 'sequence') break;
      candidate = q[nextIdx % q.length];
    } else {
      candidate = q[nextIdx];
    }
    if (candidate && !seen.has(candidate.id)) {
      seen.add(candidate.id);
      out.push(candidate);
    }
  }
  return out;
}

export interface CastTrackHint {
  id?: string;
  title?: string;
  artist?: string;
}

interface PlayerContextValue {
  currentTrack: TrackView | null;
  queue: TrackView[];
  isPlaying: boolean;
  currentMS: number;
  durationMS: number;
  volume: number;
  playMode: PlayMode;
  playModeLabel: string;
  repeatMode: RepeatMode;
  shuffle: boolean;
  replayGain: boolean;
  crossfadeSec: number;
  awaitingGesture: boolean;
  errorMsg: string | null;
  isDesktop: boolean;
  desktopInfo: DesktopInfo | null;
  desktopOverlay: DesktopOverlayState;
  desktopOpenLyricsSeq: number;
  desktopOpenSearchSeq: number;
  playTrack: (
    track: TrackView,
    list?: TrackView[],
    opts?: {
      roamContext?: RoamContext;
      forceRoam?: boolean;
      forcePlayMode?: PlayMode;
      preserveRoam?: boolean;
      chartContext?: ChartContext;
    },
  ) => void;
  playNextInQueue: (track: TrackView) => void;
  addToQueueEnd: (track: TrackView) => void;
  playQueueIndex: (index: number) => void;
  togglePlay: () => void;
  next: () => void;
  prev: () => void;
  seek: (ms: number) => void;
  setVolume: (v: number) => void;
  setPlayMode: (mode: PlayMode) => void;
  cyclePlayMode: () => PlayMode;
  toggleRepeat: () => void;
  toggleShuffle: () => void;
  toggleReplayGain: () => void;
  setCrossfadeSec: (sec: number) => void;
  toggleStarCurrent: () => Promise<void>;
  toggleDesktopLyrics: () => Promise<boolean>;
  toggleMiniPlayer: () => Promise<boolean>;
  setLyricsLocked: (locked: boolean) => Promise<void>;
  updateTrackInQueue: (id: string, patch: Partial<TrackView>) => void;
  syncFromCast: (
    track: CastTrackHint | null,
    opts?: { queueIndex?: number; positionMS?: number; durationMS?: number },
  ) => void;
  resumeFromCast: (
    track: CastTrackHint | null,
    opts?: { queueIndex?: number; positionMS?: number },
  ) => void;
  clearError: () => void;
}

const PlayerContext = createContext<PlayerContextValue | null>(null);

export const PlayerProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const { loading: authLoading } = useAuth();
  const [currentTrack, setCurrentTrack] = useState<TrackView | null>(null);
  const [queue, setQueue] = useState<TrackView[]>([]);
  const [isPlaying, setIsPlaying] = useState(false);
  const [currentMS, setCurrentMS] = useState(0);
  const [durationMS, setDurationMS] = useState(0);
  const [volume, setVolState] = useState(0.85);
  const [playMode, setPlayModeState] = useState<PlayMode>(() => loadPlayMode());
  const [replayGain, setReplayGain] = useState(true);
  const [crossfadeSec, setCrossfadeState] = useState(2);
  const [awaitingGesture, setAwaitingGesture] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [isDesktop] = useState<boolean>(() => isMyGoDesktop());
  const [desktopInfo, setDesktopInfo] = useState<DesktopInfo | null>(null);
  const [desktopOverlay, setDesktopOverlay] = useState<DesktopOverlayState>(() => ({
    ...DEFAULT_OVERLAY_STATE,
    lyrics_prefs: { ...DEFAULT_OVERLAY_STATE.lyrics_prefs },
  }));
  const [desktopOpenLyricsSeq, setDesktopOpenLyricsSeq] = useState(0);
  const [desktopOpenSearchSeq, setDesktopOpenSearchSeq] = useState(0);

  const repeatMode: RepeatMode =
    playMode === 'single_loop' ? 'one' : playMode === 'sequence' ? 'off' : 'all';
  const shuffle = playMode === 'shuffle';

  const engineRef = useRef<AudioEngine | null>(null);
  const justUnlockedAtRef = useRef(0);
  const currentMSRef = useRef(currentMS);
  currentMSRef.current = currentMS;
  const durationMSRef = useRef(durationMS);
  durationMSRef.current = durationMS;
  const isPlayingRef = useRef(isPlaying);
  isPlayingRef.current = isPlaying;
  const volumeRef = useRef(volume);
  volumeRef.current = volume;
  const lastNonZeroVolumeRef = useRef(volume > 0.01 ? volume : 0.85);
  const desktopOverlayRef = useRef(desktopOverlay);
  desktopOverlayRef.current = desktopOverlay;
  const desktopLyricLinesRef = useRef<DesktopLyricLine[]>([]);
  const lastTimeSyncRef = useRef<{ ms: number; at: number }>({ ms: 0, at: 0 });
  const lastPublishedActiveLineRef = useRef<number>(-2);
  const publishDesktopStateRef = useRef<(overrideMS?: number) => void>(() => {});
  const stateRef = useRef({ currentTrack, queue, playMode });
  stateRef.current = { currentTrack, queue, playMode };
  const shuffleBagRef = useRef<string[]>([]);
  const shuffleHistoryRef = useRef<string[]>([]);
  const roamContextRef = useRef<RoamContext>({ mode: 'default' });
  const chartContextRef = useRef<ChartContext | null>(null);
  const chartResolvePromiseRef = useRef<Promise<TrackView | null> | null>(null);
  const roamingPromiseRef = useRef<Promise<TrackView[]> | null>(null);
  const lastReplenishAtRef = useRef(0);
  const consecutiveFailRef = useRef(0);
  const failHandledForTrackRef = useRef(false);
  const autoSkipTimerRef = useRef<number | null>(null);
  const playNextInternalRef = useRef<(fromEnded: boolean, endReasonOverride?: string) => void>(() => {});

  const clearAutoSkipTimer = useCallback(() => {
    if (autoSkipTimerRef.current !== null) {
      window.clearInterval(autoSkipTimerRef.current);
      autoSkipTimerRef.current = null;
    }
  }, []);

  const startedReportedRef = useRef<Map<string, number>>(new Map());

  const reportStarted = useCallback((trackId?: string) => {
    if (!trackId) return;
    const now = Date.now();
    const map = startedReportedRef.current;
    const prev = map.get(trackId);
    if (prev && now - prev < 180_000) return;
    if (map.size > 128) {
      for (const [k, ts] of map.entries()) {
        if (now - ts >= 180_000) map.delete(k);
      }
    }
    map.set(trackId, now);
    void api.recordPlayEvent({
      track_id: trackId,
      played_ms: 0,
      completion_ratio: 0,
      end_reason: 'started',
      client_type: engineRef.current?.isNativeMode() ? 'android' : 'web',
    }).catch(() => {});
  }, []);

  const reportEvent = useCallback((endReason: string) => {
    const stats = engineRef.current?.getPlaybackStats();
    if (!stats || stats.playedMS < 1000) return;
    void api.recordPlayEvent({
      track_id: stats.trackId,
      played_ms: stats.playedMS,
      completion_ratio: stats.ratio,
      end_reason: endReason,
      client_type: engineRef.current?.isNativeMode() ? 'android' : 'web',
    }).catch(() => {});
  }, []);

  const handlePlaybackFailure = useCallback((rawMsg: string) => {
    if (failHandledForTrackRef.current) return;
    failHandledForTrackRef.current = true;
    clearAutoSkipTimer();

    if (stateRef.current.queue.length <= 1) {
      setErrorMsg(rawMsg);
      return;
    }

    const nextCount = consecutiveFailRef.current + 1;
    consecutiveFailRef.current = nextCount;

    if (nextCount > MAX_CONSECUTIVE_FAILS) {
      setErrorMsg('连续播放失败 5 次，已暂停自动切歌，请检查网络或风控状态');
      return;
    }

    const delaySec = AUTO_SKIP_BACKOFF_SECS[nextCount - 1];
    const title = stateRef.current.currentTrack?.title || rawMsg;
    let remaining = delaySec;
    setErrorMsg(`播放失败：${title} · ${remaining}s 后自动下一首`);

    autoSkipTimerRef.current = window.setInterval(() => {
      remaining -= 1;
      if (remaining <= 0) {
        clearAutoSkipTimer();
        playNextInternalRef.current(false, 'error_skip');
      } else {
        setErrorMsg(`播放失败：${title} · ${remaining}s 后自动下一首`);
      }
    }, 1000);
  }, [clearAutoSkipTimer]);

  const startTrack = useCallback((track: TrackView, opts?: { instantStart?: boolean; queue?: TrackView[]; seekToMS?: number }) => {
    clearAutoSkipTimer();
    failHandledForTrackRef.current = false;
    const prev = stateRef.current.currentTrack;
    const isAdjacentSameCollection =
      prev != null &&
      prev.collection_id === track.collection_id &&
      track.track_no === prev.track_no + 1;
    setErrorMsg(null);
    setCurrentTrack(track);
    pendingStandbyPlayRef.current = false;
    pendingStandbySeekMSRef.current = 0;
    const targetSeekMS =
      opts?.seekToMS &&
      opts.seekToMS > 2000 &&
      (!track.duration_ms || opts.seekToMS < track.duration_ms - 3000)
        ? opts.seekToMS
        : 0;
    setCurrentMS(targetSeekMS);
    setDurationMS(Math.max(0, track.duration_ms || 0));
    currentMSRef.current = targetSeekMS;
    durationMSRef.current = Math.max(0, track.duration_ms || 0);
    lastTimeSyncRef.current = { ms: targetSeekMS, at: performance.now() };
    recordRecentTrackId(track.id);
    void engineRef.current?.loadAndPlay(track, { instantStart: opts?.instantStart, queue: opts?.queue }).then((status) => {
      if (status === 'started') {
        setAwaitingGesture(false);
        reportStarted(track.id);
        if (targetSeekMS > 0) {
          window.setTimeout(() => {
            if (stateRef.current.currentTrack?.id === track.id) {
              setCurrentMS(targetSeekMS);
              engineRef.current?.seekRelativeMS(targetSeekMS);
            }
          }, 350);
        }
        if (!opts?.instantStart) {
          engineRef.current?.applyFadeIn(isAdjacentSameCollection);
        }
      } else if (status === 'blocked') {
        setAwaitingGesture(true);
      }
    }).catch((e) => {
      handlePlaybackFailure(e instanceof Error ? e.message : '播放启动失败');
    });
  }, [clearAutoSkipTimer, handlePlaybackFailure]);

  const replenishRoamQueue = useCallback(
    async (opts?: { playFirstAppended?: boolean }): Promise<TrackView[]> => {
      if (roamingPromiseRef.current) {
        const result = await roamingPromiseRef.current;
        if (opts?.playFirstAppended && result.length > 0) {
          startTrack(result[0]);
        }
        return result;
      }

      const task = (async (): Promise<TrackView[]> => {
        lastReplenishAtRef.current = Date.now();
        const { currentTrack: cur, queue: q } = stateRef.current;
        const ctx = roamContextRef.current;
        const curIdx = cur ? q.findIndex((t) => t.id === cur.id) : -1;

        const excludeIds: string[] = [];
        const exSeen = new Set<string>();
        const pushEx = (id?: string) => {
          if (!id || exSeen.has(id)) return;
          exSeen.add(id);
          excludeIds.push(id);
        };
        if (cur?.id) pushEx(cur.id);
        // Prefer excluding upcoming tracks and recently played tracks in current queue (up to 60 IDs)
        const startWin = curIdx >= 0 ? Math.max(0, curIdx - 25) : Math.max(0, q.length - 60);
        for (let i = startWin; i < q.length && excludeIds.length < 60; i++) {
          pushEx(q[i].id);
        }
        const recentHistory = getRecentTrackIds();
        for (let i = recentHistory.length - 1; i >= 0 && excludeIds.length < 80; i--) {
          pushEx(recentHistory[i]);
        }

        try {
          const res = await api.recommend({
            mode: ctx.mode || 'default',
            vibe: ctx.mode === 'scene' ? ctx.vibe : undefined,
            seed_track_id: ctx.mode === 'similar' ? ctx.seedTrackId || undefined : undefined,
            limit: 20,
            exclude_ids: excludeIds,
          });
          const incoming = res.tracks || [];
          if (incoming.length === 0) {
            if (opts?.playFirstAppended && q.length > 0) {
              startTrack(q[0]);
            }
            return [];
          }

          const latestQueue = stateRef.current.queue;
          const activeId = stateRef.current.currentTrack?.id;
          const activeIdx = activeId ? latestQueue.findIndex((t) => t.id === activeId) : -1;
          // Deduplicate against upcoming tracks + recent 25 tracks (not ancient history)
          const dedupStart =
            activeIdx >= 0 ? Math.max(0, activeIdx - 25) : Math.max(0, latestQueue.length - 25);
          const recentSet = new Set<string>();
          for (let i = dedupStart; i < latestQueue.length; i++) {
            recentSet.add(latestQueue[i].id);
          }
          if (activeId) recentSet.add(activeId);

          let fresh = incoming.filter((t) => !recentSet.has(t.id));
          if (fresh.length === 0) {
            // Tiny library fallback: allow repeating any track except current so infinite roam never stops.
            fresh = incoming.filter((t) => t.id !== activeId);
          }
          if (fresh.length === 0) {
            fresh = incoming.slice(0, 1);
          }

          let merged = [...latestQueue, ...fresh];
          // Bound memory for multi-hour roam sessions while preserving current + 25 history tracks.
          if (merged.length > 100 && activeIdx > 30) {
            const trimCount = Math.min(activeIdx - 25, merged.length - 100);
            if (trimCount > 0) {
              merged = merged.slice(trimCount);
            }
          }

          stateRef.current.queue = merged;
          setQueue(merged);

          if (opts?.playFirstAppended) {
            if (fresh.length > 0) {
              startTrack(fresh[0], merged.length > 0 ? { queue: merged } : undefined);
            } else if (merged.length > 0) {
              startTrack(merged[0], { queue: merged });
            }
          }
          return fresh;
        } catch {
          if (opts?.playFirstAppended) {
            if (q.length > 0) {
              startTrack(q[0]);
            } else {
              engineRef.current?.pause();
            }
          }
          return [];
        } finally {
          roamingPromiseRef.current = null;
        }
      })();

      roamingPromiseRef.current = task;
      return task;
    },
    [startTrack],
  );

  const resolveNextChartTrack = useCallback(
    async (opts?: { playResolved?: boolean }): Promise<TrackView | null> => {
      const ctx = chartContextRef.current;
      if (!ctx || !ctx.items.length) return null;
      if (chartResolvePromiseRef.current) {
        const res = await chartResolvePromiseRef.current;
        if (opts?.playResolved && res) startTrack(res);
        return res;
      }

      const task = (async (): Promise<TrackView | null> => {
        const curId = stateRef.current.currentTrack?.id;
        const curItemIdx = curId
          ? ctx.items.findIndex((it) => it.matched_track_id === curId)
          : -1;
        const existingIds = new Set(stateRef.current.queue.map((t) => t.id));

        // Walk forward from current chart rank looking for the next item not yet in queue
        const ordered: PlatformChartItem[] = [];
        for (let step = 1; step <= ctx.items.length; step++) {
          const i = (curItemIdx + step + ctx.items.length) % ctx.items.length;
          const it = ctx.items[i];
          if (!it.matched_track_id || !existingIds.has(it.matched_track_id)) {
            ordered.push(it);
          }
        }

        // Try up to 3 candidates in case one fails upstream matching
        for (const candidate of ordered.slice(0, 3)) {
          try {
            const res = await api.playChartItem(candidate.id);
            const tr = res.track;
            // Mark matched inside chartContextRef
            ctx.items = ctx.items.map((it) =>
              it.id === candidate.id ? { ...it, matched_track_id: tr.id } : it,
            );
            const latestQ = stateRef.current.queue;
            const merged = latestQ.some((t) => t.id === tr.id) ? latestQ : [...latestQ, tr];
            stateRef.current.queue = merged;
            setQueue(merged);
            if (opts?.playResolved) {
              startTrack(tr, { queue: merged });
            }
            return tr;
          } catch {
            // Try next candidate
          }
        }
        return null;
      })();

      chartResolvePromiseRef.current = task;
      try {
        return await task;
      } finally {
        chartResolvePromiseRef.current = null;
      }
    },
    [startTrack],
  );

  const appendRoamAndPlay = useCallback(async () => {
    await replenishRoamQueue({ playFirstAppended: true });
  }, [replenishRoamQueue]);

  const playNextInternal = useCallback((fromEnded: boolean, endReasonOverride?: string) => {
    const { currentTrack: cur, queue: q, playMode: mode } = stateRef.current;
    if (q.length === 0) {
      if (mode === 'roam') {
        void appendRoamAndPlay();
      }
      return;
    }

    if (fromEnded) {
      reportEvent(mode === 'single_loop' ? 'repeat' : 'completed');
      if (mode === 'single_loop' && cur) {
        startTrack(cur);
        return;
      }
    } else if (endReasonOverride) {
      reportEvent(endReasonOverride);
    } else {
      const stats = engineRef.current?.getPlaybackStats();
      if (stats && stats.ratio >= 0.80) {
        reportEvent('completed');
      } else if (stats && stats.playedMS < 15000) {
        reportEvent('early_skip');
      } else {
        reportEvent('mid_skip');
      }
    }

    if (mode === 'shuffle' && q.length > 1) {
      if (cur?.id && shuffleHistoryRef.current[shuffleHistoryRef.current.length - 1] !== cur.id) {
        shuffleHistoryRef.current.push(cur.id);
        if (shuffleHistoryRef.current.length > 100) {
          shuffleHistoryRef.current.shift();
        }
      }
      const qIds = new Set(q.map((t) => t.id));
      let bag = shuffleBagRef.current.filter((id) => qIds.has(id) && id !== cur?.id);
      if (bag.length === 0) {
        bag = buildShuffleBag(q, cur?.id);
      }
      const nextId = bag.shift();
      shuffleBagRef.current = bag;
      const nextTrack = q.find((t) => t.id === nextId) || q[0];
      startTrack(nextTrack);
      return;
    }

    const idx = q.findIndex((t) => t.id === cur?.id);
    if (idx === -1) {
      startTrack(q[0]);
      return;
    }
    if (idx + 1 < q.length) {
      startTrack(q[idx + 1]);
      return;
    }
    if (chartContextRef.current && mode !== 'single_loop' && mode !== 'shuffle') {
      void resolveNextChartTrack({ playResolved: true }).then((tr) => {
        if (!tr && q.length > 0) {
          startTrack(q[0]);
        }
      });
    } else if (mode === 'roam') {
      void appendRoamAndPlay();
    } else if (mode === 'list_loop' || mode === 'single_loop') {
      startTrack(q[0]);
    } else {
      engineRef.current?.pause();
    }
  }, [appendRoamAndPlay, reportEvent, resolveNextChartTrack, startTrack]);

  playNextInternalRef.current = playNextInternal;

  const playPrevInternal = useCallback(() => {
    const { currentTrack: cur, queue: q, playMode: mode } = stateRef.current;
    if (q.length === 0) return;
    if (mode === 'shuffle' && q.length > 1) {
      while (shuffleHistoryRef.current.length > 0) {
        const prevId = shuffleHistoryRef.current.pop();
        if (!prevId || prevId === cur?.id) continue;
        const found = q.find((t) => t.id === prevId);
        if (found) {
          startTrack(found);
          return;
        }
      }
    }
    const idx = q.findIndex((t) => t.id === cur?.id);
    if (idx <= 0) {
      startTrack(q[q.length - 1]);
    } else {
      startTrack(q[idx - 1]);
    }
  }, [startTrack]);

  useEffect(() => {
    const engine = new AudioEngine({
      onTimeUpdate: (cur, dur) => {
        const effectiveDur =
          dur > 0 ? dur : Math.max(0, stateRef.current.currentTrack?.duration_ms || 0);
        currentMSRef.current = cur;
        durationMSRef.current = effectiveDur;
        lastTimeSyncRef.current = { ms: cur, at: performance.now() };
        if (typeof document === 'undefined' || !document.hidden) {
          setCurrentMS(cur);
          setDurationMS(effectiveDur);
        }
        if (isDesktop) {
          const ov = desktopOverlayRef.current;
          const snap = computeDesktopLyricSnapshot(
            desktopLyricLinesRef.current,
            cur,
            effectiveDur,
          );
          if (snap.active_line_index !== lastPublishedActiveLineRef.current) {
            lastPublishedActiveLineRef.current = snap.active_line_index;
            if (ov.lyrics_visible || ov.mini_visible) {
              publishDesktopStateRef.current(cur);
            }
          }
        }
      },
      onPlayStateChange: setIsPlaying,
      onTrackEnded: () => playNextInternal(true),
      onNext: () => {
        clearAutoSkipTimer();
        consecutiveFailRef.current = 0;
        playNextInternal(false);
      },
      onPrev: () => {
        clearAutoSkipTimer();
        consecutiveFailRef.current = 0;
        playPrevInternal();
      },
      onError: (msg) => handlePlaybackFailure(msg),
      onExternalTrackChange: (trackId) => {
        const match = stateRef.current.queue.find((t) => t.id === trackId);
        if (match) {
          const prevStats = engineRef.current?.getPlaybackStats();
          if (prevStats && prevStats.trackId !== trackId && prevStats.playedMS >= 3000) {
            reportEvent('completed');
          }
          clearAutoSkipTimer();
          failHandledForTrackRef.current = false;
          setErrorMsg(null);
          setCurrentTrack(match);
          setCurrentMS(0);
          setDurationMS(Math.max(0, match.duration_ms || 0));
          recordRecentTrackId(match.id);
          reportStarted(match.id);
        }
      },
    });
    engine.setVolume(volume);
    engine.setReplayGainEnabled(replayGain);
    engine.setCrossfadeSec(crossfadeSec);
    engine.setPlayMode(stateRef.current.playMode);
    engineRef.current = engine;
    return () => {
      clearAutoSkipTimer();
      engine.dispose();
      engineRef.current = null;
    };
    // Initial audio options are synchronized by dedicated handlers after mount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playNextInternal, playPrevInternal, clearAutoSkipTimer, handlePlaybackFailure]);

  // Reset consecutive failure count after steady playback (>= 2s)
  useEffect(() => {
    if (isPlaying && currentMS >= 2000) {
      if (consecutiveFailRef.current > 0) {
        consecutiveFailRef.current = 0;
      }
      failHandledForTrackRef.current = false;
      clearAutoSkipTimer();
    }
  }, [isPlaying, currentMS, clearAutoSkipTimer]);

  // Keep native audio shell queue & playMode in sync (no-op in regular browsers)
  useEffect(() => {
    engineRef.current?.syncQueue(queue, currentTrack?.id);
  }, [queue, currentTrack?.id]);

  useEffect(() => {
    engineRef.current?.setPlayMode(playMode);
  }, [playMode]);

  // Persist last playback session snapshot
  useEffect(() => {
    if (!currentTrack) return;
    saveLastSession(currentTrack, queue);
  }, [currentTrack, queue]);

  // 汽水-style instant open-to-autoplay:
  // 1) Immediately restore localStorage snapshot at t=0
  const restoredLocalRef = useRef(false);
  const bootstrappedRef = useRef(false);
  const pendingStandbyPlayRef = useRef(false);
  const pendingStandbySeekMSRef = useRef(0);
  useEffect(() => {
    const session = loadLastSession();
    if (!session) return;
    const list =
      session.queue.length > 0
        ? session.queue
        : session.currentTrack
          ? [session.currentTrack]
          : [];
    const recentIds = getRecentTrackIds();
    const recentLast6 = new Set(recentIds.slice(-6));
    let preferred: TrackView | null = null;
    if (stateRef.current.playMode === 'roam') {
      const freshCached = list.filter(
        (t) => (t.cached || t.asset_cached) && !recentLast6.has(t.id),
      );
      if (freshCached.length > 0) {
        preferred = freshCached[Math.floor(Math.random() * freshCached.length)];
      } else {
        const altCached = list.filter(
          (t) => (t.cached || t.asset_cached) && t.id !== session.currentTrack?.id,
        );
        if (altCached.length > 0) {
          preferred = altCached[Math.floor(Math.random() * altCached.length)];
        }
      }
    }
    if (!preferred) {
      preferred =
        (session.currentTrack && (session.currentTrack.cached || session.currentTrack.asset_cached)
          ? session.currentTrack
          : list.find((t) => t.cached || t.asset_cached)) ||
        session.currentTrack ||
        list[0] ||
        null;
    }
    if (preferred) {
      restoredLocalRef.current = true;
      const nextQueue = list.some((t) => t.id === preferred.id) ? list : [preferred, ...list];
      setQueue(nextQueue);
      if (getAutoPlayOnOpen()) {
        startTrack(preferred, { instantStart: true });
      } else {
        pendingStandbyPlayRef.current = true;
        setCurrentTrack(preferred);
        setCurrentMS(0);
        setDurationMS(Math.max(0, preferred.duration_ms || 0));
      }
    }
  }, [startTrack]);

  // 2) Gate /api/v1/playback/bootstrap behind !authLoading so AuthProvider mints the single guest cookie first
  useEffect(() => {
    if (authLoading || bootstrappedRef.current) return;
    bootstrappedRef.current = true;

    void api
      .playbackBootstrap(getRecentTrackIds())
      .then((res) => {
        if (!engineRef.current) return;
        const fresh = res.tracks || [];
        if (fresh.length === 0) return;
        if (res.first_lyrics) {
          setCachedLyrics(fresh[0].id, res.first_lyrics);
        }
        if (fresh[0].cover_url && fresh[0].cover_url !== '/icon.svg') {
          const src = coverUrl(fresh[0].cover_url);
          if (src && src !== '/icon.svg' && !preloadedCoversRef.current.has(src)) {
            preloadedCoversRef.current.add(src);
            const img = new Image();
            img.decoding = 'async';
            img.src = src;
          }
        }
        if (!restoredLocalRef.current && !stateRef.current.currentTrack) {
          setQueue(fresh);
          if (getAutoPlayOnOpen()) {
            startTrack(fresh[0], { instantStart: true });
          } else {
            pendingStandbyPlayRef.current = true;
            setCurrentTrack(fresh[0]);
            setCurrentMS(0);
            setDurationMS(Math.max(0, fresh[0].duration_ms || 0));
          }
        } else if (stateRef.current.playMode === 'roam' && stateRef.current.currentTrack) {
          // Refresh the upcoming roam tail instead of keeping 20 stale songs from localStorage.
          const cur = stateRef.current.currentTrack;
          const prevQ = stateRef.current.queue;
          const curIdx = prevQ.findIndex((t) => t.id === cur.id);
          const history =
            curIdx > 0 ? prevQ.slice(Math.max(0, curIdx - 2), curIdx) : [];
          const seen = new Set<string>([cur.id, ...history.map((t) => t.id)]);
          const freshTail = fresh.filter((t) => {
            if (seen.has(t.id)) return false;
            seen.add(t.id);
            return true;
          });
          const merged = [...history, cur, ...freshTail];
          stateRef.current.queue = merged;
          setQueue(merged);
        } else {
          setQueue((prev) => {
            const activeId = stateRef.current.currentTrack?.id;
            const seen = new Set(prev.map((t) => t.id));
            const merged = [...prev];
            for (const tr of fresh) {
              if (tr.id !== activeId && !seen.has(tr.id)) {
                seen.add(tr.id);
                merged.push(tr);
              }
            }
            return merged;
          });
        }
      })
      .catch(() => {
        // Ignore bootstrap failures cleanly; user can pick tracks manually.
      });
  }, [authLoading, startTrack]);

  // One-shot global gesture unlock for browsers blocking autoplay (NotAllowedError)
  useEffect(() => {
    if (!awaitingGesture) return;
    const cleanup = () => {
      window.removeEventListener('pointerdown', unlock, true);
      window.removeEventListener('touchstart', unlock, true);
      window.removeEventListener('keydown', unlock, true);
    };
    const unlock = () => {
      cleanup();
      justUnlockedAtRef.current = Date.now();
      setAwaitingGesture(false);
      void engineRef.current
        ?.resumeFromGesture()
        .catch((err) => {
          handlePlaybackFailure(err instanceof Error ? err.message : '播放启动失败');
        });
    };
    window.addEventListener('pointerdown', unlock, true);
    window.addEventListener('touchstart', unlock, true);
    window.addEventListener('keydown', unlock, true);
    return cleanup;
  }, [awaitingGesture, handlePlaybackFailure]);

  const preloadedCoversRef = useRef<Set<string>>(new Set());

  // Proactive background refill for active Hot Chart queue (resolves next unmatched chart song).
  useEffect(() => {
    const ctx = chartContextRef.current;
    if (authLoading || !ctx || !currentTrack || queue.length === 0) return;
    if (playMode === 'single_loop') return;
    const curIdx = queue.findIndex((t) => t.id === currentTrack.id);
    const remaining = curIdx >= 0 ? queue.length - 1 - curIdx : 0;
    if (remaining > 2) return;
    const existingIds = new Set(queue.map((t) => t.id));
    const hasMore = ctx.items.some(
      (it) => !it.matched_track_id || !existingIds.has(it.matched_track_id),
    );
    if (!hasMore || chartResolvePromiseRef.current) return;
    const timer = window.setTimeout(() => {
      if (chartContextRef.current === ctx && !chartResolvePromiseRef.current) {
        void resolveNextChartTrack({ playResolved: false });
      }
    }, 800);
    return () => window.clearTimeout(timer);
  }, [currentTrack?.id, queue, playMode, authLoading, resolveNextChartTrack]);

  // Proactive infinite refill whenever Roam queue has <= 5 upcoming tracks left.
  useEffect(() => {
    if (authLoading || chartContextRef.current || playMode !== 'roam' || !currentTrack || queue.length === 0) return;
    const curIdx = queue.findIndex((t) => t.id === currentTrack.id);
    const remaining = curIdx >= 0 ? queue.length - 1 - curIdx : 0;
    if (remaining > 5) return;
    if (roamingPromiseRef.current) return;
    const elapsed = Date.now() - lastReplenishAtRef.current;
    if (elapsed < 2000) {
      const waitTimer = window.setTimeout(() => {
        if (stateRef.current.playMode === 'roam' && !roamingPromiseRef.current) {
          void replenishRoamQueue();
        }
      }, 2000 - elapsed);
      return () => window.clearTimeout(waitTimer);
    }
    void replenishRoamQueue();
  }, [currentTrack?.id, queue.length, playMode, authLoading, replenishRoamQueue]);

  // Lookahead prefetch (server-side) & HTTP byte-range + cover + lyrics warm (client-side)
  useEffect(() => {
    const upcoming = getUpcomingTracks(currentTrack, queue, playMode, 3);
    const nextTrack = upcoming[0] ?? null;
    engineRef.current?.warmUpcomingTracks(upcoming);

    if (nextTrack && nextTrack.cover_url && nextTrack.cover_url !== '/icon.svg') {
      const src = coverUrl(nextTrack.cover_url);
      if (src && src !== '/icon.svg' && !preloadedCoversRef.current.has(src)) {
        if (preloadedCoversRef.current.size >= 40) {
          preloadedCoversRef.current.clear();
        }
        preloadedCoversRef.current.add(src);
        const img = new Image();
        img.decoding = 'async';
        img.src = src;
      }
    }

    if (upcoming.length === 0) return;
    const ids = upcoming.map((t) => t.id);
    const nextId = nextTrack?.id;
    const timer = window.setTimeout(() => {
      void api.prefetchTracks(ids).catch(() => {});
      if (nextId && getCachedLyrics(nextId) === undefined) {
        void api
          .getLyrics(nextId)
          .then((r) => {
            setCachedLyrics(nextId, r.lyrics);
          })
          .catch(() => {});
      }
    }, 1000);
    return () => window.clearTimeout(timer);
  }, [currentTrack?.id, queue, playMode]);

  // Global transport keyboard shortcuts (Space, ArrowLeft/Right, Ctrl/Cmd+Arrows, M)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      const tag = target?.tagName;
      if (
        tag === 'INPUT' ||
        tag === 'TEXTAREA' ||
        tag === 'SELECT' ||
        target?.isContentEditable
      ) {
        return;
      }
      const mod = e.ctrlKey || e.metaKey;
      if (e.code === 'Space' && !mod && !e.altKey) {
        e.preventDefault();
        togglePlayRef.current();
      } else if (e.code === 'ArrowRight' && mod && !e.altKey) {
        e.preventDefault();
        nextRef.current();
      } else if (e.code === 'ArrowLeft' && mod && !e.altKey) {
        e.preventDefault();
        prevRef.current();
      } else if (e.code === 'ArrowUp' && mod && !e.altKey) {
        e.preventDefault();
        setVolumeRef.current(Math.min(1, Number((volumeRef.current + 0.05).toFixed(2))));
      } else if (e.code === 'ArrowDown' && mod && !e.altKey) {
        e.preventDefault();
        setVolumeRef.current(Math.max(0, Number((volumeRef.current - 0.05).toFixed(2))));
      } else if (e.code === 'ArrowRight' && !mod && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        seekRef.current(currentMSRef.current + 5000);
      } else if (e.code === 'ArrowLeft' && !mod && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        seekRef.current(Math.max(0, currentMSRef.current - 5000));
      } else if (e.code === 'KeyM' && !mod && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        if (volumeRef.current > 0.01) {
          lastNonZeroVolumeRef.current = volumeRef.current;
          setVolumeRef.current(0);
        } else {
          setVolumeRef.current(lastNonZeroVolumeRef.current || 0.75);
        }
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const playTrack = useCallback(
    (
      track: TrackView,
      list?: TrackView[],
      opts?: {
        roamContext?: RoamContext;
        forceRoam?: boolean;
        forcePlayMode?: PlayMode;
        preserveRoam?: boolean;
        chartContext?: ChartContext;
      },
    ) => {
      clearAutoSkipTimer();
      setAwaitingGesture(false);
      consecutiveFailRef.current = 0;
      if (opts?.chartContext) {
        chartContextRef.current = opts.chartContext;
      } else {
        chartContextRef.current = null;
      }
      if (opts?.roamContext) {
        roamContextRef.current = opts.roamContext;
      }
      if (opts?.forceRoam) {
        stateRef.current.playMode = 'roam';
        setPlayModeState('roam');
        savePlayMode('roam');
      } else if (opts?.forcePlayMode) {
        stateRef.current.playMode = opts.forcePlayMode;
        setPlayModeState(opts.forcePlayMode);
        savePlayMode(opts.forcePlayMode);
        if (opts.forcePlayMode === 'shuffle' && list && list.length > 0) {
          shuffleHistoryRef.current = [];
          shuffleBagRef.current = buildShuffleBag(list, track.id);
        }
      } else if (!opts?.preserveRoam && stateRef.current.playMode === 'roam') {
        // Playing from charts, playlists, library, or search exits Roam radio
        // into normal list_loop so the chart/playlist queue isn't hijacked as Roam.
        stateRef.current.playMode = 'list_loop';
        setPlayModeState('list_loop');
        savePlayMode('list_loop');
      }
      if (list && list.length > 0) {
        setQueue(list);
        shuffleHistoryRef.current = [];
        shuffleBagRef.current = buildShuffleBag(list, track.id);
      } else {
        setQueue((prev) => {
          const next = prev.some((t) => t.id === track.id) ? prev : [...prev, track];
          if (shuffleBagRef.current.length === 0) {
            shuffleBagRef.current = buildShuffleBag(next, track.id);
          }
          return next;
        });
      }
      startTrack(track, list && list.length > 0 ? { queue: list } : undefined);
    },
    [clearAutoSkipTimer, startTrack],
  );

  const togglePlay = useCallback(() => {
    if (Date.now() - justUnlockedAtRef.current < 400) return;
    clearAutoSkipTimer();
    setAwaitingGesture(false);
    consecutiveFailRef.current = 0;
    failHandledForTrackRef.current = false;
    if (pendingStandbyPlayRef.current && stateRef.current.currentTrack) {
      const seekMS = pendingStandbySeekMSRef.current;
      pendingStandbyPlayRef.current = false;
      pendingStandbySeekMSRef.current = 0;
      startTrack(stateRef.current.currentTrack, {
        queue: stateRef.current.queue,
        seekToMS: seekMS > 2000 ? seekMS : undefined,
      });
      return;
    }
    void engineRef.current?.togglePlay();
  }, [clearAutoSkipTimer, startTrack]);

  const resolveCastTrackInQueue = useCallback(
    (track: CastTrackHint | null, queueIndex?: number): TrackView | null => {
      const q = stateRef.current.queue;
      if (track?.id) {
        const byId = q.find((t) => t.id === track.id);
        if (byId) return byId;
      }
      if (track?.title) {
        const tNorm = track.title.trim().toLowerCase();
        const aNorm = (track.artist || '').trim().toLowerCase();
        const exact = q.find(
          (t) =>
            t.title.trim().toLowerCase() === tNorm &&
            (!aNorm || (t.artist || '').trim().toLowerCase() === aNorm),
        );
        if (exact) return exact;
      }
      if (
        typeof queueIndex === 'number' &&
        queueIndex >= 0 &&
        queueIndex < q.length
      ) {
        const byIdx = q[queueIndex];
        if (!track?.title || byIdx.title.trim().toLowerCase() === track.title.trim().toLowerCase()) {
          return byIdx;
        }
      }
      return stateRef.current.currentTrack;
    },
    [],
  );

  const syncFromCast = useCallback(
    (
      track: CastTrackHint | null,
      opts?: { queueIndex?: number; positionMS?: number; durationMS?: number },
    ) => {
      const matched = resolveCastTrackInQueue(track, opts?.queueIndex);
      if (!matched) return;
      const changed = stateRef.current.currentTrack?.id !== matched.id;
      if (changed) {
        stateRef.current.currentTrack = matched;
        setCurrentTrack(matched);
        recordRecentTrackId(matched.id);
      }
      // Mark standby so native ExoPlayer loads the synced track C (not stale track A)
      // when user later taps play or returns to local playback.
      pendingStandbyPlayRef.current = true;
      const posMS = Math.max(0, Math.round(opts?.positionMS || 0));
      const durMS = Math.max(0, Math.round(opts?.durationMS || matched.duration_ms || 0));
      pendingStandbySeekMSRef.current = posMS;
      if (!document.hidden) {
        if (posMS > 0 || changed) setCurrentMS(posMS);
        if (durMS > 0) setDurationMS(durMS);
      }
    },
    [resolveCastTrackInQueue],
  );

  const resumeFromCast = useCallback(
    (
      track: CastTrackHint | null,
      opts?: { queueIndex?: number; positionMS?: number },
    ) => {
      const target = resolveCastTrackInQueue(track, opts?.queueIndex);
      if (!target) return;
      const seekMS =
        opts?.positionMS && opts.positionMS > 2000
          ? opts.positionMS
          : pendingStandbySeekMSRef.current;
      pendingStandbyPlayRef.current = false;
      pendingStandbySeekMSRef.current = 0;
      startTrack(target, {
        queue: stateRef.current.queue,
        seekToMS: seekMS > 2000 ? seekMS : undefined,
      });
    },
    [resolveCastTrackInQueue, startTrack],
  );

  const handleManualNext = useCallback(() => {
    clearAutoSkipTimer();
    setAwaitingGesture(false);
    consecutiveFailRef.current = 0;
    const wasStandby = pendingStandbyPlayRef.current;
    pendingStandbyPlayRef.current = false;
    pendingStandbySeekMSRef.current = 0;
    const { currentTrack: cur, queue: q, playMode: mode } = stateRef.current;
    if (!wasStandby && engineRef.current?.isNativeMode() && q.length > 0) {
      const idx = q.findIndex((t) => t.id === cur?.id);
      if (idx >= q.length - 1) {
        if (chartContextRef.current && mode !== 'single_loop' && mode !== 'shuffle') {
          void resolveNextChartTrack({ playResolved: true }).then((tr) => {
            if (!tr) engineRef.current?.skipNext();
          });
          return;
        }
        if (mode === 'roam') {
          void appendRoamAndPlay();
          return;
        }
      }
      engineRef.current.skipNext();
      return;
    }
    playNextInternal(false);
  }, [appendRoamAndPlay, clearAutoSkipTimer, playNextInternal, resolveNextChartTrack]);

  const handleManualPrev = useCallback(() => {
    clearAutoSkipTimer();
    setAwaitingGesture(false);
    consecutiveFailRef.current = 0;
    const wasStandby = pendingStandbyPlayRef.current;
    pendingStandbyPlayRef.current = false;
    pendingStandbySeekMSRef.current = 0;
    if (!wasStandby && engineRef.current?.isNativeMode() && stateRef.current.queue.length > 0) {
      engineRef.current.skipPrev();
      return;
    }
    playPrevInternal();
  }, [clearAutoSkipTimer, playPrevInternal]);

  const clearError = useCallback(() => {
    clearAutoSkipTimer();
    setErrorMsg(null);
  }, [clearAutoSkipTimer]);

  const seek = useCallback((ms: number) => {
    const clamped = Math.max(0, Math.round(ms));
    currentMSRef.current = clamped;
    lastTimeSyncRef.current = { ms: clamped, at: performance.now() };
    setCurrentMS(clamped);
    engineRef.current?.seekRelativeMS(clamped);
    publishDesktopStateRef.current(clamped);
  }, []);

  const setVolume = useCallback((v: number) => {
    const clamped = Math.max(0, Math.min(1, v));
    if (clamped > 0.01) {
      lastNonZeroVolumeRef.current = clamped;
    }
    volumeRef.current = clamped;
    setVolState(clamped);
    engineRef.current?.setVolume(clamped);
  }, []);

  const playNextInQueue = useCallback(
    (track: TrackView) => {
      const { currentTrack: cur, queue: q } = stateRef.current;
      if (!cur || q.length === 0) {
        playTrack(track, [track]);
        return;
      }
      if (cur.id === track.id) return;
      const filtered = q.filter((t) => t.id !== track.id);
      const curIdx = filtered.findIndex((t) => t.id === cur.id);
      const insertAt = curIdx >= 0 ? curIdx + 1 : 0;
      const merged = [...filtered.slice(0, insertAt), track, ...filtered.slice(insertAt)];
      stateRef.current.queue = merged;
      setQueue(merged);
    },
    [playTrack],
  );

  const addToQueueEnd = useCallback(
    (track: TrackView) => {
      const { currentTrack: cur, queue: q } = stateRef.current;
      if (!cur || q.length === 0) {
        playTrack(track, [track]);
        return;
      }
      if (cur.id === track.id) return;
      const filtered = q.filter((t) => t.id !== track.id);
      const merged = [...filtered, track];
      stateRef.current.queue = merged;
      setQueue(merged);
    },
    [playTrack],
  );

  const playQueueIndex = useCallback(
    (index: number) => {
      const q = stateRef.current.queue;
      if (!Number.isFinite(index) || index < 0 || index >= q.length) return;
      const target = q[index];
      if (!target) return;
      playTrack(target, q, { preserveRoam: true });
    },
    [playTrack],
  );

  const setPlayMode = useCallback((mode: PlayMode) => {
    stateRef.current.playMode = mode;
    setPlayModeState(mode);
    savePlayMode(mode);
    if (mode === 'shuffle') {
      shuffleHistoryRef.current = [];
      shuffleBagRef.current = buildShuffleBag(
        stateRef.current.queue,
        stateRef.current.currentTrack?.id,
      );
    }
  }, []);

  const cyclePlayMode = useCallback((): PlayMode => {
    const idx = PLAY_MODE_ORDER.indexOf(stateRef.current.playMode);
    const next = PLAY_MODE_ORDER[(idx + 1) % PLAY_MODE_ORDER.length];
    setPlayMode(next);
    return next;
  }, [setPlayMode]);

  const toggleRepeat = useCallback(() => {
    cyclePlayMode();
  }, [cyclePlayMode]);

  const toggleShuffle = useCallback(() => {
    const next: PlayMode = stateRef.current.playMode === 'shuffle' ? 'roam' : 'shuffle';
    setPlayMode(next);
  }, [setPlayMode]);

  const toggleReplayGain = useCallback(() => {
    setReplayGain((prev) => {
      const next = !prev;
      engineRef.current?.setReplayGainEnabled(next);
      return next;
    });
  }, []);

  const setCrossfadeSec = useCallback((sec: number) => {
    setCrossfadeState(sec);
    engineRef.current?.setCrossfadeSec(sec);
  }, []);

  const updateTrackInQueue = useCallback((id: string, patch: Partial<TrackView>) => {
    setQueue((q) => q.map((t) => (t.id === id ? { ...t, ...patch } : t)));
    setCurrentTrack((cur) => (cur && cur.id === id ? { ...cur, ...patch } : cur));
    const cur = stateRef.current.currentTrack;
    if (cur && cur.id === id) {
      engineRef.current?.updateTrackMetadata({ ...cur, ...patch });
    }
  }, []);

  const toggleStarCurrent = useCallback(async () => {
    const cur = stateRef.current.currentTrack;
    if (!cur) return;
    const next = !cur.is_starred;
    await api.starTrack(cur.id, next);
    updateTrackInQueue(cur.id, { is_starred: next });
  }, [updateTrackInQueue]);

  const toggleDesktopLyrics = useCallback(async (): Promise<boolean> => {
    if (!isDesktop) return false;
    const visible = await desktopBridge.toggleDesktopLyrics();
    setDesktopOverlay((prev) => ({ ...prev, lyrics_visible: visible }));
    if (visible) {
      publishDesktopStateRef.current();
    }
    return visible;
  }, [isDesktop]);

  const toggleMiniPlayer = useCallback(async (): Promise<boolean> => {
    if (!isDesktop) return false;
    const visible = await desktopBridge.toggleMiniPlayer();
    setDesktopOverlay((prev) => ({ ...prev, mini_visible: visible }));
    if (visible) {
      publishDesktopStateRef.current();
    }
    return visible;
  }, [isDesktop]);

  const setLyricsLocked = useCallback(
    async (locked: boolean): Promise<void> => {
      if (!isDesktop) return;
      await desktopBridge.setLyricsLocked(locked);
      setDesktopOverlay((prev) => ({ ...prev, lyrics_locked: locked }));
    },
    [isDesktop],
  );

  // Refs for stable shortcut & IPC command dispatch
  const togglePlayRef = useRef(togglePlay);
  togglePlayRef.current = togglePlay;
  const nextRef = useRef(handleManualNext);
  nextRef.current = handleManualNext;
  const prevRef = useRef(handleManualPrev);
  prevRef.current = handleManualPrev;
  const seekRef = useRef(seek);
  seekRef.current = seek;
  const setVolumeRef = useRef(setVolume);
  setVolumeRef.current = setVolume;
  const toggleStarCurrentRef = useRef(toggleStarCurrent);
  toggleStarCurrentRef.current = toggleStarCurrent;
  const cyclePlayModeRef = useRef(cyclePlayMode);
  cyclePlayModeRef.current = cyclePlayMode;
  const playQueueIndexRef = useRef(playQueueIndex);
  playQueueIndexRef.current = playQueueIndex;

  // Build and publish DesktopPlaybackState to MyGo backend
  const buildDesktopState = useCallback((overrideMS?: number): DesktopPlaybackState => {
    const { currentTrack: cur, queue: q, playMode: mode } = stateRef.current;
    const curMS = Math.max(0, Math.round(overrideMS ?? currentMSRef.current));
    const durMS = Math.max(0, Math.round(durationMSRef.current || cur?.duration_ms || 0));
    const lines = desktopLyricLinesRef.current;
    const lyricSnap = computeDesktopLyricSnapshot(lines, curMS, durMS);
    lastPublishedActiveLineRef.current = lyricSnap.active_line_index;

    const desktopQueue: DesktopQueueItem[] = q.slice(0, 120).map((t) => ({
      id: t.id,
      title: t.title,
      artist: t.artist || '',
      cover_url: t.cover_url ? coverUrl(t.cover_url) : '',
      duration_ms: Math.max(0, Math.round(t.duration_ms || 0)),
    }));
    const queueIndex = cur ? desktopQueue.findIndex((item) => item.id === cur.id) : -1;

    return {
      track_id: cur?.id || '',
      title: cur?.title || '',
      artist: cur?.artist || '',
      album: cur?.collection_title || cur?.album || '',
      cover_url: cur?.cover_url ? coverUrl(cur.cover_url) : '',
      is_playing: isPlayingRef.current,
      current_ms: curMS,
      duration_ms: durMS,
      volume: Math.max(0, Math.min(1, Number(volumeRef.current.toFixed(3)))),
      play_mode: mode,
      is_starred: Boolean(cur?.is_starred),
      current_line: lyricSnap.current_line,
      current_trans: lyricSnap.current_trans,
      next_line: lyricSnap.next_line,
      line_progress: lyricSnap.line_progress,
      active_line_index: lyricSnap.active_line_index,
      lyrics: lines,
      queue: desktopQueue,
      queue_index: queueIndex,
      updated_at: Date.now(),
    };
  }, []);

  const publishDesktopState = useCallback(
    (overrideMS?: number) => {
      if (!isDesktop) return;
      void desktopBridge.publishState(buildDesktopState(overrideMS));
    },
    [isDesktop, buildDesktopState],
  );
  publishDesktopStateRef.current = publishDesktopState;

  // Hydrate MyGo Desktop info & subscribe to bidirectional IPC events
  useEffect(() => {
    if (!isDesktop) return;
    let cancelled = false;

    void desktopBridge.getInfo().then((info) => {
      if (cancelled) return;
      setDesktopInfo(info);
      setDesktopOverlay(normalizeOverlayState(info));
      publishDesktopStateRef.current();
    });

    const offOverlay = desktopBridge.onOverlayState((nextOverlay) => {
      const prev = desktopOverlayRef.current;
      setDesktopOverlay(nextOverlay);
      if (
        (!prev.lyrics_visible && nextOverlay.lyrics_visible) ||
        (!prev.mini_visible && nextOverlay.mini_visible)
      ) {
        publishDesktopStateRef.current();
      }
    });

    const offCommand = desktopBridge.onCommand((cmd: DesktopCommand) => {
      if (!cmd || !cmd.action) return;
      switch (cmd.action) {
        case 'play':
          if (!isPlayingRef.current) {
            togglePlayRef.current();
          }
          break;
        case 'pause':
          if (isPlayingRef.current) {
            engineRef.current?.pause();
          }
          break;
        case 'toggle':
          togglePlayRef.current();
          break;
        case 'next':
          nextRef.current();
          break;
        case 'prev':
          prevRef.current();
          break;
        case 'seek':
          if (typeof cmd.value === 'number' && Number.isFinite(cmd.value)) {
            seekRef.current(cmd.value);
          }
          break;
        case 'volume':
          if (typeof cmd.value === 'number' && Number.isFinite(cmd.value)) {
            setVolumeRef.current(cmd.value);
          }
          break;
        case 'toggle_star':
          void toggleStarCurrentRef.current();
          break;
        case 'cycle_mode':
          cyclePlayModeRef.current();
          break;
        case 'play_index':
          if (typeof cmd.value === 'number' && Number.isFinite(cmd.value)) {
            playQueueIndexRef.current(Math.round(cmd.value));
          } else if (cmd.track_id) {
            const idx = stateRef.current.queue.findIndex((t) => t.id === cmd.track_id);
            if (idx >= 0) playQueueIndexRef.current(idx);
          }
          break;
        case 'open_lyrics':
          void desktopBridge.showMain();
          setDesktopOpenLyricsSeq((n) => n + 1);
          break;
        case 'open_search':
          void desktopBridge.showMain();
          setDesktopOpenSearchSeq((n) => n + 1);
          break;
        default:
          break;
      }
    });

    return () => {
      cancelled = true;
      offOverlay();
      offCommand();
    };
  }, [isDesktop]);

  // Keep desktop lyric lines synced with currentTrack + shared lyrics cache
  useEffect(() => {
    if (!isDesktop) return;
    const trackId = currentTrack?.id;
    if (!trackId) {
      desktopLyricLinesRef.current = [];
      lastPublishedActiveLineRef.current = -2;
      publishDesktopState();
      return;
    }

    const applyLyric = (rec: LyricRecord | null | undefined) => {
      desktopLyricLinesRef.current = parseLyricsForDesktop(rec);
      lastPublishedActiveLineRef.current = -2;
      publishDesktopState();
    };

    const cached = getCachedLyrics(trackId);
    if (cached !== undefined) {
      applyLyric(cached);
    } else {
      desktopLyricLinesRef.current = [];
      let cancelled = false;
      void api
        .getLyrics(trackId)
        .then((res) => {
          setCachedLyrics(trackId, res.lyrics);
          if (!cancelled && stateRef.current.currentTrack?.id === trackId) {
            applyLyric(res.lyrics);
          }
        })
        .catch(() => {
          if (!cancelled && stateRef.current.currentTrack?.id === trackId) {
            applyLyric(null);
          }
        });
      const unsub = subscribeLyricsCache((changedId, rec) => {
        if (changedId === trackId) {
          applyLyric(rec);
        }
      });
      return () => {
        cancelled = true;
        unsub();
      };
    }

    return subscribeLyricsCache((changedId, rec) => {
      if (changedId === trackId) {
        applyLyric(rec);
      }
    });
  }, [isDesktop, currentTrack?.id, publishDesktopState]);

  // Publish immediately on discrete playback / metadata / queue changes + sync window title
  useEffect(() => {
    if (!isDesktop) return;
    publishDesktopState();
    const title = currentTrack
      ? `${currentTrack.title}${currentTrack.artist ? ` - ${currentTrack.artist}` : ''} · XMusic`
      : 'XMusic';
    void desktopBridge.window.setTitle(title);
  }, [
    isDesktop,
    currentTrack,
    isPlaying,
    durationMS,
    volume,
    playMode,
    queue,
    publishDesktopState,
  ]);

  // Throttled ~150ms lyric/progress sync while playing & at least one overlay window is visible
  const overlayVisible = desktopOverlay.lyrics_visible || desktopOverlay.mini_visible;
  useEffect(() => {
    if (!isDesktop || !isPlaying || !overlayVisible) return;
    lastTimeSyncRef.current = { ms: currentMSRef.current, at: performance.now() };
    const timer = window.setInterval(() => {
      const sync = lastTimeSyncRef.current;
      const elapsed = sync.at > 0 ? Math.min(800, Math.max(0, performance.now() - sync.at)) : 0;
      const dur = durationMSRef.current;
      const liveMS = dur > 0 ? Math.min(dur, sync.ms + elapsed) : sync.ms + elapsed;
      publishDesktopStateRef.current(liveMS);
    }, 150);
    return () => window.clearInterval(timer);
  }, [isDesktop, isPlaying, overlayVisible]);

  return (
    <PlayerContext.Provider
      value={{
        currentTrack,
        queue,
        isPlaying,
        currentMS,
        durationMS,
        volume,
        playMode,
        playModeLabel: PLAY_MODE_LABELS[playMode],
        repeatMode,
        shuffle,
        replayGain,
        crossfadeSec,
        awaitingGesture,
        errorMsg,
        isDesktop,
        desktopInfo,
        desktopOverlay,
        desktopOpenLyricsSeq,
        desktopOpenSearchSeq,
        playTrack,
        playNextInQueue,
        addToQueueEnd,
        playQueueIndex,
        togglePlay,
        next: handleManualNext,
        prev: handleManualPrev,
        seek,
        setVolume,
        setPlayMode,
        cyclePlayMode,
        toggleRepeat,
        toggleShuffle,
        toggleReplayGain,
        setCrossfadeSec,
        toggleStarCurrent,
        toggleDesktopLyrics,
        toggleMiniPlayer,
        setLyricsLocked,
        updateTrackInQueue,
        syncFromCast,
        resumeFromCast,
        clearError,
      }}
    >
      {children}
    </PlayerContext.Provider>
  );
};

export function usePlayer() {
  const ctx = useContext(PlayerContext);
  if (!ctx) throw new Error('usePlayer must be used inside PlayerProvider');
  return ctx;
}
