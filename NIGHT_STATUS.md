# Night status: pages people can find, share and use without signal

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/4-BE-FOUND.md` with `COMMON.md`. Branch `be-found` (worktree `/home/some1sm/arribo-night/be-found`), on top of `live` (`b0b98204`). Pushed only as `git push origin be-found`.

Work files (not in git): `/home/some1sm/arribo-night/work4/`. `mk.sh` builds the test server (`FULL=1` with the page), `o.sh <script.mjs>` runs a browser script against it offline: `off2.mjs` and `fav.mjs` without signal, `kb.mjs` keyboard and accessibility tree, `se.mjs` search, `qr.mjs` QR read by jsQR, `nojs.mjs` pages as a robot sees them, `speed.mjs` first visits old and new. `cmp.sh <out>` compares every route with `live`.

| Part | State |
| --- | --- |
| 1. an address for everything | done |
| 2. search engines and previews | done |
| 3. towns | done |
| 4. no signal, and going back | done |
| 5. at the stop | done |
| Checks, speed, review by fresh eyes | done. Report: [NIGHT_REPORT.md](NIGHT_REPORT.md) |

## Decisions

- **Pages were `no-store`** so that a deploy was seen at once. `no-cache` does the same (the browser asks again on every visit) and lets it keep the page to go back to. Live answers are still `no-store`.
- **Addresses:** `/linia/<company>/<code>`, `/parada/<town>/<name>`, `/poble/<name>`, with `/es/linea/…` and `/en/line/…`. Old `#l3` and `?line=` links go on working; the second is a 301.
- **One page per line** also when two providers have it, and none for lines without service.
- **Trips that end before their line** are listed under the place they go to, on stop, town and line pages: the 07:53 train of the R1 ends at Arenys de Mar, not Maçanet. More than 1.5 km from the end counts as another place. In a sample of 724 stops, 240 lines-and-directions had one.
- **Saved timetables:** 32 pages, a week. The other offline answers last a day; a timetable says its days one by one, and a commuter opens it at the same hour a minute more than a day later. No live time is ever saved.
- **Weak signal:** after 6 seconds without an answer the browser shows what it kept, and waits only 1 second for the next requests of the following half minute.
- **Vehicles seen before a long pause** (90 seconds on a line, 2 minutes on the general map) go away until the new ones come.
- **Towns** come from the ICGC's boundaries (CC BY 4.0), not from the names of stops.
