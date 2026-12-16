package main

import (
	"math"
	"testing"
)

func testMadridDate(year, month, day, hour, minute int) JSDate {
	return JSDate{float64(localTimeToUtcDate(year, month, day, hour, minute, 0))}
}

func TestCompileStopDeparturesSyntheticAfterUnparseableDoesNotDeletePublished(t *testing.T) {
	// 2026-05-12 10:55 Europe/Madrid
	now := testMadridDate(2026, 5, 12, 10, 55)

	compiled := compileStopDepartures(O(
		"dateObj", now,
		"duplicateWindowMinutes", 8.0,
		"limit", 10.0,
		"minCountBeforeMorning", 0.0,
		"baseDeparturesToday", []any{"11:03", "11:20"},
		"liveDepartures", []any{
			// Non-synthetic real-time entry with no parseable departure time (!hasDep).
			// Previously this appended to `live` without appending to `liveMin`, shifting
			// index 0 of `liveMin` (the EST_ entry below) onto this real-time entry's flags.
			O(
				"vehicleId", "2670",
				"departureTime", "--:--",
				"minutesAway", math.NaN(),
				"isRealTime", true,
				"isEstimated", false,
			),
			// Synthetic EST_ entry whose interpolated time lands on the published 11:03 trip.
			O(
				"vehicleId", "EST_1_0_1103",
				"departureTime", "11:03",
				"minutesAway", 8.0,
				"isRealTime", false,
				"isEstimated", true,
			),
		},
	))

	var foundPublished1103 bool
	var foundPublished1120 bool
	var foundEST bool
	var foundUnparseable bool
	for _, dep := range compiled {
		vid := dep.Str("vehicleId")
		if vid == "EST_1_0_1103" {
			foundEST = true
		}
		if vid == "2670" {
			foundUnparseable = true
		}
		if !dep.Bool("isRealTime") && !dep.Bool("isEstimated") && dep.Str("departureTime") == "11:03" {
			foundPublished1103 = true
		}
		if !dep.Bool("isRealTime") && !dep.Bool("isEstimated") && dep.Str("departureTime") == "11:20" {
			foundPublished1120 = true
		}
	}

	if !foundPublished1103 {
		t.Fatalf("published 11:03 departure was deleted by synthetic EST_ entry; compiled=%d", len(compiled))
	}
	if !foundPublished1120 {
		t.Fatalf("published 11:20 departure missing; compiled=%d", len(compiled))
	}
	if foundEST {
		t.Fatalf("synthetic EST_ entry should yield to published 11:03 departure in merge step")
	}
	if !foundUnparseable {
		t.Fatalf("unparseable non-synthetic live entry should remain in compiled output")
	}
}

func TestCompileStopDeparturesRealTimeAfterSyntheticUnparseableStillDeduplicates(t *testing.T) {
	// 2026-05-12 10:55 Europe/Madrid
	now := testMadridDate(2026, 5, 12, 10, 55)

	compiled := compileStopDepartures(O(
		"dateObj", now,
		"duplicateWindowMinutes", 8.0,
		"limit", 10.0,
		"minCountBeforeMorning", 0.0,
		"baseDeparturesToday", []any{"11:03", "11:20"},
		"liveDepartures", []any{
			// Synthetic EST_ entry with no parseable departure time (!hasDep).
			// Previously this shifted index 0 of `liveMin` (the real-time bus below)
			// onto this synthetic entry, causing the real-time bus to skip deduplication.
			O(
				"vehicleId", "EST_1_0_broken",
				"departureTime", "--:--",
				"minutesAway", math.NaN(),
				"isRealTime", false,
				"isEstimated", true,
			),
			// Real-time bus serving the 11:03 trip (2 minutes late, arriving at 11:05).
			O(
				"vehicleId", "2675",
				"departureTime", "11:05",
				"minutesAway", 10.0,
				"isRealTime", true,
				"isEstimated", false,
			),
		},
	))

	var foundRealTime bool
	var foundScheduled1103 bool
	var foundScheduled1120 bool
	for _, dep := range compiled {
		if dep.Str("vehicleId") == "2675" && dep.Bool("isRealTime") {
			foundRealTime = true
		}
		if !dep.Bool("isRealTime") && !dep.Bool("isEstimated") && dep.Str("departureTime") == "11:03" {
			foundScheduled1103 = true
		}
		if !dep.Bool("isRealTime") && !dep.Bool("isEstimated") && dep.Str("departureTime") == "11:20" {
			foundScheduled1120 = true
		}
	}

	if !foundRealTime {
		t.Fatalf("real-time vehicle 2675 missing from compiled departures")
	}
	if foundScheduled1103 {
		t.Fatalf("scheduled 11:03 trip should have been deduplicated by real-time vehicle 2675")
	}
	if !foundScheduled1120 {
		t.Fatalf("scheduled 11:20 trip should remain intact")
	}
}

func TestCompileStopDeparturesExplicitAimedAndScheduledTimeDoNotMaskNeighbor(t *testing.T) {
	// 2026-05-12 10:55 Europe/Madrid
	now := testMadridDate(2026, 5, 12, 10, 55)
	aimed1115Iso := isoString(localTimeToUtcDate(2026, 5, 12, 11, 15, 0))

	cases := []struct {
		name      string
		liveEntry *Obj
	}{
		{
			name: "explicit aimedIso",
			liveEntry: O(
				"vehicleId", "2680",
				// Running 10 min early: observed 11:05 (within 8 min of neighbor 11:03),
				// but explicitly aimed at 11:15.
				"departureTime", "11:05",
				"minutesAway", 10.0,
				"aimedIso", aimed1115Iso,
				"isRealTime", true,
				"isEstimated", false,
			),
		},
		{
			name: "explicit scheduledTime",
			liveEntry: O(
				"vehicleId", "2681",
				"departureTime", "11:05",
				"minutesAway", 10.0,
				"scheduledTime", "11:15",
				"isRealTime", true,
				"isEstimated", false,
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compiled := compileStopDepartures(O(
				"dateObj", now,
				"duplicateWindowMinutes", 8.0,
				"limit", 10.0,
				"minCountBeforeMorning", 0.0,
				"baseDeparturesToday", []any{"11:03", "11:15", "11:30"},
				"liveDepartures", []any{
					// Include a preceding !hasDep entry to verify explicit timing stays bound.
					O(
						"vehicleId", "EST_1_0_unparseable",
						"departureTime", "--:--",
						"minutesAway", math.NaN(),
						"isRealTime", false,
						"isEstimated", true,
					),
					tc.liveEntry,
				},
			))

			var hasSched1103, hasSched1115, hasSched1130, hasLive bool
			for _, dep := range compiled {
				if dep.Bool("isRealTime") {
					hasLive = true
					continue
				}
				if dep.Bool("isEstimated") {
					continue
				}
				switch dep.Str("departureTime") {
				case "11:03":
					hasSched1103 = true
				case "11:15":
					hasSched1115 = true
				case "11:30":
					hasSched1130 = true
				}
			}

			if !hasLive {
				t.Fatalf("expected live bus in compiled output")
			}
			if !hasSched1103 {
				t.Fatalf("neighbor published trip 11:03 was masked by early bus aimed at 11:15")
			}
			if hasSched1115 {
				t.Fatalf("aimed published trip 11:15 should have been deduplicated")
			}
			if !hasSched1130 {
				t.Fatalf("published trip 11:30 should remain intact")
			}
		})
	}
}

func TestCompileStopDeparturesMidnightWrapAroundDedup(t *testing.T) {
	// 2026-05-12 23:55 Europe/Madrid
	now := testMadridDate(2026, 5, 12, 23, 55)

	compiled := compileStopDepartures(O(
		"dateObj", now,
		"duplicateWindowMinutes", 8.0,
		"limit", 10.0,
		"minCountBeforeMorning", 0.0,
		"baseDeparturesToday", []any{"23:58"},
		"liveDepartures", []any{
			// Bus for 23:58 running 4 minutes late -> 00:02 (diff = 1436 > 720 -> 4 <= 8).
			O(
				"vehicleId", "2685",
				"departureTime", "00:02",
				"minutesAway", 7.0,
				"isRealTime", true,
				"isEstimated", false,
			),
		},
	))

	for _, dep := range compiled {
		if !dep.Bool("isRealTime") && !dep.Bool("isEstimated") && dep.Str("departureTime") == "23:58" {
			t.Fatalf("scheduled 23:58 departure should be deduplicated across midnight by 00:02 live bus")
		}
	}
}
