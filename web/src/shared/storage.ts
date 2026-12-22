/**
 * Device storage that never throws. Same keys and formats as before the rewrite:
 * `store` lists live under `arribo_store_v1:<key>`, and fall back to memory when
 * localStorage is disabled or full.
 */

const PREFIX = 'arribo_store_v1:';

function probe(): boolean {
  try {
    window.localStorage.setItem(`${PREFIX}__probe`, '1');
    window.localStorage.removeItem(`${PREFIX}__probe`);
    return true;
  } catch {
    return false;
  }
}

const memory = new Map<string, string>();

export interface StoredEntry {
  id: string;
}

export const store = {
  available: probe,

  /** The valid entries of the list at `key`, at most `maxEntries`; `fallback` when there is no list. */
  read<T extends StoredEntry>(key: string, fallback: T[], validate?: (entry: T) => unknown, maxEntries = 50): T[] {
    let raw: string | null = memory.get(key) ?? null;
    if (raw === null) {
      try { raw = window.localStorage.getItem(PREFIX + key); } catch { raw = null; }
    }
    let parsed: unknown;
    try { parsed = JSON.parse(raw || 'null'); } catch { parsed = null; }
    if (!Array.isArray(parsed)) return fallback;
    return (parsed as T[]).filter((entry) => {
      if (typeof entry !== 'object' || entry === null || typeof entry.id !== 'string' || !entry.id) return false;
      try { return validate ? validate(entry) !== false : true; } catch { return false; }
    }).slice(0, maxEntries);
  },

  write<T>(key: string, entries: readonly T[], limit = 50): T[] {
    const bounded = entries.slice(0, limit);
    const value = JSON.stringify(bounded);
    try {
      window.localStorage.setItem(PREFIX + key, value);
      memory.delete(key);
    } catch {
      memory.set(key, value);
      console.warn(`[TransitStore] localStorage quota exceeded for "${key}"; kept in memory`);
    }
    return bounded;
  },

  remove(key: string): void {
    memory.delete(key);
    try { window.localStorage.removeItem(PREFIX + key); } catch { /* nothing to remove */ }
  },
};

const secure = () => (location.protocol === 'https:' ? '; Secure' : '');

export const cookies = {
  get(name: string): string | null {
    try {
      const needle = `${encodeURIComponent(name)}=`;
      for (const part of document.cookie.split(';')) {
        const trimmed = part.trim();
        if (trimmed.startsWith(needle)) return decodeURIComponent(trimmed.slice(needle.length));
      }
    } catch { /* cookies blocked */ }
    return null;
  },
  set(name: string, value: string, maxAgeSec = 31536000): void {
    try {
      document.cookie = `${encodeURIComponent(name)}=${encodeURIComponent(value)}; path=/; max-age=${maxAgeSec}; SameSite=Lax${secure()}`;
    } catch { /* cookies blocked */ }
  },
  remove(name: string): void {
    try {
      document.cookie = `${encodeURIComponent(name)}=; path=/; max-age=0; SameSite=Lax${secure()}`;
    } catch { /* cookies blocked */ }
  },
  getJSON<T extends object>(name: string, fallback: T): T {
    const raw = cookies.get(name);
    if (!raw) return fallback;
    try {
      const parsed: unknown = JSON.parse(raw);
      return parsed && typeof parsed === 'object' ? (parsed as T) : fallback;
    } catch {
      return fallback;
    }
  },
  setJSON(name: string, value: unknown, maxAgeSec = 31536000): void {
    try {
      const serialized = JSON.stringify(value);
      if (encodeURIComponent(serialized).length > 3400) return;
      cookies.set(name, serialized, maxAgeSec);
    } catch { /* not serialisable */ }
  },
};
