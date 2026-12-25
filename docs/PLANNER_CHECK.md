# Checking the journey planner

Three checks: a small automatic test that runs with the Go suite, 290 trips
across Catalonia whose answers must not be wrong, and 400 town pairs whose answers
must be as good as the best there is. The last two are run by hand against a full
server.

## The automatic test

[app/planner_trips_test.go](../app/planner_trips_test.go) plans on small cuts of
the operators' public timetables (`app/testdata/planner`, about 500 KB): one case
for each fault found, a holiday, a Sunday, two stops next to each other, the
night the clocks go forward and a place without service.

The cuts come from the imported databases:

```bash
node scripts/planner_fixtures.js <DATA_DIR>/gtfs
```

A new import changes times, so check the pinned routes again after rebuilding.

## The 290 trips

The trips are in [test/fixtures/planner_trips.json](../test/fixtures/planner_trips.json):
public places only (stations, hospitals, town halls, squares, summits). Kinds:
inside a town, between towns, to and from Barcelona, night, last of the day,
Sundays and holidays, the two daylight-saving days, stops next to each other,
typed names and places without service.

[scripts/planner_check.js](../scripts/planner_check.js) asks a server for each
and checks the answers against the timetable databases, not against the server.
The server needs every operator's timetable and `TRUSTED_PROXIES=127.0.0.1`.
The dates are around December 2026, so freeze its clock
(`ARRIBO_FAKE_EPOCH_MS`, `ARRIBO_FAKE_RATE=0`) and pass the same day:

```bash
node scripts/planner_check.js --base http://127.0.0.1:3000 --db <DATA_DIR>/gtfs \
  --today 2026-12-22 --out report.json
```

`--only id,id` asks some trips, `--repeat 3` is for timing, `--compare
older.json` lists what changed. The script prints no coordinates.

| Check | A trip fails when |
| --- | --- |
| `http` | the server refuses a good request, or accepts a time that does not exist |
| `ride` | a ride is not in the timetable that day, at that time, in that direction |
| `time` | times go backwards, or the first ride cannot be reached |
| `change` | there is less than the walk plus a minute to change, or a bus said to go on with its passengers does not turn round there or is not the first to leave |
| `walk` | a walk is missing, shorter than the straight line, much longer or over the limit |
| `direct-missed` | a ride without changes, between stops within 400 m of both ends, is not offered (3 minutes and 250 m of slack) |
| `dominated` | a route is no better than another of the same answer in departure, arrival, changes or walking |
| `no-service` | a place without service gets a route |

`direct-missed` is also the check that a town's own line is offered instead of a
way through another town. It only compares rides without changes.

An answer has two lists. `itineraries` holds the sure journeys. `toCheck` holds the
ones a visitor has to look into first, under their own heading on the page: a
long-distance train, whose seat must be booked and whose price is not known
(`reservedTrain` in `app/renfeldplan.go`), and a bus that is in the
Generalitat's timetable but not in its operator's. The script checks every ride
of both. `dominated` compares within each list, so a train to book does not
remove the regional one next to it; a route put in `toCheck` without one of
those two reasons fails. `direct-missed` accepts a ride from either list.

All 290 trips pass, with `ARRIBO_RENFE_LD=1` and without. If the two lists were
one, eight trips would have a beaten route with the long-distance trains loaded.

## Lines published twice

45 lines of the Generalitat are hidden because their operator publishes them
too. The two timetables are not equal, so a ride is hidden only when the operator
has it (`app/railplan_hidden.go`):

- Between places that no line of the operator joins, the Generalitat's ride is an
  ordinary one, unless the operator has a bus there within 8 minutes. Torres de
  Segre, L'Albagés and El Cogul to Lleida depend on this.
- Between places that the operator joins, but at another time, it goes to
  `toCheck`, without changes and only if it arrives more than 3 minutes before
  every sure journey.
  Example: `holiday-22`, Blanes to Lloret on a Sunday. L0168 has a bus at 10:10;
  the operator's L1 has 10:00 and 10:30.

## Trips that are not certain

- `dst-05`, `06`, `08` to `14` are on days some timetables do not reach yet. The
  planner uses the same weekday and does not say so. The script lists them apart
  and does not check those rides.
- `bcn-23` (Puigcerdà to Barcelona, 14:00) arrives at night, because R3 is cut short.
- `city-29` (inside Rubí, 22 December) arrives the next day: the saved Rubí
  timetable starts on the 23rd.
- `holiday-13` (two points 300 m apart in Vilafranca) gets an empty answer, not
  a walk.
- Walks were checked without a walking service. Between stops, the pairs with a river, a
  motorway or the railway in between have their real length (`src/data/stop_walks.json`);
  the first and last walk are straight lines with a detour factor.
- Terrassa's own buses have no current timetable, so their trips are answered
  with other operators or with a note that the timetable has expired.
- Live delays and cancellations are not part of the check.

## The 400 town pairs

[test/fixtures/planner_towns.json](../test/fixtures/planner_towns.json) has 400
trips from any town to any other: the capitals of all comarques, Barcelona, the
coast, the mountains, hospitals, universities, airports, Sundays, nights and the
last trips of the day. Public places only. The clock is 22 December 2026, 09:00;
the trips are on 23, 27 and 29 December and 14 January.

[scripts/planner_truth.js](../scripts/planner_truth.js) works out the best answer
for each, slowly and simply, without the server's code: it looks at every ride
between two stops in the order they leave, over all timetables at once, with up to
four changes. Its rules are the planner's: 2 km on foot in all, 400 m to change, and the
time to change of *Changes* and the walks round rivers and railways (*Walks*) in
[OPERATIONS.md](../OPERATIONS.md). Sharing the trips among processes it takes about
eight minutes:

```bash
node scripts/planner_truth.js --db <DATA_DIR>/gtfs --out truth.json --jobs 8
node scripts/planner_towns.js --base http://127.0.0.1:3000 --truth truth.json --show 20
```

The checks of the 290 trips hold for these too: run `planner_check.js` with
`--trips test/fixtures/planner_towns.json`. The comparison alone does not see an answer that
is impossible and no quicker than the best one.

`--only id --print` prints the best trips with their rides, to follow them in the
timetables by hand. Ten were, one of each kind: every ride is in its operator's timetable on
that day, at those times. Twelve pairs have no trip within 2 km on foot (La Molina's
station is 2.3 km from the village).

Of the 388 pairs with a trip, the planner before this search left 51 without an answer and
was over 15% slower in 78. Now both are 0; 5 have the best trip only in `toCheck`.

The same 690 trips were also asked with an hour to arrive by (none arrives later than that) and
without stairs (no answer uses a stop or a vehicle known to have them), and every trip shown was
shared and opened again. Prices were checked on 50 of them: a price comes out only when all the rides
are the ATM's with known zones, or all Mataró Bus; anything else says nothing.

| Result | Meaning |
| --- | --- |
| none | the server finds nothing and a trip exists |
| slower | the best answer takes over 15% longer than the best trip |
| apart | it is as quick, but only among those to check: a booked train, a closed section, a bus one of two timetables lacks |
| better | the server is quicker than the comparison: one of the two is wrong |
