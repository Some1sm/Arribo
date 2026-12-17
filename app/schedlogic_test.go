package main

import (
	"math"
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

func TestComputeDelayStatus(t *testing.T) {
	cases := []struct {
		name           string
		delayMinutes   any
		isRealTime     bool
		opt            *Obj
		wantDelay      float64
		wantStatus     string
		wantBadge      string
		wantFormatted  string
		wantComparison string
	}{
		{
			name:           "nil options realtime on_time",
			delayMinutes:   0.4,
			isRealTime:     true,
			opt:            nil,
			wantDelay:      0,
			wantStatus:     "on_time",
			wantBadge:      "Puntual",
			wantFormatted:  "Puntual",
			wantComparison: "Temps real (Puntual)",
		},
		{
			name:           "nil options non-realtime scheduled",
			delayMinutes:   nil,
			isRealTime:     false,
			opt:            nil,
			wantDelay:      0,
			wantStatus:     "scheduled",
			wantBadge:      "Horari teòric",
			wantFormatted:  "Horari teòric",
			wantComparison: "Horari teòric",
		},
		{
			name:           "NaN delayMinutes defaults to 0 with punctualStyle long",
			delayMinutes:   math.NaN(),
			isRealTime:     true,
			opt:            O("punctualStyle", "long", "scheduledTime", "08:30"),
			wantDelay:      0,
			wantStatus:     "on_time",
			wantBadge:      "A l'hora (Puntual)",
			wantFormatted:  "Puntual",
			wantComparison: "Teòric: 08:30 (A l'hora (Puntual))",
		},
		{
			name:           "custom thresholdDelayMinutes marks delayed",
			delayMinutes:   4.0,
			isRealTime:     true,
			opt:            O("thresholdDelayMinutes", 4.0, "agency", "Mataró Bus", "realtimeTime", "08:34"),
			wantDelay:      4,
			wantStatus:     "delayed",
			wantBadge:      "+4 min retard",
			wantFormatted:  "+4 min retard",
			wantComparison: "Temps real Mataró Bus (08:34)",
		},
		{
			name:           "custom thresholdEarlyMinutes keeps -1 on_time",
			delayMinutes:   -1.0,
			isRealTime:     true,
			opt:            O("thresholdEarlyMinutes", -3.0, "realtimeTime", "08:29"),
			wantDelay:      -1,
			wantStatus:     "on_time",
			wantBadge:      "Puntual",
			wantFormatted:  "Puntual",
			wantComparison: "Temps real (08:29)",
		},
		{
			name:           "custom thresholdEarlyMinutes marks early",
			delayMinutes:   -3.0,
			isRealTime:     true,
			opt:            O("thresholdEarlyMinutes", -3.0),
			wantDelay:      -3,
			wantStatus:     "early",
			wantBadge:      "3 min avançat",
			wantFormatted:  "3 min avançat",
			wantComparison: "Temps real (3 min avançat)",
		},
		{
			name:           "isRegulating with terminal name and distinct originDepartureTime",
			delayMinutes:   1.0,
			isRealTime:     true,
			opt:            O("isRegulating", true, "originTerminalName", "Hospital", "scheduledTime", "09:15", "originDepartureTime", "09:00"),
			wantDelay:      1,
			wantStatus:     "regulating",
			wantBadge:      "⏱️ Regulant a Hospital",
			wantFormatted:  "Regulant a Hospital",
			wantComparison: "Horari teòric: 09:15 • Regulant a Hospital (sortida: 09:00)",
		},
		{
			name:           "isTerminalLayover without terminal name and same scheduled/dep",
			delayMinutes:   0.0,
			isRealTime:     false,
			opt:            O("isTerminalLayover", true, "scheduledTime", "09:00"),
			wantDelay:      0,
			wantStatus:     "regulating",
			wantBadge:      "⏱️ Regulació",
			wantFormatted:  "Regulant a capçalera",
			wantComparison: "Regulant a capçalera (Sortida: 09:00)",
		},
		{
			name:           "delayStatus regulating with custom badge and no scheduledTime",
			delayMinutes:   2.0,
			isRealTime:     true,
			opt:            O("delayStatus", "regulating", "delayBadgeText", "Custom Reg"),
			wantDelay:      2,
			wantStatus:     "regulating",
			wantBadge:      "Custom Reg",
			wantFormatted:  "Regulant a capçalera",
			wantComparison: "Regulant a capçalera",
		},
		{
			name:           "isPassed without scheduledTime",
			delayMinutes:   5.0,
			isRealTime:     true,
			opt:            O("isPassed", true),
			wantDelay:      0,
			wantStatus:     "passed",
			wantBadge:      "Passat ✓",
			wantFormatted:  "Passat ✓",
			wantComparison: "Passat ✓",
		},
		{
			name:           "isPassed with scheduledTime",
			delayMinutes:   5.0,
			isRealTime:     true,
			opt:            O("isPassed", true, "scheduledTime", "07:45"),
			wantDelay:      0,
			wantStatus:     "passed",
			wantBadge:      "Passat ✓",
			wantFormatted:  "Passat ✓",
			wantComparison: "Horari teòric: 07:45",
		},
		{
			name:           "isFirstOfDay bus with scheduledTime",
			delayMinutes:   0.0,
			isRealTime:     false,
			opt:            O("isFirstOfDay", true, "scheduledTime", "05:25"),
			wantDelay:      0,
			wantStatus:     "scheduled",
			wantBadge:      "🌅 1r Servei del matí",
			wantFormatted:  "🌅 1r Servei del matí",
			wantComparison: "📅 Pas teòric previst demà a les 05:25",
		},
		{
			name:           "isNextService train without scheduledTime",
			delayMinutes:   0.0,
			isRealTime:     false,
			opt:            O("isNextService", true, "isTrain", true),
			wantDelay:      0,
			wantStatus:     "scheduled",
			wantBadge:      "🌅 1r Tren del matí",
			wantFormatted:  "🌅 1r Tren del matí",
			wantComparison: "🌅 1r Tren del matí",
		},
		{
			name:           "isEstimated late with scheduledTime and default badge",
			delayMinutes:   3.6,
			isRealTime:     false,
			opt:            O("isEstimated", true, "scheduledTime", "10:15"),
			wantDelay:      4,
			wantStatus:     "estimated",
			wantBadge:      "⚡ En ruta",
			wantFormatted:  "+4 min retard",
			wantComparison: "Teòric: 10:15 (+4 min retard)",
		},
		{
			name:           "isEstimated punctual without scheduledTime and custom badgeText",
			delayMinutes:   0.0,
			isRealTime:     false,
			opt:            O("isEstimated", true, "badgeText", "⚡ Estimat"),
			wantDelay:      0,
			wantStatus:     "estimated",
			wantBadge:      "⚡ Estimat",
			wantFormatted:  "Puntual",
			wantComparison: "⚡ Estimació en ruta",
		},
		{
			name:           "plain scheduled with scheduledTime",
			delayMinutes:   0.0,
			isRealTime:     false,
			opt:            O("scheduledTime", "11:00"),
			wantDelay:      0,
			wantStatus:     "scheduled",
			wantBadge:      "Horari teòric",
			wantFormatted:  "Horari teòric",
			wantComparison: "Horari teòric: 11:00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeDelayStatus(tc.delayMinutes, tc.isRealTime, tc.opt)
			if got.Num("delayMinutes") != tc.wantDelay || got.Num("delayMins") != tc.wantDelay {
				t.Errorf("delayMinutes/delayMins = (%v, %v), want %v", got.Get("delayMinutes"), got.Get("delayMins"), tc.wantDelay)
			}
			if got.Str("delayStatus") != tc.wantStatus {
				t.Errorf("delayStatus = %q, want %q", got.Str("delayStatus"), tc.wantStatus)
			}
			if got.Str("delayBadgeText") != tc.wantBadge {
				t.Errorf("delayBadgeText = %q, want %q", got.Str("delayBadgeText"), tc.wantBadge)
			}
			if got.Str("delayFormatted") != tc.wantFormatted {
				t.Errorf("delayFormatted = %q, want %q", got.Str("delayFormatted"), tc.wantFormatted)
			}
			if got.Str("comparisonText") != tc.wantComparison {
				t.Errorf("comparisonText = %q, want %q", got.Str("comparisonText"), tc.wantComparison)
			}
		})
	}
}

func TestJsSubstring(t *testing.T) {
	cases := []struct {
		name       string
		s          string
		start, end int
		want       string
	}{
		{name: "normal range", s: "08:30:45", start: 0, end: 5, want: "08:30"},
		{name: "end exceeds length clamped", s: "08:30", start: 3, end: 20, want: "30"},
		{name: "start exceeds length clamped and swapped", s: "08:30", start: 20, end: 2, want: ":30"},
		{name: "swapped in-bounds start > end", s: "08:30:45", start: 5, end: 2, want: ":30"},
		{name: "both exceed length", s: "08:30", start: 10, end: 20, want: ""},
		{name: "equal bounds", s: "08:30", start: 3, end: 3, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsSubstring(tc.s, tc.start, tc.end); got != tc.want {
				t.Errorf("jsSubstring(%q, %d, %d) = %q, want %q", tc.s, tc.start, tc.end, got, tc.want)
			}
		})
	}
}

func TestFormatCountdownStatus(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{name: "nil", in: nil, want: "--:--"},
		{name: "undefined", in: Undefined, want: "--:--"},
		{name: "NaN", in: math.NaN(), want: "--:--"},
		{name: "positive infinity", in: math.Inf(1), want: "--:--"},
		{name: "zero is Imminent", in: 0.0, want: "Imminent"},
		{name: "negative is Imminent", in: -2.0, want: "Imminent"},
		{name: "one minute", in: 1.0, want: "1 min"},
		{name: "multiple minutes", in: 7.0, want: "7 min"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatCountdownStatus(tc.in); got != tc.want {
				t.Errorf("formatCountdownStatus(%#v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMatchTripStart(t *testing.T) {
	stops := []*SchedStop{
		{ID: "S1", Seq: 1, Name: "Terminal Nord", Raw: O("seq", 1.0)},
		{ID: "S2", Seq: 2, Name: "Placa Centre", Raw: O("seq", 2.0)},
		{ID: "S3", Seq: 3, Name: "Estacio Sud", Raw: O("seq", 3.0)},
	}
	grid := &schedGrid{
		keys: []string{"1", "2", "3"},
		lines: map[string]*SchedLine{
			// Line 1: DayTrips with a normal trip and a short-turn starting at S2.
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
								{S: []float64{8 * 3600, 8*3600 + 300, 8*3600 + 600}},     // 08:00 -> 08:05 -> 08:10
								{S: []float64{math.NaN(), 8*3600 + 1800, 8*3600 + 2100}}, // short-turn from S2 at 08:30 -> S3 at 08:35
							},
						},
					},
				},
			},
			// Line 2: Two distinct trips passing S3 in the same minute (09:10:00 and 09:10:30).
			"2": {
				LineID:  "2",
				DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID:       "0",
						Stops:       stops,
						HasDayTrips: true,
						DayTrips: map[string][]tripRow{
							"weekday": {
								{S: []float64{9 * 3600, 9*3600 + 300, 9*3600 + 600}},    // starts 09:00, passes S3 09:10:00
								{S: []float64{9*3600 + 60, 9*3600 + 360, 9*3600 + 630}}, // starts 09:01, passes S3 09:10:30
							},
						},
					},
				},
			},
			// Line 3: Legacy Departures + StopTravelSecMap (no DayTrips) -> exercises OriginSec fallback.
			"3": {
				LineID:  "3",
				DirKeys: []string{"0"},
				Directions: map[string]*SchedDirection{
					"0": {
						DirID:            "0",
						Stops:            stops,
						Schedules:        map[string][]string{"weekday": {"10:00", "10:30"}},
						HasStopTravelMap: true,
						StopTravelSecMap: O("S1", 0.0, "S2", 300.0, "S3", 600.0),
					},
				},
			},
		},
	}
	withSyntheticSchedules(t, map[string]*schedGrid{"winter": grid, "summer": grid}, []string{"winter", "summer"}, O(), grid)

	// Wednesday 2026-11-25 in Europe/Madrid (CET = UTC+1).
	atMadrid := func(h, m int) float64 {
		return float64(time.Date(2026, 11, 25, h, m, 0, 0, madrid).UnixMilli())
	}

	cases := []struct {
		name          string
		args          MatchArgs
		wantMatched   bool
		wantReason    string
		wantStartTime string
		wantStartStop string
	}{
		{
			name:        "nil delay rejected",
			args:        MatchArgs{LineID: "1", Direction: "0", ToSeq: 3.0, DelayMins: nil, At: atMadrid(8, 12)},
			wantMatched: false,
			wantReason:  "no reported delay",
		},
		{
			name:        "empty string delay rejected",
			args:        MatchArgs{LineID: "1", Direction: "0", ToSeq: 3.0, DelayMins: "", At: atMadrid(8, 12)},
			wantMatched: false,
			wantReason:  "no reported delay",
		},
		{
			name:        "NaN delay rejected",
			args:        MatchArgs{LineID: "1", Direction: "0", ToSeq: 3.0, DelayMins: math.NaN(), At: atMadrid(8, 12)},
			wantMatched: false,
			wantReason:  "no reported delay",
		},
		{
			name:        "missing lineId propagates matchTrip failure",
			args:        MatchArgs{LineID: "", Direction: "0", ToSeq: 3.0, DelayMins: 2.0, At: atMadrid(8, 12)},
			wantMatched: false,
			wantReason:  "no lineId",
		},
		{
			name:          "normal DayTrips match",
			args:          MatchArgs{LineID: "1", Direction: "0", ToSeq: 3.0, DelayMins: 2.0, At: atMadrid(8, 12)},
			wantMatched:   true,
			wantStartTime: "08:00",
			wantStartStop: "S1",
		},
		{
			name:          "short-turn DayTrips match starts at S2",
			args:          MatchArgs{LineID: "1", Direction: "0", ToSeq: 3.0, DelayMins: 1.0, At: atMadrid(8, 36)},
			wantMatched:   true,
			wantStartTime: "08:30",
			wantStartStop: "S2",
		},
		{
			name:        "two trips pass stop in same minute",
			args:        MatchArgs{LineID: "2", Direction: "0", ToSeq: 3.0, DelayMins: 0.0, At: atMadrid(9, 10)},
			wantMatched: false,
			wantReason:  "two trips pass the stop in that minute",
		},
		{
			name:          "OriginSec fallback when DayTrips empty",
			args:          MatchArgs{LineID: "3", Direction: "0", ToSeq: 3.0, DelayMins: 1.0, At: atMadrid(10, 11)},
			wantMatched:   true,
			wantStartTime: "10:00",
			wantStartStop: "S1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := matchTripStart(tc.args)
			if got.Bool("matched") != tc.wantMatched {
				t.Fatalf("matchTripStart() matched=%v (reason=%q), want %v (reason=%q)",
					got.Bool("matched"), got.Str("reason"), tc.wantMatched, tc.wantReason)
			}
			if !tc.wantMatched {
				if got.Str("reason") != tc.wantReason {
					t.Errorf("reason = %q, want %q", got.Str("reason"), tc.wantReason)
				}
				return
			}
			if got.Str("startTime") != tc.wantStartTime || got.Str("startStopId") != tc.wantStartStop {
				t.Errorf("start = (%q, %q), want (%q, %q)",
					got.Str("startTime"), got.Str("startStopId"), tc.wantStartTime, tc.wantStartStop)
			}
		})
	}
}
