**Safe to merge, with one condition: production's history file must be converted (section 6). Until it is, the deploy job stops by itself and the running site stays up.** Not checked: live operator feeds, a real phone, and the new deploy job on the real runner.

Branch `rewrite/v4-overnight`, from `fb6772e1`. `main` and the server were not touched.

## 1. Stages

| Stage | State |
| --- | --- |
| Storage | Finished: SQLite in C, compact tables, faster reports, `arribo migrate`. Table `amb_bus_observations` is gone; nothing used it |
| Backend | Finished where it pays: planner, search, stop boards, compression, locks. About 4,100 lines still use the ordered `Obj` type from the Node port; converting them brings no speed |
| Frontend | Finished: the five pages in Solid 2, TypeScript and Vite (`web/`), with an optimised Leaflet. `public/` is now generated |

## 2. Before and after

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Database, same 2.65 million rows | 640 MB | 201 MB (−69%) | met |
| CSV export, 30 days | 2,443 ms | 322 ms | met |
| Incidents, 30 days | 2,323 ms | 382 ms | met |
| Visits export, 30 days | 1,840 ms | 293 ms | met |
| Monthly report | 1,105 ms | 225 ms | met |
| Incidents L3, 30 days | 640 ms | 249 ms | met |
| Journalism, 7 days | 430 ms | 114 ms | met |
| Highest memory, heavy reports | 181 MB | 102 MB (−43%) | met |
| Highest memory, many visitors | 138 MB | 123 MB (−12%) | **missed** (25%) |
| Journey planner | 690 requests/s | 1,997 requests/s | |
| Home page JavaScript without Leaflet | 145 KB | about 107 KB | met (110) |
| Docker image | 35.4 MB | 35.0 MB | met |

Phone size, processor slowed about 6 times:

| What | Before | Now |
| --- | --- | --- |
| Barcelona, software drawing, drag / zoom | 51 / 40 fps | 60 / 59 fps |
| The same, slowest frame while dragging | 183 ms | 17 ms |
| 3,000 vehicles, home, software drawing, zoom | 15 fps | 52 fps |
| Change theme / language | 384 / 358 ms | 192 / 147 ms |
| Open a line | 107 ms | 77 ms |
| L3 on slow 4G, first visit: arrivals show | 8.9 s | 3.3 s |
| L3 on slow 4G: layout jumps (CLS) | 0.87 | 0.10 |
| Home on Fast 4G, repeat visit, largest paint | 1.86 s | 1.54 s |
| Page memory in use / growth | 53 MB / none | 32 MB / none |
| Processor, home left open 60 s | 278 ms | 164 ms |

**Slightly worse**, against "nothing slower":
- `/plan` and `/dades` block about 10 to 40 ms longer while starting, at 6 times slower. Their content shows at about the same time or sooner, except a repeat visit to an empty `/plan` on slow 4G: ready after 542 ms instead of 462.
- The largest paint of `/plan` comes 30 to 130 ms later. With a search on slow 4G it is 0.7 s later, because the route shows 1 s sooner and the map then loads the tiles of that route. Everything is loaded 0.8 s sooner.
- `/fonts` and `/sobre` count a later "largest paint" (about 45 ms on a phone, 0.3 s for `/fonts` on a desktop): the text in the visitor's language is now a new element. I expect no visible difference.
- A 24-hour report of one train line takes about 0.1 ms longer, and the first one after a start 1 ms.
- "Filter report" went from 68 to 103 ms in the old measuring script. Measured directly it is equal (88 and 89 ms).

## 3. Checks

| Check | Result |
| --- | --- |
| gofmt, vet, Go tests, unsplit race test | pass |
| Frontend: type check, lint, 789 tests, build | pass |
| Repository: syntax, lint, 19 suites, docs check | pass |
| Old against new server, 12,109 requests, 4 scenarios | 0 differences. "Faulty providers" first gave 12, all in the last-provider-error field while the machine was busy; 0 when repeated |
| Docker, production's limits, converted copy | healthy in 4 s, pages and aliases load, stops in 34 ms |
| 12 forced stops while recording, 3 of them kills | database intact each time |
| Browser walkthrough, phone and desktop, old beside new | same, apart from the fixes below |
| Review of the whole diff by three helpers | findings fixed |

**Not verified:** live feeds, a real phone, the new deploy job, buses moving over time in the comparison (its clock stands still), and the nightly jobs.

## 4. Tests, noise and fixes

- **Ported or removed:** the old browser suites are now in `web/test/`; those for `/dades` were ported by behaviour, not line by line. Checks of old file names, script loading and `?v=` versions went with the old code. In Go, tests of removed code went: the excluded-id budget, the CSV fallback and three old query plans.
- **Changed:** two tests expected invented figures (below). `ai_index_test` counts files in the new layout.
- **Left out of the comparison:** request ids, uptime, ages, the order of Mataró vehicles, estimated TMB/TRAM positions, Girona punctuality, Moventis `delays`, and the security header that no longer allows unpkg.
- **Old faults fixed:** a GPS position given to another origin you had typed; the planner stuck on "calculating"; invented "06:45", "3.5 km" and "350 g CO₂"; an unavailable line showing the previous line's data; shared links to one line's incidents.

## 5. On your phone

```bash
sudo nixos-firewall-tool open tcp 3000     # until the next firewall reload
/home/some1sm/arribo-night/try.sh          # prints the addresses; Ctrl-C stops it
```

It uses its own converted copy of the history and asks the operators for live data. Open `http://192.168.1.28:3000/?perf=1` for the frame-rate display (`?perf=0` turns it off). Look at the Barcelona map while dragging and pinching, L3, a trip and `/dades`. GPS and offline use need https, so they do not work this way.

## 6. Going live, and back

1. Merge into `main` and push. The job tests, builds `arribo-arribo:next`, sees the old database and **stops red on purpose**. The site keeps running.
2. On the server, in the stack folder, run the block under "Converting the history database" in [OPERATIONS.md](../../../OPERATIONS.md). On this computer the conversion took 13 s with the site up and 6 s with it down; the server will be slower.
3. Run the job again.

**Back:** stop the server, move the new database away with its `-wal` and `-shm`, put `transit_history.v9.db` back as `transit_history.db`, and start `arribo-arribo:before-v10`. The old file is never changed; what was recorded after the switch stays in the new one. Then revert the merge on `main`; until then every push stops at the database check.
