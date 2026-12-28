import React, { useEffect, useState } from 'react';
import {
  HardDrive,
  Lock,
  Minus,
  PictureInPicture2,
  Search,
  Square,
  X,
} from 'lucide-react';
import { usePlayer } from '../store/playerStore';
import {
  desktopBridge,
  getDesktopPlatform,
  isMyGoDesktop,
} from '../utils/desktopBridge';

export interface DesktopTitlebarProps {
  onOpenSearch: () => void;
}

const RestoreWindowIcon: React.FC<{ className?: string }> = ({ className }) => (
  <svg
    viewBox="0 0 12 12"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.25"
    strokeLinecap="round"
    strokeLinejoin="round"
    className={className}
    aria-hidden="true"
  >
    <rect x="2" y="4" width="6.5" height="6.5" rx="1" />
    <path d="M4.2 4V2.5a1 1 0 0 1 1-1H9.5a1 1 0 0 1 1 1v4.3a1 1 0 0 1-1 1H8.5" />
  </svg>
);

export const DesktopTitlebar: React.FC<DesktopTitlebarProps> = ({ onOpenSearch }) => {
  const isDesktop = isMyGoDesktop();
  const platform = getDesktopPlatform();
  const isMac = platform === 'darwin';

  const {
    desktopInfo,
    desktopOverlay,
    toggleDesktopLyrics,
    toggleMiniPlayer,
    currentTrack,
    isPlaying,
  } = usePlayer();

  const [isMaximized, setIsMaximized] = useState(false);

  useEffect(() => {
    if (!isDesktop || isMac) return;
    let active = true;
    const syncMax = () => {
      void desktopBridge.window.isMaximized().then((val) => {
        if (active) setIsMaximized(val);
      });
    };
    syncMax();
    window.addEventListener('resize', syncMax);
    return () => {
      active = false;
      window.removeEventListener('resize', syncMax);
    };
  }, [isDesktop, isMac]);

  if (!isDesktop) return null;

  const shortcutHint = isMac ? '⌘K' : 'Ctrl K';
  const localDirTooltip = desktopInfo?.data_dir
    ? `本地模式 · 点击打开数据目录 (${desktopInfo.data_dir})`
    : '本地模式 · 点击打开数据目录';

  const handleToggleMaximize = async () => {
    await desktopBridge.window.toggleMaximize();
    const next = await desktopBridge.window.isMaximized();
    setIsMaximized(next);
  };

  return (
    <header
      role="banner"
      aria-label="桌面标题栏"
      className="xm-drag-region fixed inset-x-0 top-0 z-[70] flex h-10 items-center justify-between gap-2 border-b border-white/[0.07] bg-[#101014]/96 px-2.5 text-[#F5F5F7]"
    >
      {/* Left: macOS traffic-light spacer OR Brand + Local Mode Indicator */}
      <div className="flex min-w-0 flex-1 items-center gap-2">
        {isMac && <div className="w-[70px] shrink-0" aria-hidden="true" />}

        <div className="flex shrink-0 items-center gap-1.5 pl-1">
          <span
            className={`h-2 w-2 rounded-full bg-[#FA2D48] ${
              isPlaying ? 'shadow-[0_0_8px_rgba(250,45,72,0.75)]' : ''
            }`}
            aria-hidden="true"
          />
          <span className="text-[13px] font-semibold tracking-tight text-[#F5F5F7]">
            XMusic
          </span>
        </div>

        <button
          type="button"
          onClick={() => void desktopBridge.openDataDir()}
          title={localDirTooltip}
          className="xm-no-drag hidden items-center gap-1 rounded-full border border-emerald-400/20 bg-emerald-500/[0.09] px-2 py-[2px] text-[10.5px] font-medium text-emerald-300/90 transition hover:border-emerald-400/35 hover:bg-emerald-500/[0.16] lg:inline-flex"
        >
          <HardDrive className="h-2.5 w-2.5" />
          <span>本地模式</span>
        </button>

        {currentTrack && (
          <span className="hidden max-w-[180px] truncate text-[11px] text-white/35 xl:inline">
            · {currentTrack.title}
          </span>
        )}
      </div>

      {/* Center: Quick Spotlight Search Pill (Ctrl+K / Cmd+K) */}
      <div className="flex shrink-0 items-center justify-center">
        <button
          type="button"
          onClick={onOpenSearch}
          title={`快捷搜索与命令 (${shortcutHint})`}
          className="xm-no-drag group flex h-[27px] w-[220px] items-center justify-between gap-2 rounded-full border border-white/[0.09] bg-white/[0.05] px-3 text-[11.5px] text-white/50 transition hover:border-white/[0.18] hover:bg-white/[0.09] hover:text-white/80 sm:w-[300px] md:w-[340px]"
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <Search className="h-3.5 w-3.5 shrink-0 text-white/45 transition group-hover:text-white/75" />
            <span className="truncate">搜索曲库、歌单或命令…</span>
          </span>
          <kbd className="shrink-0 rounded-md border border-white/[0.1] bg-black/30 px-1.5 py-[1px] font-sans text-[10px] font-medium text-white/45">
            {shortcutHint}
          </kbd>
        </button>
      </div>

      {/* Right: Desktop Lyrics + Mini Player + Windows/Linux Native Chrome */}
      <div className="xm-no-drag flex flex-1 items-center justify-end gap-1">
        <button
          type="button"
          onClick={() => void toggleDesktopLyrics()}
          aria-pressed={desktopOverlay.lyrics_visible}
          title={
            desktopOverlay.lyrics_visible
              ? desktopOverlay.lyrics_locked
                ? '桌面歌词已锁定 · 点击关闭 (Ctrl+Alt+L)'
                : '关闭桌面歌词 (Ctrl+Alt+L)'
              : '开启桌面歌词 (Ctrl+Alt+L)'
          }
          className={`relative flex h-7 items-center gap-1 rounded-lg px-2 text-[12px] font-semibold transition active:scale-95 ${
            desktopOverlay.lyrics_visible
              ? 'xm-overlay-active'
              : 'text-white/60 hover:bg-white/[0.08] hover:text-white'
          }`}
        >
          <span className="leading-none">词</span>
          {desktopOverlay.lyrics_visible && desktopOverlay.lyrics_locked && (
            <Lock className="h-2.5 w-2.5 opacity-85" />
          )}
        </button>

        <button
          type="button"
          onClick={() => void toggleMiniPlayer()}
          aria-pressed={desktopOverlay.mini_visible}
          title={
            desktopOverlay.mini_visible
              ? '关闭迷你播放器 (Ctrl+Alt+M)'
              : '开启迷你播放器 (Ctrl+Alt+M)'
          }
          className={`flex h-7 w-7 items-center justify-center rounded-lg transition active:scale-95 ${
            desktopOverlay.mini_visible
              ? 'xm-overlay-active'
              : 'text-white/60 hover:bg-white/[0.08] hover:text-white'
          }`}
        >
          <PictureInPicture2 className="h-3.5 w-3.5" />
        </button>

        {!isMac && (
          <>
            <div className="mx-1 h-4 w-px bg-white/[0.09]" aria-hidden="true" />

            <button
              type="button"
              onClick={() => void desktopBridge.window.minimize()}
              aria-label="最小化窗口"
              title="最小化"
              className="flex h-7 w-8 items-center justify-center rounded-md text-white/65 transition hover:bg-white/[0.09] hover:text-white"
            >
              <Minus className="h-3.5 w-3.5" />
            </button>

            <button
              type="button"
              onClick={() => void handleToggleMaximize()}
              aria-label={isMaximized ? '还原窗口' : '最大化窗口'}
              title={isMaximized ? '还原' : '最大化'}
              className="flex h-7 w-8 items-center justify-center rounded-md text-white/65 transition hover:bg-white/[0.09] hover:text-white"
            >
              {isMaximized ? (
                <RestoreWindowIcon className="h-3 w-3" />
              ) : (
                <Square className="h-3 w-3" />
              )}
            </button>

            <button
              type="button"
              onClick={() => void desktopBridge.window.close()}
              aria-label="隐藏到系统托盘"
              title="关闭（隐藏到托盘）"
              className="flex h-7 w-8 items-center justify-center rounded-md text-white/65 transition hover:bg-[#E81123] hover:text-white"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </>
        )}
      </div>
    </header>
  );
};
