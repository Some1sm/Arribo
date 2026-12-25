# CLAUDE.md

This file provides guidance to AI coding agents (Claude Code, Antigravity/Gemini via `GEMINI.md` symlink, etc.) when working with code in this repository.

## Project

Arribo! is a real-time transit platform for **Catalonia** — originating from **Mataró Bus Urbà L1–L8** (8 lines, 155 stops) and expanded across regional rail, metro, tram, and metropolitan/interurban bus networks: live map/arrivals, multimodal journey planner, and historical punctuality "Observatori". The server is one static **Go** binary (`app/`, Go 1.26, SQLite's C library via mattn/go-sqlite3, linked statically by `app/build.sh`); the frontend is TypeScript + Solid 2 + Vite in `web/`, which `scripts/build_public.js` builds into the served `public/` folder (generated, not in git). Node is only used for that build, the tests (`test/`, `web/test/`) and maintenance scripts.

The Go server was ported from a Node/Express backend (removed 2026-11-13) and kept its HTTP contract byte for byte: JSON key order, number formatting, headers and error texts. [app/README.md](app/README.md) explains how (the `Obj` ordered object, the `World` lock standing in for the event loop) and lists transport-level differences.

**License:** custom source-available "Arribo! Noncommercial License 1.0" (`LicenseRef-Arribo-Noncommercial-1.0`), copyright David Cepero, who alone sells commercial and public-sector licenses ([LICENSE](LICENSE), [NOTICE](NOTICE)). Keep the About-page credit and `NOTICE`; never copy in third-party code whose license would conflict with it or stop commercial relicensing (e.g. GPL/AGPL code), and keep operator data listed as third-party in `NOTICE`.

**Read [AGENTS.md](AGENTS.md) first** — authoritative contract for ownership, invariants, and validation (`~49 KB`, may truncate at 24 KB; read from line ~250 on demand). [README.md](README.md) and [OPERATIONS.md](OPERATIONS.md) are current; [docs/TRACKING.md](docs/TRACKING.md) says how each provider and line is tracked (generated: `node scripts/tracking_inventory.js`; describe a new provider in its `PROVIDERS`) and [docs/DATA_SOURCES.md](docs/DATA_SOURCES.md) where the data comes from; [docs/history/ARCHITECTURE.md](docs/history/ARCHITECTURE.md) is historical (former Node code). Verify against source.

## Agent orchestration

- **Do not spawn Gemini subagents** — perform implementation and edits directly in the current thread.
- **For reading or auditing large amounts of files**, run `npm run index` (`arribo-index --search <q>` / `--area <name>`) first to get exact `file:line` pointers, or delegate to local **Qwen** via OpenCode (`local-qwen/qwen4-35b-a3b`) to save tokens.

## Commands

There is no Go toolchain on the Windows machine; build and vet in a container (on the VPS, under `/var/tmp`):

```bash
docker run --rm -v "$PWD/app":/src -w /src golang:1.26-alpine sh -c 'apk add --no-cache gcc musl-dev && go vet -tags sqlite_stat4 ./... && sh build.sh arribo'
docker compose up -d --build      # full stack (requires CLOUDFLARE_TUNNEL_TOKEN in .env; cloudflared waits for arribo service_healthy, ./data mounted)
CLOUDFLARE_TUNNEL_TOKEN=local docker compose up -d --build arribo   # app only when no tunnel token is configured
```

Production does not use this: a push to `main` deploys (see *Deploying*).

Node side (browser code, scripts):

```bash
npm ci                  # root tools (ESLint)
npm run test:syntax     # vm.Script parse of every .js in the repo
npm run lint            # ESLint for scripts/ and test/ (--max-warnings 0 fails on warnings)
npm test                # auto-discovers test/*.js, one process per suite, isolated temp storage
npm run test:list       # show which suites run
npm run index           # low-context AI codebase index (--summary, --area, --search, --sizes, --write)
node scripts/docs_check.js   # validates links, paths, scripts, routes and settings in the guides
npm run build           # scripts/build_public.js: web/ into public/ (needs npm ci in web/)
(cd web && npm ci && npm run typecheck && npm run lint && npm test)   # npm run dev proxies /api to :3000
```

**Operational / data scripts**

```bash
node scripts/scrape_avanza_schedules.js                    # refresh src/data/mataro_schedules.json from the Avanza portal
node scripts/scrape_maresme_timetables.js [--diff]         # refresh / check src/data/mataro_schedules.seasons.json
node scripts/lib/dataJson.js <file.json>...                 # rewrite a data file in the compact data-file format (see OPERATIONS.md)
node scripts/history_backup.js backup <src.db> <dest.db>   # also: verify | restore (restore writes a NEW file, never live storage)
```

**Environment notes:**
- **Linux / NixOS workstation:** [flake.nix](flake.nix) + [.envrc](.envrc) (`nix-direnv`) provide Go 1.26, Node 22, Python 3, and helper commands (`arribo-bootstrap`, `arribo-dev`, `arribo-lint`, `arribo-test-js`, `arribo-test-go`, `arribo-check`, `arribo-index`, `arribo-sizes`). Outside the Nix shell, run Go in `golang:1.26-alpine` (`-v "$PWD":/repo -w /repo/app`) and Node in `node:22-alpine` (`-v "$PWD":/work -w /work`). Ignore Windows-only workarounds.
- **Windows machine:** installs Node under `G:\Programas\nodejs`, not `C:\Program Files\nodejs`. If `npm` ever falls off PATH in the Git Bash tool, run it as `node /g/Programas/nodejs/node_modules/npm/bin/npm-cli.js <script>` with a process-local `PATH` that includes `/g/Programas/nodejs`, or use PowerShell.

## Architecture

### Two worlds, strict ownership

```
Browser (TypeScript + Solid, Leaflet)
      │  /api/* (GET/HEAD only, read-only guard + rate limit)
Server world  ── app/server.go (routes) + server_*.go (what answers them), express.go, sendfile.go, qs.go
      │  • serves the built public/, owns in-memory fleet + report caches
      │  • flight recorder = server-side MEMORY replica only
      │  WorkerBridge (app/bridge.go): start, heartbeat, watchdog, restart
      │  DB_REQUEST / DB_RESPONSE  +  REPORT / INGEST_* messages (JSON round trip)
      ▼
Worker world  ── app/worker.go + app/worker_shutdown.go + app/ingestion.go
        • SIRI polling (vehicles 20s, notices 5min, reports 30min)
        • THE ONLY side that opens SQLite (app/historydb*.go, WAL mode)
        • notices, analytics reports, delay logs, vehicle snapshots
```

Both worlds live in one process. Each has its own lock (`World` in `app/tracker.go`): code runs holding it, `await` releases it around real I/O, and `spawn` runs a callee until its first await before handing the lock back, which keeps the ordering the Node event loop had.

Consequences that are easy to get wrong:
- **The server world must never open SQLite.** All history access goes through `historyQuery(op, args, timeout)` on the bridge and is answered by the worker. The HTTP side must never block on SQLite.
- Values crossing between the worlds get JSON semantics (`passJSON`), as IPC serialisation did; do not share mutable objects across them. `passJSON` uses `jsonClone` (app/jsmap.go), which builds the same value `parseJSON(toJSON(v))` would without writing the text, so a big report is not held three times at once. A new value type that `writeJSON` knows must get a matching case in `jsonClone` (otherwise it falls back to the slower text round trip).
- `transit_history.db` has format 10: `visits` and `delays` hold integers, `stop_visits` and `delay_logs` are views over them. Queries that read many rows use the builders in `app/historydb_rows.go`; the server refuses an older file (`arribo migrate`, OPERATIONS.md).
- `HistoryDB.all` builds one object per row. For a query that can return thousands of rows only to reduce them (the incident clustering reads up to 30 000), use `HistoryDB.each` and keep a small struct per row (see `incRow` in app/historydb_incidents.go); keep the SQL text unchanged so the row order stays the same.
- Backup/restore is a **separate local CLI**, deliberately not an HTTP endpoint.
- Geocoding and ORS walking are request-time clients on the server side; they do not touch DB or ingestion ownership.
- The flight recorder holds a replica of worker state in memory; persistence only happens worker-side.

### Module layering (reuse, don't reimplement)

- `timeengine.go`, `calendar.go` — all date math. **Europe/Madrid only** (embedded tz database); never host-local time. Service dates cross midnight and DST; a nonexistent spring time is rejected and a repeated autumn time resolves to the earlier occurrence.
- `planner.go` — trips inside Mataró: candidate generation (direct + one transfer) and the journey timeline: walks, catchable departures, absolute times, ranking, dedupe.
- `journey*.go` — every other trip: one RAPTOR search over the packed timetables of all operators, up to four changes (`app/README.md`). After changing it run `scripts/planner_check.js` and `scripts/planner_towns.js` (`docs/PLANNER_CHECK.md`).
- `schedules.go` (timetables, fleet registry), `schedlogic.go` (trip matching, delay engine, service hours), `synth.go` (schedule synthesis).
- `geo.go` (geometry, GPS gap detection) + `gapgeometry.go` (gaps on the map) + `walkgeo.go` (ORS foot-walking or labeled approximate fallback — **never substitute driving routes**; street geocoder).
- `agency.go`, `tracker*.go`, `registry.go` (`TrackerRegistry` registers Mataró only), plus Catalonia pollers/modules: `gtfsrtpoll.go`, `amb.go`, `ambvehicles.go`, `moventis*.go`, `lleida.go`, `sagales.go`, `tmb.go`, `tram.go`, `girona.go`, `reus.go`, `rubibus.go`, `hife.go`, `figueres.go`, `monbus.go`, `tmobilitat.go` (with `tripruns.go`, which places a bus by its trip and predicted times), `tarragona.go`, `gencatbus.go`, `cataloniaurban.go`, `fares.go`, `mcp.go`.
- `httpguard.go` — security headers, API rate limiter, trusted proxies, bounded bodies, the per-host TLS chain repair; `upstreambackoff.go`, `websource.go`, `webpollers.go` — how operators are asked; `busfeeds.go` — the one table of who follows the buses of which line (a new operator: [docs/ADD_AN_OPERATOR.md](docs/ADD_AN_OPERATOR.md)); `anomalies.go`, `incidentrun.go` — phantom-stretch and incident logic.
- `jsobj.go`, `jsonparse.go`, `jsmap.go`, `jscase.go`, `mathjs.go` — JavaScript value semantics (ordered objects, `JSON.stringify` formatting, case mapping). Build responses with these, not Go maps or `encoding/json`, or key order and number formatting change.

`server.go` is the route table, with compatibility aliases (`/api/mataro/*`, `/api/plan` vs `/api/mataro/plan`, `/sobre`, `/fonts`, `/com-anar-hi`, `/rutes`, `/itinerari`, `/observatori`) and `/mcp` (`mcp.go`). Inspect it rather than assuming a contract has been retired.

### Coordinates: two orders, both load-bearing

- Internal / Leaflet geometry: **[lat, lon]**
- GeoJSON / OpenRouteService: **[lon, lat]**

Conversions exist at the boundaries (`walkgeo.go`, `geo.go`). Preserve zero coordinates (`||`-style fallbacks silently break Equator/Prime Meridian) and keep the `lat`/`lon` plus `latitude`/`longitude` vehicle field compatibility aliases.

### Telemetry honesty

The platform distinguishes three things and must not conflate them: **fresh GPS**, **extrapolated** positions from previously observed vehicles, and **theoretical** timetable-only vehicles. `EST_` prefixes and `isGhostVehicle` / `isTheoretical` flags mark synthetic vehicles and are excluded from the flight recorder. Freshness is **subsystem-specific** (SIRI client, tracker, recorder each have their own windows) — there is no single 90-second cutoff, and an `estimated` marker is not proof of observed GPS. Missing cumulative timetable offsets are not zero; heuristic times must be labeled.

### Frontend

[web/README.md](web/README.md) is the guide: six pages, the last one (`facts`) for the stops and towns that the server writes (`web/*.html`, code in `web/src/pages/`), maps in `web/src/map/`, shared code in `web/src/shared/` (strings in `shared/i18n/dict/`, namespaces `common`, `main`, `dades`, `plan`, `static`), styles in `web/src/styles/` behind `base.css`, `index.css`, `dades.css`, `plan.css`, `facts.css` and `line-facts.css`, the pre-paint script in `web/src/boot/` and the service worker in `web/src/sw/`. `public/` is build output: never edit it; file names are hashed, so there is nothing to version by hand. Dynamic arrivals, fleet, and planner responses stay out of offline caches; catalog and stop search may cache (32 entries, 24h TTL).

Rules: no `fetch` outside `shared/api`, no Leaflet outside `web/src/map/`, no inline or third-party scripts (CSP), never `x()!` inside `<Show>` (use `held()`), no source file over 500 lines. Solid 2 is not Solid 1: read `web/node_modules/solid-js/skills/`. Keep the Leaflet canvas renderer, bounded caches, visibility deep sleep and stale-answer guards. [UI_GUIDE.md](UI_GUIDE.md) defines tokens (`--c10-primary`, `--bg-surface*`, `--btn-*`), `150 ms` `cubic-bezier(0.2, 0, 0, 1)`, and button hierarchy.

### Data files

Timetables (`src/data/mataro_schedules*.json`), routes and stops (`data/cities/mataro/`) are checked in, not fetched at run time: the Observatori measures punctuality against them, and the worker's nightly drift check against maresme.net (`schedule.drift` on `/api/health`) says when they need a refresh. They are written by `scripts/lib/dataJson.js` (one trip or stop per line; never `JSON.stringify(v, null, 2)`, which made them ~85 000 lines), and the seasons file stores each day type once: `restoreSeasonDayAliases` in `app/schedules.go` rebuilds the `Feiners` / `Dissabtes` / `Diumenges i Festius` / `festius` copies at load. `test/data_files_format_test.js` guards both. Details in OPERATIONS.md, *Data file format*.

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `PORT` | `3000` | |
| `DATA_DIR` | `./data` | Base directory for SQLite history (`transit_history.db`), GTFS timetables (`gtfs/` unless `ARRIBO_GTFS_DIR` is set), poller caches (`moventis/`, `sagales/`, `girona/`), `bus_gaps.json`, `live_delays.json` with `live_delays/`, `live_speeds.json`, `usual_delays.json`, `arrival_errors.json`, `delay_matching.json`, and `fgc_ridership.json` |
| `REPORTS_DIR` | `./data/reports` | Independent of `DATA_DIR` |
| `DB_PATH` | `transit_history.db` under `DATA_DIR` | |
| `ORS_BASE_URL` / `ORS_API_KEY` | unset | Walking is **disabled** without these; there is no silent public-provider default |
| `TRUSTED_PROXIES` | `172.16.0.0/12,192.168.0.0/16` in compose | Feeds the trusted-proxy check; empty, all visitors through the tunnel share one request limit |
| `ARRIBO_SITE_URL` | `https://arribo.cat` | Public address in the sitemap, canonical links and previews (`pagehtml.go`) |
| `MATARO_SIRI_ACCOUNT_ID` / `MATARO_SIRI_ACCOUNT_KEY` | built-in Avanza defaults | Override the SIRI account; public well-known values, not secrets |
| `ARRIBO_ROOT` | the binary's directory | Holds `public/` (built), `src/data/` and `data/` |
| `GOGC` / `GOMEMLIMIT` | `50` / `384MiB` in compose | See *Memory* in [app/README.md](app/README.md) |
| `ARRIBO_MOVENTIS` / `_MARESME` / `_ALL` / `_VALLES` | `1` in compose | Moventis stop-prediction pollers (`moventis.go`, ≥11s crawl-delay + backoff, `/api/moventis`), NAP feeds (`moventisnap*.go`), Vallès Sarbus + Lleida `120/121/122/401` (`moventisvalles.go`) |
| `ARRIBO_MOVENTIS_SAMPLE` | unset (`1` on the preview) | With `ARRIBO_MOVENTIS` off: Moventis lines from saved files, marked as not live, no request to moventis.es (`moventissample.go`) |
| `ARRIBO_MOVENTIS_LINES` | unset | Optional comma-separated Moventis line IDs overriding the default Mataró/Maresme list (`moventis.go`) |
| `ARRIBO_AMB` / `ARRIBO_AMB_VEHICLES` / `AMB_API_KEY` | `1` / `1` / unset | AMB GTFS-RT trip updates (`amb.go`, `noHistory`) & Maresme/Casas live GPS (`ambvehicles.go`, requires `AMB_API_KEY`) |
| `ARRIBO_TMOBILITAT` / `ARRIBO_HIFE` / `ARRIBO_FIGUERES` / `ARRIBO_MONBUS` | `1` in compose | TMB buses from T-mobilitat's open data (`tmobilitat.go`), Calafell GPS (`hife.go`), Figueres' live stop times (`figueres.go`), Monbus predictions (`monbus.go`) |
| `ARRIBO_TEISA` | `1` in compose | TEISA's own open data: timetables and notices of its 89 lines, listed instead of the Generalitat's copies (`teisa.go`) |
| `ARRIBO_LIO` / `ARRIBO_TMESA` / `ARRIBO_TUS` / `ARRIBO_MONBUS_GPS` / `ARRIBO_TEISA_LIVE` / `ARRIBO_TGO` / `ARRIBO_MASATS` / `ARRIBO_AUTOCORB` / `ARRIBO_MONTFERRI` / `ARRIBO_VALDARAN` / `ARRIBO_TARRAGONA_LIVE` / `ARRIBO_SOLER` / `ARRIBO_ALSA` | `1` in compose (`0` on dev) | Additional Catalonia live GPS & prediction feeds (`lio.go`, `tmesa.go`, `tus.go`, `monbusgps.go`, `teisalive.go`, `actiosae.go`, `locactio.go`, `valdaran.go`, `tarragonalive.go`, `soler.go`, `alsa.go`). `ARRIBO_LIO=1` and `ARRIBO_TARRAGONA_LIVE=1` need no key; all others stay inactive unless their matching host `.env` credentials are set (`TMESA_SIRI_ACCOUNT_*`, `TUS_AUTH`, `MONBUS_GPS_AUTH`, `MONBUS_LINES_URL`, `TEISA_LIVE_AUTH`, `TGO_*`, `MASATS_*`, `AUTOCORB_AUTH`, `MONTFERRI_AUTH`, `VALDARAN_RTI_*`, `SOLER_PIU_AUTH`, `ALSA_TOKEN_SECRET`). Off on `dev` to avoid double-polling from the same VPS IP. |
| `ARRIBO_MCP` / `ARRIBO_MCP_TOKEN` | `1` in compose / unset | Read-only Streamable HTTP MCP endpoint (`/mcp`, `mcp.go`); token requires `Authorization: Bearer` |

The binary does **not** load `.env` — set real environment variables (or Compose `.env`).

**Where credentials live (never commit secrets to git):**
- **VPS preview (`dev.arribo.cat`):** `/home/server/containers/apps-dave/arribo-dev/.env` (`0640`). Holds `ORS_*`, `NAP_API_KEY`, and the operator credentials for the `dev` feeds above. After editing `.env`, run `cd /home/server/containers/apps-dave/arribo-dev && docker compose up -d --force-recreate` so the container reloads them.
- **VPS production (`arribo.cat`):** `/home/server/containers/apps-dave/arribo/.env` (`0640`). Holds production keys (`CLOUDFLARE_TUNNEL_TOKEN`, `ORS_*`, `NAP_API_KEY`, `AMB_API_KEY`, `TMB_APP_*`, `TRAM_CLIENT_*`, `ARRIBO_MCP_TOKEN`, and any opt-in operator credentials).
- **Local workstation:** the operator access ledger is kept locally and excluded from git via `.git/info/exclude` (never stage or commit it). `.env.example` lists every supported variable name with blank values.
- **Docker Compose `.env` quoting rule:** always wrap credential values containing `#`, `$`, or `%` in single quotes (e.g. `KEY='value#1'`), otherwise Docker Compose strips `#…` as an inline comment or interpolates `$…`. Never log credentials, query keys, or include real values in tests.

`MATARO_SIRI_ACCOUNT_ID` / `MATARO_SIRI_ACCOUNT_KEY` override the SIRI account. They are unset by default, in which case the client falls back to the built-in Avanza well-known values (`Mataro` / `Mataro*WS`) — these are public client defaults shared by every consumer of the portal, not secrets. Unchanged deployments need no configuration.

## Health, logging, privacy

- `/api/health` = liveness (the container healthcheck runs `/app/arribo healthcheck`, which GETs it): returns HTTP 200 `"ok"` normally, or HTTP 503 `"unhealthy"` when `probeSnapshot.isWedged` detects a wedged worker, startup crash loop, or stale heartbeat. `/api/ready` = 503 during startup/shutdown, else 200 with `ready` or `degraded`; **probes read in-memory state and must never query providers or SQLite**. An empty overnight fleet alone is not degraded; fleet fetch age >60 s or unknown is.
- SSE (`/api/fleet/events`) is unbuffered, capped at 200 streams and 8 per client address (a refused browser falls back to polling); its clients and timers must be closed on shutdown.
- Never log or return endpoint queries, coordinates, or key values. Planner requests may carry home/workplace coordinates — do not log them. Transport errors are logged in Node's wording without URLs (`nodeErrMessage`, `describeChainFailure`).
- Never disable TLS verification (`InsecureSkipVerify`); the Avanza portal's incomplete chain is repaired with vendored CAs in `src/data/certs/` (see OPERATIONS.md).
- SIGINT/SIGTERM: mark not-ready → close SSE → drain HTTP ≤3 s → bounded worker shutdown with the remaining budget within the 12 s total deadline (`app/server.go`, `app/worker_shutdown.go`), under Compose's 15 s grace.
- Compose: 600 MB limit, 80 MB reservation, `GOGC=50`, `GOMEMLIMIT=384MiB`, uid 1000 with all capabilities dropped and no-new-privileges, `Europe/Madrid`, a `scratch` image (no shell).

## Delivery

Validate before reporting done — a run is not finished while a check is red:

```bash
# Go (in app/: golang:1.26-alpine with `apk add gcc musl-dev`; golang:1.26 for -race; GOFLAGS=-tags=sqlite_stat4 in both):
#   sh test.sh (gofmt, go vet and every test, split over 4 processes); sh test.sh --race; sh build.sh <output>
npm run test:syntax && npm run lint && npm test && node scripts/docs_check.js
(cd web && npm run typecheck && npm run lint && npm test) && node scripts/build_public.js
```

Go unit tests live alongside the server code in `app/*_test.go` and run in CI (`.github/workflows/ci.yml` on GitHub pull requests/`main` and `.forgejo/workflows/deploy.yaml` on Forgejo). For major Mataró server changes, also compare the old and new binary side by side (*Checking a server change* below).

`npm run lint` runs in CI under `set -e` with `--max-warnings 0`: both correctness errors and warnings (including `no-unused-vars`) exit non-zero and block deploys. `npm run test:syntax` remains a hard gate too.

When a test fails, **compare against HEAD before changing anything** and prefer fixing the fixture over relaxing the assertion. Use a local ORS stub, never personal coordinates.

Commit, push, deploy, or restore live data **only when explicitly asked** — and a push to `main` **is** a deploy. Report files changed, rationale, test results, and anything unverified.

### Checking a server change

Build the old and the new binary, run each against its own copy of the same database snapshot on an internal Docker network (no internet, provider hosts such as `sirimataro.avanzagrupo.com`, `mataro.avanzagrupo.com`, `photon.komoot.io`, `maresme.net` mapped to `127.0.0.1`), with a frozen clock (`ARRIBO_FAKE_EPOCH_MS=<ms>`, `ARRIBO_FAKE_RATE=0`) and the same `public/` mounted in both, then send the same requests to both and compare status, headers and body. The client used so far (about 1 700 requests over every route, written for the Node-vs-Go port) and a database snapshot live only on the VPS, under `/var/tmp/arribo-go/e2e/` (`client/`, `db/snap.db`, `start.sh` shows the container setup). `/var/tmp` is not backed up, so do not count on it staying. Mount `src/` read-only and give each server its own `data/` copy. On that replay a `/api/line/N` that looks slower on one side is ordering (the first call builds a ~0.3 s cache), not a regression: time it directly before believing it.

`/var/tmp/arribo-go/gocmp.sh` on the VPS does this image against image: it builds `arribo-arribo:next` from `/var/tmp/arribo-go/next`, runs it next to `arribo-arribo:latest` (or `OLD=`/`NEW=` images) on a copy of live data (`/var/tmp/arribo-prof/snap.db`), runs the client and prints `<n> requests, <m> mismatches`. It copies the data with `cp -a`: the report files' modification times decide which saved report is the latest, so a plain copy makes the two sides pick different ones. Send the sources with LF endings (`git -c core.autocrlf=false archive`); a Windows working tree has CRLF and makes every HTML page differ. For memory, `/var/tmp/arribo-prof/peak.sh` (`IMG=`, `NAME=`) samples the heap during each heavy report request and prints the cgroup peak; compare against the old image in the same run of the day, since the live data grows.

## Deploying

The repository is `Some1sm/arribo` on the self-hosted Forgejo (`origin`: `ssh://git@git.lan:8050/Some1sm/arribo.git`, private). **Always work with and push only to Forgejo (`origin`)** — the `github` remote (`git@github.com:Some1sm/Arribo.git`) is an automated mirror of Forgejo; never push to `github` or create issues/PRs there. From Windows push with `GIT_SSH_COMMAND=/c/Windows/System32/OpenSSH/ssh.exe` so the Windows ssh-agent supplies the key; "Permission denied (publickey)" means the agent does not hold it (the user runs `ssh-add`).

### Forgejo issues (via `ssh vps`)

Forgejo's SSH port (`8050`) serves Git only. To create, comment on, or close issues on `Some1sm/arribo` via `ssh vps` without a manual token, mint a scoped `write:issue` token inside the `forgejo` container and call its loopback API (`http://127.0.0.1:3000/api/v1/repos/Some1sm/arribo/issues`):

```bash
ssh -o BatchMode=yes -o ConnectTimeout=5 vps '
  set -euo pipefail
  TOK=$(docker exec -u git forgejo forgejo admin user generate-access-token \
    --username Some1sm --token-name "arribo-issue-$(date +%s)" --scopes write:issue --raw)
  docker exec -i forgejo curl -sS -X POST \
    -H "Authorization: token ${TOK}" -H "Content-Type: application/json" \
    --data-binary @- "http://127.0.0.1:3000/api/v1/repos/Some1sm/arribo/issues"
' <<< '{"title":"...","body":"..."}'
```

Issues can be closed automatically by referencing `Closes #N` / `Fixes #N` in commits pushed to `origin main`, or explicitly via `PATCH http://127.0.0.1:3000/api/v1/repos/Some1sm/arribo/issues/<N>` with `{"state":"closed"}`.

**Every push to `main` deploys to production** through [.forgejo/workflows/deploy.yaml](.forgejo/workflows/deploy.yaml) on the server's runner:

1. `go` (`app/test.sh`: gofmt must print nothing, `go vet`, every test once in 4 processes), `node` (`npm ci`, `test:syntax`, `lint`, `npm test`, `docs_check`, then `web/`: typecheck, lint, tests and `scripts/build_public.js`) run in parallel; `go-race` (`app/test.sh --race`, 3 processes) starts when `go` has passed, because the two together need more memory than the server has. A red check stops the deploy.
2. `deploy` tags the running image `arribo-arribo:previous`, then `vps-common/forgejo-actions/deploy-compose@v1.1` builds `arribo-arribo:latest` from the repository, copies `compose.yaml` and `data/cities/mataro/` into the stack folder and runs `docker compose up -d` (`CLOUDFLARE_TUNNEL_TOKEN` is required in `.env` for full-stack Compose startup; `arribo-cloudflared` waits for `arribo` to pass its healthcheck). It never pulls base images, never overwrites `.env`, and refuses to run if a project called `arribo` is running from another folder.
3. It waits up to 2 minutes for `arribo`'s healthcheck, then verifies `arribo-cloudflared` is `running` and stays stable (not restarting, unchanged restart count) across a short stabilization window; if either check fails, it prints container logs and fails the job (roll back by hand).

A re-run of an old job redeploys that old commit. `workflow_dispatch` redeploys `main` from the Actions tab. Job logs are in the repository's Actions tab, or on the host under `/home/server/containers/infra/services/forgejo/data/gitea/actions_log/Some1sm/arribo/<nn>/<task>.log.zst` (capital S: Forgejo keeps the owner's original spelling; read with `zstd -dc`). A run takes about 1½ minutes from push to healthy container.

**Every push to `dev` updates the preview** at `https://dev.arribo.cat` ([.forgejo/workflows/deploy-dev.yaml](.forgejo/workflows/deploy-dev.yaml), [deploy/dev/compose.yaml](deploy/dev/compose.yaml); container `arribo-dev`, own folder and data, fewer live feeds) and never touches production. See OPERATIONS.md, *The preview at dev.arribo.cat*.

**The live stack** is `/home/server/containers/apps-dave/arribo` on the VPS (`ssh vps`, Windows OpenSSH; compose project and container `arribo`, port 3000). It holds `compose.yaml`, `.env` (the ORS settings; the repository never overwrites it) and `data/`: `transit_history.db` (~635 MB, WAL), `reports/`, `cache/`, `snapshots/` and the city files. Nothing else belongs there: until 2026-11-13 this folder was a git checkout deployed by hand, and that checkout (`.git`, sources, the old `docker-compose.yml`) was moved to `/var/tmp/arribo-old-checkout-20261113` once the workflow had deployed. Touching files there by hand counts as deploying.

`./data` is mounted over the image's `/app/data`, so the repository's `data/cities/mataro/*.json` reach production only because the workflow syncs that folder. A new file elsewhere under `data/` needs adding to `sync_files`. Files deleted from the repository are not deleted on the server. The synced files end up owned by root (mode 644): the container only reads them, and `server` can still delete them because it owns the folder.

**Rolling back**, on the host in the stack folder: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d` (the next push replaces it again), or revert the commit and push. Kept by hand: `arribo-arribo:go-1dda103` (first Go deploy) and `arribo-arribo:node-100f254` (the last Node image; it needs the Node-era `docker-compose.yml` and `Dockerfile`, saved with a database copy in `/var/tmp/arribo-backup-20261113`, which may not survive). The deploy action prunes untagged images, so an image is only kept if it has a tag.

**After a deploy** check `docker ps` (`arribo` healthy, `arribo-cloudflared` running), `docker logs arribo` (no `error` / `panic`), `docker logs arribo-cloudflared` (tunnel connected without restart loops), and `/api/ready` (`ready`, fleet `fresh`). Memory with all Catalonia feeds enabled is ~192 MiB live anon RSS plus ~132 MiB page cache (inside `GOMEMLIMIT=384MiB` / 600 MiB Compose limit); see *Memory* in [app/README.md](app/README.md).

Base images: the Node pin (digest) is repeated in the Dockerfile and the workflow — change both together. `golang:1.26-alpine` and `docker:latest` float.
