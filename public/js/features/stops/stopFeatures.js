/**
 * Favorite stops/lines persistence and zone-picker facade for Arribo!.
 */
import { ArriboI18n } from '../../i18n/i18n.js';
import {
  formatZoneRadius,
  openZonePicker,
  scheduleZonePreview,
  refreshZonePreview,
  closeZonePicker,
  loadNearbyStops
} from './zonePicker.js';

export const TransitStopFeatures = {
  loadFavoriteStops() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_stops');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(stop => stop && stop.id).slice(0, 100) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteStops() {
    try {
      localStorage.setItem('arribo_mataro_fav_stops', JSON.stringify(this.favoriteStops));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateTargetFavButton?.();
  },

  isFavoriteStop(stopId) {
    if (!stopId) return false;
    const sId = String(stopId).trim();
    return this.favoriteStops.some(s => String(s.id).trim() === sId || String(s.code).trim() === sId);
  },

  toggleFavoriteStop(stopId, stopName = '', lines = []) {
    if (!stopId) return;
    const sId = String(stopId).trim();
    const idx = this.favoriteStops.findIndex(s => String(s.id).trim() === sId || String(s.code).trim() === sId);

    const removed = idx >= 0;
    if (removed) {
      this.favoriteStops.splice(idx, 1);
    } else {
      this.favoriteStops.push({
        id: sId,
        code: sId,
        name: stopName || (ArriboI18n ? ArriboI18n.t('stopFeat.stopFallback', { id: sId }) : `Parada ${sId}`),
        lines: lines || [],
        addedAt: Date.now()
      });
    }

    this.saveFavoriteStops();
    this.renderLandingFavorites(removed ? { reuseCache: true } : { reuseCache: true, fetchMissing: true });
  },

  updateHeaderFavoritesBadge() {
    const btn = document.getElementById('btn-header-favorites');
    const badge = document.getElementById('header-favs-count-text');
    const count = (this.favoriteStops?.length || 0) + (this.favoriteLines?.length || 0);
    if (btn) {
      btn.hidden = count === 0;
    }
    if (badge) {
      const t = (k, v, fb) => (ArriboI18n ? ArriboI18n.t(k, v) : fb);
      badge.textContent = count > 0 ? t('stopFeat.favCount', { n: count }, `Preferides (${count})`) : t('stopFeat.favLabel', null, 'Preferides');
    }
  },

  loadFavoriteLines() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_lines');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(l => l && l.id).slice(0, 50) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteLines() {
    try {
      localStorage.setItem('arribo_mataro_fav_lines', JSON.stringify(this.favoriteLines || []));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateActiveLineFavButton?.();
  },

  resolveFavoriteLineKey(lineId) {
    const raw = String(lineId || '').trim();
    if (!raw) return '';
    const meta = this.catalogLine?.(raw) || this.railCatalogLine?.(raw);
    if (meta?.lineRef) return String(meta.lineRef).trim();
    if (meta?.id !== undefined && meta?.id !== null && String(meta.id).trim()) return String(meta.id).trim();
    return raw;
  },

  isFavoriteLine(lineId) {
    if (!lineId || !Array.isArray(this.favoriteLines)) return false;
    const key = this.resolveFavoriteLineKey(lineId).toLowerCase();
    const raw = String(lineId).trim().toLowerCase();
    return this.favoriteLines.some(l => {
      const lid = String(l.id || '').trim().toLowerCase();
      return lid === key || lid === raw;
    });
  },

  toggleFavoriteLine(lineId, meta = null) {
    if (!lineId) return;
    if (!Array.isArray(this.favoriteLines)) this.favoriteLines = [];
    const key = this.resolveFavoriteLineKey(lineId);
    const keyLow = key.toLowerCase();
    const rawLow = String(lineId).trim().toLowerCase();
    const idx = this.favoriteLines.findIndex(l => {
      const lid = String(l.id || '').trim().toLowerCase();
      return lid === keyLow || lid === rawLow;
    });

    if (idx >= 0) {
      this.favoriteLines.splice(idx, 1);
    } else {
      const lineMeta = meta || this.catalogLine?.(key) || this.railCatalogLine?.(key) || this.catalogLine?.(lineId) || this.activeLineData || {};
      this.favoriteLines.push({
        id: key,
        code: String(lineMeta.code || key),
        name: String(lineMeta.name || lineMeta.code || key),
        agency: String(lineMeta.agency || ''),
        agencyId: String(lineMeta.agencyId || 'mataro'),
        mode: String(lineMeta.mode || ''),
        color: String(lineMeta.color || ''),
        textColor: String(lineMeta.textColor || ''),
        addedAt: Date.now()
      });
    }

    this.saveFavoriteLines();
    this.renderLandingFavoriteLines?.();
    this.syncLandingLineFavButtons?.();
  },

  handleNearbyStopsRequest() {
    this.openZonePicker();
  },

  formatZoneRadius,
  openZonePicker,
  scheduleZonePreview,
  refreshZonePreview,
  closeZonePicker,
  loadNearbyStops
};

export default TransitStopFeatures;
