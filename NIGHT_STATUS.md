# Night status: `5-UNBREAKABLE.md`

Branch `unbreakable`, made from `be-found` (which has the four nights before it; none of them is in `main` yet). Worktree `/home/some1sm/arribo-night/unbreakable`.

| Part | State |
| --- | --- |
| 1. The outside fails | done; last run of all sources and the review pending |
| 2. The inside fails | done; review pending |
| 3. Tests that fail now and then | next |
| 4. Tidy | waits for the 91 review fixes (branch `review-fixes`, not committed yet) |
| 5. Security | not started |

## Part 1

- `app/standin_*_test.go`: a made-up network and every operator's answers made from it, over connections inside the process: nothing reaches the internet. The whole server runs against it on a virtual clock.
- `app/outage_test.go`: breaks one source at a time in 18 ways (and all at once, and a start with nobody there) and holds what the API says against where the buses really are. `OUTAGE=full go test -run TestSourcesThatFail` tries everything; a deploy tries one case.
- Known limits: a source that repeats old data is noticed after 4 to 15 minutes; one that answers "no buses" without an error cannot be told from a line without service.

## Part 2

- `app/inside_test.go`: 17 ways to break the disk, the files, the database, the process and the clock. `INSIDE=full go test -run TestInsideFails` tries them all; a deploy tries three.
- Found and fixed: with a damaged history database, or a start on a full disk, the server never came up and the site had no buses. A wrong clock at the start deleted the history. A file of figures cut short was written over.
- `OPERATIONS.md` was followed word by word in containers on this computer; new sections *If the server is lost* and *When the history database is damaged*.
