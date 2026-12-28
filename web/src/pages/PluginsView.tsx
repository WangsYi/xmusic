import React, { useEffect, useState } from 'react';
import { Code2, Globe, Link2, Loader2, Pencil, Plus, Power, RefreshCw, Save, Shield, Sparkles, Terminal, Trash2, X } from 'lucide-react';
import {
  api,
  ExtractorFullStatus,
  ExtractorSourceConfig,
  SourceInfo,
  SourcePlugin,
  YouTubeStatus,
} from '../api/client';

const DEMO_MUSICFREE_PLUGIN = `module.exports = {
  platform: "DemoPlugin",
  version: "1.0.0",
  author: "XMusic",
  // 若管理员为本插件开启了「允许调用提取器」，也可使用受控宿主 API：
  // xmusic.extractor.search("<prefix>search:", query, 10)
  // xmusic.extractor.resolve(url, { quality: "high", referer: "" })
  async search(query, page, type) {
    return {
      isEnd: true,
      data: [
        {
          id: "demo-song-1",
          title: query + " (插件示例曲目)",
          artist: "Demo Artist",
          duration: 210,
          artwork: ""
        }
      ]
    };
  },
  getMediaSource(item, quality) {
    return { url: "https://example.com/" + item.id + ".mp3" };
  },
  getLyric(item) {
    return { rawLrc: "[00:00.00]来自自定义插件的歌词: " + item.title };
  }
};`;

const CAP_BADGES: Array<[number, string]> = [
  [1 << 0, '搜索'],
  [1 << 1, '详情'],
  [1 << 2, '合集'],
  [1 << 3, '章节'],
  [1 << 4, '播放流'],
  [1 << 5, '歌词'],
  [1 << 7, '封面'],
  [1 << 8, '榜单'],
  [1 << 9, '发现区'],
  [1 << 10, '导入'],
  [1 << 11, '匹配'],
];

const formatCaps = (caps?: number): string[] => {
  if (!caps) return [];
  return CAP_BADGES.filter(([bit]) => (caps & bit) !== 0).map(([, label]) => label);
};

interface RefererRule {
  host_suffix: string;
  referer: string;
}

export const PluginsView: React.FC = () => {
  const [sources, setSources] = useState<SourceInfo[]>([]);
  const [plugins, setPlugins] = useState<SourcePlugin[]>([]);
  const [pluginsDir, setPluginsDir] = useState('');
  const [reloading, setReloading] = useState(false);
  const [builtinSources, setBuiltinSources] = useState<string[]>([]);
  const [ytStatus, setYtStatus] = useState<YouTubeStatus | null>(null);
  const [extStatus, setExtStatus] = useState<ExtractorFullStatus | null>(null);
  const [mode, setMode] = useState<'code' | 'url'>('code');
  const [code, setCode] = useState('');
  const [url, setUrl] = useState('');
  const [loading, setLoading] = useState(true);
  const [installing, setInstalling] = useState(false);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  // Editable custom HTTP extension endpoints & referer rules
  const [lyricsURL, setLyricsURL] = useState('');
  const [coverURL, setCoverURL] = useState('');
  const [catalogURL, setCatalogURL] = useState('');
  const [chartsURL, setChartsURL] = useState('');
  const [importURL, setImportURL] = useState('');
  const [refererText, setRefererText] = useState('');
  const [savingExt, setSavingExt] = useState(false);
  const [extMsg, setExtMsg] = useState('');
  const [extErr, setExtErr] = useState('');

  // Generic yt-dlp extractor source form
  const [editingExtractorID, setEditingExtractorID] = useState<string | null>(null);
  const [exId, setExId] = useState('');
  const [exName, setExName] = useState('');
  const [exPrefix, setExPrefix] = useState('');
  const [exDomains, setExDomains] = useState('');
  const [exProxy, setExProxy] = useState('');
  const [exReferer, setExReferer] = useState('');
  const [exCookies, setExCookies] = useState('');
  const [savingRunner, setSavingRunner] = useState(false);
  const [runnerMsg, setRunnerMsg] = useState('');
  const [runnerErr, setRunnerErr] = useState('');

  // Inline JS plugin editor modal
  const [editPlugin, setEditPlugin] = useState<{ id: string; name: string; file_path: string; code: string } | null>(null);
  const [loadingEdit, setLoadingEdit] = useState(false);
  const [savingEdit, setSavingEdit] = useState(false);
  const [editErr, setEditErr] = useState('');

  const load = async () => {
    setLoading(true);
    try {
      const [sRes, pRes, eRes, xRes] = await Promise.all([
        api.listSources(),
        api.listPlugins(),
        api.extensionsStatus().catch(() => null),
        api.extractorsStatus().catch(() => null),
      ]);
      setSources(sRes.sources || []);
      setPlugins(pRes.plugins || []);
      setPluginsDir(pRes.plugins_dir || '');
      setExtStatus(xRes);
      const builtins = eRes?.builtin_sources || [];
      setBuiltinSources(builtins);
      if (eRes?.config) {
        const ep = eRes.config.endpoints;
        setLyricsURL(ep?.lyrics_url || '');
        setCoverURL(ep?.cover_url || '');
        setCatalogURL(ep?.catalog_url || '');
        setChartsURL(ep?.charts_url || '');
        setImportURL(ep?.import_url || '');
        const lines = (eRes.config.referer_rules || []).map((r) => `${r.host_suffix}=${r.referer}`);
        setRefererText(lines.join('\n'));
      }
      if (builtins.includes('youtube')) {
        const ytRes = await api.youtubeStatus().catch(() => null);
        setYtStatus(ytRes);
      } else {
        setYtStatus(null);
      }
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleInstall = async (e: React.FormEvent) => {
    e.preventDefault();
    setInstalling(true);
    setMsg('');
    setErr('');
    try {
      const res = await api.installPlugin(mode === 'code' ? { code } : { url });
      setMsg(`已热加载插件「${res.plugin.name} v${res.plugin.version}」`);
      setCode('');
      setUrl('');
      await load();
    } catch (error) {
      setErr(error instanceof Error ? error.message : '安装失败');
    } finally {
      setInstalling(false);
    }
  };

  const handleSaveExtensions = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingExt(true);
    setExtMsg('');
    setExtErr('');
    try {
      const referer_rules: RefererRule[] = refererText
        .split('\n')
        .map((l) => l.trim())
        .filter((l) => l.includes('='))
        .map((l) => {
          const idx = l.indexOf('=');
          return {
            host_suffix: l.slice(0, idx).trim(),
            referer: l.slice(idx + 1).trim(),
          };
        })
        .filter((r) => r.host_suffix && r.referer);
      await api.adminUpdateExtensions({
        referer_rules,
        endpoints: {
          lyrics_url: lyricsURL.trim(),
          cover_url: coverURL.trim(),
          catalog_url: catalogURL.trim(),
          charts_url: chartsURL.trim(),
          import_url: importURL.trim(),
        },
      });
      setExtMsg('已保存扩展接口与防盗链规则');
      await load();
    } catch (error) {
      setExtErr(error instanceof Error ? error.message : '保存失败（需管理员权限）');
    } finally {
      setSavingExt(false);
    }
  };

  const handleSaveExtractor = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingRunner(true);
    setRunnerMsg('');
    setRunnerErr('');
    try {
      const allowed_domains = exDomains
        .split(/[\n,;]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await api.adminUpsertExtractor({
        id: exId.trim(),
        name: exName.trim() || exId.trim(),
        enabled: true,
        search_prefix: exPrefix.trim(),
        allowed_domains,
        proxy_url: exProxy.trim(),
        referer: exReferer.trim(),
        rate_limit_rps: 0.5,
        max_concurrency: 2,
        cookies_txt: exCookies.trim() || undefined,
        update_cookies: exCookies.trim() !== '',
      });
      setExtStatus(res);
      setRunnerMsg(`已保存并热加载通用提取器源「${exName.trim() || exId.trim()}」`);
      setExId('');
      setExName('');
      setExPrefix('');
      setExDomains('');
      setExProxy('');
      setExReferer('');
      setExCookies('');
      setEditingExtractorID(null);
      await load();
    } catch (error) {
      setRunnerErr(error instanceof Error ? error.message : '保存失败（需管理员权限）');
    } finally {
      setSavingRunner(false);
    }
  };

  const handleToggleExtractor = async (cfg: ExtractorSourceConfig) => {
    try {
      await api.adminUpsertExtractor({ ...cfg, enabled: !cfg.enabled, update_cookies: false });
      await load();
    } catch (error) {
      setRunnerErr(error instanceof Error ? error.message : '切换失败');
    }
  };

  const handleEditExtractor = (cfg: ExtractorSourceConfig) => {
    setEditingExtractorID(cfg.id);
    setExId(cfg.id);
    setExName(cfg.name || cfg.id);
    setExPrefix(cfg.search_prefix || '');
    setExDomains((cfg.allowed_domains || []).join(', '));
    setExProxy(cfg.proxy_url || '');
    setExReferer(cfg.referer || '');
    setExCookies('');
    setRunnerMsg('');
    setRunnerErr('');
  };

  const handleOpenPluginEdit = async (p: SourcePlugin) => {
    setLoadingEdit(true);
    setEditErr('');
    try {
      const res = await api.adminGetPluginCode(p.id);
      setEditPlugin({ id: res.id, name: res.name, file_path: res.file_path, code: res.code });
    } catch (error) {
      setErr(error instanceof Error ? error.message : '读取插件源码失败（需管理员权限）');
    } finally {
      setLoadingEdit(false);
    }
  };

  const handleSavePluginEdit = async () => {
    if (!editPlugin) return;
    setSavingEdit(true);
    setEditErr('');
    try {
      const res = await api.adminUpdatePlugin(editPlugin.id, editPlugin.code);
      setMsg(`已保存并热重载插件「${res.plugin.name} v${res.plugin.version}」`);
      setEditPlugin(null);
      await load();
    } catch (error) {
      setEditErr(error instanceof Error ? error.message : '保存失败');
    } finally {
      setSavingEdit(false);
    }
  };

  const handleDeleteExtractor = async (cfg: ExtractorSourceConfig) => {
    if (!confirm(`确认删除通用提取器源「${cfg.name}」？`)) return;
    await api.adminDeleteExtractor(cfg.id);
    await load();
  };

  const handleToggle = async (p: SourcePlugin) => {
    await api.togglePlugin(p.id, !p.enabled);
    await load();
  };

  const handleToggleExtractorPerm = async (p: SourcePlugin) => {
    try {
      await api.adminSetPluginExtractorPerm(p.id, !p.allow_extractor);
      await load();
    } catch (error) {
      setErr(error instanceof Error ? error.message : '权限更新失败');
    }
  };

  const handleReloadPlugins = async () => {
    setReloading(true);
    setMsg('');
    setErr('');
    try {
      const res = await api.adminReloadPlugins();
      setMsg(`已扫描插件目录并重载 ${res.loaded} 个插件`);
      await load();
    } catch (error) {
      setErr(error instanceof Error ? error.message : '重载失败（需管理员权限）');
    } finally {
      setReloading(false);
    }
  };

  const handleDelete = async (p: SourcePlugin) => {
    if (!confirm(`确认卸载插件「${p.name}」？`)) return;
    await api.deletePlugin(p.id);
    await load();
  };

  const nativeSources = sources.filter((s) => builtinSources.includes(s.id));
  const extractorSources = extStatus?.sources || [];

  return (
    <div className="min-w-0 space-y-8 pb-8">
      <header className="flex flex-wrap items-end justify-between gap-3 border-b border-white/[0.07] pb-5">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
            音源与扩展配置
          </h1>
          <p className="mt-1 text-xs text-white/45">
            受控 yt-dlp 通用提取器 · 纯 Go goja JS 沙箱 · 自定义 HTTP 扩展接口与防盗链规则
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3 text-xs text-white/55 tabular-nums">
          <button
            onClick={() => void handleReloadPlugins()}
            disabled={reloading}
            title={pluginsDir ? `扫描并重载 ${pluginsDir}` : '扫描插件目录并重载'}
            className="inline-flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.04] px-3 py-1 text-[11px] text-white/75 transition hover:bg-white/[0.08] disabled:opacity-50"
          >
            <RefreshCw className={`h-3 w-3 ${reloading ? 'animate-spin' : ''}`} />
            扫描重载
          </button>
          <span className="flex items-center gap-1.5">
            <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
            已激活 {sources.length} 个音源
          </span>
        </div>
      </header>

      {/* Active sources */}
      <section className="space-y-3">
        <h2 className="text-xs font-medium tracking-wide text-white/45">已接入音源与插件</h2>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {nativeSources.map((ns) => {
            const isYT = ns.id === 'youtube';
            const sub =
              isYT && ytStatus
                ? [
                    ytStatus.ytdlp_available ? 'yt-dlp 就绪' : 'yt-dlp 缺失',
                    ytStatus.js_runtime ? `JS: ${ytStatus.js_runtime}` : 'JS 运行时缺失',
                    ytStatus.has_cookies ? '已配 Cookie' : null,
                    ytStatus.proxy_url ? '已设代理' : null,
                  ]
                    .filter(Boolean)
                    .join(' · ')
                : '编译期内置扩展';
            return (
              <div key={ns.id} className="min-w-0 rounded-2xl border border-white/[0.08] bg-white/[0.035] p-4">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#22C55E]" />
                    <span className="truncate text-sm font-medium text-[#F5F5F7]">{ns.name}</span>
                  </div>
                  <span className="shrink-0 text-[11px] text-white/40">内置扩展</span>
                </div>
                <div className="mt-1.5 break-words text-xs text-white/45">{sub}</div>
              </div>
            );
          })}

          {extractorSources.map((es) => (
            <div
              key={es.id}
              className={`min-w-0 rounded-2xl border border-white/[0.08] bg-white/[0.035] p-4 transition ${
                es.enabled ? '' : 'opacity-55'
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${es.enabled ? 'bg-[#22C55E]' : 'bg-white/25'}`} />
                    <span className="truncate text-sm font-medium text-[#F5F5F7]">{es.name}</span>
                  </div>
                  <div className="mt-1 truncate text-[11px] text-white/40">
                    yt-dlp 通用源 · {es.id}
                    {es.search_prefix ? ` · ${es.search_prefix}` : ' · 仅链接解析'}
                    {es.has_cookies ? ' · 已配 Cookie' : ''}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-0.5">
                  <button
                    onClick={() => handleEditExtractor(es)}
                    title="编辑提取器配置"
                    className="rounded-lg p-1.5 text-white/55 transition hover:bg-white/[0.08] hover:text-white"
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </button>
                  <button
                    onClick={() => void handleToggleExtractor(es)}
                    title={es.enabled ? '禁用音源' : '启用音源'}
                    className="rounded-lg p-1.5 text-white/55 transition hover:bg-white/[0.08]"
                  >
                    <Power className="h-3.5 w-3.5" />
                  </button>
                  <button
                    onClick={() => void handleDeleteExtractor(es)}
                    title="删除音源"
                    className="rounded-lg p-1.5 text-white/35 transition hover:bg-white/[0.08] hover:text-[#FA2D48]"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            </div>
          ))}

          {loading ? (
            <div className="flex items-center justify-center rounded-2xl border border-white/[0.07] bg-white/[0.02] p-4 text-white/35">
              <Loader2 className="h-4 w-4 animate-spin" />
            </div>
          ) : plugins.length === 0 && nativeSources.length === 0 && extractorSources.length === 0 ? (
            <div className="sm:col-span-2 lg:col-span-3 rounded-2xl border border-dashed border-white/[0.12] bg-white/[0.02] p-5 text-xs text-white/45">
              当前未配置任何外部音源，系统运行在纯本地模式。可在下方新增通用 yt-dlp 源、安装 JS 插件，或配置自定义 HTTP 接口。
            </div>
          ) : (
            plugins.map((p) => (
              <div
                key={p.id}
                className={`rounded-2xl border border-white/[0.07] bg-white/[0.03] p-4 transition ${
                  p.enabled ? '' : 'opacity-55'
                }`}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                          p.enabled ? 'bg-[#22C55E]' : 'bg-white/25'
                        }`}
                      />
                      <span className="truncate text-sm font-medium text-[#F5F5F7]">{p.name}</span>
                    </div>
                    <div className="mt-1 truncate text-[11px] text-white/40">
                      v{p.version}
                      {p.author ? ` · ${p.author}` : ''} · {p.id}
                      {p.allow_extractor ? ' · 已授权提取器' : ''}
                    </div>
                    {formatCaps(p.capabilities).length > 0 && (
                      <div className="mt-2 flex flex-wrap gap-1">
                        {formatCaps(p.capabilities).map((label) => (
                          <span
                            key={label}
                            className="rounded-md bg-white/[0.06] px-1.5 py-0.5 text-[10px] text-white/60"
                          >
                            {label}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-0.5">
                    <button
                      onClick={() => void handleOpenPluginEdit(p)}
                      disabled={loadingEdit}
                      title="编辑插件源码并热重载"
                      className="rounded-lg p-1.5 text-white/55 transition hover:bg-white/[0.08] hover:text-white disabled:opacity-40"
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => void handleToggleExtractorPerm(p)}
                      title={p.allow_extractor ? '撤销提取器权限 (xmusic.extractor)' : '授权调用受控提取器 (xmusic.extractor)'}
                      className={`rounded-lg p-1.5 transition hover:bg-white/[0.08] ${
                        p.allow_extractor ? 'text-[#22C55E]' : 'text-white/35'
                      }`}
                    >
                      <Shield className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => void handleToggle(p)}
                      title={p.enabled ? '禁用插件' : '启用插件'}
                      className={`rounded-lg p-1.5 transition hover:bg-white/[0.08] ${
                        p.enabled ? 'text-white/75' : 'text-white/35'
                      }`}
                    >
                      <Power className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => void handleDelete(p)}
                      title="卸载插件"
                      className="rounded-lg p-1.5 text-white/35 transition hover:bg-white/[0.08] hover:text-[#FA2D48]"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              </div>
            ))
          )}
        </div>
      </section>

      {/* Generic yt-dlp extractor source config */}
      <section className="space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Terminal className="h-4 w-4 text-white/60" />
            <div>
              <h2 className="text-sm font-medium text-[#F5F5F7]">通用提取器音源（yt-dlp）</h2>
              <p className="text-[11px] text-white/40">
                零代码接入任意 yt-dlp 支持的公开站点；严格参数白名单与无 Shell 调用，Cookie 使用 AES-256-GCM 加密存储
              </p>
            </div>
          </div>
          <span className="flex items-center gap-1.5 rounded-full bg-white/[0.06] px-3 py-1 text-[11px] text-white/65">
            <span className={`h-1.5 w-1.5 rounded-full ${extStatus?.runner.available ? 'bg-[#22C55E]' : 'bg-amber-400'}`} />
            {extStatus?.runner.available
              ? `yt-dlp 就绪${extStatus.runner.js_runtime ? ` · ${extStatus.runner.js_runtime.split(':')[0]}` : ''}`
              : '未检测到 yt-dlp（可通过 XMUSIC_YTDLP_PATH 指定）'}
          </span>
        </div>

        <form onSubmit={handleSaveExtractor} className="space-y-3">
          {editingExtractorID && (
            <div className="flex items-center justify-between rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-1.5 text-[11px] text-white/75">
              <span>正在编辑：{editingExtractorID}（Cookie 留空表示保持原值）</span>
              <button
                type="button"
                onClick={() => {
                  setEditingExtractorID(null);
                  setExId('');
                  setExName('');
                  setExPrefix('');
                  setExDomains('');
                  setExProxy('');
                  setExReferer('');
                  setExCookies('');
                }}
                className="text-white/50 hover:text-white"
              >
                取消编辑
              </button>
            </div>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">音源 ID（字母/数字/-/_）</span>
              <input
                value={exId}
                onChange={(e) => setExId(e.target.value)}
                required
                placeholder="例如：ext-custom"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">显示名称</span>
              <input
                value={exName}
                onChange={(e) => setExName(e.target.value)}
                placeholder="例如：我的自定义音源"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">搜索前缀（可选，格式：&lt;name&gt;search:）</span>
              <input
                value={exPrefix}
                onChange={(e) => setExPrefix(e.target.value)}
                placeholder="留空则仅支持粘贴链接导入"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">允许域名（逗号或换行分隔，用于链接识别与边界限制）</span>
              <input
                value={exDomains}
                onChange={(e) => setExDomains(e.target.value)}
                placeholder="media.example.org, sub.example.org"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">代理地址（可选，http/socks5）</span>
              <input
                value={exProxy}
                onChange={(e) => setExProxy(e.target.value)}
                placeholder="http://127.0.0.1:7890"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">Referer（可选）</span>
              <input
                value={exReferer}
                onChange={(e) => setExReferer(e.target.value)}
                placeholder="https://media.example.org/"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1 sm:col-span-2">
              <span className="text-[11px] text-white/50">Netscape cookies.txt（可选，仅写入不回显）</span>
              <textarea
                value={exCookies}
                onChange={(e) => setExCookies(e.target.value)}
                rows={2}
                placeholder="粘贴 Netscape 格式 Cookie 内容（留空表示不设置或保持原值）"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 p-3 font-mono text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <button
              type="submit"
              disabled={savingRunner || !exId.trim()}
              className="flex items-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {savingRunner ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}
              保存并热加载音源
            </button>
            {runnerErr && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" />
                {runnerErr}
              </div>
            )}
            {runnerMsg && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
                {runnerMsg}
              </div>
            )}
          </div>
        </form>
      </section>

      {/* Custom HTTP extension endpoints & referer rules */}
      <section className="space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
        <div className="flex items-center gap-2">
          <Globe className="h-4 w-4 text-white/60" />
          <div>
            <h2 className="text-sm font-medium text-[#F5F5F7]">自定义外部接口与防盗链规则</h2>
            <p className="text-[11px] text-white/40">
              URL 支持占位符 {'{title}'}、{'{artist}'}、{'{id}'}、{'{url}'}；防盗链每行一条，格式为 域名后缀=Referer
            </p>
          </div>
        </div>
        <form onSubmit={handleSaveExtensions} className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">歌词接口 (Lyrics URL)</span>
              <input
                value={lyricsURL}
                onChange={(e) => setLyricsURL(e.target.value)}
                placeholder="https://api.example.com/lyrics?title={title}&artist={artist}&id={id}"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">封面接口 (Cover URL)</span>
              <input
                value={coverURL}
                onChange={(e) => setCoverURL(e.target.value)}
                placeholder="https://api.example.com/cover?title={title}&artist={artist}"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">曲库同步接口 (Catalog URL)</span>
              <input
                value={catalogURL}
                onChange={(e) => setCatalogURL(e.target.value)}
                placeholder="https://api.example.com/catalog"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1">
              <span className="text-[11px] text-white/50">榜单接口 (Charts URL)</span>
              <input
                value={chartsURL}
                onChange={(e) => setChartsURL(e.target.value)}
                placeholder="https://api.example.com/charts"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1 sm:col-span-2">
              <span className="text-[11px] text-white/50">歌单解析接口 (Import URL)</span>
              <input
                value={importURL}
                onChange={(e) => setImportURL(e.target.value)}
                placeholder="https://api.example.com/playlist?url={url}"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
            <label className="space-y-1 sm:col-span-2">
              <span className="text-[11px] text-white/50">防盗链 Referer 规则（每行：host_suffix=https://origin/）</span>
              <textarea
                value={refererText}
                onChange={(e) => setRefererText(e.target.value)}
                rows={3}
                placeholder="cdn.example.com=https://example.com/"
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 p-3 font-mono text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
              />
            </label>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <button
              type="submit"
              disabled={savingExt}
              className="flex items-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {savingExt ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              保存扩展配置
            </button>
            {extErr && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#FA2D48]" />
                {extErr}
              </div>
            )}
            {extMsg && (
              <div className="flex items-center gap-2 text-xs text-[#F5F5F7]/80">
                <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
                {extMsg}
              </div>
            )}
          </div>
        </form>
      </section>

      {/* Install JS plugin form */}
      <section className="space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex gap-1.5">
            <button
              type="button"
              onClick={() => setMode('code')}
              className={`flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs transition ${
                mode === 'code'
                  ? 'bg-white/[0.14] font-medium text-[#F5F5F7]'
                  : 'text-white/45 hover:bg-white/[0.06] hover:text-white/80'
              }`}
            >
              <Code2 className="h-3.5 w-3.5" />
              粘贴插件代码
            </button>
            <button
              type="button"
              onClick={() => setMode('url')}
              className={`flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs transition ${
                mode === 'url'
                  ? 'bg-white/[0.14] font-medium text-[#F5F5F7]'
                  : 'text-white/45 hover:bg-white/[0.06] hover:text-white/80'
              }`}
            >
              <Link2 className="h-3.5 w-3.5" />
              从 URL 导入
            </button>
          </div>

          {mode === 'code' && (
            <button
              type="button"
              onClick={() => setCode(DEMO_MUSICFREE_PLUGIN)}
              className="flex items-center gap-1.5 rounded-full bg-white/[0.08] px-3.5 py-1.5 text-xs text-white/80 transition hover:bg-white/[0.14]"
            >
              <Sparkles className="h-3.5 w-3.5 text-white/55" />
              加载示例插件
            </button>
          )}
        </div>

        <form onSubmit={handleInstall} className="space-y-4">
          {mode === 'code' ? (
            <textarea
              value={code}
              onChange={(e) => setCode(e.target.value)}
              rows={9}
              placeholder="粘贴 CommonJS 插件代码 (module.exports = { platform, search, getMediaSource, getLyric })..."
              className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 p-3.5 font-mono text-xs leading-relaxed text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
            />
          ) : (
            <input
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              placeholder="https://.../plugin.js"
              className="w-full rounded-xl border border-white/[0.08] bg-[#09090B]/70 px-3.5 py-2.5 text-xs text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
            />
          )}

          <div className="flex flex-wrap items-center justify-between gap-3">
            <button
              type="submit"
              disabled={installing || (mode === 'code' ? !code.trim() : !url.trim())}
              className="flex items-center gap-2 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {installing && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              校验并热加载插件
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

      {editPlugin && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
          onClick={(e) => {
            if (e.target === e.currentTarget && !savingEdit) setEditPlugin(null);
          }}
        >
          <div className="flex max-h-[90vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-white/[0.12] bg-[#111114] shadow-2xl">
            <div className="flex items-center justify-between border-b border-white/[0.08] px-5 py-3.5">
              <div className="min-w-0">
                <div className="truncate text-sm font-medium text-[#F5F5F7]">
                  编辑插件：{editPlugin.name}（{editPlugin.id}）
                </div>
                {editPlugin.file_path && (
                  <div className="truncate text-[11px] text-white/40">{editPlugin.file_path}</div>
                )}
              </div>
              <button
                type="button"
                onClick={() => !savingEdit && setEditPlugin(null)}
                className="rounded-lg p-1.5 text-white/50 transition hover:bg-white/[0.08] hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-5">
              <textarea
                value={editPlugin.code}
                onChange={(e) => setEditPlugin({ ...editPlugin, code: e.target.value })}
                rows={20}
                spellCheck={false}
                className="w-full rounded-xl border border-white/[0.08] bg-[#09090B] p-3.5 font-mono text-xs leading-relaxed text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              />
              {editErr && (
                <div className="mt-3 flex items-center gap-2 text-xs text-[#F5F5F7]/85">
                  <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#FA2D48]" />
                  {editErr}
                </div>
              )}
            </div>
            <div className="flex items-center justify-end gap-2 border-t border-white/[0.08] px-5 py-3.5">
              <button
                type="button"
                onClick={() => setEditPlugin(null)}
                disabled={savingEdit}
                className="rounded-full border border-white/[0.12] px-4 py-1.5 text-xs text-white/75 transition hover:bg-white/[0.08] disabled:opacity-40"
              >
                取消
              </button>
              <button
                type="button"
                onClick={() => void handleSavePluginEdit()}
                disabled={savingEdit || !editPlugin.code.trim()}
                className="flex items-center gap-1.5 rounded-full bg-white px-5 py-1.5 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
              >
                {savingEdit ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
                保存并热重载
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
