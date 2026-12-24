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
	op := &rtCatalogOp{AgencyID: gencatBusAgencyID, Lines: []rtRoute{{Code: "L0371", SubAgency: "La Hispano Igualadina, SL"}}}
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
	c := newMonbusClient(srv.URL, srv.Client(), []monbusStop{{code: "quiet one", name: "Nowhere"}, {code: "08700", name: "Pl. 5"}})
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

	buses := monbusBuses(gencatBusAgencyID, "L0371", "both", now)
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
	if got := monbusBuses(gencatBusAgencyID, "", "both", now.Add(monbusAnswerAge+time.Minute)); len(got) != 0 {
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
	site := monbusStop{code: "MB0233", name: "Pl. Rebato"}
	if got := monbusSameStop(site, "pl. Rebato (c. Francesc Layret) MB0233"); got != 2 {
		t.Errorf("same number = %v", got)
	}
	if got := monbusSameStop(site, "pl. Rebato (c. Francesc Layret) MB0234"); got != 1 {
		t.Errorf("same name, another number = %v", got)
	}
	if got := monbusNameShare("Ctra. Valls 7", "Av. Barcelona 7"); got != 0 {
		t.Errorf("a street number is no name: %v", got)
	}
	if got := monbusNameShare("Ctra. Valls 7", "Parada 7 de la L0371"); got != 0 {
		t.Errorf("nor one among other words: %v", got)
	}
	if got := monbusNameShare("Ctra. Valls 7", "Valls 7"); got != 1 {
		t.Errorf("the same street and number: %v", got)
	}
	if got := monbusSameStop(monbusStop{code: "3201", name: "Barcelona Sants"}, "Estació de Sants 3201"); got != 1 {
		t.Errorf("a code that is not a shelter number must go by name, got %v", got)
	}
}

// Abrera's town bus is in another timetable, under a name instead of a number.
// The rows are the site's own answer for "Abrera Centre Comercial".
func TestMonbusTownBus(t *testing.T) {
	const answer = `{"departureTimes":[
 {"vehicleId":"5222","departureTime":835,"lineCode":"Urbà Abrera","lineState":1,"roundedDepartureTime":"14 min","routeId":"11912","routeCode":"BU ABR","stopCode":"AB4","timeStamp":"2026-12-24 06:57:06","routeDest":"Nucli urbà - Estació FGC","theoricTime":"1798092600","tripStart":"23400","online":true,"delay":61,"vehicleCode":"4010"},
 {"vehicleId":"5222","departureTime":1975,"lineCode":"Urbà Abrera","lineState":1,"roundedDepartureTime":"07:30 aprox.","routeId":"11912","routeCode":"BU ABR","stopCode":"AB4","timeStamp":"2026-12-24 06:57:06","routeDest":"Nucli urbà - Estació FGC","theoricTime":"1798093740","tripStart":"23400","online":true,"delay":61,"vehicleCode":"4010"}]}`
	tt, _ := importTestTimetable(t, atmUrbanAgencyID, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nAG,Monbus,http://x,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nABR_1,AG,Urbà,Nucli urbà - Estació FGC,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\n1,Nucli urbà - Estació FGC,41.515,1.900\n4,Abrera Centre Comercial,41.520,1.925\n15,Can Vilalba - Pl. de Virrei Amat,41.530,1.915\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nSVC,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id,trip_headsign\nABR_1,SVC,early,0,FGC\nABR_1,SVC,later,0,FGC\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nearly,06:30:00,06:30:00,1,1\nearly,06:46:00,06:46:00,15,2\nearly,07:10:00,07:10:00,4,3\nearly,07:20:00,07:20:00,1,4\nearly,07:29:00,07:29:00,4,5\nlater,08:00:00,08:00:00,1,1\nlater,08:09:00,08:09:00,4,2\n",
	})
	op := &rtCatalogOp{AgencyID: atmUrbanAgencyID, Lines: []rtRoute{{Code: "ABR-Urbà"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, answer) }))
	defer srv.Close()
	c := newMonbusClient(srv.URL, srv.Client(), []monbusStop{{code: "AB4", name: "Abrera Centre Comercial", agency: atmUrbanAgencyID}})
	now := time.Date(2026, 12, 24, 6, 57, 6, 0, madrid)
	if err := c.ask(t.Context(), 0, now); err != nil {
		t.Fatal(err)
	}
	if err := c.rebuild(t.Context(), tt, op, now); err != nil {
		t.Fatal(err)
	}
	// The Generalitat's lines are worked out apart, and leave this one alone.
	if err := c.rebuild(t.Context(), tt, &rtCatalogOp{AgencyID: gencatBusAgencyID}, now); err != nil {
		t.Fatal(err)
	}
	monbusLive.Store(c)
	defer monbusLive.Store(nil)
	buses := monbusBuses(atmUrbanAgencyID, "", "both", now)
	if len(buses) != 1 || buses[0].tripID != "early" || buses[0].number != "4010" || buses[0].line != "ABR-Urbà" || buses[0].agencyID != atmUrbanAgencyID {
		t.Fatalf("buses %+v", buses)
	}
	if got := monbusBuses(gencatBusAgencyID, "", "both", now); len(got) != 0 {
		t.Errorf("under the Generalitat: %+v", got)
	}
	if n := monbusVehicleCounts(now); n.Total != 1 || n.Estimated != 1 {
		t.Errorf("counted %+v", n)
	}
	s := &rtSnapshot{AgencyID: atmUrbanAgencyID}
	s.addOutsideDelays(now)
	if _, ok := s.TripDelays["early"]; !ok || s.UnofficialDelays != monbusAttribution {
		t.Errorf("nothing for the stop boards: %+v", s.TripDelays)
	}
	if monbusLineCode(op, "Urbà Esparreguera") != "" {
		t.Error("Esparreguera's line is in the other timetable")
	}
}
