'use strict';

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

const scraper = require('../scripts/scrape_avanza_schedules');

let passed = 0;
const failed = [];

function check(cond, msg) {
  if (cond) {
    passed++;
    return;
  }
  failed.push(msg);
}

function eq(actual, expected, msg) {
  check(actual === expected, `${msg} (expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)})`);
}

function makeLogger() {
  const logs = [];
  const warns = [];
  const errors = [];
  return {
    logs,
    warns,
    errors,
    log: (...args) => logs.push(args.join(' ')),
    warn: (...args) => warns.push(args.join(' ')),
    error: (...args) => errors.push(args.join(' '))
  };
}

function makeFixtureSchedules() {
  const dir = {
    pathId: '11',
    direction: 'I',
    directionName: 'Rodalies - Hospital',
    originStop: { id: '1016', name: 'Rodalies' },
    terminalStop: { id: '1001', name: 'Hospital de Mataró' },
    totalTravelSec: 2400,
    schedules: {
      weekday: ['06:00', '06:20'],
      saturday: ['07:00'],
      sunday: ['08:00']
    },
    stopTravelSecMap: { '1016': 0, '1017': 120, '1001': 2400 },
    stops: [
      { id: '1016', name: 'Rodalies' },
      { id: '1017', name: 'Estació' },
      { id: '1001', name: 'Hospital de Mataró' }
    ]
  };
  const out = {};
  for (let i = 1; i <= 8; i++) {
    out[String(i)] = {
      lineId: String(i),
      code: String(i),
      lineName: `Line ${i}`,
      directions: { [`${i}1`]: JSON.parse(JSON.stringify(dir)) }
    };
  }
  return out;
}

const noopDelay = async () => {};

(async () => {
  console.log('--- Avanza Scraper Fail-Fast & Maresme Fallback Tests ---\n');

  // =========================================================================
  console.log('📌 Test 1: postWithRetry fails fast on 0-byte text/html HTTP 200');
  // =========================================================================
  {
    let calls = 0;
    const logger = makeLogger();
    let caught = null;
    try {
      await scraper.postWithRetry(
        'https://mataro.avanzagrupo.com/detalleparada?_cmd=getHorarios',
        new URLSearchParams({ a: '1' }),
        3,
        {
          fetchImpl: async () => {
            calls++;
            return {
              ok: true,
              status: 200,
              statusText: 'OK',
              contentType: 'text/html; charset=UTF-8',
              setCookie: null,
              text: async () => ''
            };
          },
          delayImpl: noopDelay,
          logger
        }
      );
    } catch (err) {
      caught = err;
    }

    eq(calls, 1, '0-byte text/html HTTP 200 must fail on attempt 1 without retrying');
    check(caught instanceof scraper.UpstreamEmptyPayloadError, 'throws UpstreamEmptyPayloadError');
    eq(caught && caught.retryable, false, 'error is marked non-retryable');
    eq(caught && caught.status, 200, 'error records HTTP status 200');
    eq(caught && caught.contentType, 'text/html; charset=UTF-8', 'error records contentType');
    console.log('  ✓ Test 1 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 2: postWithRetry fails fast on non-empty text/html HTTP 200');
  // =========================================================================
  {
    let calls = 0;
    const logger = makeLogger();
    let caught = null;
    try {
      await scraper.postWithRetry(
        'https://mataro.avanzagrupo.com/detalleparada?_cmd=getHorarios',
        new URLSearchParams({ a: '1' }),
        3,
        {
          fetchImpl: async () => {
            calls++;
            return {
              ok: true,
              status: 200,
              statusText: 'OK',
              contentType: 'text/html;charset=utf-8',
              setCookie: null,
              text: async () => '<html><body>Portal page</body></html>'
            };
          },
          delayImpl: noopDelay,
          logger
        }
      );
    } catch (err) {
      caught = err;
    }

    eq(calls, 1, 'non-empty text/html HTTP 200 must fail on attempt 1 without retrying');
    check(caught instanceof scraper.UpstreamEmptyPayloadError, 'throws UpstreamEmptyPayloadError on text/html');
    console.log('  ✓ Test 2 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 3: postWithRetry preserves 3-attempt retries for HTTP 5xx and timeouts');
  // =========================================================================
  {
    let calls503 = 0;
    const logger503 = makeLogger();
    const res503 = await scraper.postWithRetry(
      'https://mataro.avanzagrupo.com/detalleparada?_cmd=getHorarios',
      new URLSearchParams({ a: '1' }),
      3,
      {
        fetchImpl: async () => {
          calls503++;
          return {
            ok: false,
            status: 503,
            statusText: 'Service Unavailable',
            contentType: 'text/plain',
            setCookie: null,
            text: async () => 'upstream busy'
          };
        },
        delayImpl: noopDelay,
        logger: logger503
      }
    );
    eq(calls503, 3, 'HTTP 503 retries all 3 attempts');
    eq(res503, null, 'HTTP 503 returns null after exhausting retries');
    check(logger503.warns.length === 1, 'HTTP 503 logs warning after retries');

    let callsTimeout = 0;
    const loggerTimeout = makeLogger();
    const resTimeout = await scraper.postWithRetry(
      'https://mataro.avanzagrupo.com/detalleparada?_cmd=getHorarios',
      new URLSearchParams({ a: '1' }),
      3,
      {
        fetchImpl: async () => {
          callsTimeout++;
          throw new Error('Request timed out (ETIMEDOUT)');
        },
        delayImpl: noopDelay,
        logger: loggerTimeout
      }
    );
    eq(callsTimeout, 3, 'socket timeout retries all 3 attempts');
    eq(resTimeout, null, 'socket timeout returns null after exhausting retries');
    console.log('  ✓ Test 3 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 4: fetchOriginHorarios & fetchStopHorarios raise UpstreamEmptyPayloadError on empty JSON fields');
  // =========================================================================
  {
    let originCalls = 0;
    let originErr = null;
    try {
      await scraper.fetchOriginHorarios('1', '11', 'I', '1016', {
        fetchImpl: async () => {
          originCalls++;
          return {
            ok: true,
            status: 200,
            statusText: 'OK',
            contentType: 'application/json; charset=UTF-8',
            setCookie: null,
            text: async () => JSON.stringify({ horariosTeoricosResponse: '' })
          };
        },
        delayImpl: noopDelay,
        logger: makeLogger()
      });
    } catch (err) {
      originErr = err;
    }

    eq(originCalls, 1, 'empty horariosTeoricosResponse does not retry');
    check(originErr instanceof scraper.UpstreamEmptyPayloadError, 'empty horariosTeoricosResponse throws UpstreamEmptyPayloadError');
    eq(originErr && originErr.field, 'horariosTeoricosResponse', 'records empty field horariosTeoricosResponse');

    let stopCalls = 0;
    let stopErr = null;
    try {
      await scraper.fetchStopHorarios('1', '1017', '1', {
        fetchImpl: async () => {
          stopCalls++;
          return {
            ok: true,
            status: 200,
            statusText: 'OK',
            contentType: 'application/json',
            setCookie: null,
            text: async () => JSON.stringify({ horariosIdajson: '   ' })
          };
        },
        delayImpl: noopDelay,
        logger: makeLogger()
      });
    } catch (err) {
      stopErr = err;
    }

    eq(stopCalls, 1, 'empty horariosIdajson does not retry');
    check(stopErr instanceof scraper.UpstreamEmptyPayloadError, 'empty horariosIdajson throws UpstreamEmptyPayloadError');
    eq(stopErr && stopErr.field, 'horariosIdajson', 'records empty field horariosIdajson');

    // Valid payloads still parse cleanly
    const validOrigin = await scraper.fetchOriginHorarios('1', '11', 'I', '1016', {
      fetchImpl: async () => ({
        ok: true,
        status: 200,
        statusText: 'OK',
        contentType: 'application/json',
        setCookie: null,
        text: async () => JSON.stringify({
          horariosTeoricosResponse: JSON.stringify([{ dayType: 'Feiners', schedules: ['06:00'] }])
        })
      }),
      delayImpl: noopDelay,
      logger: makeLogger()
    });
    check(Array.isArray(validOrigin) && validOrigin[0].dayType === 'Feiners', 'valid horariosTeoricosResponse parses cleanly');
    console.log('  ✓ Test 4 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 5: scrapeNetwork aborts on single-stop probe, preserves files, and reports Maresme cross-check');
  // =========================================================================
  {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-avanza-test-'));
    const dataPath = path.join(tmpDir, 'mataro_schedules.json');
    const archivePath = path.join(tmpDir, 'avanza_raw_timetables.json');
    const seasonsPath = path.join(tmpDir, 'mataro_schedules.seasons.json');

    const initialSchedulesText = JSON.stringify(makeFixtureSchedules(), null, 2);
    const initialArchiveText = JSON.stringify({ sentinel: 'do-not-overwrite' });
    const initialSeasonsText = JSON.stringify({ seasons: { winter: {}, summer: {} } });

    fs.writeFileSync(dataPath, initialSchedulesText, 'utf8');
    fs.writeFileSync(archivePath, initialArchiveText, 'utf8');
    fs.writeFileSync(seasonsPath, initialSeasonsText, 'utf8');

    const requestedUrls = [];
    const logger = makeLogger();

    const mockMaresme = {
      OUTPUT_PATH: seasonsPath,
      scrapeSeasons: async () => ({ seasons: { winter: {}, summer: {} }, orders: {} }),
      diffAgainstShipped: () => []
    };

    const result = await scraper.scrapeNetwork({
      dataPath,
      archivePath,
      seasonsPath,
      maresmeModule: mockMaresme,
      delayImpl: noopDelay,
      logger,
      fetchImpl: async (url) => {
        requestedUrls.push(url);
        if (url.includes('getHorariosTeoricos')) {
          return {
            ok: true,
            status: 200,
            statusText: 'OK',
            contentType: 'application/json; charset=UTF-8',
            setCookie: null,
            text: async () => JSON.stringify({ horariosTeoricosResponse: '' })
          };
        }
        if (url.includes('getHorarios')) {
          return {
            ok: true,
            status: 200,
            statusText: 'OK',
            contentType: 'text/html; charset=UTF-8',
            setCookie: null,
            text: async () => ''
          };
        }
        // Session init GET /detalle-linea?idBusLine=1
        return {
          ok: true,
          status: 200,
          statusText: 'OK',
          contentType: 'text/html; charset=UTF-8',
          setCookie: ['JSESSIONID=test123; Path=/'],
          text: async () => '<html>ok</html>'
        };
      }
    });

    eq(result.aborted, true, 'scrapeNetwork reports aborted=true');
    eq(result.exitCode, 3, 'scrapeNetwork returns diagnostic exit code 3');
    eq(requestedUrls.length, 3, 'only session init + 1 origin probe + 1 stop probe are sent (no 8-line loop)');
    eq(fs.readFileSync(dataPath, 'utf8'), initialSchedulesText, 'mataro_schedules.json is not overwritten on abort');
    eq(fs.readFileSync(archivePath, 'utf8'), initialArchiveText, 'avanza_raw_timetables.json is not overwritten on abort');
    eq(fs.readFileSync(seasonsPath, 'utf8'), initialSeasonsText, 'mataro_schedules.seasons.json is not modified (read-only)');
    check(result.maresmeCheck && result.maresmeCheck.ok === true && result.maresmeCheck.drift === false, 'Maresme cross-check reports ok with 0 drift');

    const combinedErr = logger.errors.join('\n');
    check(combinedErr.includes('getHorariosTeoricos'), 'diagnostic log names getHorariosTeoricos endpoint');
    check(combinedErr.includes('getHorarios'), 'diagnostic log names getHorarios endpoint');
    check(combinedErr.includes('maresme.net matches src/data/mataro_schedules.seasons.json'), 'diagnostic log includes Maresme summary');
    check(combinedErr.includes('node scripts/scrape_maresme_timetables.js --diff'), 'diagnostic log includes operator guidance');

    // Also test drift reporting
    const driftLogger = makeLogger();
    const driftResult = await scraper.scrapeNetwork({
      dataPath,
      archivePath,
      seasonsPath,
      maresmeModule: {
        OUTPUT_PATH: seasonsPath,
        scrapeSeasons: async () => ({ seasons: { winter: {}, summer: {} }, orders: {} }),
        diffAgainstShipped: () => [
          { season: 'winter', line: 1, dir: '11', day: 'weekday', field: 'schedules', diff: 'departures: 76 shipped vs 75 fresh' }
        ]
      },
      delayImpl: noopDelay,
      logger: driftLogger,
      fetchImpl: async (url) => {
        if (url.includes('getHorariosTeoricos')) {
          return { ok: true, status: 200, statusText: 'OK', contentType: 'application/json', setCookie: null, text: async () => '{"horariosTeoricosResponse":""}' };
        }
        if (url.includes('getHorarios')) {
          return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => '' };
        }
        return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => 'ok' };
      }
    });
    eq(driftResult.exitCode, 3, 'drift case still returns exit code 3');
    check(driftResult.maresmeCheck.drift === true && driftResult.maresmeCheck.differences.length === 1, 'drift case captures Maresme differences');
    check(driftLogger.errors.join('\n').includes('DRIFT DETECTED'), 'drift case logs DRIFT DETECTED summary');

    fs.rmSync(tmpDir, { recursive: true, force: true });
    console.log('  ✓ Test 5 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 6: Offline/failing maresme.net cross-check still exits cleanly with code 3');
  // =========================================================================
  {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-avanza-offline-'));
    const dataPath = path.join(tmpDir, 'mataro_schedules.json');
    const archivePath = path.join(tmpDir, 'avanza_raw_timetables.json');
    const seasonsPath = path.join(tmpDir, 'mataro_schedules.seasons.json');

    const initialSchedulesText = JSON.stringify(makeFixtureSchedules(), null, 2);
    fs.writeFileSync(dataPath, initialSchedulesText, 'utf8');
    fs.writeFileSync(seasonsPath, JSON.stringify({ seasons: { winter: {}, summer: {} } }), 'utf8');

    const logger = makeLogger();
    const result = await scraper.scrapeNetwork({
      dataPath,
      archivePath,
      seasonsPath,
      maresmeModule: {
        OUTPUT_PATH: seasonsPath,
        scrapeSeasons: async () => { throw new Error('getaddrinfo ENOTFOUND maresme.net'); },
        diffAgainstShipped: () => []
      },
      delayImpl: noopDelay,
      logger,
      fetchImpl: async (url) => {
        if (url.includes('getHorariosTeoricos')) {
          return { ok: true, status: 200, statusText: 'OK', contentType: 'application/json', setCookie: null, text: async () => '{"horariosTeoricosResponse":""}' };
        }
        if (url.includes('getHorarios')) {
          return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => '' };
        }
        return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => 'ok' };
      }
    });

    eq(result.aborted, true, 'offline fallback still aborts cleanly');
    eq(result.exitCode, 3, 'offline fallback still returns exit code 3');
    eq(result.maresmeCheck.ok, false, 'maresmeCheck.ok is false when maresme.net fails');
    check(logger.errors.join('\n').includes('ENOTFOUND maresme.net'), 'fallback error is logged');
    eq(fs.readFileSync(dataPath, 'utf8'), initialSchedulesText, 'mataro_schedules.json remains untouched');
    check(!fs.existsSync(archivePath), 'archive file is not created on abort');

    fs.rmSync(tmpDir, { recursive: true, force: true });
    console.log('  ✓ Test 6 Passed');
  }

  // =========================================================================
  console.log('\n📌 Test 7: CLI main() exits with dedicated code 3 on empty Avanza payloads and code 1 on network error');
  // =========================================================================
  {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-avanza-cli-'));
    const dataPath = path.join(tmpDir, 'mataro_schedules.json');
    const archivePath = path.join(tmpDir, 'avanza_raw_timetables.json');
    const seasonsPath = path.join(tmpDir, 'mataro_schedules.seasons.json');
    fs.writeFileSync(dataPath, JSON.stringify(makeFixtureSchedules(), null, 2), 'utf8');
    fs.writeFileSync(seasonsPath, JSON.stringify({ seasons: { winter: {}, summer: {} } }), 'utf8');

    const scraperModulePath = path.join(__dirname, '../scripts/scrape_avanza_schedules.js');

    const emptyChild = spawnSync(
      process.execPath,
      [
        '-e',
        `const s = require(${JSON.stringify(scraperModulePath)});
        s.main({
          dataPath: ${JSON.stringify(dataPath)},
          archivePath: ${JSON.stringify(archivePath)},
          seasonsPath: ${JSON.stringify(seasonsPath)},
          delayImpl: async () => {},
          maresmeModule: {
            OUTPUT_PATH: ${JSON.stringify(seasonsPath)},
            scrapeSeasons: async () => ({ seasons: { winter: {}, summer: {} }, orders: {} }),
            diffAgainstShipped: () => []
          },
          fetchImpl: async (url) => {
            if (url.includes('getHorariosTeoricos')) {
              return { ok: true, status: 200, statusText: 'OK', contentType: 'application/json', setCookie: null, text: async () => '{"horariosTeoricosResponse":""}' };
            }
            if (url.includes('getHorarios')) {
              return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => '' };
            }
            return { ok: true, status: 200, statusText: 'OK', contentType: 'text/html', setCookie: null, text: async () => 'ok' };
          }
        });`
      ],
      { encoding: 'utf8' }
    );

    eq(emptyChild.status, 3, 'CLI exits with code 3 on empty Avanza payloads');
    check(emptyChild.stderr.includes('node scripts/scrape_maresme_timetables.js --diff'), 'CLI stderr prints operator guidance');

    const fatalChild = spawnSync(
      process.execPath,
      [
        '-e',
        `const s = require(${JSON.stringify(scraperModulePath)});
        s.main({
          dataPath: ${JSON.stringify(dataPath)},
          archivePath: ${JSON.stringify(archivePath)},
          fetchImpl: async () => { throw new Error('ECONNREFUSED'); }
        });`
      ],
      { encoding: 'utf8' }
    );

    eq(fatalChild.status, 1, 'CLI exits with code 1 on network/TLS error');

    fs.rmSync(tmpDir, { recursive: true, force: true });
    console.log('  ✓ Test 7 Passed');
  }

  console.log('\n=====================================================');
  console.log(`Passed: ${passed}, Failed: ${failed.length}`);
  if (failed.length) {
    console.error('\n🔴 FAILURES:');
    failed.forEach((f, i) => console.error(`  ${i + 1}. ${f}`));
    process.exit(1);
  }
  console.log('\n🎉 ALL AVANZA SCRAPER FAIL-FAST TESTS PASSED!\n');
})().catch((err) => {
  console.error('\n🔴 SUITE ERROR:', err && err.stack ? err.stack : err);
  process.exit(1);
});
