# RAM audit handoff

Written 2026-12-23, about 10:15, by the chat "Project RAM usage optimizations", for the chat
"Database, UI and bus locations" (branch `night2`) and anyone who continues.

- **The audit chat changed no code.** It only measured and read. It will not start on anything below unless David asks it to.
- The audit was done on `main` (`405257e8`). Every item was then checked against `night2` (`9f08bb47`), which had already fixed
  several of them. **Section 2 is what is done; section 3 is what is left.**
- File and line numbers are those of `night2` at `9f08bb47`.
- To avoid overlap: before starting an item, put your chat's name in its *Owner* cell. Empty means free.

## 1. Where memory stands

Same test for each: a copy of production's data, no network (so no live feeds), about 38 requests, two runs. Anonymous memory in MiB.

| | Settled after the requests | Highest | Live Go heap |
| --- | --- | --- | --- |
| `main` | 161, 163 | 246, 255 | 98 MB |
| `night2` | 119, 130 | 165, 181 | 62 MB |
| `night2` + R1 below | 93, 99 | 138, 140 | 62 MB |

Production (`main`) that morning: 190–220 MiB anonymous, highest 295 MB, limit 600 MiB, no out-of-memory kills.

**Limits of these numbers.** Live feeds were off, so structures that only fill with live buses are missing from them. They were
taken about 45 s after the start, when all 19 timetable databases are still open; idle ones close after 2 minutes.

## 2. Already done on `night2`: do not redo

| Audit finding on `main` | Done by |
| --- | --- |
| Live-delay samples kept 7 days in memory (72 B each, 25 MB and growing to about 38) | `f269d178`: hourly files in `app/livedelayarchive.go`; only recent rows stay in memory |
| Moventis delays rebuilt on every new observation at the 10,000 cap | `f269d178`, `app/moventisdelayarchive.go` |
| 18.8 MB `live_delays.json` rewritten every 5 minutes | `f269d178` |
| Route points at 16 B each | `df017b8a`, `app/packedpath.go` (8 B) |
| Stops and stop names copied for every line; spare room in lists | `33ab036b`, `77a9eeed`, `app/sharedtexts.go` |
| Sagalés catalogue: spare capacity and repeated names | `33ab036b`, `df017b8a` |
| Month report and 30-day incidents: large temporary copies | `77a9eeed`, `df017b8a`, `4281d58a`, `0721f94d` |
| Planner rides allocated anew for each search | `eb87131d`, `app/railplan_bufs.go` |
| Many visitors building the map routes at the same time | `33ab036b` (not in the audit) |

The planner was rewritten on `night2`. The audit's planner peak figures (45–55 MiB per search) are from `main` and no longer apply.

## 3. Still open on `night2`

*Evidence:* **N** = measured on `night2`; **M** = measured on `main`, and the code is the same on `night2`; **C** = computed from
counts and sizes; **G** = guess.

### Do first: small, and the JSON answers stay the same

| Id | Owner | Where | Problem and change | Saves | Evidence |
| --- | --- | --- | --- | --- | --- |
| R1 | Database, UI and bus locations | `app/rttimetable.go:42` | Each of the 19 timetable databases may keep 2 MB of pages that the kernel caches too. `cache_size(-2000)` → `-256`. | About 28 MiB settled and 34 at the highest with all 19 open. In production about 12–17, if 10–14 stay open. | N; production G |
| R2 | Database, UI and bus locations | `app/server.go:216`, `2853`, `2876`, `2886`, `2908`, `2723` | Analytics caches are limited by number of entries (64, 32, 64, 40, 24), and **an expired entry is never freed**. Every `hours` value from 1 to 168 is an entry. Drop expired entries on insert and on a timer, and add a limit in bytes. | About 11 MB after normal use (M). Worst case: 30 requests to `/api/analytics/network?hours=N` took live heap from 53 to 125 MB and it stayed. 64 entries would be about 150 MB. | N |
| R3 | Database, UI and bus locations | `app/planner.go:448-456` | The candidate cache keeps 32 searches of any size. A vague text such as `from=a&to=n` matches most stops. Do not cache more than about 2,000 candidates. | Normal use: about 0. One such search kept 10 MB (N). Worst case on `main`: about 150 MB (C). | N, C |
| R4 | Database, UI and bus locations | `app/compress.go:61-68`, `105` | Idle compressors are never freed (4 brotli, 4 gzip, 1 deflate). The cache of compressed answers has no age limit. Keep 2 of each, brotli window 16, drop after a minute idle; cache 2 MB, 10 minutes. | 3–5 MB (G), up to 7 (M), plus up to 4 when the cache is full (C). Answers get 1–2% bigger. | M, G |
| R5 | Database, UI and bus locations | `app/tracker_stops.go:1036` | Stop boards last 35 s but are only swept above 200. Sweep on each insert. | About 5 MB with 200 boards | M |
| R6 | Database, UI and bus locations | `app/memtrim.go:38` | The trimmer looks only at memory already free, not at garbage waiting for the next collection. Also act when `/memory/classes/heap/objects:bytes` exceeds `/gc/heap/live:bytes` by 8 MiB. | 5–20 MB in production (G). Offline on `main`: 179 → 163. Does not lower peaks. | M, G |
| R7 | Database, UI and bus locations | `app/gtfsrtpoll.go:619` | Every operator builds its line profiles at the same time at start. One at a time, with a collection after each. | Highest at start: 197 → 167 on `main`. Measure again: `night2` changed the start. | M |
| R8 | Database, UI and bus locations | `app/gtfsimport.go:309` | The import sorts its indexes in `/tmp`, which is RAM in `compose.yaml`. Set `SQLITE_TMPDIR` to the data folder, as `app/historymigrate.go:86` does. | 47 MB (TMB) and 35 MB (Gencat) during the daily import. The wider indexes on `night2` may need more. | M |
| R9 | Database, UI and bus locations | `app/tripruns.go:118`, `app/rttimetable.go:111` | Every TMB trip adds 4 texts to `names`, although `tripBook` already keeps the trip; it fills to 50,000. Read the four fields in one uncached query. | 0–5 MB, rising through the day (live only) | M |
| R10 | Database, UI and bus locations | `app/tripruns.go:81` | `keep` forgets old trips but never their patterns. Drop those no kept trip uses. | 2–4 MB typical (G); up to 4.0 TMB and 3.4 Monbus after a full day (live only) | M, G |
| R11 | Database, UI and bus locations | `app/busspeeds.go:509` | Buses not seen for a long time are only forgotten above 5,000, and each one holds an old path. Forget them on every run. | Up to 2 MB, plus old paths of 0–6 (live only) | M, G |
| R12 | Database, UI and bus locations | `app/geo.go:885`, `961-967` | One entry per vehicle and poll for 20 minutes, though AMB's vehicles share one time per poll. Keep one per time. | About 2 MB (live only) | C |
| R13 | Database, UI and bus locations | `app/siri.go:100` | Stop answers are useless after 10 minutes but stay until there are 256. Drop expired ones on write. | 0.5–3 MB (live only) | G |

### Later: larger changes

| Id | Owner | Where | Problem and change | Saves | Evidence |
| --- | --- | --- | --- | --- | --- |
| R14 | Database, UI and bus locations | `app/busspeeds.go:73`, `app/speeds.go:57-67` | **Will grow about five times.** The measured speeds started on 2026-12-22 and keep 5 weeks. The key is five texts (88 B). Use small ids (12 B) and store the sums in place. | From about 20 MB to about 7.5 once full; it holds 4.2 MB today | N today, C full |
| R15 | Database, UI and bus locations | `app/busspeeds.go:164` | `save` builds every row as `[7]any`, then the whole JSON text, every 15 minutes. Write it row by row. | Peak of about 35 MB at 5 weeks | M (simulated) |
| R16 | Database, UI and bus locations | `app/busspeeds.go:288-294`, `app/tripruns.go:146`, `app/speeds.go:167` | Each line or trip in use unpacks its own copy of the path at 24 B a point. Share it, or simplify it first. | 3–5 MB (live only). Simplifying moves distances by some metres. | M, C |
| R17 | Database, UI and bus locations | `app/catalogsearch.go:131` | About 20,000 stops, each with its own small list. One array of stops, one of lines, one sorted index of cells. | About 2.7 of 6 MB. The order of results must not change. | C |
| R18 | Database, UI and bus locations | `app/usualdelay.go:45` | Key of texts (72 B); small ids. Its refresh every 6 hours also peaks at 14 MB. | 1 MB now, 3 later | C, M |
| R19 | Database, UI and bus locations | `app/moventisgencat.go:77` | 40 B per published departure, repeated per direction. Small indexes instead. | About 1.8 MB (live only) | C |
| R20 | Database, UI and bus locations | `app/ambvehicles.go:1441` | 1,076 buses each keep a ready list of 37 keys and values. Build it when it is written. | About 1.3 MB. The order of keys must stay. | C |
| R21 | Database, UI and bus locations | `app/historydb.go:258` | Up to 4 heavy reports run at once. Allow 2. | Peak 40–50 MB on `main`; the reports are lighter on `night2` | G |

Small ones, under 1.5 MB each:

- `app/railroutes.go:130`: `gzipBytes` returns a list with spare room.
- `app/flightrecorder.go:301`: the worker's 60 past positions per bus seem to have no reader.
- `app/walkgeo.go:62`: expired walks stay.
- `app/internal/sqlitec`: every connection keeps a 64 KB row buffer.
- `app/server.go:2549`: `/api/line/<anything>/stats` remembers lines that do not exist.
- `app/atomicfile.go:104`: `json.NewEncoder` holds the whole document before writing it, despite the comment above it.
- `GODEBUG=memprofilerate=0` in `compose.yaml` saves 1.5–2 MB; remove it to take a heap profile.

## 3a. What became of each item

Done on branch `night2` on 2026-12-23 by "Database, UI and bus locations", from `4b76a646` on. Nothing of it is live yet.
Same data and requests for the three columns, no live feeds, then the worst cases of the audit. Anonymous memory in MiB:

| | `dev` (before the night) | `night2` before this list | `night2` now |
| --- | --- | --- | --- |
| After the start | 127 | 109 | 95 |
| After the home page's requests | 160 | 118 | 107 |
| After 42 planner trips | 253 | 197 | 189 |
| After the reports, 35 s later | 166 | 115 | 126 |
| 30 network reports with other `hours`, 35 s later | 199 | 171 | 114 |
| After 4 vague searches, 130 s later | 202 | 130 | **98** |
| Highest of all | 301 | 250 | **200** |

One run of each; the last column is the higher of two. Runs of the same build differ by up to 25 MiB at a step, which is all there is
to "35 s later". The official test of this branch (many visitors at once, highest figure, three runs): 101.4, 102.2 and 104.8 MiB before
this list, 96.9, 97.5 and 98.3 now.

| Id | Result |
| --- | --- |
| R1 | Done with 1 MB, not 256 KB. 256 KB made the planner 11% slower; 512 KB 3-4%, and one search 7 ms. With 1 MB it is 0.6% and the memory falls by 15–35 MiB of the 20–50 that 256 KB gives. |
| R2 | Done (`app/responsecaches.go`): dropped on insert and every 30 s, at most 8 MB per cache. The largest real report counts as 2.2 MB. |
| R3 | Done differently: not keeping a vague search made repeating it 30% slower, so the last one is kept, for one minute. |
| R4 | Done but for two parts. The brotli window stays, so answers do not grow; the cache of compressed answers keeps its 6 MB but forgets after 10 minutes. |
| R5, R6, R8, R12 | Done as written. |
| R7 | Not needed: on `night2` the highest figure of the start is within a few MB of the settled one. |
| R9, R10, R11 | Done. Live only, so measured with recorded and generated data. |
| R13 | Done on a timer: a test wants the insert to leave expired answers until there is no room. |
| R14, R15, R16 | Done (`app/busspeedsums.go`). The file keeps its format; paths are shared, not simplified, so no distance moves. |
| R17 | Left out: on the real catalogue the index is 3.8 MB, not 6, and the packed one saved 40 KB. |
| R18, R19, R20 | Done: 1.1 MB; 10.5 → 5.9 MB with every stop asked; 2.2 → 0.9 MB. |
| R21 | Left out: with 2 readers instead of 4 the peak falls 4 MiB, inside the noise, and some runs take twice as long. |
| R22 | Done: `go-race` waits for `go`. |
| B1, B3 | Fixed (`app/sagalesrun.go`). |
| B2 | Fixed: the worker survives a hidden map. |
| W1, W2, W4 | Done. Canvases of the home page after a line: 31.1 → 16.5 MiB on a phone, 121.6 → 63.2 on a laptop. |
| W3, W5 | Left out: dragging the map showed more blank edges, and W5 kept one tile fewer, not 10 MB. |
| Small ones | `gzipBytes`, walks, row buffer, unknown lines and `memprofilerate` done. The 60 past positions do have a reader (`getVehicleTrail`). `json.NewEncoder`: comment corrected, no change in memory. |

## 4. Bugs found on the way (fixed, see 3a)

| Id | Owner | Where | Bug | How sure |
| --- | --- | --- | --- | --- |
| B1 | Database, UI and bus locations | `app/sagales.go:650`, `917` | When a line's data gets old, refreshing direction 0 sets the `FetchedAt` that both directions share. Direction 1 then looks fresh and keeps its old stops and path. Keep one time per direction. | Read in the code, not run |
| B2 | Database, UI and bus locations | `web/src/map/routeWorker.ts:31`, `web/src/map/networkRoutes.ts:61`, `106` | Opening a line shrinks the hidden map to 0×0; `transferToImageBitmap` fails on that size and the route worker is dropped until the page is reloaded. About 1,500 routes are then drawn on the main thread. In `ask()`, when the size is 0, set the canvas to 0×0 and return. | Seen in Chrome on `main`; same code on `night2`, not run there |
| B3 | Database, UI and bus locations | `app/sagales.go:1137-1138` | The daily refresh publishes and saves the whole catalogue every 15 answers or 30 s: 350–500 MB of garbage, and it empties the route caches each time. Publish only when something changed; save once at the end. | Measured per round on `main` |

## 5. The visitor's browser

No leak that grows. Nearly all of a tab's memory is pictures: canvases, bus drawings and map tiles. None of this changes the server's
memory. Measured on `main`; these lines are the same on `night2`.

| Id | Owner | Where | Change | Saves per tab |
| --- | --- | --- | --- | --- |
| W1 | Database, UI and bus locations | `web/src/map/networkMap.ts:80` | Mataró's few buses have a full-screen canvas of their own. Crop it to them, or 0×0 when none shows. | 9 MB of pixels on a phone, 31 on a laptop |
| W2 | Database, UI and bus locations | `web/src/map/vehicleCanvas.ts:47` | One drawing per line label, though the label only shows from zoom 13. Leave it out of the key below that. | 998 → 249 drawings, about 20 MB at worst |
| W3 | Database, UI and bus locations | `web/src/map/networkMap.ts:78-80` | Canvas padding 0.15 → 0.1. | 4 MB phone, about 14 laptop |
| W4 | Database, UI and bus locations | `web/src/map/lineMap.ts:197` | The line map keeps its canvas after going back to the home page. | 7 MB phone |
| W5 | Database, UI and bus locations | `web/src/map/base.ts:35` | `keepBuffer` 2 → 1 on phones. | Up to 10 MB |

## 6. The server machine

- **Deploys need far more memory than the app.** On `main`, building the Go tests took 2.6 GB, and 2.3–2.4 GB with the race detector. `go` and
  `go-race` both wait only for `changes` in `.forgejo/workflows/deploy.yaml`, and the runner does two jobs at once, on a machine with 3.9 GB. `night2` made the tests
  faster but kept that order. Making `go-race` wait for `go` avoids the overlap and makes a deploy longer. (R22, owner: Database, UI and bus locations)
- **The preview (`arribo-dev`) uses about 150 MB.** Stopping it when nobody uses it frees all of that; the next push to `dev` starts it.

## 7. Checked and not worth doing

| Idea | Why not |
| --- | --- |
| Lower `GOGC` (25 or 35) | 0–7 MiB for 10% more CPU |
| Lower `GOMEMLIMIT` | At 140 MiB the peak fell from about 250 to 198 but the settled figure did not; in production that is below normal use |
| Lower the 600 MB limit, or shrink the page cache | The cache (90–140 MB) is given back when needed. The 623 MB peak is that cache. |
| Another memory allocator | The current one gave everything back when the databases closed |
| `mmap_size` for the timetables | About 3 MB better than R1, but it raised the highest figure and turns a disk error into a crash |
| Closing idle timetables sooner (5 s) | Same gain as R1 at start, but live feeds would keep reopening them |
| Huge pages | Set to `always` on the server, but only 8 MB of the app uses them |
| Smaller statement cache, `GOMAXPROCS=2` | No measurable change |

## 8. How to measure

Never against production or the providers: an isolated copy with no network uses no quota.

1. Build with `app/build.sh`, without `-s -w`, so profiles show names.
2. Copy production's `data/` (read only, without `transit_history.v9.db*`) and give each run its own copy.
3. Run it with `--network none -m 600m`, compose's environment with dummy keys, and `ARRIBO_PPROF=127.0.0.1:6060`.
4. Read `anon` in the container's `memory.stat`, not `docker stats`. Wait at least 2 minutes after the start to see the figure
   without idle timetables. Two equal runs differ by about 2 MiB on `main` and up to 11 on `night2`.
5. For the heap, `curl '127.0.0.1:6060/debug/pprof/heap?gc=1'` from a container that shares its network.

The scripts used are in the audit chat's temporary folder and will disappear with a reboot:
`/tmp/claude-1000/-home-some1sm-Coding-arribo/ff028064-e8b4-4a36-9925-0cd0871da702/scratchpad/scripts` (`variant2.sh`, `load.sh`, `worst.sh`).

## 9. Not checked

- Anything with live feeds on. Items marked *live only* need a run on the preview to confirm.
- How many timetables stay open in production, which decides what R1 is worth there.
- The planner's memory on `night2` in detail, the planner page and the bus tabs of Dades in the browser, and Safari.
