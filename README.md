# Arribo!

Real-time public transit tracking, multimodal journey planning, and punctuality observatory for **Catalonia** — originally built for **Mataró Bus Urbà (L1–L8)** and expanded across regional rail, metro, tram, and metropolitan/interurban bus networks.

Arribo! runs as a single static **Go 1.26** binary serving a vanilla HTML/CSS/JavaScript PWA with Leaflet maps and a pure-Go SQLite history store. The interface is available in **Catalan, Spanish, and English** (`ca`, `es`, `en`).

See [OPERATIONS.md](OPERATIONS.md) for planner tuning, OpenRouteService configuration, TLS chain maintenance, backups, and feed notes, and [AGENTS.md](AGENTS.md) / [CLAUDE.md](CLAUDE.md) for engineering invariants and deployment workflow.

---

## Pages & Features

| Route | Aliases | Purpose |
| --- | --- | --- |
| `/` | — | Live Catalonia network map, line/stop search, nearby stops, favorite stops, and single-line real-time views |
| `/plan` | `/com-anar-hi`, `/rutes`, `/itinerari` | Multimodal journey planner (bus + rail + walking), direct & transfer itineraries, live departure matching, step-by-step guide |
| `/dades` | `/observatori`, `/analytics` | **Observatori**: delay reports (24 h / 48 h / 7 d / monthly), line rankings, Termòmetre del Bus, delay incident inspector, GPS signal-gap map, operator comparisons, and CSV export |
| `/fonts` | `/sources`, `/fuentes` | Live data-source attribution, feed tiers, and licensing |

### Key capabilities
- **Live network & single-line maps:** Leaflet canvas-rendered maps showing live trains, metro, trams, and buses, route alignments, stop departure boards, vehicle telemetry, and live congestion heatmaps (Mataró).
- **Live vs. estimated vs. theoretical transparency:** Every vehicle and arrival distinguishes measured GPS, operator stop-prediction estimates, dead-reckoned positions during GPS dropouts, and scheduled timetable fallbacks. Synthetic vehicles (`EST_`, `isGhostVehicle`, `isTheoretical`) are never recorded as real GPS fixes.
- **Stop discovery & proximity wake-up alarm:** Unified search for stops, lines, and street addresses, geolocation-based nearby stops, custom area picker, and a browser-based arrival proximity alarm.
- **Multimodal journey planning:** Combines Mataró urban bus routing with GTFS-backed rail and regional bus timetables (Rodalies, FGC, TMB, TRAM, AMB, Moventis, and municipal networks) plus optional OpenRouteService foot routing.
- **Punctuality & GPS-gap analytics:** Records stop visits, delay logs, rail cancellations/platforms, and GPS coverage gaps in SQLite (with in-memory rolling trackers for non-SQLite bus/tram feeds).
- **Offline-ready PWA:** Responsive light/dark UI, service worker app-shell caching, and cached catalog fallback when offline (live arrivals require connectivity).

---

## Supported Transit Operators

Arribo! integrates operators across four data tiers (each gated by environment toggles in [compose.yaml](compose.yaml)):

### Live GPS (`measured`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **Mataró Bus Urbà (L1–L8 + special L10–L12)** | Avanza SIRI SOAP (`20 s` poll) + `maresme.net` seasonal timetables | Full GPS tracking, stop arrivals, notices, SQLite history & incident analysis |
| **Sagalés** | Live vehicle GPS + stop predictions (`ARRIBO_SAGALES=1`) | Real-time GPS buses and stop boards |
| **Maresme / Empresa Casas (C-10, e11.1/2, 865, C-20/30, C-12..C-22)** | AMB app vehicles API (`ARRIBO_AMB_VEHICLES=1`, `AMB_API_KEY`) | Live GPS along the full route into Mataró; replaces stop-prediction estimates while active |
| **Renfe Web Map enrichment** | `ARRIBO_RENFE_MAP=1` | Enriches Rodalies trains with platforms, rolling-stock units, wheelchair accessibility, and delays |

### GTFS-RT Rail & Bus (`measured` / `predicted`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **Rodalies de Catalunya (Renfe)** | GTFS-RT vehicles, trip updates, alerts + LD feeds (`ARRIBO_GTFSRT=1`) | Live train positions, delays, cancellations, platforms, and SQLite rail history |
| **FGC (Ferrocarrils de la Generalitat)** | GTFS-RT + GeoTren + Open Data ridership/accessibility (`ARRIBO_GTFSRT=1`) | Live train positions, delays, station accessibility & annual ridership |
| **AMB Bus Metropolità (140+ lines)** | GTFS-RT trip updates, alerts & daily GTFS (`ARRIBO_AMB=1`) | Live stop arrival predictions and routes (no upstream bus GPS) |
| **TRAM Barcelona (Trambaix & Trambesòs)** | OAuth GTFS-RT (`ARRIBO_TRAM=1`, `TRAM_CLIENT_ID`/`SECRET`) | Live tram positions and predictions |

### Operator Live Predictions (`predicted`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **TMB Metro & Bus** | TMB iTransit API + static GTFS (`ARRIBO_TMB=1`, `TMB_APP_ID`/`KEY`) | Live Metro positions & station predictions, on-demand Bus stop predictions |
| **Moventis (Maresme & Mataró corridors)** | `moventis.es` stop predictions + Generalitat GTFS (`ARRIBO_MOVENTIS=1`, `ARRIBO_MOVENTIS_MARESME=1`) | 24 Maresme/Casas lines: stop boards, delay vs. timetable matching, and estimated bus positions |
| **Moventis Lleida** | Static GTFS (NAP 1579) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 15 urban lines: live bus predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis Sarfa (Girona / Costa Brava)** | Static GTFS (NAP 1576) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 27 interurban routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis Costa (Blanes / Lloret / Malgrat)** | Static GTFS (NAP 1577) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 10 coastal routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis TCC (Sitges / Garraf)** | Static GTFS (NAP 1580) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 7 Garraf/Sant Sadurní routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **TMG Girona** | Static GTFS (NAP 1570) + live stop predictions (`ARRIBO_GIRONA=1`) | Live stop departures and estimated bus positions (unofficial) |
| **Reus Transport** | Static GTFS (NAP 1788) + `rtp.amersam.net` live stop predictions (`ARRIBO_REUS=1`) | Live stop departures and estimated bus positions (unofficial) |

### Timetable-Only (`timetable`)
- **Bus Interurbà Generalitat (`gencat_bus`):** Catalonia-wide interurban GTFS schedules (`ARRIBO_GENCAT_BUS=1`, enriched with live AMB GPS where available).
- **Moventis Sarbus (`moventis_sarbus`, NAP 1581):** AMB Sud lines (enriched with live AMB GPS via `ARRIBO_AMB_VEHICLES=1`).
- **EMT Tarragona** (`ARRIBO_TARRAGONA=1`, NAP 1694) and **Catalonia urban networks** (`ARRIBO_CATALONIA_URBAN=1`: TUS Sabadell, TMESA Terrassa, Rubíbus, plus 18 ATM/T-mobilitat urban networks).

See [docs/DATA_SOURCES.md](docs/DATA_SOURCES.md) for the complete provenance ledger (exact endpoints, NAP file IDs, official vs. unofficial status, rate-limit rules, and verified static-only operators).

---

## Architecture

```text
Browser (vanilla JS/CSS/HTML PWA + Leaflet canvas maps)
                 │
   Go 1.26 HTTP server (server world — app/server.go)
        /api/* + SSE /api/fleet/events + static public/
                 │
         in-process bridge (app/bridge.go)
                 │
   Ingestion worker (worker world — app/worker.go)
   - Mataró SIRI poller, notices & schedule-drift checks
   - Catalonia GTFS-RT, AMB, Moventis, Sagalés, TMB, TRAM, Girona, Reus pollers
   - Pure-Go SQLite history store (modernc.org/sqlite, WAL)
   - Cached analytics & multimodal rail/bus planning
```

- **Backend:** Single static Go 1.26 binary (`CGO_ENABLED=0`, pure-Go SQLite, no cgo). See [app/README.md](app/README.md).
- **Frontend:** Vanilla HTML/CSS/JS with zero build step for local development; the Docker build minifies `public/js` and `public/css` with esbuild ([scripts/minify_public.js](scripts/minify_public.js)).
- **Container:** Minimal `FROM scratch` image ([Dockerfile](Dockerfile)) running as uid `1000` with read-only rootfs and dropped capabilities.
- **CI/CD:** Forgejo Actions ([.forgejo/workflows/deploy.yaml](.forgejo/workflows/deploy.yaml)) runs Go (`gofmt`, `go vet`, `go test`, `go test -race`) and Node (`test:syntax`, `eslint`, `npm test`, `docs_check.js`) checks on every push/PR and deploys pushes to `main`.

---

## Run Locally

### With Docker Compose (recommended)

```bash
cp .env.example .env   # optional: add API keys (AMB, NAP, TMB, TRAM, ORS)
docker compose up -d --build
docker compose logs -f arribo
```

Open **http://localhost:3000**. `./data` is mounted at `/app/data` for SQLite history and cached GTFS/operator snapshots.

### Without Docker (Go 1.26 toolchain)

```bash
cd app && CGO_ENABLED=0 go build -o arribo . && cd ..
ARRIBO_ROOT=$PWD app/arribo
```

The binary serves the unminified `public/` assets directly. Note that the binary does not parse `.env` files itself—export env vars in your shell or run via Docker Compose.

### Key Environment Variables

See [compose.yaml](compose.yaml) and [.env.example](.env.example) for the complete list:

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `3000` | HTTP listen port |
| `DATA_DIR` / `DB_PATH` | `data/` / `transit_history.db` | SQLite history & poller cache directory |
| `REPORTS_DIR` | `data/reports/` | Generated report directory |
| `TRUSTED_PROXIES` | Unset | Reverse-proxy IPs/CIDRs trusted for `X-Forwarded-For` |
| `SNAPSHOT_RETENTION_HOURS` / `DELAY_RETENTION_DAYS` | `6` / `30` | SQLite retention windows |
| `ORS_BASE_URL` / `ORS_API_KEY` | Unset | Optional OpenRouteService foot-routing endpoint (straight-line fallback without it) |
| `ARRIBO_GTFSRT` | `1` in compose | Rodalies, FGC & GTFS-RT pollers |
| `ARRIBO_AMB` / `ARRIBO_AMB_VEHICLES` / `AMB_API_KEY` | `1` / `1` / unset | AMB Bus Metropolità trip updates & Maresme live GPS |
| `ARRIBO_MOVENTIS` / `ARRIBO_MOVENTIS_LINES` / `ARRIBO_MOVENTIS_MARESME` / `ARRIBO_MOVENTIS_ALL` | `1` in compose | Moventis stop-prediction pollers & NAP networks |
| `ARRIBO_SAGALES` / `ARRIBO_GIRONA` / `ARRIBO_REUS` / `ARRIBO_TARRAGONA` / `ARRIBO_GENCAT_BUS` / `ARRIBO_CATALONIA_URBAN` | `1` in compose | Regional & urban Catalonia bus feeds |
| `ARRIBO_TMB` / `TMB_APP_ID` / `TMB_APP_KEY` | `1` / unset | TMB Metro & Bus iTransit + GTFS |
| `ARRIBO_TRAM` / `TRAM_CLIENT_ID` / `TRAM_CLIENT_SECRET` | `1` / unset | TRAM Barcelona OAuth GTFS-RT |
| `NAP_API_KEY` | Unset | Spain NAP key for official GTFS downloads (Girona, Reus, Tarragona, ATM, etc.) |
| `ARRIBO_SPECIAL_LINES` | `10,11,12` | Mataró SIRI special-service lines (e.g. Les Santes "Bus Focs") |

---

## Main API Endpoints

All API endpoints are read-only (`GET` / `HEAD`). See [app/server.go](app/server.go) for the authoritative route table.

| Endpoint | Purpose |
| --- | --- |
| `/api/health`, `/api/ready`, `/api/data-health` | Process health, subsystem readiness, seasonal timetable provenance & drift status |
| `/api/lines`, `/api/search/stops`, `/api/geocode`, `/api/stops/nearby` | Multi-operator line catalog, stop/street search, geocoding & nearby stops |
| `/api/line/:lineId` (+ `/vehicles`, `/target-eta`, `/stop/:stopId/departures`, `/traffic`, `/stats`, `/schedule`) | Single-line geometry, live vehicles, stop boards, congestion segments & stats |
| `/api/plan?from=...&to=...` | Multimodal bus + rail + walking journey planner |
| `/api/network/vehicles`, `/api/network/rail-routes`, `/api/fleet/events` (SSE) | Catalonia-wide live vehicle feed, rail polylines, and real-time SSE stream |
| `/api/vehicles`, `/api/fleet/live`, `/api/trains`, `/api/vehicle/:id/trail`, `/api/moventis` | Recorder-backed fleet state, rail snapshots, trails & Moventis status |
| `/api/disruptions`, `/api/rail/alerts`, `/api/hub/connections`, `/api/fgc/ridership`, `/api/fgc/accessibility` | Service notices, rail alerts, interchange connections & FGC station metadata |
| `/api/analytics/{journalism,report/monthly,ranking,termometre,incidents,incidents/inspect,gps-gaps,gps-gaps/paths,gps-gaps/passes,operators,operators/line,operators/history,network,export/csv,export/visits.csv}` | Observatori delay reports, incident inspection, GPS gap forensics, operator comparisons & CSV exports |
| `/api/diagnostics/upstream` | Passive upstream circuit-breaker and canary status |

---

## Testing & Verification

### Go backend tests (`app/`)

```bash
cd app
gofmt -l .                       # must output nothing
go vet ./...
go test -count=1 ./...           # unit & integration tests
CGO_ENABLED=1 go test -race -count=1 ./...  # race detector
```

### Frontend, data & docs checks (Node ≥ 22.5)

```bash
npm ci                           # installs esbuild and eslint
npm run test:syntax              # JS syntax check across public/, scripts/, test/
npm run lint                     # ESLint (0 errors)
npm test                         # runs all test/*.js suites (design system, i18n, TLS, data format, minify, etc.)
npm run test:list                # list discovered suites
node scripts/docs_check.js       # verifies local doc links and npm script references
```

---

## Repository Structure

```text
app/            Go 1.26 server, trackers, planner, operator pollers, SQLite store, *_test.go
public/         Vanilla HTML/CSS/JS PWA (index, plan, dades, fonts, sw.js, manifest.webmanifest)
data/           Runtime & city geometry/stop files (cities/mataro/), generated reports/
src/data/       Published timetables (mataro_schedules*.json, gencat_casas.json, fares.json, holidays.json, certs/)
scripts/        Minifier, timetable scrapers, GTFS importers, SQLite backup/verify, docs check
test/           Node test suites (design system ratchet, i18n, portal TLS, data format, UI checks)
docs/           Architecture history, Catalonia integration research & implementation plans
.forgejo/       CI/CD workflow (deploy.yaml)
```

---

## Avanza Mataró Timetable API & Data Extraction

The official Avanza Mataró portal (`https://mataro.avanzagrupo.com`) runs on Liferay CMS and exposes AJAX endpoints for authoritative route geometries, origin timetables, and stop-by-stop passing times across all day types (*Feiners*, *Dissabtes*, *Diumenges i Festius*):

1. **Route Variants & Geometry (`getTrayectosIda` / `getTrayectosVuelta`):** `POST /detalle-linea?...&_adoLinea_routes_AdoLineaRoutesPortlet_INSTANCE_9eVaGQ76b4lw_cmd=getTrayectosIda` with `idBusLine` (`1`–`8`) and `pathIdBusLine`.
2. **Origin Scheduled Departures (`getHorariosTeoricos`):** `POST /detalle-linea?...&_cmd=getHorariosTeoricos` with `idBusLine`, `pathIdBusLine`, `direccion` (`I`/`V`), and `primeraParada`.
3. **Stop-by-Stop Passing Times (`getHorarios`):** `POST /detalleparada?...&_com_ado_portlet_parada_AdoParadaPortlet_INSTANCE_PNmv1B2yu9UG_cmd=getHorarios` with `idB`, `busStopID`, and `busDir` (`1`/`2`).

**TLS note:** `mataro.avanzagrupo.com` omits its Sectigo intermediate certificate. Arribo! repairs—never bypasses—verification by supplying the vendored intermediate/root chain from `src/data/certs/` strictly for that host (verified by `test/portal_tls_verification_test.js`; see [OPERATIONS.md](OPERATIONS.md#certificate-chain-rotations)).

### Timetable refresh scripts

```bash
node scripts/scrape_avanza_schedules.js           # refresh src/data/mataro_schedules.json
node scripts/scrape_maresme_timetables.js         # refresh src/data/mataro_schedules.seasons.json (winter/summer)
node scripts/scrape_maresme_timetables.js --diff  # audit seasonal grids without writing
```
