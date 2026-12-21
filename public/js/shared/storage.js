/**
 * Safe versioned localStorage wrapper for Arribo! (window.TransitStore).
 * Never throws on disabled/broken storage; validates and bounds entries.
 */
(function (global) {
  'use strict';

  const PREFIX = 'arribo_store_v1:';

  function available() {
    try {
      const probe = `${PREFIX}__probe`;
      global.localStorage.setItem(probe, '1');
      global.localStorage.removeItem(probe);
      return true;
    } catch { return false; }
  }

  const memory = new Map();
  const usable = available();

  function readRaw(key) {
    if (memory.has(key)) return memory.get(key);
    if (!usable) return null;
    try { return global.localStorage.getItem(PREFIX + key); } catch { return null; }
  }

  function writeRaw(key, value) {
    if (!usable) { memory.set(key, value); return; }
    try {
      global.localStorage.setItem(PREFIX + key, value);
      memory.delete(key);
    } catch {
      memory.set(key, value);
      if (typeof console !== 'undefined' && console.warn) {
        console.warn(`[TransitStore] localStorage quota exceeded for "${key}"; kept in memory`);
      }
    }
  }

  function remove(key) {
    memory.delete(key);
    if (!usable) return;
    try { global.localStorage.removeItem(PREFIX + key); } catch {}
  }

  function read(key, fallback, validate, maxEntries = 50) {
    let parsed;
    try { parsed = JSON.parse(readRaw(key) || 'null'); } catch { parsed = null; }
    if (!Array.isArray(parsed)) return fallback;
    const valid = parsed.filter(entry => {
      if (typeof entry !== 'object' || entry === null || typeof entry.id !== 'string' || !entry.id) return false;
      try { return validate ? validate(entry) !== false : true; } catch { return false; }
    });
    return valid.slice(0, maxEntries);
  }

  function write(key, entries, limit = 50) {
    const bounded = entries.slice(0, limit);
    try { writeRaw(key, JSON.stringify(bounded)); } catch {}
    return bounded;
  }

  function readObject(key, fallback = null, validate = null) {
    let parsed;
    try { parsed = JSON.parse(readRaw(key) || 'null'); } catch { parsed = null; }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return fallback;
    try { return validate && validate(parsed) === false ? fallback : parsed; } catch { return fallback; }
  }

  function writeObject(key, value) {
    if (!value || typeof value !== 'object' || Array.isArray(value)) {
      remove(key);
      return null;
    }
    try { writeRaw(key, JSON.stringify(value)); } catch {}
    return value;
  }

  const TransitStore = { available, read, write, readObject, writeObject, remove };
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
