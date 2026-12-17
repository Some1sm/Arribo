/**
 * Explicit per-screen state store with controlled getters, setters, and
 * subscription hooks. Replaces ad-hoc cross-file `this.<prop>` mutations
 * across screen feature controllers.
 */

export function createScreenStore(initialState = {}) {
  const defaults = { ...initialState };
  const state = { ...initialState };
  const listeners = new Set();

  function notify(changedKeys) {
    if (listeners.size === 0 || changedKeys.length === 0) return;
    const snap = { ...state };
    for (const listener of listeners) {
      try {
        listener(snap, changedKeys);
      } catch {
        // Isolate subscriber errors so state updates remain atomic.
      }
    }
  }

  return {
    get(key) {
      return state[key];
    },

    has(key) {
      return Object.prototype.hasOwnProperty.call(state, key);
    },

    set(key, value) {
      const prev = state[key];
      state[key] = value;
      if (!Object.is(prev, value)) notify([key]);
      return value;
    },

    patch(partial) {
      if (!partial || typeof partial !== 'object') return;
      const changed = [];
      for (const [key, value] of Object.entries(partial)) {
        if (!Object.is(state[key], value)) {
          state[key] = value;
          changed.push(key);
        }
      }
      if (changed.length > 0) notify(changed);
    },

    update(key, updater) {
      const next = updater(state[key]);
      return this.set(key, next);
    },

    snapshot() {
      return { ...state };
    },

    reset(overrides = {}) {
      const changed = [];
      for (const key of Object.keys(state)) {
        if (!Object.prototype.hasOwnProperty.call(defaults, key) && !Object.prototype.hasOwnProperty.call(overrides, key)) {
          delete state[key];
          changed.push(key);
        }
      }
      for (const [key, value] of Object.entries({ ...defaults, ...overrides })) {
        if (!Object.is(state[key], value)) {
          state[key] = value;
          changed.push(key);
        }
      }
      if (changed.length > 0) notify(changed);
    },

    subscribe(listener) {
      if (typeof listener !== 'function') return () => {};
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },

    keys() {
      return Object.keys(state);
    }
  };
}

/**
 * Defines getter/setter accessors on `target` backed by `store` for each key
 * in `keys`. Allows orchestrator classes to expose controlled property facades
 * without duplicating mutable state outside the store.
 */
export function bindStoreProperties(target, store, keys) {
  const descriptors = {};
  for (const key of keys) {
    descriptors[key] = {
      configurable: true,
      enumerable: true,
      get() {
        return store.get(key);
      },
      set(value) {
        store.set(key, value);
      }
    };
  }
  Object.defineProperties(target, descriptors);
  return target;
}

/**
 * Lazily initializes and binds a screen store on an orchestrator instance.
 * If the instance was created without running its constructor (e.g. via
 * Object.create in unit tests), any pre-assigned own properties matching
 * `keys` are migrated into the store before defining store-backed accessors.
 */
export function ensureScreenStore(instance, createStore, keys, storeProp = '_store') {
  if (instance[storeProp]) return instance[storeProp];
  const store = createStore();
  for (const key of keys) {
    if (Object.prototype.hasOwnProperty.call(instance, key)) {
      store.set(key, instance[key]);
      delete instance[key];
    }
  }
  instance[storeProp] = store;
  bindStoreProperties(instance, store, keys);
  return store;
}
