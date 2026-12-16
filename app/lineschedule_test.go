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
		Code: "C-10",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.5381, Lon: 2.4447},
			{Lat: 41.4820, Lon: 2.3180},
			{Lat: 41.3902, Lon: 2.1801},
		}}},
	}
	recordDedicatedBus(idx, movAgencyID, "C-10", movC10)
	// Girona L1 in Girona
	girL1 := &rtLineProfile{
		Code:       "L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.98, Lon: 2.82}, {Lat: 41.97, Lon: 2.81}}}},
	}
	recordDedicatedBus(idx, gironaAgencyID, "L1", girL1)
	// Reus Transport L11 and L33 in Reus (~6 km from Vila-seca)
	reusL11 := &rtLineProfile{
		Code: "L11",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1557, Lon: 1.1069},
			{Lat: 41.1490, Lon: 1.1120},
		}}},
	}
	reusL33 := &rtLineProfile{
		Code: "L33",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1560, Lon: 1.1080},
			{Lat: 41.1470, Lon: 1.1150},
		}}},
	}
	recordDedicatedBus(idx, reusAgencyID, "L11", reusL11)
	recordDedicatedBus(idx, reusAgencyID, "L33", reusL33)
	// Calafell atm_urban CAL-L1 and CAL-L2 (~4.5 km from El Vendrell)
	calL1 := &rtLineProfile{
		Code: "CAL-L1",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1900, Lon: 1.5680},
			{Lat: 41.1960, Lon: 1.5750},
		}}},
	}
	calL2 := &rtLineProfile{
		Code: "CAL-L2",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1910, Lon: 1.5690},
			{Lat: 41.1980, Lon: 1.5760},
		}}},
	}
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L1", calL1)
	recordDedicatedBus(idx, atmUrbanAgencyID, "CAL-L2", calL2)

	// gencat_bus C10 overlapping moventis:C-10 in Mataró-Barcelona -> duplicate!
	gcC10 := &rtLineProfile{
		Code: "0010",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.5385, Lon: 2.4450},
			{Lat: 41.4830, Lon: 2.3190},
			{Lat: 41.3910, Lon: 2.1810},
		}}},
	}
	if !isGencatBusDuplicate("C10", gcC10, idx) {
		t.Fatal("expected gencat_bus C10 overlapping Mataró-Barcelona to be deduplicated against moventis:C-10")
	}

	// gencat_bus L11 and L33 in Vila-seca (~6 km from Reus) -> NOT duplicates!
	vilaSecaL11 := &rtLineProfile{
		Code: "0711",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1108, Lon: 1.1456},
			{Lat: 41.1060, Lon: 1.1520},
		}}},
	}
	vilaSecaL33 := &rtLineProfile{
		Code: "0733",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.1112, Lon: 1.1460},
			{Lat: 41.1050, Lon: 1.1510},
		}}},
	}
	if isGencatBusDuplicate("L11", vilaSecaL11, idx) {
		t.Fatal("expected Vila-seca L11 NOT to be shadowed by Reus Transport L11")
	}
	if isGencatBusDuplicate("L33", vilaSecaL33, idx) {
		t.Fatal("expected Vila-seca L33 NOT to be shadowed by Reus Transport L33")
	}

	// gencat_bus L1 and L2 in El Vendrell -> NOT shadowed by Girona L1 or Calafell CAL-L1/CAL-L2!
	gcVendrellL1 := &rtLineProfile{
		Code: "0801",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.2200, Lon: 1.5350},
			{Lat: 41.2160, Lon: 1.5400},
		}}},
	}
	gcVendrellL2 := &rtLineProfile{
		Code: "0802",
		Directions: []rtLineDirection{{Stops: []rtLineStop{
			{Lat: 41.2210, Lon: 1.5340},
			{Lat: 41.2170, Lon: 1.5410},
		}}},
	}
	if isGencatBusDuplicate("L1", gcVendrellL1, idx) {
		t.Fatal("expected El Vendrell L1 NOT to be shadowed by Girona L1 or Calafell CAL-L1")
	}
	if isGencatBusDuplicate("L2", gcVendrellL2, idx) {
		t.Fatal("expected El Vendrell L2 NOT to be shadowed by Calafell CAL-L2")
	}
}

func TestFindGencatBusScheduleMatchSpatialDisambiguation(t *testing.T) {
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		Lines: []rtRoute{
			{Code: "0101", DisplayCode: "e1", Name: "Sabadell - Barcelona"},
			{Code: "0102", DisplayCode: "e1", Name: "Tarragona - El Vendrell"},
		},
		Profiles: map[string]*rtLineProfile{
			"0101": {Code: "0101", Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.546, Lon: 2.108}, {Lat: 41.422, Lon: 2.187}}}}},
			"0102": {Code: "0102", Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.119, Lon: 1.245}, {Lat: 41.220, Lon: 1.535}}}}},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(gencatBusAgencyID) })

	srcSab := &rtLineProfile{Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.540, Lon: 2.110}, {Lat: 41.425, Lon: 2.185}}}}}
	gotCode, gotProf, ok := findGencatBusScheduleMatch("e1", srcSab)
	if !ok || gotCode != "0101" || gotProf == nil {
		t.Fatalf("findGencatBusScheduleMatch(e1, Sabadell) = (%q, %v, %v), want (0101, non-nil, true)", gotCode, gotProf, ok)
	}

	srcTar := &rtLineProfile{Directions: []rtLineDirection{{Stops: []rtLineStop{{Lat: 41.120, Lon: 1.250}, {Lat: 41.218, Lon: 1.530}}}}}
	gotCode, gotProf, ok = findGencatBusScheduleMatch("e1", srcTar)
	if !ok || gotCode != "0102" || gotProf == nil {
		t.Fatalf("findGencatBusScheduleMatch(e1, Tarragona) = (%q, %v, %v), want (0102, non-nil, true)", gotCode, gotProf, ok)
	}
}
