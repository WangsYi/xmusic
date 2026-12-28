export type DesktopLyricsTheme = 'rose' | 'amber' | 'cyan' | 'snow' | 'emerald';
export type DesktopLyricsAlign = 'center' | 'left';
export type DesktopPlatform = 'win32' | 'darwin' | 'linux' | 'web';

export interface DesktopLyricsPrefs {
  font_size: number;
  dual_line: boolean;
  show_translation: boolean;
  theme: DesktopLyricsTheme;
  opacity: number;
  align: DesktopLyricsAlign;
  backdrop: boolean;
}

export interface DesktopOverlayState {
  main_visible: boolean;
  mini_visible: boolean;
  mini_expanded: boolean;
  mini_always_on_top: boolean;
  lyrics_visible: boolean;
  lyrics_locked: boolean;
  lyrics_prefs: DesktopLyricsPrefs;
}

export interface DesktopInfo extends DesktopOverlayState {
  is_desktop: boolean;
  platform: string;
  version: string;
  data_dir: string;
  server_origin: string;
}

export interface DesktopQueueItem {
  id: string;
  title: string;
  artist: string;
  cover_url: string;
  duration_ms: number;
}

export interface DesktopLyricLine {
  time_ms: number;
  text: string;
  trans: string;
}

export interface DesktopPlaybackState {
  track_id: string;
  title: string;
  artist: string;
  album: string;
  cover_url: string;
  is_playing: boolean;
  current_ms: number;
  duration_ms: number;
  volume: number;
  play_mode: string;
  is_starred: boolean;
  current_line: string;
  current_trans: string;
  next_line: string;
  line_progress: number;
  active_line_index: number;
  lyrics: DesktopLyricLine[];
  queue: DesktopQueueItem[];
  queue_index: number;
  updated_at: number;
}

export type DesktopCommandAction =
  | 'play'
  | 'pause'
  | 'toggle'
  | 'next'
  | 'prev'
  | 'seek'
  | 'volume'
  | 'toggle_star'
  | 'cycle_mode'
  | 'play_index'
  | 'open_lyrics'
  | 'open_search';

export interface DesktopCommand {
  action: DesktopCommandAction;
  value?: number;
  track_id?: string;
}

export interface DesktopWindowBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

interface MyGoWindowAPI {
  minimize?: () => Promise<void> | void;
  maximize?: () => Promise<void> | void;
  unmaximize?: () => Promise<void> | void;
  toggleMaximize?: () => Promise<void> | void;
  isMaximized?: () => Promise<boolean> | boolean;
  isMinimized?: () => Promise<boolean> | boolean;
  toggleFullScreen?: () => Promise<void> | void;
  setFullScreen?: (fullscreen: boolean) => Promise<void> | void;
  isFullScreen?: () => Promise<boolean> | boolean;
  close?: () => Promise<void> | void;
  setTitle?: (title: string) => Promise<void> | void;
  focus?: () => Promise<void> | void;
  isFocused?: () => Promise<boolean> | boolean;
  setSize?: (width: number, height: number) => Promise<void> | void;
  setPosition?: (x: number, y: number) => Promise<void> | void;
  center?: () => Promise<void> | void;
  setAlwaysOnTop?: (on: boolean) => Promise<void> | void;
  isAlwaysOnTop?: () => Promise<boolean> | boolean;
  getBounds?: () => Promise<DesktopWindowBounds> | DesktopWindowBounds;
}

interface MyGoBridge {
  platform?: string;
  windowId?: string;
  call: <T = unknown>(method: string, ...args: unknown[]) => Promise<T>;
  on: <T = unknown>(event: string, cb: (payload: T) => void) => (() => void) | void;
  once?: <T = unknown>(event: string, cb: (payload: T) => void) => (() => void) | void;
  window?: MyGoWindowAPI;
}

declare global {
  interface Window {
    mygo?: MyGoBridge;
  }
}

export const DESKTOP_EVENTS = {
  STATE: 'xmusic:state',
  COMMAND: 'xmusic:command',
  OVERLAY_STATE: 'xmusic:desktop-prefs',
} as const;

export const DEFAULT_LYRICS_PREFS: DesktopLyricsPrefs = {
  font_size: 28,
  dual_line: true,
  show_translation: true,
  theme: 'rose',
  opacity: 0.96,
  align: 'center',
  backdrop: false,
};

export const DEFAULT_OVERLAY_STATE: DesktopOverlayState = {
  main_visible: true,
  mini_visible: false,
  mini_expanded: false,
  mini_always_on_top: true,
  lyrics_visible: false,
  lyrics_locked: false,
  lyrics_prefs: { ...DEFAULT_LYRICS_PREFS },
};

export const EMPTY_PLAYBACK_STATE: DesktopPlaybackState = {
  track_id: '',
  title: '',
  artist: '',
  album: '',
  cover_url: '',
  is_playing: false,
  current_ms: 0,
  duration_ms: 0,
  volume: 0.85,
  play_mode: 'roam',
  is_starred: false,
  current_line: '',
  current_trans: '',
  next_line: '',
  line_progress: 0,
  active_line_index: -1,
  lyrics: [],
  queue: [],
  queue_index: -1,
  updated_at: 0,
};

const VALID_THEMES = new Set<DesktopLyricsTheme>([
  'rose',
  'amber',
  'cyan',
  'snow',
  'emerald',
]);

export function normalizeLyricsPrefs(
  raw?: Partial<DesktopLyricsPrefs> | null,
): DesktopLyricsPrefs {
  const theme =
    raw?.theme && VALID_THEMES.has(raw.theme) ? raw.theme : DEFAULT_LYRICS_PREFS.theme;
  const align: DesktopLyricsAlign =
    raw?.align === 'left' || raw?.align === 'center' ? raw.align : DEFAULT_LYRICS_PREFS.align;
  const fontSize =
    typeof raw?.font_size === 'number' && Number.isFinite(raw.font_size)
      ? Math.max(18, Math.min(48, Math.round(raw.font_size)))
      : DEFAULT_LYRICS_PREFS.font_size;
  const opacity =
    typeof raw?.opacity === 'number' && Number.isFinite(raw.opacity)
      ? Math.max(0.35, Math.min(1, raw.opacity))
      : DEFAULT_LYRICS_PREFS.opacity;
  return {
    font_size: fontSize,
    dual_line:
      typeof raw?.dual_line === 'boolean' ? raw.dual_line : DEFAULT_LYRICS_PREFS.dual_line,
    show_translation:
      typeof raw?.show_translation === 'boolean'
        ? raw.show_translation
        : DEFAULT_LYRICS_PREFS.show_translation,
    theme,
    opacity,
    align,
    backdrop:
      typeof raw?.backdrop === 'boolean' ? raw.backdrop : DEFAULT_LYRICS_PREFS.backdrop,
  };
}

export function normalizeOverlayState(
  raw?: Partial<DesktopOverlayState> | null,
): DesktopOverlayState {
  return {
    main_visible:
      typeof raw?.main_visible === 'boolean'
        ? raw.main_visible
        : DEFAULT_OVERLAY_STATE.main_visible,
    mini_visible:
      typeof raw?.mini_visible === 'boolean'
        ? raw.mini_visible
        : DEFAULT_OVERLAY_STATE.mini_visible,
    mini_expanded:
      typeof raw?.mini_expanded === 'boolean'
        ? raw.mini_expanded
        : DEFAULT_OVERLAY_STATE.mini_expanded,
    mini_always_on_top:
      typeof raw?.mini_always_on_top === 'boolean'
        ? raw.mini_always_on_top
        : DEFAULT_OVERLAY_STATE.mini_always_on_top,
    lyrics_visible:
      typeof raw?.lyrics_visible === 'boolean'
        ? raw.lyrics_visible
        : DEFAULT_OVERLAY_STATE.lyrics_visible,
    lyrics_locked:
      typeof raw?.lyrics_locked === 'boolean'
        ? raw.lyrics_locked
        : DEFAULT_OVERLAY_STATE.lyrics_locked,
    lyrics_prefs: normalizeLyricsPrefs(raw?.lyrics_prefs),
  };
}

function getMyGo(): MyGoBridge | null {
  if (typeof window === 'undefined') return null;
  const g = window.mygo;
  if (!g || typeof g !== 'object' || typeof g.call !== 'function') return null;
  return g;
}

export function isMyGoDesktop(): boolean {
  return getMyGo() !== null;
}

export function getDesktopPlatform(): DesktopPlatform {
  const g = getMyGo();
  if (!g) return 'web';
  const raw = (g.platform || '').toLowerCase();
  if (raw === 'darwin' || raw === 'macos' || raw === 'mac') return 'darwin';
  if (raw === 'win32' || raw === 'windows' || raw === 'win') return 'win32';
  if (raw === 'linux') return 'linux';
  return 'web';
}

export function isMacLikePlatform(): boolean {
  const desktopPlat = getDesktopPlatform();
  if (desktopPlat !== 'web') return desktopPlat === 'darwin';
  if (typeof navigator === 'undefined') return false;
  return /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent || '');
}

async function callDesktop<T>(method: string, ...args: unknown[]): Promise<T | undefined> {
  const g = getMyGo();
  if (!g) return undefined;
  try {
    return await g.call<T>(`Desktop.${method}`, ...args);
  } catch {
    return undefined;
  }
}

function subscribeEvent<T>(event: string, cb: (payload: T) => void): () => void {
  const g = getMyGo();
  if (!g || typeof g.on !== 'function') {
    return () => {};
  }
  try {
    const off = g.on<T>(event, cb);
    return typeof off === 'function' ? off : () => {};
  } catch {
    return () => {};
  }
}

export const desktopBridge = {
  isDesktop: isMyGoDesktop,
  getPlatform: getDesktopPlatform,

  async getInfo(): Promise<DesktopInfo> {
    const fallback: DesktopInfo = {
      is_desktop: isMyGoDesktop(),
      platform: getDesktopPlatform(),
      version: '',
      data_dir: '',
      server_origin: typeof window !== 'undefined' ? window.location.origin : '',
      ...DEFAULT_OVERLAY_STATE,
      lyrics_prefs: { ...DEFAULT_LYRICS_PREFS },
    };
    const res = await callDesktop<Partial<DesktopInfo>>('GetInfo');
    if (!res) return fallback;
    const overlay = normalizeOverlayState(res);
    return {
      is_desktop: typeof res.is_desktop === 'boolean' ? res.is_desktop : true,
      platform: res.platform || fallback.platform,
      version: res.version || '',
      data_dir: res.data_dir || '',
      server_origin: res.server_origin || fallback.server_origin,
      ...overlay,
    };
  },

  async getState(): Promise<DesktopPlaybackState | null> {
    const res = await callDesktop<DesktopPlaybackState>('GetState');
    return res ?? null;
  },

  async publishState(state: DesktopPlaybackState): Promise<void> {
    await callDesktop<void>('PublishState', state);
  },

  async sendCommand(cmd: DesktopCommand): Promise<void> {
    await callDesktop<void>('SendCommand', cmd);
  },

  async showMain(): Promise<void> {
    await callDesktop<void>('ShowMain');
  },

  async hideMain(): Promise<void> {
    await callDesktop<void>('HideMain');
  },

  async toggleMiniPlayer(): Promise<boolean> {
    const res = await callDesktop<boolean>('ToggleMiniPlayer');
    return Boolean(res);
  },

  async showMiniPlayer(): Promise<void> {
    await callDesktop<void>('ShowMiniPlayer');
  },

  async hideMiniPlayer(): Promise<void> {
    await callDesktop<void>('HideMiniPlayer');
  },

  async setMiniExpanded(expanded: boolean): Promise<void> {
    await callDesktop<void>('SetMiniExpanded', expanded);
  },

  async setMiniAlwaysOnTop(on: boolean): Promise<void> {
    await callDesktop<void>('SetMiniAlwaysOnTop', on);
  },

  async toggleDesktopLyrics(): Promise<boolean> {
    const res = await callDesktop<boolean>('ToggleDesktopLyrics');
    return Boolean(res);
  },

  async showDesktopLyrics(): Promise<void> {
    await callDesktop<void>('ShowDesktopLyrics');
  },

  async hideDesktopLyrics(): Promise<void> {
    await callDesktop<void>('HideDesktopLyrics');
  },

  async setLyricsLocked(locked: boolean): Promise<void> {
    await callDesktop<void>('SetLyricsLocked', locked);
  },

  async updateLyricsPrefs(prefs: DesktopLyricsPrefs): Promise<DesktopOverlayState> {
    const normalized = normalizeLyricsPrefs(prefs);
    const res = await callDesktop<Partial<DesktopOverlayState>>('UpdateLyricsPrefs', normalized);
    return normalizeOverlayState(res ? res : { ...DEFAULT_OVERLAY_STATE, lyrics_prefs: normalized });
  },

  async openDataDir(): Promise<void> {
    await callDesktop<void>('OpenDataDir');
  },

  async quitApp(): Promise<void> {
    await callDesktop<void>('QuitApp');
  },

  onState(cb: (state: DesktopPlaybackState) => void): () => void {
    return subscribeEvent<DesktopPlaybackState>(DESKTOP_EVENTS.STATE, cb);
  },

  onCommand(cb: (cmd: DesktopCommand) => void): () => void {
    return subscribeEvent<DesktopCommand>(DESKTOP_EVENTS.COMMAND, cb);
  },

  onOverlayState(cb: (overlay: DesktopOverlayState) => void): () => void {
    return subscribeEvent<Partial<DesktopOverlayState>>(DESKTOP_EVENTS.OVERLAY_STATE, (raw) => {
      cb(normalizeOverlayState(raw));
    });
  },

  window: {
    async minimize(): Promise<void> {
      try {
        await getMyGo()?.window?.minimize?.();
      } catch {
        // no-op
      }
    },
    async maximize(): Promise<void> {
      try {
        await getMyGo()?.window?.maximize?.();
      } catch {
        // no-op
      }
    },
    async unmaximize(): Promise<void> {
      try {
        await getMyGo()?.window?.unmaximize?.();
      } catch {
        // no-op
      }
    },
    async toggleMaximize(): Promise<void> {
      try {
        await getMyGo()?.window?.toggleMaximize?.();
      } catch {
        // no-op
      }
    },
    async isMaximized(): Promise<boolean> {
      try {
        return Boolean(await getMyGo()?.window?.isMaximized?.());
      } catch {
        return false;
      }
    },
    async isMinimized(): Promise<boolean> {
      try {
        return Boolean(await getMyGo()?.window?.isMinimized?.());
      } catch {
        return false;
      }
    },
    async toggleFullScreen(): Promise<void> {
      try {
        await getMyGo()?.window?.toggleFullScreen?.();
      } catch {
        // no-op
      }
    },
    async setFullScreen(fullscreen: boolean): Promise<void> {
      try {
        await getMyGo()?.window?.setFullScreen?.(fullscreen);
      } catch {
        // no-op
      }
    },
    async isFullScreen(): Promise<boolean> {
      try {
        return Boolean(await getMyGo()?.window?.isFullScreen?.());
      } catch {
        return false;
      }
    },
    async close(): Promise<void> {
      try {
        await getMyGo()?.window?.close?.();
      } catch {
        // no-op
      }
    },
    async setTitle(title: string): Promise<void> {
      try {
        await getMyGo()?.window?.setTitle?.(title);
      } catch {
        // no-op
      }
    },
    async focus(): Promise<void> {
      try {
        await getMyGo()?.window?.focus?.();
      } catch {
        // no-op
      }
    },
    async isFocused(): Promise<boolean> {
      try {
        return Boolean(await getMyGo()?.window?.isFocused?.());
      } catch {
        return false;
      }
    },
    async setSize(width: number, height: number): Promise<void> {
      try {
        await getMyGo()?.window?.setSize?.(width, height);
      } catch {
        // no-op
      }
    },
    async setPosition(x: number, y: number): Promise<void> {
      try {
        await getMyGo()?.window?.setPosition?.(x, y);
      } catch {
        // no-op
      }
    },
    async center(): Promise<void> {
      try {
        await getMyGo()?.window?.center?.();
      } catch {
        // no-op
      }
    },
    async setAlwaysOnTop(on: boolean): Promise<void> {
      try {
        await getMyGo()?.window?.setAlwaysOnTop?.(on);
      } catch {
        // no-op
      }
    },
    async isAlwaysOnTop(): Promise<boolean> {
      try {
        return Boolean(await getMyGo()?.window?.isAlwaysOnTop?.());
      } catch {
        return false;
      }
    },
    async getBounds(): Promise<DesktopWindowBounds | null> {
      try {
        const b = await getMyGo()?.window?.getBounds?.();
        return b ?? null;
      } catch {
        return null;
      }
    },
  },
};
