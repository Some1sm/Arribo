<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# Moventis

`moventis`, 24 lines, checked on 2026-12-24. [All providers](../TRACKING.md)

- **Positions:** GPS from the AMB app; where it has none, estimated from the predictions at sampled stops.
- **Delays:** predictions of moventis.es against the timetable, else the GPS position against it.
- **Delays kept in:** file, 7 days.
- **Real speeds:** from the AMB app's GPS, a file with 5 weeks of totals.
- **Missing:** The GPS depends on an unofficial AMB key that can stop working. moventis.es allows one request every 10 s, so a round of its stops takes about 14 minutes.

GPS and delays: 20 · Delays only: 2 · Live source, nothing seen: 2

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| 805 | 803 / 804 Vilassar D. - Premià M. - BCN | GPS and delays | 2026-12-24 | 2026-12-24 | 1,286 | 3.1 |
| 806 | Cabrils-Vilassar de Dalt-Barcelona | GPS and delays | 2026-12-24 | 2026-12-24 | 276 | 3.2 |
| 807 | Argentona-Cabrera de Mar-Barcelona | GPS and delays | 2026-12-24 | 2026-12-22 | 83 | 1.9 |
| 808 | Teià-El Masnou-Alella-Barcelona | GPS and delays | 2026-12-24 | 2026-12-24 | 289 | 9 |
| 849 | Teià-El Masnou-Alella-Badalona (Can Ruti) | GPS and delays | 2026-12-24 |  | 145 | 8.8 |
| 865 | Mataró - Bellaterra (UAB) | GPS and delays | 2026-12-22 | 2026-12-22 | 68 | 6.3 |
| C-10 | Mataró - Barcelona (per N-II) | GPS and delays | 2026-12-24 |  | 2,791 | 7.3 |
| C-12 | Cabrils - Vilassar de Mar | GPS and delays | 2026-12-24 | 2026-12-24 | 626 | 0.8 |
| C-13 | Servei Urbà de Vilassar Mar | GPS and delays | 2026-12-24 |  | 205 | 2.4 |
| C-14 | Premià de Dalt - Premià de Mar | GPS and delays | 2026-12-24 | 2026-12-24 | 741 | 9.4 |
| C-15 | Teià - El Masnou | GPS and delays | 2026-12-24 |  | 333 | 1.9 |
| C-17 | Teià - El Masnou - Teià | GPS and delays | 2026-12-24 |  | 243 | 1.3 |
| C-18 | Servei Urbà de Premià de Mar | GPS and delays | 2026-12-24 |  | 196 | 2.7 |
| C-19 | Servei Urbà del Masnou | GPS and delays | 2026-12-22 |  | 75 | 3.5 |
| C-20 | Mataró - Llavaneres - St. Vicenç de Montalt | GPS and delays | 2026-12-24 |  | 470 | 6.7 |
| C-21 | S.Vicenç de Montalt - Caldes d'Estrac | GPS and delays | 2026-12-24 |  | 96 | 2.6 |
| C-22 | Llavaneres Centre - Llavaneres Estació | GPS and delays | 2026-12-24 |  | 779 | 2.4 |
| C-30 | Mataró - Vilassar de Dalt | GPS and delays | 2026-12-24 | 2026-12-24 | 1,091 | 7.7 |
| e11.1 | Mataró (Centre) - Barcelona (per Autopista) | GPS and delays | 2026-12-24 |  | 1,721 | 0.9 |
| e11.2 | Mataró (Nord) - Barcelona (per Autopista) | GPS and delays | 2026-12-24 | 2026-12-22 | 1,388 | 2.4 |
| N-80 | Barcelona - Mataró (Nocturna) | Delays only |  |  | 306 | 4.1 |
| N-81 | Barcelona - Vilassar de Dalt (Nocturna) | Delays only |  |  | 55 | 10.8 |
| 862 | Premià de Dalt-Intercanviador 804 | Live source, nothing seen |  |  |  |  |
| C-16 | Servei Urbà Cabrera de Mar | Live source, nothing seen |  |  |  |  |
