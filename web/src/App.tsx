import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Compass,
  Download,
  Heart,
  Library,
  ListMusic,
  Loader2,
  Play,
  Radio,
  Search,
  ShieldCheck,
  User,
  X,
} from 'lucide-react';
import { AndroidReleaseInfo, Playlist, TrackView, api, coverUrl } from './api/client';
import {
  getNativeBridge,
  getNativeInfo,
  subscribeNativeAudioEvents,
} from './audio/nativeBridge';
import { useAuth } from './store/authStore';
import { usePlayer } from './store/playerStore';
import { getSWRCache, setSWRCache } from './utils/swrCache';
import { isMacLikePlatform, isMyGoDesktop } from './utils/desktopBridge';
import { CommandPalette } from './components/CommandPalette';
import { CoverArt } from './components/CoverArt';
import { DesktopTitlebar } from './components/DesktopTitlebar';
import { PlayerBar } from './components/PlayerBar';
import { RoamView } from './pages/RoamView';
import { DiscoverView } from './pages/DiscoverView';
import { LibraryView } from './pages/LibraryView';
import { PlaylistsView } from './pages/PlaylistsView';
import { AccountView } from './pages/AccountView';
import { AdminView } from './pages/AdminView';

type Tab = 'roam' | 'discover' | 'library' | 'playlists' | 'account' | 'admin';

interface NavItem {
  id: Tab;
  label: string;
  icon: React.FC<{ className?: string }>;
}

const primaryNavItems: NavItem[] = [
  { id: 'roam', label: '漫游电台', icon: Radio },
  { id: 'discover', label: '发现', icon: Compass },
  { id: 'library', label: '曲库', icon: Library },
  { id: 'playlists', label: '歌单', icon: ListMusic },
];

const mobilePrimaryTabs: NavItem[] = [
  { id: 'roam', label: '漫游', icon: Radio },
  { id: 'discover', label: '发现', icon: Compass },
  { id: 'library', label: '曲库', icon: Library },
  { id: 'playlists', label: '歌单', icon: ListMusic },
  { id: 'account', label: '我的', icon: User },
];

function readInitialTab(): Tab {
  try {
    const param = new URLSearchParams(window.location.search).get('tab');
    if (
      param === 'roam' ||
      param === 'discover' ||
      param === 'library' ||
      param === 'playlists' ||
      param === 'account'
    ) {
      return param;
    }
  } catch {
    // ignore URL parse errors
  }
  return 'roam';
}

export default function App() {
  const { user, isAdmin, isGuest, loading: authLoading } = useAuth();
  const {
    playTrack,
    desktopOpenLyricsSeq,
    desktopOpenSearchSeq,
    toggleDesktopLyrics,
    toggleMiniPlayer,
  } = usePlayer();

  const isDesktop = isMyGoDesktop();
  const isMac = isMacLikePlatform();

  const [tab, setTab] = useState<Tab>(() => readInitialTab());
  const [visitedTabs, setVisitedTabs] = useState<Set<Tab>>(() => new Set<Tab>([readInitialTab()]));
  const [seedTrack, setSeedTrack] = useState<{ id: string; title: string } | null>(null);
  const [hideMiniBar, setHideMiniBar] = useState(false);
  const [openFullRequest, setOpenFullRequest] = useState<{
    seq: number;
    view?: 'cover' | 'lyrics';
  } | null>(null);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [sidebarPlaylists, setSidebarPlaylists] = useState<Playlist[]>(
    () => getSWRCache<Playlist[]>('playlists:list') || [],
  );
  const [playingPlaylistId, setPlayingPlaylistId] = useState<string | null>(null);
  const [shellUpdate, setShellUpdate] = useState<AndroidReleaseInfo | null>(null);
  const [shellUpdateDismissed, setShellUpdateDismissed] = useState(false);
  const [shellUpdatePct, setShellUpdatePct] = useState<number | null>(null);
  const [shellUpdateMsg, setShellUpdateMsg] = useState('');

  // Mark <html> when running inside MyGo Desktop shell so --xm-titlebar-h applies cleanly
  useEffect(() => {
    if (typeof document === 'undefined') return;
    document.documentElement.classList.toggle('xm-desktop', isDesktop);
    return () => {
      document.documentElement.classList.remove('xm-desktop');
    };
  }, [isDesktop]);

  useEffect(() => {
    const info = getNativeInfo();
    if (!info) return;
    let cancelled = false;
    void api
      .getAppVersion()
      .then((res) => {
        if (cancelled) return;
        const latest = res.android;
        if (latest?.available && (latest.version_code || 0) > info.versionCode) {
          setShellUpdate(latest);
        }
      })
      .catch(() => {});
    const unsub = subscribeNativeAudioEvents((ev) => {
      if (ev.type === 'updateProgress') {
        setShellUpdatePct(ev.percent);
        if (ev.status === 'downloading') setShellUpdateMsg(`下载中 ${ev.percent}%`);
        else if (ev.status === 'verifying') setShellUpdateMsg('校验安装包…');
        else if (ev.status === 'installing') setShellUpdateMsg('调起安装器…');
        else if (ev.status === 'permission_needed') setShellUpdateMsg('请授权安装未知应用');
        else if (ev.status === 'error') setShellUpdateMsg(ev.message || '更新失败');
      }
    });
    return () => {
      cancelled = true;
      unsub();
    };
  }, []);

  const triggerBannerUpdate = () => {
    const bridge = getNativeBridge();
    if (!bridge || !shellUpdate) return;
    const absUrl = new URL(
      shellUpdate.download_url || '/app/xmusic-latest.apk',
      window.location.origin,
    ).href;
    setShellUpdatePct(0);
    setShellUpdateMsg('准备下载…');
    if (typeof bridge.downloadAndInstallApkWithHash === 'function') {
      bridge.downloadAndInstallApkWithHash(absUrl, shellUpdate.sha256 || '');
    } else {
      bridge.downloadAndInstallApk(absUrl);
    }
  };

  const markVisited = useCallback((id: Tab) => {
    setVisitedTabs((prev) => {
      if (prev.has(id)) return prev;
      const next = new Set(prev);
      next.add(id);
      return next;
    });
  }, []);

  useEffect(() => {
    if (tab === 'admin' && !authLoading && !isAdmin) {
      setTab('roam');
    }
  }, [tab, authLoading, isAdmin]);

  useEffect(() => {
    if (authLoading) return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      if (cancelled) return;
      void api
        .listCharts()
        .then((res) => {
          if (!cancelled) setSWRCache('charts:list', res.charts || [], true);
        })
        .catch(() => {});
      void api
        .libraryFacets('all')
        .then((res) => {
          if (!cancelled) setSWRCache('library:facets:all', res, true);
        })
        .catch(() => {});
      void api
        .listPlaylists()
        .then((res) => {
          if (!cancelled) {
            const list = res.playlists || [];
            setSWRCache('playlists:list', list, true);
            setSidebarPlaylists(list);
          }
        })
        .catch(() => {});
    }, 900);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [authLoading]);

  const handleOpenFullPlayer = useCallback((view?: 'cover' | 'lyrics') => {
    setOpenFullRequest((prev) => ({ seq: (prev?.seq ?? 0) + 1, view }));
  }, []);

  const navigate = useCallback(
    (id: Tab) => {
      if (id === 'admin' && !isAdmin) return;
      if (id !== 'roam') {
        setHideMiniBar(false);
      }
      markVisited(id);
      setTab(id);
    },
    [isAdmin, markVisited],
  );

  // Respond to MyGo Desktop IPC open_lyrics / open_search commands
  useEffect(() => {
    if (desktopOpenLyricsSeq > 0) {
      handleOpenFullPlayer('lyrics');
    }
  }, [desktopOpenLyricsSeq, handleOpenFullPlayer]);

  useEffect(() => {
    if (desktopOpenSearchSeq > 0) {
      setPaletteOpen(true);
    }
  }, [desktopOpenSearchSeq]);

  // Global desktop keyboard shortcuts: Ctrl/Cmd+K, L, Alt+1..4, Ctrl/Cmd+Shift+L/M
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = e.ctrlKey || e.metaKey;
      const key = e.key.toLowerCase();

      // Command Palette: Ctrl+K / Cmd+K (works even while focused in an input)
      if (mod && !e.altKey && !e.shiftKey && key === 'k') {
        e.preventDefault();
        setPaletteOpen((open) => !open);
        return;
      }

      if (isDesktop && mod && e.shiftKey && !e.altKey && key === 'l') {
        e.preventDefault();
        void toggleDesktopLyrics();
        return;
      }

      if (isDesktop && mod && e.shiftKey && !e.altKey && key === 'm') {
        e.preventDefault();
        void toggleMiniPlayer();
        return;
      }

      if (paletteOpen) return;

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

      if (e.altKey && !mod && !e.shiftKey) {
        if (e.key === '1') {
          e.preventDefault();
          navigate('roam');
        } else if (e.key === '2') {
          e.preventDefault();
          navigate('discover');
        } else if (e.key === '3') {
          e.preventDefault();
          navigate('library');
        } else if (e.key === '4') {
          e.preventDefault();
          navigate('playlists');
        }
        return;
      }

      if (!mod && !e.altKey && !e.shiftKey && key === 'l') {
        e.preventDefault();
        handleOpenFullPlayer('lyrics');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    isDesktop,
    paletteOpen,
    navigate,
    handleOpenFullPlayer,
    toggleDesktopLyrics,
    toggleMiniPlayer,
  ]);

  const handlePlayQuickPlaylist = useCallback(
    async (pl: Playlist) => {
      if (playingPlaylistId === pl.id) return;
      const cached = getSWRCache<{ playlist: Playlist; tracks: TrackView[] }>(
        `playlists:detail:${pl.id}`,
      );
      if (cached && cached.tracks && cached.tracks.length > 0) {
        playTrack(cached.tracks[0], cached.tracks);
        return;
      }
      setPlayingPlaylistId(pl.id);
      try {
        const res = await api.getPlaylist(pl.id);
        const list = res.tracks || [];
        setSWRCache(`playlists:detail:${pl.id}`, { playlist: res.playlist, tracks: list }, true);
        if (list.length > 0) {
          playTrack(list[0], list);
        } else {
          navigate('playlists');
        }
      } catch {
        navigate('playlists');
      } finally {
        setPlayingPlaylistId(null);
      }
    },
    [playingPlaylistId, playTrack, navigate],
  );

  const quickPlaylists = useMemo(() => {
    if (sidebarPlaylists.length === 0) return [];
    const sorted = [...sidebarPlaylists].sort((a, b) => {
      const aFav = a.source_origin === 'system:favorites' ? 2 : a.is_pinned ? 1 : 0;
      const bFav = b.source_origin === 'system:favorites' ? 2 : b.is_pinned ? 1 : 0;
      if (aFav !== bFav) return bFav - aFav;
      return (b.updated_at || 0) - (a.updated_at || 0);
    });
    return sorted.slice(0, 7);
  }, [sidebarPlaylists]);

  const openSimilarRoam = (tr: TrackView) => {
    setSeedTrack({ id: tr.id, title: tr.title });
    markVisited('roam');
    setTab('roam');
  };

  const renderNavButton = ({ id, label, icon: Icon }: NavItem, quiet = false) => {
    const active = tab === id;
    return (
      <button
        key={id}
        type="button"
        onClick={() => navigate(id)}
        className={`xm-nav-item flex w-full items-center gap-2.5 rounded-lg px-2.5 py-[7px] text-[13px] font-medium ${
          active
            ? 'xm-nav-item-active bg-white/[0.09] text-[#F5F5F7]'
            : quiet
              ? 'text-white/45 hover:bg-white/[0.04] hover:text-white/80'
              : 'text-white/62 hover:bg-white/[0.05] hover:text-[#F5F5F7]'
        }`}
      >
        <Icon className={`h-4 w-4 shrink-0 ${active ? 'text-[#FA2D48]' : 'opacity-80'}`} />
        <span className="truncate">{label}</span>
      </button>
    );
  };

  const accountLabel = isGuest ? '游客 · 注册/登录' : user?.username || '我的账号';

  return (
    <div
      className="flex min-h-[100dvh] overflow-x-hidden bg-[#0D0D0F] text-[#F5F5F7]"
      style={{ paddingTop: 'var(--xm-titlebar-h, 0px)' }}
    >
      {/* Frameless Custom Titlebar (Renders ONLY inside MyGo Desktop) */}
      {isDesktop && <DesktopTitlebar onOpenSearch={() => setPaletteOpen(true)} />}

      {/* Crisp Obsidian Desktop Sidebar */}
      <aside
        className="hidden w-56 shrink-0 flex-col border-r border-white/[0.07] bg-[#131316]/96 px-3 py-4 md:sticky md:flex md:overflow-y-auto md:pb-24"
        style={{
          top: 'var(--xm-titlebar-h, 0px)',
          height: 'calc(100vh - var(--xm-titlebar-h, 0px))',
        }}
      >
        {/* Minimalist Typographic Wordmark (hidden when DesktopTitlebar owns top brand) */}
        {!isDesktop && (
          <div className="mb-4 px-2.5 pt-1">
            <div className="flex items-baseline gap-1.5">
              <span className="text-[19px] font-semibold tracking-tight text-[#F5F5F7]">XMusic</span>
              <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" aria-hidden="true" />
            </div>
            <div className="mt-0.5 text-[11px] font-normal tracking-wide text-white/35">
              Personal Audio Library
            </div>
          </div>
        )}

        {/* Quick Search Trigger Pill (web desktop convenience; DesktopTitlebar has centered pill) */}
        {!isDesktop && (
          <button
            type="button"
            onClick={() => setPaletteOpen(true)}
            className="mb-4 flex w-full items-center justify-between gap-2 rounded-xl border border-white/[0.08] bg-white/[0.04] px-2.5 py-1.5 text-[12px] text-white/48 transition hover:border-white/[0.16] hover:bg-white/[0.07] hover:text-white/80"
          >
            <span className="flex items-center gap-1.5">
              <Search className="h-3.5 w-3.5" />
              <span>快捷搜索</span>
            </span>
            <kbd className="rounded border border-white/[0.09] bg-black/30 px-1.5 py-[1px] font-sans text-[10px] text-white/40">
              {isMac ? '⌘K' : 'Ctrl K'}
            </kbd>
          </button>
        )}

        {/* Pure Music Navigation */}
        <nav aria-label="桌面主导航" className="space-y-0.5">
          {primaryNavItems.map((item) => renderNavButton(item))}
        </nav>

        {/* Quick Pinned / Recent Playlists */}
        {quickPlaylists.length > 0 && (
          <div className="mt-5 flex min-h-0 flex-1 flex-col border-t border-white/[0.06] pt-3.5">
            <div className="mb-1.5 flex items-center justify-between px-2.5">
              <span className="text-[10.5px] font-semibold uppercase tracking-wider text-white/35">
                快捷歌单
              </span>
              <button
                type="button"
                onClick={() => navigate('playlists')}
                className="text-[10.5px] text-white/38 transition hover:text-white/75"
              >
                全部
              </button>
            </div>
            <div className="no-scrollbar space-y-0.5 overflow-y-auto">
              {quickPlaylists.map((pl) => {
                const isFav = pl.source_origin === 'system:favorites';
                const loadingThis = playingPlaylistId === pl.id;
                return (
                  <button
                    key={pl.id}
                    type="button"
                    onClick={() => void handlePlayQuickPlaylist(pl)}
                    title={`播放歌单「${pl.name}」`}
                    className="group flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left transition hover:bg-white/[0.055]"
                  >
                    <div className="relative h-6 w-6 shrink-0 overflow-hidden rounded-md">
                      {isFav ? (
                        <div className="flex h-full w-full items-center justify-center bg-gradient-to-br from-[#FA2D48]/55 to-[#2a1218]">
                          <Heart className="h-3 w-3 fill-[#FA2D48] text-[#FA2D48]" />
                        </div>
                      ) : (
                        <CoverArt
                          src={pl.cover_url ? coverUrl(pl.cover_url) : undefined}
                          title={pl.name}
                          seed={pl.id}
                          rounded="sm"
                          className="h-full w-full"
                        />
                      )}
                      <div className="absolute inset-0 flex items-center justify-center bg-black/50 opacity-0 transition group-hover:opacity-100">
                        {loadingThis ? (
                          <Loader2 className="h-3 w-3 animate-spin text-white" />
                        ) : (
                          <Play className="h-2.5 w-2.5 fill-current text-white" />
                        )}
                      </div>
                    </div>
                    <span className="min-w-0 flex-1 truncate text-[12px] text-white/68 transition group-hover:text-[#F5F5F7]">
                      {pl.name}
                    </span>
                    <span className="shrink-0 text-[10.5px] tabular-nums text-white/28">
                      {pl.track_count}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* Quiet Bottom Links */}
        <div className="mt-auto border-t border-white/[0.07] pt-3">
          <div className="space-y-0.5">
            {renderNavButton({ id: 'account', label: accountLabel, icon: User }, true)}
            {isAdmin && renderNavButton({ id: 'admin', label: '管理后台', icon: ShieldCheck }, true)}
          </div>
        </div>
      </aside>

      {/* Main Content Stage */}
      <div className="flex min-w-0 flex-1 flex-col">
        <main
          className={`mx-auto flex w-full max-w-6xl flex-1 flex-col px-4 sm:px-6 md:px-8 md:pt-6 ${
            tab === 'roam'
              ? 'pb-[calc(5.25rem+env(safe-area-inset-bottom))] pt-[calc(0.45rem+env(safe-area-inset-top))] md:pb-16'
              : 'pb-44 pt-[calc(0.65rem+env(safe-area-inset-top))] md:pb-28'
          }`}
        >
          {shellUpdate && !shellUpdateDismissed && (
            <div className="liquid-glass-pill mb-4 flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border border-[#FA2D48]/35 px-4 py-2.5">
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px] font-semibold text-[#F5F5F7]">
                  发现新版客户端 v{shellUpdate.version_name}
                  {shellUpdateMsg ? ` · ${shellUpdateMsg}` : ''}
                </div>
                {shellUpdatePct !== null && (
                  <div className="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-white/[0.12]">
                    <div
                      className="h-full rounded-full bg-[#FA2D48] transition-all"
                      style={{ width: `${Math.max(0, Math.min(100, shellUpdatePct))}%` }}
                    />
                  </div>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <button
                  type="button"
                  onClick={triggerBannerUpdate}
                  className="inline-flex min-h-[34px] items-center gap-1 rounded-full bg-[#FA2D48] px-3.5 text-[12px] font-semibold text-white transition hover:bg-[#FA2D48]/90"
                >
                  <Download className="h-3.5 w-3.5" />
                  立即更新
                </button>
                <button
                  type="button"
                  onClick={() => setShellUpdateDismissed(true)}
                  aria-label="忽略更新提示"
                  className="rounded-full p-1.5 text-white/50 transition hover:bg-white/[0.1] hover:text-white"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          )}
          {visitedTabs.has('roam') && (
            <div className={tab === 'roam' ? 'xm-view-enter flex flex-1 flex-col' : 'hidden'}>
              <RoamView
                isVisibleTab={tab === 'roam'}
                seedTrackId={seedTrack?.id ?? null}
                seedTitle={seedTrack?.title}
                onClearSeed={() => setSeedTrack(null)}
                onOpenFullPlayer={handleOpenFullPlayer}
                onHideMiniBarChange={setHideMiniBar}
              />
            </div>
          )}
          {visitedTabs.has('discover') && (
            <div className={tab === 'discover' ? 'xm-view-enter' : 'hidden'}>
              <DiscoverView
                onOpenCollection={() => {
                  if (isAdmin) navigate('admin');
                }}
              />
            </div>
          )}
          {visitedTabs.has('library') && (
            <div className={tab === 'library' ? 'xm-view-enter' : 'hidden'}>
              <LibraryView onSimilarRoam={openSimilarRoam} />
            </div>
          )}
          {visitedTabs.has('playlists') && (
            <div className={tab === 'playlists' ? 'xm-view-enter' : 'hidden'}>
              <PlaylistsView isVisibleTab={tab === 'playlists'} />
            </div>
          )}
          {tab === 'account' && (
            <div className="xm-view-enter">
              <AccountView onOpenAdmin={() => navigate('admin')} />
            </div>
          )}
          {isAdmin && tab === 'admin' && (
            <div className="xm-view-enter">
              <AdminView />
            </div>
          )}
        </main>
      </div>

      {/* Soft bottom gradient scrim so scrolled content fades behind dock */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-x-0 bottom-0 z-20 h-36 bg-gradient-to-t from-[#0D0D0F] via-[#0D0D0F]/85 to-transparent md:hidden"
      />

      {/* Floating Apple iOS 26 Smoked Dark Liquid Glass Mobile Capsule Dock */}
      <nav
        aria-label="移动端主导航"
        className="pointer-events-none fixed inset-x-0 bottom-0 z-30 pb-[calc(0.5rem+env(safe-area-inset-bottom))] md:hidden"
      >
        <div className="liquid-glass-pill pointer-events-auto mx-3 grid h-16 grid-cols-5 items-center rounded-[28px] p-1.5">
          {mobilePrimaryTabs.map(({ id, label, icon: Icon }) => {
            const active = tab === id || (id === 'account' && tab === 'admin');
            return (
              <button
                key={id}
                type="button"
                onClick={() => navigate(id)}
                aria-current={active ? 'page' : undefined}
                className={`relative flex h-full flex-col items-center justify-center gap-0.5 rounded-[22px] transition-all active:scale-[0.95] ${
                  active
                    ? 'liquid-glass-active-pill text-white'
                    : 'text-white/70 hover:text-white'
                }`}
              >
                <Icon className={`h-[19px] w-[19px] ${active ? 'text-[#FA2D48]' : ''}`} />
                <span className="text-[10.5px] font-medium leading-none">{label}</span>
              </button>
            );
          })}
        </div>
      </nav>

      <PlayerBar hideMiniBar={hideMiniBar} openFullRequest={openFullRequest} />

      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        playlists={sidebarPlaylists}
        isAdmin={isAdmin}
        onNavigate={navigate}
        onOpenFullLyrics={() => handleOpenFullPlayer('lyrics')}
        onPlayPlaylist={(pl) => void handlePlayQuickPlaylist(pl)}
      />
    </div>
  );
}
