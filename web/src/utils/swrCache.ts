const STORAGE_PREFIX = 'xm_swr_v1:';
const MAX_ENTRY_BYTES = 250 * 1024;
const MAX_PERSIST_ENTRIES = 64;

const memoryCache = new Map<string, unknown>();

function canUseStorage(): boolean {
  try {
    return typeof window !== 'undefined' && typeof window.localStorage !== 'undefined';
  } catch {
    return false;
  }
}

export function getSWRCache<T>(key: string): T | null {
  if (memoryCache.has(key)) {
    return memoryCache.get(key) as T;
  }
  if (!canUseStorage()) return null;
  try {
    const raw = window.localStorage.getItem(STORAGE_PREFIX + key);
    if (raw === null) return null;
    const parsed = JSON.parse(raw) as T;
    memoryCache.set(key, parsed);
    return parsed;
  } catch {
    return null;
  }
}

export function setSWRCache<T>(key: string, data: T, persist = true): void {
  memoryCache.set(key, data);
  if (!persist || !canUseStorage()) return;
  try {
    const serialized = JSON.stringify(data);
    if (!serialized || serialized.length > MAX_ENTRY_BYTES) return;
    const byteLen =
      typeof TextEncoder !== 'undefined'
        ? new TextEncoder().encode(serialized).length
        : serialized.length * 2;
    if (byteLen > MAX_ENTRY_BYTES) return;

    const fullKey = STORAGE_PREFIX + key;
    const existingKeys: string[] = [];
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (k && k.startsWith(STORAGE_PREFIX)) {
        existingKeys.push(k);
      }
    }
    if (!existingKeys.includes(fullKey) && existingKeys.length >= MAX_PERSIST_ENTRIES) {
      window.localStorage.removeItem(existingKeys[0]);
    }
    window.localStorage.setItem(fullKey, serialized);
  } catch {
    // QuotaExceededError or private mode: retain in-memory entry only
  }
}

export function invalidateSWRCache(prefix?: string): void {
  if (!prefix) {
    memoryCache.clear();
  } else {
    for (const k of Array.from(memoryCache.keys())) {
      if (k.startsWith(prefix)) {
        memoryCache.delete(k);
      }
    }
  }
  if (!canUseStorage()) return;
  try {
    const toRemove: string[] = [];
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (!k || !k.startsWith(STORAGE_PREFIX)) continue;
      const cacheKey = k.slice(STORAGE_PREFIX.length);
      if (!prefix || cacheKey.startsWith(prefix)) {
        toRemove.push(k);
      }
    }
    for (const k of toRemove) {
      window.localStorage.removeItem(k);
    }
  } catch {
    // Ignore storage access errors
  }
}
