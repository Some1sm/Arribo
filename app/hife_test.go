package main

import (
	"testing"
	"time"
)

func TestHifeFollowsTheBuses(t *testing.T) {
	body := []byte(`[{"latitude":"41.1983980","longitude":"1.5994780","active":true},{"latitude":"0","longitude":"0","active":true},{"latitude":"41.20","longitude":"1.60","active":false}]`)
	points, err := parseHifeBuses(body)
	if err != nil || len(points) != 1 || points[0].lat != 41.198398 {
		t.Fatalf("%v, %v", points, err)
	}
	if _, err := parseHifeBuses([]byte("<html>")); err == nil {
		t.Error("a web page is not an answer")
	}

	way := rtLineDirection{DirectionID: 0, Headsign: "Estació"}
	for i := 0; i < 4; i++ {
		way.Stops = append(way.Stops, &rtLineStop{ID: "S", Lat: 41.19 + 0.005*float64(i), Lon: 1.6})
		way.Geometry = append(way.Geometry, [2]float64{41.19 + 0.005*float64(i), 1.6})
	}
	op := &rtCatalogOp{AgencyID: atmUrbanAgencyID, Lines: []rtRoute{{Code: "CAL-L1", Name: "Línia 1"}},
		Profiles: map[string]*rtLineProfile{"CAL-L1": {Code: "CAL-L1", Directions: []rtLineDirection{way}}}}
	rtCatalog.Store(atmUrbanAgencyID, op)
	defer rtCatalog.Delete(atmUrbanAgencyID)
	c := &hifeClient{}
	hifeLive.Store(c)
	defer hifeLive.Store(nil)

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, madrid)
	l := hifeLines[0]
	c.observe(l, []hifePoint{{41.192, 1.6}, {41.202, 1.6}}, now)
	first := c.live("", "", "both", now)
	next := now.Add(25 * time.Second)
	c.observe(l, []hifePoint{{41.2035, 1.6}, {41.1935, 1.6}}, next) // the other way round
	then := c.live("", "", "both", next)
	if len(first) != 2 || len(then) != 2 || first[0].id != then[0].id || then[0].lat != 41.1935 {
		t.Fatalf("each bus keeps its name: %+v, then %+v", first, then)
	}
	buses, ok := hifeLineBuses(op, atmUrbanAgencyID, "CAL-L1", "0", next)
	if !ok || len(buses) != 2 {
		t.Fatalf("line view: %v %s", ok, toJSON(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("isRealTime") != true || o.Get("vehicleRef") != nil || o.Get("positionSource") != "hife_gps_unofficial" || o.Get("destination") != "Estació" || o.Num("bearing") > 5 {
		t.Errorf("a GPS bus: %s", toJSON(o))
	}
	if _, ok := hifeLineBuses(op, atmUrbanAgencyID, "AMP-L1", "0", next); ok {
		t.Error("a line without GPS stays on its timetable")
	}
	if got := c.live("", "", "both", next.Add(hifeBusMaxAge+time.Second)); len(got) != 0 {
		t.Errorf("%d buses nobody reports any more", len(got))
	}
	// Parked with its receiver on.
	for at := next; at.Before(next.Add(hifeStillMax + 2*time.Minute)); at = at.Add(time.Minute) {
		c.observe(l, []hifePoint{{41.2035, 1.6}}, at)
	}
	if got := c.live("", "", "both", next.Add(hifeStillMax+90*time.Second)); len(got) != 0 {
		t.Errorf("a parked bus: %+v", got)
	}
}

func TestSomeLinesLiveNamesOnlyWhatIsOn(t *testing.T) {
	for _, k := range []string{"ARRIBO_MONBUS", "ARRIBO_GIRONA", "ARRIBO_HIFE", "ARRIBO_FIGUERES", "ARRIBO_AMB_VEHICLES"} {
		t.Setenv(k, "")
	}
	if got := someLinesLive(gencatBusAgencyID) + someLinesLive(atmUrbanAgencyID); got != "" {
		t.Fatalf("nothing is on, got %q", got)
	}
	t.Setenv("ARRIBO_MONBUS", "1")
	t.Setenv("ARRIBO_HIFE", "1")
	if got := someLinesLive(gencatBusAgencyID); got != monbusAttribution {
		t.Errorf("gencat_bus = %q", got)
	}
	if got := someLinesLive(atmUrbanAgencyID); got != hifeAttribution+" · "+monbusAttribution {
		t.Errorf("atm_urban = %q", got)
	}
	if got := someLinesLive(tmbAgencyID); got != "" {
		t.Errorf("tmb = %q, its live data is not only on some lines", got)
	}
}
