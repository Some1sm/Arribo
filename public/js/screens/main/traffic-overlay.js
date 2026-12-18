/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setupTrafficEvents() {
    const trafficBtn = document.getElementById('btn-map-toggle-traffic');
    if (!trafficBtn) return;

    trafficBtn.addEventListener('click', async (e) => {
      e.preventDefault();
      this.isTrafficVisible = !this.isTrafficVisible;
      trafficBtn.classList.toggle('active', this.isTrafficVisible);

      if (!this.isTrafficVisible) {
        this._trafficReq?.cancel();
        this.mapController?.toggleTrafficHeatmap(false);
        return;
      }

      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        this.mapController?.toggleTrafficHeatmap(false);
        trafficBtn.classList.remove('active');
        return;
      }

      // Traffic segments are measured from Mataró's buses only.
      if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
        trafficBtn.classList.remove('active');
        return;
      }

      const targetLineId = this.activeLineId;
      const targetDir = this.activeDirection || '0';
      if (!this._trafficReq) this._trafficReq = this._createRequest();
      try {
        const res = await this._trafficReq.json(`/api/mataro/line/${encodeURIComponent(targetLineId)}/traffic?direction=${encodeURIComponent(targetDir)}`);
        if (!trafficBtn.classList.contains('active') || this.activeLineId !== targetLineId || (this.activeDirection || '0') !== targetDir) return;
        if (res.success && Array.isArray(res.segments)) {
          this.mapController?.toggleTrafficHeatmap(true, res.segments);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        console.warn('Traffic fetch error:', err);
      }
    });
  }
  });
})();
