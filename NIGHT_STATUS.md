# Night status: live buses, and how right our times are

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/3-LIVE.md` with `COMMON.md`. Branch `live` (worktree `/home/some1sm/arribo-night/live`), on top of `planner-anywhere` (`62a8fbaa`). Pushed only as `git push origin live`.

Work files (not in git): `/home/some1sm/arribo-night/work3/`. `keep.sh "<end>"` keeps the tunnel to the live container (127.0.0.1:3950) and the recorder `rec.mjs` up; it writes `rec/<day>/<HHMM>.json.gz` every minute: `/api/moventis`, `/api/trains`, `/api/fleet/live` and the 20 stop boards of `boards.json`. Log: `rec.log`. Started Thursday 24 December 2026, 06:02 (a working day, with an early end in the evening).

| Part | State |
| --- | --- |
| 1. measure the error | recording |
| 2. better arrival times | to do |
| 3. delays from the GPS we have | to do |
| 4. live sources for timetable-only lines | to do |

## Decisions

