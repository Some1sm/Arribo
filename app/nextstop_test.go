package main

import (
	"context"
	"testing"
	"time"
)

// A street with five stops 500 m apart, driven both ways; the line turns at
// its ends.
func streetLine() (*rtCatalogOp, func(m float64) LatLon) {
	at := func(m float64) LatLon { return LatLon{41.40, 2.10 + m/(111320*0.75011)} }
	names := []string{"Alba", "Bruc", "Camp", "Dalt", "Estació"}
	there, back := rtLineDirection{DirectionID: 0, Headsign: "Estació"}, rtLineDirection{DirectionID: 1, Headsign: "Alba"}
	for i, n := range names {
		p, q := at(float64(i)*500), at(2000-float64(i)*500)
		there.Stops = append(there.Stops, &rtLineStop{ID: n, Name: n, Lat: p.Lat, Lon: p.Lon})
		m := names[len(names)-1-i]
		back.Stops = append(back.Stops, &rtLineStop{ID: m, Name: m, Lat: q.Lat, Lon: q.Lon})
		there.Geometry, back.Geometry = append(there.Geometry, [2]float64{p.Lat, p.Lon}), append(back.Geometry, [2]float64{q.Lat, q.Lon})
	}
	return &rtCatalogOp{
		AgencyID: ambAgencyID, Lines: []rtRoute{{Code: "X9", Name: "Prova"}},
		Profiles: map[string]*rtLineProfile{"X9": {Code: "X9", Directions: []rtLineDirection{there, back}}},
	}, at
}

func TestNextStopFromTheWayABusMoves(t *testing.T) {
	op, at := streetLine()
	old, had := rtCatalog.Load(ambAgencyID)
	rtCatalog.Store(ambAgencyID, op)
	s := newBusSpeedStore("")
	prev := busSpeedsLive.Swap(s)
	t.Cleanup(func() {
		busSpeedsLive.Store(prev)
		if had {
			rtCatalog.Store(ambAgencyID, old)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
	})
	now := time.Now().Truncate(time.Second)
	clock := now.Add(-10 * time.Minute)
	drive := func(bus string, metres ...float64) *Obj {
		t.Helper()
		for _, m := range metres {
			p := at(m)
			clock = clock.Add(20 * time.Second)
			s.observe(context.Background(), []busFix{{ambAgencyID, "X9", bus, p.Lat, p.Lon, clock.Unix(), 0, 0}})
		}
		p := at(metres[len(metres)-1])
		// The feed says direction 1, AMB's way of writing 0, whichever way it goes.
		return ambCatalogVehicleJSONWithTrips(ambVeh{Line: "X9", Dir: 1, Lat: p.Lat, Lon: p.Lon, VehID: bus, ObservedAt: now}, now, now, ambOperator, op, op.Lines[0], true, nil)
	}
	check := func(o *Obj, dir, dest, from, to any, metres float64) {
		t.Helper()
		if o.Get("directionId") != dir || o.Get("destination") != dest || o.Get("fromStop") != from || o.Get("toStop") != to || (to != nil && (o.Num("nextStopMeters") < metres-3 || o.Num("nextStopMeters") > metres+3)) {
			t.Errorf("got %s, want direction %v to %v, between %v and %v, %v m", toJSON(o), dir, dest, from, to, metres)
		}
	}
	unknown := Undefined
	first := drive("1", 1200)
	if first.Get("destination") != nil || first.Get("directionId") != nil || first.Get("toStop") != nil {
		t.Errorf("nothing is known of a bus seen once in the middle of its line: %s", toJSON(first))
	}
	check(drive("1", 1350), "0", "Estació", "Camp", "Dalt", 150)
	check(drive("2", 1350, 1200), "1", "Alba", "Dalt", "Camp", 200) // against the direction of the feed
	if b := drive("2", 1100).Num("bearing"); b < 260 || b > 280 {
		t.Errorf("it drives west, not to %v", b)
	}
	check(drive("3", 850, 1010), "0", "Estació", "Bruc", "Camp", 0) // beside the stop
	check(drive("3", 1040), "0", "Estació", "Camp", "Dalt", 460)    // and past it
	check(drive("4", 1990, 1992), nil, nil, unknown, "Estació", 8)  // parked at an end since the start
	check(drive("5", 1500, 1995), "0", "Estació", "Dalt", "Estació", 5)
	check(drive("5", 1960), "0", "Estació", "Dalt", "Estació", 40)
	check(drive("5", 1800), "1", "Alba", "Estació", "Dalt", 300) // it has turned round

	// Off its path nothing is said of its stops; the way it goes still holds.
	p := at(1400)
	clock = clock.Add(20 * time.Second)
	s.observe(context.Background(), []busFix{{ambAgencyID, "X9", "5", p.Lat + 0.002, p.Lon, clock.Unix(), 0, 0}})
	if a := s.aheadOf(ambAgencyID, "X9", "5", now); a == nil || a.next != "" || a.dir != 1 || a.headsign != "Alba" {
		t.Errorf("off its path: %+v", a)
	}
	if s.aheadOf(ambAgencyID, "X9", "5", now.Add(time.Hour)) != nil {
		t.Error("an old answer is no answer")
	}
	clock = clock.Add(time.Hour)
	drive("6", 100)
	if len(s.tracks) != 1 {
		t.Errorf("%d buses remembered, want the one still driving", len(s.tracks))
	}
}

func TestNextStopLeavesDoubtsOpen(t *testing.T) {
	op, at := streetLine()
	line := func(d *rtLineDirection) *busSpeedRoute {
		return newBusSpeedRoute(busSpeedPath{dir: d.DirectionID, headsign: d.Headsign, stops: d.Stops, path: d.Geometry}, nil)
	}
	fix := func(m float64, sec int64) busFix {
		p := at(m)
		return busFix{lat: p.Lat, lon: p.Lon, at: sec, dir: -1}
	}
	// Two branches over the same street with other stops: either may be next.
	short := op.Profiles["X9"].Directions[0]
	short.DirectionID, short.Stops = 2, []*rtLineStop{short.Stops[0], short.Stops[4]}
	var b busTrack
	routes := []*busSpeedRoute{line(&op.Profiles["X9"].Directions[0]), line(&short)}
	b.note(fix(600, 0), routes)
	b.note(fix(800, 20), routes)
	if b.ahead != nil {
		t.Errorf("two stops are possible, got %+v", b.ahead)
	}
	known := fix(900, 40)
	known.dir = 2 // here the feed's direction settles it
	if b.note(known, routes); b.ahead == nil || b.ahead.next != "Estació" {
		t.Errorf("got %+v, want the branch the feed names", b.ahead)
	}

	// A stop that is not on the path may be the next one.
	far := op.Profiles["X9"].Directions[0]
	far.Stops = append([]*rtLineStop(nil), far.Stops...)
	far.Stops[2].Lat += 0.01
	var c busTrack
	routes = []*busSpeedRoute{line(&far)}
	c.note(fix(600, 0), routes)
	c.note(fix(800, 20), routes)
	if c.ahead != nil {
		t.Errorf("Camp could not be placed, so Dalt is not known to be next: %+v", c.ahead)
	}
}
