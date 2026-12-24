<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# What we track, and how

Every provider and line Arribo! knows, and what live data each one really gives. Checked on **2026-12-22** against the running production server.
Keys, flags, request pace and which sources are official: [DATA_SOURCES.md](DATA_SOURCES.md).

**1,547 lines** from **22 providers**.

| How well a line is tracked | Lines | Share | Meaning |
| --- | --- | --- | --- |
| GPS and delays | 287 | 19% | real position on the map, and its delays are recorded |
| GPS, no delays | 42 | 3% | real position on the map, but no delays recorded |
| Estimated and delays | 33 | 2% | position worked out from predictions, and its delays are recorded |
| Estimated, no delays | 6 | 0% | position worked out from predictions, no delays recorded |
| Delays only | 149 | 10% | delays recorded, but never seen on the map |
| Live source, nothing seen | 220 | 14% | its source is polled, but gave neither a position nor a delay while we looked |
| Live times on request | 54 | 3% | live departures when someone opens a stop; nothing recorded |
| Timetable only | 756 | 49% | no live data at all |

## Providers

| Provider | Lines | GPS | Estimated position | Delays recorded | Live source, nothing seen | Live on request | Timetable only |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [Mataró Bus](tracking/mataro.md) `mataro` | 8 | 8 | 0 | 8 | 0 | 0 | 0 |
| [Rodalies de Catalunya (Renfe)](tracking/renfe_rodalies.md) `renfe_rodalies` | 17 | 13 | 0 | 14 | 3 | 0 | 0 |
| [Ferrocarrils de la Generalitat (FGC)](tracking/fgc.md) `fgc` | 22 | 12 | 0 | 14 | 7 | 0 | 0 |
| [Moventis](tracking/moventis.md) `moventis` | 24 | 20 | 0 | 22 | 2 | 0 | 0 |
| [AMB Bus Metropolità](tracking/amb.md) `amb` | 140 | 109 | 0 | 109 | 31 | 0 | 0 |
| [TRAM · Trambaix](tracking/tram_tbx.md) `tram_tbx` | 3 | 0 | 3 | 3 | 0 | 0 | 0 |
| [TRAM · Trambesòs](tracking/tram_tbs.md) `tram_tbs` | 3 | 0 | 3 | 3 | 0 | 0 | 0 |
| [TMB Metro i Bus](tracking/tmb.md) `tmb` | 114 | 0 | 6 | 0 | 103 | 0 | 5 |
| [Sagalés](tracking/sagales.md) `sagales` | 265 | 111 | 0 | 211 | 46 | 0 | 0 |
| [TMG Girona](tracking/girona.md) `girona` | 8 | 0 | 8 | 8 | 0 | 0 | 0 |
| [EMT Tarragona](tracking/emt_tarragona.md) `emt_tarragona` | 21 | 0 | 0 | 0 | 0 | 0 | 21 |
| [Reus Transport](tracking/reus_transport.md) `reus_transport` | 16 | 0 | 7 | 15 | 1 | 0 | 0 |
| [TUS Sabadell](tracking/tus_sabadell.md) `tus_sabadell` | 26 | 0 | 0 | 0 | 0 | 0 | 26 |
| [TMESA Terrassa](tracking/tmesa_terrassa.md) `tmesa_terrassa` | 17 | 0 | 0 | 0 | 0 | 0 | 17 |
| [Rubíbus](tracking/rubibus.md) `rubibus` | 7 | 7 | 0 | 0 | 0 | 0 | 0 |
| [Urbans i altres (dades de l'ATM)](tracking/atm_urban.md) `atm_urban` | 97 | 0 | 0 | 0 | 4 | 0 | 93 |
| [Moventis Sarfa](tracking/moventis_sarfa.md) `moventis_sarfa` | 29 | 0 | 2 | 17 | 0 | 12 | 0 |
| [Moventis Costa](tracking/moventis_costa.md) `moventis_costa` | 10 | 0 | 0 | 2 | 0 | 8 | 0 |
| [Moventis Lleida](tracking/moventis_lleida.md) `moventis_lleida` | 19 | 0 | 10 | 13 | 2 | 4 | 0 |
| [Moventis TCC](tracking/moventis_tcc.md) `moventis_tcc` | 7 | 0 | 0 | 1 | 0 | 6 | 0 |
| [Moventis Sarbus](tracking/moventis_sarbus.md) `moventis_sarbus` | 57 | 32 | 0 | 29 | 0 | 19 | 0 |
| [Bus Interurbà (Generalitat)](tracking/gencat_bus.md) `gencat_bus` | 637 | 17 | 0 | 0 | 21 | 5 | 594 |

## How each provider is tracked

| Provider | Positions | Delays | Delays kept in | What is there now | Real speeds |
| --- | --- | --- | --- | --- | --- |
| Mataró Bus | GPS of every bus (Avanza SIRI), every 20 s; the gaps are extrapolated and marked as such | the bus's position against the timetable, at every stop | database, every stop visit |  | from its GPS and the stop visits in the database |
| Rodalies de Catalunya (Renfe) | GPS of every train (Renfe GTFS-RT), every 30 s | predicted times against the timetable. Since 18 December 2026 Renfe sends times only, without delays or dates, so they are worked out from the times | database, every station visit | 7 days, until 22 December 2026 | from the GPS, kept in the database per day |
| Ferrocarrils de la Generalitat (FGC) | GPS of every train (FGC GTFS-RT), every 30 s | predicted times against the timetable | database, every station visit | 7 days, until 22 December 2026 | from the GPS (published every 2-3 minutes), kept in the database per day |
| Moventis | GPS from the AMB app; where it has none, estimated from the predictions at sampled stops | predictions of moventis.es against the timetable, else the GPS position against it | file, 7 days |  | from the AMB app's GPS, a file with 5 weeks of totals |
| AMB Bus Metropolità | GPS of the buses from the AMB app (unofficial key); AMB's open feed has no positions | predicted times of the open feed (GTFS-RT) against the timetable; the arrival times shown come from the GPS when the bus's trip is known | file, 7 days | 3 hours, until 22 December 2026 | from the AMB app's GPS, a file with 5 weeks of totals |
| TRAM · Trambaix | GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer | predicted times against the timetable | file, 7 days (their terms do not allow the database) | 7 days, until 22 December 2026 | from the last time predicted for each stop, not measured, a file with 5 weeks of totals |
| TRAM · Trambesòs | GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer | predicted times against the timetable | file, 7 days (their terms do not allow the database) | 7 days, until 22 December 2026 | from the last time predicted for each stop, not measured, a file with 5 weeks of totals |
| TMB Metro i Bus | metro: estimated from the arrival predictions, every 30 s; bus: estimated from the trip and its next stop in the T-mobilitat open data, every minute | buses: the time at the next stop against the timetable; metro: none | buses: file, 7 days; metro: none |  | none, it gives no real positions |
| Sagalés | GPS from the operator's website (unofficial), line by line; idle lines are asked less often | the delay the website gives for the bus's next stop | file, 7 days | 2 days, until 22 December 2026 | from its GPS, a file with 5 weeks of totals; no timetable to compare them with |
| TMG Girona | estimated from the predictions at a few stops of each line (city website, unofficial) | predictions against the timetable | file, 7 days | 6 days, until 22 December 2026 | none, it gives no real positions |
| EMT Tarragona | none | none | none |  | none, it gives no real positions |
| Reus Transport | estimated from the predictions at a few stops of each line (operator's website, unofficial) | predictions against the timetable | file, 7 days | 7 days, until 22 December 2026 | none, it gives no real positions |
| TUS Sabadell | none | none | none |  | none, it gives no real positions |
| TMESA Terrassa | none | none | none |  | none, it gives no real positions |
| Rubíbus | GPS from the operator's public website (unofficial), about once a minute | where the GPS says the bus is against its trip in the timetable; the website's own times are not used for them | file, 7 days |  | from its GPS, a file with 5 weeks of totals |
| Urbans i altres (dades de l'ATM) | Calafell: GPS from the HIFE website (unofficial), every 24 s; Abrera: estimated from the predictions of the Monbus website; none for the others | Calafell: where the GPS says the bus is against its trip in the timetable; Abrera: the delay the Monbus website gives | file, 7 days |  | only Calafell, from its GPS, a file with 5 weeks of totals |
| Moventis Sarfa | estimated from the predictions at up to 12 hub stops | only from the predictions at the hub stops, so very few | file, 7 days | 6 days, until 22 December 2026 | none, it gives no real positions |
| Moventis Costa | estimated from the predictions at up to 6 hub stops | only from the predictions at the hub stops, so very few | file, 7 days | 6 days, until 22 December 2026 | none, it gives no real positions |
| Moventis Lleida | estimated from the predictions at up to 9 stops, chosen to show both ways of every line, one about every 45 s | predictions against the timetable | file, 7 days | 7 days, until 22 December 2026 | none, it gives no real positions |
| Moventis TCC | estimated from the predictions at up to 5 hub stops | only from the predictions at the hub stops, so very few | file, 7 days | 6 days, until 22 December 2026 | none, it gives no real positions |
| Moventis Sarbus | GPS from the AMB app; else estimated from the predictions at up to 8 hub stops | where the GPS says the bus is against its trip in the timetable, when only one trip fits; else the predictions at the hub stops | file, 7 days | 5 days, until 22 December 2026 | from the AMB app's GPS, a file with 5 weeks of totals |
| Bus Interurbà (Generalitat) | none of its own; GPS from the AMB app for the lines that enter the Barcelona area; estimated from the predictions of its website for Monbus | Monbus: the delay its website gives; the lines in the AMB app: where the GPS says the bus is against its trip in the timetable | file, 7 days |  | only the lines in the AMB app, a file with 5 weeks of totals |

## Where work would help

By provider, those with the most lines without a recorded delay first.

| Provider | Lines without delays | What is missing |
| --- | --- | --- |
| Bus Interurbà (Generalitat) | 637 of 637 | The largest gap. The Generalitat publishes timetables only, so each company needs its own source. Monbus is the first with one; what the others have was looked at company by company on 24 December 2026 (docs/DATA_SOURCES.md, section 3). |
| TMB Metro i Bus | 114 of 114 | Metro L9, L10 and the Montjuïc funicular have no predictions. TMB draws the Bus Turístic with real positions, so it has them; no public one found for the other buses. |
| Urbans i altres (dades de l'ATM) | 97 of 97 | Town networks with timetables only, except Calafell and Abrera; no public source found for the others. |
| Sagalés | 54 of 265 | The website offers no official feed. Lines with nothing recorded have few buses, or the site never shows them. |
| AMB Bus Metropolità | 31 of 140 | The next stop and the direction are worked out from how the bus moves, since the direction in the feed is often the wrong one. Delays still come from predictions, and AMB's contain phantom trips. |
| Moventis Sarbus | 28 of 57 | The GPS depends on an unofficial AMB key that can stop working. On the lines with a bus every few minutes two trips fit equally well, and then nothing is recorded. |
| TUS Sabadell | 26 of 26 | Its website has arrival times per stop, but the server refuses them to every visitor (403); the app's system is behind a login (GeoActio) and needs permission. |
| EMT Tarragona | 21 of 21 | A live system exists behind a login (Avanza); it needs permission. |
| TMESA Terrassa | 17 of 17 | A live system exists behind a login (Avanza, GeoActio); it needs permission. |
| Moventis Sarfa | 12 of 29 | No GPS source known. Limited by the pace moventis.es allows. |
| Ferrocarrils de la Generalitat (FGC) | 8 of 22 | Nothing seen yet from the Núria rack railway, the Vallvidrera funicular and the Lleida–La Pobla line: check whether FGC sends them at all. |
| Moventis Costa | 8 of 10 | No GPS source known. Limited by the pace moventis.es allows. |
| Rubíbus | 7 of 7 | The website gives no bus numbers, so a bus cannot be followed from one day to the next and lost signal is not studied. |
| Moventis Lleida | 6 of 19 | No GPS source known. |
| Moventis TCC | 6 of 7 | No GPS source known. Limited by the pace moventis.es allows. |
| Rodalies de Catalunya (Renfe) | 3 of 17 | Regional trains come from a separate Renfe feed that runs about an hour behind; Renfe's own web map is fresher but unofficial. |
| Moventis | 2 of 24 | The GPS depends on an unofficial AMB key that can stop working. moventis.es allows one request every 10 s, so a round of its stops takes about 14 minutes. |
| Reus Transport | 1 of 16 | No GPS source known. |
| TRAM · Trambaix | 0 of 3 | The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions. |
| TRAM · Trambesòs | 0 of 3 | The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions. |
| TMG Girona | 0 of 8 | No GPS source known. |

### Companies with timetable-only lines

The Generalitat's interurban network is run by many companies. A live source from one of the first in this list would cover the most lines.

| Company | Timetable only | Lines |
| --- | --- | --- |
| Alsina Graells | 103 | 103 |
| Empresa Plana | 82 | 82 |
| HIFE | 59 | 62 |
| TEISA | 56 | 61 |
| Monbus (La Hispano Igualadina) | 29 | 51 |
| Montferri Hermanos | 25 | 25 |
| Transportes Generales de Olesa | 21 | 21 |
| Cots Alsina | 19 | 19 |
| Autocars del Penedès | 18 | 18 |
| Cintoi Bus | 15 | 15 |
| Hispano Hilarienca | 12 | 12 |
| La Hispano Llacunense | 10 | 10 |
| Masats Transports Generals | 10 | 10 |
| Autocars Agramunt | 9 | 9 |
| Miguel Gamón | 8 | 8 |
| Soler i Sauret | 8 | 22 |
| Autocars Barrera | 7 | 7 |
| Autocorb | 7 | 7 |
| Estarriol Bus | 6 | 6 |
| Serveis Turístics Gabriel | 6 | 6 |
| Autocares Ízaro | 5 | 5 |
| Balliu | 5 | 5 |
| Transports Públics del Priorat i Doménech | 5 | 5 |
| VallsBus - Forbus | 5 | 5 |
| Autocars del Pla | 4 | 4 |

86 more companies have 153 such lines between them; see [gencat_bus](tracking/gencat_bus.md).

### Vehicles whose line we do not list

Seen with a position, but their line code matches no line of that provider in the catalogue:

- `amb`: 1316, 1318, 1330, 1339, 1341, 446, 618, 648, 86, L51A, L57A, L63, LV, VDX1, VDX3, e1, e17

## Keeping this up to date

```bash
node scripts/tracking_inventory.js --url http://127.0.0.1:3000 --samples 5   # a running server with every feed on
```

- It takes the lines from the server and notes which ones have vehicles and delays. The results are in [tracking/lines.json](tracking/lines.json), and the pages are written from that file.
- A run only sees the lines in service at that moment. Sightings keep their date, add up from run to run and count for 30 days, so runs at night, at rush hour and at the weekend complete the picture.
- "Nothing seen" and "timetable only" are therefore not the same: the first may just have had no service while we looked.
- The text about each provider is in `PROVIDERS` and `SPEEDS` in [scripts/tracking_inventory.js](../scripts/tracking_inventory.js). A new provider must be described there, or the script stops. `test/tracking_inventory_test.js` checks that the pages match the data.
