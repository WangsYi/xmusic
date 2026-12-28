import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import QRCode from 'qrcode';
import {
  Check,
  CheckCircle2,
  Download,
  FileText,
  Heart,
  Link2,
  Loader2,
  LogOut,
  QrCode,
  RefreshCw,
  Search,
  Upload,
  X,
} from 'lucide-react';
import {
  api,
  BatchImportResponse,
  coverUrl,
  NetEasePlaylistSummary,
  Playlist,
} from '../api/client';
import { CoverArt } from './CoverArt';

interface ImportPlaylistModalProps {
  open: boolean;
  onClose: () => void;
  onImported: (firstPlaylist?: Playlist, message?: string) => void;
}

type ImportTab = 'netease_qr' | 'link' | 'text';
type PlaylistFilter = 'all' | 'created' | 'subscribed';

function detectLinkPlatform(raw: string): { id: string; label: string } {
  const s = raw.trim().toLowerCase();
  if (!s) return { id: 'auto', label: '自动识别链接或文本' };
  if (s.startsWith('http://') || s.startsWith('https://')) {
    return { id: 'auto', label: '已识别：外部歌单链接' };
  }
  return { id: 'auto', label: '将自动识别链接或歌单文本' };
}

export const ImportPlaylistModal: React.FC<ImportPlaylistModalProps> = ({
  open,
  onClose,
  onImported,
}) => {
  const [tab, setTab] = useState<ImportTab>('link');
  const [hasQRImporter, setHasQRImporter] = useState(false);

  useEffect(() => {
    if (!open) return;
    let alive = true;
    void api.extensionsStatus()
      .then((ext) => {
        if (!alive) return;
        const ok = Boolean(ext?.has_builtin_importer);
        setHasQRImporter(ok);
        if (!ok) {
          setTab((cur) => (cur === 'netease_qr' ? 'link' : cur));
        }
      })
      .catch(() => {
        if (!alive) return;
        setHasQRImporter(false);
        setTab((cur) => (cur === 'netease_qr' ? 'link' : cur));
      });
    return () => {
      alive = false;
    };
  }, [open]);

  // --- NetEase QR State ---
  type QRStatus = 'idle' | 'loading' | 'waiting' | 'scanned' | 'confirmed' | 'expired' | 'error';
  const [qrSessionId, setQrSessionId] = useState('');
  const [qrDataUrl, setQrDataUrl] = useState('');
  const [qrStatus, setQrStatus] = useState<QRStatus>('idle');
  const [qrMessage, setQrMessage] = useState('');
  const [qrPollError, setQrPollError] = useState('');
  const [neNickname, setNeNickname] = useState('');
  const [neAvatar, setNeAvatar] = useState('');
  const [nePlaylists, setNePlaylists] = useState<NetEasePlaylistSummary[]>([]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [plFilter, setPlFilter] = useState<PlaylistFilter>('all');
  const [plSearch, setPlSearch] = useState('');
  const [batchImporting, setBatchImporting] = useState(false);
  const [batchResult, setBatchResult] = useState<BatchImportResponse | null>(null);
  const pollTimerRef = useRef<number | null>(null);
  const sessionRef = useRef('');
  const statusRef = useRef<QRStatus>('idle');
  const pollInFlightRef = useRef(false);
  const pollErrCountRef = useRef(0);
  const openRef = useRef(open);
  openRef.current = open;

  const updateQrStatus = useCallback((next: QRStatus) => {
    statusRef.current = next;
    setQrStatus(next);
  }, []);

  // --- Link Import State ---
  const [linkInput, setLinkInput] = useState('');
  const [linkName, setLinkName] = useState('');
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkError, setLinkError] = useState('');

  // --- Text / File Import State ---
  const [textFormat, setTextFormat] = useState<'auto' | 'text' | 'csv' | 'm3u' | 'json'>('auto');
  const [textName, setTextName] = useState('');
  const [textInput, setTextInput] = useState('');
  const [textBusy, setTextBusy] = useState(false);
  const [textError, setTextError] = useState('');
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      window.clearInterval(pollTimerRef.current);
      pollTimerRef.current = null;
    }
    pollInFlightRef.current = false;
  }, []);

  const pollOnce = useCallback(
    async (sid: string) => {
      if (!sid || sessionRef.current !== sid || pollInFlightRef.current) return;
      if (statusRef.current === 'confirmed' || statusRef.current === 'expired') {
        stopPolling();
        return;
      }
      pollInFlightRef.current = true;
      try {
        const res = await api.neteaseQRPoll(sid);
        if (sessionRef.current !== sid) return;
        pollErrCountRef.current = 0;
        setQrPollError('');
        setQrMessage(res.message || '');
        if (res.nickname) setNeNickname(res.nickname);
        if (res.avatar_url) setNeAvatar(res.avatar_url);

        if (res.status === 'scanned') {
          updateQrStatus('scanned');
        } else if (res.status === 'expired') {
          updateQrStatus('expired');
          stopPolling();
        } else if (res.status === 'confirmed') {
          stopPolling();
          const list = res.playlists || [];
          setNePlaylists(list);
          // Default-select user's own created playlists (up to 10) for convenience.
          const defaults = new Set<string>();
          for (const p of list) {
            if (!p.subscribed && defaults.size < 10) {
              defaults.add(p.id);
            }
          }
          if (defaults.size === 0 && list.length > 0) {
            defaults.add(list[0].id);
          }
          setSelectedIds(defaults);
          updateQrStatus('confirmed');
        }
      } catch (err) {
        if (sessionRef.current !== sid) return;
        pollErrCountRef.current += 1;
        const msg = err instanceof Error ? err.message : '检查扫码状态失败，请稍后重试';
        setQrPollError(msg);
        if (pollErrCountRef.current >= 3) {
          stopPolling();
        }
      } finally {
        pollInFlightRef.current = false;
      }
    },
    [stopPolling, updateQrStatus]
  );

  const startPolling = useCallback(
    (sid: string) => {
      stopPolling();
      pollErrCountRef.current = 0;
      setQrPollError('');
      pollTimerRef.current = window.setInterval(() => {
        void pollOnce(sid);
      }, 2000);
    },
    [pollOnce, stopPolling]
  );

  const startQRSession = useCallback(async () => {
    stopPolling();
    sessionRef.current = '';
    setQrSessionId('');
    setQrPollError('');
    setBatchResult(null);
    setNeNickname('');
    setNeAvatar('');
    updateQrStatus('loading');
    setQrMessage('正在获取网易云登录二维码...');
    setQrDataUrl('');
    try {
      const created = await api.neteaseQRCreate();
      const dataUrl = await QRCode.toDataURL(created.qr_url, {
        width: 240,
        margin: 2,
        color: { dark: '#111114', light: '#FFFFFF' },
      });
      if (!openRef.current) return;
      setQrSessionId(created.session_id);
      sessionRef.current = created.session_id;
      setQrDataUrl(dataUrl);
      updateQrStatus('waiting');
      setQrMessage('请打开网易云音乐 App 扫一扫');
      startPolling(created.session_id);
    } catch (err) {
      updateQrStatus('error');
      setQrMessage(err instanceof Error ? err.message : '获取二维码失败，请稍后重试');
    }
  }, [startPolling, stopPolling, updateQrStatus]);

  // Manage QR session & polling lifecycle strictly on modal open/tab changes (NEVER on qrStatus!).
  useEffect(() => {
    if (!open || !hasQRImporter || tab !== 'netease_qr') {
      stopPolling();
      return;
    }
    const curStatus = statusRef.current;
    const curSid = sessionRef.current;
    if (curStatus === 'confirmed' && curSid) {
      return;
    }
    if (curSid && (curStatus === 'waiting' || curStatus === 'scanned')) {
      startPolling(curSid);
      void pollOnce(curSid);
    } else if (curStatus !== 'loading') {
      void startQRSession();
    }
    return () => {
      stopPolling();
    };
  }, [open, tab, startQRSession, startPolling, stopPolling, pollOnce]);

  // Immediately re-poll when returning from NetEase App on mobile (same-phone scanning).
  useEffect(() => {
    if (!open || tab !== 'netease_qr') return;
    const triggerImmediatePoll = () => {
      if (document.hidden) return;
      const sid = sessionRef.current;
      if (sid && (statusRef.current === 'waiting' || statusRef.current === 'scanned')) {
        if (pollTimerRef.current === null) {
          startPolling(sid);
        }
        void pollOnce(sid);
      }
    };
    document.addEventListener('visibilitychange', triggerImmediatePoll);
    window.addEventListener('focus', triggerImmediatePoll);
    return () => {
      document.removeEventListener('visibilitychange', triggerImmediatePoll);
      window.removeEventListener('focus', triggerImmediatePoll);
    };
  }, [open, tab, pollOnce, startPolling]);

  const handleSaveQRImage = () => {
    if (!qrDataUrl) return;
    const a = document.createElement('a');
    a.href = qrDataUrl;
    a.download = 'netease-login-qr.png';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
  };

  // ESC to close
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  const handleLogoutQR = async () => {
    stopPolling();
    const sid = qrSessionId;
    setQrSessionId('');
    sessionRef.current = '';
    setNePlaylists([]);
    setSelectedIds(new Set());
    setNeNickname('');
    setNeAvatar('');
    setBatchResult(null);
    if (sid) {
      try {
        await api.neteaseQRDelete(sid);
      } catch {
        // ignore
      }
    }
    void startQRSession();
  };

  const filteredNePlaylists = useMemo(() => {
    const q = plSearch.trim().toLowerCase();
    return nePlaylists.filter((p) => {
      if (plFilter === 'created' && p.subscribed) return false;
      if (plFilter === 'subscribed' && !p.subscribed) return false;
      if (q && !p.name.toLowerCase().includes(q) && !p.creator.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [nePlaylists, plFilter, plSearch]);

  const selectedTrackTotal = useMemo(() => {
    let sum = 0;
    for (const p of nePlaylists) {
      if (selectedIds.has(p.id)) sum += p.track_count;
    }
    return sum;
  }, [nePlaylists, selectedIds]);

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleSelectAllFiltered = () => {
    const allSelected =
      filteredNePlaylists.length > 0 &&
      filteredNePlaylists.every((p) => selectedIds.has(p.id));
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allSelected) {
        for (const p of filteredNePlaylists) next.delete(p.id);
      } else {
        for (const p of filteredNePlaylists) {
          if (next.size >= 30) break;
          next.add(p.id);
        }
      }
      return next;
    });
  };

  const handleBatchImport = async () => {
    if (!qrSessionId || selectedIds.size === 0 || batchImporting) return;
    setBatchImporting(true);
    setBatchResult(null);
    try {
      const res = await api.neteaseQRBatchImport(qrSessionId, Array.from(selectedIds));
      setBatchResult(res);
      const firstPl = res.playlists.find((x) => x.playlist)?.playlist;
      onImported(
        firstPl,
        `已导入 ${res.success_count} 个歌单（共 ${res.total_tracks} 首）`
      );
    } catch (err) {
      setQrMessage(err instanceof Error ? err.message : '批量导入失败');
    } finally {
      setBatchImporting(false);
    }
  };

  const handleLinkImport = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!linkInput.trim() || linkBusy) return;
    setLinkBusy(true);
    setLinkError('');
    try {
      const detected = detectLinkPlatform(linkInput);
      const res = await api.startImport({
        platform: detected.id,
        playlist_name: linkName.trim(),
        input: linkInput.trim(),
        source_id: '',
        auto_cache: false,
      });
      const count = res.playlist?.track_count ?? res.job.total_count;
      setLinkInput('');
      setLinkName('');
      onImported(
        res.playlist,
        `已导入「${res.playlist?.name || res.job.source_url_or_name}」（${count} 首）`
      );
      onClose();
    } catch (err) {
      setLinkError(err instanceof Error ? err.message : '导入失败，请检查链接或口令是否正确');
    } finally {
      setLinkBusy(false);
    }
  };

  const handleFileUpload = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const ext = file.name.split('.').pop()?.toLowerCase() || '';
    if (ext === 'csv') setTextFormat('csv');
    else if (ext === 'm3u' || ext === 'm3u8') setTextFormat('m3u');
    else if (ext === 'json') setTextFormat('json');
    else setTextFormat('text');

    if (!textName.trim()) {
      setTextName(file.name.replace(/\.[^.]+$/, ''));
    }
    const reader = new FileReader();
    reader.onload = () => {
      setTextInput(typeof reader.result === 'string' ? reader.result : '');
      setTextError('');
    };
    reader.readAsText(file, 'utf-8');
    e.target.value = '';
  };

  const handleTextImport = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!textInput.trim() || textBusy) return;
    setTextBusy(true);
    setTextError('');
    try {
      const res = await api.startImport({
        platform: textFormat,
        playlist_name: textName.trim() || '导入歌单',
        input: textInput.trim(),
        source_id: '',
        auto_cache: false,
      });
      const count = res.playlist?.track_count ?? res.job.total_count;
      setTextInput('');
      setTextName('');
      onImported(
        res.playlist,
        `已导入「${res.playlist?.name || res.job.source_url_or_name}」（${count} 首）`
      );
      onClose();
    } catch (err) {
      setTextError(err instanceof Error ? err.message : '导入失败，请确认每行格式如「歌手 - 歌名」');
    } finally {
      setTextBusy(false);
    }
  };

  if (!open) return null;

  const detectedLink = detectLinkPlatform(linkInput);

  return (
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/70 backdrop-blur-sm sm:items-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="flex max-h-[88vh] w-full max-w-2xl flex-col overflow-hidden rounded-t-3xl border border-white/[0.1] bg-[#141418] shadow-[0_24px_80px_rgba(0,0,0,0.75)] sm:rounded-3xl"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-white/[0.08] px-5 py-4">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl bg-[#FA2D48]/15 text-[#FA2D48]">
              <Download className="h-4 w-4" />
            </div>
            <div>
              <h2 className="text-base font-semibold text-[#F5F5F7]">导入歌单</h2>
              <p className="text-[11px] text-white/45">
                {hasQRImporter
                  ? '支持扫码批量导入、链接/口令秒导与文本/文件导入'
                  : '支持歌单链接（通过已启用导入插件）与文本/M3U/CSV/JSON 导入'}
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="rounded-full p-1.5 text-white/50 transition hover:bg-white/[0.08] hover:text-white"
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Tabs */}
        <div className="flex gap-1.5 border-b border-white/[0.07] bg-white/[0.02] px-5 py-2.5">
          {(
            [
              ...(hasQRImporter ? [{ id: 'netease_qr' as const, label: '扫码导入', icon: QrCode }] : []),
              { id: 'link' as const, label: '链接 / 口令', icon: Link2 },
              { id: 'text' as const, label: '文本 / 文件', icon: FileText },
            ]
          ).map(({ id, label, icon: Icon }) => {
            const active = tab === id;
            return (
              <button
                key={id}
                onClick={() => setTab(id)}
                className={`flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium transition ${
                  active
                    ? 'bg-white text-black'
                    : 'bg-white/[0.05] text-white/65 hover:bg-white/[0.1] hover:text-white'
                }`}
              >
                <Icon className="h-3.5 w-3.5" />
                {label}
              </button>
            );
          })}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto px-5 py-5">
          {tab === 'netease_qr' && (
            <div className="space-y-4">
              {qrStatus !== 'confirmed' ? (
                <div className="flex flex-col items-center py-4 text-center">
                  <div className="relative flex h-56 w-56 items-center justify-center overflow-hidden rounded-2xl border border-white/[0.12] bg-white p-3 shadow-lg">
                    {qrStatus === 'loading' && (
                      <Loader2 className="h-7 w-7 animate-spin text-neutral-600" />
                    )}
                    {qrDataUrl && (
                      <img
                        src={qrDataUrl}
                        alt="网易云登录二维码"
                        className={`h-full w-full object-contain transition ${
                          qrStatus === 'expired' || qrStatus === 'scanned'
                            ? 'opacity-25 blur-[2px]'
                            : ''
                        }`}
                      />
                    )}
                    {qrStatus === 'scanned' && (
                      <div className="absolute inset-0 flex flex-col items-center justify-center bg-black/55 px-4 text-white">
                        {neAvatar ? (
                          <img
                            src={coverUrl(neAvatar)}
                            alt={neNickname}
                            className="mb-2 h-12 w-12 rounded-full border-2 border-white object-cover"
                          />
                        ) : (
                          <CheckCircle2 className="mb-2 h-9 w-9 text-[#22C55E]" />
                        )}
                        <div className="text-xs font-medium">{neNickname || '已扫码'}</div>
                        <div className="mt-1 text-[11px] text-white/80">请在手机上确认登录</div>
                      </div>
                    )}
                    {(qrStatus === 'expired' || qrStatus === 'error') && (
                      <div className="absolute inset-0 flex flex-col items-center justify-center bg-black/65 px-4 text-white">
                        <button
                          onClick={() => void startQRSession()}
                          className="flex items-center gap-1.5 rounded-full bg-white px-4 py-2 text-xs font-medium text-black transition hover:bg-white/90"
                        >
                          <RefreshCw className="h-3.5 w-3.5" />
                          刷新二维码
                        </button>
                      </div>
                    )}
                  </div>

                  <div className="mt-4 text-sm font-medium text-[#F5F5F7]">
                    {qrMessage || '打开网易云音乐 App 扫一扫'}
                  </div>
                  {qrPollError && (
                    <div className="mt-2.5 flex max-w-sm flex-col items-center gap-2 rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/10 px-3.5 py-2 text-[11px] text-[#FDA4AF]">
                      <span>{qrPollError}</span>
                      {qrSessionId && (
                        <button
                          type="button"
                          onClick={() => {
                            startPolling(qrSessionId);
                            void pollOnce(qrSessionId);
                          }}
                          className="rounded-full bg-white/15 px-3 py-1 text-[11px] font-medium text-white transition hover:bg-white/25"
                        >
                          重新检查状态
                        </button>
                      )}
                    </div>
                  )}
                  <p className="mt-1.5 max-w-sm text-[11px] leading-relaxed text-white/45">
                    登录后可一次性勾选导入「我喜欢的音乐」、自建歌单与收藏歌单。登录凭证仅临时保存在内存（30 分钟自动销毁），不写入磁盘。
                  </p>
                  <div className="mt-3 flex flex-wrap items-center justify-center gap-2">
                    {qrDataUrl && qrStatus === 'waiting' && (
                      <button
                        type="button"
                        onClick={handleSaveQRImage}
                        className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.04] px-3.5 py-1.5 text-[11px] text-white/75 transition hover:bg-white/[0.09] hover:text-white"
                      >
                        <Download className="h-3 w-3" />
                        保存二维码
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => void startQRSession()}
                      className="flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-white/[0.04] px-3.5 py-1.5 text-[11px] text-white/65 transition hover:bg-white/[0.09] hover:text-white"
                    >
                      <RefreshCw className="h-3 w-3" />
                      重新生成二维码
                    </button>
                  </div>
                </div>
              ) : (
                <div className="space-y-4">
                  {/* Logged in user strip */}
                  <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/[0.08] bg-white/[0.03] px-3.5 py-2.5">
                    <div className="flex items-center gap-2.5">
                      {neAvatar ? (
                        <img
                          src={coverUrl(neAvatar)}
                          alt={neNickname}
                          className="h-9 w-9 rounded-full object-cover"
                        />
                      ) : (
                        <div className="flex h-9 w-9 items-center justify-center rounded-full bg-[#FA2D48]/20 text-xs font-semibold text-[#FA2D48]">
                          {neNickname.slice(0, 1) || '云'}
                        </div>
                      )}
                      <div>
                        <div className="text-xs font-medium text-[#F5F5F7]">
                          {neNickname || '网易云用户'}
                        </div>
                        <div className="text-[11px] text-white/45">
                          共读取到 {nePlaylists.length} 个歌单 · 勾选后秒级导入
                        </div>
                      </div>
                    </div>
                    <button
                      onClick={() => void handleLogoutQR()}
                      className="flex items-center gap-1 rounded-full border border-white/[0.1] bg-white/[0.04] px-3 py-1.5 text-[11px] text-white/65 transition hover:bg-white/[0.1] hover:text-white"
                    >
                      <LogOut className="h-3 w-3" />
                      退出扫码
                    </button>
                  </div>

                  {/* Batch result summary */}
                  {batchResult && (
                    <div className="space-y-2 rounded-2xl border border-[#22C55E]/30 bg-[#22C55E]/10 p-3.5 text-xs">
                      <div className="flex items-center justify-between">
                        <span className="font-medium text-[#86EFAC]">
                          批量导入完成：成功 {batchResult.success_count} 个歌单，共 {batchResult.total_tracks} 首
                          {batchResult.fail_count > 0 ? `（失败 ${batchResult.fail_count} 个）` : ''}
                        </span>
                        <button
                          onClick={onClose}
                          className="rounded-full bg-white px-3 py-1 text-[11px] font-medium text-black"
                        >
                          查看歌单
                        </button>
                      </div>
                      <div className="max-h-28 space-y-1 overflow-y-auto text-[11px] text-white/75">
                        {batchResult.playlists.map((item) => (
                          <div key={item.source_id} className="flex items-center justify-between gap-2">
                            <span className="truncate">{item.name}</span>
                            {item.error ? (
                              <span className="shrink-0 text-[#FCA5A5]">{item.error}</span>
                            ) : (
                              <span className="shrink-0 text-[#86EFAC] tabular-nums">
                                {item.track_count} 首{item.added_count === 0 ? '（已同步）' : ''}
                              </span>
                            )}
                          </div>
                        ))}
                      </div>
                    </div>
                  )}

                  {/* Filter + search toolbar */}
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      {(
                        [
                          { id: 'all', label: `全部 (${nePlaylists.length})` },
                          {
                            id: 'created',
                            label: `自建 (${nePlaylists.filter((p) => !p.subscribed).length})`,
                          },
                          {
                            id: 'subscribed',
                            label: `收藏 (${nePlaylists.filter((p) => p.subscribed).length})`,
                          },
                        ] as const
                      ).map((f) => (
                        <button
                          key={f.id}
                          onClick={() => setPlFilter(f.id)}
                          className={`rounded-full px-2.5 py-1 text-[11px] transition ${
                            plFilter === f.id
                              ? 'bg-white/[0.16] text-white'
                              : 'bg-white/[0.04] text-white/50 hover:text-white/80'
                          }`}
                        >
                          {f.label}
                        </button>
                      ))}
                    </div>

                    <div className="flex items-center gap-2">
                      <div className="relative">
                        <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-white/35" />
                        <input
                          value={plSearch}
                          onChange={(e) => setPlSearch(e.target.value)}
                          placeholder="筛选歌单..."
                          className="w-36 rounded-full border border-white/[0.08] bg-white/[0.04] py-1 pl-8 pr-3 text-[11px] text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none sm:w-44"
                        />
                      </div>
                      <button
                        onClick={toggleSelectAllFiltered}
                        className="rounded-full border border-white/[0.1] bg-white/[0.04] px-2.5 py-1 text-[11px] text-white/70 transition hover:bg-white/[0.1] hover:text-white"
                      >
                        {filteredNePlaylists.length > 0 &&
                        filteredNePlaylists.every((p) => selectedIds.has(p.id))
                          ? '取消全选'
                          : '全选'}
                      </button>
                    </div>
                  </div>

                  {/* Checklist */}
                  <div className="max-h-72 divide-y divide-white/[0.06] overflow-y-auto rounded-2xl border border-white/[0.08] bg-white/[0.02]">
                    {filteredNePlaylists.map((p) => {
                      const checked = selectedIds.has(p.id);
                      return (
                        <button
                          key={p.id}
                          type="button"
                          onClick={() => toggleSelect(p.id)}
                          className={`flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition ${
                            checked ? 'bg-white/[0.07]' : 'hover:bg-white/[0.04]'
                          }`}
                        >
                          <div
                            className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border transition ${
                              checked
                                ? 'border-[#FA2D48] bg-[#FA2D48] text-white'
                                : 'border-white/25 bg-transparent'
                            }`}
                          >
                            {checked && <Check className="h-3 w-3" />}
                          </div>
                          <CoverArt
                            src={p.cover_url ? coverUrl(p.cover_url) : undefined}
                            title={p.name}
                            seed={p.id}
                            className="h-10 w-10 shrink-0"
                            rounded="lg"
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5">
                              <span className="truncate text-xs font-medium text-[#F5F5F7]">
                                {p.name}
                              </span>
                              {p.is_favorites && (
                                <span className="inline-flex shrink-0 items-center gap-0.5 rounded-full bg-[#FA2D48]/20 px-1.5 py-0.5 text-[10px] text-[#FF6B81]">
                                  <Heart className="h-2.5 w-2.5 fill-current" />
                                  喜欢
                                </span>
                              )}
                              {!p.is_favorites && (
                                <span className="shrink-0 rounded-full bg-white/[0.07] px-1.5 py-0.5 text-[10px] text-white/50">
                                  {p.subscribed ? '收藏' : '自建'}
                                </span>
                              )}
                            </div>
                            <div className="mt-0.5 truncate text-[11px] text-white/40 tabular-nums">
                              {p.track_count} 首{p.creator ? ` · by ${p.creator}` : ''}
                            </div>
                          </div>
                        </button>
                      );
                    })}
                    {filteredNePlaylists.length === 0 && (
                      <div className="py-10 text-center text-xs text-white/40">
                        没有匹配的歌单
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}

          {tab === 'link' && (
            <form onSubmit={handleLinkImport} className="space-y-4">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <label className="text-xs font-medium text-white/80">
                    粘贴歌单链接或 App 分享口令
                  </label>
                  <span className="rounded-full bg-white/[0.06] px-2.5 py-0.5 text-[11px] text-white/60">
                    {detectedLink.label}
                  </span>
                </div>
                <textarea
                  value={linkInput}
                  onChange={(e) => {
                    setLinkInput(e.target.value);
                    setLinkError('');
                  }}
                  rows={4}
                  placeholder={`直接粘贴歌单链接或分享文案即可（外部链接需在「音源与扩展配置」中填写解析接口或启用对应扩展）`}
                  className="w-full rounded-2xl border border-white/[0.1] bg-white/[0.04] p-3.5 text-xs leading-relaxed text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                />
              </div>

              <div className="space-y-1.5">
                <label className="text-xs font-medium text-white/75">
                  自定义歌单名（留空自动沿用原歌单名）
                </label>
                <input
                  value={linkName}
                  onChange={(e) => setLinkName(e.target.value)}
                  placeholder="可选，例如：通勤单曲循环"
                  className="w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3.5 py-2.5 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                />
              </div>

              {linkError && (
                <div className="rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/10 px-3.5 py-2.5 text-xs text-[#FDA4AF]">
                  {linkError}
                </div>
              )}

              <div className="flex items-center justify-between gap-3 pt-1">
                <span className="text-[11px] text-white/40">
                  秒级写入你的个人歌单，点击播放时按需匹配音源，不触发风控。
                </span>
                <button
                  type="submit"
                  disabled={!linkInput.trim() || linkBusy}
                  className="flex shrink-0 items-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
                >
                  {linkBusy ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      解析导入中...
                    </>
                  ) : (
                    <>
                      <Download className="h-3.5 w-3.5" />
                      立即导入
                    </>
                  )}
                </button>
              </div>
            </form>
          )}

          {tab === 'text' && (
            <form onSubmit={handleTextImport} className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <label className="text-xs font-medium text-white/75">歌单名称</label>
                  <input
                    value={textName}
                    onChange={(e) => setTextName(e.target.value)}
                    placeholder="例如：我的老歌收藏"
                    className="w-full rounded-xl border border-white/[0.1] bg-white/[0.04] px-3.5 py-2 text-xs text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                  />
                </div>
                <div className="space-y-1.5">
                  <label className="text-xs font-medium text-white/75">内容格式</label>
                  <div className="flex gap-2">
                    <select
                      value={textFormat}
                      onChange={(e) =>
                        setTextFormat(e.target.value as 'auto' | 'text' | 'csv' | 'm3u' | 'json')
                      }
                      className="flex-1 rounded-xl border border-white/[0.1] bg-[#18181D] px-3 py-2 text-xs text-[#F5F5F7] focus:border-white/25 focus:outline-none"
                    >
                      <option value="auto">自动识别</option>
                      <option value="text">纯文本（每行一首）</option>
                      <option value="csv">CSV（Spotify/导出表）</option>
                      <option value="m3u">M3U / M3U8 播放列表</option>
                      <option value="json">JSON 曲目清单</option>
                    </select>
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept=".txt,.csv,.m3u,.m3u8,.json"
                      onChange={handleFileUpload}
                      className="hidden"
                    />
                    <button
                      type="button"
                      onClick={() => fileInputRef.current?.click()}
                      className="flex shrink-0 items-center gap-1 rounded-xl border border-white/[0.12] bg-white/[0.06] px-3 py-2 text-xs text-white/80 transition hover:bg-white/[0.12]"
                    >
                      <Upload className="h-3.5 w-3.5" />
                      选文件
                    </button>
                  </div>
                </div>
              </div>

              <div className="space-y-1.5">
                <label className="text-xs font-medium text-white/75">曲目内容</label>
                <textarea
                  value={textInput}
                  onChange={(e) => {
                    setTextInput(e.target.value);
                    setTextError('');
                  }}
                  rows={6}
                  placeholder={`每行一首，例如：\n周杰伦 - 晴天\n林俊杰 - 江南\n邓紫棋 - 泡沫`}
                  className="w-full rounded-2xl border border-white/[0.1] bg-white/[0.04] p-3.5 font-mono text-xs leading-relaxed text-[#F5F5F7] placeholder:text-white/30 focus:border-white/25 focus:outline-none"
                />
              </div>

              {textError && (
                <div className="rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/10 px-3.5 py-2.5 text-xs text-[#FDA4AF]">
                  {textError}
                </div>
              )}

              <div className="flex items-center justify-end gap-3">
                <button
                  type="submit"
                  disabled={!textInput.trim() || textBusy}
                  className="flex items-center gap-1.5 rounded-full bg-white px-5 py-2 text-xs font-medium text-black transition hover:bg-white/90 disabled:opacity-40"
                >
                  {textBusy ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      导入中...
                    </>
                  ) : (
                    <>
                      <Download className="h-3.5 w-3.5" />
                      立即导入
                    </>
                  )}
                </button>
              </div>
            </form>
          )}
        </div>

        {/* Sticky footer for NetEase QR confirmed batch import */}
        {tab === 'netease_qr' && qrStatus === 'confirmed' && (
          <div className="flex items-center justify-between gap-3 border-t border-white/[0.08] bg-[#101014] px-5 py-3.5">
            <div className="text-xs text-white/60 tabular-nums">
              已选 <span className="font-semibold text-white">{selectedIds.size}</span> 个歌单
              {selectedTrackTotal > 0 ? `（约 ${selectedTrackTotal} 首）` : ''}
            </div>
            <button
              onClick={() => void handleBatchImport()}
              disabled={selectedIds.size === 0 || batchImporting}
              className="flex items-center gap-1.5 rounded-full bg-[#FA2D48] px-5 py-2 text-xs font-medium text-white transition hover:bg-[#ff425b] disabled:opacity-40"
            >
              {batchImporting ? (
                <>
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  正在批量导入...
                </>
              ) : (
                <>
                  <Download className="h-3.5 w-3.5" />
                  一键导入已选 ({selectedIds.size})
                </>
              )}
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
