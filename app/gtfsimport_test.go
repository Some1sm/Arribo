package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func writeTestZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
}

func baseValidFeed() map[string]string {
	return map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Test Agency,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"R1,A1,1,Route 1,3,FF0000,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,S1,T1,Station,0,SH1\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Stop One,41.5381,2.4447,0,\n" +
			"ST2,Stop Two,41.5400,2.4500,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:15:00,08:15:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,0,0,20260101,20261231\n",
	}
}

// 1. BOM on the first header, quoted field with a comma, columns in non-standard order.
func TestGtfsImport_BOM_Quotes_ColumnOrder(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "bom_quotes.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	// stops.txt with UTF-8 BOM, non-standard column order, and quoted name with comma
	feed["stops.txt"] = "\xef\xbb\xbfstop_lon,stop_id,stop_name,stop_lat\n" +
		"2.4447,ST1,\"Plaça de les Tereses, 1\",41.5381\n" +
		"2.4500,ST2,Estació Rodalies,41.5400\n"

	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	var stopID, name string
	var lat, lon float64
	err = db.QueryRow("SELECT stop_id, name, lat, lon FROM stops WHERE stop_id = 'ST1'").Scan(&stopID, &name, &lat, &lon)
	if err != nil {
		t.Fatalf("query stop ST1: %v", err)
	}
	if stopID != "ST1" || name != "Plaça de les Tereses, 1" || lat != 41.5381 || lon != 2.4447 {
		t.Errorf("unexpected stop values: id=%s name=%q lat=%f lon=%f", stopID, name, lat, lon)
	}
}

// 2. 25:10:00 time, empty arrival_time falling back to departure and vice versa, both empty -> NULL.
func TestGtfsImport_Time25HoursAndFallbacks(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "times.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	feed["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
		"T1,,25:10:00,ST1,1\n" + // empty arrival -> departure: 25*3600 + 10*60 = 90600
		"T1,25:20:00,,ST2,2\n" + // empty departure -> arrival: 25*3600 + 20*60 = 91200
		"T1,,,ST1,3\n" // both empty -> NULL

	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	rows, err := db.Query("SELECT stop_sequence, arrival_sec, departure_sec FROM stop_times ORDER BY stop_sequence")
	if err != nil {
		t.Fatalf("query stop_times: %v", err)
	}
	defer rows.Close()

	type stRow struct {
		seq int
		arr sql.NullInt64
		dep sql.NullInt64
	}
	var res []stRow
	for rows.Next() {
		var r stRow
		if err := rows.Scan(&r.seq, &r.arr, &r.dep); err != nil {
			t.Fatalf("scan row: %v", err)
		}
		res = append(res, r)
	}

	if len(res) != 3 {
		t.Fatalf("expected 3 stop_times, got %d", len(res))
	}

	// seq 1: 90600 for both
	if !res[0].arr.Valid || res[0].arr.Int64 != 90600 || !res[0].dep.Valid || res[0].dep.Int64 != 90600 {
		t.Errorf("seq 1 expected 90600, 90600, got %v, %v", res[0].arr, res[0].dep)
	}
	// seq 2: 91200 for both
	if !res[1].arr.Valid || res[1].arr.Int64 != 91200 || !res[1].dep.Valid || res[1].dep.Int64 != 91200 {
		t.Errorf("seq 2 expected 91200, 91200, got %v, %v", res[1].arr, res[1].dep)
	}
	// seq 3: both NULL
	if res[2].arr.Valid || res[2].dep.Valid {
		t.Errorf("seq 3 expected NULL for arrival and departure, got %v, %v", res[2].arr, res[2].dep)
	}
}

// 3. bbox filter: trip with one stop inside keeps ALL its stops and parent stations;
// trip fully outside is dropped along with its unused stop, route, agency, service.
func TestGtfsImport_BBoxFilter(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "bbox.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"AG_IN,Agency Inside,http://example.com,Europe/Madrid\n" +
			"AG_OUT,Agency Outside,http://outside.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_KEPT,AG_IN,K1,Kept Route,3\n" +
			"R_DROP,AG_OUT,D1,Dropped Route,3\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R_KEPT,SERV_KEPT,T_KEPT,InTown,0,SH_KEPT\n" +
			"R_DROP,SERV_DROP,T_DROP,OutTown,0,SH_DROP\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"STOP_IN,Inside Stop,41.5381,2.4447,0,\n" + // Inside bbox
			"STOP_OUT_KEPT,Outside But Kept,40.1000,1.1000,0,PARENT_OUT\n" + // Outside, but on T_KEPT
			"PARENT_OUT,Parent Station,40.1000,1.1000,1,\n" + // Parent station of STOP_OUT_KEPT
			"STOP_DROP,Dropped Stop,40.5000,1.5000,0,\n", // Outside, only on T_DROP
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_KEPT,08:00:00,08:00:00,STOP_IN,1\n" +
			"T_KEPT,08:30:00,08:30:00,STOP_OUT_KEPT,2\n" +
			"T_DROP,09:00:00,09:00:00,STOP_DROP,1\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SERV_KEPT,1,1,1,1,1,0,0,20260101,20261231\n" +
			"SERV_DROP,1,1,1,1,1,0,0,20260101,20261231\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"SERV_KEPT,20260501,2\n" +
			"SERV_DROP,20260501,2\n",
		"frequencies.txt": "trip_id,start_time,end_time,headway_secs,exact_times\n" +
			"T_KEPT,08:00:00,12:00:00,900,1\n" +
			"T_DROP,09:00:00,13:00:00,900,1\n",
		"shapes.txt": "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n" +
			"SH_KEPT,1,41.5381,2.4447\n" +
			"SH_DROP,1,40.5000,1.5000\n",
	}

	writeTestZip(t, zipPath, feed)

	// Bbox around 41.5..41.6, 2.4..2.5 (Mataro area)
	code := runGtfsImport([]string{"renfe", zipPath, outDB, "--bbox", "41.50,41.60,2.40,2.50"})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	checkCount := func(table, where string, expected int) {
		t.Helper()
		var count int
		q := "SELECT COUNT(*) FROM " + table
		if where != "" {
			q += " WHERE " + where
		}
		if err := db.QueryRow(q).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != expected {
			t.Errorf("table %s (%s): expected %d, got %d", table, where, expected, count)
		}
	}

	checkCount("trips", "trip_id = 'T_KEPT'", 1)
	checkCount("trips", "trip_id = 'T_DROP'", 0)

	// Stop times: both stops of T_KEPT are kept!
	checkCount("stop_times", "trip_id = 'T_KEPT'", 2)
	checkCount("stop_times", "trip_id = 'T_DROP'", 0)

	// Stops: STOP_IN, STOP_OUT_KEPT, and PARENT_OUT must be kept. STOP_DROP must be dropped.
	checkCount("stops", "stop_id = 'STOP_IN'", 1)
	checkCount("stops", "stop_id = 'STOP_OUT_KEPT'", 1)
	checkCount("stops", "stop_id = 'PARENT_OUT'", 1)
	checkCount("stops", "stop_id = 'STOP_DROP'", 0)

	// Routes: R_KEPT kept, R_DROP dropped
	checkCount("routes", "route_id = 'R_KEPT'", 1)
	checkCount("routes", "route_id = 'R_DROP'", 0)

	// Agencies: AG_IN kept, AG_OUT dropped
	checkCount("agencies", "gtfs_agency_id = 'AG_IN'", 1)
	checkCount("agencies", "gtfs_agency_id = 'AG_OUT'", 0)

	// Services: SERV_KEPT kept, SERV_DROP dropped
	checkCount("calendar", "service_id = 'SERV_KEPT'", 1)
	checkCount("calendar", "service_id = 'SERV_DROP'", 0)
	checkCount("calendar_dates", "service_id = 'SERV_KEPT'", 1)
	checkCount("calendar_dates", "service_id = 'SERV_DROP'", 0)

	// Frequencies and shapes
	checkCount("frequencies", "trip_id = 'T_KEPT'", 1)
	checkCount("frequencies", "trip_id = 'T_DROP'", 0)
	checkCount("shapes", "shape_id = 'SH_KEPT'", 1)
	checkCount("shapes", "shape_id = 'SH_DROP'", 0)
}

// 4. calendar_dates-only feed (no calendar.txt).
func TestGtfsImport_CalendarDatesOnly(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "calendar_dates_only.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	delete(feed, "calendar.txt")
	feed["calendar_dates.txt"] = "service_id,date,exception_type\n" +
		"S1,20260401,1\n" +
		"S1,20260402,1\n"

	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	var calCount, dateCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM calendar").Scan(&calCount); err != nil {
		t.Fatalf("query calendar count: %v", err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM calendar_dates").Scan(&dateCount); err != nil {
		t.Fatalf("query calendar_dates count: %v", err)
	}

	if calCount != 0 {
		t.Errorf("expected 0 calendar rows, got %d", calCount)
	}
	if dateCount != 2 {
		t.Errorf("expected 2 calendar_dates rows, got %d", dateCount)
	}
}

// 5. Missing required file -> error and no output file left behind.
func TestGtfsImport_MissingRequiredFile(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "missing_stop_times.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	delete(feed, "stop_times.txt")
	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 2 {
		t.Fatalf("expected code 2 (import error), got %d", code)
	}

	if _, err := os.Stat(outDB); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist after error", outDB)
	}
	if _, err := os.Stat(outDB + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("expected %s.tmp to not exist after error", outDB)
	}

	// Also test missing both calendar.txt and calendar_dates.txt
	feed2 := baseValidFeed()
	delete(feed2, "calendar.txt")
	zipPath2 := filepath.Join(tmpDir, "missing_calendar.zip")
	writeTestZip(t, zipPath2, feed2)

	outDB2 := filepath.Join(tmpDir, "out2.db")
	code2 := runGtfsImport([]string{"test_agency", zipPath2, outDB2})
	if code2 != 2 {
		t.Fatalf("expected code 2, got %d", code2)
	}
	if _, err := os.Stat(outDB2); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist", outDB2)
	}
	if _, err := os.Stat(outDB2 + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("expected %s.tmp to not exist", outDB2)
	}
}

// 6. That out.db is created by rename (no .tmp left).
func TestGtfsImport_AtomicRenameNoTmpLeft(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "valid.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	if fi, err := os.Stat(outDB); err != nil || fi.Size() == 0 {
		t.Errorf("out.db must exist and be non-empty: err=%v", err)
	}
	if _, err := os.Stat(outDB + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("out.db.tmp must not exist after success")
	}
}

// 7. CLI usage errors: bad args, unknown flags, invalid bbox.
func TestGtfsImport_CLIUsage(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "valid.zip")
	outDB := filepath.Join(tmpDir, "out.db")
	writeTestZip(t, zipPath, baseValidFeed())

	testCases := [][]string{
		{},
		{"only_agency"},
		{"agency", zipPath},
		{"agency", zipPath, outDB, "extra_arg"},
		{"agency", zipPath, outDB, "--bbox"},
		{"agency", zipPath, outDB, "--bbox", "not,enough,coords"},
		{"agency", zipPath, outDB, "--bbox", "42.0,41.0,2.0,3.0"}, // minLat > maxLat
		{"agency", zipPath, outDB, "--unknown-flag"},
	}

	for _, tc := range testCases {
		code := runGtfsImport(tc)
		if code != 1 {
			t.Errorf("args %v: expected exit code 1, got %d", tc, code)
		}
	}
}

// 8. Output metadata and created indexes.
func TestGtfsImport_MetadataAndIndexes(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "meta.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	feed["feed_info.txt"] = "feed_publisher_name,feed_version,feed_start_date,feed_end_date\n" +
		"Publisher,v1.2.3,20260101,20261231\n"
	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"mataro", zipPath, outDB, "--bbox=41.0,42.0,2.0,3.0"})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	getMeta := func(k string) string {
		var v string
		_ = db.QueryRow("SELECT value FROM gtfs_meta WHERE key = ?", k).Scan(&v)
		return v
	}

	if getMeta("agency_id") != "mataro" {
		t.Errorf("expected agency_id mataro, got %q", getMeta("agency_id"))
	}
	if getMeta("source_file") != "meta.zip" {
		t.Errorf("expected source_file meta.zip, got %q", getMeta("source_file"))
	}
	if getMeta("feed_version") != "v1.2.3" {
		t.Errorf("expected feed_version v1.2.3, got %q", getMeta("feed_version"))
	}
	if getMeta("feed_start_date") != "20260101" {
		t.Errorf("expected feed_start_date 20260101, got %q", getMeta("feed_start_date"))
	}
	if getMeta("feed_end_date") != "20261231" {
		t.Errorf("expected feed_end_date 20261231, got %q", getMeta("feed_end_date"))
	}
	if getMeta("bbox") != "41.0,42.0,2.0,3.0" {
		t.Errorf("expected bbox 41.0,42.0,2.0,3.0, got %q", getMeta("bbox"))
	}
	if getMeta("rows_stops") != "2" || getMeta("count_stops") != "2" {
		t.Errorf("expected stops count 2, got %q", getMeta("rows_stops"))
	}

	// Verify expected indexes exist
	expectedIndexes := []string{
		"idx_stop_times_stop",
		"idx_stop_times_stop_arr",
		"idx_stop_times_trip",
		"idx_trips_route",
		"idx_trips_service",
		"idx_calendar_dates_service",
		"idx_shapes_shape_seq",
		"idx_stops_stop",
		"idx_routes_route",
	}

	for _, idx := range expectedIndexes {
		var name string
		err := db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?", idx).Scan(&name)
		if err != nil || name != idx {
			t.Errorf("expected index %s to exist, err=%v", idx, err)
		}
	}

	var maxSeq sql.NullInt64
	if err := db.QueryRow("SELECT max_stop_sequence FROM trips WHERE trip_id = 'T1'").Scan(&maxSeq); err != nil {
		t.Fatalf("query max_stop_sequence: %v", err)
	}
	if !maxSeq.Valid || maxSeq.Int64 != 2 {
		t.Errorf("expected max_stop_sequence 2 for T1, got %v", maxSeq)
	}
}

// 9. Finite lat/lon with (0,0) coordinate stop.
func TestGtfsImport_ZeroCoordinateStop(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "zero_coords.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	feed["stops.txt"] = "stop_id,stop_name,stop_lat,stop_lon\n" +
		"ST_ZERO,Null Island,0,0\n"

	writeTestZip(t, zipPath, feed)

	code := runGtfsImport([]string{"test_agency", zipPath, outDB})
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	var lat, lon float64
	err = db.QueryRow("SELECT lat, lon FROM stops WHERE stop_id = 'ST_ZERO'").Scan(&lat, &lon)
	if err != nil {
		t.Fatalf("query ST_ZERO: %v", err)
	}
	if lat != 0.0 || lon != 0.0 {
		t.Errorf("expected lat 0.0, lon 0.0, got lat=%f lon=%f", lat, lon)
	}
}

// 10. EXPLAIN QUERY PLAN verifies sargable index range scans on
// idx_stop_times_stop and idx_stop_times_stop_arr, zero correlated subqueries
// on stop_times in departures, and backward-compatible fallback on format-3 DBs.
func TestGtfsImport_QueryPlansAndMaxStopSequence(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "plans.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	var routesBuf, stopsBuf, tripsBuf, stBuf strings.Builder
	routesBuf.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n")
	stopsBuf.WriteString("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station,platform_code\n")
	tripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n")
	stBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	// Populate multiple routes, stops, and trips so ANALYZE statistics favor
	// composite index range scans on stop_times rather than scanning trips.
	for r := 1; r <= 5; r++ {
		routesBuf.WriteString(fmt.Sprintf("R%d,A1,R%d,Line R%d,2,0055AA,FFFFFF\n", r, r, r))
	}
	for s := 1; s <= 20; s++ {
		stopsBuf.WriteString(fmt.Sprintf("ST%d,Stop %d,%.4f,%.4f,0,,1\n", s, s, 41.40+float64(s)*0.01, 2.20+float64(s)*0.01))
	}
	for r := 1; r <= 5; r++ {
		for i := 0; i < 60; i++ {
			tid := fmt.Sprintf("T%d_%03d", r, i)
			tripsBuf.WriteString(fmt.Sprintf("R%d,S1,%s,Stop 20,0,SH1\n", r, tid))
			base := 5*3600 + i*900 // every 15 min across 15 hours
			for seq := 1; seq <= 5; seq++ {
				stopIdx := (r-1)*3 + seq
				if r == 1 {
					stopIdx = seq // R1 serves ST1..ST5
				}
				sec := base + (seq-1)*300
				ts := fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
				stBuf.WriteString(fmt.Sprintf("%s,%s,%s,ST%d,%d\n", tid, ts, ts, stopIdx, seq))
			}
		}
	}

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"A1,Test Rail,http://example.com,Europe/Madrid\n",
		"routes.txt":     routesBuf.String(),
		"trips.txt":      tripsBuf.String(),
		"stops.txt":      stopsBuf.String(),
		"stop_times.txt": stBuf.String(),
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,1,1,20260101,20261231\n",
	}
	writeTestZip(t, zipPath, feed)

	if code := runGtfsImport([]string{"renfe_rodalies", zipPath, outDB}); code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	tt, err := openRtTimetable(outDB)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	ctx := context.Background()
	if !tt.hasMaxStopSeq(ctx) {
		t.Fatal("expected hasMaxStopSeq=true on format-4 DB")
	}

	explain := func(q string, args ...any) string {
		t.Helper()
		rows, err := tt.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatalf("explain query plan: %v\nSQL: %s", err, q)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatalf("scan plan: %v", err)
			}
			lines = append(lines, detail)
		}
		return strings.Join(lines, "\n")
	}

	// 1. railLegsQuery (leaving=true) -> idx_stop_times_stop with departure_sec range bounds
	qLeave := `WITH active(service_id) AS (
		SELECT service_id FROM calendar WHERE start_date <= ? AND end_date >= ? AND monday = 1
		UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
		EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2
	)
	SELECT a.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		a.stop_id, COALESCE(sa.name, a.stop_id), COALESCE(NULLIF(sa.parent_station, ''), a.stop_id), COALESCE(sa.lat, 0), COALESCE(sa.lon, 0),
		COALESCE(a.departure_sec, a.arrival_sec),
		b.stop_id, COALESCE(sb.name, b.stop_id), COALESCE(NULLIF(sb.parent_station, ''), b.stop_id), COALESCE(sb.lat, 0), COALESCE(sb.lon, 0),
		COALESCE(b.arrival_sec, b.departure_sec),
		b.stop_sequence - a.stop_sequence
	  FROM stop_times a
	  JOIN trips tr ON tr.trip_id = a.trip_id
	  JOIN routes r ON r.route_id = tr.route_id
	  JOIN stop_times b ON b.trip_id = a.trip_id AND b.stop_sequence > a.stop_sequence
	  LEFT JOIN stops sa ON sa.stop_id = a.stop_id
	  LEFT JOIN stops sb ON sb.stop_id = b.stop_id
	 WHERE a.stop_id IN (?)
	   AND tr.service_id IN (SELECT service_id FROM active)
	   AND a.departure_sec BETWEEN ? AND ?
	 ORDER BY a.departure_sec ASC
	 LIMIT 20000`
	planLeave := explain(qLeave, "20260601", "20260601", "20260601", "20260601", "ST1", 8*3600, 12*3600)
	if !strings.Contains(planLeave, "idx_stop_times_stop") || !strings.Contains(planLeave, "departure_sec>") || !strings.Contains(planLeave, "departure_sec<") {
		t.Errorf("expected railLegsQuery(leaving=true) to use idx_stop_times_stop range scan, got:\n%s", planLeave)
	}

	// 2. railLegsQuery (leaving=false) -> idx_stop_times_stop_arr with arrival_sec range bounds
	qArrive := `WITH active(service_id) AS (
		SELECT service_id FROM calendar WHERE start_date <= ? AND end_date >= ? AND monday = 1
		UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
		EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2
	)
	SELECT b.trip_id, COALESCE(NULLIF(r.short_name, ''), r.route_id), COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		a.stop_id, COALESCE(sa.name, a.stop_id), COALESCE(NULLIF(sa.parent_station, ''), a.stop_id), COALESCE(sa.lat, 0), COALESCE(sa.lon, 0),
		COALESCE(a.departure_sec, a.arrival_sec),
		b.stop_id, COALESCE(sb.name, b.stop_id), COALESCE(NULLIF(sb.parent_station, ''), b.stop_id), COALESCE(sb.lat, 0), COALESCE(sb.lon, 0),
		COALESCE(b.arrival_sec, b.departure_sec),
		b.stop_sequence - a.stop_sequence
	  FROM stop_times b
	  JOIN trips tr ON tr.trip_id = b.trip_id
	  JOIN routes r ON r.route_id = tr.route_id
	  JOIN stop_times a ON a.trip_id = b.trip_id AND a.stop_sequence < b.stop_sequence
	  LEFT JOIN stops sa ON sa.stop_id = a.stop_id
	  LEFT JOIN stops sb ON sb.stop_id = b.stop_id
	 WHERE b.stop_id IN (?)
	   AND tr.service_id IN (SELECT service_id FROM active)
	   AND b.arrival_sec BETWEEN ? AND ?
	 ORDER BY b.arrival_sec ASC
	 LIMIT 20000`
	planArrive := explain(qArrive, "20260601", "20260601", "20260601", "20260601", "ST5", 8*3600, 12*3600)
	if !strings.Contains(planArrive, "idx_stop_times_stop_arr") || !strings.Contains(planArrive, "arrival_sec>") || !strings.Contains(planArrive, "arrival_sec<") {
		t.Errorf("expected railLegsQuery(leaving=false) to use idx_stop_times_stop_arr range scan, got:\n%s", planArrive)
	}

	// 3. departures -> idx_stop_times_stop range scan and zero correlated MAX(stop_sequence) subquery
	qDep := `WITH active(service_id) AS (
		SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND monday = 1
		UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
		EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
	), here(stop_id) AS (
		SELECT stop_id FROM stops WHERE stop_id = ?2
		UNION SELECT s.stop_id FROM stops s JOIN stops p ON p.stop_id = ?2
		  WHERE COALESCE(p.parent_station, '') != '' AND s.parent_station = p.parent_station
	)
	SELECT st.trip_id, COALESCE(tr.headsign, ''), COALESCE(tr.direction_id, -1),
		st.departure_sec AS sec, st.stop_id, ''
	  FROM stop_times st
	  JOIN trips tr ON tr.trip_id = st.trip_id
	  JOIN routes r ON r.route_id = tr.route_id
	 WHERE st.stop_id IN (SELECT stop_id FROM here)
	   AND COALESCE(NULLIF(r.short_name, ''), r.route_id) = ?3
	   AND tr.service_id IN (SELECT service_id FROM active)
	   AND st.departure_sec BETWEEN ?4 AND ?5
	   AND (?6 < 0 OR tr.direction_id = ?6)
	   AND st.stop_sequence < tr.max_stop_sequence
	 ORDER BY st.departure_sec LIMIT 200`
	planDep := explain(qDep, "20260601", "ST1", "R1", 8*3600, 10*3600, -1)
	if !strings.Contains(planDep, "idx_stop_times_stop") || !strings.Contains(planDep, "departure_sec>") || !strings.Contains(planDep, "departure_sec<") {
		t.Errorf("expected departures to use idx_stop_times_stop range scan, got:\n%s", planDep)
	}
	if strings.Contains(planDep, "CORRELATED") {
		t.Errorf("expected zero correlated subqueries in departures plan, got:\n%s", planDep)
	}

	// 4. Functional verification of departures & railLegsQuery
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, madrid)
	depsST1, err := tt.departures(ctx, "R1", "ST1", -1, now)
	if err != nil {
		t.Fatalf("departures ST1: %v", err)
	}
	if len(depsST1) == 0 {
		t.Fatal("expected departures at ST1")
	}
	// Terminal stop ST5 must have zero departures
	depsST5, err := tt.departures(ctx, "R1", "ST5", -1, now)
	if err != nil {
		t.Fatalf("departures ST5: %v", err)
	}
	if len(depsST5) != 0 {
		t.Errorf("expected 0 departures at terminal stop ST5, got %d", len(depsST5))
	}
	leaveLegs, err := tt.railLegsQuery(ctx, "renfe_rodalies", []string{"ST1"}, true, now.Unix(), now.Unix()+3600)
	if err != nil || len(leaveLegs) == 0 {
		t.Fatalf("railLegsQuery leaving=true: len=%d err=%v", len(leaveLegs), err)
	}
	arriveLegs, err := tt.railLegsQuery(ctx, "renfe_rodalies", []string{"ST5"}, false, now.Unix(), now.Unix()+3600)
	if err != nil || len(arriveLegs) == 0 {
		t.Fatalf("railLegsQuery leaving=false: len=%d err=%v", len(arriveLegs), err)
	}

	// 5. Legacy format-3 DB fallback (without trips.max_stop_sequence)
	legacyDB := filepath.Join(tmpDir, "legacy.db")
	rawBytes, err := os.ReadFile(outDB)
	if err != nil {
		t.Fatalf("read outDB: %v", err)
	}
	if err := os.WriteFile(legacyDB, rawBytes, 0o644); err != nil {
		t.Fatalf("write legacyDB: %v", err)
	}
	wdb, err := sql.Open("sqlite", legacyDB)
	if err != nil {
		t.Fatalf("open legacyDB: %v", err)
	}
	if _, err := wdb.Exec(`ALTER TABLE trips DROP COLUMN max_stop_sequence`); err != nil {
		wdb.Close()
		t.Fatalf("drop max_stop_sequence: %v", err)
	}
	wdb.Close()

	ttLegacy, err := openRtTimetable(legacyDB)
	if err != nil || ttLegacy == nil {
		t.Fatalf("openRtTimetable legacy: %v", err)
	}
	defer ttLegacy.db.Close()
	if ttLegacy.hasMaxStopSeq(ctx) {
		t.Fatal("expected hasMaxStopSeq=false on legacy DB")
	}
	legacyDepsST1, err := ttLegacy.departures(ctx, "R1", "ST1", -1, now)
	if err != nil {
		t.Fatalf("legacy departures ST1: %v", err)
	}
	if len(legacyDepsST1) != len(depsST1) {
		t.Fatalf("legacy ST1 departures count %d != format-4 count %d", len(legacyDepsST1), len(depsST1))
	}
	legacyDepsST5, err := ttLegacy.departures(ctx, "R1", "ST5", -1, now)
	if err != nil {
		t.Fatalf("legacy departures ST5: %v", err)
	}
	if len(legacyDepsST5) != 0 {
		t.Errorf("expected 0 legacy departures at terminal ST5, got %d", len(legacyDepsST5))
	}
}

func TestRepairMojibake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"ascii", "Terrassa Rambla", "Terrassa Rambla"},
		{"cedilla", "St. LlorenÃ§", "St. Llorenç"},
		{"e_acute", "Parc VallÃ©s", "Parc Vallés"},
		{"trailing_a_grave_nbsp", "Francesc MaciÃ\u00a0", "Francesc Macià"},
		{"cp1252_A_grave", "Ã€rea Metropolitana", "Àrea Metropolitana"},
		{"cp1252_right_quote", "Lâ€™Hospitalet", "L’Hospitalet"},
		{"valid_utf8_placa", "Plaça", "Plaça"},
		{"valid_utf8_estacio", "Estació", "Estació"},
		{"valid_utf8_macia", "Francesc Macià", "Francesc Macià"},
		{"valid_utf8_quote", "L’Hospitalet", "L’Hospitalet"},
		{"non_latin1_passthrough", "Estació ŀ", "Estació ŀ"},
		{"invalid_utf8_bytes_fallback", "AÃB", "AÃB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := repairMojibake(tc.in); got != tc.want {
				t.Errorf("repairMojibake(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestGtfsImport_MojibakeRepairAndCalendarEndDate(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "tmesa_mojibake.zip")
	outDB := filepath.Join(tmpDir, "tmesa_terrassa.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"TMESA,Transports Municipals d'Ãˆgara,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R1,TMESA,1,St. LlorenÃ§ - Hospital,3\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,S1,T1,St. LlorenÃ§,0,\n" +
			"R1,S1,T2,Parc VallÃ©s,1,\n" +
			"R1,S1,T3,Francesc MaciÃ\u00a0,0,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Plaça,41.5630,2.0089,0,\n" +
			"ST2,EstaciÃ³ del Nord,41.5700,2.0150,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:15:00,08:15:00,ST2,2\n" +
			"T2,09:00:00,09:00:00,ST2,1\n" +
			"T2,09:15:00,09:15:00,ST1,2\n" +
			"T3,10:00:00,10:00:00,ST1,1\n" +
			"T3,10:15:00,10:15:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,0,0,20260101,20260515\n",
		"calendar_dates.txt": "service_id,date,exception_type\n" +
			"S1,20260531,1\n" +
			"S1,20261225,2\n",
		"feed_info.txt": "feed_publisher_name,feed_version,feed_start_date,feed_end_date\n" +
			"TMESA,2026.1,20260101,20260520\n",
	}
	writeTestZip(t, zipPath, feed)

	if code := runGtfsImport([]string{"tmesa_terrassa", zipPath, outDB}); code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	checkQuery := func(q, want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(q).Scan(&got); err != nil {
			t.Fatalf("query %q: %v", q, err)
		}
		if got != want {
			t.Errorf("query %q = %q, want %q", q, got, want)
		}
	}

	checkQuery("SELECT headsign FROM trips WHERE trip_id = 'T1'", "St. Llorenç")
	checkQuery("SELECT headsign FROM trips WHERE trip_id = 'T2'", "Parc Vallés")
	checkQuery("SELECT headsign FROM trips WHERE trip_id = 'T3'", "Francesc Macià")
	checkQuery("SELECT name FROM stops WHERE stop_id = 'ST1'", "Plaça")
	checkQuery("SELECT name FROM stops WHERE stop_id = 'ST2'", "Estació del Nord")
	checkQuery("SELECT long_name FROM routes WHERE route_id = 'R1'", "St. Llorenç - Hospital")
	checkQuery("SELECT name FROM agencies WHERE gtfs_agency_id = 'TMESA'", "Transports Municipals d'Ègara")
	// Latest across calendar.end_date (20260515), active calendar_dates (20260531),
	// feed_end_date (20260520); exception_type=2 (20261225) must be ignored.
	checkQuery("SELECT value FROM gtfs_meta WHERE key = 'calendar_end_date'", "20260531")
	checkQuery("SELECT value FROM gtfs_meta WHERE key = 'import_format'", gtfsImportFormat)
}

func TestDataHealth_ExpiredGTFSFeed(t *testing.T) {
	gtfsTmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", gtfsTmpDir)
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	t.Setenv("NAP_API_KEY", "test-nap-key")

	// Import expired TMESA Terrassa DB (May 2026) and active TUS Sabadell DB.
	tmesaZip := filepath.Join(gtfsTmpDir, "tmesa.zip")
	tmesaFeed := baseValidFeed()
	tmesaFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,0,0,20260101,20260531\n"
	writeTestZip(t, tmesaZip, tmesaFeed)
	if code := runGtfsImport([]string{tmesaTerrassaAgencyID, tmesaZip, gtfsTimetablePath(tmesaTerrassaAgencyID)}); code != 0 {
		t.Fatalf("import tmesa: code %d", code)
	}

	tusZip := filepath.Join(gtfsTmpDir, "tus.zip")
	tusFeed := baseValidFeed()
	tusFeed["calendar.txt"] = "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
		"S1,1,1,1,1,1,0,0,20260101,20991231\n"
	writeTestZip(t, tusZip, tusFeed)
	if code := runGtfsImport([]string{tusSabadellAgencyID, tusZip, gtfsTimetablePath(tusSabadellAgencyID)}); code != 0 {
		t.Fatalf("import tus: code %d", code)
	}

	s := newNetworkVehiclesTestServer(t, func(op string, args *Obj) (any, error) {
		return []any{}, nil
	})
	rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/data-health status %d: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Success   bool `json:"success"`
		GTFSFeeds []struct {
			AgencyID        string `json:"agencyId"`
			Name            string `json:"name"`
			Tier            string `json:"tier"`
			CalendarEndDate string `json:"calendarEndDate"`
			Expired         bool   `json:"expired"`
		} `json:"gtfsFeeds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal /api/data-health: %v", err)
	}
	if !payload.Success {
		t.Fatalf("expected success=true")
	}

	byID := map[string]int{}
	for i, f := range payload.GTFSFeeds {
		byID[f.AgencyID] = i
	}
	idx, ok := byID[tmesaTerrassaAgencyID]
	if !ok {
		t.Fatalf("expected tmesa_terrassa in gtfsFeeds, got %+v", payload.GTFSFeeds)
	}
	tmesa := payload.GTFSFeeds[idx]
	if tmesa.Name != "TMESA Terrassa" || tmesa.Tier != "timetable" || tmesa.CalendarEndDate != "2026-05-31" || !tmesa.Expired {
		t.Errorf("unexpected tmesa_terrassa feed entry: %+v", tmesa)
	}

	idxTus, ok := byID[tusSabadellAgencyID]
	if !ok {
		t.Fatalf("expected tus_sabadell in gtfsFeeds, got %+v", payload.GTFSFeeds)
	}
	tus := payload.GTFSFeeds[idxTus]
	if tus.CalendarEndDate != "2099-12-31" || tus.Expired {
		t.Errorf("unexpected tus_sabadell feed entry: %+v", tus)
	}

	// Missing DBs (rubibus, atm_urban) must not fail or appear in gtfsFeeds.
	if _, found := byID[rubibusAgencyID]; found {
		t.Errorf("missing rubibus.db should not appear in gtfsFeeds")
	}

	// When ARRIBO_CATALONIA_URBAN is disabled, /api/data-health must still succeed and omit tmesa_terrassa.
	t.Setenv("ARRIBO_CATALONIA_URBAN", "")
	rec2 := serveReq(s, http.MethodGet, "/api/data-health", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/data-health (disabled) status %d", rec2.Code)
	}
	var payload2 struct {
		GTFSFeeds []struct {
			AgencyID string `json:"agencyId"`
		} `json:"gtfsFeeds"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &payload2); err != nil {
		t.Fatalf("unmarshal disabled /api/data-health: %v", err)
	}
	for _, f := range payload2.GTFSFeeds {
		if f.AgencyID == tmesaTerrassaAgencyID {
			t.Errorf("tmesa_terrassa should not be reported when ARRIBO_CATALONIA_URBAN is disabled")
		}
	}
}
