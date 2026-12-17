import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export const DEFAULT_EMERGENCY_LINES = [
  { id: '1', code: 'L1', name: 'Línia 1 - Circular Mataró', color: '#ff00ff', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Circular' }] },
  { id: '2', code: 'L2', name: 'Línia 2 - Circular Mataró', color: '#804000', textColor: '#ffffff', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Circular' }] },
  { id: '3', code: 'L3', name: 'Línia 3 - Camí de la Serra - Rocafonda', color: '#808080', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
  { id: '4', code: 'L4', name: 'Línia 4 - Cirera - Molins', color: '#ff0000', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
  { id: '5', code: 'L5', name: 'Línia 5 - Estació Rodalies - Hospital de Mataró', color: '#00ea00', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Cap a Hospital' }, { dirId: '1', name: 'Cap a Estació' }] },
  { id: '6', code: 'L6', name: 'Línia 6 - Ctra. de Cirera - Institut Català Salut', color: '#febf01', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
  { id: '7', code: 'L7', name: 'Línia 7 - Pl. de les Tereses - Cerdanyola', color: '#80ffff', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
  { id: '8', code: 'L8', name: 'Línia 8 - Estació Rodalies - Galícia', color: '#008040', textColor: '#ffffff', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Cap a Galícia' }, { dirId: '1', name: 'Cap a Estació' }] }
];

export function parseUrlHash() {
  let rawHash = window.location.hash.replace(/^#/, '').trim();
  let queryPart = '';

  if (rawHash.includes('?') || rawHash.includes('&')) {
    const sep = rawHash.includes('?') ? '?' : '&';
    const parts = rawHash.split(sep);
    rawHash = parts[0];
    queryPart = parts.slice(1).join('&');
  }

  const searchStr = queryPart || window.location.search.replace(/^\?/, '');
  const params = new URLSearchParams(searchStr);
  const lineParam = params.get('line') || params.get('lineId') || params.get('linia');
  const busParam = params.get('bus') || params.get('vehicle') || params.get('vehicleId');
  const stopParam = params.get('stop') || params.get('stopId');
  const dirParam = params.get('dir') || params.get('direction');
  const qParam = params.get('q') || params.get('cerca');

  if (busParam) this.pendingFocusBusId = String(busParam).trim();
  if (stopParam) this.pendingFocusStopId = String(stopParam).trim();
  if (dirParam) this.pendingDirection = String(dirParam).trim();
  if (qParam) this.pendingSearchQuery = String(qParam).trim();

  if (!rawHash && lineParam) {
    rawHash = String(lineParam).trim();
  }

  const hash = rawHash.toLowerCase().trim();
  if (!hash || ['home', 'inici', 'lines', 'linies', 'totes', 'index'].includes(hash)) {
    this.activeLineId = null;
    return;
  }

  if (hash.startsWith('mataro-l') || hash.startsWith('mataro-')) {
    const match = hash.match(/mataro-?l?(\d+)/);
    if (match && match[1]) {
      this.activeLineId = match[1];
      return;
    }
  }

  if (hash.startsWith('l') && /^\d+$/.test(hash.replace('l', ''))) {
    this.activeLineId = hash.replace('l', '');
    return;
  }

  if (/^\d+$/.test(hash)) {
    this.activeLineId = hash;
    return;
  }

  const cleanHash = hash.replace(/^#/, '').replace(/^line-/, '').replace(/^linia-/, '').replace(/^l(?=[a-zA-Z0-9])/, '');

  if (TransitUtils?.isRailLineId?.(cleanHash)) {
    this.activeLineId = this.railCatalogLine(cleanHash)?.lineRef || cleanHash;
    return;
  }

  const matchedLine = this.availableLines.find(l =>
    String(l.id).toLowerCase() === hash ||
    String(l.code).toLowerCase() === hash ||
    String(l.code).toLowerCase() === cleanHash ||
    String(l.id).toLowerCase() === cleanHash ||
    String(l.id).toLowerCase().includes(`_${cleanHash}`)
  );

  if (matchedLine) {
    this.activeLineId = String(matchedLine.id);
  } else if (hash) {
    this.activeLineId = hash;
  } else {
    this.activeLineId = null;
  }
}

export function _getLineNotFoundCopy(lineId) {
  const i18n = ArriboI18n;
  const title = i18n ? i18n.t('app.lineNotFoundTitle') : 'app.lineNotFoundTitle';
  const body = i18n ? i18n.t('app.lineNotFoundBody', { lineId }) : 'app.lineNotFoundBody';
  const action = i18n ? i18n.t('app.lineNotFoundAction') : 'app.lineNotFoundAction';
  const isFallback = !i18n
    || title === 'app.lineNotFoundTitle'
    || body === 'app.lineNotFoundBody'
    || action === 'app.lineNotFoundAction';
  if (isFallback) {
    return {
      title: 'Línia no trobada',
      body: `La línia «${lineId}» no existeix o ja no està disponible.`,
      action: 'Veure totes les línies',
      isFallback: true
    };
  }
  return { title, body, action, isFallback: false };
}

export function _syncLineNotFoundModal(overlay = document.getElementById('line-not-found-overlay')) {
  if (!overlay || typeof overlay.querySelector !== 'function') return;
  const lineId = overlay.dataset?.lineId ?? '';
  const copy = this._getLineNotFoundCopy(lineId);
  const dialog = overlay.querySelector('[role="dialog"]');
  const titleEl = overlay.querySelector('#line-not-found-title');
  const descEl = overlay.querySelector('#line-not-found-desc');
  const actionEl = overlay.querySelector('#line-not-found-back');
  if (dialog) {
    if (copy.isFallback) dialog.setAttribute('lang', 'ca');
    else dialog.removeAttribute('lang');
  }
  if (titleEl) titleEl.textContent = copy.title;
  if (descEl) descEl.textContent = copy.body;
  if (actionEl) actionEl.textContent = copy.action;
}

export function showLineNotFoundModal(lineId) {
  if (document.getElementById('line-not-found-overlay')) return;
  const overlay = document.createElement('div');
  overlay.id = 'line-not-found-overlay';
  overlay.className = 'modal-backdrop line-not-found-backdrop';
  overlay.dataset.lineId = String(lineId ?? '');
  const copy = this._getLineNotFoundCopy(lineId);
  const langAttr = copy.isFallback ? ' lang="ca"' : '';
  overlay.innerHTML = `
    <div class="line-not-found-card" role="dialog" aria-modal="true" aria-labelledby="line-not-found-title" aria-describedby="line-not-found-desc"${langAttr}>
      <div class="line-not-found-icon" aria-hidden="true">🚏</div>
      <h2 id="line-not-found-title" class="line-not-found-title">${this.esc(copy.title)}</h2>
      <p id="line-not-found-desc" class="line-not-found-desc">${this.esc(copy.body)}</p>
      <button type="button" id="line-not-found-back" class="line-not-found-action">${this.esc(copy.action)}</button>
    </div>`;
  document.body.appendChild(overlay);
  const backBtn = overlay.querySelector('#line-not-found-back');
  const fallbackFocus = () => document.getElementById('landing-hero-search-input');
  let closed = false;
  const closeDialog = () => {
    if (closed) return;
    closed = true;
    this._closeModalBackdrop(overlay, { fallbackFocus });
    overlay.remove();
  };
  backBtn.addEventListener('click', () => {
    closeDialog();
    window.location.hash = '';
    history.replaceState(null, '', window.location.pathname);
    this.showLandingView();
    this.renderLandingLines();
  });
  this._openModalBackdrop(overlay, backBtn, { onClose: closeDialog, fallbackFocus });
}

export async function fetchLines() {
  const cachedLinesStr = localStorage.getItem('arribo_lines_cache');
  if (cachedLinesStr) {
    try {
      const cached = JSON.parse(cachedLinesStr);
      if (Array.isArray(cached) && cached.length > 0) {
        this.availableLines = cached.filter(l => l.trackable !== false);
        this.catalogAllLines = cached;
      }
    } catch {}
  }

  if (!this.availableLines || this.availableLines.length === 0) {
    this.availableLines = DEFAULT_EMERGENCY_LINES;
  }
  try {
    const cachedOps = JSON.parse(localStorage.getItem('arribo_operators_cache') || 'null');
    if (Array.isArray(cachedOps)) this.availableOperators = cachedOps;
  } catch {}
  this.applyCatalog();

  try {
    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 4000);
    const res = await fetch('/api/lines', { signal: controller.signal });
    clearTimeout(timeoutId);

    if (res.ok) {
      const json = await res.json();
      if (json.success && Array.isArray(json.lines) && json.lines.length > 0) {
        this.catalogAllLines = json.lines;
        this.availableLines = json.lines.filter(l => l.trackable !== false);
        if (Array.isArray(json.operators)) this.availableOperators = json.operators;
        try {
          localStorage.setItem('arribo_lines_cache', JSON.stringify(json.lines));
          if (Array.isArray(json.operators)) localStorage.setItem('arribo_operators_cache', JSON.stringify(json.operators));
        } catch {}
        this.applyCatalog();
        if (this.activeLineId) {
          this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
          if (this._scheduleData) this.renderLineSchedule?.();
        }
        if (!this.activeLineId) {
          this.renderLandingLines();
        }
      }
    }
  } catch (e) {
    console.warn('[TransitApp] /api/lines background sync notice:', e.message);
  }
}

export const appRoutingMethods = {
  parseUrlHash,
  _getLineNotFoundCopy,
  _syncLineNotFoundModal,
  showLineNotFoundModal,
  fetchLines
};
