# Arribo server in Go

`app/` is the Arribo server: one static Go binary, ported from the former Node
backend (`server.js` and `src/`, removed on 2026-11-13 once the port had run in
production). The history database has had its own compact format since v10; see
*Storage*.

The table below maps the old modules to their Go files (each Go file's header
names the module it came from), for reading the git history before the removal.

## Layout

| Node | Go |
| --- | --- |
| `server.js` (Express app, routes, SSE) | `server.go` (routes), `server_*.go` (what answers them, the fleet stream, start and shutdown, lock-free probe snapshots), `express.go` and `sendfile.go` (Express / compression / send behaviour), `qs.go` (query parser) |
| `src/core/WorkerBridge.js`, `src/worker.js` (forked process) | `bridge.go`, `worker.go`, `worker_shutdown.go` (bounded worker persistence shutdown): the worker is a second *world* in the same process |
| `src/mataroTracker.js`, `mataroSiriClient.js`, `flightRecorder.js` | `tracker*.go`, `siri.go`, `flightrecorder.go` |
| `src/historyDb.js` | `historydb*.go` , `internal/sqlitec/` (the driver: SQLite's C library via mattn/go-sqlite3, rows fetched in batches) |
| schedules, calendar, geo, planner | `schedules.go`, `schedlogic.go`, `calendar.go`, `geo.go`, `planner.go`, `walkgeo.go` |

New since the port, with no Node counterpart: the pages of lines, stops and towns
(`page*.go`, `linepage.go`, `stoppage.go`, `stopday.go`, `stopboard.go`, `townpage.go`,
`towns.go`; see OPERATIONS.md, *Pages for lines, stops and towns*), and what the boards add
(`laterdepartures.go`, `closedstops.go`, `guessedtimes.go`). The pages build plain HTML
with a `strings.Builder` and Go's own HTML escaping; only their JSON uses `Obj`.

Each Node process is a `World` with one lock that stands for the event loop:
code runs holding it, `await` releases it around real I/O, and `spawn` (an
async call) runs the callee until its first await and hands the lock straight
back to the caller, so ordering matches Node (synchronous code first, then
callbacks). Values that cross between the two worlds are deep-cloned, as IPC
serialisation does. `Obj` (`jsobj.go`) is an insertion-ordered JS object;
`JSON.stringify` key order and number formatting are reproduced exactly.

## Storage

SQLite is the C library, through `mattn/go-sqlite3` and the small driver in
`internal/sqlitec/`: it reads rows in batches (one call into C for many rows)
and sets the pragmas of each connection. Building needs a C compiler;
`build.sh` holds the flags of the static binary.

`transit_history.db` (format 10, `PRAGMA user_version`) keeps stop visits and
delay samples in two tables of small integers, `visits` and `delays`, with each
repeated text once in a lookup table (`historydb_schema.go`). `stop_visits` and
`delay_logs` are views with the old columns and triggers for writing, so tools
and rare queries keep working. Queries that read many rows go to the two
tables through `historydb_rows.go`: filter, group and count in SQL and let few
rows reach Go. An old file is refused at start; `arribo migrate` converts it
(*Converting the history database* in [OPERATIONS.md](../OPERATIONS.md)).

## Request path

- **Compression** (`compress.go`): files the build compressed are sent as they
  are; an answer seen twice is kept compressed; the rest goes through a few
  compressors that stay allocated.
- **Catalogue search** (`catalogsearch.go`): one index of every operator's
  lines and stops, rebuilt when a feed changes and read without the `World`
  lock. The rail planner and the nearby stops use it too.
- **Planner inside Mataró** (`planner_candidates.go`, `planner_times.go`,
  `planner_rank.go`, `planner_stops.go`, `planner_stays.go` for a bus that turns
  round at its last stop with its passengers on it): typed values from candidate to ranking;
  the `Obj` of the answer is only built for the journeys that are returned.
- **Planner for everywhere else** (`journey*.go`), in the worker:
  - `journeynet.go` packs a timetable: stops, patterns of stops, and for each trip its
    start and a shared list of offsets. A day is lanes of trips that do not overtake
    each other; six days per operator are kept.
  - `journeylinks.go` joins the operators: one number per stop, and the walks between
    stops up to 400 m. A new file replaces its operator's part only.
  - `journeybound.go` works out from the destination back the least time from every stop,
    without waiting; `journeysearch.go` (RAPTOR: one round per ride) leaves out at once
    what cannot arrive in time. It keeps, at each stop, every way that no other beats in
    time, walking and certainty.
  - `journeylate.go` works out from the timetable, also backwards, the latest one can be at
    a stop and still arrive in time. A search that would go on from many stops does so
    first, and `journeyarrive.go` (arrive by a time) reads from it when to leave.
  - `journeyrules.go`: lines two operators publish, one-way stops, closures, notices,
    booked trains, and the live delays and cancellations.
  - `journeyplan.go` asks for one ride, then two, three and five: each answer limits how
    far the next step looks. Where one or two rides are enough, more than three are only
    looked for to arrive sooner, not to walk less, unless the visitor asks for the least
    walking. Then it chooses what to show and writes it.
  - `journeypath.go` finds the way each ride shown takes on the map: the line's path in
    the catalogue, else the path of its own trip, else stop by stop.
  - `journeycity.go` puts Mataró's own buses in.
  - `gtfschanges.go` imports what a file says of changing, `journeychange.go` gives the time each
    change takes, and `journeywalks.go` the walks that go round a river or a railway.
  - `journeynext.go` (and `journeycityaround.go` inside Mataró): the next trip by the same lines,
    the last of the day, and what to take when a late ride misses the change.
  - In the server: `planwalks.go` routes the first and last walk and searches again when they are not
    as long as thought; `planlive.go` says how a trip under way goes.

## Catalonia & Platform Extensions

To add an operator, follow [docs/ADD_AN_OPERATOR.md](../docs/ADD_AN_OPERATOR.md).

Modules added after the Mataró port (all in `app/`):

- **Agencies and GTFS timetables:** `agency.go` (agency registry, line
  resolution and duplicate suppression across operators), `gtfsimport.go`,
  `gtfsrefresh.go` and `gtfscutovers.go` (static GTFS imported into per-agency
  SQLite timetables, refreshed daily, with scheduled network-cutover warnings).
- **GTFS-RT and rail:** `gtfsrt.go` (GTFS-RT model), `gtfsrtpoll.go`
  (Rodalies, FGC and AMB pollers), `gtfsrtld.go` (Renfe long-distance regional
  feeds), `renfemap.go` / `renfefleet.go` (unofficial Renfe visor enrichment
  behind `ARRIBO_RENFE_MAP=1` and static rolling-stock facts), `fgcgeotren.go`
  / `fgcmeta.go` (FGC series and occupancy, ridership and PRM accessibility),
  plus the rail timetable, line, station, departure and history helpers
  (`rail*.go`).
- **Metropolitan and regional bus pollers:** `amb.go` / `ambvehicles.go` (AMB
  Bus Metropolità GTFS-RT and optional AMB app GPS for Maresme/Casas lines),
  `moventis*.go` (`moventis.go` Maresme/Casas predictions and metrics,
  `moventisestimate.go`, `moventisgencat.go`, `moventisline.go`,
  `moventisalerts.go`, `moventisdelays.go`, `moventissched.go`,
  `moventisparse.go`, `moventisstatic.go`, `moventisondemand.go`, `moventisupstream.go`,
  `moventisnap.go` / `moventisnaplive.go` / `moventisnapbuses.go` NAP networks, `moventisvalles.go`
  Vallès Occidental Sarbus and Lleida interurban), `sagales.go` (GPS and
  predictions with the atomic `DATA_DIR/sagales/static.json` route cache),
  `tmb.go` (Metro/Bus iTransit and GTFS), `tram.go` (OAuth GTFS-RT),
  `girona.go` (TMG Girona), `reus.go` (Reus Transport), `tarragona.go` (EMT
  Tarragona), `lleida.go` (Autobusos de Lleida), `gencatbus.go`
  (Catalonia-wide interurban GTFS), and `cataloniaurban.go` (TUS Sabadell,
  TMESA Terrassa, Rubíbus and ATM urban networks). The last two hold the lines of
  about 130 companies: `operatornames.go` (`lineCompany`) names the one to show.
- What a line is called on screen: `linelabels.go` and its reviewed table `linelabels.tsv`, applied when a
  catalogue is published. `rtRoute.Code` is the key (links, favourites, history) and never changes,
  `displayCode()` is what people see (`Bus` when the line has no code in public), `sourceCode()` is what two
  sources are matched on, `searchCode()` what the search finds.
- **Planner and platform services:** `fares.go` (ATM GTFS-Fares v2 and the
  override fare table `src/data/fares.json`) and `mcp.go` and `mcptrip.go` (read-only
  Streamable HTTP MCP endpoint `/mcp`, also for planning trips, enabled with `ARRIBO_MCP=1` or
  `ARRIBO_MCP_TOKEN`).

## Build and run

There is no Go toolchain on the Windows machine; build in a container:

```bash
docker run --rm -v "$PWD/app":/src -w /src golang:1.26-alpine sh -c 'apk add --no-cache gcc musl-dev && sh build.sh arribo'
```

The `Dockerfile` builds the image: its `assets` stage builds the frontend with
`scripts/build_public.js` (see [web/README.md](../web/README.md)), which bundles the
stylesheet entrypoints `base.css`, `index.css`, `dades.css`, `plan.css`, `facts.css` and `line-facts.css`; the `build`
stage compiles the Go binary; the `scratch` runtime copies the built `public/`,
`src/data/` and the
binary. The same environment
variables apply (`PORT`, `TZ`, `DATA_DIR`, `DB_PATH`, `REPORTS_DIR`,
`TRUSTED_PROXIES`, `SNAPSHOT_RETENTION_HOURS`, `VEHICLE_SNAPSHOT_INTERVAL_MS`,
`DELAY_RETENTION_DAYS`, `ORS_BASE_URL`, `ORS_API_KEY`, ...). New ones:

- `ARRIBO_ROOT`: the directory holding `public/`, `src/data/` and `data/`
  (default: the binary's directory).
- `GOGC=50`, `GOMEMLIMIT=384MiB` (set in compose): a tighter collector than
  Go's default, which would let the heap grow to twice the live data. See
  *Memory*.
- `ARRIBO_PPROF=127.0.0.1:6060`: optional pprof listener on its own mux, for
  diagnosis only.
- `ARRIBO_FAKE_EPOCH_MS`, `ARRIBO_FAKE_RATE`: a fake clock, for tests.

Subcommands: `arribo` (the server), `arribo healthcheck` (the container probe:
exit 0 when `/api/health` answers 200),
`arribo gtfs-import <agency_id> <gtfs.zip> <out.db> [--bbox minLat,maxLat,minLon,maxLon]`
(import static GTFS into a per-agency SQLite timetable; `gtfsimport.go`), and
`arribo gtfsrt-dump <file.pb | http(s)://url> [--json]` (decode and inspect a
GTFS-RT protobuf feed; `gtfsrt.go`).
Any other word is an error (exit 2) and never the server: a mistyped command beside
the live container must not poll the operators a second time.

## Memory

Measured side by side with the Node image (same database snapshot, same
requests; container memory as `docker stats` reports it):

| | Go | Node (server + worker) |
| --- | --- | --- |
| idle after start | ~55 MiB | ~60 MiB |
| peak during the full request run | 173–196 MiB | 256–281 MiB |
| after the run, every cache full | ~105–120 MiB | ~95–100 MiB |

What keeps it there:

- `GOGC=50`: collect when the heap is 1.5× the live data instead of 2×;
  `GOMEMLIMIT=384MiB` as a soft ceiling inside the 600 MiB Compose limit
  (raised from 128 MiB / 400 MiB after Catalonia-wide feeds and a ~635 MB
  history DB pushed live anon RSS to ~192 MiB + ~132 MiB page cache).
- `memtrim.go`: every 30 s, what was only useful for a while is dropped (expired
  answers, idle compressors), and freed heap or garbage over 8 MiB goes back to
  the kernel instead of staying resident after a burst.
- `responsecaches.go`: finished reports are kept while they may still be served
  and no longer, up to 8 MB per cache. One answer can be megabytes, and there is
  one per value of a parameter such as `hours`.
- Sorting files of SQLite go to `DATA_DIR` (`sortfiles.go`): `/tmp` is memory in
  the container.
- Each timetable database keeps at most 1 MB of pages (`rttimetable.go`): the
  kernel caches the same file, and 2 MB each took 15-35 MB more with the 19
  open. 512 KB saved some 8 MB more, but one planner search in the list of 290
  took 7 ms longer: it reads the same pages again and again.
- Parsed JSON is compact (`jsonparse.go`): interned keys and short strings,
  one shared box for small integers, arrays and objects at their exact size.
  Worker results and the datasets are kept in this form.
- Leg polylines in cached plans point into the route's coordinates
  (`routeSlice`) instead of copying them.

Most of the remaining heap is the same bounded caches Node keeps (stop
boards, planner candidates, incident and GPS-gap results).

## Parity testing

Before the Node code was removed, the port was checked against it in two
layers. Neither harness is in the repository any more (they needed the Node
code); they are in the git history before 2026-11-13:

1. **Functions** (`difftest/gen.js` + `arribo difftest`): the JS functions run
   on random inputs and the Go ports replay every case byte for byte (timetable,
   calendar, geo, delay and incident logic: about 45 000 cases).
2. **HTTP**: Node (production image, repository code) and Go run side by side on
   an internal Docker network with no internet, provider hosts pointed at
   127.0.0.1, the same frozen clock and the same copy of the real database. A
   client sends about 1 700 requests to both (every route, query arrays and
   objects, bad escapes, methods, CORS, conditional and range requests, every
   `Accept-Encoding`, SSE, the rate limiter) and compares status, headers and
   decompressed body.

Known differences, all at the transport level:

- A request target that is not a valid URI (for example a bad `%` escape in the
  path) is rejected by Go's HTTP parser with a plain-text `400 Bad Request`;
  Express answered a JSON 400.
- The 204 answer to a CORS preflight has no `Content-Length: 0` header.
- Compressed bytes differ (same encodings, same decompressed content), and
  Node's `Connection: keep-alive` / `Keep-Alive` headers are absent.
- Log lines are the same events, not always the same text.

Deliberate changes made after the Node code was removed:

- `/api/analytics/incidents` serves a cached result up to 10 minutes old at
  once, with `X-Cache: STALE`, while one background query per cache key
  replaces it (under 60 s it is still `HIT`; older than 10 minutes it is
  computed on the spot, `MISS`). The analysis covers past hours or days and
  takes about 2 s for a 7-day view, which with the 60 s cache nearly every
  visit used to wait for. Responses are otherwise unchanged.
- `/api/analytics/report/monthly` is cached per month the same way: `HIT`
  under 5 minutes, `STALE` (served at once, one background refresh) under
  30 minutes, `MISS` beyond. It reads a whole month of visits, about 2.4 s
  on the VPS, and was computed on every request. A report carrying an
  `error` is not cached. Responses are otherwise unchanged.
- Static files from `public/` are compressed like API responses (gzip or br by
  `Accept-Encoding`, compressible types of 1 KiB or more, with
  `Vary: Accept-Encoding`). Express served them uncompressed. Range (206), HEAD
  and 304 answers are unchanged.
- An SSE client keeps at most 4 waiting frames; when it falls behind, the
  backlog is replaced by the newest frame (fleet frames are full snapshots).
  Each frame write has a 30 s deadline, after which the client is dropped.
