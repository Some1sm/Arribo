package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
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
		{ID: "deleted", IsDeleted: true, Alert: &Alert{HeaderText: tr("ca", "Esborrat"), InformedEntities: []EntitySelector{{RouteID: "RL6"}}}},
		{ID: "nil-alert", Alert: nil},
		{ID: "route", Alert: &Alert{HeaderText: tr("es", "Obras", "ca", "Obres"), InformedEntities: []EntitySelector{{RouteID: "RL6"}}}},
		{ID: "trip", Alert: &Alert{DescriptionText: tr("es", "Retraso"), InformedEntities: []EntitySelector{{Trip: &TripDescriptor{TripID: "long"}}}}},
		{ID: "station", Alert: &Alert{HeaderText: tr("ca", "Ascensor fora de servei"), InformedEntities: []EntitySelector{{StopID: "C"}, {StopID: "A"}, {StopID: "B"}}}},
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
	if a := byID["station"]; len(a.Lines) != 0 || len(a.Stops) != 3 ||
		a.Stops[0].Name != "Gràcia" || a.Stops[1].Name != "Pl. Catalunya" || a.Stops[2].Name != "Sarrià" {
		t.Errorf("station alert sorted stops: %+v", a)
	}

	// AMB agency sanitizes HTML tags and entities in header and description.
	ambFM := &FeedMessage{Entities: []Entity{
		{ID: "amb-html", Alert: &Alert{
			HeaderText:       tr("ca", "<p>Tall&nbsp;a <b>Pl. Espanya</b></p>"),
			DescriptionText:  tr("ca", "Afectaci&oacute; &agrave;rea&#39;s<br/>L6"),
			InformedEntities: []EntitySelector{{RouteID: "RL6"}},
		}},
	}}
	ambGot := buildRailAlerts(ctx, ambAgencyID, tt, ambFM)
	if len(ambGot) != 1 {
		t.Fatalf("amb alerts len = %d, want 1", len(ambGot))
	}
	if ambGot[0].Header != "Tall a Pl. Espanya" || ambGot[0].Description != "Afectació àrea's L6" {
		t.Errorf("amb HTML sanitization = header:%q desc:%q", ambGot[0].Header, ambGot[0].Description)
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
	// Broader entry first (2 lines + stop A), specific entry second (1 line + stops A & B):
	// duplicate merging must replace lines with the more specific 1-line slice and merge stops without duplicating A.
	fm := &FeedMessage{Entities: []Entity{
		{ID: "dup", Alert: &Alert{HeaderText: h, InformedEntities: []EntitySelector{{RouteID: "RL6"}, {RouteID: "RS1"}, {StopID: "A"}}}},
		{ID: "dup", Alert: &Alert{HeaderText: h, InformedEntities: []EntitySelector{{RouteID: "RL6"}, {StopID: "A"}, {StopID: "B"}}}},
	}}
	got := buildRailAlerts(context.Background(), "fgc", tt, fm)
	if len(got) != 1 || len(got[0].Lines) != 1 || got[0].Lines[0] != "L6" {
		t.Fatalf("got %+v", got)
	}
	if len(got[0].Stops) != 2 {
		t.Fatalf("expected 2 deduplicated stops, got %+v", got[0].Stops)
	}
	stopIDs := map[string]bool{got[0].Stops[0].ID: true, got[0].Stops[1].ID: true}
	if !stopIDs["A"] || !stopIDs["B"] {
		t.Fatalf("unexpected merged stops: %+v", got[0].Stops)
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

	// Valid fetch populates p.alerts with alertSnapshot.
	if err := p.pollAlerts(ctx); err != nil {
		t.Fatalf("valid pollAlerts failed: %v", err)
	}
	got := p.alerts.Load()
	if got == nil || len(got.Alerts) != 1 || got.Alerts[0].ID != "al1" || got.Alerts[0].Header != "Servei modificat" || len(got.Alerts[0].Lines) != 1 || got.Alerts[0].Lines[0] != "L6" || got.FetchedAt.IsZero() || got.FeedTimestamp != 1_800_000_000 {
		t.Fatalf("unexpected alerts after valid poll: %+v", got)
	}

	// HTTP 500 error returns error and preserves prior alerts.
	mode.Store(1)
	if err := p.pollAlerts(ctx); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	afterErr := p.alerts.Load()
	if afterErr == nil || len(afterErr.Alerts) != 1 || afterErr.Alerts[0].ID != "al1" {
		t.Fatalf("HTTP error did not preserve prior alerts: %+v", afterErr)
	}

	// Malformed protobuf returns error and preserves prior alerts.
	mode.Store(2)
	if err := p.pollAlerts(ctx); err == nil {
		t.Fatal("expected error on malformed protobuf")
	}
	afterMalformed := p.alerts.Load()
	if afterMalformed == nil || len(afterMalformed.Alerts) != 1 || afterMalformed.Alerts[0].ID != "al1" {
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
	pFGC.alerts.Store(newAlertSnapshot(fgcAlerts, now, 0, gtfsRTAlertMaxAge))

	renfeAlerts := []railAlert{
		{
			ID:       "renfe-r1",
			AgencyID: "renfe_rodalies",
			Header:   "Incidència R1",
			Lines:    []string{"R1"},
		},
	}
	pRenfe := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	pRenfe.alerts.Store(newAlertSnapshot(renfeAlerts, now, 0, gtfsRTAlertMaxAge))

	// Poller with nil alerts exercises the snap == nil branch.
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
	movAlertsLive.Store(newAlertSnapshot(movAlerts, now, 0, movAlertsMaxAge))

	sagPoller := &sagalesPoller{
		lineIDs: []int{42},
		byCode:  map[string][]int{"E11.1": {42}},
		lines: map[int]*sagalesLineMeta{
			42: {
				RouteID:         42,
				Code:            "e11.1",
				AlertsFetchedAt: now,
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

	// Alerts with empty Periods are active within the snapshot freshness window.
	fgcAlerts := []railAlert{
		{ID: "h1", AgencyID: "fgc", Header: "Tall L6", Lines: []string{"L6"}},
	}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	pFGC.alerts.Store(newAlertSnapshot(fgcAlerts, time.Now(), 0, gtfsRTAlertMaxAge))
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

func TestDisruptionAlerts(t *testing.T) {
	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})

	now := time.Unix(1_800_000_000, 0)

	// Empty live pollers return nil.
	rtLivePollers.Store(nil)
	movAlertsLive.Store(nil)
	sagalesLive.Store(nil)
	if got := disruptionAlerts(now); got != nil {
		t.Fatalf("expected nil on empty pollers, got %+v", got)
	}

	// Build a Catalan multi-byte first sentence whose byte length before '.' exceeds 140
	// while its rune count stays <= 140 (135 runes, > 150 bytes).
	catalanFirst := "Afectació a l'estació d'Òdena per obres d'electrificació i senyalització ferroviària amb circulació en via única cap a Plaça d'Espanya."
	if rc := utf8.RuneCountInString(catalanFirst); rc > 140 || len(catalanFirst) <= 141 {
		t.Fatalf("test fixture invariant broken: runes=%d bytes=%d", rc, len(catalanFirst))
	}
	catalanDesc := catalanFirst + " Servei alternatiu per carretera cada 20 minuts."

	// Build a Catalan multi-byte short prefix whose byte index before '.' is >= 20
	// while its rune count is < 20 (16 runes, 21 bytes before '.').
	shortCatalanPrefix := "Àèéíòóúçàèéíòóúç."
	if rc := utf8.RuneCountInString(shortCatalanPrefix[:len(shortCatalanPrefix)-1]); rc >= 20 || len(shortCatalanPrefix)-1 < 20 {
		t.Fatalf("short catalan fixture invariant broken: runes=%d bytes=%d", rc, len(shortCatalanPrefix)-1)
	}
	shortCatalanLongDesc := shortCatalanPrefix + " " + strings.Repeat("servei modificat ", 10)

	longNoPunctDesc := strings.Repeat("circulació ", 16) // 176 runes, no sentence punctuation

	cases := []struct {
		name      string
		agencyID  string
		alerts    []railAlert
		wantCount int
		check     func(t *testing.T, cards []*Obj)
	}{
		{
			name:     "known operator label, <=12 lines, stop id fallback, and blank alert skipped",
			agencyID: "fgc",
			alerts: []railAlert{
				{ID: "blank", AgencyID: "fgc", Header: "   ", Description: "\t"},
				{
					ID:          "fgc-1",
					AgencyID:    "fgc",
					Header:      "Obres a L6",
					Description: "Alteració puntual",
					URL:         "https://example.invalid/fgc",
					Lines:       []string{"L6", "S1"},
					Stops:       []railAlertStop{{ID: "ST1", Name: "Gràcia"}, {ID: "ST2", Name: ""}},
				},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				c := cards[0]
				if c.Str("affectedCities") != "Ferrocarrils de la Generalitat (FGC)" {
					t.Errorf("affectedCities = %q, want Ferrocarrils de la Generalitat (FGC)", c.Str("affectedCities"))
				}
				if c.Str("affectedLines") != "L6, S1" {
					t.Errorf("affectedLines = %q, want %q", c.Str("affectedLines"), "L6, S1")
				}
				if c.Str("affectedStops") != "Gràcia, ST2" {
					t.Errorf("affectedStops = %q, want %q", c.Str("affectedStops"), "Gràcia, ST2")
				}
				if c.Str("url") != "https://example.invalid/fgc" || c.Get("active") != true {
					t.Errorf("unexpected url/active: %s", toJSON(c))
				}
			},
		},
		{
			name:     "unknown operator fallback, line truncation >12, stop truncation >6",
			agencyID: "custom_agency",
			alerts: []railAlert{
				{
					ID:          "trunc-1",
					AgencyID:    "custom_agency",
					Header:      "Incidència general",
					Description: "Tota la xarxa",
					Lines:       []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8", "L9", "L10", "L11", "L12", "L13", "L14"},
					Stops: []railAlertStop{
						{ID: "1", Name: "S1"}, {ID: "2", Name: "S2"}, {ID: "3", Name: "S3"},
						{ID: "4", Name: "S4"}, {ID: "5", Name: "S5"}, {ID: "6", Name: "S6"},
						{ID: "7", Name: "S7"}, {ID: "8", Name: "S8"},
					},
				},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				c := cards[0]
				if c.Str("affectedCities") != "custom_agency" {
					t.Errorf("affectedCities = %q, want custom_agency", c.Str("affectedCities"))
				}
				wantLines := "L1, L2, L3, L4, L5, L6, L7, L8, L9, L10, L11, L12…"
				if c.Str("affectedLines") != wantLines {
					t.Errorf("affectedLines = %q, want %q", c.Str("affectedLines"), wantLines)
				}
				wantStops := "S1, S2, S3, S4, S5, S6…"
				if c.Str("affectedStops") != wantStops {
					t.Errorf("affectedStops = %q, want %q", c.Str("affectedStops"), wantStops)
				}
			},
		},
		{
			name:     "deduplication removes identical agency+title+body+lines",
			agencyID: "renfe_rodalies",
			alerts: []railAlert{
				{ID: "r1-a", AgencyID: "renfe_rodalies", Header: "Retard R1", Description: "Demora 15 min", Lines: []string{"R1"}},
				{ID: "r1-b", AgencyID: "renfe_rodalies", Header: "Retard R1", Description: "Demora 15 min", Lines: []string{"R1"}},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				if cards[0].Str("id") != "r1-a" || cards[0].Str("affectedCities") != "Rodalies de Catalunya (Renfe)" {
					t.Errorf("unexpected dedup card: %s", toJSON(cards[0]))
				}
			},
		},
		{
			name:     "headerless Catalan multi-byte first sentence preserved up to 140 runes",
			agencyID: "fgc",
			alerts: []railAlert{
				{ID: "cat-1", AgencyID: "fgc", Description: catalanDesc, Lines: []string{"L8"}},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				c := cards[0]
				if c.Str("title") != catalanFirst {
					t.Errorf("title = %q (runes=%d), want full first sentence %q", c.Str("title"), utf8.RuneCountInString(c.Str("title")), catalanFirst)
				}
				if c.Str("description") != catalanDesc {
					t.Errorf("description should retain full body when title is first sentence, got %q", c.Str("description"))
				}
			},
		},
		{
			name:     "headerless Catalan short multi-byte prefix (<20 runes, >=20 bytes) not split early",
			agencyID: "fgc",
			alerts: []railAlert{
				{ID: "cat-short", AgencyID: "fgc", Description: shortCatalanLongDesc},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				title := cards[0].Str("title")
				if title == shortCatalanPrefix {
					t.Fatalf("wrongly split on <20 rune prefix: %q", title)
				}
				if !strings.HasSuffix(title, "…") || utf8.RuneCountInString(title) > 140 {
					t.Errorf("expected <=140 rune ellipsis truncation, got %q (runes=%d)", title, utf8.RuneCountInString(title))
				}
			},
		},
		{
			name:     "headerless long text without punctuation truncated to 139 runes + ellipsis",
			agencyID: "fgc",
			alerts: []railAlert{
				{ID: "long-1", AgencyID: "fgc", Description: longNoPunctDesc},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				title := cards[0].Str("title")
				if !strings.HasSuffix(title, "…") || utf8.RuneCountInString(title) > 140 {
					t.Errorf("expected truncated title <=140 runes ending with ellipsis, got %q (runes=%d)", title, utf8.RuneCountInString(title))
				}
				if cards[0].Str("description") != strings.TrimSpace(longNoPunctDesc) {
					t.Errorf("expected full description preserved")
				}
			},
		},
		{
			name:     "headerless single short sentence clears redundant description",
			agencyID: "fgc",
			alerts: []railAlert{
				{ID: "single-1", AgencyID: "fgc", Description: "Circulació normalitzada a tota la línia."},
			},
			wantCount: 1,
			check: func(t *testing.T, cards []*Obj) {
				if cards[0].Str("title") != "Circulació normalitzada a tota la línia." {
					t.Errorf("title = %q", cards[0].Str("title"))
				}
				if cards[0].Str("description") != "" {
					t.Errorf("expected empty description when title == body, got %q", cards[0].Str("description"))
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &rtPoller{src: rtSource{AgencyID: tc.agencyID}}
			alertsCopy := append([]railAlert(nil), tc.alerts...)
			p.alerts.Store(newAlertSnapshot(alertsCopy, now, 0, gtfsRTAlertMaxAge))
			pollers := []*rtPoller{p}
			rtLivePollers.Store(&pollers)
			movAlertsLive.Store(nil)
			sagalesLive.Store(nil)

			got := disruptionAlerts(now)
			if len(got) != tc.wantCount {
				t.Fatalf("disruptionAlerts len = %d, want %d (%s)", len(got), tc.wantCount, toJSON(got))
			}
			cards := make([]*Obj, len(got))
			for i, raw := range got {
				cards[i] = raw.(*Obj)
			}
			tc.check(t, cards)
		})
	}
}

func TestBuildRailAlertsAndHandlerDeterminism(t *testing.T) {
	feed := railTestFeed()
	// Add multiple stops that share the exact same name "Pl. Catalunya" with different IDs,
	// plus another stop "Alfa" so merging out-of-order stops must re-sort by (Name, ID).
	feed["stops.txt"] += "" +
		"PC_3,Pl. Catalunya,41.385,2.170,0,\n" +
		"PC_1,Pl. Catalunya,41.385,2.170,0,\n" +
		"PC_2,Pl. Catalunya,41.385,2.170,0,\n" +
		"ALFA_2,Alfa,41.380,2.160,0,\n" +
		"ALFA_1,Alfa,41.380,2.160,0,\n"
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	h := TranslatedString{{Language: "ca", Text: "Obres a diverses estacions"}}

	// Duplicate alert ID "dup-merge" with overlapping and out-of-order stops sharing names.
	fm := &FeedMessage{Entities: []Entity{
		{ID: "dup-merge", Alert: &Alert{
			HeaderText: h,
			InformedEntities: []EntitySelector{
				{RouteID: "RL6"},
				{StopID: "PC_3"}, {StopID: "PC_1"}, {StopID: "B"},
			},
		}},
		{ID: "dup-merge", Alert: &Alert{
			HeaderText: h,
			InformedEntities: []EntitySelector{
				{RouteID: "RL6"},
				{StopID: "PC_2"}, {StopID: "ALFA_2"}, {StopID: "ALFA_1"}, {StopID: "PC_1"},
			},
		}},
	}}

	wantStops := []railAlertStop{
		{ID: "ALFA_1", Name: "Alfa"},
		{ID: "ALFA_2", Name: "Alfa"},
		{ID: "B", Name: "Gràcia"},
		{ID: "PC_1", Name: "Pl. Catalunya"},
		{ID: "PC_2", Name: "Pl. Catalunya"},
		{ID: "PC_3", Name: "Pl. Catalunya"},
	}

	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})
	movAlertsLive.Store(nil)
	sagalesLive.Store(nil)

	s := &Server{}
	var baseline string
	for iter := 0; iter < 50; iter++ {
		alerts := buildRailAlerts(ctx, "fgc", tt, fm)
		if len(alerts) != 1 {
			t.Fatalf("iter %d: expected 1 merged alert, got %d", iter, len(alerts))
		}
		if len(alerts[0].Stops) != len(wantStops) {
			t.Fatalf("iter %d: stops len = %d, want %d (%+v)", iter, len(alerts[0].Stops), len(wantStops), alerts[0].Stops)
		}
		for i, w := range wantStops {
			if alerts[0].Stops[i] != w {
				t.Fatalf("iter %d: stop[%d] = %+v, want %+v", iter, i, alerts[0].Stops[i], w)
			}
		}

		p := &rtPoller{src: rtSource{AgencyID: "fgc"}}
		p.alerts.Store(newAlertSnapshot(alerts, time.Now().Truncate(time.Hour), 0, 2*time.Hour))
		pollers := []*rtPoller{p}
		rtLivePollers.Store(&pollers)

		req := httptest.NewRequest(http.MethodGet, "/api/rail/alerts?agency=fgc", nil)
		q := &xreq{r: req, method: http.MethodGet, params: O(), query: O("agency", "fgc")}
		rec := httptest.NewRecorder()
		res := newXres(rec, q)
		if err := s.hRailAlerts(q, res); err != nil {
			t.Fatalf("iter %d: hRailAlerts error: %v", iter, err)
		}
		got := string(res.body)
		if iter == 0 {
			baseline = got
		} else if got != baseline {
			t.Fatalf("hRailAlerts drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
		}
	}
}

func TestRailAlertsSnapshotExpiryAndFetchedAt(t *testing.T) {
	prevPollers := rtLivePollers.Load()
	prevMov := movAlertsLive.Load()
	prevSag := sagalesLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(prevPollers)
		movAlertsLive.Store(prevMov)
		sagalesLive.Store(prevSag)
	})
	movAlertsLive.Store(nil)
	sagalesLive.Store(nil)

	fetchedAt := time.Date(2026, 11, 25, 10, 15, 0, 0, time.UTC)
	alerts := []railAlert{
		{ID: "open-empty", AgencyID: "fgc", Header: "Sense període", Lines: []string{"L6"}},
		{ID: "open-end0", AgencyID: "fgc", Header: "Fi oberta", Lines: []string{"L6"}, Periods: []TimeRange{{Start: uint64(fetchedAt.Unix() - 60), End: 0}}},
	}
	p := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	p.alerts.Store(newAlertSnapshot(alerts, fetchedAt, uint64(fetchedAt.Unix()), gtfsRTAlertMaxAge))
	pollers := []*rtPoller{p}
	rtLivePollers.Store(&pollers)

	// Fresh snapshot emits alerts with fetchedAt in railAlertsJSON and disruptionAlerts.
	freshNow := fetchedAt.Add(gtfsRTAlertMaxAge)
	got := railAlertsJSON("fgc", "L6", nil, freshNow)
	if len(got) != 2 {
		t.Fatalf("expected 2 alerts within max-age, got %d", len(got))
	}
	wantISO := "2026-11-25T10:15:00Z"
	for _, raw := range got {
		if raw.(*Obj).Str("fetchedAt") != wantISO {
			t.Errorf("railAlertsJSON fetchedAt = %q, want %q", raw.(*Obj).Str("fetchedAt"), wantISO)
		}
	}
	cards := disruptionAlerts(freshNow)
	if len(cards) != 2 {
		t.Fatalf("expected 2 disruption cards within max-age, got %d", len(cards))
	}
	for _, raw := range cards {
		if raw.(*Obj).Str("fetchedAt") != wantISO {
			t.Errorf("disruptionAlerts fetchedAt = %q, want %q", raw.(*Obj).Str("fetchedAt"), wantISO)
		}
	}

	// Once now.Sub(fetchedAt) exceeds gtfsRTAlertMaxAge, open-ended alerts expire.
	staleNow := fetchedAt.Add(gtfsRTAlertMaxAge + time.Second)
	if stale := railAlertsJSON("fgc", "L6", nil, staleNow); len(stale) != 0 {
		t.Fatalf("expected 0 rail alerts after max-age exceeded, got %d", len(stale))
	}
	if staleCards := disruptionAlerts(staleNow); len(staleCards) != 0 {
		t.Fatalf("expected 0 disruption cards after max-age exceeded, got %d", len(staleCards))
	}
}
