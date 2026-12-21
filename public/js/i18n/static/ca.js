/**
 * Arribo! i18n dictionary: CA (static).
 * Loaded on demand by public/js/i18n/i18n.js.
 */
(function (global) {
  'use strict';
  const dict = {
    'sources.loading': "Carregant operadors…",
    'sources.empty': "Cap operador actiu.",
    'sources.loadError': "No s’han pogut carregar les fonts de dades.",
    'sources.summary': "{ops} operadors · {lines} línies",
    'sources.announceLoaded': "S'han carregat {ops} operadors de transport i {lines} línies.",
    'sources.updated': "Actualitzat {date}",
    'sources.tierGps': "GPS en temps real",
    'sources.tierGtfsrt': "GTFS-RT en temps real",
    'sources.tierPred': "Previsions en temps real",
    'sources.tierEst': "Posició estimada",
    'sources.tierUnofficial': "Temps real (no oficial)",
    'sources.tierSchedule': "Horari GTFS",
    'about.generalMailto': "mailto:contacte@arribo.cat?subject=Contacte%20Arribo!",
    'about.supportMailto': "mailto:suport@arribo.cat?subject=Incid%C3%A8ncia%20Arribo!"
  };
  if (global.ArriboI18n && typeof global.ArriboI18n._register === 'function') {
    global.ArriboI18n._register('ca', dict);
  } else {
    global.__ARRIBO_I18N_DICTS__ = global.__ARRIBO_I18N_DICTS__ || {};
    global.__ARRIBO_I18N_DICTS__.ca = Object.assign(global.__ARRIBO_I18N_DICTS__.ca || {}, dict);
  }
})(window);
