package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testRoadStops = 9
	testRoadGap   = 600.0 // m between stops
	testRoadSecs  = 90    // s between stops: 24 km/h
)

// testRoad is a straight road east with a stop every 600 m.
func testRoad() *tripPattern {
	p := &tripPattern{}
	perM := 1 / (111320 * math.Cos(41.4*math.Pi/180))
	for i := 0; i < testRoadStops; i++ {
		x := float64(i) * testRoadGap
		id := fmt.Sprintf("S%d", i)
		p.stops = append(p.stops, &rtLineStop{ID: id, Name: "Stop " + id, Lat: 41.4, Lon: 2 + x*perM})
		p.path = append(p.path, LatLon{41.4, 2 + x*perM})
		p.alongM = append(p.alongM, x)
	}
	p.cum = cumulativeM(p.path)
	copy(p.alongM, p.cum)
	return p
}

func testGpsTrip(p *tripPattern, id string, ref int64, start int32) *gpsTrip {
	t := &plannedTrip{id: id, line: "L", pat: p}
	for i := range p.stops {
		t.secs = append(t.secs, start+int32(i*testRoadSecs))
	}
	return &gpsTrip{dayTrip{id, ref, start, t.secs[len(t.secs)-1]}, t}
}

// at is where a bus that left at `left` is, on the usual pace.
func testFix(p *tripPattern, bus string, left, now int64) busFix {
	x := math.Max(0, float64(now-left)/testRoadSecs*testRoadGap)
	lon := p.path[0].Lon + (p.path[len(p.path)-1].Lon-p.path[0].Lon)*x/p.cum[len(p.cum)-1]
	return busFix{agencyID: "x", line: "L", vehicle: bus, lat: 41.4, lon: lon, at: now}
}

const testDay = int64(1798000000)

func drive(l *gpsLine, p *tripPattern, bus string, left, from, to int64, set func(*busFix)) *gpsBus {
	var b *gpsBus
	for now := from; now <= to; now += 20 {
		f := testFix(p, bus, left, now)
		if set != nil {
			set(&f)
		}
		b = l.follow(f, nil)
	}
	return b
}

func TestBusIsPutOnItsTrip(t *testing.T) {
	p := testRoad()
	l := &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0), testGpsTrip(p, "b", testDay, 3600)}}
	var left []int
	var lates []float64
	l.passed = func(b *gpsBus, stop int, at float64) {
		left = append(left, stop)
		lates = append(lates, at-float64(b.trip.ref)-float64(b.trip.secs[stop]))
	}
	// Two minutes after its time, and nearly an hour before the next trip.
	b := drive(l, p, "1", testDay+120, testDay+120, testDay+120+5*testRoadSecs, nil)
	if b.trip == nil || b.trip.dayTrip.id != "a" {
		t.Fatalf("trip %+v", b.trip)
	}
	if late := b.trip.late(b.road.along, b.seen); math.Abs(late-120) > 15 {
		t.Errorf("late %.0f s, want 120", late)
	}
	if len(left) < 3 {
		t.Fatalf("passes %v", left)
	}
	for i, v := range lates {
		if math.Abs(v-120) > 15 {
			t.Errorf("stop %d passed %.0f s late, want 120", left[i], v)
		}
	}
	// A second bus does not get the trip the first one runs.
	if o := drive(l, p, "2", testDay+200, testDay+200, testDay+200+3*testRoadSecs, nil); o.trip != nil && o.trip.dayTrip.id == "a" {
		t.Error("two buses on one trip")
	}
}

// A bus out of sight at the end of its trip and seen again near the start is on
// its next one: it is not 20 minutes late on the old.
func TestAnotherLapIsAnotherTrip(t *testing.T) {
	p := testRoad()
	l := &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0)}}
	b := drive(l, p, "1", testDay, testDay, testDay+6*testRoadSecs, nil)
	if b.trip == nil {
		t.Fatal("no trip")
	}
	again := testDay + 1200
	if b = drive(l, p, "1", again, again+testRoadSecs, again+testRoadSecs+20, nil); b.trip != nil {
		t.Errorf("still on its first trip, %.0f s late", b.trip.late(b.road.along, b.seen))
	}
	// One that only comes out of a tunnel goes on with it.
	l = &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0)}}
	drive(l, p, "1", testDay, testDay, testDay+3*testRoadSecs, nil)
	if b = drive(l, p, "1", testDay+60, testDay+6*testRoadSecs, testDay+6*testRoadSecs+40, nil); b.trip == nil {
		t.Error("lost its trip in the tunnel")
	}
}

// A line that comes back along the same street: the bus is not later and later on
// the trip it came with.
func TestBackAlongTheStreetIsNotTheSameTrip(t *testing.T) {
	p := testRoad()
	l := &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0)}}
	turn := testDay + 6*testRoadSecs
	if b := drive(l, p, "1", testDay, testDay, turn, nil); b.trip == nil {
		t.Fatal("no trip")
	}
	for now := turn + 20; now <= turn+2*testRoadSecs; now += 20 {
		f := testFix(p, "1", testDay, 2*turn-now)
		f.at = now
		if b := l.follow(f, nil); b.trip != nil && now > turn+testRoadSecs {
			t.Fatalf("still on it %d s after it turned round, %.0f s late", now-turn, b.trip.late(b.road.along, b.seen))
		}
	}
}

func TestNoTripWhenTwoFit(t *testing.T) {
	p := testRoad()
	// Every 8 minutes, and a bus halfway between.
	l := &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0), testGpsTrip(p, "b", testDay, 480)}}
	if b := drive(l, p, "1", testDay+330, testDay+330, testDay+330+5*testRoadSecs, nil); b.trip != nil {
		t.Errorf("on trip %s", b.trip.dayTrip.id)
	}
	// One standing at the start of the line runs nothing yet.
	l = &gpsLine{active: []*gpsTrip{testGpsTrip(p, "a", testDay, 0)}}
	if b := drive(l, p, "2", testDay+9999, testDay, testDay+300, nil); b.trip != nil {
		t.Error("a bus that has not left is on a trip")
	}
}

func TestOperatorSaysWhichTrip(t *testing.T) {
	p := testRoad()
	trips := []*gpsTrip{testGpsTrip(p, "a", testDay, 6*3600), testGpsTrip(p, "b", testDay, 6*3600+480)}
	left := testDay + 6*3600 + 480 + 300 // by itself, nobody could tell
	l := &gpsLine{active: trips}
	b := drive(l, p, "1", left, left, left+4*testRoadSecs, func(f *busFix) { f.start = sagalesTripStart("05550010600") })
	if b.trip == nil || b.trip.dayTrip.id != "a" {
		t.Fatalf("trip %+v, want the one of 06:00", b.trip)
	}
	// It goes on with another: the bus leaves the first.
	if b = drive(l, p, "1", left, left+4*testRoadSecs+20, left+5*testRoadSecs, func(f *busFix) { f.start = 6*3600 + 8*60 + 7*60 }); b.trip != nil {
		t.Errorf("still on %s", b.trip.dayTrip.id)
	}
	l = &gpsLine{active: trips}
	for now := left; now <= left+4*testRoadSecs; now += 20 {
		b = l.follow(testFix(p, "1", left, now), map[string]bool{"a": true, "z": true})
	}
	if b.trip == nil || b.trip.dayTrip.id != "a" {
		t.Errorf("trip %+v, want the one AMB names", b.trip)
	}
}

func TestSagalesTripStart(t *testing.T) {
	for id, want := range map[string]int32{"05550010620": 6*3600 + 20*60, "02180020700": 7 * 3600, "05550012510": 25*3600 + 600,
		"": 0, "TRIP": 0, "05550010699": 0, "0555001x620": 0, "0555001062": 0} {
		if got := sagalesTripStart(id); got != want {
			t.Errorf("%q: %d, want %d", id, got, want)
		}
	}
	b := &gpsBus{start: 10 * 60}
	if !b.startsAs(&gpsTrip{dayTrip: dayTrip{start: 24*3600 + 600}}) {
		t.Error("00:10 and 24:10 are the same start")
	}
	if b.startsAs(&gpsTrip{dayTrip: dayTrip{start: 20 * 60}}) {
		t.Error("ten minutes apart are not")
	}
}

// The time ahead is what the buses usually need, corrected by how the roads go.
func TestGpsClockArrival(t *testing.T) {
	p := testRoad()
	trip := testGpsTrip(p, "a", testDay, 0)
	usual := usualRunOf(p, nil, time.Unix(testDay, 0)) // nothing learned: the timetable's time
	g := &gpsClock{trip: trip, usual: usual, along: 2*testRoadGap + testRoadGap/2, at: testDay + 400, pace: 1}
	at, ok := g.arrival(4)
	if want := testDay + 400 + testRoadSecs*3/2; !ok || math.Abs(float64(at-want)) > 2 {
		t.Errorf("arrival %d, %v, want %d", at-testDay, ok, want-testDay)
	}
	if _, ok := g.arrival(1); ok {
		t.Error("a stop behind the bus has a time")
	}
	g.pace = 1.5
	if slow, _ := g.arrival(8); slow <= testDay+400+int64(5.5*testRoadSecs) {
		t.Error("slow roads change nothing")
	}
	if aim, ok := g.arrivalAimed("S4", testDay+4*testRoadSecs); !ok || aim < at {
		t.Errorf("by the timetable's time: %d, %v", aim, ok)
	}
	if _, ok := g.arrivalAimed("S4", testDay+7200); ok {
		t.Error("no stop is timetabled then")
	}
	if g.current(time.Unix(g.at, 0).Add(gpsClockMaxAge+time.Second)) != nil {
		t.Error("an old reading is still used")
	}
}

func TestRoadPace(t *testing.T) {
	var r roadPace
	now := float64(testDay)
	if v := r.of("x", now); v != 1 {
		t.Errorf("%v with nothing seen", v)
	}
	for i := 0; i < 200; i++ {
		r.note("x", now, 120, 100)
		r.note("x", now, 5000, 100) // a pause
	}
	if v := r.of("x", now); v < 1.12 || v > 1.2 {
		t.Errorf("pace %v after 200 sections a fifth slower", v)
	}
	if v := r.of("y", now); v < 1.05 || v > r.of("x", now) {
		t.Errorf("another operator %v: only part of it", v)
	}
	if v := r.of("x", now+4*3600); v > 1.03 {
		t.Errorf("pace %v four hours later", v)
	}
	if atPace(-5, 2) != -5 || atPace(0, 2) != 0 || atPace(20, 1.2) > 22 || atPace(1800, 1.2) < 2100 {
		t.Error("near stops change little and far ones more")
	}
}

func TestDelaysThatCannotBeKnown(t *testing.T) {
	m := newDelayMatching("")
	now := time.Unix(testDay, 0)
	for i := int64(0); i < 200; i++ {
		m.knowable("a", "EVEN", (i*61)%1200-600, 1200, 1200, now) // anywhere between two times
		m.knowable("a", "KEPT", (i*61)%300-60, 1200, 1200, now)   // from a minute early to four late
	}
	if m.knowable("a", "EVEN", 0, 1200, 1200, now) || !m.knowable("a", "KEPT", 0, 1200, 1200, now) {
		t.Error("the line whose buses pass at any time is the one that cannot be told")
	}
	if u := m.unknown("a"); len(u) != 1 || u[0] != "EVEN" {
		t.Errorf("unknown %v", u)
	}
	if m.unknown("b") != nil {
		t.Error("another operator has some")
	}
	// It is remembered over a restart; a damaged file starts it afresh.
	path := filepath.Join(t.TempDir(), "m.json")
	saved, err := json.Marshal(m.lines)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]int{string(saved): 1, string(saved[:len(saved)/2]): 0, "null": 0} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		again := newDelayMatching(path)
		if u := again.unknown("a"); len(u) != want {
			t.Errorf("read back: %v, want %d lines", u, want)
		}
		again.path = "" // nothing is written behind the test
		again.knowable("a", "NEW", 0, 1200, 1200, now)
	}
	// Buses that keep to their times for some weeks bring it back.
	for d := 1; d <= 28; d++ {
		for i := int64(0); i < 20; i++ {
			m.knowable("a", "EVEN", i*10, 1200, 1200, now.AddDate(0, 0, d))
		}
	}
	if u := m.unknown("a"); len(u) != 0 {
		t.Errorf("still unknown: %v", u)
	}
}

// On a line of every hour a bus 17 minutes late is late, not another bus.
func TestLateOnAnHourlyLine(t *testing.T) {
	const agency = "test_hourly_delay"
	resetLiveDelaysForAgency(t, agency)
	registerSyntheticBusTimetable(t, agency, []syntheticGTFSTrip{
		{RouteCode: "L1", StopID: "S1", DepartHHMM: "10:00:00"},
		{RouteCode: "L1", StopID: "S1", DepartHHMM: "11:00:00"},
		{RouteCode: "L1", StopID: "S1", DepartHHMM: "12:00:00"},
	})
	now := time.Date(2026, 12, 16, 10, 40, 0, 0, madrid)
	recordScheduleLiveDelay(t.Context(), agency, "L1", "S1", "Centre", 0, time.Date(2026, 12, 16, 11, 17, 0, 0, madrid), now)
	if got := snapshotLiveDelaySamples(agency); len(got) != 1 || got[0].DelayMins != 17 {
		t.Errorf("samples %+v, want one of 17 minutes", got)
	}
}
