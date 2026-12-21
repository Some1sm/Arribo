package main

import (
	"context"
	"database/sql"
	"math"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestInferRouteDirections(t *testing.T) {
	seqs := map[string][]string{
		"long":   {"A", "B", "C", "D", "E"}, // reference: most stops
		"same":   {"B", "C", "D"},
		"back":   {"E", "D", "C"},
		"zback":  {"E", "D", "C", "B", "A"}, // ties with long; long wins by id
		"branch": {"X", "Y", "C", "D"},      // shares C, D in order
		"one":    {"X", "C"},                // only one shared stop: unknown
		"none":   {"X", "Y"},                // no shared stop: unknown
	}
	got := inferRouteDirections(seqs)
	// "one" and "none" get a direction through "branch", which they overlap.
	want := map[string]int{"long": 0, "same": 0, "back": 1, "zback": 1, "branch": 0, "one": 0, "none": 0}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for id, d := range want {
		if g, ok := got[id]; !ok || g != d {
			t.Errorf("%s: got %v (%v), want %d", id, g, ok, d)
		}
	}
	// A stop the reference visits twice (a loop) does not decide.
	loop := inferRouteDirections(map[string][]string{
		"ref": {"A", "B", "C", "B", "D"},
		"t":   {"B", "C"}, // B is ambiguous; C alone is one stop: unknown
		"u":   {"D", "C"},
	})
	if _, ok := loop["t"]; ok {
		t.Errorf("loop: t should stay unknown, got %v", loop)
	}
	if loop["u"] != 1 {
		t.Errorf("loop: u got %v, want 1", loop)
	}
}

// TestImportInfersDirections: a feed without direction_id gets directions
// from stop order; one with direction_id keeps the operator's.
func TestImportInfersDirections(t *testing.T) {
	feed := railTestFeed()
	feed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,shape_id\n" +
		"RL6,S,short,Gràcia,\nRL6,S,long,Pl. Catalunya,SH\nRL6,S,back,,\n"
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()
	for trip, want := range map[string]int{"short": 0, "long": 0, "back": 1} {
		if got := tt.tripDirection(ctx, trip); got != want {
			t.Errorf("%s: direction %d, want %d", trip, got, want)
		}
	}
	var v string
	if err := tt.db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'import_format'`).Scan(&v); err != nil || v != gtfsImportFormat {
		t.Errorf("import_format %q %v", v, err)
	}

	// The operator's own direction_id is kept as sent (here reversed on purpose).
	feed = railTestFeed()
	feed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
		"RL6,S,short,Gràcia,1,\nRL6,S,long,Pl. Catalunya,1,SH\nRL6,S,back,,0,\n"
	tt2 := openRailTestTimetableWith(t, feed)
	if tt2.tripDirection(ctx, "long") != 1 || tt2.tripDirection(ctx, "back") != 0 {
		t.Errorf("operator directions changed")
	}
}

// TestInferDirectionsChained: the reference covers one section only; trips
// of another section get oriented through a trip spanning both.
func TestInferDirectionsChained(t *testing.T) {
	got := inferRouteDirections(map[string][]string{
		"north":   {"P", "Q", "R", "S", "T", "U"}, // reference (most stations)
		"span":    {"U", "T", "V", "W"},           // reverse of north, then south
		"south":   {"V", "W", "X"},                // shares nothing with north
		"southBk": {"X", "W"},
	})
	want := map[string]int{"north": 0, "span": 1, "south": 1, "southBk": 0}
	for id, d := range want {
		if g, ok := got[id]; !ok || g != d {
			t.Errorf("%s: got %v (%v), want %d", id, g, ok, d)
		}
	}
}

func TestInferRouteDirectionsSpatialOppositeCurb(t *testing.T) {
	// Opposite-curb stops ~25 m apart along a ~2 km north-south corridor in Girona.
	// 0 shared stops (models Girona L1) + secondary reverse variant sharing exact
	// stops with the reverse direction (propagated via exact BFS).
	coords := map[string]LatLon{
		"A1": {41.9700, 2.8200},
		"A2": {41.9750, 2.8200},
		"A3": {41.9800, 2.8200},
		"A4": {41.9850, 2.8200},
		"A5": {41.9900, 2.8200},
		// Opposite curb (~25 m east)
		"B5": {41.9900, 2.8203},
		"B4": {41.9850, 2.8203},
		"B3": {41.9800, 2.8203},
		"B2": {41.9750, 2.8203},
		"B1": {41.9700, 2.8203},
		// Extra terminal stop on a secondary reverse variant (far from A stops)
		"B0": {41.9620, 2.8203},
	}
	seqs := map[string][]string{
		"fwd_main":  {"A1", "A2", "A3", "A4", "A5"},
		"rev_main":  {"B5", "B4", "B3", "B2", "B1"},
		"rev_short": {"B3", "B2", "B1", "B0"}, // exact-BFS propagated from rev_main
	}
	got := inferRouteDirectionsWithCoords(seqs, coords)
	want := map[string]int{"fwd_main": 0, "rev_main": 1, "rev_short": 1}
	if len(got) != len(want) {
		t.Fatalf("0-shared opposite curb: got %v, want %v", got, want)
	}
	for id, d := range want {
		if got[id] != d {
			t.Errorf("0-shared %s: got %d, want %d", id, got[id], d)
		}
	}

	// 1 shared stop (models Girona L2 and L10): exact pass 1 cannot orient
	// because only 1 stop is shared, so spatial pairing orients the reverse trip.
	seqsOneShared := map[string][]string{
		"fwd_l2": {"A1", "A2", "A3", "A4", "A5"},
		"rev_l2": {"B5", "B4", "A3", "B2", "B1"},
	}
	gotOne := inferRouteDirectionsWithCoords(seqsOneShared, coords)
	if gotOne["fwd_l2"] != 0 || gotOne["rev_l2"] != 1 {
		t.Fatalf("1-shared opposite curb: got %v, want fwd_l2=0 rev_l2=1", gotOne)
	}
}

func TestInferRouteDirectionsEndpointFallbackAndGuards(t *testing.T) {
	// 1. Endpoint-reversal fallback: interior stops are >500 m apart (parallel
	// one-way avenues), but terminals are within 150 m and bearings differ by ~180 deg.
	epCoords := map[string]LatLon{
		"S1": {41.9700, 2.8200},
		"S2": {41.9800, 2.8100}, // west avenue
		"S3": {41.9900, 2.8200},
		"R1": {41.9905, 2.8205}, // ~70 m from S3
		"R2": {41.9800, 2.8300}, // east avenue (~1.6 km from S2)
		"R3": {41.9695, 2.8195}, // ~70 m from S1
	}
	gotEP := inferRouteDirectionsWithCoords(map[string][]string{
		"fwd": {"S1", "S2", "S3"},
		"rev": {"R1", "R2", "R3"},
	}, epCoords)
	if gotEP["fwd"] != 0 || gotEP["rev"] != 1 {
		t.Fatalf("endpoint fallback: got %v, want fwd=0 rev=1", gotEP)
	}

	// 2. Circular loop guard: start and end within 250 m (models Reus L10/L11/L30).
	// A variant with different interior stops must NOT be flipped to direction 1.
	loopCoords := map[string]LatLon{
		"L1": {41.1550, 1.1070},
		"L2": {41.1620, 1.1150},
		"L3": {41.1580, 1.1230},
		"L4": {41.1552, 1.1072}, // ~28 m from L1 (closed loop)
		"V1": {41.1551, 1.1071}, // near L1/L4
		"V2": {41.1480, 1.1180}, // far from L2/L3
		"V3": {41.1553, 1.1073}, // near L1/L4
	}
	gotLoop := inferRouteDirectionsWithCoords(map[string][]string{
		"loop_main": {"L1", "L2", "L3", "L4"},
		"loop_alt":  {"V1", "V2", "V3"},
	}, loopCoords)
	if dir, ok := gotLoop["loop_alt"]; ok && dir == 1 {
		t.Errorf("circular loop falsely assigned direction 1: %v", gotLoop)
	}
	// Circular loop with a repeated stop ID also skips endpoint fallback.
	gotRepLoop := inferRouteDirectionsWithCoords(map[string][]string{
		"loop_rep": {"L1", "L2", "L3", "L1"},
		"loop_alt": {"V1", "V2", "V3"},
	}, loopCoords)
	if dir, ok := gotRepLoop["loop_alt"]; ok && dir == 1 {
		t.Errorf("repeated-stop circular loop falsely assigned direction 1: %v", gotRepLoop)
	}

	// 3. Short-turn variants stay in their true travel direction (0), never 1.
	stCoords := map[string]LatLon{
		"A1": {41.9700, 2.8200},
		"A2": {41.9750, 2.8200},
		"A3": {41.9800, 2.8200},
		"A4": {41.9850, 2.8200},
		"A5": {41.9900, 2.8200},
		// Same-direction short-turn on slightly offset stop IDs
		"C2": {41.9750, 2.8202},
		"C3": {41.9800, 2.8202},
		"C4": {41.9850, 2.8202},
		// Single-overlap short-turn extending off-corridor (must not flip to 1)
		"D1": {41.9750, 2.8202},
		"D2": {41.9750, 2.8400},
	}
	gotST := inferRouteDirectionsWithCoords(map[string][]string{
		"main":        {"A1", "A2", "A3", "A4", "A5"},
		"short_same":  {"C2", "C3", "C4"},
		"short_1pair": {"D1", "D2"},
	}, stCoords)
	if gotST["main"] != 0 || gotST["short_same"] != 0 {
		t.Errorf("short-turn same direction: got %v, want main=0 short_same=0", gotST)
	}
	if _, ok := gotST["short_1pair"]; ok {
		t.Errorf("short-turn with only 1 spatial pair should stay unknown, got %v", gotST)
	}

	// 4. Disjoint split routes (models tram_tbs T5 during track works) stay unoriented.
	disjointCoords := map[string]LatLon{
		"ST-208": {41.4100, 2.1900},
		"ST-209": {41.4150, 2.1950},
		"ST-210": {41.4200, 2.2000},
		"ST-202": {41.4400, 2.2200}, // >2 km away
		"ST-203": {41.4450, 2.2250},
		"ST-204": {41.4500, 2.2300},
	}
	gotDisjoint := inferRouteDirectionsWithCoords(map[string][]string{
		"seg_a": {"ST-208", "ST-209", "ST-210"},
		"seg_b": {"ST-202", "ST-203", "ST-204"},
	}, disjointCoords)
	if gotDisjoint["seg_a"] != 0 {
		t.Errorf("disjoint seg_a: got %v, want 0", gotDisjoint)
	}
	if _, ok := gotDisjoint["seg_b"]; ok {
		t.Errorf("disjoint seg_b should stay unoriented, got %v", gotDisjoint)
	}

	// 5. Zero and invalid coordinates are skipped safely without false matches.
	badCoords := map[string]LatLon{
		"Z1": {0, 0},
		"Z2": {math.NaN(), 2.82},
		"Z3": {999, 2.82},
		"W1": {0, 0},
		"W2": {0, 0},
	}
	gotBad := inferRouteDirectionsWithCoords(map[string][]string{
		"t1": {"Z1", "Z2", "Z3"},
		"t2": {"W1", "W2"},
	}, badCoords)
	if _, ok := gotBad["t2"]; ok {
		t.Errorf("zero/invalid coords should stay unknown, got %v", gotBad)
	}

	// 6. Pass-3 endpoint-reversal fallback: terminals are ~222 m apart
	// (between spatialStopPairMaxM=200 m and endpointReversalMaxM=250 m) and
	// interior stops are >500 m apart, so pass 2 cannot match and pass 3 must
	// orient the reverse trip.
	pass3Coords := map[string]LatLon{
		"P1": {41.9700, 2.8200},
		"P2": {41.9800, 2.8100}, // west avenue
		"P3": {41.9900, 2.8200},
		"Q1": {41.9920, 2.8200}, // ~222 m north of P3 (>200 m, <=250 m)
		"Q2": {41.9800, 2.8300}, // east avenue (~1.65 km from P2)
		"Q3": {41.9680, 2.8200}, // ~222 m south of P1 (>200 m, <=250 m)
	}
	fwdStops := []string{"P1", "P2", "P3"}
	revStops := []string{"Q1", "Q2", "Q3"}
	pos, twice := stationPositions(fwdStops)
	if _, ok := spatialOrderAgainst(fwdStops, pos, twice, revStops, pass3Coords); ok {
		t.Fatalf("expected pass-2 spatialOrderAgainst not to match when terminals are >200 m apart")
	}
	gotPass3 := inferRouteDirectionsWithCoords(map[string][]string{
		"fwd_p3": fwdStops,
		"rev_p3": revStops,
	}, pass3Coords)
	if gotPass3["fwd_p3"] != 0 || gotPass3["rev_p3"] != 1 {
		t.Fatalf("pass-3 endpoint reversal: got %v, want fwd_p3=0 rev_p3=1", gotPass3)
	}
}

func TestImportSpatialDirectionsLineProfilesAndDepartures(t *testing.T) {
	t.Setenv("ARRIBO_GIRONA", "0")
	// Model Girona L1 without direction_id: forward stops 15001..15004,
	// opposite-curb reverse stops 15011..15014 (0 shared stops).
	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nTMG,TMG Girona,https://girona.cat,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\nR_L1,TMG,L1,Montjuïc - Avellaneda,3\n",
		"stops.txt": "stop_id,stop_code,stop_name,stop_lat,stop_lon\n" +
			"15001,15001,Montjuïc,41.9900,2.8350\n" +
			"15002,15002,Centre,41.9840,2.8240\n" +
			"15003,15003,Estació,41.9790,2.8170\n" +
			"15004,15004,Avellaneda,41.9720,2.8080\n" +
			"15014,15014,Avellaneda (Tornada),41.9722,2.8082\n" +
			"15013,15013,Estació (Tornada),41.9792,2.8172\n" +
			"15012,15012,Centre (Tornada),41.9842,2.8242\n" +
			"15011,15011,Montjuïc (Tornada),41.9902,2.8352\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20200101,20301231\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign\n" +
			"R_L1,S,T_FWD,Avellaneda\n" +
			"R_L1,S,T_REV,Montjuïc\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_FWD,08:00:00,08:00:00,15001,1\n" +
			"T_FWD,08:05:00,08:05:00,15002,2\n" +
			"T_FWD,08:10:00,08:10:00,15003,3\n" +
			"T_FWD,08:15:00,08:15:00,15004,4\n" +
			"T_REV,08:20:00,08:20:00,15014,1\n" +
			"T_REV,08:25:00,08:25:00,15013,2\n" +
			"T_REV,08:30:00,08:30:00,15012,3\n" +
			"T_REV,08:35:00,08:35:00,15011,4\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	ctx := context.Background()

	var fmtVer string
	if err := tt.db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'import_format'`).Scan(&fmtVer); err != nil || fmtVer != gtfsImportFormat {
		t.Fatalf("import_format = %q (err=%v), want %q", fmtVer, err, gtfsImportFormat)
	}
	if gotFwd, gotRev := tt.tripDirection(ctx, "T_FWD"), tt.tripDirection(ctx, "T_REV"); gotFwd != 0 || gotRev != 1 {
		t.Fatalf("trip directions: T_FWD=%d T_REV=%d, want 0 and 1", gotFwd, gotRev)
	}

	profs, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	if len(profs) != 1 || profs[0].Code != "L1" || len(profs[0].Directions) != 2 {
		t.Fatalf("expected L1 with 2 directions, got %+v", profs)
	}

	// Verify railDepartures returns HTTP 200 (not 404) for reverse-only stop 15014.
	op := &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L1", Name: "Montjuïc - Avellaneda"}},
		Profiles: map[string]*rtLineProfile{"L1": &profs[0]},
	}
	s := &Server{w: newWorld("test")}
	futureUnix := float64(time.UnixMilli(nowMs()).Add(10 * time.Minute).Unix())
	s.historyQueryFn = func(_ context.Context, _ string, _ any, _ float64) (any, error) {
		return O("departures", []any{
			O("tripId", "T_REV", "headsign", "Montjuïc", "directionId", float64(1), "departUnix", futureUnix, "stopId", "15014", "platform", ""),
		}), nil
	}
	q := &xreq{method: "GET", params: O("stopId", "15014"), query: O(), r: &http.Request{Header: http.Header{}}}
	res := &xres{h: http.Header{}, req: q, status: 200}
	s.w.mu.Lock()
	s.railDepartures(q, res, gironaOperator, op, "L1")
	s.w.mu.Unlock()
	if res.status != 200 {
		t.Fatalf("railDepartures(15014) status = %d, want 200 (body=%s)", res.status, string(res.body))
	}
}

func TestBearingDiffDeg(t *testing.T) {
	cases := []struct {
		name string
		a, b float64
		want float64
	}{
		{"identical_zero", 0, 0, 0},
		{"identical_east", 90, 90, 0},
		{"right_angle", 10, 100, 90},
		{"opposite", 0, 180, 180},
		{"wrap_350_10", 350, 10, 20},
		{"wrap_10_350", 10, 350, 20},
		{"wrap_359_1", 359, 1, 2},
		{"wrap_1_359", 1, 359, 2},
		{"wrap_obtuse", 5, 225, 140},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := bearingDiffDeg(tc.a, tc.b)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("bearingDiffDeg(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestIsEndpointReversal(t *testing.T) {
	coords := map[string]LatLon{
		"A1": {41.9700, 2.8200},
		"A2": {41.9800, 2.8100},
		"A3": {41.9900, 2.8200},
		"B1": {41.9920, 2.8200}, // ~222 m from A3
		"B2": {41.9800, 2.8300},
		"B3": {41.9680, 2.8200}, // ~222 m from A1
		// Short corridor (~267 m north, bearing ~0 deg) with a candidate whose
		// terminals are within 250 m of opposite ends but whose bearing (~280 deg)
		// differs by ~80 deg (< 120 deg).
		"C1": {41.9700, 2.8200},
		"C2": {41.9724, 2.8200},
		"D1": {41.9709, 2.8222}, // ~247 m from C2
		"D2": {41.9714, 2.8178}, // ~240 m from C1; D1->D2 ~368 m, bearing ~279 deg
		// Far terminal (> 250 m from A3)
		"F1": {41.9950, 2.8200},
	}

	if isEndpointReversal([]string{"A1"}, []string{"B1", "B3"}, coords) {
		t.Error("expected false when aStops has fewer than 2 stops")
	}
	if isEndpointReversal([]string{"A1", "A3"}, []string{"B1"}, coords) {
		t.Error("expected false when bStops has fewer than 2 stops")
	}
	if isEndpointReversal(nil, nil, coords) {
		t.Error("expected false for empty stop slices")
	}
	if isEndpointReversal([]string{"A1", "A2", "A1"}, []string{"B1", "B3"}, coords) {
		t.Error("expected false for repeated stop")
	}
	if isEndpointReversal([]string{"A1", "A3"}, []string{"F1", "B3"}, coords) {
		t.Error("expected false when terminal distance exceeds 250 m")
	}

	// Verify bearing-below-120 rejection reaches the bearing check cleanly.
	aBrg := bearing(coords["C1"].Lat, coords["C1"].Lon, coords["C2"].Lat, coords["C2"].Lon)
	bBrg := bearing(coords["D1"].Lat, coords["D1"].Lon, coords["D2"].Lat, coords["D2"].Lon)
	if diff := bearingDiffDeg(aBrg, bBrg); diff >= endpointReversalMinBearingDeg {
		t.Fatalf("test fixture bug: expected bearing diff < 120 deg, got %.1f", diff)
	}
	if isEndpointReversal([]string{"C1", "C2"}, []string{"D1", "D2"}, coords) {
		t.Error("expected false when bearing difference is below 120 deg")
	}

	// Bearing above 120 deg (~180 deg) with terminals ~222 m apart returns true.
	if !isEndpointReversal([]string{"A1", "A2", "A3"}, []string{"B1", "B2", "B3"}, coords) {
		t.Error("expected true for opposing bearings >= 120 deg with terminals within 250 m")
	}
}

func TestSpatialOrderAgainst(t *testing.T) {
	aStops := []string{"A0", "A1", "A2", "A3", "A4"}
	pos, twice := stationPositions(aStops)
	coords := map[string]LatLon{
		"A0": {41.9700, 2.8200},
		"A1": {41.9750, 2.8200},
		"A2": {41.9800, 2.8200},
		"A3": {41.9850, 2.8200},
		"A4": {41.9900, 2.8200},
		// Opposite-curb stops (~25 m east)
		"B0": {41.9700, 2.8203},
		"B1": {41.9750, 2.8203},
		"B2": {41.9800, 2.8203},
		"B3": {41.9850, 2.8203},
		"B4": {41.9900, 2.8203},
		// Invalid coordinates
		"BAD_ZERO": {0, 0},
		"BAD_NAN":  {math.NaN(), 2.8203},
	}

	t.Run("skips invalid and missing bStops coordinates", func(t *testing.T) {
		bStops := []string{"MISSING", "BAD_ZERO", "B0", "BAD_NAN", "B1", "B2"}
		same, ok := spatialOrderAgainst(aStops, pos, twice, bStops, coords)
		if !ok || !same {
			t.Errorf("got (same=%v, ok=%v), want (true, true)", same, ok)
		}
	})

	t.Run("ascending stagger dominance with >=3 distinct stops", func(t *testing.T) {
		// Matched positions: [0, 2, 1, 3, 4] -> asc=3, desc=1 (3 >= 2*1), last(4) > first(0).
		bStops := []string{"B0", "B2", "B1", "B3", "B4"}
		same, ok := spatialOrderAgainst(aStops, pos, twice, bStops, coords)
		if !ok || !same {
			t.Errorf("ascending stagger: got (same=%v, ok=%v), want (true, true)", same, ok)
		}
	})

	t.Run("descending stagger dominance with >=3 distinct stops", func(t *testing.T) {
		// Matched positions: [4, 2, 3, 1, 0] -> desc=3, asc=1 (3 >= 2*1), last(0) < first(4).
		bStops := []string{"B4", "B2", "B3", "B1", "B0"}
		same, ok := spatialOrderAgainst(aStops, pos, twice, bStops, coords)
		if !ok || same {
			t.Errorf("descending stagger: got (same=%v, ok=%v), want (false, true)", same, ok)
		}
	})

	t.Run("non-dominant stagger rejected", func(t *testing.T) {
		// Matched positions: [0, 2, 1, 3, 2] -> asc=2, desc=2 (neither dominates).
		bStops := []string{"B0", "B2", "B1", "B3", "B2"}
		same, ok := spatialOrderAgainst(aStops, pos, twice, bStops, coords)
		if ok || same {
			t.Errorf("non-dominant stagger: got (same=%v, ok=%v), want (false, false)", same, ok)
		}
	})
}

func TestGtfsImportCurrent(t *testing.T) {
	mkMetaDB := func(t *testing.T, name string, meta map[string]string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		db, err := sql.Open("sqlite", p)
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE gtfs_meta (key TEXT PRIMARY KEY, value TEXT)`); err != nil {
			t.Fatalf("create gtfs_meta: %v", err)
		}
		for k, v := range meta {
			if _, err := db.Exec(`INSERT INTO gtfs_meta(key, value) VALUES(?, ?)`, k, v); err != nil {
				t.Fatalf("insert meta %s: %v", k, err)
			}
		}
		return p
	}

	t.Run("missing import_format returns false", func(t *testing.T) {
		p := mkMetaDB(t, "no_fmt.db", map[string]string{"bbox": "41,42,2,3"})
		if gtfsImportCurrent(p, "41,42,2,3", "") {
			t.Error("expected false when import_format is missing")
		}
	})

	t.Run("outdated import_format returns false", func(t *testing.T) {
		p := mkMetaDB(t, "old_fmt.db", map[string]string{"import_format": "1"})
		if gtfsImportCurrent(p, "", "") {
			t.Error("expected false when import_format does not match current version")
		}
	})

	t.Run("mismatched bbox returns false", func(t *testing.T) {
		p := mkMetaDB(t, "bad_bbox.db", map[string]string{
			"import_format": gtfsImportFormat,
			"bbox":          "40,41,1,2",
		})
		if gtfsImportCurrent(p, "41,42,2,3", "") {
			t.Error("expected false when bbox mismatches")
		}
	})

	t.Run("missing bbox when expected returns false", func(t *testing.T) {
		p := mkMetaDB(t, "missing_bbox.db", map[string]string{
			"import_format": gtfsImportFormat,
		})
		if gtfsImportCurrent(p, "41,42,2,3", "") {
			t.Error("expected false when expected bbox is missing")
		}
	})

	t.Run("mismatched route_filter returns false", func(t *testing.T) {
		p := mkMetaDB(t, "bad_rf.db", map[string]string{
			"import_format": gtfsImportFormat,
			"bbox":          "41,42,2,3",
			"route_filter":  "bus",
		})
		if gtfsImportCurrent(p, "41,42,2,3", "rail") {
			t.Error("expected false when route_filter mismatches")
		}
	})

	t.Run("missing route_filter when expected returns false", func(t *testing.T) {
		p := mkMetaDB(t, "missing_rf.db", map[string]string{
			"import_format": gtfsImportFormat,
			"bbox":          "41,42,2,3",
		})
		if gtfsImportCurrent(p, "41,42,2,3", "rail") {
			t.Error("expected false when expected route_filter is missing")
		}
	})

	t.Run("matching metadata returns true", func(t *testing.T) {
		p := mkMetaDB(t, "ok.db", map[string]string{
			"import_format": gtfsImportFormat,
			"bbox":          "41,42,2,3",
			"route_filter":  "bus",
		})
		if !gtfsImportCurrent(p, "41,42,2,3", "bus") {
			t.Error("expected true when import_format, bbox, and route_filter match")
		}
		if !gtfsImportCurrent(p, "", "") {
			t.Error("expected true when optional bbox and route_filter are empty")
		}
	})
}
