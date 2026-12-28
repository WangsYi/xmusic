export interface ParsedLyricLine {
  time_ms: number;
  text: string;
  trans: string;
}

export interface ActiveLyricSnapshot {
  active_line_index: number;
  current_line: string;
  current_trans: string;
  next_line: string;
  line_progress: number;
}

const TIMESTAMP_GLOBAL_RE = /\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]/g;
const OFFSET_TAG_RE = /^\[offset:\s*([+-]?\d+)\s*\]$/i;
const METADATA_TAG_RE = /^\[[a-zA-Z]+:[^\]]*\]$/;
const INLINE_WORD_TS_RE = /<\d{1,3}:\d{2}(?:[.:]\d{1,3})?>/g;

function parseTimestampMs(minStr: string, secStr: string, fracStr?: string): number {
  const min = Number(minStr);
  const sec = Number(secStr);
  const ms = fracStr ? Number(fracStr.padEnd(3, '0').slice(0, 3)) : 0;
  return (min * 60 + sec) * 1000 + ms;
}

function cleanLyricText(raw: string): string {
  const stripped = raw.replace(INLINE_WORD_TS_RE, '').trim();
  if (!stripped || stripped === '//') return '';
  return stripped;
}

/**
 * Parse a single LRC or plain-text lyric document into normalized entries.
 * Supports multi-timestamp lines (`[00:12.34][01:23.45]Text`), `[offset:±ms]`,
 * and enhanced inline `<mm:ss.xx>` tags.
 */
export function parseLRC(raw?: string | null): ParsedLyricLine[] {
  if (!raw || !raw.trim()) return [];

  const normalized = raw.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  const rawLines = normalized.split('\n');

  let offsetMs = 0;
  const synced: Array<{ time_ms: number; text: string; order: number }> = [];
  const plain: Array<{ text: string; order: number }> = [];
  let order = 0;

  for (const line of rawLines) {
    const trimmed = line.trim();
    if (!trimmed) continue;

    const offsetMatch = trimmed.match(OFFSET_TAG_RE);
    if (offsetMatch) {
      const parsedOffset = Number(offsetMatch[1]);
      if (Number.isFinite(parsedOffset)) {
        offsetMs = parsedOffset;
      }
      continue;
    }

    TIMESTAMP_GLOBAL_RE.lastIndex = 0;
    const timestamps: number[] = [];
    let lastMatchEnd = 0;
    let match: RegExpExecArray | null;

    while ((match = TIMESTAMP_GLOBAL_RE.exec(trimmed)) !== null) {
      timestamps.push(parseTimestampMs(match[1], match[2], match[3]));
      lastMatchEnd = match.index + match[0].length;
    }

    if (timestamps.length > 0) {
      const text = cleanLyricText(trimmed.slice(lastMatchEnd));
      if (!text) continue;
      for (const ts of timestamps) {
        synced.push({
          time_ms: Math.max(0, ts - offsetMs),
          text,
          order: order++,
        });
      }
      continue;
    }

    if (METADATA_TAG_RE.test(trimmed)) {
      continue;
    }

    const text = cleanLyricText(trimmed);
    if (text) {
      plain.push({ text, order: order++ });
    }
  }

  if (synced.length > 0) {
    synced.sort((a, b) => (a.time_ms !== b.time_ms ? a.time_ms - b.time_ms : a.order - b.order));
    return synced.map((item) => ({
      time_ms: item.time_ms,
      text: item.text,
      trans: '',
    }));
  }

  return plain.map((item) => ({
    time_ms: -1,
    text: item.text,
    trans: '',
  }));
}

/**
 * Collapse inline bilingual LRC lines that share the exact same non-zero timestamp
 * (e.g. `[00:24.10]Original\n[00:24.10]Translation`) when no separate translation
 * document is supplied.
 */
function collapseInlineBilingual(lines: ParsedLyricLine[]): ParsedLyricLine[] {
  if (lines.length < 4) return lines;

  let dupPairs = 0;
  for (let i = 0; i + 1 < lines.length; i++) {
    if (
      lines[i].time_ms > 0 &&
      lines[i].time_ms === lines[i + 1].time_ms &&
      lines[i].text !== lines[i + 1].text
    ) {
      dupPairs++;
      i++;
    }
  }

  if (dupPairs < 2 || dupPairs * 2 < lines.length * 0.25) {
    return lines;
  }

  const merged: ParsedLyricLine[] = [];
  for (let i = 0; i < lines.length; i++) {
    const cur = lines[i];
    const next = lines[i + 1];
    if (next && cur.time_ms > 0 && cur.time_ms === next.time_ms && cur.text !== next.text) {
      merged.push({
        time_ms: cur.time_ms,
        text: cur.text,
        trans: next.text,
      });
      i++;
    } else {
      merged.push(cur);
    }
  }
  return merged;
}

/**
 * Parse LRC lyrics and optionally merge a translation LRC document by timestamp
 * (with ±600ms tolerance) or 1:1 line order for unsynced lyrics.
 */
export function parseMergedLRC(
  content?: string | null,
  translation?: string | null,
): ParsedLyricLine[] {
  const base = parseLRC(content);
  if (base.length === 0) return [];

  const hasSeparateTrans = Boolean(translation && translation.trim());
  if (!hasSeparateTrans) {
    return collapseInlineBilingual(base);
  }

  const transLines = parseLRC(translation);
  if (transLines.length === 0) return base;

  const baseSynced = base.some((l) => l.time_ms >= 0);
  const transSynced = transLines.some((l) => l.time_ms >= 0);

  if (baseSynced && transSynced) {
    let cursor = 0;
    return base.map((line) => {
      if (line.time_ms < 0) return line;
      while (cursor + 1 < transLines.length && transLines[cursor].time_ms < line.time_ms - 600) {
        cursor++;
      }
      let bestIdx = -1;
      let bestDiff = 601;
      const start = Math.max(0, cursor - 1);
      const end = Math.min(transLines.length, cursor + 4);
      for (let k = start; k < end; k++) {
        const candidate = transLines[k];
        if (candidate.time_ms < 0) continue;
        const diff = Math.abs(candidate.time_ms - line.time_ms);
        if (diff < bestDiff) {
          bestDiff = diff;
          bestIdx = k;
        }
      }
      if (bestIdx >= 0) {
        const matched = transLines[bestIdx].text;
        if (matched && matched !== line.text) {
          return { ...line, trans: matched };
        }
      }
      return line;
    });
  }

  if (base.length === transLines.length) {
    return base.map((line, i) => ({
      ...line,
      trans: transLines[i].text && transLines[i].text !== line.text ? transLines[i].text : '',
    }));
  }

  return base;
}

/**
 * Compute active line index, text, translation, next line, and normalized karaoke
 * line progress `[0, 1]` for a given playback timestamp `currentMs`.
 */
export function findActiveLyricState(
  lines: ReadonlyArray<ParsedLyricLine>,
  currentMs: number,
  durationMs = 0,
): ActiveLyricSnapshot {
  if (!lines.length || !lines.some((l) => l.time_ms >= 0)) {
    return {
      active_line_index: -1,
      current_line: '',
      current_trans: '',
      next_line: lines[0]?.text ?? '',
      line_progress: 0,
    };
  }

  const pos = Math.max(0, Number.isFinite(currentMs) ? currentMs : 0);

  // Binary search for last line with time_ms <= pos
  let lo = 0;
  let hi = lines.length - 1;
  let activeIdx = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >>> 1;
    const t = lines[mid].time_ms;
    if (t >= 0 && t <= pos) {
      activeIdx = mid;
      lo = mid + 1;
    } else if (t < 0) {
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }

  if (activeIdx < 0) {
    return {
      active_line_index: -1,
      current_line: '',
      current_trans: '',
      next_line: lines[0]?.text ?? '',
      line_progress: 0,
    };
  }

  const current = lines[activeIdx];
  const next = activeIdx + 1 < lines.length ? lines[activeIdx + 1] : null;
  const startMs = current.time_ms;

  let endMs: number;
  if (next && next.time_ms > startMs) {
    endMs = next.time_ms;
  } else if (durationMs > startMs) {
    endMs = Math.min(durationMs, startMs + 8000);
  } else {
    endMs = startMs + 4500;
  }

  const span = Math.max(250, endMs - startMs);
  const progress = Math.max(0, Math.min(1, (pos - startMs) / span));

  return {
    active_line_index: activeIdx,
    current_line: current.text,
    current_trans: current.trans,
    next_line: next?.text ?? '',
    line_progress: progress,
  };
}
