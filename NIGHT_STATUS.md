# Night status: `5-UNBREAKABLE.md`

Branch `unbreakable`, made from `be-found` (which has the four nights before it; none of them is in `main` yet). Worktree `/home/some1sm/arribo-night/unbreakable`.

| Part | State |
| --- | --- |
| 1. The outside fails | done and reviewed |
| 2. The inside fails | done and reviewed |
| 3. Tests that fail now and then | done: 30 runs of everything without a failure |
| 4. Tidy | done and reviewed |
| 5. Security | done and reviewed |

## Part 1

- `app/standin_*_test.go`: a made-up network and every operator's answers made from it, over connections inside the process: nothing reaches the internet. The whole server runs against it on a virtual clock.
- `app/outage_test.go`: breaks one source at a time in 18 ways (and all at once, and a start with nobody there) and holds what the API says against where the buses really are. `OUTAGE=full go test -run TestSourcesThatFail` tries everything; a deploy tries one case.
- Known limits: a source that repeats old data is noticed after 4 to 15 minutes; one that answers "no buses" without an error cannot be told from a line without service. One or two buses at the same wrong place look like buses waiting. A server with no data of its own that starts while nobody answers asks for the timetables again every hour, so the last buses are back after an hour and a half.
- The last round found two more, fixed: Sagalés' stops were empty for some minutes, without a reason, when all its positions were old; and Monbus' delays went to another stop when two streets shared only a number.

## Part 2

- `app/inside_test.go`: 17 ways to break the disk, the files, the database, the process and the clock. `INSIDE=full go test -run TestInsideFails` tries them all; a deploy tries three.
- Found and fixed: with a damaged history database, or a start on a full disk, the server never came up and the site had no buses. A wrong clock at the start deleted the history. A file of figures cut short was written over.
- `OPERATIONS.md` was followed word by word in containers on this computer; new sections *If the server is lost* and *When the history database is damaged*.

## Part 3

- `TestBusGapStoreGPSAndPersistence` had a gap dated 25 November 2026 and gaps are kept for 30 days: it would have failed, and stopped every deploy, from 25 December at 18:00. The same fix is on `map-selection-fix`.
- Nine more depended on the day or the hour: the first hour of a month, a timetable that ended on 31 December 2026. All tests were run as if it were 25 December, New Year's night, a Sunday morning, both changes of the clocks, the end of February, a holiday in June and 29 February 2028.
- Four failed when run alone, because another test had loaded the timetables for them.
- Found by the runs: a race in the planner's test of walks; three tests that failed in some orders (the holidays, Sagalés' delays and the pause of the live streams were left as another test had them); one of the geocoder that looked at the real clock; and two Node suites that read the pages while another built them. All fixed in the cause.
- The race check of Go 1.26.12 itself crashes now and then with the virtual clock on several processors: those tests run on one.
- FGC's requests are counted before they are made, also those the tests' guard stops: the tests now count in a folder of their own.
- **30 runs of everything**, each in another order: 10 plain, 10 with the race check, 10 on one processor. No failure.

## Part 4

- **One way to ask an operator** (`app/websource.go`): the rest after a failure, the largest answer, answers kept for a while and shared between visitors. Eight sources use it, moved one at a time. Moventis' queue, FGC's quota, TRAM's token and SIRI stay their own: only they need it, and the common version would carry it for all.
- **One table of who follows which buses** (`app/busfeeds.go`), read by the map, a line's page, a stop's board, the "not answering" notice, the reports and `/mcp`. Before, each had its own list.
- **[docs/ADD_AN_OPERATOR.md](docs/ADD_AN_OPERATOR.md)**, tried with a made-up operator (`app/exampleoperator_test.go`).
- **Split by subject**, moved without changing a line: files over 950 lines 28 → 3, the largest 3,418 → 1,104. The limits are lowered.
- **Deleted**: 43 functions, 5 constants, variables and types of the server; 14 texts in three languages, 5 exports and a component of the pages. **Out of the server but kept for the tests**: 118 functions (`app/testonly*_test.go`). Proof: `deadcode` and `staticcheck -checks U1000`, with and without the tests, now find nothing in the server; the texts and exports were looked for in all sources, also as names put together at run time.
- **Looked at and kept**: every setting is read and documented, every script is named in a guide, every data file is read. `formatPct`, `safeUrl` and `season.ts` of the pages are used only by tests; the build leaves them out.
- Finished plans and old reports moved from the root and `docs/plan` to `docs/history`.

## Part 5: what was tried, all against a copy on this computer

| Tried | Result |
| --- | --- |
| 9,210 requests with nonsense in every parameter of the 70 routes: huge and negative numbers, SQL, HTML, paths, broken UTF-8, 6,000 letters, lists, objects, 2,000 parameters | held: no server error, none over 4 s, nothing about the inside. A smaller one is now a test (`app/strangers_test.go`) |
| 770 calls of the 10 tools of `/mcp` with the same; nested JSON, batches, 17 kB bodies, files as resources | held |
| Wrong tokens for `/mcp` | they did not count for the request limit: fixed |
| More requests than allowed; made-up addresses before one's own; 130 addresses of one IPv6 network | held: 120 a minute |
| 20 live streams of one visitor, 300 more of others | held: 8 and 200, and there is room again when they leave |
| Requests never finished, bodies that never come, two lengths, length and chunks | held: closed after 10 to 15 s, or refused |
| Paths out of the public folder, the database, `.env`, `.git`, the profiler; `//other.site`; line breaks in the address | held |
| Operators' texts with HTML in them, on the pages, the cards of the map and the notices | held: everything is escaped, colours and links are checked, and the page's policy (CSP) runs no script but ours |
| A made-up `lineId` on the stop boards of Mataró | **did not hold**: each new name asked Avanza again, up to 50 stops a request. Now it shares the stop's one question |
| Nonsense in the addresses of the pages, codes, pictures and the sitemap | held; now a test |
| `govulncheck` on the server | nothing that our code uses |
| `npm audit` | only tools of the build and the checks, nothing that visitors get. ESLint and `cross-spawn` updated. `parse5` (through the Solid plugin) has no fixed version yet; it only reads our own files |

Known and left: the street search of the planner asks Photon at most as often as one visitor may ask the API at all (120 a minute), and stops for a while when it is refused.
