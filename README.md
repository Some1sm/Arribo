# Arribo!

Real-time public transit tracking, multimodal journey planning, and punctuality observatory for **Catalonia** — originally built for **Mataró Bus Urbà (L1–L8)** and expanded across regional rail, metro, tram, and metropolitan/interurban bus networks.

Arribo! runs as a single static **Go 1.26** binary serving a PWA written in TypeScript with Solid and Leaflet maps and a SQLite history store (the C library, compiled in). The interface is available in **Catalan, Spanish, and English** (`ca`, `es`, `en`).

See [OPERATIONS.md](OPERATIONS.md) for planner tuning, OpenRouteService configuration, TLS chain maintenance, backups, and feed notes, and [AGENTS.md](AGENTS.md) / [CLAUDE.md](CLAUDE.md) for engineering invariants and deployment workflow.

---

## Pages & Features

| Route | Aliases | Purpose |
| --- | --- | --- |
| `/` | — | Live Catalonia network map, line/stop search, nearby stops, favorite stops, and single-line real-time views |
| `/linia/<operator>/<line>` | `/es/linea/…`, `/en/line/…`, `/?line=…` | One line: today's timetable, stops in order and notices, written by the server, with the live view on top |
| `/parada/<town>/<stop>` | `/es/parada/…`, `/en/stop/…` | One stop: next departures of every line, today's timetable, QR code, walk to it, plan from it, save it |
| `/poble/<town>`, `/pobles` | `/es/pueblo/…`, `/en/town/…` | The lines and main stops of a town, and how to get to its comarca's capital and to Barcelona |
| `/plan` | `/com-anar-hi`, `/rutes`, `/itinerari` | Multimodal journey planner (bus + rail + walking), direct & transfer itineraries, live departure matching, step-by-step guide |
| `/dades` | `/observatori`, `/analytics` | **Observatori**: delay reports (24 h / 48 h / 7 d / monthly), line rankings, Termòmetre del Bus, delay incident inspector, GPS signal-gap map, operator comparisons, and CSV export |
| `/fonts` | `/sources`, `/fuentes` | Live data-source attribution, feed tiers, and licensing |
| `/sobre` | `/about`, `/info`, `/contacte`, `/contacto` | About Arribo!, data-transparency overview, and contact / issue reporting |

### Key capabilities
- **Live network & single-line maps:** Leaflet canvas-rendered maps showing live trains, metro, trams, and buses, route alignments, stop departure boards, vehicle telemetry, and the speed of the buses on each stretch (Mataró).
- **Live vs. estimated vs. theoretical transparency:** Every vehicle and arrival distinguishes measured GPS, operator stop-prediction estimates, dead-reckoned positions during GPS dropouts, and scheduled timetable fallbacks. Synthetic vehicles (`EST_`, `isGhostVehicle`, `isTheoretical`) are never recorded as real GPS fixes.
- **Stop discovery & proximity wake-up alarm:** Unified search for stops, lines, and street addresses, geolocation-based nearby stops, custom area picker, and a browser-based arrival proximity alarm.
- **Multimodal journey planning:** Combines Mataró urban bus routing with GTFS-backed rail and regional bus timetables (Rodalies, FGC, TMB, TRAM, AMB, Moventis, and municipal networks) plus optional OpenRouteService foot routing.
- **Punctuality & GPS-gap analytics:** Records stop visits, delay logs, rail cancellations/platforms, and GPS coverage gaps in SQLite (with in-memory rolling trackers for non-SQLite bus/tram feeds).
- **Offline-ready PWA:** Responsive light/dark UI, service worker app-shell caching, and cached catalog fallback when offline; favourites and the last lines and stops opened show today's timetable without signal (live arrivals require connectivity).

---

## Supported Transit Operators

Arribo! integrates operators across four data tiers (each gated by environment toggles in [compose.yaml](compose.yaml)):

### Live GPS (`measured`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **Mataró Bus Urbà (L1–L8 + special L10–L12)** | Avanza SIRI SOAP (`20 s` poll) + `maresme.net` seasonal timetables | Full GPS tracking, stop arrivals, notices, SQLite history & incident analysis |
| **Sagalés** | Live vehicle GPS + stop predictions (`ARRIBO_SAGALES=1`) | Real-time GPS buses, stop boards, and disk-backed static cache (`data/sagales/static.json` / `$DATA_DIR/sagales/static.json`) |
| **Maresme / Empresa Casas (C-10, e11.1/2, 865, C-20/30, C-12..C-22)** | AMB app vehicles API (`ARRIBO_AMB_VEHICLES=1`, `AMB_API_KEY`) | Live GPS along the full route into Mataró; replaces stop-prediction estimates while active |
| **Renfe Web Map enrichment** | `ARRIBO_RENFE_MAP=1` | Enriches Rodalies trains with platforms, rolling-stock units, wheelchair accessibility, and delays |

### GTFS-RT Rail & Bus (`measured` / `predicted`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **Rodalies de Catalunya (Renfe)** | GTFS-RT vehicles, trip updates, alerts + LD feeds (`ARRIBO_GTFSRT=1`) | Live train positions, delays, cancellations, platforms, and SQLite rail history |
| **Renfe AVE · Avant · Intercity** | Long-distance GTFS + the long-distance GTFS-RT feeds (`ARRIBO_RENFE_LD=1`) | Timetables, live train positions and delays; no fares |
| **FGC (Ferrocarrils de la Generalitat)** | GTFS-RT + GeoTren + Open Data ridership/accessibility (`ARRIBO_GTFSRT=1`) | Live train positions, delays, station accessibility & annual ridership |
| **AMB Bus Metropolità (140+ lines)** | GTFS-RT trip updates, alerts & daily GTFS (`ARRIBO_AMB=1`) | Live stop arrival predictions and routes (no upstream bus GPS) |
| **TRAM Barcelona (Trambaix & Trambesòs)** | OAuth GTFS-RT (`ARRIBO_TRAM=1`, `TRAM_CLIENT_ID`/`SECRET`) | Live tram GPS and predictions |

### Operator Live Predictions (`predicted`)
| Operator | Feed / Source | Notes |
| --- | --- | --- |
| **TMB Metro & Bus** | TMB iTransit API + static GTFS (`ARRIBO_TMB=1`, `TMB_APP_ID`/`KEY`) | Live Metro predictions with estimated positions; buses with delays and estimated positions from T-mobilitat's open data (`ARRIBO_TMOBILITAT=1`) |
| **Moventis (Maresme & Mataró corridors)** | `moventis.es` stop predictions + Generalitat GTFS (`ARRIBO_MOVENTIS=1`, `ARRIBO_MOVENTIS_MARESME=1`) | 24 Maresme/Casas lines: stop boards, delay vs. timetable matching, and estimated bus positions |
| **Moventis Lleida** | Static GTFS (NAP 1579) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`, `ARRIBO_MOVENTIS_VALLES=1`) | 14 urban lines + 4 interurban routes (`120`, `121`, `122`, `401`): live bus predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis Vallès (`moventis_valles`)** | `moventis.es` `GetTrayectos` (20 h disk cache) + `GetTiemposParada` (`ARRIBO_MOVENTIS_VALLES=1`) | Vallès Occidental Sarbus: on-demand stop boards (`60 s` cache), bounded hub polling, and estimated positions (unofficial) |
| **Moventis Sarfa (Girona / Costa Brava)** | Static GTFS (NAP 1576) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 27 interurban routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis Costa (Blanes / Lloret / Malgrat)** | Static GTFS (NAP 1577) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 10 coastal routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **Moventis TCC (Sitges / Garraf)** | Static GTFS (NAP 1580) + `moventis.es` hub & stop predictions (`ARRIBO_MOVENTIS_ALL=1`) | 7 Garraf/Sant Sadurní routes: live stop predictions, `/dades` delays, and estimated positions (unofficial) |
| **TMG Girona** | Static GTFS (NAP 1570) + live stop predictions (`ARRIBO_GIRONA=1`) | Live stop departures and estimated bus positions (unofficial) |
| **Rubíbus** | Static GTFS (NAP 2059) + the operator's public website `rubi.avanzagrupo.com` (`ARRIBO_RUBIBUS=1`) | Real GPS positions, live stop departures and delays (unofficial) |
| **Calafell (HIFE)** | Static GTFS (NAP 2059) + the operator's public website `hife.es` (`ARRIBO_HIFE=1`) | Real GPS positions of L1–L3 (unofficial) |
| **Figueres (Fisersa)** | Static GTFS (NAP 2059) + the page its stop signs open, `apps.fisersa.cat/bot` (`ARRIBO_FIGUERES=1`) | Live departures at the stops of L1–L4 (unofficial); no positions |
| **Monbus / La Hispano Igualadina** | Generalitat GTFS + the operator's public "Temps real" pages (`ARRIBO_MONBUS=1`) | Live stop departures, delays and estimated positions (unofficial) |
| **Reus Transport** | Static GTFS (NAP 1788) + `rtp.amersam.net` live stop predictions (`ARRIBO_REUS=1`) | Live stop departures and estimated bus positions (unofficial) |

### Timetable-Only (`timetable`)
- **Bus Interurbà Generalitat (`gencat_bus`):** Catalonia-wide interurban GTFS schedules (`ARRIBO_GENCAT_BUS=1`, enriched with live AMB GPS where available).
- **Moventis Sarbus (`moventis_sarbus`, NAP 2059):** the Valldoreix lines and the on-demand ones; the Sant Cugat lines have live stop predictions.
- **TEISA (`teisa`):** the buses of Girona, la Garrotxa, el Ripollès, el Pla de l'Estany and Figueres, from the company's own open data (`ARRIBO_TEISA=1`: timetables and notices); its five lines in Girona and Salt have live predictions (unofficial).
- **EMT Tarragona** (`ARRIBO_TARRAGONA=1`, NAP 1694, and the network of 22 December 2026 from its website) and **Catalonia urban networks** (`ARRIBO_CATALONIA_URBAN=1`: TUS Sabadell, TMESA Terrassa, plus 18 ATM/T-mobilitat urban networks).

See [docs/DATA_SOURCES.md](docs/DATA_SOURCES.md) for the complete provenance ledger (exact endpoints, NAP file IDs, official vs. unofficial status, rate-limit rules, and verified static-only operators), and [docs/TRACKING.md](docs/TRACKING.md) for how well each provider and line is tracked and where work would help most.

---

## Architecture

```text
Browser (Solid + TypeScript PWA, Leaflet canvas maps)
                 │
   Go 1.26 HTTP server (server world — app/server.go)
        /api/* + SSE /api/fleet/events + static public/ (built from web/)
                 │
         in-process bridge (app/bridge.go)
                 │
   Ingestion worker (worker world — app/worker.go)
   - Mataró SIRI poller, notices & schedule-drift checks
   - Catalonia GTFS-RT, AMB, Moventis, Sagalés, TMB, TRAM, Girona, Reus pollers
   - SQLite history store (the C library through mattn/go-sqlite3, WAL)
   - Cached analytics & multimodal rail/bus planning
```

- **Backend:** Single static Go 1.26 binary with SQLite's C library linked in ([app/build.sh](app/build.sh); needs `gcc`). See [app/README.md](app/README.md).
- **Frontend:** TypeScript, Solid 2 and Vite in [web/](web/README.md): six pages (`index`, `plan`, `dades`, `fonts`, `sobre`, and `facts` for stops and towns), maps in `web/src/map/`, strings in `web/src/shared/i18n/dict/` (namespaces `common`, `main`, `dades`, `plan`, `static`), styles in `web/src/styles/` behind the entrypoints `base.css`, `index.css`, `dades.css`, `plan.css`, `facts.css` and `line-facts.css`. [scripts/build_public.js](scripts/build_public.js) writes the served `public/` folder: hashed assets, prerendered Catalan HTML, precompressed copies and the service worker. `public/` is generated and not in git.
- **Container:** Minimal `FROM scratch` image ([Dockerfile](Dockerfile)) running as uid `1000` with read-only rootfs and dropped capabilities.
- **CI/CD:** GitHub Actions ([.github/workflows/ci.yml](.github/workflows/ci.yml)) and Forgejo Actions ([.forgejo/workflows/deploy.yaml](.forgejo/workflows/deploy.yaml)) run Go (`gofmt`, `go vet`, `go test`, `go test -race`), Node (`test:syntax`, `eslint`, `npm test`, `docs_check.js`) and `web/` (typecheck, lint, tests, build) checks; GitHub Actions also verifies the Docker build, and Forgejo Actions deploys pushes to `main`.

---

## Run Locally

### With Docker Compose (recommended)

```bash
cp .env.example .env   # optional: add API keys (AMB, NAP, TMB, TRAM, ORS)
export CLOUDFLARE_TUNNEL_TOKEN=local   # any text: the tunnel itself is not started
docker compose run --build --rm --publish 3000:3000 arribo
```

Open **http://localhost:3000**. `docker compose up` publishes no port: in production only the tunnel reaches the app. `./data` is mounted at `/app/data` for SQLite history and cached GTFS/operator snapshots.

### With Nix & `nix-direnv` (recommended local dev shell)

[flake.nix](flake.nix) provides a reproducible dev shell with **Go 1.26**, **Node.js 22**, **Python 3**, `sqlite`, `ripgrep`, `jq`, and `curl`, plus [.envrc](.envrc) (`use flake`) for automatic activation via `nix-direnv`:

```bash
direnv allow          # auto-load dev shell with nix-direnv
# or enter manually:
nix develop
```

Custom helper commands included in the shell:

| Command | Purpose |
| --- | --- |
| `arribo-bootstrap` | Run `npm ci` (root and `web/`) and `go mod download` |
| `arribo-dev` | Build `public/` and `app/arribo` and start the local server (`PORT=3000`, `TZ=Europe/Madrid`) |
| `arribo-lint` | JS syntax check, ESLint, `web/` typecheck and lint, `docs_check.js`, `gofmt`, `go vet` |
| `arribo-test-js [file]` | Run the Node and `web/` test suites, or a single Node test file |
| `arribo-test-go [--race]` | Run Go unit tests in `app/` (optionally with `-race`) |
| `arribo-check` | Full CI parity gate (`arribo-lint` + `arribo-test-js` + `arribo-test-go` + frontend build) |
| `arribo-index [flags]` | Low-context AI codebase index (`--summary`, `--area`, `--search`, `--json`, `--write`) |
| `arribo-sizes [--max N]` | List largest source files against the god-file line ceiling |

### Without Docker (Go 1.26, Node 22)

```bash
npm ci && (cd web && npm ci)
node scripts/build_public.js                                               # writes public/
cd app && CGO_ENABLED=1 go build -tags sqlite_stat4 -o arribo . && cd ..   # needs gcc
ARRIBO_ROOT=$PWD app/arribo
```

The server serves only the built `public/`. For frontend work, leave it running and use `npm run dev` in `web/`, which proxies `/api` to it. The binary does not read `.env` files: export variables in your shell or use Docker Compose.

### Key Environment Variables

See [compose.yaml](compose.yaml) and [.env.example](.env.example) for the complete list:

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `3000` | HTTP listen port |
| `DATA_DIR` / `DB_PATH` | `data/` / `transit_history.db` | SQLite history & poller cache directory |
| `REPORTS_DIR` | `data/reports/` | Generated report directory |
| `TRUSTED_PROXIES` | `172.16.0.0/12,192.168.0.0/16` in compose | Reverse-proxy IPs/CIDRs trusted for `X-Forwarded-For`. Empty: all visitors through the tunnel share one request limit |
| `SNAPSHOT_RETENTION_HOURS` / `DELAY_RETENTION_DAYS` | `6` / `30` | SQLite retention windows |
| `ORS_BASE_URL` / `ORS_API_KEY` | Unset | Optional OpenRouteService foot-routing endpoint (straight-line fallback without it) |
| `ARRIBO_GTFSRT` | `1` in compose | Rodalies, FGC & GTFS-RT pollers |
| `ARRIBO_RENFE_LD` | `1` in compose | Renfe AVE, Avant, Euromed, Intercity and the regional trains Rodalies lacks |
| `ARRIBO_AMB` / `ARRIBO_AMB_VEHICLES` / `AMB_API_KEY` | `1` / `1` / unset | AMB Bus Metropolità trip updates & Maresme live GPS |
| `ARRIBO_MOVENTIS` / `ARRIBO_MOVENTIS_MARESME` / `ARRIBO_MOVENTIS_ALL` / `ARRIBO_MOVENTIS_VALLES` | `1` in compose | Moventis stop-prediction pollers, NAP networks, Vallès Sarbus (`moventis_valles`), and Lleida `120/121/122/401` |
| `ARRIBO_MOVENTIS_SAMPLE` | Unset | `1` with `ARRIBO_MOVENTIS` off lists the Moventis lines from saved files, marked as not live, without asking moventis.es (the preview at dev.arribo.cat) |
| `ARRIBO_MOVENTIS_LINES` | Unset | Optional comma-separated Moventis line IDs overriding the default Mataró/Maresme list |
| `ARRIBO_SITE_URL` | `https://arribo.cat` | The public address, for the sitemap, canonical links and previews |
| `ARRIBO_MCP` / `ARRIBO_MCP_TOKEN` | `1` in compose / unset | Read-only Streamable HTTP MCP endpoint at `/mcp` (`ARRIBO_MCP_TOKEN` requires `Authorization: Bearer <token>`) |
| `ARRIBO_SAGALES` / `ARRIBO_GIRONA` / `ARRIBO_REUS` / `ARRIBO_RUBIBUS` / `ARRIBO_HIFE` / `ARRIBO_FIGUERES` / `ARRIBO_MONBUS` / `ARRIBO_TARRAGONA` / `ARRIBO_GENCAT_BUS` / `ARRIBO_CATALONIA_URBAN` / `ARRIBO_TEISA` | `1` in compose | Regional & urban Catalonia bus feeds |
| `ARRIBO_TMB` / `TMB_APP_ID` / `TMB_APP_KEY` | `1` / unset | TMB Metro & Bus iTransit + GTFS |
| `ARRIBO_TMOBILITAT` | `1` in compose | TMB bus delays and estimated positions from T-mobilitat's open data (needs `ARRIBO_TMB`) |
| `ARRIBO_TRAM` / `TRAM_CLIENT_ID` / `TRAM_CLIENT_SECRET` | `1` / unset | TRAM Barcelona OAuth GTFS-RT |
| `NAP_API_KEY` | Unset | Spain NAP key for official GTFS downloads (Girona, Reus, Tarragona, ATM, etc.) |
| `ARRIBO_SPECIAL_LINES` | `10,11,12` | Mataró SIRI special-service lines (e.g. Les Santes "Bus Focs") |

---

## Main API Endpoints

All REST API endpoints are read-only (`GET` / `HEAD`); `/mcp` serves read-only Streamable HTTP JSON-RPC 2.0 (`POST`, `DELETE`, and CORS `OPTIONS`; unsupported methods such as `GET` return `405`). See [app/server.go](app/server.go) and [app/mcp.go](app/mcp.go) for the authoritative route table.

| Endpoint | Purpose |
| --- | --- |
| `/api/health`, `/api/ready`, `/api/data-health` | Process health, subsystem readiness, seasonal timetable provenance & drift status |
| `/api/lines`, `/api/search/stops`, `/api/geocode`, `/api/stops/nearby` | Multi-operator line catalog, stop/street search, geocoding & nearby stops |
| `/api/line/:lineId` (+ `/vehicles`, `/target-eta`, `/stop/:stopId/departures`, `/stats`, `/schedule`) | Single-line geometry, live vehicles, stop boards, stats & schedules |
| `/api/mataro/line/:lineId/traffic`, `/api/mataro/stops/departures` | Mataró line speed by stretch (only where a bus is) & batch multi-stop departure boards |
| `/api/stop/:town/:stop` | Next departures of every line at one stop page |
| `/robots.txt`, `/sitemap.xml`, `/imatge/linia/:operator/:line`, `/codi/:lang/:town/:stop` | For search engines and link previews; QR codes (OPERATIONS.md, *Pages for lines, stops and towns*) |
| `/api/plan?from=...&to=...` | Multimodal bus + rail + walking journey planner: leave at or arrive by, leaving out operators or kinds of transport, without stairs |
| `/api/plan/live?trip=[...]` | How a planned trip is going: delays, cancellations and changes that no longer work |
| `/api/network/vehicles`, `/api/network/bus-routes`, `/api/network/rail-routes`, `/api/fleet/events` (SSE) | Catalonia-wide live vehicle feed, Mataró bus route geometry, rail polylines, and real-time SSE stream |
| `/api/vehicles`, `/api/fleet/live`, `/api/trains`, `/api/vehicle/:id/trail`, `/api/moventis` | Recorder-backed fleet state, rail snapshots, trails & Moventis status |
| `/api/disruptions`, `/api/rail/alerts`, `/api/hub/connections`, `/api/fgc/ridership`, `/api/fgc/accessibility` | Service notices, rail alerts, interchange connections & FGC station metadata |
| `/api/analytics/{journalism,report/monthly,ranking,termometre,incidents,incidents/inspect,gps-gaps,gps-gaps/paths,gps-gaps/passes,operators,operators/line,operators/history,network,arrivals,export/csv,export/visits.csv}`, `/api/analytics/line/:lineId/incidents` | Observatori delay reports, per-line & network incident inspection, GPS gap forensics, operator comparisons, how right the arrival times are & CSV exports |
| `/api/diagnostics/upstream`, `/api/diagnostics/test` | Passive upstream circuit-breaker/canary status & active Mataró SIRI connectivity check |
| `/mcp` | Read-only Streamable HTTP MCP server (`POST` JSON-RPC 2.0, `DELETE`, CORS `OPTIONS`; unsupported methods like `GET` return `405`) for trips, stops and departures (with links to the route), telemetry, feed health, schedule drift & Observatori analytics |

---

## Testing & Verification

### Go backend tests (`app/`)

```bash
cd app
sh test.sh          # gofmt, go vet and every test, in 4 processes (about 25 s)
sh test.sh --race   # every test with the race detector (about 1 min)
CGO_ENABLED=1 go test -tags sqlite_stat4 -count=1 -run TestName .   # one test
```

### Frontend, data & docs checks (Node 22)

```bash
npm ci                           # root tools
npm run test:syntax              # JS syntax of scripts/ and test/
npm run lint                     # ESLint for scripts/ and test/
npm test                         # test/*.js: data files, styles, scripts, docs, TLS
                                 # browser_look_test.js opens the pages in Chrome; without Chrome it says it was skipped
npm run index                    # compact AI codebase index (--summary, --area, --search, --sizes)
node scripts/docs_check.js       # guides: links, paths, scripts, routes, settings

cd web && npm ci
npm run typecheck && npm run lint && npm test
```

---

## Repository Structure

```text
app/            Go 1.26 server, trackers, planner, operator pollers, SQLite store, *_test.go
web/            Frontend sources (TypeScript, Solid, Vite) and their tests
public/         Served frontend, generated by scripts/build_public.js (not in git)
data/           Runtime & city geometry/stop files (cities/mataro/), poller caches (e.g. sagales/static.json), generated reports/
src/data/       Published timetables (mataro_schedules*.json, gencat_casas.json, fares.json, holidays.json, certs/)
scripts/        Frontend build, AI codebase index, timetable scrapers, GTFS importers, SQLite backup/verify, docs check
test/           Node tests on data, scripts, styles and docs
flake.nix       Nix dev shell (Go 1.26, Node 22, Python 3, arribo-* helpers) + .envrc for nix-direnv
docs/           Architecture history, Catalonia integration research & implementation plans
.github/        GitHub Actions CI workflow (workflows/ci.yml)
.forgejo/       Forgejo Actions CI/CD workflow (workflows/deploy.yaml)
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

---

## License

Copyright (C) 2026 David Cepero. Licensed under the [Arribo! Noncommercial License 1.0](LICENSE); see also [NOTICE](NOTICE). This applies to the whole project, including every earlier version in this repository's history.

Arribo! is **source-available, not open source**. In short:

- **Free** for individuals' personal and hobby projects, for education, and for non-commercial research. You may use, study, change and share it.
- **Credit required:** keep **"Based on Arribo! by David Cepero (https://arribo.cat)"** visible in the interface (for example on an About page) and keep the notices in the source.
- **Same license:** share copies and modified versions only under this license; modified versions offered to others must use a different name.
- **Needs a license from the author:** any commercial use, and any use by companies, governments, public bodies or transport operators (a 30-day evaluation is allowed). Contact: contacte@arribo.cat.
- **Becomes open source after 5 years:** each version is also available under the [GNU AGPL-3.0](https://www.gnu.org/licenses/agpl-3.0.html) five years after it was first published (the earliest versions on 2031-08-16), with the same credit and naming terms (LICENSE, section 9).

Timetables and other operator data, the CA certificates in `src/data/certs/`, and third-party libraries keep their own terms; see [NOTICE](NOTICE) and [docs/DATA_SOURCES.md](docs/DATA_SOURCES.md). Contributions are accepted under section 7 of the license.
