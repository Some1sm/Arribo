package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func lineThrough(code string, pts ...[2]float64) *rtLineProfile {
	stops := make([]*rtLineStop, len(pts))
	for i, p := range pts {
		stops[i] = &rtLineStop{ID: code + string(rune('a'+i)), Name: "Stop", Lat: p[0], Lon: p[1]}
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

// A town line that is in both files under other codes is listed once; a line
// that only passes through the town is another line.
func TestTownLineInBothFiles(t *testing.T) {
	town := [][2]float64{{42.120, 2.760}, {42.123, 2.765}, {42.126, 2.770}, {42.129, 2.768}, {42.132, 2.764}}
	idx := newDedicatedBusIndex()
	recordDedicatedBus(idx, atmUrbanAgencyID, "BAN-L053", lineThrough("BAN-L053", town...))
	if w, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L1423", "L1423", "Transports Elèctrics Interurbans, SA -TEISA-", lineThrough("L1423", town...), idx); !dup || w != atmUrbanAgencyID {
		t.Errorf("the same town line: got (%q, %v), want it hidden", w, dup)
	}
	through := append(append([][2]float64{}, town...), [2]float64{42.10, 2.80}, [2]float64{42.05, 2.81}, [2]float64{42.00, 2.82})
	if _, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L0958", "L0958", "Unknown company", lineThrough("L0958", through...), idx); dup {
		t.Error("a line that goes on to another town was hidden")
	}
}

// Lines that a file lists without trips, or with one stop per trip, cannot be
// opened (fgc:BusBV, Sabadell N1, Sitges SL5).
func TestLinesNobodyCanRideAreNotListed(t *testing.T) {
	tt := openRailTestTimetableWith(t, map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,FGC,http://example.invalid,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,A,S1,Terrassa,2\nR2,A,BusBV,Replacement,3\nR3,A,SL5,School,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nST1,Origin,41.40,2.17\nST2,End,41.56,2.01\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nALL,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id\nR1,ALL,T1,0\nR3,ALL,T3,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,08:00:00,08:00:00,ST1,1\nT1,08:30:00,08:30:00,ST2,2\nT3,08:00:00,08:00:00,ST1,1\n",
	})
	routes, err := tt.catalogRoutes(t.Context())
	if err != nil || len(routes) != 1 || routes[0].Code != "S1" {
		t.Fatalf("lines = %+v (%v), want only S1", routes, err)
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

// Barcelona - Vallirana (e17) runs along the first half of L57A, which goes on
// to Avinyonet: it was hidden as a copy of it.
func TestALineOnTheSameRoadIsNotACopy(t *testing.T) {
	road := make([][2]float64, 20)
	for i := range road {
		road[i] = [2]float64{41.39 - float64(i)*0.002, 2.14 - float64(i)*0.02}
	}
	idx := newDedicatedBusIndex()
	recordDedicatedBus(idx, atmUrbanAgencyID, "L57A", lineThrough("L57A", road...))
	if w, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L1724", "e17", "Soler i Sauret, SA", lineThrough("e17", road[:13]...), idx); dup {
		t.Errorf("e17 hidden as a copy of %s's L57A", w)
	}
	// The Generalitat's own copy of L57A, under another code, is one.
	if _, dup := busCatalogDuplicateSuperseder(gencatBusAgencyID, "L1085", "L57M", "Soler i Sauret, SA", lineThrough("L57M", road[:19]...), idx); !dup {
		t.Error("L57M, the same line as L57A, is listed twice")
	}
}

// The lines of moventis.es are read one by one, minutes apart: Sant Cugat's go
// first, because the Generalitat's file has the others.
func TestSantCugatIsReadFirst(t *testing.T) {
	for i, l := range movVallesSeedLines[:15] {
		if !strings.HasPrefix(l.Name, "SANT CUGAT: ") {
			t.Fatalf("line %d is %s (%s), want one of Sant Cugat", i, l.Code, l.Name)
		}
	}
}
