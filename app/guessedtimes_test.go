package main

import (
	"html"
	"slices"
	"strings"
	"testing"
	"time"
)

// TMB publishes the hours of the main stops only: those of the rest are worked
// out from the distance, and said to be.
const untimedCalls = "A,06:05:00,06:05:00,S1,1\nA,,,S2,2\nA,06:45:00,06:45:00,S3,3\n" +
	"B,14:35:00,14:35:00,S1,1\nB,,,S2,2\nB,15:15:00,15:15:00,S3,3\n" +
	"D,09:00:00,09:00:00,S1,1\nD,,,S2,2\nD,09:10:00,09:10:00,S4,3\n" +
	"C,07:10:00,07:10:00,S3,1\nC,07:40:00,07:40:00,S2,2\nC,07:55:00,07:55:00,S4,3\n"

func TestStopsWithoutHoursHaveApproximateOnes(t *testing.T) {
	s, _ := pagesTestServerWith(t, untimedCalls)
	now := atMadrid(t, "2026-12-28 05:00")
	freezeTestClock(t, now.UnixMilli())
	tt, err := sharedRailTT.get(gencatBusAgencyID)
	if err != nil {
		t.Fatal(err)
	}

	// S2 is a fifth of the way: 5.9 km of 28.
	runs, err := tt.guessTimes(t.Context(), "C10", "S2", 0)
	if err != nil {
		t.Fatal(err)
	}
	var secs []int
	for _, r := range runs["SVC"] {
		secs = append(secs, r.sec)
	}
	slices.Sort(secs)
	if len(secs) != 3 || secs[0] < 6*3600+11*60 || secs[0] > 6*3600+16*60 || secs[2]-secs[0] != 8*3600+30*60 {
		t.Errorf("guessed %v", secs)
	}
	if runs, _ := tt.guessTimes(t.Context(), "C10", "S2", 1); len(runs) != 0 {
		t.Errorf("a stop with its hours has guessed ones: %v", runs)
	}

	x := currentPages()
	st, line := x.stopOf(gencatBusAgencyID+":c10", "S2"), x.byRef[gencatBusAgencyID+":c10"]
	days, err := stopDayOfLines(t.Context(), st, []*pageLine{line}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if want := d.Dir.ID == "0"; d.Approx != want || len(d.Secs) == 0 {
			t.Errorf("direction %s: approx %v, %v", d.Dir.ID, d.Approx, d.Secs)
		}
	}

	// The board looked two hours ahead and had no hours to say.
	board := O("departures", []any{})
	addLater(t.Context(), board, gencatBusAgencyID, "c10", "S2", "0", now.Add(2*time.Hour), now)
	rows := board.Arr("laterDepartures")
	if len(rows) != 3 {
		t.Fatalf("later: %s", toJSON(board))
	}
	for _, r := range rows {
		if r.(*Obj).Get("isApproximate") != true {
			t.Errorf("a guess said to be published: %s", toJSON(r))
		}
	}

	body := getPage(t, s, "/api/line/"+gencatBusAgencyID+":c10/schedule?stopId=S2").Body.String()
	if strings.Count(body, `"approximate":true`) != 1 {
		t.Errorf("timetable: %s", body)
	}
	body = html.UnescapeString(getPage(t, s, "/parada/"+st.Slug).Body.String())
	if !strings.Contains(body, "≈ 06:1") || !strings.Contains(body, "Hores aproximades") {
		t.Error("the stop's page does not say that its hours are approximate")
	}
}

// After a day nobody knows, the one after is not "the next".
func TestLaterDeparturesStopAtAnUnknownDay(t *testing.T) {
	pagesTestServer(t)
	now := atMadrid(t, "2026-12-28 22:00")
	x := currentPages()
	ref := gencatBusAgencyID + ":c10"
	st, line := x.stopOf(ref, "S1"), x.byRef[ref]
	dir := &line.Dirs[0]
	day := func(d *stopLineDay) laterDay {
		d.Line, d.Dir = line, dir
		return laterDay{time.Now(), []*stopLineDay{d, {Line: line, Dir: dir, Ends: true}}}
	}
	key := func(date string) string { return ref + "\x00" + st.Slug + "\x00" + date }
	ask := func(second *stopLineDay) []laterDeparture {
		laterRead.Lock()
		laterRead.pages, laterRead.of = x, map[string]laterDay{
			key("20261228"): day(&stopLineDay{}),
			key("20261229"): day(second),
			key("20261230"): day(&stopLineDay{Secs: []int{17*3600 + 32*60}}),
		}
		laterRead.Unlock()
		return laterDepartures(t.Context(), x, st, ref, []*pageLine{line}, allTheirDays, now, now)
	}
	if got := ask(&stopLineDay{Unknown: true}); len(got) != 0 {
		t.Errorf("after an unknown day: %+v", got)
	}
	got := ask(&stopLineDay{})
	if len(got) != 1 || got[0].at.Format("02 15:04") != "30 17:32" {
		t.Fatalf("after a day without service: %+v", got)
	}
	if got[0].first {
		t.Error("17:32 is not the first of the morning")
	}
}
