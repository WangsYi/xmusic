import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Compass,
  FolderOpen,
  Heart,
  Library,
  ListMusic,
  ListStart,
  Loader2,
  Lock,
  MessageSquareText,
  Pause,
  PictureInPicture2,
  Play,
  Radio,
  Search,
  ShieldCheck,
  SkipBack,
  SkipForward,
  Unlock,
  User,
  X,
} from 'lucide-react';
import { api, formatTime, Playlist, TrackView } from '../api/client';
import { usePlayer } from '../store/playerStore';
import { desktopBridge, isMacLikePlatform } from '../utils/desktopBridge';
import { CoverArt } from './CoverArt';

export type PaletteTab = 'roam' | 'discover' | 'library' | 'playlists' | 'account' | 'admin';

export interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  playlists: Playlist[];
  isAdmin: boolean;
  onNavigate: (tab: PaletteTab) => void;
  onOpenFullLyrics: () => void;
  onPlayPlaylist: (pl: Playlist) => void;
}

interface PaletteItem {
  id: string;
  group: 'tracks' | 'playlists' | 'actions';
  title: string;
  subtitle?: string;
  shortcut?: string;
  active?: boolean;
  track?: TrackView;
  playlist?: Playlist;
  icon?: React.ReactNode;
  onSelect: () => void;
}

const GROUP_LABELS: Record<PaletteItem['group'], string> = {
  tracks: '曲库曲目',
  playlists: '快捷歌单',
  actions: '桌面操作与页面跳转',
};

export const CommandPalette: React.FC<CommandPaletteProps> = ({
  open,
  onClose,
  playlists,
  isAdmin,
  onNavigate,
  onOpenFullLyrics,
  onPlayPlaylist,
}) => {
  const {
    currentTrack,
    queue,
    isPlaying,
    isDesktop,
    desktopOverlay,
    playTrack,
    playNextInQueue,
    togglePlay,
    next,
    prev,
    toggleDesktopLyrics,
    toggleMiniPlayer,
    setLyricsLocked,
  } = usePlayer();

  const [query, setQuery] = useState('');
  const [tracks, setTracks] = useState<TrackView[]>([]);
  const [searching, setSearching] = useState(false);
  const [selectedIdx, setSelectedIdx] = useState(0);

  const inputRef = useRef<HTMLInputElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const reqSeqRef = useRef(0);
  const isMac = isMacLikePlatform();

  useEffect(() => {
    if (!open) {
      setQuery('');
      setTracks([]);
      setSearching(false);
      setSelectedIdx(0);
      return;
    }
    const id = window.setTimeout(() => {
      inputRef.current?.focus();
    }, 10);
    return () => window.clearTimeout(id);
  }, [open]);

  // Debounced library search when query is non-empty
  useEffect(() => {
    if (!open) return;
    const q = query.trim();
    if (!q) {
      setTracks([]);
      setSearching(false);
      return;
    }

    // Immediate instant hits from current queue while awaiting library query
    const lower = q.toLowerCase();
    const queueMatches = queue
      .filter(
        (t) =>
          t.title.toLowerCase().includes(lower) ||
          (t.artist || '').toLowerCase().includes(lower) ||
          (t.album || '').toLowerCase().includes(lower),
      )
      .slice(0, 6);
    if (queueMatches.length > 0) {
      setTracks(queueMatches);
    }

    const seq = ++reqSeqRef.current;
    setSearching(true);
    const timer = window.setTimeout(() => {
      void api
        .libraryBrowse({ q, limit: 8, sort: 'popular' })
        .then((res) => {
          if (seq !== reqSeqRef.current) return;
          setTracks(res.items || []);
        })
        .catch(() => {
          if (seq !== reqSeqRef.current) return;
          void api
            .localSearch(q)
            .then((r) => {
              if (seq === reqSeqRef.current) {
                setTracks((r.tracks || []).slice(0, 8));
              }
            })
            .catch(() => {});
        })
        .finally(() => {
          if (seq === reqSeqRef.current) {
            setSearching(false);
          }
        });
    }, 160);

    return () => window.clearTimeout(timer);
  }, [open, query, queue]);

  const items = useMemo<PaletteItem[]>(() => {
    const q = query.trim().toLowerCase();
    const out: PaletteItem[] = [];

    // 1. Track search results
    if (q) {
      for (const tr of tracks) {
        out.push({
          id: `track:${tr.id}`,
          group: 'tracks',
          title: tr.title,
          subtitle: `${tr.artist || '未知歌手'}${tr.duration_ms ? ` · ${formatTime(tr.duration_ms)}` : ''}`,
          active: currentTrack?.id === tr.id,
          track: tr,
          onSelect: () => {
            playTrack(tr, tracks);
            onClose();
          },
        });
      }
    }

    // 2. Playlists
    const matchedPlaylists = playlists
      .filter(
        (pl) =>
          !q ||
          pl.name.toLowerCase().includes(q) ||
          (pl.description || '').toLowerCase().includes(q),
      )
      .slice(0, q ? 6 : 5);

    for (const pl of matchedPlaylists) {
      out.push({
        id: `playlist:${pl.id}`,
        group: 'playlists',
        title: pl.name,
        subtitle: pl.kind === 'smart' ? '智能歌单' : `${pl.track_count} 首曲目 · 点击立即播放`,
        playlist: pl,
        onSelect: () => {
          onPlayPlaylist(pl);
          onClose();
        },
      });
    }

    // 3. Actions & Navigation
    const allActions: Array<PaletteItem & { keywords: string }> = [
      {
        id: 'act:toggle-play',
        group: 'actions',
        title: isPlaying ? '暂停播放' : '继续播放',
        subtitle: currentTrack ? `${currentTrack.title} — ${currentTrack.artist || '未知歌手'}` : '控制音频播放状态',
        shortcut: 'Space',
        icon: isPlaying ? <Pause className="h-4 w-4" /> : <Play className="h-4 w-4" />,
        keywords: 'play pause 播放 暂停',
        onSelect: () => {
          togglePlay();
          onClose();
        },
      },
      {
        id: 'act:next',
        group: 'actions',
        title: '下一首',
        shortcut: isMac ? '⌘→' : 'Ctrl+→',
        icon: <SkipForward className="h-4 w-4" />,
        keywords: 'next skip 下一首 切歌',
        onSelect: () => {
          next();
          onClose();
        },
      },
      {
        id: 'act:prev',
        group: 'actions',
        title: '上一首',
        shortcut: isMac ? '⌘←' : 'Ctrl+←',
        icon: <SkipBack className="h-4 w-4" />,
        keywords: 'prev previous 上一首',
        onSelect: () => {
          prev();
          onClose();
        },
      },
      {
        id: 'act:full-lyrics',
        group: 'actions',
        title: '展开全屏歌词舞台',
        subtitle: '沉浸封面 / 黑胶唱片 + 同步歌词',
        shortcut: 'L',
        icon: <MessageSquareText className="h-4 w-4" />,
        keywords: 'lyrics fullscreen 歌词 全屏 唱片 黑胶',
        onSelect: () => {
          onOpenFullLyrics();
          onClose();
        },
      },
    ];

    if (isDesktop) {
      allActions.push(
        {
          id: 'act:desktop-lyrics',
          group: 'actions',
          title: desktopOverlay.lyrics_visible ? '关闭桌面悬浮歌词' : '开启桌面悬浮歌词',
          subtitle: '置顶透明卡拉 OK 桌面歌词',
          shortcut: isMac ? '⌘⌥L' : 'Ctrl+Alt+L',
          active: desktopOverlay.lyrics_visible,
          icon: <span className="text-[13px] font-bold leading-none">词</span>,
          keywords: 'desktop lyrics overlay 桌面歌词 悬浮 词',
          onSelect: () => {
            void toggleDesktopLyrics();
            onClose();
          },
        },
        {
          id: 'act:mini-player',
          group: 'actions',
          title: desktopOverlay.mini_visible ? '关闭迷你播放器' : '开启迷你播放器',
          subtitle: '置顶玻璃迷你控制浮窗',
          shortcut: isMac ? '⌘⌥M' : 'Ctrl+Alt+M',
          active: desktopOverlay.mini_visible,
          icon: <PictureInPicture2 className="h-4 w-4" />,
          keywords: 'mini player compact pip 迷你 播放器 小窗',
          onSelect: () => {
            void toggleMiniPlayer();
            onClose();
          },
        },
      );

      if (desktopOverlay.lyrics_visible) {
        allActions.push({
          id: 'act:lock-lyrics',
          group: 'actions',
          title: desktopOverlay.lyrics_locked ? '解锁桌面歌词鼠标穿透' : '锁定桌面歌词（鼠标穿透）',
          shortcut: isMac ? '⌘⌥K' : 'Ctrl+Alt+K',
          active: desktopOverlay.lyrics_locked,
          icon: desktopOverlay.lyrics_locked ? (
            <Unlock className="h-4 w-4" />
          ) : (
            <Lock className="h-4 w-4" />
          ),
          keywords: 'lock unlock click through 锁定 解锁 穿透 歌词',
          onSelect: () => {
            void setLyricsLocked(!desktopOverlay.lyrics_locked);
            onClose();
          },
        });
      }

      allActions.push({
        id: 'act:open-data-dir',
        group: 'actions',
        title: '打开本地数据目录',
        subtitle: '查看本地数据库、缓存与归档文件',
        icon: <FolderOpen className="h-4 w-4" />,
        keywords: 'folder data dir cache 打开 目录 缓存 数据',
        onSelect: () => {
          void desktopBridge.openDataDir();
          onClose();
        },
      });
    }

    const navActions: Array<PaletteItem & { keywords: string }> = [
      {
        id: 'nav:roam',
        group: 'actions',
        title: '前往「漫游电台」',
        shortcut: 'Alt+1',
        icon: <Radio className="h-4 w-4" />,
        keywords: 'roam radio 漫游 电台 首页',
        onSelect: () => {
          onNavigate('roam');
          onClose();
        },
      },
      {
        id: 'nav:discover',
        group: 'actions',
        title: '前往「发现」',
        shortcut: 'Alt+2',
        icon: <Compass className="h-4 w-4" />,
        keywords: 'discover search charts 发现 榜单 搜索',
        onSelect: () => {
          onNavigate('discover');
          onClose();
        },
      },
      {
        id: 'nav:library',
        group: 'actions',
        title: '前往「曲库」',
        shortcut: 'Alt+3',
        icon: <Library className="h-4 w-4" />,
        keywords: 'library tracks artists 曲库 歌曲 歌手',
        onSelect: () => {
          onNavigate('library');
          onClose();
        },
      },
      {
        id: 'nav:playlists',
        group: 'actions',
        title: '前往「歌单」',
        shortcut: 'Alt+4',
        icon: <ListMusic className="h-4 w-4" />,
        keywords: 'playlists collections 歌单 收藏',
        onSelect: () => {
          onNavigate('playlists');
          onClose();
        },
      },
      {
        id: 'nav:account',
        group: 'actions',
        title: '前往「账号与偏好」',
        icon: <User className="h-4 w-4" />,
        keywords: 'account profile settings 账号 设置 我的',
        onSelect: () => {
          onNavigate('account');
          onClose();
        },
      },
    ];

    if (isAdmin) {
      navActions.push({
        id: 'nav:admin',
        group: 'actions',
        title: '前往「管理后台」',
        icon: <ShieldCheck className="h-4 w-4" />,
        keywords: 'admin settings system 管理 后台',
        onSelect: () => {
          onNavigate('admin');
          onClose();
        },
      });
    }

    const combinedActions = [...allActions, ...navActions];
    for (const act of combinedActions) {
      if (
        !q ||
        act.title.toLowerCase().includes(q) ||
        (act.subtitle || '').toLowerCase().includes(q) ||
        act.keywords.toLowerCase().includes(q)
      ) {
        out.push(act);
      }
    }

    return out;
  }, [
    query,
    tracks,
    playlists,
    currentTrack,
    isPlaying,
    isDesktop,
    isAdmin,
    isMac,
    desktopOverlay.lyrics_visible,
    desktopOverlay.lyrics_locked,
    desktopOverlay.mini_visible,
    playTrack,
    togglePlay,
    next,
    prev,
    toggleDesktopLyrics,
    toggleMiniPlayer,
    setLyricsLocked,
    onNavigate,
    onOpenFullLyrics,
    onPlayPlaylist,
    onClose,
  ]);

  useEffect(() => {
    setSelectedIdx(0);
  }, [query, open]);

  useEffect(() => {
    if (selectedIdx >= items.length && items.length > 0) {
      setSelectedIdx(items.length - 1);
    }
  }, [items.length, selectedIdx]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (items.length > 0) {
          setSelectedIdx((i) => (i + 1) % items.length);
        }
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (items.length > 0) {
          setSelectedIdx((i) => (i - 1 + items.length) % items.length);
        }
      } else if (e.key === 'Enter') {
        const target = items[selectedIdx];
        if (target) {
          e.preventDefault();
          target.onSelect();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [open, items, selectedIdx, onClose]);

  // Keep active row scrolled into view
  useEffect(() => {
    if (!open || !listRef.current) return;
    const el = listRef.current.querySelector<HTMLElement>(`[data-palette-idx="${selectedIdx}"]`);
    el?.scrollIntoView({ block: 'nearest' });
  }, [open, selectedIdx]);

  if (!open || typeof document === 'undefined') return null;

  let lastGroup: PaletteItem['group'] | null = null;

  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      aria-label="快捷搜索与命令面板"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      className="xm-palette-backdrop fixed inset-0 z-[110] flex items-start justify-center bg-black/62 px-4 pt-[11vh]"
    >
      <div className="liquid-glass-sheet xm-palette-panel flex w-full max-w-[600px] flex-col overflow-hidden rounded-[22px]">
        {/* Search Header */}
        <div className="flex items-center gap-3 border-b border-white/[0.09] px-4 py-3.5">
          {searching ? (
            <Loader2 className="h-[18px] w-[18px] shrink-0 animate-spin text-[#FA2D48]" />
          ) : (
            <Search className="h-[18px] w-[18px] shrink-0 text-white/50" />
          )}
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索歌曲、歌手、歌单，或输入命令（如 桌面歌词 / 迷你）…"
            className="min-w-0 flex-1 bg-transparent text-[14.5px] text-[#F5F5F7] placeholder:text-white/35 focus:outline-none"
          />
          {query && (
            <button
              type="button"
              onClick={() => {
                setQuery('');
                inputRef.current?.focus();
              }}
              aria-label="清空输入"
              className="rounded-full p-1 text-white/45 transition hover:bg-white/[0.1] hover:text-white"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="hidden shrink-0 rounded-md border border-white/[0.1] bg-white/[0.05] px-1.5 py-0.5 font-sans text-[10.5px] text-white/45 sm:inline">
            Esc
          </kbd>
        </div>

        {/* Results List */}
        <div ref={listRef} className="max-h-[58vh] overflow-y-auto p-2">
          {items.length === 0 ? (
            <div className="py-12 text-center text-[13px] text-white/42">
              {searching ? '正在搜索曲库…' : `未找到与「${query}」匹配的歌曲或命令`}
            </div>
          ) : (
            items.map((item, idx) => {
              const showHeader = item.group !== lastGroup;
              lastGroup = item.group;
              const isSelected = idx === selectedIdx;

              return (
                <React.Fragment key={item.id}>
                  {showHeader && (
                    <div className="px-3 pb-1 pt-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-white/38 first:pt-1">
                      {GROUP_LABELS[item.group]}
                    </div>
                  )}
                  <div
                    data-palette-idx={idx}
                    onMouseEnter={() => setSelectedIdx(idx)}
                    onClick={item.onSelect}
                    role="option"
                    aria-selected={isSelected}
                    className={`group flex cursor-pointer items-center gap-3 rounded-xl px-2.5 py-2 transition-colors ${
                      isSelected ? 'bg-white/[0.11] text-white' : 'text-[#F5F5F7]/85 hover:bg-white/[0.06]'
                    }`}
                  >
                    {/* Leading Visual */}
                    {item.track ? (
                      <CoverArt
                        src={item.track.cover_url}
                        title={item.track.title}
                        seed={item.track.id}
                        rounded="md"
                        className="h-9 w-9 shrink-0"
                      />
                    ) : item.playlist ? (
                      item.playlist.source_origin === 'system:favorites' ? (
                        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-gradient-to-br from-[#FA2D48]/50 to-[#18181d]">
                          <Heart className="h-4 w-4 fill-[#FA2D48] text-[#FA2D48]" />
                        </div>
                      ) : (
                        <CoverArt
                          src={item.playlist.cover_url}
                          title={item.playlist.name}
                          seed={item.playlist.id}
                          rounded="md"
                          className="h-9 w-9 shrink-0"
                        />
                      )
                    ) : (
                      <div
                        className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border ${
                          item.active
                            ? 'border-[#FA2D48]/45 bg-[#FA2D48]/18 text-[#FF5B71]'
                            : 'border-white/[0.08] bg-white/[0.05] text-white/70'
                        }`}
                      >
                        {item.icon}
                      </div>
                    )}

                    {/* Text */}
                    <div className="min-w-0 flex-1">
                      <div
                        className={`truncate text-[13.5px] font-medium ${
                          item.active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                        }`}
                      >
                        {item.title}
                      </div>
                      {item.subtitle && (
                        <div className="truncate text-[11.5px] text-white/46">
                          {item.subtitle}
                        </div>
                      )}
                    </div>

                    {/* Secondary Action for Tracks: Play Next */}
                    {item.track && (
                      <button
                        type="button"
                        title="下一首播放"
                        onClick={(e) => {
                          e.stopPropagation();
                          playNextInQueue(item.track!);
                          onClose();
                        }}
                        className="shrink-0 rounded-lg p-1.5 text-white/40 opacity-0 transition hover:bg-white/[0.12] hover:text-white group-hover:opacity-100"
                      >
                        <ListStart className="h-3.5 w-3.5" />
                      </button>
                    )}

                    {/* Shortcut Pill */}
                    {item.shortcut && (
                      <kbd className="shrink-0 rounded-md border border-white/[0.1] bg-black/30 px-1.5 py-0.5 font-sans text-[10.5px] text-white/48">
                        {item.shortcut}
                      </kbd>
                    )}
                  </div>
                </React.Fragment>
              );
            })
          )}
        </div>

        {/* Footer Hints */}
        <div className="flex items-center justify-between border-t border-white/[0.07] bg-black/20 px-4 py-2 text-[11px] text-white/40">
          <div className="flex items-center gap-3">
            <span>↑↓ 导航</span>
            <span>↵ 执行</span>
            <span>Esc 关闭</span>
          </div>
          <span>{isMac ? '⌘K 随时呼出' : 'Ctrl+K 随时呼出'}</span>
        </div>
      </div>
    </div>,
    document.body,
  );
};
