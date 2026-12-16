package main

import (
	"testing"
	"time"
)

func mustUTCms(t *testing.T, iso string) float64 {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		t.Fatalf("parse %q: %v", iso, err)
	}
	return float64(parsed.UnixMilli())
}

func TestToMadridUtcEpochDSTTransitions(t *testing.T) {
	tests := []struct {
		name    string
		yr      int
		mo      int
		da      int
		hr      int
		wantISO string
		wantOK  bool
	}{
		// Spring forward: 2026-03-29 (CET UTC+1 -> CEST UTC+2 at 01:00Z; 02:00 does not exist)
		{name: "spring_hr0", yr: 2026, mo: 3, da: 29, hr: 0, wantISO: "2026-03-28T23:00:00Z", wantOK: true},
		{name: "spring_hr1", yr: 2026, mo: 3, da: 29, hr: 1, wantISO: "2026-03-29T00:00:00Z", wantOK: true},
		{name: "spring_hr2_nonexistent", yr: 2026, mo: 3, da: 29, hr: 2, wantOK: false},
		{name: "spring_hr3", yr: 2026, mo: 3, da: 29, hr: 3, wantISO: "2026-03-29T01:00:00Z", wantOK: true},

		// Fall back: 2026-10-25 (CEST UTC+2 -> CET UTC+1 at 01:00Z; 02:00 occurs twice, resolve to earlier CEST)
		{name: "autumn_hr0", yr: 2026, mo: 10, da: 25, hr: 0, wantISO: "2026-10-24T22:00:00Z", wantOK: true},
		{name: "autumn_hr1", yr: 2026, mo: 10, da: 25, hr: 1, wantISO: "2026-10-24T23:00:00Z", wantOK: true},
		{name: "autumn_hr2_earlier_cest", yr: 2026, mo: 10, da: 25, hr: 2, wantISO: "2026-10-25T00:00:00Z", wantOK: true},
		{name: "autumn_hr3", yr: 2026, mo: 10, da: 25, hr: 3, wantISO: "2026-10-25T02:00:00Z", wantOK: true},

		// Non-transition winter and summer dates
		{name: "winter_midday", yr: 2026, mo: 1, da: 15, hr: 12, wantISO: "2026-01-15T11:00:00Z", wantOK: true},
		{name: "summer_afternoon", yr: 2026, mo: 6, da: 15, hr: 14, wantISO: "2026-06-15T12:00:00Z", wantOK: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := toMadridUtcEpoch(tc.yr, tc.mo, tc.da, tc.hr)
			if ok != tc.wantOK {
				t.Fatalf("toMadridUtcEpoch(%d,%d,%d,%d) ok=%v, want %v (got=%v)", tc.yr, tc.mo, tc.da, tc.hr, ok, tc.wantOK, got)
			}
			if !tc.wantOK {
				if got != 0 {
					t.Fatalf("toMadridUtcEpoch(%d,%d,%d,%d) got=%v for invalid hour, want 0", tc.yr, tc.mo, tc.da, tc.hr, got)
				}
				return
			}
			want := mustUTCms(t, tc.wantISO)
			if got != want {
				t.Fatalf("toMadridUtcEpoch(%d,%d,%d,%d) = %s (%v), want %s (%v)",
					tc.yr, tc.mo, tc.da, tc.hr,
					time.UnixMilli(int64(got)).UTC().Format(time.RFC3339), got,
					tc.wantISO, want)
			}
		})
	}
}

func TestGetMadridMonthRangeBounds(t *testing.T) {
	tests := []struct {
		month     string
		wantStart string
		wantEnd   string
	}{
		{month: "2026-03", wantStart: "2026-02-28T23:00:00Z", wantEnd: "2026-03-31T22:00:00Z"},
		{month: "2026-10", wantStart: "2026-09-30T22:00:00Z", wantEnd: "2026-10-31T23:00:00Z"},
		{month: "2026-12", wantStart: "2026-11-30T23:00:00Z", wantEnd: "2026-12-31T23:00:00Z"},
	}
	for _, tc := range tests {
		mr := getMadridMonthRange(tc.month)
		wantStart := mustUTCms(t, tc.wantStart)
		wantEnd := mustUTCms(t, tc.wantEnd)
		if mr.StartTs != wantStart || mr.EndTs != wantEnd {
			t.Fatalf("getMadridMonthRange(%q) = [%s, %s], want [%s, %s]",
				tc.month,
				time.UnixMilli(int64(mr.StartTs)).UTC().Format(time.RFC3339),
				time.UnixMilli(int64(mr.EndTs)).UTC().Format(time.RFC3339),
				tc.wantStart, tc.wantEnd)
		}
	}
}

func TestScheduledServiceHoursDSTBoundaries(t *testing.T) {
	hours0to3OnDay := func(targetDay int) func(year, month, day int) map[int]bool {
		return func(year, month, day int) map[int]bool {
			if day != targetDay {
				return nil
			}
			return map[int]bool{0: true, 1: true, 2: true, 3: true}
		}
	}

	t.Run("spring_forward_2026-03-29", func(t *testing.T) {
		mr := getMadridMonthRange("2026-03")
		hoursFn := hours0to3OnDay(29)

		// Full month: nonexistent hr=2 must be skipped (only hr 0, 1, 3 counted).
		full := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mr.EndTs, hoursFn)
		if len(full) != 3 {
			t.Fatalf("full month scheduled count = %d, want 3 (keys=%v)", len(full), full)
		}
		if full["2026-03-29 02"] {
			t.Fatal("nonexistent spring-forward hour 2026-03-29 02 must not be scheduled")
		}
		for _, k := range []string{"2026-03-29 00", "2026-03-29 01", "2026-03-29 03"} {
			if !full[k] {
				t.Fatalf("expected %q to be scheduled", k)
			}
		}

		// Cutoff at 2026-03-29T00:00:00Z (exact start of 01:00 CET):
		// hr=0 (23:00Z) is included, hr=1 (00:00Z) must NOT be included.
		atHr1Start := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mustUTCms(t, "2026-03-29T00:00:00Z"), hoursFn)
		if len(atHr1Start) != 1 || !atHr1Start["2026-03-29 00"] {
			t.Fatalf("cutoff at 00:00Z scheduled=%v, want only 2026-03-29 00", atHr1Start)
		}

		// Cutoff at 2026-03-29T01:00:00Z (exact start of 03:00 CEST):
		// hr=0 and hr=1 are included; hr=2 (nonexistent) and hr=3 (01:00Z) are excluded.
		atHr3Start := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mustUTCms(t, "2026-03-29T01:00:00Z"), hoursFn)
		if len(atHr3Start) != 2 || !atHr3Start["2026-03-29 00"] || !atHr3Start["2026-03-29 01"] {
			t.Fatalf("cutoff at 01:00Z scheduled=%v, want 2026-03-29 00 and 01", atHr3Start)
		}
	})

	t.Run("fall_back_2026-10-25", func(t *testing.T) {
		mr := getMadridMonthRange("2026-10")
		hoursFn := hours0to3OnDay(25)

		// Cutoff at 2026-10-25T00:00:00Z (exact start of earlier 02:00 CEST):
		// hr=0 (22:00Z) and hr=1 (23:00Z) must be included; hr=2 (00:00Z) must be excluded.
		atHr2Start := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mustUTCms(t, "2026-10-25T00:00:00Z"), hoursFn)
		if len(atHr2Start) != 2 || !atHr2Start["2026-10-25 00"] || !atHr2Start["2026-10-25 01"] {
			t.Fatalf("cutoff at 00:00Z scheduled=%v, want 2026-10-25 00 and 01", atHr2Start)
		}

		// Cutoff at 2026-10-25T00:30:00Z (during earlier 02:00 CEST, before later 02:00 CET at 01:00Z):
		// hr=2 resolves to earlier CEST (00:00Z < 00:30Z), so hr=0, 1, 2 must be included.
		duringEarlierHr2 := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mustUTCms(t, "2026-10-25T00:30:00Z"), hoursFn)
		if len(duringEarlierHr2) != 3 || !duringEarlierHr2["2026-10-25 02"] {
			t.Fatalf("cutoff at 00:30Z scheduled=%v, want 2026-10-25 00, 01, and 02", duringEarlierHr2)
		}

		// Cutoff at 2026-10-25T02:00:00Z (exact start of 03:00 CET):
		// hr=3 (02:00Z) is excluded; hr=0, 1, 2 are included.
		atHr3Start := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mustUTCms(t, "2026-10-25T02:00:00Z"), hoursFn)
		if len(atHr3Start) != 3 || atHr3Start["2026-10-25 03"] {
			t.Fatalf("cutoff at 02:00Z scheduled=%v, want 2026-10-25 00, 01, 02 only", atHr3Start)
		}

		// Full month: all 4 wall hours (0, 1, 2, 3) are valid and included.
		full := collectScheduledServiceHours(mr.Year, mr.Month, mr.StartTs, mr.EndTs, hoursFn)
		if len(full) != 4 {
			t.Fatalf("full month scheduled count = %d, want 4 (keys=%v)", len(full), full)
		}
	})
}
