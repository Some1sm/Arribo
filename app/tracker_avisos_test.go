package main

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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

type avisosRoundTripFunc func(*http.Request) (*http.Response, error)

func (f avisosRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (e errReadCloser) Close() error             { return nil }

type timeoutTestErr struct{}

func (timeoutTestErr) Error() string   { return "i/o timeout" }
func (timeoutTestErr) Timeout() bool   { return true }
func (timeoutTestErr) Temporary() bool { return true }

func TestFetchAvisosOnline(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	origURL := avisosURL
	origClient := avisosHTTPClient
	origGuard := upstreamGuard
	t.Cleanup(func() {
		avisosURL = origURL
		avisosHTTPClient = origClient
		upstreamGuard = origGuard
	})

	const backoffKey = "avisos:mataro.avanzagrupo.com"

	var hits atomic.Int32
	var gotCookie atomic.Value
	var status atomic.Int32
	status.Store(http.StatusOK)

	sampleHTML := `<div class="tab-pane active"><h2 class="warning-title">Tall Línia 1</h2><div class="warning-detail">Desviament per obres fins a nou avís</div></div>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotCookie.Store(r.Header.Get("Cookie"))
		code := int(status.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(sampleHTML))
		}
	}))
	defer srv.Close()

	// 1. HTTP 200 HTML parsing and request cookie header.
	upstreamGuard = newUpstreamBackoff()
	avisosURL = srv.URL
	avisosHTTPClient = srv.Client()
	got := fetchAvisosOnline()
	if len(got) != 1 {
		t.Fatalf("HTTP 200 parsed %d avisos, want 1", len(got))
	}
	if a := got[0].(*Obj); a.Str("title") != "Tall Línia 1" || a.Str("severity") != "warning" {
		t.Errorf("unexpected parsed aviso: %s", toJSON(a))
	}
	if c, _ := gotCookie.Load().(string); c != "GUEST_LANGUAGE_ID=ca_ES" {
		t.Errorf("Cookie header = %q, want GUEST_LANGUAGE_ID=ca_ES", c)
	}

	// 2. Non-200 HTTP response records backoff cooldown and returns nil.
	upstreamGuard = newUpstreamBackoff()
	status.Store(http.StatusServiceUnavailable)
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil on HTTP 503, got %v", res)
	}
	if !upstreamGuard.inCooldown(backoffKey) {
		t.Fatalf("expected upstreamGuard to enter cooldown after HTTP 503")
	}

	// 3. Cooldown short-circuit skips HTTP request entirely.
	hitsBefore := hits.Load()
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil during cooldown, got %v", res)
	}
	if hits.Load() != hitsBefore {
		t.Errorf("cooldown did not short-circuit: hits before=%d after=%d", hitsBefore, hits.Load())
	}

	// 4. Invalid URL triggers http.NewRequest error and returns nil.
	upstreamGuard = newUpstreamBackoff()
	avisosURL = "://bad-url"
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil on invalid URL, got %v", res)
	}

	// 5. Transport error returns nil.
	upstreamGuard = newUpstreamBackoff()
	avisosURL = srv.URL
	avisosHTTPClient = &http.Client{
		Transport: avisosRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}),
	}
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil on transport error, got %v", res)
	}

	// 6. Body-read timeout error returns nil cleanly.
	upstreamGuard = newUpstreamBackoff()
	avisosHTTPClient = &http.Client{
		Transport: avisosRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       errReadCloser{err: timeoutTestErr{}},
			}, nil
		}),
	}
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil on body-read timeout, got %v", res)
	}

	// 7. Non-timeout body-read error returns nil cleanly.
	upstreamGuard = newUpstreamBackoff()
	avisosHTTPClient = &http.Client{
		Transport: avisosRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       errReadCloser{err: io.ErrUnexpectedEOF},
			}, nil
		}),
	}
	if res := fetchAvisosOnline(); res != nil {
		t.Fatalf("expected nil on body-read EOF error, got %v", res)
	}
}

func TestFetchAvisos(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	now := time.Date(2026, 9, 14, 15, 0, 0, 0, madrid).UnixMilli()
	freezeTestClock(t, now)

	// 1. Cache hit returns cached avisos without invoking RPC backend.
	w, _ := newTestNearbyWorld(0)
	tr := w.tracker
	cached := []any{O("id", "cached_1", "title", "Cached")}
	tr.setAvisosCache(cached, float64(now))
	var rpcCalls atomic.Int32
	tr.setAvisosRpcBackend(func() (*Obj, error) {
		rpcCalls.Add(1)
		return O("avisos", []any{}, "timestamp", float64(now)), nil
	})
	w.mu.Lock()
	gotCached := tr.fetchAvisos()
	w.mu.Unlock()
	if len(gotCached) != 1 || gotCached[0].(*Obj).Str("id") != "cached_1" || rpcCalls.Load() != 0 {
		t.Fatalf("cache hit failed: got=%s calls=%d", toJSON(gotCached), rpcCalls.Load())
	}

	// 2. RPC backend refresh happy path updates cache when stale.
	tr.avisosCacheTime = float64(now) - tr.avisosCacheTtlMs - 1000
	tr.setAvisosRpcBackend(func() (*Obj, error) {
		rpcCalls.Add(1)
		return O("avisos", []any{O("id", "rpc_1", "title", "From RPC")}, "timestamp", float64(now)), nil
	})
	w.mu.Lock()
	gotRPC := tr.fetchAvisos()
	w.mu.Unlock()
	if len(gotRPC) != 1 || gotRPC[0].(*Obj).Str("id") != "rpc_1" || rpcCalls.Load() != 1 {
		t.Fatalf("RPC refresh failed: got=%s calls=%d", toJSON(gotRPC), rpcCalls.Load())
	}

	// 3. RPC backend error preserves previous cached avisos.
	tr.avisosCacheTime = float64(now) - tr.avisosCacheTtlMs - 1000
	tr.setAvisosRpcBackend(func() (*Obj, error) {
		return nil, errors.New("rpc timeout")
	})
	w.mu.Lock()
	gotAfterErr := tr.fetchAvisos()
	w.mu.Unlock()
	if len(gotAfterErr) != 1 || gotAfterErr[0].(*Obj).Str("id") != "rpc_1" {
		t.Fatalf("RPC error should preserve prior cache, got %s", toJSON(gotAfterErr))
	}

	// 4. Generation-mismatch guard: concurrent syncAvisos while RPC is in flight wins over stale RPC result.
	tr.avisosCacheTime = float64(now) - tr.avisosCacheTtlMs - 1000
	tr.setAvisosRpcBackend(func() (*Obj, error) {
		w.mu.Lock()
		tr.syncAvisos([]any{O("id", "newer_push", "title", "Newer Push")}, float64(now))
		w.mu.Unlock()
		return O("avisos", []any{O("id", "stale_rpc", "title", "Stale RPC")}, "timestamp", float64(now-5000)), nil
	})
	w.mu.Lock()
	gotGen := tr.fetchAvisos()
	w.mu.Unlock()
	if len(gotGen) != 1 || gotGen[0].(*Obj).Str("id") != "newer_push" {
		t.Fatalf("generation mismatch guard failed: got %s", toJSON(gotGen))
	}

	// 5. Inflight deduplication: concurrent callers share a single RPC backend call.
	tr.avisosCacheTime = float64(now) - tr.avisosCacheTtlMs - 1000
	started := make(chan struct{})
	release := make(chan struct{})
	var inflightCalls atomic.Int32
	tr.setAvisosRpcBackend(func() (*Obj, error) {
		if inflightCalls.Add(1) == 1 {
			close(started)
		}
		<-release
		return O("avisos", []any{O("id", "dedup_1", "title", "Deduped")}, "timestamp", float64(now)), nil
	})

	var wg sync.WaitGroup
	results := make([][]any, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.mu.Lock()
		results[0] = tr.fetchAvisos()
		w.mu.Unlock()
	}()
	<-started

	secondLocked := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.mu.Lock()
		close(secondLocked)
		results[1] = tr.fetchAvisos()
		w.mu.Unlock()
	}()

	// Wait until goroutine 2 has acquired w.mu, then acquire/release w.mu to prove
	// goroutine 2 has entered t.w.await(<-inf.done) and released w.mu before we release RPC.
	<-secondLocked
	w.mu.Lock()
	w.mu.Unlock()
	close(release)
	wg.Wait()

	if inflightCalls.Load() != 1 {
		t.Errorf("expected 1 RPC call for inflight deduplication, got %d", inflightCalls.Load())
	}
	for i, res := range results {
		if len(res) != 1 || res[0].(*Obj).Str("id") != "dedup_1" {
			t.Errorf("caller %d got unexpected result: %s", i, toJSON(res))
		}
	}
}

func TestGetStopCancellationsAndCancelledStopsForLine(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)
	ensureTestSchedules(t)

	now := time.Date(2026, 9, 14, 12, 0, 0, 0, madrid).UnixMilli()
	nowF := float64(now)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	// 1. Unknown line returns empty slices.
	unk := tr.getStopCancellations("99", nil, nowF)
	if len(unk.Arr("cancellations")) != 0 || len(unk.Arr("provisional")) != 0 || len(unk.Arr("unmatchedStops")) != 0 {
		t.Fatalf("unknown line should return empty result: %s", toJSON(unk))
	}

	// 2. NaN timestamp guard returns empty slices.
	nanRes := tr.getStopCancellations("1", []any{
		O("id", "nan", "title", "Tall", "severity", "warning", "active", true,
			"description", "Línia 1\nParades anul·lades: President Macià"),
	}, math.NaN())
	if len(nanRes.Arr("cancellations")) != 0 {
		t.Fatalf("NaN timestamp should return empty cancellations: %s", toJSON(nanRes))
	}

	// 3. Comprehensive fixture covering filtering, direction scoping, fuzzy stop matching,
	//    provisional notes, unmatched directions, and unmatched stops.
	avisos := []any{
		nil,
		// Ignored: non-warning severity
		O("id", "info_1", "title", "Info", "severity", "info", "active", true,
			"description", "Línia 1\nParades anul·lades: President Macià"),
		// Ignored: inactive
		O("id", "inact_1", "title", "Inactiu", "severity", "warning", "active", false,
			"description", "Línia 1\nParades anul·lades: President Macià"),
		// Ignored: expired by expiresAt
		O("id", "exp_iso", "title", "Caducat ISO", "severity", "warning", "active", true,
			"expiresAt", isoString(now-60*1000),
			"description", "Línia 1\nParades anul·lades: President Macià"),
		// Ignored: expired by text date
		O("id", "exp_txt", "title", "Caducat Text", "severity", "warning", "active", true,
			"description", "Del 01/09/2026 al 02/09/2026\nLínia 1\nParades anul·lades: President Macià"),
		// Ignored: future notice (not effective now)
		O("id", "future_1", "title", "Futur", "severity", "warning", "active", true,
			"description", "El 20/09/2026\nLínia 1\nParades anul·lades: President Macià"),
		// Active notice with:
		//  - Other line block (Línia 2) skipped
		//  - Línia 1 scoped to dir 11 via tokenOverlapRatio ("Adreça Mataró Hospital")
		//    with provisional stop (with & without note) and exact + substring + token-overlap + unmatched stops
		//  - Línia 1 with unmatched direction ("Adreça Destí Inexistent") falling back to all directions
		O("id", "active_1", "title", "Obres L1", "severity", "warning", "active", true,
			"description", strings.Join([]string{
				"Fins a nou avís",
				"Línia 2",
				"Parades anul·lades: Sant Oleguer",
				"Línia 1",
				"Adreça Mataró Hospital",
				"Parada provisional: Pl. Granollers (davant la farmàcia)",
				"Parada provisional: Ronda O'Donnell",
				"Parades anul·lades: President Macià, Macià, Macià President, Parada Inexistent XYZ",
			}, "\n")),
		O("id", "active_2", "title", "Tall direcció desconeguda", "severity", "warning", "active", true,
			"description", strings.Join([]string{
				"Fins a nou avís",
				"Línia 1",
				"Adreça Destí Inexistent",
				"Parades anul·lades: Sant Oleguer",
			}, "\n")),
		O("id", "active_3", "title", "Tall sense adreça", "severity", "warning", "active", true,
			"description", "Fins a nou avís\nLínia 1\nParades anul·lades: Rodalies"),
	}

	res := tr.getStopCancellations("L1", avisos, nowF)
	cancs := res.Arr("cancellations")
	provs := res.Arr("provisional")
	unmatched := res.Arr("unmatchedStops")

	// Provisional stops: 2 entries, first with parenthesized note stripped from name.
	if len(provs) != 2 {
		t.Fatalf("provisional len = %d, want 2: %s", len(provs), toJSON(provs))
	}
	if p0 := provs[0].(*Obj); p0.Str("name") != "Pl. Granollers" || p0.Str("note") != "davant la farmàcia" || p0.Str("lineId") != "1" {
		t.Errorf("provisional[0] = %s", toJSON(p0))
	}
	if p1 := provs[1].(*Obj); p1.Str("name") != "Ronda O'Donnell" || p1.Str("note") != "" {
		t.Errorf("provisional[1] = %s", toJSON(p1))
	}

	// Unmatched entries: 1 unmatched stop ("Parada Inexistent XYZ") + 1 unmatched direction ("Destí Inexistent").
	if len(unmatched) != 2 {
		t.Fatalf("unmatchedStops len = %d, want 2: %s", len(unmatched), toJSON(unmatched))
	}
	hasUnmatchedStop := false
	hasUnmatchedAddr := false
	for _, u := range unmatched {
		uo := u.(*Obj)
		if uo.Str("name") == "Parada Inexistent XYZ" && uo.Str("lineId") == "1" {
			hasUnmatchedStop = true
		}
		if uo.Str("address") == "Destí Inexistent" {
			hasUnmatchedAddr = true
		}
	}
	if !hasUnmatchedStop || !hasUnmatchedAddr {
		t.Errorf("expected both unmatched stop and unmatched address, got %s", toJSON(unmatched))
	}

	// Cancellations:
	// - active_1 dir 11: 3 matches on 1019 (exact, substring, tokenOverlap)
	// - active_2 all dirs: 1005 (Sant Oleguer) on dir 12
	// - active_3 all dirs: 1016 (Rodalies) on both dir 11 and dir 12
	dir11Count := 0
	dir12Count := 0
	for _, c := range cancs {
		co := c.(*Obj)
		switch co.Str("dirKey") {
		case "11":
			dir11Count++
		case "12":
			dir12Count++
		}
	}
	if dir11Count < 4 || dir12Count < 2 {
		t.Errorf("unexpected cancellation counts dir11=%d dir12=%d: %s", dir11Count, dir12Count, toJSON(cancs))
	}

	// 4. getCancelledStopsForLine without direction returns stops from both directions.
	allCancelled := tr.getCancelledStopsForLine("L1", avisos, nowF, nil)
	if v, ok := allCancelled.Get("1019"); !ok || v != "Obres L1" {
		t.Errorf("expected stop 1019 mapped to 'Obres L1', got %v (ok=%v)", v, ok)
	}
	if v, ok := allCancelled.Get("1005"); !ok || v != "Tall direcció desconeguda" {
		t.Errorf("expected stop 1005 mapped to 'Tall direcció desconeguda', got %v (ok=%v)", v, ok)
	}
	if v, ok := allCancelled.Get("1016"); !ok || v != "Tall sense adreça" {
		t.Errorf("expected stop 1016 mapped to 'Tall sense adreça', got %v (ok=%v)", v, ok)
	}

	// 5. getCancelledStopsForLine with direction "1" (dirKey "11") excludes dirKey "12"-only stop 1005.
	dir11Cancelled := tr.getCancelledStopsForLine("1", avisos, nowF, "1")
	if v1019, ok1 := dir11Cancelled.Get("1019"); !ok1 || v1019 != "Obres L1" {
		t.Errorf("dir 1 (dirKey 11) missing expected stop 1019: %v (ok=%v)", v1019, ok1)
	}
	if v1016, ok2 := dir11Cancelled.Get("1016"); !ok2 || v1016 != "Tall sense adreça" {
		t.Errorf("dir 1 (dirKey 11) missing expected stop 1016: %v (ok=%v)", v1016, ok2)
	}
	if dir11Cancelled.Has("1005") {
		t.Errorf("dir 1 (dirKey 11) should exclude dir 12 stop 1005")
	}

	// 6. getCancelledStopsForLine with direction "0" (dirKey "12") excludes dirKey "11"-only stop 1019.
	dir12Cancelled := tr.getCancelledStopsForLine("1", avisos, nowF, "0")
	if v1005, ok1 := dir12Cancelled.Get("1005"); !ok1 || v1005 != "Tall direcció desconeguda" {
		t.Errorf("dir 0 (dirKey 12) missing expected stop 1005: %v (ok=%v)", v1005, ok1)
	}
	if v1016, ok2 := dir12Cancelled.Get("1016"); !ok2 || v1016 != "Tall sense adreça" {
		t.Errorf("dir 0 (dirKey 12) missing expected stop 1016: %v (ok=%v)", v1016, ok2)
	}
	if dir12Cancelled.Has("1019") {
		t.Errorf("dir 0 (dirKey 12) should exclude dir 11 stop 1019")
	}
}
