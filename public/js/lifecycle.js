(function (global) {
  'use strict';

  const DEFAULT_TIMEOUT_MS = 15000;
  const DEFAULT_RESUME_DEDUPE_MS = 250;
  const DEFAULT_SSE_STALE_MS = 45000;
  const DEFAULT_SSE_CHECK_MS = 5000;
  const DEFAULT_SSE_BACKOFF_MS = [5000, 15000, 30000];

  function createNamedError(message, name) {
    if (typeof DOMException === 'function') {
      return new DOMException(message, name);
    }
    const err = new Error(message);
    err.name = name;
    return err;
  }

  function isHidden() {
    return typeof document !== 'undefined' ? Boolean(document.hidden) : false;
  }

  function isOnline() {
    return global.navigator ? global.navigator.onLine !== false : true;
  }

  // Shared event normalizer and subscriber registry.
  const subscribers = new Set();
  let listenersAttached = false;
  let suspended = isHidden();
  let lastResumeAt = -Infinity;

  function notify(method, info) {
    for (const entry of Array.from(subscribers)) {
      const fn = entry[method];
      if (typeof fn !== 'function') continue;
      try {
        fn(info);
      } catch (err) {
        if (typeof console !== 'undefined' && console.error) {
          console.error(`TransitLifecycle ${method} error:`, err);
        }
      }
    }
  }

  function emitSuspend(source, persisted = false) {
    if (suspended) return;
    suspended = true;
    notify('onSuspend', { source, persisted: Boolean(persisted), visible: false, online: isOnline() });
  }

  function emitResume(source, persisted = false) {
    if (isHidden()) return;
    const now = Date.now();
    // Deduplicate rapid wake transitions (e.g. pageshow immediately followed by
    // visibilitychange, or vice versa) without suppressing a genuine wake after
    // an intervening suspend.
    if (!suspended) {
      if (!persisted) return;
      if (now - lastResumeAt < DEFAULT_RESUME_DEDUPE_MS) return;
    }
    suspended = false;
    lastResumeAt = now;
    notify('onResume', { source, persisted: Boolean(persisted), visible: true, online: isOnline() });
  }

  function onVisibilityChange() {
    if (isHidden()) {
      emitSuspend('visibilitychange', false);
    } else {
      emitResume('visibilitychange', false);
    }
  }

  function onPageHide(event) {
    emitSuspend('pagehide', Boolean(event && event.persisted));
  }

  function onPageShow(event) {
    if (!event || !event.persisted) return;
    emitResume('pageshow', true);
  }

  function onOfflineEvent() {
    notify('onOffline', { source: 'offline', visible: !isHidden(), online: false });
  }

  function onOnlineEvent() {
    notify('onOnline', { source: 'online', visible: !isHidden(), online: true });
  }

  function attachListeners() {
    if (listenersAttached) return;
    listenersAttached = true;
    suspended = isHidden();
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    if (typeof global.addEventListener === 'function') {
      global.addEventListener('pagehide', onPageHide);
      global.addEventListener('pageshow', onPageShow);
      global.addEventListener('offline', onOfflineEvent);
      global.addEventListener('online', onOnlineEvent);
    }
  }

  function detachListeners() {
    if (!listenersAttached) return;
    listenersAttached = false;
    if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
      document.removeEventListener('visibilitychange', onVisibilityChange);
    }
    if (typeof global.removeEventListener === 'function') {
      global.removeEventListener('pagehide', onPageHide);
      global.removeEventListener('pageshow', onPageShow);
      global.removeEventListener('offline', onOfflineEvent);
      global.removeEventListener('online', onOnlineEvent);
    }
  }

  function register(handlers) {
    const entry = {
      onSuspend: handlers && typeof handlers.onSuspend === 'function' ? handlers.onSuspend : null,
      onResume: handlers && typeof handlers.onResume === 'function' ? handlers.onResume : null,
      onOffline: handlers && typeof handlers.onOffline === 'function' ? handlers.onOffline : null,
      onOnline: handlers && typeof handlers.onOnline === 'function' ? handlers.onOnline : null
    };
    subscribers.add(entry);
    attachListeners();
    return function dispose() {
      subscribers.delete(entry);
      if (subscribers.size === 0) {
        detachListeners();
      }
    };
  }

  /**
   * Bounded fetch wrapper with AbortController + timeout (default 15 s),
   * matching public/js/requests.js semantics.
   */
  async function fetchWithTimeout(url, options) {
    const opts = options || {};
    const timeoutMs = Number.isFinite(opts.timeoutMs) && opts.timeoutMs > 0 ? opts.timeoutMs : DEFAULT_TIMEOUT_MS;
    const externalSignal = opts.signal || null;
    const parseJson = Boolean(opts.parseJson);
    const requireOk = opts.requireOk !== false;
    const fetchOpts = {};
    for (const key of Object.keys(opts)) {
      if (key === 'timeoutMs' || key === 'signal' || key === 'parseJson' || key === 'requireOk') continue;
      fetchOpts[key] = opts[key];
    }

    const controller = new AbortController();
    fetchOpts.signal = controller.signal;

    let timedOut = false;
    let onExternalAbort = null;
    if (externalSignal) {
      if (externalSignal.aborted) {
        controller.abort();
      } else if (typeof externalSignal.addEventListener === 'function') {
        onExternalAbort = () => controller.abort();
        externalSignal.addEventListener('abort', onExternalAbort, { once: true });
      }
    }

    const timer = setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, timeoutMs);

    try {
      const response = await fetch(url, fetchOpts);
      if (parseJson) {
        if (requireOk && !response.ok) {
          throw new Error(`HTTP ${response.status}`);
        }
        return await response.json();
      }
      return response;
    } catch (err) {
      if (timedOut) {
        throw createNamedError('Request timed out', 'TimeoutError');
      }
      throw err;
    } finally {
      clearTimeout(timer);
      if (externalSignal && onExternalAbort && typeof externalSignal.removeEventListener === 'function') {
        externalSignal.removeEventListener('abort', onExternalAbort);
      }
    }
  }

  function fetchJson(url, options) {
    return fetchWithTimeout(url, { ...(options || {}), parseJson: true });
  }

  /**
   * Per-cycle request tracker so onSuspend/onOffline can abort every in-flight
   * refresh while finally blocks clear locks only for the matching cycle.
   */
  function createRequestTracker(defaultTimeoutMs) {
    const baseTimeout = Number.isFinite(defaultTimeoutMs) && defaultTimeoutMs > 0 ? defaultTimeoutMs : DEFAULT_TIMEOUT_MS;
    const active = new Map();
    let nextId = 1;

    function start(key, options) {
      const timeoutMs = (options && Number.isFinite(options.timeoutMs) && options.timeoutMs > 0)
        ? options.timeoutMs
        : baseTimeout;
      const prev = active.get(key);
      if (prev && options && options.abortPrevious) {
        prev.abort();
      }
      const controller = new AbortController();
      const id = nextId++;
      let finished = false;

      const cycle = {
        id,
        key,
        controller,
        signal: controller.signal,
        fetch(url, fetchOpts) {
          return fetchWithTimeout(url, {
            ...(fetchOpts || {}),
            timeoutMs: (fetchOpts && fetchOpts.timeoutMs) || timeoutMs,
            signal: controller.signal
          });
        },
        fetchJson(url, fetchOpts) {
          return fetchJson(url, {
            ...(fetchOpts || {}),
            timeoutMs: (fetchOpts && fetchOpts.timeoutMs) || timeoutMs,
            signal: controller.signal
          });
        },
        abort() {
          if (!controller.signal.aborted) {
            try { controller.abort(); } catch {}
          }
          if (active.get(key) === cycle) {
            active.delete(key);
          }
          finished = true;
        },
        done() {
          if (finished) return;
          finished = true;
          if (active.get(key) === cycle) {
            active.delete(key);
          }
        }
      };

      active.set(key, cycle);
      return cycle;
    }

    function abort(key) {
      const cycle = active.get(key);
      if (cycle) cycle.abort();
    }

    function abortAll() {
      for (const cycle of Array.from(active.values())) {
        cycle.abort();
      }
      active.clear();
    }

    function get(key) {
      return active.get(key) || null;
    }

    return Object.freeze({ start, abort, abortAll, get });
  }

  /**
   * Client-side SSE staleness watchdog with bounded reconnect backoff.
   */
  function createSseWatchdog(options) {
    const opts = options || {};
    const staleMs = Number.isFinite(opts.staleMs) && opts.staleMs > 0 ? opts.staleMs : DEFAULT_SSE_STALE_MS;
    const checkIntervalMs = Number.isFinite(opts.checkIntervalMs) && opts.checkIntervalMs > 0 ? opts.checkIntervalMs : DEFAULT_SSE_CHECK_MS;
    const backoffMs = Array.isArray(opts.backoffMs) && opts.backoffMs.length > 0 ? opts.backoffMs.slice() : DEFAULT_SSE_BACKOFF_MS.slice();
    const isEligible = typeof opts.isEligible === 'function' ? opts.isEligible : () => !isHidden() && isOnline();
    const onStale = typeof opts.onStale === 'function' ? opts.onStale : () => {};
    const onReconnect = typeof opts.onReconnect === 'function' ? opts.onReconnect : () => {};

    let checkTimer = null;
    let reconnectTimer = null;
    let lastEventAt = null;
    let attempts = 0;

    function clearCheckTimer() {
      if (checkTimer !== null) {
        clearInterval(checkTimer);
        checkTimer = null;
      }
    }

    function clearReconnectTimer() {
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
    }

    function scheduleReconnect() {
      clearReconnectTimer();
      if (!isEligible()) return;
      const delay = backoffMs[Math.min(attempts, backoffMs.length - 1)];
      attempts++;
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null;
        if (!isEligible()) return;
        onReconnect();
      }, delay);
    }

    function check() {
      if (!isEligible()) return;
      if (lastEventAt === null) return;
      if (Date.now() - lastEventAt < staleMs) return;
      clearCheckTimer();
      onStale();
      scheduleReconnect();
    }

    function start() {
      clearCheckTimer();
      clearReconnectTimer();
      lastEventAt = Date.now();
      checkTimer = setInterval(check, checkIntervalMs);
    }

    function markActivity(resetBackoff = true) {
      lastEventAt = Date.now();
      if (resetBackoff) attempts = 0;
    }

    function stop() {
      clearCheckTimer();
      clearReconnectTimer();
      lastEventAt = null;
      attempts = 0;
    }

    function getState() {
      return {
        lastEventAt,
        attempts,
        running: checkTimer !== null,
        reconnecting: reconnectTimer !== null
      };
    }

    return Object.freeze({ start, markActivity, stop, check, getState });
  }

  global.TransitLifecycle = Object.freeze({
    DEFAULT_TIMEOUT_MS,
    DEFAULT_SSE_STALE_MS,
    DEFAULT_SSE_BACKOFF_MS,
    register,
    fetchWithTimeout,
    fetchJson,
    createRequestTracker,
    createSseWatchdog
  });
})(window);
