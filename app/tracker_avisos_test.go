package main

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func saveAndRestoreAvisosGlobals(t *testing.T) {
	t.Helper()

	noticeWindowsMu.Lock()
	origNotices := append([]*seasonWindow(nil), noticeWindows...)
	noticeWindows = nil
	noticeWindowsMu.Unlock()

	holidayCacheM.Lock()
	origHolidaysData := holidaysData
	origHolidayCache := holidayCache
	origRegionalCache := regionalHolidayCache
	origSummerWindows := append([]*seasonWindow(nil), summerWindows...)
	holidayCache = map[int]map[string]bool{}
	regionalHolidayCache = map[int]map[string]bool{}
	holidayCacheM.Unlock()

	t.Cleanup(func() {
		noticeWindowsMu.Lock()
		noticeWindows = origNotices
		noticeWindowsMu.Unlock()

		holidayCacheM.Lock()
		holidaysData = origHolidaysData
		holidayCache = origHolidayCache
		regionalHolidayCache = origRegionalCache
		summerWindows = origSummerWindows
		holidayCacheM.Unlock()
	})
}

func TestDetectAffectedLines(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want []string
	}{
		{
			name: "nil input",
			in:   nil,
			want: []string{},
		},
		{
			name: "empty string",
			in:   "",
			want: []string{},
		},
		{
			name: "non-string numeric input",
			in:   123,
			want: []string{},
		},
		{
			name: "single linia accented",
			in:   "Afectació a la Línia 3 per obres",
			want: []string{"3"},
		},
		{
			name: "single linea spanish",
			in:   "Desvío en la Línea 6",
			want: []string{"6"},
		},
		{
			name: "short prefix L and hyphenated forms",
			in:   "Tall a L-1, L - 2 i l4",
			want: []string{"1", "2", "4"},
		},
		{
			name: "plural linies with commas and catalan conjunction i",
			in:   "Les línies 1, 2, 5 i 8 modifiquen el recorregut",
			want: []string{"1", "2", "5", "8"},
		},
		{
			name: "plural lineas with spanish conjunction y",
			in:   "Líneas 7 y 3 afectadas",
			want: []string{"3", "7"},
		},
		{
			name: "plural linias variant",
			in:   "Linias 2, 4 i 6",
			want: []string{"2", "4", "6"},
		},
		{
			name: "parenthesized stop line badges excluded",
			in:   "Parada Plaça Granollers (L5, L6) anul·lada per a la Línia 2",
			want: []string{"2"},
		},
		{
			name: "multi-digit lookahead rejections L10 L12",
			in:   "Servei especial L10 i L12 fora de Mataró",
			want: []string{},
		},
		{
			name: "multi-digit trailing item backtracks to valid prefix",
			in:   "Línies 1, 2 i 12 afectades",
			want: []string{"1", "2"},
		},
		{
			name: "out of range line numbers ignored",
			in:   "Línia 0 i Línia 9 no existeixen, però L8 sí",
			want: []string{"8"},
		},
		{
			name: "word boundary prevents mid-word match",
			in:   "Carrer del sol1 i canal2 no són línies",
			want: []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectAffectedLines(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("detectAffectedLines(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseAvisosHTML(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	// Freeze to 2026-06-10 12:00:00 Europe/Madrid.
	ref := time.Date(2026, 6, 10, 12, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, ref)

	cases := []struct {
		name           string
		html           string
		wantCount      int
		wantTitle      string
		wantDescSubstr string
		wantSeverity   string
		wantSpecific   bool
		wantAffected   string
		wantLines      []string
		wantActive     bool
	}{
		{
			name:      "no tab panes returns empty",
			html:      "<div><p>Sense avisos</p></div>",
			wantCount: 0,
		},
		{
			name:      "pane without warning-title is skipped",
			html:      `<div class="tab-pane"><p>Contingut sense títol</p></div>`,
			wantCount: 0,
		},
		{
			name: "catalan entities, warning severity, explicit lines",
			html: `<div class="tab-pane active">
				<h2 class="warning-title"><span>Tall de carrers al centre</span></h2>
				<div class="warning-detail"><p>Afectaci&oacute; a les L&iacute;nies 1 i 2 a la Pla&ccedil;a&nbsp;d'Espanya.<br/>Parada&nbsp;anul&middot;lada:&nbsp;Av.&nbsp;del&nbsp;Maresme.<br>Fins&nbsp;a&nbsp;nou&nbsp;av&iacute;s&nbsp;(&agrave;&egrave;&eacute;&ograve;&uacute;).</p></div>
				<button>Tancar</button>
			</div>`,
			wantCount:      1,
			wantTitle:      "Tall de carrers al centre",
			wantDescSubstr: "Afectació a les Línies 1 i 2 a la Plaça d'Espanya.\nParada anul·lada: Av. del Maresme.\nFins a nou avís (àèéòú).",
			wantSeverity:   "warning",
			wantSpecific:   true,
			wantAffected:   "L1, L2",
			wantLines:      []string{"1", "2"},
			wantActive:     true,
		},
		{
			name: "missing warning-detail falls back to stripping h2",
			html: `<div class="tab-pane">
				<h2 class="warning-title">Informació general del servei</h2>
				<p>Nou horari de la xarxa urbana fins al 20/06/2026.</p>
			</div>`,
			wantCount:      1,
			wantTitle:      "Informació general del servei",
			wantDescSubstr: "Nou horari de la xarxa urbana fins al 20/06/2026.",
			wantSeverity:   "info",
			wantSpecific:   false,
			wantAffected:   "Informació General",
			wantLines:      []string{},
			wantActive:     true,
		},
		{
			name: "empty detail falls back to title as description",
			html: `<div class="tab-pane">
				<h2 class="warning-title">Desviament L5 per obres</h2>
				<div class="warning-detail">   </div></div>
			</div>`,
			wantCount:      1,
			wantTitle:      "Desviament L5 per obres",
			wantDescSubstr: "Desviament L5 per obres",
			wantSeverity:   "warning",
			wantSpecific:   true,
			wantAffected:   "L5",
			wantLines:      []string{"5"},
			wantActive:     true,
		},
		{
			name: "expired notice sets active false",
			html: `<div class="tab-pane">
				<h2 class="warning-title">Tall L3 el 01/05/2026</h2>
				<div class="warning-detail"><p>Afectació del 01/05/2026 al 02/05/2026.</p></div></div>
			</div>`,
			wantCount:      1,
			wantTitle:      "Tall L3 el 01/05/2026",
			wantDescSubstr: "01/05/2026 al 02/05/2026",
			wantSeverity:   "warning",
			wantSpecific:   true,
			wantAffected:   "L3",
			wantLines:      []string{"3"},
			wantActive:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseAvisosHTML(tc.html)
			if len(got) != tc.wantCount {
				t.Fatalf("len(parseAvisosHTML) = %d, want %d", len(got), tc.wantCount)
			}
			if tc.wantCount == 0 {
				return
			}
			a := got[0].(*Obj)
			if a.Str("title") != tc.wantTitle {
				t.Errorf("title = %q, want %q", a.Str("title"), tc.wantTitle)
			}
			if !strings.Contains(a.Str("description"), tc.wantDescSubstr) {
				t.Errorf("description = %q, want substring %q", a.Str("description"), tc.wantDescSubstr)
			}
			if a.Str("severity") != tc.wantSeverity {
				t.Errorf("severity = %q, want %q", a.Str("severity"), tc.wantSeverity)
			}
			if a.Get("isSpecific") != tc.wantSpecific {
				t.Errorf("isSpecific = %v, want %v", a.Get("isSpecific"), tc.wantSpecific)
			}
			if a.Str("affectedLines") != tc.wantAffected {
				t.Errorf("affectedLines = %q, want %q", a.Str("affectedLines"), tc.wantAffected)
			}
			if a.Get("active") != tc.wantActive {
				t.Errorf("active = %v, want %v", a.Get("active"), tc.wantActive)
			}
			rawLines, _ := a.Get("linesAffected").([]any)
			gotLines := make([]string, 0, len(rawLines))
			for _, l := range rawLines {
				gotLines = append(gotLines, jsString(l))
			}
			if !reflect.DeepEqual(gotLines, tc.wantLines) {
				t.Errorf("linesAffected = %v, want %v", gotLines, tc.wantLines)
			}
		})
	}
}

func TestGetServiceCalendarInfo(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)

	// Install deterministic synthetic holiday/override/summer configuration for 2026.
	holidaysData = map[string]*holidayYear{
		"2026": {
			Regional: []holidayEntry{
				{Date: "2026-09-11", Name: "Diada Nacional de Catalunya"},
				{Date: "2026-05-01", Name: ""}, // unnamed holiday
			},
			Local: []holidayEntry{
				{Date: "2026-07-27", Name: "Les Santes"},
			},
			ServiceOverrides: []serviceOverride{
				{Date: "2026-03-19", DayType: "saturday"},
			},
			hasRegional:  true,
			hasLocal:     true,
			hasOverrides: true,
		},
	}
	summerWindows = []*seasonWindow{
		{From: "2026-07-27", To: "2026-08-23", Season: "summer", Source: "config", WeekdaysOnly: true, isConfig: true},
	}

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	cases := []struct {
		name            string
		date            time.Time
		wantDayType     string
		wantSeason      string
		wantSeasonKnown bool
		wantName        string
		wantIsWeekend   bool
		wantIsHoliday   bool
		wantTag         string
		wantDateFmt     string
	}{
		{
			name:            "winter weekday",
			date:            time.Date(2026, 2, 11, 10, 0, 0, 0, madrid),
			wantDayType:     "weekday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Feiner",
			wantIsWeekend:   false,
			wantIsHoliday:   false,
			wantTag:         "Feiner · horari d'hivern",
			wantDateFmt:     "11/02/2026",
		},
		{
			name:            "summer weekday",
			date:            time.Date(2026, 8, 5, 10, 0, 0, 0, madrid),
			wantDayType:     "weekday",
			wantSeason:      "summer",
			wantSeasonKnown: true,
			wantName:        "Feiner",
			wantIsWeekend:   false,
			wantIsHoliday:   false,
			wantTag:         "Feiner · horari d'estiu",
			wantDateFmt:     "05/08/2026",
		},
		{
			name:            "saturday",
			date:            time.Date(2026, 2, 14, 10, 0, 0, 0, madrid),
			wantDayType:     "saturday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Dissabte",
			wantIsWeekend:   true,
			wantIsHoliday:   false,
			wantTag:         "Dissabte · horari de dissabtes",
			wantDateFmt:     "14/02/2026",
		},
		{
			name:            "sunday",
			date:            time.Date(2026, 2, 15, 10, 0, 0, 0, madrid),
			wantDayType:     "sunday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Diumenge",
			wantIsWeekend:   true,
			wantIsHoliday:   false,
			wantTag:         "Diumenge · horari de diumenges i festius",
			wantDateFmt:     "15/02/2026",
		},
		{
			name:            "named holiday",
			date:            time.Date(2026, 9, 11, 10, 0, 0, 0, madrid),
			wantDayType:     "sunday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Festiu (Diada Nacional de Catalunya)",
			wantIsWeekend:   false,
			wantIsHoliday:   true,
			wantTag:         "Festiu (Diada Nacional de Catalunya) · horari de diumenges i festius",
			wantDateFmt:     "11/09/2026",
		},
		{
			name:            "unnamed holiday",
			date:            time.Date(2026, 5, 1, 10, 0, 0, 0, madrid),
			wantDayType:     "sunday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Festiu",
			wantIsWeekend:   false,
			wantIsHoliday:   true,
			wantTag:         "Festiu · horari de diumenges i festius",
			wantDateFmt:     "01/05/2026",
		},
		{
			name:            "service override date",
			date:            time.Date(2026, 3, 19, 10, 0, 0, 0, madrid),
			wantDayType:     "saturday",
			wantSeason:      "winter",
			wantSeasonKnown: true,
			wantName:        "Horari especial",
			wantIsWeekend:   false,
			wantIsHoliday:   false,
			wantTag:         "Horari especial · horari de dissabtes",
			wantDateFmt:     "19/03/2026",
		},
		{
			name:            "unverified pre-2026 season adds suffix",
			date:            time.Date(2025, 12, 10, 10, 0, 0, 0, madrid),
			wantDayType:     "weekday",
			wantSeason:      "winter",
			wantSeasonKnown: false,
			wantName:        "Feiner",
			wantIsWeekend:   false,
			wantIsHoliday:   false,
			wantTag:         "Feiner · horari d'hivern (no verificat)",
			wantDateFmt:     "10/12/2025",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ms := tc.date.UnixMilli()
			freezeTestClock(t, ms)
			got := tr.getServiceCalendarInfo(ms)
			if got.Str("dayType") != tc.wantDayType {
				t.Errorf("dayType = %q, want %q", got.Str("dayType"), tc.wantDayType)
			}
			if got.Str("serviceId") != tc.wantDayType {
				t.Errorf("serviceId = %q, want %q", got.Str("serviceId"), tc.wantDayType)
			}
			if got.Str("season") != tc.wantSeason {
				t.Errorf("season = %q, want %q", got.Str("season"), tc.wantSeason)
			}
			if got.Get("seasonKnown") != tc.wantSeasonKnown {
				t.Errorf("seasonKnown = %v, want %v", got.Get("seasonKnown"), tc.wantSeasonKnown)
			}
			if got.Str("name") != tc.wantName {
				t.Errorf("name = %q, want %q", got.Str("name"), tc.wantName)
			}
			if got.Get("isWeekend") != tc.wantIsWeekend {
				t.Errorf("isWeekend = %v, want %v", got.Get("isWeekend"), tc.wantIsWeekend)
			}
			if got.Get("isHoliday") != tc.wantIsHoliday {
				t.Errorf("isHoliday = %v, want %v", got.Get("isHoliday"), tc.wantIsHoliday)
			}
			if got.Str("calendarTag") != tc.wantTag {
				t.Errorf("calendarTag = %q, want %q", got.Str("calendarTag"), tc.wantTag)
			}
			if got.Str("dateFormatted") != tc.wantDateFmt {
				t.Errorf("dateFormatted = %q, want %q", got.Str("dateFormatted"), tc.wantDateFmt)
			}
		})
	}
}

func TestOngoingValidity(t *testing.T) {
	v := ongoingValidity()
	if !v.IsOngoing || !v.IsEffectiveNow || v.IsExpired || v.IsFuture {
		t.Fatalf("unexpected ongoingValidity flags: %+v", v)
	}
	if v.HasStart || v.HasExpiry || v.startISO() != nil || v.expiryISO() != nil {
		t.Fatalf("expected nil start/expiry ISO for ongoing validity: %+v", v)
	}
	if len(v.Windows) != 0 {
		t.Fatalf("expected 0 windows, got %d", len(v.Windows))
	}
}

func TestParseAvisoValidity(t *testing.T) {
	ref := time.Date(2026, 9, 14, 15, 0, 0, 0, madrid).UnixMilli()

	cases := []struct {
		name           string
		title          any
		desc           any
		refMs          int64
		wantOngoing    bool
		wantExpired    bool
		wantFuture     bool
		wantEffective  bool
		wantMinWindows int
		wantExpiryHour int // -1 to skip
		wantExpiryMin  int
	}{
		{
			name:           "ongoing catalan keyword",
			title:          "Tall L1",
			desc:           "Desviament fins a nou avís per obres.",
			refMs:          ref,
			wantOngoing:    true,
			wantEffective:  true,
			wantExpiryHour: -1,
		},
		{
			name:           "ongoing spanish keyword",
			title:          "Corte L2",
			desc:           "Parada anulada hasta nuevo aviso.",
			refMs:          ref,
			wantOngoing:    true,
			wantEffective:  true,
			wantExpiryHour: -1,
		},
		{
			name:           "undefined title and description fallback to ongoing",
			title:          Undefined,
			desc:           Undefined,
			refMs:          ref,
			wantOngoing:    true,
			wantEffective:  true,
			wantExpiryHour: -1,
		},
		{
			name:           "multi-day hour windows active now",
			title:          "Obres",
			desc:           "Els dies 14 i 15/09/26 de 14.00 a 18.00 h.",
			refMs:          ref,
			wantEffective:  true,
			wantMinWindows: 2,
			wantExpiryHour: 18,
			wantExpiryMin:  0,
		},
		{
			name:           "single date dual hour intervals in gap between windows",
			title:          "Cursa",
			desc:           "El 14 de setembre de 2026 de 08:00 a 12:00 i de 16:00 a 19:00.",
			refMs:          ref, // 15:00 is between 12:00 and 16:00
			wantExpired:    false,
			wantFuture:     false,
			wantEffective:  false,
			wantMinWindows: 2,
			wantExpiryHour: 19,
			wantExpiryMin:  0,
		},
		{
			name:           "numeric date range with trailing end time",
			title:          "Tall",
			desc:           "Afectació del 14/09/2026 al 16/09/2026 fins les 15:30 h.",
			refMs:          ref,
			wantEffective:  true,
			wantMinWindows: 1,
			wantExpiryHour: 15,
			wantExpiryMin:  30,
		},
		{
			name:           "named month range with apostrophe d'agost expired",
			title:          "Horaris estiu",
			desc:           "Del 27 de juliol fins al 23 d’agost de 2026.",
			refMs:          ref,
			wantExpired:    true,
			wantEffective:  false,
			wantMinWindows: 1,
			wantExpiryHour: 23,
			wantExpiryMin:  59,
		},
		{
			name:           "until numeric future date",
			title:          "Avís",
			desc:           "Servei especial fins al 20/09/2026.",
			refMs:          ref,
			wantFuture:     true,
			wantEffective:  false,
			wantMinWindows: 1,
			wantExpiryHour: 23,
			wantExpiryMin:  59,
		},
		{
			name:           "until named date active on day",
			title:          "Avís",
			desc:           "Desviament fins al 14 de setembre de 2026.",
			refMs:          ref,
			wantEffective:  true,
			wantMinWindows: 1,
			wantExpiryHour: 23,
			wantExpiryMin:  59,
		},
		{
			name:           "standalone DMY date",
			title:          "Festa",
			desc:           "El 14/09/2026 hi haurà afectacions.",
			refMs:          ref,
			wantEffective:  true,
			wantMinWindows: 1,
			wantExpiryHour: 23,
			wantExpiryMin:  59,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := parseAvisoValidity(tc.title, tc.desc, tc.refMs)
			if v.IsOngoing != tc.wantOngoing {
				t.Errorf("IsOngoing = %v, want %v", v.IsOngoing, tc.wantOngoing)
			}
			if v.IsExpired != tc.wantExpired {
				t.Errorf("IsExpired = %v, want %v", v.IsExpired, tc.wantExpired)
			}
			if v.IsFuture != tc.wantFuture {
				t.Errorf("IsFuture = %v, want %v", v.IsFuture, tc.wantFuture)
			}
			if v.IsEffectiveNow != tc.wantEffective {
				t.Errorf("IsEffectiveNow = %v, want %v", v.IsEffectiveNow, tc.wantEffective)
			}
			if len(v.Windows) < tc.wantMinWindows {
				t.Errorf("len(Windows) = %d, want >= %d", len(v.Windows), tc.wantMinWindows)
			}
			if tc.wantExpiryHour >= 0 {
				if !v.HasExpiry || v.expiryISO() == nil || v.startISO() == nil {
					t.Fatalf("expected HasStart and HasExpiry, got %+v", v)
				}
				ec := getDateComponents(v.Expiry)
				if ec.Hour != tc.wantExpiryHour || ec.Minute != tc.wantExpiryMin {
					t.Errorf("expiry time = %02d:%02d, want %02d:%02d", ec.Hour, ec.Minute, tc.wantExpiryHour, tc.wantExpiryMin)
				}
			}
		})
	}
}

func TestGetDisruptions(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	now := time.Date(2026, 9, 14, 15, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, now)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	expiredByISO := O(
		"id", "exp_iso",
		"title", "Expired ISO",
		"description", "Fins a nou avís",
		"severity", "warning",
		"linesAffected", []any{"1"},
		"expiresAt", isoString(now-60*1000),
		"active", true,
	)
	expiredByText := O(
		"id", "exp_text",
		"title", "Expired Text",
		"description", "Tall del 01/09/2026 al 02/09/2026",
		"severity", "warning",
		"linesAffected", []any{"1"},
		"expiresAt", nil,
		"active", true,
	)
	alreadyInactive := O(
		"id", "inactive",
		"title", "Already Inactive",
		"description", "Fins a nou avís",
		"severity", "warning",
		"linesAffected", []any{"1"},
		"active", false,
	)
	activeWarningL1 := O(
		"id", "warn_l1",
		"title", "Tall L1",
		"description", "Desviament fins a nou avís",
		"severity", "warning",
		"linesAffected", []any{"1", "2"},
		"active", true,
	)
	activeInfoL1 := O(
		"id", "info_l1",
		"title", "Info L1",
		"description", "Informació general fins a nou avís",
		"severity", "info",
		"linesAffected", []any{"1"},
		"active", true,
	)

	tr.setAvisosCache([]any{nil, expiredByISO, expiredByText, alreadyInactive, activeWarningL1, activeInfoL1}, float64(now))

	// 1. All disruptions (no line filter): returns active info + active warning and mutates expired entries.
	all := tr.getDisruptions("")
	if len(all) != 2 {
		t.Fatalf("getDisruptions(\"\") len = %d, want 2", len(all))
	}
	if expiredByISO.Get("active") != false {
		t.Errorf("expected expiredByISO.active to be mutated to false")
	}
	if expiredByText.Get("active") != false {
		t.Errorf("expected expiredByText.active to be mutated to false")
	}

	// 2. Line-specific filter ("L1"): returns only active warning for line 1, excluding info.
	l1 := tr.getDisruptions("L1")
	if len(l1) != 1 || l1[0].(*Obj).Str("id") != "warn_l1" {
		t.Fatalf("getDisruptions(\"L1\") = %s, want [warn_l1]", toJSON(l1))
	}

	// 3. Unmatched line returns empty slice.
	l7 := tr.getDisruptions("7")
	if len(l7) != 0 {
		t.Fatalf("getDisruptions(\"7\") len = %d, want 0", len(l7))
	}
}

func TestTokenOverlapRatio(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want float64
	}{
		{
			name: "empty strings",
			a:    "",
			b:    "riera",
			want: 0,
		},
		{
			name: "stopwords only",
			a:    "de la el els i y en a del dels",
			b:    "pl riera",
			want: 0,
		},
		{
			name: "catalan stopwords ignored for exact overlap",
			a:    "pl de la riera dels caputxins",
			b:    "pl riera caputxins",
			want: 1.0,
		},
		{
			name: "partial overlap uses max set size denominator",
			a:    "pl riera central",
			b:    "pl riera",
			want: 2.0 / 3.0,
		},
		{
			name: "disjoint tokens",
			a:    "hospital mataro",
			b:    "parc cerdanyola",
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tokenOverlapRatio(tc.a, tc.b)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("tokenOverlapRatio(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
