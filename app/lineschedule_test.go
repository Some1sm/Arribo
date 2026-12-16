package main

import (
	"testing"
	"time"
)

func TestFormatScheduleDayObj(t *testing.T) {
	// Duplicate minute, unsorted, plus post-midnight 24:15 -> 00:15 kept at end.
	o := formatScheduleDayObj([]int{6*3600 + 30*60, 6*3600 + 15*60, 6*3600 + 15*60 + 20, 24*3600 + 15*60})
	if o.Num("count") != 3 {
		t.Fatalf("count = %v, want 3", o.Num("count"))
	}
	if o.Str("first") != "06:15" || o.Str("last") != "00:15" {
		t.Fatalf("first=%q last=%q, want 06:15 .. 00:15", o.Str("first"), o.Str("last"))
	}
	empty := formatScheduleDayObj(nil)
	if empty.Num("count") != 0 || empty.Get("first") != nil {
		t.Fatalf("unexpected empty schedule obj: %v", empty)
	}
}

func TestTodayScheduleDayTypeAndNextWeekday(t *testing.T) {
	wed := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid) // Wednesday
	if got := todayScheduleDayType(wed); got != "weekday" {
		t.Fatalf("got %q, want weekday", got)
	}
	sat := nextWeekdayDate(wed, time.Saturday)
	if sat.Weekday() != time.Saturday || sat.Day() != 28 {
		t.Fatalf("next Saturday = %v", sat)
	}
	sun := nextWeekdayDate(wed, time.Sunday)
	if sun.Weekday() != time.Sunday || sun.Day() != 29 {
		t.Fatalf("next Sunday = %v", sun)
	}
}

func TestGencatBusSpatialDedup(t *testing.T) {
	idx := map[string][][2]float64{}
	// Moventis C-10 in Mataró-Barcelona
	movC10 := &rtLineProfile{
		Code:       "C-10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.53, Lon: 2.44}}}},
	}
	recordDedicatedBus(idx, movAgencyID, "C-10", movC10)
	// Girona L1 in Girona
	girL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.98, Lon: 2.82}}}},
	}
	recordDedicatedBus(idx, gironaAgencyID, "L1", girL1)

	// gencat_bus C10 near Mataró -> duplicate!
	gcC10 := &rtLineProfile{
		Code:       "C10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.52, Lon: 2.42}}}},
	}
	if !isGencatBusDuplicate("C10", gcC10, idx) {
		t.Fatal("expected gencat_bus:C10 near Mataró to be deduplicated against moventis:C-10")
	}

	// gencat_bus L1 in El Vendrell (135 km from Girona) -> NOT a duplicate!
	gcVendrellL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.22, Lon: 1.53}}}},
	}
	if isGencatBusDuplicate("L1", gcVendrellL1, idx) {
		t.Fatal("expected gencat_bus:L1 in El Vendrell NOT to be shadowed by girona:L1")
	}
}

func TestBuildMoventisGencatScheduleAliasedLines(t *testing.T) {
	g := loadTestGencat(t)
	prevLoaded := gcLoaded
	gcOnce.Do(func() {})
	gcLoaded = g
	t.Cleanup(func() {
		gcLoaded = prevLoaded
	})

	info := operatorInfo{ID: movAgencyID, Name: "Moventis"}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, madrid) // Wednesday
	for _, code := range []string{"805", "807", "C-15", "C-17", "C-19", "C-10"} {
		sched := buildMoventisGencatSchedule(info, code, "", now)
		if sched == nil {
			t.Fatalf("buildMoventisGencatSchedule(%q) returned nil", code)
		}
		if got := sched.Str("source"); got != "gencat_casas" {
			t.Errorf("buildMoventisGencatSchedule(%q) source = %q, want gencat_casas", code, got)
		}
		if got := sched.Str("lineId"); got != "moventis:"+code {
			t.Errorf("buildMoventisGencatSchedule(%q) lineId = %q, want moventis:%s", code, got, code)
		}
		dirs, ok := sched.Get("directions").([]any)
		if !ok || len(dirs) == 0 {
			t.Errorf("buildMoventisGencatSchedule(%q) has no directions", code)
		}
	}
}

func TestFindGencatBusScheduleMatchAliases(t *testing.T) {
	prev, hadPrev := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(gencatBusAgencyID, prev)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	mkProf := func(code string, lat, lon float64) *rtLineProfile {
		return &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{Stops: []rtLineStop{{ID: "S1", Lat: lat, Lon: lon}}}},
		}
	}
	gbOp := &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "845"},
			{Code: "847"},
			{Code: "848"},
			{Code: "803 804 805"},
			{Code: "807 C9"},
		},
		Profiles: map[string]*rtLineProfile{
			"845":         mkProf("845", 41.49, 2.32),
			"847":         mkProf("847", 41.49, 2.32),
			"848":         mkProf("848", 41.48, 2.31),
			"803 804 805": mkProf("803 804 805", 41.50, 2.36),
			"807 C9":      mkProf("807 C9", 41.54, 2.40),
		},
	}
	rtCatalog.Store(gencatBusAgencyID, gbOp)

	cases := []struct {
		movCode  string
		wantCode string
		lat, lon float64
	}{
		{"C-15", "845", 41.49, 2.32},
		{"C-17", "847", 41.49, 2.32},
		{"C-19", "848", 41.48, 2.31},
		{"805", "803 804 805", 41.50, 2.36},
		{"807", "807 C9", 41.54, 2.40},
	}
	for _, tc := range cases {
		srcProf := mkProf(tc.movCode, tc.lat, tc.lon)
		gotCode, gotProf, ok := findGencatBusScheduleMatch(tc.movCode, srcProf)
		if !ok || gotCode != tc.wantCode || gotProf == nil {
			t.Errorf("findGencatBusScheduleMatch(%q) = (%q, %v, %v), want (%q, non-nil, true)", tc.movCode, gotCode, gotProf != nil, ok, tc.wantCode)
		}
	}
}
