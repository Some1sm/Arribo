package main

import (
	"testing"
	"time"
)

func TestCircularDiffSec(t *testing.T) {
	cases := []struct {
		name string
		a, b float64
		want float64
	}{
		{"same instant", 3600, 3600, 0},
		{"no wrap positive", 3600, 3000, 600},
		{"no wrap negative", 3000, 3600, -600},
		{"positive wrap across midnight", 86000, 100, -500},
		{"negative wrap across midnight", 100, 86000, 500},
		{"negative wrap one minute before midnight", 0, 86340, 60},
		{"exact positive half-day boundary", 43200, 0, 43200},
		{"exact negative half-day boundary", 0, 43200, -43200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := circularDiffSec(tc.a, tc.b); got != tc.want {
				t.Errorf("circularDiffSec(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestMadridOffsetMsDSTFlip(t *testing.T) {
	const (
		cetMs  = 1 * hourMs
		cestMs = 2 * hourMs
	)
	cases := []struct {
		name string
		utc  time.Time
		want int64
	}{
		{
			name: "spring-forward 1s before UTC 01:00",
			utc:  time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC),
			want: cetMs,
		},
		{
			name: "spring-forward at UTC 01:00",
			utc:  time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC),
			want: cestMs,
		},
		{
			name: "fall-back 1s before UTC 01:00",
			utc:  time.Date(2026, 10, 25, 0, 59, 59, 0, time.UTC),
			want: cestMs,
		},
		{
			name: "fall-back at UTC 01:00",
			utc:  time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC),
			want: cetMs,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := madridOffsetMs(tc.utc.UnixMilli()); got != tc.want {
				t.Errorf("madridOffsetMs(%s) = %d, want %d", tc.utc.Format(time.RFC3339), got, tc.want)
			}
		})
	}
}

func TestMadridClockRolloverAndDST(t *testing.T) {
	// Midnight rollover on 2026-03-28 -> 2026-03-29 (CET).
	dBefore, secBefore := madridClock(time.Date(2026, 3, 28, 22, 59, 0, 0, time.UTC).UnixMilli())
	dAfter, secAfter := madridClock(time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC).UnixMilli())
	if secBefore != 23*3600+59*60 {
		t.Fatalf("23:59 CET sec = %d, want %d", secBefore, 23*3600+59*60)
	}
	if dAfter != dBefore+1 || secAfter != 0 {
		t.Fatalf("midnight rollover = (day=%d, sec=%d), want (day=%d, sec=0)", dAfter, secAfter, dBefore+1)
	}

	// Spring-forward: 01:59 CET -> 03:00 CEST on the same local day.
	dSpr1, secSpr1 := madridClock(time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC).UnixMilli())
	dSpr2, secSpr2 := madridClock(time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC).UnixMilli())
	if dSpr1 != dAfter || dSpr2 != dAfter {
		t.Fatalf("spring-forward day numbers changed: %d, %d (want %d)", dSpr1, dSpr2, dAfter)
	}
	if secSpr1 != 1*3600+59*60 || secSpr2 != 3*3600 {
		t.Fatalf("spring-forward secs = (%d, %d), want (%d, %d)", secSpr1, secSpr2, 1*3600+59*60, 3*3600)
	}

	// Fall-back: 00:30Z (02:30 CEST) and 01:30Z (02:30 CET) share local day and secOfDay.
	dFall1, secFall1 := madridClock(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).UnixMilli())
	dFall2, secFall2 := madridClock(time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC).UnixMilli())
	if dFall1 != dFall2 {
		t.Fatalf("fall-back day numbers differ: %d vs %d", dFall1, dFall2)
	}
	if secFall1 != 2*3600+30*60 || secFall2 != 2*3600+30*60 {
		t.Fatalf("fall-back secs = (%d, %d), want both %d", secFall1, secFall2, 2*3600+30*60)
	}
}

func TestInServiceOvernightDSTWindows(t *testing.T) {
	shMu.Lock()
	defer shMu.Unlock()

	const syntheticLine = "DST_SYNTH_LINE"
	var seededKeys []windowKey
	defer func() {
		for _, k := range seededKeys {
			delete(windowByKey, k)
		}
	}()

	seedWindow := func(dayNum int64, w *ServiceWindow) {
		dayType, season := serviceDay(dayNum)
		k := windowKey{line: syntheticLine, dayType: dayType, season: season}
		windowByKey[k] = w
		seededKeys = append(seededKeys, k)
	}

	// Spring-forward 23-hour night (2026-03-28 Saturday -> 2026-03-29 Sunday):
	// Saturday runs 06:00..25:30 (21600..91800), Sunday runs 06:00..23:00 (21600..82800).
	sprDay, _ := madridClock(time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC).UnixMilli())
	seedWindow(sprDay-1, &ServiceWindow{StartSec: 6 * 3600, EndSec: 25*3600 + 30*60})
	seedWindow(sprDay, &ServiceWindow{StartSec: 6 * 3600, EndSec: 23 * 3600})

	// Fall-back 25-hour night (2026-10-24 Saturday -> 2026-10-25 Sunday):
	// Saturday runs 06:00..26:30 (21600..95400), Sunday runs 06:00..23:00 (21600..82800).
	fallDay, _ := madridClock(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).UnixMilli())
	seedWindow(fallDay-1, &ServiceWindow{StartSec: 6 * 3600, EndSec: 26*3600 + 30*60})
	seedWindow(fallDay, &ServiceWindow{StartSec: 6 * 3600, EndSec: 23 * 3600})

	cases := []struct {
		name string
		utc  time.Time
		want bool
	}{
		{"spring 00:30 CET covered by yesterday overnight", time.Date(2026, 3, 28, 23, 30, 0, 0, time.UTC), true},
		{"spring 01:30 CET exact yesterday overnight end", time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC), true},
		{"spring 03:00 CEST after overnight end and before 06:00", time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), false},
		{"spring 06:00 CEST today start", time.Date(2026, 3, 29, 4, 0, 0, 0, time.UTC), true},
		{"fall-back 00:30 CEST covered by yesterday overnight", time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC), true},
		{"fall-back first 02:30 CEST covered by yesterday 26:30", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), true},
		{"fall-back second 02:30 CET covered by yesterday 26:30", time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), true},
		{"fall-back 03:30 CET outside service", time.Date(2026, 10, 25, 2, 30, 0, 0, time.UTC), false},
		{"fall-back 06:00 CET today start", time.Date(2026, 10, 25, 5, 0, 0, 0, time.UTC), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dayNum, sec := madridClock(tc.utc.UnixMilli())
			if got := inService(syntheticLine, dayNum, sec); got != tc.want {
				t.Errorf("inService(%s -> day=%d sec=%d) = %v, want %v",
					tc.utc.Format(time.RFC3339), dayNum, sec, got, tc.want)
			}
		})
	}
}
