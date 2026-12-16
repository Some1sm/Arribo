'use strict';

/**
 * line_id_encoding_test.js
 *
 * Regression guard ensuring every frontend /api/line/${...} and
 * /api/mataro/stop/${...} template literal wraps its lineId / stopId
 * interpolation with encodeURIComponent().
 *
 * Route IDs with slashes (e.g. moventis_costa:L1 LLO/BLA, moventis_costa:L2 BL/URBÀ)
 * return HTTP 404 from the single-segment :lineId Go router when unencoded.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { stripComments } = require('./helpers/strip_comments.cjs');

const REPO = path.join(__dirname, '..');
const FILES = [
  'public/js/app.js',
  'public/js/map.js',
];

let totalLineMatches = 0;
let totalStopMatches = 0;

for (const relPath of FILES) {
  const src = stripComments(fs.readFileSync(path.join(REPO, relPath), 'utf8'));

  // 1. Every /api/line/${...} lineId segment must call encodeURIComponent(
  const lineRe = /\/api\/line\/\$\{([^}]+)\}/g;
  for (const m of src.matchAll(lineRe)) {
    totalLineMatches++;
    const expr = m[1].trim();
    assert.ok(
      expr.startsWith('encodeURIComponent('),
      `${relPath}: unencoded lineId interpolation in "${m[0]}"`
    );
  }

  // 2. Every /api/line/.../stop/${...} stopId segment must call encodeURIComponent(
  const lineStopRe = /\/api\/line\/[^`'"\n]+\/stop\/\$\{([^}]+)\}/g;
  for (const m of src.matchAll(lineStopRe)) {
    totalStopMatches++;
    const expr = m[1].trim();
    assert.ok(
      expr.startsWith('encodeURIComponent('),
      `${relPath}: unencoded stopId interpolation in "${m[0]}"`
    );
  }

  // 3. Every /api/mataro/stop/${...} stopId segment must call encodeURIComponent(
  const mataroStopRe = /\/api\/mataro\/stop\/\$\{([^}]+)\}/g;
  for (const m of src.matchAll(mataroStopRe)) {
    totalStopMatches++;
    const expr = m[1].trim();
    assert.ok(
      expr.startsWith('encodeURIComponent('),
      `${relPath}: unencoded Mataró stopId interpolation in "${m[0]}"`
    );
  }

  // 4. target-eta stopId query parameter must call encodeURIComponent(
  const targetEtaStopRe = /\/target-eta\?[^\n]*stopId=\$\{([^}]+)\}/g;
  for (const m of src.matchAll(targetEtaStopRe)) {
    totalStopMatches++;
    const expr = m[1].trim();
    assert.ok(
      expr.startsWith('encodeURIComponent('),
      `${relPath}: unencoded target-eta stopId query parameter in "${m[0]}"`
    );
  }
}

assert.ok(totalLineMatches >= 9, `expected at least 9 /api/line/ template literals, found ${totalLineMatches}`);
assert.ok(totalStopMatches >= 6, `expected at least 6 stopId template literals, found ${totalStopMatches}`);

console.log(`line_id_encoding_test: OK (${totalLineMatches} /api/line/ and ${totalStopMatches} stopId interpolations verified)`);
