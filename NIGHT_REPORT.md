# Night 3: live buses, and how right our times are

**Safe to put live, all of it, after a look at the preview.** Branch `live`, on top of `planner-anywhere` (it includes nights 1 and 2). Nothing was pushed to `main` or `dev`, and the server was only read.

## 1. Targets

Recorded from the live site on Thursday 24 December, 6:02 to 10:25, and compared with when each bus really passed the stop.

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Error of our arrival times | unknown | known by operator, and shown on the sources page | met |
| Middle error 10 minutes ahead, buses with GPS | 5.5 min where the operator gives a time (a third of the buses); 2.9 min with the timetable for the rest | **1.0 min** (24,448 comparisons) | 20% smaller, met |
| Lines with GPS but no delay | 42 on 22 December | every line whose trips are in a timetable gets one, except 11 that could not be told apart that morning; **55 more have no trips in any timetable we have** | under 10, **missed** |
| Lines with a timetable only | 758 | 746. Six of them are new sources: Figueres (4), Abrera and Esparreguera; the others changed by themselves | as few as public sources allow |

The 55 cannot be solved with code: the buses send a position, but nobody publishes their trips. They are 32 of the AMB, 11 of the Vallès, 11 of Sagalés and Moventis' C-10. All figures, and what was tried and left out: [docs/ARRIVAL_ERRORS.md](docs/ARRIVAL_ERRORS.md).

## 2. What you will notice

- **The time jumps about less.** From one minute to the next it changed by more than a minute half of the time; now 4 times in 100.
- **Buses that showed only the timetable now have a delay:** the Vallès, Calafell and other interurban lines with GPS. On the board and in Dades.
- **Fewer impossible delays.** AMB's feed often gives a bus the delay of another trip ("28 minutes late" for one that ran to time). Now the trip is worked out from its positions.
- **Figueres, Abrera and Esparreguera have live times.** Unofficial sources, and it says so.
- **"How right are our arrival times?"** on the sources page:

![The new table on the sources page, phone and computer](docs/history/live/arrival-errors.jpg)

## 3. Checks

- **All green on the last commit:** gofmt, vet, 1,589 Go tests with the race check, 27 Node suites, 985 web tests, types, lint and docs.
- **Our delay against Sagalés' own,** without looking at theirs: 0.8 min apart in the middle (893 readings). The limit to turn it on was 2.
- **Old and new server compared** on 6,795 requests, with and without feeds. The differences are the new figures of Dades, the sources page and the hashed file names of the pages. The run with faults and with an empty database was not repeated on this branch.
- **Speed and memory:** same answer times; 154 MB, before 153. Working out the trips takes 40 ms of processor per minute.
- **Pages** seen on phone and computer, light and dark, old and new.
- **Not verified:** a whole day (it is one morning, with an early end), the evening rush, and the real server. The page counts from the day it goes live, so it needs about a day to fill in.

## 4. What you have to decide or do

1. **Send the emails** asking for live data, if you want: 27 are ready in [docs/requests/](docs/requests/README.md). Start with the Generalitat's: it covers every interurban company.
2. **EMT Tarragona changed its network on 22 December.** Its website no longer has lines 21, 23 and 30, which we still show. No newer timetable file is published.
3. **My slips with outside sites:** some pairs of requests 3 to 6 seconds apart where the rule was 5 or 10; two to Monbus' website 6 seconds apart although it asks for 120; one file of the liO network downloaded although its `robots.txt` excludes robots (deleted without reading it); the front page of mou.cat, also excluded; and a test that may have sent Moventis one or two requests.

## 5. Try it, put it live, go back

- **Try here:** `cd /home/some1sm/arribo-night/live && nix develop -c arribo-dev`, then `http://localhost:3000/fonts`.
- **Preview:** `git push origin live:dev`. **Live:** `git push origin live:main`. It includes nights 1 and 2.
- **Go back,** on the server: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`.
