# Night 1: true times

**Safe to put live, all of it.** The first part (`df70b3c8`, Christmas) can go alone and is urgent: without it production lists, on 25 December, hundreds of Generalitat buses that will not run. Branch `true-times`, on top of production's code. Nothing was pushed to `main` or `dev`, and the server was only read.

## 1. Targets

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Generalitat routes that run on 25 December as on a normal Friday | 792 of 804 | **0 shown as certain**: 619 show the times of that line's other holidays and 171 say "we do not know"; the other 2 have their own holiday service in the file | met |
| The same fault at other companies | not known | found and marked too: 102 AMB lines on 1 January, 8 of Girona, 31 of the ATM's file on 25 December | met |
| Timetables past their end | Terrassa, since 11 May, unmarked | said in the list, line, stop, planner and map | met |
| Timetables that end within 2 weeks | not announced | warning on "GPS & Health" and in the log 14 days before; a finished one is never shown unmarked | met |
| Networks missing on a normal day in the next 60 days, unnoticed | at least 1 (TMB, 97 routes, Saturdays from 2 January) | **0**: that one is found, and smaller ones too | met |
| Closures the planner knows about | 0 | every notice that clearly names section, line and dates | met |

## 2. What you will notice

- **On a holiday the file forgot,** the line shows the times it has on other holidays, with "Public holiday missing from the published timetable… check with the operator". The planner prefers a route that is sure to run.
- **Closed sections:** Valls to Barcelona warns that the R13 may not run and shows the operator's notice. Closed or moved stops say so on their page.
- **Fewer notices:** 290 → 120, finished ones hidden, today's first.
- **Mataró Bus:** the early end on 24 and 31 December is used in every page. The summer dates of 2027 are not published, so in summer the page says "these are the winter times".
- **Never "At the stop, holding" from a timetable alone.** Pages also showed "estimated" buses nobody had seen; both are gone.
- **Sant Cugat and Valldoreix are back** (24 lines), from the last good file (21 December, valid to 17 March).

Barcelona to Igualada on 25 December, before and now. The bus of 8:50 is the weekday one:

![Planner on 25 December, before and now](docs/history/true-times/christmas-planner.jpg)

Manresa to Barcelona on 25 December, before and now:

![Line on 25 December, before and now](docs/history/true-times/christmas-line.jpg)

Notices, now:

![A route with a closed section, and the list of notices](docs/history/true-times/notices.jpg)

## 3. Checks

- **All green on the last commit:** gofmt, vet, 1,549 Go tests with the race check, 27 Node suites, 947 web tests, types, lint, docs and build.
- **42 moments with a frozen clock,** checked against the timetable files by a separate program: the first round had 537 mistakes, the last one 0. 43 moments are kept as tests.
- **Old and new server compared** on 3,503 requests, and again without feeds, with faults and with an empty database. All differences are meant: the 24 lines, notices, notes, no invented buses, new page files.
- **Speed:** typical planner route 5.5 ms before, 5.6 now. All 290 test routes together take about 4% longer, nearly all of it on days with doubtful timetables: 25 December +3 ms a route, the two clock changes +3 to 4 ms. **Memory** at rest is 117 → 124 MB. Page downloads are the same size.
- **Reviewed** by a helper after each part; every real finding is fixed.
- **Not verified:** the real server, and what the companies will really run on Christmas Day. A sample was checked against their web pages.

## 4. What you have to know or do

1. **Put Christmas live before 25 December.**
2. **TMB's missing Saturdays are in TMB's own file.** Only TMB can fix it. Until then we say "no data" and do not guess.
3. **Terrassa, Tarragona and Reus have no newer public timetable.** Rubí's and AMB's are renewed by themselves.
4. One mistake of mine: I sent one search to `opendata.terrassa.cat/api/` before reading that its `robots.txt` excludes it. The answer was not used and I did not ask again.
5. Small gap: at 23:40 the note is about today, not about the first buses of a holiday that starts at midnight.

## 5. Try it, put it live, go back

- **Try here:** `cd /home/some1sm/arribo-night/true-times && nix develop -c arribo-dev`, then `http://localhost:3000`.
- **Preview:** `git push origin true-times:dev`. **Live:** `git push origin true-times:main`. Only Christmas: `git push origin df70b3c8:main`.
- On the first start the timetables are updated once, about a minute, with the site working.
- **Go back,** on the server: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`.
