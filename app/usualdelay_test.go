package main

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func usualTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", s, madrid)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestUsualSlot(t *testing.T) {
	for _, c := range []struct {
		at            string
		day           int32
		dayType, hour uint8
	}{
		{"2026-12-22 08:30", 20261222, 0, 8},
		{"2026-12-19 08:30", 20261219, 1, 8},
		{"2026-12-20 08:30", 20261220, 2, 8},
		{"2026-12-25 08:30", 20261225, 2, 8}, // holiday
		{"2026-12-20 00:40", 20261219, 1, 0}, // Saturday's last buses
		{"2026-03-29 04:10", 20260329, 2, 4}, // the clocks went forward
		{"2026-10-25 03:59", 20261024, 1, 3}, // and back
		{"2026-12-21 03:59", 20261220, 2, 3},
	} {
		day, dayType, hour := usualSlot(usualTime(t, c.at))
		if day != c.day || dayType != c.dayType || hour != c.hour {
			t.Errorf("%s: %d %d %d, want %d %d %d", c.at, day, dayType, hour, c.day, c.dayType, c.hour)
		}
	}
}

func freshUsualDelays(t *testing.T) *usualDelayStore {
	t.Helper()
	old := usualDelays
	usualDelays = &usualDelayStore{lines: map[usualKey]*usualDays{}}
	t.Cleanup(func() { usualDelays = old })
	return usualDelays
}

// weekdays calls fn at 08:mm of n working days in a row, the last of them
// Friday 18 December 2026.
func weekdays(t *testing.T, n int, fn func(i int, at time.Time)) {
	at := usualTime(t, "2026-12-18 08:10")
	for i := n - 1; i >= 0; {
		if wd := at.Weekday(); wd != time.Saturday && wd != time.Sunday && !isHoliday(at.UnixMilli()) {
			fn(i, at)
			i--
		}
		at = at.AddDate(0, 0, -1)
	}
}

func TestUsualDelayPerLine(t *testing.T) {
	s := freshUsualDelays(t)
	tuesday := usualTime(t, "2026-12-22 08:40")
	var days []time.Time
	weekdays(t, 6, func(_ int, at time.Time) { days = append([]time.Time{at}, days...) })
	for i, at := range days {
		if i == 5 {
			if _, ok := s.of("amb", "M30", "", "", tuesday); ok {
				t.Error("four whole days are too few to say usually")
			}
		}
		mins := 6.0
		if i == 1 {
			mins = 60 // one very bad day
		}
		s.note("amb", "m30", mins-1, at)
		s.note("amb", "M30", mins+1, at.Add(10*time.Minute))
		s.note("amb", "B20", 1, at)
	}
	if m, ok := s.of("amb", "M30", "any stop", "1", tuesday); !ok || m != 6 {
		t.Errorf("M30: %d %v, want 6", m, ok)
	}
	for name, ok := range map[string]bool{
		"another hour": func() bool { _, ok := s.of("amb", "M30", "", "", tuesday.Add(time.Hour)); return ok }(),
		"Saturday":     func() bool { _, ok := s.of("amb", "M30", "", "", usualTime(t, "2026-12-19 08:40")); return ok }(),
		"one minute":   func() bool { _, ok := s.of("amb", "B20", "", "", tuesday); return ok }(),
		"another line": func() bool { _, ok := s.of("sagales", "M30", "", "", tuesday); return ok }(),
	} {
		if ok {
			t.Errorf("%s: nothing should be said", name)
		}
	}
	s.note("amb", "M30", math.NaN(), tuesday)
	s.note("amb", "M30", 500, tuesday)
	if len(s.lines) != 2 {
		t.Errorf("%d lines and hours, want 2", len(s.lines))
	}
}

func TestUsualDelayFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usual_delays.json")
	s := &usualDelayStore{}
	s.load(path)
	now := time.Now()
	for d := 40; d >= 0; d-- {
		s.note("tram", "T4", 5, now.AddDate(0, 0, -7*d%35))
		s.note("tram", "T5", float64(d), now.AddDate(0, 0, -d))
	}
	s.note("tram", "OLD", 5, now.AddDate(0, 0, -usualForgetDays-1))
	s.save()
	again := &usualDelayStore{}
	again.load(path)
	if len(again.lines) != len(s.lines) || len(again.lines) == 0 {
		t.Fatalf("%d lines and hours read, %d kept", len(again.lines), len(s.lines))
	}
	for k, u := range s.lines {
		if k.line == "OLD" {
			t.Error("a line not seen for months should go")
		}
		got := again.lines[k]
		if got == nil || got.day != u.day || got.n != u.n || got.sum != u.sum || len(got.days) != len(u.days) || len(got.days) > usualKeepDays {
			t.Errorf("%+v: %+v, want %+v", k, got, u)
		}
	}
}

func TestUsualDelayPerStop(t *testing.T) {
	loadTestSchedules(t)
	s := freshUsualDelays(t)
	h := newIsolatedTestHistoryDB(t)
	visit := func(agency, line, stop, dir string, realtime bool, mins float64, at time.Time) {
		ts := float64(at.UnixMilli())
		h.recordStopVisit(O("vehicleId", agency+line+dir+numToString(ts), "lineCode", line, "stopName", stop, "direction", dir, "firstTs", ts, "lastTs", ts,
			"delayMins", mins, "sampleCount", 1.0, "isRealTime", realtime, "agencyId", agency, "mode", "bus"))
	}
	weekdays(t, 6, func(i int, at time.Time) {
		visit("mataro", "L1", "Hospital de Mataró", "1", true, 7, at)
		visit("mataro", "L1", "Hospital de Mataró", "0", true, 1, at)
		visit("mataro", "L2", "Hospital de Mataró", "0", false, 9, at) // timetable only
		visit("renfe_rodalies", "R1", "Mataró", "", true, float64(10+i), at)
		if i < 4 {
			visit("fgc", "S1", "Gràcia", "", true, 9, at)
		}
	})
	table := newUsualTable()
	r, err := h.acquireReaderCtx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, agency := range []string{"mataro", "renfe_rodalies", "fgc"} {
		if err := r.usualDelayTable(agency, 0, table); err != nil {
			t.Fatal(err)
		}
	}
	r.close()
	if len(table.mins) != 2 {
		t.Errorf("table: %v %v", table.places, table.mins)
	}
	s.perStop.Store(table)

	now := usualTime(t, "2026-12-22 07:50")
	board := O("stop", O("name", "Hospital de Mataró"), "departures", []any{
		O("lineId", "1", "directionId", "1", "minutesAway", 20.0),
		O("lineId", "1", "directionId", "11", "minutesAway", 20.0),
		O("lineId", "1", "directionId", "0", "minutesAway", 20.0),
		O("lineId", "2", "directionId", "0", "minutesAway", 20.0),
		O("lineId", "1", "directionId", "1", "minutesAway", 90.0),
		O("lineId", "1", "directionId", "1", "minutesAway", nil),
	})
	addUsualDelays(board, "mataro", "", now)
	for i, d := range board.Arr("departures") {
		if got := d.(*Obj).Get("usualDelayMins"); (i < 2) != (got == 7.0) {
			t.Errorf("departure %d: %v", i, got)
		}
	}
	train := O("stop", O("name", "Mataró"), "departures", []any{O("minutesAway", 15.0)})
	addUsualDelays(train, "renfe_rodalies", "R1", now)
	if got := train.Arr("departures")[0].(*Obj).Get("usualDelayMins"); got != 12.0 {
		t.Errorf("R1: %v, want 12", got)
	}
	addUsualDelays(nil, "mataro", "", now)
	withUsualDelaysEach(O("1", O("error", "x", "departures", []any{})), "")
}

// A place's four texts are kept once, not once for each of its hours.
func TestUsualTableSharesPlaces(t *testing.T) {
	table := newUsualTable()
	here := usualPlace{"fgc", "S1", "gràcia", ""}
	there := usualPlace{"fgc", "S1", "provença", ""}
	for hour := uint8(0); hour < 24; hour++ {
		table.set(here, 0, hour, int8(hour))
		table.set(there, 1, hour, 5)
	}
	if len(table.places) != 2 || len(table.mins) != 48 {
		t.Fatalf("%d places, %d hours", len(table.places), len(table.mins))
	}
	if m, ok := table.of(here, 0, 7); !ok || m != 7 {
		t.Errorf("here at 7: %d %v", m, ok)
	}
	if _, ok := table.of(here, 1, 7); ok {
		t.Error("another kind of day")
	}
	if _, ok := table.of(usualPlace{"fgc", "S2", "gràcia", ""}, 0, 7); ok {
		t.Error("another line")
	}
}
