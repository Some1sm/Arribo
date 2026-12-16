package main

import (
	"testing"
)

func saveCalendarAndScheduleGlobals(t *testing.T) {
	t.Helper()

	holidayCacheM.Lock()
	origHolidaysData := holidaysData
	origHolidayCache := holidayCache
	origRegionalHolidayCache := regionalHolidayCache
	holidayCacheM.Unlock()

	noticeWindowsMu.Lock()
	origNoticeWindows := append([]*seasonWindow(nil), noticeWindows...)
	noticeWindowsMu.Unlock()

	origSummerWindows := append([]*seasonWindow(nil), summerWindows...)

	scheduleMu.Lock()
	origSeasonGrids := seasonGrids
	origSeasonKeys := append([]string(nil), seasonKeys...)
	origSeasonsMeta := seasonsMeta
	origLegacyGrid := legacyGrid
	origActiveCache := activeCache
	scheduleMu.Unlock()

	fleetIvCacheMu.Lock()
	origFleetIvCache := fleetIvCache
	fleetIvCache = map[fleetIvKey][2][]float64{}
	fleetIvCacheMu.Unlock()

	t.Cleanup(func() {
		holidayCacheM.Lock()
		holidaysData = origHolidaysData
		holidayCache = origHolidayCache
		regionalHolidayCache = origRegionalHolidayCache
		holidayCacheM.Unlock()

		noticeWindowsMu.Lock()
		noticeWindows = origNoticeWindows
		noticeWindowsMu.Unlock()

		summerWindows = origSummerWindows

		scheduleMu.Lock()
		seasonGrids = origSeasonGrids
		seasonKeys = origSeasonKeys
		seasonsMeta = origSeasonsMeta
		legacyGrid = origLegacyGrid
		activeCache = origActiveCache
		scheduleMu.Unlock()

		fleetIvCacheMu.Lock()
		fleetIvCache = origFleetIvCache
		fleetIvCacheMu.Unlock()
	})
}

func TestResolveSeasonPrecedenceAndAmbiguity(t *testing.T) {
	saveCalendarAndScheduleGlobals(t)

	summerWindows = []*seasonWindow{
		{From: "2026-07-27", To: "2026-08-23", Season: "summer", Source: "static summer 2026", WeekdaysOnly: true, isConfig: true},
	}
	noticeWindowsMu.Lock()
	noticeWindows = nil
	noticeWindowsMu.Unlock()

	aug5 := localTimeToUtcDate(2026, 7, 5, 12, 0, 0)   // 2026-08-05 (inside static summer)
	oct10 := localTimeToUtcDate(2026, 9, 10, 12, 0, 0) // 2026-10-10 (outside static summer)
	pre2026 := localTimeToUtcDate(2025, 11, 15, 12, 0, 0)

	// 1. Static summer window applies when no live notice covers the date.
	res := resolveSeason(aug5)
	if res.Season != "summer" || !res.Known || res.Source != "static summer 2026" {
		t.Fatalf("static summer resolveSeason = %+v, want summer/Known=true", res)
	}

	// 2. Default winter outside summer window: Known=true for >= dataKnownFrom, Known=false before.
	resOct := resolveSeason(oct10)
	if resOct.Season != "winter" || !resOct.Known {
		t.Fatalf("default winter (>= 2026-01-01) = %+v, want winter/Known=true", resOct)
	}
	resPre := resolveSeason(pre2026)
	if resPre.Season != "winter" || resPre.Known {
		t.Fatalf("default winter (< 2026-01-01) = %+v, want winter/Known=false", resPre)
	}

	// 3. Live operator notice outranks static summerWindows.
	if !registerSeasonWindow("2026-08-01", "2026-08-10", "winter", "Horari especial agost") {
		t.Fatal("registerSeasonWindow returned false for valid notice")
	}
	// Duplicate registration returns false.
	if registerSeasonWindow("2026-08-01", "2026-08-10", "winter", "Duplicate") {
		t.Fatal("registerSeasonWindow returned true for duplicate window")
	}
	// Invalid season returns false.
	if registerSeasonWindow("2026-08-01", "2026-08-10", "autumn", "Bad season") {
		t.Fatal("registerSeasonWindow accepted invalid season")
	}

	resOverride := resolveSeason(aug5)
	if resOverride.Season != "winter" || !resOverride.Known || resOverride.Source != `notice "Horari especial agost"` {
		t.Fatalf("live notice override = %+v, want winter from notice", resOverride)
	}

	// 4. Overlapping live notice windows yield Known: false and "ambiguous notice windows".
	if !registerSeasonWindow("2026-08-03", "2026-08-15", "summer", "Segon avís estiu") {
		t.Fatal("registerSeasonWindow returned false for second overlapping notice")
	}
	resAmb := resolveSeason(aug5)
	if resAmb.Season != "winter" || resAmb.Known || resAmb.Source != "ambiguous notice windows" {
		t.Fatalf("ambiguous notice resolveSeason = %+v, want winter/Known=false/ambiguous", resAmb)
	}
}

func TestHolidayLocalVsRegionalAndServiceOverrides(t *testing.T) {
	saveCalendarAndScheduleGlobals(t)

	holidayCacheM.Lock()
	holidaysData = map[string]*holidayYear{
		"2026": {
			Regional: []holidayEntry{
				{Date: "2026-01-01", Name: "Cap d'Any"},
				{Date: "2026-09-11", Name: "Diada Nacional de Catalunya"},
			},
			Local: []holidayEntry{
				{Date: "2026-07-27", Name: "Les Santes"},
				{Date: "2026-05-25", Name: "Festa Local Mataró"},
			},
			ServiceOverrides: []serviceOverride{
				{Date: "2026-07-27", DayType: "saturday"},
			},
			hasRegional:  true,
			hasLocal:     true,
			hasOverrides: true,
		},
	}
	holidayCache = map[int]map[string]bool{}
	regionalHolidayCache = map[int]map[string]bool{}
	holidayCacheM.Unlock()

	diadaMs := localTimeToUtcDate(2026, 8, 11, 12, 0, 0)    // 2026-09-11 (regional)
	santesMs := localTimeToUtcDate(2026, 6, 27, 12, 0, 0)   // 2026-07-27 (local + override)
	ordinaryMs := localTimeToUtcDate(2026, 2, 18, 12, 0, 0) // 2026-03-18 (ordinary weekday)

	// Regional holiday: both isHoliday and isRegionalHoliday are true.
	if !isHoliday(diadaMs) || !isRegionalHoliday(diadaMs) {
		t.Fatalf("regional holiday 2026-09-11: isHoliday=%v isRegionalHoliday=%v, want true/true", isHoliday(diadaMs), isRegionalHoliday(diadaMs))
	}
	diadaInfo := holidayInfo(diadaMs)
	if diadaInfo == nil || diadaInfo.Str("scope") != "regional" || diadaInfo.Str("name") != "Diada Nacional de Catalunya" {
		t.Fatalf("holidayInfo(regional) = %v", diadaInfo)
	}

	// Local Mataró holiday: isHoliday is true, isRegionalHoliday is false.
	if !isHoliday(santesMs) || isRegionalHoliday(santesMs) {
		t.Fatalf("local holiday 2026-07-27: isHoliday=%v isRegionalHoliday=%v, want true/false", isHoliday(santesMs), isRegionalHoliday(santesMs))
	}
	santesInfo := holidayInfo(santesMs)
	if santesInfo == nil || santesInfo.Str("scope") != "local" || santesInfo.Str("name") != "Les Santes" {
		t.Fatalf("holidayInfo(local) = %v", santesInfo)
	}

	// Ordinary day: neither holiday nor override.
	if isHoliday(ordinaryMs) || isRegionalHoliday(ordinaryMs) || holidayInfo(ordinaryMs) != nil {
		t.Fatalf("ordinary day 2026-03-18 unexpectedly flagged as holiday")
	}

	// Service overrides.
	if got := getServiceOverride(santesMs); got != "saturday" {
		t.Fatalf("getServiceOverride(2026-07-27) = %q, want saturday", got)
	}
	if got := getServiceOverride(ordinaryMs); got != "" {
		t.Fatalf("getServiceOverride(2026-03-18) = %q, want empty", got)
	}

	// Fallback computed holiday for an unconfigured year (e.g. 2029 Christmas).
	xmas2029 := localTimeToUtcDate(2029, 11, 25, 12, 0, 0)
	if !isHoliday(xmas2029) || !isRegionalHoliday(xmas2029) {
		t.Fatalf("fallback holiday 2029-12-25: isHoliday=%v isRegionalHoliday=%v, want true/true", isHoliday(xmas2029), isRegionalHoliday(xmas2029))
	}
	xmasInfo := holidayInfo(xmas2029)
	if xmasInfo == nil || xmasInfo.Str("scope") != "computed" {
		t.Fatalf("holidayInfo(computed) = %v", xmasInfo)
	}
}

func TestGridForStrictSeasonLookup(t *testing.T) {
	saveCalendarAndScheduleGlobals(t)

	winterGrid := &schedGrid{
		lines: map[string]*SchedLine{
			"1": {LineID: "1", Code: "L1", LineName: "Winter L1"},
		},
		keys: []string{"1"},
		meta: O("season", "winter"),
	}
	summerGrid := &schedGrid{
		lines: map[string]*SchedLine{
			"1": {LineID: "1", Code: "L1", LineName: "Summer L1"},
		},
		keys: []string{"1"},
		meta: O("season", "summer"),
	}

	scheduleMu.Lock()
	seasonGrids = map[string]*schedGrid{
		"winter": winterGrid,
		"summer": summerGrid,
	}
	legacyGrid = &schedGrid{lines: map[string]*SchedLine{}, meta: O()}
	seasonsMeta = O("source", "test")
	activeCache = nil
	scheduleMu.Unlock()

	for _, alias := range []string{"winter", "hivern", "invierno", " HIVERN "} {
		if g := gridFor(alias); g != winterGrid {
			t.Fatalf("gridFor(%q) did not return winterGrid", alias)
		}
	}
	for _, alias := range []string{"summer", "estiu", "verano", " Estiu "} {
		if g := gridFor(alias); g != summerGrid {
			t.Fatalf("gridFor(%q) did not return summerGrid", alias)
		}
	}

	// Unrecognized seasons must return nil, never silently substituting another season.
	for _, unknown := range []string{"autumn", "tardor", "spring", "primavera", "all", "invalid"} {
		if g := gridFor(unknown); g != nil {
			t.Fatalf("gridFor(%q) = %v, want nil", unknown, g)
		}
		if ls := getLineSchedule("1", unknown); ls != nil {
			t.Fatalf("getLineSchedule(1, %q) = %v, want nil", unknown, ls)
		}
	}

	// Empty season resolves via activeGrid() without returning nil.
	if g := gridFor(""); g != winterGrid && g != summerGrid {
		t.Fatalf("gridFor('') = %v, want active winter or summer grid", g)
	}
}
