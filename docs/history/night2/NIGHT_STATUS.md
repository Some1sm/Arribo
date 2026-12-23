# Night 2 status

Read this first after an interruption. The task: `/home/some1sm/arribo-night/PROMPT_NIGHT.md`. Branch `night2` (worktree `/home/some1sm/arribo-night/v4`), started from `origin/dev` at `21850a6d` (five commits ahead of `main`: speed limits, company names, Tordera/Torredembarra). Pushed only as `git push origin night2:night2`.

Builds to compare: `/home/some1sm/arribo-night/night2/start-musl/` (starting point) and `x-musl/` (now). An hourly watchdog (Gemini Helium, scheduled task `5d3e0c57-9d14-4612-9f99-0f4423028be0`) wakes this thread if it stopped; it deletes itself once `NIGHT_REPORT.md` and `/home/some1sm/arribo-night/NIGHT_DONE` exist.

## Parts

| Part | State |
| --- | --- |
| 1. interface faults | done, reviewed, fixed |
| 2. wrong data | done, reviewed, fixed |
| 3. lines we don't list | done, reviewed, fixed |
| 4. speed and memory | done, measured, reviewed, fixed |
| 5. planner | done, reviewed, fixed |
| 6. a week of delays | done, reviewed, fixed |

## Next

The six parts are done and checked; the result is in [NIGHT_REPORT.md](NIGHT_REPORT.md). The memory list ([docs/RAM_HANDOFF.md](../../RAM_HANDOFF.md), section 3a) is done too. What goes live is decided by the owner of the repository.

## Decisions

- Helpers of different parts work at the same time; the branches are merged in the order of the parts.
- The delays of a week live in small files, one per operator and day, outside the history database (`app/livedelayarchive.go`). The old file is kept as `live_delays.before-archive.json`, and `arribo delays-export` writes the old format back.
- Reports list operators with equal figures by name. Before, their order was random at each request.
- The fonts are served by us: no page asks Google for anything.
- The home search asks for no streets (it never showed them): `/api/search/stops?q=…&streets=0`. Two web tests that pin that address were updated; they are as strict as before.
- Overview paths are rounded to a grid of 9 m, inside the 25 m they are already simplified to.
- A typed place name stands for one place, the one nearest the address found; "Girona" was a metro station of Barcelona.
- Trains with a booked seat and buses that only the Generalitat's timetable has go in a list of their own (`toCheck`), so they never replace a journey that is sure.
- The timetables carry wider indexes (+22% disk) so that a search never opens the tables.
- The home page starts its map before drawing the list of lines, at most 100 ms.

## Failed or left out

- From the memory list: R7, R17, R21, W3, W5 brought nothing or made something worse; the figures are in section 3a.
- "The filter is forgotten" was not a fault: it is in a cookie.
- `docs/TRACKING.md` has counts from a running server: make it again against production after a deploy.
- `GOGC=40` and loading fonts at low priority brought nothing: undone.
