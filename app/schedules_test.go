package main

import (
	"math"
	"testing"
)

// withSyntheticSchedules replaces package-level schedule grids for the duration
// of a test and restores the prior state in t.Cleanup. Callers must not use
// t.Parallel().
func withSyntheticSchedules(t *testing.T, grids map[string]*schedGrid, keys []string, meta *Obj, legacy *schedGrid) {
	t.Helper()
	scheduleMu.Lock()
	origGrids := seasonGrids
	origKeys := seasonKeys
	origMeta := seasonsMeta
	origLegacy := legacyGrid
	origCache := activeCache

	seasonGrids = grids
	seasonKeys = keys
	seasonsMeta = meta
	legacyGrid = legacy
	activeCache = nil
	scheduleMu.Unlock()

	t.Cleanup(func() {
		scheduleMu.Lock()
		seasonGrids = origGrids
		seasonKeys = origKeys
		seasonsMeta = origMeta
		legacyGrid = origLegacy
		activeCache = origCache
		scheduleMu.Unlock()
	})
}

func TestGetServiceWindow(t *testing.T) {
	grid := &schedGrid{
		keys: []string{"1", "2", "3", "4", "5"},
		lines: map[string]*SchedLine{
			// Line 1: DayTrips path with an Invalid direction skipped and NaN stop entries.
			"1": {
				LineID:  "1",
				DirKeys: []string{"invalid_dir", "dir0"},
				Directions: map[string]*SchedDirection{
					"invalid_dir": {
						DirID:   "invalid_dir",
						Invalid: "retired",
						DayTrips: map[string][]tripRow{
							"weekday": {{S: []float64{1000, 99999}}},
						},
					},
					"dir0": {
						DirID: "dir0",
						DayTrips: map[string][]tripRow{
							"weekday": {
								{S: []float64{math.NaN(), 21600, 23400}},
								{S: []float64{72000, math.NaN(), 74400}},
							},
						},
					},
				},
			},
			// Line 2: Legacy Schedules[day] fallback using DayTravelSec[day].
			"2": {
				LineID:  "2",
				DirKeys: []string{"dir0"},
				Directions: map[string]*SchedDirection{
					"dir0": {
						DirID:          "dir0",
						DayTravelSec:   map[string]float64{"weekday": 2400},
						TotalTravelSec: 1200,
						Schedules:      map[string][]string{"weekday": {"07:00", "20:00"}},
					},
				},
			},
			// Line 3: Legacy Schedules[day] fallback using TotalTravelSec when DayTravelSec is 0.
			"3": {
				LineID:  "3",
				DirKeys: []string{"dir0"},
				Directions: map[string]*SchedDirection{
					"dir0": {
						DirID:          "dir0",
						DayTravelSec:   map[string]float64{},
						TotalTravelSec: 1500,
						Schedules:      map[string][]string{"weekday": {"08:00", "19:00"}},
					},
				},
			},
			// Line 4: Legacy Schedules[day] fallback using 1800s default when both travel times are 0.
			"4": {
				LineID:  "4",
				DirKeys: []string{"dir0"},
				Directions: map[string]*SchedDirection{
					"dir0": {
						DirID:     "dir0",
						Schedules: map[string][]string{"weekday": {"09:00"}},
					},
				},
			},
			// Line 5: All directions invalid -> nil window.
			"5": {
				LineID:  "5",
				DirKeys: []string{"dir0"},
				Directions: map[string]*SchedDirection{
					"dir0": {DirID: "dir0", Invalid: "disabled"},
				},
			},
		},
	}
	withSyntheticSchedules(t, map[string]*schedGrid{"winter": grid, "summer": grid}, []string{"winter", "summer"}, O(), grid)

	cases := []struct {
		name    string
		lineID  string
		dayType string
		wantNil bool
		want    ServiceWindow
	}{
		{
			name:    "leading L stripped and Invalid direction skipped",
			lineID:  "L1",
			dayType: "weekday",
			want: ServiceWindow{
				StartSec:          21600 - 15*60,
				EndSec:            74400 + 20*60,
				FirstDepartureSec: 21600,
				LastStopSec:       74400,
			},
		},
		{
			name:    "lowercase l stripped",
			lineID:  "l1",
			dayType: "weekday",
			want: ServiceWindow{
				StartSec:          21600 - 15*60,
				EndSec:            74400 + 20*60,
				FirstDepartureSec: 21600,
				LastStopSec:       74400,
			},
		},
		{
			name:    "legacy Schedules fallback uses DayTravelSec",
			lineID:  "L2",
			dayType: "weekday",
			want: ServiceWindow{
				StartSec:          7*3600 - 15*60,
				EndSec:            20*3600 + 2400 + 20*60,
				FirstDepartureSec: 7 * 3600,
				LastStopSec:       20*3600 + 2400,
			},
		},
		{
			name:    "legacy Schedules fallback uses TotalTravelSec",
			lineID:  "3",
			dayType: "weekday",
			want: ServiceWindow{
				StartSec:          8*3600 - 15*60,
				EndSec:            19*3600 + 1500 + 20*60,
				FirstDepartureSec: 8 * 3600,
				LastStopSec:       19*3600 + 1500,
			},
		},
		{
			name:    "legacy Schedules fallback uses 1800s default",
			lineID:  "L4",
			dayType: "weekday",
			want: ServiceWindow{
				StartSec:          9*3600 - 15*60,
				EndSec:            9*3600 + 1800 + 20*60,
				FirstDepartureSec: 9 * 3600,
				LastStopSec:       9*3600 + 1800,
			},
		},
		{
			name:    "all directions invalid returns nil",
			lineID:  "5",
			dayType: "weekday",
			wantNil: true,
		},
		{
			name:    "unknown line returns nil",
			lineID:  "L99",
			dayType: "weekday",
			wantNil: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := getServiceWindow(tc.lineID, tc.dayType, "winter")
			if tc.wantNil {
				if got != nil {
					t.Fatalf("getServiceWindow(%q, %q) = %+v, want nil", tc.lineID, tc.dayType, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("getServiceWindow(%q, %q) = nil, want %+v", tc.lineID, tc.dayType, tc.want)
			}
			if *got != tc.want {
				t.Errorf("getServiceWindow(%q, %q) = %+v, want %+v", tc.lineID, tc.dayType, *got, tc.want)
			}
		})
	}
}

func TestGetTripStopTime(t *testing.T) {
	stops := []*SchedStop{
		{ID: "100", Seq: 1, Name: "Origin", Raw: O("seq", 1.0)},
		{ID: "200", Seq: 2, Name: "Middle", Raw: O("seq", 2.0)},
		{ID: "300", Seq: 3, Name: "End", Raw: O("seq", 3.0)},
	}
	grid := &schedGrid{
		keys: []string{"1", "2"},
		lines: map[string]*SchedLine{
			// Line 1: DayTrips with NaN origin row, valid row, and skipped-stop row.
			"1": {
				LineID:  "1",
				DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID:       "0",
						Stops:       stops,
						HasDayTrips: true,
						DayTrips: map[string][]tripRow{
							"weekday": {
								{S: nil},
								{S: []float64{math.NaN(), 28800, 29400}},
								{S: []float64{28800, 29100, 29700}},
								{S: []float64{32400, math.NaN(), 33300}},
							},
						},
					},
				},
			},
			// Line 2: Legacy Departures + StopTravelSecMap fallback (no DayTrips).
			"2": {
				LineID:  "2",
				DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID:            "0",
						Stops:            stops,
						Schedules:        map[string][]string{"weekday": {"08:00", "09:00"}},
						HasStopTravelMap: true,
						StopTravelSecMap: O("100", 0.0, "200", 420.0), // stop 300 intentionally missing
					},
				},
			},
		},
	}
	withSyntheticSchedules(t, map[string]*schedGrid{"winter": grid, "summer": grid}, []string{"winter", "summer"}, O(), grid)

	cases := []struct {
		name      string
		lineID    string
		dir       string
		originDep string
		stopID    string
		wantSec   float64
		wantOK    bool
	}{
		{name: "unknown line", lineID: "99", dir: "0", originDep: "08:00", stopID: "200", wantOK: false},
		{name: "missing stop", lineID: "1", dir: "0", originDep: "08:00", stopID: "999", wantOK: false},
		{name: "DayTrips skips NaN origin and matches valid trip", lineID: "1", dir: "0", originDep: "08:00", stopID: "200", wantSec: 29100, wantOK: true},
		{name: "DayTrips matched origin with NaN target stop", lineID: "1", dir: "0", originDep: "09:00", stopID: "200", wantOK: false},
		{name: "DayTrips unmatched origin departure", lineID: "1", dir: "0", originDep: "10:00", stopID: "200", wantOK: false},
		{name: "Departures fallback matched with StopTravelSecMap", lineID: "2", dir: "0", originDep: "08:00", stopID: "200", wantSec: 8*3600 + 420, wantOK: true},
		{name: "Departures fallback origin not in departures", lineID: "2", dir: "0", originDep: "08:30", stopID: "200", wantOK: false},
		{name: "Departures fallback missing stop travel offset", lineID: "2", dir: "0", originDep: "08:00", stopID: "300", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSec, gotOK := getTripStopTime(tc.lineID, tc.dir, tc.originDep, tc.stopID, "weekday", "winter")
			if gotOK != tc.wantOK || gotSec != tc.wantSec {
				t.Errorf("getTripStopTime(%q, %q, %q, %q) = (%v, %v), want (%v, %v)",
					tc.lineID, tc.dir, tc.originDep, tc.stopID, gotSec, gotOK, tc.wantSec, tc.wantOK)
			}
		})
	}
}

func TestGetScheduleValidity(t *testing.T) {
	emptyGrid := &schedGrid{lines: map[string]*SchedLine{}}

	cases := []struct {
		name           string
		meta           *Obj
		wantValidUntil any
		wantKnown      bool
		wantExpired    bool
		wantSource     string
	}{
		{
			name:           "known future validUntil",
			meta:           O("validUntil", "2099-12-31", "source", "maresme.net"),
			wantValidUntil: "2099-12-31",
			wantKnown:      true,
			wantExpired:    false,
			wantSource:     "maresme.net",
		},
		{
			name:           "known expired validUntil",
			meta:           O("validUntil", "2020-01-01", "source", "maresme.net"),
			wantValidUntil: "2020-01-01",
			wantKnown:      true,
			wantExpired:    true,
			wantSource:     "maresme.net",
		},
		{
			name:           "unparseable validUntil",
			meta:           O("validUntil", "not-a-date", "source", "synthetic"),
			wantValidUntil: "not-a-date",
			wantKnown:      false,
			wantExpired:    false,
			wantSource:     "synthetic",
		},
		{
			name:           "missing validUntil",
			meta:           O("source", "synthetic"),
			wantValidUntil: nil,
			wantKnown:      false,
			wantExpired:    false,
			wantSource:     "synthetic",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withSyntheticSchedules(
				t,
				map[string]*schedGrid{"winter": emptyGrid, "summer": emptyGrid},
				[]string{"winter", "summer"},
				tc.meta,
				emptyGrid,
			)
			got := getScheduleValidity()
			if got.Get("validUntil") != tc.wantValidUntil {
				t.Errorf("validUntil = %#v, want %#v", got.Get("validUntil"), tc.wantValidUntil)
			}
			if got.Bool("known") != tc.wantKnown {
				t.Errorf("known = %v, want %v", got.Bool("known"), tc.wantKnown)
			}
			if got.Bool("expired") != tc.wantExpired {
				t.Errorf("expired = %v, want %v", got.Bool("expired"), tc.wantExpired)
			}
			if got.Str("source") != tc.wantSource {
				t.Errorf("source = %q, want %q", got.Str("source"), tc.wantSource)
			}
			if !got.Bool("usingSeasonsFile") {
				t.Errorf("usingSeasonsFile = false, want true")
			}
		})
	}
}
