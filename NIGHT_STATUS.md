# Night status: a planner that gets you anywhere

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/2-PLANNER.md` with `COMMON.md`. Branch `planner-anywhere` (worktree `/home/some1sm/arribo-night/planner-anywhere`), on top of `true-times` (`631c0994`). Pushed only as `git push origin planner-anywhere`.

Work files (not in git): `/home/some1sm/arribo-night/work2/`. `mk.sh` builds `net/`; `off.sh <time> <command>` runs the old planner on 3902 and the new one on 3903 from the same binary, offline, with real timetables and a frozen clock; `chk.sh` the 290 trips, `towns.sh` the 400 pairs, `go.sh '<regex>'` the Go tests.

| Part | State |
| --- | --- |
| 1. the truth to compare with | done |
| 2. more than one change | the search works and wins on both sets, behind `ARRIBO_JOURNEYS=1`; Mataró's own buses still to join |
| 3. changes you can trust | to do |
| 4. what people ask | to do |
| 5. speed | to do |

## Decisions

- RAPTOR in rounds, over one packed timetable of all operators (about 8 MB), with the least possible time to the destination worked out first: everything that cannot arrive in time is left out at once.
- A connection scan in time order is the comparison (`scripts/planner_truth.js`): simple, slow, and written apart from the server's code.
- TMB gives times for the main stops only. The others are worked out by distance and said to be approximate; before, those stops could not be used at all.
- A journey twice as long as the quickest (plus an hour) is not shown: nobody wants a night at a station.
