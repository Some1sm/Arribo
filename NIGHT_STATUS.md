# Night status: true times

Read this first after an interruption. The task: `/home/some1sm/arribo-night/prompts/1-TRUE-TIMES.md` with `COMMON.md`. Branch `true-times` (worktree `/home/some1sm/arribo-night/true-times`), from `origin/main` at `0e0531d7`. Pushed only as `git push origin true-times`.

Work files (not in git): `/home/some1sm/arribo-night/work1/` (`old/` and `new/` builds, `both.sh <time> <command>` runs both offline with real timetables and a frozen clock).

| Part | State |
| --- | --- |
| 1. holidays | done, reviewed, pushed (`df70b3c8`): can go live alone |
| 2. timetables that run out | done, reviewed (5 findings, all fixed), compared: only the intended additions |
| 3. notices | done, reviewed, compared, pushed (`fce8821a`) |
| 4. 43 moments | done, reviewed (3 findings, all fixed), compared, last round without a mistake |

## Decisions

- A holiday is only put right from the other holidays of the same file. Nothing is taken from memory or from another company.
- A company that changed most of its trips on a holiday is believed, also in what it left.
- A line without service on a day has no board that day. The next same weekday stands in only when the whole timetable has nothing for an ordinary day, and that is said.
- Rides on a marked line are never first: they go under "Check before you go" when there is another way.

- TMB's missing Saturdays are in TMB's file. We say "no data", we do not put Sunday times.
- Sant Cugat and Valldoreix: the last good file (21 December, valid to 17 March) comes with Arribo and is used only while the ATM's lacks them. Two live predictions agreed with it within 2 minutes.
- No newer timetable exists in public for Terrassa, Tarragona or Reus. Rubí's is renewed daily.
- One search was sent to `opendata.terrassa.cat/api/` before its robots.txt, which excludes it, had been read. Its answer was not used and the path not asked again.

- Notices: only the clear ones change the planner (OPERATIONS.md, *What the operators' notices change*). A ride they touch is set aside, never deleted: the operator's own timetable still has it.
- An old notice without an end date stays listed, under its operator: 107 are older than a month and many still apply (Cornellà, 2020).

## Failed or left out

Nothing. The night is finished: see NIGHT_REPORT.md. Next: `2-PLANNER.md`, branch `planner-anywhere`, on top of this one.
