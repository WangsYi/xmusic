import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, Loader2, Play, Plus, Search, Sparkles, X } from 'lucide-react';
import { api, coverUrl, DJPlaylistResult, formatTime } from '../api/client';
import { CoverArt } from './CoverArt';
import { usePlayer } from '../store/playerStore';

const QUICK_PROMPTS = ['深夜开车微醺', '专注写代码', '雨天治愈粤语', '华语怀旧金曲'];

interface AIDJContentProps {
  onPlayed?: () => void;
  autoFocus?: boolean;
  djReady?: boolean;
}

export const AIDJInlinePanel: React.FC<AIDJContentProps> = ({
  onPlayed,
  autoFocus = false,
  djReady = true,
}) => {
  const { playTrack, currentTrack } = usePlayer();
  const [prompt, setPrompt] = useState('');
  const [generating, setGenerating] = useState(false);
  const [result, setResult] = useState<DJPlaylistResult | null>(null);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [savedMsg, setSavedMsg] = useState('');
  const [searchingExt, setSearchingExt] = useState<string | null>(null);

  const runDJ = async (text = prompt) => {
    const q = text.trim();
    if (!q || generating) return;
    setPrompt(q);
    setGenerating(true);
    setError('');
    setSavedMsg('');
    try {
      const res = await api.generateAIDJ(q, 15);
      setResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '生成失败，请稍后重试');
    } finally {
      setGenerating(false);
    }
  };

  const handleSavePlaylist = async () => {
    if (!result || result.tracks.length === 0 || saving) return;
    setSaving(true);
    setError('');
    try {
      const created = await api.createPlaylist(
        result.name,
        result.description || `AI DJ · ${prompt}`,
      );
      const pid = created.id;
      for (const item of result.tracks) {
        await api.addPlaylistTrack(pid, item.track.id).catch(() => {});
      }
      setSavedMsg(`已存入「${result.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存歌单失败');
    } finally {
      setSaving(false);
    }
  };

  const handlePlayExternalSuggestion = async (query: string) => {
    setSearchingExt(query);
    setError('');
    try {
      const sres = await api.unifiedSearch(query, '', 5);
      const first = sres.items?.[0];
      if (!first) {
        setError(`暂未搜到「${query}」`);
        return;
      }
      const playRes = await api.playSearchItem({
        source_id: first.source_id,
        external_id: first.external_id,
        title: first.title,
        author: first.author,
        cover_url: first.cover_url,
        duration_ms: first.duration_ms,
      });
      playTrack(playRes.track, playRes.tracks);
      onPlayed?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '搜播失败，请稍后重试');
    } finally {
      setSearchingExt(null);
    }
  };

  const resultTracks = result ? result.tracks.map((t) => t.track) : [];

  if (!djReady) {
    return (
      <div className="rounded-3xl border border-white/[0.08] bg-[#141418] p-6 text-center">
        <Sparkles className="mx-auto mb-2.5 h-6 w-6 text-white/35" />
        <div className="text-sm font-medium text-white/80">AI DJ 尚未启用</div>
        <p className="mt-1 text-xs text-white/45">请在管理后台配置 AI 模型后使用场景编排</p>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className="rounded-3xl border border-white/[0.09] bg-[#141418] p-4 shadow-[0_18px_48px_rgba(0,0,0,0.4)] sm:p-5">
        <div className="mb-3 flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-[#FA2D48]" />
          <span className="text-[14px] font-semibold text-[#F5F5F7]">AI DJ · 场景编排</span>
        </div>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            void runDJ();
          }}
          className="space-y-3"
        >
          <input
            type="text"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder="你想听什么氛围？例如：雨夜开车慢歌"
            autoFocus={autoFocus}
            className="h-11 w-full rounded-2xl border border-white/[0.1] bg-white/[0.06] px-4 text-[13.5px] text-[#F5F5F7] placeholder:text-white/40 focus:border-white/30 focus:outline-none"
          />
          <div className="flex flex-wrap gap-1.5">
            {QUICK_PROMPTS.map((chip) => (
              <button
                key={chip}
                type="button"
                disabled={generating}
                onClick={() => void runDJ(chip)}
                className="rounded-full border border-white/[0.08] bg-white/[0.05] px-3 py-1.5 text-[12px] text-white/75 transition hover:border-white/20 hover:bg-white/[0.1] hover:text-white disabled:opacity-50"
              >
                {chip}
              </button>
            ))}
          </div>
          <button
            type="submit"
            disabled={generating || !prompt.trim()}
            className="flex h-10 w-full items-center justify-center gap-2 rounded-full bg-white text-[13px] font-semibold text-black transition hover:bg-white/90 disabled:opacity-40"
          >
            {generating ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Sparkles className="h-4 w-4" />
            )}
            {generating ? '正在编排歌单…' : '生成专属歌单'}
          </button>
        </form>
      </div>

      {error && (
        <div className="rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/10 px-3.5 py-2 text-[12px] text-[#F5F5F7]">
          {error}
        </div>
      )}

      {savedMsg && (
        <div className="inline-flex items-center gap-1.5 rounded-xl border border-[#22C55E]/30 bg-[#22C55E]/10 px-3 py-1.5 text-[12px] text-[#86EFAC]">
          <Check className="h-3.5 w-3.5" />
          {savedMsg}
        </div>
      )}

      {result && (
        <div className="space-y-3 rounded-3xl border border-white/[0.08] bg-[#141418] p-4 sm:p-5">
          <div className="flex flex-wrap items-start justify-between gap-2.5">
            <div className="min-w-0">
              <div className="text-[15px] font-semibold text-[#F5F5F7]">{result.name}</div>
              {result.description && (
                <p className="mt-0.5 text-[12px] text-white/50">{result.description}</p>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <button
                type="button"
                onClick={() => {
                  if (resultTracks.length > 0) {
                    playTrack(resultTracks[0], resultTracks, { forcePlayMode: 'list_loop' });
                    onPlayed?.();
                  }
                }}
                className="inline-flex h-8 items-center gap-1.5 rounded-full bg-[#FA2D48] px-3.5 text-[12px] font-medium text-white transition hover:bg-[#FA2D48]/90"
              >
                <Play className="h-3 w-3 fill-current" />
                播放全部
              </button>
              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSavePlaylist()}
                className="inline-flex h-8 items-center gap-1 rounded-full border border-white/[0.12] bg-white/[0.07] px-3 text-[12px] text-white/85 transition hover:bg-white/[0.14] disabled:opacity-50"
              >
                {saving ? <Loader2 className="h-3 w-3 animate-spin" /> : <Plus className="h-3 w-3" />}
                收藏
              </button>
            </div>
          </div>

          <div className="divide-y divide-white/[0.05]">
            {result.tracks.map((item) => {
              const tr = item.track;
              const active = currentTrack?.id === tr.id;
              return (
                <button
                  key={tr.id}
                  type="button"
                  onClick={() => {
                    playTrack(tr, resultTracks, { forcePlayMode: 'list_loop' });
                    onPlayed?.();
                  }}
                  className="flex min-h-[50px] w-full items-center gap-3 rounded-xl px-1.5 py-1.5 text-left transition hover:bg-white/[0.06]"
                >
                  <CoverArt
                    src={coverUrl(tr.cover_url)}
                    title={tr.title}
                    seed={tr.id}
                    rounded="lg"
                    className="h-10 w-10 shrink-0"
                  />
                  <div className="min-w-0 flex-1">
                    <div
                      className={`truncate text-[13px] font-medium ${
                        active ? 'text-[#FA2D48]' : 'text-[#F5F5F7]'
                      }`}
                    >
                      {tr.title}
                    </div>
                    <div className="truncate text-[11.5px] text-white/45">
                      {tr.artist || '未知歌手'}
                      {item.reason ? ` · ${item.reason}` : ''}
                    </div>
                  </div>
                  <span className="shrink-0 text-[11px] tabular-nums text-white/35">
                    {formatTime(tr.duration_ms)}
                  </span>
                </button>
              );
            })}
          </div>

          {result.external_suggestions && result.external_suggestions.length > 0 && (
            <div className="space-y-1.5 border-t border-white/[0.06] pt-2.5">
              <div className="text-[11px] text-white/45">去外部源再补几首</div>
              <div className="flex flex-wrap gap-1.5">
                {result.external_suggestions.map((s) => (
                  <button
                    key={s.query}
                    type="button"
                    disabled={searchingExt === s.query}
                    onClick={() => void handlePlayExternalSuggestion(s.query)}
                    className="inline-flex items-center gap-1.5 rounded-full border border-white/[0.09] bg-white/[0.05] px-3 py-1 text-[11.5px] text-white/75 transition hover:bg-white/[0.1] hover:text-white disabled:opacity-50"
                    title={s.reason}
                  >
                    {searchingExt === s.query ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <Search className="h-3 w-3 text-[#FA2D48]" />
                    )}
                    {s.query}
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

interface AIDJSheetProps {
  open: boolean;
  onClose: () => void;
}

export const AIDJSheet: React.FC<AIDJSheetProps> = ({ open, onClose }) => {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      aria-label="AI DJ"
      className="fixed inset-0 z-[90] flex items-end justify-center sm:items-center sm:p-4"
    >
      <button
        type="button"
        aria-label="关闭 AI DJ"
        onClick={onClose}
        className="absolute inset-0 bg-black/70"
      />
      <div className="liquid-glass-sheet relative z-10 flex max-h-[84vh] w-full flex-col overflow-hidden rounded-t-[28px] border border-white/[0.12] bg-[#141417]/98 shadow-[0_24px_80px_rgba(0,0,0,0.7)] sm:max-w-lg sm:rounded-3xl">
        <div className="flex justify-center pt-2.5 sm:hidden" aria-hidden="true">
          <span className="h-1 w-9 rounded-full bg-white/25" />
        </div>
        <div className="flex items-center justify-between px-5 pb-3 pt-3 sm:pt-4">
          <div className="flex items-center gap-2">
            <Sparkles className="h-4 w-4 text-[#FA2D48]" />
            <h2 className="text-[16px] font-semibold text-[#F5F5F7]">AI DJ</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭"
            className="flex h-8 w-8 items-center justify-center rounded-full bg-white/[0.08] text-white/70 transition hover:bg-white/[0.15] hover:text-white"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-5 pb-[calc(1.25rem+env(safe-area-inset-bottom))]">
          <AIDJInlinePanel onPlayed={onClose} autoFocus />
        </div>
      </div>
    </div>,
    document.body,
  );
};
