package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildRailAlerts(t *testing.T) {
	tt := openRailTestTimetable(t) // route RL6 = line L6; stops A Sarrià, B Gràcia, C Pl. Catalunya
	ctx := context.Background()
	tr := func(pairs ...string) TranslatedString {
		var s TranslatedString
		for i := 0; i+1 < len(pairs); i += 2 {
			s = append(s, Translation{Language: pairs[i], Text: pairs[i+1]})
		}
		return s
	}
	fm := &FeedMessage{Entities: []Entity{
		{ID: "route", Alert: &Alert{HeaderText: tr("es", "Obras", "ca", "Obres"), InformedEntities: []EntitySelector{{RouteID: "RL6"}}}},
		{ID: "trip", Alert: &Alert{DescriptionText: tr("es", "Retraso"), InformedEntities: []EntitySelector{{Trip: &TripDescriptor{TripID: "long"}}}}},
		{ID: "station", Alert: &Alert{HeaderText: tr("ca", "Ascensor fora de servei"), InformedEntities: []EntitySelector{{StopID: "B"}}}},
		{ID: "elsewhere", Alert: &Alert{HeaderText: tr("es", "Sevilla"), InformedEntities: []EntitySelector{{StopID: "51051"}, {RouteID: "60T0020C5"}}}},
		{ID: "empty", Alert: &Alert{InformedEntities: []EntitySelector{{RouteID: "RL6"}}}},
	}}
	got := buildRailAlerts(ctx, "fgc", tt, fm)
	if len(got) != 3 {
		t.Fatalf("kept %d: %+v", len(got), got)
	}
	byID := map[string]railAlert{}
	for _, a := range got {
		byID[a.ID] = a
	}
	if a := byID["route"]; a.Header != "Obres" || a.Lang != "ca" || len(a.Lines) != 1 || a.Lines[0] != "L6" {
		t.Errorf("route alert: %+v", a)
	}
	if a := byID["trip"]; a.Description != "Retraso" || len(a.Lines) != 1 || a.Lines[0] != "L6" {
		t.Errorf("trip alert: %+v", a)
	}
	if a := byID["station"]; len(a.Lines) != 0 || len(a.Stops) != 1 || a.Stops[0].Name != "Gràcia" {
		t.Errorf("station alert: %+v", a)
	}
	if buildRailAlerts(ctx, "fgc", nil, fm) != nil {
		t.Error("no timetable: nothing can be checked, nothing kept")
	}
}

func TestRailAlertActive(t *testing.T) {
	a := &railAlert{}
	if !railAlertActive(a, 100) {
		t.Error("no period = always")
	}
	a.Periods = []TimeRange{{Start: 50, End: 150}}
	if !railAlertActive(a, 100) || railAlertActive(a, 150) || railAlertActive(a, 40) {
		t.Error("bounded period")
	}
	a.Periods = []TimeRange{{Start: 50}}
	if !railAlertActive(a, 1e9) {
		t.Error("open end")
	}
}

// TestRailAlertsDuplicateIDs: one id tagged once with its line and once with
// the whole network is kept once, with the specific tagging.
func TestRailAlertsDuplicateIDs(t *testing.T) {
	feed := railTestFeed()
	feed["routes.txt"] += "RS1,FGC,S1,Terrassa - Pl. Catalunya,2,F4802E,FFFFFF\n"
	tt := openRailTestTimetableWith(t, feed)
	h := TranslatedString{{Language: "es", Text: "Obras en L6"}}
	fm := &FeedMessage{Entities: []Entity{
		{ID: "dup", Alert: &Alert{HeaderText: h, InformedEntities: []EntitySelector{{RouteID: "RL6"}}}},
		{ID: "dup", Alert: &Alert{HeaderText: h, InformedEntities: []EntitySelector{{RouteID: "RL6"}, {RouteID: "RS1"}}}},
	}}
	got := buildRailAlerts(context.Background(), "fgc", tt, fm)
	if len(got) != 1 || len(got[0].Lines) != 1 || got[0].Lines[0] != "L6" {
		t.Fatalf("got %+v", got)
	}
}

func encodeTestAlertFeed(entityID, routeID, lang, headerText string) []byte {
	var hdr []byte
	hdr = append(hdr, encStringField(1, "2.0")...)
	hdr = append(hdr, encVarintField(3, 1_800_000_000)...)

	var sel []byte
	sel = append(sel, encStringField(2, routeID)...)

	var tr []byte
	tr = append(tr, encStringField(1, headerText)...)
	tr = append(tr, encStringField(2, lang)...)
	var ts []byte
	ts = append(ts, encMsgField(1, tr)...)

	var alert []byte
	alert = append(alert, encMsgField(5, sel)...)
	alert = append(alert, encMsgField(10, ts)...)

	var entity []byte
	entity = append(entity, encStringField(1, entityID)...)
	entity = append(entity, encMsgField(5, alert)...)

	var feed []byte
	feed = append(feed, encMsgField(1, hdr)...)
	feed = append(feed, encMsgField(2, entity)...)
	return feed
}

func TestPollAlerts(t *testing.T) {
	ctx := context.Background()
	tt := openRailTestTimetable(t) // route RL6 = line L6

	// 1. Nil alertURL is a no-op and returns nil.
	pNil := &rtPoller{src: rtSource{AgencyID: "fgc"}, tt: tt}
	if err := pNil.pollAlerts(ctx); err != nil {
		t.Fatalf("nil alertURL returned error: %v", err)
	}
	if pNil.alerts.Load() != nil {
		t.Fatalf("nil alertURL should not populate alerts")
	}

	// 2. Local httptest server serving valid protobuf, HTTP 500, and malformed bytes.
	var mode atomic.Int32 // 0 = valid, 1 = HTTP 500, 2 = malformed protobuf
	validBody := encodeTestAlertFeed("al1", "RL6", "ca", "Servei modificat")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validBody)
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
		case 2:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte{0xff, 0xff, 0xff, 0xff})
		}
	}))
	defer srv.Close()
	origTransport := rtHTTP.Transport
	rtHTTP.Transport = srv.Client().Transport
	t.Cleanup(func() { rtHTTP.Transport = origTransport })

	p := &rtPoller{
		src: rtSource{
			AgencyID: "fgc",
			alertURL: fixedURL(srv.URL),
		},
		tt: tt,
	}

	// Valid fetch populates p.alerts.
	if err := p.pollAlerts(ctx); err != nil {
		t.Fatalf("valid pollAlerts failed: %v", err)
	}
	got := p.alerts.Load()
	if got == nil || len(*got) != 1 || (*got)[0].ID != "al1" || (*got)[0].Header != "Servei modificat" || len((*got)[0].Lines) != 1 || (*got)[0].Lines[0] != "L6" {
		t.Fatalf("unexpected alerts after valid poll: %+v", got)
	}

	// HTTP 500 error returns error and preserves prior alerts.
	mode.Store(1)
	if err := p.pollAlerts(ctx); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	afterErr := p.alerts.Load()
	if afterErr == nil || len(*afterErr) != 1 || (*afterErr)[0].ID != "al1" {
		t.Fatalf("HTTP error did not preserve prior alerts: %+v", afterErr)
	}

	// Malformed protobuf returns error and preserves prior alerts.
	mode.Store(2)
	if err := p.pollAlerts(ctx); err == nil {
		t.Fatal("expected error on malformed protobuf")
	}
	afterMalformed := p.alerts.Load()
	if afterMalformed == nil || len(*afterMalformed) != 1 || (*afterMalformed)[0].ID != "al1" {
		t.Fatalf("decode error did not preserve prior alerts: %+v", afterMalformed)
	}
}

func TestRailAlertsJSONFilteringAndMerges(t *testing.T) {
	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})

	now := time.Unix(1_800_000_000, 0)

	fgcAlerts := []railAlert{
		{
			ID:       "fgc-line",
			AgencyID: "fgc",
			Header:   "Obres L6",
			Lang:     "ca",
			Cause:    "CONSTRUCTION",
			Effect:   "SIGNIFICANT_DELAYS",
			Lines:    []string{"L6"},
			Periods:  []TimeRange{{Start: uint64(now.Unix() - 120), End: uint64(now.Unix() + 120)}},
		},
		{
			ID:       "fgc-expired",
			AgencyID: "fgc",
			Header:   "Caducada",
			Lines:    []string{"L6"},
			Periods:  []TimeRange{{Start: uint64(now.Unix() - 3600), End: uint64(now.Unix() - 60)}},
		},
		{
			ID:       "fgc-station",
			AgencyID: "fgc",
			Header:   "Ascensor Gràcia",
			Lang:     "ca",
			Stops:    []railAlertStop{{ID: "B", Name: "Gràcia"}},
			Periods:  []TimeRange{{Start: uint64(now.Unix() - 60)}},
		},
	}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pFGC.alerts.Store(&fgcAlerts)

	renfeAlerts := []railAlert{
		{
			ID:       "renfe-r1",
			AgencyID: "renfe_rodalies",
			Header:   "Incidència R1",
			Lines:    []string{"R1"},
		},
	}
	pRenfe := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	pRenfe.alerts.Store(&renfeAlerts)

	// Poller with nil alerts exercises the lp == nil branch.
	pEmpty := &rtPoller{src: rtSource{AgencyID: ambAgencyID}}

	pollers := []*rtPoller{pFGC, pRenfe, pEmpty}
	rtLivePollers.Store(&pollers)

	movAlerts := []railAlert{
		{
			ID:       "mov-c10",
			AgencyID: movAgencyID,
			Header:   "Desviament C-10",
			Lines:    []string{"C-10"},
			Periods:  []TimeRange{{Start: uint64(now.Unix() - 30), End: uint64(now.Unix() + 300)}},
		},
	}
	movAlertsLive.Store(&movAlerts)

	sagPoller := &sagalesPoller{
		lineIDs: []int{42},
		byCode:  map[string][]int{"E11.1": {42}},
		lines: map[int]*sagalesLineMeta{
			42: {
				RouteID: 42,
				Code:    "e11.1",
				Dirs: [2]*sagalesDirMeta{
					{
						DirID: 0,
						Stops: []sagalesStop{{ID: "S1", Name: "Parada 1"}},
						Alerts: []railAlert{{
							ID:       "sag-e11",
							AgencyID: sagalesAgencyID,
							Header:   "Avís e11.1",
							Lines:    []string{"e11.1"},
						}},
					},
				},
			},
		},
	}
	sagalesLive.Store(sagPoller)

	idsOf := func(list []any) map[string]*Obj {
		m := map[string]*Obj{}
		for _, raw := range list {
			o := raw.(*Obj)
			m[o.Str("id")] = o
		}
		return m
	}

	// Unfiltered: active FGC, Renfe, Moventis, and Sagalés alerts included; expired omitted.
	all := idsOf(railAlertsJSON("", "", nil, now))
	for _, want := range []string{"fgc-line", "fgc-station", "renfe-r1", "mov-c10", "sag-e11"} {
		if all[want] == nil {
			t.Errorf("unfiltered missing %q (got keys=%v)", want, len(all))
		}
	}
	if all["fgc-expired"] != nil {
		t.Errorf("expired alert should not be returned")
	}

	// Verify millisecond activePeriods serialization (bounded and open-ended).
	boundedPeriods := all["fgc-line"].Get("activePeriods").([]any)
	bp := boundedPeriods[0].(*Obj)
	if bp.Get("start") != float64(now.Unix()-120)*1000 || bp.Get("end") != float64(now.Unix()+120)*1000 {
		t.Errorf("bounded activePeriods = %s", toJSON(bp))
	}
	openPeriods := all["fgc-station"].Get("activePeriods").([]any)
	op := openPeriods[0].(*Obj)
	if op.Get("start") != float64(now.Unix()-60)*1000 || op.Get("end") != nil {
		t.Errorf("open-ended activePeriods = %s", toJSON(op))
	}

	// Agency filter ("fgc"): only FGC active alerts.
	fgcOnly := idsOf(railAlertsJSON("fgc", "", nil, now))
	if len(fgcOnly) != 2 || fgcOnly["fgc-line"] == nil || fgcOnly["fgc-station"] == nil {
		t.Fatalf("agency=fgc got %d alerts", len(fgcOnly))
	}

	// Line + station-only filter: L6 matches fgc-line directly and fgc-station via lineStops["B"].
	l6 := idsOf(railAlertsJSON("fgc", "L6", map[string]bool{"B": true}, now))
	if len(l6) != 2 || l6["fgc-line"] == nil || l6["fgc-station"] == nil {
		t.Fatalf("line=L6 with station B got %d alerts", len(l6))
	}

	// Line filter with no matching line or station returns empty.
	if none := railAlertsJSON("fgc", "S2", map[string]bool{"Z": true}, now); len(none) != 0 {
		t.Fatalf("line=S2 with unmatched station got %d alerts", len(none))
	}

	// Moventis & Sagalés agency filters.
	movOnly := idsOf(railAlertsJSON(movAgencyID, "C-10", nil, now))
	if len(movOnly) != 1 || movOnly["mov-c10"] == nil {
		t.Fatalf("moventis filter got %d alerts", len(movOnly))
	}
	sagOnly := idsOf(railAlertsJSON(sagalesAgencyID, "e11.1", nil, now))
	if len(sagOnly) != 1 || sagOnly["sag-e11"] == nil {
		t.Fatalf("sagales filter got %d alerts", len(sagOnly))
	}
}

func TestHRailAlerts(t *testing.T) {
	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})

	// Alerts with empty Periods are always active regardless of wall clock.
	fgcAlerts := []railAlert{
		{ID: "h1", AgencyID: "fgc", Header: "Tall L6", Lines: []string{"L6"}},
	}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pFGC.alerts.Store(&fgcAlerts)
	pollers := []*rtPoller{pFGC}
	rtLivePollers.Store(&pollers)
	movAlertsLive.Store(nil)
	sagalesLive.Store(nil)

	s := &Server{}
	call := func(query *Obj) map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/api/rail/alerts", nil)
		q := &xreq{r: req, method: http.MethodGet, params: O(), query: query}
		rec := httptest.NewRecorder()
		res := newXres(rec, q)
		if err := s.hRailAlerts(q, res); err != nil {
			t.Fatalf("hRailAlerts error: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(res.body, &out); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		return out
	}

	all := call(O())
	if all["success"] != true || all["count"] != 1.0 {
		t.Fatalf("unfiltered hRailAlerts = %#v", all)
	}
	filtered := call(O("agency", " fgc ", "line", " L6 "))
	if filtered["success"] != true || filtered["count"] != 1.0 {
		t.Fatalf("filtered hRailAlerts = %#v", filtered)
	}
	empty := call(O("agency", "fgc", "line", "S2"))
	if empty["success"] != true || empty["count"] != 0.0 {
		t.Fatalf("empty hRailAlerts = %#v", empty)
	}
}
