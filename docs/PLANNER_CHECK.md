# Checking the journey planner

Two checks: a small automatic test that runs with the Go suite, and 290 trips
across Catalonia that are run by hand against a full server.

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
| `change` | there is less than the walk plus a minute to change |
| `walk` | a walk is missing, shorter than the straight line, much longer or over the limit |
| `direct-missed` | a ride without changes, between stops within 400 m of both ends, is not offered (3 minutes and 250 m of slack) |
| `dominated` | a route is no better than another of the same answer in departure, arrival, changes or walking |
| `no-service` | a place without service gets a route |

`direct-missed` is also the check that a town's own line is offered instead of a
way through another town. It only compares rides without changes.

With Renfe's long-distance trains loaded (`ARRIBO_RENFE_LD=1`), eight trips fail
`dominated` on purpose: `bcn-02`, `bcn-03`, `bcn-32`, `night-08`, `night-09`,
`holiday-18`, `typed-01` and `typed-04`. The planner keeps the regional train or bus beside a faster AVE
or Avant, because that seat must be booked and its price is not known
(`reservedTrain` in `app/renfeldplan.go`). The check does not make an exception
for it, so any other trip in that list is a real fault.

## Trips that are not certain

- `dst-05`, `06`, `08` to `14` are on days some timetables do not reach yet. The
  planner uses the same weekday and does not say so. The script lists them apart
  and does not check those rides.
- `holiday-22` (Blanes to Lloret) is the one failure left. The Generalitat's
  L0168 is hidden on purpose in favour of Moventis' own line, whose times differ.
- `bcn-23` (Puigcerdà to Barcelona, 14:00) arrives at night. With R3 cut short,
  the train needs two changes, and the planner makes one.
- `city-29` (inside Rubí, 22 December) arrives the next day: the saved Rubí
  timetable starts on the 23rd.
- `holiday-13` (two points 300 m apart in Vilafranca) gets an empty answer, not
  a walk.
- Walks were checked as the offline server draws them: straight lines with a
  detour factor, with no walking router. Whether a path really exists, across a
  river or a motorway, is not checked.
- Terrassa's own buses have no current timetable, so their trips are answered
  with other operators or with a note that the timetable has expired.
- Live delays and cancellations are not part of the check.
