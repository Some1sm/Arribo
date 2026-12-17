/**
 * test/html_build_test.js
 *
 * Guards the build-time HTML assembly pipeline (`scripts/build_html.js` + `src/html/`):
 *  1. Re-renders all five pages in memory and fails if any committed `public/*.html`
 *     drifts from `src/html/` or `public/sw.js` VERSION.
 *  2. Verifies drift detection fails when a generated `public/*.html` file is manually edited.
 *  3. Enforces the <300-line ceiling on every source template and partial under `src/html/`.
 *  4. Verifies deterministic output across repeated renders.
 *  5. Verifies unified cross-page shell contracts: `data-theme="dark"`, PWA meta tags,
 *     canonical SVG favicon encoding, standardized settings control IDs, restored `<footer>`
 *     on `public/plan.html`, and `mailto:suport@arribo.cat` on `public/sobre.html` and all pages.
 */

'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const {
  PAGES,
  MAX_SOURCE_LINES,
  listSourceFiles,
  renderAllPages,
  checkDrift
} = require('../scripts/build_html');

const ROOT = path.resolve(__dirname, '..');
const ok = (msg) => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing build-time HTML assembly and drift checks...');

// 1. Committed public/*.html files match in-memory render from src/html/.
{
  const result = checkDrift();
  assert.equal(
    result.ok,
    true,
    `HTML drift detected in public/: ${result.drifted.map((d) => `${d.filename} (${d.reason})`).join(', ')}. Run \`npm run build:html\`.`
  );
  assert.deepEqual(
    Object.keys(result.rendered).sort(),
    ['dades.html', 'fonts.html', 'index.html', 'plan.html', 'sobre.html'],
    'all five static HTML pages are assembled'
  );
  ok('all 5 committed public/*.html files match in-memory render from src/html/');
}

// 2. Deterministic output across repeated renders.
{
  const first = renderAllPages();
  const second = renderAllPages();
  assert.deepEqual(first, second, 'renderAllPages() must be deterministic');
  ok('renderAllPages() produces byte-for-byte deterministic output');
}

// 3. Drift check fails when a generated public/*.html file is edited manually.
{
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'arribo-html-drift-'));
  try {
    const rendered = renderAllPages();
    for (const [filename, html] of Object.entries(rendered)) {
      fs.writeFileSync(path.join(tmpDir, filename), html, 'utf8');
    }
    assert.equal(checkDrift({ publicDir: tmpDir }).ok, true, 'clean copy passes drift check');

    const editedPath = path.join(tmpDir, 'plan.html');
    fs.writeFileSync(editedPath, `${rendered['plan.html']}<!-- manual edit -->\n`, 'utf8');
    const drifted = checkDrift({ publicDir: tmpDir });
    assert.equal(drifted.ok, false, 'manual edit to public/plan.html must fail drift check');
    assert.deepEqual(drifted.drifted, [{ filename: 'plan.html', reason: 'modified' }]);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
  ok('drift detection catches manual edits to generated public/*.html files');
}

// 4. Every source template and partial under src/html/ stays strictly under 300 lines.
{
  const sourceFiles = listSourceFiles();
  assert.ok(sourceFiles.length >= 15, `expected modular source partials under src/html/, found ${sourceFiles.length}`);
  for (const absFile of sourceFiles) {
    const content = fs.readFileSync(absFile, 'utf8').replace(/\r\n?/g, '\n');
    const lineCount = content.endsWith('\n') ? content.split('\n').length - 1 : content.split('\n').length;
    const rel = path.relative(ROOT, absFile);
    assert.ok(
      lineCount < MAX_SOURCE_LINES,
      `${rel} has ${lineCount} lines (must be < ${MAX_SOURCE_LINES})`
    );
  }
  ok(`all ${sourceFiles.length} HTML templates/partials under src/html/ stay strictly under ${MAX_SOURCE_LINES} lines`);
}

// 5. Cross-page shell consistency contracts.
{
  const rendered = renderAllPages();
  const canonicalFavicon =
    '<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,<svg xmlns=\'http://www.w3.org/2000/svg\'';

  for (const pageKey of Object.keys(PAGES)) {
    const filename = PAGES[pageKey].output;
    const html = rendered[filename];

    assert.ok(html.includes('<html lang="ca" data-theme="dark">'), `${filename} sets <html lang="ca" data-theme="dark">`);
    assert.ok(html.includes('<link rel="manifest" href="/manifest.webmanifest">'), `${filename} includes manifest`);
    assert.ok(html.includes('<meta name="theme-color" content="#10b981">'), `${filename} includes unified theme-color`);
    assert.ok(html.includes('<meta name="apple-mobile-web-app-capable" content="yes">'), `${filename} includes PWA apple meta`);
    assert.ok(html.includes(canonicalFavicon), `${filename} uses canonical single-quoted SVG favicon`);
    assert.ok(html.includes('id="btn-theme-toggle"'), `${filename} uses standardized #btn-theme-toggle`);
    assert.ok(html.includes('id="btn-motion-toggle"'), `${filename} uses standardized #btn-motion-toggle`);
    assert.ok(html.includes('id="btn-nerd-toggle"'), `${filename} uses standardized #btn-nerd-toggle`);
    assert.ok(!html.includes('id="btn-page-theme-toggle"'), `${filename} must not use legacy #btn-page-theme-toggle`);
    assert.ok(!html.includes('id="btn-page-motion-toggle"'), `${filename} must not use legacy #btn-page-motion-toggle`);
    assert.ok(!html.includes('id="btn-page-nerd-toggle"'), `${filename} must not use legacy #btn-page-nerd-toggle`);
    assert.ok(html.includes('data-i18n-title="index.themeToggleTitle"'), `${filename} uses unified themeToggleTitle i18n key`);
    assert.ok(html.includes('<footer class="app-footer">'), `${filename} includes canonical <footer>`);
    assert.ok(
      html.includes('href="mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!"'),
      `${filename} includes support mailto link in footer`
    );
  }
  ok('all 5 pages share unified data-theme, PWA meta, favicon, settings control IDs, footer, and support link');
}

console.log('🎉 ALL HTML BUILD AND DRIFT CHECKS PASSED!');
