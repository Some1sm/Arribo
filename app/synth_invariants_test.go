package main

import (
	"testing"
)

func departureTimesOf(list []*Obj) []string {
	out := make([]string, 0, len(list))
	for _, d := range list {
		out = append(out, d.Str("departureTime"))
	}
	return out
}

func containsTime(list []*Obj, hhmm string) bool {
	for _, d := range list {
		if d.Str("departureTime") == hhmm {
			return true
		}
	}
	return false
}

func TestCompileStopDeparturesExplicitAimedIsoDoesNotAbsorbNeighbor(t *testing.T) {
	// Reference time: 2026-03-18 11:00:00 Madrid (CET).
	refMs := localTimeToUtcDate(2026, 2, 18, 11, 0, 0)
	aimed1113 := isoString(localTimeToUtcDate(2026, 2, 18, 11, 13, 0))
	expected1104 := isoString(localTimeToUtcDate(2026, 2, 18, 11, 4, 0))

	// A live bus running 9 min early on the 11:13 trip arrives at 11:04.
	// With duplicateWindowMinutes=8, raw proximity to observed 11:04 (1 min away)
	// would have absorbed the neighboring 11:03 departure. Because aimedIso (11:13)
	// is explicit (10 min from 11:03), ONLY 11:13 is hidden and 11:03 remains.
	res := compileStopDepartures(O(
		"dateObj", JSDate{Ms: float64(refMs)},
		"lineId", "1",
		"lineCode", "L1",
		"duplicateWindowMinutes", 8.0,
		"baseDeparturesToday", []any{"11:03", "11:13", "11:25"},
		"liveDepartures", []any{
			O(
				"vehicleId", "2675",
				"departureTime", "11:04",
				"departureDate", expected1104,
				"aimedIso", aimed1113,
				"minutesAway", 4.0,
				"isRealTime", true,
				"isEstimated", false,
			),
		},
	))

	if !containsTime(res, "11:03") {
		t.Fatalf("neighbor departure 11:03 was wrongly absorbed; got %v", departureTimesOf(res))
	}
	if !containsTime(res, "11:04") {
		t.Fatalf("live departure 11:04 missing; got %v", departureTimesOf(res))
	}
	if containsTime(res, "11:13") {
		t.Fatalf("matched scheduled trip 11:13 should be hidden by its live bus; got %v", departureTimesOf(res))
	}
	if !containsTime(res, "11:25") {
		t.Fatalf("later scheduled departure 11:25 missing; got %v", departureTimesOf(res))
	}
}

func TestCompileStopDeparturesExplicitScheduledTimeDoesNotAbsorbNeighbor(t *testing.T) {
	refMs := localTimeToUtcDate(2026, 2, 18, 11, 0, 0)

	// Same scenario using explicit scheduledTime (11:13) instead of aimedIso.
	res := compileStopDepartures(O(
		"dateObj", JSDate{Ms: float64(refMs)},
		"lineId", "1",
		"lineCode", "L1",
		"duplicateWindowMinutes", 8.0,
		"baseDeparturesToday", []any{"11:03", "11:13", "11:25"},
		"liveDepartures", []any{
			O(
				"vehicleId", "2676",
				"departureTime", "11:04",
				"scheduledTime", "11:13",
				"minutesAway", 4.0,
				"isRealTime", true,
				"isEstimated", false,
			),
		},
	))

	if !containsTime(res, "11:03") {
		t.Fatalf("neighbor departure 11:03 was wrongly absorbed with explicit scheduledTime; got %v", departureTimesOf(res))
	}
	if containsTime(res, "11:13") {
		t.Fatalf("matched scheduled trip 11:13 should be hidden; got %v", departureTimesOf(res))
	}
	if !containsTime(res, "11:04") || !containsTime(res, "11:25") {
		t.Fatalf("expected live 11:04 and scheduled 11:25, got %v", departureTimesOf(res))
	}
}

func TestCompileStopDeparturesSyntheticESTNeverDeletesPublished(t *testing.T) {
	refMs := localTimeToUtcDate(2026, 2, 18, 11, 0, 0)

	// 1. EST_ synthetic run near a published departure (11:03) must NEVER delete 11:03,
	//    and instead yields to the published trip when within duplicateWindowMinutes.
	resWithSched := compileStopDepartures(O(
		"dateObj", JSDate{Ms: float64(refMs)},
		"lineId", "1",
		"lineCode", "L1",
		"duplicateWindowMinutes", 8.0,
		"baseDeparturesToday", []any{"11:03", "11:20"},
		"liveDepartures", []any{
			O(
				"vehicleId", "EST_1_0_1050",
				"departureTime", "11:04",
				"minutesAway", 4.0,
				"isRealTime", false,
				"isEstimated", true,
			),
			O(
				"vehicleId", "2690",
				"isGhostVehicle", true,
				"departureTime", "11:19",
				"minutesAway", 19.0,
				"isRealTime", false,
				"isEstimated", true,
			),
		},
	))

	if !containsTime(resWithSched, "11:03") {
		t.Fatalf("EST_ synthetic run deleted published 11:03; got %v", departureTimesOf(resWithSched))
	}
	if !containsTime(resWithSched, "11:20") {
		t.Fatalf("isGhostVehicle run deleted published 11:20; got %v", departureTimesOf(resWithSched))
	}
	// Both synthetic runs yielded to nearby published trips.
	if containsTime(resWithSched, "11:04") || containsTime(resWithSched, "11:19") {
		t.Fatalf("synthetic runs should yield to nearby published departures; got %v", departureTimesOf(resWithSched))
	}

	// 2. When no published departure is nearby (empty board), EST_ synthetic run may fill the board.
	resEmptyBoard := compileStopDepartures(O(
		"dateObj", JSDate{Ms: float64(refMs)},
		"lineId", "1",
		"lineCode", "L1",
		"duplicateWindowMinutes", 8.0,
		"baseDeparturesToday", []any{},
		"liveDepartures", []any{
			O(
				"vehicleId", "EST_1_0_1050",
				"departureTime", "11:04",
				"minutesAway", 4.0,
				"isRealTime", false,
				"isEstimated", true,
			),
		},
	))

	if len(resEmptyBoard) != 1 || resEmptyBoard[0].Str("departureTime") != "11:04" {
		t.Fatalf("EST_ synthetic run should fill empty board; got %v", departureTimesOf(resEmptyBoard))
	}
}
