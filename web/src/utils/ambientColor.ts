import { coverUrl } from '../api/client';

/**
 * Curated warm cinematic palettes for Apple Music / 汽水沉浸流光风.
 * Order: [primary ambient glow, secondary warm highlight, deep base shadow].
 * Strictly excludes violet, purple, indigo, fuchsia, and cyan hues.
 */
const WARM_PALETTES: Array<[string, string, string]> = [
  ['#6e4326', '#3d4c54', '#16110e'], // Rainy amber & dusk slate
  ['#7a3e2e', '#4b2a22', '#170f0d'], // Terracotta & burnt espresso
  ['#5f2930', '#3d1f26', '#140c0f'], // Deep wine & velvet plum-free burgundy
  ['#6b4e2b', '#3a3123', '#15120d'], // Antique gold & cedar
  ['#36483e', '#24312b', '#0e1310'], // Pine charcoal & moss shadow
  ['#4e3e34', '#2e2621', '#13100e'], // Warm espresso & taupe
  ['#7c4d32', '#4a3022', '#17110d'], // Burnt sienna & toasted oak
  ['#3e4c56', '#263038', '#0f1316'], // Dusk slate & storm stone
  ['#6d342b', '#41251f', '#160d0b'], // Muted rust & roasted umber
  ['#5d4a33', '#352c22', '#13110e'], // Driftwood amber & charcoal
  ['#4a3529', '#5a2d28', '#140e0c'], // Mahogany & warm ember
  ['#3a4644', '#504231', '#101211'], // Rainy cedar & soft bronze
];

const paletteCache = new Map<string, [string, string, string]>();

function hashString(input: string): number {
  let h = 2166136261;
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

export function getTrackAmbientPalette(seed: string): [string, string, string] {
  const key = seed || 'xmusic';
  const idx = hashString(key) % WARM_PALETTES.length;
  return WARM_PALETTES[idx];
}

function rgbToHex(r: number, g: number, b: number): string {
  const clamp = (v: number) => Math.max(0, Math.min(255, Math.round(v)));
  return (
    '#' +
    [clamp(r), clamp(g), clamp(b)]
      .map((v) => v.toString(16).padStart(2, '0'))
      .join('')
  );
}

function rgbToHsl(r: number, g: number, b: number): [number, number, number] {
  const rn = r / 255;
  const gn = g / 255;
  const bn = b / 255;
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const l = (max + min) / 2;
  if (max === min) return [0, 0, l];
  const d = max - min;
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
  let h = 0;
  if (max === rn) h = ((gn - bn) / d + (gn < bn ? 6 : 0)) / 6;
  else if (max === gn) h = ((bn - rn) / d + 2) / 6;
  else h = ((rn - gn) / d + 4) / 6;
  return [h * 360, s, l];
}

function hslToRgb(h: number, s: number, l: number): [number, number, number] {
  const hn = ((h % 360) + 360) % 360 / 360;
  if (s === 0) {
    const v = l * 255;
    return [v, v, v];
  }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s;
  const p = 2 * l - q;
  const hue2rgb = (t: number) => {
    let tt = t;
    if (tt < 0) tt += 1;
    if (tt > 1) tt -= 1;
    if (tt < 1 / 6) return p + (q - p) * 6 * tt;
    if (tt < 1 / 2) return q;
    if (tt < 2 / 3) return p + (q - p) * (2 / 3 - tt) * 6;
    return p;
  };
  return [hue2rgb(hn + 1 / 3) * 255, hue2rgb(hn) * 255, hue2rgb(hn - 1 / 3) * 255];
}

/**
 * Keeps extracted colors refined and cinematic for dark frosted backgrounds:
 * gently tames overly saturated neon hues and shifts harsh violet/cyan into
 * softer dusk-slate or warm muted tones.
 */
function refineAmbientTone(r: number, g: number, b: number, targetL: number, maxS: number): string {
  let [h, s] = rgbToHsl(r, g, b);
  // Tame cyan (165-205) and violet/magenta (250-320) into muted dusk slate / warm wine
  if (h >= 245 && h <= 325) {
    h = h < 285 ? 218 : 346;
    s = Math.min(s, 0.28);
  } else if (h >= 165 && h <= 200 && s > 0.35) {
    h = 206;
    s = Math.min(s, 0.26);
  }
  const clampedS = Math.min(maxS, Math.max(0.08, s * 0.85));
  const [rr, gg, bb] = hslToRgb(h, clampedS, targetL);
  return rgbToHex(rr, gg, bb);
}

export async function extractCoverPalette(
  src?: string | null,
  seed?: string,
): Promise<[string, string, string]> {
  const fallback = getTrackAmbientPalette(seed || src || 'xmusic');
  if (!src || src === '/icon.svg') return fallback;

  const resolved = coverUrl(src);
  if (!resolved || resolved === '/icon.svg') return fallback;

  const cached = paletteCache.get(resolved);
  if (cached) return cached;

  return new Promise<[string, string, string]>((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.decoding = 'async';

    let settled = false;
    const finish = (palette: [string, string, string]) => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      resolve(palette);
    };

    const timer = window.setTimeout(() => finish(fallback), 3500);

    img.onerror = () => finish(fallback);
    img.onload = () => {
      try {
        const size = 24;
        const canvas = document.createElement('canvas');
        canvas.width = size;
        canvas.height = size;
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        if (!ctx) {
          finish(fallback);
          return;
        }
        ctx.drawImage(img, 0, 0, size, size);
        const { data } = ctx.getImageData(0, 0, size, size);

        // Simple 24-bin hue histogram weighted by saturation and mid-luminance
        const buckets: Array<{ w: number; r: number; g: number; b: number }> = Array.from(
          { length: 24 },
          () => ({ w: 0, r: 0, g: 0, b: 0 }),
        );
        let sumR = 0;
        let sumG = 0;
        let sumB = 0;
        let count = 0;

        for (let i = 0; i < data.length; i += 4) {
          const a = data[i + 3];
          if (a < 180) continue;
          const r = data[i];
          const g = data[i + 1];
          const b = data[i + 2];
          sumR += r;
          sumG += g;
          sumB += b;
          count++;

          const [h, s, l] = rgbToHsl(r, g, b);
          if (l < 0.08 || l > 0.92) continue;
          const midWeight = 1 - Math.abs(l - 0.5) * 1.4;
          const weight = (0.15 + s * 1.2) * Math.max(0.1, midWeight);
          const idx = Math.floor((h % 360) / 15) % 24;
          buckets[idx].w += weight;
          buckets[idx].r += r * weight;
          buckets[idx].g += g * weight;
          buckets[idx].b += b * weight;
        }

        if (count === 0) {
          finish(fallback);
          return;
        }

        const avgR = sumR / count;
        const avgG = sumG / count;
        const avgB = sumB / count;

        const ranked = buckets
          .map((bk, idx) => ({ ...bk, idx }))
          .filter((bk) => bk.w > 0.5)
          .sort((a, b) => b.w - a.w);

        const primaryBucket = ranked[0];
        const secondaryBucket = ranked.find(
          (bk) =>
            primaryBucket &&
            Math.min(
              Math.abs(bk.idx - primaryBucket.idx),
              24 - Math.abs(bk.idx - primaryBucket.idx),
            ) >= 3,
        );

        const pR = primaryBucket ? primaryBucket.r / primaryBucket.w : avgR;
        const pG = primaryBucket ? primaryBucket.g / primaryBucket.w : avgG;
        const pB = primaryBucket ? primaryBucket.b / primaryBucket.w : avgB;

        const sR = secondaryBucket ? secondaryBucket.r / secondaryBucket.w : avgR * 0.8 + pR * 0.2;
        const sG = secondaryBucket ? secondaryBucket.g / secondaryBucket.w : avgG * 0.8 + pG * 0.2;
        const sB = secondaryBucket ? secondaryBucket.b / secondaryBucket.w : avgB * 0.8 + pB * 0.2;

        const result: [string, string, string] = [
          refineAmbientTone(pR, pG, pB, 0.34, 0.42),
          refineAmbientTone(sR, sG, sB, 0.24, 0.34),
          refineAmbientTone(avgR, avgG, avgB, 0.08, 0.22),
        ];
        paletteCache.set(resolved, result);
        finish(result);
      } catch {
        finish(fallback);
      }
    };

    img.src = resolved;
  });
}
