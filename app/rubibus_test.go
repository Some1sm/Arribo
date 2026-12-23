package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func rubibusTestOp() *rtCatalogOp {
	way := func(dir int, headsign string, stops ...string) rtLineDirection {
		d := rtLineDirection{DirectionID: dir, Headsign: headsign}
		for i, s := range stops {
			d.Stops = append(d.Stops, &rtLineStop{ID: s, Name: "Stop " + s, Lat: 41.48 + float64(i)*0.004, Lon: 2.03})
			d.Geometry = append(d.Geometry, [2]float64{41.48 + float64(i)*0.004, 2.03})
		}
		return d
	}
	south := func(d rtLineDirection) rtLineDirection {
		slices.Reverse(d.Geometry)
		for i := range d.Stops {
			d.Stops[i].Lat = d.Geometry[i][0]
		}
		return d
	}
	return &rtCatalogOp{
		AgencyID: rubibusAgencyID,
		Lines:    []rtRoute{{Code: "2", Name: "CAN VALLHONRAT - EL PINAR"}, {Code: "5", Name: "CAN ROSÉS - ESTACIÓ"}},
		Profiles: map[string]*rtLineProfile{
			"2": {Code: "2", Directions: []rtLineDirection{
				way(0, "El Pinar", "RUB_1", "RUB_2", "RUB_3", "RUB_4", "RUB_5"),
				south(way(1, "Can Vallhonrrat", "RUB_5", "RUB_14", "RUB_13", "RUB_12", "RUB_1")),
			}},
			"5": {Code: "5", Directions: []rtLineDirection{way(0, "Estació RubÍ+D", "RUB_20", "RUB_3", "RUB_4", "RUB_21")}},
		},
	}
}

func rubibusRow(line, dest string, lat, lon float64, at time.Time, now time.Time) string {
	return fmt.Sprintf(`{"idBusLine":"L-%s","idBusSAE":"%s","desArrivalBusStop":"%s","latitude":"%.6f","longitude":"%.6f","arrivalTime":"%s","minutesArrive":%d}`,
		line, line, dest, lat, lon, at.In(madrid).Format("15:04:05"), int(at.Sub(now).Minutes()))
}

func rubibusBody(rows ...string) []byte {
	b, _ := json.Marshal(map[string]string{"jsontraffics2": "[" + strings.Join(rows, ",") + "]"})
	return b
}

func TestRubibusParse(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 58, 0, 0, madrid)
	arrs, err := parseRubibusETAs(rubibusBody(
		rubibusRow("5", "Estació RubÍ+D", 41.49, 2.03, now.Add(9*time.Minute+30*time.Second), now),
		rubibusRow("2", "El Pinar", 41.485, 2.036, now.Add(time.Minute+10*time.Second), now),
		rubibusRow("2", "El Pinar", 0, 0, now.Add(40*time.Minute), now),
	), now)
	if err != nil || len(arrs) != 3 {
		t.Fatalf("got %d arrivals, err %v", len(arrs), err)
	}
	if arrs[0].Line != "2" || !arrs[0].HasPos || !arrs[0].At.Equal(now.Add(70*time.Second)) {
		t.Errorf("first arrival = %+v", arrs[0])
	}
	if want := now.Add(9*time.Minute + 30*time.Second); !arrs[1].At.Equal(want) {
		t.Errorf("a time past midnight is the next day: got %v, want %v", arrs[1].At, want)
	}
	if arrs[2].HasPos {
		t.Error("0,0 is a receiver without a fix, not a position")
	}
	for _, bad := range []string{"<html></html>", `{}`} {
		if _, err := parseRubibusETAs([]byte(bad), now); err == nil {
			t.Errorf("%q is not an answer", bad)
		}
	}
	for _, none := range []string{"", `{"jsontraffics2":"[]"}`} {
		if got, err := parseRubibusETAs([]byte(none), now); err != nil || len(got) != 0 {
			t.Errorf("%q means no buses: %v %v", none, got, err)
		}
	}
}

func TestRubibusTracker(t *testing.T) {
	op, now := rubibusTestOp(), time.Date(2026, 12, 22, 20, 0, 0, 0, madrid)
	at := func(min float64) time.Time { return now.Add(time.Duration(min * float64(time.Minute))) }
	see := func(line, dest string, lat, lon, min float64) rubibusArrival {
		return rubibusArrival{Line: line, Dest: dest, Lat: lat, Lon: lon, HasPos: true, At: at(min)}
	}
	var tr rubibusTracker
	ids := tr.observe(op, "RUB_4", []rubibusArrival{
		see("2", "El Pinar", 41.482, 2.03, 5),
		see("2", "El Pinar", 41.492, 2.03, 25),
		see("2", "El Pinar", 41.482, 2.03, 45), // the first one again, a lap later
	}, now)
	if ids[0] == "" || ids[0] != ids[2] || ids[0] == ids[1] {
		t.Fatalf("one position is one bus: %v", ids)
	}
	tr.observe(op, "RUB_12", []rubibusArrival{
		see("2", "Can Vallhonrrat", 41.492, 2.03, 8),
		see("2", "Can Vallhonrrat", 41.482, 2.03, 28),
	}, now.Add(4*time.Second))
	dirs := map[string]int{}
	for _, b := range tr.list(now.Add(5 * time.Second)) {
		dirs[b.id] = b.dir
	}
	if len(dirs) != 2 || dirs[ids[0]] != 0 || dirs[ids[1]] != 1 {
		t.Fatalf("a bus runs towards the end it reaches first: %v", dirs)
	}

	// They cross: closer to the other's last place, told apart by their times.
	later := now.Add(30 * time.Second)
	next := tr.observe(op, "RUB_4", []rubibusArrival{
		see("2", "El Pinar", 41.4845, 2.03, 5),
		see("2", "El Pinar", 41.4895, 2.03, 25),
		see("5", "Estació RubÍ+D", 41.4845, 2.03, 3),
	}, later)
	if next[0] != ids[0] || next[1] != ids[1] || next[2] == ids[0] {
		t.Errorf("buses changed name: %v, were %v", next, ids)
	}
	for _, b := range tr.list(later) {
		if b.id == ids[0] && (!b.hasBrg || b.bearing > 5 && b.bearing < 355) {
			t.Errorf("it moved north, bearing %v", b.bearing)
		}
	}
	if n := len(tr.list(later.Add(rubibusBusMaxAge + time.Minute))); n != 0 {
		t.Errorf("%d buses nobody reports any more", n)
	}

	// Past the last stop asked it is listed for the way back, but drives north.
	last := later.Add(20 * time.Second)
	tr.observe(op, "RUB_12", []rubibusArrival{see("2", "Can Vallhonrrat", 41.4875, 2.03, 20)}, last)
	for _, b := range tr.list(last) {
		if b.id == ids[0] && b.dir != 0 {
			t.Errorf("it still runs north, towards El Pinar: direction %d", b.dir)
		}
	}

	bus := tr.list(later)[0]
	shown := bus.feedBus(op)
	o := shown.toJSON(op, later.Add(20*time.Second))
	if o.Get("isRealTime") != true || o.Get("isEstimated") != false || o.Get("ageSec") != 20.0 || o.Get("vehicleRef") != nil {
		t.Errorf("a GPS bus without a number: %v", toJSON(o))
	}
}

func TestRubibusFollowsTheSite(t *testing.T) {
	const newID = "com_ado_portlet_parada_AdoParadaPortlet_INSTANCE_new123"
	asked, pages := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			pages++
			fmt.Fprintf(w, `<script>_%s_cmd</script>`, newID)
			return
		}
		asked++
		if r.URL.Query().Get("p_p_id") != newID || r.FormValue("_"+newID+"_busStopID") != "4" {
			w.WriteHeader(http.StatusForbidden) // an unknown block
			return
		}
		now := time.Now()
		_, _ = w.Write(rubibusBody(rubibusRow("2", "El Pinar", 41.485, 2.03, now.Add(4*time.Minute), now)))
	}))
	defer srv.Close()
	rtCatalog.Store(rubibusAgencyID, rubibusTestOp())
	defer rtCatalog.Delete(rubibusAgencyID)
	c := newRubibusClient(srv.URL, srv.Client())
	rubibusLive.Store(c)
	defer rubibusLive.Store(nil)

	now := time.Now()
	out := rubibusLiveDepartures(context.Background(), rtLineStop{ID: "RUB_4", Name: "Stop"}, "2", "0", now)
	if out == nil || asked != 2 || pages != 1 {
		t.Fatalf("board %v after %d requests and %d pages", out, asked, pages)
	}
	dep := out.Get("departures").([]any)[0].(*Obj)
	if dep.Get("isRealTime") != true || dep.Get("delayBadgeText") != "Previsió" || !strings.HasPrefix(fmt.Sprint(dep.Get("vehicleId")), "GPS_2_") {
		t.Errorf("departure = %v", toJSON(dep))
	}
	if again := rubibusLiveDepartures(context.Background(), rtLineStop{ID: "RUB_4"}, "2", "1", now); again != nil || asked != 2 {
		t.Errorf("the other way has no bus here and the answer is kept: %v, %d requests", again, asked)
	}
	if got := rubibusLineBuses(rubibusCatalog(), "2", "0", now); len(got) != 1 {
		t.Errorf("line 2 shows %d buses", len(got))
	}
	if n := len(rubibusAllVehicles(now, &trainBox{minLat: 40, minLon: 0, maxLat: 41, maxLon: 1})); n != 0 {
		t.Errorf("%d buses outside the map shown", n)
	}
	if _, err := c.stopArrivals(context.Background(), "RUB_4&x=1", now); err == nil {
		t.Error("only stop numbers are asked for")
	}
}

func TestPickCoverStops(t *testing.T) {
	all := func(string) bool { return true }
	got := pickCoverStops(rubibusTestOp(), all, 10, 0.1)
	if len(got) != 2 || got[0].stopID != "RUB_4" || got[1].stopID != "RUB_12" {
		t.Fatalf("the shared late stop, then the other way: %+v", got)
	}
	if !got[0].lines["2"] || !got[0].lines["5"] {
		t.Errorf("lines of the first stop: %v", got[0].lines)
	}
	if n := len(pickCoverStops(rubibusTestOp(), all, 1, 0.1)); n != 1 {
		t.Errorf("asked for one stop, got %d", n)
	}
	if n := len(pickCoverStops(nil, all, 5, 0.1)); n != 0 {
		t.Errorf("no catalog, %d stops", n)
	}
}

func TestMovTurnTooLateIsLeftForOthers(t *testing.T) {
	p := &movPoller{minGap: 30 * time.Second, until: time.Now().Add(25 * time.Second)}
	before := p.until
	short, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := p.takeTurn(short); err == nil || !p.until.Equal(before) {
		t.Errorf("a turn nobody will use was taken: err %v", err)
	}
	long, cancel2 := context.WithTimeout(context.Background(), movHubWait)
	defer cancel2()
	if wait, err := p.takeTurn(long); err != nil || wait < 20*time.Second || !p.until.After(before) {
		t.Errorf("wait %v, err %v", wait, err)
	}
}

// With a timetable row among them, moventis.es sends the rows as an object.
func TestMovRowsAsObject(t *testing.T) {
	body := []byte(`[{"idLinea":134,"trayectos":{"AGRÒNOMS":{"0":{"minutos":"17 min 18 s","real":"S"},"1":{"minutos":"23 min 02 s","real":"S"},"00141":{"minutos":"41' 00''","real":"N","hora":"22:04"}},"TANATORI":[{"minutos":"00 min 33 s","real":"S"}]}}]`)
	lleida, err := parseLleidaStopTimes(body)
	if err != nil || len(lleida) != 3 || lleida[1].Headsign != "AGRÒNOMS" || lleida[1].EtaSec != 17*60+18 {
		t.Errorf("Lleida: %+v, err %v", lleida, err)
	}
	nap, err := parseMovNapStopTimes(body)
	if err != nil || len(nap) != 3 {
		t.Errorf("NAP networks: %+v, err %v", nap, err)
	}
}
