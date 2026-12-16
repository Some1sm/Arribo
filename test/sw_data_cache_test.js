const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const SW_SRC = fs.readFileSync(path.join(ROOT, 'public/sw.js'), 'utf8');
const ORIGIN = 'https://arribo.example';
const TTL_MS = 86400000;

function createSwHarness(initialTime = 1_700_000_000_000) {
  let nowMs = initialTime;
  let online = true;
  const cacheStore = new Map();
  const listeners = {};
  const fetchCalls = [];

  const MockDate = class extends Date {
    constructor(...args) {
      if (args.length === 0) super(nowMs);
      else super(...args);
    }
    static now() {
      return nowMs;
    }
  };

  const keyOf = req => {
    const raw = typeof req === 'string' ? req : req.url;
    const u = new URL(raw, ORIGIN);
    return u.pathname + u.search;
  };

  const sandbox = {
    URL,
    Headers,
    Response,
    Date: MockDate,
    location: { origin: ORIGIN },
    caches: {
      async open(name) {
        if (!cacheStore.has(name)) cacheStore.set(name, new Map());
        const map = cacheStore.get(name);
        return {
          async add(url) { map.set(keyOf(url), new Response(`precached:${url}`, { status: 200 })); },
          async put(req, res) { map.set(keyOf(req), res); },
          async match(req) {
            const stored = map.get(keyOf(req));
            return stored ? stored.clone() : undefined;
          },
          async delete(req) { return map.delete(keyOf(req)); },
          async keys() { return [...map.keys()].map(k => ({ url: `${ORIGIN}${k}` })); }
        };
      },
      async keys() { return [...cacheStore.keys()]; },
      async delete(name) { return cacheStore.delete(name); }
    },
    fetch: async req => {
      const u = typeof req === 'string' ? req : req.url;
      fetchCalls.push(u);
      if (!online) throw new Error('offline');
      return new Response(`net:${u}@${nowMs}`, { status: 200, headers: { 'Content-Type': 'application/json' } });
    },
    addEventListener(type, fn) { listeners[type] = fn; },
    skipWaiting() {},
    clients: { claim: async () => {} }
  };
  sandbox.self = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(SW_SRC, sandbox, { filename: 'public/sw.js' });

  const cacheName = SW_SRC.match(/const CACHE_NAME = '([^']+)';/)[1];
  const dataCacheName = `${cacheName}-data`;

  async function swFetch(pathAndQuery, { method = 'GET', mode = 'cors' } = {}) {
    let responsePromise = null;
    listeners.fetch({
      request: { method, url: `${ORIGIN}${pathAndQuery}`, mode },
      respondWith(p) { responsePromise = p; }
    });
    return responsePromise ? await responsePromise : null;
  }

  return {
    swFetch,
    cacheStore,
    dataCacheName,
    fetchCalls,
    getDataCache() {
      if (!cacheStore.has(dataCacheName)) cacheStore.set(dataCacheName, new Map());
      return cacheStore.get(dataCacheName);
    },
    setOnline(val) { online = val; },
    advanceTime(ms) { nowMs += ms; },
    getTime() { return nowMs; }
  };
}

async function run() {
  // 1. LRU eviction after 33 unique stop searches: oldest evicted, newest retained
  {
    const h = createSwHarness();
    for (let i = 1; i <= 33; i++) {
      h.advanceTime(1000);
      const res = await h.swFetch(`/api/search/stops?q=stop${i}`);
      assert.equal(res.status, 200);
    }

    const dataMap = h.getDataCache();
    assert.equal(dataMap.size, 32, `DATA_CACHE must hold 32 stop searches, got ${dataMap.size}`);
    assert.ok(!dataMap.has('/api/search/stops?q=stop1'), 'Oldest entry stop1 must be evicted');
    assert.ok(dataMap.has('/api/search/stops?q=stop2'), 'stop2 must remain cached');
    assert.ok(dataMap.has('/api/search/stops?q=stop33'), 'Newest entry stop33 must remain cached');

    h.setOnline(false);
    const r1 = await h.swFetch('/api/search/stops?q=stop1');
    assert.equal(r1.status, 503, 'Evicted stop1 must return 503 offline');
    const r2 = await h.swFetch('/api/search/stops?q=stop2');
    assert.equal(r2.status, 200, 'stop2 must return 200 offline');
    const r33 = await h.swFetch('/api/search/stops?q=stop33');
    assert.equal(r33.status, 200, 'Newest stop33 must return 200 offline');
    assert.match(await r33.text(), /stop33/);

    // 2. Refresh-on-re-fetch moves existing entry to tail before trimming
    h.setOnline(true);
    h.advanceTime(1000);
    const refreshed = await h.swFetch('/api/search/stops?q=stop2');
    assert.equal(refreshed.status, 200);
    h.advanceTime(1000);
    const r34Online = await h.swFetch('/api/search/stops?q=stop34');
    assert.equal(r34Online.status, 200);

    assert.equal(dataMap.size, 32);
    assert.ok(dataMap.has('/api/search/stops?q=stop2'), 'Re-fetched stop2 must move to tail and survive');
    assert.ok(!dataMap.has('/api/search/stops?q=stop3'), 'Oldest untouched stop3 must be evicted');
    assert.ok(dataMap.has('/api/search/stops?q=stop34'), 'stop34 must be retained');

    h.setOnline(false);
    assert.equal((await h.swFetch('/api/search/stops?q=stop2')).status, 200);
    assert.equal((await h.swFetch('/api/search/stops?q=stop3')).status, 503);
    assert.equal((await h.swFetch('/api/search/stops?q=stop34')).status, 200);
  }

  // 3. /api/lines is never evicted regardless of stop search count
  {
    const h = createSwHarness();
    assert.equal((await h.swFetch('/api/lines')).status, 200);
    for (let i = 1; i <= 35; i++) {
      h.advanceTime(1000);
      assert.equal((await h.swFetch(`/api/search/stops?q=linecheck${i}`)).status, 200);
    }

    const dataMap = h.getDataCache();
    assert.equal(dataMap.size, 33, 'DATA_CACHE must hold /api/lines + 32 stop searches');
    assert.ok(dataMap.has('/api/lines'), '/api/lines must never be evicted');

    h.setOnline(false);
    assert.equal((await h.swFetch('/api/lines')).status, 200, '/api/lines must remain readable offline');
    assert.equal((await h.swFetch('/api/search/stops?q=linecheck3')).status, 503);
    assert.equal((await h.swFetch('/api/search/stops?q=linecheck4')).status, 200);
    assert.equal((await h.swFetch('/api/search/stops?q=linecheck35')).status, 200);
  }

  // 4. Expired entries (>= 86400000 ms) are pruned on write and do not displace fresh entries
  {
    const h = createSwHarness();
    for (let i = 1; i <= 10; i++) {
      assert.equal((await h.swFetch(`/api/search/stops?q=stale${i}`)).status, 200);
    }
    h.advanceTime(TTL_MS - 1000);
    for (let i = 1; i <= 25; i++) {
      assert.equal((await h.swFetch(`/api/search/stops?q=fresh${i}`)).status, 200);
    }
    // Before expiry: 32 entries total (7 stale + 25 fresh)
    assert.equal(h.getDataCache().size, 32);

    // Advance 1000ms so all stale entries reach age === 86400000 ms
    h.advanceTime(1000);
    assert.equal((await h.swFetch('/api/search/stops?q=fresh26')).status, 200);

    const dataMap = h.getDataCache();
    assert.equal(dataMap.size, 26, 'Expired stale entries must be pruned on write, leaving 26 fresh entries');
    for (let i = 1; i <= 10; i++) {
      assert.ok(!dataMap.has(`/api/search/stops?q=stale${i}`), `Expired stale${i} must be deleted on write`);
    }
    for (let i = 1; i <= 26; i++) {
      assert.ok(dataMap.has(`/api/search/stops?q=fresh${i}`), `Fresh entry fresh${i} must not be displaced`);
    }
  }

  // 5. Expired entry is deleted on offline read before returning 503
  {
    const h = createSwHarness();
    assert.equal((await h.swFetch('/api/search/stops?q=ttltest')).status, 200);
    const dataMap = h.getDataCache();
    assert.ok(dataMap.has('/api/search/stops?q=ttltest'));

    // 1 ms before TTL: still readable offline
    h.setOnline(false);
    h.advanceTime(TTL_MS - 1);
    const almostExpired = await h.swFetch('/api/search/stops?q=ttltest');
    assert.equal(almostExpired.status, 200, 'Entry at TTL - 1 ms must remain readable offline');
    assert.ok(dataMap.has('/api/search/stops?q=ttltest'));

    // At exact TTL (86400000 ms): returns 503 AND deletes entry from DATA_CACHE
    h.advanceTime(1);
    const expired = await h.swFetch('/api/search/stops?q=ttltest');
    assert.equal(expired.status, 503, 'Entry at age === 86400000 ms must return 503 offline');
    assert.ok(!dataMap.has('/api/search/stops?q=ttltest'), 'Expired entry must be deleted from DATA_CACHE on offline read');
  }

  // 6. Entries with missing or non-finite X-Arribo-Cached-At stay readable offline and count toward cap
  {
    const h = createSwHarness();
    const dataMap = h.getDataCache();
    dataMap.set('/api/search/stops?q=noheader', new Response('legacy-no-header', { status: 200 }));
    dataMap.set('/api/search/stops?q=nanheader', new Response('legacy-nan-header', {
      status: 200,
      headers: { 'X-Arribo-Cached-At': 'not-a-timestamp' }
    }));

    // Advance far into the future: neither legacy entry should be treated as expired
    h.advanceTime(TTL_MS * 10);
    for (let i = 1; i <= 30; i++) {
      assert.equal((await h.swFetch(`/api/search/stops?q=cur${i}`)).status, 200);
    }
    assert.equal(dataMap.size, 32, '2 legacy entries + 30 fresh entries = 32');

    h.setOnline(false);
    const noHeaderRes = await h.swFetch('/api/search/stops?q=noheader');
    assert.equal(noHeaderRes.status, 200, 'Entry missing X-Arribo-Cached-At must remain readable offline');
    assert.equal(await noHeaderRes.text(), 'legacy-no-header');
    const nanHeaderRes = await h.swFetch('/api/search/stops?q=nanheader');
    assert.equal(nanHeaderRes.status, 200, 'Entry with non-finite X-Arribo-Cached-At must remain readable offline');
    assert.equal(await nanHeaderRes.text(), 'legacy-nan-header');

    // Adding 1 more entry must evict oldest legacy entry (proving they count toward the 32 cap)
    h.setOnline(true);
    assert.equal((await h.swFetch('/api/search/stops?q=cur31')).status, 200);
    assert.equal(dataMap.size, 32);
    assert.ok(!dataMap.has('/api/search/stops?q=noheader'), 'Oldest legacy entry must be evicted when cap is exceeded');
    assert.ok(dataMap.has('/api/search/stops?q=nanheader'), 'Second legacy entry must remain until cap exceeds it');
  }

  // 7. Dynamic /api/* routes and non-standard /api/search/stops queries bypass DATA_CACHE
  {
    const h = createSwHarness();
    for (const bypassed of [
      '/api/fleet',
      '/api/arrivals/101',
      '/api/plan?from=a&to=b',
      '/api/search/stops',
      '/api/search/stops?q=a&extra=1'
    ]) {
      const res = await h.swFetch(bypassed);
      assert.equal(res, null, `${bypassed} must bypass SW fetch handler`);
    }
    assert.equal(h.getDataCache().size, 0, 'Bypassed /api/* routes must not populate DATA_CACHE');
  }

  console.log('sw_data_cache_test: OK (LRU eviction, refresh-on-re-fetch, /api/lines preservation, write/read expiry pruning, legacy header handling, and /api/* bypass verified)');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
