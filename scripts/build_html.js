'use strict';

/**
 * scripts/build_html.js
 *
 * Zero-dependency build-time HTML assembler for Arribo!.
 * Composes `src/html/pages/*.html` and `src/html/partials/**\/*.html` into
 * static `public/*.html` files, reading `VERSION` from `public/sw.js` so all
 * five pages stay aligned on asset cache-busting, PWA metadata, header chrome,
 * settings controls, and footer links.
 *
 * Usage:
 *   node scripts/build_html.js          # regenerate public/*.html
 *   node scripts/build_html.js --check  # fail with exit code 1 if public/*.html drifted
 *
 * CommonJS, no dependencies.
 */

const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const SRC_HTML_DIR = path.join(ROOT, 'src', 'html');
const PAGES_DIR = path.join(SRC_HTML_DIR, 'pages');
const PARTIALS_DIR = path.join(SRC_HTML_DIR, 'partials');
const PUBLIC_DIR = path.join(ROOT, 'public');
const SW_PATH = path.join(PUBLIC_DIR, 'sw.js');

const MAX_SOURCE_LINES = 300;

const LEAFLET_CSS_LINK =
  '<link rel="stylesheet" href="https://unpkg.com/leaflet@1.9.4/dist/leaflet.css" integrity="sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=" crossorigin="">';

const NAV_ICON_MAP =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><polygon points="3 6 9 3 15 6 21 3 21 18 15 21 9 18 3 21"/></svg>';
const NAV_ICON_PLANNER =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/></svg>';
const NAV_ICON_BARS =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/></svg>';
const NAV_ICON_LINE =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M3 3v18h18"/><path d="m19 9-5 5-4-4-3 3"/></svg>';

function secondaryFooterLinks(currentPath) {
  const cur = (href) => (currentPath === href ? ' aria-current="page"' : '');
  return [
    `<a href="/"${cur('/')} data-i18n="dades.footerMap">Mapa general</a>`,
    `<a href="/plan"${cur('/plan')} data-i18n="dades.footerPlanner">Com anar-hi</a>`,
    `<a href="/dades"${cur('/dades')} data-i18n="dades.footerObservatory">Observatori de retards</a>`
  ].join('\n');
}

const SECONDARY_NAV_FULL = [
  `<a href="/" class="btn-header-nav map-btn" title="Tornar al mapa en temps real" data-i18n-title="dades.navMapTitle">`,
  `  ${NAV_ICON_MAP}`,
  `  <span data-i18n="dades.navMap">Mapa general</span>`,
  `</a>`,
  `<a href="/plan" class="btn-header-nav planner-btn" title="Com anar-hi: Planificador de viatges A a B" data-i18n-title="dades.navPlannerTitle">`,
  `  ${NAV_ICON_PLANNER}`,
  `  <span data-i18n="dades.navPlanner">Com anar-hi</span>`,
  `</a>`,
  `<a href="/dades" class="btn-header-nav" title="Observatori de retards" data-i18n-title="dades.footerObservatory">`,
  `  ${NAV_ICON_LINE}`,
  `  <span data-i18n="dades.headerPill">Dades</span>`,
  `</a>`
].join('\n');

const PAGES = {
  index: {
    output: 'index.html',
    vars: {
      PAGE_TITLE: 'Arribo! | Transport públic de Catalunya en temps real',
      PAGE_TITLE_I18N: '',
      PAGE_DESC:
        'Arribo! — Mapa en temps real, arribades i seguiment del transport públic a Catalunya: bus urbà i interurbà, Rodalies, FGC, metro i tramvia.',
      OG_TITLE: 'Arribo! | Transport públic de Catalunya en temps real',
      OG_DESC:
        'Mapa en temps real, arribades i seguiment del transport públic a Catalunya: bus urbà i interurbà, Rodalies, FGC, metro i tramvia.',
      EXTRA_HEAD: LEAFLET_CSS_LINK,
      PAGE_CSS: '',
      HEADER_CLASS: 'app-header',
      BRAND_TITLE: "Arribo! - Tornar a l'inici",
      BRAND_TITLE_I18N: 'index.homeTitle',
      BRAND_BADGE: '',
      HEADER_MIDDLE: '{{> index/header-middle.html}}',
      HEADER_NAV: [
        '<a href="/plan" class="btn-header-nav planner-btn" id="btn-header-planner" data-i18n-title="index.headerPlannerTitle" title="Com anar-hi: Planificador de viatges A a B">',
        `  ${NAV_ICON_PLANNER}`,
        '  <span data-i18n="hero.planner">Com anar-hi</span>',
        '</a>',
        '<a href="/dades" class="btn-header-nav journalism-btn" id="btn-open-journalism" data-i18n-title="index.headerDadesTitle" title="Veure anàlisi de retards històrics, puntualitat i dades">',
        `  ${NAV_ICON_BARS}`,
        '  <span data-i18n="index.headerDades">Dades</span>',
        '</a>'
      ].join('\n'),
      HEADER_EXTRA_ACTIONS: '{{> index/header-actions.html}}',
      SETTINGS_EXTRA_ROWS: '{{> index/settings-extra.html}}',
      FOOTER_NAV_LINKS: [
        '<a href="#" id="footer-link-home" data-i18n="picker.allLines">Totes les línies</a>',
        '<a href="#" id="footer-link-incidents" data-i18n="index.footerIncidents">Avisos de servei</a>',
        '<a href="/dades" id="footer-link-journalism" data-i18n="index.footerObservatori">Observatori de retards</a>'
      ].join('\n'),
      FOOTER_SOURCES_ATTRS: '',
      FOOTER_ABOUT_ATTRS: ''
    }
  },
  dades: {
    output: 'dades.html',
    vars: {
      PAGE_TITLE: 'Observatori de Retards i Puntualitat — Dades | Arribo!',
      PAGE_TITLE_I18N: ' data-i18n="dades.pageTitle"',
      PAGE_DESC:
        "Anàlisi històrica de retards, puntualitat dels operadors de transport públic a Catalunya, mapa de pèrdues de GPS i el Termòmetre.",
      OG_TITLE: 'Observatori de Retards i Puntualitat — Dades | Arribo!',
      OG_DESC:
        "Anàlisi històrica de retards, puntualitat dels operadors de transport públic a Catalunya, mapa de pèrdues de GPS i el Termòmetre.",
      EXTRA_HEAD: '',
      PAGE_CSS: '<link rel="stylesheet" href="/css/dades.css?v={{ASSET_VERSION}}">',
      HEADER_CLASS: 'app-header observatori-header',
      BRAND_TITLE: 'Arribo! - Tornar al mapa en temps real',
      BRAND_TITLE_I18N: 'dades.brandTitle',
      BRAND_BADGE: '<span class="brand-badge-pill" id="header-city-pill" data-i18n="dades.headerPill">Dades</span>',
      HEADER_MIDDLE: '',
      HEADER_NAV: [
        '<a href="/" class="btn-header-nav map-btn" id="btn-header-map" title="Tornar al mapa en temps real" data-i18n-title="dades.navMapTitle">',
        `  ${NAV_ICON_MAP}`,
        '  <span data-i18n="dades.navMap">Mapa general</span>',
        '</a>',
        '<a href="/plan" class="btn-header-nav planner-btn" id="btn-header-planner" title="Com anar-hi: Planificador de viatges A a B" data-i18n-title="dades.navPlannerTitle">',
        `  ${NAV_ICON_PLANNER}`,
        '  <span data-i18n="dades.navPlanner">Com anar-hi</span>',
        '</a>'
      ].join('\n'),
      HEADER_EXTRA_ACTIONS: '',
      SETTINGS_EXTRA_ROWS: '',
      FOOTER_NAV_LINKS: secondaryFooterLinks('/dades'),
      FOOTER_SOURCES_ATTRS: ' data-autoload',
      FOOTER_ABOUT_ATTRS: ''
    }
  },
  plan: {
    output: 'plan.html',
    vars: {
      PAGE_TITLE: 'Planificador de rutes a Catalunya | Arribo!',
      PAGE_TITLE_I18N: ' data-i18n="plan.pageTitle"',
      PAGE_DESC:
        'Planificador de viatges i connexions de transport públic a Catalunya (bus, tren, metro i tramvia). Descobreix la millor ruta directa o amb transbordament.',
      OG_TITLE: 'Planificador de rutes a Catalunya | Arribo!',
      OG_DESC:
        'Planificador de viatges i connexions de transport públic a Catalunya (bus, tren, metro i tramvia). Descobreix la millor ruta directa o amb transbordament.',
      EXTRA_HEAD: LEAFLET_CSS_LINK,
      PAGE_CSS: '<link rel="stylesheet" href="/css/plan.css?v={{ASSET_VERSION}}">',
      HEADER_CLASS: 'app-header plan-header',
      BRAND_TITLE: 'Arribo! - Tornar al mapa en temps real',
      BRAND_TITLE_I18N: 'plan.brandTitle',
      BRAND_BADGE: '',
      HEADER_MIDDLE: '',
      HEADER_NAV: [
        '<a href="/" class="btn-header-nav map-btn" id="btn-header-map" title="Tornar al mapa en temps real" data-i18n-title="plan.navMapTitle">',
        `  ${NAV_ICON_MAP}`,
        '  <span data-i18n="plan.navMap">Mapa general</span>',
        '</a>',
        '<a href="/dades" class="btn-header-nav journalism-btn" id="btn-open-journalism" title="Veure anàlisi de retards històrics, puntualitat i dades" data-i18n-title="plan.navDadesTitle">',
        `  ${NAV_ICON_BARS}`,
        '  <span data-i18n="plan.navDades">Dades</span>',
        '</a>'
      ].join('\n'),
      HEADER_EXTRA_ACTIONS: '',
      SETTINGS_EXTRA_ROWS: '',
      FOOTER_NAV_LINKS: secondaryFooterLinks('/plan'),
      FOOTER_SOURCES_ATTRS: ' data-autoload',
      FOOTER_ABOUT_ATTRS: ''
    }
  },
  fonts: {
    output: 'fonts.html',
    vars: {
      PAGE_TITLE: 'Fonts de dades i atribucions | Arribo!',
      PAGE_TITLE_I18N: ' data-i18n="sources.pageTitle"',
      PAGE_DESC:
        "Fonts de dades, operadors de transport públic de Catalunya, llicències i atribucions d'Arribo!.",
      OG_TITLE: 'Fonts de dades i atribucions | Arribo!',
      OG_DESC:
        "Fonts de dades, operadors de transport públic de Catalunya, llicències i atribucions d'Arribo!.",
      EXTRA_HEAD: '',
      PAGE_CSS: '',
      HEADER_CLASS: 'app-header observatori-header',
      BRAND_TITLE: 'Arribo! - Tornar al mapa en temps real',
      BRAND_TITLE_I18N: 'dades.brandTitle',
      BRAND_BADGE: '',
      HEADER_MIDDLE: '',
      HEADER_NAV: SECONDARY_NAV_FULL,
      HEADER_EXTRA_ACTIONS: '',
      SETTINGS_EXTRA_ROWS: '',
      FOOTER_NAV_LINKS: secondaryFooterLinks('/fonts'),
      FOOTER_SOURCES_ATTRS: ' aria-current="page" data-autoload',
      FOOTER_ABOUT_ATTRS: ''
    }
  },
  sobre: {
    output: 'sobre.html',
    vars: {
      PAGE_TITLE: 'Sobre Arribo! i contacte | Arribo!',
      PAGE_TITLE_I18N: ' data-i18n="about.pageTitle"',
      PAGE_DESC:
        'Qui crea Arribo!, com funciona la telemetria del transport públic de Catalunya i com contactar o reportar incidències.',
      OG_TITLE: 'Sobre Arribo! i contacte | Arribo!',
      OG_DESC:
        'Qui crea Arribo!, com funciona la telemetria del transport públic de Catalunya i com contactar o reportar incidències.',
      EXTRA_HEAD: '',
      PAGE_CSS: '',
      HEADER_CLASS: 'app-header observatori-header',
      BRAND_TITLE: 'Arribo! - Tornar al mapa en temps real',
      BRAND_TITLE_I18N: 'dades.brandTitle',
      BRAND_BADGE: '<span class="brand-badge-pill" data-i18n="about.headerPill">Sobre</span>',
      HEADER_MIDDLE: '',
      HEADER_NAV: SECONDARY_NAV_FULL,
      HEADER_EXTRA_ACTIONS: '',
      SETTINGS_EXTRA_ROWS: '',
      FOOTER_NAV_LINKS: secondaryFooterLinks('/sobre'),
      FOOTER_SOURCES_ATTRS: ' data-autoload',
      FOOTER_ABOUT_ATTRS: ' aria-current="page"'
    }
  }
};

function normalizeNewlines(text) {
  return text.replace(/\r\n?/g, '\n');
}

function readAssetVersion(swPath = SW_PATH) {
  const sw = fs.readFileSync(swPath, 'utf8');
  const match = sw.match(/const VERSION = '([^']+)';/);
  if (!match) {
    throw new Error(`Could not find VERSION in ${swPath}`);
  }
  return match[1];
}

function indentBlock(text, indent) {
  if (!indent) return text;
  return text
    .split('\n')
    .map((line) => (line.length > 0 ? indent + line : line))
    .join('\n');
}

function listSourceFiles(dir = SRC_HTML_DIR) {
  const out = [];
  function walk(current) {
    for (const entry of fs.readdirSync(current, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))) {
      const full = path.join(current, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.isFile() && entry.name.endsWith('.html')) out.push(full);
    }
  }
  if (fs.existsSync(dir)) walk(dir);
  return out;
}

const WHOLE_LINE_PARTIAL = /^([ \t]*)\{\{>[ \t]*([^\s}]+)[ \t]*\}\}[ \t]*$/;
const WHOLE_LINE_VAR = /^([ \t]*)\{\{([A-Z0-9_]+)\}\}[ \t]*$/;
const INLINE_VAR = /\{\{([A-Z0-9_]+)\}\}/g;

function expandTemplate(source, vars, stack, partialsDir = PARTIALS_DIR) {
  const lines = normalizeNewlines(source).replace(/^\uFEFF/, '').split('\n');
  const out = [];

  for (const line of lines) {
    const partialMatch = WHOLE_LINE_PARTIAL.exec(line);
    if (partialMatch) {
      const [, indent, relPartial] = partialMatch;
      const expanded = loadPartial(relPartial, vars, stack, partialsDir);
      if (expanded.length > 0) {
        out.push(indentBlock(expanded, indent));
      }
      continue;
    }

    const varLineMatch = WHOLE_LINE_VAR.exec(line);
    if (varLineMatch) {
      const [, indent, varName] = varLineMatch;
      if (!Object.hasOwn(vars, varName)) {
        throw new Error(`Unknown template variable {{${varName}}}`);
      }
      const rawVal = vars[varName];
      if (!rawVal) continue;
      const expanded = expandTemplate(rawVal, vars, stack, partialsDir);
      if (expanded.length > 0) {
        out.push(indentBlock(expanded, indent));
      }
      continue;
    }

    const replaced = line.replace(INLINE_VAR, (_, varName) => {
      if (!Object.hasOwn(vars, varName)) {
        throw new Error(`Unknown template variable {{${varName}}}`);
      }
      return vars[varName];
    });
    out.push(replaced);
  }

  return out.join('\n');
}

function loadPartial(relPartial, vars, stack, partialsDir = PARTIALS_DIR) {
  const absPartial = path.resolve(partialsDir, relPartial);
  if (!absPartial.startsWith(path.resolve(partialsDir) + path.sep)) {
    throw new Error(`Partial path escapes partials directory: ${relPartial}`);
  }
  if (stack.has(absPartial)) {
    const chain = [...stack, absPartial].map((p) => path.relative(ROOT, p)).join(' -> ');
    throw new Error(`Circular HTML partial include: ${chain}`);
  }
  if (!fs.existsSync(absPartial)) {
    throw new Error(`Missing HTML partial "${relPartial}" (expected ${path.relative(ROOT, absPartial)})`);
  }
  const raw = normalizeNewlines(fs.readFileSync(absPartial, 'utf8')).replace(/\n$/, '');
  stack.add(absPartial);
  try {
    return expandTemplate(raw, vars, stack, partialsDir);
  } finally {
    stack.delete(absPartial);
  }
}

function renderPage(pageName, options = {}) {
  const spec = PAGES[pageName];
  if (!spec) {
    throw new Error(`Unknown page "${pageName}"`);
  }
  const pagesDir = options.pagesDir || PAGES_DIR;
  const partialsDir = options.partialsDir || PARTIALS_DIR;
  const assetVersion = options.assetVersion || readAssetVersion(options.swPath || SW_PATH);
  const pageFile = path.join(pagesDir, `${pageName}.html`);
  if (!fs.existsSync(pageFile)) {
    throw new Error(`Missing page template: ${path.relative(ROOT, pageFile)}`);
  }

  const vars = { ...spec.vars, ASSET_VERSION: assetVersion };
  const raw = normalizeNewlines(fs.readFileSync(pageFile, 'utf8'));
  const stack = new Set([path.resolve(pageFile)]);
  const rendered = expandTemplate(raw, vars, stack, partialsDir);

  const leftover = rendered.match(/\{\{[^}]+\}\}/);
  if (leftover) {
    throw new Error(`Unresolved template directive "${leftover[0]}" in ${pageName}.html`);
  }

  return rendered.endsWith('\n') ? rendered : `${rendered}\n`;
}

function renderAllPages(options = {}) {
  const results = {};
  for (const pageName of Object.keys(PAGES)) {
    results[PAGES[pageName].output] = renderPage(pageName, options);
  }
  return results;
}

function checkDrift(options = {}) {
  const publicDir = options.publicDir || PUBLIC_DIR;
  const rendered = renderAllPages(options);
  const drifted = [];
  for (const [filename, expected] of Object.entries(rendered)) {
    const targetPath = path.join(publicDir, filename);
    if (!fs.existsSync(targetPath)) {
      drifted.push({ filename, reason: 'missing' });
      continue;
    }
    const actual = normalizeNewlines(fs.readFileSync(targetPath, 'utf8'));
    if (actual !== expected) {
      drifted.push({ filename, reason: 'modified' });
    }
  }
  return { ok: drifted.length === 0, drifted, rendered };
}

function buildHtml({ write = true, check = false, ...options } = {}) {
  if (check) {
    return checkDrift(options);
  }
  const publicDir = options.publicDir || PUBLIC_DIR;
  const rendered = renderAllPages(options);
  if (write) {
    for (const [filename, html] of Object.entries(rendered)) {
      fs.writeFileSync(path.join(publicDir, filename), html, 'utf8');
    }
  }
  return { ok: true, drifted: [], rendered };
}

if (require.main === module) {
  const args = process.argv.slice(2);
  const check = args.includes('--check');
  if (args.some((a) => a !== '--check')) {
    console.error('Usage: node scripts/build_html.js [--check]');
    process.exit(1);
  }
  const res = buildHtml({ write: !check, check });
  if (check) {
    if (!res.ok) {
      console.error('HTML drift detected in public/:');
      for (const d of res.drifted) {
        console.error(`  - public/${d.filename} (${d.reason})`);
      }
      console.error('Run `npm run build:html` to regenerate public/*.html from src/html/.');
      process.exit(1);
    }
    console.log(`HTML check passed (${Object.keys(res.rendered).length} pages in sync).`);
  } else {
    console.log(`Built ${Object.keys(res.rendered).length} HTML pages into public/.`);
  }
}

module.exports = {
  PAGES,
  MAX_SOURCE_LINES,
  readAssetVersion,
  listSourceFiles,
  renderPage,
  renderAllPages,
  checkDrift,
  buildHtml
};
