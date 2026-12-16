package main

import (
	"math"
	"testing"
	"time"
)

func TestTimeStringToMinutes(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"", 0},
		{"00:00", 0},
		{"08:30", 510},
		{"08:30:45", 510},
		{"24:00:00", 1440},
		{"25:15:30", 1515},
		{"02", 120},
		{"invalid", 0},
		{"bad:time", 0},
	}
	for _, tc := range cases {
		if got := timeStringToMinutes(tc.in); got != tc.want {
			t.Errorf("timeStringToMinutes(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMinutesToTimeString(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want string
	}{
		{"zero", 0, "00:00"},
		{"morning", 90, "01:30"},
		{"post-midnight", 1515, "25:15"},
		{"negative clamped", -15, "00:00"},
		{"nan clamped", math.NaN(), "00:00"},
		{"fractional rounds up", 59.6, "01:00"},
		{"fractional rounds down", 59.4, "00:59"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := minutesToTimeString(tc.in); got != tc.want {
				t.Errorf("minutesToTimeString(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestServiceCalendarInfoBase(t *testing.T) {
	cases := []struct {
		name      string
		utc       time.Time
		dayType   string
		label     string
		isWeekend bool
		formatted string
	}{
		{
			name:      "weekday",
			utc:       time.Date(2026, 3, 25, 10, 0, 0, 0, time.UTC),
			dayType:   "weekday",
			label:     "Feiner",
			isWeekend: false,
			formatted: "25/03/2026",
		},
		{
			name:      "saturday",
			utc:       time.Date(2026, 3, 28, 10, 0, 0, 0, time.UTC),
			dayType:   "saturday",
			label:     "Dissabte",
			isWeekend: true,
			formatted: "28/03/2026",
		},
		{
			name:      "sunday spring-forward",
			utc:       time.Date(2026, 3, 29, 10, 0, 0, 0, time.UTC),
			dayType:   "sunday",
			label:     "Diumenge",
			isWeekend: true,
			formatted: "29/03/2026",
		},
		{
			name:      "utc saturday night is madrid sunday",
			utc:       time.Date(2026, 3, 28, 23, 30, 0, 0, time.UTC),
			dayType:   "sunday",
			label:     "Diumenge",
			isWeekend: true,
			formatted: "29/03/2026",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := serviceCalendarInfoBase(tc.utc.UnixMilli())
			if got.Str("serviceId") != tc.dayType || got.Str("dayType") != tc.dayType {
				t.Errorf("serviceId/dayType = (%q, %q), want %q", got.Str("serviceId"), got.Str("dayType"), tc.dayType)
			}
			if got.Str("name") != tc.label || got.Str("calendarTag") != tc.label {
				t.Errorf("name/calendarTag = (%q, %q), want %q", got.Str("name"), got.Str("calendarTag"), tc.label)
			}
			if got.Bool("isWeekend") != tc.isWeekend {
				t.Errorf("isWeekend = %v, want %v", got.Bool("isWeekend"), tc.isWeekend)
			}
			if got.Str("dateFormatted") != tc.formatted {
				t.Errorf("dateFormatted = %q, want %q", got.Str("dateFormatted"), tc.formatted)
			}
		})
	}
}

func TestLocalTimeToUtcDateDST(t *testing.T) {
	cases := []struct {
		name           string
		y, mon, d      int // mon is 0-indexed
		h, mi, s       int
		wantUTC        time.Time
		wantMadridHour int
		wantMadridMin  int
	}{
		{
			name:           "winter CET",
			y:              2026,
			mon:            0,
			d:              15,
			h:              12,
			mi:             0,
			s:              0,
			wantUTC:        time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC),
			wantMadridHour: 12,
			wantMadridMin:  0,
		},
		{
			name:           "summer CEST",
			y:              2026,
			mon:            6,
			d:              15,
			h:              12,
			mi:             0,
			s:              0,
			wantUTC:        time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC),
			wantMadridHour: 12,
			wantMadridMin:  0,
		},
		{
			// Five-step fixed-point oscillation on nonexistent 02:30:
			// 02:30Z -> 00:30Z -> 01:30Z -> 00:30Z -> 01:30Z -> 00:30Z (01:30 CET).
			name:           "spring-forward nonexistent 02:30",
			y:              2026,
			mon:            2,
			d:              29,
			h:              2,
			mi:             30,
			s:              0,
			wantUTC:        time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC),
			wantMadridHour: 1,
			wantMadridMin:  30,
		},
		{
			// Converges in one step to 01:30Z (the second 02:30, CET).
			name:           "fall-back ambiguous 02:30",
			y:              2026,
			mon:            9,
			d:              25,
			h:              2,
			mi:             30,
			s:              0,
			wantUTC:        time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC),
			wantMadridHour: 2,
			wantMadridMin:  30,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := localTimeToUtcDate(tc.y, tc.mon, tc.d, tc.h, tc.mi, tc.s)
			if got != tc.wantUTC.UnixMilli() {
				t.Errorf("localTimeToUtcDate = %v (%s), want %v (%s)",
					got, time.UnixMilli(got).UTC().Format(time.RFC3339),
					tc.wantUTC.UnixMilli(), tc.wantUTC.Format(time.RFC3339))
			}
			mt := madridTime(got)
			if mt.Hour() != tc.wantMadridHour || mt.Minute() != tc.wantMadridMin {
				t.Errorf("madridTime = %02d:%02d, want %02d:%02d", mt.Hour(), mt.Minute(), tc.wantMadridHour, tc.wantMadridMin)
			}
		})
	}
}

func TestParseDateJS(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		want   time.Time
		wantOK bool
	}{
		{
			name:   "date-only YYYY-MM-DD is UTC",
			in:     "2026-03-29",
			want:   time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "date-only YYYY-MM is UTC",
			in:     "2026-10",
			want:   time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "date-only YYYY is UTC",
			in:     "2026",
			want:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "zone-less local CET HH:MM",
			in:     "2026-01-15T12:30",
			want:   time.Date(2026, 1, 15, 11, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "zone-less local CEST space separator",
			in:     "2026-07-15 12:30:45",
			want:   time.Date(2026, 7, 15, 10, 30, 45, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "zone-less local CEST fractional seconds",
			in:     "2026-07-15T12:30:45.250",
			want:   time.Date(2026, 7, 15, 10, 30, 45, 250*int(time.Millisecond), time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit Z",
			in:     "2026-03-29T01:30:00Z",
			want:   time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit lowercase z",
			in:     "2026-03-29T01:30:00z",
			want:   time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit CEST offset on fall-back",
			in:     "2026-10-25T02:30:00+02:00",
			want:   time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit CET offset on fall-back",
			in:     "2026-10-25T02:30:00+01:00",
			want:   time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit Z without seconds",
			in:     "2026-10-25T02:30Z",
			want:   time.Date(2026, 10, 25, 2, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "explicit compact offset",
			in:     "2026-10-25T02:30:00+0100",
			want:   time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC),
			wantOK: true,
		},
		{
			name:   "empty string",
			in:     "",
			wantOK: false,
		},
		{
			name:   "whitespace only",
			in:     "   ",
			wantOK: false,
		},
		{
			name:   "unparseable text",
			in:     "not-a-date",
			wantOK: false,
		},
		{
			name:   "invalid zone-less timestamp",
			in:     "2026-03-29T99:99",
			wantOK: false,
		},
		{
			name:   "invalid offset timestamp",
			in:     "2026-03-29T12:00:00+99:99",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseDateJS(tc.in)
			if ok != tc.wantOK {
				t.Fatalf("parseDateJS(%q) ok = %v, want %v (got=%d)", tc.in, ok, tc.wantOK, got)
			}
			if tc.wantOK && got != tc.want.UnixMilli() {
				t.Errorf("parseDateJS(%q) = %d (%s), want %d (%s)",
					tc.in, got, time.UnixMilli(got).UTC().Format(time.RFC3339Nano),
					tc.want.UnixMilli(), tc.want.Format(time.RFC3339Nano))
			}
		})
	}
}
