package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// What the page answered for Font Lluminosa on 24 December 2026 at 07:46.
const figueresAnswer0746 = `[
 {"id":1,"linia":"L1","idLine":3401,"arribada":"19 min","vehicleId":79},
 {"id":2,"linia":"L2","idLine":3402,"arribada":"8 min","vehicleId":80},
 {"id":3,"linia":"L2","idLine":3402,"arribada":"08:15 aprox.","vehicleId":77}]`

func TestFigueresOnlyBusesOnTheirWay(t *testing.T) {
	now := time.Date(2026, 12, 24, 7, 46, 31, 0, madrid)
	got, err := parseFigueresArrivals([]byte(figueresAnswer0746), now)
	if err != nil || len(got) != 2 || got[0].line != "FIG-L2" || !got[0].at.Equal(now.Add(8*time.Minute)) || got[1].line != "FIG-L1" {
		t.Errorf("arrivals = %+v, %v", got, err)
	}
	for due, want := range map[string]int{"Now": 0, " 3 MIN ": 3, "0 min": 0, "08:15 aprox.": -1, "": -1, "-2 min": -1, "500 min": -1, "min": -1} {
		mins, ok := figueresMinutes(due)
		if !ok {
			mins = -1
		}
		if mins != want {
			t.Errorf("%q = %d, want %d", due, mins, want)
		}
	}
	for _, body := range []string{"", "  ", "[]"} {
		if got, err := parseFigueresArrivals([]byte(body), now); err != nil || len(got) != 0 {
			t.Errorf("%q: %v, %v", body, got, err)
		}
	}
	if _, err := parseFigueresArrivals([]byte("<html>"), now); err == nil {
		t.Error("a web page was read as an answer")
	}
}

func TestFigueresBoardAsksOnce(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		_, _ = io.WriteString(w, figueresAnswer0746)
	}))
	defer srv.Close()
	was := figueresLive
	defer func() { figueresLive = was }()
	figueresLive = &figueresClient{ask1: make(oneAtATime, 1), http: srv.Client(), baseURL: srv.URL + "/", cache: map[int]figueresAnswer{}}
	now := time.Now()
	stop := rtLineStop{ID: "FIG_5583", Name: "Font Lluminosa"}
	for _, c := range []struct {
		code  string
		buses int
	}{{"FIG-L2", 1}, {"FIG-L1", 1}, {"FIG-L3", 0}} {
		out := figueresLiveDepartures(context.Background(), stop, c.code, "", now)
		if c.buses == 0 {
			if out != nil {
				t.Errorf("%s has no bus on its way: %s", c.code, toJSON(out))
			}
			continue
		}
		deps := out.Arr("departures")
		if len(deps) != c.buses {
			t.Fatalf("%s: %s", c.code, toJSON(out))
		}
		d := deps[0].(*Obj)
		if d.Get("isRealTime") != true || d.Get("vehicleId") != nil || d.Get("delayMins") != nil || out.Get("unofficial") != true {
			t.Errorf("%s: %s", c.code, toJSON(d))
		}
	}
	if len(asked) != 1 || asked[0] != "/parada/arribades/340020" {
		t.Errorf("requests: %v", asked)
	}
	if figueresLiveDepartures(context.Background(), rtLineStop{ID: "FIG_1"}, "FIG-L1", "", now) != nil || len(asked) != 1 {
		t.Error("a stop without a number was asked for")
	}
	// Later the answer is too old to repeat.
	figueresLiveDepartures(context.Background(), stop, "FIG-L2", "", now.Add(figueresCacheTTL+time.Second))
	if len(asked) != 2 {
		t.Errorf("%d requests after the answer expired", len(asked))
	}
}

func TestFigueresIsAskedOnlyForItsLines(t *testing.T) {
	t.Setenv("ARRIBO_FIGUERES", "1")
	if !figueresBoard(atmUrbanAgencyID, "FIG-L1") || figueresBoard(atmUrbanAgencyID, "CAL-L1") || figueresBoard(gencatBusAgencyID, "FIG-L1") {
		t.Error("wrong lines")
	}
	t.Setenv("ARRIBO_FIGUERES", "")
	if figueresBoard(atmUrbanAgencyID, "FIG-L1") {
		t.Error("asked while it is off")
	}
	seen := map[int]string{}
	for id, num := range figueresStops {
		if other, twice := seen[num]; twice {
			t.Errorf("%d is both %s and %s", num, id, other)
		}
		seen[num] = id
	}
}
