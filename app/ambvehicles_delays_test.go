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
			{53, 7164, -1, 0}: {{service: svcKey, sec: depSec}},
			{53, 7164, 0, 1}:  {{service: svcKey, sec: depSec}},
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

func TestRecordAmbDelaysSkipsMidRouteStationary(t *testing.T) {
	prevMov := movLive.Load()
	prevGC := gcLoaded
	defer func() {
		movLive.Store(prevMov)
		gcLoaded = prevGC
	}()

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
			{53, 7164, -1, 0}: {{service: svcKey, sec: depSec}},
			{53, 7164, 0, 1}:  {{service: svcKey, sec: depSec}},
		},
		added:   map[string]map[string]bool{},
		removed: map[string]map[string]bool{},
		effDate: map[[2]string]string{},
	}

	// Mid-route position (~0.25 km before stop 7164, well away from termini).
	busLat, busLon, _ := movAt(rt, 0.86)

	// 1. Mid-route bus stationary > 2 min must be skipped (never fabricates delays via movDefaultSpeedKmh).
	trParked := newMovDelayTracker("")
	mpParked := &movPoller{delays: trParked, sched: newMovSchedStore("")}
	mpParked.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mpParked)

	recordAmbDelays(map[string][]ambVeh{
		"c10": {{
			Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
			ObservedAt: now, MoveAt: now.Add(-3 * time.Minute), SpeedKmh: 0,
		}},
	}, now)
	if len(trParked.byKey) != 0 {
		t.Fatalf("expected mid-route stationary AMB bus (>2 min) to be skipped, got %d observations", len(trParked.byKey))
	}

	// 2. First-seen ping with zero MoveAt is not prematurely dropped.
	trFirst := newMovDelayTracker("")
	mpFirst := &movPoller{delays: trFirst, sched: newMovSchedStore("")}
	mpFirst.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mpFirst)

	recordAmbDelays(map[string][]ambVeh{
		"c10": {{
			Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
			ObservedAt: now, MoveAt: time.Time{}, SpeedKmh: 0,
		}},
	}, now)
	if len(trFirst.byKey) != 1 {
		t.Fatalf("expected first-seen ping with zero MoveAt to record 1 observation, got %d", len(trFirst.byKey))
	}

	// 3. Briefly stopped bus (<= 2 min) records once; identical-ETA poll does not inflate DelaySec,
	// and moving closer still updates normally.
	trBrief := newMovDelayTracker("")
	mpBrief := &movPoller{delays: trBrief, sched: newMovSchedStore("")}
	mpBrief.snap.Store(&movSnapshot{Static: s, Lines: []int{53}})
	movLive.Store(mpBrief)

	moveAt := now.Add(-30 * time.Second)
	recordAmbDelays(map[string][]ambVeh{
		"c10": {{
			Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
			ObservedAt: now, MoveAt: moveAt, SpeedKmh: 0,
		}},
	}, now)
	if len(trBrief.byKey) != 1 {
		t.Fatalf("expected 1 observation on initial brief stop, got %d", len(trBrief.byKey))
	}
	var initial movDelayObs
	for _, o := range trBrief.byKey {
		initial = o
	}

	// 40s later, still within 2 min of moveAt, same position/ETA -> must NOT overwrite or inflate DelaySec.
	t2 := now.Add(40 * time.Second)
	recordAmbDelays(map[string][]ambVeh{
		"c10": {{
			Line: "C-10", Dir: 1, Lat: busLat, Lon: busLon, VehID: "1104",
			ObservedAt: t2, MoveAt: moveAt, SpeedKmh: 0,
		}},
	}, t2)
	var afterEqual movDelayObs
	for _, o := range trBrief.byKey {
		afterEqual = o
	}
	if afterEqual.DelaySec != initial.DelaySec || afterEqual.ObservedAt != initial.ObservedAt {
		t.Fatalf("expected equal-ETA poll not to inflate delay: before=%+v after=%+v", initial, afterEqual)
	}

	// 60s later, bus moves closer to stop 7164 -> strictly smaller ETA updates observation.
	t3 := now.Add(60 * time.Second)
	closerLat, closerLon, _ := movAt(rt, 1.00)
	recordAmbDelays(map[string][]ambVeh{
		"c10": {{
			Line: "C-10", Dir: 1, Lat: closerLat, Lon: closerLon, VehID: "1104",
			ObservedAt: t3, MoveAt: t3, SpeedKmh: 30,
		}},
	}, t3)
	var afterMove movDelayObs
	for _, o := range trBrief.byKey {
		afterMove = o
	}
	if afterMove.EtaSec >= initial.EtaSec || afterMove.ObservedAt != t3.Unix() {
		t.Fatalf("expected closer moving ping to update observation: initial=%+v afterMove=%+v", initial, afterMove)
	}
}
