package main

import (
	"testing"
	"time"
)

func TestGtfsServiceDayAnchor(t *testing.T) {
	// Normal day: anchor equals local midnight.
	normal := gtfsServiceDayAnchor(2026, time.November, 19)
	wantNormal := time.Date(2026, time.November, 19, 0, 0, 0, 0, madrid)
	if !normal.Equal(wantNormal) {
		t.Fatalf("normal day anchor = %v, want %v", normal, wantNormal)
	}
	if ref, err := gtfsServiceDayRef("20261119"); err != nil || !ref.Equal(normal) {
		t.Fatalf("gtfsServiceDayRef(20261119) = %v, %v; want %v", ref, err, normal)
	}

	// Spring-forward day (2026-03-29): noon CEST minus 12h is 2026-03-28 23:00 CET.
	spring := gtfsServiceDayAnchor(2026, time.March, 29)
	wantSpring := time.Date(2026, time.March, 28, 23, 0, 0, 0, madrid)
	if !spring.Equal(wantSpring) {
		t.Fatalf("spring-forward anchor = %v, want %v", spring, wantSpring)
	}
	if got := spring.Add(8*time.Hour + 15*time.Minute).In(madrid); got.Day() != 29 || got.Hour() != 8 || got.Minute() != 15 {
		t.Fatalf("spring-forward 08:15 resolved to %v", got)
	}
	if got := spring.Add(25*time.Hour + 30*time.Minute).In(madrid); got.Day() != 30 || got.Hour() != 1 || got.Minute() != 30 {
		t.Fatalf("spring-forward 25:30 resolved to %v", got)
	}
	if ref, err := gtfsServiceDayRef("20260329"); err != nil || !ref.Equal(spring) {
		t.Fatalf("gtfsServiceDayRef(20260329) = %v, %v; want %v", ref, err, spring)
	}

	// Fall-back day (2026-10-25): noon CET minus 12h is 2026-10-25 01:00 CEST.
	fall := gtfsServiceDayAnchor(2026, time.October, 25)
	wantFall := time.Date(2026, time.October, 25, 1, 0, 0, 0, madrid)
	if !fall.Equal(wantFall) {
		t.Fatalf("fall-back anchor = %v, want %v", fall, wantFall)
	}
	if got := fall.Add(8*time.Hour + 15*time.Minute).In(madrid); got.Day() != 25 || got.Hour() != 8 || got.Minute() != 15 {
		t.Fatalf("fall-back 08:15 resolved to %v", got)
	}
	if got := fall.Add(25*time.Hour + 30*time.Minute).In(madrid); got.Day() != 26 || got.Hour() != 1 || got.Minute() != 30 {
		t.Fatalf("fall-back 25:30 resolved to %v", got)
	}
	if ref, err := gtfsServiceDayRef("20261025"); err != nil || !ref.Equal(fall) {
		t.Fatalf("gtfsServiceDayRef(20261025) = %v, %v; want %v", ref, err, fall)
	}
}

func TestMadridDateNoonMs(t *testing.T) {
	cases := []struct {
		name      string
		base      time.Time
		dayOffset int
		wantDate  string
		wantDOW   int
	}{
		{
			name:      "normal day +1",
			base:      time.Date(2026, time.November, 19, 23, 30, 0, 0, madrid),
			dayOffset: 1,
			wantDate:  "20261120",
			wantDOW:   5, // Friday
		},
		{
			name:      "spring-forward eve 23:30 CET +1 resolves Sunday",
			base:      time.Date(2026, time.March, 28, 23, 30, 0, 0, madrid),
			dayOffset: 1,
			wantDate:  "20260329",
			wantDOW:   0, // Sunday
		},
		{
			name:      "fall-back morning 00:30 CEST +1 resolves Monday",
			base:      time.Date(2026, time.October, 25, 0, 30, 0, 0, madrid),
			dayOffset: 1,
			wantDate:  "20261026",
			wantDOW:   1, // Monday
		},
		{
			name:      "spring-forward +1 day -1 resolves Sunday",
			base:      time.Date(2026, time.March, 30, 0, 30, 0, 0, madrid),
			dayOffset: -1,
			wantDate:  "20260329",
			wantDOW:   0, // Sunday
		},
		{
			name:      "year boundary +1",
			base:      time.Date(2026, time.December, 31, 23, 45, 0, 0, madrid),
			dayOffset: 1,
			wantDate:  "20270101",
			wantDOW:   5, // Friday
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotMs := madridDateNoonMs(tc.base.UnixMilli(), tc.dayOffset)
			c := getDateComponents(gotMs)
			if c.DateStr != tc.wantDate || c.DayOfWeek != tc.wantDOW || c.Hour != 12 || c.Minute != 0 {
				t.Fatalf("madridDateNoonMs(%v, %d) -> %s dow=%d %02d:%02d, want %s dow=%d 12:00",
					tc.base, tc.dayOffset, c.DateStr, c.DayOfWeek, c.Hour, c.Minute, tc.wantDate, tc.wantDOW)
			}
		})
	}
}

func TestMadridClockRollover(t *testing.T) {
	cases := []struct {
		name       string
		now        time.Time
		hh, mm     int
		rollBefore time.Duration
		wantDay    int
		wantHour   int
		wantMin    int
		wantDiff   time.Duration
	}{
		{
			name:       "normal night rollover",
			now:        time.Date(2026, time.November, 19, 23, 30, 0, 0, madrid),
			hh:         0,
			mm:         15,
			rollBefore: -12 * time.Hour,
			wantDay:    20,
			wantHour:   0,
			wantMin:    15,
			wantDiff:   45 * time.Minute,
		},
		{
			name:       "spring-forward night pre-jump 00:15",
			now:        time.Date(2026, time.March, 28, 23, 30, 0, 0, madrid),
			hh:         0,
			mm:         15,
			rollBefore: -12 * time.Hour,
			wantDay:    29,
			wantHour:   0,
			wantMin:    15,
			wantDiff:   45 * time.Minute,
		},
		{
			name:       "spring-forward night post-jump 03:15 keeps wall clock",
			now:        time.Date(2026, time.March, 28, 23, 50, 0, 0, madrid),
			hh:         3,
			mm:         15,
			rollBefore: -12 * time.Hour,
			wantDay:    29,
			wantHour:   3,
			wantMin:    15,
			wantDiff:   145 * time.Minute,
		},
		{
			name:       "fall-back night pre-jump 00:15",
			now:        time.Date(2026, time.October, 24, 23, 30, 0, 0, madrid),
			hh:         0,
			mm:         15,
			rollBefore: -12 * time.Hour,
			wantDay:    25,
			wantHour:   0,
			wantMin:    15,
			wantDiff:   45 * time.Minute,
		},
		{
			name:       "fall-back night post-jump 03:15 keeps wall clock",
			now:        time.Date(2026, time.October, 24, 23, 50, 0, 0, madrid),
			hh:         3,
			mm:         15,
			rollBefore: -12 * time.Hour,
			wantDay:    25,
			wantHour:   3,
			wantMin:    15,
			wantDiff:   265 * time.Minute,
		},
		{
			name:       "same-day candidate does not roll",
			now:        time.Date(2026, time.March, 29, 10, 0, 0, 0, madrid),
			hh:         10,
			mm:         30,
			rollBefore: -2 * time.Minute,
			wantDay:    29,
			wantHour:   10,
			wantMin:    30,
			wantDiff:   30 * time.Minute,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := madridClockRollover(tc.now, tc.hh, tc.mm, tc.rollBefore)
			loc := got.In(madrid)
			if loc.Day() != tc.wantDay || loc.Hour() != tc.wantHour || loc.Minute() != tc.wantMin {
				t.Fatalf("got %v, want day=%d %02d:%02d", loc, tc.wantDay, tc.wantHour, tc.wantMin)
			}
			if diff := got.Sub(tc.now); diff != tc.wantDiff {
				t.Fatalf("diff = %v, want %v", diff, tc.wantDiff)
			}
		})
	}
}
