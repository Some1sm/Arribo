package main

import (
	"context"
	"math"
	"net/http"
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
