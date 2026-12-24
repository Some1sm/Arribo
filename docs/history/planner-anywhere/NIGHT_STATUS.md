# Night status: a planner that gets you anywhere

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/2-PLANNER.md` with `COMMON.md`. Branch `planner-anywhere` (worktree `/home/some1sm/arribo-night/planner-anywhere`), on top of `true-times` (`631c0994`). Pushed only as `git push origin planner-anywhere`.

Work files (not in git): `/home/some1sm/arribo-night/work2/`. `mk.sh` builds `net/`; `off.sh <time> <command>` runs the old planner (`oldnet/`, branch `true-times`) on 3902 and this branch on 3903, offline, with real timetables and a frozen clock; `chk.sh` the 290 trips, `towns.sh` the 400 pairs, `go.sh '<regex>'` the Go tests.

| Part | State |
| --- | --- |
| 1. the truth to compare with | done |
| 2. more than one change | done: the search is the only planner outside Mataró, the old one is deleted |
| 3. changes you can trust | done, reviewed; its report notes are below |
| 4. what people ask | done, reviewed. Report notes below |
| 5. speed | done, reviewed. `NIGHT_REPORT.md` is written: the night is finished |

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

## Part 5, for the report

This machine (Ryzen 9700X; the server's EPYC Milan is slower, not measured), `GOGC=50`, `GOMEMLIMIT=384MiB`, offline, milliseconds:

| | planner before | now |
| --- | --- | --- |
| the 290 trips, warm: median / 95 of 100 / all together | 5.6 / 23.2 / 2339 | 5.8 / 21.6 / 1975 |
| 680 trips, first time asked: median / 95 / slowest | 7.4 / 31 / 139 | 10.1 / 31 / 101 |
| 680 trips, 20 at the same time: median / 95 / slowest | 65 / 162 / 409 | 30 / 73 / 206 |
| answers a second with 20 at the same time | 266 | 604 |
| to arrive by, 680 trips: median / 95 / slowest | did not exist | 11 / 32 / 165 |
| memory at rest after the 290 trips | 188-220 MB | 143-170 MB |
| most memory with 20 at the same time | 533 MB | 327 MB |

- Single trips are slower than before where the next useful bus is hours away: bcn-28 7.6 to 35.7, holiday-19 12.4 to 33.6, bcn-10 5.5 to 25.9. Others are much faster: bcn-23 104 to 10, night-09 56 to 11.
- The ten typed trips take 1 s the first time here, before and now: the address service is not reachable offline.
- What made it slow: the distances to the destination were worked out further than any answer goes; the search did not know that a bus leaves in five hours (`journeylate.go`); a mistake of Part 4 looked for a company called "undefined" in every search (0.6 ms).
- Found while looking at the pages and fixed: 592 of 7 256 rides were drawn as a straight line, because their bus takes another way than the line's usual one. Now 52, where nobody publishes the way.
- Answers against Part 4 (1 336 with a trip): the best one is the same or better in all. With less walking near it: to leave, 8 of 665 lose one; to arrive by, 113 of 671 win one and 4 lose one.

## Decisions

- Where one or two rides are enough, a trip with four or five is only shown when it arrives sooner, not to walk less. Who chooses "least walking" still gets it.

- RAPTOR in rounds, over one packed timetable of all operators (about 8 MB), with the least possible time to the destination worked out first: everything that cannot arrive in time is left out at once.
- A connection scan in time order is the comparison (`scripts/planner_truth.js`): simple, slow, and written apart from the server's code.
- TMB gives times for the main stops only. The others are worked out by distance and said to be approximate; before, those stops could not be used at all.
- A journey twice as long as the quickest (plus an hour) is not shown: nobody wants a night at a station.
