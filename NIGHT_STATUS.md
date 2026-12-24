# Night status: live buses, and how right our times are

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/3-LIVE.md` with `COMMON.md`. Branch `live` (worktree `/home/some1sm/arribo-night/live`), on top of `planner-anywhere` (`62a8fbaa`). Pushed only as `git push origin live`.

Work files (not in git): `/home/some1sm/arribo-night/work3/`. `keep.sh "<end>"` keeps the tunnel to the live container (127.0.0.1:3950) and the recorder `rec.mjs` up; it writes `rec/<day>/<HHMM>.json.gz` every minute: `/api/moventis`, `/api/trains`, `/api/fleet/live` and the 20 stop boards of `boards.json`. Log: `rec.log`. Started Thursday 24 December 2026, 06:02 (a working day, with an early end in the evening).

| Part | State |
| --- | --- |
| 1. measure the error | in the server and on the sources page; recording goes on |
| 2. better arrival times | in the server; checked again at 8:00, 9:00 and 10:00 |
| 3. delays from the GPS we have | in the server; same trip and delay as Sagalés' own, middle difference 0.6 min |
| 4. live sources for timetable-only lines | done: Abrera and Esparreguera; results in DATA_SOURCES.md, section 3; emails in docs/requests/ |

Next: inventory of the live site from 7:31 (`tracking_inventory.js`), sweep of all Monbus stops, the errors again in the rush hour, comparison old and new (`work3/cmp.sh`), race test, screenshots, NIGHT_REPORT.md.

## Found

- **AMB delays on the map are often another trip's.** The feed names a bus on its present trip and its next ones; `ambLiveTripMap` keeps whichever comes last out of a Go map. In the first 10 minutes recorded, 91 of 648 minute-to-minute steps jumped by more than 4 minutes (L82 bus 1400 "30 min late" while it ran to time). Dades already leaves those out (`ambDelayCounts`), the map and the boards do not.
- **Nothing follows the 46 lines of Sarbus Vallès** (`moventis_valles`): the published Sarbus timetable shrank to one line, they moved to that name, and `busSpeedAgencies` only has `moventis_sarbus`. No next stop, no speeds, no delays, though they have GPS.
- C-10 (one way), C-18, C-21 and about 25 more directions cannot be placed on their road (`placeStops` gives up when two stops are out of order), so they have no speeds and no next stop.

## Decisions

