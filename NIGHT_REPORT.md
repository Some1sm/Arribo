**Safe to merge.** Every target is met and nothing a visitor waits for got slower beyond the variation between runs; the two costs are named below. The branch also carries the 5 commits of `dev` that production does not have yet (speed limits, company names, Tordera and Torredembarra). Nothing is live: `main`, `dev` and the server were not touched.

Branch `night2`, on top of `dev`; every commit builds. "Before" is the last commit of `dev`, measured on this computer in the same session. A first version of this report called the branch finished with one planner trip wrong and three things slower; those are fixed now, and the memory list ([RAM_HANDOFF.md](docs/RAM_HANDOFF.md)) is done on top.

## 1. Targets

| Part | Before | Now | Target |
| --- | --- | --- | --- |
| 1. Known interface faults | 17 | 0 (one, "the filter is forgotten", was not a fault) | met |
| 2. Days FGC's trains disappear | at least 1 | 0 in a simulated day with restarts | met |
| 2. Names all in capitals | 95 | 0 | met |
| 3. Lines neither shown nor explained | unknown | 0 | met |
| 4. Highest memory, many visitors | 124 MB | 96.9, 97.5 and 98.3 MB | met (103) |
| 4. L3, slow 4G, first visit | 3.14 s | 2.30 s | met (2.5) |
| 4. Change theme / language, 6x slower | 186 / 151 ms | 36 / 46 ms | met |
| 4. Start of `/plan`: first paint / ready | 300 / 493 ms | 280 / 418 ms | met |
| 4. Start of `/dades`: first paint / ready | 280 / 961 ms | 280 / 874 ms | met |
| 5. Trips with an impossible or absurd route, of 290 | 124 | **0**, with the AVE and without | met |
| 6. AMB delays kept | about 3 hours | 7 days, every network | met |

**Also faster:** planner, all 290 trips 7.6 → 3.2 s (typical one 16 → 8 ms, 216 faster); first trip after a start 104 → 11 ms; home page 6.9 → 5.1 s on slow 4G and 1.60 → 1.14 s on a second visit; planner results on slow 4G 2.6 → 1.9 s; sorting a table in Dades 54 → 37 ms; 30-day incidents 407 → 348 ms; start of the server 2.3 → 1.2 s; Go tests in a deploy 67 → 34 s. Most pages also hold up a tap for less time while they start.

**Memory, worst case:** after 30 different reports and four vague searches the server kept 202 MB; now 98. Its highest figure falls from 301 to 200 MB. In the browser, the map's pictures take 16 MB on a phone instead of 25, and 16 instead of 31 after opening a line. Measured without live feeds: the real server will show other figures.

**What it costs:**
- The timetables take 22% more disk (740 → 904 MB), and are all imported again once after going live.
- One trip of the 290 (`mataro-07`) takes 5 ms instead of 3.5, and `typed-04` 17 instead of 14.

**About L3:** the test loads bigger Google fonts than a phone gets. With real ones the page was already at about 2.4 s, so expect a small gain there, not 0.8 s.

**About the planner:** trains with a booked seat (AVE) and buses that only the Generalitat's timetable has are in a list of their own, "Check before you go". Torres de Segre, L'Albagés and El Cogul to Lleida had no route at all before.

## 2. Lines

**Added:**
- **Renfe:** AVE, Avant, Euromed, Intercity and regional trains outside Rodalies, 12 lines, plus 14 regional trips missing from Rodalies.
- **Generalitat:** L63, L67 and L68, which were hidden as if they were TMB's.
- **ATM file:** Sant Cugat and Valldoreix (28 routes), L57A and L61A. Production still shows an old copy of Sant Cugat's and would have lost it.

**Removed:** Núria's rack railway `L1` and `BusBV` (FGC), `N1 N4 SEM F15` (Sabadell) and `SL5` (TCC). Their files have no trip anyone can ride; they come back by themselves when they do. Two lines listed twice (la Bisbal, Banyoles) are now one.

**Left out:**
- **Needs our key:** Ouigo (NAP 1515), Vic's new network (1631), Mataró's school services (972).
- **No data found:** L51A, Barcelona Bus Turístic, Santa Cova funicular. AMB codes `446 LV VDX1 VDX3` are still unidentified; `1316 1318 1330 1339 1341` look like vehicle numbers.
- **Closed or tourist:** Sant Joan and Gelida funiculars, cable cars, boats.

**Look at soon:** Terrassa's 17 lines have had no timetable since 11 May. AMB's ends on 27 December and Tarragona's between 26 and 31. The full list is in [13-missing-lines.md](docs/research/catalonia-2026/13-missing-lines.md).

## 3. What you will notice (before, then now)

A phone held sideways finally shows the map:

![Line page](docs/history/night2/line-sideways.jpg)

"Girona" is the city, not a metro station in Barcelona:

![Planner](docs/history/night2/planner-girona.jpg)

Also: after opening a line and going back, the map moves smoothly again (its background worker used to be lost); AVE and Avant lines ([picture](docs/history/night2/ave.jpg)); names written normally and no longer cut; the timetable opens on your direction; "Plan" leaves from that exact stop; Dades has one period selector, says since when it has data ([picture](docs/history/night2/dades-since.jpg)) and gives no percentage below 10 observations; when FGC refuses us the page says so; no page asks Google for anything.

## 4. Checks

| Check | Result |
| --- | --- |
| gofmt, vet, Go tests, race test | pass, 1,509 of 1,509 |
| Web: types, lint, tests, build | pass, 897 |
| Syntax, lint, Node suites, docs | pass, 25 of 25 suites |
| 290 planner trips, with and without the AVE | 0 wrong; 9 are on days some timetables do not reach |
| Old and new server, 13,305 requests, 4 scenarios | 712 differ, all explained below; the memory work added none of its own |
| Page load, 7 pages, 3 connections, first and second visit | ready sooner or the same (within 3%, 20 ms) everywhere |
| Real browser, 17 views, old and new | no page errors, no failed requests |
| Fresh review of every part, and again of the speed work | all real findings fixed; the memory review found one, minor |

**The differences:** the list of lines, their names, search order, planner answers, simplified overview paths, the Sarbus source, equal figures now in a fixed order, no ranking below 10 observations, and feeds that only predict no longer say "0 vehicles". Set apart on purpose: the page files, the security header (no Google) and the new `/api/analytics/since`. This comparison also found a real fault, now fixed: 4 of 93 trains would have lost their wheelchair access and unit.

**Not verified:**
- Live Renfe long-distance positions and delays, and the ATM and Sant Cugat downloads (they need our key).
- Memory with live feeds on: the parts that only fill with live buses were tested with recorded or generated data.
- The new deploy job on the real runner (its race tests now start after the others, to need less memory), a real phone, a real screen reader.
- Walks: a straight line with a detour, so a river or motorway in between is not noticed.
- Nine trips on days some timetables do not reach yet: the planner uses the same weekday and does not say so.
- The new import of every timetable, on the real server.

**Small things left:** pop-up credits and some server errors are not translated; every stop on the map is a stop for the Tab key; old delays and cancellations of AVE trains are not kept.

## 5. Try it, put it live, go back

- **Here:** `bash /home/some1sm/arribo-night/try/night2.sh`, then open http://localhost:3100.
- **Preview:** `git push origin night2:dev` updates dev.arribo.cat.
- **Live:** `git push origin night2:main`. No setting changes. On its first start the server moves the delays to small files by itself (0.2 s, 17.8 → 3.2 MB) and keeps the old file as `live_delays.before-archive.json`. The history database is not converted.
- **After it is live:** run `node scripts/tracking_inventory.js` again, since its figures come from the running server.
- **Go back:** in the stack folder, `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`. The old version then starts with one hour of delays. To give it the whole week, run `arribo delays-export` first (OPERATIONS.md, *The week of delays in files, and going back*).
- **No more AVE:** set `ARRIBO_RENFE_LD=0` in `.env`.
