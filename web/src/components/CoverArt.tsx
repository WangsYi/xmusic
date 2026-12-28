import React, { useEffect, useMemo, useState } from 'react';
import { coverUrl } from '../api/client';
import { getTrackAmbientPalette } from '../utils/ambientColor';

export interface CoverArtProps {
  src?: string | null;
  title?: string;
  seed?: string;
  className?: string;
  rounded?: 'sm' | 'md' | 'lg' | 'xl' | '2xl';
}

const ROUNDED_MAP: Record<NonNullable<CoverArtProps['rounded']>, string> = {
  sm: 'rounded-sm',
  md: 'rounded-md',
  lg: 'rounded-lg',
  xl: 'rounded-xl',
  '2xl': 'rounded-2xl',
};

function getMonogram(title?: string): string {
  const clean = (title || '').trim();
  if (!clean) return '♪';
  const ch = Array.from(clean)[0];
  return ch ? ch.toUpperCase() : '♪';
}

export function CoverArt({
  src,
  title,
  seed,
  className = '',
  rounded = 'lg',
}: CoverArtProps): React.JSX.Element {
  const resolved = useMemo(() => {
    if (!src || src === '/icon.svg') return '';
    const out = coverUrl(src);
    return out === '/icon.svg' ? '' : out;
  }, [src]);

  const [failed, setFailed] = useState(false);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    setFailed(false);
    setLoaded(false);
  }, [resolved]);

  const palette = useMemo(
    () => getTrackAmbientPalette(seed || title || resolved || 'xmusic'),
    [seed, title, resolved],
  );

  const monogram = useMemo(() => getMonogram(title), [title]);
  const showImage = Boolean(resolved) && !failed;

  return (
    <div
      className={`relative shrink-0 overflow-hidden select-none bg-[#18181b] ${ROUNDED_MAP[rounded]} ${className}`}
      style={{
        backgroundImage: `radial-gradient(circle at 24% 20%, ${palette[0]} 0%, transparent 62%), radial-gradient(circle at 82% 82%, ${palette[1]} 0%, transparent 58%), linear-gradient(145deg, ${palette[1]} 0%, ${palette[2]} 100%)`,
      }}
    >
      {/* Subtle vinyl-groove & brushed specular sheen for editorial fallback */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 opacity-35"
        style={{
          backgroundImage:
            'repeating-radial-gradient(circle at 50% 50%, rgba(255,255,255,0.06) 0px, rgba(255,255,255,0.06) 1px, transparent 1px, transparent 7px)',
        }}
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0"
        style={{
          backgroundImage:
            'linear-gradient(135deg, rgba(255,255,255,0.12) 0%, transparent 45%, rgba(0,0,0,0.28) 100%)',
        }}
      />

      {!showImage && (
        <div
          aria-hidden="true"
          className="absolute inset-0 flex items-center justify-center font-semibold tracking-tight text-white/45"
          style={{ fontSize: 'clamp(0.85rem, 36%, 4.25rem)' }}
        >
          {monogram}
        </div>
      )}

      {showImage && (
        <img
          src={resolved}
          alt={title || ''}
          loading="lazy"
          decoding="async"
          onLoad={() => setLoaded(true)}
          onError={() => setFailed(true)}
          className={`relative h-full w-full object-cover transition-opacity duration-300 ${
            loaded ? 'opacity-100' : 'opacity-0'
          }`}
        />
      )}
    </div>
  );
}
