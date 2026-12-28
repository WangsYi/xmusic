import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Cast,
  Loader2,
  Pause,
  Play,
  RefreshCw,
  SkipBack,
  SkipForward,
  Speaker,
  Volume2,
  X,
} from 'lucide-react';
import { api, CastDevice, CastStatus, TrackView } from '../api/client';
import {
  getNativeBridge,
  getNativeInfo,
  subscribeNativeAudioEvents,
  toNativeTrackItem,
} from '../audio/nativeBridge';

interface CastSheetProps {
  open: boolean;
  onClose: () => void;
  currentTrack: TrackView | null;
  queue: TrackView[];
  onPauseLocal: () => void;
  onStatusChange?: (status: CastStatus) => void;
  onSyncCastTrack?: (
    track: { id?: string; title?: string; artist?: string } | null,
    opts?: { queueIndex?: number; positionMS?: number; durationMS?: number },
  ) => void;
  onResumeLocalFromCast?: (
    track: { id?: string; title?: string; artist?: string } | null,
    opts?: { queueIndex?: number; positionMS?: number },
  ) => void;
}

function normalizeDevices(raw: unknown, via: 'phone' | 'nas'): CastDevice[] {
  if (!Array.isArray(raw)) return [];
  const out: CastDevice[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const obj = item as Partial<CastDevice>;
    if (!obj.id || !obj.name) continue;
    out.push({
      id: String(obj.id),
      name: String(obj.name),
      manufacturer: String(obj.manufacturer || ''),
      model: String(obj.model || ''),
      host: String(obj.host || ''),
      location: String(obj.location || ''),
      last_seen_at: Number(obj.last_seen_at || 0),
      via,
    });
  }
  return out;
}

function normalizeStatus(raw: unknown, via: 'phone' | 'nas'): CastStatus | null {
  if (!raw || typeof raw !== 'object') return null;
  const st = raw as Partial<CastStatus>;
  return {
    active: Boolean(st.active),
    device: st.device ? { ...st.device, via: st.device.via || via } : undefined,
    state: String(st.state || 'STOPPED'),
    track: st.track,
    queue_index: Number(st.queue_index || 0),
    queue_length: Number(st.queue_length || 0),
    position_sec: Number(st.position_sec || 0),
    duration_sec: Number(st.duration_sec || 0),
    volume: Number.isFinite(Number(st.volume)) ? Number(st.volume) : 50,
    last_error: st.last_error ? String(st.last_error) : undefined,
    via,
  };
}

export const CastSheet: React.FC<CastSheetProps> = ({
  open,
  onClose,
  currentTrack,
  queue,
  onPauseLocal,
  onStatusChange,
  onSyncCastTrack,
  onResumeLocalFromCast,
}) => {
  const nativeInfo = useMemo(() => getNativeInfo(), []);
  const nativeBridge = useMemo(() => getNativeBridge(), []);
  const supportsPhoneCast = Boolean(
    nativeInfo?.supportsPhoneCast && nativeBridge?.castDiscover,
  );
  const showAndroidUpgradeTip = Boolean(nativeInfo && !nativeInfo.supportsPhoneCast);

  const [phoneDevices, setPhoneDevices] = useState<CastDevice[]>([]);
  const [nasDevices, setNasDevices] = useState<CastDevice[]>([]);
  const [nasBlocked, setNasBlocked] = useState(false);
  const [phoneStatus, setPhoneStatus] = useState<CastStatus | null>(null);
  const [nasStatus, setNasStatus] = useState<CastStatus | null>(null);
  const [scanning, setScanning] = useState(false);
  const [castingId, setCastingId] = useState<string | null>(null);
  const [error, setError] = useState('');

  const castTimeoutRef = useRef<number | null>(null);
  const onStatusChangeRef = useRef(onStatusChange);
  const onSyncCastTrackRef = useRef(onSyncCastTrack);
  onStatusChangeRef.current = onStatusChange;
  onSyncCastTrackRef.current = onSyncCastTrack;

  const clearCastTimeout = useCallback(() => {
    if (castTimeoutRef.current !== null) {
      window.clearTimeout(castTimeoutRef.current);
      castTimeoutRef.current = null;
    }
  }, []);

  useEffect(() => () => clearCastTimeout(), [clearCastTimeout]);

  // Merge phone + NAS devices, deduplicating by host || id with phone priority.
  const devices = useMemo<CastDevice[]>(() => {
    const seen = new Set<string>();
    const merged: CastDevice[] = [];
    const pushList = (list: CastDevice[], via: 'phone' | 'nas') => {
      for (const dev of list) {
        const key = (dev.host || dev.id).trim().toLowerCase();
        if (!key || seen.has(key)) continue;
        seen.add(key);
        merged.push({ ...dev, via });
      }
    };
    if (supportsPhoneCast) {
      pushList(phoneDevices, 'phone');
    }
    pushList(nasDevices, 'nas');
    return merged;
  }, [supportsPhoneCast, phoneDevices, nasDevices]);

  // Active status prefers live phone cast if active, else live NAS cast.
  const status = useMemo<CastStatus | null>(() => {
    if (phoneStatus?.active) return phoneStatus;
    if (nasStatus?.active) return nasStatus;
    return phoneStatus || nasStatus;
  }, [phoneStatus, nasStatus]);

  useEffect(() => {
    if (status) {
      onStatusChangeRef.current?.(status);
      if (status.active && status.track) {
        onSyncCastTrackRef.current?.(status.track, {
          queueIndex: status.queue_index,
          positionMS: Math.max(0, (status.position_sec || 0) * 1000),
          durationMS: Math.max(0, (status.duration_sec || 0) * 1000),
        });
      }
    }
  }, [status]);

  // Subscribe to native Android DLNA cast events while mounted.
  useEffect(() => {
    if (!supportsPhoneCast) return;
    return subscribeNativeAudioEvents((ev) => {
      if (ev.type === 'castDevices') {
        setPhoneDevices(normalizeDevices(ev.devices, 'phone'));
        if (ev.error) {
          setError(ev.error);
        }
        return;
      }
      if (ev.type === 'castStatus') {
        const nextSt = normalizeStatus(ev.status, 'phone');
        if (nextSt) {
          setPhoneStatus(nextSt);
        }
        if (ev.error) {
          setError(ev.error);
        }
        clearCastTimeout();
        setCastingId(null);
      }
    });
  }, [supportsPhoneCast, clearCastTimeout]);

  const readInitialNativeCast = useCallback(() => {
    if (!supportsPhoneCast || !nativeBridge) return;
    try {
      const rawDevices = nativeBridge.castGetDevices?.();
      if (rawDevices) {
        setPhoneDevices(normalizeDevices(JSON.parse(rawDevices), 'phone'));
      }
    } catch {
      // Ignore malformed cached device JSON.
    }
    try {
      const rawStatus = nativeBridge.castGetStatus?.();
      if (rawStatus) {
        const st = normalizeStatus(JSON.parse(rawStatus), 'phone');
        if (st) setPhoneStatus(st);
      }
    } catch {
      // Ignore malformed status JSON.
    }
  }, [supportsPhoneCast, nativeBridge]);

  const refreshDevices = useCallback(
    async (forceScan: boolean) => {
      setScanning(true);
      setError('');

      if (supportsPhoneCast && nativeBridge) {
        readInitialNativeCast();
        try {
          nativeBridge.castDiscover?.();
        } catch {
          // Ignore transient native discover bridge errors.
        }
      }

      try {
        const [dRes, sRes] = await Promise.all([
          api.castDevices(forceScan),
          api.castStatus(),
        ]);
        setNasBlocked(false);
        setNasDevices(normalizeDevices(dRes.devices || [], 'nas'));
        const nasSt = normalizeStatus(sRes, 'nas');
        if (nasSt) setNasStatus(nasSt);
      } catch (err) {
        const msg = err instanceof Error ? err.message : '';
        const isLanRestricted = msg.includes('局域网') || msg.includes('403') || msg.includes('Forbidden');
        if (isLanRestricted) {
          setNasBlocked(true);
          setNasDevices([]);
          setNasStatus(null);
        } else if (!supportsPhoneCast) {
          setError(msg || '扫描局域网音箱失败');
        }
      } finally {
        setScanning(false);
      }
    },
    [supportsPhoneCast, nativeBridge, readInitialNativeCast],
  );

  useEffect(() => {
    if (!open) return;
    void refreshDevices(false);
  }, [open, refreshDevices]);

  // Poll live cast status while CastSheet is open OR while a remote cast session is active
  // (pauses automatically when app is backgrounded to avoid battery drain).
  const shouldPollCast = open || Boolean(nasStatus?.active) || Boolean(phoneStatus?.active);
  useEffect(() => {
    if (!shouldPollCast) return;
    const pollOnce = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      if (!nasBlocked && (open || nasStatus?.active)) {
        void api
          .castStatus()
          .then((s) => {
            const nasSt = normalizeStatus(s, 'nas');
            if (nasSt) setNasStatus(nasSt);
          })
          .catch(() => {});
      }
      if (supportsPhoneCast && nativeBridge?.castGetStatus && (open || phoneStatus?.active)) {
        try {
          const raw = nativeBridge.castGetStatus();
          if (raw) {
            const st = normalizeStatus(JSON.parse(raw), 'phone');
            if (st) setPhoneStatus(st);
          }
        } catch {
          // Ignore transient bridge errors.
        }
      }
    };
    const onVisibility = () => {
      if (!document.hidden) pollOnce();
    };
    const timer = window.setInterval(pollOnce, 3000);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [
    shouldPollCast,
    open,
    nasBlocked,
    nasStatus?.active,
    phoneStatus?.active,
    supportsPhoneCast,
    nativeBridge,
  ]);

  const handleSelectDevice = async (dev: CastDevice) => {
    if (!currentTrack) {
      setError('请先选择一首歌曲再投送');
      return;
    }
    setCastingId(dev.id);
    setError('');
    try {
      onPauseLocal();

      if (dev.via === 'phone' && supportsPhoneCast && nativeBridge?.castPlay) {
        if (nasStatus?.active) {
          void api.castControl('stop').catch(() => {});
        }
        let targetTrack = currentTrack;
        if (targetTrack.id.startsWith('cat_')) {
          const prep = await api.castPrepare(targetTrack.id);
          if (prep?.track) {
            targetTrack = prep.track;
          }
        }
        const trackItem = toNativeTrackItem(targetTrack, false);
        const sourceQueue = queue.length > 0 ? queue : [targetTrack];
        const queueItems = sourceQueue.map((t) =>
          t.id === currentTrack.id ? trackItem : toNativeTrackItem(t, false),
        );
        if (!queueItems.some((item) => item.id === trackItem.id)) {
          queueItems.unshift(trackItem);
        }
        clearCastTimeout();
        castTimeoutRef.current = window.setTimeout(() => {
          castTimeoutRef.current = null;
          setCastingId(null);
        }, 6000);
        nativeBridge.castPlay(
          dev.id,
          JSON.stringify(trackItem),
          JSON.stringify(queueItems),
        );
        return;
      }

      if (phoneStatus?.active && nativeBridge?.castControl) {
        try {
          nativeBridge.castControl('stop', 0);
        } catch {
          // Ignore stop errors when switching back to NAS cast.
        }
      }
      const res = await api.castPlay({
        device_id: dev.id,
        track_id: currentTrack.id,
        queue_ids: queue.map((t) => t.id),
      });
      const nasSt = normalizeStatus(res, 'nas');
      if (nasSt) setNasStatus(nasSt);
      setCastingId(null);
    } catch (err) {
      clearCastTimeout();
      setError(err instanceof Error ? err.message : '投送到设备失败');
      setCastingId(null);
    }
  };

  const handleControl = async (action: string, value = 0) => {
    setError('');
    const handoffTrack = action === 'stop' ? status?.track || null : null;
    const handoffIndex = action === 'stop' ? status?.queue_index : undefined;
    const handoffPosMS = action === 'stop' ? Math.max(0, (status?.position_sec || 0) * 1000) : 0;
    try {
      if (status?.via === 'phone' && nativeBridge?.castControl) {
        nativeBridge.castControl(action, Math.round(value));
        if (action === 'stop') {
          setPhoneStatus((prev) => (prev ? { ...prev, active: false, state: 'STOPPED' } : prev));
          onResumeLocalFromCast?.(handoffTrack, {
            queueIndex: handoffIndex,
            positionMS: handoffPosMS,
          });
          onClose();
        }
        return;
      }
      const res = await api.castControl(action, value);
      const nasSt = normalizeStatus(res, 'nas');
      if (nasSt) setNasStatus(nasSt);
      if (action === 'stop') {
        onResumeLocalFromCast?.(handoffTrack, {
          queueIndex: handoffIndex,
          positionMS: handoffPosMS,
        });
        onClose();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '设备控制失败');
    }
  };

  if (!open) return null;

  const isPlaying = status?.state === 'PLAYING' || status?.state === 'TRANSITIONING';

  return (
    <div
      className="fixed inset-0 z-[70] flex items-end justify-center bg-black/65 sm:items-center"
      onClick={onClose}
    >
      <div
        className="liquid-glass-sheet w-full max-w-md space-y-4 rounded-t-[28px] border border-white/[0.12] bg-[#141417]/95 p-5 shadow-[0_24px_70px_rgba(0,0,0,0.65)] sm:rounded-[28px]"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2">
            <Cast className={`h-4 w-4 ${status?.active ? 'text-[#FA2D48]' : 'text-white/80'}`} />
            <h3 className="text-[15px] font-semibold text-[#F5F5F7]">投放到音箱 / 电视</h3>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={scanning}
              onClick={() => void refreshDevices(true)}
              className="flex h-8 w-8 items-center justify-center rounded-full bg-white/[0.06] text-white/70 transition hover:bg-white/[0.12] hover:text-white disabled:opacity-50"
              title="重新扫描局域网设备"
              aria-label="重新扫描局域网设备"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${scanning ? 'animate-spin' : ''}`} />
            </button>
            <button
              type="button"
              onClick={onClose}
              className="flex h-8 w-8 items-center justify-center rounded-full bg-white/[0.06] text-white/70 transition hover:bg-white/[0.12] hover:text-white"
              aria-label="关闭"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {error && (
          <div className="rounded-xl border border-[#FA2D48]/30 bg-[#FA2D48]/10 px-3 py-2 text-[12px] text-[#FF9DAA]">
            {error}
          </div>
        )}

        {status?.active && status.device && (
          <div className="space-y-3 rounded-2xl border border-[#FA2D48]/30 bg-[#FA2D48]/[0.08] p-4">
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="flex items-center gap-1.5 text-[12px] font-medium text-[#FF9DAA]">
                  <span className="truncate">正在投放到 {status.device.name}</span>
                  <span
                    className={`shrink-0 rounded-full px-1.5 py-0.5 text-[10px] font-medium ${
                      status.via === 'phone'
                        ? 'bg-emerald-500/15 text-emerald-300'
                        : 'bg-white/[0.1] text-white/70'
                    }`}
                  >
                    {status.via === 'phone' ? '手机直连' : 'NAS 投放'}
                  </span>
                </div>
                <div className="mt-0.5 truncate text-[13.5px] font-medium text-white">
                  {status.track?.title || '准备中…'}
                </div>
                {status.track?.artist && (
                  <div className="truncate text-[11.5px] text-white/55">{status.track.artist}</div>
                )}
              </div>
              <button
                type="button"
                onClick={() => void handleControl('stop')}
                className="shrink-0 rounded-full bg-white/[0.1] px-3 py-1 text-[11px] font-medium text-white/85 transition hover:bg-white/[0.18]"
              >
                切回本机
              </button>
            </div>

            <div className="flex items-center justify-center gap-4">
              <button
                type="button"
                onClick={() => void handleControl('prev')}
                className="flex h-9 w-9 items-center justify-center rounded-full bg-white/[0.08] text-white/80 transition hover:bg-white/[0.16] hover:text-white"
                aria-label="上一首"
              >
                <SkipBack className="h-4 w-4 fill-current" />
              </button>
              <button
                type="button"
                onClick={() => void handleControl(isPlaying ? 'pause' : 'resume')}
                className="flex h-11 w-11 items-center justify-center rounded-full bg-white text-black transition hover:scale-[1.04]"
                aria-label={isPlaying ? '暂停' : '播放'}
              >
                {isPlaying ? (
                  <Pause className="h-5 w-5 fill-current" />
                ) : (
                  <Play className="ml-0.5 h-5 w-5 fill-current" />
                )}
              </button>
              <button
                type="button"
                onClick={() => void handleControl('next')}
                className="flex h-9 w-9 items-center justify-center rounded-full bg-white/[0.08] text-white/80 transition hover:bg-white/[0.16] hover:text-white"
                aria-label="下一首"
              >
                <SkipForward className="h-4 w-4 fill-current" />
              </button>
            </div>

            <div className="flex items-center gap-2.5">
              <Volume2 className="h-4 w-4 shrink-0 text-white/60" />
              <input
                type="range"
                min={0}
                max={100}
                value={status.volume}
                onChange={(e) => {
                  const v = Number(e.target.value);
                  if (status.via === 'phone') {
                    setPhoneStatus((prev) => (prev ? { ...prev, volume: v } : prev));
                  } else {
                    setNasStatus((prev) => (prev ? { ...prev, volume: v } : prev));
                  }
                }}
                onMouseUp={(e) =>
                  void handleControl('volume', Number((e.target as HTMLInputElement).value))
                }
                onTouchEnd={(e) =>
                  void handleControl('volume', Number((e.target as HTMLInputElement).value))
                }
                className="xm-slider flex-1"
                aria-label="设备音量"
              />
              <span className="w-8 text-right font-mono text-[11px] tabular-nums text-white/60">
                {status.volume}%
              </span>
            </div>
          </div>
        )}

        <div className="space-y-2">
          <div className="text-[11.5px] font-medium text-white/45">
            局域网可用设备（DLNA / 小爱音箱）
          </div>
          {scanning && devices.length === 0 ? (
            <div className="flex items-center justify-center py-8 text-xs text-white/45">
              <Loader2 className="mr-2 h-4 w-4 animate-spin" />
              正在扫描局域网设备…
            </div>
          ) : devices.length === 0 ? (
            <div className="rounded-2xl border border-dashed border-white/[0.1] px-4 py-8 text-center text-xs leading-relaxed text-white/45">
              {nasBlocked
                ? supportsPhoneCast
                  ? '外网访问已自动禁用家庭音箱投放；当前仅扫描手机所在 Wi‑Fi 的音箱，暂未发现设备'
                  : '出于安全考虑，家庭音箱投放仅限连接家庭局域网时使用'
                : '暂未发现 DLNA 音箱或电视，点击右上角重新扫描'}
            </div>
          ) : (
            <div className="divide-y divide-white/[0.06] overflow-hidden rounded-2xl border border-white/[0.08] bg-white/[0.03]">
              {devices.map((dev) => {
                const isActive =
                  status?.active &&
                  status.device?.id === dev.id &&
                  (status.via || 'nas') === (dev.via || 'nas');
                const busy = castingId === dev.id;
                const isPhone = dev.via === 'phone';
                return (
                  <button
                    key={`${dev.via || 'nas'}:${dev.id}`}
                    type="button"
                    disabled={Boolean(castingId)}
                    onClick={() => void handleSelectDevice(dev)}
                    className="flex min-h-[56px] w-full items-center gap-3 px-3.5 py-2.5 text-left transition hover:bg-white/[0.07] disabled:opacity-60"
                  >
                    <div
                      className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-full ${
                        isActive
                          ? 'bg-[#FA2D48]/20 text-[#FA2D48]'
                          : 'bg-white/[0.07] text-white/70'
                      }`}
                    >
                      {busy ? (
                        <Loader2 className="h-4 w-4 animate-spin" />
                      ) : (
                        <Speaker className="h-4 w-4" />
                      )}
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-[13.5px] font-medium text-[#F5F5F7]">
                          {dev.name}
                        </span>
                        <span
                          className={`shrink-0 rounded-full px-1.5 py-0.5 text-[10px] font-medium ${
                            isPhone
                              ? 'bg-emerald-500/15 text-emerald-300'
                              : 'bg-white/[0.08] text-white/55'
                          }`}
                        >
                          {isPhone ? '手机直连' : 'NAS 投放'}
                        </span>
                      </div>
                      <div className="truncate text-[11px] text-white/45">
                        {[dev.manufacturer, dev.model, dev.host].filter(Boolean).join(' · ')}
                      </div>
                    </div>
                    {isActive && (
                      <span className="shrink-0 rounded-full bg-[#FA2D48]/20 px-2 py-0.5 text-[10.5px] font-medium text-[#FF9DAA]">
                        投放中
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}

          {showAndroidUpgradeTip && (
            <p className="pt-1 text-center text-[11px] text-white/45">
              升级到 Android v1.3.0 可支持手机直连发现当前 Wi-Fi 音箱
            </p>
          )}
        </div>
      </div>
    </div>
  );
};
