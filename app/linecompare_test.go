package main

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func answered(t *testing.T, s *Server, url string, fn func(*xreq, *xres) error) *Obj {
	t.Helper()
	res := runHandlerReq(t, s, http.MethodGet, url, nil, fn)
	v, err := parseJSON(res.body)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	return v.(*Obj)
}

func TestDelayProfile(t *testing.T) {
	var p delayProfile
	for i, m := range []float64{-3, -1, 0, 2, 3, 4, 10, 20} {
		p.add(m, float64(1000+i), 8)
	}
	p.add(1, 5000, 9)
	o := p.toObj(O())
	for k, want := range map[string]any{"samples": 9.0, "avgDelay": 4.0, "medianDelay": 2.0, "p90Delay": 20.0, "onTimePct": 55.6, "earlyPct": 11.1, "latePct": 33.3, "firstTs": 1000.0, "lastTs": 5000.0} {
		if got := o.Get(k); got != want {
			t.Errorf("%s: %v, want %v", k, got, want)
		}
	}
	if hours := o.Get("byHour").([]any); len(hours) != 1 || hours[0].(*Obj).Get("hour") != "08" {
		t.Errorf("an hour with one observation should be left out: %s", toJSON(hours))
	}
	if o := (&delayProfile{}).toObj(O()); o.Get("samples") != 0.0 || o.Has("avgDelay") {
		t.Errorf("no data: %s", toJSON(o))
	}
}

func TestLineDelayProfileKeepsOperatorsApart(t *testing.T) {
	h := newIsolatedTestHistoryDB(t)
	now := float64(nowMs())
	for i, v := range []struct {
		agency, line string
		delay        float64
	}{{"fgc", "L6", 2}, {"fgc", "L6", 4}, {"fgc", "S1", 30}, {"renfe_rodalies", "L6", 50}} {
		ts := now - float64(i+1)*60000
		h.recordStopVisit(O("vehicleId", "trip"+numToString(float64(i)), "lineCode", v.line, "stopName", "Gràcia", "firstTs", ts, "lastTs", ts,
			"delayMins", v.delay, "sampleCount", 1.0, "isRealTime", true, "agencyId", v.agency, "mode", "rail"))
	}
	p, err := h.lineDelayProfile(context.Background(), "fgc", "L6", 24)
	if err != nil {
		t.Fatal(err)
	}
	if o := p.toObj(O()); o.Get("samples") != 2.0 || o.Get("avgDelay") != 3.0 {
		t.Errorf("fgc L6: %s", toJSON(o))
	}
}

func TestLiveLineProfiles(t *testing.T) {
	now := time.Now()
	store := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	store.record("amb", "B25", "Plaça", "trip1", 120, now)
	store.record("amb", "B24", "Plaça", "trip2", 900, now)
	if o := store.lineProfile("amb", "B25", 24, now).toObj(O()); o.Get("samples") != 1.0 || o.Get("avgDelay") != 2.0 {
		t.Errorf("amb: %s", toJSON(o))
	}
	mov := &movDelayTracker{byKey: map[[3]int64]movDelayObs{
		{1, 1, 1}: {LineCode: "C-10", SchedUnix: now.Unix(), ObservedAt: now.Unix(), DelaySec: 300},
		{1, 2, 1}: {LineCode: "C-10", SchedUnix: now.Unix(), ObservedAt: now.Unix() - 30*3600, DelaySec: 3000},
		{2, 1, 1}: {LineCode: "C-20", SchedUnix: now.Unix(), ObservedAt: now.Unix(), DelaySec: 3000},
	}}
	if o := mov.lineProfile("C-10", 24, now).toObj(O()); o.Get("samples") != 1.0 || o.Get("avgDelay") != 5.0 {
		t.Errorf("moventis: %s", toJSON(o))
	}
	if n := (*movDelayTracker)(nil).lineProfile("C-10", 24, now).toObj(O()).Get("samples"); n != 0.0 {
		t.Errorf("without Moventis: %v", n)
	}
}

func TestCompareEndpoint(t *testing.T) {
	var asked []string
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		o := args.(*Obj)
		asked = append(asked, op+" "+o.Str("agencyId")+" "+o.Str("line")+" "+numToString(o.Num("hours")))
		return O("samples", 5.0, "avgDelay", 1.5), nil
	})
	got := answered(t, s, "/api/analytics/compare?lines=fgc:S1,amb:B25,fgc:S1&hours=48", s.hCompare)
	lines := objList(got.Get("lines"))
	if len(lines) != 2 || got.Get("hours") != 48.0 || got.Get("onTimeMaxMins") != 3.0 {
		t.Fatalf("answer: %s", toJSON(got))
	}
	if l := lines[0]; l.Str("agencyId") != "fgc" || l.Get("avgDelay") != 1.5 || l.Str("tier") == "" || l.Has("history") {
		t.Errorf("fgc: %s", toJSON(l))
	}
	if l := lines[1]; l.Str("agencyId") != "amb" || l.Get("samples") == nil {
		t.Errorf("amb: %s", toJSON(l))
	}
	if len(asked) != 1 || asked[0] != "getLineDelayProfile fgc S1 48" {
		t.Errorf("only operators with a history go to the database: %v", asked)
	}
	for _, q := range []string{"", "lines=", "lines=nobody:1", "lines=fgc", "lines=fgc:A,fgc:B,fgc:C,fgc:D,fgc:E", "lines=mataro:L99"} {
		if got := answered(t, s, "/api/analytics/compare?"+q, s.hCompare); got.Get("success") != false {
			t.Errorf("%q should be refused: %s", q, toJSON(got))
		}
	}
}

func TestSpeedsEndpoint(t *testing.T) {
	busSpeedTestCatalog(t)
	s := newTestServer(t, func(string, any, float64) (any, error) {
		return []any{O("dir", 0.0, "from", "A", "to", "B", "runs", 2.0, "held", 0.0, "metres", 2000.0, "sched", 200.0, "real", 250.0)}, nil
	})
	got := answered(t, s, "/api/analytics/speeds?agency=sagales&line=7", s.hSpeeds)
	if got.Get("basis") != "gps" || len(got.Get("directions").([]any)) != 0 {
		t.Errorf("sagales: %s", toJSON(got))
	}
	// Known, but nothing about it says where its vehicles are.
	got = answered(t, s, "/api/analytics/speeds?agency=girona&line=L1", s.hSpeeds)
	if got.Get("success") != true || got.Get("basis") != nil || len(got.Get("directions").([]any)) != 0 {
		t.Errorf("girona: %s", toJSON(got))
	}
	for _, q := range []string{"agency=nobody&line=1", "agency=mataro&line=L99", "agency=sagales&line=nope"} {
		if got := answered(t, s, "/api/analytics/speeds?"+q, s.hSpeeds); got.Get("success") == true && got.Get("basis") != nil {
			t.Errorf("%s: %s", q, toJSON(got))
		}
	}
}

// A timetable with one trip along northLine: A 08:00:00, B +100 s, C +300 s.
func speedTestTimetable(t *testing.T) *rtTimetable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tt.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(gtfsSchema); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO routes (route_id, short_name) VALUES ('r', 'T1')`)
	exec(`INSERT INTO trips (trip_id, route_id, service_id, direction_id, shape_id) VALUES ('t', 'r', 's', 0, 'p')`)
	for i, p := range northLine(3) {
		exec(`INSERT INTO shapes (shape_id, seq, lat, lon) VALUES ('p', ?, ?, ?)`, i, p[0], p[1])
	}
	for i, st := range []struct {
		id  string
		m   float64
		sec int
	}{{"A", 200, 28800}, {"B", 1200, 28900}, {"C", 2200, 29100}} {
		p := atMetre(st.m)
		exec(`INSERT INTO stops (stop_id, name, lat, lon) VALUES (?, ?, ?, ?)`, st.id, "Stop "+st.id, p.Lat, p.Lon)
		exec(`INSERT INTO stop_times (trip_id, stop_sequence, stop_id, arrival_sec, departure_sec) VALUES ('t', ?, ?, ?, ?)`, i, st.id, st.sec, st.sec)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	tt, err := openRtTimetable(path)
	if err != nil || tt == nil {
		t.Fatalf("timetable: %v", err)
	}
	t.Cleanup(func() { tt.db.Close() })
	return tt
}

func TestScheduledSections(t *testing.T) {
	got, err := speedTestTimetable(t).scheduledSections(context.Background(), []string{"r"})
	if err != nil || len(got) != 2 || got[[2]string{"A", "B"}] != 100 || got[[2]string{"B", "C"}] != 200 {
		t.Errorf("%v, %v", got, err)
	}
}

func TestObserveTram(t *testing.T) {
	tt := speedTestTimetable(t)
	s := newBusSpeedStore("")
	start := time.Now().Unix()
	passes := []struct {
		stop string
		at   int64
	}{{"A", start + 5}, {"B", start + 125}, {"C", start + 345}}
	for now := start; now < start+400; now += 20 { // a stop is listed until the tram has passed it
		tu := &TripUpdate{Trip: TripDescriptor{TripID: "t"}}
		for _, p := range passes {
			if p.at >= now {
				tu.StopTimeUpdates = append(tu.StopTimeUpdates, StopTimeUpdate{StopID: p.stop, Arrival: &StopTimeEvent{Time: p.at}})
			}
		}
		s.observeTram(context.Background(), "tram_tbx", tt, &FeedMessage{Entities: []Entity{{TripUpdate: tu}}}, now)
	}
	sums, _ := s.sections("tram_tbx", "T1", time.Now().AddDate(0, 0, -7))
	ab := sums[speedKey{AgencyID: "tram_tbx", Line: "T1", From: "Stop A", To: "Stop B"}]
	if ab == nil || ab.Runs != 1 || ab.RealSec != 120 || ab.SchedSec != 100 || math.Abs(ab.Metres-1000) > 5 {
		t.Errorf("A-B: %+v", ab)
	}
}
