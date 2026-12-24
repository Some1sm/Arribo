# Night status: a planner that gets you anywhere

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/2-PLANNER.md` with `COMMON.md`. Branch `planner-anywhere` (worktree `/home/some1sm/arribo-night/planner-anywhere`), on top of `true-times` (`631c0994`). Pushed only as `git push origin planner-anywhere`.

Work files (not in git): `/home/some1sm/arribo-night/work2/`. `mk.sh` builds `net/`; `off.sh <time> <command>` runs the old planner (`oldnet/`, branch `true-times`) on 3902 and this branch on 3903, offline, with real timetables and a frozen clock; `chk.sh` the 290 trips, `towns.sh` the 400 pairs, `go.sh '<regex>'` the Go tests.

| Part | State |
| --- | --- |
| 1. the truth to compare with | done |
| 2. more than one change | done: the search is the only planner outside Mataró, the old one is deleted |
| 3. changes you can trust | done, reviewed; its report notes are below |
| 4. what people ask | done; being checked. Report notes below |
| 5. speed | to do |

## Part 3, for the report

- Production's walks have been straight lines since 24 November: the walking service moved (api.openrouteservice.org answers 410). Fixed in `4c1067a0`, which can go live alone.
- Only Renfe's timetable has `transfers.txt`; `pathways.txt` is read, but no operator publishes one: tested with made files only.
- The first start imports every timetable again (import format 9).
- `stop_walks.json`: 6 896 pairs of stops with something in between, worked out from OpenStreetMap ways (through Overture Maps).
- Slips to tell: AMB's `/OpenData/` file was downloaded once although its robots.txt says no (deleted); a listing page of download.openstreetmap.fr was asked together with its robots.txt, which says no; the public foot router answered 429 and was not asked again; three small files were in /tmp of the server for a moment.

## Part 4, for the report

- New on the page: arrive by, earlier and later, without stairs, leave out kinds or companies, share. In the API and in the assistants' `plan_trip` too.
- 690 trips asked to arrive by: none late, none without an answer. Without stairs: no leg with known steps; two trips have no answer left (coast-039, mountain-040). Most buses are "unknown".
- Every trip shown was shared and opened again: 6 068 of 6 089 open the same trip (work2/links.mjs).
- Prices, 50 trips and then all 690: 405 of 3 031 trips shown have a price, all with rides inside the ATM's zones or all in Mataró Bus. The rest say nothing: buses between towns, trains out of the ATM's area, long-distance trains. Mataró Bus with a train says nothing either, as an existing test asks.
- Found with it and fixed: a "trip" one stop out and back to the same station (city-28).

## Decisions

- RAPTOR in rounds, over one packed timetable of all operators (about 8 MB), with the least possible time to the destination worked out first: everything that cannot arrive in time is left out at once.
- A connection scan in time order is the comparison (`scripts/planner_truth.js`): simple, slow, and written apart from the server's code.
- TMB gives times for the main stops only. The others are worked out by distance and said to be approximate; before, those stops could not be used at all.
- A journey twice as long as the quickest (plus an hour) is not shown: nobody wants a night at a station.
