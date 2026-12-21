/**
 * Arribo! i18n dictionary: ES (static).
 * Loaded on demand by public/js/i18n/i18n.js.
 */
(function (global) {
  'use strict';
  const dict = {
    'about.pageTitle': "Acerca de Arribo! y contacto | Arribo!",
    'about.headerPill': "Acerca",
    'about.heroTitle': "Acerca de Arribo!",
    'about.heroIntro': "Una plataforma independiente, rápida y sin anuncios para seguir el transporte público de Mataró y Cataluña con total transparencia sobre los datos en tiempo real.",
    'about.contactHeading': "Contacto y soporte",
    'about.supportTitle': "Reportar una incidencia o error",
    'about.supportDesc': "¿Has visto un horario desactualizado, una parada mal ubicada, una línea que no carga o un error en la web? Escríbenos indicando la línea o parada afectada.",
    'about.generalTitle': "Información general y contacto",
    'about.generalDesc': "¿Tienes dudas sobre cómo funciona Arribo!, sugerencias de mejora, consultas de prensa o propuestas de colaboración? Puedes escribirnos directamente aquí.",
    'about.creatorHeading': "Quién está detrás",
    'about.creatorP1': "Soy David Cepero, de Mataró. Empecé a crear Arribo! porque usaba la app de Mataró Bus a diario y muchas veces los autobuses no tenían GPS en su propia aplicación, así que decidí hacer la mía propia estimando la posición del bus a partir del último GPS conocido. Después de conseguirlo, decidí intentar extenderlo a toda Cataluña.",
    'about.creatorP2': "El proyecto es totalmente independiente, sin publicidad ni rastreadores, pensado para ser rápido, accesible desde cualquier móvil y transparente con la calidad real de cada fuente de datos.",
    'about.thanksPre': "Agradecimiento especial a",
    'about.thanksPost': "por su apoyo probando la web, y a mis amigos.",
    'about.licensePre': "© 2026 David Cepero. El código fuente se puede consultar en",
    'about.licenseMid': "bajo la",
    'about.licenseName': "Licencia no comercial de Arribo!",
    'about.licensePost': ": es gratuito para proyectos personales, educación e investigación, citando al autor. Para cualquier uso comercial o por parte de empresas y administraciones, escribe a contacte@arribo.cat.",
    'about.howHeading': "Cómo funciona Arribo!",
    'about.howRtTitle': "Tiempo real honesto",
    'about.howRtDesc': "Distinguimos siempre entre GPS en directo, posiciones comunicadas por el operador, posiciones estimadas y horario oficial. Nunca disfrazamos una estimación como si fuera GPS real.",
    'about.howPlanTitle': "Mapa, rutas y paradas",
    'about.howPlanDesc': "El mapa reúne autobuses urbanos, interurbanos, tren, metro y tranvía en una sola vista. El planificador calcula rutas directas y con transbordo incluyendo los tramos reales a pie.",
    'about.howObsTitle': "Observatorio de retrasos",
    'about.howObsDesc': "Registramos los pasos reales por parada y los comparamos con el cuadro horario oficial vigente para mostrar puntualidad, horas punta e incidencias de forma transparente.",
    'about.howPrivTitle': "Privacidad y datos abiertos",
    'about.howPrivDesc': "Tus paradas favoritas, idioma, tema y filtros se guardan solo en tu dispositivo. No recopilamos datos personales ni ubicaciones. Puedes consultar todas las fuentes oficiales en la página de Fuentes de datos.",
    'sources.pageTitle': "Fuentes de datos y atribuciones | Arribo!",
    'sources.headerPill': "Fuentes",
    'sources.heroTitle': "Fuentes de datos y atribuciones",
    'sources.heroIntro': "Operadores de transporte público, feeds en tiempo real, horarios GTFS, mapas y tarifas integrados en Arribo!",
    'sources.operatorsHeading': "Operadores de transporte",
    'sources.infraHeading': "Mapas, rutas a pie y tarifas",
    'sources.mapsTitle': "Mapas base",
    'sources.walkTitle': "Rutas a pie",
    'sources.faresTitle': "Tarifas integradas ATM",
    'sources.loading': "Cargando operadores…",
    'sources.empty': "Ningún operador activo.",
    'sources.loadError': "No se han podido cargar las fuentes de datos.",
    'sources.summary': "{ops} operadores · {lines} líneas",
    'sources.announceLoaded': "Se han cargado {ops} operadores de transporte y {lines} líneas.",
    'sources.updated': "Actualizado {date}",
    'sources.tierGps': "GPS en tiempo real",
    'sources.tierGtfsrt': "GTFS-RT en tiempo real",
    'sources.tierPred': "Previsiones en tiempo real",
    'sources.tierEst': "Posición estimada",
    'sources.tierUnofficial': "Tiempo real (no oficial)",
    'sources.tierSchedule': "Horario GTFS",
    'about.generalMailto': "mailto:contacte@arribo.cat?subject=Contacto%20Arribo!",
    'about.supportMailto': "mailto:suport@arribo.cat?subject=Incidencia%20Arribo!"
  };
  if (global.ArriboI18n && typeof global.ArriboI18n._register === 'function') {
    global.ArriboI18n._register('es', dict);
  } else {
    global.__ARRIBO_I18N_DICTS__ = global.__ARRIBO_I18N_DICTS__ || {};
    global.__ARRIBO_I18N_DICTS__.es = Object.assign(global.__ARRIBO_I18N_DICTS__.es || {}, dict);
  }
})(window);
