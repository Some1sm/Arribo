/**
 * Safe versioned localStorage wrapper for Arribo! (window.TransitStore).
 * Never throws on disabled/broken storage; validates and bounds entries.
 */
(function (global) {
  'use strict';

  const PREFIX = 'arribo_store_v1:';

  function available() {
    try {
      const ls = global.localStorage;
      if (!ls || typeof ls.setItem !== 'function' || typeof ls.getItem !== 'function') return false;
      const probe = `${PREFIX}__probe`;
      ls.setItem(probe, '1');
      if (typeof ls.removeItem === 'function') ls.removeItem(probe);
      return true;
    } catch { return false; }
  }

  const memory = new Map();
  const usable = available();

  function get(key, fallback = null) {
    if (memory.has(key)) return memory.get(key);
    try {
      const value = global.localStorage?.getItem?.(key);
      return value === null || value === undefined ? fallback : value;
    } catch { return fallback; }
  }

  function set(key, value) {
    const str = String(value);
    if (!usable) { memory.set(key, str); return false; }
    try {
      global.localStorage.setItem(key, str);
      memory.delete(key);
      return true;
    } catch {
      memory.set(key, str);
      if (typeof console !== 'undefined' && console.warn) {
        console.warn(`[TransitStore] localStorage quota exceeded for "${key}"; kept in memory`);
      }
      return false;
    }
  }

  function removeKey(key) {
    memory.delete(key);
    try { global.localStorage?.removeItem?.(key); } catch {}
  }

  function getJSON(key, fallback = null) {
    const raw = get(key, null);
    if (raw === null || raw === '') return fallback;
    try {
      const parsed = JSON.parse(raw);
      return parsed === null || parsed === undefined ? fallback : parsed;
    } catch { return fallback; }
  }

  function setJSON(key, value) {
    try { return set(key, JSON.stringify(value)); } catch { return false; }
  }

  function remove(key) { removeKey(PREFIX + key); }

  function read(key, fallback, validate, maxEntries = 50) {
    let parsed;
    try { parsed = JSON.parse(get(PREFIX + key, null) || 'null'); } catch { parsed = null; }
    if (!Array.isArray(parsed)) return fallback;
    const valid = parsed.filter(entry => {
      if (typeof entry !== 'object' || entry === null || typeof entry.id !== 'string' || !entry.id) return false;
      try { return validate ? validate(entry) !== false : true; } catch { return false; }
    });
    return valid.slice(0, maxEntries);
  }

  function write(key, entries, limit = 50) {
    const bounded = entries.slice(0, limit);
    setJSON(PREFIX + key, bounded);
    return bounded;
  }

  const TransitStore = { available, read, write, remove, get, set, getJSON, setJSON, removeKey };
  global.TransitStore = Object.freeze(TransitStore);

  function readCookie(name) {
    try {
      const doc = global.document;
      if (!doc || typeof doc.cookie !== 'string') return null;
      const needle = encodeURIComponent(name) + '=';
      for (const part of doc.cookie.split(';')) {
        const trimmed = part.trim();
        if (trimmed.startsWith(needle)) {
          return decodeURIComponent(trimmed.slice(needle.length));
        }
      }
    } catch {}
    return null;
  }

  function writeCookie(name, value, maxAgeSec = 31536000) {
    try {
      const doc = global.document;
      if (!doc) return;
      const secure = global.location?.protocol === 'https:' ? '; Secure' : '';
      doc.cookie = `${encodeURIComponent(name)}=${encodeURIComponent(String(value))}; path=/; max-age=${maxAgeSec}; SameSite=Lax${secure}`;
    } catch {}
  }

  function removeCookie(name) {
    try {
      const doc = global.document;
      if (!doc) return;
      const secure = global.location?.protocol === 'https:' ? '; Secure' : '';
      doc.cookie = `${encodeURIComponent(name)}=; path=/; max-age=0; SameSite=Lax${secure}`;
    } catch {}
  }

  function getCookieJSON(name, fallback) {
    const raw = readCookie(name);
    if (!raw) return fallback;
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === 'object' ? parsed : fallback;
    } catch { return fallback; }
  }

  function setCookieJSON(name, value, maxAgeSec = 31536000) {
    try {
      const serialized = JSON.stringify(value);
      if (encodeURIComponent(serialized).length > 3400) return;
      writeCookie(name, serialized, maxAgeSec);
    } catch {}
  }

  global.TransitCookies = Object.freeze({
    get: readCookie,
    set: writeCookie,
    remove: removeCookie,
    getJSON: getCookieJSON,
    setJSON: setCookieJSON
  });
})(typeof window !== 'undefined' ? window : globalThis);
