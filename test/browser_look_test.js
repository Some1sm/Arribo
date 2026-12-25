'use strict';

/**
 * test/browser_look_test.js
 *
 * What only a real browser can tell: that a hidden element is not on the screen, and that the
 * stops of a line sit on the line, and that a stop's label can be read in both themes. jsdom has no layout, so web/test cannot see either.
 *
 * Needs Chrome or Chromium and web/node_modules; without them it says so and is skipped (the CI
 * images have no browser). ARRIBO_BROWSER_TEST=1 turns the skip into a failure. The pages are
 * built from web/ and answered by a small made-up line, so neither the server nor the network is used.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { spawn, spawnSync, execFileSync } = require('node:child_process');

const ROOT = path.resolve(__dirname, '..');
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function skip(reason) {
  if (process.env.ARRIBO_BROWSER_TEST === '1') throw new Error(`browser test asked for, but ${reason}`);
  console.log(`SKIPPED browser look test: ${reason}`);
  process.exit(0);
}

function findBrowser() {
  const names = [process.env.CHROME_PATH, 'google-chrome-stable', 'google-chrome', 'chromium', 'chromium-browser'].filter(Boolean);
  return names.find((name) => spawnSync(name, ['--version'], { stdio: 'ignore' }).status === 0);
}

/* A line that goes straight east and straight back a little to the north, with a stop at each kilometre. */
const LAT = { 0: 41.54, 1: 41.55 };
const stopsOf = (dir) => Array.from({ length: 6 }, (_, i) => ({ id: `${dir}${i}`, name: `Stop ${dir}${i}`, seq: i + 1, lat: LAT[dir], lon: 2.4 + i * 0.012, isCancelled: dir === 0 && i === 2 }));
const pathOf = (dir) => stopsOf(dir).map((s) => [s.lat, s.lon]);
const DIRECTIONS = [0, 1].map((dir) => ({ dirId: String(dir), name: `Way ${dir}`, polyline: pathOf(dir), stops: stopsOf(dir) }));
const LINE = {
  lineId: '3', id: '3', code: 'L3', name: 'A - B', color: '#0055aa', agencyId: 'mataro', agency: 'Mataró Bus', mode: 'Bus',
  direction: 'both', directions: DIRECTIONS.map(({ dirId, name }) => ({ dirId, name })), allDirections: DIRECTIONS,
  stops: stopsOf(0), coords: pathOf(0), secondaryStops: stopsOf(1), secondaryCoords: pathOf(1), secondaryColor: '#e2660a', activeBuses: [],
};
const SPEEDS = {
  success: true, basis: 'gps',
  directions: [0, 1].map((dir) => ({
    directionId: dir, total: {}, missing: 0,
    sections: pathOf(dir).slice(1).map((to, i) => ({ from: 'a', to: 'b', fromAt: pathOf(dir)[i], toAt: to, runs: 2 + i * 3, realKmh: 6 + i * 7 })),
  })),
};
const ANSWERS = [
  [/^\/api\/lines$/, { lines: [{ id: '3', code: 'L3', name: 'A - B', color: '#0055aa', agencyId: 'mataro' }], operators: [{ id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus', positions: 'gps' }] }],
  [/^\/api\/analytics\/speeds$/, SPEEDS],
  [/^\/api\/line\/3$/, { success: true, data: LINE }],
];
const TYPES = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.json': 'application/json', '.webmanifest': 'application/manifest+json', '.png': 'image/png' };

function servePages(dir) {
  const server = http.createServer((req, res) => {
    const { pathname } = new URL(req.url, 'http://localhost');
    if (pathname.startsWith('/api/')) {
      const known = ANSWERS.find(([re]) => re.test(decodeURIComponent(pathname)));
      res.writeHead(known ? 200 : 404, { 'content-type': 'application/json' });
      res.end(JSON.stringify(known ? known[1] : {}));
      return;
    }
    const name = pathname === '/' ? 'index.html' : path.extname(pathname) ? pathname : `${pathname}.html`;
    const file = path.join(dir, path.normalize(name));
    // Without the service worker: it would answer a later page from its cache.
    if (!file.startsWith(dir + path.sep) || pathname === '/sw.js' || !fs.existsSync(file)) {
      res.writeHead(404);
      res.end();
      return;
    }
    res.writeHead(200, { 'content-type': TYPES[path.extname(file)] || 'application/octet-stream' });
    fs.createReadStream(file).pipe(res);
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve(server)));
}

/** Chrome over its debugging port: enough to open a page, press and measure. */
async function openBrowser(command, profile) {
  const child = spawn(command, [
    '--headless=new', '--no-sandbox', `--user-data-dir=${profile}`, '--remote-debugging-port=0', '--no-first-run', '--disable-extensions',
    '--disable-background-networking', '--disable-component-update', '--hide-scrollbars',
    // Nothing outside this computer: no tiles, no fonts, no telemetry.
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', 'about:blank',
  ], { stdio: 'ignore' });
  const portFile = path.join(profile, 'DevToolsActivePort');
  let target;
  for (let i = 0; i < 100 && !target; i += 1) {
    await sleep(100);
    if (!fs.existsSync(portFile)) continue;
    const port = fs.readFileSync(portFile, 'utf8').split('\n')[0];
    target = await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json()).then((all) => all.find((x) => x.type === 'page'), () => null);
  }
  if (!target) {
    child.kill();
    throw new Error('the browser did not start');
  }
  const socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = reject; });
  const waiting = new Map();
  const errors = [];
  let id = 0;
  socket.onmessage = (message) => {
    const data = JSON.parse(message.data);
    if (data.method === 'Runtime.exceptionThrown') errors.push(data.params.exceptionDetails.exception?.description ?? data.params.exceptionDetails.text);
    waiting.get(data.id)?.(data);
    waiting.delete(data.id);
  };
  const send = (method, params = {}) => new Promise((resolve) => {
    id += 1;
    waiting.set(id, resolve);
    socket.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (fn, ...args) => {
    const answer = await send('Runtime.evaluate', { expression: `(${fn})(...${JSON.stringify(args)})`, awaitPromise: true, returnByValue: true });
    if (answer.result?.exceptionDetails) throw new Error(answer.result.exceptionDetails.exception?.description ?? 'evaluation failed');
    return answer.result?.result?.value;
  };
  for (const domain of ['Page', 'Runtime']) await send(`${domain}.enable`);
  return {
    errors,
    evaluate,
    async open(url, width, height) {
      const mobile = width < 800;
      await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile });
      await send('Emulation.setTouchEmulationEnabled', { enabled: mobile });
      // From another page, so that a change of the hash alone still loads it.
      await send('Page.navigate', { url: 'about:blank' });
      await send('Page.navigate', { url });
    },
    async until(what, fn, ...args) {
      for (const end = Date.now() + 15000; Date.now() < end; await sleep(100)) if (await evaluate(fn, ...args).catch(() => false)) return;
      throw new Error(`never happened: ${what}`);
    },
    async close() {
      const gone = new Promise((resolve) => { child.once('exit', resolve); });
      void send('Browser.close');
      const timer = setTimeout(() => child.kill('SIGKILL'), 3000);
      await gone;
      clearTimeout(timer);
    },
  };
}

/* In the page. */
/* global document, getComputedStyle, localStorage, MouseEvent */

const shownThoughHidden = () => [...document.querySelectorAll('[hidden]')]
  .filter((el) => el.getClientRects().length > 0)
  .map((el) => `<${el.localName} id="${el.id}" class="${el.getAttribute('class') ?? ''}">`);

/** How far, in pixels, the middle of the line is from the middle of each stop's dot, above or below. */
const stopsOffLine = () => {
  const canvas = document.querySelector('#map-container canvas');
  const box = canvas.getBoundingClientRect();
  const scale = canvas.width / box.width;
  const { data } = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height);
  const painted = (x, y) => data[(Math.round((y - box.y) * scale) * canvas.width + Math.round((x - box.x) * scale)) * 4 + 3] > 120;
  return [...document.querySelectorAll('.c10-stop-marker .stop-marker-dot')].map((dot) => {
    const r = dot.getBoundingClientRect();
    const [x, y] = [r.x + r.width / 2, r.y + r.height / 2];
    // A few pixels to each side: the second direction is dashed and the stop may be over a gap.
    const rows = Array.from({ length: 41 * 13 }, (_, i) => ({ dx: (i % 13) - 6, dy: (Math.floor(i / 13) - 20) / 2 }))
      .filter(({ dx, dy }) => painted(x + dx, y + dy - 0.5));
    return rows.length ? rows.reduce((sum, { dy }) => sum + dy, 0) / rows.length : null;
  });
};

/** The label of a cancelled stop, in a theme: how many times brighter each text or its background is than the other. */
const labelContrast = async (theme) => {
  document.documentElement.setAttribute('data-theme', theme);
  const marker = document.querySelector('.c10-stop-marker.cancelled');
  marker.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
  await new Promise((resolve) => { setTimeout(resolve, 500); }); // the fade of the label and of the theme
  const rgba = (colour) => { const [r, g, b, a = 1] = colour.match(/[\d.]+/g).map(Number); return { rgb: [r, g, b], a }; };
  const light = (rgb) => rgb.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
  const behind = (el) => { const { rgb, a } = rgba(getComputedStyle(el).backgroundColor); return a > 0.9 ? rgb : behind(el.parentElement); };
  const out = [...document.querySelectorAll('.leaflet-tooltip *')].filter((el) => !el.children.length).map((el) => {
    const [a, b] = [light(rgba(getComputedStyle(el).color).rgb), light(behind(el))];
    return { text: el.textContent, ratio: Math.round((Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05) * 10) / 10 };
  });
  marker.dispatchEvent(new MouseEvent('mouseout', { bubbles: true }));
  return out;
};

const isUp = (selector) => Boolean(document.querySelector(selector));

(async () => {
  const command = findBrowser();
  if (!command) skip('there is no Chrome or Chromium here');
  if (!fs.existsSync(path.join(ROOT, 'web/node_modules'))) skip('web/node_modules is missing (npm ci in web/)');

  const scratch = fs.mkdtempSync(path.join(process.env.DATA_DIR || os.tmpdir(), 'arribo-look-'));
  const pages = path.join(scratch, 'public');
  execFileSync(process.execPath, [path.join(ROOT, 'scripts/build_public.js'), pages], { cwd: ROOT, stdio: ['ignore', 'ignore', 'inherit'] });
  const server = await servePages(pages);
  const base = `http://127.0.0.1:${server.address().port}`;
  const browser = await openBrowser(command, path.join(scratch, 'profile'));
  try {
    const nothingHiddenShows = async (where) => assert.deepEqual(await browser.evaluate(shownThoughHidden), [], `${where}: these are hidden but can be seen`);
    for (const [width, height] of [[390, 844], [1366, 850]]) {
      for (const [page, ready] of [['/', '#network-map-container canvas'], ['/plan', '#page-planner-results'], ['/dades', '#main-content h1, #main-content h2'], ['/sobre', 'main']]) {
        await browser.open(base + page, width, height);
        await browser.until(`${page} at ${width}`, isUp, ready);
        await sleep(300);
        await nothingHiddenShows(`${page} at ${width}`);
      }

      await browser.evaluate(() => localStorage.setItem('arribo_nerd_mode', 'off'));
      await browser.open(`${base}/#l3`, width, height);
      await browser.until(`the line at ${width}`, isUp, '.c10-stop-marker .stop-marker-dot');
      await sleep(1200);
      await nothingHiddenShows(`the line at ${width}`);
      const off = await browser.evaluate(stopsOffLine);
      assert.equal(off.length, 12, 'both directions have their stops');
      assert.ok(off.every((d) => d !== null && Math.abs(d) <= 1.5), `stops off the line at ${width}, in pixels: ${off.join(' ')}`);

      for (const theme of width < 800 ? [] : ['light', 'dark']) {
        const label = await browser.evaluate(labelContrast, theme);
        assert.equal(label.length, 3, 'the label says it is out of service, which stop and why');
        assert.deepEqual(label.filter(({ ratio }) => ratio < 4.5), [], `${theme}: these cannot be read on the label of a stop`);
      }

      // The speeds are for the technical mode: painted along the same line, with a key.
      await browser.evaluate(() => localStorage.setItem('arribo_nerd_mode', 'on'));
      await browser.open(`${base}/#l3`, width, height);
      await browser.until('the speed button', () => document.querySelector('#btn-map-toggle-traffic')?.getClientRects().length > 0);
      await browser.until('the line again', isUp, '.c10-stop-marker .stop-marker-dot');
      await browser.evaluate(() => document.querySelector('#btn-map-toggle-traffic').click());
      await browser.until('the speeds', isUp, '#map-container.has-speeds');
      await sleep(1200);
      await nothingHiddenShows(`the speeds at ${width}`);
      const speeds = await browser.evaluate(stopsOffLine);
      assert.ok(speeds.length === 12 && speeds.every((d) => d !== null && Math.abs(d) <= 1.5), `stops off the painted line at ${width}, in pixels: ${speeds.join(' ')}`);
      assert.equal(await browser.evaluate(() => document.querySelector('#map-speed-few').getClientRects().length > 0), true, 'the key explains the faded stretches');
      await browser.evaluate(() => localStorage.setItem('arribo_nerd_mode', 'off'));
    }
    assert.deepEqual(browser.errors, [], 'errors thrown in the pages');
    console.log('browser look test: hidden stays hidden and stops sit on their line, on a phone and on a computer; labels read in both themes');
  } finally {
    await browser.close();
    server.close();
    fs.rmSync(scratch, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
