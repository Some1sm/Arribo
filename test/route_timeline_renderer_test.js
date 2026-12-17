/**
 * test/route_timeline_renderer_test.js
 *
 * Verifies TransitApp.prototype.renderRouteTimeline and its shared helpers in public/js/app.js:
 *  - Single-direction and multi-direction initial renders (allDirections & secondaryStops)
 *  - Stop-state precedence (has-bus > passed > target > default)
 *  - In-place DOM updates preserving element identity and scrollLeft
 *  - Stop-count mismatch fallback to full re-render in BOTH single- and multi-direction modes
 *  - Scroll position restoration and updateTimelineScrollButtons calls
 *  - HTML escaping via this.esc for malicious direction/stop fields
 *  - Edge cases: missing container, empty single-direction stops, missing d.stops
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const utilsSrc = fs.readFileSync(path.join(ROOT, 'public/js/utils.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');
const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing route timeline renderer...');

function parseTracksFromHtml(html) {
  const tracks = [];
  const trackParts = String(html).split('<div class="corridor-timeline-track">');
  for (let i = 1; i < trackParts.length; i++) {
    const trackChunk = trackParts[i].split('<button type="button" class="btn-timeline-scroll btn-timeline-scroll-right"')[0];
    const steps = [];
    const stepRegex = /<div class="(corridor-step[^"]*)"[^>]*>[\s\S]*?<div class="(step-node[^"]*)">\s*<span>([\s\S]*?)<\/span>\s*<\/div>/g;
    let match;
    while ((match = stepRegex.exec(trackChunk)) !== null) {
      const spanEl = { textContent: match[3] };
      const nodeEl = {
        className: match[2],
        querySelector(sel) {
          return sel === 'span' ? spanEl : null;
        }
      };
      const stepEl = {
        className: match[1],
        querySelector(sel) {
          return sel === '.step-node' ? nodeEl : null;
        },
        _nodeEl: nodeEl,
        _spanEl: spanEl
      };
      steps.push(stepEl);
    }

    tracks.push({
      scrollLeft: 0,
      scrollWidth: 600,
      clientWidth: 300,
      _steps: steps,
      querySelectorAll(sel) {
        return sel === '.corridor-step' ? steps : [];
      },
      closest() {
        return null;
      }
    });
  }
  return tracks;
}

function createMockContainer(id = '') {
  const classes = new Set();
  let html = '';
  let tracks = [];
  let innerHTMLSetCount = 0;

  return {
    id,
    textContent: '',
    dataset: {},
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
      contains(c) { return classes.has(c); }
    },
    get innerHTML() {
      return html;
    },
    set innerHTML(val) {
      html = String(val);
      innerHTMLSetCount += 1;
      tracks = parseTracksFromHtml(html);
    },
    get _innerHTMLSetCount() {
      return innerHTMLSetCount;
    },
    querySelector(sel) {
      if (sel === '.corridor-timeline-track') return tracks[0] || null;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === '.corridor-timeline-track') return tracks;
      return [];
    }
  };
}

function loadTransitApp() {
  const elements = new Map();
  const getOrCreate = (id) => {
    if (!elements.has(id)) elements.set(id, createMockContainer(id));
    return elements.get(id);
  };

  const i18nMock = {
    t(key, vars) {
      if (!vars) return key;
      const serialized = Object.keys(vars)
        .sort()
        .map((k) => `${k}=${vars[k]}`)
        .join(',');
      return `${key}[${serialized}]`;
    }
  };

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Boolean,
    Array,
    Object,
    RegExp,
    Map,
    Set,
    JSON,
    URL,
    isNaN,
    parseInt,
    parseFloat,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    window: null,
    document: {
      getElementById(id) {
        return elements.has(id) ? elements.get(id) : null;
      },
      addEventListener() {},
      querySelector() { return null; },
      querySelectorAll() { return []; }
    },
    navigator: {},
    localStorage: { getItem() { return null; }, setItem() {}, removeItem() {} }
  };

  sandbox.window = sandbox;
  sandbox.ArriboI18n = i18nMock;
  sandbox.addEventListener = () => {};
  sandbox.removeEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });
  sandbox.location = { search: '', pathname: '/', hash: '' };
  sandbox.history = { replaceState() {} };
  sandbox.globalThis = sandbox;

  vm.createContext(sandbox);
  vm.runInContext(utilsSrc, sandbox, { filename: 'public/js/utils.js' });
  vm.runInContext(`${appSrc}\nthis.__TransitApp = TransitApp;`, sandbox, {
    filename: 'public/js/app.js'
  });

  const TransitApp = sandbox.__TransitApp;
  assert.equal(typeof TransitApp, 'function', 'TransitApp class loaded from public/js/app.js');

  function makeApp(overrides = {}) {
    const app = Object.create(TransitApp.prototype);
    app.activeLineId = 'L1';
    app.activeDirection = '1';
    app._scrollButtonTracks = [];
    app.updateTimelineScrollButtons = (track) => {
      app._scrollButtonTracks.push(track);
    };
    return Object.assign(app, overrides);
  }

  return { TransitApp, makeApp, elements, getOrCreate };
}

// 1. Single-direction initial render & stop-state precedence (has-bus > passed > target > default)
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeLineId: 'L1', activeDirection: '1' });
  const container = getOrCreate('corridor-timeline-container');
  const titleEl = getOrCreate('corridor-title-text');
  container.classList.add('multi-dir-grid');

  const stops = [
    { id: 'S1', seq: 1, name: 'Pl. Tereses', zone: 'Centre' },
    { mouteStopId: 'S2', seq: 2, name: 'Hospital', zone: 'Nord' },
    { code: 'S3', seq: 3, name: 'Cirera' },
    { id: 'S4', seq: 4, name: 'Rodalies', zone: 'Sud' },
    { id: 'S5', name: 'Terminus' } // missing seq falls back to idx + 1 = 5
  ];

  // primaryBus has fromSeq=3, toSeq=4:
  // - S1 (seq 1): passed (< 3)
  // - S2 (seq 2): passed (< 3), ALSO target -> passed wins over target!
  // - S3 (seq 3): has-bus (fromSeq === 3) -> has-bus wins
  // - S4 (seq 4): has-bus (toSeq === 4)
  // - S5 (no seq): default -> '5'
  app.renderRouteTimeline(
    {
      id: 'L1',
      code: 'L1',
      name: 'Circular',
      stops,
      activeBuses: [{ fromSeq: 3, toSeq: 4 }]
    },
    'S2'
  );

  assert.equal(titleEl.textContent, 'timeline.title[code=L1,name=Circular]');
  assert.equal(container.classList.contains('multi-dir-grid'), false);
  assert.equal(container.dataset.routeKey, 'L1_1');
  assert.equal(container._innerHTMLSetCount, 1);
  assert.equal(app._scrollButtonTracks.length, 1);

  const track = container.querySelector('.corridor-timeline-track');
  assert.ok(track, 'track rendered');
  const stepEls = track.querySelectorAll('.corridor-step');
  assert.equal(stepEls.length, 5);

  assert.equal(stepEls[0].className, 'corridor-step passed');
  assert.equal(stepEls[0]._nodeEl.className, 'step-node passed');
  assert.equal(stepEls[0]._spanEl.textContent, '✓');

  assert.equal(stepEls[1].className, 'corridor-step passed');
  assert.equal(stepEls[1]._nodeEl.className, 'step-node passed');
  assert.equal(stepEls[1]._spanEl.textContent, '✓');

  assert.equal(stepEls[2].className, 'corridor-step ');
  assert.equal(stepEls[2]._nodeEl.className, 'step-node has-bus');
  assert.equal(stepEls[2]._spanEl.textContent, '🚌');

  assert.equal(stepEls[3].className, 'corridor-step ');
  assert.equal(stepEls[3]._nodeEl.className, 'step-node has-bus');
  assert.equal(stepEls[3]._spanEl.textContent, '🚌');

  assert.equal(stepEls[4].className, 'corridor-step ');
  assert.equal(stepEls[4]._nodeEl.className, 'step-node');
  assert.equal(stepEls[4]._spanEl.textContent, '5');

  // Verify fallback zone label and target precedence when not passed/has-bus
  assert.ok(container.innerHTML.includes('#3 • stop.fallbackName'));
  assert.ok(container.innerHTML.includes('#5 • stop.fallbackName'));

  // Re-render with S5 as target and no buses on S5: target wins over default
  app.renderRouteTimeline(
    {
      id: 'L1',
      code: 'L1',
      name: 'Circular',
      stops,
      activeBuses: [{ fromSeq: 2, toSeq: 2 }]
    },
    'S5'
  );
  // In-place update happened (same routeKey & stop count)
  assert.equal(container._innerHTMLSetCount, 1, 'in-place update does not rewrite innerHTML');
  assert.equal(stepEls[4]._nodeEl.className, 'step-node target');
  assert.equal(stepEls[4]._spanEl.textContent, '⭐');
  assert.equal(stepEls[1]._nodeEl.className, 'step-node has-bus');
  assert.equal(stepEls[1]._spanEl.textContent, '🚌');
  assert.equal(stepEls[2]._nodeEl.className, 'step-node');
  assert.equal(stepEls[2]._spanEl.textContent, '3');
  assert.equal(app._scrollButtonTracks.length, 2);
  assert.equal(app._scrollButtonTracks[1], track, 'in-place update passes existing track to updateTimelineScrollButtons');

  // Verify has-bus wins over target when bus is on target stop
  app.renderRouteTimeline(
    {
      id: 'L1',
      code: 'L1',
      name: 'Circular',
      stops,
      activeBuses: [{ fromSeq: 3, toSeq: 3 }]
    },
    'S3'
  );
  assert.equal(container._innerHTMLSetCount, 1);
  assert.equal(stepEls[2]._nodeEl.className, 'step-node has-bus');
  assert.equal(stepEls[2]._spanEl.textContent, '🚌');

  ok('single-direction render, stop-state precedence, and in-place DOM patching work as expected');
}

// 2. Single-direction stop-count mismatch fallback & scroll restoration
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeLineId: 'L2', activeDirection: '1' });
  const container = getOrCreate('corridor-timeline-container');

  const initialStops = [
    { id: 'A1', seq: 1, name: 'Stop 1' },
    { id: 'A2', seq: 2, name: 'Stop 2' }
  ];
  app.renderRouteTimeline({ id: 'L2', stops: initialStops, activeBuses: [] }, 'A1');
  assert.equal(container._innerHTMLSetCount, 1);

  const firstTrack = container.querySelector('.corridor-timeline-track');
  firstTrack.scrollLeft = 185;

  // Same routeKey, different stop count -> must fall through to full re-render and restore scrollLeft
  const expandedStops = [
    ...initialStops,
    { id: 'A3', seq: 3, name: 'Stop 3' }
  ];
  app.renderRouteTimeline({ id: 'L2', stops: expandedStops, activeBuses: [] }, 'A3');
  assert.equal(container._innerHTMLSetCount, 2, 'stop-count mismatch triggers full re-render');

  const newTrack = container.querySelector('.corridor-timeline-track');
  assert.notEqual(newTrack, firstTrack, 'new track element created on fallback re-render');
  assert.equal(newTrack.scrollLeft, 185, 'scrollLeft restored after single-direction re-render');
  assert.equal(newTrack.querySelectorAll('.corridor-step').length, 3);
  ok('single-direction stop-count mismatch falls back to full re-render and restores scroll');
}

// 3. Multi-direction initial render (allDirections & secondaryStops), bus filtering, and in-place update
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeLineId: 'L3', activeDirection: 'both' });
  const container = getOrCreate('corridor-timeline-container');

  const lineData = {
    id: 'L3',
    code: 'L3',
    name: 'Camí Ral',
    allDirections: [
      {
        dirId: '1',
        name: 'Hospital de Mataró',
        stops: [
          { id: 'D1S1', seq: 1, name: 'Inici' },
          { id: 'D1S2', seq: 2, name: 'Centre' },
          { id: 'D1S3', seq: 3, name: 'Hospital' }
        ]
      },
      {
        dirId: '0',
        name: 'Vista Alegre',
        stops: [
          { id: 'D0S1', seq: 1, name: 'Hospital' },
          { id: 'D0S2', seq: 2, name: 'Vista Alegre' }
        ]
      }
    ],
    activeBuses: [
      { direction: '1', fromSeq: 2, toSeq: 2, destination: 'Other' }, // matches dir 1 by direction id
      { direction: '9', fromSeq: 2, toSeq: 2, destination: 'Cap a Vista Alegre Nord' } // matches dir 0 by 8-char prefix
    ]
  };

  app.renderRouteTimeline(lineData, 'D1S3');
  assert.equal(container.classList.contains('multi-dir-grid'), true);
  assert.equal(container.dataset.routeKey, 'L3_both');
  assert.equal(container._innerHTMLSetCount, 1);

  const tracks = container.querySelectorAll('.corridor-timeline-track');
  assert.equal(tracks.length, 2);
  assert.equal(app._scrollButtonTracks.length, 2);

  // Direction 0 (dirId '1'): bus at seq 2 -> seq 1 passed, seq 2 has-bus, seq 3 target
  const dir0Steps = tracks[0].querySelectorAll('.corridor-step');
  assert.equal(dir0Steps[0]._nodeEl.className, 'step-node passed');
  assert.equal(dir0Steps[1]._nodeEl.className, 'step-node has-bus');
  assert.equal(dir0Steps[2]._nodeEl.className, 'step-node target');

  // Direction 1 (dirId '0'): bus matched by destination prefix at seq 2 -> seq 1 passed, seq 2 has-bus
  const dir1Steps = tracks[1].querySelectorAll('.corridor-step');
  assert.equal(dir1Steps[0]._nodeEl.className, 'step-node passed');
  assert.equal(dir1Steps[1]._nodeEl.className, 'step-node has-bus');

  // In-place update when stop counts match in all directions
  tracks[0].scrollLeft = 90;
  tracks[1].scrollLeft = 140;
  app.renderRouteTimeline(
    {
      ...lineData,
      activeBuses: [
        { direction: '1', fromSeq: 3, toSeq: 3 },
        { direction: '0', fromSeq: 1, toSeq: 1 }
      ]
    },
    'D0S2'
  );
  assert.equal(container._innerHTMLSetCount, 1, 'multi-direction in-place update preserves DOM');
  assert.equal(dir0Steps[1]._nodeEl.className, 'step-node passed');
  assert.equal(dir0Steps[2]._nodeEl.className, 'step-node has-bus');
  assert.equal(dir1Steps[0]._nodeEl.className, 'step-node has-bus');
  assert.equal(dir1Steps[1]._nodeEl.className, 'step-node target');
  assert.equal(tracks[0].scrollLeft, 90);
  assert.equal(tracks[1].scrollLeft, 140);

  // Multi-direction stop-count mismatch in ONE direction while routeKey stays the same:
  // Must NOT early-return with stale DOM; must fall through to full re-render and restore savedScrolls!
  const updatedLineData = {
    ...lineData,
    allDirections: [
      lineData.allDirections[0], // still 3 stops
      {
        ...lineData.allDirections[1],
        stops: [
          ...lineData.allDirections[1].stops,
          { id: 'D0S3', seq: 3, name: 'Nova Parada' }
        ] // changed from 2 to 3 stops
      }
    ],
    activeBuses: []
  };

  app.renderRouteTimeline(updatedLineData, 'D0S3');
  assert.equal(container._innerHTMLSetCount, 2, 'multi-direction stop-count mismatch triggers full re-render');

  const newTracks = container.querySelectorAll('.corridor-timeline-track');
  assert.equal(newTracks.length, 2);
  assert.notEqual(newTracks[0], tracks[0], 'tracks rebuilt on multi-direction mismatch');
  assert.equal(newTracks[0].scrollLeft, 90, 'dir 0 scrollLeft restored');
  assert.equal(newTracks[1].scrollLeft, 140, 'dir 1 scrollLeft restored');
  assert.equal(newTracks[1].querySelectorAll('.corridor-step').length, 3, 'dir 1 updated to 3 stops');
  assert.equal(newTracks[1].querySelectorAll('.corridor-step')[2]._nodeEl.className, 'step-node target');

  // Verify secondaryStops fallback creates 2 directions when allDirections is absent
  app.renderRouteTimeline(
    {
      id: 'L4',
      direction: 'both',
      directionName: 'Anada',
      stops: [{ id: 'X1', seq: 1, name: 'S1' }],
      secondaryStops: [{ id: 'Y1', seq: 1, name: 'S2' }],
      activeBuses: []
    },
    'Y1'
  );
  assert.equal(container.querySelectorAll('.corridor-timeline-track').length, 2);
  assert.ok(container.innerHTML.includes('<strong>Anada</strong>'));
  assert.ok(container.innerHTML.includes('<strong>timeline.dir2</strong>'));

  ok('multi-direction render, bus filtering, in-place update, mismatch fallback, and secondaryStops work as expected');
}

// 4. HTML escaping via this.esc in single- and multi-direction renders
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeLineId: 'L5', activeDirection: 'both' });
  const container = getOrCreate('corridor-timeline-container');

  app.renderRouteTimeline(
    {
      id: 'L5',
      allDirections: [
        {
          dirId: '1" onclick="alert(1)',
          name: 'Dir <script>alert(2)</script>',
          stops: [
            {
              id: 'S1" onmouseover="alert(3)',
              seq: 1,
              name: 'Pl. <b>Tereses</b>',
              zone: 'Zone <img src=x onerror=alert(4)>'
            }
          ]
        },
        {
          dirId: '0',
          name: 'Safe Dir',
          stops: [{ id: 'S2', seq: 1, name: 'Normal' }]
        }
      ],
      activeBuses: []
    },
    'S1'
  );

  const html = container.innerHTML;
  assert.ok(!html.includes('<script>alert(2)</script>'), 'escapes direction name');
  assert.ok(html.includes('&lt;script&gt;alert(2)&lt;/script&gt;'), 'preserves escaped direction name');
  assert.ok(!html.includes('onclick="alert(1)'), 'escapes dirId attribute');
  assert.ok(html.includes('data-dir-id="1&quot; onclick=&quot;alert(1)"'), 'preserves escaped dirId');
  assert.ok(!html.includes('onmouseover="alert(3)'), 'escapes stop data-target-id');
  assert.ok(html.includes('data-target-id="S1&quot; onmouseover=&quot;alert(3)"'), 'preserves escaped data-target-id');
  assert.ok(!html.includes('<b>Tereses</b>'), 'escapes stop name');
  assert.ok(html.includes('Pl. &lt;b&gt;Tereses&lt;/b&gt;'), 'preserves escaped stop name');
  assert.ok(!html.includes('<img src=x'), 'escapes stop zone');
  assert.ok(html.includes('&lt;img src=x onerror=alert(4)&gt;'), 'preserves escaped stop zone');
  ok('HTML escaping via this.esc protects direction and stop fields');
}

// 5. Edge cases: missing container, empty single-direction stops, missing d.stops
{
  const { makeApp, getOrCreate } = loadTransitApp();
  const app = makeApp({ activeLineId: 'L6', activeDirection: '1' });

  // Missing container should update title if present and return cleanly without throwing
  const titleEl = getOrCreate('corridor-title-text');
  assert.doesNotThrow(() => {
    app.renderRouteTimeline({ id: 'L6', name: 'Test', stops: [{ id: 'S1', seq: 1, name: 'A' }] }, 'S1');
  });
  assert.equal(titleEl.textContent, 'timeline.title[code=L6,name=Test]');

  // Empty stops in single-direction mode must return early without clearing existing container HTML
  const container = getOrCreate('corridor-timeline-container');
  container.innerHTML = '<div class="sentinel">keep-me</div>';
  container.classList.add('multi-dir-grid');
  const setsBefore = container._innerHTMLSetCount;

  app.renderRouteTimeline({ id: 'L6', stops: [] }, 'S1');
  assert.equal(container.classList.contains('multi-dir-grid'), false, 'multi-dir-grid removed');
  assert.equal(container.innerHTML, '<div class="sentinel">keep-me</div>', 'existing container preserved on empty stops');
  assert.equal(container._innerHTMLSetCount, setsBefore);

  // Missing d.stops and missing d.name in multi-direction mode should not throw
  app.activeDirection = 'both';
  assert.doesNotThrow(() => {
    app.renderRouteTimeline(
      {
        id: 'L6',
        allDirections: [
          { dirId: '1', name: 'Dir A' }, // missing stops
          { dirId: '0', stops: [{ id: 'S9', seq: 1, name: 'Only Stop' }] } // missing name
        ],
        activeBuses: [{ direction: '0', fromSeq: 1, toSeq: 1, destination: 'Anything' }]
      },
      'S9'
    );
  });
  const tracks = container.querySelectorAll('.corridor-timeline-track');
  assert.equal(tracks.length, 2);
  assert.equal(tracks[0].querySelectorAll('.corridor-step').length, 0);
  assert.equal(tracks[1].querySelectorAll('.corridor-step').length, 1);
  assert.equal(tracks[1].querySelectorAll('.corridor-step')[0]._nodeEl.className, 'step-node has-bus');

  ok('edge cases (missing container, empty single-direction stops, missing d.stops/d.name) handled cleanly');
}

console.log('🎉 ALL ROUTE TIMELINE RENDERER ASSERTIONS PASSED!');
