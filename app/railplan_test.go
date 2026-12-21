package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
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
	got := combineRailLegs(first, second, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest")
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
	if r := combineRailLegs(first, second, origins, dests, t0+3000, 80, railDefaultMaxWalkM, "fastest"); len(r) != 0 {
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

	if directOrOne := combineRailLegs(first, second, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); len(directOrOne) != 0 {
		t.Fatalf("expected 0 direct/1-transfer routes, got %d", len(directOrOne))
	}

	got := combineRailLegs3(first, middle, second, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest")
	if len(got) != 1 {
		t.Fatalf("expected 1 two-transfer itinerary, got %d: %+v", len(got), got)
	}
	it := got[0]
	if len(it.Legs) != 3 || it.Legs[1].Trip != "b_ok" {
		t.Fatalf("expected 3 legs via b_ok, got %+v", it.Legs)
	}
	j := railItinJSON(it, t0, t0, 80)
	if j.Num("transfersCount") != 2 {
		t.Fatalf("expected transfersCount=2, got %v", j.Num("transfersCount"))
	}
	if legs, _ := j.Get("legs").([]any); len(legs) != 3 {
		t.Fatalf("expected 3 JSON legs, got %d", len(legs))
	}
}

// Reference quadratic implementations for equivalence verification.
func combineRailLegsRef(first, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64, preference string) []railItin {
	leastWalking := preference == "least_walking"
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
	sort.Slice(spots, func(i, j int) bool { return spots[i].key < spots[j].key })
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
		var bestTotalWalk float64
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
				if leastWalking {
					candWalk := walk + d.WalkM
					if best < 0 || candWalk < bestTotalWalk || (candWalk == bestTotalWalk && (arrive < bestArrive || (arrive == bestArrive && walk < bestWalk))) {
						best, bestLeg, bestWalk, bestTotalWalk, bestArrive = 1, s, walk, candWalk, arrive
					}
				} else if best < 0 || arrive < bestArrive || (arrive == bestArrive && walk < bestWalk) {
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
	return pickRailItins(out, preference)
}

func combineRailLegs3Ref(first, middle, second []railLeg, origins, dests map[string]railEnd, depart int64, speed float64, preference string) []railItin {
	if len(first) == 0 || len(middle) == 0 || len(second) == 0 {
		return nil
	}
	leastWalking := preference == "least_walking"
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
	sort.Slice(secSpots, func(i, j int) bool { return secSpots[i].key < secSpots[j].key })
	type tail struct {
		mid, sec railLeg
		walk2    float64
		tailWalk float64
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
		var bestTailWalk float64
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
				if leastWalking {
					candWalk := walk2 + d.WalkM
					if best < 0 || candWalk < bestTailWalk || (candWalk == bestTailWalk && (arrive < bestArrive || (arrive == bestArrive && walk2 < bestWalk2))) {
						best, bestSec, bestWalk2, bestTailWalk, bestArrive = 1, s, walk2, candWalk, arrive
					}
				} else if best < 0 || arrive < bestArrive || (arrive == bestArrive && walk2 < bestWalk2) {
					best, bestSec, bestWalk2, bestArrive = 1, s, walk2, arrive
				}
			}
		}
		if best >= 0 {
			d, _ := endOf(dests, bestSec.Agency, bestSec.AlightStop)
			tailsByKey[m.BoardKey] = append(tailsByKey[m.BoardKey], tail{
				mid: m, sec: bestSec, walk2: bestWalk2, tailWalk: bestTailWalk, dest: d, arrive: bestArrive,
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
	sort.Slice(midSpots, func(i, j int) bool { return midSpots[i].key < midSpots[j].key })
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
		var bestJourneyWalk float64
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
				if leastWalking {
					candWalk := walk1 + tl.tailWalk
					if best < 0 || candWalk < bestJourneyWalk || (candWalk == bestJourneyWalk && (tl.arrive < bestArrive || (tl.arrive == bestArrive && walk1 < bestWalk1))) {
						best, bestTail, bestWalk1, bestTotalWalk, bestJourneyWalk, bestArrive = 1, tl, walk1, totalWalk, candWalk, tl.arrive
					}
				} else if best < 0 || tl.arrive < bestArrive || (tl.arrive == bestArrive && totalWalk < bestTotalWalk) {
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
	return pickRailItins(out, preference)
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
	for _, pref := range []string{"fastest", "least_walking"} {
		for _, seed := range []int64{1, 7, 42, 99} {
			first, middle, second, origins, dests, depart := makeSyntheticRailData(seed, 160, 140, 320, 24)

			got1 := combineRailLegs(first, second, origins, dests, depart, 80, railDefaultMaxWalkM, pref)
			want1 := combineRailLegsRef(first, second, origins, dests, depart, 80, pref)
			if !reflect.DeepEqual(got1, want1) {
				t.Fatalf("pref %s seed %d combineRailLegs mismatch:\ngot:  %+v\nwant: %+v", pref, seed, got1, want1)
			}

			got3 := combineRailLegs3(first, middle, second, origins, dests, depart, 80, railDefaultMaxWalkM, pref)
			want3 := combineRailLegs3Ref(first, middle, second, origins, dests, depart, 80, pref)
			if !reflect.DeepEqual(got3, want3) {
				t.Fatalf("pref %s seed %d combineRailLegs3 mismatch:\ngot:  %+v\nwant: %+v", pref, seed, got3, want3)
			}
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
	got := combineRailLegs(first, second, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest")
	if len(got) != 1 || got[0].Legs[1].Trip != "express" {
		t.Fatalf("expected express to beat earlier local, got %+v", got)
	}
}

func BenchmarkCombineRailLegs(b *testing.B) {
	first, _, second, origins, dests, depart := makeSyntheticRailData(42, 600, 0, 2000, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs(first, second, origins, dests, depart, 80, railDefaultMaxWalkM, "fastest")
	}
}

func BenchmarkCombineRailLegsRef(b *testing.B) {
	first, _, second, origins, dests, depart := makeSyntheticRailData(42, 600, 0, 2000, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegsRef(first, second, origins, dests, depart, 80, "fastest")
	}
}

func BenchmarkCombineRailLegs3(b *testing.B) {
	first, middle, second, origins, dests, depart := makeSyntheticRailData(42, 400, 500, 1500, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs3(first, middle, second, origins, dests, depart, 80, railDefaultMaxWalkM, "fastest")
	}
}

func BenchmarkCombineRailLegs3Ref(b *testing.B) {
	first, middle, second, origins, dests, depart := makeSyntheticRailData(42, 400, 500, 1500, 50)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = combineRailLegs3Ref(first, middle, second, origins, dests, depart, 80, "fastest")
	}
}

func TestCombineRailLegs_GuardsAndBoundaries(t *testing.T) {
	const t0 = int64(1_800_000_000)
	const speed = 80.0

	t.Run("origin_station_backtrack_guard", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.5300, Lon: 2.4400},
		}
		dests := map[string]railEnd{
			"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa", Lat: 41.5600, Lon: 2.0200},
		}
		// Alight at NEAR (~110 m from MAT, well within railChangeWalkMaxM=400 m).
		first := []railLeg{{
			Agency: "renfe", Trip: "f1", Line: "R1",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.5300, BoardLon: 2.4400,
			AlightStop: "NEAR", AlightKey: "renfe:NEAR", AlightName: "Near", AlightLat: 41.5310, AlightLon: 2.4400,
			Board: t0 + 600, Alight: t0 + 900, Stops: 1,
		}}
		// Second leg boards back at origin station renfe:MAT (g.key == f.BoardKey).
		second := []railLeg{{
			Agency: "renfe", Trip: "s1", Line: "R4",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.5300, BoardLon: 2.4400,
			AlightStop: "TER", AlightKey: "renfe:TER", AlightName: "Terrassa", AlightLat: 41.5600, AlightLon: 2.0200,
			Board: t0 + 1800, Alight: t0 + 3600, Stops: 5,
		}}
		if got := combineRailLegs(first, second, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest"); len(got) != 0 {
			t.Fatalf("expected origin-station backtrack transfer to be rejected, got %+v", got)
		}
	})

	t.Run("same_trip_transfer_guard", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44},
		}
		dests := map[string]railEnd{
			"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa", Lat: 41.56, Lon: 2.02},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "same-trip", Line: "R1",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.53, BoardLon: 2.44,
			AlightStop: "SAN", AlightKey: "renfe:SAN", AlightName: "Sants", AlightLat: 41.379, AlightLon: 2.140,
			Board: t0 + 600, Alight: t0 + 2000, Stops: 4,
		}}
		sameTripSecond := []railLeg{{
			Agency: "renfe", Trip: "same-trip", Line: "R1",
			BoardStop: "SAN", BoardKey: "renfe:SAN", BoardName: "Sants", BoardLat: 41.379, BoardLon: 2.140,
			AlightStop: "TER", AlightKey: "renfe:TER", AlightName: "Terrassa", AlightLat: 41.56, AlightLon: 2.02,
			Board: t0 + 2400, Alight: t0 + 4200, Stops: 6,
		}}
		if got := combineRailLegs(first, sameTripSecond, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest"); len(got) != 0 {
			t.Fatalf("expected same-trip transfer to be rejected, got %+v", got)
		}

		// Control: a different trip at the exact same time and station succeeds.
		otherTripSecond := []railLeg{sameTripSecond[0]}
		otherTripSecond[0].Trip = "other-trip"
		got := combineRailLegs(first, otherTripSecond, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest")
		if len(got) != 1 || len(got[0].Legs) != 2 || got[0].Legs[1].Trip != "other-trip" {
			t.Fatalf("expected different-trip transfer to succeed, got %+v", got)
		}
	})

	t.Run("exact_change_sec_and_walk_boundaries", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44},
		}
		dests := map[string]railEnd{
			"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa", Lat: 41.56, Lon: 2.02},
			"fgc\x00TRN":   {Agency: "fgc", StopID: "TRN", Name: "Terrassa Rambla", Lat: 41.562, Lon: 2.012},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "r1", Line: "R1",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.53, BoardLon: 2.44,
			AlightStop: "PCR", AlightKey: "renfe:PCR", AlightName: "Pl. Catalunya", AlightLat: 41.3858, AlightLon: 2.1700,
			Board: t0 + 600, Alight: t0 + 2100, Stops: 5,
		}}

		// Same-station transfer: exact 180s boundary (walk = 0).
		sameStation := func(boardAt int64) []railLeg {
			return []railLeg{{
				Agency: "renfe", Trip: "r4", Line: "R4",
				BoardStop: "PCR", BoardKey: "renfe:PCR", BoardName: "Pl. Catalunya", BoardLat: 41.3858, BoardLon: 2.1700,
				AlightStop: "TER", AlightKey: "renfe:TER", AlightName: "Terrassa", AlightLat: 41.56, AlightLon: 2.02,
				Board: boardAt, Alight: boardAt + 1800, Stops: 6,
			}}
		}
		if got := combineRailLegs(first, sameStation(t0+2100+railChangeSec-1), origins, dests, t0, speed, railDefaultMaxWalkM, "fastest"); len(got) != 0 {
			t.Fatalf("expected 179s same-station change to be rejected, got %+v", got)
		}
		if got := combineRailLegs(first, sameStation(t0+2100+railChangeSec), origins, dests, t0, speed, railDefaultMaxWalkM, "fastest"); len(got) != 1 {
			t.Fatalf("expected exact 180s same-station change to be accepted, got %+v", got)
		}

		// Cross-station walk transfer: exact 180s + walkSecs boundary.
		fgcLat, fgcLon := 41.3867, 2.1700 // ~100 m north of renfe:PCR
		walkM := distM(41.3858, 2.1700, fgcLat, fgcLon)
		walkSecs := int64(walkSecsFor(walkM, speed))
		if walkM <= 0 || walkM > railChangeWalkMaxM || walkSecs <= 0 {
			t.Fatalf("unexpected test walk geometry: walkM=%.1f walkSecs=%d", walkM, walkSecs)
		}
		crossStation := func(boardAt int64) []railLeg {
			return []railLeg{{
				Agency: "fgc", Trip: "s1", Line: "S1",
				BoardStop: "PC", BoardKey: "fgc:PC", BoardName: "Pl. Catalunya FGC", BoardLat: fgcLat, BoardLon: fgcLon,
				AlightStop: "TRN", AlightKey: "fgc:TRN", AlightName: "Terrassa Rambla", AlightLat: 41.562, AlightLon: 2.012,
				Board: boardAt, Alight: boardAt + 1800, Stops: 8,
			}}
		}
		ready := t0 + 2100 + railChangeSec + walkSecs
		if got := combineRailLegs(first, crossStation(ready-1), origins, dests, t0, speed, railDefaultMaxWalkM, "fastest"); len(got) != 0 {
			t.Fatalf("expected 1s-too-short cross-station walk change (ready-1) to be rejected, got %+v", got)
		}
		got := combineRailLegs(first, crossStation(ready), origins, dests, t0, speed, railDefaultMaxWalkM, "fastest")
		if len(got) != 1 || got[0].Legs[1].Trip != "s1" {
			t.Fatalf("expected exact 180s+walkSecs cross-station change to be accepted, got %+v", got)
		}
	})
}

func TestApplyLiveRailDelays(t *testing.T) {
	const baseNow = int64(1_800_000_000)
	const baseBoard = int64(1_800_000_600)
	const baseAlight = int64(1_800_002_400)

	makeLegAt := func(agency, trip string, board, alight int64) railLeg {
		return railLeg{
			Agency: agency, Trip: trip, Line: "R1",
			BoardStop: "A", BoardKey: agency + ":A", AlightStop: "B", AlightKey: agency + ":B",
			Board: board, Alight: alight, Stops: 3,
		}
	}
	makeLeg := func(agency, trip string) railLeg {
		return makeLegAt(agency, trip, baseBoard, baseAlight)
	}

	t.Run("nil_pollers_returns_unchanged", func(t *testing.T) {
		prev := rtLivePollers.Swap(nil)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		in := []railLeg{makeLeg("fgc", "t1")}
		got := applyLiveRailDelays(in, baseNow)
		if len(got) != 1 || got[0].Live || got[0].Delay != 0 || got[0].boardAt() != baseBoard || got[0].alightAt() != baseAlight {
			t.Fatalf("expected unchanged leg when pollers nil, got %+v", got)
		}
	})

	t.Run("canceled_valid_oob_and_non_running", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(baseNow),
			FetchedAt:      time.Unix(baseNow, 0),
			TripsFetchedAt: time.Unix(baseNow, 0),
			Vehicles: []rtVehicle{
				{TripID: "t_delayed"},
				{TripID: "t_early_min"},
				{TripID: "t_late_max"},
				{TripID: "t_oob_low"},
				{TripID: "t_oob_high"},
			},
			Canceled: map[string]bool{
				"t_canceled": true,
			},
			TripDelays: map[string]int32{
				"t_delayed":     300,
				"t_early_min":   int32(railMinDelaySec),
				"t_late_max":    int32(railMaxDelaySec),
				"t_oob_low":     int32(railMinDelaySec - 1),
				"t_oob_high":    int32(railMaxDelaySec + 1),
				"t_not_running": 420,
			},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		legs := []railLeg{
			makeLeg("fgc", "t_canceled"),
			makeLeg("fgc", "t_delayed"),
			makeLeg("fgc", "t_early_min"),
			makeLeg("fgc", "t_late_max"),
			makeLeg("fgc", "t_oob_low"),
			makeLeg("fgc", "t_oob_high"),
			makeLeg("fgc", "t_not_running"),
			makeLeg("renfe_rodalies", "t_other_agency"),
		}
		got := applyLiveRailDelays(legs, baseNow)
		if len(got) != 7 {
			t.Fatalf("expected 7 legs after dropping canceled trip, got %d: %+v", len(got), got)
		}
		byTrip := map[string]railLeg{}
		for _, l := range got {
			byTrip[l.Trip] = l
		}
		if _, exists := byTrip["t_canceled"]; exists {
			t.Fatal("canceled trip should have been removed")
		}

		// Valid running delays inside [railMinDelaySec, railMaxDelaySec].
		for _, tc := range []struct {
			trip  string
			delay int64
		}{
			{"t_delayed", 300},
			{"t_early_min", railMinDelaySec},
			{"t_late_max", railMaxDelaySec},
		} {
			l, ok := byTrip[tc.trip]
			if !ok {
				t.Fatalf("missing trip %s", tc.trip)
			}
			if !l.Live || l.Delay != tc.delay || l.boardAt() != baseBoard+tc.delay || l.alightAt() != baseAlight+tc.delay {
				t.Errorf("%s: got Live=%v Delay=%d boardAt=%d alightAt=%d, want Live=true Delay=%d",
					tc.trip, l.Live, l.Delay, l.boardAt(), l.alightAt(), tc.delay)
			}
		}

		// Out-of-bounds delays, non-running trips, and other agencies stay timetable-only.
		for _, trip := range []string{"t_oob_low", "t_oob_high", "t_not_running", "t_other_agency"} {
			l, ok := byTrip[trip]
			if !ok {
				t.Fatalf("missing trip %s", trip)
			}
			if l.Live || l.Delay != 0 || l.boardAt() != baseBoard || l.alightAt() != baseAlight {
				t.Errorf("%s: expected timetable-only leg, got Live=%v Delay=%d boardAt=%d alightAt=%d",
					trip, l.Live, l.Delay, l.boardAt(), l.alightAt())
			}
		}
	})

	t.Run("amb_trip_vehicles_matched_and_non_running_preserved", func(t *testing.T) {
		pAMB := &rtPoller{src: rtSource{AgencyID: ambAgencyID, Mode: "bus"}}
		pAMB.snap.Store(&rtSnapshot{
			AgencyID:       ambAgencyID,
			FetchedAt:      time.Unix(baseNow, 0),
			TripsFetchedAt: time.Unix(baseNow, 0),
			TripVehicles: map[string]string{
				"amb_running": "4102",
				"":            "ignored_empty_trip",
			},
			TripDelays: map[string]int32{
				"amb_running":     240,
				"amb_not_running": 360,
			},
		})
		pFGC := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		pFGC.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(baseNow),
			FetchedAt:      time.Unix(baseNow, 0),
			TripsFetchedAt: time.Unix(baseNow, 0),
			Vehicles:       []rtVehicle{{TripID: "fgc_running"}},
			TripDelays: map[string]int32{
				"fgc_running":     180,
				"fgc_not_running": 300,
			},
		})
		pollers := []*rtPoller{pAMB, pFGC}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		legs := []railLeg{
			makeLeg(ambAgencyID, "amb_running"),
			makeLeg(ambAgencyID, "amb_not_running"),
			makeLeg("fgc", "fgc_running"),
			makeLeg("fgc", "fgc_not_running"),
		}
		got := applyLiveRailDelays(legs, baseNow)
		if len(got) != 4 {
			t.Fatalf("expected 4 legs, got %d", len(got))
		}
		byTrip := map[string]railLeg{}
		for _, l := range got {
			byTrip[l.Trip] = l
		}
		if l := byTrip["amb_running"]; !l.Live || l.Delay != 240 || l.boardAt() != baseBoard+240 || l.alightAt() != baseAlight+240 {
			t.Errorf("amb_running: got Live=%v Delay=%d boardAt=%d alightAt=%d, want Live=true Delay=240", l.Live, l.Delay, l.boardAt(), l.alightAt())
		}
		if l := byTrip["amb_not_running"]; l.Live || l.Delay != 0 {
			t.Errorf("amb_not_running: expected timetable-only, got Live=%v Delay=%d", l.Live, l.Delay)
		}
		if l := byTrip["fgc_running"]; !l.Live || l.Delay != 180 {
			t.Errorf("fgc_running: expected Live=true Delay=180, got Live=%v Delay=%d", l.Live, l.Delay)
		}
		if l := byTrip["fgc_not_running"]; l.Live || l.Delay != 0 {
			t.Errorf("fgc_not_running: expected timetable-only, got Live=%v Delay=%d", l.Live, l.Delay)
		}
	})

	t.Run("per_leg_live_window_gates_cancellations_and_delays", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(baseNow),
			FetchedAt:      time.Unix(baseNow, 0),
			TripsFetchedAt: time.Unix(baseNow, 0),
			Vehicles:       []rtVehicle{{TripID: "t_delayed"}},
			Canceled:       map[string]bool{"t_canceled": true},
			TripDelays: map[string]int32{
				"t_delayed": 300,
			},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		minIn := baseNow - railMaxDelaySec
		maxIn := baseNow + railPlanLiveWindow
		minOut := minIn - 1
		maxOut := maxIn + 1
		overnight := baseNow + 6*3600 + 1800 // 23:30 -> 06:00 next day
		tomorrow := baseNow + 24*3600

		legs := []railLeg{
			// Inside live window: canceled should drop, delayed should shift.
			makeLegAt("fgc", "t_canceled", minIn, minIn+1800),
			makeLegAt("fgc", "t_canceled", maxIn, maxIn+1800),
			makeLegAt("fgc", "t_delayed", minIn, minIn+1800),
			makeLegAt("fgc", "t_delayed", maxIn, maxIn+1800),
			// Outside live window: neither canceled nor delayed.
			makeLegAt("fgc", "t_canceled", minOut, minOut+1800),
			makeLegAt("fgc", "t_canceled", maxOut, maxOut+1800),
			makeLegAt("fgc", "t_canceled", overnight, overnight+1800),
			makeLegAt("fgc", "t_canceled", tomorrow, tomorrow+1800),
			makeLegAt("fgc", "t_delayed", minOut, minOut+1800),
			makeLegAt("fgc", "t_delayed", maxOut, maxOut+1800),
			makeLegAt("fgc", "t_delayed", overnight, overnight+1800),
			makeLegAt("fgc", "t_delayed", tomorrow, tomorrow+1800),
		}
		got := applyLiveRailDelays(legs, baseNow)
		if len(got) != 10 {
			t.Fatalf("expected 10 legs (2 in-window canceled dropped), got %d", len(got))
		}
		for _, l := range got {
			inWin := l.Board >= minIn && l.Board <= maxIn
			if l.Trip == "t_canceled" {
				if inWin {
					t.Errorf("in-window canceled leg at board=%d should have been dropped", l.Board)
				}
				if l.Live || l.Delay != 0 {
					t.Errorf("out-of-window canceled leg at board=%d should stay timetable, got Live=%v Delay=%d", l.Board, l.Live, l.Delay)
				}
			} else if l.Trip == "t_delayed" {
				if inWin {
					if !l.Live || l.Delay != 300 {
						t.Errorf("in-window delayed leg at board=%d: got Live=%v Delay=%d, want Live=true Delay=300", l.Board, l.Live, l.Delay)
					}
				} else {
					if l.Live || l.Delay != 0 {
						t.Errorf("out-of-window delayed leg at board=%d: got Live=%v Delay=%d, want timetable-only", l.Board, l.Live, l.Delay)
					}
				}
			}
		}
	})
}

func TestRailItinJSONIsFutureSchedule(t *testing.T) {
	const now = int64(1_800_000_000)
	makeItin := func(depart int64, live bool) railItin {
		leg := railLeg{
			Agency: "fgc", Trip: "t1", Line: "L1", Dir: 0,
			BoardStop: "A", BoardName: "Alpha", BoardKey: "fgc:A", BoardLat: 41.385, BoardLon: 2.170,
			AlightStop: "B", AlightName: "Beta", AlightKey: "fgc:B", AlightLat: 41.399, AlightLon: 2.170,
			Board: depart + 600, Alight: depart + 1800, Stops: 3, Live: live,
		}
		return railItin{
			Legs:   []railLeg{leg},
			From:   railEnd{Agency: "fgc", StopID: "A", Name: "Alpha", Lat: 41.385, Lon: 2.170},
			To:     railEnd{Agency: "fgc", StopID: "B", Name: "Beta", Lat: 41.399, Lon: 2.170},
			Leave:  leg.boardAt() - 60,
			Arrive: leg.alightAt(),
		}
	}

	cases := []struct {
		name       string
		depart     int64
		live       bool
		wantFuture bool
		wantRT     bool
		wantSource string
	}{
		{"now_live", now, true, false, true, "live"},
		{"within_live_window_plus_1199s", now + 1199, false, false, false, "timetable"},
		{"within_live_window_minus_1199s", now - 1199, false, false, false, "timetable"},
		{"at_boundary_plus_1200s", now + 1200, false, true, false, "timetable"},
		{"at_boundary_minus_1200s", now - 1200, false, true, false, "timetable"},
		{"future_date_tomorrow", now + 24*3600, false, true, false, "timetable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := railItinJSON(makeItin(tc.depart, tc.live), tc.depart, now, 80)
			if got, _ := out.Get("isFutureSchedule").(bool); got != tc.wantFuture {
				t.Errorf("isFutureSchedule = %v, want %v", got, tc.wantFuture)
			}
			if got, _ := out.Get("isRealTime").(bool); got != tc.wantRT {
				t.Errorf("isRealTime = %v, want %v", got, tc.wantRT)
			}
			if got := out.Str("timingSource"); got != tc.wantSource {
				t.Errorf("timingSource = %q, want %q", got, tc.wantSource)
			}
		})
	}
}

func importRailPlanTestTimetable(t *testing.T, dir, agency string, files map[string]string) (*rtTimetable, string) {
	t.Helper()
	zipPath := filepath.Join(dir, agency+".zip")
	dbPath := filepath.Join(dir, agency+".db")
	writeTestZip(t, zipPath, files)
	if code := runGtfsImport([]string{agency, zipPath, dbPath}); code != 0 {
		t.Fatalf("runGtfsImport(%s) exit %d", agency, code)
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable(%s): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = tt.db.Close() })
	return tt, dbPath
}

func TestRailLegsQuery(t *testing.T) {
	ctx := context.Background()

	t.Run("empty_stops_returns_nil", func(t *testing.T) {
		var tt rtTimetable
		got, err := tt.railLegsQuery(ctx, "fgc", nil, true, 1_800_000_000, 1_800_003_600)
		if err != nil || got != nil {
			t.Fatalf("expected nil, nil for empty stops, got %+v, %v", got, err)
		}
	})

	t.Run("cross_midnight_day_expansion", func(t *testing.T) {
		t.Parallel()
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Origin - Dest,1,7C7CBF,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,ALL,t_after24,Dest,0\n" +
				"RL1,ALL,t_nextday,Dest,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Origin,41.4000,2.1200,0,\n" +
				"STA_B,Dest,41.3800,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_after24,24:30:00,24:30:00,STA_A,1\n" +
				"t_after24,24:45:00,24:45:00,STA_B,2\n" +
				"t_nextday,00:50:00,00:50:00,STA_A,1\n" +
				"t_nextday,01:05:00,01:05:00,STA_B,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "fgc", feed)

		// Window crosses midnight in Europe/Madrid: 2026-05-12 22:30 -> 2026-05-13 02:00 CEST.
		from := time.Date(2026, 5, 12, 22, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 5, 13, 2, 0, 0, 0, madrid).Unix()

		legs, err := tt.railLegsQuery(ctx, "fgc", []string{"STA_A"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery leaving: %v", err)
		}
		wantAfter24 := time.Date(2026, 5, 13, 0, 30, 0, 0, madrid).Unix()
		wantNextDay := time.Date(2026, 5, 13, 0, 50, 0, 0, madrid).Unix()
		found := map[string]int64{}
		for _, l := range legs {
			found[l.Trip] = l.Board
		}
		if found["t_after24"] != wantAfter24 {
			t.Errorf("t_after24 board=%d, want %d (legs=%+v)", found["t_after24"], wantAfter24, legs)
		}
		if found["t_nextday"] != wantNextDay {
			t.Errorf("t_nextday board=%d, want %d (legs=%+v)", found["t_nextday"], wantNextDay, legs)
		}

		// Also verify arriving query (leaving=false) across midnight.
		arrLegs, err := tt.railLegsQuery(ctx, "fgc", []string{"STA_B"}, false, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery arriving: %v", err)
		}
		if len(arrLegs) != 2 {
			t.Fatalf("expected 2 arriving cross-midnight legs, got %d: %+v", len(arrLegs), arrLegs)
		}
	})

	t.Run("expired_calendar_fallback", func(t *testing.T) {
		t.Parallel()
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Origin - Dest,1,7C7CBF,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,WDAY,t_tue,Dest,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Origin,41.4000,2.1200,0,\n" +
				"STA_B,Dest,41.3800,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_tue,09:00:00,09:00:00,STA_A,1\n" +
				"t_tue,09:20:00,09:20:00,STA_B,2\n",
			// Expired calendar: ended in 2025, active Monday-Friday only.
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"WDAY,1,1,1,1,1,0,0,20250101,20251231\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "fgc", feed)

		// Tuesday 2026-05-12 is outside 2025 calendar bounds -> runPass(true) fallback returns t_tue.
		tueFrom := time.Date(2026, 5, 12, 8, 30, 0, 0, madrid).Unix()
		tueTo := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		legs, err := tt.railLegsQuery(ctx, "fgc", []string{"STA_A"}, true, tueFrom, tueTo)
		if err != nil {
			t.Fatalf("railLegsQuery expired weekday: %v", err)
		}
		if len(legs) != 1 || legs[0].Trip != "t_tue" {
			t.Fatalf("expected expired-calendar fallback to return t_tue, got %+v", legs)
		}

		// Sunday 2026-05-17 has sunday=0 -> fallback still respects weekday and returns nothing.
		sunFrom := time.Date(2026, 5, 17, 8, 30, 0, 0, madrid).Unix()
		sunTo := time.Date(2026, 5, 17, 10, 0, 0, 0, madrid).Unix()
		sunLegs, err := tt.railLegsQuery(ctx, "fgc", []string{"STA_A"}, true, sunFrom, sunTo)
		if err != nil {
			t.Fatalf("railLegsQuery expired sunday: %v", err)
		}
		if len(sunLegs) != 0 {
			t.Fatalf("expected 0 legs on Sunday in weekday-only expired calendar, got %+v", sunLegs)
		}
	})

	t.Run("expired_calendar_dates_only_fallback", func(t *testing.T) {
		t.Parallel()
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"RUBI,RubiBus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,RUBI,L1,Estacio - Centre,3,E30613,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_TUE,t_tue,Centre,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio,41.4920,2.0320,0,\n" +
				"STA_B,Centre,41.4950,2.0350,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_tue,09:00:00,09:00:00,STA_A,1\n" +
				"t_tue,09:15:00,09:15:00,STA_B,2\n",
			// calendar_dates-only feed (no calendar.txt), expired in 2025, Tuesday only.
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_TUE,20251216,1\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", feed)

		// Tuesday 2026-05-12 is past the 20251216 feed horizon -> Pass 3 falls back to 20251216
		// while anchoring Board/Alight to 2026-05-12 and preserving Live=false (timetable).
		tueFrom := time.Date(2026, 5, 12, 8, 30, 0, 0, madrid).Unix()
		tueTo := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		legs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_A"}, true, tueFrom, tueTo)
		if err != nil {
			t.Fatalf("railLegsQuery expired calendar_dates weekday: %v", err)
		}
		wantBoard := time.Date(2026, 5, 12, 9, 0, 0, 0, madrid).Unix()
		wantAlight := time.Date(2026, 5, 12, 9, 15, 0, 0, madrid).Unix()
		if len(legs) != 1 || legs[0].Trip != "t_tue" || legs[0].Board != wantBoard || legs[0].Alight != wantAlight || legs[0].Live {
			t.Fatalf("unexpected fallback legs: got %+v (want trip=t_tue board=%d alight=%d live=false)", legs, wantBoard, wantAlight)
		}

		// Sunday 2026-05-17 has no matching Sunday in calendar_dates -> returns 0 legs.
		sunFrom := time.Date(2026, 5, 17, 8, 30, 0, 0, madrid).Unix()
		sunTo := time.Date(2026, 5, 17, 10, 0, 0, 0, madrid).Unix()
		sunLegs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_A"}, true, sunFrom, sunTo)
		if err != nil {
			t.Fatalf("railLegsQuery expired calendar_dates sunday: %v", err)
		}
		if len(sunLegs) != 0 {
			t.Fatalf("expected 0 legs on non-operating Sunday, got %+v", sunLegs)
		}
	})

	t.Run("expired_calendar_dates_skips_public_holidays", func(t *testing.T) {
		t.Parallel()
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"RUBI,RubiBus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,RUBI,L1,Estacio - Centre,3,E30613,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_REG,t_reg,Centre,0\n" +
				"RL1,SVC_HOL,t_hol,Centre,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio,41.4920,2.0320,0,\n" +
				"STA_B,Centre,41.4950,2.0350,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_reg,09:00:00,09:00:00,STA_A,1\n" +
				"t_reg,09:15:00,09:15:00,STA_B,2\n" +
				"t_hol,09:30:00,09:30:00,STA_A,1\n" +
				"t_hol,09:45:00,09:45:00,STA_B,2\n",
			// 2026-12-08 (Tuesday) is Immaculada Concepció (Catalan public holiday).
			// 2026-12-01 (Tuesday) is a regular non-holiday weekday.
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_REG,20261201,1\n" +
				"SVC_HOL,20261208,1\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", feed)

		// Tuesday 2026-12-15 (regular weekday, expired feed) must skip holiday 2026-12-08
		// and select regular weekday 2026-12-01 (t_reg).
		from := time.Date(2026, 12, 15, 8, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 12, 15, 10, 0, 0, 0, madrid).Unix()
		legs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_A"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery expired holiday skip: %v", err)
		}
		wantBoard := time.Date(2026, 12, 15, 9, 0, 0, 0, madrid).Unix()
		if len(legs) != 1 || legs[0].Trip != "t_reg" || legs[0].Board != wantBoard {
			t.Fatalf("expected regular weekday t_reg (skipping holiday 2026-12-08), got %+v", legs)
		}
	})

	t.Run("expired_calendar_dates_stop_specific_multi_candidate", func(t *testing.T) {
		t.Parallel()
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"TUS,TUS Sabadell,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,TUS,L1,Origin - Dest,3,009485,FFFFFF\n" +
				"RL2,TUS,L2,Other1 - Other2,3,009485,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_MAIN,t_main,Dest,0\n" +
				"RL2,SVC_OTHER,t_other,Other2,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Origin,41.5460,2.1080,0,\n" +
				"STA_B,Dest,41.5500,2.1120,0,\n" +
				"STA_X,Other1,41.5600,2.1200,0,\n" +
				"STA_Y,Other2,41.5650,2.1250,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_main,09:00:00,09:00:00,STA_A,1\n" +
				"t_main,09:20:00,09:20:00,STA_B,2\n" +
				"t_other,09:00:00,09:00:00,STA_X,1\n" +
				"t_other,09:20:00,09:20:00,STA_Y,2\n",
			// Nearest Tuesday 2026-12-22 only serves STA_X->STA_Y; prior Tuesday 2026-12-15 serves STA_A->STA_B.
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_MAIN,20261215,1\n" +
				"SVC_OTHER,20261222,1\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "tus_sabadell", feed)

		from := time.Date(2026, 12, 29, 8, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 12, 29, 10, 0, 0, 0, madrid).Unix()
		legs, err := tt.railLegsQuery(ctx, "tus_sabadell", []string{"STA_A"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery multi-candidate fallback: %v", err)
		}
		wantBoard := time.Date(2026, 12, 29, 9, 0, 0, 0, madrid).Unix()
		if len(legs) != 1 || legs[0].Trip != "t_main" || legs[0].Board != wantBoard {
			t.Fatalf("expected second candidate 2026-12-15 to return t_main anchored to 2026-12-29, got %+v", legs)
		}
	})

	t.Run("active_feed_empty_window_skips_expired_fallbacks", func(t *testing.T) {
		calDatesFeed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"RUBI,RubiBus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,RUBI,L1,Estacio - Centre,3,E30613,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_TUE,t_tue,Centre,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio,41.4920,2.0320,0,\n" +
				"STA_B,Centre,41.4950,2.0350,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_tue,09:00:00,09:00:00,STA_A,1\n" +
				"t_tue,09:15:00,09:15:00,STA_B,2\n",
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_TUE,20260505,1\n" +
				"SVC_TUE,20260512,1\n" +
				"SVC_TUE,20260519,1\n",
		}
		ttCalDates, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", calDatesFeed)

		// Active calendar_dates-only feed, overnight 03:00..04:00 on Tuesday 2026-05-12:
		// returns 0 legs and runs only Pass 1 (2 queries for back=1 and back=0).
		nightFrom := time.Date(2026, 5, 12, 3, 0, 0, 0, madrid).Unix()
		nightTo := time.Date(2026, 5, 12, 4, 0, 0, 0, madrid).Unix()
		beforeQ := railLegsSQLQueryCount.Load()
		nightLegs, err := ttCalDates.railLegsQueryWithPlatforms(ctx, "rubibus", []string{"STA_A"}, true, nightFrom, nightTo)
		if err != nil {
			t.Fatalf("railLegsQueryWithPlatforms overnight: %v", err)
		}
		if len(nightLegs) != 0 {
			t.Fatalf("expected 0 legs in overnight empty window, got %+v", nightLegs)
		}
		if gotQ := railLegsSQLQueryCount.Load() - beforeQ; gotQ != 2 {
			t.Fatalf("expected only 2 Pass 1 SQL queries for active overnight window, got %d", gotQ)
		}

		// Active calendar_dates-only weekday feed, Sunday 2026-05-17:
		// returns 0 legs and runs only Pass 1 (2 queries).
		sunFrom := time.Date(2026, 5, 17, 8, 30, 0, 0, madrid).Unix()
		sunTo := time.Date(2026, 5, 17, 10, 0, 0, 0, madrid).Unix()
		beforeQ = railLegsSQLQueryCount.Load()
		sunLegs, err := ttCalDates.railLegsQueryWithPlatforms(ctx, "rubibus", []string{"STA_A"}, true, sunFrom, sunTo)
		if err != nil {
			t.Fatalf("railLegsQueryWithPlatforms active sunday: %v", err)
		}
		if len(sunLegs) != 0 {
			t.Fatalf("expected 0 legs on active non-operating Sunday, got %+v", sunLegs)
		}
		if gotQ := railLegsSQLQueryCount.Load() - beforeQ; gotQ != 2 {
			t.Fatalf("expected only 2 Pass 1 SQL queries for active non-operating Sunday, got %d", gotQ)
		}

		// Active calendar.txt feed (weekday-only covering 2026) queried on Sunday 2026-05-17:
		// Pass 2 must be gated off so only Pass 1 (2 queries) executes.
		calFeed := map[string]string{
			"agency.txt":     calDatesFeed["agency.txt"],
			"routes.txt":     calDatesFeed["routes.txt"],
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nRL1,WDAY,t_tue,Centre,0\n",
			"stops.txt":      calDatesFeed["stops.txt"],
			"stop_times.txt": calDatesFeed["stop_times.txt"],
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"WDAY,1,1,1,1,1,0,0,20260101,20261231\n",
		}
		ttCal, _ := importRailPlanTestTimetable(t, t.TempDir(), "fgc", calFeed)
		beforeQ = railLegsSQLQueryCount.Load()
		calSunLegs, err := ttCal.railLegsQueryWithPlatforms(ctx, "fgc", []string{"STA_A"}, true, sunFrom, sunTo)
		if err != nil {
			t.Fatalf("railLegsQueryWithPlatforms active calendar sunday: %v", err)
		}
		if len(calSunLegs) != 0 {
			t.Fatalf("expected 0 legs on active calendar Sunday, got %+v", calSunLegs)
		}
		if gotQ := railLegsSQLQueryCount.Load() - beforeQ; gotQ != 2 {
			t.Fatalf("expected only 2 Pass 1 SQL queries for active calendar feed, got %d", gotQ)
		}
	})

	t.Run("active_calendar_dates_single_day_gap_prefers_future", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"RUBI,RubiBus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,RUBI,L1,Estacio - Centre,3,E30613,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_PAST,t_past,Centre,0\n" +
				"RL1,SVC_FUT,t_future,Centre,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio,41.4920,2.0320,0,\n" +
				"STA_B,Centre,41.4950,2.0350,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_past,09:00:00,09:00:00,STA_A,1\n" +
				"t_past,09:15:00,09:15:00,STA_B,2\n" +
				"t_future,09:10:00,09:10:00,STA_A,1\n" +
				"t_future,09:25:00,09:25:00,STA_B,2\n",
			// Active feed with a single-day gap on Tuesday 2026-05-12:
			// 2026-05-05 (past Tuesday) and 2026-05-19 (future Tuesday).
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_PAST,20260505,1\n" +
				"SVC_FUT,20260519,1\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", feed)

		from := time.Date(2026, 5, 12, 8, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		legs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_A"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery active single-day gap: %v", err)
		}
		wantBoard := time.Date(2026, 5, 12, 9, 10, 0, 0, madrid).Unix()
		if len(legs) != 1 || legs[0].Trip != "t_future" || legs[0].Board != wantBoard {
			t.Fatalf("expected future matching weekday t_future anchored to 2026-05-12, got %+v", legs)
		}
	})

	t.Run("expired_calendar_dates_cross_midnight", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"RUBI,RubiBus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,RUBI,L1,Estacio - Centre,3,E30613,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,SVC_TUE,t_after24,Centre,0\n" +
				"RL1,SVC_WED,t_nextday,Centre,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio,41.4920,2.0320,0,\n" +
				"STA_B,Centre,41.4950,2.0350,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_after24,24:30:00,24:30:00,STA_A,1\n" +
				"t_after24,24:45:00,24:45:00,STA_B,2\n" +
				"t_nextday,00:50:00,00:50:00,STA_A,1\n" +
				"t_nextday,01:05:00,01:05:00,STA_B,2\n",
			// Expired calendar_dates-only feed: Tuesday 2026-12-15 and Wednesday 2026-12-16.
			"calendar_dates.txt": "service_id,date,exception_type\n" +
				"SVC_TUE,20261215,1\n" +
				"SVC_WED,20261216,1\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", feed)

		// Cross-midnight window on expired feed: Tuesday 2026-12-29 22:30 -> Wednesday 2026-12-30 02:00.
		from := time.Date(2026, 12, 29, 22, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 12, 30, 2, 0, 0, 0, madrid).Unix()
		wantAfter24 := time.Date(2026, 12, 30, 0, 30, 0, 0, madrid).Unix()
		wantNextDay := time.Date(2026, 12, 30, 0, 50, 0, 0, madrid).Unix()

		legs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_A"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery expired cross-midnight leaving: %v", err)
		}
		found := map[string]int64{}
		for _, l := range legs {
			if l.Live {
				t.Errorf("expected Live=false on fallback leg %+v", l)
			}
			found[l.Trip] = l.Board
		}
		if found["t_after24"] != wantAfter24 {
			t.Errorf("t_after24 board=%d, want %d (legs=%+v)", found["t_after24"], wantAfter24, legs)
		}
		if found["t_nextday"] != wantNextDay {
			t.Errorf("t_nextday board=%d, want %d (legs=%+v)", found["t_nextday"], wantNextDay, legs)
		}

		// Arriving query (leaving=false) across midnight.
		arrLegs, err := tt.railLegsQuery(ctx, "rubibus", []string{"STA_B"}, false, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery expired cross-midnight arriving: %v", err)
		}
		wantAfter24Arr := time.Date(2026, 12, 30, 0, 45, 0, 0, madrid).Unix()
		wantNextDayArr := time.Date(2026, 12, 30, 1, 5, 0, 0, madrid).Unix()
		foundArr := map[string]int64{}
		for _, l := range arrLegs {
			foundArr[l.Trip] = l.Alight
		}
		if foundArr["t_after24"] != wantAfter24Arr {
			t.Errorf("t_after24 alight=%d, want %d (legs=%+v)", foundArr["t_after24"], wantAfter24Arr, arrLegs)
		}
		if foundArr["t_nextday"] != wantNextDayArr {
			t.Errorf("t_nextday alight=%d, want %d (legs=%+v)", foundArr["t_nextday"], wantNextDayArr, arrLegs)
		}
	})

	t.Run("movLegAllowed_filtering_for_gencat_and_moventis", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"BUS,Bus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RC10,BUS,C-10,Mataro - Barcelona,3,009485,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RC10,ALL,t_bus,Barcelona,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"S1,BoardOnly1,41.5500,2.4300,0,\n" +
				"S2,BoardOnly2,41.5400,2.4400,0,\n" +
				"S3,AlightOnly1,41.4200,2.2000,0,\n" +
				"S4,AlightOnly2,41.4100,2.1900,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_bus,10:00:00,10:00:00,S1,1\n" +
				"t_bus,10:05:00,10:05:00,S2,2\n" +
				"t_bus,10:35:00,10:35:00,S3,3\n" +
				"t_bus,10:40:00,10:40:00,S4,4\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "gencat_bus", feed)

		mp := &movPoller{}
		mp.snap.Store(&movSnapshot{
			Lines: []int{53},
			Static: &movStatic{
				Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
				Routes: map[int][]movRoute{53: {{
					Stops: []movStop{
						{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaBoardOnly},
						{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaBoardOnly},
						{ID: 3, Lat: 41.4200, Lon: 2.2000, SubeBaja: movSubeBajaAlightOnly},
						{ID: 4, Lat: 41.4100, Lon: 2.1900, SubeBaja: movSubeBajaAlightOnly},
					},
				}}},
			},
		})
		prevMov := movLive.Swap(mp)
		t.Cleanup(func() { movLive.Store(prevMov) })

		from := time.Date(2026, 5, 12, 9, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 5, 12, 11, 0, 0, 0, madrid).Unix()

		for _, agency := range []string{gencatBusAgencyID, "moventis_maresme"} {
			// Boarding at S1 (board-only): S1->S2 (alighting at board-only) must be dropped,
			// while S1->S3 and S1->S4 (alighting at alight-only) must be kept.
			legsFromS1, err := tt.railLegsQuery(ctx, agency, []string{"S1"}, true, from, to)
			if err != nil {
				t.Fatalf("railLegsQuery(%s, S1): %v", agency, err)
			}
			if len(legsFromS1) != 2 {
				t.Fatalf("%s S1: expected 2 allowed legs (S3, S4), got %d: %+v", agency, len(legsFromS1), legsFromS1)
			}
			for _, l := range legsFromS1 {
				if l.AlightStop == "S2" {
					t.Errorf("%s: disallowed board-only alighting S1->S2 should have been filtered", agency)
				}
			}

			// Boarding at S3 (alight-only): S3->S4 must be completely filtered out.
			legsFromS3, err := tt.railLegsQuery(ctx, agency, []string{"S3"}, true, from, to)
			if err != nil {
				t.Fatalf("railLegsQuery(%s, S3): %v", agency, err)
			}
			if len(legsFromS3) != 0 {
				t.Fatalf("%s S3: expected 0 legs when boarding at alight-only stop, got %+v", agency, legsFromS3)
			}
		}

		// Control: non-Gencat/non-Moventis agency is not filtered by movLegAllowed.
		fgcLegs, err := tt.railLegsQuery(ctx, "fgc", []string{"S1"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery(fgc, S1): %v", err)
		}
		if len(fgcLegs) != 3 {
			t.Fatalf("fgc S1: expected all 3 legs unfiltered, got %d", len(fgcLegs))
		}
	})

	t.Run("movLegAllowed_memoized_repeated_corridor_and_nil_snapshot", func(t *testing.T) {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"BUS,Bus,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RC10,BUS,C-10,Mataro - Barcelona,3,009485,FFFFFF\n" +
				"RN80,BUS,N80,Night Bus,3,003366,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RC10,ALL,t_bus_1,Barcelona,0\n" +
				"RC10,ALL,t_bus_2,Barcelona,0\n" +
				"RN80,ALL,t_other_1,Barcelona,0\n" +
				"RN80,ALL,t_other_2,Barcelona,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"S1,BoardOnly1,41.5500,2.4300,0,\n" +
				"S2,BoardOnly2,41.5400,2.4400,0,\n" +
				"S3,AlightOnly1,41.4200,2.2000,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"t_bus_1,10:00:00,10:00:00,S1,1\n" +
				"t_bus_1,10:05:00,10:05:00,S2,2\n" +
				"t_bus_1,10:35:00,10:35:00,S3,3\n" +
				"t_bus_2,10:15:00,10:15:00,S1,1\n" +
				"t_bus_2,10:20:00,10:20:00,S2,2\n" +
				"t_bus_2,10:50:00,10:50:00,S3,3\n" +
				"t_other_1,10:10:00,10:10:00,S1,1\n" +
				"t_other_1,10:15:00,10:15:00,S2,2\n" +
				"t_other_2,10:25:00,10:25:00,S1,1\n" +
				"t_other_2,10:30:00,10:30:00,S2,2\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
		tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "gencat_bus", feed)
		from := time.Date(2026, 5, 12, 9, 30, 0, 0, madrid).Unix()
		to := time.Date(2026, 5, 12, 11, 0, 0, 0, madrid).Unix()

		// Active snapshot: repeated C-10 S1->S2 legs are both filtered (memoized false),
		// repeated C-10 S1->S3 legs are both kept (memoized true), and repeated N80 S1->S2
		// legs are both kept (non-matching line memoized true).
		mp := &movPoller{}
		mp.snap.Store(&movSnapshot{
			Lines: []int{53},
			Static: &movStatic{
				Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}},
				Routes: map[int][]movRoute{53: {{
					Stops: []movStop{
						{ID: 1, Lat: 41.5500, Lon: 2.4300, SubeBaja: movSubeBajaBoardOnly},
						{ID: 2, Lat: 41.5400, Lon: 2.4400, SubeBaja: movSubeBajaBoardOnly},
						{ID: 3, Lat: 41.4200, Lon: 2.2000, SubeBaja: movSubeBajaAlightOnly},
					},
				}}},
			},
		})
		prevMov := movLive.Swap(mp)
		t.Cleanup(func() { movLive.Store(prevMov) })

		legs, err := tt.railLegsQuery(ctx, gencatBusAgencyID, []string{"S1"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery(gencat_bus, S1): %v", err)
		}
		if len(legs) != 4 {
			t.Fatalf("expected 4 allowed legs (2x C-10 S1->S3 + 2x N80 S1->S2), got %d: %+v", len(legs), legs)
		}
		for _, l := range legs {
			if l.Line == "C-10" && l.AlightStop == "S2" {
				t.Errorf("expected disallowed C-10 S1->S2 leg %s to be filtered", l.Trip)
			}
		}

		// Nil snapshot: filtering is skipped and all 6 legs are returned.
		mp.snap.Store(nil)
		unfiltered, err := tt.railLegsQuery(ctx, gencatBusAgencyID, []string{"S1"}, true, from, to)
		if err != nil {
			t.Fatalf("railLegsQuery(gencat_bus, S1, nil snap): %v", err)
		}
		if len(unfiltered) != 6 {
			t.Fatalf("expected all 6 legs when movSnapshot is nil, got %d", len(unfiltered))
		}
	})
}

func setupRailPlanTestEnv(t *testing.T, agency string, feed map[string]string) *Worker {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", dir)

	tt, _ := importRailPlanTestTimetable(t, dir, agency, feed)
	ctx := context.Background()
	routes, err := tt.catalogRoutes(ctx)
	if err != nil {
		t.Fatalf("catalogRoutes: %v", err)
	}
	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	op := &rtCatalogOp{AgencyID: agency, Mode: "rail", Lines: routes, Profiles: map[string]*rtLineProfile{}}
	for i := range profs {
		op.Profiles[profs[i].Code] = &profs[i]
	}
	prevCat, hadPrevCat := rtCatalog.Load(agency)
	rtCatalog.Store(agency, op)
	t.Cleanup(func() {
		if hadPrevCat {
			rtCatalog.Store(agency, prevCat)
		} else {
			rtCatalog.Delete(agency)
		}
	})

	prevPollers := rtLivePollers.Swap(nil)
	t.Cleanup(func() { rtLivePollers.Store(prevPollers) })

	k := &Worker{railTT: &railTimetables{}}
	t.Cleanup(func() { k.railTT.close() })
	return k
}

func TestRailPlanOp(t *testing.T) {
	// Synthetic FGC network covering:
	// - Two stops inside Mataró (~1.5 km apart, < railPlanMinTripM=3000m, > 350m)
	// - Three stops outside Mataró:
	//   * BCN_A and BCN_NEAR (~200 m apart, < 350m)
	//   * BCN_A -> BCN_B (line L1, direct, ~1.5 km apart)
	//   * BCN_B -> BCN_C (line L2, requires 1 transfer from BCN_A)
	// - Overnight morning trip on L1 at 06:00 -> 06:20 for 12h/16h fallback
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"FGC,FGC,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n" +
			"RL2,FGC,L2,Beta - Gamma,1,008000,FFFFFF\n" +
			"RLM,FGC,LM,Mataro Nord - Sud,1,FF6600,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RL1,ALL,t_l1_day,Beta,0\n" +
			"RL1,ALL,t_l1_morning,Beta,0\n" +
			"RL2,ALL,t_l2_day,Gamma,0\n" +
			"RLM,ALL,t_mat_day,Mataro Sud,0\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"BCN_A,Estacio Alpha,41.3850,2.1700,0,\n" +
			"BCN_NEAR,Estacio Near,41.3868,2.1700,0,\n" +
			"BCN_B,Estacio Beta,41.3990,2.1700,0,\n" +
			"BCN_C,Estacio Gamma,41.4150,2.1700,0,\n" +
			"MAT_1,Mataro Nord,41.5450,2.4400,0,\n" +
			"MAT_2,Mataro Sud,41.5315,2.4400,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"t_l1_day,10:15:00,10:15:00,BCN_A,1\n" +
			"t_l1_day,10:18:00,10:18:00,BCN_NEAR,2\n" +
			"t_l1_day,10:30:00,10:30:00,BCN_B,3\n" +
			"t_l1_morning,06:00:00,06:00:00,BCN_A,1\n" +
			"t_l1_morning,06:15:00,06:15:00,BCN_B,2\n" +
			"t_l2_day,10:40:00,10:40:00,BCN_B,1\n" +
			"t_l2_day,10:55:00,10:55:00,BCN_C,2\n" +
			"t_mat_day,10:15:00,10:15:00,MAT_1,1\n" +
			"t_mat_day,10:25:00,10:25:00,MAT_2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
	}
	k := setupRailPlanTestEnv(t, "fgc", feed)

	dayDepart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()

	t.Run("short_trip_guard_inside_mataro", func(t *testing.T) {
		// Points ~1.5 km apart inside mataroAgency.Bounds (< railPlanMinTripM=3000m, > 350m),
		// offset ~50 m from the synthetic stations so WalkM > 0 (byPoint == true).
		args := O(
			"from", O("name", "Mataro Point A", "lat", 41.5455, "lon", 2.4400, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "Mataro Point B", "lat", 41.5310, "lon", 2.4400, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp: %v", err)
		}
		o := res.(*Obj)
		itins, _ := o.Get("itineraries").([]any)
		if len(itins) != 0 {
			t.Fatalf("expected 0 itineraries for intra-Mataro trip < 3000m, got %d", len(itins))
		}
	})

	t.Run("short_trip_guard_outside_mataro", func(t *testing.T) {
		// Points ~200 m apart outside Mataró (< 350 m), offset ~40 m from BCN_A and BCN_NEAR so WalkM > 0.
		shortArgs := O(
			"from", O("name", "BCN Point A", "lat", 41.3846, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "BCN Point Near", "lat", 41.3864, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), shortArgs)
		if err != nil {
			t.Fatalf("railPlanOp short outside: %v", err)
		}
		if itins, _ := res.(*Obj).Get("itineraries").([]any); len(itins) != 0 {
			t.Fatalf("expected 0 itineraries for outside-Mataro trip < 350m, got %d", len(itins))
		}

		// Control: ~1.5 km apart outside Mataró (> 350 m) is NOT blocked by the short-trip guard.
		okArgs := O(
			"from", O("name", "BCN Point A", "lat", 41.3846, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "BCN Point B", "lat", 41.3994, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		resOk, err := k.railPlanOp(context.Background(), okArgs)
		if err != nil {
			t.Fatalf("railPlanOp outside >350m: %v", err)
		}
		if itins, _ := resOk.(*Obj).Get("itineraries").([]any); len(itins) == 0 {
			t.Fatal("expected >= 1 itinerary for outside-Mataro trip > 350m, got 0")
		}
	})

	t.Run("direct_only_skips_second_leg_transfers", func(t *testing.T) {
		// Estacio Alpha -> Estacio Gamma requires a transfer at Estacio Beta (L1 -> L2).
		baseArgs := func(pref string) *Obj {
			return O(
				"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "explicitPoint", false, "hasPoint", false),
				"to", O("typed", "Estacio Gamma", "name", "Estacio Gamma", "explicitPoint", false, "hasPoint", false),
				"departUnix", float64(dayDepart),
				"walkingSpeed", 80.0,
				"maxWalkingDistance", 2000.0,
				"preference", pref,
			)
		}

		fastestRes, err := k.railPlanOp(context.Background(), baseArgs("fastest"))
		if err != nil {
			t.Fatalf("railPlanOp fastest: %v", err)
		}
		fastestItins, _ := fastestRes.(*Obj).Get("itineraries").([]any)
		if len(fastestItins) != 1 || fastestItins[0].(*Obj).Num("transfersCount") != 1 {
			t.Fatalf("expected 1 transfer itinerary under fastest, got %+v", fastestItins)
		}

		directRes, err := k.railPlanOp(context.Background(), baseArgs("direct_only"))
		if err != nil {
			t.Fatalf("railPlanOp direct_only: %v", err)
		}
		directItins, _ := directRes.(*Obj).Get("itineraries").([]any)
		if len(directItins) != 0 {
			t.Fatalf("expected 0 itineraries for transfer-only route under direct_only, got %d", len(directItins))
		}

		// Direct route (Estacio Alpha -> Estacio Beta) still succeeds under direct_only.
		directOkArgs := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Beta", "name", "Estacio Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "direct_only",
		)
		directOkRes, err := k.railPlanOp(context.Background(), directOkArgs)
		if err != nil {
			t.Fatalf("railPlanOp direct_only direct route: %v", err)
		}
		directOkItins, _ := directOkRes.(*Obj).Get("itineraries").([]any)
		if len(directOkItins) != 1 || directOkItins[0].(*Obj).Num("transfersCount") != 0 {
			t.Fatalf("expected 1 direct itinerary under direct_only, got %+v", directOkItins)
		}
	})

	t.Run("unknown_station_returns_empty", func(t *testing.T) {
		args := O(
			"from", O("typed", "Nonexistent Station", "name", "Nonexistent Station", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Beta", "name", "Estacio Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(dayDepart),
			"walkingSpeed", 0.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp unknown station: %v", err)
		}
		o := res.(*Obj)
		if truthy(o.Get("originFound")) || !truthy(o.Get("destFound")) {
			t.Fatalf("expected originFound=false destFound=true, got %+v", o)
		}
		if itins, _ := o.Get("itineraries").([]any); len(itins) != 0 {
			t.Fatalf("expected 0 itineraries, got %d", len(itins))
		}
	})

	t.Run("overnight_12h_16h_fallback", func(t *testing.T) {
		// Depart at 23:30 CEST: no trains within standard 4h leave window (until 03:30),
		// so railPlanOp falls back to the 12h/16h window and finds the 06:00 morning train.
		lateDepart := time.Date(2026, 5, 12, 23, 30, 0, 0, madrid).Unix()
		args := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Beta", "name", "Estacio Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(lateDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp overnight: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) == 0 {
			t.Fatal("expected morning itinerary from overnight fallback, got 0")
		}
		it := itins[0].(*Obj)
		if gotDep := it.Str("departureTime"); gotDep != "06:00" {
			t.Errorf("expected earliest overnight fallback departureTime 06:00, got %q", gotDep)
		}
	})

	t.Run("future_date_unaffected_by_todays_live_snapshot", func(t *testing.T) {
		origNow := railPlanNow
		railPlanNow = func() int64 { return dayDepart }
		t.Cleanup(func() { railPlanNow = origNow })

		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:   "fgc",
			Vehicles:   []rtVehicle{{TripID: "t_l1_day"}},
			Canceled:   map[string]bool{"t_l2_day": true},
			TripDelays: map[string]int32{"t_l1_day": 600},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		tomorrowDepart := time.Date(2026, 5, 13, 10, 0, 0, 0, madrid).Unix()
		args := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Gamma", "name", "Estacio Gamma", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(tomorrowDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp future date: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) == 0 {
			t.Fatal("expected future-date transfer itinerary (t_l2_day must not be dropped by today's cancellation)")
		}
		it := itins[0].(*Obj)
		if got, _ := it.Get("isFutureSchedule").(bool); !got {
			t.Errorf("expected isFutureSchedule=true for tomorrow, got %v", got)
		}
		if got, _ := it.Get("isRealTime").(bool); got {
			t.Errorf("expected isRealTime=false for tomorrow, got %v", got)
		}
		if got := it.Str("timingSource"); got != "timetable" {
			t.Errorf("expected timingSource=timetable for tomorrow, got %q", got)
		}
		if got := it.Str("departureTime"); got != "10:15" {
			t.Errorf("expected unshifted scheduled departureTime 10:15, got %q", got)
		}
	})

	t.Run("overnight_fallback_unaffected_by_tonights_live_snapshot", func(t *testing.T) {
		lateNow := time.Date(2026, 5, 12, 23, 30, 0, 0, madrid).Unix()
		origNow := railPlanNow
		railPlanNow = func() int64 { return lateNow }
		t.Cleanup(func() { railPlanNow = origNow })

		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:   "fgc",
			Vehicles:   []rtVehicle{{TripID: "t_l1_morning"}},
			Canceled:   map[string]bool{"t_l1_morning": true},
			TripDelays: map[string]int32{"t_l1_morning": 900},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		args := O(
			"from", O("typed", "Estacio Alpha", "name", "Estacio Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Beta", "name", "Estacio Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(lateNow),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp overnight with live snap: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) == 0 {
			t.Fatal("expected morning itinerary from overnight fallback (must not be dropped by tonight's cancellation)")
		}
		it := itins[0].(*Obj)
		if got := it.Str("departureTime"); got != "06:00" {
			t.Errorf("expected unshifted 06:00 morning departureTime, got %q", got)
		}
		if got, _ := it.Get("isRealTime").(bool); got {
			t.Errorf("expected isRealTime=false for next-morning fallback leg, got %v", got)
		}
		if got := it.Str("timingSource"); got != "timetable" {
			t.Errorf("expected timingSource=timetable for next-morning fallback leg, got %q", got)
		}
	})
}

func TestRailPlanOpAMBTripVehiclesLiveDelay(t *testing.T) {
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"AMB,AMB Bus Metropolita,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"RM1,AMB,M1,AMB Alpha - Beta,3,E2001A,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"RM1,ALL,amb_t1,AMB Beta,0\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"AMB_A,Parada AMB Alpha,41.3850,2.1700,0,\n" +
			"AMB_B,Parada AMB Beta,41.3990,2.1700,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"amb_t1,10:15:00,10:15:00,AMB_A,1\n" +
			"amb_t1,10:30:00,10:30:00,AMB_B,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
	}
	k := setupRailPlanTestEnv(t, ambAgencyID, feed)

	now := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
	origNow := railPlanNow
	railPlanNow = func() int64 { return now }
	t.Cleanup(func() { railPlanNow = origNow })

	p := &rtPoller{src: rtSource{AgencyID: ambAgencyID, Mode: "bus"}}
	p.snap.Store(&rtSnapshot{
		AgencyID:       ambAgencyID,
		FetchedAt:      time.Unix(now, 0),
		TripsFetchedAt: time.Unix(now, 0),
		TripVehicles:   map[string]string{"amb_t1": "BUS-42"},
		TripDelays:     map[string]int32{"amb_t1": 300}, // +5 min
	})
	pollers := []*rtPoller{p}
	prev := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(prev) })

	args := O(
		"from", O("typed", "Parada AMB Alpha", "name", "Parada AMB Alpha", "explicitPoint", false, "hasPoint", false),
		"to", O("typed", "Parada AMB Beta", "name", "Parada AMB Beta", "explicitPoint", false, "hasPoint", false),
		"departUnix", float64(now),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 2000.0,
		"preference", "fastest",
	)
	res, err := k.railPlanOp(context.Background(), args)
	if err != nil {
		t.Fatalf("railPlanOp AMB: %v", err)
	}
	itins, _ := res.(*Obj).Get("itineraries").([]any)
	if len(itins) != 1 {
		t.Fatalf("expected 1 AMB itinerary, got %d", len(itins))
	}
	it := itins[0].(*Obj)
	if got, _ := it.Get("isRealTime").(bool); !got {
		t.Errorf("expected itinerary isRealTime=true, got %v", got)
	}
	if got, _ := it.Get("isFutureSchedule").(bool); got {
		t.Errorf("expected itinerary isFutureSchedule=false, got %v", got)
	}
	if got := it.Str("timingSource"); got != "live" {
		t.Errorf("expected itinerary timingSource=live, got %q", got)
	}
	if got := it.Str("departureTime"); got != "10:20" {
		t.Errorf("expected delayed departureTime 10:20 (+5m), got %q", got)
	}
	legs, _ := it.Get("legs").([]any)
	if len(legs) != 1 {
		t.Fatalf("expected 1 leg, got %d", len(legs))
	}
	leg := legs[0].(*Obj)
	wantBoardAt := isoString(time.Date(2026, 5, 12, 10, 20, 0, 0, madrid).Unix() * 1000)
	wantAlightAt := isoString(time.Date(2026, 5, 12, 10, 35, 0, 0, madrid).Unix() * 1000)
	if got := leg.Str("boardAt"); got != wantBoardAt {
		t.Errorf("leg boardAt = %q, want %q", got, wantBoardAt)
	}
	if got := leg.Str("alightAt"); got != wantAlightAt {
		t.Errorf("leg alightAt = %q, want %q", got, wantAlightAt)
	}
	if got, _ := leg.Get("isRealTime").(bool); !got {
		t.Errorf("expected leg isRealTime=true, got %v", got)
	}
	if got := leg.Num("delayMinutes"); got != 5 {
		t.Errorf("leg delayMinutes = %v, want 5", got)
	}
}

func TestMergeRailItineraries(t *testing.T) {
	makeItin := func(id, arrivalAt string, walkM, transfers float64) *Obj {
		return O(
			"id", id,
			"arrivalAt", arrivalAt,
			"walkingDistanceMeters", walkM,
			"transfersCount", transfers,
		)
	}

	t.Run("nil_plan_and_empty_rail_noop", func(t *testing.T) {
		mergeRailItineraries(nil, []any{makeItin("r1", "2026-05-12T10:30:00.000Z", 100, 0)}, "fastest")
		plan := O("success", true, "itineraries", []any{}, "count", 0.0)
		mergeRailItineraries(plan, nil, "fastest")
		if plan.Num("count") != 0 {
			t.Fatalf("expected count=0 for empty rail slice, got %v", plan.Num("count"))
		}
	})

	t.Run("direct_only_filtering", func(t *testing.T) {
		plan := O("success", true, "itineraries", []any{
			makeItin("bus1", "2026-05-12T10:40:00.000Z", 200, 0),
		}, "count", 1.0)
		rail := []any{
			makeItin("rail_transfer", "2026-05-12T10:20:00.000Z", 50, 1),
			makeItin("rail_direct", "2026-05-12T10:30:00.000Z", 300, 0),
		}
		mergeRailItineraries(plan, rail, "direct_only")
		itins := plan.Get("itineraries").([]any)
		if len(itins) != 2 || plan.Num("count") != 2 {
			t.Fatalf("expected 2 itineraries (bus1 + rail_direct), got %d", len(itins))
		}
		if itins[0].(*Obj).Str("id") != "rail_direct" || itins[1].(*Obj).Str("id") != "bus1" {
			t.Fatalf("unexpected direct_only order: %s, %s", itins[0].(*Obj).Str("id"), itins[1].(*Obj).Str("id"))
		}

		// When all rail options require transfers, plan stays untouched.
		failedPlan := O("success", false, "error", "No bus route", "itineraries", []any{}, "count", 0.0)
		mergeRailItineraries(failedPlan, []any{makeItin("rail_transfer", "2026-05-12T10:20:00.000Z", 50, 1)}, "direct_only")
		if truthy(failedPlan.Get("success")) || failedPlan.Str("error") != "No bus route" {
			t.Fatalf("expected failed plan to stay untouched when all rail itineraries are filtered out: %+v", failedPlan)
		}
	})

	t.Run("least_walking_sorting", func(t *testing.T) {
		plan := O("success", true, "itineraries", []any{
			makeItin("bus_long_walk", "2026-05-12T10:10:00.000Z", 600, 0),
			makeItin("bus_tie_late", "2026-05-12T10:35:00.000Z", 250, 0),
		}, "count", 2.0)
		rail := []any{
			makeItin("rail_short_walk", "2026-05-12T10:50:00.000Z", 120, 0),
			makeItin("rail_tie_early", "2026-05-12T10:25:00.000Z", 250, 0),
		}
		mergeRailItineraries(plan, rail, "least_walking")
		itins := plan.Get("itineraries").([]any)
		wantOrder := []string{"rail_short_walk", "rail_tie_early", "bus_tie_late", "bus_long_walk"}
		if len(itins) != len(wantOrder) {
			t.Fatalf("expected %d itineraries, got %d", len(wantOrder), len(itins))
		}
		for i, want := range wantOrder {
			if got := itins[i].(*Obj).Str("id"); got != want {
				t.Errorf("index %d: got %q, want %q", i, got, want)
			}
		}
	})

	t.Run("failed_bus_plan_recovery", func(t *testing.T) {
		plan := O("success", false, "error", "Origin outside bus network", "itineraries", []any{}, "count", 0.0)
		rail := []any{
			makeItin("rail_b", "2026-05-12T10:45:00.000Z", 100, 0),
			makeItin("rail_a", "2026-05-12T10:20:00.000Z", 400, 0),
		}
		mergeRailItineraries(plan, rail, "fastest")
		if !truthy(plan.Get("success")) {
			t.Fatal("expected success=true after merging valid rail itineraries")
		}
		if _, hasErr := plan.Get("error").(string); hasErr {
			t.Fatalf("expected error key to be deleted, got %v", plan.Get("error"))
		}
		if plan.Num("count") != 2 {
			t.Fatalf("expected count=2, got %v", plan.Num("count"))
		}
		itins := plan.Get("itineraries").([]any)
		if itins[0].(*Obj).Str("id") != "rail_a" || itins[1].(*Obj).Str("id") != "rail_b" {
			t.Fatalf("expected fastest arrival order [rail_a, rail_b], got [%s, %s]",
				itins[0].(*Obj).Str("id"), itins[1].(*Obj).Str("id"))
		}
	})
}

func writeRailPlanZip(tb testing.TB, path string, files map[string]string) {
	tb.Helper()
	f, err := os.Create(path)
	if err != nil {
		tb.Fatalf("create zip: %v", err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			tb.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			tb.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatalf("close zip: %v", err)
	}
}

func importRailPlanTB(tb testing.TB, dir, agency string, files map[string]string) (*rtTimetable, string) {
	tb.Helper()
	zipPath := filepath.Join(dir, agency+".zip")
	dbPath := filepath.Join(dir, agency+".db")
	writeRailPlanZip(tb, zipPath, files)
	if code := runGtfsImport([]string{agency, zipPath, dbPath}); code != 0 {
		tb.Fatalf("runGtfsImport(%s) exit %d", agency, code)
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		tb.Fatalf("openRtTimetable(%s): %v", dbPath, err)
	}
	tb.Cleanup(func() { _ = tt.db.Close() })
	return tt, dbPath
}

func setupMultiAgencyRailPlanEnv(tb testing.TB, feeds map[string]map[string]string) (*Worker, string) {
	tb.Helper()
	dir := tb.TempDir()
	tb.Setenv("ARRIBO_GTFS_DIR", dir)

	ctx := context.Background()
	agencies := make([]string, 0, len(feeds))
	for ag := range feeds {
		agencies = append(agencies, ag)
	}
	sort.Strings(agencies)

	for _, agency := range agencies {
		tt, _ := importRailPlanTB(tb, dir, agency, feeds[agency])
		routes, err := tt.catalogRoutes(ctx)
		if err != nil {
			tb.Fatalf("catalogRoutes(%s): %v", agency, err)
		}
		profs, err := tt.lineProfiles(ctx)
		if err != nil {
			tb.Fatalf("lineProfiles(%s): %v", agency, err)
		}
		op := &rtCatalogOp{AgencyID: agency, Mode: "rail", Lines: routes, Profiles: map[string]*rtLineProfile{}}
		for i := range profs {
			op.Profiles[profs[i].Code] = &profs[i]
		}
		prevCat, hadPrevCat := rtCatalog.Load(agency)
		rtCatalog.Store(agency, op)
		ag := agency
		tb.Cleanup(func() {
			if hadPrevCat {
				rtCatalog.Store(ag, prevCat)
			} else {
				rtCatalog.Delete(ag)
			}
		})
	}

	prevPollers := rtLivePollers.Swap(nil)
	tb.Cleanup(func() { rtLivePollers.Store(prevPollers) })

	k := &Worker{railTT: &railTimetables{}}
	tb.Cleanup(func() { k.railTT.close() })
	return k, dir
}

// buildSyntheticMultiAgencyFeeds creates 6 agency GTFS feeds, each with 4 candidate
// stops near origin and 4 near destination backed by multi-platform parent stations,
// plus realistic trip density for benchmarking concurrent vs sequential SQLite queries.
func buildSyntheticMultiAgencyFeeds(tripsPerLine int) (map[string]map[string]string, []string) {
	agencies := []string{"renfe_rodalies", "fgc", tmbAgencyID, tramTbxAgencyID, tramTbsAgencyID, ambAgencyID}
	feeds := make(map[string]map[string]string, len(agencies))

	for ai, ag := range agencies {
		var routesB, tripsB, stopsB, stimesB strings.Builder
		routesB.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n")
		tripsB.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id\n")
		stopsB.WriteString("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n")
		stimesB.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")

		r1 := fmt.Sprintf("R%d_1", ai)
		r2 := fmt.Sprintf("R%d_2", ai)
		routesB.WriteString(fmt.Sprintf("%s,%s,L%dA,Origin - Hub,1,1155CC,FFFFFF\n", r1, ag, ai+1))
		routesB.WriteString(fmt.Sprintf("%s,%s,L%dB,Hub - Dest,1,228844,FFFFFF\n", r2, ag, ai+1))

		// 4 candidate origin stations (each a parent station with 2 platforms) within ~600m of (41.3850, 2.1700)
		// and 4 candidate dest stations (each a parent station with 2 platforms) within ~600m of (41.4300, 2.1700),
		// plus a shared transfer hub near (41.4075, 2.1700).
		for si := 0; si < 4; si++ {
			oLat := 41.3850 + float64(si)*0.0012 + float64(ai)*0.0001
			oLon := 2.1700 + float64(ai)*0.0002
			dLat := 41.4300 + float64(si)*0.0012 + float64(ai)*0.0001
			dLon := 2.1700 + float64(ai)*0.0002

			oParent := fmt.Sprintf("O%d_P%d", ai, si)
			oPlat1 := fmt.Sprintf("O%d_S%d_1", ai, si)
			oPlat2 := fmt.Sprintf("O%d_S%d_2", ai, si)
			dParent := fmt.Sprintf("D%d_P%d", ai, si)
			dPlat1 := fmt.Sprintf("D%d_S%d_1", ai, si)
			dPlat2 := fmt.Sprintf("D%d_S%d_2", ai, si)

			stopsB.WriteString(fmt.Sprintf("%s,Orig %d-%d,%.5f,%.5f,1,\n", oParent, ai, si, oLat, oLon))
			stopsB.WriteString(fmt.Sprintf("%s,Orig %d-%d V1,%.5f,%.5f,0,%s\n", oPlat1, ai, si, oLat, oLon, oParent))
			stopsB.WriteString(fmt.Sprintf("%s,Orig %d-%d V2,%.5f,%.5f,0,%s\n", oPlat2, ai, si, oLat, oLon, oParent))

			stopsB.WriteString(fmt.Sprintf("%s,Dest %d-%d,%.5f,%.5f,1,\n", dParent, ai, si, dLat, dLon))
			stopsB.WriteString(fmt.Sprintf("%s,Dest %d-%d V1,%.5f,%.5f,0,%s\n", dPlat1, ai, si, dLat, dLon, dParent))
			stopsB.WriteString(fmt.Sprintf("%s,Dest %d-%d V2,%.5f,%.5f,0,%s\n", dPlat2, ai, si, dLat, dLon, dParent))
		}
		hubParent := fmt.Sprintf("H%d_P", ai)
		hubPlat1 := fmt.Sprintf("H%d_1", ai)
		hubPlat2 := fmt.Sprintf("H%d_2", ai)
		stopsB.WriteString(fmt.Sprintf("%s,Hub %d,41.4075,2.1700,1,\n", hubParent, ai))
		stopsB.WriteString(fmt.Sprintf("%s,Hub %d V1,41.4075,2.1700,0,%s\n", hubPlat1, ai, hubParent))
		stopsB.WriteString(fmt.Sprintf("%s,Hub %d V2,41.4075,2.1700,0,%s\n", hubPlat2, ai, hubParent))

		// Extra background stops to make stop_times tables realistic in size.
		for bi := 0; bi < 8; bi++ {
			stopsB.WriteString(fmt.Sprintf("M%d_%d,Mid %d-%d,%.5f,2.1700,0,\n", ai, bi, ai, bi, 41.3900+float64(bi)*0.004))
		}

		for ti := 0; ti < tripsPerLine; ti++ {
			baseMin := 6*60 + (ti*14*60)/tripsPerLine // 06:00..20:00 evenly spaced
			t1 := fmt.Sprintf("T1_%d_%d", ai, ti)
			t2 := fmt.Sprintf("T2_%d_%d", ai, ti)
			tripsB.WriteString(fmt.Sprintf("%s,ALL,%s,Hub,0\n", r1, t1))
			tripsB.WriteString(fmt.Sprintf("%s,ALL,%s,Dest,0\n", r2, t2))

			seq := 1
			for si := 0; si < 4; si++ {
				plat := fmt.Sprintf("O%d_S%d_1", ai, si)
				if ti%2 == 1 {
					plat = fmt.Sprintf("O%d_S%d_2", ai, si)
				}
				m := baseMin + si*2
				ts := fmt.Sprintf("%02d:%02d:00", m/60, m%60)
				stimesB.WriteString(fmt.Sprintf("%s,%s,%s,%s,%d\n", t1, ts, ts, plat, seq))
				seq++
			}
			for bi := 0; bi < 4; bi++ {
				m := baseMin + 10 + bi*2
				ts := fmt.Sprintf("%02d:%02d:00", m/60, m%60)
				stimesB.WriteString(fmt.Sprintf("%s,%s,%s,M%d_%d,%d\n", t1, ts, ts, ai, bi, seq))
				seq++
			}
			hm := baseMin + 20
			hts := fmt.Sprintf("%02d:%02d:00", hm/60, hm%60)
			stimesB.WriteString(fmt.Sprintf("%s,%s,%s,%s,%d\n", t1, hts, hts, hubPlat1, seq))

			seq = 1
			h2m := baseMin + 25
			h2ts := fmt.Sprintf("%02d:%02d:00", h2m/60, h2m%60)
			stimesB.WriteString(fmt.Sprintf("%s,%s,%s,%s,%d\n", t2, h2ts, h2ts, hubPlat2, seq))
			seq++
			for bi := 4; bi < 8; bi++ {
				m := baseMin + 27 + (bi-4)*2
				ts := fmt.Sprintf("%02d:%02d:00", m/60, m%60)
				stimesB.WriteString(fmt.Sprintf("%s,%s,%s,M%d_%d,%d\n", t2, ts, ts, ai, bi, seq))
				seq++
			}
			for si := 0; si < 4; si++ {
				plat := fmt.Sprintf("D%d_S%d_1", ai, si)
				if ti%2 == 1 {
					plat = fmt.Sprintf("D%d_S%d_2", ai, si)
				}
				m := baseMin + 36 + si*2
				ts := fmt.Sprintf("%02d:%02d:00", m/60, m%60)
				stimesB.WriteString(fmt.Sprintf("%s,%s,%s,%s,%d\n", t2, ts, ts, plat, seq))
				seq++
			}
		}

		feeds[ag] = map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				ag + "," + ag + ",http://example.com,Europe/Madrid\n",
			"routes.txt":     routesB.String(),
			"trips.txt":      tripsB.String(),
			"stops.txt":      stopsB.String(),
			"stop_times.txt": stimesB.String(),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
	}
	return feeds, agencies
}

func BenchmarkRailPlanOpMultiAgency(b *testing.B) {
	feeds, _ := buildSyntheticMultiAgencyFeeds(120)
	k, _ := setupMultiAgencyRailPlanEnv(b, feeds)
	depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
	args := O(
		"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
		"departUnix", float64(depart),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 2000.0,
		"preference", "fastest",
	)
	// Warm up SQLite handle pool and catalog snapshot before timing.
	res, err := k.railPlanOp(context.Background(), args)
	if err != nil {
		b.Fatalf("warmup railPlanOp: %v", err)
	}
	if itins, _ := res.(*Obj).Get("itineraries").([]any); len(itins) == 0 {
		b.Fatal("warmup expected >= 1 itinerary, got 0")
	}

	platBefore := railPlatformQueryCount.Load()
	legBefore := railLegsSQLQueryCount.Load()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := k.railPlanOp(context.Background(), args); err != nil {
			b.Fatalf("railPlanOp: %v", err)
		}
	}
	b.StopTimer()
	platQ := railPlatformQueryCount.Load() - platBefore
	legQ := railLegsSQLQueryCount.Load() - legBefore
	b.ReportMetric(float64(platQ)/float64(b.N), "plat-queries/op")
	b.ReportMetric(float64(platQ+legQ)/float64(b.N), "sql-queries/op")
}

func TestExpandRailEndsBatchedAndDeterministic(t *testing.T) {
	makeFeed := func(ag string) map[string]string {
		return map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				ag + "," + ag + ",http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"R1," + ag + ",L1,Line 1,1,1155CC,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"R1,ALL,T1,End,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"P1,Parent 1,41.3850,2.1700,1,\n" +
				"P1_V1,Parent 1 V1,41.3850,2.1700,0,P1\n" +
				"P1_V2,Parent 1 V2,41.3851,2.1700,0,P1\n" +
				"P1_V3,Parent 1 V3,41.3852,2.1700,0,P1\n" +
				"P2,Parent 2,41.3900,2.1700,1,\n" +
				"P2_V1,Parent 2 V1,41.3900,2.1700,0,P2\n" +
				"P2_V2,Parent 2 V2,41.3901,2.1700,0,P2\n" +
				"SOLO,Solo Stop,41.3950,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T1,10:00:00,10:00:00,P1_V1,1\n" +
				"T1,10:10:00,10:10:00,P2_V1,2\n" +
				"T1,10:20:00,10:20:00,SOLO,3\n",
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20260101,20261231\n",
		}
	}
	k, _ := setupMultiAgencyRailPlanEnv(t, map[string]map[string]string{
		"renfe_rodalies": makeFeed("renfe_rodalies"),
		"fgc":            makeFeed("fgc"),
	})

	// 8 candidate stops across 2 agencies (4 per agency):
	// - P1_V1 (WalkM 180) and P1_V2 (WalkM 90) share parent station P1 -> P1_V2 must win for P1_V1, P1_V2, P1_V3.
	// - P2_V2 (WalkM 120) and P2_V1 (WalkM 120) share parent station P2 with equal WalkM -> P2_V1 must win by StopID.
	// - FGC uses parent station P1 directly + P2_V2 + P2_V1 + SOLO.
	ends := map[string]railEnd{
		"renfe_rodalies\x00P1_V1": {Agency: "renfe_rodalies", StopID: "P1_V1", Name: "P1 V1", WalkM: 180},
		"renfe_rodalies\x00P1_V2": {Agency: "renfe_rodalies", StopID: "P1_V2", Name: "P1 V2", WalkM: 90},
		"renfe_rodalies\x00P2_V2": {Agency: "renfe_rodalies", StopID: "P2_V2", Name: "P2 V2", WalkM: 120},
		"renfe_rodalies\x00P2_V1": {Agency: "renfe_rodalies", StopID: "P2_V1", Name: "P2 V1", WalkM: 120},
		"fgc\x00P1":               {Agency: "fgc", StopID: "P1", Name: "Parent 1", WalkM: 50},
		"fgc\x00P2_V2":            {Agency: "fgc", StopID: "P2_V2", Name: "P2 V2", WalkM: 110},
		"fgc\x00P2_V1":            {Agency: "fgc", StopID: "P2_V1", Name: "P2 V1", WalkM: 110},
		"fgc\x00SOLO":             {Agency: "fgc", StopID: "SOLO", Name: "Solo", WalkM: 200},
	}

	before := railPlatformQueryCount.Load()
	byAg := map[string][]string{}
	for _, e := range ends {
		byAg[e.Agency] = append(byAg[e.Agency], e.StopID)
	}
	groupsByAgency := make(map[string]map[string][]string, len(byAg))
	for ag, stops := range byAg {
		tt, err := k.railTT.get(ag)
		if err != nil {
			t.Fatalf("railTT.get(%s): %v", ag, err)
		}
		groups, err := tt.stationPlatformGroups(context.Background(), stops)
		if err != nil {
			t.Fatalf("stationPlatformGroups(%s): %v", ag, err)
		}
		groupsByAgency[ag] = groups
	}
	got := buildExpandedRailEnds(ends, groupsByAgency)
	queries := railPlatformQueryCount.Load() - before

	if queries > 2 {
		t.Fatalf("expandRailEnds issued %d platform queries for 2 agencies (8 stops); want <= 2 (one batched query per agency)", queries)
	}
	if queries != 2 {
		t.Fatalf("expected exactly 2 batched platform queries (1 per agency), got %d", queries)
	}

	// Verify deterministic winner for shared parent station P1 (lower WalkM wins).
	for _, plat := range []string{"P1_V1", "P1_V2", "P1_V3"} {
		e, ok := got["renfe_rodalies\x00"+plat]
		if !ok {
			t.Fatalf("missing expanded platform renfe_rodalies:%s", plat)
		}
		if e.StopID != "P1_V2" || e.WalkM != 90 {
			t.Errorf("renfe_rodalies:%s mapped to (%s, WalkM=%.0f), want (P1_V2, WalkM=90)", plat, e.StopID, e.WalkM)
		}
	}

	// Verify deterministic tie-break for shared parent station P2 (equal WalkM -> lower StopID wins).
	for _, ag := range []string{"renfe_rodalies", "fgc"} {
		for _, plat := range []string{"P2_V1", "P2_V2"} {
			e, ok := got[ag+"\x00"+plat]
			if !ok {
				t.Fatalf("missing expanded platform %s:%s", ag, plat)
			}
			if e.StopID != "P2_V1" {
				t.Errorf("%s:%s mapped to %s, want P2_V1 (lower StopID tie-breaker)", ag, plat, e.StopID)
			}
		}
	}

	// Verify parent station seed on FGC expands to all child platforms and SOLO stays mapped.
	for _, plat := range []string{"P1", "P1_V1", "P1_V2", "P1_V3"} {
		e, ok := got["fgc\x00"+plat]
		if !ok || e.StopID != "P1" {
			t.Errorf("fgc:%s expected mapping to P1, got ok=%v end=%+v", plat, ok, e)
		}
	}
	if e, ok := got["fgc\x00SOLO"]; !ok || e.StopID != "SOLO" {
		t.Errorf("fgc:SOLO expected mapping to SOLO, got ok=%v end=%+v", ok, e)
	}
}

func TestRailPlanOpMultiAgency(t *testing.T) {
	t.Run("concurrent_6_agencies_deterministic_and_bounded_platform_queries", func(t *testing.T) {
		feeds, _ := buildSyntheticMultiAgencyFeeds(20)
		k, _ := setupMultiAgencyRailPlanEnv(t, feeds)
		depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		args := O(
			"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)

		before := railPlatformQueryCount.Load()
		res1, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp run 1: %v", err)
		}
		queries := railPlatformQueryCount.Load() - before
		if queries > 12 {
			t.Fatalf("railPlanOp issued %d platform queries across 6 agencies, want <= 12", queries)
		}

		res2, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp run 2: %v", err)
		}
		itins1, _ := res1.(*Obj).Get("itineraries").([]any)
		itins2, _ := res2.(*Obj).Get("itineraries").([]any)
		if len(itins1) == 0 {
			t.Fatal("expected >= 1 multi-agency itinerary, got 0")
		}
		if len(itins1) != len(itins2) {
			t.Fatalf("non-deterministic itinerary count: %d vs %d", len(itins1), len(itins2))
		}
		for i := range itins1 {
			id1 := itins1[i].(*Obj).Str("id")
			id2 := itins2[i].(*Obj).Str("id")
			if id1 != id2 {
				t.Errorf("itinerary[%d] non-deterministic: %q vs %q", i, id1, id2)
			}
		}
	})

	t.Run("multi_agency_bridge_3leg_runMid", func(t *testing.T) {
		// Leg 1 (renfe_rodalies): ORIG -> HUB1 (10:10 -> 10:30)
		// Leg 2 (amb bridge):     HUB1_B (~30m from HUB1) -> HUB2_B (10:40 -> 11:10)
		// Leg 3 (fgc):            HUB2 (~30m from HUB2_B) -> DEST (11:20 -> 11:45)
		feeds := map[string]map[string]string{
			"renfe_rodalies": {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nRENFE,Renfe,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nR1,RENFE,R1,Orig - Hub1,2,0072CE,FFFFFF\n",
				"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nR1,ALL,t_r1,Hub1,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"ORIG,Estacio Origen,41.3600,2.1000,0,\n" +
					"HUB1,Intercanviador Un,41.4000,2.1700,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					"t_r1,10:10:00,10:10:00,ORIG,1\n" +
					"t_r1,10:30:00,10:30:00,HUB1,2\n",
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
			},
			ambAgencyID: {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nAMB,AMB,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nB1,AMB,B1,Hub1 - Hub2,3,FFCC00,000000\n",
				"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nB1,ALL,t_b1,Hub2,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"HUB1_B,Bus Hub1,41.4002,2.1700,0,\n" +
					"HUB2_B,Bus Hub2,41.4502,2.2200,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					"t_b1,10:40:00,10:40:00,HUB1_B,1\n" +
					"t_b1,11:10:00,11:10:00,HUB2_B,2\n",
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
			},
			"fgc": {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nFGC,FGC,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nS1,FGC,S1,Hub2 - Dest,1,009900,FFFFFF\n",
				"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nS1,ALL,t_s1,Dest,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"HUB2,Intercanviador Dos,41.4500,2.2200,0,\n" +
					"DEST,Estacio Desti,41.5000,2.2500,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					"t_s1,11:20:00,11:20:00,HUB2,1\n" +
					"t_s1,11:45:00,11:45:00,DEST,2\n",
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
			},
		}
		k, _ := setupMultiAgencyRailPlanEnv(t, feeds)
		depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		args := O(
			"from", O("typed", "Estacio Origen", "name", "Estacio Origen", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Desti", "name", "Estacio Desti", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp bridge: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) != 1 {
			t.Fatalf("expected 1 two-transfer bridge itinerary, got %d: %+v", len(itins), itins)
		}
		if got := itins[0].(*Obj).Num("transfersCount"); got != 2 {
			t.Fatalf("expected transfersCount=2, got %v", got)
		}
	})

	t.Run("extended_window_fallback_reuses_platform_expansion", func(t *testing.T) {
		feeds, _ := buildSyntheticMultiAgencyFeeds(10)
		k, _ := setupMultiAgencyRailPlanEnv(t, feeds)
		// 23:30 CEST: no trains in standard 4h/8h window (until 03:30), triggers 12h/16h fallback to 06:00 trains.
		lateDepart := time.Date(2026, 5, 12, 23, 30, 0, 0, madrid).Unix()
		args := O(
			"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(lateDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)

		before := railPlatformQueryCount.Load()
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp extended window: %v", err)
		}
		queries := railPlatformQueryCount.Load() - before
		if queries > 12 {
			t.Fatalf("extended-window railPlanOp issued %d platform queries, want <= 12 (fallback must reuse cached platforms)", queries)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) == 0 {
			t.Fatal("expected >= 1 itinerary from 12h/16h extended-window fallback, got 0")
		}
	})

	t.Run("fail_fast_cancellation_on_query_error", func(t *testing.T) {
		feeds, _ := buildSyntheticMultiAgencyFeeds(10)
		k, dir := setupMultiAgencyRailPlanEnv(t, feeds)
		// Replace one agency's SQLite file with an empty file (valid open, missing schema -> SQL error)
		// with a newer modtime so railTimetables.get opens it.
		corruptPath := filepath.Join(dir, "fgc.db")
		if err := os.WriteFile(corruptPath, []byte("not a valid sqlite database"), 0o600); err != nil {
			t.Fatalf("write corrupt db: %v", err)
		}
		future := time.Now().Add(2 * time.Second)
		_ = os.Chtimes(corruptPath, future, future)

		depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		args := O(
			"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		if _, err := k.railPlanOp(context.Background(), args); err == nil {
			t.Fatal("expected error from corrupt agency SQLite database, got nil")
		}
	})

	t.Run("canceled_context_returns_error", func(t *testing.T) {
		feeds, _ := buildSyntheticMultiAgencyFeeds(10)
		k, _ := setupMultiAgencyRailPlanEnv(t, feeds)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		depart := time.Date(2026, 5, 12, 10, 0, 0, 0, madrid).Unix()
		args := O(
			"from", O("name", "Origin Point", "lat", 41.3845, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "Dest Point", "lat", 41.4295, "lon", 2.1700, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		if _, err := k.railPlanOp(ctx, args); err == nil {
			t.Fatal("expected error for canceled context, got nil")
		}
	})
}

// railLegsQueryBaselineIN executes the pre-UNION-ALL single-SELECT IN (...)
// query with COALESCE projections for equivalence testing and benchmarking.
func railLegsQueryBaselineIN(ctx context.Context, tt *rtTimetable, agency string, ids []string, leaving bool, from, to int64) ([]railLeg, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	runPass := func(ignoreDateBounds bool) ([]railLeg, error) {
		var out []railLeg
		start := time.Unix(from, 0).In(madrid)
		endT := time.Unix(to, 0).In(madrid)
		days := []int{1, 0}
		if endT.Year() != start.Year() || endT.Month() != start.Month() || endT.Day() != start.Day() {
			days = append(days, -1)
		}
		for _, back := range days {
			day := time.Date(start.Year(), start.Month(), start.Day()-back, 12, 0, 0, 0, madrid)
			date := day.Format("20060102")
			ref, err := gtfsServiceDayRef(date)
			if err != nil {
				return nil, err
			}
			lo, hi := from-ref.Unix(), to-ref.Unix()
			col := gtfsWeekdayColumn[day.Weekday()]
			anchor, other, timeCol, cmp := "a", "b", "a.departure_sec", "b.stop_sequence > a.stop_sequence"
			if !leaving {
				anchor, other, timeCol, cmp = "b", "a", "b.arrival_sec", "a.stop_sequence < b.stop_sequence"
			}
			activeCTE := `SELECT service_id FROM calendar WHERE start_date <= ? AND end_date >= ? AND ` + col + ` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2`
			var args []any
			if ignoreDateBounds {
				activeCTE = `SELECT service_id FROM calendar WHERE ` + col + ` = 1`
			} else {
				args = append(args, date, date, date, date)
			}
			for _, id := range ids {
				args = append(args, id)
			}
			args = append(args, lo, hi)
			q := `WITH active(service_id) AS (
		    ` + activeCTE + `
		  )
		  SELECT ` + anchor + `.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		      a.stop_id, COALESCE(sa.name, a.stop_id), COALESCE(NULLIF(sa.parent_station, ''), a.stop_id), COALESCE(sa.lat, 0), COALESCE(sa.lon, 0),
		      COALESCE(a.departure_sec, a.arrival_sec),
		      b.stop_id, COALESCE(sb.name, b.stop_id), COALESCE(NULLIF(sb.parent_station, ''), b.stop_id), COALESCE(sb.lat, 0), COALESCE(sb.lon, 0),
		      COALESCE(b.arrival_sec, b.departure_sec),
		      b.stop_sequence - a.stop_sequence
		    FROM stop_times ` + anchor + `
		    JOIN trips tr ON tr.trip_id = ` + anchor + `.trip_id
		    JOIN routes r ON r.route_id = tr.route_id
		    JOIN stop_times ` + other + ` ON ` + other + `.trip_id = ` + anchor + `.trip_id AND ` + cmp + `
		    LEFT JOIN stops sa ON sa.stop_id = a.stop_id
		    LEFT JOIN stops sb ON sb.stop_id = b.stop_id
		   WHERE ` + anchor + `.stop_id IN (` + marks + `)
		     AND tr.service_id IN (SELECT service_id FROM active)
		     AND ` + timeCol + ` BETWEEN ? AND ?
		   ORDER BY ` + timeCol + ` ASC
		   LIMIT 20000`
			rows, err := tt.db.QueryContext(ctx, q, args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var l railLeg
				var bsec, asec sql.NullInt64
				if err := rows.Scan(&l.Trip, &l.Line, &l.Headsign, &l.Dir,
					&l.BoardStop, &l.BoardName, &l.BoardKey, &l.BoardLat, &l.BoardLon, &bsec,
					&l.AlightStop, &l.AlightName, &l.AlightKey, &l.AlightLat, &l.AlightLon, &asec, &l.Stops); err != nil {
					rows.Close()
					return nil, err
				}
				if !bsec.Valid || !asec.Valid {
					continue
				}
				l.Agency = agency
				l.BoardKey, l.AlightKey = agency+":"+l.BoardKey, agency+":"+l.AlightKey
				l.Board, l.Alight = ref.Unix()+bsec.Int64, ref.Unix()+asec.Int64
				out = append(out, l)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	out, err := runPass(false)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		fb, ferr := runPass(true)
		if ferr == nil && len(fb) > 0 {
			out = fb
		}
	}
	return out, nil
}

func sortRailLegsCanonical(legs []railLeg) []railLeg {
	cp := append([]railLeg(nil), legs...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Board != cp[j].Board {
			return cp[i].Board < cp[j].Board
		}
		if cp[i].Alight != cp[j].Alight {
			return cp[i].Alight < cp[j].Alight
		}
		if cp[i].Trip != cp[j].Trip {
			return cp[i].Trip < cp[j].Trip
		}
		if cp[i].BoardStop != cp[j].BoardStop {
			return cp[i].BoardStop < cp[j].BoardStop
		}
		return cp[i].AlightStop < cp[j].AlightStop
	})
	return cp
}

// buildMultiStopRailTimetable creates a GTFS SQLite timetable directly with
// numStops anchor stops, tripsPerStop trips touching each anchor stop, and
// stopsPerTrip stops per trip.
func buildMultiStopRailTimetable(tb testing.TB, numStops, tripsPerStop, stopsPerTrip int) *rtTimetable {
	tb.Helper()
	dbPath := filepath.Join(tb.TempDir(), "multistop.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		tb.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(gtfsSchema); err != nil {
		db.Close()
		tb.Fatalf("exec schema: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		tb.Fatalf("begin tx: %v", err)
	}
	if _, err := tx.Exec(`INSERT INTO agencies VALUES ('ag','ag','Test','http://example.com','Europe/Madrid')`); err != nil {
		tb.Fatalf("insert agency: %v", err)
	}
	if _, err := tx.Exec(`INSERT INTO routes VALUES ('ag','R1','ag','R1','Line 1',2,'0055AA','FFFFFF')`); err != nil {
		tb.Fatalf("insert route: %v", err)
	}
	if _, err := tx.Exec(`INSERT INTO calendar VALUES ('ag','ALL',1,1,1,1,1,1,1,'20260101','20261231')`); err != nil {
		tb.Fatalf("insert calendar: %v", err)
	}

	stopStmt, err := tx.Prepare(`INSERT INTO stops VALUES ('ag',?,?,?, ?,0,'','','')`)
	if err != nil {
		tb.Fatalf("prepare stops: %v", err)
	}
	for s := 0; s < numStops; s++ {
		if _, err := stopStmt.Exec(fmt.Sprintf("S%d", s), fmt.Sprintf("Stop %d", s), 41.38+float64(s)*0.001, 2.17); err != nil {
			tb.Fatalf("insert stop: %v", err)
		}
	}
	for k := 0; k < stopsPerTrip; k++ {
		if _, err := stopStmt.Exec(fmt.Sprintf("D%d", k), fmt.Sprintf("Down %d", k), 41.45+float64(k)*0.001, 2.20); err != nil {
			tb.Fatalf("insert down stop: %v", err)
		}
	}
	stopStmt.Close()

	tripStmt, err := tx.Prepare(`INSERT INTO trips VALUES ('ag',?,'R1','ALL','Dest',0,'',?,?)`)
	if err != nil {
		tb.Fatalf("prepare trips: %v", err)
	}
	stStmt, err := tx.Prepare(`INSERT INTO stop_times VALUES ('ag',?,?,?,?,?)`)
	if err != nil {
		tb.Fatalf("prepare stop_times: %v", err)
	}

	// Interleave departure/arrival times across stops so multi-stop merging is exercised.
	for s := 0; s < numStops; s++ {
		for ti := 0; ti < tripsPerStop; ti++ {
			tid := fmt.Sprintf("T_%d_%d", s, ti)
			if _, err := tripStmt.Exec(tid, stopsPerTrip, stopsPerTrip); err != nil {
				tb.Fatalf("insert trip: %v", err)
			}
			// Spread trips across 08:00..18:00 (36000s), offset by stop index.
			// Place S<s> at seq 1 (anchor for leaving=true) and S<(s+1)%numStops> at
			// seq stopsPerTrip (anchor for leaving=false).
			base := 8*3600 + ti*(36000/max(tripsPerStop, 1)) + (s%17)*7
			for seq := 1; seq <= stopsPerTrip; seq++ {
				sec := base + (seq-1)*120
				var sid string
				switch seq {
				case 1:
					sid = fmt.Sprintf("S%d", s)
				case stopsPerTrip:
					sid = fmt.Sprintf("S%d", (s+1)%numStops)
				default:
					sid = fmt.Sprintf("D%d", seq-2)
				}
				if _, err := stStmt.Exec(tid, seq, sid, sec, sec); err != nil {
					tb.Fatalf("insert stop_time: %v", err)
				}
			}
		}
	}
	tripStmt.Close()
	stStmt.Close()

	if err := tx.Commit(); err != nil {
		db.Close()
		tb.Fatalf("commit: %v", err)
	}
	if _, err := db.Exec(gtfsIndexes); err != nil {
		db.Close()
		tb.Fatalf("exec indexes: %v", err)
	}
	if _, err := db.Exec(`ANALYZE`); err != nil {
		db.Close()
		tb.Fatalf("analyze: %v", err)
	}
	db.Close()

	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		tb.Fatalf("openRtTimetable: %v", err)
	}
	tb.Cleanup(func() { tt.db.Close() })
	return tt
}

func TestRailLegsQueryWithPlatformsUnionAll(t *testing.T) {
	ctx := context.Background()
	from := time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix()
	to := time.Date(2026, 5, 12, 18, 0, 0, 0, madrid).Unix()

	t.Run("matches_baseline_across_stop_counts_and_duplicates", func(t *testing.T) {
		tt := buildMultiStopRailTimetable(t, 68, 4, 5)
		manyStops := make([]string, 66)
		for i := range manyStops {
			manyStops[i] = fmt.Sprintf("S%d", i)
		}
		cases := []struct {
			name string
			ids  []string
		}{
			{"single_stop", []string{"S0"}},
			{"five_stops_union_all", []string{"S0", "S1", "S2", "S3", "S4"}},
			{"duplicate_stops_deduped", []string{"S0", "S2", "S0", "S1", "S2", "S1"}},
			{"above_64_fallback_in", manyStops},
		}
		for _, tc := range cases {
			for _, leaving := range []bool{true, false} {
				name := fmt.Sprintf("%s/leaving=%v", tc.name, leaving)
				t.Run(name, func(t *testing.T) {
					beforeQ := railLegsSQLQueryCount.Load()
					got, err := tt.railLegsQueryWithPlatforms(ctx, "renfe", tc.ids, leaving, from, to)
					if err != nil {
						t.Fatalf("railLegsQueryWithPlatforms: %v", err)
					}
					sqlQueries := railLegsSQLQueryCount.Load() - beforeQ
					// Same-day window queries 2 service days (yesterday + today): 1 SQL query per service day.
					if sqlQueries != 2 {
						t.Fatalf("expected 2 SQL queries (1 per service day), got %d", sqlQueries)
					}
					want, err := railLegsQueryBaselineIN(ctx, tt, "renfe", tc.ids, leaving, from, to)
					if err != nil {
						t.Fatalf("railLegsQueryBaselineIN: %v", err)
					}
					if len(got) == 0 {
						t.Fatal("expected non-empty legs")
					}
					gotSorted := sortRailLegsCanonical(got)
					wantSorted := sortRailLegsCanonical(want)
					if !reflect.DeepEqual(gotSorted, wantSorted) {
						t.Fatalf("legs mismatch: got %d, want %d", len(gotSorted), len(wantSorted))
					}
				})
			}
		}
	})

	t.Run("chronological_order_under_limit_20000", func(t *testing.T) {
		// 5 stops * 250 trips * 19 leg pairs per trip = 23,750 legs > LIMIT 20000.
		tt := buildMultiStopRailTimetable(t, 5, 250, 20)
		ids := []string{"S0", "S1", "S2", "S3", "S4"}
		for _, leaving := range []bool{true, false} {
			leaving := leaving
			t.Run(fmt.Sprintf("leaving=%v", leaving), func(t *testing.T) {
				t.Parallel()
				got, err := tt.railLegsQueryWithPlatforms(ctx, "renfe", ids, leaving, from, to)
				if err != nil {
					t.Fatalf("railLegsQueryWithPlatforms: %v", err)
				}
				if len(got) != 20000 {
					t.Fatalf("expected LIMIT 20000 legs, got %d", len(got))
				}
				want, err := railLegsQueryBaselineIN(ctx, tt, "renfe", ids, leaving, from, to)
				if err != nil {
					t.Fatalf("railLegsQueryBaselineIN: %v", err)
				}
				if len(want) != 20000 {
					t.Fatalf("expected baseline LIMIT 20000 legs, got %d", len(want))
				}

				legTime := func(l railLeg) int64 {
					if leaving {
						return l.Board
					}
					return l.Alight
				}
				for i := 1; i < len(got); i++ {
					if legTime(got[i-1]) > legTime(got[i]) {
						t.Fatalf("out-of-order leg at index %d: %d > %d", i, legTime(got[i-1]), legTime(got[i]))
					}
				}
				cutoffGot := legTime(got[len(got)-1])
				cutoffWant := legTime(want[len(want)-1])
				if cutoffGot != cutoffWant {
					t.Fatalf("cutoff timestamp mismatch: got %d, want %d", cutoffGot, cutoffWant)
				}
				// Every leg strictly before the cutoff timestamp must match identically.
				var gotBefore, wantBefore []railLeg
				for _, l := range got {
					if legTime(l) < cutoffGot {
						gotBefore = append(gotBefore, l)
					}
				}
				for _, l := range want {
					if legTime(l) < cutoffWant {
						wantBefore = append(wantBefore, l)
					}
				}
				if !reflect.DeepEqual(sortRailLegsCanonical(gotBefore), sortRailLegsCanonical(wantBefore)) {
					t.Fatalf("legs before cutoff %d mismatch: got %d, want %d", cutoffGot, len(gotBefore), len(wantBefore))
				}
			})
		}
	})
}

func BenchmarkRailLegsMultiStop(b *testing.B) {
	// 20 stops * 150 trips * 20 stops/trip = 60,000 stop_times rows;
	// 20 stops * 150 trips * 19 pairs = 57,000 candidate legs (> LIMIT 20000).
	tt := buildMultiStopRailTimetable(b, 20, 150, 20)
	ctx := context.Background()
	from := time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix()
	to := time.Date(2026, 5, 12, 18, 0, 0, 0, madrid).Unix()

	for _, nStops := range []int{1, 5, 20} {
		ids := make([]string, nStops)
		for i := range ids {
			ids[i] = fmt.Sprintf("S%d", i)
		}
		for _, leaving := range []bool{true, false} {
			b.Run(fmt.Sprintf("stops=%d/leaving=%v/union_all", nStops, leaving), func(b *testing.B) {
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					ls, err := tt.railLegsQueryWithPlatforms(ctx, "renfe", ids, leaving, from, to)
					if err != nil {
						b.Fatalf("railLegsQueryWithPlatforms: %v", err)
					}
					if len(ls) == 0 {
						b.Fatal("expected non-empty legs")
					}
				}
			})
			b.Run(fmt.Sprintf("stops=%d/leaving=%v/baseline_in", nStops, leaving), func(b *testing.B) {
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					ls, err := railLegsQueryBaselineIN(ctx, tt, "renfe", ids, leaving, from, to)
					if err != nil {
						b.Fatalf("railLegsQueryBaselineIN: %v", err)
					}
					if len(ls) == 0 {
						b.Fatal("expected non-empty legs")
					}
				}
			})
		}
	}
}

func TestCombineRailLegs3GuardsAndEdgeCases(t *testing.T) {
	const t0 = int64(1_800_000_000)
	leg := func(agency, trip, line, from, fromKey, to, toKey string, board, alight int64, blat, blon, alat, alon float64) railLeg {
		return railLeg{
			Agency: agency, Trip: trip, Line: line, Dir: 0,
			BoardStop: from, BoardKey: fromKey, BoardName: from,
			AlightStop: to, AlightKey: toKey, AlightName: to,
			BoardLat: blat, BoardLon: blon, AlightLat: alat, AlightLon: alon,
			Board: board, Alight: alight, Stops: 3,
		}
	}
	origins := map[string]railEnd{"renfe\x00A": {Agency: "renfe", StopID: "A", Name: "Stop A", Lat: 41.50, Lon: 2.40}}
	dests := map[string]railEnd{"renfe\x00D": {Agency: "renfe", StopID: "D", Name: "Stop D", Lat: 41.60, Lon: 2.50}}

	// 1. Empty slice guards.
	sampleLeg := leg("renfe", "t1", "R1", "A", "renfe:A", "B", "renfe:B", t0+600, t0+1200, 41.50, 2.40, 41.53, 2.43)
	if got := combineRailLegs3(nil, []railLeg{sampleLeg}, []railLeg{sampleLeg}, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); got != nil {
		t.Fatalf("empty first = %+v, want nil", got)
	}
	if got := combineRailLegs3([]railLeg{sampleLeg}, nil, []railLeg{sampleLeg}, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); got != nil {
		t.Fatalf("empty middle = %+v, want nil", got)
	}
	if got := combineRailLegs3([]railLeg{sampleLeg}, []railLeg{sampleLeg}, nil, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); got != nil {
		t.Fatalf("empty second = %+v, want nil", got)
	}

	// 2. Unmatched second destinations -> len(secGroups) == 0.
	unmatchedSec := []railLeg{leg("renfe", "s_bad", "R3", "C", "renfe:C", "Z", "renfe:Z", t0+4000, t0+5000, 41.56, 2.46, 41.70, 2.60)}
	if got := combineRailLegs3([]railLeg{sampleLeg}, []railLeg{sampleLeg}, unmatchedSec, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); got != nil {
		t.Fatalf("unmatched second = %+v, want nil", got)
	}

	// 3. Duplicate trip between middle and second (and unreachable middle) -> len(tailsByKey) == 0.
	secSameTrip := []railLeg{leg("renfe", "dupTrip", "R3", "C", "renfe:C", "D", "renfe:D", t0+4000, t0+5000, 41.56, 2.46, 41.60, 2.50)}
	midSameTrip := []railLeg{leg("bus", "dupTrip", "B1", "B", "bus:B", "C", "bus:C", t0+1800, t0+3000, 41.53, 2.43, 41.56, 2.46)}
	if got := combineRailLegs3([]railLeg{sampleLeg}, midSameTrip, secSameTrip, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest"); got != nil {
		t.Fatalf("duplicate middle/second trip = %+v, want nil", got)
	}

	// 4. Multiple middle tails with equal boardAt, unknown origin leg, g.key == f.BoardKey, and duplicate first/middle/second trips.
	first := []railLeg{
		// Unknown origin (not in origins map) -> skipped.
		leg("renfe", "f_unk", "R1", "UNKNOWN", "renfe:UNKNOWN", "B", "renfe:B", t0+600, t0+1200, 41.50, 2.40, 41.53, 2.43),
		// Valid first leg sharing trip ID with one middle leg and one second leg.
		leg("renfe", "t_first", "R1", "A", "renfe:A", "B", "renfe:B", t0+600, t0+1200, 41.50, 2.40, 41.53, 2.43),
	}
	middle := []railLeg{
		// BoardKey == f.BoardKey ("renfe:A") -> skipped in first->middle loop.
		leg("renfe", "m_loop", "R2", "A", "renfe:A", "C", "renfe:C", t0+1800, t0+3000, 41.53, 2.43, 41.56, 2.46),
		// Same trip as first -> skipped.
		leg("bus", "t_first", "B1", "B", "bus:B", "C", "bus:C", t0+1800, t0+2900, 41.53, 2.43, 41.56, 2.46),
		// Two valid middle legs with identical boardAt (exercises equal-boardAt sort branch).
		leg("bus", "m_ok1", "B1", "B", "bus:B", "C", "bus:C", t0+1800, t0+3100, 41.53, 2.43, 41.56, 2.46),
		leg("bus", "m_ok2", "B2", "B", "bus:B", "C", "bus:C", t0+1800, t0+3000, 41.53, 2.43, 41.56, 2.46),
	}
	second := []railLeg{
		leg("renfe", "s_ok", "R3", "C", "renfe:C", "D", "renfe:D", t0+3600, t0+4600, 41.56, 2.46, 41.60, 2.50),
	}
	got := combineRailLegs3(first, middle, second, origins, dests, t0, 80, railDefaultMaxWalkM, "fastest")
	if len(got) != 1 || got[0].Legs[1].Trip == "t_first" {
		t.Fatalf("expected 1 valid 3-leg itin not reusing t_first, got %+v", got)
	}
}

func TestRailLegsQueryWithPlatformsAndPlatformHelpersEdgeCases(t *testing.T) {
	tt := buildMultiStopRailTimetable(t, 3, 2, 3)
	ctx := context.Background()
	from := time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix()
	to := time.Date(2026, 5, 12, 12, 0, 0, 0, madrid).Unix()

	// Empty inputs return (nil, nil).
	if ls, err := tt.railLegsQueryWithPlatforms(ctx, "renfe", nil, true, from, to); ls != nil || err != nil {
		t.Fatalf("empty ids = (%v, %v), want (nil, nil)", ls, err)
	}
	if ps, err := tt.stationPlatforms(ctx, nil); ps != nil || err != nil {
		t.Fatalf("stationPlatforms(nil) = (%v, %v), want (nil, nil)", ps, err)
	}
	if gs, err := tt.stationPlatformGroups(ctx, nil); gs != nil || err != nil {
		t.Fatalf("stationPlatformGroups(nil) = (%v, %v), want (nil, nil)", gs, err)
	}
	if flat := flattenPlatformGroups(nil); flat != nil {
		t.Fatalf("flattenPlatformGroups(nil) = %v, want nil", flat)
	}

	// Create a writable SQLite timetable with a NULL departure_sec/arrival_sec row to exercise !bsec.Valid || !asec.Valid skip.
	rwDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	t.Cleanup(func() { _ = rwDB.Close() })
	schema := `
		CREATE TABLE routes (route_id TEXT PRIMARY KEY, short_name TEXT, long_name TEXT, route_type INTEGER, color TEXT, text_color TEXT);
		CREATE TABLE stops (stop_id TEXT PRIMARY KEY, name TEXT, lat REAL, lon REAL, parent_station TEXT, stop_code TEXT, zone_id TEXT);
		CREATE TABLE calendar (service_id TEXT PRIMARY KEY, monday INT, tuesday INT, wednesday INT, thursday INT, friday INT, saturday INT, sunday INT, start_date TEXT, end_date TEXT);
		CREATE TABLE calendar_dates (service_id TEXT, date TEXT, exception_type INT);
		CREATE TABLE trips (trip_id TEXT PRIMARY KEY, route_id TEXT, service_id TEXT, direction_id INT, headsign TEXT, shape_id TEXT);
		CREATE TABLE stop_times (trip_id TEXT, stop_id TEXT, stop_sequence INT, arrival_sec INT, departure_sec INT);
		INSERT INTO routes VALUES ('R1', 'R1', 'Line 1', 2, '', '');
		INSERT INTO stops VALUES ('S0', 'Stop 0', 41.50, 2.40, '', '', ''), ('S1', 'Stop 1', 41.51, 2.41, '', '', '');
		INSERT INTO calendar VALUES ('S1', 1, 1, 1, 1, 1, 1, 1, '20260101', '20261231');
		INSERT INTO trips VALUES ('t_null', 'R1', 'S1', 0, 'NullTrip', ''), ('t_ok', 'R1', 'S1', 0, 'OkTrip', '');
		INSERT INTO stop_times VALUES ('t_null', 'S0', 1, NULL, NULL), ('t_null', 'S1', 2, 30000, 30000);
		INSERT INTO stop_times VALUES ('t_ok', 'S0', 1, 29000, 29000), ('t_ok', 'S1', 2, 30000, 30000);
	`
	if _, err := rwDB.Exec(schema); err != nil {
		t.Fatalf("init memory sqlite: %v", err)
	}
	rwTT := &rtTimetable{db: rwDB}
	ls, err := rwTT.railLegsQueryWithPlatforms(ctx, "renfe", []string{"S0", "S0"}, true, from, to)
	if err != nil || len(ls) == 0 {
		t.Fatalf("railLegsQueryWithPlatforms with null row = (%d, %v), want >0 and nil err", len(ls), err)
	}

	// Canceled context returns error from QueryContext.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tt.railLegsQueryWithPlatforms(cctx, "renfe", []string{"S0"}, true, from, to); err == nil {
		t.Fatal("expected error on canceled context in railLegsQueryWithPlatforms")
	}
	if _, err := tt.stationPlatforms(cctx, []string{"S0"}); err == nil {
		t.Fatal("expected error on canceled context in stationPlatforms")
	}
	if _, err := tt.stationPlatformGroups(cctx, []string{"S0"}); err == nil {
		t.Fatal("expected error on canceled context in stationPlatformGroups")
	}
}

func TestRailEndsForNamedAndSpatialHubCaps(t *testing.T) {
	// Seed >6 operators around a synthetic point (41.5500, 2.4500) so operator cap (>6),
	// named 5-agency cap, duplicate-agency skip, bus perOp=2 + hub inclusion, and tie-breaks are all exercised.
	ops := []string{"renfe_rodalies", "fgc", tmbAgencyID, tramTbxAgencyID, tramTbsAgencyID, ambAgencyID, gencatBusAgencyID}
	for idx, ag := range ops {
		latOffset := 0.0
		if ag == gencatBusAgencyID {
			// Give gencat_bus a strictly larger minWalk than amb so the 6-operator cap
			// deterministically keeps amb (rank 3, minWalk=0) and drops gencat_bus
			// regardless of map iteration order in railEndsFor.
			latOffset = 0.0004
		}
		stops := []rtLineStop{
			{ID: ag + "_S1", Name: "Hub Sintètic", Lat: 41.5500 + latOffset, Lon: 2.4500},
			{ID: ag + "_S2", Name: "Hub Sintètic Nord", Lat: 41.5500 + latOffset, Lon: 2.4500}, // exact same coord -> tie-break
			{ID: ag + "_S3", Name: "Parada Petita", Lat: 41.5508 + latOffset, Lon: 2.4500},
			{ID: ag + "_HUB", Name: "Estació Central Bus", Lat: 41.5520 + latOffset, Lon: 2.4500}, // further, served by 3 lines -> bestHubIdx
		}
		lines := []rtRoute{
			{Code: fmt.Sprintf("L%dA", idx), Name: "Line A"},
			{Code: fmt.Sprintf("L%dB", idx), Name: "Line B"},
			{Code: fmt.Sprintf("L%dC", idx), Name: "Line C"},
		}
		profs := map[string]*rtLineProfile{
			lines[0].Code: {Code: lines[0].Code, Directions: []rtLineDirection{{DirectionID: 0, Stops: stops}}},
			lines[1].Code: {Code: lines[1].Code, Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{stops[0], stops[3]}}}},
			lines[2].Code: {Code: lines[2].Code, Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{stops[3]}}}},
		}
		setTestRTCatalogOp(t, ag, &rtCatalogOp{AgencyID: ag, Mode: "rail", Lines: lines, Profiles: profs})
	}

	// 1. Named search caps at 5 distinct agencies and skips duplicate hits per agency.
	named := railEndsFor("Hub Sintètic", 0, 0, false, 2000)
	if len(named) != 5 {
		t.Fatalf("named railEndsFor len = %d, want 5 (capped): %+v", len(named), named)
	}

	// 2. Coordinate search caps at 6 operators and includes the busiest bus hub stop (bestHubIdx).
	coordEnds := railEndsFor("Synthetic Point", 41.5500, 2.4500, true, 1500)
	seenOps := map[string]bool{}
	for _, e := range coordEnds {
		seenOps[e.Agency] = true
	}
	if len(seenOps) > 6 {
		t.Fatalf("expected at most 6 operators, got %d: %v", len(seenOps), seenOps)
	}
	if _, ok := coordEnds[ambAgencyID+"\x00"+ambAgencyID+"_HUB"]; !ok {
		t.Fatalf("expected busiest bus hub %s_HUB to be included via bestHubIdx, got %+v", ambAgencyID, coordEnds)
	}

	// 3. Polar latitude exercises cosLat < 0.1 clamp without panicking.
	polar := railEndsFor("Pole", 89.5, 0.0, true, 1000)
	if len(polar) != 0 {
		t.Fatalf("expected 0 ends near pole, got %d", len(polar))
	}
}

func TestRailPlanOpEdgeAndErrorBranches(t *testing.T) {
	// Seed synthetic catalog with an agency whose SQLite timetable is missing (triggers railTT.get error skip)
	// and another agency whose DB is closed (triggers queryErr propagation).
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "L6", Name: "Synthetic FGC"}},
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "S0", Name: "Origen Sintètic", Lat: 41.500, Lon: 2.400},
						{ID: "S1", Name: "Destí Sintètic", Lat: 41.560, Lon: 2.460},
					},
				}},
			},
		},
	})
	setTestRTCatalogOp(t, "renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "Missing DB Line"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "R_O", Name: "Origen Sintètic", Lat: 41.500, Lon: 2.400},
						{ID: "R_D", Name: "Destí Sintètic", Lat: 41.560, Lon: 2.460},
					},
				}},
			},
		},
	})

	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	tt := buildMultiStopRailTimetable(t, 2, 2, 2)
	// Place a real placeholder file at gtfsTimetablePath("fgc") so railTimetables.get reuses our open handle.
	fgcPath := gtfsTimetablePath("fgc")
	if err := os.MkdirAll(filepath.Dir(fgcPath), 0o755); err != nil {
		t.Fatalf("mkdir fgc path: %v", err)
	}
	if err := os.WriteFile(fgcPath, nil, 0o644); err != nil {
		t.Fatalf("write fgc placeholder: %v", err)
	}
	fi, err := os.Stat(fgcPath)
	if err != nil {
		t.Fatalf("stat fgc placeholder: %v", err)
	}
	pool := &railTimetables{
		open: map[string]*rtTimetable{"fgc": tt},
		mod:  map[string]time.Time{"fgc": fi.ModTime()},
	}
	w := &Worker{railTT: pool}
	depart := float64(time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix())

	// 1. nil ctx, walkingSpeed <= 0 (defaults to 80), direct_only (skips dest railLegsQueryWithPlatforms), missing renfe DB ignored.
	res, err := w.railPlanOp(nil, O(
		"from", O("typed", "Origen Sintètic", "name", "Origen Sintètic"),
		"to", O("typed", "Destí Sintètic", "name", "Destí Sintètic"),
		"departUnix", depart,
		"walkingSpeed", -5.0,
		"preference", "direct_only",
	))
	if err != nil {
		t.Fatalf("railPlanOp direct_only failed: %v", err)
	}
	if resObj, ok := res.(*Obj); !ok || len(resObj.Arr("itineraries")) == 0 {
		t.Fatalf("expected direct_only itineraries, got %v", res)
	}

	// 2. Closed DB propagates queryErr from origin/dest stationPlatformGroups.
	_ = tt.db.Close()
	if _, err := w.railPlanOp(context.Background(), O(
		"from", O("typed", "Origen Sintètic", "name", "Origen Sintètic"),
		"to", O("typed", "Destí Sintètic", "name", "Destí Sintètic"),
		"departUnix", depart,
		"preference", "fastest",
	)); err == nil {
		t.Fatal("expected error from railPlanOp when SQLite DB is closed")
	}
}

func TestRailLegGeometryAndStopsFallbacks(t *testing.T) {
	stopObj := func(id, name string, lat, lon float64) *Obj {
		return O("id", id, "name", name, "lat", lat, "lon", lon)
	}
	pt := func(lat, lon float64) []any { return []any{lat, lon} }

	// 1. Missing agency in rtCatalog -> straight-line fallback.
	inter, poly, est := railLegGeometryAndStops("nonexistent_agency", "L1", "A", "B", 41.50, 2.40, 41.52, 2.42, stopObj, pt)
	if len(inter) != 0 || len(poly) != 2 || !est {
		t.Fatalf("missing agency = (%d, %d, %v), want (0, 2, true)", len(inter), len(poly), est)
	}

	// 2. Nil Profiles map -> straight-line fallback.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{AgencyID: "fgc", Profiles: nil})
	inter, poly, est = railLegGeometryAndStops("fgc", "L6", "A", "B", 41.50, 2.40, 41.52, 2.42, stopObj, pt)
	if len(inter) != 0 || len(poly) != 2 || !est {
		t.Fatalf("nil Profiles = (%d, %d, %v), want (0, 2, true)", len(inter), len(poly), est)
	}

	// 3. Missing lineCode in Profiles -> straight-line fallback.
	setTestRTCatalogOp(t, "fgc", &rtCatalogOp{
		AgencyID: "fgc",
		Profiles: map[string]*rtLineProfile{
			"L6": {
				Code: "L6",
				Directions: []rtLineDirection{
					{
						// Non-monotonic (reversed) geometry: gi > gj triggers stop-to-stop fallback.
						DirectionID: 0,
						Stops: []rtLineStop{
							{ID: "A", Name: "Stop A", Lat: 41.500, Lon: 2.400},
							{ID: "B", Name: "Stop B", Lat: 41.510, Lon: 2.410},
							{ID: "C", Name: "Stop C", Lat: 41.520, Lon: 2.420},
						},
						Geometry: [][2]float64{
							{41.520, 2.420}, // closer to C (index 0)
							{41.510, 2.410},
							{41.500, 2.400}, // closer to A (index 2) => gi=2 > gj=0
						},
					},
				},
			},
		},
	})
	inter, poly, est = railLegGeometryAndStops("fgc", "UNKNOWN", "A", "C", 41.500, 2.400, 41.520, 2.420, stopObj, pt)
	if len(inter) != 0 || len(poly) != 2 || !est {
		t.Fatalf("missing lineCode = (%d, %d, %v), want (0, 2, true)", len(inter), len(poly), est)
	}

	// 4. Non-monotonic geometry (gi > gj) falls back to stop-to-stop polyline with intermediate stop B.
	inter, poly, est = railLegGeometryAndStops("fgc", "L6", "A", "C", 41.500, 2.400, 41.520, 2.420, stopObj, pt)
	if len(inter) != 1 || len(poly) != 3 || !est {
		t.Fatalf("non-monotonic fallback = (inter=%d, poly=%d, est=%v), want (1, 3, true)", len(inter), len(poly), est)
	}

	// 5. Reversed stops (bi >= ai) skips direction and returns straight-line fallback.
	inter, poly, est = railLegGeometryAndStops("fgc", "L6", "C", "A", 41.520, 2.420, 41.500, 2.400, stopObj, pt)
	if len(inter) != 0 || len(poly) != 2 || !est {
		t.Fatalf("reversed stops = (inter=%d, poly=%d, est=%v), want (0, 2, true)", len(inter), len(poly), est)
	}
}

func TestRailPlanLookbackSec(t *testing.T) {
	const now = int64(1_800_000_000)
	cases := []struct {
		name   string
		depart int64
		want   int64
	}{
		{"now", now, int64(railDepLookbackSec)},
		{"lower_bound", now - railDepLookbackSec, int64(railDepLookbackSec)},
		{"upper_bound", now + railDepLookbackSec, int64(railDepLookbackSec)},
		{"before_live_window", now - railDepLookbackSec - 1, 0},
		{"after_live_window", now + railDepLookbackSec + 1, 0},
		{"future_date_48h", now + 48*3600, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := railPlanLookbackSec(tc.depart, now); got != tc.want {
				t.Fatalf("railPlanLookbackSec(%d, %d) = %d, want %d", tc.depart, now, got, tc.want)
			}
		})
	}
}

func TestRailPlanOp_LiveDelayLookback(t *testing.T) {
	// gtfsSpan formats two absolute Unix timestamps as GTFS HH:MM:SS strings
	// relative to boardUnix's Europe/Madrid service day (supporting >= 24:00:00
	// across midnight). Combined with an all-days calendar, tests stay
	// deterministic regardless of the local time of day.
	gtfsSpan := func(t *testing.T, boardUnix, alightUnix int64) (string, string) {
		t.Helper()
		day := time.Unix(boardUnix, 0).In(madrid).Format("20060102")
		ref, err := gtfsServiceDayRef(day)
		if err != nil {
			t.Fatalf("gtfsServiceDayRef(%s): %v", day, err)
		}
		fmtSec := func(sec int64) string {
			h := sec / 3600
			m := (sec % 3600) / 60
			s := sec % 60
			return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
		}
		return fmtSec(boardUnix - ref.Unix()), fmtSec(alightUnix - ref.Unix())
	}

	t.Run("delayed_first_leg_before_depart_and_ontime_past_excluded", func(t *testing.T) {
		depart := nowMs() / 1000
		pastOnTimeB, pastOnTimeA := gtfsSpan(t, depart-20*60, depart-5*60)
		pastDelayedB, pastDelayedA := gtfsSpan(t, depart-30*60, depart-15*60)

		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,ALL,t_past_ontime,Beta,0\n" +
				"RL1,ALL,t_past_delayed,Beta,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio Lookback Alpha,41.3850,2.1700,0,\n" +
				"STA_B,Estacio Lookback Beta,41.3990,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				fmt.Sprintf("t_past_ontime,%s,%s,STA_A,1\n", pastOnTimeB, pastOnTimeB) +
				fmt.Sprintf("t_past_ontime,%s,%s,STA_B,2\n", pastOnTimeA, pastOnTimeA) +
				fmt.Sprintf("t_past_delayed,%s,%s,STA_A,1\n", pastDelayedB, pastDelayedB) +
				fmt.Sprintf("t_past_delayed,%s,%s,STA_B,2\n", pastDelayedA, pastDelayedA),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20200101,20991231\n",
		}
		k := setupRailPlanTestEnv(t, "fgc", feed)

		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(railPlanNow()),
			FetchedAt:      time.Unix(railPlanNow(), 0),
			TripsFetchedAt: time.Unix(railPlanNow(), 0),
			Vehicles:       []rtVehicle{{TripID: "t_past_delayed"}},
			TripDelays:     map[string]int32{"t_past_delayed": 45 * 60},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		args := O(
			"from", O("typed", "Estacio Lookback Alpha", "name", "Estacio Lookback Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Lookback Beta", "name", "Estacio Lookback Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) != 1 {
			t.Fatalf("expected 1 delayed itinerary (and 0 on-time past), got %d: %+v", len(itins), itins)
		}
		legs, _ := itins[0].(*Obj).Get("legs").([]any)
		if len(legs) != 1 || legs[0].(*Obj).Str("tripId") != "t_past_delayed" {
			t.Fatalf("expected trip t_past_delayed, got %+v", legs)
		}
		if !truthy(legs[0].(*Obj).Get("isRealTime")) || legs[0].(*Obj).Num("delayMinutes") != 45 {
			t.Fatalf("expected live delayed leg with 45 min delay, got %+v", legs[0])
		}
	})

	t.Run("delayed_second_leg_before_depart_and_ontime_past_excluded", func(t *testing.T) {
		depart := nowMs() / 1000
		leg1B, leg1A := gtfsSpan(t, depart+5*60, depart+15*60)
		// Both second legs are scheduled before depart (and before leg1 arrival).
		// Only t_leg2_delayed (+45 min) shifts to depart+20m (>= depart+15m+3m).
		leg2DelB, leg2DelA := gtfsSpan(t, depart-25*60, depart-10*60)
		leg2PastB, leg2PastA := gtfsSpan(t, depart-20*60, depart-5*60)

		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n" +
				"RL2,FGC,L2,Beta - Gamma,1,009900,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,ALL,t_leg1,Beta,0\n" +
				"RL2,ALL,t_leg2_delayed,Gamma,0\n" +
				"RL2,ALL,t_leg2_ontime_past,Gamma,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio Xfer Alpha,41.3850,2.1700,0,\n" +
				"STA_B,Estacio Xfer Beta,41.3990,2.1700,0,\n" +
				"STA_C,Estacio Xfer Gamma,41.4150,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				fmt.Sprintf("t_leg1,%s,%s,STA_A,1\n", leg1B, leg1B) +
				fmt.Sprintf("t_leg1,%s,%s,STA_B,2\n", leg1A, leg1A) +
				fmt.Sprintf("t_leg2_delayed,%s,%s,STA_B,1\n", leg2DelB, leg2DelB) +
				fmt.Sprintf("t_leg2_delayed,%s,%s,STA_C,2\n", leg2DelA, leg2DelA) +
				fmt.Sprintf("t_leg2_ontime_past,%s,%s,STA_B,1\n", leg2PastB, leg2PastB) +
				fmt.Sprintf("t_leg2_ontime_past,%s,%s,STA_C,2\n", leg2PastA, leg2PastA),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20200101,20991231\n",
		}
		k := setupRailPlanTestEnv(t, "fgc", feed)

		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(railPlanNow()),
			FetchedAt:      time.Unix(railPlanNow(), 0),
			TripsFetchedAt: time.Unix(railPlanNow(), 0),
			Vehicles:       []rtVehicle{{TripID: "t_leg2_delayed"}},
			TripDelays:     map[string]int32{"t_leg2_delayed": 45 * 60},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		args := O(
			"from", O("typed", "Estacio Xfer Alpha", "name", "Estacio Xfer Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Xfer Gamma", "name", "Estacio Xfer Gamma", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) != 1 {
			t.Fatalf("expected 1 transfer itinerary via delayed second leg, got %d: %+v", len(itins), itins)
		}
		legs, _ := itins[0].(*Obj).Get("legs").([]any)
		if len(legs) != 2 || legs[0].(*Obj).Str("tripId") != "t_leg1" || legs[1].(*Obj).Str("tripId") != "t_leg2_delayed" {
			t.Fatalf("expected legs [t_leg1, t_leg2_delayed], got %+v", legs)
		}
	})

	t.Run("delayed_bridge_middle_leg_before_transfer_bound", func(t *testing.T) {
		depart := nowMs() / 1000
		// Leg 1 arrives HUB1 at depart+20m (minFirstAlight = depart+20m).
		r1B, r1A := gtfsSpan(t, depart+5*60, depart+20*60)
		// Bridge leg scheduled arrival is depart+5m (< minFirstAlight), but +40m delay
		// shifts it to board at depart+25m (>= depart+20m+3m+walk) and alight at depart+45m.
		midDelB, midDelA := gtfsSpan(t, depart-15*60, depart+5*60)
		// On-time past bridge leg scheduled before transfer bound must remain excluded.
		midPastB, midPastA := gtfsSpan(t, depart-10*60, depart+10*60)
		// Leg 3 departs HUB2 at depart+55m (>= depart+45m+3m+walk).
		s1B, s1A := gtfsSpan(t, depart+55*60, depart+80*60)

		feeds := map[string]map[string]string{
			"renfe_rodalies": {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nRENFE,Renfe,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nR1,RENFE,R1,Orig - Hub1,2,0066CC,FFFFFF\n",
				"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nR1,ALL,t_r1,Hub1,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"ORG,Estacio Pont Origen,41.3500,2.1000,0,\n" +
					"HUB1,Intercanviador Pont U,41.4000,2.1700,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					fmt.Sprintf("t_r1,%s,%s,ORG,1\n", r1B, r1B) +
					fmt.Sprintf("t_r1,%s,%s,HUB1,2\n", r1A, r1A),
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20991231\n",
			},
			ambAgencyID: {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nAMB,AMB,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nB1,AMB,B1,Hub1 - Hub2,3,FFCC00,000000\n",
				"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
					"B1,ALL,t_b1_delayed,Hub2,0\n" +
					"B1,ALL,t_b1_ontime_past,Hub2,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"HUB1_B,Bus Pont Hub1,41.4002,2.1700,0,\n" +
					"HUB2_B,Bus Pont Hub2,41.4502,2.2200,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					fmt.Sprintf("t_b1_delayed,%s,%s,HUB1_B,1\n", midDelB, midDelB) +
					fmt.Sprintf("t_b1_delayed,%s,%s,HUB2_B,2\n", midDelA, midDelA) +
					fmt.Sprintf("t_b1_ontime_past,%s,%s,HUB1_B,1\n", midPastB, midPastB) +
					fmt.Sprintf("t_b1_ontime_past,%s,%s,HUB2_B,2\n", midPastA, midPastA),
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20991231\n",
			},
			"fgc": {
				"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nFGC,FGC,http://example.com,Europe/Madrid\n",
				"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nS1,FGC,S1,Hub2 - Dest,1,009900,FFFFFF\n",
				"trips.txt":  "route_id,service_id,trip_id,trip_headsign,direction_id\nS1,ALL,t_s1,Dest,0\n",
				"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
					"HUB2,Intercanviador Pont Dos,41.4500,2.2200,0,\n" +
					"DEST,Estacio Pont Desti,41.5000,2.2500,0,\n",
				"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
					fmt.Sprintf("t_s1,%s,%s,HUB2,1\n", s1B, s1B) +
					fmt.Sprintf("t_s1,%s,%s,DEST,2\n", s1A, s1A),
				"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20991231\n",
			},
		}
		k, _ := setupMultiAgencyRailPlanEnv(t, feeds)

		p := &rtPoller{src: rtSource{AgencyID: ambAgencyID, Mode: "bus"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       ambAgencyID,
			FeedTimestamp:  uint64(railPlanNow()),
			FetchedAt:      time.Unix(railPlanNow(), 0),
			TripsFetchedAt: time.Unix(railPlanNow(), 0),
			Vehicles:       []rtVehicle{{TripID: "t_b1_delayed"}},
			TripDelays:     map[string]int32{"t_b1_delayed": 40 * 60},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		args := O(
			"from", O("typed", "Estacio Pont Origen", "name", "Estacio Pont Origen", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Pont Desti", "name", "Estacio Pont Desti", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(depart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp bridge: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) != 1 {
			t.Fatalf("expected 1 two-transfer itinerary via delayed bridge leg, got %d: %+v", len(itins), itins)
		}
		legs, _ := itins[0].(*Obj).Get("legs").([]any)
		if len(legs) != 3 || legs[1].(*Obj).Str("tripId") != "t_b1_delayed" {
			t.Fatalf("expected 3 legs with middle trip t_b1_delayed, got %+v", legs)
		}
	})

	t.Run("future_date_query_uses_zero_lookback", func(t *testing.T) {
		futureDepart := nowMs()/1000 + 48*3600
		pastDelayedB, pastDelayedA := gtfsSpan(t, futureDepart-30*60, futureDepart-15*60)

		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
				"FGC,FGC,http://example.com,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
				"RL1,FGC,L1,Alpha - Beta,1,7C7CBF,FFFFFF\n",
			"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
				"RL1,ALL,t_past_delayed,Beta,0\n",
			"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				"STA_A,Estacio Futur Alpha,41.3850,2.1700,0,\n" +
				"STA_B,Estacio Futur Beta,41.3990,2.1700,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				fmt.Sprintf("t_past_delayed,%s,%s,STA_A,1\n", pastDelayedB, pastDelayedB) +
				fmt.Sprintf("t_past_delayed,%s,%s,STA_B,2\n", pastDelayedA, pastDelayedA),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				"ALL,1,1,1,1,1,1,1,20200101,20991231\n",
		}
		k := setupRailPlanTestEnv(t, "fgc", feed)

		p := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
		p.snap.Store(&rtSnapshot{
			AgencyID:       "fgc",
			FeedTimestamp:  uint64(railPlanNow()),
			FetchedAt:      time.Unix(railPlanNow(), 0),
			TripsFetchedAt: time.Unix(railPlanNow(), 0),
			Vehicles:       []rtVehicle{{TripID: "t_past_delayed"}},
			TripDelays:     map[string]int32{"t_past_delayed": 45 * 60},
		})
		pollers := []*rtPoller{p}
		prev := rtLivePollers.Swap(&pollers)
		t.Cleanup(func() { rtLivePollers.Store(prev) })

		args := O(
			"from", O("typed", "Estacio Futur Alpha", "name", "Estacio Futur Alpha", "explicitPoint", false, "hasPoint", false),
			"to", O("typed", "Estacio Futur Beta", "name", "Estacio Futur Beta", "explicitPoint", false, "hasPoint", false),
			"departUnix", float64(futureDepart),
			"walkingSpeed", 80.0,
			"maxWalkingDistance", 2000.0,
			"preference", "fastest",
		)
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("railPlanOp future date: %v", err)
		}
		itins, _ := res.(*Obj).Get("itineraries").([]any)
		if len(itins) != 0 {
			t.Fatalf("expected 0 itineraries for future-date query with pre-depart trip (zero lookback), got %d: %+v", len(itins), itins)
		}
	})
}

func TestCombineRailLegs_LeastWalking(t *testing.T) {
	const t0 = int64(1_800_000_000)
	const speed = 80.0

	t.Run("nearby_station_survives_top5_cap", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00FAR":  {Agency: "renfe", StopID: "FAR", Name: "Distant Hub", Lat: 41.53, Lon: 2.44, WalkM: 900},
			"renfe\x00NEAR": {Agency: "renfe", StopID: "NEAR", Name: "Local Stop", Lat: 41.535, Lon: 2.445, WalkM: 80},
		}
		dests := map[string]railEnd{
			"renfe\x00DST": {Agency: "renfe", StopID: "DST", Name: "Destination", Lat: 41.38, Lon: 2.17, WalkM: 0},
		}
		var first []railLeg
		// 5 faster departures from the distant station (each leaving and arriving later than the previous so none dominate each other).
		for i := 0; i < 5; i++ {
			dep := t0 + 1200 + int64(i)*300
			first = append(first, railLeg{
				Agency: "renfe", Trip: fmt.Sprintf("far_%d", i), Line: "R1",
				BoardStop: "FAR", BoardKey: "renfe:FAR", BoardName: "Distant Hub", BoardLat: 41.53, BoardLon: 2.44,
				AlightStop: "DST", AlightKey: "renfe:DST", AlightName: "Destination", AlightLat: 41.38, AlightLon: 2.17,
				Board: dep, Alight: dep + 1200, Stops: 3,
			})
		}
		// 1 slower departure from the nearby station, arriving after all 5 distant trains.
		first = append(first, railLeg{
			Agency: "renfe", Trip: "near_slow", Line: "R1L",
			BoardStop: "NEAR", BoardKey: "renfe:NEAR", BoardName: "Local Stop", BoardLat: 41.535, BoardLon: 2.445,
			AlightStop: "DST", AlightKey: "renfe:DST", AlightName: "Destination", AlightLat: 41.38, AlightLon: 2.17,
			Board: t0 + 900, Alight: t0 + 6000, Stops: 8,
		})

		gotLeast := combineRailLegs(first, nil, origins, dests, t0, speed, railDefaultMaxWalkM, "least_walking")
		if len(gotLeast) != railPlanMaxResults {
			t.Fatalf("least_walking len = %d, want %d", len(gotLeast), railPlanMaxResults)
		}
		if gotLeast[0].Legs[0].Trip != "near_slow" {
			t.Fatalf("least_walking[0] = %s (walk=%.0fm), want near_slow", gotLeast[0].Legs[0].Trip, gotLeast[0].WalkM)
		}

		// Under fastest, the 5 earlier distant trains fill all 5 slots and near_slow is excluded.
		gotFast := combineRailLegs(first, nil, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest")
		if len(gotFast) != railPlanMaxResults {
			t.Fatalf("fastest len = %d, want %d", len(gotFast), railPlanMaxResults)
		}
		for _, it := range gotFast {
			if it.Legs[0].Trip == "near_slow" {
				t.Fatalf("fastest unexpectedly included slower near_slow ahead of 5 faster trips: %+v", gotFast)
			}
		}
	})

	t.Run("same_station_transfer_beats_faster_walk_transfer", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44},
		}
		dests := map[string]railEnd{
			"renfe\x00TER": {Agency: "renfe", StopID: "TER", Name: "Terrassa", Lat: 41.56, Lon: 2.02},
			"fgc\x00TRN":   {Agency: "fgc", StopID: "TRN", Name: "Terrassa Rambla", Lat: 41.562, Lon: 2.012},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "r1", Line: "R1",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.53, BoardLon: 2.44,
			AlightStop: "PCR", AlightKey: "renfe:PCR", AlightName: "Pl. Catalunya", AlightLat: 41.3858, AlightLon: 2.1700,
			Board: t0 + 600, Alight: t0 + 2100, Stops: 5,
		}}
		// Walk transfer (~350m north) arrives 60s earlier than same-station transfer.
		second := []railLeg{
			{
				Agency: "fgc", Trip: "s1_walk", Line: "S1",
				BoardStop: "PC_FAR", BoardKey: "fgc:PC_FAR", BoardName: "Pl. Catalunya FGC", BoardLat: 41.3889, BoardLon: 2.1700,
				AlightStop: "TRN", AlightKey: "fgc:TRN", AlightName: "Terrassa Rambla", AlightLat: 41.562, AlightLon: 2.012,
				Board: t0 + 2700, Alight: t0 + 4740, Stops: 10,
			},
			{
				Agency: "renfe", Trip: "r4_same", Line: "R4",
				BoardStop: "PCR", BoardKey: "renfe:PCR", BoardName: "Pl. Catalunya", BoardLat: 41.3858, BoardLon: 2.1700,
				AlightStop: "TER", AlightKey: "renfe:TER", AlightName: "Terrassa", AlightLat: 41.56, AlightLon: 2.02,
				Board: t0 + 2400, Alight: t0 + 4800, Stops: 8,
			},
		}

		gotLeast := combineRailLegs(first, second, origins, dests, t0, speed, railDefaultMaxWalkM, "least_walking")
		if len(gotLeast) != 1 || gotLeast[0].Legs[1].Trip != "r4_same" || gotLeast[0].ChangeWalkM != 0 {
			t.Fatalf("least_walking should prefer 0m same-station r4_same, got %+v", gotLeast)
		}

		gotFast := combineRailLegs(first, second, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest")
		if len(gotFast) != 1 || gotFast[0].Legs[1].Trip != "s1_walk" || gotFast[0].ChangeWalkM <= 0 {
			t.Fatalf("fastest should prefer earlier-arriving s1_walk, got %+v", gotFast)
		}
	})

	t.Run("destination_walk_included_in_transfer_selection", func(t *testing.T) {
		origins := map[string]railEnd{
			"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44},
		}
		dests := map[string]railEnd{
			"renfe\x00DST_FAR": {Agency: "renfe", StopID: "DST_FAR", Name: "Far Dest", Lat: 41.56, Lon: 2.02, WalkM: 500},
			"fgc\x00DST_NEAR":  {Agency: "fgc", StopID: "DST_NEAR", Name: "Near Dest", Lat: 41.562, Lon: 2.012, WalkM: 0},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "r1", Line: "R1",
			BoardStop: "MAT", BoardKey: "renfe:MAT", BoardName: "Mataró", BoardLat: 41.53, BoardLon: 2.44,
			AlightStop: "PCR", AlightKey: "renfe:PCR", AlightName: "Pl. Catalunya", AlightLat: 41.3858, AlightLon: 2.1700,
			Board: t0 + 600, Alight: t0 + 2100, Stops: 5,
		}}
		second := []railLeg{
			// 0m transfer walk + 500m destination walk = 500m total, arrives earlier.
			{
				Agency: "renfe", Trip: "r4_dest_far", Line: "R4",
				BoardStop: "PCR", BoardKey: "renfe:PCR", BoardName: "Pl. Catalunya", BoardLat: 41.3858, BoardLon: 2.1700,
				AlightStop: "DST_FAR", AlightKey: "renfe:DST_FAR", AlightName: "Far Dest", AlightLat: 41.56, AlightLon: 2.02,
				Board: t0 + 2400, Alight: t0 + 4200, Stops: 6,
			},
			// ~100m transfer walk + 0m destination walk = ~100m total, arrives later.
			{
				Agency: "fgc", Trip: "s1_dest_near", Line: "S1",
				BoardStop: "PC", BoardKey: "fgc:PC", BoardName: "Pl. Catalunya FGC", BoardLat: 41.3867, BoardLon: 2.1700,
				AlightStop: "DST_NEAR", AlightKey: "fgc:DST_NEAR", AlightName: "Near Dest", AlightLat: 41.562, AlightLon: 2.012,
				Board: t0 + 2500, Alight: t0 + 5100, Stops: 8,
			},
		}

		gotLeast := combineRailLegs(first, second, origins, dests, t0, speed, railDefaultMaxWalkM, "least_walking")
		if len(gotLeast) != 1 || gotLeast[0].Legs[1].Trip != "s1_dest_near" {
			t.Fatalf("least_walking should minimize total walk (transfer+dest) and choose s1_dest_near, got %+v", gotLeast)
		}
	})
}

func TestCombineRailLegs3_LeastWalking(t *testing.T) {
	const t0 = int64(1_800_000_000)
	const speed = 80.0
	leg := func(agency, trip, line, from, fromKey, to, toKey string, board, alight int64, blat, blon, alat, alon float64) railLeg {
		return railLeg{
			Agency: agency, Trip: trip, Line: line, Dir: 0,
			BoardStop: from, BoardKey: fromKey, BoardName: from,
			AlightStop: to, AlightKey: toKey, AlightName: to,
			BoardLat: blat, BoardLon: blon, AlightLat: alat, AlightLon: alon,
			Board: board, Alight: alight, Stops: 3,
		}
	}
	origins := map[string]railEnd{
		"renfe\x00A": {Agency: "renfe", StopID: "A", Name: "Stop A", Lat: 41.50, Lon: 2.40},
	}
	dests := map[string]railEnd{
		"renfe\x00D": {Agency: "renfe", StopID: "D", Name: "Stop D", Lat: 41.60, Lon: 2.50, WalkM: 0},
	}

	first := []railLeg{
		leg("renfe", "f1", "R1", "A", "renfe:A", "B", "renfe:B", t0+600, t0+1200, 41.50, 2.40, 41.5300, 2.4300),
	}
	middle := []railLeg{
		// Walking first transfer (~220m north of renfe:B), arrives earlier at C.
		leg("bus", "m_walk", "B1", "B_WALK", "bus:B_WALK", "C", "renfe:C", t0+1700, t0+2600, 41.5320, 2.4300, 41.5600, 2.4600),
		// Zero-meter same-station first transfer at renfe:B, arrives slightly later at C.
		leg("renfe", "m_zero", "R2", "B", "renfe:B", "C", "renfe:C", t0+1600, t0+2900, 41.5300, 2.4300, 41.5600, 2.4600),
	}
	second := []railLeg{
		// Faster second leg requiring a ~220m walking transfer at C_WALK.
		leg("bus", "s_walk", "B2", "C_WALK", "bus:C_WALK", "D", "renfe:D", t0+3200, t0+4000, 41.5620, 2.4600, 41.60, 2.50),
		// Same-station second leg at renfe:C arriving later.
		leg("renfe", "s_zero", "R3", "C", "renfe:C", "D", "renfe:D", t0+3300, t0+4500, 41.5600, 2.4600, 41.60, 2.50),
	}
	// Make bus:C_WALK->D valid in dests as well.
	dests["bus\x00D"] = railEnd{Agency: "bus", StopID: "D", Name: "Stop D Bus", Lat: 41.60, Lon: 2.50, WalkM: 0}

	gotLeast := combineRailLegs3(first, middle, second, origins, dests, t0, speed, railDefaultMaxWalkM, "least_walking")
	if len(gotLeast) != 1 {
		t.Fatalf("least_walking len = %d, want 1", len(gotLeast))
	}
	if gotLeast[0].Legs[1].Trip != "m_zero" || gotLeast[0].Legs[2].Trip != "s_zero" || gotLeast[0].ChangeWalkM != 0 {
		t.Fatalf("least_walking should choose 0m transfers m_zero+s_zero, got legs=[%s,%s,%s] walk=%.1f",
			gotLeast[0].Legs[0].Trip, gotLeast[0].Legs[1].Trip, gotLeast[0].Legs[2].Trip, gotLeast[0].ChangeWalkM)
	}

	gotFast := combineRailLegs3(first, middle, second, origins, dests, t0, speed, railDefaultMaxWalkM, "fastest")
	if len(gotFast) != 1 {
		t.Fatalf("fastest len = %d, want 1", len(gotFast))
	}
	if gotFast[0].Legs[2].Trip != "s_walk" || gotFast[0].Arrive != t0+4000 {
		t.Fatalf("fastest should choose earliest arrival s_walk at %d, got trip=%s arrive=%d",
			t0+4000, gotFast[0].Legs[2].Trip, gotFast[0].Arrive)
	}
}

func TestPickRailItins_LeastWalking(t *testing.T) {
	makeItin := func(id string, walkM float64, leave, arrive int64, legs int) railItin {
		ls := make([]railLeg, legs)
		ls[0].Trip = id
		return railItin{Legs: ls, Leave: leave, Arrive: arrive, WalkM: walkM}
	}

	t.Run("tie_breaking_and_pareto_dominance", func(t *testing.T) {
		cands := []railItin{
			// Strictly dominated by w100_a200 (same walk=100, later arrive=250, earlier leave=90, more legs=2) -> must be dropped.
			makeItin("dominated", 100, 90, 250, 2),
			// Higher walk=300, earliest arrive=150 -> not dominated, ranked after lower-walk options.
			makeItin("w300_a150", 300, 100, 150, 1),
			// Lowest walk=100, arrive=200, 1 leg, leave=100.
			makeItin("w100_a200_1leg", 100, 100, 200, 1),
			// Same walk=100, same arrive=200, 2 legs, leaves later (120) -> not dominated because Leave > 100, ranks after 1-leg.
			makeItin("w100_a200_2leg_late", 100, 120, 200, 2),
			// Same walk=100, same arrive=200, 2 legs, leaves earlier (110) -> dominated by w100_a200_2leg_late.
			makeItin("w100_a200_2leg_early", 100, 110, 200, 2),
			// Walk=200, arrives earlier (180) than walk=100 -> not dominated.
			makeItin("w200_a180", 200, 100, 180, 1),
		}

		got := pickRailItins(cands, "least_walking")
		wantIDs := []string{"w100_a200_1leg", "w100_a200_2leg_late", "w200_a180", "w300_a150"}
		if len(got) != len(wantIDs) {
			t.Fatalf("got %d itineraries, want %d: %+v", len(got), len(wantIDs), got)
		}
		for i, want := range wantIDs {
			if got[i].Legs[0].Trip != want {
				t.Errorf("index %d: got %q, want %q", i, got[i].Legs[0].Trip, want)
			}
		}
	})

	t.Run("fastest_and_direct_only_keep_arrival_first", func(t *testing.T) {
		for _, pref := range []string{"fastest", "direct_only"} {
			cands := []railItin{
				makeItin("low_walk_late", 50, 100, 300, 1),
				makeItin("high_walk_early", 600, 100, 150, 1),
			}
			got := pickRailItins(cands, pref)
			if len(got) != 2 || got[0].Legs[0].Trip != "high_walk_early" || got[1].Legs[0].Trip != "low_walk_late" {
				t.Fatalf("%s order = [%s, %s], want [high_walk_early, low_walk_late]",
					pref, got[0].Legs[0].Trip, got[1].Legs[0].Trip)
			}
		}
	})
}

func TestRailEndsForAndRailPlanOpDeterminismAtCutoff(t *testing.T) {
	const baseLat, baseLon = 41.5500, 2.1000
	// Pick 8 rank-3 operators from lineOperators() (all allowed by railPlanOperators)
	// and place one stop for each at the exact same coordinate so rank (3) and minWalk (0)
	// tie across the 6-operator truncation cutoff.
	agencies := []string{
		ambAgencyID,
		gironaAgencyID,
		emtTarragonaAgencyID,
		reusAgencyID,
		movSarfaAgencyID,
		gencatBusAgencyID,
		"tus_sabadell",
		"tmesa_terrassa",
	}
	for idx, ag := range agencies {
		code := fmt.Sprintf("B%02d", idx+1)
		setTestRTCatalogOp(t, ag, &rtCatalogOp{
			AgencyID: ag,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: code, Name: ag + " " + code}},
			Profiles: map[string]*rtLineProfile{
				code: {
					Code: code,
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Stops: []rtLineStop{{
							ID:   ag + "_S1",
							Name: "Interchange " + ag,
							Lat:  baseLat,
							Lon:  baseLon,
						}},
					}},
				},
			},
		})
	}

	sortedAll := append([]string(nil), agencies...)
	sort.Strings(sortedAll)
	wantSix := sortedAll[:6]

	for iter := 0; iter < 50; iter++ {
		ends := railEndsFor("Interchange", baseLat, baseLon, true, 1000)
		gotAgencies := make([]string, 0, len(ends))
		for _, e := range ends {
			gotAgencies = append(gotAgencies, e.Agency)
		}
		sort.Strings(gotAgencies)
		if !reflect.DeepEqual(gotAgencies, wantSix) {
			t.Fatalf("iter %d: selected agencies = %v, want %v", iter, gotAgencies, wantSix)
		}
	}

	// Also exercise railPlanOp across 50 iterations with tied operator selection.
	t.Setenv("DATA_DIR", t.TempDir())
	k := &Worker{railTT: &railTimetables{}}
	defer k.railTT.close()
	args := O(
		"from", O("name", "Interchange", "lat", baseLat, "lon", baseLon, "hasPoint", true),
		"to", O("name", "Interchange", "lat", baseLat+0.001, "lon", baseLon+0.001, "hasPoint", true),
		"departUnix", float64(time.Date(2026, 12, 16, 10, 0, 0, 0, madrid).Unix()),
		"walkingSpeed", 80.0,
		"maxWalkingDistance", 1000.0,
		"preference", "fastest",
	)
	var baseline string
	for iter := 0; iter < 50; iter++ {
		res, err := k.railPlanOp(context.Background(), args)
		if err != nil {
			t.Fatalf("iter %d: railPlanOp error: %v", iter, err)
		}
		got := string(toJSON(res))
		if iter == 0 {
			baseline = got
		} else if got != baseline {
			t.Fatalf("railPlanOp drifted on iter %d:\ngot:  %s\nwant: %s", iter, got, baseline)
		}
	}
}

func TestRailEndsForDetourMaxWalk(t *testing.T) {
	// Place two stops north of (41.5500, 2.4500):
	// - NEAR: ~350 m straight-line (~438 m detour-adjusted <= 500 m)
	// - OVER: ~445 m straight-line (~556 m detour-adjusted > 500 m, though straight-line < 500 m)
	const originLat, originLon = 41.5500, 2.4500
	nearLat, overLat := 41.55315, 41.55400
	nearM := distM(originLat, originLon, nearLat, originLon)
	overM := distM(originLat, originLon, overLat, originLon)
	if math.Round(nearM*railWalkDetour) > 500 || overM >= 500 || math.Round(overM*railWalkDetour) <= 500 {
		t.Fatalf("unexpected test geometry: nearM=%.1f (detour=%.0f), overM=%.1f (detour=%.0f)",
			nearM, math.Round(nearM*railWalkDetour), overM, math.Round(overM*railWalkDetour))
	}

	setTestRTCatalogOp(t, "renfe_rodalies", &rtCatalogOp{
		AgencyID: "renfe_rodalies",
		Mode:     "rail",
		Lines:    []rtRoute{{Code: "R1", Name: "R1"}},
		Profiles: map[string]*rtLineProfile{
			"R1": {
				Code: "R1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "NEAR", Name: "Estació Propera", Lat: nearLat, Lon: originLon},
						{ID: "OVER", Name: "Estació Llunyana", Lat: overLat, Lon: originLon},
					},
				}},
			},
		},
	})

	ends := railEndsFor("Point", originLat, originLon, true, 500)
	if _, ok := ends["renfe_rodalies\x00NEAR"]; !ok {
		t.Fatalf("expected NEAR stop (%.1fm straight, %.0fm detour) to be included under maxWalk=500, got %+v",
			nearM, math.Round(nearM*railWalkDetour), ends)
	}
	if _, ok := ends["renfe_rodalies\x00OVER"]; ok {
		t.Fatalf("expected OVER stop (%.1fm straight, %.0fm detour) to be rejected under maxWalk=500, got %+v",
			overM, math.Round(overM*railWalkDetour), ends)
	}

	// Non-positive maxWalk falls back to railDefaultMaxWalkM (2000m), admitting both stops.
	defaultEnds := railEndsFor("Point", originLat, originLon, true, 0)
	if len(defaultEnds) != 2 {
		t.Fatalf("expected non-positive maxWalk=0 to default to %.0fm and include both stops, got %+v",
			railDefaultMaxWalkM, defaultEnds)
	}
	negEnds := railEndsFor("Point", originLat, originLon, true, -100)
	if len(negEnds) != 2 {
		t.Fatalf("expected negative maxWalk to default to %.0fm and include both stops, got %+v",
			railDefaultMaxWalkM, negEnds)
	}
}

func TestCombineRailLegsMaxWalkEnforcement(t *testing.T) {
	const t0 = int64(1_800_000_000)
	const speed = 80.0

	t.Run("direct_rejects_over_detour_budget", func(t *testing.T) {
		// Origin walk 250m + dest walk 250m = 500m straight -> 625m detour-adjusted.
		origins := map[string]railEnd{"renfe\x00A": {Agency: "renfe", StopID: "A", Name: "A", WalkM: 250}}
		dests := map[string]railEnd{"renfe\x00B": {Agency: "renfe", StopID: "B", Name: "B", WalkM: 250}}
		first := []railLeg{{
			Agency: "renfe", Trip: "d1", Line: "R1",
			BoardStop: "A", BoardKey: "renfe:A", AlightStop: "B", AlightKey: "renfe:B",
			Board: t0 + 900, Alight: t0 + 2100, Stops: 4,
		}}

		if got := combineRailLegs(first, nil, origins, dests, t0, speed, 600, "fastest"); len(got) != 0 {
			t.Fatalf("expected direct journey (625m detour) to be rejected under maxWalk=600, got %+v", got)
		}
		got := combineRailLegs(first, nil, origins, dests, t0, speed, 625, "fastest")
		if len(got) != 1 {
			t.Fatalf("expected direct journey (625m detour) to be accepted under maxWalk=625, got %+v", got)
		}
		if j := railItinJSON(got[0], t0, t0, speed); j.Num("walkingDistanceMeters") > 625 {
			t.Fatalf("reported walkingDistanceMeters=%v exceeds maxWalk=625", j.Num("walkingDistanceMeters"))
		}
		// Non-positive maxWalk defaults to 2000m so direct callers don't reject valid journeys.
		if gotDef := combineRailLegs(first, nil, origins, dests, t0, speed, 0, "fastest"); len(gotDef) != 1 {
			t.Fatalf("expected maxWalk=0 to default to 2000m and accept direct journey, got %+v", gotDef)
		}
	})

	t.Run("one_transfer_falls_back_to_shorter_walk_transfer", func(t *testing.T) {
		origins := map[string]railEnd{"renfe\x00A": {Agency: "renfe", StopID: "A", Name: "A", WalkM: 120}}
		dests := map[string]railEnd{
			"renfe\x00D": {Agency: "renfe", StopID: "D", Name: "D", WalkM: 120},
			"fgc\x00D2":  {Agency: "fgc", StopID: "D2", Name: "D2", WalkM: 120},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "f1", Line: "R1",
			BoardStop: "A", BoardKey: "renfe:A", BoardLat: 41.50, BoardLon: 2.40,
			AlightStop: "HUB", AlightKey: "renfe:HUB", AlightLat: 41.3858, AlightLon: 2.1700,
			Board: t0 + 600, Alight: t0 + 2100, Stops: 5,
		}}
		// Faster transfer requires ~250 m walk -> total straight = 120 + 250 + 120 = 490 m (613 m detour).
		// Slower transfer is same-station (0 m walk) -> total straight = 240 m (300 m detour).
		farLat := 41.38805 // ~250 m north of HUB
		second := []railLeg{
			{
				Agency: "fgc", Trip: "s_fast_far", Line: "S1",
				BoardStop: "HUB_FAR", BoardKey: "fgc:HUB_FAR", BoardLat: farLat, BoardLon: 2.1700,
				AlightStop: "D2", AlightKey: "fgc:D2", AlightLat: 41.56, AlightLon: 2.02,
				Board: t0 + 2600, Alight: t0 + 4200, Stops: 6,
			},
			{
				Agency: "renfe", Trip: "s_slow_near", Line: "R4",
				BoardStop: "HUB", BoardKey: "renfe:HUB", BoardLat: 41.3858, BoardLon: 2.1700,
				AlightStop: "D", AlightKey: "renfe:D", AlightLat: 41.56, AlightLon: 2.02,
				Board: t0 + 2700, Alight: t0 + 4800, Stops: 6,
			},
		}

		// Generous maxWalk picks the faster cross-station transfer.
		generous := combineRailLegs(first, second, origins, dests, t0, speed, 1000, "fastest")
		if len(generous) != 1 || generous[0].Legs[1].Trip != "s_fast_far" {
			t.Fatalf("expected s_fast_far under maxWalk=1000, got %+v", generous)
		}

		// Tight maxWalk=400 rejects s_fast_far (613 m) and falls back to s_slow_near (300 m).
		tight := combineRailLegs(first, second, origins, dests, t0, speed, 400, "fastest")
		if len(tight) != 1 || tight[0].Legs[1].Trip != "s_slow_near" {
			t.Fatalf("expected fallback to s_slow_near under maxWalk=400, got %+v", tight)
		}
		if j := railItinJSON(tight[0], t0, t0, speed); j.Num("walkingDistanceMeters") > 400 {
			t.Fatalf("reported walkingDistanceMeters=%v exceeds maxWalk=400", j.Num("walkingDistanceMeters"))
		}

		// Very tight maxWalk=250 rejects both (even 0-walk transfer has 240m * 1.25 = 300m).
		if none := combineRailLegs(first, second, origins, dests, t0, speed, 250, "fastest"); len(none) != 0 {
			t.Fatalf("expected 0 journeys under maxWalk=250, got %+v", none)
		}
	})

	t.Run("named_stations_zero_endpoint_walk_still_enforces_transfer_walk", func(t *testing.T) {
		origins := map[string]railEnd{"renfe\x00A": {Agency: "renfe", StopID: "A", Name: "A", WalkM: 0}}
		dests := map[string]railEnd{
			"renfe\x00D": {Agency: "renfe", StopID: "D", Name: "D", WalkM: 0},
			"fgc\x00D2":  {Agency: "fgc", StopID: "D2", Name: "D2", WalkM: 0},
		}
		first := []railLeg{{
			Agency: "renfe", Trip: "f1", Line: "R1",
			BoardStop: "A", BoardKey: "renfe:A", BoardLat: 41.50, BoardLon: 2.40,
			AlightStop: "HUB", AlightKey: "renfe:HUB", AlightLat: 41.3858, AlightLon: 2.1700,
			Board: t0 + 600, Alight: t0 + 2100, Stops: 5,
		}}
		// ~200 m cross-station walk -> ~250 m detour-adjusted.
		crossSecond := []railLeg{{
			Agency: "fgc", Trip: "s_cross", Line: "S1",
			BoardStop: "HUB_FGC", BoardKey: "fgc:HUB_FGC", BoardLat: 41.3876, BoardLon: 2.1700,
			AlightStop: "D2", AlightKey: "fgc:D2", AlightLat: 41.56, AlightLon: 2.02,
			Board: t0 + 2600, Alight: t0 + 4200, Stops: 6,
		}}
		sameSecond := []railLeg{{
			Agency: "renfe", Trip: "s_same", Line: "R4",
			BoardStop: "HUB", BoardKey: "renfe:HUB", BoardLat: 41.3858, BoardLon: 2.1700,
			AlightStop: "D", AlightKey: "renfe:D", AlightLat: 41.56, AlightLon: 2.02,
			Board: t0 + 2600, Alight: t0 + 4200, Stops: 6,
		}}

		// Under small maxWalk=50, named-station same-station transfer (0m walk) succeeds.
		if got := combineRailLegs(first, sameSecond, origins, dests, t0, speed, 50, "fastest"); len(got) != 1 {
			t.Fatalf("expected 0-walk named-station journey to succeed under maxWalk=50, got %+v", got)
		}
		// Under maxWalk=50, named-station cross-station transfer (~250m detour) is rejected.
		if got := combineRailLegs(first, crossSecond, origins, dests, t0, speed, 50, "fastest"); len(got) != 0 {
			t.Fatalf("expected ~250m cross-station transfer to be rejected under maxWalk=50, got %+v", got)
		}
	})
}

func TestCombineRailLegs3MaxWalkEnforcement(t *testing.T) {
	const t0 = int64(1_800_000_000)
	const speed = 80.0

	// Origin WalkM = 120m; Dest WalkM = 80m.
	// First transfer at CLOT is same-station (0m).
	// Second transfer at VIC has two options for the SAME middle leg:
	// - s_fast_far: ~220 m transfer walk (arrives t0+8500) -> total straight = 120 + 0 + 220 + 80 = 420m -> 525m detour
	// - s_slow_same: 0 m transfer walk (arrives t0+9200) -> total straight = 120 + 0 + 0 + 80 = 200m -> 250m detour
	origins := map[string]railEnd{"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44, WalkM: 120}}
	dests := map[string]railEnd{
		"renfe\x00RIB": {Agency: "renfe", StopID: "RIB", Name: "Ribes", Lat: 42.30, Lon: 2.16, WalkM: 80},
		"fgc\x00RIB2":  {Agency: "fgc", StopID: "RIB2", Name: "Ribes 2", Lat: 42.30, Lon: 2.16, WalkM: 80},
	}
	first := []railLeg{{
		Agency: "renfe", Trip: "r1", Line: "R1",
		BoardStop: "MAT", BoardKey: "renfe:MAT", BoardLat: 41.53, BoardLon: 2.44,
		AlightStop: "CLOT", AlightKey: "renfe:CLOT", AlightLat: 41.409, AlightLon: 2.187,
		Board: t0 + 600, Alight: t0 + 2400, Stops: 4,
	}}
	middle := []railLeg{{
		Agency: "bus", Trip: "bridge", Line: "e12",
		BoardStop: "CLOT", BoardKey: "renfe:CLOT", BoardLat: 41.409, BoardLon: 2.187,
		AlightStop: "VIC", AlightKey: "bus:VIC", AlightLat: 41.932, AlightLon: 2.249,
		Board: t0 + 2800, Alight: t0 + 5800, Stops: 5,
	}}
	second := []railLeg{
		{
			Agency: "fgc", Trip: "s_fast_far", Line: "S3",
			BoardStop: "VIC_FAR", BoardKey: "fgc:VIC_FAR", BoardLat: 41.9340, BoardLon: 2.249, // ~222 m north
			AlightStop: "RIB2", AlightKey: "fgc:RIB2", AlightLat: 42.30, AlightLon: 2.16,
			Board: t0 + 6300, Alight: t0 + 8500, Stops: 4,
		},
		{
			Agency: "renfe", Trip: "s_slow_same", Line: "R3",
			BoardStop: "VIC", BoardKey: "bus:VIC", BoardLat: 41.932, BoardLon: 2.249, // 0 m walk
			AlightStop: "RIB", AlightKey: "renfe:RIB", AlightLat: 42.30, AlightLon: 2.16,
			Board: t0 + 6300, Alight: t0 + 9200, Stops: 4,
		},
	}

	// Generous maxWalk picks the faster s_fast_far tail.
	generous := combineRailLegs3(first, middle, second, origins, dests, t0, speed, 1000, "fastest")
	if len(generous) != 1 || generous[0].Legs[2].Trip != "s_fast_far" {
		t.Fatalf("expected s_fast_far under maxWalk=1000, got %+v", generous)
	}

	// Tight maxWalk=400 rejects s_fast_far (525m detour) and MUST keep s_slow_same (250m detour)
	// rather than discarding it during tail selection.
	tight := combineRailLegs3(first, middle, second, origins, dests, t0, speed, 400, "fastest")
	if len(tight) != 1 || tight[0].Legs[2].Trip != "s_slow_same" {
		t.Fatalf("expected fallback to s_slow_same under maxWalk=400, got %+v", tight)
	}
	if j := railItinJSON(tight[0], t0, t0, speed); j.Num("walkingDistanceMeters") > 400 {
		t.Fatalf("reported walkingDistanceMeters=%v exceeds maxWalk=400", j.Num("walkingDistanceMeters"))
	}

	// Very tight maxWalk=200 rejects both (even 0-walk transfers have 200m * 1.25 = 250m).
	if none := combineRailLegs3(first, middle, second, origins, dests, t0, speed, 200, "fastest"); len(none) != 0 {
		t.Fatalf("expected 0 journeys under maxWalk=200, got %+v", none)
	}

	// Non-positive maxWalk defaults to 2000m.
	if def := combineRailLegs3(first, middle, second, origins, dests, t0, speed, -50, "fastest"); len(def) != 1 || def[0].Legs[2].Trip != "s_fast_far" {
		t.Fatalf("expected negative maxWalk to default to 2000m, got %+v", def)
	}

	// Named-station (WalkM == 0) two-transfer journey succeeds with small maxWalk when transfers have 0m walk.
	namedOrigins := map[string]railEnd{"renfe\x00MAT": {Agency: "renfe", StopID: "MAT", Name: "Mataró", Lat: 41.53, Lon: 2.44}}
	namedDests := map[string]railEnd{"renfe\x00RIB": {Agency: "renfe", StopID: "RIB", Name: "Ribes", Lat: 42.30, Lon: 2.16}}
	if named := combineRailLegs3(first, middle, second, namedOrigins, namedDests, t0, speed, 50, "fastest"); len(named) != 1 || named[0].Legs[2].Trip != "s_slow_same" {
		t.Fatalf("expected 0-walk named-station two-transfer journey to succeed under maxWalk=50, got %+v", named)
	}
}

func TestRailLegsQueryBusDedupSuppressionAndWebPolledFallback(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("ARRIBO_GTFS_DIR", "")

	makeProf := func(code string, pts ...[2]float64) *rtLineProfile {
		stops := make([]rtLineStop, len(pts))
		for i, p := range pts {
			stops[i] = rtLineStop{ID: code + "_" + itoa(i), Name: code + " Stop " + itoa(i), Lat: p[0], Lon: p[1]}
		}
		return &rtLineProfile{Code: code, Directions: []rtLineDirection{{DirectionID: 0, Stops: stops, Geometry: pts}}}
	}

	buildBusTT := func(agencyID, routeCode string, stopA, stopB [2]float64) *rtTimetable {
		feed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,BusOp,http://example.invalid,Europe/Madrid\n",
			"routes.txt": fmt.Sprintf("route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,%s,Line %s,3\n", routeCode, routeCode),
			"stops.txt": fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nST_A,Stop A,%.4f,%.4f,0,\nST_B,Stop B,%.4f,%.4f,0,\n",
				stopA[0], stopA[1], stopB[0], stopB[1]),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":    "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nR1,ALL,T1,Stop B,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T1,08:10:00,08:10:00,ST_A,1\nT1,08:30:00,08:30:00,ST_B,2\n",
		}
		dbPath := gtfsTimetablePath(agencyID)
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dbPath, err)
		}
		zipPath := filepath.Join(t.TempDir(), agencyID+".zip")
		writeTestZip(t, zipPath, feed)
		if code := runGtfsImport([]string{agencyID, zipPath, dbPath}); code != 0 {
			t.Fatalf("runGtfsImport(%s) = %d", agencyID, code)
		}
		tt, err := openRtTimetable(dbPath)
		if err != nil {
			t.Fatalf("openRtTimetable(%s): %v", agencyID, err)
		}
		t.Cleanup(func() { _ = tt.db.Close() })
		return tt
	}

	depart := time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix()

	// 1. Overlapping amb and moventis_sarbus timetables: amb wins, moventis_sarbus legs are suppressed.
	t.Run("amb suppresses moventis_sarbus in planner", func(t *testing.T) {
		pA, pB := [2]float64{41.5463, 2.1086}, [2]float64{41.5194, 2.1267}
		ambTT := buildBusTT(ambAgencyID, "B1", pA, pB)
		sarbusTT := buildBusTT(movSarbusAgencyID, "B1", pA, pB)

		setTestRTCatalogOp(t, ambAgencyID, &rtCatalogOp{
			AgencyID: ambAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "B1", Name: "AMB B1"}},
			Profiles: map[string]*rtLineProfile{"B1": makeProf("B1", pA, pB)},
		})
		setTestRTCatalogOp(t, movSarbusAgencyID, &rtCatalogOp{
			AgencyID: movSarbusAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "B1", Name: "Sarbus B1"}},
			Profiles: map[string]*rtLineProfile{"B1": makeProf("B1", pA, pB)},
		})

		ambLegs, err := ambTT.railLegsQueryWithPlatforms(ctx, ambAgencyID, []string{"ST_A"}, true, depart, depart+3600)
		if err != nil {
			t.Fatalf("amb railLegsQueryWithPlatforms: %v", err)
		}
		if len(ambLegs) != 1 {
			t.Fatalf("expected 1 amb leg, got %d", len(ambLegs))
		}
		sarbusLegs, err := sarbusTT.railLegsQueryWithPlatforms(ctx, movSarbusAgencyID, []string{"ST_A"}, true, depart, depart+3600)
		if err != nil {
			t.Fatalf("moventis_sarbus railLegsQueryWithPlatforms: %v", err)
		}
		if len(sarbusLegs) != 0 {
			t.Fatalf("expected 0 suppressed moventis_sarbus legs when amb has loaded SQLite timetable, got %d", len(sarbusLegs))
		}
	})

	// 2. Overlapping gencat_bus and moventis_sarfa timetables: moventis_sarfa wins, gencat_bus legs are suppressed.
	t.Run("moventis_sarfa suppresses gencat_bus in planner", func(t *testing.T) {
		pA, pB := [2]float64{41.3940, 2.1830}, [2]float64{41.8490, 3.1280}
		sarfaTT := buildBusTT(movSarfaAgencyID, "1", pA, pB)
		gcTT := buildBusTT(gencatBusAgencyID, "L0134", pA, pB)

		setTestRTCatalogOp(t, movSarfaAgencyID, &rtCatalogOp{
			AgencyID: movSarfaAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "1", Name: "Barcelona - Costa Brava"}},
			Profiles: map[string]*rtLineProfile{"1": makeProf("1", pA, pB)},
		})
		setTestRTCatalogOp(t, gencatBusAgencyID, &rtCatalogOp{
			AgencyID: gencatBusAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "L0134", DisplayCode: "L0134", Name: "Barcelona - Costa Brava", SubAgency: "SARFA SL"}},
			Profiles: map[string]*rtLineProfile{"L0134": makeProf("L0134", pA, pB)},
		})

		sarfaLegs, err := sarfaTT.railLegsQueryWithPlatforms(ctx, movSarfaAgencyID, []string{"ST_A"}, true, depart, depart+3600)
		if err != nil {
			t.Fatalf("moventis_sarfa railLegsQueryWithPlatforms: %v", err)
		}
		if len(sarfaLegs) != 1 {
			t.Fatalf("expected 1 moventis_sarfa leg, got %d", len(sarfaLegs))
		}
		gcLegs, err := gcTT.railLegsQueryWithPlatforms(ctx, gencatBusAgencyID, []string{"ST_A"}, true, depart, depart+3600)
		if err != nil {
			t.Fatalf("gencat_bus railLegsQueryWithPlatforms: %v", err)
		}
		if len(gcLegs) != 0 {
			t.Fatalf("expected 0 suppressed gencat_bus legs when moventis_sarfa has loaded SQLite timetable, got %d", len(gcLegs))
		}
	})

	// 3. Web-polled operators (sagales, moventis, moventis_valles) without local SQLite timetables
	// must NEVER suppress gencat_bus legs in the planner.
	t.Run("web-polled winners preserve gencat_bus planner coverage", func(t *testing.T) {
		cases := []struct {
			name      string
			winnerID  string
			winnerCod string
			gcCode    string
			gcDisp    string
			subAgency string
			pA, pB    [2]float64
		}{
			{
				name:      "sagales",
				winnerID:  sagalesAgencyID,
				winnerCod: "e4",
				gcCode:    "L0885",
				gcDisp:    "E4",
				subAgency: "Barcelona Bus, SL",
				pA:        [2]float64{41.9790, 2.8170},
				pB:        [2]float64{41.7000, 2.8460},
			},
			{
				name:      "moventis",
				winnerID:  movAgencyID,
				winnerCod: "C-10",
				gcCode:    "0010",
				gcDisp:    "C10",
				subAgency: "Empresa Casas, SA",
				pA:        [2]float64{41.5385, 2.4450},
				pB:        [2]float64{41.3910, 2.1810},
			},
			{
				name:      "moventis_valles",
				winnerID:  movVallesAgencyID,
				winnerCod: "CV1",
				gcCode:    "L0999",
				gcDisp:    "L0999",
				subAgency: "Marfina Bus, SA",
				pA:        [2]float64{41.4730, 2.0860},
				pB:        [2]float64{41.4910, 2.1030},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gcTT := buildBusTT(gencatBusAgencyID, tc.gcCode, tc.pA, tc.pB)
				setTestRTCatalogOp(t, tc.winnerID, &rtCatalogOp{
					AgencyID: tc.winnerID,
					Mode:     "bus",
					Lines:    []rtRoute{{Code: tc.winnerCod, Name: "Live " + tc.winnerCod}},
					Profiles: map[string]*rtLineProfile{tc.winnerCod: makeProf(tc.winnerCod, tc.pA, tc.pB)},
				})
				setTestRTCatalogOp(t, gencatBusAgencyID, &rtCatalogOp{
					AgencyID: gencatBusAgencyID,
					Mode:     "bus",
					Lines:    []rtRoute{{Code: tc.gcCode, DisplayCode: tc.gcDisp, Name: "Gencat " + tc.gcDisp, SubAgency: tc.subAgency}},
					Profiles: map[string]*rtLineProfile{tc.gcCode: makeProf(tc.gcCode, tc.pA, tc.pB)},
				})

				// Confirm catalog suppresses gencat_bus in favor of the web-polled operator...
				dedup := getBusDedupSnapshot()
				if w, ok := dedup.superseder(gencatBusAgencyID, tc.gcCode); !ok || w != tc.winnerID {
					t.Fatalf("expected catalog to suppress gencat_bus:%s in favor of %s, got (%q, %v)", tc.gcCode, tc.winnerID, w, ok)
				}
				// ...while the planner still returns the gencat_bus leg because winner has no SQLite timetable.
				gcLegs, err := gcTT.railLegsQueryWithPlatforms(ctx, gencatBusAgencyID, []string{"ST_A"}, true, depart, depart+3600)
				if err != nil {
					t.Fatalf("gencat_bus railLegsQueryWithPlatforms: %v", err)
				}
				if len(gcLegs) != 1 {
					t.Fatalf("expected gencat_bus leg preserved when catalog winner is web-polled %s, got %d legs", tc.winnerID, len(gcLegs))
				}
			})
		}
	})
}

func TestPlannerScopedRouteIDDedupAndStopIndex(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("ARRIBO_GTFS_DIR", "")
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	depart := time.Date(2026, 5, 12, 8, 0, 0, 0, madrid).Unix()

	importFeed := func(agencyID string, feed map[string]string) *rtTimetable {
		t.Helper()
		dbPath := gtfsTimetablePath(agencyID)
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dbPath, err)
		}
		zipPath := filepath.Join(t.TempDir(), agencyID+".zip")
		writeTestZip(t, zipPath, feed)
		if code := runGtfsImport([]string{agencyID, zipPath, dbPath}); code != 0 {
			t.Fatalf("runGtfsImport(%s) = %d", agencyID, code)
		}
		tt, err := openRtTimetable(dbPath)
		if err != nil {
			t.Fatalf("openRtTimetable(%s): %v", agencyID, err)
		}
		t.Cleanup(func() { _ = tt.db.Close() })
		return tt
	}

	makeProf := func(code string, stops ...rtLineStop) *rtLineProfile {
		geom := make([][2]float64, len(stops))
		for i, st := range stops {
			geom[i] = [2]float64{st.Lat, st.Lon}
		}
		return &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{DirectionID: 0, Stops: stops, Geometry: geom}},
		}
	}

	// 1. Colliding gencat_bus routes with the same short_name suppress only the
	// duplicate route_id and retain the unrelated town route.
	t.Run("colliding gencat_bus short_name suppresses only duplicate route_id", func(t *testing.T) {
		pDupA, pDupB := [2]float64{41.3900, 2.1700}, [2]float64{41.4000, 2.1800}
		pTownA, pTownB := [2]float64{41.1500, 1.1100}, [2]float64{41.1600, 1.1200}

		ambFeed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,AMB,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nAMB_L1,A,L1,AMB L1,3\n",
			"stops.txt": fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n"+
				"AMB_A,AMB A,%.4f,%.4f,0,\nAMB_B,AMB B,%.4f,%.4f,0,\n",
				pDupA[0], pDupA[1], pDupB[0], pDupB[1]),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":    "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nAMB_L1,ALL,T_AMB,AMB B,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_AMB,08:10:00,08:10:00,AMB_A,1\nT_AMB,08:25:00,08:25:00,AMB_B,2\n",
		}
		importFeed(ambAgencyID, ambFeed)
		setTestRTCatalogOp(t, ambAgencyID, &rtCatalogOp{
			AgencyID: ambAgencyID,
			Mode:     "bus",
			Lines:    []rtRoute{{Code: "L1", Name: "AMB L1", RouteIDs: []string{"AMB_L1"}}},
			Profiles: map[string]*rtLineProfile{
				"L1": makeProf("L1",
					rtLineStop{ID: "AMB_A", Name: "AMB A", Lat: pDupA[0], Lon: pDupA[1]},
					rtLineStop{ID: "AMB_B", Name: "AMB B", Lat: pDupB[0], Lon: pDupB[1]},
				),
			},
		})

		cases := []struct {
			name     string
			dupRID   string
			otherRID string
			dupFirst bool
		}{
			{name: "duplicate first with route_id equal to short_name", dupRID: "L1", otherRID: "L1_TOWN", dupFirst: true},
			{name: "duplicate second rekeyed from short_name to route_id", dupRID: "L1_DUP", otherRID: "L1_TOWN", dupFirst: false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				routesTxt := "route_id,agency_id,route_short_name,route_long_name,route_type\n"
				if tc.dupFirst {
					routesTxt += fmt.Sprintf("%s,A,L1,Dup L1,3\n%s,A,L1,Town L1,3\n", tc.dupRID, tc.otherRID)
				} else {
					routesTxt += fmt.Sprintf("%s,A,L1,Town L1,3\n%s,A,L1,Dup L1,3\n", tc.otherRID, tc.dupRID)
				}
				gcFeed := map[string]string{
					"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,Gencat,http://example.invalid,Europe/Madrid\n",
					"routes.txt": routesTxt,
					"stops.txt": fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n"+
						"DUP_A,Dup A,%.4f,%.4f,0,\nDUP_B,Dup B,%.4f,%.4f,0,\n"+
						"TOWN_A,Town A,%.4f,%.4f,0,\nTOWN_B,Town B,%.4f,%.4f,0,\n",
						pDupA[0], pDupA[1], pDupB[0], pDupB[1], pTownA[0], pTownA[1], pTownB[0], pTownB[1]),
					"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
					"trips.txt": fmt.Sprintf("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n"+
						"%s,ALL,T_DUP,Dup B,0,\n%s,ALL,T_TOWN,Town B,0,\n", tc.dupRID, tc.otherRID),
					"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
						"T_DUP,08:10:00,08:10:00,DUP_A,1\nT_DUP,08:25:00,08:25:00,DUP_B,2\n" +
						"T_TOWN,08:12:00,08:12:00,TOWN_A,1\nT_TOWN,08:28:00,08:28:00,TOWN_B,2\n",
				}
				gcTT := importFeed(gencatBusAgencyID, gcFeed)
				// Ensure both rows share short_name="L1" in SQLite so suppression MUST match by route_id, not short_name.
				rwDB, err := sql.Open("sqlite", gtfsTimetablePath(gencatBusAgencyID))
				if err != nil {
					t.Fatalf("open rw sqlite: %v", err)
				}
				if _, err := rwDB.Exec(`UPDATE routes SET short_name = 'L1'`); err != nil {
					_ = rwDB.Close()
					t.Fatalf("update short_name: %v", err)
				}
				_ = rwDB.Close()
				_ = gcTT.db.Close()
				gcTT, err = openRtTimetable(gtfsTimetablePath(gencatBusAgencyID))
				if err != nil {
					t.Fatalf("reopen gencat_bus tt: %v", err)
				}
				t.Cleanup(func() { _ = gcTT.db.Close() })

				dupCode, otherCode := "L1", tc.otherRID
				if !tc.dupFirst {
					otherCode, dupCode = "L1", tc.dupRID
				}
				dupRoute := rtRoute{Code: dupCode, DisplayCode: "L1", Name: "Dup L1", RouteIDs: []string{tc.dupRID}}
				otherRoute := rtRoute{Code: otherCode, DisplayCode: "L1", Name: "Town L1", RouteIDs: []string{tc.otherRID}}
				lines := []rtRoute{dupRoute, otherRoute}
				if !tc.dupFirst {
					lines = []rtRoute{otherRoute, dupRoute}
				}
				setTestRTCatalogOp(t, gencatBusAgencyID, &rtCatalogOp{
					AgencyID: gencatBusAgencyID,
					Mode:     "bus",
					Lines:    lines,
					Profiles: map[string]*rtLineProfile{
						dupCode: makeProf(dupCode,
							rtLineStop{ID: "DUP_A", Name: "Dup A", Lat: pDupA[0], Lon: pDupA[1]},
							rtLineStop{ID: "DUP_B", Name: "Dup B", Lat: pDupB[0], Lon: pDupB[1]},
						),
						otherCode: makeProf(otherCode,
							rtLineStop{ID: "TOWN_A", Name: "Town A", Lat: pTownA[0], Lon: pTownA[1]},
							rtLineStop{ID: "TOWN_B", Name: "Town B", Lat: pTownB[0], Lon: pTownB[1]},
						),
					},
				})

				suppressed := plannerSuppressedLinesForAgency(gencatBusAgencyID)
				if _, ok := suppressed[tc.dupRID]; !ok {
					t.Fatalf("expected duplicate route_id %q in plannerSuppressedLinesForAgency, got %v", tc.dupRID, suppressed)
				}
				if _, ok := suppressed[tc.otherRID]; ok {
					t.Fatalf("expected unrelated route_id %q not to be suppressed, got %v", tc.otherRID, suppressed)
				}

				dupLegs, err := gcTT.railLegsQueryWithPlatforms(ctx, gencatBusAgencyID, []string{"DUP_A"}, true, depart, depart+3600)
				if err != nil {
					t.Fatalf("railLegsQueryWithPlatforms(DUP_A): %v", err)
				}
				if len(dupLegs) != 0 {
					t.Fatalf("expected duplicate route_id %q leg to be suppressed, got %+v", tc.dupRID, dupLegs)
				}

				townLegs, err := gcTT.railLegsQueryWithPlatforms(ctx, gencatBusAgencyID, []string{"TOWN_A"}, true, depart, depart+3600)
				if err != nil {
					t.Fatalf("railLegsQueryWithPlatforms(TOWN_A): %v", err)
				}
				if len(townLegs) != 1 || townLegs[0].Trip != "T_TOWN" || townLegs[0].Line != "L1" {
					t.Fatalf("expected unrelated town route_id %q leg retained with Line=L1, got %+v", tc.otherRID, townLegs)
				}
			})
		}
	})

	// 2. plannerSuppressedLinesForAgency("gencat_bus") does not suppress Lleida
	// interurban routes L0425, L0271, L0756, L0755 when moventis_lleida SQLite
	// contains only urban routes.
	t.Run("Lleida interurban gencat_bus routes stay unsuppressed in planner", func(t *testing.T) {
		sharedRailTT.close()
		pUrbA, pUrbB := [2]float64{41.6176, 0.6200}, [2]float64{41.6250, 0.6300}
		lleidaUrbanFeed := map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,Autobusos de Lleida,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n129,A,1,Lleida Urban 1,3\n",
			"stops.txt": fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n"+
				"LU_A,Lleida Estacio,%.4f,%.4f,0,\nLU_B,Lleida Centre,%.4f,%.4f,0,\n",
				pUrbA[0], pUrbA[1], pUrbB[0], pUrbB[1]),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":    "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n129,ALL,T_LU1,Lleida Centre,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_LU1,08:05:00,08:05:00,LU_A,1\nT_LU1,08:15:00,08:15:00,LU_B,2\n",
		}
		importFeed(movLleidaAgencyID, lleidaUrbanFeed)

		interurbans := []struct {
			movCode  string
			movID    string
			gcRID    string
			pA, pB   [2]float64
			stopName string
		}{
			{"120", "178", "L0425", [2]float64{41.6176, 0.6200}, [2]float64{41.4500, 0.7380}, "L'Albagés Plaça"},
			{"121", "177", "L0271", [2]float64{41.6176, 0.6200}, [2]float64{41.4660, 0.6880}, "El Cogul Centre"},
			{"122", "180", "L0756", [2]float64{41.6176, 0.6200}, [2]float64{41.5340, 0.5140}, "Torres de Segre Sud"},
			{"401", "181", "L0755", [2]float64{41.5630, 0.5240}, [2]float64{41.5340, 0.5140}, "Alcarràs Nord"},
		}

		lleidaLines := []rtRoute{{Code: "1", Name: "Lleida Urban 1", RouteIDs: []string{"129"}}}
		lleidaProfs := map[string]*rtLineProfile{
			"1": makeProf("1",
				rtLineStop{ID: "LU_A", Name: "Lleida Estacio", Lat: pUrbA[0], Lon: pUrbA[1]},
				rtLineStop{ID: "LU_B", Name: "Lleida Centre", Lat: pUrbB[0], Lon: pUrbB[1]},
			),
		}
		gcLines := []rtRoute{{Code: "L_URB_1", DisplayCode: "1", Name: "Gencat Lleida Urban 1", SubAgency: "Autobusos de Lleida", RouteIDs: []string{"L_URB_1"}}}
		gcProfs := map[string]*rtLineProfile{
			"L_URB_1": makeProf("L_URB_1",
				rtLineStop{ID: "GC_LU_A", Name: "Lleida Estacio", Lat: pUrbA[0], Lon: pUrbA[1]},
				rtLineStop{ID: "GC_LU_B", Name: "Lleida Centre", Lat: pUrbB[0], Lon: pUrbB[1]},
			),
		}

		var gcRoutesBuf, gcStopsBuf, gcTripsBuf, gcStopTimesBuf strings.Builder
		gcRoutesBuf.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type\nL_URB_1,A,1,Gencat Lleida Urban 1,3\n")
		gcStopsBuf.WriteString(fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nGC_LU_A,Lleida Estacio,%.4f,%.4f,0,\nGC_LU_B,Lleida Centre,%.4f,%.4f,0,\n",
			pUrbA[0], pUrbA[1], pUrbB[0], pUrbB[1]))
		gcTripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\nL_URB_1,ALL,T_GC_URB,Lleida Centre,0,\n")
		gcStopTimesBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT_GC_URB,08:10:00,08:10:00,GC_LU_A,1\nT_GC_URB,08:20:00,08:20:00,GC_LU_B,2\n")

		for _, iu := range interurbans {
			lleidaLines = append(lleidaLines, rtRoute{Code: iu.movCode, Name: "Lleida " + iu.movCode, RouteIDs: []string{iu.movID}})
			lleidaProfs[iu.movCode] = makeProf(iu.movCode,
				rtLineStop{ID: "ML_" + iu.movCode + "_A", Name: "Lleida", Lat: iu.pA[0], Lon: iu.pA[1]},
				rtLineStop{ID: "ML_" + iu.movCode + "_B", Name: "Dest " + iu.movCode, Lat: iu.pB[0], Lon: iu.pB[1]},
			)
			gcLines = append(gcLines, rtRoute{Code: iu.gcRID, DisplayCode: iu.gcRID, Name: "Gencat " + iu.gcRID, SubAgency: "Autobusos de Lleida", RouteIDs: []string{iu.gcRID}})
			gcProfs[iu.gcRID] = makeProf(iu.gcRID,
				rtLineStop{ID: "GC_" + iu.gcRID + "_A", Name: "Lleida", Lat: iu.pA[0], Lon: iu.pA[1]},
				rtLineStop{ID: "GC_" + iu.gcRID + "_B", Name: iu.stopName, Lat: iu.pB[0], Lon: iu.pB[1]},
			)
			gcRoutesBuf.WriteString(fmt.Sprintf("%s,A,%s,Gencat %s,3\n", iu.gcRID, iu.gcRID, iu.gcRID))
			gcStopsBuf.WriteString(fmt.Sprintf("GC_%s_A,Lleida,%.4f,%.4f,0,\nGC_%s_B,%s,%.4f,%.4f,0,\n",
				iu.gcRID, iu.pA[0], iu.pA[1], iu.gcRID, iu.stopName, iu.pB[0], iu.pB[1]))
			gcTripsBuf.WriteString(fmt.Sprintf("%s,ALL,T_%s,%s,0,\n", iu.gcRID, iu.gcRID, iu.stopName))
			gcStopTimesBuf.WriteString(fmt.Sprintf("T_%s,08:15:00,08:15:00,GC_%s_A,1\nT_%s,08:45:00,08:45:00,GC_%s_B,2\n",
				iu.gcRID, iu.gcRID, iu.gcRID, iu.gcRID))
		}

		gcTT := importFeed(gencatBusAgencyID, map[string]string{
			"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,Gencat,http://example.invalid,Europe/Madrid\n",
			"routes.txt":     gcRoutesBuf.String(),
			"stops.txt":      gcStopsBuf.String(),
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":      gcTripsBuf.String(),
			"stop_times.txt": gcStopTimesBuf.String(),
		})
		setTestRTCatalogOp(t, movLleidaAgencyID, &rtCatalogOp{
			AgencyID: movLleidaAgencyID,
			Mode:     "bus",
			Lines:    lleidaLines,
			Profiles: lleidaProfs,
		})
		setTestRTCatalogOp(t, gencatBusAgencyID, &rtCatalogOp{
			AgencyID: gencatBusAgencyID,
			Mode:     "bus",
			Lines:    gcLines,
			Profiles: gcProfs,
		})

		// Rider-facing catalog dedup still suppresses all 4 Lleida interurban gencat_bus routes.
		catDedup := getBusDedupSnapshot()
		for _, iu := range interurbans {
			if w, ok := catDedup.superseder(gencatBusAgencyID, iu.gcRID); !ok || w != movLleidaAgencyID {
				t.Fatalf("expected catalog dedup to suppress gencat_bus:%s in favor of moventis_lleida, got (%q, %v)", iu.gcRID, w, ok)
			}
		}

		// Planner dedup suppresses urban L_URB_1 but does NOT suppress L0425, L0271, L0756, L0755.
		plannerSuppressed := plannerSuppressedLinesForAgency(gencatBusAgencyID)
		if _, ok := plannerSuppressed["L_URB_1"]; !ok {
			t.Fatalf("expected urban route L_URB_1 to be suppressed by moventis_lleida SQLite, got %v", plannerSuppressed)
		}
		for _, iu := range interurbans {
			if _, ok := plannerSuppressed[iu.gcRID]; ok {
				t.Fatalf("expected Lleida interurban route %s NOT to be suppressed in planner, got %v", iu.gcRID, plannerSuppressed)
			}
			legs, err := gcTT.railLegsQueryWithPlatforms(ctx, gencatBusAgencyID, []string{"GC_" + iu.gcRID + "_A"}, true, depart, depart+3600)
			if err != nil {
				t.Fatalf("railLegsQueryWithPlatforms(%s): %v", iu.gcRID, err)
			}
			if len(legs) != 1 || legs[0].Line != iu.gcRID {
				t.Fatalf("expected 1 scheduled gencat_bus leg for %s, got %+v", iu.gcRID, legs)
			}
		}
	})

	// 3 & 4. railEndsFor resolves stops served exclusively by retained gencat_bus
	// fallback routes (for moventis, sagales, moventis_valles, and Lleida interurban)
	// for both named and coordinate queries, while searchCatalogStops and
	// nearbyCatalogStops continue hiding them from rider-facing catalog endpoints.
	t.Run("planner stop index resolves fallback gencat_bus stops while catalog hides them", func(t *testing.T) {
		sharedRailTT.close()
		pUrbA, pUrbB := [2]float64{41.6176, 0.6200}, [2]float64{41.6250, 0.6300}
		importFeed(movLleidaAgencyID, map[string]string{
			"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,Autobusos de Lleida,http://example.invalid,Europe/Madrid\n",
			"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n129,A,1,Lleida Urban 1,3\n",
			"stops.txt": fmt.Sprintf("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n"+
				"LU_A,Lleida Estacio,%.4f,%.4f,0,\nLU_B,Lleida Centre,%.4f,%.4f,0,\n",
				pUrbA[0], pUrbA[1], pUrbB[0], pUrbB[1]),
			"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20200101,20351231\n",
			"trips.txt":    "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n129,ALL,T_LU1,Lleida Centre,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				"T_LU1,08:05:00,08:05:00,LU_A,1\nT_LU1,08:15:00,08:15:00,LU_B,2\n",
		})

		corridors := []struct {
			name        string
			winnerID    string
			winnerCode  string
			winnerRID   string
			gcCode      string
			gcDisp      string
			subAgency   string
			sharedA     [2]float64
			sharedB     [2]float64
			exclusiveID string
			exclusiveNm string
			exclusivePt [2]float64
		}{
			{
				name:        "moventis",
				winnerID:    movAgencyID,
				winnerCode:  "C-10",
				gcCode:      "0010",
				gcDisp:      "C10",
				subAgency:   "Empresa Casas, SA",
				sharedA:     [2]float64{41.5385, 2.4450},
				sharedB:     [2]float64{41.3910, 2.1810},
				exclusiveID: "GC_MOV_EXCL",
				exclusiveNm: "Vilassar Fallback Exclusiva",
				exclusivePt: [2]float64{41.5050, 2.3900},
			},
			{
				name:        "sagales",
				winnerID:    sagalesAgencyID,
				winnerCode:  "e4",
				gcCode:      "L0885",
				gcDisp:      "E4",
				subAgency:   "Barcelona Bus, SL",
				sharedA:     [2]float64{41.9790, 2.8170},
				sharedB:     [2]float64{41.7000, 2.8460},
				exclusiveID: "GC_SAG_EXCL",
				exclusiveNm: "Caldes Malavella Fallback",
				exclusivePt: [2]float64{41.8380, 2.8090},
			},
			{
				name:        "moventis_valles",
				winnerID:    movVallesAgencyID,
				winnerCode:  "CV1",
				gcCode:      "L0999",
				gcDisp:      "L0999",
				subAgency:   "Marfina Bus, SA",
				sharedA:     [2]float64{41.4730, 2.0860},
				sharedB:     [2]float64{41.4910, 2.1030},
				exclusiveID: "GC_VAL_EXCL",
				exclusiveNm: "Canaletes Fallback Vallès",
				exclusivePt: [2]float64{41.4820, 2.0940},
			},
			{
				name:        "moventis_lleida_interurban",
				winnerID:    movLleidaAgencyID,
				winnerCode:  "120",
				winnerRID:   "178",
				gcCode:      "L0425",
				gcDisp:      "L0425",
				subAgency:   "Autobusos de Lleida",
				sharedA:     [2]float64{41.6176, 0.6200},
				sharedB:     [2]float64{41.4500, 0.7380},
				exclusiveID: "GC_LLE_EXCL",
				exclusiveNm: "Aspa Fallback Segrià",
				exclusivePt: [2]float64{41.4970, 0.6710},
			},
		}

		var gcLines []rtRoute
		gcProfs := map[string]*rtLineProfile{}
		for _, c := range corridors {
			var winnerRIDs []string
			if c.winnerRID != "" {
				winnerRIDs = []string{c.winnerRID}
			}
			setTestRTCatalogOp(t, c.winnerID, &rtCatalogOp{
				AgencyID: c.winnerID,
				Mode:     "bus",
				Lines:    []rtRoute{{Code: c.winnerCode, Name: "Live " + c.winnerCode, RouteIDs: winnerRIDs}},
				Profiles: map[string]*rtLineProfile{
					c.winnerCode: makeProf(c.winnerCode,
						rtLineStop{ID: c.winnerID + "_A", Name: "Hub A " + c.name, Lat: c.sharedA[0], Lon: c.sharedA[1]},
						rtLineStop{ID: c.winnerID + "_B", Name: "Hub B " + c.name, Lat: c.sharedB[0], Lon: c.sharedB[1]},
					),
				},
			})
			gcLines = append(gcLines, rtRoute{
				Code:        c.gcCode,
				DisplayCode: c.gcDisp,
				Name:        "Gencat " + c.gcDisp,
				SubAgency:   c.subAgency,
				RouteIDs:    []string{c.gcCode},
			})
			gcProfs[c.gcCode] = makeProf(c.gcCode,
				rtLineStop{ID: c.gcCode + "_A", Name: "Hub A " + c.name, Lat: c.sharedA[0], Lon: c.sharedA[1]},
				rtLineStop{ID: c.exclusiveID, Name: c.exclusiveNm, Lat: c.exclusivePt[0], Lon: c.exclusivePt[1]},
				rtLineStop{ID: c.gcCode + "_B", Name: "Hub B " + c.name, Lat: c.sharedB[0], Lon: c.sharedB[1]},
			)
		}
		setTestRTCatalogOp(t, gencatBusAgencyID, &rtCatalogOp{
			AgencyID: gencatBusAgencyID,
			Mode:     "bus",
			Lines:    gcLines,
			Profiles: gcProfs,
		})

		for _, c := range corridors {
			t.Run(c.name, func(t *testing.T) {
				// Named query in planner resolves the exclusive gencat_bus stop.
				namedEnds := railEndsFor(c.exclusiveNm, 0, 0, false, 800)
				if _, ok := namedEnds[gencatBusAgencyID+"\x00"+c.exclusiveID]; !ok {
					t.Fatalf("railEndsFor(named=%q) did not resolve gencat_bus:%s, got %+v", c.exclusiveNm, c.exclusiveID, namedEnds)
				}

				// Coordinate query in planner resolves the exclusive gencat_bus stop.
				coordEnds := railEndsFor("", c.exclusivePt[0], c.exclusivePt[1], true, 800)
				if _, ok := coordEnds[gencatBusAgencyID+"\x00"+c.exclusiveID]; !ok {
					t.Fatalf("railEndsFor(coords) did not resolve gencat_bus:%s, got %+v", c.exclusiveID, coordEnds)
				}

				// Transfer bridge lookup also finds the exclusive gencat_bus stop.
				bridges := bridgeStopsForSecond([]railLeg{{
					Agency:    "fgc",
					BoardStop: "FGC_NEAR",
					BoardLat:  c.exclusivePt[0] + 0.0005,
					BoardLon:  c.exclusivePt[1],
				}})
				foundBridge := false
				for _, sid := range bridges[gencatBusAgencyID] {
					if sid == c.exclusiveID {
						foundBridge = true
						break
					}
				}
				if !foundBridge {
					t.Fatalf("bridgeStopsForSecond did not include gencat_bus:%s, got %+v", c.exclusiveID, bridges[gencatBusAgencyID])
				}

				// Rider-facing catalog stop search continues hiding the deduplicated gencat_bus stop.
				catSearch := searchCatalogStops(c.exclusiveNm, 10)
				for _, raw := range catSearch {
					if obj, ok := raw.(*Obj); ok && obj.Str("agencyId") == gencatBusAgencyID && obj.Str("stopId") == c.exclusiveID {
						t.Fatalf("searchCatalogStops leaked deduplicated gencat_bus:%s", c.exclusiveID)
					}
				}

				// Rider-facing nearby stop lookup continues hiding the deduplicated gencat_bus stop.
				catNearby := nearbyCatalogStops(c.exclusivePt[0], c.exclusivePt[1], 300, 10)
				for _, obj := range catNearby {
					if obj.Str("agencyId") == gencatBusAgencyID && obj.Str("id") == c.exclusiveID {
						t.Fatalf("nearbyCatalogStops leaked deduplicated gencat_bus:%s", c.exclusiveID)
					}
				}
			})
		}
	})
}
