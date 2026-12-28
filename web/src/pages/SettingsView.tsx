import React, { useEffect, useRef, useState } from 'react';
import QRCode from 'qrcode';
import { BatteryCharging, HardDrive, Loader2, LogOut, Pause, Play, PlayCircle, QrCode, Radio, RefreshCw, Server, Shield, Smartphone, Trash2 } from 'lucide-react';
import { api, BiliAccount, BiliGuardStatus, CacheStats, coverUrl, formatBytes, HealthInfo, SubsonicConfig, YouTubeStatus } from '../api/client';

export const SettingsView: React.FC = () => {
  const [account, setAccount] = useState<BiliAccount | null>(null);
  const [health, setHealth] = useState<HealthInfo | null>(null);
  const [stats, setStats] = useState<CacheStats | null>(null);
  const [guard, setGuard] = useState<BiliGuardStatus | null>(null);
  const [subsonic, setSubsonic] = useState<SubsonicConfig>({ enabled: true, username: 'admin', password: 'xmusic' });
  const [subTestResult, setSubTestResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [hasBuiltinBili, setHasBuiltinBili] = useState(false);
  const [hasBuiltinYT, setHasBuiltinYT] = useState(false);
  const [hasMediaGuard, setHasMediaGuard] = useState(false);
  const [ytStatus, setYtStatus] = useState<YouTubeStatus | null>(null);
  const [ytProxyInput, setYtProxyInput] = useState('');
  const [ytCookiesInput, setYtCookiesInput] = useState('');
  const [ytSavingConfig, setYtSavingConfig] = useState(false);
  const [ytSavingCookies, setYtSavingCookies] = useState(false);
  const [ytClearingCookies, setYtClearingCookies] = useState(false);
  const [ytErr, setYtErr] = useState('');

  const [policy, setPolicy] = useState('cache_on_play');
  const [maxL2MB, setMaxL2MB] = useState(20480);
  const [maxPerHour, setMaxPerHour] = useState(30);
  const [dlLimitKBPS, setDlLimitKBPS] = useState(2048);
  const [savingCache, setSavingCache] = useState(false);
  const [savingTraffic, setSavingTraffic] = useState(false);

  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null);
  const [qrStatus, setQrStatus] = useState('');
  const [cookieInput, setCookieInput] = useState('');
  const [msg, setMsg] = useState('');
  const pollRef = useRef<number | null>(null);

  const loadAll = async () => {
    const [h, st, sub, ext] = await Promise.all([
      api.health(),
      api.cacheStats(),
      api.getSubsonicConfig(),
      api.extensionsStatus().catch(() => null),
    ]);
    const builtins = ext?.builtin_sources || [];
    const biliOn = builtins.includes('bilibili');
    const ytOn = builtins.includes('youtube');
    const guardOn = Boolean(ext?.has_media_guard);
    setHasBuiltinBili(biliOn);
    setHasBuiltinYT(ytOn);
    setHasMediaGuard(guardOn);
    setHealth(h);
    setStats(st);
    setSubsonic(sub);
    setPolicy(st.policy);
    setMaxL2MB(st.max_l2_mb);

    const [acc, gd, yt] = await Promise.all([
      biliOn ? api.biliAccount().catch(() => null) : Promise.resolve(null),
      guardOn ? api.biliGuard().catch(() => null) : Promise.resolve(null),
      ytOn ? api.youtubeStatus().catch(() => null) : Promise.resolve(null),
    ]);
    setAccount(acc);
    setGuard(gd);
    setYtStatus(yt);
    if (gd) {
      setMaxPerHour(gd.cache_max_per_hour);
      setDlLimitKBPS(gd.download_limit_kbps);
    }
    if (yt) {
      setYtProxyInput(yt.proxy_url || '');
    }
  };

  useEffect(() => {
    void loadAll();
    return () => {
      if (pollRef.current) window.clearInterval(pollRef.current);
    };
  }, []);

  const startQRLogin = async () => {
    if (pollRef.current) window.clearInterval(pollRef.current);
    setMsg('');
    setQrStatus('正在生成二维码...');
    const info = await api.biliQRGenerate();
    const dataUrl = await QRCode.toDataURL(info.url, { width: 220, margin: 1 });
    setQrDataUrl(dataUrl);
    setQrStatus('请使用哔哩哔哩 App 扫码登录');

    pollRef.current = window.setInterval(async () => {
      try {
        const res = await api.biliQRPoll(info.qrcode_key);
        setQrStatus(res.message);
        if (res.status === 'confirmed') {
          if (pollRef.current) window.clearInterval(pollRef.current);
          setQrDataUrl(null);
          setMsg('B 站扫码登录成功，已加密保存凭据');
          await loadAll();
        } else if (res.status === 'expired') {
          if (pollRef.current) window.clearInterval(pollRef.current);
        }
      } catch {
        // ignore transient error
      }
    }, 2000);
  };

  const saveCookie = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!cookieInput.trim()) return;
    await api.biliSaveCookie(cookieInput.trim());
    setCookieInput('');
    setMsg('Cookie 已加密保存');
    await loadAll();
  };

  const logout = async () => {
    await api.biliLogout();
    await loadAll();
  };

  const saveCacheConfig = async () => {
    setSavingCache(true);
    try {
      await api.updateCacheConfig(policy, Number(maxL2MB) || 20480);
      setMsg('缓存策略已更新');
      await loadAll();
    } finally {
      setSavingCache(false);
    }
  };

  const runEvict = async () => {
    const res = await api.cacheEvict();
    setMsg(`LRU 清理完成，释放 ${formatBytes(res.freed_bytes)}`);
    await loadAll();
  };

  const toggleCachePaused = async () => {
    if (!guard) return;
    const updated = await api.updateTrafficConfig({ cache_paused: !guard.cache_paused });
    setGuard(updated);
    setMsg(updated.cache_paused ? '已暂停后台缓存队列' : '已恢复后台缓存队列');
  };

  const saveTrafficConfig = async () => {
    setSavingTraffic(true);
    try {
      const updated = await api.updateTrafficConfig({
        cache_max_per_hour: Number(maxPerHour) || 30,
        download_limit_kbps: Math.max(0, Number(dlLimitKBPS) || 0),
      });
      setGuard(updated);
      setMsg('B 站流控参数已更新');
    } finally {
      setSavingTraffic(false);
    }
  };

  const resetGuard = async () => {
    const updated = await api.resetBiliGuard();
    setGuard(updated);
    setMsg('已手动解除风控熔断冷却');
  };

  const toggleYouTubeEnabled = async () => {
    if (!ytStatus || ytSavingConfig) return;
    setYtSavingConfig(true);
    setYtErr('');
    try {
      const updated = await api.updateYouTubeConfig({ enabled: !ytStatus.enabled });
      setYtStatus(updated);
      setMsg(updated.enabled ? '已启用 YouTube 音源' : '已禁用 YouTube 音源');
    } catch (err) {
      setYtErr(err instanceof Error ? err.message : '更新 YouTube 状态失败');
    } finally {
      setYtSavingConfig(false);
    }
  };

  const saveYouTubeProxy = async (e: React.FormEvent) => {
    e.preventDefault();
    if (ytSavingConfig) return;
    setYtSavingConfig(true);
    setYtErr('');
    try {
      const updated = await api.updateYouTubeConfig({ proxy_url: ytProxyInput.trim() });
      setYtStatus(updated);
      setYtProxyInput(updated.proxy_url || '');
      setMsg(updated.proxy_url ? 'YouTube 代理配置已保存' : '已切换为 YouTube 直连');
    } catch (err) {
      setYtErr(err instanceof Error ? err.message : '保存代理配置失败');
    } finally {
      setYtSavingConfig(false);
    }
  };

  const saveYouTubeCookies = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!ytCookiesInput.trim() || ytSavingCookies) return;
    setYtSavingCookies(true);
    setYtErr('');
    try {
      const updated = await api.youtubeSaveCookies(ytCookiesInput.trim());
      setYtStatus(updated);
      setYtCookiesInput('');
      setMsg('YouTube cookies.txt 已加密保存');
    } catch (err) {
      setYtErr(err instanceof Error ? err.message : '保存 Cookies 失败');
    } finally {
      setYtSavingCookies(false);
    }
  };

  const clearYouTubeCookies = async () => {
    if (ytClearingCookies) return;
    setYtClearingCookies(true);
    setYtErr('');
    try {
      const updated = await api.youtubeClearCookies();
      setYtStatus(updated);
      setMsg('已清除已保存的 YouTube Cookies');
    } catch (err) {
      setYtErr(err instanceof Error ? err.message : '清除 Cookies 失败');
    } finally {
      setYtClearingCookies(false);
    }
  };

  const saveSubsonic = async () => {
    const updated = await api.updateSubsonicConfig(subsonic);
    setSubsonic(updated);
    setMsg('OpenSubsonic 配置已保存');
  };

  const testSubsonicPing = async () => {
    setSubTestResult(null);
    const url = `/rest/ping.view?u=${encodeURIComponent(subsonic.username)}&p=${encodeURIComponent(subsonic.password)}&v=1.16.1&c=xmusic-ui&f=json`;
    const res = await fetch(url);
    const data = await res.json();
    const sr = data?.['subsonic-response'];
    if (sr?.status === 'ok') {
      setSubTestResult({
        ok: true,
        text: `连通成功 · OpenSubsonic ${sr.version} (${sr.type} ${sr.serverVersion})`,
      });
    } else {
      setSubTestResult({ ok: false, text: `失败：${sr?.error?.message || '未知错误'}` });
    }
  };

  const ratePct = guard?.cache_max_per_hour
    ? Math.min(100, ((guard.cache_jobs_last_hour || 0) / guard.cache_max_per_hour) * 100)
    : 0;

  return (
    <div className="space-y-6 pb-8">
      <header className="flex flex-wrap items-end justify-between gap-3 border-b border-white/[0.07] pb-5">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">设置</h1>
          <p className="mt-1 text-xs text-white/45">
            {hasBuiltinBili || hasBuiltinYT
              ? '账号认证、L2/L3 缓存策略、风控限速与第三方客户端接入'
              : 'L2/L3 缓存策略、运行状态与第三方客户端接入'}
          </p>
        </div>
        {msg && (
          <div className="flex items-center gap-2 rounded-full border border-white/[0.08] bg-white/[0.05] px-3.5 py-1.5 text-xs text-[#F5F5F7]">
            <span className="h-1.5 w-1.5 rounded-full bg-[#22C55E]" />
            {msg}
          </div>
        )}
      </header>

      <div className="grid gap-5 lg:grid-cols-2">
        {/* Built-in extension account card (shown only when compiled-in source is present) */}
        {hasBuiltinBili ? (
        <section className="flex min-w-0 flex-col justify-between space-y-5 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <h2 className="text-sm font-semibold text-[#F5F5F7]">B 站音源账号</h2>
              {account?.is_login && (
                <button
                  onClick={() => void logout()}
                  className="flex items-center gap-1 text-xs text-white/45 transition hover:text-[#FA2D48]"
                >
                  <LogOut className="h-3.5 w-3.5" />
                  退出登录
                </button>
              )}
            </div>

            {account?.is_login ? (
              <div className="flex items-center gap-3.5 rounded-xl border border-white/[0.07] bg-white/[0.03] p-3.5">
                <img
                  src={coverUrl(account.face)}
                  alt={account.username}
                  className="h-11 w-11 rounded-full object-cover ring-1 ring-white/[0.12]"
                />
                <div className="min-w-0">
                  <div className="flex items-center gap-2 text-sm font-medium text-[#F5F5F7]">
                    <span className="truncate">{account.username}</span>
                    <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-[#22C55E]" />
                  </div>
                  <div className="mt-0.5 text-xs text-white/45 tabular-nums">
                    UID {account.mid} · {account.vip_label || (account.vip_status ? '大会员' : '普通用户')}
                  </div>
                </div>
              </div>
            ) : (
              <p className="text-xs leading-relaxed text-white/45">
                当前为游客模式（最高 64K–128K）。登录后可解锁 192K / Hi-Res FLAC / 杜比全景声纯音频 DASH 流，并稳定访问个人收藏夹。
              </p>
            )}

            <div className="flex flex-wrap gap-2">
              <button
                onClick={() => void startQRLogin()}
                className="flex items-center gap-1.5 rounded-full bg-white px-4 py-2 text-xs font-medium text-black transition hover:bg-white/90"
              >
                <QrCode className="h-3.5 w-3.5" />
                扫码登录 B 站
              </button>
            </div>

            {qrDataUrl && (
              <div className="flex flex-col items-center gap-2.5 rounded-xl border border-white/[0.07] bg-[#09090B]/60 p-4">
                <img src={qrDataUrl} alt="Bilibili QR Code" className="h-44 w-44 rounded-lg bg-white p-2" />
                <div className="text-xs text-white/60">{qrStatus}</div>
              </div>
            )}
          </div>

          <form onSubmit={saveCookie} className="space-y-2 border-t border-white/[0.07] pt-4">
            <div className="text-[11px] text-white/40">备用：手动填入 SESSDATA（AES-256-GCM 加密存储）</div>
            <div className="flex gap-2">
              <input
                type="password"
                value={cookieInput}
                onChange={(e) => setCookieInput(e.target.value)}
                placeholder="粘贴 SESSDATA..."
                className="min-w-0 flex-1 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
              />
              <button
                type="submit"
                className="rounded-xl bg-white/[0.08] px-4 py-2 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14]"
              >
                保存
              </button>
            </div>
          </form>
        </section>
        ) : (
        <section className="flex min-w-0 flex-col justify-between space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
          <div className="space-y-2.5">
            <div className="flex items-center gap-2">
              <Shield className="h-4 w-4 text-white/55" />
              <h2 className="text-sm font-semibold text-[#F5F5F7]">音源与插件配置</h2>
            </div>
            <p className="text-xs leading-relaxed text-white/50">
              当前为纯核心运行模式，未编译内置第三方平台适配代码。所有音源插件、通用 yt-dlp 提取器、域名代理与加密 Cookies 均在左侧「音源与扩展配置」页面统一管理并支持在线编辑热重载。
            </p>
          </div>
          <div className="rounded-xl border border-dashed border-white/[0.1] bg-white/[0.02] px-3.5 py-2.5 text-[11px] leading-relaxed text-white/45">
            提示：如需配置 yt-dlp 站点的 Cookies（例如解锁人机校验或年龄限制），请前往「音源与扩展配置 → 通用提取器音源（yt-dlp）」添加允许域名并加密保存，相关 JS 插件会自动继承该凭据。
          </div>
        </section>
        )}

        {/* Cache & System Settings */}
        <section className="min-w-0 space-y-5 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5">
          <div className="flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-white/55" />
            <h2 className="text-sm font-semibold text-[#F5F5F7]">缓存与播放策略</h2>
          </div>

          <div className="grid grid-cols-3 divide-x divide-white/[0.07] border-y border-white/[0.07] py-3">
            <div className="pr-3">
              <div className="text-[11px] text-white/40">已缓存占用</div>
              <div className="mt-1 text-sm font-semibold text-[#F5F5F7] tabular-nums">
                {formatBytes(stats?.total_bytes || 0)}
              </div>
            </div>
            <div className="px-3">
              <div className="text-[11px] text-white/40">切片 / 整源</div>
              <div className="mt-1 text-sm font-semibold text-[#F5F5F7] tabular-nums">
                {stats?.slice_count || 0} / {stats?.asset_count || 0}
              </div>
            </div>
            <div className="pl-3">
              <div className="text-[11px] text-white/40">队列任务</div>
              <div className="mt-1 text-sm font-semibold text-[#F5F5F7] tabular-nums">
                {(stats?.queued_jobs || 0) + (stats?.running_jobs || 0)}
              </div>
            </div>
          </div>

          <div className="space-y-3">
            <div>
              <label className="text-[11px] text-white/45">默认播放缓存模式</label>
              <select
                value={policy}
                onChange={(e) => setPolicy(e.target.value)}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-[#141417] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              >
                <option value="cache_on_play">cache_on_play — 缓存优先，未命中边播边存（推荐）</option>
                <option value="cache_pinned_only">cache_pinned_only — 仅缓存收藏/固定歌曲，其余直连</option>
                <option value="direct_only">direct_only — 纯代理回源，不落盘</option>
              </select>
            </div>
            <div>
              <label className="text-[11px] text-white/45">L2 SSD 缓存配额上限（MB）</label>
              <input
                type="number"
                min={100}
                value={maxL2MB}
                onChange={(e) => setMaxL2MB(Number(e.target.value))}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] tabular-nums focus:border-white/25 focus:outline-none"
              />
            </div>
            <div className="flex flex-wrap gap-2 pt-1">
              <button
                disabled={savingCache}
                onClick={() => void saveCacheConfig()}
                className="flex items-center gap-1.5 rounded-full bg-white px-4 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
              >
                {savingCache && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                保存策略
              </button>
              <button
                onClick={() => void runEvict()}
                className="flex items-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-2 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14]"
              >
                <Trash2 className="h-3.5 w-3.5 text-white/55" />
                LRU 清理
              </button>
            </div>
          </div>

          {health && (
            <div className="space-y-1 border-t border-white/[0.07] pt-4 text-[11px] text-white/45">
              <div className="flex items-center gap-1.5 text-xs font-medium text-white/75">
                <Server className="h-3.5 w-3.5 text-white/50" />
                运行状态
              </div>
              <div>
                版本 {health.version} · {health.go_version}
              </div>
              <div className="min-w-0 break-all">
                数据库 {health.db_driver} · {health.db_path}
              </div>
              <div className="flex items-center gap-1.5">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    health.ffmpeg_available ? 'bg-[#22C55E]' : 'bg-[#EAB308]'
                  }`}
                />
                ffmpeg：{health.ffmpeg_available ? '已就绪（无损切片 & EBU R128）' : '未检测到'}
              </div>
            </div>
          )}
        </section>

        {/* Built-in Traffic Control (only when media guard extension is compiled in) */}
        {hasMediaGuard && (
        <section className="min-w-0 space-y-5 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5 lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <Shield className="h-4 w-4 text-white/55" />
              <h2 className="text-sm font-semibold text-[#F5F5F7]">B 站流控与防风控保护</h2>
              <span className="flex items-center gap-1.5 text-[11px] text-white/50 tabular-nums">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    guard?.circuit_open ? 'bg-[#FA2D48]' : 'bg-[#22C55E]'
                  }`}
                />
                {guard?.circuit_open
                  ? `熔断冷却中 · 剩余 ${guard.remaining_sec}s`
                  : '正常运行 · 低负载限速'}
              </span>
            </div>

            <div className="flex gap-2">
              {guard?.circuit_open && (
                <button
                  onClick={() => void resetGuard()}
                  className="flex items-center gap-1.5 rounded-full bg-white px-3.5 py-1.5 text-xs font-medium text-black transition hover:bg-white/90"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  解除熔断
                </button>
              )}
              <button
                onClick={() => void toggleCachePaused()}
                className="flex items-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14]"
              >
                {guard?.cache_paused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
                {guard?.cache_paused ? '恢复后台缓存' : '暂停后台缓存'}
              </button>
            </div>
          </div>

          <div className="grid grid-cols-2 divide-white/[0.07] border-y border-white/[0.07] py-3.5 sm:grid-cols-4 sm:divide-x">
            <div className="pr-4">
              <div className="text-[11px] text-white/40">近 1 小时 API 请求</div>
              <div className="mt-1 text-lg font-semibold text-[#F5F5F7] tabular-nums">
                {guard?.requests_last_hour ?? 0}
              </div>
            </div>
            <div className="sm:px-4">
              <div className="text-[11px] text-white/40">近 1 小时后台缓存</div>
              <div className="mt-1 text-lg font-semibold text-[#F5F5F7] tabular-nums">
                {guard?.cache_jobs_last_hour ?? 0}
                <span className="text-xs font-normal text-white/35">
                  {' '}
                  / {guard?.cache_max_per_hour ?? 30}
                </span>
              </div>
            </div>
            <div className="mt-3 pr-4 sm:mt-0 sm:px-4">
              <div className="text-[11px] text-white/40">最大并发请求</div>
              <div className="mt-1 text-lg font-semibold text-[#F5F5F7] tabular-nums">
                {guard?.max_concurrency ?? 2}
              </div>
            </div>
            <div className="mt-3 sm:mt-0 sm:pl-4">
              <div className="text-[11px] text-white/40">CDN 下载限速</div>
              <div className="mt-1 text-lg font-semibold text-[#F5F5F7] tabular-nums">
                {guard?.download_limit_kbps ? `${guard.download_limit_kbps} KB/s` : '不限速'}
              </div>
            </div>
          </div>

          <div className="space-y-1.5">
            <div className="flex justify-between text-[11px] text-white/40 tabular-nums">
              <span>小时缓存配额占用</span>
              <span>{Math.round(ratePct)}%</span>
            </div>
            <div className="h-1 w-full overflow-hidden rounded-full bg-white/[0.07]">
              <div
                className={`h-full rounded-full transition-all ${
                  ratePct >= 90 ? 'bg-[#FA2D48]' : 'bg-white/75'
                }`}
                style={{ width: `${ratePct}%` }}
              />
            </div>
          </div>

          <div className="grid items-end gap-3 sm:grid-cols-3">
            <div>
              <label className="text-[11px] text-white/45">每小时后台缓存上限（首）</label>
              <input
                type="number"
                min={1}
                value={maxPerHour}
                onChange={(e) => setMaxPerHour(Number(e.target.value))}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] tabular-nums focus:border-white/25 focus:outline-none"
              />
            </div>
            <div>
              <label className="text-[11px] text-white/45">CDN 下载限速（KB/s，0 为不限）</label>
              <input
                type="number"
                min={0}
                value={dlLimitKBPS}
                onChange={(e) => setDlLimitKBPS(Number(e.target.value))}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] tabular-nums focus:border-white/25 focus:outline-none"
              />
            </div>
            <button
              disabled={savingTraffic}
              onClick={() => void saveTrafficConfig()}
              className="flex h-[34px] items-center justify-center gap-1.5 rounded-full bg-white px-5 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
            >
              {savingTraffic && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              保存流控参数
            </button>
          </div>

          <p className="text-[11px] leading-relaxed text-white/35">
            分级限速（搜索 0.5/s · 评论 0.4/s · 元数据 1.0/s · 随机抖动）、fav/season 零 N+1 懒加载与三段式时间轴按需请求。命中 HTTP 412/429/403 或 -412/-352/-799/-509 自动指数退避熔断（5m → 15m → 30m → 60m），期间本地缓存播放不受影响。
          </p>
        </section>
        )}

        {/* Built-in YouTube Source Configuration (only when compiled in; otherwise managed in PluginsView) */}
        {hasBuiltinYT && (
        <section className="min-w-0 space-y-5 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5 backdrop-blur-2xl lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 flex-wrap items-center gap-2.5">
              <PlayCircle className="h-4 w-4 shrink-0 text-white/60" />
              <h2 className="text-sm font-semibold text-[#F5F5F7]">YouTube 音源</h2>
              <span className="flex items-center gap-1.5 text-[11px] text-white/50">
                <span
                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                    !ytStatus
                      ? 'bg-white/25'
                      : !ytStatus.enabled
                        ? 'bg-white/25'
                        : ytStatus.ytdlp_available && ytStatus.js_runtime
                          ? 'bg-[#22C55E]'
                          : ytStatus.ytdlp_available
                            ? 'bg-amber-400'
                            : 'bg-[#FA2D48]'
                  }`}
                />
                {!ytStatus
                  ? '状态检测中...'
                  : !ytStatus.enabled
                    ? '已禁用'
                    : ytStatus.ytdlp_available && ytStatus.js_runtime
                      ? '运行就绪'
                      : ytStatus.ytdlp_available
                        ? '缺少 JS 运行时'
                        : '未安装 yt-dlp'}
              </span>
            </div>

            <button
              type="button"
              role="switch"
              aria-checked={Boolean(ytStatus?.enabled)}
              aria-label={ytStatus?.enabled ? '禁用 YouTube 音源' : '启用 YouTube 音源'}
              disabled={!ytStatus || ytSavingConfig}
              onClick={() => void toggleYouTubeEnabled()}
              className="flex min-h-[44px] items-center gap-2.5 text-xs text-white/75 transition hover:text-[#F5F5F7] disabled:opacity-45 sm:min-h-[34px]"
            >
              <span>{ytStatus?.enabled ? '已启用' : '已关闭'}</span>
              <span
                className={`relative inline-flex h-6 w-11 shrink-0 items-center rounded-full border border-white/[0.1] p-0.5 transition ${
                  ytStatus?.enabled ? 'bg-[#FA2D48]' : 'bg-white/[0.08]'
                }`}
              >
                <span
                  className={`h-4.5 w-4.5 rounded-full bg-white shadow transition-transform ${
                    ytStatus?.enabled ? 'translate-x-5' : 'translate-x-0'
                  }`}
                />
              </span>
            </button>
          </div>

          <div className="grid grid-cols-2 divide-white/[0.07] border-y border-white/[0.07] py-3.5 sm:grid-cols-4 sm:divide-x">
            <div className="min-w-0 pr-4">
              <div className="text-[11px] text-white/40">yt-dlp</div>
              <div className="mt-1 flex items-center gap-1.5 text-sm font-semibold text-[#F5F5F7]">
                <span
                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                    ytStatus?.ytdlp_available ? 'bg-[#22C55E]' : 'bg-[#FA2D48]'
                  }`}
                />
                <span className="truncate">{ytStatus?.ytdlp_available ? '已就绪' : '未检测到'}</span>
              </div>
              {ytStatus?.ytdlp_path && (
                <div className="mt-0.5 truncate font-mono text-[10px] text-white/35" title={ytStatus.ytdlp_path}>
                  {ytStatus.ytdlp_path}
                </div>
              )}
            </div>

            <div className="min-w-0 sm:px-4">
              <div className="text-[11px] text-white/40">JS 运行时</div>
              <div className="mt-1 flex items-center gap-1.5 text-sm font-semibold text-[#F5F5F7]">
                <span
                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                    ytStatus?.js_runtime ? 'bg-[#22C55E]' : 'bg-amber-400'
                  }`}
                />
                <span className="truncate">{ytStatus?.js_runtime || '缺失'}</span>
              </div>
              <div className="mt-0.5 truncate text-[10px] text-white/35">
                {ytStatus?.js_runtime ? '支持挑战签名解析' : '建议安装 deno 或 node'}
              </div>
            </div>

            <div className="mt-3 min-w-0 pr-4 sm:mt-0 sm:px-4">
              <div className="text-[11px] text-white/40">Cookie 凭据</div>
              <div className="mt-1 flex items-center gap-1.5 text-sm font-semibold text-[#F5F5F7]">
                <span
                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                    ytStatus?.has_cookies ? 'bg-[#22C55E]' : 'bg-white/25'
                  }`}
                />
                <span className="truncate">{ytStatus?.has_cookies ? '已加密保存' : '未配置'}</span>
              </div>
            </div>

            <div className="mt-3 min-w-0 sm:mt-0 sm:pl-4">
              <div className="text-[11px] text-white/40">出口网络</div>
              <div className="mt-1 truncate text-sm font-semibold text-[#F5F5F7]">
                {ytStatus?.proxy_url ? '自定义代理' : '直连'}
              </div>
              {ytStatus?.proxy_url && (
                <div className="mt-0.5 truncate font-mono text-[10px] text-white/35" title={ytStatus.proxy_url}>
                  {ytStatus.proxy_url}
                </div>
              )}
            </div>
          </div>

          {ytErr && (
            <div className="break-words rounded-xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.08] px-3.5 py-2 text-xs text-[#FF8A9A]">
              {ytErr}
            </div>
          )}

          <form onSubmit={saveYouTubeProxy} className="space-y-2">
            <label className="block text-[11px] text-white/45">
              HTTP / SOCKS5 代理地址（可选，留空直连）
            </label>
            <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
              <input
                type="text"
                value={ytProxyInput}
                onChange={(e) => setYtProxyInput(e.target.value)}
                placeholder="例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
                className="min-h-[44px] min-w-0 flex-1 rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none sm:min-h-0"
              />
              <button
                type="submit"
                disabled={ytSavingConfig}
                className="flex min-h-[44px] shrink-0 items-center justify-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40 sm:min-h-[34px]"
              >
                {ytSavingConfig && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                保存代理
              </button>
            </div>
          </form>

          <form onSubmit={saveYouTubeCookies} className="space-y-2.5 border-t border-white/[0.07] pt-4">
            <div className="space-y-0.5">
              <label className="block text-[11px] text-white/45">
                Netscape cookies.txt（可选 · 服务端 AES-256-GCM 加密存储）
              </label>
              <p className="text-[11px] leading-relaxed text-white/35">
                用于解锁年龄限制或触发人机校验（LOGIN_REQUIRED）的视频；服务端仅在调用 yt-dlp 时写入 0600 临时文件并在完成后立即销毁。
              </p>
            </div>
            <textarea
              value={ytCookiesInput}
              onChange={(e) => setYtCookiesInput(e.target.value)}
              rows={4}
              placeholder={'# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t...'}
              className="w-full min-w-0 rounded-xl border border-white/[0.08] bg-[#09090B]/60 p-3 font-mono text-xs leading-relaxed text-[#F5F5F7] placeholder:text-white/25 focus:border-white/25 focus:outline-none"
            />
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="submit"
                disabled={ytSavingCookies || !ytCookiesInput.trim()}
                className="flex min-h-[44px] items-center justify-center gap-1.5 rounded-full bg-white/[0.08] px-4 py-2 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14] disabled:opacity-40 sm:min-h-[34px]"
              >
                {ytSavingCookies && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                加密保存 Cookies
              </button>
              {ytStatus?.has_cookies && (
                <button
                  type="button"
                  disabled={ytClearingCookies}
                  onClick={() => void clearYouTubeCookies()}
                  className="flex min-h-[44px] items-center justify-center gap-1.5 rounded-full border border-white/[0.08] bg-transparent px-4 py-2 text-xs text-white/60 transition hover:bg-white/[0.06] hover:text-[#FA2D48] disabled:opacity-40 sm:min-h-[34px]"
                >
                  {ytClearingCookies ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Trash2 className="h-3.5 w-3.5" />
                  )}
                  清除 Cookies
                </button>
              )}
            </div>
          </form>
        </section>
        )}

        {/* OpenSubsonic */}
        <section className="min-w-0 space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5 lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Radio className="h-4 w-4 text-white/55" />
              <h2 className="text-sm font-semibold text-[#F5F5F7]">OpenSubsonic 第三方客户端接入</h2>
            </div>
            <div className="text-[11px] text-white/35">
              音流 · Symfonium · Feishin · Amperfy · CarPlay
            </div>
          </div>

          <div className="grid items-end gap-3 sm:grid-cols-4">
            <div className="sm:col-span-2">
              <label className="text-[11px] text-white/45">服务端地址（填入客户端）</label>
              <input
                readOnly
                value={typeof window !== 'undefined' ? window.location.origin : ''}
                className="mt-1.5 w-full rounded-xl border border-white/[0.07] bg-[#09090B]/60 px-3 py-2 font-mono text-xs text-white/75"
              />
            </div>
            <div>
              <label className="text-[11px] text-white/45">用户名</label>
              <input
                value={subsonic.username}
                onChange={(e) => setSubsonic({ ...subsonic, username: e.target.value })}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              />
            </div>
            <div>
              <label className="text-[11px] text-white/45">密码</label>
              <input
                value={subsonic.password}
                onChange={(e) => setSubsonic({ ...subsonic, password: e.target.value })}
                className="mt-1.5 w-full rounded-xl border border-white/[0.08] bg-white/[0.04] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
              />
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2.5">
            <button
              onClick={() => void saveSubsonic()}
              className="rounded-full bg-white px-5 py-1.5 text-xs font-medium text-black transition hover:bg-white/90"
            >
              保存凭据
            </button>
            <button
              onClick={() => void testSubsonicPing()}
              className="rounded-full bg-white/[0.08] px-4 py-1.5 text-xs text-[#F5F5F7] transition hover:bg-white/[0.14]"
            >
              测试连通性 (ping.view)
            </button>
            {subTestResult && (
              <span className="flex items-center gap-1.5 text-xs text-white/75">
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    subTestResult.ok ? 'bg-[#22C55E]' : 'bg-[#FA2D48]'
                  }`}
                />
                {subTestResult.text}
              </span>
            )}
          </div>
        </section>

        {/* Mobile PWA & Background Keep-Alive Guide */}
        <section className="min-w-0 space-y-4 rounded-2xl border border-white/[0.07] bg-white/[0.03] p-5 lg:col-span-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Smartphone className="h-4 w-4 text-white/55" />
              <h2 className="text-sm font-semibold text-[#F5F5F7]">移动端 PWA 与后台保活建议</h2>
            </div>
            <span className="text-[11px] text-white/35">Android · Chrome · 锁屏播控</span>
          </div>

          <div className="grid gap-4 border-t border-white/[0.07] pt-4 md:grid-cols-2">
            <div className="space-y-1.5">
              <div className="text-xs font-medium text-[#F5F5F7]">安装为桌面应用</div>
              <p className="text-xs leading-relaxed text-white/50">
                在 Chrome 菜单中选择「<span className="text-white/80">安装应用 / 添加到主屏幕</span>」即可获得原生锁屏 Banner、通知栏播控与蓝牙耳机切歌。
              </p>
            </div>
            <div className="space-y-1.5">
              <div className="flex items-center gap-1.5 text-xs font-medium text-[#F5F5F7]">
                <BatteryCharging className="h-3.5 w-3.5 text-white/55" />
                息屏后台保活
              </div>
              <p className="text-xs leading-relaxed text-white/50">
                若安卓手机息屏后仍偶发停止，建议在系统设置中将 Chrome / XMusic 的{' '}
                <strong className="font-medium text-[#F5F5F7]">电池优化设为「无限制 / 允许完全后台行为」</strong>
                （ColorOS / HyperOS / OriginOS 对后台浏览器标签较严格），并允许通知权限以保持前台媒体服务常驻。
              </p>
            </div>
          </div>
        </section>
      </div>
    </div>
  );
};
