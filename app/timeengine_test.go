package main

import (
	"math"
	"testing"
	"time"
)

func TestTimeEngineMadridWallClockAndMidnightRollover(t *testing.T) {
	// 2026-01-15T23:30:45Z is 2026-01-16 00:30:45 CET (+1) in Europe/Madrid.
	winterRolloverMs := time.Date(2026, 1, 15, 23, 30, 45, 0, time.UTC).UnixMilli()
	nt := getNetworkTime(winterRolloverMs)
	if nt.Year != 2026 || nt.Month != 0 || nt.Month1 != 1 || nt.Day != 16 {
		t.Fatalf("winter rollover date = %04d-%02d-%02d (month0=%d), want 2026-01-16 (month0=0)", nt.Year, nt.Month1, nt.Day, nt.Month)
	}
	if nt.Hour != 0 || nt.Minute != 30 || nt.Second != 45 {
		t.Fatalf("winter rollover time = %02d:%02d:%02d, want 00:30:45", nt.Hour, nt.Minute, nt.Second)
	}
	if nt.CurrentSec != 30*60+45 {
		t.Fatalf("winter rollover CurrentSec = %d, want %d", nt.CurrentSec, 30*60+45)
	}
	if nt.DateStr != "20260116" || nt.TimeStr != "00:30" {
		t.Fatalf("winter rollover DateStr=%q TimeStr=%q, want 20260116 / 00:30", nt.DateStr, nt.TimeStr)
	}
	// 2026-01-16 is a Friday (5).
	if nt.DayOfWeek != 5 {
		t.Fatalf("winter rollover DayOfWeek = %d, want 5 (Friday)", nt.DayOfWeek)
	}

	// 2026-08-01T22:15:00Z is 2026-08-02 00:15:00 CEST (+2) in Europe/Madrid (Sunday).
	summerRolloverMs := time.Date(2026, 8, 1, 22, 15, 0, 0, time.UTC).UnixMilli()
	dc := getDateComponents(summerRolloverMs)
	if dc.DateStr != "20260802" || dc.MMDD != "0802" || dc.TimeStr != "00:15" {
		t.Fatalf("summer rollover DateStr=%q MMDD=%q TimeStr=%q, want 20260802 / 0802 / 00:15", dc.DateStr, dc.MMDD, dc.TimeStr)
	}
	if !dc.IsSunday || !dc.IsWeekend || dc.IsSaturday || dc.IsWeekday || !dc.IsAugust {
		t.Fatalf("summer rollover flags unexpected: %+v", dc)
	}

	info := serviceCalendarInfoBase(summerRolloverMs)
	if info.Str("dayType") != "sunday" || info.Str("name") != "Diumenge" || info.Str("dateFormatted") != "02/08/2026" {
		t.Fatalf("serviceCalendarInfoBase(Sunday) = %s", toJSON(info))
	}

	satMs := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	satInfo := serviceCalendarInfoBase(satMs)
	if satInfo.Str("dayType") != "saturday" || satInfo.Str("name") != "Dissabte" || !satInfo.Bool("isWeekend") {
		t.Fatalf("serviceCalendarInfoBase(Saturday) = %s", toJSON(satInfo))
	}

	wkInfo := serviceCalendarInfoBase(winterRolloverMs)
	if wkInfo.Str("dayType") != "weekday" || wkInfo.Str("name") != "Feiner" || wkInfo.Bool("isWeekend") {
		t.Fatalf("serviceCalendarInfoBase(Friday) = %s", toJSON(wkInfo))
	}
}

func TestLocalTimeToUtcDateAndDSTTransitions(t *testing.T) {
	// Standard winter time (CET = UTC+1): 2026-01-15 10:30:00 Madrid -> 09:30:00 UTC.
	gotWinter := localTimeToUtcDate(2026, 0, 15, 10, 30, 0)
	wantWinter := time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC).UnixMilli()
	if gotWinter != wantWinter {
		t.Fatalf("winter localTimeToUtcDate = %d (%s), want %d (%s)", gotWinter, isoString(gotWinter), wantWinter, isoString(wantWinter))
	}

	// Standard summer time (CEST = UTC+2): 2026-07-15 10:30:00 Madrid -> 08:30:00 UTC.
	gotSummer := localTimeToUtcDate(2026, 6, 15, 10, 30, 0)
	wantSummer := time.Date(2026, 7, 15, 8, 30, 0, 0, time.UTC).UnixMilli()
	if gotSummer != wantSummer {
		t.Fatalf("summer localTimeToUtcDate = %d (%s), want %d (%s)", gotSummer, isoString(gotSummer), wantSummer, isoString(wantSummer))
	}

	// Spring-forward DST transition on 2026-03-29 (clocks jump 02:00 CET -> 03:00 CEST).
	beforeSpring := localTimeToUtcDate(2026, 2, 29, 1, 59, 0)
	wantBeforeSpring := time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC).UnixMilli()
	if beforeSpring != wantBeforeSpring {
		t.Fatalf("before spring DST = %s, want %s", isoString(beforeSpring), isoString(wantBeforeSpring))
	}
	afterSpring := localTimeToUtcDate(2026, 2, 29, 3, 0, 0)
	wantAfterSpring := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC).UnixMilli()
	if afterSpring != wantAfterSpring {
		t.Fatalf("after spring DST = %s, want %s", isoString(afterSpring), isoString(wantAfterSpring))
	}
	if afterSpring-beforeSpring != 60*1000 {
		t.Fatalf("spring-forward 01:59 -> 03:00 delta = %d ms, want 60000 ms", afterSpring-beforeSpring)
	}

	// Nonexistent spring-forward time 2026-03-29 02:30:00 must match the 5-step
	// fixed-point JS algorithm (oscillates 00:30Z <-> 01:30Z, landing on 00:30Z = 01:30 CET).
	gapMs := localTimeToUtcDate(2026, 2, 29, 2, 30, 0)
	wantGapMs := time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC).UnixMilli()
	if gapMs != wantGapMs {
		t.Fatalf("spring-forward gap instant = %s, want %s", isoString(gapMs), isoString(wantGapMs))
	}

	// Fall-back DST transition on 2026-10-25 (03:00 CEST -> 02:00 CET).
	beforeFall := localTimeToUtcDate(2026, 9, 25, 1, 30, 0)
	wantBeforeFall := time.Date(2026, 10, 24, 23, 30, 0, 0, time.UTC).UnixMilli()
	if beforeFall != wantBeforeFall {
		t.Fatalf("before fall DST = %s, want %s", isoString(beforeFall), isoString(wantBeforeFall))
	}
	afterFall := localTimeToUtcDate(2026, 9, 25, 3, 30, 0)
	wantAfterFall := time.Date(2026, 10, 25, 2, 30, 0, 0, time.UTC).UnixMilli()
	if afterFall != wantAfterFall {
		t.Fatalf("after fall DST = %s, want %s", isoString(afterFall), isoString(wantAfterFall))
	}
	// 01:30 CEST to 03:30 CET is 3 real hours (10,800,000 ms).
	if afterFall-beforeFall != 3*3600*1000 {
		t.Fatalf("fall-back 01:30 -> 03:30 delta = %d ms, want 10800000 ms", afterFall-beforeFall)
	}
	// Ambiguous 02:30 must resolve to a valid 02:30 wall clock on 2026-10-25.
	ambMs := localTimeToUtcDate(2026, 9, 25, 2, 30, 0)
	ambWall := madridTime(ambMs)
	if ambWall.Year() != 2026 || ambWall.Month() != 10 || ambWall.Day() != 25 || ambWall.Hour() != 2 || ambWall.Minute() != 30 {
		t.Fatalf("ambiguous fall-back 02:30 resolved to %v, want 2026-10-25 02:30", ambWall)
	}
}

func TestFormatTimeToTimezone(t *testing.T) {
	if got := formatTimeToTimezone(0, false); got != "--:--" {
		t.Fatalf("formatTimeToTimezone(ok=false) = %q, want --:--", got)
	}
	// Pre-2000 UTC timestamps must return "--:--".
	pre2000 := time.Date(1999, 12, 31, 23, 59, 59, 0, time.UTC).UnixMilli()
	if got := formatTimeToTimezone(pre2000, true); got != "--:--" {
		t.Fatalf("formatTimeToTimezone(1999-12-31T23:59:59Z) = %q, want --:--", got)
	}
	epoch := int64(0)
	if got := formatTimeToTimezone(epoch, true); got != "--:--" {
		t.Fatalf("formatTimeToTimezone(epoch 1970) = %q, want --:--", got)
	}

	// Year 2000 boundary: 2000-01-01T00:00:00Z is 01:00 in Europe/Madrid (CET).
	y2k := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	if got := formatTimeToTimezone(y2k, true); got != "01:00" {
		t.Fatalf("formatTimeToTimezone(2000-01-01T00:00:00Z) = %q, want 01:00", got)
	}

	// Summer time (CEST = UTC+2).
	summer := time.Date(2026, 7, 15, 22, 5, 0, 0, time.UTC).UnixMilli()
	if got := formatTimeToTimezone(summer, true); got != "00:05" {
		t.Fatalf("formatTimeToTimezone(summer rollover) = %q, want 00:05", got)
	}
}

func TestParseDateJSUTCvsLocal(t *testing.T) {
	// Date-only forms are parsed as UTC midnight.
	msDateOnly, ok := parseDateJS("2026-07-15")
	if !ok {
		t.Fatal("parseDateJS(date-only) returned ok=false")
	}
	wantDateOnly := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC).UnixMilli()
	if msDateOnly != wantDateOnly {
		t.Fatalf("parseDateJS(2026-07-15) = %s, want %s", isoString(msDateOnly), isoString(wantDateOnly))
	}

	// Date-time without offset is parsed as Europe/Madrid local time.
	msLocalSummer, ok := parseDateJS("2026-07-15T10:30:00")
	if !ok {
		t.Fatal("parseDateJS(local summer) returned ok=false")
	}
	wantLocalSummer := time.Date(2026, 7, 15, 8, 30, 0, 0, time.UTC).UnixMilli()
	if msLocalSummer != wantLocalSummer {
		t.Fatalf("parseDateJS(2026-07-15T10:30:00) = %s, want %s", isoString(msLocalSummer), isoString(wantLocalSummer))
	}

	// Space-separated date-time without offset is also local Madrid time (winter CET = UTC+1).
	msLocalWinter, ok := parseDateJS("2026-01-15 10:30")
	if !ok {
		t.Fatal("parseDateJS(local winter space) returned ok=false")
	}
	wantLocalWinter := time.Date(2026, 1, 15, 9, 30, 0, 0, time.UTC).UnixMilli()
	if msLocalWinter != wantLocalWinter {
		t.Fatalf("parseDateJS(2026-01-15 10:30) = %s, want %s", isoString(msLocalWinter), isoString(wantLocalWinter))
	}

	// Explicit UTC Z and numeric offsets are respected verbatim.
	msUTC, ok := parseDateJS("2026-07-15T10:30:00Z")
	if !ok || msUTC != time.Date(2026, 7, 15, 10, 30, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("parseDateJS(Z) = (%d, %v), unexpected", msUTC, ok)
	}
	if msUTC-msLocalSummer != 2*3600*1000 {
		t.Fatalf("expected 2h offset between Z and local CEST, got %d ms", msUTC-msLocalSummer)
	}

	msOffset, ok := parseDateJS("2026-07-15T10:30:00+02:00")
	if !ok || msOffset != msLocalSummer {
		t.Fatalf("parseDateJS(+02:00) = (%d, %v), want %d", msOffset, ok, msLocalSummer)
	}

	// Invalid / empty inputs return ok=false.
	for _, bad := range []string{"", "   ", "not-a-date", "24/09/2026, 12:05:00"} {
		if _, ok := parseDateJS(bad); ok {
			t.Fatalf("parseDateJS(%q) = ok=true, want false", bad)
		}
	}
}

func TestTimeStringHelpers(t *testing.T) {
	if got := timeStringToMinutes("08:30"); got != 510 {
		t.Fatalf("timeStringToMinutes(08:30) = %v, want 510", got)
	}
	if got := timeStringToMinutes(""); got != 0 {
		t.Fatalf("timeStringToMinutes('') = %v, want 0", got)
	}
	if got := timeStringToSeconds("01:02:03"); got != 3723 {
		t.Fatalf("timeStringToSeconds(01:02:03) = %v, want 3723", got)
	}
	if got := minutesToTimeString(25*60 + 5); got != "25:05" {
		t.Fatalf("minutesToTimeString(1505) = %q, want 25:05", got)
	}
	if got := minutesToTimeString(math.NaN()); got != "00:00" {
		t.Fatalf("minutesToTimeString(NaN) = %q, want 00:00", got)
	}
	if got := secondsToTimeString(25*3600 + 61); got != "01:01:01" {
		t.Fatalf("secondsToTimeString(90061) = %q, want 01:01:01", got)
	}
}
