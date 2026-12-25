package main

import (
	"context"
	"html"
	"slices"
	"strings"
	"testing"
	"time"
)

func laterOf(t *testing.T, board *Obj) []string {
	t.Helper()
	var out []string
	for _, x := range board.Arr("laterDepartures") {
		d := x.(*Obj)
		s := d.Str("date")[5:] + " " + d.Str("departureTime") + " " + d.Str("destination")
		if d.Get("isToday") == true {
			s += " today"
		}
		if d.Get("isFirstOfDay") == true {
			s += " first"
		}
		if truthy(d.Get("isRealTime")) {
			t.Errorf("a departure of the timetable said to be live: %s", toJSON(d))
		}
		out = append(out, s)
	}
	return out
}

func atMadrid(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", s, madrid)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// An empty board says when the next ones are, today or not.
func TestLaterDeparturesFollowAnEmptyBoard(t *testing.T) {
	pagesTestServer(t)
	const barcelona, vilassar = "Barcelona", "Vilassar de Mar - Estació"
	for _, c := range []struct {
		name, now, stop, dir string
		want                 []string
	}{
		{"late in the evening", "2026-12-28 22:00", "S1", "0", []string{
			"12-29 00:15 " + barcelona, "12-29 06:05 " + barcelona + " first", "12-29 09:00 " + vilassar, "12-29 14:35 " + barcelona, "12-30 00:15 " + barcelona}},
		{"after midnight, before the last one", "2026-12-29 00:05", "S1", "0", []string{
			"12-29 00:15 " + barcelona + " today", "12-29 06:05 " + barcelona + " today first", "12-29 09:00 " + vilassar + " today", "12-29 14:35 " + barcelona + " today", "12-30 00:15 " + barcelona}},
		{"the afternoon of the same day", "2026-12-28 09:30", "S1", "0", []string{
			"12-28 14:35 " + barcelona + " today", "12-29 00:15 " + barcelona, "12-29 06:05 " + barcelona + " first", "12-29 09:00 " + vilassar, "12-29 14:35 " + barcelona, "12-30 00:15 " + barcelona}},
		{"both directions, of this side of the street only", "2026-12-28 22:00", "S3", "both", []string{"12-29 07:10 Mataró first"}},
		{"a direction that does not call here", "2026-12-28 22:00", "S3", "0", nil},
	} {
		now := atMadrid(t, c.now)
		board := O("departures", []any{})
		addLater(t.Context(), board, gencatBusAgencyID, "c10", c.stop, c.dir, now, now)
		if got := laterOf(t, board); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestLaterDeparturesAreNotForEveryBoard(t *testing.T) {
	pagesTestServer(t)
	now := atMadrid(t, "2026-12-28 22:00")
	for name, board := range map[string]*Obj{
		"with departures": O("departures", []any{O("tripId", "A")}),
		"timetable over":  O("departures", []any{}, "noServiceToday", O("ended", "2026-06-30")),
		"closed stop":     O("departures", []any{}, "stopNotices", []any{O("kind", noticeClosed)}),
	} {
		addLater(t.Context(), board, gencatBusAgencyID, "c10", "S1", "0", now, now)
		if board.Has("laterDepartures") {
			t.Errorf("%s: %s", name, toJSON(board))
		}
	}
	board := O("departures", []any{})
	addLater(t.Context(), board, gencatBusAgencyID, "nope", "S1", "0", now, now)
	if board.Has("laterDepartures") {
		t.Error("a line nobody knows has departures")
	}
	// What the board looked at is not said again: its bus may have passed early.
	addLater(t.Context(), board, gencatBusAgencyID, "c10", "S1", "0", now.Add(3*time.Hour), now)
	if got := laterOf(t, board); len(got) == 0 || !strings.HasPrefix(got[0], "12-29 06:05") {
		t.Errorf("from 01:00 on: %q", got)
	}
}

// The endpoint of a line's stop, its place's and the page say the same.
func TestLaterDeparturesReachTheVisitor(t *testing.T) {
	s, _ := pagesTestServer(t)
	freezeTestClock(t, atMadrid(t, "2026-12-29 01:30").UnixMilli())
	s.historyQueryFn = func(context.Context, string, any, float64) (any, error) { return O("departures", []any{}), nil }
	_, st, _ := findPages(t)

	rec := getPage(t, s, "/api/line/"+gencatBusAgencyID+":c10/stop/S1/departures?direction=0")
	data := decodeObj(t, rec.Body.Bytes()).ObjAt("data")
	got := laterOf(t, data)
	if len(got) == 0 || got[0] != "12-29 06:05 Barcelona today first" {
		t.Errorf("line's stop: %q %s", got, rec.Body.String())
	}

	// By then nothing leaves the place until the evening of a day with no more.
	freezeTestClock(t, atMadrid(t, "2026-12-29 01:30").UnixMilli())
	board := O("departures", []any{}, "lines", []any{})
	addLaterOfPlace(t.Context(), board, st, time.UnixMilli(nowMs()))
	rows, lines := board.Arr("laterDepartures"), board.Arr("lines")
	if len(rows) == 0 || len(lines) == 0 {
		t.Fatalf("place: %s", toJSON(board))
	}
	for _, x := range rows {
		if n, ok := x.(*Obj).Get("line").(float64); !ok || int(n) >= len(lines) {
			t.Errorf("departure of no line: %s", toJSON(x))
		}
	}

	p := &page{l: pageEs, index: currentPages(), now: atMadrid(t, "2026-12-28 23:00")}
	p.laterList(st)
	if body := html.UnescapeString(p.String()); !strings.Contains(body, "Las siguientes, según el horario:") || !strings.Contains(body, "martes 29 de diciembre") {
		t.Errorf("page: %s", body)
	}
}

// "654 min" says nothing: those far away have their day.
func TestDeparturesHoursAwayHaveTheirDay(t *testing.T) {
	now := atMadrid(t, "2026-12-28 22:00")
	row := func(s string) *Obj { return movTheoDep("Mataró", "0", atMadrid(t, s), now) }
	near, tomorrow := row("2026-12-29 00:20"), row("2026-12-29 06:10")
	dateFarOnes(O("departures", []any{near, tomorrow}), now)
	if near.Has("date") {
		t.Errorf("in two hours: %s", toJSON(near))
	}
	if tomorrow.Str("date") != "2026-12-29" || tomorrow.Get("isToday") != false {
		t.Errorf("tomorrow: %s", toJSON(tomorrow))
	}
}
