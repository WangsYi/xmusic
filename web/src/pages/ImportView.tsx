import React, { useEffect, useRef, useState } from 'react';
import { Check, Loader2, Sparkles } from 'lucide-react';
import { api, coverUrl, formatTime, ImportJob, ImportJobDetail, SourceInfo } from '../api/client';
import { CoverArt } from '../components/CoverArt';

const SAMPLE_TEXT = `01. 周杰伦 - 晴天 [04:29]
02. 周杰伦 - 夜曲 [03:46]
03. Queen - Bohemian Rhapsody [04:45]`;

const PLATFORMS = [
  { id: 'text', label: '纯文本粘贴', placeholder: '每行一首：歌手 - 歌名 [04:29]' },
  { id: 'csv', label: 'CSV / Spotify', placeholder: 'Track Name,Artist Name(s),Album Name,Duration (ms)' },
  { id: 'm3u', label: 'M3U / M3U8', placeholder: '#EXTM3U\n#EXTINF:269,周杰伦 - 晴天' },
  { id: 'json', label: 'JSON', placeholder: '{"name":"歌单","tracks":[{"title":"晴天","artist":"周杰伦"}]}' },
  { id: 'custom', label: '自定义解析链接', placeholder: 'https://api.example.com/playlist?id=...' },
];

function statusMeta(status: string): { label: string; dot: string } {
  if (status === 'auto_matched' || status === 'manual_matched' || status === 'done' || status === 'completed') {
    return { label: status === 'auto_matched' ? '自动匹配' : status === 'manual_matched' ? '已选定' : status, dot: 'bg-[#22C55E]' };
  }
  if (status === 'review' || status === 'matching' || status === 'pending') {
    return { label: status === 'review' ? '待核对' : status, dot: 'bg-[#EAB308]' };
  }
  return { label: status === 'unmatched' ? '未匹配' : status, dot: 'bg-[#FA2D48]' };
}

export const ImportView: React.FC = () => {
  const [platform, setPlatform] = useState('text');
  const [playlistName, setPlaylistName] = useState('');
  const [input, setInput] = useState('');
  const [sourceId, setSourceId] = useState('');
  const [autoCache, setAutoCache] = useState(false);
  const [sources, setSources] = useState<SourceInfo[]>([]);

  const [jobs, setJobs] = useState<ImportJob[]>([]);
  const [detail, setDetail] = useState<ImportJobDetail | null>(null);
  const [statusFilter, setStatusFilter] = useState<'all' | 'review' | 'unmatched' | 'matched'>('all');
  const [submitting, setSubmitting] = useState(false);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');
  const pollRef = useRef<number | null>(null);

  const loadJobs = async () => {
    const res = await api.listImports();
    setJobs(res.jobs || []);
  };

  const openJob = async (id: string) => {
    const d = await api.getImport(id);
    setDetail(d);
    if (d.job.status === 'matching' || d.job.status === 'pending') {
      if (pollRef.current) window.clearTimeout(pollRef.current);
      pollRef.current = window.setTimeout(() => {
        void openJob(id);
        void loadJobs();
      }, 1500);
    }
  };

  useEffect(() => {
    void api
      .listSources()
      .then((r) => {
        if (r.sources?.length) setSources(r.sources);
      })
      .catch(() => {});
    void loadJobs();
    return () => {
      if (pollRef.current) window.clearTimeout(pollRef.current);
    };
  }, []);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!input.trim()) return;
    setSubmitting(true);
    setErr('');
    setMsg('');
    try {
      const res = await api.startImport({
        platform,
        playlist_name: playlistName.trim(),
        input,
        source_id: sourceId,
        auto_cache: autoCache,
      });
      setMsg(`导入任务已创建（共 ${res.job.total_count} 首），优先零 API 本地匹配`);
      await loadJobs();
      await openJob(res.job.id);
    } catch (error) {
      setErr(error instanceof Error ? error.message : '导入失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleSelectCandidate = async (jobId: string, itemId: string, idx: number) => {
    await api.selectImportCandidate(jobId, itemId, idx);
    await openJob(jobId);
    await loadJobs();
  };

  const currentPlatform = PLATFORMS.find((p) => p.id === platform) || PLATFORMS[0];
  const filteredItems = (detail?.items || []).filter((it) => {
    if (statusFilter === 'review') return it.status === 'review';
    if (statusFilter === 'unmatched') return it.status === 'unmatched';
    if (statusFilter === 'matched') return it.status === 'auto_matched' || it.status === 'manual_matched';
    return true;
  });

  return (
    <div className="space-y-8 pb-8">
      <header className="flex flex-wrap items-end justify-between gap-3 border-b border-white/[0.07] pb-5">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
            歌单导入
          </h1>
          <p className="mt-1 text-xs text-white/45">
            五因子智能匹配 · 标题 35% · 歌手 20% · 时长 20% · 版本 15% · 热度 10% · ≥80 自动入单 · 55–79 进入核对队列
          </p>
        </div>
        <button
          type="button"
          onClick={() => {
            setPlatform('text');
            setPlaylistName('示例导入歌单');
            setInput(SAMPLE_TEXT);
          }}
          className="flex items-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14]"
        >
          <Sparkles className="h-3.5 w-3.5 text-white/60" />
          加载示例
        </button>
      </header>

      {/* Composer */}
      <section className="rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="flex flex-wrap gap-1.5">
            {PLATFORMS.map((p) => (
              <button
                type="button"
                key={p.id}
                onClick={() => setPlatform(p.id)}
                className={`rounded-full px-3.5 py-1.5 text-xs transition ${
                  platform === p.id
                    ? 'bg-white/[0.14] font-medium text-[#F5F5F7]'
                    : 'text-white/45 hover:bg-white/[0.06] hover:text-white/80'
                }`}
              >
                {p.label}
              </button>
            ))}
          </div>

          <div className="grid gap-3 sm:grid-cols-3">
            <input
              value={playlistName}
              onChange={(e) => setPlaylistName(e.target.value)}
              placeholder="目标歌单名称（可选）"
              className="rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
            />
            <select
              value={sourceId}
              onChange={(e) => setSourceId(e.target.value)}
              className="rounded-xl border border-white/[0.08] bg-[#141417] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
            >
              {sources.map((s) => (
                <option key={s.id} value={s.id}>
                  匹配音源：{s.name}
                </option>
              ))}
            </select>
            <label className="flex cursor-pointer select-none items-center gap-2 px-1 text-xs text-white/55">
              <input
                type="checkbox"
                checked={autoCache}
                onChange={(e) => setAutoCache(e.target.checked)}
                className="rounded accent-[#FA2D48]"
              />
              匹配后自动加入闲时缓存队列
            </label>
          </div>

          <textarea
            rows={4}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={currentPlatform.placeholder}
            className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 p-3.5 font-mono text-xs leading-relaxed text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
          />

          <div className="flex flex-wrap items-center justify-between gap-3">
            <button
              type="submit"
              disabled={submitting || !input.trim()}
              className="flex items-center gap-2 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              开始智能匹配导入
            </button>

            {err && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" />
                {err}
              </div>
            )}
            {msg && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
                {msg}
              </div>
            )}
          </div>
        </form>
      </section>

      {/* History + Top-5 Review Queue */}
      <div className="grid gap-8 lg:grid-cols-12">
        <aside className="space-y-3 lg:col-span-4">
          <div className="flex items-center justify-between px-1">
            <h2 className="text-xs font-medium tracking-wide text-white/45">
              导入任务 · {jobs.length}
            </h2>
          </div>

          {jobs.length === 0 ? (
            <div className="border-t border-white/[0.07] py-10 text-center text-xs text-white/35">
              暂无导入记录
            </div>
          ) : (
            <div className="divide-y divide-white/[0.06] border-t border-white/[0.07]">
              {jobs.map((j) => {
                const st = statusMeta(j.status);
                const active = detail?.job.id === j.id;
                return (
                  <button
                    key={j.id}
                    onClick={() => void openJob(j.id)}
                    className={`w-full px-3 py-3 text-left transition ${
                      active ? 'rounded-xl bg-white/[0.07]' : 'hover:bg-white/[0.03]'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-sm font-medium text-[#F5F5F7]">
                        {j.source_url_or_name}
                      </span>
                      <span className="flex shrink-0 items-center gap-1.5 text-[11px] text-white/45">
                        <span className={`h-1.5 w-1.5 rounded-full ${st.dot}`} />
                        {j.status}
                      </span>
                    </div>
                    <div className="mt-1 text-[11px] text-white/40 tabular-nums">
                      匹配 {j.matched_count} · 核对 {j.review_count} · 未果 {j.unmatched_count}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </aside>

        <section className="min-w-0 space-y-4 lg:col-span-8">
          {!detail ? (
            <div className="flex min-h-[240px] items-center justify-center rounded-2xl border border-dashed border-white/[0.08] bg-white/[0.015] text-xs text-white/35">
              选择左侧任务查看匹配明细与 Top-5 候选核对
            </div>
          ) : (
            <>
              <div className="flex flex-wrap items-center justify-between gap-3 border-b border-white/[0.07] pb-3">
                <div className="min-w-0">
                  <h2 className="truncate text-sm font-semibold text-[#F5F5F7]">
                    {detail.job.source_url_or_name}
                  </h2>
                  <p className="mt-0.5 text-[11px] text-white/40 tabular-nums">
                    共 {detail.items.length} 条 · 候选按综合得分降序展示（最多 Top-5）
                  </p>
                </div>

                <div className="flex gap-4">
                  {([
                    ['all', '全部'],
                    ['matched', '已匹配'],
                    ['review', '待核对'],
                    ['unmatched', '未匹配'],
                  ] as const).map(([k, lbl]) => (
                    <button
                      key={k}
                      onClick={() => setStatusFilter(k)}
                      className={`border-b pb-1 text-xs transition ${
                        statusFilter === k
                          ? 'border-white font-medium text-[#F5F5F7]'
                          : 'border-transparent text-white/40 hover:text-white/75'
                      }`}
                    >
                      {lbl}
                    </button>
                  ))}
                </div>
              </div>

              {filteredItems.length === 0 ? (
                <div className="py-12 text-center text-xs text-white/35">该筛选下暂无曲目</div>
              ) : (
                <div className="divide-y divide-white/[0.07]">
                  {filteredItems.map((it) => {
                    const st = statusMeta(it.status);
                    return (
                      <div key={it.id} className="space-y-3 py-4">
                        <div className="flex flex-wrap items-baseline justify-between gap-2">
                          <div className="min-w-0">
                            <span className="text-sm font-medium text-[#F5F5F7]">
                              {it.raw_title}
                            </span>
                            <span className="ml-2 text-xs text-white/45">
                              {it.raw_artist}
                              {it.raw_duration_ms > 0 ? ` · ${formatTime(it.raw_duration_ms)}` : ''}
                            </span>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5 text-[11px] text-white/50 tabular-nums">
                            <span className={`h-1.5 w-1.5 rounded-full ${st.dot}`} />
                            {st.label} · {it.best_score.toFixed(1)} 分
                          </div>
                        </div>

                        {it.candidates.length > 0 && (
                          <div className="space-y-1 pl-3 border-l border-white/[0.08]">
                            {it.candidates.slice(0, 5).map((c, idx) => (
                              <div
                                key={`${it.id}-c-${idx}`}
                                className="flex flex-wrap items-center justify-between gap-3 rounded-xl px-2.5 py-2 transition hover:bg-white/[0.04]"
                              >
                                <div className="flex min-w-0 flex-1 items-center gap-3">
                                  <CoverArt
                                    src={c.cover_url ? coverUrl(c.cover_url) : undefined}
                                    title={c.title}
                                    seed={c.external_id || c.title}
                                    className="h-9 w-9 shrink-0"
                                    rounded="md"
                                  />
                                  <div className="min-w-0 flex-1">
                                    <div className="truncate text-xs font-medium text-[#F5F5F7]">
                                      {c.title}
                                    </div>
                                    <div className="truncate text-[11px] text-white/40 tabular-nums">
                                      {c.artist}
                                      {c.duration_ms > 0 ? ` · ${formatTime(c.duration_ms)}` : ''}
                                      {c.is_local ? ' · 本地命中' : ''}
                                      {` · ${c.score.toFixed(1)} 分`}
                                      {c.score_detail ? ` · ${c.score_detail}` : ''}
                                    </div>
                                  </div>
                                </div>
                                <button
                                  onClick={() => void handleSelectCandidate(detail.job.id, it.id, idx)}
                                  className="flex shrink-0 items-center gap-1 rounded-full bg-white/[0.08] px-3 py-1 text-[11px] text-[#F5F5F7] transition hover:bg-white hover:text-black"
                                >
                                  <Check className="h-3 w-3" />
                                  选定
                                </button>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </>
          )}
        </section>
      </div>
    </div>
  );
};
