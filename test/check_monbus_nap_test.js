'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');

const {
  ALLOWED_HOSTS,
  GENCAT_GTFS_URL,
  NAP_CATALOG_URL,
  MIN_CHECK_INTERVAL_MS,
  assertAllowedURL,
  isPacedSkip,
  inspectNapCatalogPayload,
  runCheck,
  formatTextReport
} = require('../scripts/check_monbus_nap');

function mockResponse({ status = 200, headers = {}, body = null }) {
  const hdrs = new Map(Object.entries(headers).map(([k, v]) => [k.toLowerCase(), String(v)]));
  return {
    status,
    ok: status >= 200 && status < 300,
    headers: {
      get(name) {
        return hdrs.get(String(name).toLowerCase()) ?? null;
      }
    },
    async json() {
      return body;
    }
  };
}

test('assertAllowedURL permits official open-data hosts and blocks Monbus private portals', () => {
  assert.ok(ALLOWED_HOSTS.has('territori.gencat.cat'));
  assert.ok(ALLOWED_HOSTS.has('nap.transportes.gob.es'));
  assert.doesNotThrow(() => assertAllowedURL(GENCAT_GTFS_URL));
  assert.doesNotThrow(() => assertAllowedURL(NAP_CATALOG_URL));

  assert.throws(() => assertAllowedURL('https://api.monbus.es/'), /not in the official open-data allowlist/i);
  assert.throws(() => assertAllowedURL('https://developer.monbus.es/docs'), /not in the official open-data allowlist/i);
  assert.throws(() => assertAllowedURL('https://www.monbus.es/'), /not in the official open-data allowlist/i);
});

test('inspectNapCatalogPayload separates static Monbus feeds from newly published GTFS-RT feeds', () => {
  const staticOnly = inspectNapCatalogPayload([
    {
      ficheroId: 2059,
      nombre: 'ATM Barcelona CGIM GTFS (incl. Abrera)',
      organizacion: 'ATM Barcelona',
      tipo: 'GTFS'
    },
    {
      ficheroId: 3001,
      nombre: 'La Hispano Igualadina horaris',
      organizacion: 'Monbus',
      tipo: 'GTFS'
    }
  ]);
  assert.equal(staticOnly.totalDatasets, 2);
  assert.equal(staticOnly.monbusStatic.length, 2);
  assert.equal(staticOnly.monbusRealtime.length, 0);
  assert.equal(staticOnly.newLiveFeedDetected, false);

  const withRealtime = inspectNapCatalogPayload({
    ficheros: [
      {
        ficheroId: 4001,
        nombre: 'Monbus Catalunya GTFS-RT vehicle_positions',
        organizacion: 'La Hispano Igualadina',
        tipo: 'GTFS-RT',
        fechaActualizacion: '2026-12-21'
      },
      {
        ficheroId: 4002,
        nombre: 'Generalitat Interurbà temps real SIRI',
        organizacion: 'Generalitat de Catalunya',
        tipo: 'SIRI'
      }
    ]
  });
  assert.equal(withRealtime.monbusRealtime.length, 1);
  assert.equal(withRealtime.monbusRealtime[0].id, 4001);
  assert.equal(withRealtime.gencatRealtime.length, 1);
  assert.equal(withRealtime.newLiveFeedDetected, true);
});

test('runCheck enforces 20h daily pacing, conditional HEAD headers, stale detection, and never leaks NAP_API_KEY', async () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-monbus-nap-'));
  const statePath = path.join(tmpDir, 'state.json');
  const secretKey = 'super-secret-nap-key-12345';
  const requests = [];

  const t0 = Date.parse('2026-12-21T10:00:00Z');

  try {
    const fetch1 = async (url, init) => {
      requests.push({ url, method: init.method, headers: init.headers });
      if (url === GENCAT_GTFS_URL) {
        return mockResponse({
          status: 200,
          headers: {
            ETag: '"abc-1"',
            'Last-Modified': 'Mon, 10 Nov 2026 10:00:00 GMT',
            'Content-Length': '24085885'
          }
        });
      }
      if (url === NAP_CATALOG_URL) {
        assert.equal(init.headers.ApiKey, secretKey);
        return mockResponse({
          status: 200,
          headers: { ETag: '"nap-1"' },
          body: [{ ficheroId: 2059, nombre: 'ATM Abrera GTFS', tipo: 'GTFS' }]
        });
      }
      throw new Error(`Unexpected URL ${url}`);
    };

    const r1 = await runCheck({
      nowMs: t0,
      statePath,
      napApiKey: secretKey,
      fetchImpl: fetch1
    });

    assert.equal(r1.skippedByPacing, false);
    assert.equal(r1.gencat.status, 200);
    assert.equal(r1.gencat.etag, '"abc-1"');
    assert.equal(r1.gencat.stale, true); // > 30 days old
    assert.equal(r1.nap.ok, true);
    assert.equal(r1.nap.newLiveFeedDetected, false);
    assert.equal(requests.length, 2);
    assert.equal(requests[0].method, 'HEAD');

    // Secret key must never appear in persisted state or formatted report.
    const savedRaw = fs.readFileSync(statePath, 'utf8');
    assert.ok(!savedRaw.includes(secretKey));
    assert.ok(!formatTextReport(r1).includes(secretKey));

    // Within 20h window: must skip without making any HTTP calls.
    const tWithin = t0 + MIN_CHECK_INTERVAL_MS - 60_000;
    assert.equal(isPacedSkip(JSON.parse(savedRaw), tWithin), true);
    const r2 = await runCheck({
      nowMs: tWithin,
      statePath,
      napApiKey: secretKey,
      fetchImpl: async () => {
        throw new Error('fetch should not be called when skipped by daily pacing');
      }
    });
    assert.equal(r2.skippedByPacing, true);

    // After 20h window: sends conditional headers and handles 304 Not Modified cleanly.
    const tAfter = t0 + MIN_CHECK_INTERVAL_MS + 60_000;
    const condRequests = [];
    const fetch304 = async (url, init) => {
      condRequests.push({ url, method: init.method, headers: init.headers });
      return mockResponse({ status: 304 });
    };
    const r3 = await runCheck({
      nowMs: tAfter,
      statePath,
      napApiKey: secretKey,
      fetchImpl: fetch304
    });
    assert.equal(r3.skippedByPacing, false);
    assert.equal(r3.gencat.notModified, true);
    assert.equal(r3.nap.notModified, true);
    assert.equal(condRequests[0].headers['If-None-Match'], '"abc-1"');
    assert.equal(condRequests[0].headers['If-Modified-Since'], 'Mon, 10 Nov 2026 10:00:00 GMT');
    assert.equal(condRequests[1].headers['If-None-Match'], '"nap-1"');

    // Missing NAP_API_KEY skips NAP gracefully while still checking Generalitat GTFS.
    const rNoKey = await runCheck({
      nowMs: tAfter,
      statePath,
      force: true,
      dryRun: true,
      napApiKey: '',
      fetchImpl: fetch304
    });
    assert.equal(rNoKey.gencat.notModified, true);
    assert.equal(rNoKey.nap.skipped, true);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});
