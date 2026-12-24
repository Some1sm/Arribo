# Night 5: break it on purpose, then tidy the code

**Safe to put live, all of it, after a look at the preview.** Branch `unbreakable`, on top of the four nights before it. It went to `dev` because you asked; nothing was pushed to `main`, and the server was only read.

## 1. Targets

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Outside sources whose failure was tried one by one | unknown | **all 23** that visitors get something from, in 18 ways each, and all at once | met |
| Failures that show a blank, a false "no buses" or an old position as new | unknown | **0, except the limits below** | met but for those |
| Go files over 950 lines | 28, the largest 3,418 | **3, the largest 1,104** | met |
| Tests that fail now and then | 1 known | **0 in 30 runs of everything**; 3 more were found and fixed on the way | met |
| Time of the Go tests | 56 s | 53 s, with 29 more tests | no longer, met |

**The limits.** Nobody can tell these apart from normal service, or only after a while:

- An operator that repeats old data is noticed after 4 to 15 minutes. Until then a bus is shown where it was some minutes ago, and a time can be a few minutes off.
- One that answers "no buses" without an error looks like a line without service.
- One or two buses at the same wrong place look like buses waiting. With more, they are not drawn.
- A brand-new server, with no data of its own, that starts while nobody answers needs up to an hour and a half to get all timetables back. A normal restart uses the saved ones.

## 2. What you will notice

- **When an operator does not answer, the page says so**, on the line, the stop, the map and the planner: "The operator is not answering right now… That does not mean none is coming." Before, it looked as if there were no buses.
- **Data that cannot be true is not shown:** all buses at one point, in the middle of the sea, or with a clock that is an hour off.
- **Figueres has live times** (source marked "font no oficial").
- **Dades:** the published timetables are a readable list in *GPS & Health*, with the names people know (N83, not L1819). They used to sit above the title of every tab.
- **Monbus:** some delays were put on the wrong stop, up to 12 minutes off, because two streets shared a number.

![A stop and a line whose operator does not answer, and the timetables in Dades](docs/history/unbreakable/pages.jpg)

## 3. Checks

- **All green on the last commit:** gofmt, vet, 1,641 Go tests with the race check, 27 Node suites, 1,038 web tests, types, lint, docs, build.
- **30 runs of all Go tests**, in a different order each time: 10 plain, 10 with the race check, 10 on one processor. No failure. All tests also run as if it were Christmas, New Year, both clock changes and 29 February.
- **The outside:** every source broken again on the final version. What is left is the limits above.
- **The inside:** 17 ways to break the disk, the files, the database, the process and the clock: all pass. The worst found, now fixed: with a damaged history, or a full disk at a restart, the site had no buses at all; with a wrong clock at the start, it deleted the history.
- **Production lost:** `OPERATIONS.md` was followed word by word on this computer: from a copy of the data to a healthy site in about 2 minutes, plus the copying. Its wrong steps are corrected.
- **Security:** about 10,000 nonsense requests, floods, endless connections and texts with code in them. Two things did not hold and are fixed: made-up line names made us ask Avanza again and again, and wrong tokens for `/mcp` were not counted.
- **Old and new server compared:** 13,900 requests, with feeds, without, with failures and empty. What differs is intended (page files, made-up line names) or depends on the second at which an operator was asked.
- **Speed: the same as night 4.** Every kind of request, 180 trips and 342 lines take the same time. First visits on slow 4G: L3 1.82 s, C-10 2.17 s, home page 2.12 s, each within 0.01 s. Memory after the same visits: 212 MB, before 206, and the other way round in another run.
- **Not verified:** real failures of the operators on the live server. Everything was tried with made-up answers in the operators' own formats.

## 4. What you have to decide or do

1. **Today: `git push origin map-selection-fix:main`**, unless all of this goes live today. The live site has wrong timetables on 24 and 25 December, and from 25 December at 18:00 an old test stops every deploy. This branch has the same fixes.
2. **The other session's 91 review fixes** are merged and on `dev` since the night of 24 December. Three functions that both sides had changed were joined by hand; one clash showed up in the outage tests and is fixed (a stop page did not say that Moventis was down while it asked us to wait).
3. **Walks are straight lines on the live site since 24 November.** This branch fixes it. To fix it now: `ORS_BASE_URL=https://api.heigit.org/openrouteservice` in the server's `.env`, and restart.
4. **27 emails to operators** are ready to send, in `docs/requests/`.

## 5. Try it, put it live, go back

- **Preview:** <https://dev.arribo.cat>. **Here:** `cd /home/some1sm/arribo-night/unbreakable && nix develop -c arribo-dev`.
- **Live:** `git push origin unbreakable:main`. It includes nights 1 to 5 and the map fixes.
- **Go back,** on the server: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`.
- **For the next change:** [docs/ADD_AN_OPERATOR.md](docs/ADD_AN_OPERATOR.md) has the steps to add an operator, tried with a made-up one. What each operator does the same way is now written once.
