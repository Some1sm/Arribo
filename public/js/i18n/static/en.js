/**
 * Arribo! i18n dictionary: EN (static).
 * Loaded on demand by public/js/i18n/i18n.js.
 */
(function (global) {
  'use strict';
  const dict = {
    'about.pageTitle': "About Arribo! & contact | Arribo!",
    'about.headerPill': "About",
    'about.heroTitle': "About Arribo!",
    'about.heroIntro': "An independent, fast, ad-free platform for tracking public transit across Mataró and Catalonia with full honesty about real-time data.",
    'about.contactHeading': "Contact & support",
    'about.supportTitle': "Report a line or app issue",
    'about.supportDesc': "Spotted an outdated timetable, misplaced stop, broken line, or bug on the site? Email us with the affected line or stop.",
    'about.generalTitle': "General inquiries & contact",
    'about.generalDesc': "Questions about how Arribo! works, feature ideas, press inquiries, or collaboration proposals? Reach out directly here.",
    'about.creatorHeading': "Behind the project",
    'about.creatorP1': "I'm David Cepero from Mataró. I started building Arribo! because I used the Mataró Bus app daily and most of the time buses didn't have live GPS in their own app, so I decided to build my own estimating bus locations from the last known GPS fix. After doing that, I decided to try expanding it to the entirety of Catalonia.",
    'about.creatorP2': "It is completely independent with zero ads or trackers, built to stay fast, mobile-friendly, and transparent about the real quality of every data source.",
    'about.thanksPre': "Special thanks to",
    'about.thanksPost': "for their support testing the web app, and to my friends.",
    'about.licensePre': "© 2026 David Cepero. The source code is available on",
    'about.licenseMid': "under the",
    'about.licenseName': "Arribo! Noncommercial License",
    'about.licensePost': ": free for personal projects, education and research, with credit to the author. For any commercial use, or use by companies and public bodies, write to contacte@arribo.cat.",
    'about.howHeading': "How Arribo! works",
    'about.howRtTitle': "Honest real-time data",
    'about.howRtDesc': "We always separate live GPS, operator-reported positions, estimated positions, and official timetables—never disguising an estimate as live GPS.",
    'about.howPlanTitle': "Map, routes & stops",
    'about.howPlanDesc': "One live map brings together urban buses, intercity coaches, commuter rail, metro, and tram. The journey planner computes direct and one-transfer routes with real walking legs.",
    'about.howObsTitle': "Delay Observatory",
    'about.howObsDesc': "Real stop visits are recorded and measured against each operator's official timetable to show punctuality, rush-hour bottlenecks, and service incidents openly.",
    'about.howPrivTitle': "Privacy & open data",
    'about.howPrivDesc': "Your favourite stops, language, theme, and filters stay on your device. We never collect personal data or user locations. Full operator attributions live on the Data sources page.",
    'sources.pageTitle': "Data sources & attributions | Arribo!",
    'sources.headerPill': "Sources",
    'sources.heroTitle': "Data sources & attributions",
    'sources.heroIntro': "Public transport operators, real-time feeds, GTFS schedules, basemaps and integrated fares used in Arribo!",
    'sources.operatorsHeading': "Transport operators",
    'sources.infraHeading': "Maps, walking routing & fares",
    'sources.mapsTitle': "Basemaps",
    'sources.walkTitle': "Walking directions",
    'sources.faresTitle': "ATM integrated fares",
    'sources.loading': "Loading operators…",
    'sources.empty': "No active operators.",
    'sources.loadError': "Could not load data sources.",
    'sources.summary': "{ops} operators · {lines} lines",
    'sources.announceLoaded': "Loaded {ops} transport operators and {lines} lines.",
    'sources.updated': "Updated {date}",
    'sources.tierGps': "Live GPS",
    'sources.tierGtfsrt': "Live GTFS-RT",
    'sources.tierPred': "Live predictions",
    'sources.tierEst': "Estimated position",
    'sources.tierUnofficial': "Live (unofficial)",
    'sources.tierSchedule': "GTFS schedule",
    'about.generalMailto': "mailto:contacte@arribo.cat?subject=Contact%20Arribo!",
    'about.supportMailto': "mailto:suport@arribo.cat?subject=Arribo!%20Issue%20Report"
  };
  if (global.ArriboI18n && typeof global.ArriboI18n._register === 'function') {
    global.ArriboI18n._register('en', dict);
  } else {
    global.__ARRIBO_I18N_DICTS__ = global.__ARRIBO_I18N_DICTS__ || {};
    global.__ARRIBO_I18N_DICTS__.en = Object.assign(global.__ARRIBO_I18N_DICTS__.en || {}, dict);
  }
})(window);
