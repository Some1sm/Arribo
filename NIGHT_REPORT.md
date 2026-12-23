**Safe to merge, all of it.** All six parts are done; one target is missed by one trip in 290. The branch also carries the 5 commits of `dev` that production does not have yet (speed limits, company names, Tordera and Torredembarra). Nothing is live: `main`, `dev` and the server were not touched.

Branch `night2`, 77 commits on top of `dev`; every one builds. "Before" is the last commit of `dev`, measured tonight on this computer.

## 1. Targets

| Part | Before | Now | Target |
| --- | --- | --- | --- |
| 1. Known interface faults | 17 | 0 (one, "the filter is forgotten", was not a fault) | met |
| 2. Days FGC's trains disappear | at least 1 | 0 in a simulated day with restarts | met |
| 2. Names all in capitals | 95 | 0 | met |
| 3. Lines neither shown nor explained | unknown | 0 | met |
| 4. Highest memory, many visitors | 124 MB | 101.4 to 102.6 MB, three runs | met (103) |
| 4. L3, slow 4G, first visit | 3.14 s | 2.26 s | met (2.5) |
| 4. Change theme / language, 6x slower | 202 / 149 ms | 36 / 46 ms | met |
| 4. Start of `/plan`: first paint / ready | 296 / 472 ms | 280 / 303–498 ms | met (288 / 502) |
| 4. Start of `/dades`: first paint / ready | 280 / 928 ms | 264 / 853 ms | met (290 / 1,062) |
| 5. Trips with an impossible or absurd route, of 290 | 124 | **1** (9 with the AVE) | **missed** |
| 6. AMB delays kept | about 3 hours | 7 days, every network | met |

**The trips left.** `holiday-22`, Blanes to Lloret: the direct L0168 is hidden on purpose, because Moventis' own line stands for it and its times differ. With Renfe's long-distance trains on, as they will be in production, 8 more trips show a local train below a faster AVE. That is my choice: an AVE needs a booked seat and we do not know its price. I did not change the check to hide it.

**About L3.** The test loads bigger Google fonts than a phone gets. With real ones the page was already at about 2.4 s, so expect a small gain, not 0.9 s.

**Slower than before**, against "nothing slower":
- Opening or sorting a table in Dades takes about 9 ms more at 6x slower (54 → 63 ms), because names wrap instead of being cut.
- About 15 of the 290 trips, mostly across Barcelona, take 20 to 50 ms more, because they look at more stops, sometimes finding a better route. The typical trip went from 15.8 to 14.2 ms, all 290 together 9% less. The first trip after a start takes about 50 ms more.
- `/dades` is busier just after it first paints (54 → 121 ms at 6x), because it paints sooner. It is ready sooner too.

Also faster: the map data with every route (300 → 230 KB; drag and zoom stay at 60 frames a second), 30-day incidents (407 → 348 ms), server start with every operator (2.3 → 1.2 s), the Go tests in a deploy (67 → 34 s).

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

Also: AVE and Avant lines ([picture](docs/history/night2/ave.jpg)); names written normally and no longer cut; the timetable opens on your direction; "Plan" leaves from that exact stop; Dades has one period selector, says since when it has data ([picture](docs/history/night2/dades-since.jpg)) and gives no percentage below 10 observations; when FGC refuses us the page says so; no page asks Google for anything.

## 4. Checks

| Check | Result |
| --- | --- |
| gofmt, vet, Go tests, race test | pass, 1,475 of 1,475 |
| Web: types, lint, tests, build | pass, 885 |
| Syntax, lint, Node suites, docs | pass, 25 of 25 suites |
| Old and new server, 13,305 requests, 4 scenarios | 706 differ, all explained below |
| Real browser, 17 views, old and new | no page errors, no failed requests |
| Fresh review of every part | all real findings fixed; the last two commits had only my own check |

**The differences:** the list of lines, their names, search order, planner answers, simplified overview paths, the Sarbus source, equal figures now in a fixed order, no ranking below 10 observations, and feeds that only predict no longer say "0 vehicles". Set apart on purpose: the page files, the security header (no Google) and the new `/api/analytics/since`. This comparison also found a real fault, now fixed: 4 of 93 trains would have lost their wheelchair access and unit.

**Not verified:**
- Live Renfe long-distance positions and delays, and the ATM and Sant Cugat downloads (they need our key).
- The new deploy job on the real runner, a real phone, a real screen reader.
- Walks: a straight line with a detour, so a river or motorway in between is not noticed.
- Nine trips on days some timetables do not reach yet: the planner uses the same weekday and does not say so.

**Small things left:** pop-up credits and some server errors are not translated; every stop on the map is a stop for the Tab key; old delays and cancellations of AVE trains are not kept.

## 5. Try it, put it live, go back

- **Here:** `bash /home/some1sm/arribo-night/try/night2.sh`, then open http://localhost:3100.
- **Preview:** `git push origin night2:dev` updates dev.arribo.cat.
- **Live:** `git push origin night2:main`. No setting changes. On its first start the server moves the delays to small files by itself (0.2 s, 17.8 → 3.2 MB) and keeps the old file as `live_delays.before-archive.json`. The history database is not converted.
- **After it is live:** run `node scripts/tracking_inventory.js` again, since its figures come from the running server.
- **Go back:** in the stack folder, `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`. The old version then starts with one hour of delays. To give it the whole week, run `arribo delays-export` first (OPERATIONS.md, *The week of delays in files, and going back*).
- **No more AVE:** set `ARRIBO_RENFE_LD=0` in `.env`.
