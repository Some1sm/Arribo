<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# Moventis

`moventis`, 24 lines, checked on 2026-12-22. [All providers](../TRACKING.md)

- **Positions:** GPS from the AMB app; where it has none, estimated from the predictions at sampled stops.
- **Delays:** predictions of moventis.es against the timetable, else the GPS position against it.
- **Delays kept in:** file, 7 days but at most 10,000 delays.
- **Real speeds:** from the AMB app's GPS, a file with 5 weeks of totals.
- **Missing:** The GPS depends on an unofficial AMB key that can stop working. moventis.es allows one request every 10 s, so a round of its stops takes about 14 minutes.

GPS and delays: 20 · Delays only: 2 · Live source, nothing seen: 2

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| 805 | 803 / 804 VILASSAR D. - PREMIÀ M. - BCN | GPS and delays | 2026-12-22 | 2026-12-22 | 1,045 | 3 |
| 806 | CABRILS-VILASSAR DE DALT-BARCELONA | GPS and delays | 2026-12-22 |  | 239 | 3.4 |
| 807 | ARGENTONA-CABRERA DE MAR-BARCELONA | GPS and delays | 2026-12-22 | 2026-12-22 | 62 | 1.7 |
| 808 | TEIÀ-EL MASNOU-ALELLA-BARCELONA | GPS and delays | 2026-12-22 |  | 276 | 8.8 |
| 849 | TEIÀ-EL MASNOU-ALELLA-BADALONA (CAN RUTI) | GPS and delays | 2026-12-22 |  | 118 | 10.5 |
| 865 | MATARÓ - BELLATERRA (UAB) | GPS and delays | 2026-12-22 | 2026-12-22 | 94 | 5.8 |
| C-10 | MATARO - BARCELONA (PER N-II) | GPS and delays | 2026-12-22 |  | 2,141 | 7.8 |
| C-12 | CABRILS - VILASSAR DE MAR | GPS and delays | 2026-12-22 |  | 441 | 1.1 |
| C-13 | SERVEI URBÀ DE VILASSAR MAR | GPS and delays | 2026-12-22 |  | 131 | 2.6 |
| C-14 | PREMIÀ DE DALT - PREMIÀ DE MAR | GPS and delays | 2026-12-22 |  | 538 | 10.1 |
| C-15 | TEIÀ - EL MASNOU | GPS and delays | 2026-12-22 |  | 219 | 1.1 |
| C-17 | TEIÀ - EL MASNOU - TEIÀ | GPS and delays | 2026-12-22 |  | 174 | 1.6 |
| C-18 | SERVEI URBÀ DE PREMIA DE MAR | GPS and delays | 2026-12-22 |  | 141 | 2.4 |
| C-19 | SERVEI URBÀ DEL MASNOU | GPS and delays | 2026-12-22 |  | 65 | 2.8 |
| C-20 | MATARÓ - LLAVANERES -ST. VICENÇ DE MONTALT | GPS and delays | 2026-12-22 |  | 359 | 6.9 |
| C-21 | S.VICENÇ DE MONTALT - CALDES D´ESTRAC | GPS and delays | 2026-12-22 |  | 69 | 2.8 |
| C-22 | LLAVANERES CENTRE - LLAVANERES ESTACIÓ | GPS and delays | 2026-12-22 |  | 555 | 2.9 |
| C-30 | MATARÓ - VILASSAR DE DALT | GPS and delays | 2026-12-22 |  | 735 | 9.1 |
| e11.1 | MATARO (CENTRE) - BARCELONA (PER AUTOPISTA) | GPS and delays | 2026-12-22 |  | 1,363 | 1 |
| e11.2 | MATARO (NORD) - BARCELONA (PER AUTOPISTA) | GPS and delays | 2026-12-22 | 2026-12-22 | 1,069 | 2.6 |
| N-80 | BARCELONA - MATARÓ (NOCTURNA) | Delays only |  |  | 131 | 1.6 |
| N-81 | BARCELONA - VILASSAR DE DALT (NOCTURNA) | Delays only |  |  | 35 | 6.6 |
| 862 | PREMIÀ DE DALT-INTERCANVIADOR 804 | Live source, nothing seen |  |  |  |  |
| C-16 | SERVEI URBÀ CABRERA DE MAR | Live source, nothing seen |  |  |  |  |
