package main

// The typed readers of historydb_rows.go against plain SQL over the views, on
// randomised rows.

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

const rowsTestN = 3000

// rowsTestSpan is the period the random rows lie in: three days around a
// Madrid midnight, yesterday.
func rowsTestSpan() (since, until, midnight float64) {
	midnight = testDayBaseMs(1, 0)
	return midnight - 36*3600*1000, midnight + 36*3600*1000, midnight
}

type randomRows struct{ *rand.Rand }

func pick[T any](r randomRows, values ...T) T { return values[r.IntN(len(values))] }

func (r randomRows) clock() any {
	return pick[any](r, "10:05", "23:59:59", "00:00", "00:00:00", "07:30:09", "25:10", "", nil, "odd text", "7:05", "10:75", "10:05:00 ")
}

func (r randomRows) stop() string {
	if r.IntN(200) == 0 {
		return "Rare Stop"
	}
	return pick(r, "Pl. Tereses", "Rodalies", "Parc Central", "Cotxeres", "Cotxeres Mataró", "DIPÒSIT COTXERES")
}

func (r randomRows) ts(since, until, midnight float64) float64 {
	switch r.IntN(12) {
	case 0:
		return since
	case 1:
		return until
	case 2:
		return midnight
	case 3, 4: // many equal timestamps
		return since + float64(r.IntN(100))*600_000
	}
	return since + float64(r.Int64N(int64(until-since)))
}

// seedRandomRows writes rowsTestN visits and delay samples through the views.
func seedRandomRows(t *testing.T, h *HistoryDB) {
	t.Helper()
	since, until, midnight := rowsTestSpan()
	r := randomRows{rand.New(rand.NewPCG(1, 2))}
	if err := h.withTx(func() error {
		for range rowsTestN {
			agency := pick(r, "mataro", "mataro", "mataro", "fgc", "rodalies")
			last := r.ts(since, until, midnight)
			if _, err := h.run(`
				INSERT INTO stop_visits (vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count,
					scheduled_time, actual_time, times_source, is_realtime, measured_delay_mins, source, measured_method, trip_agrees, agency_id, mode)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				pick(r, "", "2601", "2602", "2603", "2604", "fgc-1"), pick(r, "L1", "L1", "l2", "L2", "L8", "R1", "N-99"),
				pick[any](r, "0", "1", "", nil), r.stop(), last-float64(r.IntN(3)*15000), last,
				float64(r.IntN(60)-20), float64(1+r.IntN(5)), r.clock(), r.clock(),
				pick[any](r, "siri", "", nil), pick[any](r, 0.0, 1.0, nil), pick[any](r, nil, -1.5, 0.0, 7.0),
				pick[any](r, "live", "backfill", nil), pick[any](r, "operator_trip", "", nil), pick[any](r, 0.0, 1.0, nil),
				agency, pick(r, "bus", "rail"),
			); err != nil {
				return err
			}
			if _, err := h.run(`
				INSERT INTO delay_logs (vehicle_id, line_id, line_code, agency, stop_id, stop_name, delay_mins, scheduled_time, actual_time,
					is_realtime, is_delayed, timestamp, direction, times_source, observed_at, agency_id, mode)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				pick[any](r, "", nil, "2601", "2602", "2603", "2604", "9", "10"), pick(r, "1", "2", "CAT_GEN_3"),
				pick(r, "L1", "L1", "l2", "L2", "L8", "R1"), pick[any](r, "Mataró Bus", "FGC", nil), pick[any](r, "s1", "s2", nil),
				pick[any](r, r.stop(), nil), pick[any](r, float64(r.IntN(60)-20), float64(r.IntN(10)), nil), r.clock(), r.clock(),
				pick[any](r, 0.0, 1.0, nil), pick(r, 0.0, 1.0), r.ts(since, until, midnight), pick[any](r, "0", "1", "", nil),
				pick[any](r, "siri", "", nil), pick[any](r, nil, since, midnight), agency, pick(r, "bus", "rail"),
			); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed random rows: %v", err)
	}
}

// randomRowsScopes is every combination of the options of rowScope.
func randomRowsScopes(table string) []rowScope {
	since, until, midnight := rowsTestSpan()
	wheres := []struct {
		sql  string
		args []any
	}{
		{},
		{sql: map[string]string{"stop_visits": mataroVisitsScopeSQL, "delay_logs": mataroScopeSQL}[table]},
		{sql: " AND line_code IN (?, ?) AND agency_id = ?", args: []any{"L1", "l2", "mataro"}},
		{sql: " AND stop_name = ? AND agency_id = ?", args: []any{"Rare Stop", "mataro"}}, // few kinds
		{sql: " AND line_code = ?", args: []any{"nowhere"}},
	}
	var out []rowScope
	for _, w := range wheres {
		for _, untilOpen := range []bool{false, true} {
			for _, ids := range [][2]int64{{0, 0}, {0, rowsTestN / 2}, {rowsTestN / 2, 0}} {
				for _, hasMin := range []bool{false, true} {
					for _, anyDelay := range []bool{false, true} {
						sc := rowScope{since: since, until: until, untilOpen: untilOpen, afterID: ids[0], maxID: ids[1],
							where: w.sql, args: w.args, hasMinDelay: hasMin, anyDelay: anyDelay}
						if hasMin {
							sc.minDelay = 5
						}
						if untilOpen {
							sc.since = midnight
						}
						out = append(out, sc)
					}
				}
			}
		}
	}
	return out
}

// viewRows runs the SQL a scope stands for over a view.
func viewRows(t *testing.T, r *dbReader, cols, table, tsCol string, sc rowScope, tail string) []string {
	t.Helper()
	cond, args := sc.cond(tsCol)
	rows, err := r.all("SELECT "+cols+" FROM "+table+" WHERE "+cond+sc.where+tail, append(args, sc.args...)...)
	if err != nil {
		t.Fatalf("view query: %v", err)
	}
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = string(toJSON(row))
	}
	return out
}

func diffRows(t *testing.T, what string, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("%s: row %d differs\ngot:  %s\nwant: %s", what, i, got[i], want[i])
		}
	}
	t.Fatalf("%s: %d rows, want %d", what, len(got), len(want))
}

func nullAny(valid bool, v any) any {
	if valid {
		return v
	}
	return nil
}

const (
	visitViewCols = "id, vehicle_id, line_code, stop_name, direction, source, measured_method, is_realtime, trip_agrees, times_source, " +
		"first_ts, last_ts, delay_mins, sample_count, measured_delay_mins, scheduled_time, actual_time"
	delayViewCols = "id, vehicle_id, line_code, line_id, agency, stop_id, stop_name, direction, is_realtime, times_source, " +
		"timestamp, delay_mins, scheduled_time, actual_time"
)

func visitRowJSON(v *visitRow) string {
	k := v.kind
	s, a := v.scheduled.str(), v.actual.str()
	return string(toJSON(O(
		"id", float64(v.id), "vehicle_id", v.vehicleID, "line_code", nullStrToAny(k.lineCode), "stop_name", nullStrToAny(k.stopName),
		"direction", nullStrToAny(k.direction), "source", nullStrToAny(k.source), "measured_method", nullStrToAny(k.measuredMethod),
		"is_realtime", numScanToAny(k.isRealtime), "trip_agrees", numScanToAny(k.tripAgrees), "times_source", nullStrToAny(k.timesSource),
		"first_ts", v.firstTs, "last_ts", v.lastTs, "delay_mins", v.delay, "sample_count", v.samples,
		"measured_delay_mins", numScanToAny(v.measured),
		"scheduled_time", nullAny(s.Valid, s.String), "actual_time", nullAny(a.Valid, a.String),
	)))
}

func delayRowJSON(d *delayRow) string {
	k := d.kind
	s, a := d.scheduled.str(), d.actual.str()
	return string(toJSON(O(
		"id", float64(d.id), "vehicle_id", d.vehicleID, "line_code", nullStrToAny(k.lineCode), "line_id", nullStrToAny(k.lineID),
		"agency", nullStrToAny(k.agency), "stop_id", nullStrToAny(k.stopID), "stop_name", nullStrToAny(k.stopName),
		"direction", nullStrToAny(k.direction), "is_realtime", numScanToAny(k.isRealtime), "times_source", nullStrToAny(k.timesSource),
		"timestamp", d.ts, "delay_mins", d.delay, "scheduled_time", nullAny(s.Valid, s.String), "actual_time", nullAny(a.Valid, a.String),
	)))
}

func openRandomRowsReader(t *testing.T) (*HistoryDB, *dbReader) {
	t.Helper()
	loadTestSchedules(t)
	h := newIsolatedTestHistoryDB(t)
	seedRandomRows(t, h)
	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	t.Cleanup(r.close)
	return h, r
}

func TestViewsReturnWhatWasInserted(t *testing.T) {
	h := newIsolatedTestHistoryDB(t)
	for _, clock := range []any{"10:05", "23:59:59", "00:00", "00:00:00", "99:59", "", nil, "odd", "7:05", "10:75"} {
		if _, err := h.run(`INSERT INTO stop_visits (vehicle_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count, scheduled_time, actual_time)
			VALUES ('1', 'L1', 's', 5, 10, 0, 1, ?, ?)`, clock, clock); err != nil {
			t.Fatalf("insert visit %v: %v", clock, err)
		}
		if _, err := h.run(`INSERT INTO delay_logs (line_id, line_code, timestamp, scheduled_time, actual_time) VALUES ('1', 'L1', 10, ?, ?)`,
			clock, clock); err != nil {
			t.Fatalf("insert delay %v: %v", clock, err)
		}
		// A visit without a time of its own has "", a delay sample keeps NULL.
		visitWant := clock
		if clock == nil {
			visitWant = ""
		}
		for table, want := range map[string]any{"stop_visits": visitWant, "delay_logs": clock} {
			row, err := h.get("SELECT scheduled_time, actual_time FROM " + table + " ORDER BY id DESC LIMIT 1")
			if err != nil {
				t.Fatalf("read %s: %v", table, err)
			}
			if got, exp := string(toJSON(row)), string(toJSON(O("scheduled_time", want, "actual_time", want))); got != exp {
				t.Errorf("%s: inserted %v, read %s, want %s", table, clock, got, exp)
			}
		}
	}
}

func TestEachVisitMatchesViewSQL(t *testing.T) {
	h, r := openRandomRowsReader(t)
	var byKind, byOperator bool
	defer func() { h.queryHook = nil }()

	for _, sc := range randomRowsScopes("stop_visits") {
		for _, details := range []bool{false, true} {
			// Only the walk through an operator's period is ordered; the lookup
			// by kind follows the index.
			byKindNow := false
			h.queryHook = func(q string) {
				if strings.Contains(q, "INDEXED BY idx_visits_kind_time") {
					byKind, byKindNow = true, true
				} else if strings.Contains(q, "FROM visits WHERE operator = ") {
					byOperator = true
				}
			}
			var got []string
			var ids []int64
			lastTs := map[int64]float64{}
			var lastID int64
			unordered := 0
			if err := r.eachVisit(visitScan{rowScope: sc, withDetails: details}, func(v *visitRow) error {
				if sc.afterID > 0 { // read by id
					if v.id <= lastID {
						unordered++
					}
					lastID = v.id
				} else if v.lastTs < lastTs[v.kind.operator] {
					unordered++
				}
				lastTs[v.kind.operator] = v.lastTs
				ids = append(ids, v.id)
				if details {
					got = append(got, visitRowJSON(v))
				}
				return nil
			}); err != nil {
				t.Fatalf("eachVisit: %v", err)
			}
			if unordered > 0 && (sc.afterID > 0 || !byKindNow) {
				t.Errorf("eachVisit %+v: %d rows out of order", sc, unordered)
			}
			if details {
				slices.SortFunc(got, byRowID)
				want := viewRows(t, r, visitViewCols, "stop_visits", "last_ts", sc, " ORDER BY id")
				slices.SortFunc(want, byRowID)
				diffRows(t, "eachVisit "+sc.where, got, want)
				continue
			}
			slices.Sort(ids)
			cond, args := sc.cond("last_ts")
			want, err := r.queryInt64s("SELECT id FROM stop_visits WHERE "+cond+sc.where+" ORDER BY id", append(args, sc.args...)...)
			if err != nil {
				t.Fatalf("view ids: %v", err)
			}
			if !slices.Equal(ids, want) {
				t.Fatalf("eachVisit %+v: %d rows, the view has %d", sc, len(ids), len(want))
			}
		}
		has, err := r.hasVisits(sc)
		if err != nil {
			t.Fatalf("hasVisits: %v", err)
		}
		if want := len(viewRows(t, r, "id", "stop_visits", "last_ts", sc, " LIMIT 1")) > 0; has != want {
			t.Fatalf("hasVisits %+v = %v, want %v", sc, has, want)
		}
	}
	if !byKind || !byOperator {
		t.Errorf("expected both read paths to be used: byKind=%v byOperator=%v", byKind, byOperator)
	}
}

// byRowID orders rows written as JSON objects that begin with their id.
func byRowID(a, b string) int {
	id := func(s string) string { return s[:strings.IndexByte(s, ',')] }
	if x, y := id(a), id(b); len(x) != len(y) {
		return len(x) - len(y)
	} else {
		return strings.Compare(x, y)
	}
}

func TestEachDelayMatchesViewSQL(t *testing.T) {
	_, r := openRandomRowsReader(t)
	for _, sc := range randomRowsScopes("delay_logs") {
		for _, named := range []bool{false, true} {
			var got []string
			if err := r.eachDelay(delayScan{rowScope: sc, withTimes: true, namedVehicle: named}, func(d *delayRow) error {
				got = append(got, delayRowJSON(d))
				return nil
			}); err != nil {
				t.Fatalf("eachDelay: %v", err)
			}
			tail := " ORDER BY vehicle_id, timestamp, id"
			if named {
				tail = " AND vehicle_id <> ''" + tail
			}
			diffRows(t, "eachDelay "+sc.where, got, viewRows(t, r, delayViewCols, "delay_logs", "timestamp", sc, tail))
		}
	}
}

func TestCountVisitsMatchesViewSQL(t *testing.T) {
	_, r := openRandomRowsReader(t)
	for _, sc := range randomRowsScopes("stop_visits") {
		counts, err := r.countVisits(sc)
		if err != nil {
			t.Fatalf("countVisits: %v", err)
		}
		got := make([]string, len(counts))
		for i, c := range counts {
			got[i] = string(toJSON(O("vehicle_id", c.vehicleID, "line_code", c.lineCode, "n", c.n)))
		}
		diffRows(t, "countVisits "+sc.where, got,
			viewRows(t, r, "vehicle_id, line_code, COUNT(*) AS n", "stop_visits", "last_ts", sc, " GROUP BY 1, 2 ORDER BY 1, 2"))
	}
}

func TestRowExcluderMatchesViewSQL(t *testing.T) {
	_, r := openRandomRowsReader(t)
	since, until, _ := rowsTestSpan()
	rnd := randomRows{rand.New(rand.NewPCG(3, 4))}
	var windows []*Obj
	for range 40 {
		from := since + float64(rnd.Int64N(int64(until-since)))
		windows = append(windows, O("vehicleId", pick(rnd, "2601", "2602", "9", "fgc-1", "unknown"), "lineCode", pick(rnd, "L1", "L2", "L8"),
			"staleFromTs", from, "staleToTs", from+float64(rnd.IntN(3*3600*1000))))
	}
	if err := r.setRelinkWindows(windows); err != nil {
		t.Fatalf("setRelinkWindows: %v", err)
	}
	seedTestTempRelinkWindows(t, r, windows)

	sc := rowScope{since: since, until: until}
	gotVisits, gotDelays := excludedIDs(t, r, r.relinkIdx, sc, sc)
	var gotPhantom []int64
	x, err := r.newRowExcluder(r.relinkIdx)
	if err != nil {
		t.Fatalf("newRowExcluder: %v", err)
	}
	if err := r.eachDelay(delayScan{rowScope: sc}, func(d *delayRow) error {
		if x.phantomDelay(d) {
			gotPhantom = append(gotPhantom, d.id)
		}
		return nil
	}); err != nil {
		t.Fatalf("eachDelay: %v", err)
	}
	slices.Sort(gotPhantom)

	cond := func(ts, filter string) []int64 {
		table := "delay_logs"
		if ts == "last_ts" {
			table = "stop_visits"
		}
		ids, err := r.queryInt64s("SELECT id FROM "+table+" WHERE "+ts+" >= ? AND "+ts+" <= ? AND "+validDelaySQL+" AND ("+filter+") ORDER BY id", since, until)
		if err != nil {
			t.Fatalf("view ids: %v", err)
		}
		return ids
	}
	for name, c := range map[string]struct{ got, want []int64 }{
		"visits":        {gotVisits, cond("last_ts", testVisitInRelinkSQL+" OR is_telemetry_anomaly(last_ts, delay_mins, stop_name, line_code) = 1")},
		"delays":        {gotDelays, cond("timestamp", testInRelinkSQL+" OR is_telemetry_anomaly(timestamp, delay_mins, stop_name, line_code) = 1")},
		"phantomDelays": {gotPhantom, cond("timestamp", testInRelinkSQL)},
	} {
		if len(c.want) == 0 {
			t.Errorf("%s: the fixture leaves nothing out", name)
		}
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: rowExcluder leaves out %d rows, SQL %d", name, len(c.got), len(c.want))
		}
	}
}
