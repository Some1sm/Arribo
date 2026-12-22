# Night 2 status

Read this first after an interruption. The task: `/home/some1sm/arribo-night/PROMPT_NIGHT.md`. Branch `night2` (worktree `/home/some1sm/arribo-night/v4`), started from `origin/dev` at `21850a6d` (six commits ahead of `main`: speed limits, company names, Tordera/Torredembarra).

A build of the starting point, to compare with: `/home/some1sm/arribo-night/night2/start/` (`arribo`, `root/`). Build another side with `kit/mkside.sh <checkout> <out>`.

An hourly watchdog (Gemini Helium, its own thread, scheduled task `5d3e0c57-9d14-4612-9f99-0f4423028be0`) wakes this thread if it stopped. When everything is finished: create `/home/some1sm/arribo-night/NIGHT_DONE`, and it deletes itself.

## Helpers (Claude Sonnet 5.6, each with its own checkout and branch)

| Branch | Area | State |
| --- | --- | --- |
| `night2-home` | part 1: home and line page faults, map | running |
| `night2-dades` | part 1: Dades, planner page, texts, 200% | running |
| `night2-names` | part 2.2 names, 2.5 old codes | running |
| `night2-lines` | part 3 research, `catalogue_gaps.js` | running |

Their brief: `/home/some1sm/arribo-night/night2/HELPER_BRIEF.md`. If one stopped at a limit, look at its last commit and start it again with the same task.

## Done

- 2.1 FGC's requests are counted across restarts and never run out (`app/fgcbudget.go`), and the line page says when positions are missing.

## Next

- 2.3 stops far from their path, 2.4 timetables above the legal speed, limits for FGC and the TRAM (lead).
- Merge the helpers' branches after review, then the browser check of parts 1 and 2.
- 3: add the lines the research finds. 4: speed and memory. 5: planner. 6: a week of delays.

## Decisions

- Helpers of different parts work at the same time; the branches are merged in the order of the parts.

## Failed or left out

Nothing yet.
