<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# TRAM · Trambaix

`tram_tbx`, 3 lines, checked on 2026-12-22. [All providers](../TRACKING.md)

- **Positions:** GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer.
- **Delays:** predicted times against the timetable.
- **Delays kept in:** file, 7 days but at most 60,000 delays (their terms do not allow the database). There now: 7 days, until 22 December 2026.
- **Real speeds:** from the last time predicted for each stop, not measured, a file with 5 weeks of totals.
- **Missing:** The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions.

Estimated and delays: 3

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| T1 | Bon Viatge-Francesc Macià | Estimated and delays |  | 2026-12-22 | 9,885 | 1.4 |
| T2 | Llevant_Les Planes-Francesc Macià | Estimated and delays |  | 2026-12-22 | 15,160 | 1.3 |
| T3 | Sant Feliu\|Consell Comarcal-Francesc Macià | Estimated and delays |  | 2026-12-22 | 13,140 | 1.2 |
