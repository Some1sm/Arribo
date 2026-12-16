package main

import (
	"cmp"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

func TestCombineRailLegs(t *testing.T) {
	const t0 = int64(1_800_000_000)
	leg := func(agency, trip, line, from, fromKey, to, toKey string, board, alight int64, lat, lon float64) railLeg {
		return railLeg{Agency: agency, Trip: trip, Line: line, Dir: 0,
			BoardStop: from, BoardKey: fromKey, BoardName: from, AlightStop: to, AlightKey: toKey, AlightName: to,
			BoardLat: 41.5, BoardLon: 2.4, AlightLat: lat, AlightLon: lon, Board: board, Alight: alight, Stops: 5}
	}
	origins := map[string]railEnd{"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.5, Lon: 2.4}}
	dests := map[string]railEnd{
		"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa Est"},
		"fgc\x00TRN":   {Agency: "fgc", StopID: "TRN", Name: "Terrassa Rambla"},
	}
	first := []railLeg{
		// R1 Mataró -> Sants (arr t0+40m) and Mataró -> Pl. Catalunya Renfe (arr t0+35m)
		leg("renfe", "r1a", "R1", "MAT", "renfe:MAT", "SAN", "renfe:SAN", t0+600, t0+2400, 41.379, 2.140),
		leg("renfe", "r1a", "R1", "MAT", "renfe:MAT", "PCR", "renfe:PCR", t0+600, t0+2100, 41.3858, 2.1700),
		// A direct train, slower.
		leg("renfe", "slow", "R7", "MAT", "renfe:MAT", "TER", "renfe:TER", t0+300, t0+9000, 41.56, 2.02),
	}
	second := []railLeg{
		// R4 Sants -> Terrassa leaving 2 min after R1 arrives: too short a change.
		leg("renfe", "r4tight", "R4", "SAN", "renfe:SAN", "TER", "renfe:TER", t0+2520, t0+5000, 41.56, 2.02),
		// R4 leaving 5 min after: fine.
		leg("renfe", "r4", "R4", "SAN", "renfe:SAN", "TER", "renfe:TER", t0+2700, t0+5400, 41.56, 2.02),
		// FGC S1 from its Pl. Catalunya station, about 60 m from Renfe's.
		{Agency: "fgc", Trip: "s1", Line: "S1", BoardStop: "PC", BoardKey: "fgc:PC", BoardName: "Pl. Catalunya", BoardLat: 41.3863, BoardLon: 2.1698,
			AlightStop: "TRN", AlightKey: "fgc:TRN", AlightName: "Terrassa Rambla", Board: t0 + 2400, Alight: t0 + 4800, Stops: 12},
	}
	got := combineRailLegs(first, second, origins, dests, t0, 80)
	if len(got) == 0 {
		t.Fatal("no journeys")
	}
	best := got[0]
	if len(best.Legs) != 2 || best.Legs[1].Trip != "s1" || best.ChangeWalkM <= 0 || best.ChangeWalkM > railChangeWalkMaxM {
		t.Fatalf("best should change to FGC S1 at Pl. Catalunya: %+v", best)
	}
	for _, it := range got {
		for _, l := range it.Legs {
			if l.Trip == "r4tight" {
				t.Errorf("a 2-minute change was accepted: %+v", it)
			}
		}
	}
	// The slow direct train leaves earlier (t0+300 > others leave t0+600-60): it is not dominated.
	foundDirect := false
	for _, it := range got {
		if len(it.Legs) == 1 && it.Legs[0].Trip == "slow" {
			foundDirect = true
		}
	}
	if !foundDirect {
		t.Errorf("the earlier direct train should be kept: %+v", got)
	}
	// Nothing leaves before the requested instant.
	if r := combineRailLegs(first, second, origins, dests, t0+3000, 80); len(r) != 0 {
		t.Errorf("journeys leaving before the request: %+v", r)
	}
}

func TestCombineRailLegs3AndTwoTransfersJSON(t *testing.T) {
	const t0 = int64(1_800_000_000)
	leg := func(agency, trip, line, from, fromKey, to, toKey string, board, alight int64, blat, blon, alat, alon float64) railLeg {
		return railLeg{Agency: agency, Trip: trip, Line: line, Dir: 0,
			BoardStop: from, BoardKey: fromKey, BoardName: from,
			AlightStop: to, AlightKey: toKey, AlightName: to,
			BoardLat: blat, BoardLon: blon, AlightLat: alat, AlightLon: alon,
			Board: board, Alight: alight, Stops: 4}
	}
	origins := map[string]railEnd{"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44}}
	dests := map[string]railEnd{"renfe\x00RIB": {Agency: "renfe", StopID: "RIB", Name: "Ribes de Freser", Lat: 42.30, Lon: 2.16}}

	// Leg 1: Mataró -> Barcelona Clot (no direct connection to Ribes)
	first := []railLeg{
		leg("renfe", "r1", "R1", "MAT", "renfe:MAT", "CLOT", "renfe:CLOT", t0+600, t0+2400, 41.53, 2.44, 41.409, 2.187),
	}
	// Leg 2: Bus bridge Clot -> Vic (arrives Vic at t0+6000)
	middle := []railLeg{
		// Too tight after R1 (< 180s) -> must be skipped
		leg("bus", "b_tight", "e12", "CLOT", "bus:CLOT", "VIC_B", "bus:VIC_B", t0+2500, t0+5500, 41.4092, 2.1872, 41.932, 2.249),
		// Valid connection (~30m walk at Clot, ~50m walk at Vic)
		leg("bus", "b_ok", "e12", "CLOT", "bus:CLOT", "VIC_B", "bus:VIC_B", t0+3000, t0+6000, 41.4092, 2.1872, 41.932, 2.249),
	}
	// Leg 3: R3 Vic -> Ribes de Freser
	second := []railLeg{
		leg("renfe", "r3", "R3", "VIC_R", "renfe:VIC_R", "RIB", "renfe:RIB", t0+6600, t0+9600, 41.9318, 2.2495, 42.30, 2.16),
	}

	if directOrOne := combineRailLegs(first, second, origins, dests, t0, 80); len(directOrOne) != 0 {
		t.Fatalf("expected 0 direct/1-transfer routes, got %d", len(directOrOne))
	}

	got := combineRailLegs3(first, middle, second, origins, dests, t0, 80)
	if len(got) != 1 {
		t.Fatalf("expected 1 two-transfer itinerary, got %d: %+v", len(got), got)
	}
	it := got[0]
	if len(it.Legs) != 3 || it.Legs[1].Trip != "b_ok" {
		t.Fatalf("expected 3 legs via b_ok, got %+v", it.Legs)
	}
	j := railItinJSON(it, t0, 80)
	if j.Num("transfersCount") != 2 {
		t.Fatalf("expected transfersCount=2, got %v", j.Num("transfersCount"))
	}
	if legs, _ := j.Get("legs").([]any); len(legs) != 3 {
		t.Fatalf("expected 3 JSON legs, got %d", len(legs))
	}
}

// Reference quadratic implementations for equivalence verification.
func combineRailLegsRef(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64) []railItin {
	var out []railItin
	endOf := func(m map[string]railEnd, agency, stop string) (railEnd, bool) {
		e, ok := m[agency+"\x00"+stop]
		return e, ok
	}
	for _, l := range first {
		o, ok1 := endOf(origins, l.Agency, l.BoardStop)
		d, ok2 := endOf(dests, l.Agency, l.AlightStop)
		if !ok1 || !ok2 || l.BoardKey == l.AlightKey {
			continue
		}
		leave := l.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		out = append(out, railItin{Legs: []railLeg{l}, From: o, To: d, Leave: leave,
			Arrive: l.alightAt() + int64(walkSecsFor(d.WalkM, speed)), WalkM: o.WalkM + d.WalkM})
	}
	byKey := map[string][]railLeg{}
	for _, s := range second {
		if _, ok := endOf(dests, s.Agency, s.AlightStop); ok {
			byKey[s.BoardKey] = append(byKey[s.BoardKey], s)
		}
	}
	type spot struct {
		key      string
		lat, lon float64
	}
	var spots []spot
	for k, ls := range byKey {
		spots = append(spots, spot{k, ls[0].BoardLat, ls[0].BoardLon})
	}
	slices.SortFunc(spots, func(a, b spot) int { return cmp.Compare(a.key, b.key) })
	for _, f := range first {
		o, ok := endOf(origins, f.Agency, f.BoardStop)
		if !ok {
			continue
		}
		leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		best := -1
		var bestLeg railLeg
		var bestWalk float64
		var bestArrive int64
		for _, sp := range spots {
			walk := 0.0
			if sp.key != f.AlightKey {
				walk = distM(f.AlightLat, f.AlightLon, sp.lat, sp.lon)
				if walk > railChangeWalkMaxM {
					continue
				}
			}
			ready := f.alightAt() + railChangeSec + int64(walkSecsFor(walk, speed))
			for _, s := range byKey[sp.key] {
				if s.Trip == f.Trip || s.boardAt() < ready || s.BoardKey == f.BoardKey {
					continue
				}
				d, _ := endOf(dests, s.Agency, s.AlightStop)
				arrive := s.alightAt() + int64(walkSecsFor(d.WalkM, speed))
				if best < 0 || arrive < bestArrive || (arrive == bestArrive && walk < bestWalk) {
					best, bestLeg, bestWalk, bestArrive = 1, s, walk, arrive
				}
			}
		}
		if best < 0 {
			continue
		}
		d, _ := endOf(dests, bestLeg.Agency, bestLeg.AlightStop)
		out = append(out, railItin{Legs: []railLeg{f, bestLeg}, From: o, To: d, ChangeWalkM: bestWalk,
			Leave: leave, Arrive: bestArrive, WalkM: o.WalkM + d.WalkM + bestWalk})
	}
	for i := range out {
		out[i].WalkSecs = walkSecsFor(out[i].WalkM, speed)
	}
	return pickRailItins(out)
}

func combineRailLegs3Ref(first, middle, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64) []railItin {
	if len(first) == 0 || len(middle) == 0 || len(second) == 0 {
		return nil
	}
	endOf := func(m map[string]railEnd, agency, stop string) (railEnd, bool) {
		e, ok := m[agency+"\x00"+stop]
		return e, ok
	}
	secByKey := map[string][]railLeg{}
	for _, s := range second {
		if _, ok := endOf(dests, s.Agency, s.AlightStop); ok {
			secByKey[s.BoardKey] = append(secByKey[s.BoardKey], s)
		}
	}
	if len(secByKey) == 0 {
		return nil
	}
	type spot struct {
		key      string
		lat, lon float64
	}
	var secSpots []spot
	for k, ls := range secByKey {
		secSpots = append(secSpots, spot{k, ls[0].BoardLat, ls[0].BoardLon})
	}
	slices.SortFunc(secSpots, func(a, b spot) int { return cmp.Compare(a.key, b.key) })
	type tail struct {
		mid, sec railLeg
		walk2    float64
		dest     railEnd
		arrive   int64
	}
	tailsByKey := map[string][]tail{}
	for _, m := range middle {
		if m.BoardKey == m.AlightKey {
			continue
		}
		best := -1
		var bestSec railLeg
		var bestWalk2 float64
		var bestArrive int64
		for _, sp := range secSpots {
			walk2 := 0.0
			if sp.key != m.AlightKey {
				walk2 = distM(m.AlightLat, m.AlightLon, sp.lat, sp.lon)
				if walk2 > railChangeWalkMaxM {
					continue
				}
			}
			ready := m.alightAt() + railChangeSec + int64(walkSecsFor(walk2, speed))
			for _, s := range secByKey[sp.key] {
				if s.Trip == m.Trip || s.boardAt() < ready || s.BoardKey == m.BoardKey {
					continue
				}
				d, _ := endOf(dests, s.Agency, s.AlightStop)
				arrive := s.alightAt() + int64(walkSecsFor(d.WalkM, speed))
				if best < 0 || arrive < bestArrive || (arrive == bestArrive && walk2 < bestWalk2) {
					best, bestSec, bestWalk2, bestArrive = 1, s, walk2, arrive
				}
			}
		}
		if best >= 0 {
			d, _ := endOf(dests, bestSec.Agency, bestSec.AlightStop)
			tailsByKey[m.BoardKey] = append(tailsByKey[m.BoardKey], tail{
				mid: m, sec: bestSec, walk2: bestWalk2, dest: d, arrive: bestArrive,
			})
		}
	}
	if len(tailsByKey) == 0 {
		return nil
	}
	var midSpots []spot
	for k, ts := range tailsByKey {
		midSpots = append(midSpots, spot{k, ts[0].mid.BoardLat, ts[0].mid.BoardLon})
	}
	slices.SortFunc(midSpots, func(a, b spot) int { return cmp.Compare(a.key, b.key) })
	var out []railItin
	for _, f := range first {
		o, ok := endOf(origins, f.Agency, f.BoardStop)
		if !ok {
			continue
		}
		leave := f.boardAt() - int64(walkSecsFor(o.WalkM, speed)) - 60
		if leave < depart {
			continue
		}
		best := -1
		var bestTail tail
		var bestWalk1 float64
		var bestTotalWalk float64
		var bestArrive int64
		for _, sp := range midSpots {
			walk1 := 0.0
			if sp.key != f.AlightKey {
				walk1 = distM(f.AlightLat, f.AlightLon, sp.lat, sp.lon)
				if walk1 > railChangeWalkMaxM {
					continue
				}
			}
			ready := f.alightAt() + railChangeSec + int64(walkSecsFor(walk1, speed))
			for _, tl := range tailsByKey[sp.key] {
				if tl.mid.Trip == f.Trip || tl.sec.Trip == f.Trip || tl.mid.boardAt() < ready || tl.mid.BoardKey == f.BoardKey {
					continue
				}
				totalWalk := walk1 + tl.walk2
				if best < 0 || tl.arrive < bestArrive || (tl.arrive == bestArrive && totalWalk < bestTotalWalk) {
					best, bestTail, bestWalk1, bestTotalWalk, bestArrive = 1, tl, walk1, totalWalk, tl.arrive
				}
			}
		}
		if best < 0 {
			continue
		}
		out = append(out, railItin{
			Legs:        []railLeg{f, bestTail.mid, bestTail.sec},
			From:        o,
			To:          bestTail.dest,
			ChangeWalkM: bestTotalWalk,
			ChangeWalks: []float64{bestWalk1, bestTail.walk2},
			Leave:       leave,
			Arrive:      bestArrive,
			WalkM:       o.WalkM + bestTail.dest.WalkM + bestTotalWalk,
		})
	}
	for i := range out {
		out[i].WalkSecs = walkSecsFor(out[i].WalkM, speed)
	}
	return pickRailItins(out)
}

func makeSyntheticRailData(seed int64, nFirst, nMiddle, nSecond, nHubs int) (first, middle, second []railLeg, origins, dests map[string]railEnd, depart int64) {
	rng := rand.New(rand.NewSource(seed))
	depart = 1_800_000_000
	origins = map[string]railEnd{
		"renfe\x00ORG1": {Agency: "renfe", StopID: "ORG1", Name: "Origin 1", Lat: 41.53, Lon: 2.44, WalkM: 120},
		"fgc\x00ORG2":   {Agency: "fgc", StopID: "ORG2", Name: "Origin 2", Lat: 41.531, Lon: 2.441, WalkM: 80},
	}
	dests = map[string]railEnd{
		"renfe\x00DST1": {Agency: "renfe", StopID: "DST1", Name: "Dest 1", Lat: 41.35, Lon: 2.05, WalkM: 150},
		"fgc\x00DST2":   {Agency: "fgc", StopID: "DST2", Name: "Dest 2", Lat: 41.351, Lon: 2.051, WalkM: 60},
	}
	type hub struct {
		agency, stop, key string
		lat, lon          float64
	}
	hubs := make([]hub, 0, nHubs)
	for i := 0; i < nHubs; i++ {
		ag := "renfe"
		if i%2 == 1 {
			ag = "fgc"
		}
		// Group pairs of hubs within ~120 m of each other so cross-operator walks trigger,
		// while spacing groups > 2 km apart.
		grp := i / 2
		lat := 41.38 + float64(grp)*0.025 + float64(i%2)*0.0008
		lon := 2.15 + float64(grp%5)*0.025 + float64(i%2)*0.0006
		st := fmt.Sprintf("H%02d", i)
		hubs = append(hubs, hub{agency: ag, stop: st, key: ag + ":" + st, lat: lat, lon: lon})
	}

	first = make([]railLeg, 0, nFirst)
	for i := 0; i < nFirst; i++ {
		h := hubs[rng.Intn(len(hubs))]
		oKey, oAg, oSt, oLat, oLon := "renfe:ORG1", "renfe", "ORG1", 41.53, 2.44
		if i%3 == 0 {
			oKey, oAg, oSt, oLat, oLon = "fgc:ORG2", "fgc", "ORG2", 41.531, 2.441
		}
		board := depart + int64(rng.Intn(7200))
		dur := int64(600 + rng.Intn(2400))
		delay := int64(rng.Intn(300))
		first = append(first, railLeg{
			Agency: oAg, Trip: fmt.Sprintf("F%04d", i), Line: "R1",
			BoardStop: oSt, BoardKey: oKey, BoardLat: oLat, BoardLon: oLon,
			AlightStop: h.stop, AlightKey: h.key, AlightLat: h.lat, AlightLon: h.lon,
			Board: board, Alight: board + dur, Delay: delay, Stops: 4,
		})
	}
	middle = make([]railLeg, 0, nMiddle)
	for i := 0; i < nMiddle; i++ {
		h1 := hubs[rng.Intn(len(hubs))]
		h2 := hubs[rng.Intn(len(hubs))]
		board := depart + int64(900+rng.Intn(9000))
		// Mix fast express and slow local runs so later departures can overtake earlier ones.
		dur := int64(300 + rng.Intn(2700))
		middle = append(middle, railLeg{
			Agency: h1.agency, Trip: fmt.Sprintf("M%04d", i), Line: "B1",
			BoardStop: h1.stop, BoardKey: h1.key, BoardLat: h1.lat, BoardLon: h1.lon,
			AlightStop: h2.stop, AlightKey: h2.key, AlightLat: h2.lat, AlightLon: h2.lon,
			Board: board, Alight: board + dur, Delay: int64(rng.Intn(180)), Stops: 3,
		})
	}
	second = make([]railLeg, 0, nSecond)
	for i := 0; i < nSecond; i++ {
		h := hubs[rng.Intn(len(hubs))]
		dAg, dSt, dKey, dLat, dLon := "renfe", "DST1", "renfe:DST1", 41.35, 2.05
		if i%2 == 1 {
			dAg, dSt, dKey, dLat, dLon = "fgc", "DST2", "fgc:DST2", 41.351, 2.051
		}
		board := depart + int64(1200+rng.Intn(14400))
		// Wide duration spread so express trains frequently overtake local trains.
		dur := int64(400 + rng.Intn(3200))
		second = append(second, railLeg{
			Agency: dAg, Trip: fmt.Sprintf("S%04d", i), Line: "R4",
			BoardStop: h.stop, BoardKey: h.key, BoardLat: h.lat, BoardLon: h.lon,
			AlightStop: dSt, AlightKey: dKey, AlightLat: dLat, AlightLon: dLon,
			Board: board, Alight: board + dur, Delay: int64(rng.Intn(240)), Stops: 5,
		})
	}
	return first, middle, second, origins, dests, depart
}

func TestCombineRailLegs_Equivalence(t *testing.T) {
	for _, seed := range []int64{1, 7, 42, 99} {
		first, middle, second, origins, dests, depart := makeSyntheticRailData(seed, 160, 140, 320, 24)

		got1 := combineRailLegs(first, second, origins, dests, depart, 80)
		want1 := combineRailLegsRef(first, second, origins, dests, depart, 80)
		if !reflect.DeepEqual(got1, want1) {
			t.Fatalf("seed %d combineRailLegs mismatch:\ngot:  %+v\nwant: %+v", seed, got1, want1)
		}

		got3 := combineRailLegs3(first, middle, second, origins, dests, depart, 80)
		want3 := combineRailLegs3Ref(first, middle, second, origins, dests, depart, 80)
		if !reflect.DeepEqual(got3, want3) {
			t.Fatalf("seed %d combineRailLegs3 mismatch:\ngot:  %+v\nwant: %+v", seed, got3, want3)
		}
	}
}

func TestCombineRailLegs_ExpressOvertakingLocal(t *testing.T) {
	const t0 = int64(1_800_000_000)
	origins := map[string]railEnd{"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró"}}
	dests := map[string]railEnd{"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa"}}
	first := []railLeg{
		{Agency: "renfe", Trip: "f1", Line: "R1", BoardStop: "MAT", BoardKey: "renfe:MAT",
			AlightStop: "SAN", AlightKey: "renfe:SAN", Board: t0 + 600, Alight: t0 + 2000},
	}
	second := []railLeg{
		// Local leaves earlier (t0+2300) but arrives later (t0+6000)
		{Agency: "renfe", Trip: "local", Line: "R4", BoardStop: "SAN", BoardKey: "renfe:SAN",
			AlightStop: "TER", AlightKey: "renfe:TER", Board: t0 + 2300, Alight: t0 + 6000},
		// Express leaves later (t0+2600) and arrives earlier (t0+4500)
		{Agency: "renfe", Trip: "express", Line: "R4E", BoardStop: "SAN", BoardKey: "renfe:SAN",
			AlightStop: "TER", AlightKey: "renfe:TER", Board: t0 + 2600, Alight: t0 + 4500},
	}
	got := combineRailLegs(first, second, origins, dests, t0, 80)
	if len(got) != 1 || got[0].Legs[1].Trip != "express" {
		t.Fatalf("expected express to beat earlier local, got %+v", got)
	}
}

func BenchmarkCombineRailLegs(b *testing.B) {
	first, _, second, origins, dests, depart := makeSyntheticRailData(42, 600, 0, 2000, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs(first, second, origins, dests, depart, 80)
	}
}

func BenchmarkCombineRailLegsRef(b *testing.B) {
	first, _, second, origins, dests, depart := makeSyntheticRailData(42, 600, 0, 2000, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegsRef(first, second, origins, dests, depart, 80)
	}
}

func BenchmarkCombineRailLegs3(b *testing.B) {
	first, middle, second, origins, dests, depart := makeSyntheticRailData(42, 400, 500, 1500, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs3(first, middle, second, origins, dests, depart, 80)
	}
}

func BenchmarkCombineRailLegs3Ref(b *testing.B) {
	first, middle, second, origins, dests, depart := makeSyntheticRailData(42, 400, 500, 1500, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs3Ref(first, middle, second, origins, dests, depart, 80)
	}
}
