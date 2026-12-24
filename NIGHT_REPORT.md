# Night 2: a planner that gets you anywhere

**Safe to put live, all of it, after a look at the preview.** One fix is worth doing sooner and can go alone: since 24 November every walk in production is a straight line, because the walking service moved. Branch `planner-anywhere`, on top of `true-times`. Nothing was pushed to `main` or `dev`, and the server was only read.

## 1. Targets

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Town pairs with no answer although a trip exists (388 of the 400 can be made) | 51 | **0** | 0, met |
| Pairs whose best answer is over 15% slower than the real best | 81 (21%) | **0** | under 2%, met |
| Typical / slowest answer, the 290 trips | 5.8 / 94 ms | 5.1 / 37 ms | no slower, met |
| Typical / slowest answer with 2 or more changes | not possible | 14 / 101 ms here | under 50 / 300 ms on the server: met here with room, not measured there |
| Memory | 188-220 MB at rest, 533 at most | 143-170 MB at rest, 327 at most | under 20 MB more: it is less |

With 20 people asking at once it gives 604 answers a second, before 266. All times are from this computer; the server is slower. The five trips of the prompt, on 29 December at 9:00:

| Trip | Before | Now |
| --- | --- | --- |
| Cadaqués → Montserrat | 5 h 41 | 4 h 37 |
| Olot → Tortosa | 6 h 36 | 5 h 15 |
| L'Escala → Igualada | 6 h 15 | 4 h 33 |
| Berga → Cadaqués | nothing | 4 h 59 |
| Sort → Vic | leaves 15:00 | leaves 9:23, 6 h 47 |

## 2. What you will notice

- **Up to four changes, over every operator at once.** Olot to Tortosa, before and now:

![Olot to Tortosa, before and now](docs/history/planner-anywhere/olot-tortosa.jpg)

- **Arrive by, earlier and later, without stairs, without a kind of transport or a company, and share a trip.** If nobody gets there in time, it says so and gives the soonest:

![The new options, a card with stairs and Share, and "too late"](docs/history/planner-anywhere/asked.jpg)

- **Changes you can trust.** Time to change by the kind of place, walks that go round rivers and railways, and what happens if you miss a tight change.
- **"The next one leaves at…, the last one at…"** on every trip, and a price where all of it is inside the ATM zones or on Mataró Bus.
- **Rides follow their road on the map.** 592 of 7,256 were a straight line; now 52, where nobody publishes the way.

## 3. Checks

- **All green on the last commit:** gofmt, vet, Go tests with the race check, 27 Node suites, 981 web tests, types, lint, docs and build.
- **The 690 test trips:** every ride exists in its timetable, every change can be made, no answer is beaten by another. The best possible trips were worked out by a separate, slow program; ten were checked by hand.
- **Arrive by:** none of the 690 arrives late. **Without stairs:** no ride with known stairs, but two mountain and coast trips have no answer left, and for most buses it is "not known". **Shared trips:** 6,068 of 6,089 opened the same trip again.
- **Old and new server compared** on about 3,500 requests, also with feeds off, with faults and with an empty database. Only the planner, its pages and the assistants' `plan_trip` differ.
- **Pages** looked at on phone and computer, light and dark. Each part was reviewed by a helper; every real finding is fixed.
- **Some short trips are slower than before,** where the next useful bus is hours away: the worst went from 8 to 40 ms. Others went from 100 to 10.
- **Not verified:** the real server; step-by-step data inside stations, as no operator publishes it (tested with made files); live delays on trips with many changes, only with tests.

## 4. What you have to know or do

1. **Decide when it goes live.** The first start imports every timetable again, about a minute, with the site working.
2. **Walks now, without this branch:** in the server's `.env`, set `ORS_BASE_URL=https://api.heigit.org/openrouteservice` and run `docker compose up -d`. The key stays the same. I could not try your key from here. This branch does it by itself.
3. Five town pairs have their best trip only under "to check first": a long-distance train with a seat to book.
4. **My slips with outside sites:** I downloaded one AMB file that its `robots.txt` excludes (deleted, not used), asked for one listing page of download.openstreetmap.fr that is excluded too, and stopped at a public walking service that answered "too many requests". Three small files were in `/tmp` of the server for a moment.
5. My decision: where one or two rides are enough, a trip with four or five is only shown if it arrives sooner. "Less walking" still shows them.

## 5. Try it, put it live, go back

- **Try here:** `cd /home/some1sm/arribo-night/planner-anywhere && nix develop -c arribo-dev`, then `http://localhost:3000/plan`.
- **Preview:** `git push origin planner-anywhere:dev`. **Live:** `git push origin planner-anywhere:main`. It includes Night 1.
- **Go back,** on the server: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`.
