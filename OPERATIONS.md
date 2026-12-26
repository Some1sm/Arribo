# Passenger features and operations

## Planner contract

`GET /api/plan` (alias `/api/mataro/plan`) takes `from` and `to` stop IDs or text.
Optional `fromLat/fromLon` and `toLat/toLon` must be paired finite coordinates within
latitude/longitude ranges. Endpoint queries can identify a home or workplace: do not log them.

| Parameter | Meaning |
| --- | --- |
| `preference` | `fastest` (default), `least_walking`, `direct_only` |
| `walkingSpeed` | Metres/minute, 30–120; default 80 |
| `maxWalkingDistance` | Total access + transfer + egress metres, 50–5000; default 2000 |
| `departureDate` / `date` | `YYYY-MM-DD`, Europe/Madrid |
| `departureTime` / `time` | `HH:MM`, Europe/Madrid |
| `arrivalTime`, `arrivalDate` | To be there by then, instead of a departure (both together: 400). Without a date, today |
| `without` | What not to take, comma-separated: `train`, `metro`, `tram`, `bus`, an operator's id (`fgc`), or a company of the shared files by its name (`empresa_plana`) |
| `stepFree` | `1`: without stairs (*Without stairs*, below) |
| `trip`, `tripAt` | The `id` of an itinerary and the `HH:MM` its first ride leaves: that trip comes too, marked `linked`, although others are better |

Without date/time the search leaves now. Missing date uses today; missing time uses
the current local clock. Invalid inputs return 400. Nonexistent spring-DST times are
rejected; repeated autumn times select the earlier occurrence. The horizon is 24 hours
from the requested instant; no feasible service returns no itineraries rather than a
missed connection.

A trip inside Mataró is `app/planner.go`'s, direct or with one change. Any other is
answered by one search over the timetables of all operators, Mataró's buses included
(`app/journeysearch.go`), with up to four changes. An endpoint is a station as typed
(accents, case and punctuation ignored) and the stops within 400 m of it, or a point and
every stop one can walk to. A change is at the same station or at a stop up to 400 m away
(*Changes*, below). Points less than 350 m apart get no route. Up to five sure routes
come back, none worse than another in everything: what arrives first, and always the one
with the fewest changes and the one with the least walking. Nobody is sent out earlier
than needed: every ride but the last is the latest that makes the change. An extra change
that wins less than two minutes is not offered, nor a route that takes over twice as long
as the quickest plus an hour.

Times are the operators' timetables, with the live delay only for vehicles the operator
reports running (`timingSource` `live`, else `timetable`), and without the trips it has
cancelled. TMB publishes the times of each bus line's main stops only: those in between are
worked out by distance and labelled `heuristic`. Legs carry `mode`, `agencyId`, `lineId` = the line's ref
(`renfe_rodalies:R1`) and `tripId`.

**Changes** (`app/journeychange.go`). The least time to change is what the operator's file says
(`transfers.txt`, `pathways.txt`), else 2 minutes between two
buses in the street or two trains of one platform, 3 in a station, 5 at Barcelona-Sants, and 7
more before a long-distance train. The walk comes on top of it, unless the file has counted it.
Only Renfe's file has transfers today, and none has pathways. They are in the imported databases
since import format 9: the first start after this change imports every timetable again.

**Walks.** To and from the ends of the trip the walking service gives the way along the streets
(`app/planwalks.go`, *Existing OpenRouteService endpoint* below): up to six walks over 150 m
for each answer, for 0.7 seconds at most, and the search is done again when one is a minute
longer or shorter than thought. Without it, and between two rides, a walk is the straight line
and a quarter more, marked `approximate`. `src/data/stop_walks.json` corrects the 7 000 pairs of
stops under 400 m apart with a river, a motorway or the railway in between (`app/journeywalks.go`;
*Stops that are not near on foot*).

**On the way.** `GET /api/plan/live?trip=[…]` says how a trip that the page has open goes, ride by
ride: the delay, whether it is cancelled, and whether each change still works (`app/planlive.go`).
It reads memory only, and logs nothing. The page asks it for the trip the visitor chose from the
moment one has to go out for it (a search would leave it out), until it arrives, and to say why a
trip is gone from a newer answer. A chosen trip that leaves later is looked at from an hour before.

**To arrive by a time** (`app/journeyarrive.go`) the search looks for the last moment one can leave,
up to 20 hours before and never in the past. What leaves last goes first, and nothing arrives late.
When nobody gets there in time the answer has the first trips after it and `tooLate: true`.

**Without stairs** (`app/stepfree.go`). Stops and vehicles known to have steps are left out, and so
are changes the operator's file says have stairs. Of the rest each leg says what is known:
`stepFree: { from, to, vehicle }`, each `yes`, `partly` or `unknown`. It comes from the operator's
timetable (`wheelchair_boarding`, `wheelchair_accessible`; today only Renfe fills them in) and, where
that is silent, from `src/data/stop_access.json` (*Stops without steps*, below). Most buses and bus
stops are `unknown`. A lift out of order is only known when the operator gives notice of it.

**A link opens the same trip** (`app/journeylinked.go`, `web/src/pages/plan/link.ts`): it has the day,
the hour and the trip, and the server looks for it by its lines, stops and hour (15 minutes more or
less), since trip numbers change with every timetable. When it no longer runs the page says so.

Mataró's own planner (`app/planner.go`) only knows its buses and when to leave: trips inside the city
with `arrivalTime`, `stepFree` or `without=bus` are looked for in all timetables too.

The timetables are held packed in memory: about 16 MB for 21 operators and 228 000 trips,
read in 0.8 s after a start. Every 5 seconds the server looks for a new file and packs it
before a visitor needs it. One that cannot be read is logged as `[Planner]` and tried again
each minute; the other operators go on answering.

Journeys to look into before going come apart, in `toCheck` (left out when empty, and
part of `itineraries` when there is nothing else): trains with a booked seat, and buses
only the Generalitat's timetable has, whose leg carries `unconfirmed: true`.

Stops within 200 m of a point count even when the catalog does not list them. A
change between two platforms more than 100 m apart is a walk. A route that another
one of the same answer equals or betters in departure, arrival, changes and walking
is not shown. A timetable that ended over 30 days ago is not planned with, and the
answer says it has expired. How this is checked: [docs/PLANNER_CHECK.md](docs/PLANNER_CHECK.md).

Boarding follows access walking plus 60 seconds, or previous alighting plus transfer
walking plus 120 seconds. Cumulative timetable offsets supply ride durations when
present; otherwise they are labeled heuristic. Live boards are considered only near
now (within 20 minutes); distant future searches use timetables. Walks are resolved
before final feasibility checks. Fastest ranks by arrival; least walking ranks by
walking distance then arrival; direct only excludes transfers.

Additive response fields:
- Itinerary `id`: stable line/direction/boarding/alighting identity for refresh.
- `requestedDepartureAt`, `arrivalAt`: UTC ISO instants. To arrive by a time, `requestedArrivalAt`
  is that time and `requestedDepartureAt` when to leave; the answer has `arriveBy`.
- `totalDurationMinutes` / `totalDurationMins`: wait-inclusive duration.
- `walkingMinutes`, `walkingDistanceMeters`, `rideMinutes`, `waitMinutes`,
  `initialWaitMinutes` and, for transfers, `transferWaitMinutes`.
- `timingSource`: `live`, `timetable` or `heuristic`.
- Legs include `boardAt`, `alightAt`, `waitMinutes`, `timingSource`; old departure
  clocks/countdowns/duration aliases remain. Rounded components can differ from totals.
- `connections`, one for each change: `walk` (or null), `minutes` / `seconds` there are,
  `needSeconds` it takes (the walk included), `atRisk` when the ride before is at least 2 minutes
  late and leaves less than 3 to spare, with `lateMinutes` and `next` (`lineCode`, `departAt`,
  `arrivalAt`), what to take when it is missed, also from another stop near: null when there is none,
  and left out when it was not looked for (trips inside Mataró, `/api/plan/live`). `transferWalk` is the first one's walk.
- `nextOne` and `lastOne` (`departAt`, `arrivalAt`): the next trip by the same lines and the last of
  the service day; `isLast` when it is this one.
- Legs with a live time say `delayMinutes` and, when it is not 0, `delaySeconds`.
- Walks include `distanceMeters`, `durationSeconds`, `[lat,lon]` `polyline`,
  `source` (`openrouteservice` or `approximate`) and `approximate` boolean.

## Fares

Every planner itinerary (bus and train) carries an additive `fare` object, or `fare: null` when the price is not known. It is always labelled "preu orientatiu" with the date the fares came into force. The table is [src/data/fares.json](src/data/fares.json) and the code is `app/fares.go`.

What is priced: Mataró Bus journeys (own single 1.70 €, which covers line changes within 75 minutes from the first boarding; own T-10 4.85 €, 0.485 €/trip; ATM 1-zone single 2.90 € and T-casual 1.30 €/trip as alternatives) and Rodalies/FGC journeys whose two stations are in `stations` and whose sector pair is in `sectorZones` (single ticket, one per leg, since it has no transfers; T-casual per trip inside the transfer window of 75 min for 1 zone, +15 min per extra zone, 3 h 30 for 7 zones). The full NAP 2059 ATM GTFS-Fares v2 import is in place: the 46×46 sector matrix (2,116 sector pairs), 379 Rodalies/FGC stop-to-sector mappings (208 folded station names), priority-1 `ROD_Z1`/`FGC_Z1` boundary overrides (multi-trip 1-zone only), and `STI_Barcelona` route membership live in [src/data/fares.json](src/data/fares.json), alongside the non-GTFS override layer (Mataró Bus own tickets, Aerobús, Airport Metro L9 Sud, and non-integrated exclusions such as Cremallera de Núria). Anything outside that data is `null`, and a missing pair is never guessed. Refresh it with `scripts/import_atm_fares.js` (see *Refreshing ATM GTFS-Fares v2* below).

Yearly update:

1. Fares change around 15 January (DOGC; the ATM board approves in mid-December). From late December look for the new ATM Àrea de Barcelona price list and the Mataró Bus fares at mataro.avanzagrupo.com/ca/tarifas-y-titulos.
2. The 50% discount on T-usual and T-jove depends on State and Generalitat co-funding, decided year by year (December and June). Recheck it every year. The single ticket, T-casual and own Mataró tickets are not discounted.
3. Edit `src/data/fares.json`: `validFrom` (the date the new prices apply), `checkedOn`, `sources`, the `atm` price lists (7 zones each), `mataroBus`. Then run `node scripts/lib/dataJson.js src/data/fares.json` and `npm test` (`test/fares_data_test.js` and `app/fares_test.go` pin the invariants and some prices: update those expectations to the new prices).
4. If a station or route is not yet covered, extend the NAP 2059 import (`scripts/import_atm_fares.js`) or the explicit override layer rather than editing pairs by hand; keep `test/fares_data_test.js` and `app/fares_test.go` green.

## Existing OpenRouteService endpoint

Walking routing is **disabled unless ORS_BASE_URL is configured**. In production environments
where ORS environment variables are unset, walking calculations fall back to straight-line
approximate distance (`source: 'approximate'`, `approximate: true`). There is no silent public
provider default. To enable actual street-network pedestrian routing, configure a self-hosted
OpenRouteService container (e.g. using the official `openrouteservice/openrouteservice` image) or
provide an ORS key, setting process environment variables or Compose `.env`:

```text
ORS_BASE_URL=https://your-existing-ors-host.example/ors
ORS_API_KEY=your-provider-issued-key
```

The binary does not load `.env` itself (Compose does, for `docker compose`). Include `/ors` only if required
by your deployment, and do not append `/v2`. The adapter POSTs to
`{base}/v2/directions/foot-walking/geojson` with an optional Authorization header.
GeoJSON uses [lon,lat], converted back for Leaflet. URLs and keys are server-only
configuration, never request parameters.

The public service of HeiGIT shut down `api.openrouteservice.org` on 24 November 2026: every
request got HTTP 410 and every walk was a straight line. The server takes that address as
the new one, `https://api.heigit.org/openrouteservice` (the same keys work); write the new one
in `.env` when you next touch it. When the service refuses, the log says so once
(`[Walks] The walking service answers HTTP …`), and once more when it works again.

The provider receives walking endpoints, which may be sensitive. Review hosting,
privacy policy and logging before enabling. Tests use a local stub, not personal
coordinates. Unconfigured service, timeout, invalid responses or exhausted budgets
produce explicitly approximate straight lines, not proof of pedestrian access, safe
crossings or step-free accessibility. Walking speed sets a minimum duration.

Limits: 2.5-second timeout, 256 KiB response, 256 cache entries, one-hour success TTL,
15-second failure TTL, three concurrent calls, twelve new calls per evaluation.

## Saved journeys, offline mode and updates

Up to 20 saved journeys and 10 recent searches use versioned browser localStorage.
Endpoints (including coordinates), labels, preferences and walking settings are
local to the device; live predictions are never stored. Repeating fetches current
results and defaults to leave-now unless date/time was explicitly saved. Rename,
remove and clear-all are available. Storage denial falls back to memory; clearing
site data removes saved entries. This is not encrypted or cross-device account storage.
Searches still send endpoints to the server and applicable configured location services.

After successful online installation the shell supports offline main/planner navigation
and planner aliases. Remote map tiles/libraries are not guaranteed offline. Catalog
and textual stop-search responses have a bounded cache (32 entries, 24-hour TTL).
Coordinate searches and dynamic arrivals, fleet and planner responses are not cached.
The pages of the favourites and of the last lines and stops opened are also kept (32 pages, 7
days, in the cache `arribo-saved-pages`). They hold the timetable of a week, not live times:
without signal the page shows today's and says when it was saved. Seven days, not 24 hours,
because a favourite that is not opened for some days is what a rider without signal needs.
With a weak signal the worker waits 6 seconds for a page or a list of lines it has kept, then
shows the kept one, and waits only 1 second for the following half minute. Vehicles seen before
a long pause (90 seconds on a line, 2 minutes on the general map) go away until new ones come.
Offline warnings prevent treating countdowns as current; saved journeys remain visible
but calculating a route requires network.

Essential shell caching is atomic. New workers wait for the user to press
“Nova versió disponible · Actualitzar”, then activate and reload the accepting page
once. Cleanup affects only Arribo-owned caches. There are no versions to bump: the build
names files and the worker's cache after their content (see [web/README.md](web/README.md)).

## Pages for lines, stops and towns

Every line, stop and town with service has its own address in Catalan, Spanish and English:

| Page | Addresses | Written by |
| --- | --- | --- |
| Line | `/linia/<operator>/<line>`, `/es/linea/…`, `/en/line/…` | `app/linepage.go` |
| Stop | `/parada/<town>/<stop>`, `/es/parada/…`, `/en/stop/…` | `app/stoppage.go`, `app/stopday.go` |
| Town | `/poble/<town>`, `/es/pueblo/…`, `/en/town/…`; the list is `/pobles` | `app/townpage.go`, `app/towns.go` |

- The server writes each page when it is asked for, from the timetables and the notices it already has in memory (`app/pagehtml.go`, texts in `app/pagetext.go`). It asks no operator for anything and opens no history. The frame around the text (header, footer, scripts) comes from the build: `public/.pages/<kind>.<language>.html`, which is not served by itself.
- `app/pageindex.go` decides which pages exist and their addresses, again each time the catalogue changes. One line is one page, with both directions; the same line from two sources is one page; the stops of one name on both sides of a street are one page. **An address is kept for good: never change an entry of `pageAgencySlugs`.** An unknown address answers 404.
- Older addresses go on working: `/?line=moventis:C-10` and `/parada/id/<line>~<stop>` answer 301, and `#lmoventis:C-10` is changed by the page.
- `/robots.txt`, `/sitemap.xml` (in parts, with the day each operator's timetable last changed) and the language links use `ARRIBO_SITE_URL`. Under any other host name, such as dev.arribo.cat, robots.txt keeps robots out and the pages say `noindex`.
- `/imatge/linia/…` is the preview picture of a line and `/codi/…` the QR code of a stop, both drawn by the server and kept in memory with a limit.
- Robots that say so get `403` on `/api/`, except the health checks, so they cannot start planner searches or use up an operator's quota. One address may ask for 240 pages a minute (`429` after that).
- The departures on a stop's page come from `/api/stop/<town>/<stop>` (`app/stopboard.go`), which joins the boards of its lines. That one does ask the operators, with the same limits as each line's board; above 40 a minute from one address it answers with the timetable alone.
- Trips that end before their line does are listed under the place they go to (more than 1.5 km from the end counts as another place), and a trip after midnight under the day it started.
- Moventis, Sagalés, the Vallès buses and Lleida have live data but no timetable of their own: theirs is the Generalitat's for the same line (`app/borrowedline.go`), matched by code, then direction by its stops. Where a direction has no match the page says that there is no timetable, never the other direction's.
- Pages are sent with `Cache-Control: no-cache`: the browser keeps them and asks whether they changed. They were `no-store` so that a new version always arrived; `no-cache` gives the same and lets the browser go back at once. Live answers stay `no-store`.

To see which pages exist: `/sitemap.xml`. To see one as a robot does: `curl -A Googlebot <address>`.

Town borders: `node scripts/build_towns.js` makes `src/data/towns.json` from two files of the Institut Cartogràfic i Geològic de Catalunya; it has the addresses at the top. They change every several years.

## Moventis poller metrics

With `ARRIBO_MOVENTIS=1` the poller asks moventis.es for one stop at a time, at least 11 s apart (plus a small jitter so scheduled slots do not line up). `/api/moventis` (field `status`) shows how it is doing: `sampledStops` is how many stops a cycle picks (spaced about as far apart as consecutive buses, preferring stops shared by several followed lines); `askedStops` and `skippedStops` split the last cycle's samples into those asked and those skipped because the stop's last answer showed no live bus and no timetable departure within 60 min (every stop is asked at least every 30 min); `lastCycleSec` is the duration of the last full cycle; `throttled` counts the site's placeholder answers (each starts a back-off, `backoffSec`, and grows the polite gap floor until the site has been quiet for ten times the back-off and five consecutive answers came back clean), `requests` and `errors` count all calls. Off-peak, `skippedStops` rises and `lastCycleSec` falls. If a cycle asks nothing, the poller waits a minute before the next.

## What the boards and reports add

- **Slow operators** (`app/livewait.go`). A departures board waits at most 0.8 s for an operator's live server. After that it goes out with the timetable and `livePending: true`, the request carries on, and the page asks again a few times to pick the live times up.
- **"Not seen"** (`app/unseentrips.go`): `notSeen` on a departure. It left its first stop at least 5 minutes ago by the timetable, nobody sees it, and other vehicles of the line are seen (Mataró: a position under 2 minutes old; imported timetables: another trip of the board with live data). The page shows no countdown for it and it is not the next bus. Boards without trip numbers (Moventis, Sagalés, TMB, Girona, Lleida, Reus) do not have it.
- **"Usually late"** (`app/usualdelay.go`): `usualDelayMins` on a departure. How it is worked out, by operator: [DATA_SOURCES.md](docs/DATA_SOURCES.md). The log line `[UsualDelays] <n> stops and hours usually late` appears 2 minutes after the start and every 6 hours.
- **Real speeds** (`app/speeds.go`, `app/busspeeds.go`; `/api/analytics/speeds?agency=&line=&days=`) and **comparing lines of any operators** (`app/linecompare.go`; `/api/analytics/compare?lines=mataro:1,amb:M30&hours=`). The trains' runs are in the SQLite table `speed_sections`, one row per section and day; the other operators' are in `DATA_DIR/live_speeds.json`.

- **How right the arrival times are** (`app/arrivalcheck.go`; `/api/analytics/arrivals?agency=`, on the sources page). Counts only, in `DATA_DIR/arrival_errors.json`, saved every 30 minutes; deleting the file starts them again. How it works: [ARRIVAL_ERRORS.md](docs/ARRIVAL_ERRORS.md).
- **Delays from GPS** (`app/gpstrips.go`, `app/gpsclock.go`): the trip a bus runs, for the operators that only say where it is. No trip, no delay.
- **Lines whose delay cannot be known** (`app/delaymatching.go`): where buses pass at any time between two of the timetable, a prediction cannot be told from the next bus's. Dades names those lines instead of giving a percentage. Kept in `DATA_DIR/delay_matching.json`.

## When an operator's server fails

What a source said before gets old and disappears by itself, and the boards go back to the timetable. Two more cases need care:

- **It answers, but it cannot be true** (`app/believable.go`). Its clock is more than 5 minutes ahead of ours, it has repeated the same answer for 4 minutes (6 where the answer has positions), or most of its vehicles are at exactly the same point. At night, from 23:00 to 7:00, up to five vehicles may stand still or together, and that is no failure of the source: they are at the depot. Such an answer counts as a failure: it is logged as one, the source is asked less often, and nothing in it is shown. A vehicle at 0,0 has no position. A bus whose source gives no time for its position, and which has not moved for 10 minutes, is as old as its last movement.
- **Nobody else knows** (`app/silentsource.go`). Some lines have no timetable of their own, so an empty board would read as "no buses". After 3 minutes without a good answer from all the sources of a line (a failure counts for 20 minutes, a single one for 5), an empty board carries `sourceDown: true`, a line without vehicles `railData.feedDown: true`, and the pages say that the operator is not answering.

While Moventis fails, opening stops does not add requests: after each failed click the next one waits twice as long, up to a minute.

`app/outage_test.go` tries all this. It runs the whole server on a virtual clock against a made-up network (`app/standin_*_test.go`), breaks a source in 18 ways, and compares what the API says with where the buses really are. Nothing reaches the internet. A deploy runs a short version. After a change to a poller, run all of it (about 15 minutes on 16 cores), or one source:

```bash
cd app && OUTAGE=full OUTAGE_LOG=/tmp/outage go test -tags sqlite_stat4 -count=1 -timeout 40m -run TestSourcesThatFail .   # mkdir the log folder first
OUTAGE=full OUTAGE_SOURCE=sagales OUTAGE_FAULT=429 go test -tags sqlite_stat4 -count=1 -run TestSourcesThatFail .
```

## Health, logs and shutdown

- `/api/health` is the liveness probe and Docker healthcheck target. It normally returns
  HTTP 200 with `"status": "ok"`, and returns HTTP 503 with `"status": "unhealthy"` when
  `probeSnapshot.isWedged` detects a wedged worker, stalled replacement, startup crash
  loop, or stale heartbeat/snapshot. It also reports `schedule`: the active timetable
  season, why it was chosen, whether the server considers the date covered, and `drift`:
  `{ drift, checkedAt, differencesCount }` (or null before the first check). Only when something is
  wrong with the history database there is also `history` (*When the history database is damaged*). The read is
  in-memory and touches neither a provider nor SQLite, so it does not weaken the probe
  contract. `worker.historyWrites` is `{ failed, lastFailedAt, lastGoodAt }`: when `lastGoodAt` stands
  still by day, or `failed` grows, the history is no longer being saved (disk full, broken file); the
  probe itself stays 200, since the live pages work. Visits that were refused are tried again for 24 h.
- The log says once `X-Forwarded-For from an address that is not in TRUSTED_PROXIES was ignored` when
  the tunnel's address is missing there: all visitors then share one request limit.
- `/api/ready` returns 503 before catalog/worker usability and while stopping,
  otherwise 200 with `ready` or `degraded` status. Fleet fetch age over 60 seconds
  (or unknown) marks degraded; an empty overnight fleet alone does not.
- Fleet observation/fetch, arrivals fetch, notices and report freshness are separate.
  Unknown ages are null, not zero. Notice/report ages do not change the current
  fleet-based degraded classification. Probes never fetch upstream or query SQLite.
- New API request logs use generated X-Request-ID, route template, status and duration,
  excluding routine health probes and SSE. Query strings/credentials are omitted.
  This is not an audit of all retained legacy diagnostic logging.
- `CLOUDFLARE_TUNNEL_TOKEN` is required in `.env` for full-stack Compose startup (Compose
  fails fast when unset or empty). `arribo-cloudflared` starts only after `arribo` passes
  its Docker healthcheck (`condition: service_healthy`), and `.forgejo/workflows/deploy.yaml`
  verifies `arribo-cloudflared` stays `running` with an unchanged restart count after `arribo`
  is healthy. After deploys, inspect `docker logs arribo-cloudflared` alongside `docker logs arribo`.

CLI SIGINT/SIGTERM establishes a shared 12-second outer shutdown deadline (leaving a
3-second safety margin inside the 15-second Compose `stop_grace_period`). It marks
readiness false, closes SSE, drains HTTP for up to 3 seconds, then passes the
remaining budget to worker shutdown: pollers and daemon tasks stop and drain in
parallel for up to 3 seconds, in-flight handlers drain for up to 2 seconds, and at
least 3 seconds (4 seconds after worst-case 3s + 3s + 2s drains) are reserved before
the 12-second deadline for store flushes, stop/rail visit persistence, timetable
close, and SQLite `PRAGMA wal_checkpoint(TRUNCATE)` close. Validate signal handling
on Linux or in the container.

## Read-only MCP endpoint (`/mcp`)

`/mcp` (`app/mcp.go`) is a stateless, read-only Streamable HTTP Model Context Protocol endpoint for external agents (JSON-RPC 2.0; protocol versions `2025-03-26` and `2024-11-05`; `POST`, `DELETE` and CORS `OPTIONS`, with `GET` answered `405`). It is **disabled by default** (returns `404`); enable it with `ARRIBO_MCP=1` (or `true`) or by setting `ARRIBO_MCP_TOKEN`. When `ARRIBO_MCP_TOKEN` is non-empty it also enables the endpoint and requires `Authorization: Bearer <token>` (constant-time compare; missing or wrong token returns `401` with `WWW-Authenticate`), so never commit it. Compose passes `ARRIBO_MCP=${ARRIBO_MCP:-1}` and `ARRIBO_MCP_TOKEN=${ARRIBO_MCP_TOKEN:-}`.

All its tools are read-only.

**For getting around** (`app/mcptrip.go`), an assistant can use:

- `plan_trip`: from and to, each as a text (`from`, "Rodalies de Mataró") or a point (`fromLat`/`fromLon`, the user's position), optional `departureDate` and `departureTime` or `arrivalDate` and `arrivalTime`, `preference`, `maxWalkingMeters`, `without` (a list of kinds of transport and operators, by name) and `stepFree`. It returns up to 3 options with the time to leave, each walk and ride, whether it is live, how late the line usually is, the price, and a link.
- `search_places`, `get_nearby_stops` and `get_departures`: stops, stations and lines of every operator, and a stop's next departures.

They ask the same handlers as the website, so they give the same answers. The link, `/plan#from=…&to=…&trip=…&at=16:51`, opens that route on the page (`web/src/pages/plan/link.ts`): the same lines and stops at the nearest time. Everything in it is after the `#`, which browsers send to no server, because it may hold where somebody is. To connect an assistant, give it `https://arribo.cat/mcp` as a remote (Streamable HTTP) MCP server without a login. Whether it knows the user's position depends on the assistant.

**About the service** it has `get_service_health`, `get_mataro_fleet_status`, `get_catalonia_feeds_status`, `get_punctuality_summary` (`hours` 1–168), `get_recent_incidents` (`hours`, optional `lineId`, `limit` 1–50), and `get_gps_gaps` (`days` 1–30, optional `lineCode`); plus resources `arribo://health` and `arribo://feeds`. Historical tools go through the worker bridge; the server never opens SQLite. Requests are capped at 16 KiB (`413`), notifications return `202`, responses set `Cache-Control: no-store` and `X-Robots-Tag: noindex, nofollow`, and requests share the API rate limiter.

## Environment variables

The Go binary does not read `.env` files itself; export variables in the shell or pass them through `compose.yaml` and host `.env` (see [.env.example](.env.example)).

### Core server, storage, and SIRI

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `3000` | HTTP listen port (`app/main.go`, `app/server.go`) |
| `DATA_DIR` | `./data` | Base directory for `transit_history.db`, imported GTFS timetables (`gtfs/` unless `ARRIBO_GTFS_DIR` is set), poller caches (`moventis/`, `sagales/`, `girona/`), `bus_gaps.json`, `live_delays.json` with `live_delays/`, `live_speeds.json`, `usual_delays.json`, `arrival_errors.json`, `delay_matching.json`, and `fgc_ridership.json` |
| `DB_PATH` | `DATA_DIR/transit_history.db` | Explicit SQLite history database file path (`app/historydb.go`) |
| `ARRIBO_GTFS_DIR` | `DATA_DIR/gtfs` | Override directory for imported GTFS SQLite timetables (`app/gtfsrefresh.go`) |
| `REPORTS_DIR` | `./data/reports` | Generated report directory, independent of `DATA_DIR` (`app/reportcache.go`) |
| `SNAPSHOT_RETENTION_HOURS` | `6` | SQLite `vehicle_snapshots` retention window in hours (`app/historydb.go`) |
| `VEHICLE_SNAPSHOT_INTERVAL_MS` | `60000` | Flight recorder vehicle snapshot interval in milliseconds (`app/flightrecorder.go`) |
| `DELAY_RETENTION_DAYS` | `30` | SQLite `delay_logs` retention window in days (`app/historydb.go`) |
| `ARRIBO_DATA_VERSION` | `package.json` `version` | Optional override for the reported application/data version string (`app/historydb.go`) |
| `TRUSTED_PROXIES` | `172.16.0.0/12,192.168.0.0/16` in compose | Proxies whose `X-Forwarded-For` is believed (`app/httpguard.go`). The tunnel reaches the app from Docker's network; without this all its visitors count as one address and share its limits (120 API requests a minute, 8 event streams). Only safe while the app publishes no port |
| `ARRIBO_SITE_URL` | `https://arribo.cat` | Where the public site is: the sitemap, canonical and language links, previews and QR codes use it. Any other host name tells search engines to stay out (`app/pagehtml.go`) |
| `MATARO_SIRI_ACCOUNT_ID` / `MATARO_SIRI_ACCOUNT_KEY` | Built-in Avanza defaults | Override the Avanza SIRI client account; public well-known defaults when unset (`app/siri.go`) |
| `MATARO_CANARY_STOP_ID` | `1016` | Mataró stop ID polled by the passive SIRI canary check (`app/ingestion.go`) |

### Catalonia operator flags and API credentials

| Variable | Default | Purpose |
| --- | --- | --- |
| `ARRIBO_MOVENTIS_MARESME` | `1` in compose | Enables extra Maresme/Casas lines (C-12..C-22) in the Moventis poller when `ARRIBO_MOVENTIS_LINES` is unset (`app/moventis.go`) |
| `ARRIBO_RENFE_LD` | `1` in compose | Renfe AVE, Avant, Euromed and Intercity (`renfe_ld`) and the regional trains Rodalies lacks; needs `ARRIBO_GTFSRT=1` (`app/renfeld.go`) |
| `ARRIBO_GENCAT_BUS` | `1` in compose | Generalitat de Catalunya interurban bus GTFS (requires `ARRIBO_GTFSRT=1`; `app/gencatbus.go`) |
| `ARRIBO_TEISA` | `1` in compose | TEISA's own open data (GTFS and notices, no key; `app/teisa.go`). Its lines are then listed from there and not from the Generalitat's and the ATM's files; needs `ARRIBO_GTFSRT=1` |
| `ARRIBO_TARRAGONA` | `1` in compose | EMT Tarragona static GTFS via NAP 1694, or the bundled new network while that file lacks it (requires `ARRIBO_GTFSRT=1` + `NAP_API_KEY`; `app/tarragona.go`) |
| `ARRIBO_TARRAGONA_LIVE` | `1` in compose (`0` on dev) | Live stop predictions and estimated positions for EMT Tarragona via unauthenticated `ws.emtanemambtu.cat/emtappjsonws.php` (`app/tarragonalive.go`); needs `ARRIBO_TARRAGONA=1` and `ARRIBO_GTFSRT=1` |
| `ARRIBO_CATALONIA_URBAN` | `1` in compose | Catalonia municipal urban bus networks via NAP 2059/1175 (`app/cataloniaurban.go`) |
| `ARRIBO_RUBIBUS` | `1` in compose | Real GPS and predictions of Rubíbus from the operator's public website (`app/rubibus.go`); needs `ARRIBO_CATALONIA_URBAN=1` |
| `ARRIBO_FGC_LIVE` | on | `0` leaves FGC with its timetable only. FGC allows 5,000 requests a day per address and one server uses about 3,900, so the preview has it off (`app/fgcgeotren.go`, `app/fgcbudget.go`) |
| `ARRIBO_HIFE` | `1` in compose | Real GPS of the Calafell town buses from the operator's public website (`app/hife.go`); needs `ARRIBO_CATALONIA_URBAN=1` |
| `ARRIBO_FIGUERES` | `1` in compose | Live arrivals at the stops of the Figueres town buses, asked when someone opens one (`app/figueres.go`); needs `ARRIBO_CATALONIA_URBAN=1` |
| `ARRIBO_MONBUS` | `1` in compose | Predictions of Monbus / La Hispano Igualadina from their public website (`app/monbus.go`); needs `ARRIBO_GENCAT_BUS=1` and `ARRIBO_GTFSRT=1` |
| `ARRIBO_MONBUS_GPS` / `MONBUS_GPS_AUTH` / `MONBUS_LINES_URL` | `1` in compose (`0` on dev) / unset | Live GPS of Monbus / La Hispano Igualadina (`app/monbusgps.go`); inactive unless `ARRIBO_MONBUS_GPS=1` and `MONBUS_GPS_AUTH` (`user:pass`) are set; optional `MONBUS_LINES_URL` provides exact route-to-line mapping |
| `ARRIBO_LIO` | `1` in compose (`0` on dev) | Open GTFS-RT GPS for cross-border liO Occitanie lines `LIO-395`, `LIO-566`, `LIO-569` (ODbL 1.0, no credentials; `app/lio.go`); needs `ARRIBO_CATALONIA_URBAN=1` and `ARRIBO_GTFSRT=1` |
| `ARRIBO_TMESA` / `TMESA_SIRI_ACCOUNT_ID` / `TMESA_SIRI_ACCOUNT_KEY` | `1` in compose (`0` on dev) / unset | Live SIRI 2.0 GPS and stop arrival boards for TMESA Terrassa (`app/tmesa.go`); inactive unless `ARRIBO_TMESA=1` and both SIRI credentials are set |
| `ARRIBO_TUS` / `TUS_AUTH` | `1` in compose (`0` on dev) / unset | Live stop predictions and estimated positions for TUS Sabadell (`app/tus.go`); inactive unless `ARRIBO_TUS=1` and `TUS_AUTH` (`user:pass`) are set |
| `ARRIBO_TEISA_LIVE` / `TEISA_LIVE_AUTH` / `TEISA_LIVE_AGENCY_ID` / `TEISA_LIVE_BUS_IDS` | `1` in compose (`0` on dev) / unset (`48`) | Live GPS positions for TEISA Girona/Salt/AVE buses (`app/teisalive.go`); inactive unless `ARRIBO_TEISA_LIVE=1` and `TEISA_LIVE_AUTH` (`user:pass`) are set |
| `ARRIBO_TGO` / `TGO_API_KEY` / `TGO_ANDROID_CERT` | `1` in compose (`0` on dev) / unset | Live ActioSAE GPS for TGO (Direxis) lines (`app/actiosae.go`); inactive unless `ARRIBO_TGO=1` and both credentials are set |
| `ARRIBO_MASATS` / `MASATS_API_KEY` / `MASATS_ANDROID_CERT` | `1` in compose (`0` on dev) / unset | Live ActioSAE GPS for Masats (Direxis) lines (`app/actiosae.go`); inactive unless `ARRIBO_MASATS=1` and both credentials are set |
| `ARRIBO_AUTOCORB` / `AUTOCORB_AUTH` | `1` in compose (`0` on dev) / unset | Live Locactio GPS for Autocorb lines (`app/locactio.go`); inactive unless `ARRIBO_AUTOCORB=1` and `AUTOCORB_AUTH` (`user:pass`) are set |
| `ARRIBO_MONTFERRI` / `MONTFERRI_AUTH` | `1` in compose (`0` on dev) / unset | Live Locactio GPS for Montferri Hermanos lines including Piera `PIE-*` (`app/locactio.go`); inactive unless `ARRIBO_MONTFERRI=1` and `MONTFERRI_AUTH` (`user:pass`) are set |
| `ARRIBO_VALDARAN` / `VALDARAN_RTI_AUTH` / `VALDARAN_RTI_DOMAIN` | `1` in compose (`0` on dev) / unset (`1`) | Live stop arrival estimations for Val d'Aran `ARAN-*` lines via `POST apps.alsa.es/gdws/api/rti/` (`app/valdaran.go`); inactive unless `ARRIBO_VALDARAN=1` and `VALDARAN_RTI_AUTH` (`user:pass`) are set |
| `ARRIBO_SOLER` / `SOLER_PIU_AUTH` | `1` in compose (`0` on dev) / unset | Live GMV SOAP GPS for Soler i Sauret lines in `gencat_bus`, `atm_urban` (`L57A`/`L61A`), and `amb` (`app/soler.go`); inactive unless `ARRIBO_SOLER=1` and `SOLER_PIU_AUTH` (`user:pass`) are set |
| `ARRIBO_ALSA` / `ALSA_TOKEN_SECRET` / `ALSA_REGION` | `1` in compose (`0` on dev) / unset (`10900`) | Live GPS for ALSA / Alsina Graells Catalunya lines via `POST apps.alsa.es/rest/api/rti/` (`app/alsa.go`); inactive unless `ARRIBO_ALSA=1` and `ALSA_TOKEN_SECRET` are set |
| `ARRIBO_TMOBILITAT` | `1` in compose | TMB buses in T-mobilitat's open trip updates (`app/tmobilitat.go`); needs `ARRIBO_TMB=1` with its keys |
| `ARRIBO_RUBIBUS_FILTER` | Built-in filter | Optional semicolon-separated GTFS route filter spec overriding the default Rubíbus filter (`app/cataloniaurban.go`) |
| `ARRIBO_AMB_VEHICLES` / `AMB_API_KEY` | `1` in compose / unset | AMB app API real GPS for Maresme/Casas lines; inactive unless both are set (`app/ambvehicles.go`) |

### Rate limiting and benchmark controls

| Variable | Default | Purpose |
| --- | --- | --- |
| `BENCHMARK_MODE` | Unset | When `"true"`, raises the default analytics rate limit from `40` to `120` req/min (`app/httpguard.go`) |
| `RATE_LIMIT_ANALYTICS_MAX` | `40` (`120` in benchmark mode) | Per-client analytics requests per minute (`app/httpguard.go`) |
| `RATE_LIMIT_MAP_MAX` | `60` | Per-client map endpoint requests per minute (`app/httpguard.go`) |
| `RATE_LIMIT_GEOCODE_MAX` | `30` | Per-client geocoding requests per minute (`app/httpguard.go`) |
| `RATE_LIMIT_FGC_ACCESS_MAX` | `30` | Per-client FGC PRM accessibility requests per minute (`app/httpguard.go`) |

## Reproducible installation

The Dockerfile has three stages. `assets` uses the pinned official
`node:22.23.4-alpine` manifest digest only to build the frontend; `build`
compiles the Go server with `golang:1.26-alpine` against the locked `go.sum`; the
runtime image is `scratch` with the binary, CA certificates, the timezone data,
the built `public/` and `src/data/`. The digest pin ensures repeatability, not that the image is
the latest security patch. For updates, verify an existing official tag/digest, review
security fixes, run the tests and container boot/shutdown checks, then update the pin.
Non-root operation (uid 1000, all capabilities dropped, no-new-privileges),
`GOGC=50` / `GOMEMLIMIT=384MiB` and the 600 MB Compose limit remain.
`GODEBUG=memprofilerate=0` turns off Go's heap samples, which take 1.5-2 MB;
remove it to take a heap profile through `ARRIBO_PPROF`.

The `assets` stage runs a locked `npm ci` in `web/` and then `scripts/build_public.js`, which writes the served `public/` folder (see [web/README.md](web/README.md)); only that folder reaches the runtime image. The stylesheets of the entrypoints `base.css`, `index.css`, `dades.css`, `plan.css`, `facts.css` and `line-facts.css` are bundled in that step. The built scripts are minified and carry no source maps; to debug with readable code, run `npm run dev` in `web/` against a local server.

## The week of delays in files, and going back

The operators that are not in SQLite keep their week in `DATA_DIR/live_delays/` (Moventis in
`DATA_DIR/moventis/delays/`): one append-only file per operator and UTC day. The first start of
a version with them moves the rows of `live_delays.json` and `moventis/delays.json` there by
itself (0.2 s for 17.8 MB, which become 3.2 MB) and keeps both files as they were, as
`live_delays.before-archive.json` and `moventis/delays.before-archive.json`; delete those two
once there is no going back. A block that a crash cut short is taken off at the next start, and
its rows are still in the JSON file.

An older version reads only the JSON files, so it would start with the last hour. To give it
the whole week, with the server stopped:

```bash
arribo delays-export /app/data /app/data/delays-old   # writes live_delays.json and moventis/delays.json there
```

Move the two files over the ones in `DATA_DIR`, then remove `live_delays/` and
`moventis/delays/` and start the older version. It keeps at most 60,000 delays of each
operator and 10,000 of Moventis.

## Consistent backup and isolated restore

**Every night** at 03:00 the server's borgmatic copies all containers' folders, and dumps this database (`arribo` in its `sqlite_databases`), because the copy of a file in use may not open. The archives are on the same disk as the live data, so they do not cover losing the disk. To get the dump back: `docker exec borgmatic borgmatic restore --archive latest --database arribo --restore-path /tmp/arribo.db`, then `docker cp` it out and follow *Promoting a restore* (the live folder is read-only for borgmatic).

That dump is SQL text, which leaves two settings of the file out: its format number, which the server writes again when it opens the file (and `verify` accepts as missing), and `auto_vacuum`, without which the file never gets smaller after old rows are deleted. Set both on the restored copy, before it goes into place:

```bash
sqlite3 /restore-check/history.db "PRAGMA user_version = 10; PRAGMA auto_vacuum = 2; VACUUM;"
node scripts/history_backup.js verify /restore-check/history.db
```

The administrative CLI uses SQLite `VACUUM INTO` from a read-only source, including
committed WAL contents, sets `0600` permissions on POSIX staging files before
publication, syncs the staging file with `fsync`, verifies the copy (see *Promoting a
restore*), atomically publishes via a same-directory hard link, and syncs the
destination parent directory on POSIX. The target filesystem must support hard links.
Existing targets and any destination with adjacent `-wal`, `-shm`, or `-journal`
sidecars are refused before staging. Create destination directories yourself, keep
directory access restricted (history includes GPS), and allow disk space for staging
plus retained copies. A five-second busy timeout bounds lock waits, not total copy
duration.

```bash
node scripts/history_backup.js backup data/transit_history.db /backups/history-2026-09-17.db
node scripts/history_backup.js verify /backups/history-2026-09-17.db
node scripts/history_backup.js restore /backups/history-2026-09-17.db /restore-check/history.db
```

## Stops that are not near on foot

`src/data/stop_walks.json` has the pairs of stops within 400 m of each other whose way on foot is
much longer (over a quarter more than the straight line, and 100 m), with its metres. The ways are
OpenStreetMap's, out of the open files of Overture Maps, and the distances are worked out on your
computer; no routing service is asked. A bus stop named after a station, or with "estació" in its
name, is taken to be at its door. Stops the file does not know keep the straight line, so run it
again when many are new (three minutes; it needs DuckDB):

```bash
node scripts/stop_walks.js --release 2026-12-16.0 --gtfs data/gtfs --ways /tmp/ways.tsv
```

## Stops without steps

`src/data/stop_access.json` has the stops and stations that can be used without steps, partly or not
at all, for the operators whose timetable does not say it. It is what people wrote on OpenStreetMap
(`wheelchair`), out of the open files of Overture Maps. A station takes it from the one with the same
name and, for the metro, FGC and the trains, the same operator; a bus stop from the one at the same
place. What nobody wrote stays unknown. Run it again after a year or a new operator (it needs DuckDB):

```bash
node scripts/stop_access.js --release 2026-12-16.0 --map /tmp/transit.json   # the map's stops, once
node scripts/stop_access.js --gtfs data/gtfs --map /tmp/transit.json
```

## Roads for bus lines without a published path

Some operators publish their stops but no path (Tarragona and Terrassa's city
buses, the coaches to Andorra, the Vall d'Aran, a few Sarfa lines).
`src/data/road_shapes.json` holds the road between each two of their stops, and
across a few jumps in published paths. The server draws the lines with it
(`app/roadshapes.go`, `geometrySource: "roads"`) and the line view still calls
the path estimated: it is the way a car would take, not one the operator
confirmed. A stop may move up to 50 m before its road stops matching; then that
piece is straight again.

To add what is missing after a timetable change or a new operator:

```bash
node scripts/road_shapes.js --server http://localhost:3000 [--gtfs data/gtfs]
```

It asks the public OSRM servers, one request a second (about four minutes for
everything), and sends them nothing but the stops' positions. `OSRM_URL` and
`OSRM_FOOT_URL` name other routers. The file is OpenStreetMap data (ODbL, see
NOTICE).

A published path can also end before the line does, or belong to a trip that
skips some of the stops. `app/pathfill.go` leads it through every stop more than
150 m away with the path of another line of the same operator, or with a road of
`road_shapes.json`; and it ends a path that goes on for kilometres where the
line has no stop. To add the roads that are missing after a change (it asks the
server for every line, about 25 minutes at its limit of requests; `--dry` only
lists the stops):

```bash
node scripts/road_shapes.js --server http://localhost:3000 --off-path --lines lines.json
```

A stop an operator publishes in the wrong place is put right at import from
`src/data/stop_fixes.json`, with where the right place comes from. The fix is
ignored once the operator publishes the stop within 300 m of it.

Where no line has a path (the R15 from Riba-roja d'Ebre to Quinto), a railway
comes from
`src/data/rail_shapes.json`, also OpenStreetMap data. If a rail line stops short
on the map after a timetable change, add what is missing (a few seconds, one
Overpass request per line):

```bash
node scripts/rail_shapes.js --server http://localhost:3000
```

## Speed limits between stops

`src/data/speed_limits.csv` holds what may be driven between each two consecutive
stops of the lines whose real speed is measured (*Real speed* in Dades;
`app/speedlimits.go`). A stop may move up to 50 m; a section that is not in the
file shows no limit. After a timetable change, or once or twice a year, write it
again (the server answers 120 requests a minute, so about 20 minutes, and one
minute more for the map; the extract is about 280 MB):

```bash
curl -LO https://download.geofabrik.de/europe/spain/cataluna-latest.osm.pbf
osmium tags-filter cataluna-latest.osm.pbf w/highway w/railway -o ways.osm.pbf
osmium export ways.osm.pbf -f geojsonseq -x print_record_separator=false --geometry-types=linestring -o ways.geojsonl
node scripts/speed_limits.js --server http://localhost:3000 --ways ways.geojsonl
```

`osmium` is in nixpkgs (`nix shell nixpkgs#osmium-tool`). The file is OpenStreetMap
data (ODbL, see NOTICE).

## Converting the history database to format 10

Production was converted on 2026-12-22. This section is kept for older copies
and for going back.

Since version 10 the two big tables of `transit_history.db` (stop visits and
delay samples) are stored in a compact form: about a third of the size, and
the long reports read them several times faster. A server never converts a file
by itself. It refuses to start on an old one and says so; a file of the old
format is never written to.

```bash
arribo migrate <old.db> <new.db>
```

The old file is only read and may be in use by a running server. The command
copies everything, compares every value of every table with the original, and
only then marks the new file as complete. A copy of the ~640 MB production file
took 52 seconds on the VPS (about 15 on a workstation) and 120 MB of memory, and
became about 200 MB.

If it is interrupted, run it again: it continues. Run again on a complete file
that no server has opened yet, it only copies what the old file has gained
since. That keeps the downtime short:

1. With the old server running: `arribo migrate transit_history.db history-v10.db`.
2. Stop the server.
3. Run the same command again (17 seconds on the VPS; the site was down for 22 in all).
4. Rename `transit_history.db` (with its `-wal` and `-shm`, if they are there) to
   `transit_history.v9.db`, and `history-v10.db` to `transit_history.db`.
5. Start the new version.

`arribo migrate --check <file.db>` says whether this version can work with a file.

On the VPS the deploy job asks that before it replaces the running server. On a
file of the old format it stops, leaves the running version alone, and leaves
the new version as the image `arribo-arribo:next`. Then, in the stack folder:

```bash
migrate() { docker run --rm --network none --user 1000:1000 -v "$PWD/data:/app/data" arribo-arribo:next migrate /app/data/transit_history.db /app/data/history-v10.db; }
migrate                                      # the site stays up
docker compose stop arribo && migrate        # from here the site is down, for seconds
cd data && for s in '' -wal -shm; do [ -e transit_history.db$s ] && mv transit_history.db$s transit_history.v9.db$s; done; mv history-v10.db transit_history.db; cd ..
docker tag arribo-arribo:latest arribo-arribo:before-v10
docker tag arribo-arribo:next arribo-arribo:latest && docker compose up -d arribo
```

Run the deploy job again afterwards, so that everything else of the deploy happens too.

**Going back:** the old file is unchanged. Stop the server, put
`transit_history.v9.db` back in place (move the new file with its `-wal` and
`-shm` away first) and start the image `arribo-arribo:before-v10`. What was
recorded after the switch stays only in the new file. Keep the old file until
you are sure.

`SQLITE_TMPDIR` names the folder for the sorting files of the conversion; by
default that is the folder of the new database. The server uses it too, for the
daily timetable imports; by default that is `DATA_DIR`, not `/tmp`, which is
memory in the container.

## Stop visits backfill

The historical analytics system measures punctuality per **stop visit** (one vehicle
serving one stop), consolidating raw 20-second GPS polls. For databases populated
prior to stop visits tracking, the offline backfill CLI reconstructs `stop_visits`
records from historical `delay_logs` using SQLite window functions:

```bash
# Must be executed offline (stop the service or run against a backup copy)
node scripts/backfill_stop_visits.js data/transit_history.db

# To re-run and overwrite existing backfilled records:
node scripts/backfill_stop_visits.js data/transit_history.db --force
```

- **Concurrency protection:** Tries `BEGIN IMMEDIATE` and aborts immediately with a clear error on `SQLITE_BUSY` if the database is active or locked by another process.
- **Idempotency:** Checks for existing `source = 'backfill'` rows and skips unless `--force` is supplied. Never exposed over HTTP.


## Seasonal timetable checks

The grid in force changes with the season, and the summer grid is a real, different
schedule — not a variant. Two things to know operationally:

- **Confirm which grid is live** with `curl -s localhost:3000/api/health | jq .schedule`.
  `season` is what is being served, `seasonSource` is why, and `seasonKnown: false`
  means the date is outside the period the data covers and the grid is unverified.
  The same values appear as a pill in the page header.
- **Refresh the grids** with `node scripts/scrape_maresme_timetables.js`. Run it with
  `--diff` first: it classifies every shipped grid as winter, summer, identical in both,
  or neither, and writes nothing. A line reported as differing between its two
  directions is the mixed-season defect that shipped before — stop and investigate
  rather than committing the output.

The season is not hard-coded to a calendar rule. A live operator notice naming
`estiu`/`hivern` with a date window outranks the static `SUMMER_WINDOWS` config, so a
published summer period is picked up from the aviso sync without a code change. Two
overlapping notice windows resolve to winter marked `seasonKnown: false` rather than an
arbitrary pick. The known summer window in config is 27 Jul – 23 Aug 2026, the only one
the operator has published; **the 2026–2027 season boundary dates are not published**, so
add them to the summer windows in `app/calendar.go` when they are.

## Certificate chain rotations

`mataro.avanzagrupo.com` serves its leaf certificate **without** the Sectigo
intermediate that signed it, so a verifying client cannot build the chain and rejects
the connection. The chain itself is valid — the leaf's AIA extension points at the
missing certificate — so the intermediate and its root are vendored in
`src/data/certs/` and applied to that host only: by `chainRepairHosts` in `app/httpguard.go` for
the server, and by `scripts/lib/verifiedTls.js` for
`scripts/scrape_avanza_schedules.js`. Verification stays on for every request.

The scraper uses a plain `https.request` carrying that agent. Global `fetch`
is deliberately **not** used, because undici cannot accept a per-request
`https.Agent`. Setting `NODE_EXTRA_CA_CERTS` inside the script is not a
workaround either — Node reads that variable once at process startup.

**Do not respond to a chain error by disabling verification.**
`InsecureSkipVerify`, `NODE_TLS_REJECT_UNAUTHORIZED=0` and
`rejectUnauthorized: false` authenticate nothing, and the affected responses are operator notices (which drive line
detours and the season calendar) and scraped timetables. A stale notice is a
better failure than a forged one.

### Symptoms

| Log / test output | Meaning |
| --- | --- |
| `UNABLE_TO_VERIFY_LEAF_SIGNATURE` | The portal is serving a leaf with no intermediate again. Re-vendor the chain. |
| `UNABLE_TO_GET_ISSUER_CERT_LOCALLY` | Sectigo rotated to a new CA. The vendored root no longer signs the leaf. |
| `CERT_HAS_EXPIRED` | A vendored certificate reached its expiry. |

`describeChainFailure()` in `app/httpguard.go` names the cause in
the tracker log (in Node's error codes, as above), and a failed avisos fetch falls back to the last known
notices rather than serving nothing.

### Re-vendoring

1. Read the leaf's current AIA pointer to learn which intermediate is expected:
   ```bash
   node -e "const tls=require('tls');const s=tls.connect({host:'mataro.avanzagrupo.com',port:443,servername:'mataro.avanzagrupo.com',rejectUnauthorized:false},()=>{console.log(s.getPeerCertificate().infoAccess);s.end();});"
   ```
   Prints the `CA Issuers - URI` for the intermediate. Repeat the same command
   against the downloaded intermediate to find its root.
2. Download the intermediate from its AIA URL, then the root from the
   intermediate's own AIA URL. Both are DER, not PEM — convert before saving.
3. Replace `src/data/certs/sectigo-ov-r36-intermediate.pem` and
   `src/data/certs/sectigo-root-r46.pem` (rename if the CA changed), and
   regenerate `avanza-portal-chain.pem` (intermediate **and** root, one file).
4. Update the two pinned SHA-256 fingerprints in
   `test/portal_tls_verification_test.js`.
5. `npm test`. The suite re-verifies both signatures, both fingerprints, the
   expiry dates, and that the live portal still authorizes — an unrotated
   vendored cert fails loudly here rather than in production.

## If the server is lost

Tried word by word on 24 December 2026 on another computer, without network. With the
copy at hand the site was up in about two minutes: 75 seconds to build the image,
13 to check the copy, 4 to start.

What it takes: a machine with Docker; the repository; a copy of `data/`, or at least of
`transit_history.db`; the keys of `.env` (the empty lines of [.env.example](.env.example)
that were filled in, which are nowhere in the repository); and the token of the Cloudflare
tunnel, which Cloudflare's panel shows again. Without the copy the site works the
same, but its statistics begin that day. Without a key, only what that key is for is missing.

1. `git clone` the repository and go into it. `data/` holds only `cities/` then.
2. `cp .env.example .env` and fill in the keys.
3. Bring the copy: `node scripts/history_backup.js restore <copy.db> data/transit_history.db`.
   It checks the copy first. If the rest of `data/` was saved too, copy it beside it:
   `live_delays/`, `moventis/`, `reports/`, `usual_delays.json`, `live_speeds.json`,
   `arrival_errors.json` and `bus_gaps.json`. `gtfs/` is downloaded again by itself.
4. The container works as user 1000: `sudo chown -R 1000:1000 data` if you are another one.
5. `docker compose up -d --build arribo`, and `docker compose logs -f arribo`. If it says that
   the database is in the format from before version 10, run
   `docker compose stop arribo`, then the `migrate` of *Converting the history database to
   format 10* with the image `arribo-arribo:latest`, swap the files as it says there, and start again.
6. `curl localhost:3000/api/ready` does not work, because the port is not published. Ask from inside
   Docker's network: `docker run --rm --network container:arribo curlimages/curl -s localhost:3000/api/ready`.
   It is `ready` when the first buses have come, in less than a minute.
7. `docker compose up -d` starts the tunnel as well. Do this last: from that moment visitors come here.
8. For the next push to deploy to this machine, it needs a Forgejo runner and the stack folder of
   *Deploying* in [CLAUDE.md](CLAUDE.md).

## When the history database is damaged

The site does not need its history to show buses. If `transit_history.db` cannot be opened, or the
disk is full, the server starts without it, tries again every 30 seconds, and `/api/health` has a
`history` part (it has none when all is well):

| `history.problem` | Means | Do |
| --- | --- | --- |
| `unavailable` | It cannot be opened: a full disk, permissions | Free some space; it goes on by itself |
| `notSaving` | The last write failed: a full disk, or another program holds the file | The same |
| `damaged` | SQLite met a damaged page. What it can still read and write goes on; questions that meet the damage get an error | Recover it, below |

A file so damaged that it does not open is never written over nor deleted: at the start it is renamed
to `transit_history.damaged-<date>-<time>.db`, a new one is begun, and `history.damagedFile` says so
until the next start. To get back what can be read (tried on a copy with 64 KB in the
middle overwritten: 94 % of the rows came back):

```bash
sqlite3 transit_history.damaged-20261224-101500.db ".recover" | sqlite3 recovered.db   # with the server running or not
sqlite3 recovered.db "PRAGMA integrity_check; PRAGMA user_version"                      # ok, and 10
```

Then stop the server, move `transit_history.db` (with `-wal` and `-shm`) away, rename `recovered.db` to
`transit_history.db` and start. What was recorded in between stays in the file you moved. With
`problem: damaged` and the server running, stop it first and recover `transit_history.db` itself; or
take the last nightly copy (*Consistent backup and isolated restore*) if it holds more.

Other files of saved figures that cannot be read are kept too, as `<name>.unreadable`.

If the clock of the machine is wrong: set back while the server runs, the server starts again by
itself, so that nothing old counts as new. When the server starts and the history was last written more than two days
before, old data is deleted for the first day as if it were still that moment, so that a clock a
year ahead does not empty the history; the log asks whether the clock is right. That moment is kept in
`transit_history.db.clock`, so another start within the day does the same; the file goes away by itself.

## Promoting a restore

Verification opens the archive in immutable read-only mode (`immutable=1`: it creates
no `-shm` sidecar and ignores any `-wal` beside it, so verify archives, not the live
database), requires every row of `PRAGMA integrity_check` to be `ok`, refuses a file
without the raw history tables (`delays`, `visits`, `vehicle_snapshots` and the names they
point to; `delay_logs` and `stop_visits` in archives from before format 10), and returns
counts of delays, visits and snapshots. Tables the worker creates or rebuilds itself (rollups,
rail history, `schema_migrations`) may be absent from an older archive: they are listed
in `missingTables` rather than refused. Restore writes a **new isolated target** with
`0600` permissions on POSIX, never replacing live storage and refusing destinations
that already have `-wal`, `-shm`, or `-journal` sidecars. Never copy only the main file
of a running WAL database. To promote a restore:
1. Verify and restore to a new directory. Inspect counts; use a read-only SQLite
   client on that scratch copy for additional read queries if needed.
2. Obtain operator approval and stop the application; confirm the worker exited.
3. Preserve the old database and WAL/SHM together for rollback. Never pair restored
   data with stale sidecars from another database, or delete a live WAL file.
4. Point DB_PATH to the restored file, explicitly updating Compose mount/environment
   if applicable. Grant service-account access, restart, check readiness/history.
5. Retain old storage until recovery is confirmed. Promotion is not automated.

### Windows Task Scheduler example (operator-installed)

Create an access-restricted backup directory and an operator-owned PowerShell script
with verified local paths:

```powershell
$ErrorActionPreference = 'Stop'
$node = 'C:\Program Files\nodejs\node.exe'
$repo = 'H:\Coding\Arribo!'
$backupDir = 'D:\ArriboBackups' # configurable; must already exist
$target = Join-Path $backupDir ('history-' + (Get-Date -Format 'yyyyMMdd-HHmmss') + '.db')
& $node "$repo\scripts\history_backup.js" backup "$repo\data\transit_history.db" $target
if ($LASTEXITCODE -ne 0) { throw 'Arribo backup failed' }
```

In Task Scheduler set a daily trigger and an account with database/backup access.
Action: powershell.exe; arguments:
`-NoProfile -NonInteractive -File "D:\ArriboBackups\backup-arribo.ps1"`.
Check task exit status and periodically verify an isolated restore. Nothing is
scheduled by the app. **Retention defaults to keep everything**: configure your
backup system explicitly (for example 30 verified daily copies). The CLI does not
prune old files automatically. Monitor disk space.

## Timetable drift monitoring and refresh procedure

The ingestion worker automatically monitors maresme.net for timetable drift daily at
04:1x Europe/Madrid without touching the HTTP process or writing files to disk.
The drift status is published via `/api/health` under `schedule.drift`:

```json
"schedule": {
  "season": "winter",
  "drift": {
    "drift": false,
    "checkedAt": "2026-09-28T04:15:00.000Z",
    "differencesCount": 0
  }
}
```

If `drift.drift` is `true`, the published timetable on maresme.net has changed compared
to the shipped `src/data/mataro_schedules.seasons.json`. To refresh:

1. Review differences against the published grid:
   ```bash
   node scripts/scrape_maresme_timetables.js --diff
   ```
2. If differences are legitimate operator updates, scrape and regenerate the seasons dataset:
   ```bash
   node scripts/scrape_maresme_timetables.js
   ```
3. Run the validation suite to ensure integrity:
   ```bash
   npm test
   ```
4. Deploy the updated dataset.

### Data file format

The scrapers and `scripts/stop_route_distances.js` write the timetable, route and stop
files with `scripts/lib/dataJson.js`: one trip or stop per line, short lists packed
several to a line, so the files stay diffable at about a tenth of their pretty-printed
size. The seasons file stores each day type once (`weekday`, `saturday`, `sunday`); the
server rebuilds the Catalan alias keys (`Feiners`, `Dissabtes`, `Diumenges i Festius`,
`festius`) when it loads it. If a data file is replaced by hand (a new route export, for
example), rewrite it with `node scripts/lib/dataJson.js <file>`;
`test/data_files_format_test.js` fails until you do.

### Moventis static data from the Generalitat GTFS

`src/data/gencat_casas.json` holds the seven Empresa Casas (Moventis) lines through
Mataró (C-10, C-20, C-30, e11.1, e11.2, 865, N-80), cut out of the Generalitat de
Catalunya interurban bus GTFS: stops, simplified road shapes, trips with the published
departure time at every stop, the calendar of the services they use, and a crosswalk from
moventis.es stop ids (`ID_PARADA`) to GTFS stop ids. Refresh it (the feed is updated every
few days; the calendar runs to 2027-06-30) with:

    node scripts/import_gencat_moventis.js            # downloads the 24 MB zip, then asks moventis.es
    node scripts/import_gencat_moventis.js --zip busos-interurbans-GTFS.zip --last-modified "<HTTP date>"

It needs Node 22 and no packages. moventis.es is asked for 7 `GetTrayectos` answers, one
request at a time, 11.5 s apart (its robots.txt asks for a 10 s crawl delay; keep it), so a
run takes about 1.5 minutes. `--moventis-cache DIR` saves and reuses the raw answers;
`--skip-moventis` keeps the crosswalk already in the file. Check the printed match
statistics and the list of unmatched stops, then run `npm test`. Times keep the feed's
non-zero seconds (they come from a speed/distance export, not from timepoints). The
data is under the "Llicència oberta d'ús d'informació – Catalunya": credit
"Generalitat de Catalunya" wherever it is shown and do not alter its meaning. It lives
in `src/data/` (baked into the image) because production mounts `./data` over the
image's `data/`.

The server (`app/moventisgencat.go`) reads it once at start-up and uses it for two things:

- **Shapes** (plan step 2.3). Each moventis.es route gets the Generalitat shape of its line
  that fits it best: its stops, in order, are projected onto the shape (never going back, so
  loops and out-and-back streets keep their order), and the shape is used when at least 90%
  of the stops lie within 150 m. The line view draws it from the first to the last stop, and
  an estimated bus between two stops is placed at the same share of the way along the road
  instead of on the straight line. Without a fitting shape the moventis.es KML is drawn and
  buses go straight between stops, as before. On 2026-11-24 every route fitted; the stops
  off their shape were the "(Habilitada)" temporary stops of a diversion and the N-80
  terminus at Mataró station.
- **When a line is due** (plan step 2.4). Before asking a sampled stop, the poller looks up
  when each followed line is next due there by the timetable. A departure due within 60 min
  makes it ask, like a timetable time in the stop's last answer; while the timetable knows
  every line at the stop and has none due within two hours, the "ask every 30 min anyway"
  re-ask stretches to every two hours (night hours, the N-80 by day). A line or stop not in
  the file keeps the old rules.
- **Feed gaps.** A day on which the file has no trip of a line at all is read as "the
  timetable does not know", never as "no bus": the 23 Nov 2026 feed gave the C-10's weekday
  service (184910) dates only from January 2027, so by the file the C-10 ran no weekday trip
  in 2026. Check this after each refresh (`TestGencatTimetable` uses a Saturday).

The Moventis attribution in the API (`attribution`) reads "… · Recorreguts i horaris:
Generalitat de Catalunya" while the file is loaded.

### Yearly seasonal upkeep checklist

In June of each year, the operator publishes the summer service window notice (e.g. "HORARIS ESTIU <year>").
1. Check `/api/health` for `schedule.seasonOutlook`: starting 1 June, a warning (`Horari d'estiu <year> no configurat`) is published if the upcoming summer window is not yet configured.
2. Read the operator's summer notice from the portal or notice feed to find the exact service dates.
3. Add the dated window to the summer windows in `app/calendar.go` with its `source` description.
4. Run `node scripts/scrape_maresme_timetables.js --diff` to check that both directions of every line come from the same season, then build and vet the server.
5. Deploy the updated configuration.

### Yearly holiday upkeep

`src/data/holidays.json` holds the regional holidays and Mataró's two local days per year. The Generalitat publishes both as open data (Socrata, no key): `yf2b-mjr6` (regional, usually by spring) and `b4eh-r8up` (local days of every municipality by INE code, usually by December).

```bash
node scripts/update_holidays.js --check
```

reports any date the open data and the file disagree on (exit 1) and the years not published yet; without `--check` it adds published dates the file lacks (generic name, dataset as source) and never removes one. `--ine <code>` and `--years 2026,2027` choose another municipality or years. Review the diff, give new entries their proper name and legal source, and deploy.

### Holidays in the operators' files

Some timetables keep their weekday service on a public holiday. On 23 December 2026 the
Generalitat's had it on 8 and 25 December, Good Friday and Easter Monday (18 217 trips on
Christmas Day, against 5 116 on 1 January), and the AMB's and Girona's on the holidays more
than some weeks ahead. `app/holidayservice.go` compares each holiday with the others of the
same file, for the companies that left most of their trips as on a normal day:

- a weekday service that is off on two other holidays is taken off, and a Sunday service that
  is on in two others is put on: the line is marked `deduced`;
- a line left with a weekday service and nothing to compare it with is marked `unsure`;
- a company that changed most of its trips that day is left as it is, and so is a service it
  uses on other holidays (FGC's Saturday timetable).

A holiday on a Saturday has too few others to compare it with (three in a file of eighteen
months), and lines differ: on 26 December 2026 moventis.es had the Sunday timetable for the
C-10, where the file has the Saturday one, and the Saturday timetable for the N-81. The lines
known to run as on a Sunday are written down in `app/holidaysaturday.go`; add one only after
seeing its times for such a day at its operator. The file shares each service between lines of
several companies, so these lines get services of their own (`185080@C-10`).

It is done at the end of each import, and once more at start when the holidays or the method
changed (`[GTFS] <agency>: holidays worked out`; `app/holidaydb.go`), in the timetable's own
`calendar_dates`. What the operator published stays in `holiday_changes`, and the marks are in
`holiday_service`. Raise `holidayMethod` when the rule changes. The bundled
`gencat_casas.json` gets the same when it is loaded.

A marked line has a note on its board and its timetable (`holiday` in the answers), its rides
go under "Check before you go" in the planner when another route is sure, and its predicted
buses get no delay. A notice such as "Reducció horaris. Dijous 24 i dijous 31 de desembre"
(`app/reducednotice.go`) does the same for the lines it names on the days it names; a span of
days ("del 24 al 31") is not read. For 24 and 31 December and 5 January the files of TMB,
TRAM, FGC, Rodalies and the AMB have their own services; the Generalitat's has not.

### What Mataró Bus's timetable cannot know

`app/mataroday.go`. The times stay and a note says why they are not certain (`holiday.kind`):

- `season`: the summer timetable has other dates each year. From a week before to a week after the ones of
  past years, and until this year's are known (`summerWindows` in `holidays.json`, or the operator's
  notice), weekdays have the winter timetable with this note, and `seasonKnown` is false.
- `early`: on 24 and 31 December the last buses leave earlier. From 20:00, for a line without the
  operator's notice (`app/earlyfinish.go`) or a `lastDepartures` in `mataro_events.json`.
- `endsEarly`: the same with the notice. The boards have the right times and the timetable page says that
  its own are the usual ones.

In the planner such a ride goes under "Check before you go".

### The days and hours timetables go wrong on

`app/moments_test.go` asks for boards and journeys at 43 moments: midnight, the first and last departures,
the nights the clocks change, 24, 25, 26 and 31 December, 1, 5 and 6 January, Good Friday, 24 June, a
holiday of Mataró, August and 29 February 2028. It reads the timetable files by itself and compares: every
departure shown is in the file for that day, none is missing, and no bus that nobody saw is late. Add the
moment there when a date or an hour goes wrong.

### Timetables that end or have holes

At the end of each import (`writeWatch`, `app/timetablewatch.go`) every timetable is read to its
last day and two things are kept in its `gtfs_meta`: the last day of each line, and its holes. A
hole is an ordinary day on which a company's buses, trams, metro or trains (5 lines or more) have
no trip, or fewer than half of what the 8 nearest same weekdays have (`app/timetableholes.go`).
TMB's file of 21 December 2026 has no Saturday service for its 97 bus lines from 2 January: that
hole is in TMB's file, not in the import.

Where it is said, for the next 60 days:

- `/api/data-health`, in each entry of `gtfsFeeds`: `holes` (kind `none` or `few`, mode, company,
  lines, dates), `linesEnding` (lines that end in the next 14 days, before the rest) and `kept`;
- the log, once a day and when it changes: `[GTFS] WARNING <agency>: ...`;
- the *GPS & Health* tab of Dades in Frikibus mode, *Published timetables*.

None of it touches `/api/ready` or `/api/health`. For visitors:

| | List and map | Line and stop | Planner |
| --- | --- | --- | --- |
| the line's timetable has ended | "Timetable ended" | "ended on ..." instead of times (`noServiceToday.ended`) | not used |
| the whole timetable has ended | the same | its times, "only as a guide" | under "Check before you go"; after 30 days not used, and the operator is named (`leftOut`) |
| the day is a hole | | "no data for this day" (`timetableMissing`), `?` in the schedule | not used, and the operator is named (`leftOut`) |

**A new file that is much worse is not used** (`app/timetableguard.go`): half the lines or fewer,
half the trips or fewer, or seven days in a row without trips that ours has, over the next 14 days.
The old one stays for at most 14 days, or until the file is good again. `<agency>.kept.json` beside
the timetable says why; delete it together with the `.db` to take the new file at once. Nothing is
compared after a deploy that changes `gtfsImportFormat` or a feed's filters: the old timetable is not
made the same way, and the operator's file is used as it comes.

**A bundled timetable** (`src/data/gtfs/`) stands in while the operator's file is that much worse and
the bundled one has not ended. There are two. One is `moventis_sarbus.zip`, the 25 lines of Sant Cugat,
Valldoreix and Sarbus of the ATM's file of 21 December 2026, good until 17 March 2027. The file of the
next day came without them, though the buses still run to those times. Made with:

```bash
node scripts/bundle_timetable.js nap2059.zip SAB_ src/data/gtfs/moventis_sarbus.zip
```

The other is `emt_tarragona.zip`, the 19 lines that Tarragona has since 22 December 2026, good until 31
May 2027. The operator's file still had the old ones, so it is used while that file is of before the
change (`src/data/gtfs_cutovers.json`, reason `cutover`), whatever its size. It is made from what EMT
publishes of each line, a PDF with the times and a map with the path and the stops:

```bash
node scripts/build_tarragona_timetable.js <folder> <old.db> src/data/gtfs/emt_tarragona.zip   # its top says what goes in the folder
```

Newer files looked for on 23 December 2026, in the ATM's two files (NAP 2059 and 2060), the
operators' own on the NAP, the Mobility Database and the town councils: none for Terrassa (the NAP's
ended on 11 May 2026; the town's open data on 22 February 2025), Tarragona (31 December) or Reus
(4 January). Rubíbus' file covers six days and is made again every day, so it only warns when it has
stopped for three.

### What the operators' notices change

`app/noticeread.go` reads the notices of Renfe, FGC, AMB, Moventis and Sagalés. It only uses what is beyond
doubt; everything else is shown as text and changes nothing. `app/testdata/notices_20261223.json` has
the ones of 23 December 2026, and `app/notices_test.go` what must and must not be read from them.

- **Finished** (hidden everywhere): it only says that service is back; its train arrived half an hour
  ago, counting its delay; or the last day it gives, with its year, has passed. An old notice without an
  end is not finished: it is listed under its operator.
- **Order** (`app/noticelist.go`): each text once, with all its lines and stops; first what changes a trip
  made today (one train, a section, less service today or tomorrow, or a notice of the last 7 days).
  The page puts the open line and the starred ones before that.
- **Closed sections** (`app/noticeserve.go`): "servicio alternativo por carretera entre A y B" closes A-B
  on the tracks of the notice's lines, less the stretches it says have trains. A train of the timetable
  that goes through is marked `section` and offered under "Check before you go". The buses in the
  timetable are not touched and are labelled "Bus instead of train". It does nothing when a station cannot
  be told apart. On a stop's board where only some trains go through, those are marked (`mayNotRun`).
- **Closed stops**: a ride that gets on or off there, while the timetable still has it, is marked
  `stopClosed`. Closed and moved stops are said on the stop's board (`stopNotices`) and on the route.
  Moventis gives names and no ids: the page says that there is a notice about the stop, no more.
- **When**: from the day and hour the notice gives with its year ("a partir del 11 de gener de 2027 a les 7:00")
  to the last one it gives. With any other day, weekday or hour in it ("el dissabte", "de 10 a 14 h") it closes
  nothing: the stop's page only says that there is a notice. Neither do lifts, single trips, or a text that
  says something has ended. A notice without an end is believed for the next 30 days.

On 23 December this set aside the R13 and R14 trains between Sant Vicenç de Calders and Barcelona, which
Renfe's timetable has though the track is closed. For the R3 the timetable already has the buses.

### Service overrides for special days

Each year in `src/data/holidays.json` has a `serviceOverrides` list (empty today). An entry makes one calendar date use another day type's timetable, whatever the weekday or holiday calendar says:

```json
"serviceOverrides": [
  { "date": "2026-07-25", "dayType": "saturday" }
]
```

`date` is `YYYY-MM-DD` in Europe/Madrid and `dayType` is one of `weekday`, `saturday`, `sunday` (the day types of the timetable grid). `getServiceOverride` (`app/calendar.go`) is read first by `resolveDayType` (`app/schedlogic.go`), so an override wins over a holiday and over the weekend rule, and the day is then not reported as a holiday. It is keyed by the date of the instant being asked about and only chooses which existing grid is used: it adds no trips, so a night that needs trips the grid does not have (for example Les Santes after 22:00) cannot be created this way. Add an entry only when the operator has published that the day runs like another day type, quote its notice in the commit message, and do not guess: a wrong override moves every line's expected departures and the Observatori's delay matching for that day.

Yearly checklist, once the Ajuntament and the operator have published the dates (the 2026 local holidays are Fira, 25 May, and Les Santes, 27 July):

1. Les Santes (July): read the Ajuntament's "Afectacions de Mataró Bus" notice, decide whether any night needs an override (the Nit Boja and Castell de Focs nights are the usual ones), and on the Castell de Focs night check `/api/vehicles` for the special "Bus Focs" lines 10, 11, 12, which are shown as "Servei especial" with no timetable.
2. Fira (late May): the local holiday is already in `holidays.json`; check the notice for a changed service.
3. Tots Sants (1 November, a regional holiday): confirm it is in the year's `regional` list (it runs on the `sunday` grid) and read the operator's notice for the eve and the day.
4. Christmas: read the notice for 24, 25, 26 and 31 December and 1 and 6 January; add overrides only for dates that run unlike their usual day type.
5. Run `npm test`, then deploy.

### Dated diversions

`src/data/mataro_events.json` lists dated Mataró Bus diversions and stop closures (Les
Santes, Fira, Reis…). While an event's window is open, the server (`app/mataroevents.go`)
serves it as a notice of the same shape as Avanza's, with three more keys:
`"source": "calendar"`, `startsAt` and `confidence`. It goes into the line view (banner,
notice list) and `/api/disruptions`. Each stop id it lists is marked closed in that line's
view, with the additive key `divertedBy` and the label "Desviada". The events are added
where the server reads notices, never to the worker's Avanza list, so their text is never
parsed for dates and nothing reaches the history database.

Each event: `id`, `title`, `start` and `end` (Europe/Madrid local `YYYY-MM-DD HH:MM`, end
exclusive), `lines` (`"1"`…`"8"`; empty means a general notice), `stops` (Mataró Bus stop
ids from `data/cities/mataro/mataro_paradas.json`; empty when the notice names no stop),
`description` (as published, in Catalan), `source` (the notice's URL) and `confidence`
(`reported` from a search summary, `verified` once read on the official page). An event
with a bad window is skipped with a log line. The file is in the data-file format
(`node scripts/lib/dataJson.js src/data/mataro_events.json`) and is baked into the image,
so a change needs a deploy.

It is seeded with the 2026 Les Santes diversions from research report 10. They are line
level only: the notice's stop table could not be retrieved. Every year, read the
Ajuntament's avisos (mataro.cat/ca/actualitat/avisos) and add the year's events:

- Fira a Mataró (local holiday, late May);
- Les Santes (about 18–29 July; the notice comes out in mid-July): Dissantes, Gegantada,
  Barram, Nit Boja, castell de focs (the Bus Focs lines 10–12 show by themselves, see
  `ARRIBO_SPECIAL_LINES`);
- Tots Sants (1 November, Cementiri de Les Valls);
- Christmas to Reis (24 December – 6 January, including the 5 January Cavalcada).

Not done: the journey planner still only avoids the stops Avanza's notices cancel, not the
stops these events close.

### FGC series and occupancy (Geotren)

The FGC poller also reads FGC's open dataset `posicionament-dels-trens` (Geotren,
`https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/posicionament-dels-trens/records?limit=100`)
every 3 minutes (`app/fgcgeotren.go`). Per train in service it gives the unit type
(`tipus_unitat`: the series, 112, 113, 114, 115, 213…) and the occupancy FGC reports per car
(`ocupacio_<car>_percent`, cars MI, RI, M1, M2…). Its `ut` is the GTFS-RT vehicle id and its
`id` the trip id, so it joins exactly: 57 of 58 trains on 2026-11-24. `/api/trains` adds an
additive `unit` key to those trains: `series`, `occupancyPercent` (the mean of the cars),
`cars`, `observedAt` and `source: "fgc_geotren"`. A record older than 7 minutes is dropped.
The train popup shows "Unitat de la sèrie 112 · Ocupació segons FGC: 39%".

**Quota.** FGC allows 5 000 anonymous requests a day per address, counted from midnight UTC.
At its normal pace the poller would use about 4 610: positions every 30 s (2 880), trip updates
every 90 s (960), alerts every 5 min (288), Geotren every 3 min (480). `app/fgcbudget.go`
counts every request to `dadesobertes.fgc.cat` in `DATA_DIR/fgc_requests.json`, so a restart
does not forget them, asks every 3 min while no train runs and half as often while fewer than 6
do (about 3 850 a day in all), and slows every feed down by the same factor when the rest of the
day does not fit in what is left. What visitors ask (accessible routes) has 150 requests of its
own. A new FGC request must go through `rtFetch`, which counts it. When FGC refuses anyway, it
is left alone for 15 minutes and the line page says that its positions are missing.

## AMB Bus Metropolità

With `ARRIBO_AMB=1` (on in compose) and the GTFS-RT pollers (`ARRIBO_GTFSRT=1`), the
pollers follow the Àrea Metropolitana de Barcelona's buses (`app/amb.go`): 140 lines of
11 operators (TUSGSAL, Baixbus, Monbus, Moventis, Soler i Sauret, TGO, Aerobús…). Sources,
open and keyless:

- `https://www.ambmobilitat.cat/transit/trips-updates/trips.bin`: GTFS-RT trip updates,
  every minute (~260 KB; about 870 trips in the evening). Predicted arrival times per stop
  and a `vehicle` (fleet number), but no delays and **no positions**:
  `vehicle-positions.bin` does not exist.
- `https://www.ambmobilitat.cat/transit/alerts/alerts.bin`: service alerts. Their texts
  come as HTML; `ambAlertText` turns them into plain text.
- `https://www.ambmobilitat.cat/OpenData/google_transit.zip`: the static GTFS (8 MB, a
  six-day window, republished daily), imported by the daily timetable refresh. The import
  takes ~3 s, ~30 MB of memory, and gives a ~140 MB timetable under `DATA_DIR/gtfs/amb.db`.

What it gives: the lines in the catalog (group "AMB", mode "Bus", `positions: "none"`),
their line views (stops and paths from the GTFS, AMB alerts), and departures at each stop.
A departure counts as live when the trip's update names a bus whose next predicted stop is
at most 30 minutes away (`rtNoFeedRunningWindow`). Its delay is the predicted time against
the timetable (`delaySource: "timetable"`). AMB also lists trips that have not started yet,
up to two hours ahead; those stay on timetable times.

What it does not give:

- **Official positions.** The buses on the map come from the AMB app's unofficial GPS
  (`app/ambvehicles.go`, `ARRIBO_AMB_VEHICLES=1` and `AMB_API_KEY`); without it the map
  counter says "Sense posició dels busos (AMB)".
- **Dades history.** The source has `noHistory`: about 30 000 trips a day would add some
  750 000 stop-visit rows a day to the history database. Dades uses the
  samples in `live_delays/` (7 days). A trip only counts while its bus is
  running it: the feed keeps lost trips and gives them the next bus's times, which read as
  long delays (`ambRunningTrips` and `ambDelayCounts` in `app/amb.go`).
- **`/api/trains` and the rail planner.** These stay with the train operators.

The credit is "Àrea Metropolitana de Barcelona (dades obertes)", on the line view and the
departures.

## The preview at dev.arribo.cat

`https://dev.arribo.cat` runs the branch `dev` next to production, on the same
VPS. Every push to `dev` rebuilds and restarts only the preview
(`.forgejo/workflows/deploy-dev.yaml`). The full checks do not run there: they
run on the way to `main`.

- **Folder:** `/home/server/containers/apps-dave/arribo-dev`, project and
  container `arribo-dev`, from `deploy/dev/compose.yaml`. It has its own `.env`
  (`0640`: `ORS_*`, `NAP_API_KEY`, and the operator credentials for the `dev`
  live feeds — never committed) and its own `data/`, which started
  as a converted copy of production's. Nothing is shared with production except
  the Docker network `arribo_default`, through which the tunnel reaches both.
- **Cloudflare:** a second hostname on the tunnel `arribo-vps`, and a response
  header rule that sends `X-Robots-Tag: noindex, nofollow` for this host.
  Anybody with the address can open it. The zone's firewall rules apply to it
  too; the one that protects `/api/` lets a request through for its
  `Sec-Fetch-Site: same-origin` header or a referrer on `https://arribo.cat/`,
  so a `curl` needs that header, and browsers that do not send it (Safari
  before 16.4) get no data on the preview.
- **Live data:** Mataró, Rodalies, FGC, AMB arrival predictions, Rubíbus,
  Calafell (HIFE), Figueres and Monbus. Moventis, Sagalés, Girona, Reus, TMB,
  TRAM, the unofficial AMB positions, and the production operator pollers
  (`ARRIBO_LIO`, `ARRIBO_TMESA`, `ARRIBO_TUS`, `ARRIBO_MONBUS_GPS`,
  `ARRIBO_TEISA_LIVE`, `ARRIBO_TGO`, `ARRIBO_MASATS`, `ARRIBO_AUTOCORB`,
  `ARRIBO_MONTFERRI`, `ARRIBO_VALDARAN`, `ARRIBO_TARRAGONA_LIVE`,
  `ARRIBO_SOLER`, `ARRIBO_ALSA`) are off on the preview, because a second
  poller from the same address could get production blocked or collide with
  IP-scoped operator sessions. The history of those networks stops at the day of the
  copy, so they drop out of the reports.
- **Moventis, saved:** its Maresme lines (C-10 and the rest) are listed all the
  same, from files production saved (`ARRIBO_MOVENTIS_SAMPLE=1`,
  `app/moventissample.go`). Each deployment copies `moventis/static.json`,
  `moventis/schedules.json` and `live_speeds.json` from production's `data/`,
  which is only read. The lines, stops, paths, timetables and past speeds are
  real but old; there are no buses and no predictions, the operator is called
  "Moventis (mostra desada, no en directe)", and the program cannot ask
  moventis.es in this mode.

**Fresh data from production.** In the preview's folder; production stays up and
its file is only read:

```bash
P=/home/server/containers/apps-dave/arribo/data
docker run --rm --network none --user 1000:1000 -v "$P:/from:ro" -v "$PWD/data:/app/data" \
  arribo-dev:latest migrate /from/transit_history.db /app/data/fresh.db
docker compose stop
rm -f data/transit_history.db data/transit_history.db-wal data/transit_history.db-shm
mv data/fresh.db data/transit_history.db && docker compose up -d
```

That was for the old format. Production has had format 10 since 2026-12-22, so
make `fresh.db` with `scripts/history_backup.js backup` instead of `migrate`; the
other steps stay the same.

**Going back one version:** `docker tag arribo-dev:previous arribo-dev:latest &&
docker compose up -d`. **Switching it off:** `docker compose down`; to remove it,
also delete the folder, the images `arribo-dev`, the DNS record, the tunnel
hostname and the header rule.

## Vercel domain (proxy only)

The Vercel project for the `bad-amb-bus-tracker` domain does not run Arribo: the Go server, its polling, SQLite and SSE need the always-on VPS, and Vercel functions are short-lived with no persistent disk. `vercel.json` makes each deployment a proxy instead: no install or build (the build only writes an empty `.vercel-proxy/` output folder, so no stale copy of `public/` is ever served from Vercel), and every path is rewritten to the live app on the VPS (`https://arribo.cat`). Change that address there if the VPS moves.

Limits of the proxy:

- The VPS sees Vercel's addresses, not the visitor's: `TRUSTED_PROXIES` cannot list Vercel's changing egress ranges, so visitors behind the same Vercel address share the API rate limit (120 requests a minute) and the SSE cap (8 streams per address). A refused stream falls back to polling. Watch for 429s in the browser if the domain gets traffic.
- Vercel may close long-lived responses, so the live SSE stream can reconnect or fall back to polling more often than on the VPS address.
- Production deployments follow the Vercel project's production branch (normally GitHub `main`); other branches get preview deployments of the same proxy.

## Documentation checks and credentials

Run `node scripts/docs_check.js` for relative links and npm script references in the
current guides. Historical ARCHITECTURE prose is not a current contract. Active CI
workflows in `.github/workflows/ci.yml` (GitHub Actions) and
`.forgejo/workflows/deploy.yaml` (Forgejo Actions) run Go, Node, and documentation checks

### Host `.env` files and credential handling

All operator keys and Basic/SIRI credentials live strictly outside git in host `.env` files (mode `0640`):

| Environment | Host path on VPS | Compose file |
| --- | --- | --- |
| Production (`arribo.cat`) | `/home/server/containers/apps-dave/arribo/.env` | `compose.yaml` |
| Preview (`dev.arribo.cat`) | `/home/server/containers/apps-dave/arribo-dev/.env` | `deploy/dev/compose.yaml` |

- `.env.example` lists every supported variable name with blank values; `node scripts/docs_check.js` verifies parity between `compose.yaml`, `.env.example`, and this guide.
- **Quoting:** always single-quote `.env` values that contain `#`, `$`, or `%` (for example `TMESA_SIRI_ACCOUNT_KEY='…'`), because Docker Compose treats unquoted `#` as an inline comment and `$` as variable interpolation.
- **Reloading after `.env` edits:** Compose only reads `.env` at container creation, so run `docker compose up -d --force-recreate` in the target folder on the VPS (a plain `docker restart` does not reload updated `.env` values).
- **Local workstation:** keep any operator access notes untracked/excluded in `.git/info/exclude`; never commit credentials or use real values in tests.
automatically.

Credential values were removed from the agent guide and historical architecture.
This does not erase git history or remaining legacy source defaults. Review historical
exposure separately with the operator. No credentials were rotated, accounts changed,
history rewritten or production data replaced.

## Renfe long-distance feed (regional trains)

The Rodalies poller (`app/gtfsrtpoll.go`, `app/gtfsrtld.go`, only with `ARRIBO_GTFSRT=1`) reads, besides the commuter feed, `https://gtfsrt.renfe.com/vehicle_positions_LD.pb` and `trip_updates_LD.pb` (same host, no key, same licence and attribution; one request each per tick, so the cadence is the commuter feed's 30 s). They carry the Catalan regionals (R11, R13-R17, RG1, RL3/RL4, RT1/RT2) and some of them appear only there.

- **Matching.** LD trip ids (`<5-digit number><segment digit><date>`, label = the number, no route, no per-vehicle timestamp) are not in the Cercanías static GTFS. A train is kept only when its number matches a trip of the imported Rodalies timetable (the digits after `M` in ids like `5127M15916R11`) on a service date tried in order: the LD feed header's Madrid date, the day before (trains past midnight), then the date in the LD trip id (on 2026-11-24 that date was a day behind the trains it named, and the Cercanías timetable has one-day services, so it matched nothing). Renfe publishes one such id per day-type service, so the candidates are narrowed to the services active that day, and a number that still maps to different routes is dropped (an earlier date does not settle it). That gives the line and direction. Trains with no match (AVE, Avant, Alvia, Lleida/Zaragoza medium distance) are counted (`LDDropped`, in the `[GTFS-RT]` log line) and not shown.
- **Deduplication.** A number found in the commuter feed (by label or by static trip id) is skipped in the LD feed: the commuter entity wins because it has the line label, the platform and its own timestamp. Several LD entities with one number are one train.
- **Honesty.** An LD train has no timestamp of its own, so its position time is the LD feed's header time (`positionTimeSource: "feed"`), judged stale after 180 s like any other. `/api/trains` marks these trains with the additive key `feedVariant: "ld"`. The delay comes from the LD trip updates by number (`delaySource: "feed"`). A failure of the LD feeds is logged and kept in the snapshot (`LDErr`, `LDTripsErr`) and never affects the commuter feed.
- **Lag.** While the LD header is further behind the commuter feed's header than the stale window (180 s), no LD train is added and the `[GTFS-RT]` line says `long-distance feed <n> s behind the commuter feed: not shown`. On 2026-11-24 it was about 3 600 s behind, and the positions really were that old: trains in both feeds were 4-75 km from where the commuter feed put them. Watch that log line; LD trains appear by themselves once the feed catches up.
- **Fallback.** While the LD feed is that far behind, the regional trains come from Renfe's own web map (`appendVisorVehicles`, `feedVariant: "ld_visor"`, only with `ARRIBO_RENFE_MAP=1`), marked as unofficial and never written to the history. The log line counts them.
## Renfe AVE, Avant and long-distance trains (`ARRIBO_RENFE_LD=1`)

The source is `https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip` (no key, CC BY 4.0, no paths). Its routes are pairs of end stations, a train can appear twice and every field is padded, so `app/renfeldprep.go` writes ordinary GTFS before the importer reads it, once a day with the other timetables:

- **renfe_rodalies** gets the commuter zip plus the regional trains it lacks, each on the Rodalies line its itinerary makes certain (ids like `90000M15804R11`). Without the long-distance file the commuter zip is imported as it is.
- **renfe_ld** gets the other trains with a stop in Catalonia (Binéfar, Monzón, Nonaspe and Faió are in Aragon), one line per corridor (`AVL`, `AVG`, `AVT`, `AVEM`, `AVEA`, `AVEF`, `EM`, `ICN`, `ICS`) and `MDV`/`MDZ`/`MD` for regional trains of no Rodalies line. It waits for the Rodalies timetable.
- **No train twice.** Per service day, a train is dropped when Rodalies has its number, or (regional trains) another trip leaves two of its stations within 3 minutes: Renfe numbers many Lleida trains differently in the two files. Of copies of one number, the shorter goes; of portions that split or join, the second keeps only its own stretch.
- **Live.** The long-distance GTFS-RT feeds are read once for both operators (a 25 s shared answer). `renfe_ld` keeps the trains its timetable has, by number; positions are Renfe's, with the feed's time, and none is estimated.
- **Fares** are not given for these trains: ATM and Rodalies fares do not apply.
- **Planner.** AVE, Avlo, Avant and Intercity need a seat reservation: the page says so, at most three such journeys are added, and they never take the place of a local one.
- **Paths** (`src/data/renfe_ld_shapes.json`) run along OpenStreetMap's rails, high-speed trains preferring the high-speed lines; a pair with no way on the rails keeps the straight line, marked "from stops". Redo after Renfe adds a station:

  ```bash
  node scripts/ld_rail_shapes.js --zip google_transit.zip --cache /tmp/rails
  ```

- **Delays without `delay`.** Since 2026-12-18 Renfe's trip updates give only predicted times, without `delay` or `start_date`. The delay is then the predicted time against the timetable (`computed from the timetable` in the log line).
- **Not done.** LD delays are not in the trip-level delay map used by station boards (boards still show the timetable for those trips); cancellations in the LD trip updates are ignored; LD-only trains get no station visits, platform sightings or history rows from trip updates.

`src/data/renfe_fleet.json` is the static rolling-stock table (series, manufacturer, cars, length, seats, speed, accessibility, usual lines), from research report 02 section 4. All figures are marked unverified; series 470 is in service on R15/R17 (seen 2026-11-24). The server (`app/renfefleet.go`) reads it once and adds `usualSeries` (the series in service whose `usual_lines` include the train's line) to each Rodalies train in `/api/trains`; the train popup shows it as "Sèries habituals en aquesta línia: …. No se sap quina unitat fa aquest tren." When `ARRIBO_RENFE_MAP=1` (`app/renfemap.go`), regional trains seen in `flotaLD.json` get their actual coupled units (`unit`, enriched with `renfeSeriesSpecFor`), commuter trains get unofficial `nextVia`/`via` platforms when official GTFS-RT labels omit them, and `accesible` populates `wheelchairAccessible` — all labelled "font no oficial".

## Additional Catalonia networks (TRAM, TMB, Sagalés, TMG Girona)

Each runs as its own poller or GTFS-RT source with `noHistory: true` (never written to the persistent Mataró/rail history SQLite):

- **TRAM Barcelona (`app/tram.go`, `ARRIBO_TRAM=1`)**: requires `TRAM_CLIENT_ID` and `TRAM_CLIENT_SECRET` in `.env` (never committed). Polls Trambaix (`TBX.zip` + `networkId=1`, T1–T3) and Trambesòs (`TBS.zip` + `networkId=2`, T4–T6) via OAuth2 `client_credentials` token cache, and the GPS of each tram (`vehicleUpdate`) every 20 s; a tram is only estimated from its predictions while that call gives nothing (`app/tramgps.go`). Cites "Powered by TRAM Barcelona (https://opendata.tram.cat)" with the update date; no history stored due to deletion terms.
  **Delays at the first stop.** At a trip's first stop TRAM sends the tram's *arrival* at its terminus, 3 to 8 minutes before the scheduled departure, and the departure on time. Until 2026-11-24 the computed delay took that arrival, so every trip read early (Trambesòs medians of −8 min). Both the computed delay (`tripUpdateComputedDelay`) and station visits (`stuTimes`) now use the departure at a trip's first stop (`rtTimetable.originStop`). FGC sends the same time for both, so its data does not change.
- **TMB Metro & Bus (`app/tmb.go`, `ARRIBO_TMB=1`)**: requires `TMB_APP_ID` and `TMB_APP_KEY` in `.env`. Daily GTFS import (`api.tmb.cat/v1/static/datasets/gtfs.zip`, URLs never logged) provides Metro (L1–L5, L9N/S, L10N/S, L11, FM) and TMB Bus (105 lines). Single-call Metro iTransit (`itransit/metro/estacions`) polls every 30 s; TMB Bus stops query `itransit/bus/parades/{code}` on demand with a 20 s TTL cache (dropping `transit_namespace="amb"` duplicates when `ARRIBO_AMB=1`). With `ARRIBO_TMOBILITAT=1` the buses' trips, delays and estimated positions come from one open file a minute (`t-mobilitat.cat/opendata`, `app/tmobilitat.go`), placed along the timetable by `app/tripruns.go`; lines it lacks keep the stop predictions. Cites "Transports Metropolitans de Barcelona (TMB)" with the update date.
- **Sagalés (`app/sagales.go`, `ARRIBO_SAGALES=1`)**: unofficial public JSON (`sagales.com/es/real-time-bus/{id}/{dir}`), covering 279 Catalonia routes (`exprés.cat`, night `N70–N73`/`N82`/`N83`, urban, interurban; overridable via `ARRIBO_SAGALES_LINES`) with adaptive active-first polling (`900 ms + 0–250 ms` jitter, exponential backoff up to `60 s`). Static route metadata (line code/name/colour, both directions' stops, headsigns and encoded shapes, plus attempted-fetch flags) is cached atomically at `DATA_DIR/sagales/static.json`, reloaded at startup, refetched when older than 20 h, and stale alerts are never restored from disk. Gives real GPS (`postion` key), nearest-upcoming-stop delays, stops, and encoded polylines; geo-fences multi-variant code merges to 15 km; labelled "font no oficial".
- **Moventis NAP live networks (`app/lleida.go`, `app/moventisnaplive.go`, `ARRIBO_MOVENTIS_ALL=1`)**: official NAP static GTFS (`1579` Lleida, `1576` Sarfa, `1577` Costa, `1580` TCC; `NAP_API_KEY` in `.env`) paired with unofficial `moventis.es/api/json/GetTiemposParada/ca/{stopID}/{movLineID}/0` hub polling (45 s/stop for Lleida, 40 s/stop round-robin for Sarfa/Costa/TCC) and 60 s cached on-demand stop lookups. All requests serialize through `movLive` (`Crawl-delay: 10`, adaptive backoff on `"A"` placeholder or HTTP 429). Estimates bus positions from `"real":"S"` predictions only (labelled "font no oficial", `noHistory: true`).
- **Moventis Sarbus Vallès and Lleida interurban (`app/moventisvalles.go`, `app/moventisnaplive.go`, `ARRIBO_MOVENTIS_VALLES=1`)**: unofficial `moventis.es` `GetTrayectos` profiles (20 h atomic disk cache at `DATA_DIR/moventis/valles_static.json`) for 33 Vallès Occidental Sarbus interurban routes, 15 Sant Cugat del Vallès urban lines (`L1`–`L11`/`R9`/`PR`), and 4 Lleida interurban routes (`120`, `121`, `122`, `401`); matched interurban routes borrow official `gencat_bus` schedules, road shapes and stop-board fallbacks. Live ETAs come from `GetTiemposParada` on-demand stop boards (60 s cache, retaining `real:"N"` as timetable/`Horari`, falling back to `gencat_bus` or an empty HTTP 200) plus a bounded greedy set-cover hub poller (up to 12 hubs combined, at most 2 for Lleida interurban, interleaved into the NAP live poller). All requests share `movLive` (≥ 11 s + 0–2 s jitter, `Crawl-delay: 10`, 1–10 min backoff on `"A"` placeholders or HTTP 429); positions are estimated from `"real":"S"` predictions only, labelled "font no oficial", `noHistory: true`.
- **TMG Girona (`app/girona.go`, `ARRIBO_GIRONA=1`)**: static GTFS from NAP feed `1570` (`NAP_API_KEY` in `.env`) plus on-demand unofficial live stop predictions (`web2.girona.cat/appbus/cat/busos_json.php`, 20 s TTL cache, falls back to GTFS when "(sense informació)"). Labelled "font no oficial".
- **Rubíbus (`app/rubibus.go`, `ARRIBO_RUBIBUS=1`)**: static GTFS from NAP feed `2059` plus real GPS and predictions from the "Temps real" list of `rubi.avanzagrupo.com` (one request every 4 s, the same incomplete certificate chain as Mataró's portal, repaired with the vendored CAs). `[Rubíbus] N requests failed in a row` in the log means the website changed or refuses us. Labelled "font no oficial".
- **Calafell (`app/hife.go`, `ARRIBO_HIFE=1`)**: GPS of L1–L3 from the map of the operator's website (`www.hife.es/get-buses-location/{0201|0202|0204}`), one request every 8 s, every 5 min when no bus runs. It gives no bus number, trip or time: a delay is where the bus is against its trip in the timetable. Labelled "font no oficial".
- **Figueres (`app/figueres.go`, `ARRIBO_FIGUERES=1`)**: the minutes left at a stop of L1–L4, from the page the QR on its sign opens (`apps.fisersa.cat/bot/api/parada/arribades/<stop>`). Asked only when someone opens the stop, one request at a time, kept 20 s. `figueresStops` pairs our stops with Fisersa's numbers by place and name; a stop missing there shows its timetable. Never call that page's `parada/qr/` or `parada/nfc/`: they count a scan. Labelled "font no oficial".
- **Monbus (`app/monbus.go`, `ARRIBO_MONBUS=1`)**: departures of the stops in `app/monbusstops.go` from the operator's public "Temps real" pages, at least 5 s apart; a stop where a bus is being followed is asked every minute, the rest every 10 min. A trip is found by its line and start minute. Lines that have the AMB app's GPS keep it. Labelled "font no oficial".
- Log lines `[T-mobilitat]`, `[HIFE]` and `[Monbus]` `N requests failed in a row` mean that source changed or refuses us; the lines fall back to what they had before.
- **Reus Transport (`app/reus.go`, `ARRIBO_REUS=1`)**: static GTFS from NAP feed `1788` (`NAP_API_KEY` in `.env`) plus unofficial live stop predictions (`rtp.amersam.net/timetoarrival_real_time/{route}/{stopId}`, 25 s TTL cache). Labelled "font no oficial".

Full provenance ledger (endpoints, NAP IDs, licensing/official status, and confirmed static-only interior Catalonia operators): [docs/DATA_SOURCES.md](docs/DATA_SOURCES.md). How each provider and line is tracked: [docs/TRACKING.md](docs/TRACKING.md), written by `node scripts/tracking_inventory.js --url <server>`; run it again after adding or changing a source.

### Refreshing ATM GTFS-Fares v2 (`src/data/fares.json`)

```bash
NAP_API_KEY=... node scripts/import_atm_fares.js
# or from a local copy of NAP 2059:
node scripts/import_atm_fares.js --zip nap2059.zip
```

Imports the full 46×46 ATM Àrea de Barcelona sector matrix, Rodalies/FGC stop-to-sector mappings, priority-1 `ROD_Z1`/`FGC_Z1` boundary overrides (multi-trip only), and `STI_Barcelona` route membership while preserving the non-GTFS override layer (Mataró Bus own tickets, Aerobús, Airport Metro L9 Sud, and non-integrated exclusions such as Cremallera de Núria). Run `npm test` after every yearly January fare refresh.
