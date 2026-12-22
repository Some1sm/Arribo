<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# Rodalies de Catalunya (Renfe)

`renfe_rodalies`, 17 lines, checked on 2026-12-22. [All providers](../TRACKING.md)

- **Positions:** GPS of every train (Renfe GTFS-RT), every 30 s.
- **Delays:** predicted times against the timetable. On 18 December 2026 Renfe stopped sending delays and dates, only times; version 9.4.259 cannot use those, the `dev` branch can.
- **Delays kept in:** database, every station visit. There now: 3 days, until 18 December 2026.
- **Real speeds:** from the GPS, kept in the database per day.
- **Missing:** Production records no delays until the fix on `dev` is released. Regional trains come from a separate Renfe feed that runs about an hour behind; Renfe's own web map is fresher but unofficial.

GPS, no delays: 13 · Live source, nothing seen: 4

| Line | Name | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- |
| R1 | Molins de Rei -Maçanet-Massanes | GPS, no delays | 2026-12-22 |  |  |  |
| R2 | Sant Vicenc de Calders -Maçanet-Massanes | GPS, no delays | 2026-12-22 |  |  |  |
| R3 | L'Hospitalet de Llobregat -Puigcerdà | GPS, no delays | 2026-12-22 |  |  |  |
| R4 | Sant Vicenc de Calders -Manresa | GPS, no delays | 2026-12-22 |  |  |  |
| R8 | Martorell Central -Granollers Centre | GPS, no delays | 2026-12-22 |  |  |  |
| R11 | Figueres -Barcelona-Sants | GPS, no delays | 2026-12-22 |  |  |  |
| R13 | Lleida -Vinaixa | GPS, no delays | 2026-12-22 |  |  |  |
| R14 | La Plana-Picamoixons -Tarragona | GPS, no delays | 2026-12-22 |  |  |  |
| R15 | Riba-roja d'Ebre -Caspe | GPS, no delays | 2026-12-22 |  |  |  |
| R16 | Tortosa -Barcelona-Estació de França | GPS, no delays | 2026-12-22 |  |  |  |
| R17 | Salou-Port Aventura -Barcelona-Estació de França | GPS, no delays | 2026-12-22 |  |  |  |
| RG1 | Maçanet-Massanes -Figueres | GPS, no delays | 2026-12-22 |  |  |  |
| RL4 | Terrassa Estació del Nord -Lleida | GPS, no delays | 2026-12-22 |  |  |  |
| R7 | Barcelona-Fabra i Puig -Cerdanyola-Universitat | Live source, nothing seen |  |  |  |  |
| RL3 | Lleida -Cervera | Live source, nothing seen |  |  |  |  |
| RT1 | La Plana-Picamoixons -Tarragona | Live source, nothing seen |  |  |  |  |
| RT2 | Salou-Port Aventura -Tarragona | Live source, nothing seen |  |  |  |  |
