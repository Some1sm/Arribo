<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# TRAM · Trambesòs

`tram_tbs`, 3 lines, checked on 2026-12-24. [All providers](../TRACKING.md)

- **Positions:** GPS of each tram (TRAM GTFS-RT, official), every 20 s; estimated from the predicted times while that feed does not answer.
- **Delays:** predicted times against the timetable.
- **Delays kept in:** file, 7 days (their terms do not allow the database). There now: 7 days, until 24 December 2026.
- **Real speeds:** from the last time predicted for each stop, not measured, a file with 5 weeks of totals.
- **Missing:** The time given with each position is not the moment the tram was there, so speeds are still worked out from the predictions.

GPS and delays: 3

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| T4 | Verdaguer - Estació de Sant Adrià | GPS and delays | 2026-12-24 | 2026-12-22 | 13,624 | 0.9 |
| T5 | Glòries-Gorg | GPS and delays | 2026-12-24 | 2026-12-22 | 10,652 | 0 |
| T6 | Estació de Sant Adrià-Glòries | GPS and delays | 2026-12-24 | 2026-12-22 | 3,032 | 0 |
