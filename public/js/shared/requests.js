(function (global) {
  'use strict';
  global.TransitRequest = class {
    constructor() { this.generation = 0; this.controller = null; }
    cancel() { this.generation++; this.controller?.abort(); this.controller = null; }
    async json(url, options = {}) {
      this.cancel();
      const opts = options || {};
      const timeoutMs = Number.isFinite(opts.timeoutMs) && opts.timeoutMs > 0 ? opts.timeoutMs : 15000;
      const parseErrorBody = Boolean(opts.parseErrorBody);
      const generation = this.generation;
      const controller = new AbortController();
      this.controller = controller;
      let timedOut = false;
      const timeout = setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, timeoutMs);
      try {
        const response = await fetch(url, { signal: controller.signal });
        if (generation !== this.generation) throw new DOMException('Obsolete request', 'AbortError');
        if (!response.ok) {
          let errBody = null;
          if (parseErrorBody) {
            try { errBody = await response.json(); } catch {}
          }
          if (generation !== this.generation) throw new DOMException('Obsolete request', 'AbortError');
          const msg = (errBody && (errBody.error || errBody.message)) || `HTTP ${response.status}`;
          const httpErr = new Error(msg);
          httpErr.status = response.status;
          if (errBody !== null) httpErr.body = errBody;
          throw httpErr;
        }
        const body = await response.json();
        if (generation !== this.generation) throw new DOMException('Obsolete request', 'AbortError');
        return body;
      } catch (err) {
        if (timedOut) throw new DOMException('Request timed out', 'TimeoutError');
        if (generation !== this.generation) throw new DOMException('Obsolete request', 'AbortError');
        throw err;
      } finally {
        clearTimeout(timeout);
        if (this.controller === controller) this.controller = null;
      }
    }
    dispose() { this.cancel(); }
  };
})(typeof window !== 'undefined' ? window : globalThis);
