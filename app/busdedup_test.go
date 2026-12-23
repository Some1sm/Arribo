package main

import (
	"path/filepath"
	"testing"
)

func lineThrough(code string, pts ...[2]float64) *rtLineProfile {
	stops := make([]rtLineStop, len(pts))
	for i, p := range pts {
		stops[i] = rtLineStop{ID: code + string(rune('a'+i)), Name: "Stop", Lat: p[0], Lon: p[1]}
	}
	return &rtLineProfile{Code: code, Directions: []rtLineDirection{{Stops: stops}}}
}

// The Generalitat's L63 (Barcelona - el Palau) was hidden as TMB's 63, which
// only shares the stops where it leaves Barcelona.
func TestLPrefixIsTheSameLineOnlyWithTheSameStops(t *testing.T) {
	shared := [][2]float64{{41.392, 2.143}, {41.388, 2.128}}
	tmb63 := lineThrough("63", shared[0], shared[1], [2]float64{41.381, 2.100}, [2]float64{41.372, 2.071})
	palau := lineThrough("L63", shared[0], shared[1], [2]float64{41.415, 1.990}, [2]float64{41.420, 1.975}, [2]float64{41.425, 1.960}, [2]float64{41.430, 1.950})

	idx := newDedicatedBusIndex()
	recordDedicatedBus(idx, tmbAgencyID, "63", tmb63)
	if w, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L1081", "L63", "Soler i Sauret, SA", palau, idx); dup {
		t.Errorf("L63 hidden as a line of %s that is not the same", w)
	}
	// The same line with and without its L is still one line.
	copy63 := lineThrough("L63", shared[0], shared[1], [2]float64{41.381, 2.100}, [2]float64{41.372, 2.071})
	if w, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L1081", "L63", "", copy63, idx); !dup || w != tmbAgencyID {
		t.Errorf("a copy of line 63 with an L: got (%q, %v), want it hidden", w, dup)
	}
}

// The ATM's file has Sarbus' ids with a prefix; the predictions of moventis.es
// need Moventis' own numbers.
func TestSarbusTimetableFromTheATMFile(t *testing.T) {
	dir := t.TempDir()
	zip, out := filepath.Join(dir, "atm.zip"), filepath.Join(dir, "moventis_sarbus.db")
	writeTestZip(t, zip, map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"SAB_1,SARBUS,https://moventis.es,Europe/Madrid\nRUB_1,Rubí,https://rubi.cat,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"SAB_24,SAB_1,L1,MIRA-SOL - NUCLI,3,F70023,FFFFFF\nSAB_22,SAB_1,.B4,BADIA - CERDANYOLA,3,,\nRUB_1,RUB_1,1,EL PINAR,3,,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nSAB_4001,Estació,41.468,2.078\nSAB_4002,Mira-sol,41.469,2.062\nRUB_3,El Pinar,41.49,2.03\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id\nSAB_24,S,SAB_T1,0\nSAB_22,S,SAB_T2,0\nRUB_1,S,RUB_T1,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nSAB_T1,08:00:00,08:00:00,SAB_4001,1\nSAB_T1,08:10:00,08:10:00,SAB_4002,2\nSAB_T2,08:00:00,08:00:00,SAB_4002,1\nSAB_T2,08:10:00,08:10:00,SAB_4001,2\nRUB_T1,08:00:00,08:00:00,RUB_3,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	})
	if err := importGTFSContext(t.Context(), movSarbusAgencyID, zip, out, nil, "", movSarbusFilter); err != nil {
		t.Fatal(err)
	}
	tt, err := openRtTimetable(out)
	if err != nil {
		t.Fatal(err)
	}
	defer tt.db.Close()
	routes, err := tt.catalogRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	profs, err := tt.lineProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	op := &rtCatalogOp{AgencyID: movSarbusAgencyID, Mode: "bus", Lines: routes, Profiles: profilesByCode(profs, movSarbusOperator)}
	_, ids := movNapLineMaps(op)
	if len(ids) != 2 || ids["L1"] != 24 || ids["B4"] != 22 {
		t.Fatalf("Moventis line ids = %v of %+v, want L1:24 B4:22", ids, op.Lines)
	}
	stops := op.Profiles["L1"].Directions[0].Stops
	if len(stops) != 2 || stops[0].ID != "4001" || stops[1].ID != "4002" {
		t.Fatalf("stops of L1 = %+v, want Moventis' own numbers", stops)
	}

	// What that timetable does not have stays on moventis.es' own timetable.
	saveAndRestoreCatalogAgencies(t, movSarbusAgencyID)
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("NAP_API_KEY", "test-nap-key")
	rtCatalog.Store(movSarbusAgencyID, op)
	have := map[string]bool{}
	for _, l := range movVallesActiveSeedLines() {
		have[l.Code] = true
	}
	if have["L1"] || have["B4"] || !have["e1"] || !have["B1"] || !have["CV1"] {
		t.Errorf("lines on moventis.es' timetable: %v, want e1, B1 and CV1 but not L1 nor B4", have)
	}
}
