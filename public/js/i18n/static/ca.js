/**
 * Arribo! i18n dictionary: CA (static).
 * Loaded on demand by public/js/i18n/i18n.js.
 */
(function (global) {
  'use strict';
  const dict = {
    'about.pageTitle': "Sobre Arribo! i contacte | Arribo!",
    'about.headerPill': "Sobre",
    'about.heroTitle': "Sobre Arribo!",
    'about.heroIntro': "Una plataforma independent, ràpida i sense anuncis per seguir el transport públic de Mataró i Catalunya amb transparència total sobre les dades en temps real.",
    'about.contactHeading': "Contacte i suport",
    'about.supportTitle': "Reportar una incidència o error",
    'about.supportDesc': "Has vist un horari desactualitzat, una parada mal situada, una línia que no carrega o un error a la web? Escriu-nos indicant la línia o parada afectada.",
    'about.generalTitle': "Informació general i contacte",
    'about.generalDesc': "Tens dubtes sobre com funciona Arribo!, suggeriments de millora, consultes de premsa o propostes de col·laboració? Pots escriure'ns directament aquí.",
    'about.creatorHeading': "Qui hi ha darrere",
    'about.creatorP1': "Soc en David Cepero, de Mataró. Vaig començar a crear Arribo! perquè feia servir l'app de Mataró Bus cada dia i sovint els autobusos no tenien GPS actiu a la seva pròpia aplicació, així que vaig decidir fer-ne una que estimés la posició de l'autobús a partir de l'últim GPS conegut. Un cop fet, vaig decidir provar d'estendre-ho a tot Catalunya.",
    'about.creatorP2': "El projecte és totalment independent, sense publicitat ni rastrejadors, pensat per ser ràpid, accessible des de qualsevol mòbil i transparent amb la qualitat real de cada font de dades.",
    'about.thanksPre': "Agraïment especial a",
    'about.thanksPost': "pel seu suport provant la web, i als meus amics.",
    'about.howHeading': "Com funciona Arribo!",
    'about.howRtTitle': "Temps real honest",
    'about.howRtDesc': "Distingim sempre entre GPS en directe, posicions comunicades per l'operador, posicions estimades i horari oficial. Mai disfressem una estimació com si fos GPS real.",
    'about.howPlanTitle': "Mapa, rutes i parades",
    'about.howPlanDesc': "El mapa reuneix autobusos urbans, interurbans, tren, metro i tramvia en una sola vista. El planificador calcula rutes directes i amb transbordament incloent els trams reals a peu.",
    'about.howObsTitle': "Observatori de retards",
    'about.howObsDesc': "Registrem els passos reals per parada i els comparem amb el quadre horari oficial vigent per mostrar puntualitat, hores punta i incidències de forma transparent.",
    'about.howPrivTitle': "Privacitat i dades obertes",
    'about.howPrivDesc': "Les teves parades preferides, idioma, tema i filtres es desen només al teu dispositiu. No recollim dades personals ni ubicacions. Pots consultar totes les fonts oficials a la pàgina de Fonts de dades.",
    'sources.pageTitle': "Fonts de dades i atribucions | Arribo!",
    'sources.heroTitle': "Fonts de dades i atribucions",
    'sources.heroIntro': "Operadors de transport públic, feeds en temps real, horaris GTFS, mapes i tarifes integrats a Arribo!.",
    'sources.operatorsHeading': "Operadors de transport",
    'sources.infraHeading': "Mapes, rutes a peu i tarifes",
    'sources.mapsTitle': "Mapes base",
    'sources.walkTitle': "Rutes a peu",
    'sources.faresTitle': "Tarifes integrades ATM",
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
