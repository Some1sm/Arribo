const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const SW_SRC = fs.readFileSync(path.join(ROOT, 'public/sw.js'), 'utf8');
const ORIGIN = 'https://arribo.example';
const TTL_MS = 86400000;

function createSwHarness(initialTime = 1_700_000_000_000, { cacheDelayMs = 0 } = {}) {
  let nowMs = initialTime;
  let online = true;
  let failNextOpen = false;
  let failNextPut = false;
  let pendingCacheOps = 0;
  let completedCacheOps = 0;
  const cacheStore = new Map();
  const listeners = {};
  const fetchCalls = [];
  const waitUntilPromises = [];

  const delay = () => (cacheDelayMs > 0 ? new Promise(resolve => setTimeout(resolve, cacheDelayMs)) : Promise.resolve());
  const runCacheOp = async fn => {
    pendingCacheOps++;
    try {
      await delay();
      return await fn();
    } finally {
      pendingCacheOps--;
      completedCacheOps++;
    }
  };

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
      open(name) {
        return runCacheOp(() => {
          if (failNextOpen) {
            failNextOpen = false;
            throw new Error('CacheStorage open failed');
          }
          if (!cacheStore.has(name)) cacheStore.set(name, new Map());
          const map = cacheStore.get(name);
          return {
            add(url) {
              return runCacheOp(() => {
                map.set(keyOf(url), new Response(`precached:${url}`, { status: 200 }));
              });
            },
            put(req, res) {
              return runCacheOp(() => {
                if (failNextPut) {
                  failNextPut = false;
                  throw new Error('QuotaExceededError');
                }
                map.set(keyOf(req), res);
              });
            },
            match(req) {
              return runCacheOp(() => {
                const stored = map.get(keyOf(req));
                return stored ? stored.clone() : undefined;
              });
            },
            delete(req) {
              return runCacheOp(() => map.delete(keyOf(req)));
            },
            keys() {
              return runCacheOp(() => [...map.keys()].map(k => ({ url: `${ORIGIN}${k}` })));
            }
          };
        });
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
      respondWith(p) { responsePromise = p; },
      waitUntil(p) { waitUntilPromises.push(Promise.resolve(p)); }
    });
    return responsePromise ? await responsePromise : null;
  }

  async function flushWaitUntil() {
    while (waitUntilPromises.length > 0) {
      const batch = waitUntilPromises.splice(0, waitUntilPromises.length);
      await Promise.all(batch);
    }
  }

  return {
    swFetch,
    flushWaitUntil,
    cacheStore,
    dataCacheName,
    fetchCalls,
    waitUntilPromises,
    get pendingCacheOps() { return pendingCacheOps; },
    get completedCacheOps() { return completedCacheOps; },
    failNextOpenOnce() { failNextOpen = true; },
    failNextPutOnce() { failNextPut = true; },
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
    await h.flushWaitUntil();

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
    await h.flushWaitUntil();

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
    await h.flushWaitUntil();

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
    await h.flushWaitUntil();
    h.advanceTime(TTL_MS - 1000);
    for (let i = 1; i <= 25; i++) {
      assert.equal((await h.swFetch(`/api/search/stops?q=fresh${i}`)).status, 200);
    }
    await h.flushWaitUntil();
    // Before expiry: 32 entries total (7 stale + 25 fresh)
    assert.equal(h.getDataCache().size, 32);

    // Advance 1000ms so all stale entries reach age === 86400000 ms
    h.advanceTime(1000);
    assert.equal((await h.swFetch('/api/search/stops?q=fresh26')).status, 200);
    await h.flushWaitUntil();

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
    await h.flushWaitUntil();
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
    await h.flushWaitUntil();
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
    await h.flushWaitUntil();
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
    await h.flushWaitUntil();
    assert.equal(h.getDataCache().size, 0, 'Bypassed /api/* routes must not populate DATA_CACHE');
  }

  // 8. Cache writes and pruning are deferred via event.waitUntil and do not block response return
  {
    const h = createSwHarness(1_700_000_000_000, { cacheDelayMs: 50 });
    const dataMap = h.getDataCache();
    for (let i = 1; i <= 32; i++) {
      dataMap.set(`/api/search/stops?q=seed${i}`, new Response(`seed:${i}`, {
        status: 200,
        headers: { 'X-Arribo-Cached-At': String(h.getTime()) }
      }));
    }

    const start = performance.now();
    const res = await h.swFetch('/api/search/stops?q=fast');
    const elapsedMs = performance.now() - start;

    assert.equal(res.status, 200);
    assert.ok(
      elapsedMs < 40,
      `respondWith must return immediately without awaiting 50ms CacheStorage ops, took ${elapsedMs.toFixed(1)}ms`
    );
    assert.ok(
      h.waitUntilPromises.length > 0,
      'staticData fetch handler must register background cache write with event.waitUntil'
    );
    assert.ok(
      !dataMap.has('/api/search/stops?q=fast'),
      'Delayed cache write must still be in-flight when respondWith resolves'
    );

    // Caller consuming the response body immediately must not break the deferred clone write
    const bodyText = await res.text();
    assert.match(bodyText, /\/api\/search\/stops\?q=fast/);

    await h.flushWaitUntil();
    assert.equal(h.pendingCacheOps, 0);
    assert.equal(dataMap.size, 32, 'DATA_CACHE must enforce PER_ENDPOINT_CAP after waitUntil flush');
    assert.ok(dataMap.has('/api/search/stops?q=fast'), 'Deferred write must populate DATA_CACHE');
    assert.ok(!dataMap.has('/api/search/stops?q=seed1'), 'Deferred pruning must evict oldest entry seed1');
    assert.equal(
      dataMap.get('/api/search/stops?q=fast').headers.get('X-Arribo-Cached-At'),
      String(h.getTime()),
      'Deferred write must stamp X-Arribo-Cached-At from response receipt time'
    );

    h.setOnline(false);
    const cachedRes = await h.swFetch('/api/search/stops?q=fast');
    assert.equal(cachedRes.status, 200);
    assert.equal(await cachedRes.text(), bodyText);
  }

  // 9. Overlapping concurrent searches stay serialized in deterministic LRU order
  {
    const h = createSwHarness(1_700_000_000_000, { cacheDelayMs: 10 });
    const dataMap = h.getDataCache();
    for (let i = 1; i <= 30; i++) {
      dataMap.set(`/api/search/stops?q=pre${i}`, new Response(`pre:${i}`, {
        status: 200,
        headers: { 'X-Arribo-Cached-At': String(h.getTime()) }
      }));
    }

    const responses = await Promise.all([
      h.swFetch('/api/search/stops?q=burst1'),
      h.swFetch('/api/search/stops?q=burst2'),
      h.swFetch('/api/search/stops?q=burst3'),
      h.swFetch('/api/search/stops?q=burst4')
    ]);
    for (const r of responses) assert.equal(r.status, 200);

    await h.flushWaitUntil();
    assert.equal(dataMap.size, 32, 'Concurrent writes must still enforce cap of 32');
    assert.ok(!dataMap.has('/api/search/stops?q=pre1'), 'Oldest pre1 must be evicted');
    assert.ok(!dataMap.has('/api/search/stops?q=pre2'), 'Second-oldest pre2 must be evicted');
    assert.deepEqual(
      [...dataMap.keys()].slice(-4),
      [
        '/api/search/stops?q=burst1',
        '/api/search/stops?q=burst2',
        '/api/search/stops?q=burst3',
        '/api/search/stops?q=burst4'
      ],
      'Serialized write chain must preserve deterministic LRU tail order'
    );
  }

  // 10. CacheStorage errors inside waitUntil are swallowed without failing fetch or poisoning the write chain
  {
    const h = createSwHarness();
    h.failNextPutOnce();
    const res1 = await h.swFetch('/api/lines');
    assert.equal(res1.status, 200);
    assert.match(await res1.text(), /\/api\/lines/);
    await h.flushWaitUntil();
    assert.ok(!h.getDataCache().has('/api/lines'), 'Failed put must not leave entry in DATA_CACHE');

    // Subsequent writes must still succeed after a failed background write
    const res2 = await h.swFetch('/api/lines');
    assert.equal(res2.status, 200);
    await h.flushWaitUntil();
    assert.ok(h.getDataCache().has('/api/lines'), 'Write chain must recover cleanly after a storage error');

    // Open failure is also swallowed without rejecting
    h.failNextOpenOnce();
    const res3 = await h.swFetch('/api/search/stops?q=afteropenfail');
    assert.equal(res3.status, 200);
    await h.flushWaitUntil();
    assert.ok(!h.getDataCache().has('/api/search/stops?q=afteropenfail'));
  }

  console.log('sw_data_cache_test: OK (LRU eviction, refresh-on-re-fetch, /api/lines preservation, write/read expiry pruning, legacy header handling, /api/* bypass, deferred waitUntil writes, concurrent serialization, and error resilience verified)');
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
