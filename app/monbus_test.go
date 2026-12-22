package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func monbusTestRow(line, start string, inSec int, theoric, asked time.Time, online bool) string {
	return fmt.Sprintf(`{"vehicleId":"1065","departureTime":%d,"lineCode":"%s","timeStamp":"%s","theoricTime":"%d","tripStart":"%s","online":%v,"vehicleCode":"700"}`,
		inSec, line, asked.In(madrid).Format("2006-01-02 15:04:05"), theoric.Unix(), start, online)
}

func TestMonbusLineCodes(t *testing.T) {
	const theirs = "La Hispano Igualadina, SL"
	op := &rtCatalogOp{Lines: []rtRoute{
		{Code: "L0371", Name: "Igualada - Barcelona pel Bruc", SubAgency: theirs},
		{Code: "L1625", Name: "(e6) Barcelona - Vilafranca del Penedès", SubAgency: theirs},
		{Code: "L1177", Name: "(e6) Figueres - Roses", SubAgency: "Another, SA"},
		{Code: "L1893", Name: "(490) Vilafranca del Penedès - Campus UAB", SubAgency: theirs},
	}}
	for in, want := range map[string]string{"0371": "L0371", "371": "L0371", "L0371": "L0371", "e6": "L1625", "0490": "L1893", "1177": "", "e99": ""} {
		if got := monbusLineCode(op, in); got != want {
			t.Errorf("%s is %q, not %q", in, got, want)
		}
	}
}

func TestMonbusFollowsTheSite(t *testing.T) {
	tt := runTestTimetable(t, gencatBusAgencyID, "L0371", "La Hispano Igualadina")
	op := &rtCatalogOp{Lines: []rtRoute{{Code: "L0371", SubAgency: "La Hispano Igualadina, SL"}}}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 22, h, m, 0, 0, madrid) }
	now := at(10, 6)
	asked := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		if asked == "/monbus/quiet one" {
			fmt.Fprint(w, "{}")
			return
		}
		// Trip A, due at its fifth stop at 10:09 by their timetable (10:08 by ours) and expected at 10:12.
		fmt.Fprintf(w, `{"departureTimes":[%s,%s,%s]}`, monbusTestRow("0371", "36000", 360, at(10, 9), now, true),
			monbusTestRow("0371", "37200", 1560, at(10, 29), now, false), monbusTestRow("9999", "36000", 60, at(10, 5), now, true))
	}))
	defer srv.Close()
	c := newMonbusClient(srv.URL, srv.Client(), []monbusStop{{"quiet one", "Nowhere"}, {"08700", "Pl. 5"}})
	ctx := context.Background()
	for i := range c.stops {
		if n, wait := c.due(now); n != i || wait > 0 {
			t.Fatalf("stop %d is next in %v", n, wait)
		}
		if err := c.ask(ctx, i, now); err != nil {
			t.Fatal(err)
		}
	}
	if n, wait := c.due(now); n != 1 || wait != monbusLiveEvery {
		t.Errorf("the stop with a bus is asked every minute: %d in %v", n, wait)
	}
	if err := c.rebuild(ctx, tt, op, now); err != nil {
		t.Fatal(err)
	}
	monbusLive.Store(c)
	defer monbusLive.Store(nil)

	buses := monbusBuses("L0371", "both", now)
	if len(buses) != 1 {
		t.Fatalf("%d buses", len(buses))
	}
	// 6 minutes before the end of a trip of 8: at a quarter of it, 4 minutes late.
	b := buses[0]
	if b.tripID != "A" || b.number != "700" || b.delayMins != 4.0 || math.Abs(b.lat-41.405) > 1e-4 {
		t.Errorf("trip A at its second stop, 4 min late: %+v", b)
	}
	o := b.toJSON(op, now)
	if o.Get("isEstimated") != true || o.Get("unofficial") != true || o.Get("vehicleRef") != "700" || o.Get("positionSource") != "monbus_predictions" {
		t.Errorf("an estimated bus: %s", toJSON(o))
	}
	s := &rtSnapshot{AgencyID: gencatBusAgencyID}
	s.addOutsideDelays(now)
	if d, ok := s.TripDelays["A"]; !ok || d != 240 || s.UnofficialDelays == "" {
		t.Errorf("the delay for the boards: %v %q", s.TripDelays, s.UnofficialDelays)
	}
	if got := monbusBuses("", "both", now.Add(monbusAnswerAge+time.Minute)); len(got) != 0 {
		t.Errorf("an old answer still draws %d buses", len(got))
	}
}

// A trip that left before midnight belongs to the day it left on.
func TestMonbusServiceDay(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 10, 0, 0, madrid)
	seen, err := parseMonbusTimes([]byte(`{"departureTimes":[`+monbusTestRow("0371", "84600", 300, now.Add(2*time.Minute), now, true)+`]}`), now)
	if err != nil || len(seen) != 1 {
		t.Fatalf("%v, %v", seen, err)
	}
	if day := seen[0].day.Add(12 * time.Hour).In(madrid).Format("20060102"); day != "20261222" {
		t.Errorf("service day %s", day)
	}
	if got, err := parseMonbusTimes([]byte("{}"), now); err != nil || len(got) != 0 {
		t.Errorf("nothing due: %v, %v", got, err)
	}
}

func TestMonbusSameStopPrefersTheShelterNumber(t *testing.T) {
	site := monbusStop{"MB0233", "Pl. Rebato"}
	if got := monbusSameStop(site, "pl. Rebato (c. Francesc Layret) MB0233"); got != 2 {
		t.Errorf("same number = %v", got)
	}
	if got := monbusSameStop(site, "pl. Rebato (c. Francesc Layret) MB0234"); got != 1 {
		t.Errorf("same name, another number = %v", got)
	}
	if got := monbusSameStop(monbusStop{"3201", "Barcelona Sants"}, "Estació de Sants 3201"); got != 1 {
		t.Errorf("a code that is not a shelter number must go by name, got %v", got)
	}
}
