package main

import (
	"testing"
	"time"
)

func TestHolidays2027LocalCoverage(t *testing.T) {
	prevData := holidaysData
	prevSummer := summerWindows

	holidayCacheM.Lock()
	holidayCache = map[int]map[string]bool{}
	regionalHolidayCache = map[int]map[string]bool{}
	holidayCacheM.Unlock()

	loadHolidays("../src/data/holidays.json")
	t.Cleanup(func() {
		holidaysData = prevData
		summerWindows = prevSummer
		holidayCacheM.Lock()
		holidayCache = map[int]map[string]bool{}
		regionalHolidayCache = map[int]map[string]bool{}
		holidayCacheM.Unlock()
	})

	status := holidayYearStatus(2027)
	if !status.regionalKnown || !status.localKnown || !status.known {
		t.Fatalf("holidayYearStatus(2027) = %+v, want regionalKnown=true localKnown=true known=true", status)
	}

	dec2026 := time.Date(2026, time.December, 16, 12, 0, 0, 0, madrid).UnixMilli()
	cov := getHolidayCoverage(dec2026)
	if got := cov.Get("known"); got != true {
		t.Fatalf("getHolidayCoverage(2026-12-16).known = %v, want true", got)
	}
	if got := cov.Get("warning"); got != nil {
		t.Fatalf("getHolidayCoverage(2026-12-16).warning = %v, want nil", got)
	}

	cases := []struct {
		date  string
		month time.Month
		day   int
		name  string
	}{
		{date: "2027-05-17", month: time.May, day: 17, name: "Fira a Mataró"},
		{date: "2027-07-27", month: time.July, day: 27, name: "Festa major de Les Santes"},
	}

	for _, tc := range cases {
		ms := time.Date(2027, tc.month, tc.day, 12, 0, 0, 0, madrid).UnixMilli()
		if !isHoliday(ms) {
			t.Errorf("isHoliday(%s) = false, want true", tc.date)
		}
		if isRegionalHoliday(ms) {
			t.Errorf("isRegionalHoliday(%s) = true, want false", tc.date)
		}
		info := holidayInfo(ms)
		if info == nil {
			t.Fatalf("holidayInfo(%s) = nil, want local holiday info", tc.date)
		}
		if got := info.Get("date"); got != tc.date {
			t.Errorf("holidayInfo(%s).date = %v, want %q", tc.date, got, tc.date)
		}
		if got := info.Get("name"); got != tc.name {
			t.Errorf("holidayInfo(%s).name = %v, want %q", tc.date, got, tc.name)
		}
		if got := info.Get("scope"); got != "local" {
			t.Errorf("holidayInfo(%s).scope = %v, want \"local\"", tc.date, got)
		}
	}
}
