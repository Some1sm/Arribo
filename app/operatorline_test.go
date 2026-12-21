package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestOperatorLineReport(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
	now := float64(nowMs())
	visit := func(agency, line, stop string, delay float64, ago int) {
		ts := now - float64(ago)*60000
		h.recordStopVisit(O("vehicleId", "trip-"+stop+numToString(float64(ago)), "lineCode", line, "stopName", stop, "firstTs", ts, "lastTs", ts,
			"delayMins", delay, "sampleCount", 1.0, "isRealTime", true, "agencyId", agency, "mode", "rail"))
	}
	visit("fgc", "L6", "Gràcia", 2, 10)
	visit("fgc", "L6", "Gràcia", 8, 20)
	visit("fgc", "L6", "Sarrià", 0, 30)
	visit("fgc", "S1", "Terrassa", 30, 10)         // another line
	visit("mataro", "L6", "Pl. Santa Anna", 1, 10) // Mataró's L6, same code
	r, err := h.getOperatorLineReport("fgc", "L6", 24)
	if err != nil {
		t.Fatal(err)
	}
	if r.Get("visits") != 3.0 {
		t.Fatalf("visits: %s", string(toJSON(r)))
	}
	st := r.Get("stations").([]any)
	if len(st) != 2 {
		t.Fatalf("stations: %s", string(toJSON(st)))
	}
	var gracia *Obj
	for _, x := range st {
		if o := x.(*Obj); o.Get("station") == "Gràcia" {
			gracia = o
		}
	}
	if gracia == nil || gracia.Get("avgDelay") != 5.0 || gracia.Get("onTimePct") != 50.0 || gracia.Get("maxDelay") != 8.0 {
		t.Errorf("Gràcia: %s", string(toJSON(gracia)))
	}
	if n := len(r.Get("byHour").([]any)); n < 1 {
		t.Errorf("byHour empty")
	}
	if _, err := h.getOperatorLineReport("nope", "L6", 24); err == nil {
		t.Errorf("unknown operator should fail")
	}
}

func TestOrderStationsAlongLine(t *testing.T) {
	prof := &rtLineProfile{Code: "L6", Directions: []rtLineDirection{
		{Stops: []rtLineStop{{Name: "Sarrià"}, {Name: "Gràcia"}, {Name: "Pl. Catalunya"}}},
		{Stops: []rtLineStop{{Name: "Pl. Catalunya"}, {Name: "Provença"}}},
	}}
	st := []any{
		O("station", "Pl. Catalunya", "avgDelay", 1.0),
		O("station", "Extra B", "avgDelay", 2.0),
		O("station", "Sarrià", "avgDelay", 3.0),
		O("station", "Extra A", "avgDelay", 9.0),
		O("station", "Provença", "avgDelay", 0.0),
		O("station", "gràcia", "avgDelay", 4.0),
	}
	orderStationsAlongLine(st, prof)
	want := []string{"Sarrià", "gràcia", "Pl. Catalunya", "Provença", "Extra A", "Extra B"}
	for i, w := range want {
		o := st[i].(*Obj)
		if o.Get("station") != w {
			t.Fatalf("order at %d: got %v, want %v (%s)", i, o.Get("station"), w, string(toJSON(st)))
		}
		if onp := o.Get("onProfile"); onp != (i < 4) {
			t.Errorf("%s onProfile = %v", w, onp)
		}
	}
}

func setTestRTCatalogOp(t *testing.T, agency string, op *rtCatalogOp) {
	t.Helper()
	prev, hadPrev := rtCatalog.Load(agency)
	if op == nil {
		rtCatalog.Delete(agency)
	} else {
		rtCatalog.Store(agency, op)
	}
	catSearchMu.Lock()
	catSearchCache = nil
	catSearchMu.Unlock()
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(agency, prev)
		} else {
			rtCatalog.Delete(agency)
		}
		catSearchMu.Lock()
		catSearchCache = nil
		catSearchMu.Unlock()
	})
}

func TestHOperatorLineValidationCacheAndRouting(t *testing.T) {
	calls := 0
	var lastOp string
	var lastArgs *Obj
	var nextErr error
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		calls++
		lastOp = op
		lastArgs, _ = args.(*Obj)
		if nextErr != nil {
			return nil, nextErr
		}
		return O(
			"visits", 12.0,
			"stations", []any{
				O("station", "Pl. Catalunya", "avgDelay", 1.0),
				O("station", "Sarrià", "avgDelay", 3.0),
				O("station", "Gràcia", "avgDelay", 2.0),
			},
		), nil
	})

	// 1. Unknown operator -> 400.
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=unknown&line=L6", nil, s.hOperatorLine)
	if res.status != 400 {
		t.Fatalf("unknown agency status = %d, want 400", res.status)
	}

	// 2. Invalid line codes rejected by reRailLineCode -> 400.
	for _, bad := range []string{"", "../L6", "L6/extra", "ABCDEFGHIJKLMNOPQ"} {
		res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line="+bad, nil, s.hOperatorLine)
		if res.status != 400 {
			t.Errorf("bad line %q: status = %d, want 400", bad, res.status)
		}
	}

	// 3. With rtCatalog loaded for fgc, unknown line -> 404.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		Lines: []rtRoute{{Code: "L6", Name: "Sarrià - Pl. Catalunya"}, {Code: "S1", Name: "Terrassa"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{
					{Stops: []rtLineStop{{Name: "Sarrià"}, {Name: "Gràcia"}, {Name: "Pl. Catalunya"}}},
				},
			},
		},
	})
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line=R99", nil, s.hOperatorLine)
	if res.status != 404 {
		t.Fatalf("unknown catalog line status = %d, want 404", res.status)
	}

	// 4. Known line with profile -> worker singleflightQuery, stationOrder="line", X-Cache: MISS then HIT.
	res1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line=L6&hours=48", nil, s.hOperatorLine)
	if res1.status != 200 || res1.h.Get("X-Cache") != "MISS" {
		t.Fatalf("first L6 call: status=%d X-Cache=%q", res1.status, res1.h.Get("X-Cache"))
	}
	if calls != 1 || lastOp != "getOperatorLineReport" || lastArgs.Get("line") != "L6" || lastArgs.Get("hours") != 48.0 {
		t.Fatalf("unexpected worker call: calls=%d op=%q args=%s", calls, lastOp, string(toJSON(lastArgs)))
	}
	p1, err := parseJSON(res1.body)
	if err != nil {
		t.Fatalf("parse L6 response: %v", err)
	}
	o1 := p1.(*Obj)
	if o1.Get("stationOrder") != "line" || !truthy(o1.Get("name")) || !truthy(o1.Get("shortName")) {
		t.Fatalf("unexpected metadata: %s", string(res1.body))
	}
	stations := o1.Get("stations").([]any)
	if stations[0].(*Obj).Get("station") != "Sarrià" || stations[1].(*Obj).Get("station") != "Gràcia" || stations[2].(*Obj).Get("station") != "Pl. Catalunya" {
		t.Errorf("stations not ordered along profile: %s", string(toJSON(stations)))
	}

	res2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line=L6&hours=48", nil, s.hOperatorLine)
	if res2.status != 200 || res2.h.Get("X-Cache") != "HIT" || calls != 1 {
		t.Fatalf("second L6 call should hit cache: status=%d X-Cache=%q calls=%d", res2.status, res2.h.Get("X-Cache"), calls)
	}

	// 5. Known line without profile -> stationOrder="worst_first".
	resS1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line=S1&hours=24", nil, s.hOperatorLine)
	if resS1.status != 200 || resS1.h.Get("X-Cache") != "MISS" {
		t.Fatalf("S1 call: status=%d X-Cache=%q", resS1.status, resS1.h.Get("X-Cache"))
	}
	pS1, _ := parseJSON(resS1.body)
	if pS1.(*Obj).Get("stationOrder") != "worst_first" {
		t.Errorf("expected stationOrder=worst_first for line without profile, got %v", pS1.(*Obj).Get("stationOrder"))
	}

	// 6. Live-only operator (amb) routes through liveDelaysLive without calling worker.
	setTestRTCatalogOp(t, "amb", nil)
	liveDelaysLive.mu.Lock()
	origAmbBucket := liveDelaysLive.byAgency["amb"]
	delete(liveDelaysLive.byAgency, "amb")
	liveDelaysLive.mu.Unlock()
	t.Cleanup(func() {
		liveDelaysLive.mu.Lock()
		if origAmbBucket != nil {
			liveDelaysLive.byAgency["amb"] = origAmbBucket
		} else {
			delete(liveDelaysLive.byAgency, "amb")
		}
		liveDelaysLive.mu.Unlock()
	})
	liveDelaysLive.record("amb", "B25", "Pl. Urquinaona", "trip-1", 120, time.Now())

	callsBeforeLive := calls
	resLive := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=amb&line=B25&hours=24", nil, s.hOperatorLine)
	if resLive.status != 200 || resLive.h.Get("X-Cache") != "MISS" {
		t.Fatalf("live-only amb call: status=%d X-Cache=%q", resLive.status, resLive.h.Get("X-Cache"))
	}
	if calls != callsBeforeLive {
		t.Errorf("live-only operator should not call worker query (calls %d -> %d)", callsBeforeLive, calls)
	}
	pLive, _ := parseJSON(resLive.body)
	if !truthy(pLive.(*Obj).Get("success")) || pLive.(*Obj).Get("stationOrder") != "worst_first" {
		t.Errorf("unexpected live-only response: %s", string(resLive.body))
	}

	// 7. Worker query error -> 500.
	nextErr = errors.New("worker down")
	resErr := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=fgc&line=S1&hours=72", nil, s.hOperatorLine)
	if resErr.status != 500 {
		t.Fatalf("worker error status = %d, want 500", resErr.status)
	}
}

func TestHOperatorHistoryValidationCacheAndDaysClamping(t *testing.T) {
	calls := 0
	var gotDays []float64
	var nextErr error
	s := newTestServer(t, func(op string, args any, _ float64) (any, error) {
		calls++
		if op != "getRailHistory" {
			t.Errorf("unexpected op %q, want getRailHistory", op)
		}
		o := args.(*Obj)
		gotDays = append(gotDays, jsNumber(o.Get("days")))
		if nextErr != nil {
			return nil, nextErr
		}
		d := jsNumber(o.Get("days"))
		today := madridTime(nowMs())
		from := today.AddDate(0, 0, -int(d)+1).Format("2006-01-02")
		to := today.Format("2006-01-02")
		return O(
			"agencyId", o.Get("agencyId"),
			"line", strOrNil(jsString(o.Get("line"))),
			"days", d,
			"from", from,
			"to", to,
			"firstDate", nil,
			"cancellationsSince", nil,
			"daily", []any{},
			"total", nil,
		), nil
	})

	// 1. Unknown operator or invalid line -> 400.
	res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=nope", nil, s.hOperatorHistory)
	if res.status != 400 {
		t.Fatalf("unknown agency status = %d, want 400", res.status)
	}
	res = runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=fgc&line=../bad", nil, s.hOperatorHistory)
	if res.status != 400 {
		t.Fatalf("invalid line status = %d, want 400", res.status)
	}

	// 2. Live-only operator -> 200 with canonical history schema, clamped numeric days,
	// empty daily array, null history metadata, liveOnly: true, zero worker calls,
	// and 404 for unknown lines once rtCatalog is loaded.
	setTestRTCatalogOp(t, "amb", nil)
	today := madridTime(nowMs())
	wantTo := today.Format("2006-01-02")
	wantFrom30 := today.AddDate(0, 0, -29).Format("2006-01-02")
	resLive := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=amb&line=B25", nil, s.hOperatorHistory)
	if resLive.status != 200 || calls != 0 {
		t.Fatalf("live-only history: status=%d calls=%d", resLive.status, calls)
	}
	pLive, err := parseJSON(resLive.body)
	if err != nil {
		t.Fatalf("parse live-only history response: %v", err)
	}
	oLive := pLive.(*Obj)
	dailyLive, dailyOK := oLive.Get("daily").([]any)
	if oLive.Get("success") != true || oLive.Get("agencyId") != "amb" || oLive.Get("line") != "B25" ||
		oLive.Get("days") != 30.0 || !dailyOK || len(dailyLive) != 0 ||
		oLive.Get("from") != wantFrom30 || oLive.Get("to") != wantTo ||
		!oLive.Has("firstDate") || oLive.Get("firstDate") != nil ||
		!oLive.Has("cancellationsSince") || oLive.Get("cancellationsSince") != nil ||
		!oLive.Has("total") || oLive.Get("total") != nil ||
		oLive.Get("liveOnly") != true || !truthy(oLive.Get("name")) || !truthy(oLive.Get("shortName")) ||
		!oLive.Has("onTimeMaxMins") {
		t.Errorf("unexpected live-only history body: %s", string(resLive.body))
	}

	// Live-only days clamping: valid 90 accepted, invalid 15 clamps to 30.
	resLive90 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=amb&line=B25&days=90", nil, s.hOperatorHistory)
	if resLive90.status != 200 || calls != 0 {
		t.Fatalf("live-only history 90d: status=%d calls=%d", resLive90.status, calls)
	}
	pLive90, _ := parseJSON(resLive90.body)
	oLive90 := pLive90.(*Obj)
	wantFrom90 := today.AddDate(0, 0, -89).Format("2006-01-02")
	if oLive90.Get("days") != 90.0 || oLive90.Get("from") != wantFrom90 || oLive90.Get("to") != wantTo || oLive90.Get("liveOnly") != true {
		t.Errorf("unexpected live-only 90d body: %s", string(resLive90.body))
	}

	resLiveInvalidDays := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=amb&line=B25&days=15", nil, s.hOperatorHistory)
	if resLiveInvalidDays.status != 200 || calls != 0 {
		t.Fatalf("live-only history invalid days: status=%d calls=%d", resLiveInvalidDays.status, calls)
	}
	pLiveInvalidDays, _ := parseJSON(resLiveInvalidDays.body)
	if o := pLiveInvalidDays.(*Obj); o.Get("days") != 30.0 || o.Get("from") != wantFrom30 || o.Get("to") != wantTo {
		t.Errorf("live-only invalid days did not clamp to 30: %s", string(resLiveInvalidDays.body))
	}

	// Live-only with rtCatalog loaded: unknown line -> 404, known line & agency-wide -> 200.
	setTestRTCatalogOp(t, "amb", &rtCatalogOp{
		Lines: []rtRoute{{Code: "B25", Name: "B25"}},
	})
	resLive404 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=amb&line=NOPE", nil, s.hOperatorHistory)
	if resLive404.status != 404 || calls != 0 {
		t.Fatalf("live-only unknown catalog line: status=%d calls=%d, want 404/0", resLive404.status, calls)
	}
	resLiveAll := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=amb&days=7", nil, s.hOperatorHistory)
	if resLiveAll.status != 200 || calls != 0 {
		t.Fatalf("live-only agency-wide history: status=%d calls=%d", resLiveAll.status, calls)
	}
	pLiveAll, _ := parseJSON(resLiveAll.body)
	if o := pLiveAll.(*Obj); !o.Has("line") || o.Get("line") != nil || o.Get("days") != 7.0 || o.Get("liveOnly") != true {
		t.Errorf("unexpected live-only agency-wide body: %s", string(resLiveAll.body))
	}

	// 3. Unknown line gated by rtCatalog -> 404.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		Lines: []rtRoute{{Code: "L6", Name: "Sarrià"}},
	})
	res404 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=fgc&line=NOPE", nil, s.hOperatorHistory)
	if res404.status != 404 {
		t.Fatalf("unknown catalog line status = %d, want 404", res404.status)
	}

	// 4. Days clamping: 7, 30, 90, 365 accepted; invalid values fall back to 30.
	cases := []struct {
		queryDays string
		wantDays  float64
		wantCache string
	}{
		{"7", 7, "MISS"},
		{"7", 7, "HIT"},
		{"30", 30, "MISS"},
		{"90", 90, "MISS"},
		{"365", 365, "MISS"},
		{"15", 30, "HIT"},  // invalid -> falls back to 30 (already cached)
		{"abc", 30, "HIT"}, // invalid -> falls back to 30 (already cached)
		{"", 30, "HIT"},    // omitted -> falls back to 30 (already cached)
	}
	for _, tc := range cases {
		target := "/api/analytics/operators/history?agency=fgc&line=L6"
		if tc.queryDays != "" {
			target += "&days=" + tc.queryDays
		}
		r := runHandlerReq(t, s, http.MethodGet, target, nil, s.hOperatorHistory)
		if r.status != 200 || r.h.Get("X-Cache") != tc.wantCache {
			t.Errorf("days=%q: status=%d X-Cache=%q, want 200/%s", tc.queryDays, r.status, r.h.Get("X-Cache"), tc.wantCache)
		}
	}
	wantWorkerDays := []float64{7, 30, 90, 365}
	if len(gotDays) != len(wantWorkerDays) {
		t.Fatalf("worker days calls = %v, want %v", gotDays, wantWorkerDays)
	}
	for i, wd := range wantWorkerDays {
		if gotDays[i] != wd {
			t.Errorf("worker call %d days = %v, want %v", i, gotDays[i], wd)
		}
	}

	// 5. Agency-wide history (line="") is cached and sets name/shortName.
	rAll1 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=fgc&days=7", nil, s.hOperatorHistory)
	rAll2 := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=fgc&days=7", nil, s.hOperatorHistory)
	if rAll1.status != 200 || rAll1.h.Get("X-Cache") != "MISS" || rAll2.h.Get("X-Cache") != "HIT" {
		t.Fatalf("agency-wide cache mismatch: %s / %s", rAll1.h.Get("X-Cache"), rAll2.h.Get("X-Cache"))
	}

	// 6. Worker error -> 500.
	nextErr = errors.New("db unavailable")
	rErr := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/history?agency=fgc&days=90", nil, s.hOperatorHistory)
	if rErr.status != 500 {
		t.Fatalf("worker error status = %d, want 500", rErr.status)
	}
}

func TestOrderStationsAlongLineAndHandlerDeterminism(t *testing.T) {
	prof := &rtLineProfile{Code: "B25", Directions: []rtLineDirection{
		{Stops: []rtLineStop{{Name: "Origin"}, {Name: "Terminus"}}},
	}}

	// Direct unit check: tied off-profile stations sort deterministically by station name
	// regardless of input permutation.
	wantOrder := []string{"Origin", "Terminus", "Alpha", "Beta", "Delta", "Gamma", "Omega", "Zeta"}
	for iter := 0; iter < 50; iter++ {
		raw := map[string]float64{
			"Origin": 1.0, "Terminus": 1.0,
			"Zeta": 4.0, "Alpha": 4.0, "Gamma": 4.0, "Beta": 4.0, "Omega": 4.0, "Delta": 4.0,
		}
		st := make([]any, 0, len(raw))
		for nm, d := range raw {
			st = append(st, O("station", nm, "avgDelay", d))
		}
		orderStationsAlongLine(st, prof)
		for i, want := range wantOrder {
			if got := st[i].(*Obj).Str("station"); got != want {
				t.Fatalf("iter %d pos %d: got %q, want %q", iter, i, got, want)
			}
		}
	}

	// End-to-end httptest contract check on /api/analytics/operators/line (live-only operator).
	resetLiveDelaysForAgency(t, ambAgencyID)
	setTestRTCatalogOp(t, ambAgencyID, &rtCatalogOp{
		AgencyID: ambAgencyID,
		Lines:    []rtRoute{{Code: "B25", Name: "B25"}},
		Profiles: map[string]*rtLineProfile{"B25": prof},
	})
	now := time.UnixMilli(nowMs())
	for i, nm := range []string{"Zeta", "Alpha", "Gamma", "Beta", "Omega", "Delta", "Origin", "Terminus"} {
		liveDelaysLive.record(ambAgencyID, "B25", nm, "det-"+nm, 240, now.Add(-time.Duration(i+1)*time.Minute))
	}

	s := newTestServer(t, nil)
	var baseline string
	for iter := 0; iter < 50; iter++ {
		s.operatorCache = newJSMap() // force fresh recomputation every iteration
		res := runHandlerReq(t, s, http.MethodGet, "/api/analytics/operators/line?agency=amb&line=B25&hours=24", nil, s.hOperatorLine)
		if res.status != 200 {
			t.Fatalf("iter %d status = %d, want 200 (%s)", iter, res.status, string(res.body))
		}
		got := string(res.body)
		if iter == 0 {
			baseline = got
		} else if got != baseline {
			t.Fatalf("hOperatorLine drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
		}
	}
}
