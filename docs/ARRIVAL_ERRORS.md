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

**RESULTS**
