#!/usr/bin/env node
'use strict';
/**
 * Read-only daily monitor for Generalitat interurban GTFS freshness and
 * official Spain NAP open-catalog listings (Monbus / La Hispano Igualadina /
 * Generalitat real-time feed detection).
 *
 * Guardrails:
 *   - Strictly allowlists official open-data hosts:
 *       territori.gencat.cat
 *       nap.transportes.gob.es
 *   - Never queries developer.monbus.es, api.monbus.es, or any private portal.
 *   - Enforces daily pacing (>= 20h, matching gtfsStaleAfter in app/gtfsrefresh.go)
 *     via a local JSON state file unless --force is passed.
 *   - Uses conditional HTTP headers (If-None-Match / If-Modified-Since) and
 *     HEAD requests for static GTFS freshness.
 *   - Never prints or persists NAP_API_KEY.
 *
 * Usage:
 *   NAP_API_KEY=... node scripts/check_monbus_nap.js [--json] [--force] [--state FILE] [--stale-days N]
 */

const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.join(__dirname, '..');
const DEFAULT_STATE_PATH = path.join(ROOT, 'data', 'monbus_nap_check_state.json');

const GENCAT_GTFS_URL =
  'https://territori.gencat.cat/web/.content/home/serveis/visors-cartografia/bases-cartografiques/infraestructures-mobilitat/autobusos-interurbans/busos-interurbans-GTFS.zip';
const NAP_CATALOG_URL = 'https://nap.transportes.gob.es/api/Fichero/GetFiles';

// Matches gtfsStaleAfter = 20 * time.Hour in app/gtfsrefresh.go.
const MIN_CHECK_INTERVAL_MS = 20 * 60 * 60 * 1000;
const DEFAULT_STALE_DAYS = 30;
const REQUEST_TIMEOUT_MS = 20_000;

const ALLOWED_HOSTS = new Set(['territori.gencat.cat', 'nap.transportes.gob.es']);

const MONBUS_KEYWORDS = [
  'monbus',
  'hispano igualadina',
  'hispano-igualadina',
  'castromil',
  'bus manresa',
  'abrera'
];

const REALTIME_KEYWORDS = [
  'gtfs-rt',
  'gtfs_rt',
  'gtfsrt',
  'siri',
  'tiempo real',
  'temps real',
  'real-time',
  'realtime',
  'vehicle_positions',
  'trip_updates',
  'vehiculos'
];

function assertAllowedURL(rawUrl) {
  let parsed;
  try {
    parsed = new URL(rawUrl);
  } catch {
    throw new Error(`Invalid URL: ${rawUrl}`);
  }
  if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') {
    throw new Error(`Disallowed protocol for ${parsed.hostname}: ${parsed.protocol}`);
  }
  if (!ALLOWED_HOSTS.has(parsed.hostname.toLowerCase())) {
    throw new Error(
      `Host "${parsed.hostname}" is not in the official open-data allowlist (${Array.from(ALLOWED_HOSTS).join(', ')})`
    );
  }
  return parsed;
}

function loadState(statePath) {
  if (!statePath || !fs.existsSync(statePath)) return null;
  try {
    const raw = fs.readFileSync(statePath, 'utf8');
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? parsed : null;
  } catch {
    return null;
  }
}

function saveState(statePath, state) {
  if (!statePath) return;
  fs.mkdirSync(path.dirname(statePath), { recursive: true });
  const tmpPath = `${statePath}.tmp-${process.pid}`;
  fs.writeFileSync(tmpPath, JSON.stringify(state, null, 2) + '\n', 'utf8');
  fs.renameSync(tmpPath, statePath);
}

function isPacedSkip(prevState, nowMs, minIntervalMs = MIN_CHECK_INTERVAL_MS) {
  if (!prevState || !prevState.checkedAt) return false;
  const lastMs = Date.parse(prevState.checkedAt);
  if (!Number.isFinite(lastMs)) return false;
  return nowMs - lastMs < minIntervalMs;
}

async function checkGencatFreshness(opts = {}) {
  const url = opts.url || GENCAT_GTFS_URL;
  const fetchImpl = opts.fetchImpl || globalThis.fetch;
  const nowMs = opts.nowMs ?? Date.now();
  const staleDays = opts.staleDays ?? DEFAULT_STALE_DAYS;
  const prev = opts.prevGencat || {};

  assertAllowedURL(url);

  const headers = { 'User-Agent': 'arribo-monbus-nap-check/1' };
  if (prev.etag) headers['If-None-Match'] = prev.etag;
  if (prev.lastModified) headers['If-Modified-Since'] = prev.lastModified;

  const res = await fetchImpl(url, {
    method: 'HEAD',
    headers,
    signal: AbortSignal.timeout(opts.timeoutMs ?? REQUEST_TIMEOUT_MS)
  });

  const etag = res.headers.get('etag') || prev.etag || '';
  const lastModified = res.headers.get('last-modified') || prev.lastModified || '';
  const contentLength = res.headers.get('content-length') || prev.contentLength || '';

  let ageDays = null;
  let stale = false;
  if (lastModified) {
    const lmMs = Date.parse(lastModified);
    if (Number.isFinite(lmMs)) {
      ageDays = Math.max(0, Math.round(((nowMs - lmMs) / 86_400_000) * 10) / 10);
      stale = ageDays > staleDays;
    }
  }

  return {
    ok: res.status === 200 || res.status === 304,
    status: res.status,
    notModified: res.status === 304,
    etag,
    lastModified,
    contentLength,
    ageDays,
    stale,
    staleThresholdDays: staleDays
  };
}

function extractCatalogItems(payload) {
  if (Array.isArray(payload)) return payload;
  if (!payload || typeof payload !== 'object') return [];
  for (const key of ['ficheros', 'files', 'data', 'items', 'results']) {
    if (Array.isArray(payload[key])) return payload[key];
  }
  return [];
}

function inspectNapCatalogPayload(payload) {
  const items = extractCatalogItems(payload);
  const monbusStatic = [];
  const monbusRealtime = [];
  const gencatRealtime = [];

  for (const item of items) {
    if (!item || typeof item !== 'object') continue;
    const text = [
      item.nombre,
      item.name,
      item.titulo,
      item.title,
      item.descripcion,
      item.description,
      item.organizacion,
      item.organization,
      item.operador,
      item.operator,
      item.tipo,
      item.type,
      item.formato,
      item.format,
      item.url
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase();

    if (!text) continue;

    const isMonbus = MONBUS_KEYWORDS.some(k => text.includes(k));
    const isGencat =
      text.includes('generalitat') ||
      text.includes('gencat') ||
      text.includes('t-mobilitat') ||
      text.includes('atm barcelona');
    const isRealtime = REALTIME_KEYWORDS.some(k => text.includes(k));

    const summary = {
      id: item.ficheroId ?? item.id ?? null,
      name: String(item.nombre || item.name || item.titulo || item.title || '').trim(),
      organization: String(item.organizacion || item.organization || item.operador || '').trim(),
      type: String(item.tipo || item.type || item.formato || item.format || '').trim(),
      updatedAt: String(item.fechaActualizacion || item.updatedAt || item.lastModified || '').trim()
    };

    if (isMonbus) {
      if (isRealtime) {
        monbusRealtime.push(summary);
      } else {
        monbusStatic.push(summary);
      }
    } else if (isGencat && isRealtime) {
      gencatRealtime.push(summary);
    }
  }

  return {
    totalDatasets: items.length,
    monbusStatic,
    monbusRealtime,
    gencatRealtime,
    newLiveFeedDetected: monbusRealtime.length > 0
  };
}

async function checkNapCatalog(opts = {}) {
  const apiKey = String(opts.napApiKey ?? process.env.NAP_API_KEY ?? '').trim();
  if (!apiKey) {
    return {
      skipped: true,
      reason: 'NAP_API_KEY not set',
      totalDatasets: 0,
      monbusStatic: [],
      monbusRealtime: [],
      gencatRealtime: [],
      newLiveFeedDetected: false
    };
  }

  const url = opts.url || NAP_CATALOG_URL;
  const fetchImpl = opts.fetchImpl || globalThis.fetch;
  const prev = opts.prevNap || {};

  assertAllowedURL(url);

  const headers = {
    'User-Agent': 'arribo-monbus-nap-check/1',
    Accept: 'application/json',
    ApiKey: apiKey
  };
  if (prev.etag) headers['If-None-Match'] = prev.etag;
  if (prev.lastModified) headers['If-Modified-Since'] = prev.lastModified;

  const res = await fetchImpl(url, {
    method: 'GET',
    headers,
    signal: AbortSignal.timeout(opts.timeoutMs ?? REQUEST_TIMEOUT_MS)
  });

  const etag = res.headers.get('etag') || prev.etag || '';
  const lastModified = res.headers.get('last-modified') || prev.lastModified || '';

  if (res.status === 304) {
    return {
      ok: true,
      skipped: false,
      status: 304,
      notModified: true,
      etag,
      lastModified,
      totalDatasets: prev.totalDatasets ?? 0,
      monbusStatic: prev.monbusStatic ?? [],
      monbusRealtime: prev.monbusRealtime ?? [],
      gencatRealtime: prev.gencatRealtime ?? [],
      newLiveFeedDetected: Array.isArray(prev.monbusRealtime) && prev.monbusRealtime.length > 0
    };
  }

  if (!res.ok) {
    return {
      ok: false,
      skipped: false,
      status: res.status,
      notModified: false,
      etag,
      lastModified,
      error: `NAP catalog returned HTTP ${res.status}`,
      totalDatasets: 0,
      monbusStatic: [],
      monbusRealtime: [],
      gencatRealtime: [],
      newLiveFeedDetected: false
    };
  }

  const payload = await res.json();
  const inspected = inspectNapCatalogPayload(payload);
  return {
    ok: true,
    skipped: false,
    status: res.status,
    notModified: false,
    etag,
    lastModified,
    ...inspected
  };
}

async function runCheck(opts = {}) {
  const nowMs = opts.nowMs ?? Date.now();
  const statePath = opts.statePath !== undefined ? opts.statePath : DEFAULT_STATE_PATH;
  const prevState = loadState(statePath);

  if (!opts.force && isPacedSkip(prevState, nowMs, opts.minIntervalMs ?? MIN_CHECK_INTERVAL_MS)) {
    return {
      skippedByPacing: true,
      checkedAt: new Date(nowMs).toISOString(),
      lastCheckedAt: prevState.checkedAt,
      gencat: prevState.gencat || null,
      nap: prevState.nap || null
    };
  }

  const gencat = await checkGencatFreshness({
    url: opts.gencatUrl || GENCAT_GTFS_URL,
    fetchImpl: opts.fetchImpl,
    nowMs,
    staleDays: opts.staleDays ?? DEFAULT_STALE_DAYS,
    prevGencat: prevState?.gencat,
    timeoutMs: opts.timeoutMs
  });

  const nap = await checkNapCatalog({
    url: opts.napUrl || NAP_CATALOG_URL,
    fetchImpl: opts.fetchImpl,
    napApiKey: opts.napApiKey,
    prevNap: prevState?.nap,
    timeoutMs: opts.timeoutMs
  });

  const report = {
    skippedByPacing: false,
    checkedAt: new Date(nowMs).toISOString(),
    gencat,
    nap
  };

  if (statePath && !opts.dryRun) {
    saveState(statePath, {
      checkedAt: report.checkedAt,
      gencat,
      nap
    });
  }

  return report;
}

function formatTextReport(report) {
  const lines = [];
  if (report.skippedByPacing) {
    lines.push(`Monbus/NAP check skipped (last run ${report.lastCheckedAt}, within 20h daily pacing; use --force to override).`);
    return lines.join('\n');
  }
  lines.push(`Monbus & Generalitat Open-Catalog Check (${report.checkedAt})`);
  const g = report.gencat;
  if (g) {
    const staleTag = g.stale ? `STALE (>${g.staleThresholdDays}d)` : 'fresh';
    lines.push(
      `  Generalitat GTFS: HTTP ${g.status}${g.notModified ? ' (304 Not Modified)' : ''} | Last-Modified: ${g.lastModified || 'n/a'} | ETag: ${g.etag || 'n/a'} | Age: ${g.ageDays ?? 'n/a'}d (${staleTag})`
    );
  }
  const n = report.nap;
  if (n) {
    if (n.skipped) {
      lines.push(`  Spain NAP Catalog: skipped (${n.reason})`);
    } else if (!n.ok) {
      lines.push(`  Spain NAP Catalog: error (${n.error})`);
    } else {
      lines.push(
        `  Spain NAP Catalog: HTTP ${n.status}${n.notModified ? ' (304 Not Modified)' : ''} | datasets=${n.totalDatasets} | monbusStatic=${n.monbusStatic.length} | monbusRealtime=${n.monbusRealtime.length} | gencatRealtime=${n.gencatRealtime.length}`
      );
      if (n.newLiveFeedDetected) {
        lines.push('  ALERT: New Monbus real-time dataset detected on Spain NAP!');
      }
    }
  }
  return lines.join('\n');
}

function parseArgs(argv) {
  const opts = { json: false, force: false, dryRun: false, help: false, staleDays: DEFAULT_STALE_DAYS };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--json') opts.json = true;
    else if (arg === '--force') opts.force = true;
    else if (arg === '--dry-run') opts.dryRun = true;
    else if (arg === '--help' || arg === '-h') opts.help = true;
    else if (arg === '--state' && i + 1 < argv.length) opts.statePath = argv[++i];
    else if (arg === '--stale-days' && i + 1 < argv.length) {
      const n = Number(argv[++i]);
      if (!Number.isFinite(n) || n <= 0) throw new Error('Invalid --stale-days value');
      opts.staleDays = n;
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }
  return opts;
}

async function main(argv = process.argv.slice(2)) {
  const opts = parseArgs(argv);
  if (opts.help) {
    console.log(
      'Usage: NAP_API_KEY=... node scripts/check_monbus_nap.js [--json] [--force] [--dry-run] [--state FILE] [--stale-days N]'
    );
    return;
  }
  const report = await runCheck(opts);
  if (opts.json) {
    console.log(JSON.stringify(report, null, 2));
  } else {
    console.log(formatTextReport(report));
  }
}

if (require.main === module) {
  main().catch(err => {
    console.error(`[monbus-nap-check] ${err.message}`);
    process.exitCode = 1;
  });
}

module.exports = {
  ALLOWED_HOSTS,
  GENCAT_GTFS_URL,
  NAP_CATALOG_URL,
  MIN_CHECK_INTERVAL_MS,
  DEFAULT_STALE_DAYS,
  assertAllowedURL,
  isPacedSkip,
  checkGencatFreshness,
  inspectNapCatalogPayload,
  checkNapCatalog,
  runCheck,
  formatTextReport,
  parseArgs
};
