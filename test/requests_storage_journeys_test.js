/**
 * test/requests_storage_journeys_test.js
 *
 * Offline vm.runInContext tests for:
 *  - public/js/requests.js (TransitRequest: cancellation, staleness, HTTP errors, 15s timeout)
 *  - public/js/storage.js (TransitStore & TransitCookies: disabled storage, quota fallback,
 *    corrupt JSON recovery, entry validation/bounds, 3400-byte cookie cap, Secure flag)
 *  - public/js/journeys.js (TransitJourneys: endpoint normalization, walking clamps,
 *    preference allowlisting, deduplication, rename/remove, SAVED_LIMIT & RECENT_LIMIT)
 */

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createFakeTimers() {
  let now = 0;
  let nextId = 1;
  const timers = new Map();

  function setTimeoutFake(fn, delay = 0) {
    const id = nextId++;
    timers.set(id, { id, fn, delay: Number(delay) || 0, fireAt: now + (Number(delay) || 0), cleared: false });
    return id;
  }

  function clearTimeoutFake(id) {
    const entry = timers.get(id);
    if (entry) {
      entry.cleared = true;
      timers.delete(id);
    }
  }

  function advanceBy(ms) {
    now += ms;
    while (true) {
      let earliest = null;
      for (const entry of timers.values()) {
        if (!entry.cleared && entry.fireAt <= now) {
          if (!earliest || entry.fireAt < earliest.fireAt || (entry.fireAt === earliest.fireAt && entry.id < earliest.id)) {
            earliest = entry;
          }
        }
      }
      if (!earliest) break;
      timers.delete(earliest.id);
      earliest.fn();
    }
  }

  function pendingCount() {
    return timers.size;
  }

  function pendingDelays() {
    return Array.from(timers.values()).map((t) => t.delay);
  }

  return { setTimeout: setTimeoutFake, clearTimeout: clearTimeoutFake, advanceBy, pendingCount, pendingDelays };
}

function createDeferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function flushMicrotasks(turns = 6) {
  let p = Promise.resolve();
  for (let i = 0; i < turns; i++) p = p.then(() => {});
  return p;
}

function createMockLocalStorage({ disabled = false, quotaFail = false } = {}) {
  const data = new Map();
  let shouldThrowQuota = quotaFail;

  const storage = {
    getItem(key) {
      if (disabled) throw new Error('SecurityError: storage disabled');
      return data.has(key) ? data.get(key) : null;
    },
    setItem(key, value) {
      if (disabled) throw new Error('SecurityError: storage disabled');
      if (shouldThrowQuota) {
        throw new DOMException('Storage quota exceeded', 'QuotaExceededError');
      }
      data.set(key, String(value));
    },
    removeItem(key) {
      if (disabled) throw new Error('SecurityError: storage disabled');
      data.delete(key);
    },
    _data: data,
    _setQuotaFail(flag) { shouldThrowQuota = flag; }
  };
  return storage;
}

function createMockCookieDocument() {
  const jar = new Map();
  const writes = [];
  const doc = {
    get cookie() {
      return Array.from(jar.entries()).map(([k, v]) => `${k}=${v}`).join('; ');
    },
    set cookie(str) {
      writes.push(str);
      const [pair, ...attrs] = String(str).split(';');
      const eq = pair.indexOf('=');
      if (eq < 0) return;
      const key = pair.slice(0, eq).trim();
      const val = pair.slice(eq + 1).trim();
      const maxAgeAttr = attrs.find((a) => a.trim().toLowerCase().startsWith('max-age='));
      const maxAge = maxAgeAttr ? Number(maxAgeAttr.split('=')[1]) : null;
      if (maxAge !== null && maxAge <= 0) {
        jar.delete(key);
      } else {
        jar.set(key, val);
      }
    }
  };
  return { doc, jar, writes };
}

function createRequestSandbox(fetchImpl) {
  const timers = createFakeTimers();
  const sandbox = {
    console,
    fetch: fetchImpl,
    AbortController,
    DOMException,
    Error,
    setTimeout: timers.setTimeout,
    clearTimeout: timers.clearTimeout
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  fl.runFilesInContext([fl.REQUESTS_FILE], sandbox);
  return { sandbox, timers };
}

function createStorageSandbox({ localStorage, protocol = 'https:', includeJourneys = false } = {}) {
  const cookieMock = createMockCookieDocument();
  const warnings = [];
  const sandbox = {
    console: {
      log() {},
      warn(msg) { warnings.push(String(msg)); },
      error() {}
    },
    localStorage,
    document: cookieMock.doc,
    location: { protocol },
    encodeURIComponent,
    decodeURIComponent,
    Map,
    Set,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    JSON
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  fl.runFilesInContext(includeJourneys ? [fl.STORAGE_FILE, fl.JOURNEYS_FILE] : [fl.STORAGE_FILE], sandbox);
  return { sandbox, cookieMock, warnings };
}

async function testTransitRequest() {
  console.log('\n1. TransitRequest (public/js/requests.js)');

  // 1a. Happy path resolves JSON, clears timeout, and resets controller
  {
    const seen = [];
    const { sandbox, timers } = createRequestSandbox(async (url, opts) => {
      seen.push({ url, signal: opts.signal });
      return { ok: true, status: 200, json: async () => ({ stops: [1, 2] }) };
    });
    const req = new sandbox.TransitRequest();
    const res = await req.json('/api/stops');
    assert.deepEqual(res, { stops: [1, 2] });
    assert.equal(seen.length, 1);
    assert.equal(seen[0].url, '/api/stops');
    assert.equal(seen[0].signal.aborted, false);
    assert.equal(req.controller, null, 'controller reset in finally');
    assert.equal(timers.pendingCount(), 0, '15s timer cleared after completion');
    ok('resolves JSON, clears timeout, and resets controller');
  }

  // 1b. Overlapping calls abort previous AbortController and only resolve latest
  {
    const calls = [];
    const { sandbox, timers } = createRequestSandbox((url, opts) => {
      const deferred = createDeferred();
      opts.signal.addEventListener('abort', () => {
        deferred.reject(new DOMException('Aborted', 'AbortError'));
      });
      calls.push({ url, signal: opts.signal, deferred });
      return deferred.promise;
    });
    const req = new sandbox.TransitRequest();
    const p1 = req.json('/api/first');
    const p2 = req.json('/api/second');

    assert.equal(calls.length, 2);
    assert.equal(calls[0].signal.aborted, true, 'first request aborted when second starts');
    assert.equal(calls[1].signal.aborted, false, 'second request stays active');
    assert.equal(req.generation, 2);

    await assert.rejects(p1, (err) => err.name === 'AbortError');
    calls[1].deferred.resolve({ ok: true, status: 200, json: async () => ({ winner: 'second' }) });
    const secondRes = await p2;
    assert.deepEqual(secondRes, { winner: 'second' });
    assert.equal(timers.pendingCount(), 0);
    assert.equal(req.controller, null);
    ok('aborts previous controller on overlapping json() calls');
  }

  // 1c. Generation staleness check rejects obsolete response with AbortError even if fetch ignores abort
  {
    const jsonGate = createDeferred();
    let callCount = 0;
    const { sandbox } = createRequestSandbox(async (url) => {
      callCount++;
      if (callCount === 1) {
        return {
          ok: true,
          status: 200,
          json: () => jsonGate.promise
        };
      }
      return {
        ok: true,
        status: 200,
        json: async () => ({ fresh: url })
      };
    });
    const req = new sandbox.TransitRequest();
    const p1 = req.json('/api/stale');
    await flushMicrotasks();

    // Start second request while first is awaiting response.json()
    const p2 = req.json('/api/fresh');
    assert.deepEqual(await p2, { fresh: '/api/fresh' });

    // Now resolve the stale json() promise
    jsonGate.resolve({ stale: true });
    await assert.rejects(p1, (err) => err.name === 'AbortError' && err.message === 'Obsolete request');
    ok('rejects obsolete response with AbortError when generation advances');
  }

  // 1d. dispose() cancels in-flight request
  {
    let capturedSignal = null;
    const { sandbox } = createRequestSandbox((_url, opts) => {
      capturedSignal = opts.signal;
      return new Promise((_resolve, reject) => {
        opts.signal.addEventListener('abort', () => reject(new DOMException('Disposed', 'AbortError')));
      });
    });
    const req = new sandbox.TransitRequest();
    const p = req.json('/api/disposed');
    req.dispose();
    assert.equal(capturedSignal.aborted, true);
    assert.equal(req.controller, null);
    await assert.rejects(p, (err) => err.name === 'AbortError');
    ok('dispose() aborts active request and clears controller');
  }

  // 1e. Non-OK HTTP status throws Error('HTTP <status>')
  {
    const { sandbox, timers } = createRequestSandbox(async () => ({
      ok: false,
      status: 503,
      json: async () => ({ error: 'unavailable' })
    }));
    const req = new sandbox.TransitRequest();
    await assert.rejects(req.json('/api/fail'), (err) => err instanceof Error && err.message === 'HTTP 503');
    assert.equal(timers.pendingCount(), 0);
    assert.equal(req.controller, null);
    ok('throws HTTP status error on non-OK response');
  }

  // 1f. 15-second fake-timer timeout aborts controller and maps to TimeoutError
  {
    let capturedSignal = null;
    const { sandbox, timers } = createRequestSandbox((_url, opts) => {
      capturedSignal = opts.signal;
      return new Promise((_resolve, reject) => {
        opts.signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
      });
    });
    const req = new sandbox.TransitRequest();
    const pending = req.json('/api/slow');

    assert.deepEqual(timers.pendingDelays(), [15000], 'schedules 15000ms timeout');
    timers.advanceBy(14999);
    assert.equal(capturedSignal.aborted, false, 'does not abort before 15000ms');

    timers.advanceBy(1);
    assert.equal(capturedSignal.aborted, true, 'aborts at 15000ms');
    await assert.rejects(pending, (err) => err.name === 'TimeoutError' && err.message === 'Request timed out');
    assert.equal(timers.pendingCount(), 0);
    assert.equal(req.controller, null);
    ok('maps 15-second fake-timer abort to TimeoutError');
  }
}

function testTransitStoreAndCookies() {
  console.log('\n2. TransitStore & TransitCookies (public/js/storage.js)');

  // 2a. Disabled localStorage -> available() false, in-memory fallback works
  {
    const ls = createMockLocalStorage({ disabled: true });
    const { sandbox } = createStorageSandbox({ localStorage: ls });
    const { TransitStore } = sandbox;

    assert.equal(TransitStore.available(), false);
    const written = TransitStore.write('saved', [{ id: 'a', label: 'A' }]);
    assert.deepEqual(written, [{ id: 'a', label: 'A' }]);
    assert.deepEqual(TransitStore.read('saved', []), [{ id: 'a', label: 'A' }]);
    TransitStore.remove('saved');
    assert.deepEqual(TransitStore.read('saved', ['fallback']), ['fallback']);
    ok('falls back cleanly to memory when localStorage is disabled');
  }

  // 2b. QuotaExceededError -> falls back to memory, warns, and recovers when space frees
  {
    const ls = createMockLocalStorage({ disabled: false });
    const { sandbox, warnings } = createStorageSandbox({ localStorage: ls });
    const { TransitStore } = sandbox;

    assert.equal(TransitStore.available(), true);
    assert.equal(ls._data.has('arribo_store_v1:__probe'), false, 'probe key removed');

    TransitStore.write('items', [{ id: 'old', v: 1 }]);
    assert.equal(ls._data.get('arribo_store_v1:items'), JSON.stringify([{ id: 'old', v: 1 }]));

    ls._setQuotaFail(true);
    TransitStore.write('items', [{ id: 'new', v: 2 }]);
    assert.equal(warnings.length, 1);
    assert.match(warnings[0], /quota exceeded/i);
    assert.deepEqual(TransitStore.read('items', []), [{ id: 'new', v: 2 }], 'reads fresh in-memory value after quota error');

    // When storage recovers, write persists to localStorage and clears memory override
    ls._setQuotaFail(false);
    TransitStore.write('items', [{ id: 'persisted', v: 3 }]);
    assert.equal(ls._data.get('arribo_store_v1:items'), JSON.stringify([{ id: 'persisted', v: 3 }]));
    assert.deepEqual(TransitStore.read('items', []), [{ id: 'persisted', v: 3 }]);
    ok('handles QuotaExceededError with in-memory fallback and console.warn');
  }

  // 2c. Corrupt JSON recovery, invalid entry filtering, validator exceptions, and maxEntries bounds
  {
    const ls = createMockLocalStorage();
    const { sandbox } = createStorageSandbox({ localStorage: ls });
    const { TransitStore } = sandbox;

    ls._data.set('arribo_store_v1:corrupt', '{not valid json');
    assert.deepEqual(TransitStore.read('corrupt', ['fb']), ['fb']);

    ls._data.set('arribo_store_v1:non_array', JSON.stringify({ id: 'x' }));
    assert.deepEqual(TransitStore.read('non_array', ['fb']), ['fb']);

    ls._data.set('arribo_store_v1:mixed', JSON.stringify([
      null,
      'primitive',
      { id: '' },
      { id: 123 },
      { id: 'drop-by-validator', ok: false },
      { id: 'throw-in-validator', boom: true },
      { id: 'keep-1', ok: true },
      { id: 'keep-2', ok: true },
      { id: 'keep-3', ok: true }
    ]));

    const filtered = TransitStore.read('mixed', [], (entry) => {
      if (entry.boom) throw new Error('bad entry');
      return entry.ok === true;
    }, 2);
    assert.deepEqual(filtered, [
      { id: 'keep-1', ok: true },
      { id: 'keep-2', ok: true }
    ], 'filters invalid/throwing entries and truncates to maxEntries');

    const bounded = TransitStore.write('bounded', [
      { id: '1' }, { id: '2' }, { id: '3' }, { id: '4' }
    ], 2);
    assert.deepEqual(bounded, [{ id: '1' }, { id: '2' }]);
    assert.deepEqual(TransitStore.read('bounded', []), [{ id: '1' }, { id: '2' }]);
    ok('recovers from corrupt JSON, filters invalid entries, and enforces maxEntries/limit');
  }

  // 2c-ii. Unprefixed scalar & JSON helpers (get, set, getJSON, setJSON, removeKey)
  {
    // Normal storage preserves exact unprefixed keys and does not collide with prefixed read/write
    const ls = createMockLocalStorage();
    const { sandbox } = createStorageSandbox({ localStorage: ls });
    const { TransitStore } = sandbox;

    assert.equal(TransitStore.get('c10_sound'), null);
    assert.equal(TransitStore.get('c10_sound', 'false'), 'false');
    assert.equal(TransitStore.set('c10_sound', true), true);
    assert.equal(ls._data.get('c10_sound'), 'true', 'writes exact unprefixed key');
    assert.equal(TransitStore.get('c10_sound'), 'true');

    assert.equal(TransitStore.setJSON('bad_amb_target_stops', { '1_1': '101' }), true);
    assert.equal(ls._data.get('bad_amb_target_stops'), '{"1_1":"101"}');
    assert.deepEqual(TransitStore.getJSON('bad_amb_target_stops', {}), { '1_1': '101' });

    // Corrupt JSON and null return fallback
    ls._data.set('corrupt_json', '{not-json');
    ls._data.set('null_json', 'null');
    assert.deepEqual(TransitStore.getJSON('corrupt_json', { ok: false }), { ok: false });
    assert.deepEqual(TransitStore.getJSON('null_json', []), []);

    // Circular object in setJSON never throws
    const circ = {};
    circ.self = circ;
    assert.equal(TransitStore.setJSON('circ_key', circ), false);

    // No collision between prefixed 'saved' and unprefixed 'saved'
    TransitStore.write('saved', [{ id: 'j1' }]);
    TransitStore.set('saved', 'scalar');
    assert.deepEqual(TransitStore.read('saved', []), [{ id: 'j1' }]);
    assert.equal(TransitStore.get('saved'), 'scalar');

    TransitStore.removeKey('c10_sound');
    assert.equal(ls._data.has('c10_sound'), false);
    assert.equal(TransitStore.get('c10_sound', 'fallback'), 'fallback');

    // Disabled storage (SecurityError) never throws and falls back to memory Map
    const disabledLs = createMockLocalStorage({ disabled: true });
    const { sandbox: disabledSb } = createStorageSandbox({ localStorage: disabledLs });
    const disabledStore = disabledSb.TransitStore;
    assert.equal(disabledStore.get('c10_sound', 'off'), 'off');
    assert.equal(disabledStore.set('c10_sound', 'true'), false);
    assert.equal(disabledStore.get('c10_sound'), 'true');
    assert.equal(disabledStore.setJSON('arribo_mataro_fav_stops', [{ id: '101' }]), false);
    assert.deepEqual(disabledStore.getJSON('arribo_mataro_fav_stops', []), [{ id: '101' }]);
    disabledStore.removeKey('arribo_mataro_fav_stops');
    assert.deepEqual(disabledStore.getJSON('arribo_mataro_fav_stops', ['empty']), ['empty']);

    // QuotaExceededError never throws, warns, falls back to memory Map, and recovers
    const quotaLs = createMockLocalStorage();
    const { sandbox: quotaSb, warnings: quotaWarnings } = createStorageSandbox({ localStorage: quotaLs });
    const quotaStore = quotaSb.TransitStore;
    quotaStore.setJSON('arribo_operators_cache', [{ id: 'mataro' }]);
    quotaLs._setQuotaFail(true);
    assert.equal(quotaStore.set('arribo_telemetry_open', '1'), false);
    assert.equal(quotaStore.setJSON('arribo_operators_cache', [{ id: 'tmb' }]), false);
    assert.ok(quotaWarnings.length >= 2, 'logs quota warning on set/setJSON failure');
    assert.equal(quotaStore.get('arribo_telemetry_open'), '1', 'reads in-memory scalar after quota error');
    assert.deepEqual(quotaStore.getJSON('arribo_operators_cache', []), [{ id: 'tmb' }], 'reads in-memory JSON after quota error');
    quotaLs._setQuotaFail(false);
    assert.equal(quotaStore.setJSON('arribo_operators_cache', [{ id: 'fgc' }]), true);
    assert.equal(quotaLs._data.get('arribo_operators_cache'), '[{"id":"fgc"}]');
    assert.deepEqual(quotaStore.getJSON('arribo_operators_cache', []), [{ id: 'fgc' }]);
    ok('unprefixed get/set/getJSON/setJSON/removeKey handle normal, SecurityError, and QuotaExceededError cleanly');
  }

  // 2d. TransitCookies: 3400-byte encoded cap, JSON recovery, and Secure attribute toggling
  {
    const ls = createMockLocalStorage();
    const { sandbox, cookieMock } = createStorageSandbox({ localStorage: ls, protocol: 'https:' });
    const { TransitCookies } = sandbox;

    TransitCookies.set('lang', 'ca-ES', 3600);
    assert.equal(TransitCookies.get('lang'), 'ca-ES');
    assert.match(cookieMock.writes.at(-1), /SameSite=Lax; Secure$/, 'https: includes Secure flag');

    TransitCookies.remove('lang');
    assert.equal(TransitCookies.get('lang'), null);
    assert.match(cookieMock.writes.at(-1), /max-age=0; SameSite=Lax; Secure$/, 'remove on https: includes Secure flag');

    // Toggle to http:
    sandbox.location.protocol = 'http:';
    TransitCookies.set('theme', 'dark', 1200);
    assert.equal(TransitCookies.get('theme'), 'dark');
    assert.doesNotMatch(cookieMock.writes.at(-1), /;\s*Secure/, 'http: omits Secure flag');

    TransitCookies.remove('theme');
    assert.doesNotMatch(cookieMock.writes.at(-1), /;\s*Secure/, 'remove on http: omits Secure flag');

    // JSON round-trip & corrupt/primitive fallback
    TransitCookies.setJSON('prefs', { walk: 80 });
    assert.deepEqual(TransitCookies.getJSON('prefs', null), { walk: 80 });

    TransitCookies.set('bad_json', '{broken');
    assert.deepEqual(TransitCookies.getJSON('bad_json', { def: true }), { def: true });

    TransitCookies.set('prim_json', '42');
    assert.deepEqual(TransitCookies.getJSON('prim_json', { def: true }), { def: true });

    // 3400-byte encoded cap on setJSON (exact boundary: 3400 allowed, 3401 rejected)
    const exactCap = { s: 'a'.repeat(3378) };
    assert.equal(encodeURIComponent(JSON.stringify(exactCap)).length, 3400);
    TransitCookies.setJSON('cap_test', exactCap);
    assert.deepEqual(TransitCookies.getJSON('cap_test', null), exactCap, 'writes payload at exact 3400 encoded bytes');

    const overCap = { s: 'a'.repeat(3379) };
    assert.equal(encodeURIComponent(JSON.stringify(overCap)).length, 3401);
    const writesBefore = cookieMock.writes.length;
    TransitCookies.setJSON('cap_test', overCap);
    assert.equal(cookieMock.writes.length, writesBefore, 'refuses to write payload > 3400 encoded bytes');
    assert.deepEqual(TransitCookies.getJSON('cap_test', null), exactCap, 'previous cookie preserved when oversized write rejected');
    ok('enforces 3400-byte cookie JSON cap, JSON fallback, and Secure attribute by protocol');
  }
}

function testTransitJourneys() {
  console.log('\n3. TransitJourneys (public/js/journeys.js)');

  const ls = createMockLocalStorage();
  const { sandbox } = createStorageSandbox({ localStorage: ls, includeJourneys: true });
  const { TransitJourneys } = sandbox;

  // 3a. Invalid endpoints return null / no-op
  assert.equal(TransitJourneys.save(null, { query: 'B' }), null);
  assert.equal(TransitJourneys.save({ query: 'A' }, 'not-an-object'), null);
  TransitJourneys.addRecent(null, { query: 'B' }, 'fastest');
  assert.equal(TransitJourneys.listSaved().length, 0);
  assert.equal(TransitJourneys.listRecent().length, 0);

  // 3b. normalizeEndpoint field truncation, coordinate coercion, walking clamps, preference allowlist
  const longQuery = 'Q'.repeat(150);
  const longName = 'N'.repeat(150);
  const longStopId = 'S'.repeat(40);
  const longLabel = 'L'.repeat(100);

  const saved1 = TransitJourneys.save(
    { query: longQuery, name: longName, stopId: longStopId, lat: '41.5401', lon: '0' },
    { query: 'Dest B', stopId: '', lat: '', lon: 'not-a-num' },
    longLabel,
    {
      preference: 'teleport',
      walkingSpeed: 10,
      maxWalkingDistance: 99999,
      departureDate: '2026-12-16-extra',
      departureTime: '08:30:99'
    }
  );
  assert.equal(saved1.from.query.length, 120);
  assert.equal(saved1.from.name.length, 120);
  assert.equal(saved1.from.stopId.length, 24);
  assert.equal(saved1.from.lat, 41.5401);
  assert.equal(saved1.from.lon, 0, 'preserves zero coordinate');
  assert.equal(saved1.to.stopId, null);
  assert.equal(saved1.to.lat, null, 'empty string lat becomes null');
  assert.equal(saved1.to.lon, null, 'non-numeric lon becomes null');
  assert.equal(saved1.to.name, 'Dest B', 'name defaults to query');
  assert.equal(saved1.label.length, 80);
  assert.equal(saved1.preference, 'fastest', 'unknown preference defaults to fastest');
  assert.equal(saved1.walkingSpeed, 80, 'out-of-range speed defaults to 80');
  assert.equal(saved1.maxWalkingDistance, 2000, 'out-of-range distance defaults to 2000');
  assert.equal(saved1.departureDate, '2026-12-16');
  assert.equal(saved1.departureTime, '08:30');

  // Boundary values for walkingSettings and allowlisted preferences
  const savedBoundsMin = TransitJourneys.save(
    { query: 'Stop A', stopId: '101' },
    { query: 'Stop B', stopId: '102' },
    null,
    { preference: 'least_walking', walkingSpeed: 30, maxWalkingDistance: 50, departureDate: 123, departureTime: null }
  );
  assert.equal(savedBoundsMin.preference, 'least_walking');
  assert.equal(savedBoundsMin.walkingSpeed, 30);
  assert.equal(savedBoundsMin.maxWalkingDistance, 50);
  assert.equal(savedBoundsMin.departureDate, null);
  assert.equal(savedBoundsMin.departureTime, null);
  assert.equal(savedBoundsMin.label, 'Stop A → Stop B');

  const savedBoundsMax = TransitJourneys.save(
    { query: 'Stop C', stopId: '103' },
    { query: 'Stop D', stopId: '104' },
    'Direct trip',
    { preference: 'direct_only', walkingSpeed: 120, maxWalkingDistance: 5000 }
  );
  assert.equal(savedBoundsMax.preference, 'direct_only');
  assert.equal(savedBoundsMax.walkingSpeed, 120);
  assert.equal(savedBoundsMax.maxWalkingDistance, 5000);

  // Just outside bounds -> defaults
  const savedOutOfBounds = TransitJourneys.save(
    { query: 'Stop E', stopId: '105' },
    { query: 'Stop F', stopId: '106' },
    'OOB',
    { walkingSpeed: 121, maxWalkingDistance: 49 }
  );
  assert.equal(savedOutOfBounds.walkingSpeed, 80);
  assert.equal(savedOutOfBounds.maxWalkingDistance, 2000);
  ok('normalizes endpoints, clamps walking settings, and allowlists preferences');

  // 3c. Duplicate route replacement, rename, and remove
  TransitJourneys.clearAll();
  const first = TransitJourneys.save(
    { query: 'Estacio', stopId: 'S1', lat: 41.53, lon: 2.44 },
    { query: 'Hospital', stopId: 'S2', lat: 41.55, lon: 2.43 },
    'Morning'
  );
  TransitJourneys.save(
    { query: 'Estacio', stopId: 'S1', lat: 41.53, lon: 2.44 },
    { query: 'Parc', stopId: 'S3', lat: 41.54, lon: 2.45 },
    'Other'
  );
  // Saving duplicate route replaces first and moves it to the top
  const replaced = TransitJourneys.save(
    { query: 'Estacio', stopId: 'S1', lat: 41.53, lon: 2.44 },
    { query: 'Hospital', stopId: 'S2', lat: 41.55, lon: 2.43 },
    'Updated Morning'
  );
  const afterDup = TransitJourneys.listSaved();
  assert.equal(afterDup.length, 2, 'duplicate route replaced instead of appended');
  assert.equal(afterDup[0].id, replaced.id);
  assert.equal(afterDup[0].label, 'Updated Morning');
  assert.notEqual(afterDup[0].id, first.id);

  // Different stopId does NOT collide
  TransitJourneys.save(
    { query: 'Estacio', stopId: 'S99', lat: 41.53, lon: 2.44 },
    { query: 'Hospital', stopId: 'S2', lat: 41.55, lon: 2.43 },
    'Different stopId'
  );
  assert.equal(TransitJourneys.listSaved().length, 3);

  // rename: trims, caps at 80 chars, ignores blank
  TransitJourneys.rename(replaced.id, '   ');
  assert.equal(TransitJourneys.listSaved().find((j) => j.id === replaced.id).label, 'Updated Morning');
  TransitJourneys.rename(replaced.id, `  ${'R'.repeat(90)}  `);
  assert.equal(TransitJourneys.listSaved().find((j) => j.id === replaced.id).label, 'R'.repeat(80));

  // remove: ignores non-string, removes matching id
  TransitJourneys.remove(12345);
  assert.equal(TransitJourneys.listSaved().length, 3);
  TransitJourneys.remove(replaced.id);
  assert.equal(TransitJourneys.listSaved().length, 2);
  assert.equal(TransitJourneys.listSaved().some((j) => j.id === replaced.id), false);

  // identity helper
  assert.equal(
    TransitJourneys.identity({ from: { query: 'A', stopId: 'S1' }, to: { query: 'B', lat: 41.5 } }),
    'A>B>S1>41.5'
  );
  ok('deduplicates routes and handles rename/remove/identity');

  // 3d. Eviction at SAVED_LIMIT (20) and RECENT_LIMIT (10)
  TransitJourneys.clearAll();
  assert.equal(TransitJourneys.SAVED_LIMIT, 20);
  assert.equal(TransitJourneys.RECENT_LIMIT, 10);

  for (let i = 1; i <= 23; i++) {
    TransitJourneys.save(
      { query: `Origin ${i}`, stopId: `O${i}` },
      { query: `Dest ${i}`, stopId: `D${i}` },
      `Trip ${i}`
    );
  }
  const savedAll = TransitJourneys.listSaved();
  assert.equal(savedAll.length, 20, 'evicts beyond SAVED_LIMIT (20)');
  assert.equal(savedAll[0].label, 'Trip 23', 'most recent saved is first');
  assert.equal(savedAll[19].label, 'Trip 4', 'oldest 3 saved entries evicted');

  for (let i = 1; i <= 13; i++) {
    TransitJourneys.addRecent(
      { query: `ROrigin ${i}`, stopId: `RO${i}` },
      { query: `RDest ${i}`, stopId: `RD${i}` },
      i % 2 === 0 ? 'direct_only' : 'invalid_pref',
      { walkingSpeed: 90, maxWalkingDistance: 1200 }
    );
  }
  // Duplicate recent moves to top without growing count
  TransitJourneys.addRecent(
    { query: 'ROrigin 4', stopId: 'RO4' },
    { query: 'RDest 4', stopId: 'RD4' },
    'least_walking'
  );
  const recentAll = TransitJourneys.listRecent();
  assert.equal(recentAll.length, 10, 'evicts beyond RECENT_LIMIT (10)');
  assert.equal(recentAll[0].from.query, 'ROrigin 4', 'duplicate recent promoted to front');
  assert.equal(recentAll[0].preference, 'least_walking');
  assert.equal(recentAll[1].from.query, 'ROrigin 13');
  assert.equal(recentAll[1].preference, 'fastest', 'invalid recent preference defaults to fastest');
  assert.equal(recentAll.some((r) => r.from.query === 'ROrigin 1'), false, 'oldest recent evicted');

  TransitJourneys.clearAll();
  assert.equal(TransitJourneys.listSaved().length, 0);
  assert.equal(TransitJourneys.listRecent().length, 0);
  ok('enforces SAVED_LIMIT (20), RECENT_LIMIT (10), and recent deduplication');
}

(async () => {
  console.log('🧪 Testing requests.js, storage.js, and journeys.js offline...');
  await testTransitRequest();
  testTransitStoreAndCookies();
  testTransitJourneys();
  console.log('\n✅ All requests, storage, and journeys tests passed.');
})().catch((err) => {
  console.error('\n❌ requests_storage_journeys_test failed:', err);
  process.exitCode = 1;
});
