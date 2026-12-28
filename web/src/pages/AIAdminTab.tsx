import React, { useCallback, useEffect, useState } from 'react';
import {
  CheckCircle2,
  Database,
  Loader2,
  RefreshCw,
  Save,
  Sparkles,
  Zap,
} from 'lucide-react';
import {
  AIConfigPublic,
  AIEmbeddingStats,
  AIJobState,
  AITestResult,
  api,
  CatalogJobState,
  CatalogScheduleInfo,
  CatalogStatus,
} from '../api/client';

function formatScheduleTime(ms?: number): string {
  if (!ms || ms <= 0) return '待计算';
  const diffMin = Math.round((ms - Date.now()) / 60000);
  if (diffMin <= 0) return '即将执行';
  if (diffMin < 60) return `${diffMin} 分钟后`;
  const h = Math.floor(diffMin / 60);
  const m = diffMin % 60;
  return m > 0 ? `${h} 小时 ${m} 分钟后` : `${h} 小时后`;
}

export const AIAdminTab: React.FC = () => {
  const [cfg, setCfg] = useState<AIConfigPublic | null>(null);
  const [apiKeyInput, setApiKeyInput] = useState('');
  const [models, setModels] = useState<string[]>([]);
  const [job, setJob] = useState<AIJobState | null>(null);
  const [stats, setStats] = useState<AIEmbeddingStats | null>(null);
  const [catJob, setCatJob] = useState<CatalogJobState | null>(null);
  const [catStats, setCatStats] = useState<CatalogStatus['stats'] | null>(null);
  const [catSchedule, setCatSchedule] = useState<CatalogScheduleInfo | null>(null);
  const [fetchCatLyrics, setFetchCatLyrics] = useState(true);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadingModels, setLoadingModels] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<AITestResult | null>(null);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  const loadAll = useCallback(async () => {
    try {
      const [cRes, sRes] = await Promise.all([
        api.adminGetAIConfig(),
        api.adminGetAIStatus(),
      ]);
      setCfg(cRes.config);
      setJob(sRes.job);
      setStats(sRes.stats);
      if (sRes.catalog_job) setCatJob(sRes.catalog_job);
      if (sRes.catalog_stats) setCatStats(sRes.catalog_stats);
      if (sRes.catalog_schedule) setCatSchedule(sRes.catalog_schedule);
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载 AI 配置失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    if (!job?.running && !catJob?.running) return;
    const timer = window.setInterval(() => {
      void api
        .adminGetAIStatus()
        .then((sRes) => {
          setJob(sRes.job);
          setStats(sRes.stats);
          if (sRes.catalog_job) setCatJob(sRes.catalog_job);
          if (sRes.catalog_stats) setCatStats(sRes.catalog_stats);
        })
        .catch(() => {});
    }, 2000);
    return () => window.clearInterval(timer);
  }, [job?.running, catJob?.running]);

  const handleSave = async () => {
    if (!cfg || saving) return;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const payload: Partial<AIConfigPublic> & { api_key?: string } = { ...cfg };
      if (apiKeyInput.trim()) {
        payload.api_key = apiKeyInput.trim();
      }
      const res = await api.adminUpdateAIConfig(payload);
      setCfg(res.config);
      setApiKeyInput('');
      setNotice('AI 配置已加密保存并生效');
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const handleFetchModels = async () => {
    setLoadingModels(true);
    setError('');
    try {
      const res = await api.adminListAIModels();
      setModels(res.models || []);
      setNotice(`已从 AI 网关拉取 ${(res.models || []).length} 个可用模型`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '拉取模型列表失败');
    } finally {
      setLoadingModels(false);
    }
  };

  const handleTest = async () => {
    setTesting(true);
    setError('');
    setTestResult(null);
    try {
      const res = await api.adminTestAI();
      setTestResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '连通性测试失败');
    } finally {
      setTesting(false);
    }
  };

  const handleBatchClean = async (force = false) => {
    setError('');
    setNotice('');
    try {
      await api.adminRunAIClean({ all: true, force });
      setNotice(force ? '已启动全库强制重洗 + 打标队列' : '已启动批量 AI 清洗改名 + 自动打标队列');
      const sRes = await api.adminGetAIStatus();
      setJob(sRes.job);
      setStats(sRes.stats);
    } catch (err) {
      setError(err instanceof Error ? err.message : '启动清洗任务失败');
    }
  };

  const handleReindex = async (force = false) => {
    setError('');
    setNotice('');
    try {
      await api.adminReindexAI(force);
      setNotice(force ? '已启动全库 RAG 向量重建' : '已启动增量 RAG 向量索引');
      const sRes = await api.adminGetAIStatus();
      setJob(sRes.job);
      setStats(sRes.stats);
    } catch (err) {
      setError(err instanceof Error ? err.message : '启动向量索引失败');
    }
  };

  const handleEnrichCatalog = async (force = false) => {
    setError('');
    setNotice('');
    try {
      await api.adminEnrichCatalogAI({ force, fetch_lyrics: fetchCatLyrics });
      setNotice('已启动发现曲库云端批量打标（含歌词 + 曲风 + RAG 向量）');
      const sRes = await api.adminGetAIStatus();
      if (sRes.catalog_job) setCatJob(sRes.catalog_job);
      if (sRes.catalog_stats) setCatStats(sRes.catalog_stats);
      if (sRes.catalog_schedule) setCatSchedule(sRes.catalog_schedule);
    } catch (err) {
      setError(err instanceof Error ? err.message : '启动发现曲库打标失败');
    }
  };

  const handleReindexCatalog = async (force = false) => {
    setError('');
    setNotice('');
    try {
      await api.adminReindexCatalogAI(force);
      setNotice('已启动发现曲库 RAG 向量重建');
      const sRes = await api.adminGetAIStatus();
      if (sRes.catalog_job) setCatJob(sRes.catalog_job);
      if (sRes.catalog_stats) setCatStats(sRes.catalog_stats);
      if (sRes.catalog_schedule) setCatSchedule(sRes.catalog_schedule);
    } catch (err) {
      setError(err instanceof Error ? err.message : '启动发现曲库向量重建失败');
    }
  };

  if (loading || !cfg) {
    return (
      <div className="flex items-center justify-center py-16 text-white/45">
        <Loader2 className="mr-2 h-4 w-4 animate-spin" />
        加载 AI 配置…
      </div>
    );
  }

  const pct = job && job.total > 0 ? Math.min(100, Math.round((job.processed / job.total) * 100)) : 0;

  return (
    <div className="min-w-0 space-y-5">
      {notice && (
        <div className="flex items-center gap-2 rounded-xl border border-[#22C55E]/30 bg-[#22C55E]/10 px-4 py-2.5 text-xs text-[#86EFAC]">
          <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-[#FA2D48]/35 bg-[#FA2D48]/10 px-4 py-2.5 text-xs text-[#FF8A9A]">
          {error}
        </div>
      )}

      {/* Unified Vector Explanation Banner */}
      <div className="rounded-2xl border border-white/[0.08] bg-[#141417]/80 px-4 py-3 text-xs leading-relaxed text-white/65">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-medium text-[#F5F5F7]">两个向量库不重复，也不重复计费</span>
          <span className="font-mono text-[11px] tabular-nums text-white/55">
            合计可用向量：{(stats?.indexed_tracks ?? 0) + (catStats?.indexed_songs ?? 0)} 条（本地{' '}
            {stats?.indexed_tracks ?? 0} + 云端 {catStats?.indexed_songs ?? 0}）
          </span>
        </div>
        <p className="mt-1 text-[11.5px] text-white/48">
          「本地已入库曲库」与「云端发现曲库」分表存储，AI 搜索与 DJ 推荐时自动合并去重。云端发现库已开启后台定时追平：每{' '}
          {catSchedule?.interval_minutes ?? 30} 分钟自动补齐最多 {catSchedule?.batch_size ?? 2000} 首剩余曲目的歌词、AI 打标与向量，直至 100%。
        </p>
      </div>

      {/* KPI Strip (Local Library) */}
      {stats && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <div className="rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-4">
            <div className="text-[11px] text-white/45">本地已 AI 清洗改名</div>
            <div className="mt-1.5 text-2xl font-semibold tabular-nums text-[#F5F5F7]">
              {stats.cleaned_tracks} <span className="text-sm font-normal text-white/40">/ {stats.total_tracks}</span>
            </div>
          </div>
          <div className="rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-4">
            <div className="text-[11px] text-white/45">本地已自动打标</div>
            <div className="mt-1.5 text-2xl font-semibold tabular-nums text-[#F5F5F7]">
              {stats.tagged_tracks} <span className="text-sm font-normal text-white/40">/ {stats.total_tracks}</span>
            </div>
          </div>
          <div className="col-span-2 rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-4 sm:col-span-1">
            <div className="text-[11px] text-white/45">本地曲库 RAG 向量 ({stats.dim}d)</div>
            <div className="mt-1.5 text-2xl font-semibold tabular-nums text-[#F5F5F7]">
              {stats.indexed_tracks} <span className="text-sm font-normal text-white/40">/ {stats.total_tracks}</span>
            </div>
          </div>
        </div>
      )}

      {/* Provider Config Card */}
      <section className="space-y-4 rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <Sparkles className="h-4 w-4 text-[#FA2D48]" />
            <h2 className="text-[14px] font-semibold text-[#F5F5F7]">OpenAI 兼容 AI 网关与模型配置</h2>
          </div>
          <label className="flex cursor-pointer items-center gap-2 text-xs text-white/80">
            <input
              type="checkbox"
              checked={cfg.enabled}
              onChange={(e) => setCfg({ ...cfg, enabled: e.target.checked })}
              className="rounded accent-[#FA2D48]"
            />
            启用 AI 智能能力
          </label>
        </div>

        <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <div className="sm:col-span-2 flex flex-wrap items-center gap-2 text-[11px] text-white/50">
            <span>云端通道预设：</span>
            <button
              type="button"
              onClick={() => setCfg({ ...cfg, base_url: 'https://api.openai.com/v1' })}
              className="rounded-full border border-white/[0.1] bg-white/[0.05] px-2.5 py-1 text-white/75 transition hover:bg-white/[0.1]"
            >
              OpenAI
            </button>
            <button
              type="button"
              onClick={() => setCfg({ ...cfg, base_url: 'http://127.0.0.1:11434/v1' })}
              className="rounded-full border border-white/[0.1] bg-white/[0.05] px-2.5 py-1 text-white/75 transition hover:bg-white/[0.1]"
            >
              Ollama 本地
            </button>
            <button
              type="button"
              onClick={() =>
                setCfg({
                  ...cfg,
                  base_url: 'https://generativelanguage.googleapis.com/v1beta/openai',
                })
              }
              className="rounded-full border border-white/[0.1] bg-white/[0.05] px-2.5 py-1 text-white/75 transition hover:bg-white/[0.1]"
            >
              Google AI Studio 直连
            </button>
          </div>
          <div>
            <label className="mb-1 block text-[11.5px] text-white/55">Base URL (OpenAI 兼容)</label>
            <input
              type="text"
              value={cfg.base_url}
              onChange={(e) => setCfg({ ...cfg, base_url: e.target.value })}
              placeholder="https://api.example.com/v1"
              className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/30 focus:outline-none"
            />
          </div>
          <div>
            <label className="mb-1 block text-[11.5px] text-white/55">
              API Key {cfg.has_api_key ? '(已加密保存，留空保持不变)' : '(AES-256-GCM 加密存储)'}
            </label>
            <input
              type="password"
              value={apiKeyInput}
              onChange={(e) => setApiKeyInput(e.target.value)}
              placeholder={cfg.has_api_key ? '••••••••••••' : '输入 API Key'}
              className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/30 focus:outline-none"
            />
          </div>

          <div>
            <label className="mb-1 block text-[11.5px] text-white/55">对话模型 (清洗 / 打标 / AI DJ)</label>
            {models.length > 0 ? (
              <select
                value={cfg.chat_model}
                onChange={(e) => setCfg({ ...cfg, chat_model: e.target.value })}
                className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-[#1C1C21] px-3 text-xs text-[#F5F5F7] focus:border-white/30 focus:outline-none"
              >
                {!models.includes(cfg.chat_model) && (
                  <option value={cfg.chat_model}>{cfg.chat_model}</option>
                )}
                {models.map((m) => (
                  <option key={m} value={m}>{m}</option>
                ))}
              </select>
            ) : (
              <input
                type="text"
                value={cfg.chat_model}
                onChange={(e) => setCfg({ ...cfg, chat_model: e.target.value })}
                className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3 text-xs text-[#F5F5F7] focus:border-white/30 focus:outline-none"
              />
            )}
          </div>

          <div className="grid grid-cols-3 gap-2">
            <div className="col-span-2">
              <label className="mb-1 block text-[11.5px] text-white/55">Embedding 嵌入模型</label>
              {models.length > 0 ? (
                <select
                  value={cfg.embedding_model}
                  onChange={(e) => setCfg({ ...cfg, embedding_model: e.target.value })}
                  className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-[#1C1C21] px-3 text-xs text-[#F5F5F7] focus:border-white/30 focus:outline-none"
                >
                  <option value="">（不启用向量）</option>
                  {!models.includes(cfg.embedding_model) && cfg.embedding_model && (
                    <option value={cfg.embedding_model}>{cfg.embedding_model}</option>
                  )}
                  {models.map((m) => (
                    <option key={m} value={m}>{m}</option>
                  ))}
                </select>
              ) : (
                <input
                  type="text"
                  value={cfg.embedding_model}
                  onChange={(e) => setCfg({ ...cfg, embedding_model: e.target.value })}
                  className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3 text-xs text-[#F5F5F7] focus:border-white/30 focus:outline-none"
                />
              )}
            </div>
            <div>
              <label className="mb-1 block text-[11.5px] text-white/55">维度</label>
              <select
                value={cfg.embedding_dim}
                onChange={(e) => setCfg({ ...cfg, embedding_dim: Number(e.target.value) })}
                className="min-h-[40px] w-full rounded-xl border border-white/[0.1] bg-[#1C1C21] px-2 text-xs text-[#F5F5F7] focus:border-white/30 focus:outline-none"
              >
                <option value={768}>768</option>
                <option value={1536}>1536</option>
                <option value={3072}>3072</option>
              </select>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap gap-4 border-t border-white/[0.06] pt-3 text-xs text-white/70">
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={cfg.auto_clean_on_index}
              onChange={(e) => setCfg({ ...cfg, auto_clean_on_index: e.target.checked })}
              className="rounded accent-[#FA2D48]"
            />
            新歌入库自动清洗改名
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={cfg.auto_tag_on_index}
              onChange={(e) => setCfg({ ...cfg, auto_tag_on_index: e.target.checked })}
              className="rounded accent-[#FA2D48]"
            />
            自动补全曲风 / 情绪 / 场景标签
          </label>
          <label className="flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={cfg.auto_embed_on_index}
              onChange={(e) => setCfg({ ...cfg, auto_embed_on_index: e.target.checked })}
              className="rounded accent-[#FA2D48]"
            />
            自动更新 RAG 语义向量
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-2 pt-1">
          <button
            type="button"
            disabled={saving}
            onClick={() => void handleSave()}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full bg-white px-5 text-xs font-semibold text-black transition hover:bg-white/90 disabled:opacity-50"
          >
            {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
            保存配置
          </button>
          <button
            type="button"
            disabled={loadingModels}
            onClick={() => void handleFetchModels()}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.06] px-4 text-xs text-white/85 transition hover:bg-white/[0.12] disabled:opacity-50"
          >
            {loadingModels ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
            拉取模型列表
          </button>
          <button
            type="button"
            disabled={testing}
            onClick={() => void handleTest()}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.06] px-4 text-xs text-white/85 transition hover:bg-white/[0.12] disabled:opacity-50"
          >
            {testing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Zap className="h-3.5 w-3.5" />}
            连通性测试
          </button>
        </div>

        {testResult && (
          <div className="grid grid-cols-1 gap-2 rounded-xl border border-white/[0.07] bg-white/[0.03] p-3 text-xs sm:grid-cols-2">
            <div className={testResult.chat_ok ? 'text-[#86EFAC]' : 'text-[#FF8A9A]'}>
              对话模型：{testResult.chat_ok ? `正常 (${testResult.chat_ms}ms)` : `失败 (${testResult.chat_error})`}
            </div>
            <div className={testResult.embedding_ok ? 'text-[#86EFAC]' : 'text-[#FF8A9A]'}>
              嵌入模型：
              {testResult.embedding_ok
                ? `正常 (${testResult.embedding_dim}d · ${testResult.embedding_ms}ms)`
                : `失败 (${testResult.embed_error || '未配置'})`}
            </div>
          </div>
        )}
      </section>

      {/* Batch Operations */}
      <section className="space-y-4 rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Database className="h-4 w-4 text-white/75" />
            <div>
              <h2 className="text-[14px] font-semibold text-[#F5F5F7]">本地已入库曲库 · AI 清洗与向量</h2>
              <p className="text-[11px] text-white/45">仅针对已入库 / 播放过的本地曲目（改名清洗、自动打标、本地向量）</p>
            </div>
          </div>
          {job?.running && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-[#FA2D48]/15 px-2.5 py-0.5 text-[11px] text-[#FF8A9A]">
              <Loader2 className="h-3 w-3 animate-spin" />
              {job.kind === 'clean_tag' ? '清洗打标中' : '向量索引中'} {pct}%
            </span>
          )}
        </div>

        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            disabled={job?.running}
            onClick={() => void handleBatchClean(false)}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full bg-[#FA2D48] px-4 text-xs font-medium text-white transition hover:bg-[#FA2D48]/90 disabled:opacity-45"
          >
            <Sparkles className="h-3.5 w-3.5" />
            批量清洗改名 + 自动打标
          </button>
          <button
            type="button"
            disabled={job?.running}
            onClick={() => void handleReindex(false)}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.06] px-4 text-xs text-white/85 transition hover:bg-white/[0.12] disabled:opacity-45"
          >
            <Database className="h-3.5 w-3.5" />
            增量更新 RAG 向量
          </button>
          <button
            type="button"
            disabled={job?.running}
            onClick={() => void handleReindex(true)}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full border border-white/[0.08] bg-white/[0.03] px-3.5 text-xs text-white/60 transition hover:bg-white/[0.08] hover:text-white disabled:opacity-45"
          >
            全量重建向量
          </button>
        </div>

        {job && (job.running || job.processed > 0) && (
          <div className="space-y-2 rounded-xl border border-white/[0.07] bg-white/[0.03] p-3 text-xs">
            <div className="flex flex-wrap justify-between gap-2 text-white/75">
              <span>
                任务：{job.kind === 'clean_tag' ? 'AI 清洗改名与打标' : 'RAG 向量索引'} · 进度{' '}
                {job.processed} / {job.total}
              </span>
              <span className="tabular-nums text-white/50">
                更新 {job.updated} · 跳过 {job.skipped} · 失败 {job.failed}
              </span>
            </div>
            <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.08]">
              <div
                className="h-full rounded-full bg-[#FA2D48] transition-all"
                style={{ width: `${pct}%` }}
              />
            </div>
            {job.last_error && (
              <div className="truncate text-[11px] text-[#FF8A9A]">最近错误：{job.last_error}</div>
            )}
          </div>
        )}

        {job?.recent_diffs && job.recent_diffs.length > 0 && (
          <div className="space-y-2">
            <div className="text-[11.5px] font-medium text-white/50">最近清洗变更记录</div>
            <div className="max-h-72 space-y-1.5 overflow-y-auto pr-1">
              {job.recent_diffs.map((d) => (
                <div
                  key={`${d.track_id}-${d.updated_at}`}
                  className="rounded-xl border border-white/[0.06] bg-white/[0.025] px-3 py-2 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className={d.changed ? 'text-white/45 line-through' : 'text-white/65'}>
                      {d.old_title} - {d.old_artist}
                    </span>
                    {d.changed && (
                      <>
                        <span className="text-white/30">→</span>
                        <span className="font-medium text-[#86EFAC]">
                          {d.new_title} - {d.new_artist}
                        </span>
                      </>
                    )}
                    {d.locked && (
                      <span className="rounded bg-white/[0.08] px-1.5 py-0.5 text-[10px] text-white/60">
                        已锁定
                      </span>
                    )}
                    {d.version_tag && (
                      <span className="rounded bg-white/[0.08] px-1.5 py-0.5 text-[10px] text-white/70">
                        {d.version_tag}
                      </span>
                    )}
                  </div>
                  {(d.summary || (d.tags && d.tags.length > 0)) && (
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-white/45">
                      {d.tags?.map((tg) => (
                        <span key={tg} className="rounded-full bg-white/[0.06] px-2 py-0.5 text-[10px] text-white/60">
                          {tg}
                        </span>
                      ))}
                      {d.summary && <span className="truncate">{d.summary}</span>}
                    </div>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </section>

      {/* Cloud Catalog Batch Enrichment (Lyrics + Genre + RAG) */}
      <section className="space-y-4 rounded-2xl border border-white/[0.08] bg-[#141417]/75 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Sparkles className="h-4 w-4 text-[#FA2D48]" />
            <div>
              <h2 className="text-[14px] font-semibold text-[#F5F5F7]">
                云端发现曲库 · 定时歌词、AI 打标与向量
              </h2>
              <p className="text-[11px] text-white/45">
                针对未播放过的云端候选库（零音频下载），每 {catSchedule?.interval_minutes ?? 30} 分钟自动分批追平剩余曲目直至 100%
              </p>
            </div>
          </div>
          {catJob?.running ? (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-[#FA2D48]/15 px-2.5 py-0.5 text-[11px] text-[#FF9DAA]">
              <Loader2 className="h-3 w-3 animate-spin" />
              {catJob.phase === 'lyrics'
                ? '抓取歌词中'
                : catJob.phase === 'tagging'
                  ? '云端批量打标中'
                  : '构建 RAG 向量中'}
            </span>
          ) : catSchedule?.auto_enabled ? (
            <span className="rounded-full bg-[#22C55E]/15 px-2.5 py-0.5 text-[11px] text-[#86EFAC]">
              定时追平：{formatScheduleTime(catSchedule.next_run_at)}
            </span>
          ) : null}
        </div>

        {catStats && (() => {
          const total = Math.max(1, catStats.total_songs);
          const lyr = catStats.lyrics_count ?? 0;
          const tag = catStats.ai_tagged_songs ?? 0;
          const vec = catStats.indexed_songs ?? 0;
          const items = [
            { label: '已抓歌词', done: lyr, rem: Math.max(0, catStats.total_songs - lyr), pct: Math.min(100, Math.round((lyr / total) * 100)) },
            { label: '已 AI 打标', done: tag, rem: Math.max(0, catStats.total_songs - tag), pct: Math.min(100, Math.round((tag / total) * 100)) },
            { label: '云端 RAG 向量', done: vec, rem: Math.max(0, catStats.total_songs - vec), pct: Math.min(100, Math.round((vec / total) * 100)) },
          ];
          return (
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              {items.map((it) => (
                <div key={it.label} className="space-y-1.5 rounded-xl border border-white/[0.06] bg-white/[0.03] px-3 py-2.5">
                  <div className="flex items-center justify-between text-[10.5px] text-white/50">
                    <span>{it.label}</span>
                    <span className="font-mono tabular-nums text-white/75">{it.pct}%</span>
                  </div>
                  <div className="font-mono text-sm font-semibold tabular-nums text-[#F5F5F7]">
                    {it.done} <span className="text-[11px] font-normal text-white/40">/ {catStats.total_songs}</span>
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.08]">
                    <div className="h-full rounded-full bg-[#FA2D48] transition-all" style={{ width: `${it.pct}%` }} />
                  </div>
                  <div className="text-[10.5px] text-white/40 tabular-nums">
                    {it.rem > 0 ? `剩余 ${it.rem} 首待追平` : '已全部完成'}
                  </div>
                </div>
              ))}
            </div>
          );
        })()}

        <label className="flex cursor-pointer items-center gap-2 text-xs text-white/75">
          <input
            type="checkbox"
            checked={fetchCatLyrics}
            onChange={(e) => setFetchCatLyrics(e.target.checked)}
            className="rounded accent-[#FA2D48]"
          />
          附带抓取歌词辅助打标与语义索引（更精准，零音频下载）
        </label>

        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            disabled={catJob?.running}
            onClick={() => void handleEnrichCatalog(false)}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full bg-[#FA2D48] px-4 text-xs font-medium text-white transition hover:bg-[#FA2D48]/90 disabled:opacity-45"
          >
            <Sparkles className="h-3.5 w-3.5" />
            云端批量打标 + 建向量
          </button>
          <button
            type="button"
            disabled={catJob?.running}
            onClick={() => void handleReindexCatalog(false)}
            className="inline-flex min-h-[38px] items-center gap-1.5 rounded-full border border-white/[0.12] bg-white/[0.06] px-4 text-xs text-white/85 transition hover:bg-white/[0.12] disabled:opacity-45"
          >
            <Database className="h-3.5 w-3.5" />
            仅重建发现曲库向量
          </button>
        </div>

        {catJob && (catJob.running || catJob.total > 0) && (
          <div className="space-y-1.5 rounded-xl border border-white/[0.07] bg-white/[0.03] p-3 text-xs text-white/70 tabular-nums">
            <div className="flex flex-wrap justify-between gap-2">
              <span>
                阶段：{catJob.phase || 'idle'} · 目标 {catJob.total} 首
              </span>
              <span>
                歌词 +{catJob.lyrics_fetched} · 打标 {catJob.tagged} · 向量 {catJob.embedded} · 失败{' '}
                {catJob.failed}
              </span>
            </div>
            {catJob.last_error && (
              <div className="truncate text-[11px] text-[#FF8A9A]">最近错误：{catJob.last_error}</div>
            )}
          </div>
        )}
      </section>
    </div>
  );
};
