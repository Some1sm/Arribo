package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func limitOf(kmh, known float64) *speedLimit {
	return &speedLimit{average: kmh, low: kmh, high: kmh, knownOnRoad: known}
}

func neededKmh(s timedSection) float64 { return s.metres / s.shared * 3.6 }

func TestATimetablesMinutesAreSharedOutByTheLimits(t *testing.T) {
	// Four stops in a town and a motorway. By the timetable: 96 km/h between
	// two of the stops, no time at all for one, and 56 km/h on the motorway.
	town, road := limitOf(50, 100), limitOf(100, 100)
	s := []timedSection{
		{metres: 400, sec: 60, limit: town}, {metres: 1600, sec: 60, limit: town}, {metres: 300, sec: 0, limit: town},
		{metres: 500, sec: 120, limit: town}, {metres: 14000, sec: 900, limit: road},
	}
	before := 0.0
	for _, x := range s {
		before += x.sec
	}
	spreadSchedule(s, busPace)
	after := 0.0
	for i, x := range s {
		after += x.shared
		if kmh := neededKmh(x); x.overLimit || kmh > x.limit.average || kmh < 5 {
			t.Errorf("section %d needs %.0f km/h where %v are allowed (tight %v)", i, kmh, x.limit.average, x.overLimit)
		}
	}
	if math.Abs(before-after) > 0.001 {
		t.Errorf("the line's time went from %v to %v", before, after)
	}
}

func TestATimetableThatCannotBeKeptSaysSo(t *testing.T) {
	road := limitOf(90, 100)
	s := []timedSection{{metres: 15000, sec: 360, limit: road}, {metres: 15000, sec: 360, limit: road}} // 150 km/h
	spreadSchedule(s, busPace)
	if !s[0].overLimit || !s[1].overLimit || math.Abs(neededKmh(s[0])-150) > 1 {
		t.Errorf("%+v", s)
	}
	// Not where the limit is only our guess.
	s = []timedSection{{metres: 15000, sec: 360, limit: limitOf(90, 10)}}
	if spreadSchedule(s, busPace); s[0].overLimit {
		t.Error("a guessed limit makes no timetable impossible")
	}
	// Nor is one short section with nothing beside it a demand.
	s = []timedSection{{sec: -1}, {metres: 1300, sec: 0, limit: road}, {sec: -1}}
	if spreadSchedule(s, busPace); s[1].overLimit || s[1].shared >= 0 {
		t.Errorf("a section the timetable gives no minute: %+v", s[1])
	}
}

func TestAMeasuredJumpIsSharedWithItsNeighbours(t *testing.T) {
	street := limitOf(30, 100)
	s := []timedSection{{metres: 300, sec: 95, limit: street}, {metres: 300, sec: 10, limit: street}, {metres: 300, sec: 45, limit: street}} // 108 km/h
	spreadReal(s, busPace)
	if v := neededKmh(s[1]); v > 36 || s[0].shared+s[1].shared+s[2].shared != 150 || s[2].shared != 45 {
		t.Errorf("%+v", s)
	}
	s = []timedSection{{metres: 900, sec: 100, limit: street}, {metres: 900, sec: 200, limit: street}} // 32 km/h in a street of 30
	if spreadReal(s, busPace); s[0].shared != 100 {
		t.Errorf("a bus a little over the limit: %+v", s[0])
	}
}

func TestExactTimetablesKeepTheirTimes(t *testing.T) {
	town := limitOf(50, 100)
	s := []timedSection{{metres: 400, sec: 71, limit: town}, {metres: 600, sec: 83, limit: town}, {metres: 500, sec: 95}}
	spreadSchedule(s, busPace)
	for i, want := range []float64{71, 83, 95} {
		if math.Abs(s[i].shared-want) > 0.001 {
			t.Errorf("section %d: %v s, want %v", i, s[i].shared, want)
		}
	}
}

func TestSpeedLimitLookup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "limits.csv")
	if err := os.WriteFile(path, []byte("# header, with, commas\n4150000,200000,4151000,200000,1112,50,30,50,80\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	idx, err := readSpeedLimits(path)
	if err != nil {
		t.Fatal(err)
	}
	a, b := LatLon{41.5002, 2.0}, LatLon{41.51, 2.0}
	if l := idx.between(a, b, 1100); l == nil || l.average != 50 || l.low != 30 || l.knownOnRoad != 80 {
		t.Errorf("a stop moved 20 m: %+v", l)
	}
	if idx.between(b, a, 1100) != nil || idx.between(a, b, 3000) != nil || idx.between(LatLon{41.501, 2}, b, 1000) != nil {
		t.Error("the way back, a long way round and another stop have no limit here")
	}
}

func TestTheSpeedLimitFile(t *testing.T) {
	idx, err := readSpeedLimits(filepath.Join("..", "src", "data", "speed_limits.csv"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ls := range idx {
		for _, l := range ls {
			n++
			if l.low > l.high || l.average < 5 || l.high > 350 || l.knownOnRoad < 0 || l.knownOnRoad > 100 {
				t.Errorf("%+v", l)
			}
		}
	}
	if n < 10000 {
		t.Errorf("only %d sections", n)
	}
}

// Mataró's stops name their coordinates otherwise than the other operators'.
func TestEveryMataroSectionHasALimit(t *testing.T) {
	idx, err := readSpeedLimits(filepath.Join("..", "src", "data", "speed_limits.csv"))
	if err != nil {
		t.Fatal(err)
	}
	prev := speedLimits
	speedLimits = func() limitIndex { return idx }
	t.Cleanup(func() { speedLimits = prev })
	tracker := realMataroTracker(t)
	sections, without := 0, 0
	for _, line := range []string{"L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8"} {
		lines, metres := mataroSpeedLines(tracker, line)
		for _, l := range lines {
			for i := 1; i < len(l.stops); i++ {
				sections++
				if l.limit(i, metres[speedKey{AgencyID: "mataro", Line: line, Dir: l.dir, From: l.stops[i-1], To: l.stops[i]}]) == nil {
					without++
				}
			}
		}
	}
	if sections < 200 || without > sections/20 {
		t.Errorf("%d of %d sections have no limit", without, sections)
	}
}
