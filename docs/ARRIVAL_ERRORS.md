# How right our arrival times are

What the server measures, how the times ahead are worked out, and what was tried. The figures change every day: the current ones are on the sources page (*Encertem l'hora d'arribada?*) and at `/api/analytics/arrivals`.

## What is measured

`app/arrivalcheck.go` notes a time shown for a stop when it first comes to 30, 20, 10, 5 and 2 minutes ahead, with the operator's own prediction, ours, and the timetable's. When the vehicle passes the stop, each is compared with what happened.

- **Passed** means its GPS went by the stop (AMB, the Generalitat's lines in AMB's app, Moventis, Sagalés, Rubíbus, Calafell, Mataró, Rodalies, FGC, TRAM).
- **Without GPS** (TMB, Monbus) the last prediction before the stop left the feed stands for the pass. That is the operator's word against itself, so those rows are kept apart and say so.
- **Not compared:** Girona, Reus and the Lleida, Sarfa, Costa and TCC lines of Moventis. They have no positions, and each stop is asked too seldom for its last prediction to mean anything.
- The figures are the middle error, whether times tend to be early or late, and what one time in ten exceeds. Nothing is given under 40 comparisons. Older weeks count half as much each week.
- A stop a bus passes unseen is not counted. A vehicle more than 45 minutes off is taken for another one.

It looks at a sample of the stops (`arrivalSample`), holds at most 4,000 waits and keeps only counts, in `DATA_DIR/arrival_errors.json`, never in SQLite (the TRAM's terms).

## How a time ahead is worked out from GPS

1. **Which trip** the bus runs (`app/gpstrips.go`). It is followed along the road of every trip its line has about now. The trip is the one that fits clearly better than any other; where two fit about as well, there is no trip and no delay. AMB's feed and Sagalés' trip numbers narrow it down. A bus that begins another lap leaves its trip.
2. **How long the road takes** (`app/gpsclock.go`): the mean of the line's own buses in each section over the last 5 weeks, leaning on the timetable while there are few of them.
3. **How the roads are going now** (`app/roadpace.go`): the sections driven in the last hour or so against their usual time, by operator.

A bus with no known trip still gets a time to the stops ahead from 2 and 3 (`app/routeclock.go`), and no delay.

## Results, Thursday 24 December 2026

Recorded on the live site from 6:02 to 10:25 (a working day with an early end), then replayed. A vehicle passing the stop by GPS is the truth. Middle error in minutes; for the AMB, the Generalitat's lines, Moventis, Sagalés, Rubíbus and Calafell together:

| Minutes ahead | Comparisons | Before: what the operators announce | The timetable | Now | One time in ten, now, is worse than |
| --- | --- | --- | --- | --- | --- |
| 2 | 37,626 | 3.61 | 2.67 | **0.47** | 1.43 |
| 5 | 31,916 | 4.81 | 2.79 | **0.69** | 1.98 |
| 10 | 24,448 | 5.49 | 2.90 | **0.99** | 2.80 |
| 20 | 13,704 | 6.42 | 3.04 | **1.51** | 4.04 |
| 30 | 7,333 | 6.75 | 3.19 | **1.99** | 5.34 |

"Before" exists for a third of the comparisons only: the other vehicles had no time of their own and showed the timetable. Most of its error is a delay that belongs to another trip (see AMB below).

Ten minutes ahead, by operator: AMB 0.95 (20,985 comparisons), Rubíbus 0.93, the Generalitat's lines 1.23, Moventis Vallès 1.47, Calafell 1.49 (184), Moventis 1.66, Sagalés 1.79. They come from one morning; those with few comparisons will move.

- **The time shown jumps less.** From one minute to the next it changed by more than a minute in 51.5% of the steps before, and in 3.7% now. Back and forth: 18.2% and 0.06%.
- **The trip we work out** agrees with the one Sagalés gives. Without using theirs, the delay differed by 0.81 minutes in the middle of 893 readings, and by 0.60 where both took the same trip (539). The limit to turn it on was 2 minutes.
- **AMB and Moventis' own delays** differ from ours by 3.6 and 2.5 minutes in the middle. AMB's feed names a bus on its present trip and on the next ones, and often the delay is another trip's: buses "28 minutes late" ran to time.
- **Trains**, which keep their operator's times: Rodalies 2.32 ten minutes ahead (timetable 3.82), FGC 0.70 (1.05), Trambaix 0.73 (0.82).
- **66 of the 352 lines with GPS that ran that morning still have no delay.** For 55, no timetable we have contains their trips, so there is nothing to compare with: 32 of the AMB (among them 1316, L51A, L57A, L63, L68, V41, V42, e1), 11 of Moventis Vallès (L1–L5, L7A, L7C, L8, L9, L11), 11 of Sagalés and Moventis' C-10. The other 11 have trips, but none fitted clearly better than the rest: AMB's 446, N3, N5 and N13, and Sagalés' 424, 466, 622, 740, L-1, L-6 and L-7.

## What was tried and left out

- **Every section at the timetable's speed plus the present delay** ("flat"): 1.91 at 10 minutes, twice the error.
- **Only the learned times, without how the roads are going now:** 1.05 at 10 minutes and 1.64 at 20, against 0.99 and 1.51.
- **The pace of the line or of the bus instead of the operator's:** no better.
- **How fast the present pace fades out:** made no difference worth having.
- **Waiting at stops where a bus is early:** worse.
