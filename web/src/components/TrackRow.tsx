import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  Cloud,
  CloudDownload,
  Copy,
  Heart,
  ListMusic,
  ListPlus,
  ListStart,
  MoreHorizontal,
  Pin,
  Play,
  Plus,
} from 'lucide-react';
import { api, formatTime, Playlist, TrackView } from '../api/client';
import { usePlayer } from '../store/playerStore';
import { getSWRCache, invalidateSWRCache } from '../utils/swrCache';
import { ContextMenu, ContextMenuItem } from './ContextMenu';
import { CoverArt } from './CoverArt';

interface TrackRowProps {
  track: TrackView;
  list: TrackView[];
  index: number;
  playlists?: Playlist[];
  onRefresh?: () => void;
  onAddToPlaylist?: (playlistId: string, trackId: string) => void;
  onStarChange?: (trackId: string, starred: boolean) => void;
  onPlay?: (track: TrackView, list?: TrackView[]) => void;
  showCollection?: boolean;
  extraAction?: React.ReactNode;
}

async function copyTextToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fallback below
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export const TrackRow: React.FC<TrackRowProps> = ({
  track,
  list,
  index,
  playlists,
  onAddToPlaylist,
  onStarChange,
  onPlay,
  showCollection = true,
  extraAction,
}) => {
  const {
    currentTrack,
    isPlaying,
    playTrack,
    playNextInQueue,
    addToQueueEnd,
    updateTrackInQueue,
  } = usePlayer();
  const active = currentTrack?.id === track.id;

  const [menuState, setMenuState] = useState<{ open: boolean; x: number; y: number }>({
    open: false,
    x: 0,
    y: 0,
  });
  const [feedback, setFeedback] = useState<string | null>(null);
  const feedbackTimerRef = useRef<number | null>(null);

  const flashFeedback = useCallback((msg: string) => {
    setFeedback(msg);
    if (feedbackTimerRef.current !== null) {
      window.clearTimeout(feedbackTimerRef.current);
    }
    feedbackTimerRef.current = window.setTimeout(() => {
      setFeedback(null);
      feedbackTimerRef.current = null;
    }, 1800);
  }, []);

  useEffect(
    () => () => {
      if (feedbackTimerRef.current !== null) {
        window.clearTimeout(feedbackTimerRef.current);
      }
    },
    [],
  );

  const performPlay = useCallback(() => {
    if (onPlay) {
      onPlay(track, list);
    } else {
      playTrack(track, list);
    }
  }, [onPlay, playTrack, track, list]);

  const performToggleStar = useCallback(async () => {
    const next = !track.is_starred;
    await api.starTrack(track.id, next);
    track.is_starred = next;
    updateTrackInQueue(track.id, { is_starred: next });
    onStarChange?.(track.id, next);
  }, [track, updateTrackInQueue, onStarChange]);

  const performTogglePin = useCallback(async () => {
    const next = !track.is_pinned;
    await api.pinTrack(track.id, next);
    track.is_pinned = next;
    updateTrackInQueue(track.id, { is_pinned: next });
    flashFeedback(next ? '已固定缓存' : '已取消固定');
  }, [track, updateTrackInQueue, flashFeedback]);

  const performCache = useCallback(async () => {
    await api.cacheTrack(track.id);
    flashFeedback('已加入本地缓存');
  }, [track.id, flashFeedback]);

  const performAddToPlaylist = useCallback(
    async (playlistId: string, playlistName?: string) => {
      if (onAddToPlaylist) {
        onAddToPlaylist(playlistId, track.id);
        flashFeedback(playlistName ? `已加入「${playlistName}」` : '已添加到歌单');
        return;
      }
      try {
        await api.addPlaylistTrack(playlistId, track.id);
        invalidateSWRCache(`playlists:detail:${playlistId}`);
        flashFeedback(playlistName ? `已加入「${playlistName}」` : '已添加到歌单');
      } catch {
        flashFeedback('添加到歌单失败');
      }
    },
    [onAddToPlaylist, track.id, flashFeedback],
  );

  const toggleStar = async (e: React.MouseEvent) => {
    e.stopPropagation();
    await performToggleStar();
  };

  const togglePin = async (e: React.MouseEvent) => {
    e.stopPropagation();
    await performTogglePin();
  };

  const triggerCache = async (e: React.MouseEvent) => {
    e.stopPropagation();
    await performCache();
  };

  const resolvedPlaylists = useMemo<Playlist[]>(() => {
    const raw =
      playlists && playlists.length > 0
        ? playlists
        : getSWRCache<Playlist[]>('playlists:list') || [];
    return raw.filter((pl) => pl.is_owner !== false && pl.kind !== 'smart');
  }, [playlists, menuState.open]);

  const contextMenuItems = useMemo<ContextMenuItem[]>(() => {
    const isCachedLocally = track.cached || track.slice_cache_tier === 'l3';
    const items: ContextMenuItem[] = [
      {
        id: 'play-now',
        label: '立即播放',
        icon: <Play className="h-3.5 w-3.5 fill-current" />,
        onSelect: performPlay,
      },
      {
        id: 'play-next',
        label: '下一首播放',
        icon: <ListStart className="h-3.5 w-3.5" />,
        onSelect: () => {
          playNextInQueue(track);
          flashFeedback('已设为下一首');
        },
      },
      {
        id: 'add-queue',
        label: '添加到播放队列',
        icon: <ListPlus className="h-3.5 w-3.5" />,
        onSelect: () => {
          addToQueueEnd(track);
          flashFeedback('已加入队列');
        },
      },
      {
        id: 'star',
        label: track.is_starred ? '取消红心收藏' : '红心收藏',
        icon: <Heart className={`h-3.5 w-3.5 ${track.is_starred ? 'fill-current' : ''}`} />,
        active: track.is_starred,
        dividerBefore: true,
        onSelect: () => {
          void performToggleStar();
        },
      },
    ];

    if (resolvedPlaylists.length > 0) {
      items.push({
        id: 'add-to-playlist',
        label: '添加到歌单',
        icon: <ListMusic className="h-3.5 w-3.5" />,
        children: resolvedPlaylists.map((pl) => ({
          id: `pl:${pl.id}`,
          label: pl.name,
          icon:
            pl.source_origin === 'system:favorites' ? (
              <Heart className="h-3 w-3 fill-[#FA2D48] text-[#FA2D48]" />
            ) : (
              <ListMusic className="h-3 w-3" />
            ),
          onSelect: () => {
            void performAddToPlaylist(pl.id, pl.name);
          },
        })),
      });
    }

    items.push(
      {
        id: 'cache',
        label: isCachedLocally ? '已在本地缓存' : '缓存到本地 (L2)',
        icon: isCachedLocally ? (
          <Check className="h-3.5 w-3.5 text-emerald-400" />
        ) : (
          <CloudDownload className="h-3.5 w-3.5" />
        ),
        disabled: isCachedLocally,
        dividerBefore: true,
        onSelect: () => {
          void performCache();
        },
      },
      {
        id: 'pin',
        label: track.is_pinned ? '取消固定缓存' : '固定缓存（防清理）',
        icon: <Pin className="h-3.5 w-3.5" />,
        active: track.is_pinned,
        onSelect: () => {
          void performTogglePin();
        },
      },
      {
        id: 'copy',
        label: '复制「歌手 - 歌名」',
        icon: <Copy className="h-3.5 w-3.5" />,
        dividerBefore: true,
        onSelect: () => {
          const text = track.artist ? `${track.artist} - ${track.title}` : track.title;
          void copyTextToClipboard(text).then((ok) => {
            flashFeedback(ok ? '已复制曲目名' : '复制失败');
          });
        },
      },
    );

    return items;
  }, [
    track,
    resolvedPlaylists,
    performPlay,
    playNextInQueue,
    addToQueueEnd,
    performToggleStar,
    performAddToPlaylist,
    performCache,
    performTogglePin,
    flashFeedback,
  ]);

  const metaParts: string[] = [];
  if (showCollection && track.collection_title) metaParts.push(track.collection_title);
  if (track.is_virtual_slice) {
    metaParts.push(`${formatTime(track.start_ms)}–${formatTime(track.end_ms)}`);
  }
  if (track.is_manual_locked) metaParts.push('已锁定');
  if (track.slice_cache_tier === 'l3') {
    metaParts.push('L3 归档');
  } else if (track.cached) {
    metaParts.push('已缓存');
  } else if (track.id.startsWith('cat_')) {
    metaParts.push('云端发现');
  }
  if (track.replaygain_db != null) {
    metaParts.push(`${track.replaygain_db >= 0 ? '+' : ''}${track.replaygain_db.toFixed(1)} dB`);
  }

  return (
    <>
      <div
        onClick={performPlay}
        onContextMenu={(e) => {
          e.preventDefault();
          setMenuState({ open: true, x: e.clientX, y: e.clientY });
        }}
        className={`xm-track-row group flex cursor-pointer items-center gap-3.5 rounded-lg px-2.5 py-2 ${
          active ? 'bg-white/[0.07]' : ''
        }`}
      >
        {/* Track number / play glyph / smooth playing equalizer */}
        <div className="flex w-6 shrink-0 items-center justify-center text-xs tabular-nums">
          {active && isPlaying ? (
            <div className="flex h-3.5 items-end gap-[2px] group-hover:hidden" aria-label="正在播放">
              <span className="xm-eq-smooth-1 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
              <span className="xm-eq-smooth-2 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
              <span className="xm-eq-smooth-3 h-full w-[2.5px] rounded-full bg-[#FA2D48]" />
            </div>
          ) : (
            <span className={`group-hover:hidden ${active ? 'font-medium text-[#FA2D48]' : 'text-white/35'}`}>
              {index + 1}
            </span>
          )}
          <Play className="hidden h-3.5 w-3.5 fill-current text-white/90 group-hover:block" />
        </div>

        {/* Cover Artwork */}
        <CoverArt
          src={track.cover_url}
          title={track.title}
          seed={track.id}
          rounded="md"
          className="h-10 w-10"
        />

        {/* Title, Artist & quiet plain-text metadata */}
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <div
              className={`truncate text-[14px] font-medium leading-snug ${
                active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
              }`}
            >
              {track.title}
            </div>
            {feedback && (
              <span className="shrink-0 rounded-full bg-white/[0.12] px-2 py-[1px] text-[10.5px] font-medium text-white/85">
                {feedback}
              </span>
            )}
          </div>
          <div className="mt-0.5 truncate text-[12px] leading-snug text-white/50">
            <span>{track.artist || '未知歌手'}</span>
            {metaParts.map((part, i) => (
              <span key={i} className="text-white/32">
                {' · '}
                {part}
              </span>
            ))}
          </div>
        </div>

        {/* Subtle Hover / Active Actions */}
        <div className="flex shrink-0 items-center gap-0.5">
          {!track.cached && (
            <button
              type="button"
              onClick={triggerCache}
              title="加入后台 L2 缓存队列"
              className="hidden rounded-full p-1.5 text-white/35 opacity-0 transition hover:bg-white/[0.08] hover:text-white/80 group-hover:opacity-100 sm:flex"
            >
              <Cloud className="h-3.5 w-3.5" />
            </button>
          )}

          <button
            type="button"
            onClick={toggleStar}
            title={track.is_starred ? '取消收藏' : '收藏并保护缓存'}
            className={`rounded-full p-1.5 transition ${
              track.is_starred
                ? 'text-[#FA2D48]'
                : 'text-white/35 opacity-100 hover:bg-white/[0.08] hover:text-white/85 sm:opacity-0 sm:group-hover:opacity-100'
            }`}
          >
            <Heart className={`h-3.5 w-3.5 ${track.is_starred ? 'fill-current' : ''}`} />
          </button>

          <button
            type="button"
            onClick={togglePin}
            title={track.is_pinned ? '已固定（不参与 LRU 淘汰）' : '固定缓存'}
            className={`hidden rounded-full p-1.5 transition sm:flex ${
              track.is_pinned
                ? 'text-white/85'
                : 'text-white/35 opacity-0 hover:bg-white/[0.08] hover:text-white/85 group-hover:opacity-100'
            }`}
          >
            <Pin className="h-3.5 w-3.5" />
          </button>

          {playlists && playlists.length > 0 && onAddToPlaylist && (
            <div
              className="relative hidden opacity-0 transition group-hover:opacity-100 sm:block"
              onClick={(e) => e.stopPropagation()}
            >
              <select
                defaultValue=""
                onChange={(e) => {
                  if (e.target.value) {
                    onAddToPlaylist(e.target.value, track.id);
                    e.target.value = '';
                  }
                }}
                className="h-7 w-7 cursor-pointer appearance-none rounded-full bg-transparent p-1.5 text-transparent hover:bg-white/[0.08]"
                title="添加到歌单"
              >
                <option value="" disabled>
                  +
                </option>
                {playlists.map((pl) => (
                  <option key={pl.id} value={pl.id} className="bg-[#18181b] text-[#F5F5F7]">
                    {pl.name}
                  </option>
                ))}
              </select>
              <Plus className="pointer-events-none absolute left-1.5 top-1.5 h-3.5 w-3.5 text-white/45" />
            </div>
          )}

          <button
            type="button"
            aria-label="更多曲目操作"
            title="更多操作（右键菜单）"
            onClick={(e) => {
              e.stopPropagation();
              const rect = e.currentTarget.getBoundingClientRect();
              setMenuState({ open: true, x: rect.right, y: rect.bottom + 4 });
            }}
            className="hidden rounded-full p-1.5 text-white/35 opacity-0 transition hover:bg-white/[0.08] hover:text-white/85 group-hover:opacity-100 sm:flex"
          >
            <MoreHorizontal className="h-3.5 w-3.5" />
          </button>

          {extraAction}
        </div>

        {/* Right-aligned tabular duration */}
        <span className="w-11 shrink-0 text-right text-[12px] tabular-nums text-white/38">
          {formatTime(track.duration_ms)}
        </span>
      </div>

      <ContextMenu
        open={menuState.open}
        x={menuState.x}
        y={menuState.y}
        items={contextMenuItems}
        onClose={() => setMenuState((prev) => ({ ...prev, open: false }))}
      />
    </>
  );
};
