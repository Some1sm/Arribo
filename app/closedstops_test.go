package main

import (
	"testing"
	"time"
)

// Moventis gives the stop that stands in for a closed one its number.
func TestMoventisClosedStopsAreThoseWithAStandIn(t *testing.T) {
	g := &gcData{Lines: []gcLine{{Code: "C10", Directions: []gcDir{{Stops: []gcStop{
		{ID: "PF1", Code: "10", Name: "Pl. Major", Lat: 41.45, Lon: 2.24},
		{ID: "PF2", Code: "48", Name: "av. Alfons XIII - c. Sagrada Família", Lat: 41.451, Lon: 2.241},
		{ID: "PF3", Code: "90", Name: "Lluny", Lat: 41.9, Lon: 2.9},
		{ID: "PF4", Code: "70", Name: "Encara hi para", Lat: 41.46, Lon: 2.25},
	}}}}}}
	first := &rtLineStop{ID: "1", Name: "Pl. Major", StopCode: "10", Lat: 41.45, Lon: 2.24}
	standIn := &rtLineStop{ID: "7183", Name: "(Habilitada) Jumilla / Av. Maresme", StopCode: "48", Lat: 41.4525, Lon: 2.2415}
	prof := &rtLineProfile{Directions: []rtLineDirection{{DirectionID: 1, Stops: []*rtLineStop{
		first, standIn,
		{ID: "8", Name: "(Habilitada) Una altra", StopCode: "90", Lat: 41.453, Lon: 2.242}, // too far to be the same
		{ID: "9", Name: "(Habilitada) Sense número", Lat: 41.454, Lon: 2.243},
		{ID: "10", Name: "(Habilitada) Provisional", StopCode: "70", Lat: 41.4601, Lon: 2.2502},
		{ID: "11", Name: "Encara hi para", StopCode: "71", Lat: 41.46, Lon: 2.25}, // open after all
		{ID: "12", Name: "S'ha mogut", StopCode: "19", Lat: 41.47, Lon: 2.26},
	}}}}
	got := movClosedStops(g, "C-10", prof)
	if len(got) != 1 {
		t.Fatalf("closed stops = %+v", got)
	}
	o := got[0].json()
	if o.Str("id") != "PF2" || o.Str("beforeId") != "7183" || o.Str("dirId") != "1" || o.Get("isCancelled") != true || o.ObjAt("useStop").Str("name") != "Jumilla / Av. Maresme" {
		t.Errorf("%s", toJSON(o))
	}
	if list := movClosedStops(g, "C-30", prof); len(list) != 0 {
		t.Errorf("another line's stop: %+v", list)
	}
}

// The three of the C-10 in Badalona, with the file the site has.
func TestMoventisClosedStopsOfTheC10(t *testing.T) {
	g, err := readGencat("../src/data/gencat_casas.json")
	if err != nil {
		t.Fatal(err)
	}
	for number, name := range map[string]string{"48": "av. Alfons XIII - c. Sagrada Família", "4040": "av. Alfons XIII - c. Huelva", "4050": "av. Alfons XIII - c. Sant Lluc"} {
		if s := g.stopWithCode("C-10", number); s == nil || s.Name != name {
			t.Errorf("stop %s = %+v, want %s", number, s, name)
		}
	}
}

func shutTestNotices(t *testing.T, agency string, list []railAlert) {
	t.Helper()
	prev := rtLivePollers.Load()
	t.Cleanup(func() { rtLivePollers.Store(prev) })
	p := &rtPoller{src: rtSource{AgencyID: agency}}
	p.alerts.Store(&list)
	rtLivePollers.Store(&[]*rtPoller{p})
}

// A stop taken out of the timetable goes back to its line's page, and one that is
// still there is marked.
func TestStopsClosedByANotice(t *testing.T) {
	const agency = "amb"
	data := t.TempDir()
	t.Setenv("DATA_DIR", data)
	t.Setenv("ARRIBO_GTFS_DIR", data)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })
	tt, _ := importTestTimetableInDir(t, data, agency, map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nA,AMB,http://x,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR,A,B25,Badalona,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon\n1,Inici,41.4400,2.2400\n2,Mig,41.4450,2.2400\n3,Final,41.4500,2.2400\n" +
			"50,Tancada,41.4470,2.2405\n60,D'una altra línia,41.4900,2.2900\n70,Mig (nou),41.4450,2.2401\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id\nR,S,T,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT,08:00:00,08:00:00,1,1\nT,08:05:00,08:05:00,2,2\nT,08:10:00,08:10:00,3,3\n",
	})
	lines, err := tt.catalogRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := tt.lineProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	info := operatorInfo{ID: agency, Name: "AMB", Mode: "bus"}
	op := &rtCatalogOp{AgencyID: agency, Mode: "bus", Lines: lines, Profiles: profilesByCode(profiles, info)}
	code := lines[0].Code
	now := time.UnixMilli(nowMs())
	stops := []railAlertStop{{ID: "2", Name: "Mig"}, {ID: "50", Name: "Tancada"}, {ID: "60", Name: "D'una altra línia"}, {ID: "70", Name: "Mig (nou)"}}
	shutTestNotices(t, agency, []railAlert{{ID: "n1", AgencyID: agency, Lang: "ca", Header: "Parades anul·lades per obres", Description: "Per obres queden anul·lades les parades següents.",
		Effect: "NO_SERVICE", URL: "https://example.invalid/n1", Lines: []string{"B25"}, Stops: stops,
		Periods: []TimeRange{{Start: uint64(now.Unix() - 3600), End: uint64(now.Unix() + 86400)}}}})

	details := railLineDetails(info, op, code, "0", nil, now)
	var marked []string
	for _, x := range details.Arr("stops") {
		if o := x.(*Obj); truthy(o.Get("isCancelled")) {
			marked = append(marked, o.Str("id")+" "+o.Str("cancelledReason"))
		}
	}
	if len(marked) != 1 || marked[0] != "2 Parades anul·lades per obres" {
		t.Errorf("marked = %q", marked)
	}
	closed := details.Arr("closedStops")
	if len(closed) != 1 || closed[0].(*Obj).Str("id") != "50" || closed[0].(*Obj).Str("url") != "https://example.invalid/n1" || closed[0].(*Obj).Get("beforeId") != nil {
		t.Errorf("closed = %s", toJSON(closed))
	}
	if len(details.Arr("stops")) != 3 || details.Get("totalStops") != 3.0 {
		t.Errorf("the closed one is counted: %s", toJSON(details.Get("totalStops")))
	}

	board := closedBoard(t.Context(), agency, code, "50", op.Profiles[code], now)
	if board == nil || board.ObjAt("stopClosed").Str("name") != "Tancada" || len(board.Arr("departures")) != 0 {
		t.Errorf("board = %s", toJSON(board))
	}
	if closedBoard(t.Context(), agency, code, "60", op.Profiles[code], now) != nil {
		t.Error("a stop of another line has a board")
	}

	// It is over.
	later := now.AddDate(0, 0, 3)
	if d := railLineDetails(info, op, code, "0", nil, later); d.Has("closedStops") || toJSONHas(d, "isCancelled") {
		t.Error("still closed after the notice")
	}
}

func toJSONHas(o *Obj, key string) bool {
	for _, x := range o.Arr("stops") {
		if x.(*Obj).Has(key) {
			return true
		}
	}
	return false
}
