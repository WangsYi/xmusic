import React, { useEffect, useState } from 'react';
import {
  BatteryCharging,
  CheckCircle2,
  Download,
  Loader2,
  LogOut,
  PlayCircle,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Sparkles,
  User,
  UserCheck,
  UserPlus,
} from 'lucide-react';
import { AndroidReleaseInfo, api } from '../api/client';
import {
  getNativeBridge,
  getNativeInfo,
  subscribeNativeAudioEvents,
} from '../audio/nativeBridge';
import { useAuth } from '../store/authStore';
import { getAutoPlayOnOpen, setAutoPlayOnOpen } from '../store/playerStore';

interface AccountViewProps {
  onOpenAdmin?: () => void;
}

export const AccountView: React.FC<AccountViewProps> = ({ onOpenAdmin }) => {
  const { user, isAdmin, isGuest, loading, login, register, logout } = useAuth();
  const [authTab, setAuthTab] = useState<'register' | 'login'>('register');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [mergeGuest, setMergeGuest] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [autoPlayOnOpen, setAutoPlayOnOpenState] = useState<boolean>(() => getAutoPlayOnOpen());
  const [androidRelease, setAndroidRelease] = useState<AndroidReleaseInfo | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updateProgress, setUpdateProgress] = useState<{
    status: 'downloading' | 'verifying' | 'installing' | 'permission_needed' | 'error';
    percent: number;
    message?: string;
  } | null>(null);
  const nativeInfo = getNativeInfo();
  const nativeBridge = getNativeBridge();

  useEffect(() => {
    let cancelled = false;
    void api
      .getAppVersion()
      .then((res) => {
        if (!cancelled) setAndroidRelease(res.android || null);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!nativeInfo) return;
    return subscribeNativeAudioEvents((ev) => {
      if (ev.type === 'updateProgress') {
        setUpdateProgress({
          status: ev.status,
          percent: Math.max(0, Math.min(100, Number(ev.percent || 0))),
          message: ev.message,
        });
        if (ev.status === 'error') {
          setError(ev.message || '下载更新失败');
        } else if (ev.status === 'permission_needed') {
          setNotice(ev.message || '请允许「安装未知应用」权限以完成更新');
        } else if (ev.status === 'installing') {
          setNotice('校验完成，正在调起系统安装器…');
        }
      }
    });
  }, [Boolean(nativeInfo)]);

  const triggerShellUpdate = (latest: AndroidReleaseInfo) => {
    if (!nativeBridge) return;
    setError('');
    setNotice(`正在下载新版客户端 v${latest.version_name || ''}…`);
    const absUrl = new URL(
      latest.download_url || '/app/xmusic-latest.apk',
      window.location.origin,
    ).href;
    if (typeof nativeBridge.downloadAndInstallApkWithHash === 'function') {
      nativeBridge.downloadAndInstallApkWithHash(absUrl, latest.sha256 || '');
    } else {
      nativeBridge.downloadAndInstallApk(absUrl);
    }
  };

  const hasShellUpdate = Boolean(
    androidRelease?.available &&
      nativeInfo &&
      (androidRelease.version_code || 0) > nativeInfo.versionCode,
  );

  const handleCheckShellUpdate = async () => {
    setCheckingUpdate(true);
    setError('');
    try {
      const res = await api.getAppVersion();
      setAndroidRelease(res.android || null);
      const latest = res.android;
      if (latest?.available && nativeInfo && (latest.version_code || 0) > nativeInfo.versionCode) {
        triggerShellUpdate(latest);
      } else {
        setNotice(`当前原生壳已是最新版本（v${nativeInfo?.versionName || '1.0.0'}）`);
      }
    } catch {
      setError('检查更新失败，请稍后重试');
    } finally {
      setCheckingUpdate(false);
    }
  };

  const formatBytes = (bytes?: number) => {
    if (!bytes || bytes <= 0) return '';
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setNotice('');
    const u = username.trim();
    if (u.length < 3 || u.length > 32 || !/^[a-zA-Z0-9_.-]+$/.test(u)) {
      setError('用户名需为 3–32 位字母、数字、下划线、点或短横线');
      return;
    }
    if (password.length < 6) {
      setError('密码长度至少 6 位');
      return;
    }
    setSubmitting(true);
    try {
      if (authTab === 'register') {
        const next = await register(u, password);
        setNotice(`账号「${next.username}」注册成功，当前游客收藏与歌单已完整保留`);
      } else {
        const next = await login(u, password, mergeGuest);
        setNotice(`欢迎回来，${next.username}`);
      }
      setUsername('');
      setPassword('');
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失败，请稍后重试');
    } finally {
      setSubmitting(false);
    }
  };

  const handleLogout = async () => {
    setError('');
    setNotice('');
    setLoggingOut(true);
    try {
      await logout();
      setNotice('已退出登录，当前已切换为新的游客身份');
    } catch (err) {
      setError(err instanceof Error ? err.message : '退出失败');
    } finally {
      setLoggingOut(false);
    }
  };

  if (loading && !user) {
    return (
      <div className="mx-auto max-w-2xl space-y-6 pb-8" aria-busy="true" aria-label="加载账号信息">
        <div className="space-y-2">
          <div className="h-9 w-36 animate-pulse rounded bg-white/[0.08]" />
          <div className="h-4 w-56 animate-pulse rounded bg-white/[0.05]" />
        </div>
        <div className="h-52 animate-pulse rounded-2xl border border-white/[0.08] bg-white/[0.04]" />
        <div className="h-40 animate-pulse rounded-2xl border border-white/[0.08] bg-white/[0.04]" />
      </div>
    );
  }

  return (
    <div className="mx-auto w-full max-w-2xl space-y-4 pb-8 sm:space-y-5">
      <header className="flex h-10 items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-2.5">
          <h1 className="text-[22px] font-semibold tracking-tight text-[#F5F5F7] sm:text-3xl">
            我的
          </h1>
          <span className="truncate rounded-full border border-white/[0.08] bg-white/[0.05] px-2.5 py-0.5 text-[11px] text-white/55">
            {isGuest || !user ? '游客模式' : isAdmin ? `管理员 · ${user.username}` : user.username}
          </span>
        </div>
        {nativeInfo && (
          <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1 text-[11px] font-medium text-emerald-300">
            <CheckCircle2 className="h-3 w-3" />
            v{nativeInfo.versionName}
          </span>
        )}
      </header>

      {notice && (
        <div className="rounded-xl border border-white/[0.1] bg-[#16161B]/95 px-4 py-2.5 text-[13px] text-[#F5F5F7]">
          {notice}
        </div>
      )}

      {error && (
        <div className="rounded-xl border border-[#FA2D48]/35 bg-[#FA2D48]/12 px-4 py-2.5 text-[13px] text-[#F5F5F7]">
          {error}
        </div>
      )}

      {isGuest || !user ? (
        <section className="min-w-0 space-y-5 rounded-2xl border border-white/[0.08] bg-[#141417]/92 p-5 sm:p-6">
          {/* Guest identity badge */}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-3.5">
              <div className="flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl border border-white/[0.1] bg-white/[0.07] text-white/80">
                <User className="h-5 w-5" />
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-[16px] font-semibold text-[#F5F5F7]">
                    {user?.username || '游客用户'}
                  </span>
                  <span className="inline-flex shrink-0 items-center rounded-full border border-white/[0.12] bg-white/[0.06] px-2.5 py-0.5 text-[11px] font-medium text-white/75">
                    游客身份
                  </span>
                </div>
                <p className="mt-0.5 text-[12px] text-white/50">
                  游客身份 · 收藏与歌单已自动保存
                </p>
              </div>
            </div>
          </div>

          {/* Toggle Register / Login */}
          <div className="grid grid-cols-2 gap-1 rounded-xl border border-white/[0.07] bg-white/[0.04] p-1">
            <button
              type="button"
              onClick={() => {
                setAuthTab('register');
                setError('');
              }}
              className={`flex min-h-[40px] items-center justify-center gap-1.5 rounded-lg text-[13px] font-medium transition ${
                authTab === 'register'
                  ? 'bg-white text-black shadow-sm'
                  : 'text-white/60 hover:bg-white/[0.06] hover:text-white'
              }`}
            >
              <UserPlus className="h-3.5 w-3.5" />
              注册账号
            </button>
            <button
              type="button"
              onClick={() => {
                setAuthTab('login');
                setError('');
              }}
              className={`flex min-h-[40px] items-center justify-center gap-1.5 rounded-lg text-[13px] font-medium transition ${
                authTab === 'login'
                  ? 'bg-white text-black shadow-sm'
                  : 'text-white/60 hover:bg-white/[0.06] hover:text-white'
              }`}
            >
              <UserCheck className="h-3.5 w-3.5" />
              登录已有账号
            </button>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="flex items-start gap-2 rounded-xl border border-white/[0.06] bg-white/[0.03] px-3.5 py-2.5 text-[12px] leading-relaxed text-white/60">
              <Sparkles className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[#FA2D48]" />
              <span>
                {authTab === 'register'
                  ? '注册账号后将自动继承当前所有收藏、歌单与听歌记录，可在手机与电脑间无缝同步。'
                  : '登录已有账号后可跨设备继续收听你的专属曲库与歌单。'}
              </span>
            </div>

            <div className="space-y-3">
              <div>
                <label className="mb-1.5 block text-[12px] font-medium text-white/65">
                  用户名
                </label>
                <input
                  type="text"
                  autoComplete="username"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder="3–32 位字母、数字、_ . -"
                  className="min-h-[44px] w-full rounded-xl border border-white/[0.1] bg-white/[0.05] px-3.5 text-[14px] text-[#F5F5F7] placeholder:text-white/30 focus:border-white/30 focus:outline-none"
                />
              </div>

              <div>
                <label className="mb-1.5 block text-[12px] font-medium text-white/65">
                  密码
                </label>
                <input
                  type="password"
                  autoComplete={authTab === 'register' ? 'new-password' : 'current-password'}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={authTab === 'register' ? '至少 6 位密码' : '输入账号密码'}
                  className="min-h-[44px] w-full rounded-xl border border-white/[0.1] bg-white/[0.05] px-3.5 text-[14px] text-[#F5F5F7] placeholder:text-white/30 focus:border-white/30 focus:outline-none"
                />
              </div>
            </div>

            {authTab === 'login' && (
              <label className="flex cursor-pointer select-none items-center gap-2 text-[12px] text-white/65 hover:text-white/85">
                <input
                  type="checkbox"
                  checked={mergeGuest}
                  onChange={(e) => setMergeGuest(e.target.checked)}
                  className="rounded accent-[#FA2D48]"
                />
                登录时合并当前游客收藏、歌单与听歌记录
              </label>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="flex min-h-[44px] w-full items-center justify-center gap-2 rounded-full bg-white px-5 text-[14px] font-semibold text-black transition hover:bg-white/90 disabled:opacity-50"
            >
              {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
              {authTab === 'register' ? '注册并继承数据' : '登录账号'}
            </button>
          </form>
        </section>
      ) : (
        <section className="min-w-0 space-y-5 rounded-2xl border border-white/[0.08] bg-[#141417]/92 p-5 sm:p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="flex min-w-0 items-center gap-3.5">
              <div
                className={`flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl border ${
                  isAdmin
                    ? 'border-[#FA2D48]/35 bg-[#FA2D48]/15 text-[#FA2D48]'
                    : 'border-white/[0.12] bg-white/[0.08] text-white/85'
                }`}
              >
                {isAdmin ? <ShieldCheck className="h-5 w-5" /> : <UserCheck className="h-5 w-5" />}
              </div>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-[18px] font-semibold text-[#F5F5F7]">
                    {user.username}
                  </span>
                  <span
                    className={`inline-flex shrink-0 items-center rounded-full px-2.5 py-0.5 text-[11px] font-medium ${
                      isAdmin
                        ? 'border border-[#FA2D48]/35 bg-[#FA2D48]/15 text-[#FA2D48]'
                        : 'border border-white/[0.12] bg-white/[0.06] text-white/75'
                    }`}
                  >
                    {isAdmin ? '管理员' : '普通用户'}
                  </span>
                </div>
                <p className="mt-0.5 truncate text-[12px] text-white/45">
                  已登录 · 收藏、红心与歌单已在服务端持久化同步
                </p>
              </div>
            </div>
          </div>

          <div className="flex flex-col gap-2.5 border-t border-white/[0.07] pt-4 sm:flex-row">
            {isAdmin && onOpenAdmin && (
              <button
                type="button"
                onClick={onOpenAdmin}
                className="flex min-h-[44px] flex-1 items-center justify-center gap-2 rounded-full bg-white px-5 text-[13.5px] font-semibold text-black transition hover:bg-white/90"
              >
                <ShieldCheck className="h-4 w-4" />
                进入管理后台
              </button>
            )}
            <button
              type="button"
              disabled={loggingOut}
              onClick={() => void handleLogout()}
              className={`flex min-h-[44px] items-center justify-center gap-2 rounded-full border border-white/[0.12] bg-white/[0.06] px-5 text-[13.5px] font-medium text-white/85 transition hover:bg-white/[0.12] hover:text-[#FA2D48] disabled:opacity-50 ${
                isAdmin && onOpenAdmin ? 'sm:w-auto' : 'w-full'
              }`}
            >
              {loggingOut ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <LogOut className="h-4 w-4" />
              )}
              退出登录
            </button>
          </div>
          <p className="text-[11.5px] text-white/40">
            退出登录后将自动切换为一个新的游客会话，原账号的收藏与歌单不受影响，随时可重新登录。
          </p>
        </section>
      )}

      {/* Personal Playback Preferences */}
      <section className="min-w-0 space-y-3.5 rounded-2xl border border-white/[0.08] bg-[#141417]/92 p-5 sm:p-6">
        <div className="flex items-center gap-2.5">
          <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-white/[0.07] text-white/80">
            <PlayCircle className="h-4 w-4" />
          </div>
          <h2 className="text-[15px] font-semibold text-[#F5F5F7]">播放偏好设置</h2>
        </div>

        <div className="flex items-center justify-between gap-4 rounded-xl border border-white/[0.06] bg-white/[0.03] px-4 py-3">
          <div className="min-w-0">
            <div className="text-[13.5px] font-medium text-[#F5F5F7]">打开 App 自动播放</div>
            <p className="mt-0.5 text-[11.5px] leading-relaxed text-white/50">
              {autoPlayOnOpen
                ? '每次打开应用将自动恢复并开始播放漫游音乐'
                : '已关闭，打开应用仅展示待播歌曲，点击播放按钮后开始出声'}
            </p>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={autoPlayOnOpen}
            aria-label="打开 App 自动播放"
            onClick={() => {
              const next = !autoPlayOnOpen;
              setAutoPlayOnOpenState(next);
              setAutoPlayOnOpen(next);
              setNotice(next ? '已开启打开 App 自动播放' : '已关闭打开 App 自动播放');
            }}
            className={`relative h-6 w-11 shrink-0 rounded-full transition-colors ${
              autoPlayOnOpen ? 'bg-[#FA2D48]' : 'bg-white/[0.18]'
            }`}
          >
            <span
              className={`absolute left-0 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${
                autoPlayOnOpen ? 'translate-x-[22px]' : 'translate-x-0.5'
              }`}
            />
          </button>
        </div>
      </section>

      {/* Client Shell, Hot Update & Mobile PWA Tips */}
      <section className="min-w-0 space-y-3.5 rounded-2xl border border-white/[0.08] bg-[#141417]/92 p-5 sm:p-6">
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-white/[0.07] text-white/80">
              <Smartphone className="h-4 w-4" />
            </div>
            <h2 className="text-[15px] font-semibold text-[#F5F5F7]">客户端与后台保活</h2>
          </div>
          {nativeInfo && (
            <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-0.5 text-[11px] font-medium text-emerald-300">
              <CheckCircle2 className="h-3 w-3" />
              v{nativeInfo.versionName}
            </span>
          )}
        </div>

        {nativeInfo ? (
          <div className="space-y-3 text-[12.5px] leading-relaxed text-white/70">
            <div className="rounded-xl border border-emerald-500/20 bg-emerald-500/[0.06] px-3.5 py-3">
              <div className="font-medium text-emerald-200">
                Media3 原生引擎运行中 · 后台保活已接管
              </div>
              <p className="mt-1 text-white/55">
                音频由 Android 原生前台服务（ExoPlayer）独立托管，锁屏卡片无缝切歌，界面与功能随服务端自动实时热更新。
              </p>
            </div>
            {hasShellUpdate && androidRelease && (
              <div className="flex flex-col gap-3 rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/[0.08] p-3.5 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[13.5px] font-semibold text-[#F5F5F7]">
                      发现新版客户端 v{androidRelease.version_name}
                    </span>
                    {androidRelease.size_bytes ? (
                      <span className="text-[11px] text-white/50">
                        {formatBytes(androidRelease.size_bytes)}
                      </span>
                    ) : null}
                  </div>
                  {androidRelease.release_notes && (
                    <p className="mt-0.5 text-[11.5px] text-white/60">
                      {androidRelease.release_notes}
                    </p>
                  )}
                </div>
                <button
                  type="button"
                  disabled={updateProgress?.status === 'downloading' || updateProgress?.status === 'verifying'}
                  onClick={() => triggerShellUpdate(androidRelease)}
                  className="inline-flex min-h-[38px] shrink-0 items-center justify-center gap-1.5 rounded-full bg-[#FA2D48] px-4 text-[12.5px] font-semibold text-white transition hover:bg-[#FA2D48]/90 disabled:opacity-50"
                >
                  <Download className="h-3.5 w-3.5" />
                  立即更新至 v{androidRelease.version_name}
                </button>
              </div>
            )}
            {updateProgress && (
              <div className="space-y-1.5 rounded-xl border border-white/[0.08] bg-white/[0.03] px-3.5 py-2.5 text-[12px]">
                <div className="flex items-center justify-between gap-2 text-white/80">
                  <span>
                    {updateProgress.status === 'downloading'
                      ? `正在下载安装包… ${updateProgress.percent}%`
                      : updateProgress.status === 'verifying'
                        ? '正在校验 SHA-256…'
                        : updateProgress.status === 'installing'
                          ? '正在调起系统安装器…'
                          : updateProgress.status === 'permission_needed'
                            ? '请在系统设置中允许安装未知应用'
                            : updateProgress.message || '更新失败'}
                  </span>
                  <span className="tabular-nums text-white/50">{updateProgress.percent}%</span>
                </div>
                <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/[0.08]">
                  <div
                    className="h-full rounded-full bg-[#FA2D48] transition-all"
                    style={{ width: `${updateProgress.percent}%` }}
                  />
                </div>
              </div>
            )}
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <button
                type="button"
                onClick={() => nativeBridge?.reloadWeb()}
                className="flex min-h-[42px] items-center justify-center gap-1.5 rounded-xl border border-white/[0.1] bg-white/[0.06] px-3 text-[13px] font-medium text-white/90 transition hover:bg-white/[0.12]"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                立即热更新网页
              </button>
              <button
                type="button"
                disabled={checkingUpdate}
                onClick={() => void handleCheckShellUpdate()}
                className="flex min-h-[42px] items-center justify-center gap-1.5 rounded-xl border border-white/[0.1] bg-white/[0.06] px-3 text-[13px] font-medium text-white/90 transition hover:bg-white/[0.12] disabled:opacity-50"
              >
                {checkingUpdate ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Download className="h-3.5 w-3.5" />
                )}
                检查壳更新
              </button>
              <button
                type="button"
                onClick={() => nativeBridge?.openBatterySettings()}
                className="flex min-h-[42px] items-center justify-center gap-1.5 rounded-xl border border-white/[0.1] bg-white/[0.06] px-3 text-[13px] font-medium text-white/90 transition hover:bg-white/[0.12]"
              >
                <BatteryCharging className="h-3.5 w-3.5" />
                电池/后台权限
              </button>
            </div>
          </div>
        ) : (
          <div className="space-y-3 text-[12.5px] leading-relaxed text-white/60">
            {androidRelease?.available && (
              <div className="flex flex-col gap-3 rounded-xl border border-[#FA2D48]/25 bg-[#FA2D48]/[0.07] p-4 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[14px] font-semibold text-[#F5F5F7]">
                      XMusic Android 原生壳
                    </span>
                    {androidRelease.version_name && (
                      <span className="rounded-full bg-white/[0.1] px-2 py-0.5 text-[11px] font-medium text-white/85">
                        v{androidRelease.version_name}
                      </span>
                    )}
                    {androidRelease.size_bytes ? (
                      <span className="text-[11px] text-white/50">
                        {formatBytes(androidRelease.size_bytes)}
                      </span>
                    ) : null}
                  </div>
                  <p className="mt-1 text-[12px] text-white/60">
                    Media3 ExoPlayer 原生后台保活 + 锁屏无闪烁 + 网页界面自动热更新，彻底告别国产手机杀后台。
                  </p>
                </div>
                <a
                  href={androidRelease.download_url || '/app/xmusic-latest.apk'}
                  className="inline-flex min-h-[42px] shrink-0 items-center justify-center gap-1.5 rounded-full bg-white px-5 text-[13px] font-semibold text-black transition hover:bg-white/90"
                >
                  <Download className="h-4 w-4" />
                  下载 APK
                </a>
              </div>
            )}

            <div className="rounded-xl border border-white/[0.06] bg-white/[0.03] px-3.5 py-3">
              <div className="font-medium text-white/85">iOS / Safari</div>
              <p className="mt-1">
                点击底部分享按钮 →「添加到主屏幕」，从桌面图标启动即可获得全屏沉浸视图与系统控音面板支持。
              </p>
            </div>
            <div className="rounded-xl border border-white/[0.06] bg-white/[0.03] px-3.5 py-3">
              <div className="font-medium text-white/85">Android PWA（免安装备用）</div>
              <p className="mt-1">
                在浏览器菜单选择「安装应用」；国产手机（OPPO / 小米 / 华为等）若锁屏断流，推荐直接安装上方 Android 原生壳 APK。
              </p>
            </div>
          </div>
        )}
      </section>
    </div>
  );
};
