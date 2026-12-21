/**
 * Shared UI primitives (SVG icons and canonical .line-badge markup) for Arribo!.
 * Attaches `icon` and `lineBadge` to window.__ArriboShared for window.TransitUtils.
 */
(function (global) {
  'use strict';

  const shared = (global.__ArriboShared = global.__ArriboShared || {});

  const ICONS = Object.freeze({
    bus: {
      strokeWidth: '2.2',
      linecap: 'round',
      linejoin: 'round',
      body: '<path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/>'
    },
    train: {
      strokeWidth: '2.2',
      linecap: 'round',
      linejoin: 'round',
      body: '<rect x="5" y="3" width="14" height="14" rx="3"/><path d="M5 10h14"/><path d="M12 3v7"/><circle cx="9" cy="13.5" r="0.7"/><circle cx="15" cy="13.5" r="0.7"/><path d="M8 21l2-4"/><path d="M16 21l-2-4"/>'
    },
    metro: {
      strokeWidth: '2.3',
      linecap: 'round',
      linejoin: 'round',
      body: '<polygon points="12 2 22 12 12 22 2 12"/><path d="M8.5 15.5V8.5l3.5 4.2 3.5-4.2v7"/>'
    },
    tram: {
      strokeWidth: '2.1',
      linecap: 'round',
      linejoin: 'round',
      body: '<path d="M9 3h6M12 3v3"/><rect x="5" y="6" width="14" height="12" rx="2.5"/><path d="M5 12h14"/><circle cx="9" cy="15" r="0.7"/><circle cx="15" cy="15" r="0.7"/><path d="M8 21l1.5-3M16 21l-1.5-3"/>'
    },
    'chevron-right': {
      strokeWidth: '2.5',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="9 18 15 12 9 6"/>'
    },
    'chevron-left': {
      strokeWidth: '2.5',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="15 18 9 12 15 6"/>'
    },
    'chevron-down': {
      strokeWidth: '2.4',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="6 9 12 15 18 9"/>'
    },
    'arrow-right': {
      strokeWidth: '2.5',
      linecap: 'round',
      linejoin: 'round',
      body: '<line x1="5" y1="12" x2="19" y2="12"/><polyline points="12 5 19 12 12 19"/>'
    },
    'circle-arrow-left': {
      strokeWidth: '2.5',
      body: '<circle cx="12" cy="12" r="10"/><polygon points="12 8 8 12 12 16 12 8"/>'
    },
    repeat: {
      strokeWidth: '2.5',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/>'
    },
    clock: {
      strokeWidth: '2',
      body: '<circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>'
    },
    copy: {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>'
    },
    'map-folded': {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/><line x1="8" y1="2" x2="8" y2="18"/><line x1="16" y1="6" x2="16" y2="22"/>'
    },
    'navigation-arrow': {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<polygon points="12 2 19 21 12 17 5 21 12 2"/>'
    },
    'navigation-pointer': {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<polygon points="3 11 22 2 13 21 11 13 3 11"/>'
    },
    'map-pin': {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<path d="M21 10c0 7-9 13-9 13S3 17 3 10a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/>'
    },
    speed: {
      strokeWidth: '2',
      body: '<path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z"/>'
    },
    progress: {
      strokeWidth: '2',
      body: '<line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/>'
    },
    share: {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><line x1="8.59" y1="13.51" x2="15.42" y2="17.49"/><line x1="15.41" y1="6.51" x2="8.59" y2="10.49"/>'
    },
    link: {
      strokeWidth: '2',
      body: '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>'
    },
    refresh: {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/>'
    },
    'zoom-in': {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/><line x1="11" y1="8" x2="11" y2="14"/><line x1="8" y1="11" x2="14" y2="11"/>'
    },
    printer: {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<polyline points="6 9 6 2 18 2 18 9"/><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"/><rect x="6" y="14" width="12" height="8"/>'
    },
    download: {
      strokeWidth: '2',
      linecap: 'round',
      linejoin: 'round',
      body: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/>'
    }
  });

  const BADGE_VARIANTS = Object.freeze({
    compact: 'line-badge--compact',
    mobile: 'line-badge--mobile',
    tooltip: 'line-badge--tooltip',
    pill: 'line-badge--pill'
  });

  function escHtml(value) {
    if (typeof shared.esc === 'function') return shared.esc(value);
    if (value === null || value === undefined) return '';
    return String(value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function renderExtraAttrs(attrs) {
    if (!attrs || typeof attrs !== 'object') return '';
    let out = '';
    for (const [key, val] of Object.entries(attrs)) {
      if (val === null || val === undefined || val === false) continue;
      if (!/^[a-zA-Z_:][a-zA-Z0-9_.:-]*$/.test(key)) continue;
      if (val === true) {
        out += ` ${key}`;
      } else {
        out += ` ${key}="${escHtml(val)}"`;
      }
    }
    return out;
  }

  function icon(name, opts = {}) {
    if (typeof name !== 'string' || !Object.prototype.hasOwnProperty.call(ICONS, name)) return '';
    const def = ICONS[name];
    const o = opts && typeof opts === 'object' ? opts : {};
    const size = Number.isFinite(Number(o.size)) && Number(o.size) > 0 ? Number(o.size) : 14;
    const width = Number.isFinite(Number(o.width)) && Number(o.width) > 0 ? Number(o.width) : size;
    const height = Number.isFinite(Number(o.height)) && Number(o.height) > 0 ? Number(o.height) : size;
    const strokeWidth = o.strokeWidth !== undefined && o.strokeWidth !== null ? String(o.strokeWidth) : def.strokeWidth;
    const cls = typeof o.className === 'string' && o.className.trim() ? ` class="${escHtml(o.className.trim())}"` : '';
    const rotate = o.rotate !== undefined && o.rotate !== null && Number.isFinite(Number(o.rotate))
      ? ` style="transform: rotate(${Number(o.rotate)}deg);"`
      : '';
    const linecap = def.linecap ? ` stroke-linecap="${def.linecap}"` : '';
    const linejoin = def.linejoin ? ` stroke-linejoin="${def.linejoin}"` : '';
    const a11y = o.ariaLabel
      ? ` role="img" aria-label="${escHtml(o.ariaLabel)}"`
      : (o.ariaHidden === false ? '' : ' aria-hidden="true"');
    const extra = renderExtraAttrs(o.attrs);
    return `<svg${cls}${rotate} width="${escHtml(width)}" height="${escHtml(height)}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${escHtml(strokeWidth)}"${linecap}${linejoin}${a11y}${extra}>${def.body}</svg>`;
  }

  function lineBadge(opts = {}) {
    const o = opts && typeof opts === 'object' ? opts : {};
    const tag = o.tag === 'button' ? 'button' : 'span';
    const classes = ['line-badge'];
    if (o.variant && Object.prototype.hasOwnProperty.call(BADGE_VARIANTS, o.variant)) {
      classes.push(BADGE_VARIANTS[o.variant]);
    }
    const mataroNum = Number(o.mataroLine);
    const hasMataroClass = Number.isInteger(mataroNum) && mataroNum >= 1 && mataroNum <= 8;
    if (hasMataroClass) classes.push(`line-${mataroNum}`);
    if (typeof o.className === 'string' && o.className.trim()) {
      classes.push(o.className.trim());
    }

    let dataLineAttr = '';
    let styleAttr = '';
    if (!hasMataroClass) {
      const explicitKey = typeof o.lineKey === 'string' && o.lineKey.trim()
        ? o.lineKey.trim()
        : (o.line && typeof shared.lineKey === 'function' ? shared.lineKey(o.line) : '');
      if (explicitKey) {
        dataLineAttr = ` data-line="${escHtml(explicitKey)}"`;
      } else {
        const rawColor = o.color;
        const fallback = typeof o.fallbackColor === 'string' ? o.fallbackColor : '';
        const safeColor = typeof shared.safeCssColor === 'function'
          ? shared.safeCssColor(rawColor, fallback)
          : fallback;
        if (safeColor && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(safeColor)) {
          const ink = typeof shared.contrastInk === 'function'
            ? shared.contrastInk(safeColor, o.textColor || null)
            : '#ffffff';
          styleAttr = ` style="--line-color:${escHtml(safeColor)};--line-ink:${escHtml(ink)};"`;
        }
      }
    }

    const attrs = o.attrs && typeof o.attrs === 'object' ? { ...o.attrs } : {};
    if (tag === 'button' && !attrs.type) attrs.type = 'button';
    const extra = renderExtraAttrs(attrs);
    const label = o.code !== undefined && o.code !== null ? o.code : (o.label !== undefined && o.label !== null ? o.label : '');
    return `<${tag} class="${escHtml(classes.join(' '))}"${dataLineAttr}${styleAttr}${extra}>${escHtml(label)}</${tag}>`;
  }

  Object.assign(shared, {
    icon,
    lineBadge
  });
})(typeof window !== 'undefined' ? window : globalThis);
