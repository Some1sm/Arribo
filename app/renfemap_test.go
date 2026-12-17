package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRenfeFlotaFiltersCataloniaNucleo50(t *testing.T) {
	raw := []byte(`{
		"fechaActualizacion": "2026-11-24T21:29:33",
		"trenes": [
			{"tripId": "3027M23573C1", "codTren": "23573", "nucleo": "30", "via": "1", "nextVia": "2", "accesible": false},
			{"tripId": "5127M25547R2S", "codTren": "25547", "nucleo": "50", "via": "3", "nextVia": "11", "codEstAct": "71801", "codEstSig": "71802", "accesible": true}
		]
	}`)
	m, err := parseRenfeFlota(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 {
		t.Fatalf("expected 1 Catalonia train, got %d: %+v", len(m), m)
	}
	tr, ok := m["25547"]
	if !ok {
		t.Fatal("missing train 25547")
	}
	if tr.NextVia != "11" || tr.Via != "3" || tr.Accessible == nil || !*tr.Accessible {
		t.Fatalf("unexpected train 25547: %+v", tr)
	}
}

func TestParseRenfeFlotaLDUnitsAndSeries(t *testing.T) {
	raw := []byte(`{
		"fechaActualizacion": "2026-11-24T21:29:35",
		"trenes": [
			{"codComercial": "15780", "codProduct": 19, "codEstSig": "79300", "p": "4", "mat": "449027,449034", "accesible": true},
			{"codComercial": "15021", "codProduct": 19, "codEstSig": "71801", "p": "3", "mat": "470095", "accesible": false}
		]
	}`)
	m, err := parseRenfeFlotaLD(raw)
	if err != nil {
		t.Fatal(err)
	}
	r11 := m["15780"]
	if r11.Series != "449" || len(r11.Units) != 2 || r11.Units[0] != "449027" || r11.Units[1] != "449034" {
		t.Fatalf("coupled 449 mismatch: %+v", r11)
	}
	r15 := m["15021"]
	if r15.Series != "470" || len(r15.Units) != 1 || r15.Platform != "3" {
		t.Fatalf("single 470 mismatch: %+v", r15)
	}
}

func TestTrainJSONRenfeMapEnrichmentAndPrecedence(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	yes := true
	no := false
	rm := &renfeMapSnapshot{
		At: now.Add(-15 * time.Second),
		Commuter: map[string]renfeFlotaTrain{
			"25547": {CodTren: "25547", NextVia: "11", CodEstSig: "71802", Accessible: &yes},
			"15780": {CodTren: "15780", NextVia: "6", CodEstSig: "79300", Accessible: &no},
		},
		LD: map[string]renfeLDTrain{
			"15780": {CodComercial: "15780", Units: []string{"449027", "449034"}, Series: "449", ProductCode: 19, Platform: "4", CodEstSig: "79300", Accessible: &yes},
		},
	}
	info := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies", Mode: "rail"}
	snap := &rtSnapshot{AgencyID: "renfe_rodalies", FeedTimestamp: uint64(now.Unix() - 20), RenfeMap: rm}

	// 1. Official GTFS-RT label platform wins over flota.json, while wheelchair comes from flota.json.
	vOfficial := &rtVehicle{
		VehicleID: "v1", TripID: "5127M25547R2S", Label: "R2S-25547-PLATF.(9)",
		LineCode: "R2S", StopID: "71802", Lat: 41.38, Lon: 2.17, ObservedAt: now.Unix() - 10,
	}
	j1 := trainJSON(info, snap, vOfficial, now)
	if j1.Str("platform") != "9" || !j1.IsUndef("platformSource") {
		t.Fatalf("official label platform must win: platform=%q source=%v", j1.Str("platform"), j1.Get("platformSource"))
	}
	if j1.Get("wheelchairAccessible") != true || j1.Str("wheelchairSource") != renfeMapSourceTag {
		t.Fatalf("expected wheelchairAccessible=true from renfe visor, got %v / %v", j1.Get("wheelchairAccessible"), j1.Get("wheelchairSource"))
	}
	if !j1.IsUndef("unit") {
		t.Fatalf("commuter train without flotaLD entry must have no unit: %v", j1.Get("unit"))
	}

	// 2. Regional train with no official platform gets nextVia from flota.json and coupled unit from flotaLD.json.
	vRegional := &rtVehicle{
		VehicleID: "v2", TripID: "5127M15780R11", Label: "R11-15780",
		LineCode: "R11", StopID: "79300", Lat: 41.98, Lon: 2.82, ObservedAt: now.Unix() - 10,
	}
	j2 := trainJSON(info, snap, vRegional, now)
	if j2.Str("platform") != "6" || j2.Str("platformSource") != renfeMapSourceTag {
		t.Fatalf("expected unofficial platform 6, got %q (%v)", j2.Str("platform"), j2.Get("platformSource"))
	}
	unit := j2.ObjAt("unit")
	if unit == nil {
		t.Fatal("expected unit object for regional train in flotaLD")
	}
	if unit.Str("series") != "449" || unit.Num("coupledCount") != 2 || unit.Get("unofficial") != true || unit.Str("source") != renfeMapSourceTag {
		t.Fatalf("unexpected regional unit: %s", string(toJSON(unit)))
	}
	if unit.Str("manufacturer") == "" {
		t.Fatalf("expected static renfe_fleet.json manufacturer for 449: %s", string(toJSON(unit)))
	}

	// 3. Stale renfeMap (>3 min) must be ignored completely.
	staleSnap := &rtSnapshot{AgencyID: "renfe_rodalies", FeedTimestamp: uint64(now.Unix() - 20), RenfeMap: &renfeMapSnapshot{
		At: now.Add(-5 * time.Minute), Commuter: rm.Commuter, LD: rm.LD,
	}}
	j3 := trainJSON(info, staleSnap, vRegional, now)
	if !isNullish(j3.Get("platform")) || !j3.IsUndef("unit") || !j3.IsUndef("wheelchairAccessible") {
		t.Fatalf("stale renfeMap must not enrich train: %s", string(toJSON(j3)))
	}
}

func TestRailDeparturesUsesUnofficialPlatformBeforeUsual(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	info := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies", Mode: "rail"}
	stop := rtLineStop{ID: "71802", Name: "Passeig de Gràcia", Lat: 41.39, Lon: 2.16}
	sched := []any{
		O("tripId", "5127M25547R2S", "headsign", "Aeroport", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "71802", "platform", ""),
	}
	snap := &rtSnapshot{
		AgencyID: "renfe_rodalies",
		Vehicles: []rtVehicle{{TripID: "5127M25547R2S", Label: "R2S-25547", StopID: "71802"}},
		RenfeMap: &renfeMapSnapshot{
			At:       now.Add(-10 * time.Second),
			Commuter: map[string]renfeFlotaTrain{"25547": {CodTren: "25547", NextVia: "11", CodEstSig: "71802"}},
		},
	}
	usual := O("0", "9")
	res := railDeparturesResponse(info, stop, sched, snap, nil, usual, now)
	deps := res.Arr("departures")
	if len(deps) != 1 {
		t.Fatalf("expected 1 departure, got %d", len(deps))
	}
	d := deps[0].(*Obj)
	if d.Str("platform") != "11" || d.Str("platformSource") != "unofficial" {
		t.Fatalf("expected unofficial platform 11 over usual 9, got platform=%q source=%q", d.Str("platform"), d.Str("platformSource"))
	}
}

func TestRenfeMapEnabledAndSnapshotFresh(t *testing.T) {
	t.Setenv("ARRIBO_RENFE_MAP", "")
	if renfeMapEnabled() {
		t.Fatal("expected renfeMapEnabled()=false when unset")
	}
	t.Setenv("ARRIBO_RENFE_MAP", "0")
	if renfeMapEnabled() {
		t.Fatal("expected renfeMapEnabled()=false when 0")
	}
	t.Setenv("ARRIBO_RENFE_MAP", "1")
	if !renfeMapEnabled() {
		t.Fatal("expected renfeMapEnabled()=true when 1")
	}

	now := time.Unix(1_800_000_000, 0)
	var nilSnap *renfeMapSnapshot
	if nilSnap.commuterFresh(now) || nilSnap.ldFresh(now) {
		t.Error("nil snapshot must not be fresh")
	}
	if (&renfeMapSnapshot{}).commuterFresh(now) || (&renfeMapSnapshot{}).ldFresh(now) {
		t.Error("zero-At snapshot must not be fresh")
	}
	if !(&renfeMapSnapshot{At: now.Add(-30 * time.Second)}).commuterFresh(now) {
		t.Error("recent snapshot must be commuterFresh")
	}
	if !(&renfeMapSnapshot{At: now.Add(-renfeMapMaxAge)}).commuterFresh(now) {
		t.Error("boundary snapshot at renfeMapMaxAge must be commuterFresh")
	}
	if (&renfeMapSnapshot{At: now.Add(-renfeMapMaxAge - time.Second)}).commuterFresh(now) {
		t.Error("expired snapshot must not be commuterFresh")
	}
	if !(&renfeMapSnapshot{At: now.Add(-30 * time.Second)}).ldFresh(now) {
		t.Error("recent snapshot must be ldFresh")
	}
	if (&renfeMapSnapshot{At: now.Add(-renfeMapMaxAge - time.Second)}).ldFresh(now) {
		t.Error("expired snapshot must not be ldFresh")
	}
}

func TestPollRenfeMapPartialOutageAndDualFailure(t *testing.T) {
	var commuterMode atomic.Int32 // 0=ok-v1, 1=http500, 2=malformed, 3=ok-v2
	var ldMode atomic.Int32       // 0=ok-v1, 1=http500, 2=malformed, 3=ok-v2

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flota.json":
			switch commuterMode.Load() {
			case 0:
				_, _ = w.Write([]byte(`{"trenes":[{"codTren":"25547","nucleo":"50","via":"3","nextVia":"11"}]}`))
			case 1:
				w.WriteHeader(http.StatusInternalServerError)
			case 2:
				_, _ = w.Write([]byte(`{bad-commuter-json`))
			case 3:
				_, _ = w.Write([]byte(`{"trenes":[{"codTren":"25548","nucleo":"50","via":"2","nextVia":"8"}]}`))
			}
		case "/flotaLD.json":
			switch ldMode.Load() {
			case 0:
				_, _ = w.Write([]byte(`{"trenes":[{"codComercial":"15780","mat":"449027","p":"4"}]}`))
			case 1:
				w.WriteHeader(http.StatusInternalServerError)
			case 2:
				_, _ = w.Write([]byte(`{bad-ld-json`))
			case 3:
				_, _ = w.Write([]byte(`{"trenes":[{"codComercial":"15781","mat":"470095","p":"6"}]}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origRTHTTP := rtHTTP
	rtHTTP = srv.Client()
	t.Cleanup(func() { rtHTTP = origRTHTTP })

	p := &rtPoller{
		src: rtSource{
			AgencyID:      "renfe_rodalies",
			renfeMapURL:   srv.URL + "/flota.json",
			renfeMapLDURL: srv.URL + "/flotaLD.json",
		},
	}

	// 1. Full success populates both feeds.
	if err := p.pollRenfeMap(context.Background()); err != nil {
		t.Fatalf("full success pollRenfeMap failed: %v", err)
	}
	snap1 := p.renfeMap.Load()
	if snap1 == nil || len(snap1.Commuter) != 1 || snap1.Commuter["25547"].NextVia != "11" ||
		len(snap1.LD) != 1 || snap1.LD["15780"].Platform != "4" {
		t.Fatalf("unexpected snap1: %+v", snap1)
	}
	origCommuterAt := snap1.CommuterAt

	// 2. Commuter HTTP 500 with healthy LD -> updates LD, preserves prior Commuter.
	commuterMode.Store(1)
	ldMode.Store(3)
	if err := p.pollRenfeMap(context.Background()); err != nil {
		t.Fatalf("partial outage (commuter 500) should succeed via healthy LD: %v", err)
	}
	snap2 := p.renfeMap.Load()
	if snap2.Commuter["25547"].NextVia != "11" || !snap2.CommuterAt.Equal(origCommuterAt) {
		t.Fatalf("expected prior Commuter preserved on HTTP 500, got %+v", snap2)
	}
	if snap2.LD["15781"].Platform != "6" {
		t.Fatalf("expected updated LD 15781, got %+v", snap2.LD)
	}
	origLDAt := snap2.LDAt

	// 3. LD malformed JSON with healthy Commuter -> updates Commuter, preserves prior LD.
	commuterMode.Store(3)
	ldMode.Store(2)
	if err := p.pollRenfeMap(context.Background()); err != nil {
		t.Fatalf("partial outage (LD malformed) should succeed via healthy commuter: %v", err)
	}
	snap3 := p.renfeMap.Load()
	if snap3.Commuter["25548"].NextVia != "8" {
		t.Fatalf("expected updated Commuter 25548, got %+v", snap3.Commuter)
	}
	if snap3.LD["15781"].Platform != "6" || !snap3.LDAt.Equal(origLDAt) {
		t.Fatalf("expected prior LD preserved on malformed JSON, got %+v", snap3)
	}

	// 4. Commuter malformed JSON + LD HTTP 500 (dual failure) -> returns error and preserves prior snapshot.
	commuterMode.Store(2)
	ldMode.Store(1)
	if err := p.pollRenfeMap(context.Background()); err == nil {
		t.Fatal("expected error on dual feed failure")
	}
	snap4 := p.renfeMap.Load()
	if snap4 != snap3 {
		t.Fatalf("expected prior snapshot pointer preserved on dual failure")
	}
}

func TestRenfeMapPlatformUnitStatusAndFallbackBranches(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	yes := true
	delay3 := 3.0
	staleSnap := &renfeMapSnapshot{At: now.Add(-10 * time.Minute)}
	freshSnap := &renfeMapSnapshot{
		At: now.Add(-10 * time.Second),
		Commuter: map[string]renfeFlotaTrain{
			"25547": {
				CodTren: "25547", TripID: "5127M25547R2S", CodLinea: "R2S",
				Via: "3", NextVia: "11", CodEstAct: "71801", CodEstSig: "71802",
				PorAvanc: "E", DelayMins: &delay3, Lat: 41.38, Lon: 2.17, Accessible: &yes,
			},
			"25548": {
				CodTren: "25548", TripID: "5127M25548R2S", CodLinea: "R2S",
				Via: "5", NextVia: "", CodEstAct: "71801", CodEstSig: "71802",
				PorAvanc: "A", Lat: 41.39, Lon: 2.18,
			},
			"25549": {
				CodTren: "25549", CodLinea: "R2S", PorAvanc: "X", Lat: 0, Lon: 0,
			},
			"25550": {
				CodTren: "25550", CodLinea: "R1", PorAvanc: "A", Lat: 41.54, Lon: 2.44,
			},
		},
		LD: map[string]renfeLDTrain{
			"15780": {CodComercial: "15780", Units: []string{"449027"}, Series: "449", Platform: "7", CodEstSig: "79300"},
			"15781": {CodComercial: "15781", Units: nil, Series: "", Platform: "2", CodEstSig: "79300"},
			"15782": {CodComercial: "15782", Units: []string{"999001"}, Series: "999"},
		},
	}

	// renfeMapPlatformFor branches
	if got := renfeMapPlatformFor(nil, "5127M25547R2S", "", "71801", "STOPPED_AT", now); got != "" {
		t.Errorf("nil snap platform = %q, want empty", got)
	}
	if got := renfeMapPlatformFor(freshSnap, "no-train-num", "", "71801", "STOPPED_AT", now); got != "" {
		t.Errorf("unparseable train platform = %q, want empty", got)
	}
	if got := renfeMapPlatformFor(freshSnap, "5127M25547R2S", "", "71801", "STOPPED_AT", now); got != "3" {
		t.Errorf("STOPPED_AT Via platform = %q, want 3", got)
	}
	if got := renfeMapPlatformFor(freshSnap, "5127M25548R2S", "", "71801", "IN_TRANSIT_TO", now); got != "5" {
		t.Errorf("fallback CodEstAct Via platform = %q, want 5", got)
	}
	if got := renfeMapPlatformFor(freshSnap, "5127M15780R11", "", "79300", "IN_TRANSIT_TO", now); got != "7" {
		t.Errorf("LD fallback platform = %q, want 7", got)
	}
	if got := renfeMapPlatformFor(freshSnap, "5127M15780R11", "", "99999", "IN_TRANSIT_TO", now); got != "" {
		t.Errorf("LD station mismatch platform = %q, want empty", got)
	}

	// renfeMapUnitJSON branches
	if u := renfeMapUnitJSON(staleSnap, "5127M15780R11", "", now); u != nil {
		t.Errorf("stale renfeMapUnitJSON = %v, want nil", u)
	}
	if u := renfeMapUnitJSON(freshSnap, "no-num", "", now); u != nil {
		t.Errorf("empty train num renfeMapUnitJSON = %v, want nil", u)
	}
	if u := renfeMapUnitJSON(freshSnap, "5127M15781R11", "", now); u != nil {
		t.Errorf("empty units renfeMapUnitJSON = %v, want nil", u)
	}
	if u := renfeMapUnitJSON(freshSnap, "5127M15782R11", "", now); u == nil || u.Str("series") != "999" || !u.IsUndef("manufacturer") {
		t.Errorf("unknown series renfeMapUnitJSON unexpected: %s", toJSON(u))
	}

	// renfeMapStatusFor branches
	if st := renfeMapStatusFor(staleSnap, "5127M25547R2S", "", now); st != "" {
		t.Errorf("stale status = %q, want empty", st)
	}
	if st := renfeMapStatusFor(freshSnap, "no-num", "", now); st != "" {
		t.Errorf("unparseable status = %q, want empty", st)
	}
	if st := renfeMapStatusFor(freshSnap, "5127M25547R2S", "", now); st != "STOPPED_AT" {
		t.Errorf("PorAvanc=E status = %q, want STOPPED_AT", st)
	}
	if st := renfeMapStatusFor(freshSnap, "5127M25548R2S", "", now); st != "IN_TRANSIT_TO" {
		t.Errorf("PorAvanc=A status = %q, want IN_TRANSIT_TO", st)
	}
	if st := renfeMapStatusFor(freshSnap, "5127M25549R2S", "", now); st != "" {
		t.Errorf("PorAvanc=X status = %q, want empty", st)
	}

	// renfeMapFallbackBuses branches
	info := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies", Mode: "rail"}
	if got := renfeMapFallbackBuses(staleSnap, info, "R2S", "renfe_rodalies:R2S", now); got != nil {
		t.Errorf("stale fallback buses = %v, want nil", got)
	}
	if got := renfeMapFallbackBuses(freshSnap, info, "   ", "renfe_rodalies:", now); got != nil {
		t.Errorf("empty lineCode fallback buses = %v, want nil", got)
	}
	fb := renfeMapFallbackBuses(freshSnap, info, "R2S", "renfe_rodalies:R2S", now)
	if len(fb) != 2 {
		t.Fatalf("expected 2 R2S fallback trains (excluding 0,0 and R1), got %d (%s)", len(fb), toJSON(fb))
	}
	byID := map[string]*Obj{}
	for _, raw := range fb {
		o := raw.(*Obj)
		byID[o.Str("vehicleId")] = o
	}
	t1 := byID["25547"]
	if t1 == nil || t1.Str("currentStatus") != "STOPPED_AT" || t1.Str("platform") != "11" || t1.Num("delayMins") != 3 || t1.Get("accessible") != true {
		t.Fatalf("unexpected fallback train 25547: %s", toJSON(t1))
	}
	t2 := byID["25548"]
	if t2 == nil || t2.Str("currentStatus") != "IN_TRANSIT_TO" || t2.Str("platform") != "5" || !t2.IsUndef("accessible") {
		t.Fatalf("unexpected fallback train 25548: %s", toJSON(t2))
	}
}
