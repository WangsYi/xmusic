import React, { useEffect, useMemo, useRef, useState } from 'react';

interface WaveformBarProps {
  waveformJSON?: string;
  seed: string;
  progressPct: number;
  durationMS?: number;
  currentMS?: number;
  onSeekPct: (ratio: number) => void;
}

function fallbackBars(seed: string, count = 68): number[] {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  const bars: number[] = [];
  for (let i = 0; i < count; i++) {
    h ^= h << 13;
    h ^= h >>> 17;
    h ^= h << 5;
    const norm = Math.abs(h % 100) / 100;
    const envelope = 0.28 + 0.62 * Math.sin((i / (count - 1)) * Math.PI);
    const wave = 0.8 + 0.2 * Math.sin(i * 0.42);
    bars.push(Math.max(0.14, Math.min(1, (norm * 0.72 + 0.28) * envelope * wave)));
  }
  return bars;
}

function resampleBars(values: number[], target: number): number[] {
  if (values.length <= target) return values;
  const out: number[] = [];
  const step = values.length / target;
  for (let i = 0; i < target; i++) {
    const start = Math.floor(i * step);
    const end = Math.max(start + 1, Math.floor((i + 1) * step));
    let sum = 0;
    for (let j = start; j < end && j < values.length; j++) sum += values[j];
    out.push(sum / (end - start));
  }
  return out;
}

export const WaveformBar: React.FC<WaveformBarProps> = ({
  waveformJSON,
  seed,
  progressPct,
  durationMS,
  currentMS,
  onSeekPct,
}) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [hoverRatio, setHoverRatio] = useState<number | null>(null);
  const [dragRatio, setDragRatio] = useState<number | null>(null);
  const draggingRef = useRef(false);

  useEffect(() => {
    draggingRef.current = false;
    setDragRatio(null);
    setHoverRatio(null);
  }, [durationMS, seed]);

  const bars = useMemo(() => {
    if (waveformJSON) {
      try {
        const parsed = JSON.parse(waveformJSON);
        if (Array.isArray(parsed) && parsed.length >= 20) {
          const clean = parsed.map((v) => Math.max(0.1, Math.min(1, Number(v) || 0.1)));
          return resampleBars(clean, 68);
        }
      } catch {
        // fallback below
      }
    }
    return fallbackBars(seed, 68);
  }, [waveformJSON, seed]);

  const computeRatio = (clientX: number) => {
    const el = containerRef.current;
    if (!el) return 0;
    const rect = el.getBoundingClientRect();
    if (rect.width <= 0) return 0;
    return Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
  };

  const basePct =
    currentMS !== undefined && currentMS <= 0
      ? 0
      : Math.max(0, Math.min(100, Number.isFinite(progressPct) ? progressPct : 0));
  const displayPct =
    dragRatio !== null ? Math.max(0, Math.min(100, dragRatio * 100)) : basePct;
  const hoverPct = hoverRatio !== null ? hoverRatio * 100 : null;

  return (
    <div
      ref={containerRef}
      role="slider"
      tabIndex={0}
      aria-label="音频波形进度条"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(displayPct)}
      onPointerDown={(e) => {
        draggingRef.current = true;
        e.currentTarget.setPointerCapture(e.pointerId);
        const ratio = computeRatio(e.clientX);
        setDragRatio(ratio);
        onSeekPct(ratio);
      }}
      onPointerMove={(e) => {
        const ratio = computeRatio(e.clientX);
        setHoverRatio(ratio);
        if (draggingRef.current) {
          setDragRatio(ratio);
          onSeekPct(ratio);
        }
      }}
      onPointerUp={(e) => {
        draggingRef.current = false;
        setDragRatio(null);
        if (e.currentTarget.hasPointerCapture(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
        }
      }}
      onPointerCancel={() => {
        draggingRef.current = false;
        setDragRatio(null);
      }}
      onPointerLeave={() => {
        draggingRef.current = false;
        setDragRatio(null);
        setHoverRatio(null);
      }}
      onKeyDown={(e) => {
        if (e.key === 'ArrowRight') {
          e.preventDefault();
          onSeekPct(Math.min(1, displayPct / 100 + 0.05));
        } else if (e.key === 'ArrowLeft') {
          e.preventDefault();
          onSeekPct(Math.max(0, displayPct / 100 - 0.05));
        }
      }}
      className="group flex h-11 w-full cursor-pointer items-center gap-[2.5px] select-none touch-none focus:outline-none"
    >
      {bars.map((amp, idx) => {
        const barPct = ((idx + 0.5) / bars.length) * 100;
        const played = displayPct > 0 && barPct <= displayPct;
        const inHoverPreview =
          hoverPct !== null &&
          ((hoverPct > displayPct && barPct > displayPct && barPct <= hoverPct) ||
            (hoverPct < displayPct && barPct >= hoverPct && barPct <= displayPct));

        let colorClass = 'bg-white/[0.22]';
        if (played) colorClass = 'bg-white/95';
        if (inHoverPreview) {
          colorClass = played ? 'bg-white/65' : 'bg-white/50';
        }

        return (
          <div
            key={idx}
            className={`flex-1 rounded-full transition-colors duration-100 ${colorClass}`}
            style={{
              height: `${Math.max(12, Math.round(amp * 100))}%`,
              minHeight: '3px',
            }}
          />
        );
      })}
    </div>
  );
};
