<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# Moventis

`moventis`, 24 lines, checked on 2026-12-22. [All providers](../TRACKING.md)

- **Positions:** GPS from the AMB app; where it has none, estimated from the predictions at sampled stops.
- **Delays:** predictions of moventis.es against the timetable, else the GPS position against it.
- **Delays kept in:** file, 7 days but at most 10,000 delays.
- **Real speeds:** from the AMB app's GPS, a file with 5 weeks of totals.
- **Missing:** The GPS depends on an unofficial AMB key that can stop working. moventis.es allows one request every 10 s, so a round of its stops takes about 14 minutes.

GPS and delays: 19 · Delays only: 3 · Live source, nothing seen: 2

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| 805 | 803 / 804 VILASSAR D. - PREMIÀ M. - BCN | GPS and delays | 2026-12-22 | 2026-12-22 | 1,168 | 2.9 |
| 807 | ARGENTONA-CABRERA DE MAR-BARCELONA | GPS and delays | 2026-12-22 |  | 72 | 1.5 |
| 808 | TEIÀ-EL MASNOU-ALELLA-BARCELONA | GPS and delays | 2026-12-22 |  | 272 | 8.2 |
| 849 | TEIÀ-EL MASNOU-ALELLA-BADALONA (CAN RUTI) | GPS and delays | 2026-12-22 |  | 116 | 9.5 |
| 865 | MATARÓ - BELLATERRA (UAB) | GPS and delays | 2026-12-22 | 2026-12-22 | 89 | 5.9 |
| C-10 | MATARO - BARCELONA (PER N-II) | GPS and delays | 2026-12-22 |  | 2,064 | 7.2 |
| C-12 | CABRILS - VILASSAR DE MAR | GPS and delays | 2026-12-22 |  | 464 | 0.9 |
| C-13 | SERVEI URBÀ DE VILASSAR MAR | GPS and delays | 2026-12-22 |  | 124 | 2.5 |
| C-14 | PREMIÀ DE DALT - PREMIÀ DE MAR | GPS and delays | 2026-12-22 |  | 530 | 10 |
| C-15 | TEIÀ - EL MASNOU | GPS and delays | 2026-12-22 |  | 242 | 0.8 |
| C-17 | TEIÀ - EL MASNOU - TEIÀ | GPS and delays | 2026-12-22 |  | 180 | 0.1 |
| C-18 | SERVEI URBÀ DE PREMIA DE MAR | GPS and delays | 2026-12-22 |  | 126 | 2.5 |
| C-19 | SERVEI URBÀ DEL MASNOU | GPS and delays | 2026-12-22 |  | 39 | 1.2 |
| C-20 | MATARÓ - LLAVANERES -ST. VICENÇ DE MONTALT | GPS and delays | 2026-12-22 |  | 328 | 6.1 |
| C-21 | S.VICENÇ DE MONTALT - CALDES D´ESTRAC | GPS and delays | 2026-12-22 |  | 51 | 3.1 |
| C-22 | LLAVANERES CENTRE - LLAVANERES ESTACIÓ | GPS and delays | 2026-12-22 |  | 493 | 3.1 |
| C-30 | MATARÓ - VILASSAR DE DALT | GPS and delays | 2026-12-22 |  | 779 | 7.6 |
| e11.1 | MATARO (CENTRE) - BARCELONA (PER AUTOPISTA) | GPS and delays | 2026-12-22 |  | 1,389 | 1.5 |
| e11.2 | MATARO (NORD) - BARCELONA (PER AUTOPISTA) | GPS and delays | 2026-12-22 | 2026-12-22 | 1,019 | 2.7 |
| 806 | CABRILS-VILASSAR DE DALT-BARCELONA | Delays only |  |  | 220 | 2.1 |
| N-80 | BARCELONA - MATARÓ (NOCTURNA) | Delays only |  |  | 195 | 2.7 |
| N-81 | BARCELONA - VILASSAR DE DALT (NOCTURNA) | Delays only |  |  | 40 | 7.5 |
| 862 | PREMIÀ DE DALT-INTERCANVIADOR 804 | Live source, nothing seen |  |  |  |  |
| C-16 | SERVEI URBÀ CABRERA DE MAR | Live source, nothing seen |  |  |  |  |
