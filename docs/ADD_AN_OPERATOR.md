# Adding an operator

For a bus operator whose live data comes from its website, its app or an open
file. Railways with their own GTFS-RT feed go through `app/gtfsrtpoll.go`
instead: add a `gtfsRtFeed` next to the ones in that file.

[`app/exampleoperator_test.go`](../app/exampleoperator_test.go) holds a complete
made-up operator, "Bus de Valldor", and a test that takes these steps and looks
at every place where an operator must show up. Copy its first part.

## Before any code: may we?

- Read its `robots.txt` and obey it, the crawl delay too. Stop at a login, a
  password, a captcha, a 401 or a 403. Never use a key or password found inside
  a page or an app.
- Find out how often its own page asks. We never ask more often than that.
- A source the operator does not offer for this is labelled "font no oficial".
- Note what it really says: a measured position, a predicted time, or neither.
  An estimate is never shown as GPS, and a timetable never as live.

## The steps

1. **The timetable.** In `app/cataloniaurban.go`, an `operatorInfo` in
   `cataloniaUrbanOperators` and its GTFS in `cataloniaUrbanSources`. From these
   two come the lines, stops, the planner, the duplicate check and the warning
   that a timetable runs out. A town that is already inside `atm_urban` needs
   neither: its lines have a prefix (`CAL-`, `RUB-`).
2. **Its own file**, copied from the example. Use what is there:

   | For | Use | In |
   | --- | --- | --- |
   | asking, its rest after a failure, the largest answer | `webSource` | `app/websource.go` |
   | keeping an answer and sharing it between visitors | `answers` | `app/websource.go` |
   | asking again and again until the server stops | `runPoller` | `app/webpollers.go` |
   | logging a failure once, not at every turn | `pollFailures` | `app/webpollers.go` |
   | telling the pages that it fails | `sourcesHealth.note` | `app/silentsource.go` |
   | answers that cannot be true | `noPosition`, `allAtOnePoint`, `sameAnswers`, `clockAhead` | `app/believable.go` |
   | a bus on the map | `feedBus`, `feedBusesJSON` | `app/feedbus.go` |
   | a stop's board: predictions, then the timetable | `forecastBoard` | `app/stopforecast.go` |
   | buses estimated from predicted times | `estimatedFleet`, `app/tripruns.go` | `app/moventisestimate.go` |

3. **Its name as a source**: a `src…` constant in `app/silentsource.go`.
4. **Its row** in `app/busfeeds.go`. The map, the line's page, the stop's board,
   the "its source is not answering" notice, the reports and `/mcp` all read the
   table; nothing else lists operators. The first row that knows a line
   wins, so measured positions go before estimates.
5. **Its credit** in `trainAttribution` (`app/trains.go`).
6. **With GPS**: `busSpeedAgencies` (`app/busspeeds.go`) for speeds and
   `gpsTripAgencies` (`app/gpsclock.go`) for its trips and delays.
   **Estimated**: `operatorProvenanceFor` (`app/agency.go`), so that no page
   calls it GPS.
7. **Its setting**, `ARRIBO_<NAME>`, off unless it is `1`: `compose.yaml`,
   `deploy/dev/compose.yaml`, and the tables of `OPERATIONS.md`, `README.md` and
   `CLAUDE.md`.
8. **What we say about it**: [DATA_SOURCES.md](DATA_SOURCES.md); an entry in
   `PROVIDERS` of `scripts/tracking_inventory.js`, then
   `node scripts/tracking_inventory.js --render`; `NOTICE`; and the sources page
   (`web/src/pages/fonts/operators.ts`, texts in Catalan, Spanish and English in
   `web/src/shared/i18n/dict/`).
9. **Its failure**: a stand-in in `standSources` (`app/standin_test.go`), so that
   the outage tests break it in every way they know. Then its own tests, with
   saved answers; a test never asks the real site.

Run the server with only the new setting on and look at the line's page, a stop
and the map, on a phone and on a computer.

## How each one is asked, and why they differ

The way of asking is one; the numbers are each source's own. They come from its
`robots.txt`, from how often its own page asks, or from how it has failed.

| Operator | Between questions | Kept for | After a failure |
| --- | --- | --- | --- |
| Moventis (Mataró, Maresme, Vallès, Lleida) | 11 s, one queue for all (its `robots.txt` says 10) | 60 s at Lleida and the hub stops | 1 to 10 min, and longer gaps |
| Sagalés | 0.9 s; directions without buses every 4th round | until the next round | up to 1 min |
| TMG Girona | 12 s | 20 s | 15 s to 5 min |
| Reus | 12 s | 25 s | 5 s to 5 min |
| Rubí | 4 s; 5 min when no bus runs | 20 s | 15 s to 10 min |
| Calafell (HIFE) | 8 s; 5 min when no bus runs | until the next answer | 15 s to 10 min |
| Monbus | 5 s; a page every 1 min with buses, 10 min without | until the next answer | 30 s to 30 min |
| Figueres | only when a stop is open, one question at a time | 20 s | 15 s to 10 min |
| TMB stops | only when a stop is open | 20 s | 8 s to 5 min |
| T-mobilitat | 1 min, one file | until the next file | longer each time |
| AMB's app | 20 s | until the next answer | up to 5 min |

What stays apart on purpose:

- **Moventis' queue** (`app/moventis.go`, `app/moventisnaplive.go`,
  `app/moventisvalles.go`, `app/lleida.go`): four pollers and the visitors share
  one turn, and a visitor may pass in front. No other source needs it; putting
  it in `webSource` would make eight simple sources carry it.
- **FGC's daily quota** and **TRAM's token**: only they have one.
- **SIRI** in Mataró: a different protocol, and its answers feed the history.
- **Walking and street search** (`app/walkgeo.go`, `app/geocode.go`): a visitor is
  waiting, so they give up early instead of trying again later.
