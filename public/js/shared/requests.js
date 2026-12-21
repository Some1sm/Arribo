(function (global) {
  'use strict';
  global.TransitRequest = class {
    static isAbortError(err) {
      return Boolean(err && err.name === 'AbortError');
    }
    static classifyError(err, opts = {}) {
      if (err && err.name === 'AbortError') {
        return { kind: 'abort', status: null, retryable: false, isAbort: true };
      }
      if (err && err.name === 'TimeoutError') {
        return { kind: 'timeout', status: null, retryable: true, isAbort: false };
      }
      const online = opts && opts.online !== undefined
        ? Boolean(opts.online)
        : (typeof navigator === 'undefined' || navigator.onLine !== false);
      if (!online) {
        return { kind: 'offline', status: null, retryable: true, isAbort: false };
      }
      const status = Number(err?.status);
      if (Number.isFinite(status) && status >= 400) {
        return { kind: 'server', status, retryable: true, isAbort: false };
      }
      return { kind: 'network', status: null, retryable: true, isAbort: false };
    }
    constructor() { this.generation = 0; this.controller = null; }
    cancel() { this.generation++; this.controller?.abort(); this.controller = null; }
    _buildFetchInit(signal, headers) {
      const init = { signal };
      if (headers && typeof headers === 'object') init.headers = headers;
      return init;
    }
    async _fetchJson(url, signal, generation, opts, isTimedOut) {
      const parseErrorBody = Boolean(opts.parseErrorBody);
      const response = await fetch(url, this._buildFetchInit(signal, opts.headers));
      if (generation !== this.generation || opts.signal?.aborted) {
        throw new DOMException('Obsolete request', 'AbortError');
      }
      if (response.ok === false) {
        let errBody = null;
        if (parseErrorBody) {
          try { errBody = await response.json(); } catch {}
        }
        if (generation !== this.generation || opts.signal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        const msg = (errBody && (errBody.error || errBody.message)) || `HTTP ${response.status}`;
        const httpErr = new Error(msg);
        httpErr.status = response.status;
        if (response.headers) httpErr.headers = response.headers;
        if (errBody !== null) httpErr.body = errBody;
        throw httpErr;
      }
      const body = await response.json();
      if (isTimedOut()) throw new DOMException('Request timed out', 'TimeoutError');
      if (generation !== this.generation || opts.signal?.aborted) {
        throw new DOMException('Obsolete request', 'AbortError');
      }
      return body;
    }
    _startLifecycle(options = {}) {
      this.cancel();
      const opts = options || {};
      const timeoutMs = Number.isFinite(opts.timeoutMs) && opts.timeoutMs > 0 ? opts.timeoutMs : 15000;
      const generation = this.generation;
      const controller = new AbortController();
      this.controller = controller;
      let timedOut = false;
      let onExternalAbort = null;
      const externalSignal = opts.signal || null;
      if (externalSignal) {
        if (externalSignal.aborted) {
          controller.abort();
        } else {
          onExternalAbort = () => controller.abort();
          externalSignal.addEventListener('abort', onExternalAbort, { once: true });
        }
      }
      const timeout = externalSignal?.aborted ? null : setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, timeoutMs);
      const cleanup = () => {
        if (timeout !== null) clearTimeout(timeout);
        if (externalSignal && onExternalAbort) {
          externalSignal.removeEventListener('abort', onExternalAbort);
        }
        if (this.controller === controller) this.controller = null;
      };
      return {
        opts,
        generation,
        controller,
        externalSignal,
        isTimedOut: () => timedOut,
        cleanup
      };
    }
    async json(url, options = {}) {
      const life = this._startLifecycle(options);
      try {
        if (life.externalSignal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        return await this._fetchJson(url, life.controller.signal, life.generation, life.opts, life.isTimedOut);
      } catch (err) {
        if (life.isTimedOut()) throw new DOMException('Request timed out', 'TimeoutError');
        if (life.generation !== this.generation || life.externalSignal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        throw err;
      } finally {
        life.cleanup();
      }
    }
    async allSettled(tasks, options = {}) {
      const life = this._startLifecycle(options);
      try {
        if (life.externalSignal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        const list = Array.isArray(tasks) ? tasks : [];
        const childJson = (url, itemOpts = {}) => {
          const merged = {
            headers: itemOpts.headers !== undefined ? itemOpts.headers : life.opts.headers,
            parseErrorBody: itemOpts.parseErrorBody !== undefined ? itemOpts.parseErrorBody : life.opts.parseErrorBody,
            signal: life.externalSignal
          };
          return this._fetchJson(url, life.controller.signal, life.generation, merged, life.isTimedOut);
        };
        const ctx = { signal: life.controller.signal, json: childJson };
        const promises = list.map((task) => {
          if (typeof task === 'string') return childJson(task);
          if (typeof task === 'function') {
            try { return Promise.resolve(task(ctx)); } catch (e) { return Promise.reject(e); }
          }
          if (task && typeof task === 'object' && typeof task.url === 'string') {
            return childJson(task.url, task);
          }
          return Promise.resolve(task);
        });
        const results = await Promise.allSettled(promises);
        if (life.isTimedOut()) throw new DOMException('Request timed out', 'TimeoutError');
        if (life.generation !== this.generation || life.externalSignal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        return results;
      } catch (err) {
        if (life.isTimedOut()) throw new DOMException('Request timed out', 'TimeoutError');
        if (life.generation !== this.generation || life.externalSignal?.aborted) {
          throw new DOMException('Obsolete request', 'AbortError');
        }
        throw err;
      } finally {
        life.cleanup();
      }
    }
    dispose() { this.cancel(); }
  };
})(typeof window !== 'undefined' ? window : globalThis);
