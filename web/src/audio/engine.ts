import { coverUrl, PlayMode, streamUrl, TrackView } from '../api/client';
import {
  getNativeBridge,
  NativeAudioEvent,
  subscribeNativeAudioEvents,
  toNativeTrackItem,
  XMusicNativeBridge,
} from './nativeBridge';

export interface LoadAndPlayOptions {
  instantStart?: boolean;
  queue?: TrackView[];
}

export type LoadAndPlayStatus = 'started' | 'blocked' | 'aborted';

export interface EngineCallbacks {
  onTimeUpdate: (currentMS: number, durationMS: number) => void;
  onPlayStateChange: (playing: boolean) => void;
  onTrackEnded: () => void;
  onNext: () => void;
  onPrev: () => void;
  onError: (msg: string) => void;
  onExternalTrackChange?: (trackId: string) => void;
}

const MAX_RETRIES = 2;
const RETRY_DELAY_MS = 1800;
const STALL_RETRY_DELAY_MS = 4500;
const LOAD_DEBOUNCE_MS = 140;
const WARM_DELAY_MS = 3000;
const WARM_MIN_BUFFER_SEC = 6;
const WARM_RANGE_BYTES = 524287; // 512 KB (inclusive 0..524287)
const MAX_WARM_LOOKAHEAD = 3;

/**
 * Native HTMLAudioElement player engine engineered for Android PWA background stability:
 * - Zero AudioContext / createMediaElementSource capture so hardware MediaSession stays alive on screen-off
 * - Native volume-based ReplayGain attenuation and RAF fade-in (skipped when document is hidden)
 * - Server-delivered ?slice=1 virtual track streams for clean [0..duration] playback without JS polling
 * - Monotonic loadSeq guard so progress resets cleanly to 00:00 immediately on track change
 * - Gentle stall/error auto-retry for mobile network handoffs & lookahead byte-range warming
 */
export class AudioEngine {
  private audio: HTMLAudioElement;
  private native: XMusicNativeBridge | null = null;
  private unsubNative: (() => void) | null = null;
  private nativeQueue: TrackView[] = [];
  private nativePlaying = false;
  private currentPlayMode: PlayMode = 'roam';
  private currentTrack: TrackView | null = null;
  private replayGainEnabled = true;
  private userVolume = 0.85;
  private crossfadeSec = 0;
  private useAbsoluteOffset = false;
  private cb: EngineCallbacks;
  private startedAt = 0;
  private lastPositionUpdateAt = 0;

  private loadSeq = 0;
  private isLoadingTrack = false;
  private switchingTrack = false;
  private loadDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  private lastLoadAt = 0;
  private expectedStreamAbsURL = '';
  private pendingNativeTrackId: string | null = null;
  private pendingNativeUntil = 0;
  private shouldBePlaying = false;
  private awaitingGesture = false;
  private retryCount = 0;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private cleanupReadyListeners: (() => void) | null = null;
  private fadeRaf: number | null = null;

  private pendingWarmTracks: TrackView[] = [];
  private warmTimer: ReturnType<typeof setTimeout> | null = null;
  private warmAbort: AbortController | null = null;
  private warmedUrls = new Set<string>();

  constructor(cb: EngineCallbacks) {
    this.cb = cb;
    this.audio = new Audio();
    this.audio.preload = 'auto';
    this.audio.volume = this.computeTargetVolume();

    this.native = getNativeBridge();
    if (this.native) {
      this.unsubNative = subscribeNativeAudioEvents(this.handleNativeEvent);
      return;
    }

    this.audio.addEventListener('timeupdate', this.handleTimeUpdate);
    this.audio.addEventListener('loadedmetadata', this.handleLoadedMetadata);
    this.audio.addEventListener('durationchange', this.handleLoadedMetadata);
    this.audio.addEventListener('play', this.handlePlay);
    this.audio.addEventListener('playing', this.handlePlaying);
    this.audio.addEventListener('pause', this.handlePause);
    this.audio.addEventListener('ended', this.handleEnded);
    this.audio.addEventListener('stalled', this.handleStalled);
    this.audio.addEventListener('error', this.handleError);

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', this.handleVisibilityChange);
    }

    this.setPlaybackState('none');
    this.bindMediaSession();
  }

  private handleNativeEvent = (ev: NativeAudioEvent) => {
    if (ev.type === 'state') {
      if (this.pendingNativeTrackId) {
        if (ev.trackId === this.pendingNativeTrackId) {
          this.pendingNativeTrackId = null;
          this.pendingNativeUntil = 0;
        } else if (Date.now() < this.pendingNativeUntil) {
          return;
        } else {
          this.pendingNativeTrackId = null;
          this.pendingNativeUntil = 0;
        }
      }
      if (ev.trackId && ev.trackId !== this.currentTrack?.id) {
        const match = this.nativeQueue.find((t) => t.id === ev.trackId);
        if (match) {
          this.currentTrack = match;
          this.startedAt = Date.now();
        }
        this.cb.onExternalTrackChange?.(ev.trackId);
      }
      this.nativePlaying = ev.playing;
      this.cb.onPlayStateChange(ev.playing);
      this.cb.onTimeUpdate(Math.max(0, ev.positionMs || 0), Math.max(0, ev.durationMs || 0));
      return;
    }
    if (ev.type === 'trackChanged') {
      if (this.pendingNativeTrackId) {
        if (ev.trackId === this.pendingNativeTrackId) {
          this.pendingNativeTrackId = null;
          this.pendingNativeUntil = 0;
        } else if (Date.now() < this.pendingNativeUntil) {
          return;
        } else {
          this.pendingNativeTrackId = null;
          this.pendingNativeUntil = 0;
        }
      }
      if (ev.trackId && ev.trackId !== this.currentTrack?.id) {
        const match = this.nativeQueue.find((t) => t.id === ev.trackId);
        if (match) {
          this.currentTrack = match;
          this.startedAt = Date.now();
        }
        this.cb.onExternalTrackChange?.(ev.trackId);
      }
      return;
    }
    if (ev.type === 'ended') {
      this.cb.onTrackEnded();
      return;
    }
    if (ev.type === 'error') {
      this.cb.onError(ev.message || '原生播放出错');
    }
  };

  isNativeMode(): boolean {
    return this.native !== null;
  }

  syncQueue(tracks: TrackView[], currentTrackId?: string) {
    this.nativeQueue = tracks;
    if (!this.native) return;
    if (tracks.length === 0) return;
    const payload = JSON.stringify(tracks.map((t) => toNativeTrackItem(t, this.replayGainEnabled)));
    try {
      this.native.syncQueue(payload, currentTrackId || this.currentTrack?.id || '');
    } catch {
      // ignore transient bridge errors
    }
  }

  setPlayMode(mode: PlayMode) {
    this.currentPlayMode = mode;
    if (!this.native) return;
    try {
      this.native.setRepeatMode(mode);
    } catch {
      // ignore transient bridge errors
    }
  }

  skipNext() {
    if (this.native) {
      this.native.skipToNext();
      return;
    }
    this.cb.onNext();
  }

  skipPrev() {
    if (this.native) {
      this.native.skipToPrevious();
      return;
    }
    this.cb.onPrev();
  }

  private computeTargetVolume(): number {
    let db = 0;
    if (this.replayGainEnabled && this.currentTrack?.replaygain_db != null) {
      db = Math.max(-15, Math.min(0, this.currentTrack.replaygain_db));
    }
    return Math.max(0, Math.min(1, Math.pow(10, db / 20) * this.userVolume));
  }

  private applyGain() {
    this.cancelFade();
    this.audio.volume = this.computeTargetVolume();
  }

  private cancelFade() {
    if (this.fadeRaf !== null) {
      cancelAnimationFrame(this.fadeRaf);
      this.fadeRaf = null;
    }
  }

  private clearRetryTimer() {
    if (this.retryTimer !== null) {
      clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private clearLoadDebounce() {
    if (this.loadDebounceTimer !== null) {
      clearTimeout(this.loadDebounceTimer);
      this.loadDebounceTimer = null;
    }
  }

  private getBufferedAheadSec(): number {
    const buf = this.audio.buffered;
    if (!buf || buf.length === 0) return 0;
    const t = this.audio.currentTime || 0;
    for (let i = 0; i < buf.length; i++) {
      if (buf.start(i) <= t + 0.5 && buf.end(i) >= t) {
        return Math.max(0, buf.end(i) - t);
      }
    }
    return 0;
  }

  private cancelWarm() {
    if (this.warmTimer !== null) {
      clearTimeout(this.warmTimer);
      this.warmTimer = null;
    }
    if (this.warmAbort) {
      this.warmAbort.abort();
      this.warmAbort = null;
    }
  }

  private scheduleWarm() {
    this.cancelWarm();
    const targets = this.pendingWarmTracks.slice(0, MAX_WARM_LOOKAHEAD);
    if (targets.length === 0 || this.audio.paused || this.isLoadingTrack) return;
    const urls = targets
      .map((t) => streamUrl(t))
      .filter((u) => !this.warmedUrls.has(u));
    if (urls.length === 0) return;
    const seq = this.loadSeq;
    this.warmTimer = setTimeout(() => {
      this.warmTimer = null;
      if (seq !== this.loadSeq || this.audio.paused || !this.shouldBePlaying) return;
      if (
        this.getBufferedAheadSec() < WARM_MIN_BUFFER_SEC &&
        Number.isFinite(this.audio.duration) &&
        this.audio.duration > 0 &&
        this.audio.currentTime + WARM_MIN_BUFFER_SEC < this.audio.duration - 2
      ) {
        this.scheduleWarm();
        return;
      }
      const controller = new AbortController();
      this.warmAbort = controller;
      void (async () => {
        for (const url of urls) {
          if (seq !== this.loadSeq || this.audio.paused || !this.shouldBePlaying || controller.signal.aborted) {
            break;
          }
          if (this.warmedUrls.has(url)) continue;
          try {
            const res = await fetch(url, {
              headers: { Range: `bytes=0-${WARM_RANGE_BYTES}` },
              signal: controller.signal,
            });
            if (res.ok) {
              await res.arrayBuffer();
              if (this.warmedUrls.size >= 48) {
                this.warmedUrls.clear();
              }
              this.warmedUrls.add(url);
            }
          } catch {
            // Ignore aborted or failed lookahead warms.
            if (controller.signal.aborted) break;
          }
        }
        if (this.warmAbort === controller) {
          this.warmAbort = null;
        }
      })();
    }, WARM_DELAY_MS);
  }

  private handlePlay = () => {
    this.setPlaybackState('playing');
    const { relMS, durMS } = this.getPositionMS();
    this.updateMediaPositionState(this.isLoadingTrack ? 0 : relMS, durMS);
    this.cb.onPlayStateChange(true);
  };

  private handlePlaying = () => {
    this.awaitingGesture = false;
    this.retryCount = 0;
    this.clearRetryTimer();
    if (this.fadeRaf === null && this.userVolume > 0.01 && this.audio.volume < 0.02) {
      this.audio.volume = this.computeTargetVolume();
    }
    this.setPlaybackState('playing');
    const { relMS, durMS } = this.getPositionMS();
    this.updateMediaPositionState(relMS, durMS);
    this.cb.onPlayStateChange(true);
    this.scheduleWarm();
  };

  private handlePause = () => {
    if (this.switchingTrack) return;
    if (!this.audio.error) {
      this.shouldBePlaying = false;
      this.clearRetryTimer();
    }
    this.cancelFade();
    this.cancelWarm();
    this.setPlaybackState(this.currentTrack ? 'paused' : 'none');
    const { relMS, durMS } = this.getPositionMS();
    this.updateMediaPositionState(this.isLoadingTrack ? 0 : relMS, durMS);
    this.cb.onPlayStateChange(false);
  };

  private handleEnded = () => {
    this.cancelFade();
    this.clearRetryTimer();
    this.cancelWarm();
    this.cb.onTrackEnded();
  };

  private handleLoadedMetadata = () => {
    if (!this.currentTrack) return;
    if (
      this.audio.currentSrc &&
      this.expectedStreamAbsURL &&
      this.audio.currentSrc !== this.expectedStreamAbsURL
    ) {
      return;
    }
    const { relMS, durMS } = this.getPositionMS();
    const reportedMS = this.isLoadingTrack ? 0 : relMS;
    this.cb.onTimeUpdate(reportedMS, durMS);
    this.updateMediaPositionState(reportedMS, durMS);
  };

  private handleStalled = () => {
    if (!this.shouldBePlaying || !this.currentTrack) return;
    if (this.retryTimer !== null || this.retryCount >= MAX_RETRIES) return;
    if (this.getBufferedAheadSec() >= 2.0) return;
    const seq = this.loadSeq;
    const resumeMS = this.isLoadingTrack ? 0 : this.getPositionMS().relMS;
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      if (seq !== this.loadSeq || !this.shouldBePlaying || !this.currentTrack) return;
      if (this.getBufferedAheadSec() >= 2.0) return;
      if (!this.audio.paused && this.audio.readyState >= 3) return;
      const curMS = this.getPositionMS().relMS;
      if (curMS > resumeMS + 250) return;
      this.attemptRetry(seq, resumeMS);
    }, STALL_RETRY_DELAY_MS);
  };

  private handleError = () => {
    const tr = this.currentTrack;
    if (!tr) return;
    const seq = this.loadSeq;
    if (this.shouldBePlaying && this.retryCount < MAX_RETRIES) {
      const resumeMS = this.isLoadingTrack ? 0 : this.getPositionMS().relMS;
      this.clearRetryTimer();
      this.retryTimer = setTimeout(() => {
        this.retryTimer = null;
        if (seq !== this.loadSeq || !this.shouldBePlaying || !this.currentTrack) return;
        this.attemptRetry(seq, resumeMS);
      }, RETRY_DELAY_MS);
      return;
    }
    if (seq === this.loadSeq) {
      this.cb.onError(`播放失败: ${tr.title}`);
    }
  };

  private attemptRetry(seq: number, resumeMS: number) {
    const tr = this.currentTrack;
    if (!tr || seq !== this.loadSeq || !this.shouldBePlaying) return;
    this.retryCount += 1;
    // On the first transient stall retry, nudge play() gently without wiping buffered audio.
    if (this.retryCount === 1 && !this.audio.error && this.audio.readyState >= 2) {
      void this.audio.play().catch((err) => {
        if (seq !== this.loadSeq) return;
        if (err instanceof DOMException && err.name === 'AbortError') return;
        if (this.shouldBePlaying && this.retryCount < MAX_RETRIES) {
          this.attemptRetry(seq, resumeMS);
        }
      });
      return;
    }
    const nextURL = streamUrl(tr);
    const nextAbsURL = this.resolveAbsoluteUrl(nextURL);
    this.expectedStreamAbsURL = nextAbsURL;
    const usingSlice = nextURL.includes('slice=1');
    this.useAbsoluteOffset =
      !usingSlice &&
      tr.is_virtual_slice &&
      !tr.cached &&
      !tr.asset_cached &&
      tr.start_ms > 0;
    this.isLoadingTrack = true;
    this.cancelFade();
    this.cleanupReadyListeners?.();
    this.cleanupReadyListeners = null;

    this.switchingTrack = true;
    try {
      this.audio.pause();
      this.audio.src = nextURL;
      this.audio.load();
    } finally {
      this.switchingTrack = false;
    }

    const onReady = () => {
      if (seq !== this.loadSeq) return;
      if (
        this.audio.currentSrc &&
        this.expectedStreamAbsURL &&
        this.audio.currentSrc !== this.expectedStreamAbsURL
      ) {
        return;
      }
      this.isLoadingTrack = false;
      if (resumeMS > 1000) {
        try {
          this.audio.currentTime = this.useAbsoluteOffset
            ? (tr.start_ms + resumeMS) / 1000
            : resumeMS / 1000;
        } catch {
          // Ignore seek errors before media becomes seekable.
        }
      }
      this.cleanupReadyListeners?.();
      this.cleanupReadyListeners = null;
    };

    this.audio.addEventListener('playing', onReady);
    this.audio.addEventListener('canplay', onReady);
    this.audio.addEventListener('loadeddata', onReady);
    this.cleanupReadyListeners = () => {
      this.audio.removeEventListener('playing', onReady);
      this.audio.removeEventListener('canplay', onReady);
      this.audio.removeEventListener('loadeddata', onReady);
    };

    void this.audio.play().catch((err) => {
      if (seq !== this.loadSeq) return;
      if (err instanceof DOMException && err.name === 'AbortError') return;
      if (this.retryCount >= MAX_RETRIES) {
        this.cb.onError(`播放失败: ${tr.title}`);
      }
    });
  }

  private handleVisibilityChange = () => {
    if (typeof document === 'undefined') return;
    if (document.visibilityState === 'hidden') {
      if (this.fadeRaf !== null) {
        this.cancelFade();
        this.audio.volume = this.computeTargetVolume();
      }
      return;
    }
    if (this.currentTrack) {
      const { relMS, durMS } = this.getPositionMS();
      if (!this.isLoadingTrack) {
        this.cb.onTimeUpdate(relMS, durMS);
        this.updateMediaPositionState(relMS, durMS);
      } else {
        this.updateMediaPositionState(0, Math.max(0, this.currentTrack.duration_ms || 0));
      }
    }
  };

  private getPositionMS(): { relMS: number; durMS: number } {
    const tr = this.currentTrack;
    if (!tr) return { relMS: 0, durMS: 0 };

    if (this.useAbsoluteOffset) {
      const durMS = Math.max(1000, tr.end_ms - tr.start_ms);
      if (this.isLoadingTrack) {
        return { relMS: 0, durMS };
      }
      const absMS = this.audio.currentTime * 1000;
      const relMS = Math.max(0, absMS - tr.start_ms);
      return { relMS: Math.min(relMS, durMS), durMS };
    }

    const durMS =
      this.audio.currentSrc === this.expectedStreamAbsURL &&
      Number.isFinite(this.audio.duration) &&
      this.audio.duration > 0
        ? this.audio.duration * 1000
        : Math.max(0, tr.duration_ms || 0);
    if (this.isLoadingTrack) {
      return { relMS: 0, durMS };
    }
    return { relMS: Math.max(0, this.audio.currentTime * 1000), durMS };
  }

  private handleTimeUpdate = () => {
    const tr = this.currentTrack;
    if (!tr || this.isLoadingTrack) return;
    if (
      this.audio.currentSrc &&
      this.expectedStreamAbsURL &&
      this.audio.currentSrc !== this.expectedStreamAbsURL
    ) {
      return;
    }

    if (this.useAbsoluteOffset) {
      const absMS = this.audio.currentTime * 1000;
      if (tr.end_ms > tr.start_ms && absMS >= tr.end_ms - 120) {
        this.cb.onTrackEnded();
        return;
      }
    }

    const { relMS, durMS } = this.getPositionMS();
    this.cb.onTimeUpdate(relMS, durMS);

    const now = Date.now();
    if (now - this.lastPositionUpdateAt >= 1000) {
      this.updateMediaPositionState(relMS, durMS);
    }
  };

  private needsReload(): boolean {
    return (
      this.audio.error !== null ||
      this.audio.networkState === HTMLMediaElement.NETWORK_NO_SOURCE ||
      (this.audio.readyState === 0 && !this.audio.src)
    );
  }

  async loadAndPlay(track: TrackView, opts?: LoadAndPlayOptions): Promise<LoadAndPlayStatus> {
    if (this.native) {
      if (opts?.instantStart && this.nativePlaying && this.currentTrack) {
        return 'started';
      }
      if (opts?.queue && opts.queue.length > 0) {
        this.nativeQueue = opts.queue;
      }
      this.currentTrack = track;
      this.startedAt = Date.now();
      this.awaitingGesture = false;
      this.shouldBePlaying = true;
      const list =
        this.nativeQueue.some((t) => t.id === track.id) && this.nativeQueue.length > 0
          ? this.nativeQueue
          : [track, ...this.nativeQueue.filter((t) => t.id !== track.id)];
      this.nativeQueue = list;
      const startIndex = Math.max(0, list.findIndex((t) => t.id === track.id));
      const payload = JSON.stringify(list.map((t) => toNativeTrackItem(t, this.replayGainEnabled)));
      this.pendingNativeTrackId = track.id;
      this.pendingNativeUntil = Date.now() + 2500;
      this.cb.onTimeUpdate(0, Math.max(0, track.duration_ms || 0));
      this.native.setVolume(this.userVolume);
      this.native.setRepeatMode(this.currentPlayMode);
      this.native.setQueueAndPlay(payload, startIndex, true);
      this.nativePlaying = true;
      this.cb.onPlayStateChange(true);
      return 'started';
    }

    const seq = ++this.loadSeq;
    this.isLoadingTrack = true;
    this.shouldBePlaying = true;
    this.awaitingGesture = false;
    this.retryCount = 0;
    this.clearRetryTimer();
    this.clearLoadDebounce();
    this.cancelFade();
    this.cancelWarm();
    this.cleanupReadyListeners?.();
    this.cleanupReadyListeners = null;

    this.currentTrack = track;
    this.startedAt = Date.now();

    const nextURL = streamUrl(track);
    const usingSlice = nextURL.includes('slice=1');
    this.useAbsoluteOffset =
      !usingSlice &&
      track.is_virtual_slice &&
      !track.cached &&
      !track.asset_cached &&
      track.start_ms > 0;

    const initialDurMS = this.useAbsoluteOffset
      ? Math.max(1000, track.end_ms - track.start_ms)
      : Math.max(0, track.duration_ms || 0);

    const nextAbsURL = this.resolveAbsoluteUrl(nextURL);
    this.expectedStreamAbsURL = nextAbsURL;

    this.cb.onTimeUpdate(0, initialDurMS);
    this.updateMediaSession(track);
    this.setPlaybackState('playing');
    this.updateMediaPositionState(0, initialDurMS);
    this.applyGain();

    const now = Date.now();
    const rapidSwitch = !opts?.instantStart && now - this.lastLoadAt < 350;
    this.lastLoadAt = now;

    if (rapidSwitch) {
      this.switchingTrack = true;
      try {
        this.audio.pause();
      } finally {
        this.switchingTrack = false;
      }
      await new Promise<void>((resolve) => {
        this.loadDebounceTimer = setTimeout(() => {
          this.loadDebounceTimer = null;
          resolve();
        }, LOAD_DEBOUNCE_MS);
      });
      if (seq !== this.loadSeq) return 'aborted';
    }

    this.switchingTrack = true;
    try {
      if (this.audio.src !== nextAbsURL) {
        this.audio.pause();
        this.audio.src = nextURL;
        this.audio.load();
      } else if (
        this.audio.error !== null ||
        this.audio.networkState === HTMLMediaElement.NETWORK_NO_SOURCE ||
        this.audio.readyState === 0
      ) {
        this.audio.pause();
        this.audio.src = nextURL;
        this.audio.load();
      } else {
        try {
          this.audio.currentTime = 0;
        } catch {
          // Ignore InvalidStateError before media metadata exists.
        }
      }
    } finally {
      this.switchingTrack = false;
    }

    const onReady = () => {
      if (seq !== this.loadSeq) return;
      if (
        this.audio.currentSrc &&
        this.expectedStreamAbsURL &&
        this.audio.currentSrc !== this.expectedStreamAbsURL
      ) {
        return;
      }
      this.isLoadingTrack = false;
      if (this.useAbsoluteOffset && this.audio.currentTime * 1000 < track.start_ms - 500) {
        try {
          this.audio.currentTime = track.start_ms / 1000;
        } catch {
          // Ignore seek errors before seekable.
        }
      }
      const { relMS, durMS } = this.getPositionMS();
      this.cb.onTimeUpdate(relMS, durMS);
      this.updateMediaPositionState(relMS, durMS);
      this.cleanupReadyListeners?.();
      this.cleanupReadyListeners = null;
    };

    this.audio.addEventListener('playing', onReady);
    this.audio.addEventListener('canplay', onReady);
    this.audio.addEventListener('loadeddata', onReady);
    this.cleanupReadyListeners = () => {
      this.audio.removeEventListener('playing', onReady);
      this.audio.removeEventListener('canplay', onReady);
      this.audio.removeEventListener('loadeddata', onReady);
    };

    try {
      await this.audio.play();
      if (seq !== this.loadSeq) return 'aborted';
      this.awaitingGesture = false;
      this.setPlaybackState('playing');
      return 'started';
    } catch (err) {
      if (seq !== this.loadSeq) return 'aborted';
      if (err instanceof DOMException && err.name === 'AbortError') return 'aborted';
      if (err instanceof DOMException && err.name === 'NotAllowedError') {
        this.awaitingGesture = true;
        this.shouldBePlaying = false;
        this.setPlaybackState('paused');
        return 'blocked';
      }
      throw err;
    }
  }

  async resumeFromGesture(): Promise<boolean> {
    if (!this.currentTrack) return false;
    if (this.native) {
      this.native.play();
      this.nativePlaying = true;
      this.cb.onPlayStateChange(true);
      return true;
    }
    this.awaitingGesture = false;
    this.shouldBePlaying = true;
    this.applyGain();
    if (this.needsReload()) {
      const nextURL = streamUrl(this.currentTrack);
      this.expectedStreamAbsURL = this.resolveAbsoluteUrl(nextURL);
      this.switchingTrack = true;
      try {
        this.audio.src = nextURL;
        this.audio.load();
      } finally {
        this.switchingTrack = false;
      }
    }
    try {
      await this.audio.play();
      this.setPlaybackState('playing');
      return true;
    } catch (err) {
      if (err instanceof DOMException && err.name === 'NotAllowedError') {
        this.awaitingGesture = true;
        this.shouldBePlaying = false;
        return false;
      }
      if (err instanceof DOMException && err.name === 'AbortError') {
        return false;
      }
      throw err;
    }
  }

  warmUpcomingTracks(tracks: TrackView[]) {
    if (this.native) return;
    const deduped: TrackView[] = [];
    const seen = new Set<string>();
    for (const t of tracks) {
      if (!t || !t.id || seen.has(t.id)) continue;
      seen.add(t.id);
      deduped.push(t);
      if (deduped.length >= MAX_WARM_LOOKAHEAD) break;
    }
    this.pendingWarmTracks = deduped;
    if (deduped.length === 0) {
      this.cancelWarm();
      return;
    }
    this.scheduleWarm();
  }

  warmNextTrack(track: TrackView | null) {
    this.warmUpcomingTracks(track ? [track] : []);
  }

  updateTrackMetadata(track: TrackView) {
    if (!this.currentTrack || this.currentTrack.id !== track.id) return;
    this.currentTrack = track;
    if (this.native) {
      this.nativeQueue = this.nativeQueue.map((t) => (t.id === track.id ? track : t));
      this.syncQueue(this.nativeQueue, track.id);
      return;
    }
    this.updateMediaSession(track);
  }

  async togglePlay() {
    this.awaitingGesture = false;
    if (this.native) {
      if (this.nativePlaying) {
        this.native.pause();
        this.nativePlaying = false;
        this.cb.onPlayStateChange(false);
      } else {
        this.native.play();
        this.nativePlaying = true;
        this.cb.onPlayStateChange(true);
      }
      return;
    }
    if (this.audio.paused) {
      this.shouldBePlaying = true;
      if (this.currentTrack && this.needsReload()) {
        const nextURL = streamUrl(this.currentTrack);
        this.expectedStreamAbsURL = this.resolveAbsoluteUrl(nextURL);
        this.switchingTrack = true;
        try {
          this.audio.src = nextURL;
          this.audio.load();
        } finally {
          this.switchingTrack = false;
        }
      }
      await this.audio.play();
    } else {
      this.shouldBePlaying = false;
      this.clearRetryTimer();
      this.audio.pause();
    }
  }

  pause() {
    this.awaitingGesture = false;
    this.shouldBePlaying = false;
    this.clearRetryTimer();
    this.cancelFade();
    this.cancelWarm();
    if (this.native) {
      this.native.pause();
      this.nativePlaying = false;
      this.cb.onPlayStateChange(false);
      return;
    }
    this.audio.pause();
  }

  seekRelativeMS(ms: number) {
    const tr = this.currentTrack;
    if (!tr) return;
    if (this.native) {
      const target = Math.max(0, Math.round(ms));
      this.native.seekTo(target);
      this.cb.onTimeUpdate(target, Math.max(0, tr.duration_ms || 0));
      return;
    }
    if (this.useAbsoluteOffset) {
      const target = Math.max(tr.start_ms, Math.min(tr.end_ms, tr.start_ms + ms));
      this.audio.currentTime = target / 1000;
    } else {
      const maxMS =
        Number.isFinite(this.audio.duration) && this.audio.duration > 0
          ? this.audio.duration * 1000
          : tr.duration_ms;
      const clamped = maxMS > 0 ? Math.min(maxMS, Math.max(0, ms)) : Math.max(0, ms);
      this.audio.currentTime = clamped / 1000;
    }
    const { relMS, durMS } = this.getPositionMS();
    this.cb.onTimeUpdate(relMS, durMS);
    this.updateMediaPositionState(relMS, durMS);
  }

  setVolume(v: number) {
    this.userVolume = Math.max(0, Math.min(1, v));
    if (this.native) {
      this.native.setVolume(this.userVolume);
      return;
    }
    this.applyGain();
  }

  setReplayGainEnabled(enabled: boolean) {
    this.replayGainEnabled = enabled;
    if (this.native) {
      this.syncQueue(this.nativeQueue, this.currentTrack?.id);
      return;
    }
    this.applyGain();
  }

  setCrossfadeSec(sec: number) {
    this.crossfadeSec = Math.max(0, Math.min(8, sec));
  }

  /** Gentle RAF volume fade-in (skipped when hidden or for adjacent tracks in same collection). */
  applyFadeIn(skipFade: boolean) {
    if (this.native) return;
    this.cancelFade();
    const target = this.computeTargetVolume();
    const hidden = typeof document !== 'undefined' && document.hidden;
    if (skipFade || this.crossfadeSec <= 0 || hidden || target <= 0.001) {
      this.audio.volume = target;
      return;
    }
    const seq = this.loadSeq;
    const durationMS = Math.min(this.crossfadeSec, 4) * 1000;
    const start = performance.now();
    this.audio.volume = Math.min(target, 0.001);

    const step = (now: number) => {
      if (seq !== this.loadSeq) {
        this.fadeRaf = null;
        return;
      }
      if (this.audio.paused) {
        this.audio.volume = this.computeTargetVolume();
        this.fadeRaf = null;
        return;
      }
      const nextTarget = this.computeTargetVolume();
      if (typeof document !== 'undefined' && document.hidden) {
        this.audio.volume = nextTarget;
        this.fadeRaf = null;
        return;
      }
      const t = Math.min(1, (now - start) / durationMS);
      const startVol = Math.min(nextTarget, 0.001);
      this.audio.volume = Math.max(0, Math.min(1, startVol + (nextTarget - startVol) * t));
      if (t < 1) {
        this.fadeRaf = requestAnimationFrame(step);
      } else {
        this.audio.volume = nextTarget;
        this.fadeRaf = null;
      }
    };
    this.fadeRaf = requestAnimationFrame(step);
  }

  getPlaybackStats() {
    const tr = this.currentTrack;
    if (!tr) return null;
    const playedMS = Math.max(0, Date.now() - this.startedAt);
    const dur = Math.max(1, tr.duration_ms);
    return {
      trackId: tr.id,
      playedMS,
      ratio: Math.min(1, playedMS / dur),
    };
  }

  dispose() {
    this.loadSeq += 1;
    this.shouldBePlaying = false;
    this.clearRetryTimer();
    this.clearLoadDebounce();
    this.cancelFade();
    this.cancelWarm();
    this.cleanupReadyListeners?.();
    this.cleanupReadyListeners = null;
    if (this.unsubNative) {
      this.unsubNative();
      this.unsubNative = null;
    }
    if (this.native) {
      return;
    }
    this.audio.pause();
    this.audio.removeEventListener('timeupdate', this.handleTimeUpdate);
    this.audio.removeEventListener('loadedmetadata', this.handleLoadedMetadata);
    this.audio.removeEventListener('durationchange', this.handleLoadedMetadata);
    this.audio.removeEventListener('play', this.handlePlay);
    this.audio.removeEventListener('playing', this.handlePlaying);
    this.audio.removeEventListener('pause', this.handlePause);
    this.audio.removeEventListener('ended', this.handleEnded);
    this.audio.removeEventListener('stalled', this.handleStalled);
    this.audio.removeEventListener('error', this.handleError);
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', this.handleVisibilityChange);
    }
  }

  private resolveAbsoluteUrl(src: string): string {
    try {
      return new URL(src, window.location.origin).href;
    } catch {
      return src;
    }
  }

  private setPlaybackState(state: MediaSessionPlaybackState) {
    if (!('mediaSession' in navigator)) return;
    try {
      navigator.mediaSession.playbackState = state;
    } catch {
      // Ignore unsupported browsers.
    }
  }

  private updateMediaPositionState(relMS: number, durMS: number) {
    if (!('mediaSession' in navigator)) return;
    if (typeof navigator.mediaSession.setPositionState !== 'function') return;
    const duration = durMS / 1000;
    const position = relMS / 1000;
    if (!Number.isFinite(duration) || duration <= 0 || !Number.isFinite(position)) return;
    const clampedPos = Math.max(0, Math.min(duration, position));
    try {
      navigator.mediaSession.setPositionState({
        duration,
        playbackRate: this.audio.playbackRate > 0 ? this.audio.playbackRate : 1,
        position: clampedPos,
      });
      this.lastPositionUpdateAt = Date.now();
    } catch {
      // Ignore browsers rejecting transient position states.
    }
  }

  private setActionHandlerSafe(
    action: MediaSessionAction,
    handler: MediaSessionActionHandler | null,
  ) {
    if (!('mediaSession' in navigator)) return;
    try {
      navigator.mediaSession.setActionHandler(action, handler);
    } catch {
      // Ignore unsupported MediaSession actions on older browsers.
    }
  }

  private bindMediaSession() {
    if (!('mediaSession' in navigator)) return;
    this.setActionHandlerSafe('play', () => {
      this.shouldBePlaying = true;
      void this.audio.play().catch(() => {});
    });
    this.setActionHandlerSafe('pause', () => {
      this.shouldBePlaying = false;
      this.clearRetryTimer();
      this.audio.pause();
    });
    this.setActionHandlerSafe('previoustrack', () => this.cb.onPrev());
    this.setActionHandlerSafe('nexttrack', () => this.cb.onNext());
    this.setActionHandlerSafe('seekto', (details) => {
      if (details.seekTime != null && Number.isFinite(details.seekTime)) {
        this.seekRelativeMS(details.seekTime * 1000);
      }
    });
    this.setActionHandlerSafe('seekbackward', (details) => {
      const offsetMS = (details.seekOffset ?? 10) * 1000;
      const { relMS } = this.getPositionMS();
      this.seekRelativeMS(Math.max(0, relMS - offsetMS));
    });
    this.setActionHandlerSafe('seekforward', (details) => {
      const offsetMS = (details.seekOffset ?? 10) * 1000;
      const { relMS, durMS } = this.getPositionMS();
      this.seekRelativeMS(durMS > 0 ? Math.min(durMS, relMS + offsetMS) : relMS + offsetMS);
    });
    this.setActionHandlerSafe('stop', () => {
      this.shouldBePlaying = false;
      this.clearRetryTimer();
      this.cancelFade();
      this.cancelWarm();
      this.audio.pause();
      this.seekRelativeMS(0);
      this.setPlaybackState('none');
      this.cb.onPlayStateChange(false);
    });
  }

  private buildArtwork(track: TrackView): MediaImage[] {
    const fallback: MediaImage[] = [
      { src: this.resolveAbsoluteUrl('/icon-512.png'), sizes: '512x512', type: 'image/png' },
      { src: this.resolveAbsoluteUrl('/icon-192.png'), sizes: '192x192', type: 'image/png' },
    ];
    const raw = track.cover_url?.trim();
    if (!raw || raw === '/icon.svg') return fallback;
    const proxied = coverUrl(raw);
    if (!proxied || proxied === '/icon.svg') return fallback;
    return [{ src: this.resolveAbsoluteUrl(proxied), sizes: '512x512' }, ...fallback];
  }

  private updateMediaSession(track: TrackView) {
    if (!('mediaSession' in navigator)) return;
    try {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: track.title,
        artist: track.artist || '未知歌手',
        album: track.collection_title || track.album || 'XMusic',
        artwork: this.buildArtwork(track),
      });
    } catch {
      // Ignore environments without MediaMetadata constructor.
    }
  }
}
