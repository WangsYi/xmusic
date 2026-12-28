import React, { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowLeft, Edit3, Loader2, Play, Plus, Save, Trash2, X } from 'lucide-react';
import {
  api,
  Collection,
  CollectionDetail,
  coverUrl,
  formatTime,
  parseTimeToMS,
} from '../api/client';
import { CoverArt } from '../components/CoverArt';
import { TrackRow } from '../components/TrackRow';
import { usePlayer } from '../store/playerStore';
import { getTrackAmbientPalette } from '../utils/ambientColor';
import { getSWRCache, invalidateSWRCache, setSWRCache } from '../utils/swrCache';

interface CollectionsViewProps {
  selectedId: string | null;
  onSelect: (id: string | null) => void;
}

const kindBadge: Record<string, string> = {
  compilation: '串烧合集',
  multi_p: '多 P 视频',
  season: 'UGC 合集',
  fav: '收藏夹',
  single: '单曲',
};

const parseMethodLabel: Record<string, string> = {
  view_points: '官方章节',
  desc: '简介时间轴',
  comment: '热评时间轴',
  multi_p: '多 P 合集',
  single: '单曲',
};

export const CollectionsView: React.FC<CollectionsViewProps> = ({ selectedId, onSelect }) => {
  const { playTrack } = usePlayer();
  const [collections, setCollections] = useState<Collection[]>(
    () => getSWRCache<Collection[]>('collections:list') ?? []
  );
  const [detail, setDetail] = useState<CollectionDetail | null>(() =>
    selectedId ? getSWRCache<CollectionDetail>(`collections:detail:${selectedId}`) : null
  );
  const [loading, setLoading] = useState<boolean>(() =>
    selectedId
      ? !getSWRCache<CollectionDetail>(`collections:detail:${selectedId}`)
      : !getSWRCache<Collection[]>('collections:list')
  );
  const reqIdRef = useRef(0);

  const [editingAssetId, setEditingAssetId] = useState<string | null>(null);
  const [draftRows, setDraftRows] = useState<
    Array<{ id?: string; title: string; artist: string; start: string; end: string }>
  >([]);
  const [saving, setSaving] = useState(false);

  const loadList = async () => {
    const reqId = ++reqIdRef.current;
    const cached = getSWRCache<Collection[]>('collections:list');
    if (cached) {
      setCollections(cached);
      setLoading(false);
    } else {
      setLoading(true);
    }
    try {
      const res = await api.listCollections();
      const next = res.collections || [];
      setSWRCache('collections:list', next, true);
      if (reqId === reqIdRef.current) {
        setCollections(next);
      }
    } catch {
      // Keep cached list visible on transient revalidation failure
    } finally {
      if (reqId === reqIdRef.current) {
        setLoading(false);
      }
    }
  };

  const loadDetail = async (id: string) => {
    const reqId = ++reqIdRef.current;
    const key = `collections:detail:${id}`;
    const cached = getSWRCache<CollectionDetail>(key);
    if (cached) {
      setDetail(cached);
      setLoading(false);
    } else {
      setDetail(null);
      setLoading(true);
    }
    try {
      const res = await api.getCollection(id);
      setSWRCache(key, res, true);
      if (reqId === reqIdRef.current) {
        setDetail(res);
      }
    } catch {
      // Keep cached detail visible on transient revalidation failure
    } finally {
      if (reqId === reqIdRef.current) {
        setLoading(false);
      }
    }
  };

  useEffect(() => {
    if (selectedId) {
      void loadDetail(selectedId);
    } else {
      setDetail(null);
      void loadList();
    }
  }, [selectedId]);

  const ambientPalette = useMemo(() => {
    if (!detail) return ['#1a1a1f', '#121216', '#0d0d0f'] as [string, string, string];
    const seed =
      detail.collection.cover_url || detail.collection.id || detail.collection.title || 'collection';
    return getTrackAmbientPalette(seed);
  }, [detail]);

  const startEditAsset = (assetId: string) => {
    if (!detail) return;
    const rows = detail.tracks
      .filter((t) => t.asset_id === assetId)
      .map((t) => ({
        id: t.id,
        title: t.title,
        artist: t.artist,
        start: formatTime(t.start_ms),
        end: formatTime(t.end_ms),
      }));
    setDraftRows(rows);
    setEditingAssetId(assetId);
  };

  const saveEditAsset = async () => {
    if (!editingAssetId || !selectedId) return;
    setSaving(true);
    try {
      await api.updateAssetTracks(
        editingAssetId,
        draftRows.map((r) => ({
          id: r.id,
          title: r.title,
          artist: r.artist,
          start_ms: parseTimeToMS(r.start),
          end_ms: parseTimeToMS(r.end),
        }))
      );
      setEditingAssetId(null);
      invalidateSWRCache('library:');
      await loadDetail(selectedId);
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (id: string) => {
    if (!confirm('确认删除该合集及其索引记录？')) return;
    await api.deleteCollection(id);
    invalidateSWRCache(`collections:detail:${id}`);
    invalidateSWRCache('library:');
    setCollections((list) => {
      const next = list.filter((c) => c.id !== id);
      setSWRCache('collections:list', next, true);
      return next;
    });
    onSelect(null);
    await loadList();
  };

  if (loading && !detail && (selectedId || collections.length === 0)) {
    if (selectedId) {
      return (
        <div className="space-y-8 pb-6" aria-busy="true" aria-label="加载合集详情">
          <div className="h-4 w-20 animate-pulse rounded bg-white/[0.06]" />
          <div className="flex flex-col gap-6 sm:flex-row sm:items-end">
            <div className="h-44 w-44 shrink-0 animate-pulse rounded-2xl bg-white/[0.06] sm:h-52 sm:w-52" />
            <div className="flex-1 space-y-3">
              <div className="h-3.5 w-16 animate-pulse rounded bg-white/[0.05]" />
              <div className="h-9 w-2/3 animate-pulse rounded bg-white/[0.08]" />
              <div className="h-3.5 w-1/3 animate-pulse rounded bg-white/[0.05]" />
              <div className="h-10 w-28 animate-pulse rounded-full bg-white/[0.09]" />
            </div>
          </div>
          <div className="divide-y divide-white/[0.04]">
            {Array.from({ length: 6 }).map((_, i) => (
              <div key={i} className="flex items-center gap-3 py-3">
                <div className="h-10 w-10 shrink-0 animate-pulse rounded-lg bg-white/[0.06]" />
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="h-3.5 w-2/5 animate-pulse rounded bg-white/[0.07]" />
                  <div className="h-3 w-1/4 animate-pulse rounded bg-white/[0.04]" />
                </div>
                <div className="h-3 w-10 shrink-0 animate-pulse rounded bg-white/[0.04]" />
              </div>
            ))}
          </div>
        </div>
      );
    }
    return (
      <div className="space-y-8 pb-6" aria-busy="true" aria-label="加载合集列表">
        <div className="space-y-2">
          <div className="h-9 w-36 animate-pulse rounded bg-white/[0.08]" />
          <div className="h-3.5 w-24 animate-pulse rounded bg-white/[0.05]" />
        </div>
        <div className="grid grid-cols-2 gap-x-5 gap-y-7 sm:grid-cols-3 lg:grid-cols-4">
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="space-y-3">
              <div className="aspect-square w-full animate-pulse rounded-xl bg-white/[0.06]" />
              <div className="space-y-1.5">
                <div className="h-3.5 w-4/5 animate-pulse rounded bg-white/[0.07]" />
                <div className="h-3 w-1/2 animate-pulse rounded bg-white/[0.04]" />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (detail) {
    const firstAsset = detail.assets[0];
    const metaParts = [
      detail.collection.uploader_name,
      `${detail.tracks.length} 首曲目`,
      detail.collection.external_id,
      firstAsset?.parse_method && firstAsset.parse_method !== 'single'
        ? parseMethodLabel[firstAsset.parse_method] || firstAsset.parse_method
        : '',
    ].filter(Boolean);

    return (
      <div className="relative isolate space-y-8 pb-6">
        {/* Soft Ambient Hero Glow (zero blur filter) */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 -z-10 h-[380px] opacity-40"
          style={{
            background: `radial-gradient(ellipse 65% 70% at 26% 18%, ${ambientPalette[0]} 0%, transparent 72%), radial-gradient(ellipse 55% 65% at 72% 18%, ${ambientPalette[1]} 0%, transparent 74%)`,
          }}
        />

        <button
          onClick={() => {
            setEditingAssetId(null);
            onSelect(null);
          }}
          className="inline-flex items-center gap-1.5 text-[13px] text-white/50 transition hover:text-[#F5F5F7]"
        >
          <ArrowLeft className="h-4 w-4" />
          返回合集
        </button>

        {/* Editorial Hero */}
        <section className="flex flex-col gap-6 sm:flex-row sm:items-end">
          <CoverArt
            src={coverUrl(detail.collection.cover_url)}
            title={detail.collection.title}
            seed={detail.collection.id || detail.collection.title}
            rounded="2xl"
            className="h-44 w-44 shrink-0 shadow-[0_24px_60px_rgba(0,0,0,0.55)] sm:h-52 sm:w-52"
          />

          <div className="flex min-w-0 flex-1 flex-col">
            <span className="text-[12px] font-medium tracking-wide text-white/50">
              {kindBadge[detail.collection.kind] || detail.collection.kind}
            </span>
            <h1 className="mt-1.5 text-2xl font-semibold leading-tight tracking-tight text-[#F5F5F7] sm:text-4xl">
              {detail.collection.title}
            </h1>
            <p className="mt-2.5 text-[13px] text-white/50">{metaParts.join(' · ')}</p>

            <div className="mt-6 flex flex-wrap items-center gap-2.5">
              {detail.tracks.length > 0 && (
                <button
                  onClick={() => playTrack(detail.tracks[0], detail.tracks)}
                  className="flex items-center gap-1.5 rounded-full bg-white px-5 py-2.5 text-[13px] font-semibold text-black transition hover:bg-white/90"
                >
                  <Play className="h-3.5 w-3.5 fill-current" />
                  播放全部
                </button>
              )}
              {detail.assets.length === 1 && (
                <button
                  onClick={() => startEditAsset(detail.assets[0].id)}
                  className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.08] px-4 py-2.5 text-[13px] font-medium text-[#F5F5F7] backdrop-blur-xl transition hover:bg-white/[0.14]"
                >
                  <Edit3 className="h-3.5 w-3.5" />
                  编辑时间轴
                </button>
              )}
              <button
                onClick={() => void handleDelete(detail.collection.id)}
                className="flex items-center gap-1.5 rounded-full px-3.5 py-2.5 text-[13px] text-white/40 transition hover:bg-[#FA2D48]/10 hover:text-[#FA2D48]"
              >
                <Trash2 className="h-3.5 w-3.5" />
                删除
              </button>
            </div>
          </div>
        </section>

        {/* Borderless Tracklist */}
        <section className="space-y-1">
          <div className="border-b border-white/[0.07] pb-2.5 text-[12px] text-white/35">
            曲目列表
          </div>
          <div className="divide-y divide-white/[0.04]">
            {detail.tracks.map((tr, i) => (
              <TrackRow
                key={tr.id}
                track={tr}
                list={detail.tracks}
                index={i}
                showCollection={false}
              />
            ))}
          </div>
        </section>

        {/* Refined Manual Timeline Editor Modal */}
        {editingAssetId && (
          <div
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/72 p-4 backdrop-blur-md"
            onClick={() => setEditingAssetId(null)}
          >
            <div
              onClick={(e) => e.stopPropagation()}
              className="flex max-h-[85vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-white/[0.1] bg-[#161619]/95 shadow-[0_32px_90px_rgba(0,0,0,0.75)] backdrop-blur-2xl"
            >
              <div className="flex items-start justify-between gap-4 border-b border-white/[0.08] px-6 py-4">
                <div>
                  <h3 className="text-[16px] font-semibold text-[#F5F5F7]">编辑时间轴</h3>
                  <p className="mt-0.5 text-[12px] text-white/45">
                    保留原分轨 ID 并标记锁定，避免自动重解析覆盖
                  </p>
                </div>
                <button
                  onClick={() => setEditingAssetId(null)}
                  className="rounded-full p-1.5 text-white/45 transition hover:bg-white/[0.08] hover:text-white"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>

              <div className="grid grid-cols-12 gap-2 px-6 pt-4 text-[11px] text-white/35">
                <span className="col-span-4">歌名</span>
                <span className="col-span-3">歌手</span>
                <span className="col-span-2">开始</span>
                <span className="col-span-2">结束</span>
                <span className="col-span-1" />
              </div>

              <div className="flex-1 space-y-2 overflow-y-auto px-6 py-3">
                {draftRows.map((row, idx) => (
                  <div key={row.id || `new-${idx}`} className="grid grid-cols-12 gap-2">
                    <input
                      value={row.title}
                      onChange={(e) =>
                        setDraftRows((rs) =>
                          rs.map((x, i) => (i === idx ? { ...x, title: e.target.value } : x))
                        )
                      }
                      placeholder="歌名"
                      className="col-span-4 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-1.5 text-[13px] text-[#F5F5F7] placeholder-white/25 focus:border-white/25 focus:outline-none"
                    />
                    <input
                      value={row.artist}
                      onChange={(e) =>
                        setDraftRows((rs) =>
                          rs.map((x, i) => (i === idx ? { ...x, artist: e.target.value } : x))
                        )
                      }
                      placeholder="歌手"
                      className="col-span-3 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-1.5 text-[13px] text-[#F5F5F7] placeholder-white/25 focus:border-white/25 focus:outline-none"
                    />
                    <input
                      value={row.start}
                      onChange={(e) =>
                        setDraftRows((rs) =>
                          rs.map((x, i) => (i === idx ? { ...x, start: e.target.value } : x))
                        )
                      }
                      placeholder="00:00"
                      className="col-span-2 rounded-xl border border-white/[0.08] bg-white/[0.04] px-2.5 py-1.5 font-mono text-[12px] tabular-nums text-[#F5F5F7] focus:border-white/25 focus:outline-none"
                    />
                    <input
                      value={row.end}
                      onChange={(e) =>
                        setDraftRows((rs) =>
                          rs.map((x, i) => (i === idx ? { ...x, end: e.target.value } : x))
                        )
                      }
                      placeholder="04:00"
                      className="col-span-2 rounded-xl border border-white/[0.08] bg-white/[0.04] px-2.5 py-1.5 font-mono text-[12px] tabular-nums text-[#F5F5F7] focus:border-white/25 focus:outline-none"
                    />
                    <button
                      onClick={() => setDraftRows((rs) => rs.filter((_, i) => i !== idx))}
                      aria-label="移除此分轨"
                      className="col-span-1 flex items-center justify-center rounded-xl text-white/35 transition hover:bg-[#FA2D48]/10 hover:text-[#FA2D48]"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>

              <div className="flex flex-wrap items-center justify-between gap-3 border-t border-white/[0.08] px-6 py-4">
                <button
                  onClick={() =>
                    setDraftRows((r) => [
                      ...r,
                      { title: '', artist: '', start: '00:00', end: '04:00' },
                    ])
                  }
                  className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.06] px-3.5 py-1.5 text-[12px] font-medium text-white/85 transition hover:bg-white/[0.12]"
                >
                  <Plus className="h-3.5 w-3.5" />
                  添加分轨
                </button>
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => setEditingAssetId(null)}
                    className="rounded-full px-4 py-1.5 text-[13px] text-white/50 transition hover:bg-white/[0.06] hover:text-white"
                  >
                    取消
                  </button>
                  <button
                    disabled={saving}
                    onClick={() => void saveEditAsset()}
                    className="flex items-center gap-1.5 rounded-full bg-white px-5 py-1.5 text-[13px] font-semibold text-black transition hover:bg-white/90 disabled:opacity-40"
                  >
                    {saving ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Save className="h-3.5 w-3.5" />
                    )}
                    保存锁定
                  </button>
                </div>
              </div>
            </div>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="space-y-8 pb-6">
      <header>
        <h1 className="text-3xl font-semibold tracking-tight text-[#F5F5F7] sm:text-4xl">
          合集分轨
        </h1>
        <p className="mt-1.5 text-[13px] text-white/50">
          已索引 <span className="tabular-nums">{collections.length}</span> 个合集
        </p>
      </header>

      {collections.length === 0 ? (
        <div className="py-24 text-center">
          <p className="text-[15px] font-medium text-white/60">暂无合集</p>
          <p className="mt-1.5 text-[13px] text-white/35">
            前往「发现与索引」粘贴多 P、串烧或收藏夹链接即可自动建立分轨合集
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-2 gap-x-5 gap-y-7 sm:grid-cols-3 lg:grid-cols-4">
          {collections.map((c) => (
            <button
              key={c.id}
              onClick={() => onSelect(c.id)}
              className="group min-w-0 text-left focus:outline-none"
            >
              <div className="relative aspect-square w-full overflow-hidden rounded-xl shadow-[0_14px_36px_rgba(0,0,0,0.42)]">
                <CoverArt
                  src={coverUrl(c.cover_url)}
                  title={c.title}
                  seed={c.id || c.title}
                  rounded="xl"
                  className="h-full w-full transition duration-500 group-hover:scale-[1.03]"
                />
              </div>
              <div className="mt-3 min-w-0 space-y-0.5">
                <div className="truncate text-[14px] font-medium text-[#F5F5F7]">{c.title}</div>
                <div className="truncate text-[12px] text-white/45">
                  {c.uploader_name || c.external_id} · {kindBadge[c.kind] || c.kind} ·{' '}
                  <span className="tabular-nums">{c.track_count}</span> 首
                </div>
              </div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
