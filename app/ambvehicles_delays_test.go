package main

import (
	"testing"
	"time"
)

func TestRecordAmbDelays(t *testing.T) {
	prevMov := movLive.Load()
	prevGC := gcLoaded
	defer func() {
		movLive.Store(prevMov)
		gcLoaded = prevGC
	}()

	// Safe no-ops when globals are missing.
	movLive.Store(nil)
	recordAmbDelays(map[string][]ambVeh{"c10": {}}, time.Now())

	now := time.Date(2026, 12, 20, 14, 0, 0, 0, madrid)
	rt := movRoute{
		LineID:   53,
		Trayecto: 1,
		Dest:     "Barcelona",
		Stops: []movStop{
			{ID: 7340, Lat: 41.5500, Lon: 2.4300, Km: 0},
			{ID: 7164, Lat: 41.5400, Lon: 2.4300, Km: 1.11},
			{ID: 7001, Lat: 41.4000, Lon: 2.1800, Km: 25.0},
		},
	}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt}},
	}
	tr := newMovDelayTracker("")
	mp := &movPoller{delays: tr, sched: newMovSchedStore("")}
	mp.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mp)

	// Bus approaching stop 7164 (~0.25 km away at 30 km/h -> ~30s ETA).
	busLat, busLon, _ := movAt(rt, 0.86)
	depSec := 13*3600 + 58*60 + 30 // scheduled 13:58:30 -> ~120s late
	svcKey := "SVC1"
	gcLoaded = &gcData{
		Services: map[string]gcService{
			svcKey: {
				Start: now.AddDate(0, 0, -1).Format("20060102"),
				End:   now.AddDate(0, 0, 1).Format("20060102"),
				Days:  [7]int{1, 1, 1, 1, 1, 1, 1},
			},
		},
		byMovLine: map[int]*gcLine{
			53: {
				Code: "C-10",
				Directions: []gcDir{
					{
						DirectionID: 0,
						Stops: []gcStop{
							{ID: "7340", Lat: rt.Stops[0].Lat, Lon: rt.Stops[0].Lon},
							{ID: "7164", Lat: rt.Stops[1].Lat, Lon: rt.Stops[1].Lon},
							{ID: "7001", Lat: rt.Stops[2].Lat, Lon: rt.Stops[2].Lon},
						},
					},
				},
			},
		},
		lineSvc: map[int]map[string]bool{53: {svcKey: true}},
		times: map[[4]int][]gcStopTime{
			{53, 7164, -1, 0}: {{trip: gcTestTrip(svcKey), sec: depSec}},
			{53, 7164, 0, 1}:  {{trip: gcTestTrip(svcKey), sec: depSec}},
		},
		added:   map[string]map[string]bool{},
		removed: map[string]map[string]bool{},
		effDate: map[[2]string]string{},
	}

	// Farther ping (~1.0 km away -> ~120s ETA) records first, closer ping (~30s ETA) wins dedupe.
	farLat, farLon, _ := movAt(rt, 0.25)
	recordAmbDelays(map[string][]ambVeh{
		"c10": {
			{Line: "C-10", Dir: 1, Lat: farLat, Lon: farLon, VehID: "1104", ObservedAt: now, MoveAt: now, SpeedKmh: 30},
			// Anonymous -> skipped
			{Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "", ObservedAt: now, MoveAt: now, SpeedKmh: 30},
			// Stale / carried-over -> skipped
			{Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "9999", ObservedAt: now.Add(-30 * time.Second), MoveAt: now.Add(-30 * time.Second), SpeedKmh: 30},
			// Regulating at origin -> skipped
			{Line: "C-10", Dir: 1, Lat: rt.Stops[0].Lat, Lon: rt.Stops[0].Lon, VehID: "8888", ObservedAt: now, MoveAt: now.Add(-5 * time.Minute), SpeedKmh: 0},
		},
	}, now)
	if len(tr.byKey) != 1 {
		t.Fatalf("expected 1 observation after far ping + skipped invalid pings, got %d", len(tr.byKey))
	}
	var firstObs movDelayObs
	for _, o := range tr.byKey {
		firstObs = o
	}
	if firstObs.Source != "amb_gps_gtfs" || firstObs.StopID != 7164 {
		t.Fatalf("unexpected first observation: %+v", firstObs)
	}

	recordAmbDelays(map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104", ObservedAt: now, MoveAt: now, SpeedKmh: 30}},
	}, now)
	if len(tr.byKey) != 1 {
		t.Fatalf("expected deduped single observation, got %d", len(tr.byKey))
	}
	var secondObs movDelayObs
	for _, o := range tr.byKey {
		secondObs = o
	}
	if secondObs.EtaSec >= firstObs.EtaSec {
		t.Fatalf("expected closer ETA to overwrite: first=%v second=%v", firstObs.EtaSec, secondObs.EtaSec)
	}
	stats := tr.lineStats24h("C-10", now)
	if stats == nil || stats.Num("totalVisits") != 1 {
		t.Fatalf("expected lineStats24h totalVisits=1, got %s", toJSON(stats))
	}

	// Fallback to moventis cached schedule when gcLoaded == nil.
	gcLoaded = nil
	tr2 := newMovDelayTracker("")
	sched := newMovSchedStore("")
	sched.entries[movSchedKey(53, 7164, movDayType(now))] = &movSchedEntry{
		ByDest:    map[string][]string{"Barcelona": {"13:59"}},
		FetchedAt: now,
		ExpiresAt: now.Add(time.Hour),
	}
	mp2 := &movPoller{delays: tr2, sched: sched}
	mp2.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mp2)

	recordAmbDelays(map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104", ObservedAt: now, MoveAt: now, SpeedKmh: 30}},
	}, now)
	if len(tr2.byKey) != 1 {
		t.Fatalf("expected 1 amb_gps_sched observation, got %d", len(tr2.byKey))
	}
	for _, o := range tr2.byKey {
		if o.Source != "amb_gps_sched" {
			t.Fatalf("expected source amb_gps_sched, got %q", o.Source)
		}
	}

	// Far from next stop (> ambDelayMaxApproachSec) -> skipped.
	tr3 := newMovDelayTracker("")
	mp3 := &movPoller{delays: tr3, sched: sched}
	mp3.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mp3)
	midLat, midLon, _ := movAt(rt, 5.0)
	recordAmbDelays(map[string][]ambVeh{
		"c10": {{Line: "C-10", Dir: 1, Lat: midLat, Lon: midLon, VehID: "1104", ObservedAt: now, MoveAt: now, SpeedKmh: 30}},
	}, now)
	if len(tr3.byKey) != 0 {
		t.Fatalf("expected bus far from next stop to be skipped, got %d", len(tr3.byKey))
	}
}

func TestRecordAmbDelaysFiltering(t *testing.T) {
	prevMov := movLive.Load()
	prevGC := gcLoaded
	defer func() {
		movLive.Store(prevMov)
		gcLoaded = prevGC
	}()

	now := time.Date(2026, 12, 20, 14, 0, 0, 0, madrid)
	// Route runs due south (bearing 180 deg) from 41.5500 to 41.5400 at lon 2.4300.
	rt := movRoute{
		LineID:   53,
		Trayecto: 1,
		Dest:     "Barcelona",
		Stops: []movStop{
			{ID: 7340, Lat: 41.5500, Lon: 2.4300, Km: 0},
			{ID: 7164, Lat: 41.5400, Lon: 2.4300, Km: 1.11},
			{ID: 7001, Lat: 41.4000, Lon: 2.1800, Km: 25.0},
		},
	}
	s := &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
		Routes: map[int][]movRoute{53: {rt}},
	}
	depSec := 13*3600 + 58*60 + 30
	svcKey := "SVC1"
	gcLoaded = &gcData{
		Services: map[string]gcService{
			svcKey: {
				Start: now.AddDate(0, 0, -1).Format("20060102"),
				End:   now.AddDate(0, 0, 1).Format("20060102"),
				Days:  [7]int{1, 1, 1, 1, 1, 1, 1},
			},
		},
		byMovLine: map[int]*gcLine{
			53: {
				Code: "C-10",
				Directions: []gcDir{
					{
						DirectionID: 0,
						Stops: []gcStop{
							{ID: "7340", Lat: rt.Stops[0].Lat, Lon: rt.Stops[0].Lon},
							{ID: "7164", Lat: rt.Stops[1].Lat, Lon: rt.Stops[1].Lon},
							{ID: "7001", Lat: rt.Stops[2].Lat, Lon: rt.Stops[2].Lon},
						},
					},
				},
			},
		},
		lineSvc: map[int]map[string]bool{53: {svcKey: true}},
		times: map[[4]int][]gcStopTime{
			{53, 7164, -1, 0}: {{trip: gcTestTrip(svcKey), sec: depSec}},
			{53, 7164, 0, 1}:  {{trip: gcTestTrip(svcKey), sec: depSec}},
		},
		added:   map[string]map[string]bool{},
		removed: map[string]map[string]bool{},
		effDate: map[[2]string]string{},
	}

	// Mid-route position (~0.86 km from origin, ~0.25 km before stop 7164, >0.15 km from any terminus).
	busLat, busLon, _ := movAt(rt, 0.86)

	runOne := func(v ambVeh) int {
		tr := newMovDelayTracker("")
		mp := &movPoller{delays: tr, sched: newMovSchedStore("")}
		mp.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
		movLive.Store(mp)
		recordAmbDelays(map[string][]ambVeh{"c10": {v}}, now)
		return len(tr.byKey)
	}

	// 1. Mid-route stationary rejection: MoveAt.IsZero() or now.Sub(MoveAt) > 2m.
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: time.Time{}, SpeedKmh: 30,
	}); n != 0 {
		t.Fatalf("expected zero MoveAt mid-route ping to be rejected, got %d", n)
	}
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now.Add(-2*time.Minute - time.Second), SpeedKmh: 30,
	}); n != 0 {
		t.Fatalf("expected stationary >2m mid-route ping to be rejected, got %d", n)
	}
	// Fresh first ping (MoveAt == now, HasBearing == false) and exact 2m boundary must be accepted.
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now, HasBearing: false, SpeedKmh: 30,
	}); n != 1 {
		t.Fatalf("expected fresh first ping (MoveAt==now, HasBearing==false) to be accepted, got %d", n)
	}
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now.Add(-2 * time.Minute), SpeedKmh: 30,
	}); n != 1 {
		t.Fatalf("expected MoveAt exactly 2m ago to be accepted, got %d", n)
	}

	// 2. Off-route distance rejection (> 0.20 km east of route, still well inside 2 km movKmNearDir limit).
	// At lat ~41.54, 0.006 deg lon is ~0.50 km; 0.001 deg lon is ~0.08 km.
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon + 0.006, VehID: "1104",
		ObservedAt: now, MoveAt: now, SpeedKmh: 30,
	}); n != 0 {
		t.Fatalf("expected ~0.50 km off-route ping to be rejected, got %d", n)
	}
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon + 0.001, VehID: "1104",
		ObservedAt: now, MoveAt: now, SpeedKmh: 30,
	}); n != 1 {
		t.Fatalf("expected ~0.08 km near-route ping to be accepted, got %d", n)
	}

	// 3. Opposite-heading and perpendicular-heading rejection when HasBearing is true.
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now, Bearing: 0, HasBearing: true, SpeedKmh: 30,
	}); n != 0 {
		t.Fatalf("expected opposite-heading (180 deg diff) ping to be rejected, got %d", n)
	}
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now, Bearing: 90, HasBearing: true, SpeedKmh: 30,
	}); n != 0 {
		t.Fatalf("expected perpendicular-heading (90 deg diff > 65 deg) ping to be rejected, got %d", n)
	}
	if n := runOne(ambVeh{
		Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
		ObservedAt: now, MoveAt: now, Bearing: 180, HasBearing: true, SpeedKmh: 30,
	}); n != 1 {
		t.Fatalf("expected aligned-heading (0 deg diff) ping to be accepted, got %d", n)
	}
}
