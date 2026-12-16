# Arribo! Data Sources & Provenance Ledger

> Authoritative record of where every static timetable, live GPS feed, and arrival prediction in Arribo! comes from, how it is labelled in the API/UI, its rate-limit posture, and which Catalonia operators have been verified static-only.
> Last verified: **2026-12-16**.

---

## 1. Active Live & Static Feeds

| Operator / `agencyId` | Code | Flag(s) | Static / Schedule Source | Live Source | Telemetry Tier | Official? | Pacing / Cache |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **Mataró Bus Urbà** (`mataro`) | `app/siri.go`, `app/schedules.go` | always on | `src/data/mataro_schedules*.json` (`maresme.net` seasonal grids + Avanza stops) | `sirimataro.avanzagrupo.com` SIRI SOAP | `measured` (GPS) | Official (Avanza / Ajuntament de Mataró) | 20 s poll; SQLite history |
| **Rodalies de Catalunya** (`rodalies`) | `app/gtfsrtpoll.go`, `app/renfemap.go` | `ARRIBO_GTFSRT=1`, `ARRIBO_RENFE_MAP=1` | Renfe GTFS ZIP (daily) + `src/data/renfe_fleet.json` | Renfe GTFS-RT (vehicles, trip updates, alerts, LD) + optional `flota.json`/`flotaLD.json` enrichment | `measured` (GPS) | Official GTFS-RT; Renfe visor enrichment = **unofficial** | 20–30 s poll; SQLite rail history |
| **FGC** (`fgc`) | `app/gtfsrtpoll.go`, `app/fgcgeotren.go` | `ARRIBO_GTFSRT=1` | FGC GTFS ZIP (daily) + Open Data Catalunya ridership/accessibility | FGC GTFS-RT + GeoTren occupancy | `measured` (GPS) | Official | 20–30 s poll; SQLite rail history |
| **TRAM Barcelona** (`tram_tbx`, `tram_tbs`) | `app/tram.go` | `ARRIBO_TRAM=1`, `TRAM_CLIENT_*` | TRAM `TBX.zip` / `TBS.zip` | TRAM OAuth2 GTFS-RT (`opendata.tram.cat`) | `predicted` | Official (no history per terms) | 30 s poll; `noHistory` |
| **TMB Metro & Bus** (`tmb`) | `app/tmb.go` | `ARRIBO_TMB=1`, `TMB_APP_*` | TMB daily GTFS (`api.tmb.cat`) | TMB iTransit Metro (30 s) & Bus stop predictions (on-demand, 20 s cache) | `predicted` | Official | 30 s Metro / 20 s Bus TTL; `noHistory` |
| **AMB Bus Metropolità** (`amb`) | `app/amb.go`, `app/ambvehicles.go` | `ARRIBO_AMB=1`, `ARRIBO_AMB_VEHICLES=1`, `AMB_API_KEY` | AMB GTFS ZIP (daily) | AMB GTFS-RT trip updates/alerts + optional AMB app vehicles GPS (`AMB_API_KEY`) | `predicted` / `measured` (with AMB app GPS) | GTFS-RT = Official; AMB app GPS = **unofficial** | 30–60 s poll; `noHistory` |
| **Sagalés** (`sagales`) | `app/sagales.go` | `ARRIBO_SAGALES=1` | `sagales.com` static route metadata cached to `DATA_DIR/sagales/static.json` (279 Catalonia routes: exprés, night N70–N73/N82/N83, urban, interurban) | `www.sagales.com/es/real-time-bus/{id}/{dir}` (real GPS `postion`, nearest-upcoming-stop delays, 15 km geo-fenced variant merges) | `measured` (GPS) | **Unofficial** (`font no oficial`) | Adaptive active-first, 900 ms + 0–250 ms jitter, exponential backoff ≤60 s; `noHistory` |
| **Moventis Maresme / Casas** (`moventis`) | `app/moventis.go`, `app/moventisestimate.go` | `ARRIBO_MOVENTIS=1`, `ARRIBO_MOVENTIS_MARESME=1` | `moventis.es` `GetTrayectos` (cached on disk) + `src/data/gencat_casas.json` (24 lines: 7 primary Mataró + 17 Maresme) | `www.moventis.es/api/json/GetTiemposParada/ca/{stop}/{line}/0` (`real:"S"` only) + AMB GPS overlay when active | `predicted` (estimated positions) / `measured` (when AMB GPS active) | **Unofficial** (`font no oficial`) | Serialized `movLive` ≥11 s + 0–2 s jitter (`Crawl-delay: 10`), backoff 1–10 min on `"A"`/429 |
| **Moventis Lleida** (`moventis_lleida`) | `app/moventisnap.go`, `app/lleida.go` | `ARRIBO_MOVENTIS_ALL=1`, `NAP_API_KEY` | Spain NAP **1579** (`nap.transportes.gob.es`, official GTFS, 15 routes) | `moventis.es` `GetTiemposParada` hub poller (1 stop / 45 s) + on-demand stop boards (60 s cache) | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | Shares `movLive` (`Crawl-delay: 10`); `noHistory` |
| **Moventis Sarfa** (`moventis_sarfa`) | `app/moventisnap.go`, `app/moventisnaplive.go` | `ARRIBO_MOVENTIS_ALL=1`, `NAP_API_KEY` | Spain NAP **1576** (official GTFS, 27 Girona / Costa Brava routes; `route_id` = Moventis `ID_LINEA`, `stop_id` = `ID_PARADA`) | `moventis.es` `GetTiemposParada` hub poller (round-robin 1 stop / 40 s) + on-demand stop boards (60 s cache) | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | Shares `movLive` (`Crawl-delay: 10`); `noHistory` |
| **Moventis Costa** (`moventis_costa`) | `app/moventisnap.go`, `app/moventisnaplive.go` | `ARRIBO_MOVENTIS_ALL=1`, `NAP_API_KEY` | Spain NAP **1577** (official GTFS, 10 Blanes / Lloret / Tossa / Malgrat / Palafolls routes) | `moventis.es` `GetTiemposParada` hub poller (round-robin) + on-demand stop boards (60 s cache) | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | Shares `movLive` (`Crawl-delay: 10`); `noHistory` |
| **Moventis TCC** (`moventis_tcc`) | `app/moventisnap.go`, `app/moventisnaplive.go` | `ARRIBO_MOVENTIS_ALL=1`, `NAP_API_KEY` | Spain NAP **1580** (official GTFS, 7 Sitges / Sant Sadurní / Garraf routes) | `moventis.es` `GetTiemposParada` hub poller (round-robin) + on-demand stop boards (60 s cache) | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | Shares `movLive` (`Crawl-delay: 10`); `noHistory` |
| **Moventis Sarbus** (`moventis_sarbus`) | `app/moventisnap.go`, `app/ambvehicles.go` | `ARRIBO_MOVENTIS_ALL=1`, `NAP_API_KEY` | Spain NAP **1581** (official GTFS, 12 AMB Sud routes) | AMB app GPS (`AMB_API_KEY`) when active | `timetable` / `measured` (with AMB GPS) | GTFS = Official (NAP); AMB GPS = **unofficial** | `noHistory` |
| **TMG Girona** (`tmg_girona`) | `app/girona.go` | `ARRIBO_GIRONA=1`, `NAP_API_KEY` | Spain NAP **1570** (official GTFS) | `web2.girona.cat/appbus/cat/busos_json.php` (8 TMG lines + 5 TEISA Girona/Salt lines under `gencat_bus`) | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | 20 s cache; `noHistory` |
| **Reus Transport** (`reus`) | `app/reus.go` | `ARRIBO_REUS=1`, `NAP_API_KEY` | Spain NAP **1788** (official GTFS, 15 routes) | `rtp.amersam.net/timetoarrival_real_time/{route}/{stopId}` | `predicted` (estimated positions) | GTFS = Official (NAP); live ETAs = **unofficial** (`font no oficial`) | 25 s cache; `noHistory` |
| **Bus Interurbà Generalitat** (`gencat_bus`) | `app/gencatbus.go`, `app/girona.go` | `ARRIBO_GENCAT_BUS=1`, optional `ARRIBO_GIRONA=1` | Generalitat interurban GTFS (`territori.gencat.cat/.../busos-interurbans-GTFS.zip`, 110 agencies; sub-operator colors mapped in `app/rttimetable.go`) | None centrally (enriched with AMB GPS where routes enter AMB; 5 TEISA Girona/Salt urban lines `L0968`/L3, `L1383`/L4, `L1665`/L6, `L1800`/L9, `L2021`/L16 via unofficial `web2.girona.cat/appbus/cat/busos_json.php` when `ARRIBO_GIRONA=1`) | `timetable` (`predicted` for 5 TEISA Girona/Salt lines; `measured` with AMB GPS) | GTFS = Official (Generalitat de Catalunya, open licence); Girona `appbus` ETAs & AMB GPS = **unofficial** (`font no oficial`) | Daily GTFS; 20 s `appbus` cache; `noHistory` |
| **EMT Tarragona** (`emt_tarragona`) | `app/tarragona.go` | `ARRIBO_TARRAGONA=1`, `NAP_API_KEY` | Spain NAP **1694** (official GTFS, 21 routes) | None public | `timetable` | Official (NAP) | Daily GTFS; `noHistory` |
| **Catalonia Urban Networks** (`tus_sabadell`, `tmesa_terrassa`, `rubibus`, `atm_urban`) | `app/cataloniaurban.go` | `ARRIBO_CATALONIA_URBAN=1`, `NAP_API_KEY` | Spain NAP **2059** (ATM/T-mobilitat: TUS Sabadell, Rubíbus & 26 `atm_urban` municipal networks incl. Tordera, Torredembarra, Banyoles, Olot weekdays, Piera, Vandellòs i l'Hospitalet de l'Infant, Maçanet de la Selva, Súria, Fogars de la Selva, la Bisbal del Penedès & Móra d'Ebre) & **1175** (TMESA Terrassa) | None public | `timetable` | Official (NAP) | Daily GTFS; `noHistory` |

---

## 2. Verified Static-Only / Credential-Walled Catalonia Operators (2026-12-16 Audit)

Exhaustive live probes (Pass 1 & Pass 2) confirmed no unauthenticated public real-time feed exists for the following operators/aggregators:

- **Central / Regional Aggregators:**
  - `mou-te.gencat.cat` (`MouteAPI/rest/infrastructure/nextdeparturesNEW?useRealTime=true`): verified `realtime: false` (timetable-only) across 19 interior towns.
  - **T-mobilitat GTFS-RT**: only AMB/TMB/FGC/Rodalies; `vehicle_positions` returns 404; zero interurban entities.
  - **Spain NAP (`nap.transportes.gob.es`)**: static GTFS only by design.
  - `app.moventis.es`: NXDOMAIN globally.
- **Registration-Gated (Future Official Candidate):**
  - **Monbus** (incl. Bus Manresa / La Hispano Igualadina, ~50+ lines): `api.monbus.es` returns 401 JWT; official developer portal `developer.monbus.es` is live (200). Register for official credentials rather than bypassing.
- **Auth-Walled / Static-Only Operators:**
  - **GeoActio platform** (`TUS Sabadell`, `TMESA Terrassa`, `Rubíbus`, `Soler i Sauret`, `TGO/Direxis`): `mapa-interactivo.geoactio.com` frontend is alive, but its data API returns `401 Basic Auth` (`api.geoactio.com` NXDOMAIN).
  - **Avanza GMV / QR** (`TMESA Terrassa`, `EMT Tarragona`): `consultas.avanzagrupo.com/qr/...` serves templates, but `apisvt.avanzagrupo.com` returns `401` and `sirigmv.avanzagrupo.com` gates data requests.
  - **SA Alsina Graells (ALSA) & Cots Alsina** (95 + 19 lines, Pyrenees/Lleida/Berguedà): no public regional RT API; rural routes include `clic.cat` TAD.
  - **Empresa Plana** (81 lines, Camp de Tarragona): no public RT API (school-tracking app only).
  - **TEISA** (54 lines, Girona/Garrotxa/Ripollès): 5 Girona/Salt urban lines (`L0968`/L3, `L1383`/L4, `L1665`/L6, `L1800`/L9, `L2021`/L16) have unofficial `predicted` coverage via Girona `appbus` under `gencat_bus` (`ARRIBO_GIRONA=1`); remaining interurban lines are static-only (app is tickets/timetables only; Sixtemia backend dead).
  - **HIFE** (45 lines, Terres de l'Ebre): web app is login-gated; mobile app is tickets-only.
  - **Marfina / Direxis / Cingles / Hispano Hilarienca / Autocars del Penedès / Cintoi**: parked domains, static WordPress, NXDOMAIN, or "Coming Soon".
  - **Rural TAD (`gencat_bus` remainder)**: demand-responsive (*Transport a la Demanda*) services with no AVL telemetry.
