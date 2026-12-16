(function (global) {
  'use strict';
  global.JourneyControls = class {
    constructor(app) {
      this.app = app;
      this.root = document.getElementById('journey-library');
      this.click = event => this.handle(event);
      this.root?.addEventListener('click', this.click);
      this.render();
    }
    endpoint(id) {
      const el = document.getElementById(id);
      if (!el) return { query: '', name: '' };
      return { query: el.value.trim(), name: el.value.trim(), ...el.dataset };
    }
    walkingSettings() {
      return { walkingSpeed: Number(document.getElementById('plan-walking-speed')?.value) || 80,
        maxWalkingDistance: Number(document.getElementById('plan-max-walk')?.value) || 2000 };
    }
    record() {
      global.TransitJourneys.addRecent(this.endpoint('page-planner-origin'), this.endpoint('page-planner-dest'), this.app.selectedPreference, this.walkingSettings());
      this.render();
    }
    t(key, vars, fallback) {
      return global.ArriboI18n ? global.ArriboI18n.t(key, vars) : fallback;
    }
    render() {
      if (!this.root) return;
      const esc = global.TransitUtils.esc;
      const keepChecked = Boolean(document.getElementById('journey-keep-time')?.checked);
      const renameAria = esc(this.t('journey.renameAria', null, 'Canviar el nom'));
      const removeAria = esc(this.t('journey.removeAria', null, 'Eliminar trajecte'));
      const rows = (list, saved) => list.map(item => `<div class="journey-row"><button type="button" data-journey="${esc(item.id)}" data-saved="${saved}">${esc(item.label || `${item.from.name} → ${item.to.name}`)}</button>${saved ? `<button type="button" data-rename="${esc(item.id)}" aria-label="${renameAria}">✎</button><button type="button" data-remove="${esc(item.id)}" aria-label="${removeAria}">×</button>` : ''}</div>`).join('');
      this.root.innerHTML = `<h2>${esc(this.t('journey.title', null, 'Els teus trajectes'))}</h2><p>${esc(this.t('journey.privacy', null, 'Desats només en aquest dispositiu; poden contenir ubicacions personals.'))}</p><button type="button" data-save>${esc(this.t('journey.save', null, 'Desar trajecte actual'))}</button><label><input type="checkbox" id="journey-keep-time"${keepChecked ? ' checked' : ''}> ${esc(this.t('journey.keepTime', null, 'Conservar data i hora'))}</label><button type="button" data-clear>${esc(this.t('journey.clearAll', null, 'Esborrar tot'))}</button><h3>${esc(this.t('journey.savedHeading', null, 'Desats'))}</h3>${rows(global.TransitJourneys.listSaved(), true)}<h3>${esc(this.t('journey.recentHeading', null, 'Recents'))}</h3>${rows(global.TransitJourneys.listRecent(), false)}`;
    }
    handle(event) {
      const button = event.target.closest('button');
      if (!button) return;
      const journeys = global.TransitJourneys;
      const safeAttr = v => String(v).replace(/["\\]/g, '\\$&');
      let focusSelector = null;
      if (button.hasAttribute('data-save')) {
        const from = this.endpoint('page-planner-origin'), to = this.endpoint('page-planner-dest');
        if (!from.query || !to.query) return;
        const keep = document.getElementById('journey-keep-time')?.checked;
        journeys.save(from, to, null, { ...this.walkingSettings(), preference: this.app.selectedPreference, departureDate: keep ? document.getElementById('plan-date-val')?.value : null, departureTime: keep ? document.getElementById('plan-time-val')?.value : null });
        focusSelector = '[data-save]';
      } else if (button.hasAttribute('data-clear')) {
        if (!global.confirm(this.t('journey.clearConfirm', null, 'Esborrar tots els trajectes desats i recents?'))) return;
        journeys.clearAll();
        focusSelector = '[data-clear]';
      } else if (button.dataset.remove) {
        const savedBefore = journeys.listSaved();
        const removedIdx = savedBefore.findIndex(entry => entry.id === button.dataset.remove);
        journeys.remove(button.dataset.remove);
        const savedAfter = journeys.listSaved();
        const nextItem = savedAfter[removedIdx] || savedAfter[removedIdx - 1];
        focusSelector = nextItem ? `[data-journey="${safeAttr(nextItem.id)}"][data-saved="true"]` : '[data-save]';
      } else if (button.dataset.rename) {
        const renameId = button.dataset.rename;
        journeys.rename(renameId, global.prompt(this.t('journey.renamePrompt', null, 'Nom del trajecte:')));
        focusSelector = `[data-rename="${safeAttr(renameId)}"]`;
      } else if (button.dataset.journey) {
        const list = button.dataset.saved === 'true' ? journeys.listSaved() : journeys.listRecent();
        const item = list.find(entry => entry.id === button.dataset.journey);
        if (!item) return;
        for (const [id, endpoint] of [['page-planner-origin', item.from], ['page-planner-dest', item.to]]) {
          const el = document.getElementById(id);
          if (!el) continue;
          for (const key of Object.keys(el.dataset)) delete el.dataset[key];
          el.value = endpoint.name || endpoint.query;
          for (const key of ['stopId', 'lat', 'lon', 'direction']) if (endpoint[key] != null) el.dataset[key] = endpoint[key];
        }
        const walkSpeedEl = document.getElementById('plan-walking-speed');
        if (walkSpeedEl) walkSpeedEl.value = item.walkingSpeed || 80;
        const maxWalkEl = document.getElementById('plan-max-walk');
        if (maxWalkEl) maxWalkEl.value = item.maxWalkingDistance || 2000;
        this.app.selectedPreference = item.preference || 'fastest';
        const prefNodes = document.querySelectorAll('[data-pref]');
        if (global.TransitUtils?.syncPressedGroup) {
          global.TransitUtils.syncPressedGroup(prefNodes, el => el.dataset.pref === this.app.selectedPreference);
        } else {
          prefNodes.forEach(el => {
            const active = el.dataset.pref === this.app.selectedPreference;
            el.classList.toggle('active', active);
            el.setAttribute('aria-pressed', active ? 'true' : 'false');
          });
        }
        const dateEl = document.getElementById('plan-date-val');
        if (item.departureDate && dateEl) dateEl.value = item.departureDate;
        const timeEl = document.getElementById('plan-time-val');
        if (item.departureTime && timeEl) timeEl.value = item.departureTime;
        const originInput = document.getElementById('page-planner-origin');
        const destInput = document.getElementById('page-planner-dest');
        const hasEndpoints = Boolean(originInput?.value.trim() && destInput?.value.trim());
        // plan.js's tab click handler already calls runSearch() when origin and dest are filled.
        document.getElementById(item.departureDate || item.departureTime ? 'btn-time-future' : 'btn-time-now')?.click();
        if (!hasEndpoints) this.app.runSearch();
        focusSelector = `[data-journey="${safeAttr(button.dataset.journey)}"][data-saved="${safeAttr(button.dataset.saved)}"]`;
      }
      this.render();
      if (focusSelector && this.root) {
        (this.root.querySelector(focusSelector) || this.root.querySelector('[data-save]'))?.focus();
      }
    }
    dispose() { this.root?.removeEventListener('click', this.click); }
  };
})(window);
