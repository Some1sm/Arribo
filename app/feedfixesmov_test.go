package main

import (
	"errors"
	"testing"
	"time"
)

func TestMoventisObjectRowsKeepTheLiveBuses(t *testing.T) {
	rows, err := parseMovStopTimes([]byte(`[{"idLinea":53,"trayectos":{"Mataró":{
		"1":{"minutos":"23 min 02 s","real":"S","adaptada":"1"},
		"0":{"minutos":"17 min 18 s","real":"S"},
		"00041":{"minutos":"41' 00''","real":"N","hora":"22:04"}}}}]`))
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %+v, %v", rows, err)
	}
	r := rows[0]
	if len(r.EtaSec) != 2 || r.EtaSec[0] != 1038 || r.EtaSec[1] != 1382 || len(r.Accessible) != 2 {
		t.Errorf("live buses: %+v", r)
	}
	if len(r.Sched) != 1 || r.Sched[0] != "22:04" {
		t.Errorf("timetable rows: %+v", r.Sched)
	}
}

func lineOfStops(ids []string, reversed bool) []*rtLineStop {
	out := make([]*rtLineStop, len(ids))
	for i, id := range ids {
		at := i
		if reversed {
			at = len(ids) - 1 - i
		}
		out[at] = &rtLineStop{ID: id, Name: id, Lat: 41.97, Lon: 2.82 + 0.12*float64(i)}
	}
	return out
}

func TestBusAtSharedStopIsDrawnInItsOwnDirection(t *testing.T) {
	now := time.Now()
	ids := []string{"A", "B", "HUB", "D", "E"}
	prof := &rtLineProfile{Code: "1", Directions: []rtLineDirection{
		{DirectionID: 0, Headsign: "Palafrugell", Stops: lineOfStops(ids, false)},
		{DirectionID: 1, Headsign: "Girona (estació)", Stops: lineOfStops(ids, true)},
	}}
	for headsign, want := range map[string]string{"PALAFRUGELL": "0", "GIRONA": "1", "(1) PALAFRUGELL - GIRONA": "1", "Desviament": ""} {
		if got := arrivalDirection(prof, "HUB", headsign); got != want {
			t.Errorf("arrivalDirection(%q) = %q, want %q", headsign, got, want)
		}
	}
	if got := arrivalDirection(prof, "E", "Desviament"); got != "0" {
		t.Errorf("a bus arriving at the terminus: %q, want 0", got)
	}
	count := func(headsign string) (int, int) {
		nap := movNapEstimateLineBuses(movNapLiveCfgs[movSarfaAgencyID], rtRoute{Code: "1"}, 73, prof, "both",
			map[string]movNapHubObs{"HUB": {stopID: "HUB", at: now, arrivals: []movNapArrival{{MovLineID: 73, Headsign: headsign, EtaSec: 600, RealTime: true}}}}, now)
		lleida := lleidaEstimateLineBuses(rtRoute{Code: "1"}, prof, "both",
			map[string]lleidaHubObs{"HUB": {stopID: "HUB", at: now, arrivals: []lleidaArrival{{LineCode: "1", Headsign: headsign, EtaSec: 600, RealTime: true}}}}, now)
		for _, b := range append(nap, lleida...) {
			if b.Str("direction") != "0" {
				t.Errorf("%s drawn in direction %s", headsign, b.Str("direction"))
			}
		}
		return len(nap), len(lleida)
	}
	if a, b := count("PALAFRUGELL"); a != 1 || b != 1 {
		t.Errorf("one bus drawn %d and %d times", a, b)
	}
	if a, b := count("Desviament"); a != 0 || b != 0 {
		t.Errorf("a bus of unknown direction drawn %d and %d times", a, b)
	}
	if dir, listed, _ := boardDirection(prof, "HUB", "PALAFRUGELL", "1"); listed || dir != "0" {
		t.Errorf("the board of direction 1 lists a bus of direction %s", dir)
	}
	if _, listed, compare := boardDirection(prof, "HUB", "Desviament", "1"); !listed || compare {
		t.Error("a bus of unknown direction is listed, but not compared with that direction's timetable")
	}
}

func TestOneNapBusSeenFromTwoHubsIsDrawnOnce(t *testing.T) {
	now := time.Now()
	st := lineOfStops([]string{"A", "B", "C", "D", "E", "F"}, false)
	prof := &rtLineProfile{Code: "1", Directions: []rtLineDirection{{DirectionID: 0, Headsign: "X", Stops: st}}}
	cum := tmbCumKm(st)
	for _, kmh := range []float64{30, 36, 42, 50} {
		obs := map[string]movNapHubObs{}
		for _, i := range []int{2, 3} {
			obs[st[i].ID] = movNapHubObs{stopID: st[i].ID, at: now, arrivals: []movNapArrival{{MovLineID: 73, EtaSec: (cum[i] - 15) / kmh * 3600, RealTime: true}}}
		}
		if n := len(movNapEstimateLineBuses(movNapLiveCfgs[movSarfaAgencyID], rtRoute{Code: "1"}, 73, prof, "both", obs, now)); n != 1 {
			t.Errorf("one bus at %v km/h drawn %d times", kmh, n)
		}
	}
}

func TestMotorwayBusIsNotListedTwice(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 55, 0, 0, madrid)
	rt := movRoute{LineID: 47, Trayecto: 1, Dest: "BCN", Stops: []movStop{
		{ID: 1, Name: "Mataró", Lat: 41.555, Lon: 2.428, Km: 0}, {ID: 2, Name: "BCN", Lat: 41.400, Lon: 2.180, Km: 27}}}
	routes := []movRoute{rt}
	sched := newMovSchedStore(t.TempDir())
	sched.record(2, []movStopETA{{LineID: 47, Dest: "BCN", Sched: []string{"10:00", "10:10", "10:20", "10:30", "10:40", "10:50", "11:00"}}}, now)
	p := &movPoller{sched: sched}
	prev := ambVehLive.Load()
	t.Cleanup(func() { ambVehLive.Store(prev) })
	bus := func(id string, km, kmh float64) ambVeh {
		lat, lon, _ := movAt(rt, km)
		return ambVeh{Line: "e11.1", Dir: 1, Lat: lat, Lon: lon, VehID: id, SpeedKmh: kmh, ObservedAt: now}
	}
	board := func(buses ...ambVeh) []any {
		ap := &ambVehPoller{}
		ap.snap.Store(&ambVehSnapshot{At: now, ByLine: map[string][]ambVeh{"e111": buses, "e11.1": buses}})
		ambVehLive.Store(ap)
		live, claimed := movBuildLiveAndSchedDeps(p, 47, 2, routes, []movStopETA{{LineID: 47, Dest: "BCN", EtaSec: []float64{18 * 60}}}, 0, now)
		amb, _ := movAmbGpsStopDeps(p, 47, "e11.1", 2, routes, live, claimed, now)
		return amb
	}
	for _, kmh := range []float64{0, 45, 60, 65, 66, 78} {
		if amb := board(bus("1", 7, kmh)); len(amb) != 0 {
			t.Errorf("at %v km/h the same bus is listed again: %s", kmh, toJSON(amb))
		}
	}
	// A second bus further back is another bus.
	if amb := board(bus("1", 7, 66), bus("2", 0.5, 66)); len(amb) != 1 || jsString(amb[0].(*Obj).Get("vehicleId")) != "2" {
		t.Errorf("the bus behind it: %s", toJSON(amb))
	}
}

func TestSagalesPredictionsExpire(t *testing.T) {
	prev := sagalesLive.Load()
	t.Cleanup(func() { sagalesLive.Store(prev) })
	seen := time.Date(2026, 12, 16, 9, 0, 0, 0, madrid)
	late := int32(540)
	sagalesLive.Store(&sagalesPoller{lineIDs: []int{691}, byCode: map[string][]int{"691": {691}}, lines: map[int]*sagalesLineMeta{691: {RouteID: 691, Code: "691", Dirs: [2]*sagalesDirMeta{{Stops: []sagalesStop{{ID: "280", Lat: 41.5, Lon: 2.4}, {ID: "281", Lat: 41.6, Lon: 2.4}}}, nil}}}, preds: map[int]map[string][]sagalesStopPred{691: {"280": {
		{LineCode: "691", StopID: "280", ArriveMs: seen.Add(100 * time.Minute).UnixMilli(), DelaySec: &late, RealTime: true, SeenMs: seen.UnixMilli()}}}}})
	row := func(direction string, at time.Time) *Obj {
		t.Helper()
		deps := sagalesStopDepartures(rtLineStop{ID: "280"}, "691", direction, at).Arr("departures")
		if len(deps) != 1 {
			t.Fatalf("direction %q: %d rows, want 1", direction, len(deps))
		}
		return deps[0].(*Obj)
	}
	fresh := row("both", seen.Add(5*time.Minute))
	if fresh.Get("isRealTime") != true || jsString(fresh.Get("departureTime")) != "10:40" || jsString(fresh.Get("scheduledTime")) != "10:31" {
		t.Errorf("fresh prediction: %s", toJSON(fresh))
	}
	old := row("0", seen.Add(80*time.Minute))
	if old.Get("isRealTime") != false || old.Get("delayMins") != nil || jsString(old.Get("departureTime")) != "10:31" {
		t.Errorf("a prediction not repeated for 80 minutes: %s", toJSON(old))
	}
}

func TestMoventisDurationWithDecimals(t *testing.T) {
	for in, want := range map[string]float64{"00 min 45.5 s": 45.5, "26 min 42.25 s": 1602.25, "01 h 00 min 54 s": 3654} {
		if got, ok := parseMovDuration(in); !ok || got != want {
			t.Errorf("parseMovDuration(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
}

func TestMissingLineDoesNotStopRoutesBeingReread(t *testing.T) {
	p := &movPoller{lineIDs: []int{53, 161}}
	s := &movStatic{Lines: map[int]movLine{53: {}}}
	if !p.askForMissing(s) {
		t.Fatal("the first time the list must be asked for")
	}
	if p.askForMissing(s) {
		t.Error("asked again at once for a line the site does not list")
	}
	if p.lastAsked = time.Now().Add(-movAskMissing - time.Minute); !p.askForMissing(s) {
		t.Error("never asked again")
	}
}

// Being told to wait is having no answer: the boards must say the source fails.
func TestHeldBackCountsAsNoAnswer(t *testing.T) {
	was := sourcesHealth
	t.Cleanup(func() { sourcesHealth = was })
	for name, ask := range map[string]func(*movPoller) error{
		"click":  func(p *movPoller) error { _, err := p.getInteractive(t.Context(), "/x"); return err },
		"poller": func(p *movPoller) error { _, err := p.get(t.Context(), "/x"); return err },
	} {
		sourcesHealth = newSourceHealth()
		p := &movPoller{throttledUntil: time.Now().Add(time.Hour), baseURL: "http://127.0.0.1:1"}
		if err := ask(p); !errors.Is(err, errMovThrottled) {
			t.Errorf("%s: %v, want to be held back", name, err)
		}
		if !sourcesHealth.silent(srcMoventis, time.Now()) {
			t.Errorf("%s held back, and the source passes for working", name)
		}
	}
}
