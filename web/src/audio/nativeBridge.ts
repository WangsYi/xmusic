import { coverUrl, PlayMode, streamUrl, TrackView } from '../api/client';

export interface NativeBridgeInfo {
  platform: string;
  engine: string;
  versionName: string;
  versionCode: number;
  ignoringBatteryOptimizations?: boolean;
  supportsInAppUpdate?: boolean;
  supportsPhoneCast?: boolean;
}

export interface NativeTrackItem {
  id: string;
  title: string;
  artist: string;
  album: string;
  streamUrl: string;
  coverUrl: string;
  durationMs: number;
  replayGainDb: number;
}

export type NativeAudioEvent =
  | {
      type: 'state';
      playing: boolean;
      positionMs: number;
      durationMs: number;
      trackId: string;
      buffering?: boolean;
    }
  | {
      type: 'trackChanged';
      trackId: string;
    }
  | {
      type: 'ended';
      trackId?: string;
    }
  | {
      type: 'error';
      trackId?: string;
      message: string;
    }
  | {
      type: 'updateProgress';
      status: 'downloading' | 'verifying' | 'installing' | 'permission_needed' | 'error';
      percent: number;
      message?: string;
    }
  | {
      type: 'castDevices';
      devices: unknown[];
      error?: string;
    }
  | {
      type: 'castStatus';
      status: unknown;
      error?: string;
    };

export interface XMusicNativeBridge {
  getInfo: () => string;
  setQueueAndPlay: (queueJson: string, startIndex: number, playWhenReady: boolean) => void;
  syncQueue: (queueJson: string, currentId: string) => void;
  play: () => void;
  pause: () => void;
  seekTo: (positionMs: number) => void;
  skipToNext: () => void;
  skipToPrevious: () => void;
  setVolume: (volume: number) => void;
  setRepeatMode: (mode: PlayMode | string) => void;
  reloadWeb: () => void;
  openBatterySettings: () => void;
  downloadAndInstallApk: (apkUrl: string) => void;
  downloadAndInstallApkWithHash?: (apkUrl: string, sha256: string) => void;
  castDiscover?: () => void;
  castGetDevices?: () => string;
  castGetStatus?: () => string;
  castPlay?: (deviceId: string, trackJson: string, queueJson: string) => void;
  castControl?: (action: string, value: number) => void;
}

declare global {
  interface Window {
    XMusicNative?: XMusicNativeBridge;
    __xmusicNativeEvent?: (event: NativeAudioEvent) => void;
  }
}

const listeners = new Set<(ev: NativeAudioEvent) => void>();

function ensureGlobalDispatcher() {
  if (typeof window === 'undefined') return;
  if (!window.__xmusicNativeEvent) {
    window.__xmusicNativeEvent = (event: NativeAudioEvent) => {
      if (!event || typeof event !== 'object') return;
      listeners.forEach((cb) => {
        try {
          cb(event);
        } catch {
          // Isolate subscriber errors so native playback bridge stays alive.
        }
      });
    };
  }
}

export function getNativeBridge(): XMusicNativeBridge | null {
  if (typeof window === 'undefined') return null;
  const b = window.XMusicNative;
  if (!b || typeof b.setQueueAndPlay !== 'function' || typeof b.getInfo !== 'function') {
    return null;
  }
  return b;
}

export function isNativeAudioAvailable(): boolean {
  return getNativeBridge() !== null;
}

export function getNativeInfo(): NativeBridgeInfo | null {
  const b = getNativeBridge();
  if (!b) return null;
  try {
    const raw = b.getInfo();
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<NativeBridgeInfo>;
    if (!parsed.platform) return null;
    return {
      platform: String(parsed.platform),
      engine: String(parsed.engine || 'media3'),
      versionName: String(parsed.versionName || '1.0.0'),
      versionCode: Number(parsed.versionCode || 1),
      ignoringBatteryOptimizations: Boolean(parsed.ignoringBatteryOptimizations),
      supportsInAppUpdate: Boolean(parsed.supportsInAppUpdate),
      supportsPhoneCast: Boolean(parsed.supportsPhoneCast),
    };
  } catch {
    return null;
  }
}

export function subscribeNativeAudioEvents(cb: (ev: NativeAudioEvent) => void): () => void {
  ensureGlobalDispatcher();
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

function toAbsoluteUrl(raw: string): string {
  if (!raw) return '';
  try {
    return new URL(raw, window.location.origin).href;
  } catch {
    return raw;
  }
}

export function toNativeTrackItem(track: TrackView, replayGainEnabled: boolean): NativeTrackItem {
  const db =
    replayGainEnabled && track.replaygain_db != null
      ? Math.max(-15, Math.min(0, track.replaygain_db))
      : 0;
  const rawCover = track.cover_url?.trim();
  const resolvedCover =
    rawCover && rawCover !== '/icon.svg' ? toAbsoluteUrl(coverUrl(rawCover)) : '';
  return {
    id: track.id,
    title: track.title || '未知曲目',
    artist: track.artist || '未知歌手',
    album: track.collection_title || track.album || 'XMusic',
    streamUrl: toAbsoluteUrl(streamUrl(track)),
    coverUrl: resolvedCover,
    durationMs: Math.max(0, Math.round(track.duration_ms || 0)),
    replayGainDb: db,
  };
}
