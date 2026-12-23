# Night 2 status

Read this first after an interruption. The task: `/home/some1sm/arribo-night/PROMPT_NIGHT.md`. Branch `night2` (worktree `/home/some1sm/arribo-night/v4`), started from `origin/dev` at `21850a6d` (six commits ahead of `main`: speed limits, company names, Tordera/Torredembarra). Pushed only as `git push origin night2:night2`.

A build of the starting point, to compare with: `/home/some1sm/arribo-night/night2/start/` (`arribo`, `root/`). Build another side with `kit/mkside.sh <checkout> <out>`.

An hourly watchdog (Gemini Helium, its own thread, scheduled task `5d3e0c57-9d14-4612-9f99-0f4423028be0`) wakes this thread if it stopped. When everything is finished: create `/home/some1sm/arribo-night/NIGHT_DONE`, and it deletes itself.

## Parts

| Part | State |
| --- | --- |
| 1. interface faults | done, merged; a fresh helper is walking the pages (`night2/review-ui/`) |
| 2. wrong data | done, merged |
| 3. lines we don't list | done but Renfe: branch `night2-renfe` finished (`cd59a5c3`), being reviewed and merged |
| 4. speed and memory | deploy time: `app/test.sh` written; the rest not started |
| 5. planner | branch `night2-planner`, helper working |
| 6. a week of delays | done; the six faults a fresh review found are fixed (`3a4bc8db`) |

## Next

- `app/test.sh` into `deploy.yaml` (both Go jobs) and the guides.
- Merge `night2-renfe`, then `night2-planner`; a fresh review of both, and of part 4.
- Part 4: memory of the search catalogue; slowest first requests on the real history; 1,500 routes on a slow phone; L3 on slow 4G; theme and language change; why `/plan` and `/dades` start later than before the rewrite. One measurement at a time, with no helper running.
- Whole checks: race test, `npm test`, `compare/run-all.sh`, browser old against new.
- `NIGHT_REPORT.md`, then `NIGHT_DONE`.

## Decisions

- Helpers of different parts work at the same time; the branches are merged in the order of the parts.
- The delays of a week live in small files, one per operator and day, outside the history database (`app/livedelayarchive.go`). The old file is kept as `live_delays.before-archive.json`, and `arribo delays-export` writes the old format back.
- Reports list operators with equal figures by name. Before, their order was random at each request.

## Failed or left out

- The home helper found that "the filter is forgotten" was not a fault: it is in a cookie.
- `docs/TRACKING.md` has counts from a running server: make it again against production after a deploy.
