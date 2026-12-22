package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "arribo/internal/sqlitec"
)

func writeTestZip(t testing.TB, path string, files map[string]string) {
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

	var maxSeq, stopCount sql.NullInt64
	if err := db.QueryRow("SELECT max_stop_sequence, stop_count FROM trips WHERE trip_id = 'T1'").Scan(&maxSeq, &stopCount); err != nil {
		t.Fatalf("query max_stop_sequence/stop_count: %v", err)
	}
	if !maxSeq.Valid || maxSeq.Int64 != 2 {
		t.Errorf("expected max_stop_sequence 2 for T1, got %v", maxSeq)
	}
	if !stopCount.Valid || stopCount.Int64 != 2 {
		t.Errorf("expected stop_count 2 for T1, got %v", stopCount)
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

	type planNode struct {
		id     int
		parent int
		detail string
	}
	explainNodes := func(q string, args ...any) ([]planNode, string) {
		t.Helper()
		rows, err := tt.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatalf("explain query plan: %v\nSQL: %s", err, q)
		}
		defer rows.Close()
		var nodes []planNode
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatalf("scan plan: %v", err)
			}
			nodes = append(nodes, planNode{id: id, parent: parent, detail: detail})
			lines = append(lines, detail)
		}
		return nodes, strings.Join(lines, "\n")
	}
	explain := func(q string, args ...any) string {
		t.Helper()
		_, text := explainNodes(q, args...)
		return text
	}
	hasOuterTempBTree := func(nodes []planNode) bool {
		byID := make(map[int]planNode, len(nodes))
		for _, n := range nodes {
			byID[n.id] = n
		}
		inMaterializeActive := func(parent int) bool {
			for cur := parent; cur != 0; {
				p, ok := byID[cur]
				if !ok {
					return false
				}
				if p.detail == "MATERIALIZE active" {
					return true
				}
				cur = p.parent
			}
			return false
		}
		for _, n := range nodes {
			if strings.Contains(n.detail, "USE TEMP B-TREE FOR ORDER BY") && !inMaterializeActive(n.parent) {
				return true
			}
		}
		return false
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

	// 2b. Multi-stop railLegsQuery (leaving=true and leaving=false) -> MERGE (UNION ALL) without outer USE TEMP B-TREE FOR ORDER BY
	activeCTE := `SELECT service_id FROM calendar WHERE start_date <= ? AND end_date >= ? AND monday = 1
		UNION SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 1
		EXCEPT SELECT service_id FROM calendar_dates WHERE date = ? AND exception_type = 2`
	activeArgs := []any{"20260601", "20260601", "20260601", "20260601"}

	qMultiLeave, argsMultiLeave := buildRailLegsSQL(activeCTE, activeArgs, []string{"ST1", "ST2", "ST3"}, true, 8*3600, 12*3600)
	nodesMultiLeave, planMultiLeave := explainNodes(qMultiLeave, argsMultiLeave...)
	if !strings.Contains(planMultiLeave, "MERGE (UNION ALL)") ||
		!strings.Contains(planMultiLeave, "idx_stop_times_stop") ||
		!strings.Contains(planMultiLeave, "departure_sec>") ||
		!strings.Contains(planMultiLeave, "departure_sec<") {
		t.Errorf("expected multi-stop railLegsQuery(leaving=true) to use MERGE (UNION ALL) with idx_stop_times_stop range scan, got:\n%s", planMultiLeave)
	}
	if hasOuterTempBTree(nodesMultiLeave) {
		t.Errorf("expected multi-stop railLegsQuery(leaving=true) to avoid outer USE TEMP B-TREE FOR ORDER BY, got:\n%s", planMultiLeave)
	}

	qMultiArrive, argsMultiArrive := buildRailLegsSQL(activeCTE, activeArgs, []string{"ST3", "ST4", "ST5"}, false, 8*3600, 12*3600)
	nodesMultiArrive, planMultiArrive := explainNodes(qMultiArrive, argsMultiArrive...)
	if !strings.Contains(planMultiArrive, "MERGE (UNION ALL)") ||
		!strings.Contains(planMultiArrive, "idx_stop_times_stop_arr") ||
		!strings.Contains(planMultiArrive, "arrival_sec>") ||
		!strings.Contains(planMultiArrive, "arrival_sec<") {
		t.Errorf("expected multi-stop railLegsQuery(leaving=false) to use MERGE (UNION ALL) with idx_stop_times_stop_arr range scan, got:\n%s", planMultiArrive)
	}
	if hasOuterTempBTree(nodesMultiArrive) {
		t.Errorf("expected multi-stop railLegsQuery(leaving=false) to avoid outer USE TEMP B-TREE FOR ORDER BY, got:\n%s", planMultiArrive)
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

func TestGtfsImport_StopCodeAndLegacyFallback(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "teisa.zip")
	outDB := filepath.Join(tmpDir, "teisa.db")

	feed := baseValidFeed()
	feed["stops.txt"] = "stop_id,stop_code,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
		"PF17079093,15226,Santa Eugènia 44 (Parc Central),41.9791,2.8174,0,\n" +
		"PF17079094,,Salt Terminal Bus,41.9730,2.7890,0,\n"
	feed["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
		"T1,08:00:00,08:00:00,PF17079093,1\n" +
		"T1,08:15:00,08:15:00,PF17079094,2\n"
	writeTestZip(t, zipPath, feed)

	if code := runGtfsImport([]string{gencatBusAgencyID, zipPath, outDB}); code != 0 {
		t.Fatalf("gtfs-import failed with code %d", code)
	}

	tt, err := openRtTimetable(outDB)
	if err != nil || tt == nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()

	ctx := context.Background()
	var fmtVer string
	if err := tt.db.QueryRowContext(ctx, `SELECT value FROM gtfs_meta WHERE key = 'import_format'`).Scan(&fmtVer); err != nil || fmtVer != gtfsImportFormat {
		t.Fatalf("expected import_format=%s, got %q err=%v", gtfsImportFormat, fmtVer, err)
	}
	if !tt.hasStopCodes(ctx) {
		t.Fatal("expected hasStopCodes=true on format-5 DB")
	}
	stops, err := tt.tripStops(ctx, "T1")
	if err != nil {
		t.Fatalf("tripStops: %v", err)
	}
	if len(stops) != 2 {
		t.Fatalf("expected 2 stops, got %d", len(stops))
	}
	if stops[0].ID != "PF17079093" || stops[0].StopCode != "15226" {
		t.Errorf("stop[0] = %+v, want ID=PF17079093 StopCode=15226", stops[0])
	}
	if stops[1].ID != "PF17079094" || stops[1].StopCode != "" {
		t.Errorf("stop[1] = %+v, want ID=PF17079094 StopCode=\"\"", stops[1])
	}

	// Legacy format-4 DB fallback (without stops.stop_code column).
	legacyDB := filepath.Join(tmpDir, "legacy_no_stop_code.db")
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
	if _, err := wdb.Exec(`ALTER TABLE stops DROP COLUMN stop_code`); err != nil {
		wdb.Close()
		t.Fatalf("drop stop_code: %v", err)
	}
	wdb.Close()

	ttLegacy, err := openRtTimetable(legacyDB)
	if err != nil || ttLegacy == nil {
		t.Fatalf("openRtTimetable legacy: %v", err)
	}
	defer ttLegacy.db.Close()

	if ttLegacy.hasStopCodes(ctx) {
		t.Fatal("expected hasStopCodes=false on legacy DB")
	}
	legacyStops, err := ttLegacy.tripStops(ctx, "T1")
	if err != nil {
		t.Fatalf("legacy tripStops: %v", err)
	}
	if len(legacyStops) != 2 || legacyStops[0].StopCode != "" || legacyStops[1].StopCode != "" {
		t.Errorf("unexpected legacy stops: %+v", legacyStops)
	}
}

// patchZipCentralDirUncompressedSize rewrites the 32-bit UncompressedSize in
// the central directory header for entryName so zip.OpenReader sees a spoofed
// UncompressedSize64 while the deflate stream still expands to its real size.
func patchZipCentralDirUncompressedSize(t *testing.T, zipPath, entryName string, fakeSize uint32) {
	t.Helper()
	data, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	sig := []byte{0x50, 0x4b, 0x01, 0x02} // central directory file header signature
	patched := false
	for i := 0; i <= len(data)-46; i++ {
		if !bytes.Equal(data[i:i+4], sig) {
			continue
		}
		nameLen := int(binary.LittleEndian.Uint16(data[i+28 : i+30]))
		if i+46+nameLen <= len(data) && string(data[i+46:i+46+nameLen]) == entryName {
			binary.LittleEndian.PutUint32(data[i+24:i+28], fakeSize)
			patched = true
			break
		}
	}
	if !patched {
		t.Fatalf("central directory entry %q not found in %s", entryName, zipPath)
	}
	if err := os.WriteFile(zipPath, data, 0o644); err != nil {
		t.Fatalf("write patched zip: %v", err)
	}
}

func TestGtfsImport_ZipBombRatioRejected(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "bomb.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	// ~3 MiB of highly repetitive rows compresses to a few KiB (>100x ratio).
	row := "S1," + strings.Repeat("A", 10000) + ",41.54,2.44\n"
	var sb strings.Builder
	sb.WriteString("stop_id,stop_name,stop_lat,stop_lon\n")
	for i := 0; i < 300; i++ {
		sb.WriteString(row)
	}
	feed["stops.txt"] = sb.String()
	writeTestZip(t, zipPath, feed)

	if fi, err := os.Stat(zipPath); err != nil || fi.Size() >= 1<<20 {
		t.Fatalf("expected sub-1 MiB compressed bomb zip, err=%v size=%d", err, fi.Size())
	}

	if code := runGtfsImport([]string{"test_agency", zipPath, outDB, "--bbox", "0,1,0,1"}); code != 2 {
		t.Fatalf("expected exit code 2 for zip bomb, got %d", code)
	}
	if _, err := os.Stat(outDB); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist after zip bomb rejection", outDB)
	}
	if _, err := os.Stat(outDB + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("expected %s.tmp to not exist after zip bomb rejection", outDB)
	}

	err := importGTFS("test_agency", zipPath, outDB, nil, "")
	if err == nil || !strings.Contains(err.Error(), "compression ratio") {
		t.Fatalf("expected compression ratio error, got %v", err)
	}
}

func TestGtfsImport_ZipBombSpoofedHeaderCaughtDuringStream(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "spoofed_bomb.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	feed := baseValidFeed()
	row := "S1," + strings.Repeat("A", 10000) + ",41.54,2.44\n"
	var sb strings.Builder
	sb.WriteString("stop_id,stop_name,stop_lat,stop_lon\n")
	for i := 0; i < 300; i++ {
		sb.WriteString(row)
	}
	feed["stops.txt"] = sb.String()
	writeTestZip(t, zipPath, feed)

	// 1. Direct streaming enforcement in eachCSV (bypassing validateGTFSZipEntries):
	// boundedZipReader must abort on compression ratio and per-entry size limits.
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	stopsFile := findZipFile(&zr.Reader, "stops.txt")
	if err := eachCSV(context.Background(), stopsFile, newGTFSReadBudget(defaultGTFSZipLimits), func(*csvRow) error { return nil }); err == nil || !strings.Contains(err.Error(), "compression ratio") {
		zr.Close()
		t.Fatalf("expected eachCSV streaming compression ratio error, got %v", err)
	}
	if err := eachCSV(context.Background(), stopsFile, newGTFSReadBudget(gtfsZipLimits{maxEntryBytes: 1024, maxTotalBytes: 1 << 20}), func(*csvRow) error { return nil }); err == nil || !strings.Contains(err.Error(), "uncompressed size") {
		zr.Close()
		t.Fatalf("expected eachCSV streaming per-entry size error, got %v", err)
	}
	zr.Close()

	// 2. Spoof central directory UncompressedSize to 100 bytes so metadata check
	// passes; streaming must still reject the archive and leave no DB behind.
	patchZipCentralDirUncompressedSize(t, zipPath, "stops.txt", 100)

	if err := importGTFS("test_agency", zipPath, outDB, nil, ""); err == nil {
		t.Fatal("expected error for spoofed header zip bomb, got nil")
	}
	if _, err := os.Stat(outDB); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist after spoofed zip bomb rejection", outDB)
	}
	if _, err := os.Stat(outDB + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("expected %s.tmp to not exist after spoofed zip bomb rejection", outDB)
	}

	// 3. Also verify a spoofed feed_info.txt aborts the import instead of being ignored.
	zipPath2 := filepath.Join(tmpDir, "spoofed_feed_info.zip")
	outDB2 := filepath.Join(tmpDir, "out2.db")
	feed2 := baseValidFeed()
	var fiBuf strings.Builder
	fiBuf.WriteString("feed_publisher_name,feed_version,feed_start_date,feed_end_date\n")
	fiRow := "Pub," + strings.Repeat("V", 10000) + ",20260101,20261231\n"
	for i := 0; i < 300; i++ {
		fiBuf.WriteString(fiRow)
	}
	feed2["feed_info.txt"] = fiBuf.String()
	writeTestZip(t, zipPath2, feed2)
	patchZipCentralDirUncompressedSize(t, zipPath2, "feed_info.txt", 100)

	if err := importGTFS("test_agency", zipPath2, outDB2, nil, ""); err == nil {
		t.Fatal("expected spoofed feed_info.txt to fail import, got nil")
	}
	if _, err := os.Stat(outDB2); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist after spoofed feed_info rejection", outDB2)
	}
}

func TestGtfsImport_ZipEntryTotalLimitsAndMultiPassBudget(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "valid.zip")
	feed := baseValidFeed()
	writeTestZip(t, zipPath, feed)

	var totalBytes int64
	var maxEntry int64
	for _, content := range feed {
		n := int64(len(content))
		totalBytes += n
		if n > maxEntry {
			maxEntry = n
		}
	}

	// 1. Per-entry limit exceeded (metadata check).
	outEntry := filepath.Join(tmpDir, "entry_fail.db")
	err := importGTFSContextWithLimits(context.Background(), "test_agency", zipPath, outEntry, nil, "", "", gtfsZipLimits{
		maxEntryBytes: maxEntry - 1,
		maxTotalBytes: totalBytes * 10,
	})
	if err == nil || !strings.Contains(err.Error(), "uncompressed size") {
		t.Fatalf("expected per-entry size limit error, got %v", err)
	}
	if _, err := os.Stat(outEntry); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist", outEntry)
	}

	// 2. Total archive limit exceeded across entries (metadata check).
	outTotal := filepath.Join(tmpDir, "total_fail.db")
	err = importGTFSContextWithLimits(context.Background(), "test_agency", zipPath, outTotal, nil, "", "", gtfsZipLimits{
		maxEntryBytes: maxEntry + 100,
		maxTotalBytes: totalBytes - 1,
	})
	if err == nil || !strings.Contains(err.Error(), "total uncompressed archive size") {
		t.Fatalf("expected total archive size limit error, got %v", err)
	}
	if _, err := os.Stat(outTotal); !os.IsNotExist(err) {
		t.Errorf("expected %s to not exist", outTotal)
	}

	// 3. Multi-pass import (--bbox + routeFilter) succeeds when total budget equals
	// exact unique archive uncompressed bytes (re-reads are not double-counted).
	outMulti := filepath.Join(tmpDir, "multipass_ok.db")
	bbox, err := parseBBox("41.50,41.60,2.40,2.50")
	if err != nil {
		t.Fatalf("parseBBox: %v", err)
	}
	err = importGTFSContextWithLimits(context.Background(), "test_agency", zipPath, outMulti, bbox, "41.50,41.60,2.40,2.50", "agency:A1", gtfsZipLimits{
		maxEntryBytes: maxEntry,
		maxTotalBytes: totalBytes,
	})
	if err != nil {
		t.Fatalf("expected multi-pass import within exact unique-entry budget to succeed, got %v", err)
	}
	if _, err := os.Stat(outMulti); err != nil {
		t.Errorf("expected %s to exist: %v", outMulti, err)
	}

	// 4. Streaming aggregate total budget enforcement in eachCSV across entries.
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()
	budget := newGTFSReadBudget(gtfsZipLimits{
		maxEntryBytes: maxEntry + 100,
		maxTotalBytes: totalBytes - 1,
	})
	var streamErr error
	for _, zf := range zr.File {
		if err := eachCSV(context.Background(), zf, budget, func(*csvRow) error { return nil }); err != nil {
			streamErr = err
			break
		}
	}
	if streamErr == nil || !strings.Contains(streamErr.Error(), "total uncompressed archive size") {
		t.Fatalf("expected streaming total archive size error, got %v", streamErr)
	}
}

func TestGtfsImport_EmptyStoredEntryAndZeroCompressedGuard(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "stored_empty.zip")
	outDB := filepath.Join(tmpDir, "out.db")

	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range baseValidFeed() {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	// Add an empty stored entry (CompressedSize64 == 0, UncompressedSize64 == 0).
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: "frequencies.txt", Method: zip.Store}); err != nil {
		t.Fatalf("create stored frequencies.txt: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	if code := runGtfsImport([]string{"test_agency", zipPath, outDB}); code != 0 {
		t.Fatalf("expected code 0 with empty stored entry, got %d", code)
	}

	if exceedsCompressionRatio(0, 0, gtfsMaxCompressionRatio, gtfsRatioMinBytes) {
		t.Error("empty file must not trigger compression ratio limit")
	}
	if !exceedsCompressionRatio(gtfsRatioMinBytes+1, 0, gtfsMaxCompressionRatio, gtfsRatioMinBytes) {
		t.Error("zero compressed size above min threshold must trigger compression ratio limit")
	}
}

type failOnNthErrCtx struct {
	context.Context
	failAt int
	calls  atomic.Int64
}

func (c *failOnNthErrCtx) Err() error {
	if int(c.calls.Add(1)) >= c.failAt {
		return context.Canceled
	}
	return nil
}

func TestGtfsImport_UnmatchedRouteFilterDiagnosticLog(t *testing.T) {
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "nomatch_diag.zip")
	outDB := filepath.Join(tmpDir, "nomatch_diag.db")
	feed := baseValidFeed()
	feed["agency.txt"] = "agency_id,agency_name,agency_url,agency_timezone\nTUS_109,TUS Sabadell,https://tus.cat,Europe/Madrid\nAVZ_7,Avanza Rubí,https://avanza.es,Europe/Madrid\n"
	feed["routes.txt"] = "route_id,agency_id,route_short_name,route_long_name,route_type\nR1,TUS_109,L1,Sabadell L1,3\n"
	writeTestZip(t, zipPath, feed)

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	err := importGTFSContext(context.Background(), "test_nomatch", zipPath, outDB, nil, "", "agency:NO_SUCH_")
	if err == nil {
		t.Fatal("expected error for zero-route filtered import, got nil")
	}
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 diagnostic log line, got %d: %q", len(lines), logBuf.String())
	}
	for _, want := range []string{"test_nomatch", "agency:NO_SUCH_", "AVZ_", "TUS_", "Avanza Rubí", "TUS Sabadell"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("diagnostic log %q missing %q", lines[0], want)
		}
	}
}

// failOnNthImportErrCtx counts only the Err() calls written in gtfsimport.go.
// database/sql also calls Err(), from its own goroutines, a varying number of
// times, so a position in the full count does not name a checkpoint reliably.
type failOnNthImportErrCtx struct {
	context.Context
	failAt int
	calls  atomic.Int64
	onFail func()
}

func (c *failOnNthImportErrCtx) Err() error {
	if _, file, _, ok := runtime.Caller(1); ok && filepath.Base(file) == "gtfsimport.go" {
		if int(c.calls.Add(1)) >= c.failAt {
			if c.onFail != nil {
				c.onFail()
			}
			return context.Canceled
		}
	}
	return c.Context.Err()
}

type cancelOnNthDoneCtx struct {
	context.Context
	cancel context.CancelFunc
	failAt int
	calls  atomic.Int64
}

func (c *cancelOnNthDoneCtx) Done() <-chan struct{} {
	if int(c.calls.Add(1)) >= c.failAt {
		c.cancel()
	}
	return c.Context.Done()
}

func TestGtfsImport_RouteFilterMacOSXAndCancellation(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()

	// 1. routeFilter matching (agency + route clauses), parent_station preservation,
	//    HTTP validators metadata, and __MACOSX / ._ zip entry skipping.
	t.Run("routeFilter_and_macosx_skip", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "route_filter.zip")
		outDB := filepath.Join(tmpDir, "route_filter.db")

		feed := baseValidFeed()
		feed["agency.txt"] = "agency_id,agency_name,agency_url,agency_timezone\n" +
			"VFP_1,Vilafranca Bus,http://example.com,Europe/Madrid\n" +
			"TEI_1,TEISA,http://example.com,Europe/Madrid\n" +
			"OTH_1,Other Op,http://example.com,Europe/Madrid\n"
		feed["routes.txt"] = "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_VFP,VFP_1,L1,Vilafranca L1,3\n" +
			"TEI_1648,TEI_1,L2,Banyoles L2,3\n" +
			"R_DROP,OTH_1,L9,Dropped Line,3\n"
		feed["stops.txt"] = "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"P_HUB,Central Hub,41.346,1.697,1,\n" +
			"ST_VFP,Platform 1,41.346,1.697,0,P_HUB\n" +
			"ST_TEI,Banyoles Stop,42.119,2.766,0,\n" +
			"ST_DROP,Unused Stop,41.100,1.100,0,\n"
		feed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R_VFP,S1,T_VFP,Hub,0,SH_VFP\n" +
			"TEI_1648,S1,T_TEI,Banyoles,0,\n" +
			"R_DROP,S1,T_DROP,Nowhere,0,SH_DROP\n"
		feed["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_VFP,08:00:00,08:00:00,ST_VFP,1\n" +
			"T_VFP,08:10:00,08:10:00,ST_TEI,2\n" +
			"T_TEI,09:00:00,09:00:00,ST_TEI,1\n" +
			"T_DROP,10:00:00,10:00:00,ST_DROP,1\n"
		feed["shapes.txt"] = "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n" +
			"SH_VFP,1,41.346,1.697\n" +
			"SH_DROP,1,41.100,1.100\n"
		// Add __MACOSX and AppleDouble ._ decoy entries that must be skipped by findZipFile.
		feed["__MACOSX/._stops.txt"] = "corrupt binary junk"
		feed["__MACOSX/stops.txt"] = "stop_id,stop_name,stop_lat,stop_lon\nBAD,Bad,0,0\n"
		feed["._routes.txt"] = "corrupt appledouble"

		writeTestZip(t, zipPath, feed)

		// Verify findZipFile skips __MACOSX and ._ entries directly.
		zr, err := zip.OpenReader(zipPath)
		if err != nil {
			t.Fatalf("open zip: %v", err)
		}
		if got := findZipFile(&zr.Reader, "stops.txt"); got == nil || got.Name != "stops.txt" {
			zr.Close()
			t.Fatalf("findZipFile(stops.txt) = %v, want stops.txt", got)
		}
		if got := findZipFile(&zr.Reader, "._routes.txt"); got != nil {
			zr.Close()
			t.Fatalf("findZipFile(._routes.txt) = %v, want nil", got)
		}
		zr.Close()

		filterSpec := "agency:VFP_;route:TEI_1648"
		err = importGTFSContextWithMeta(
			context.Background(),
			"test_filtered",
			zipPath,
			outDB,
			nil,
			"",
			filterSpec,
			defaultGTFSZipLimits,
			gtfsHTTPValidators{ETag: `"etag-123"`, LastModified: "Wed, 01 Apr 2026 00:00:00 GMT"},
		)
		if err != nil {
			t.Fatalf("importGTFSContextWithMeta: %v", err)
		}

		db, err := sql.Open("sqlite", outDB)
		if err != nil {
			t.Fatalf("open outDB: %v", err)
		}
		defer db.Close()

		assertCount := func(query string, want int) {
			t.Helper()
			var got int
			if err := db.QueryRow(query).Scan(&got); err != nil {
				t.Fatalf("query %q: %v", query, err)
			}
			if got != want {
				t.Errorf("query %q = %d, want %d", query, got, want)
			}
		}
		assertCount("SELECT COUNT(*) FROM routes", 2)
		assertCount("SELECT COUNT(*) FROM routes WHERE route_id = 'R_DROP'", 0)
		assertCount("SELECT COUNT(*) FROM trips", 2)
		assertCount("SELECT COUNT(*) FROM stops WHERE stop_id IN ('P_HUB', 'ST_VFP', 'ST_TEI')", 3)
		assertCount("SELECT COUNT(*) FROM stops WHERE stop_id = 'ST_DROP'", 0)
		assertCount("SELECT COUNT(*) FROM agencies WHERE gtfs_agency_id IN ('VFP_1', 'TEI_1')", 2)
		assertCount("SELECT COUNT(*) FROM agencies WHERE gtfs_agency_id = 'OTH_1'", 0)
		assertCount("SELECT COUNT(*) FROM shapes WHERE shape_id = 'SH_VFP'", 1)
		assertCount("SELECT COUNT(*) FROM shapes WHERE shape_id = 'SH_DROP'", 0)

		var gotFilter, gotETag, gotLM string
		_ = db.QueryRow("SELECT value FROM gtfs_meta WHERE key = 'route_filter'").Scan(&gotFilter)
		_ = db.QueryRow("SELECT value FROM gtfs_meta WHERE key = 'http_etag'").Scan(&gotETag)
		_ = db.QueryRow("SELECT value FROM gtfs_meta WHERE key = 'http_last_modified'").Scan(&gotLM)
		if gotFilter != filterSpec || gotETag != `"etag-123"` || gotLM != "Wed, 01 Apr 2026 00:00:00 GMT" {
			t.Errorf("unexpected meta: route_filter=%q etag=%q last_modified=%q", gotFilter, gotETag, gotLM)
		}
	})

	// 2. routeFilter matching zero routes rejects the import and removes .tmp.
	t.Run("routeFilter_no_match_drops_agencies", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "nomatch.zip")
		outDB := filepath.Join(tmpDir, "nomatch.db")
		writeTestZip(t, zipPath, baseValidFeed())

		err := importGTFSContext(context.Background(), "test_nomatch", zipPath, outDB, nil, "", "agency:NO_SUCH_")
		if err == nil {
			t.Fatal("expected error for zero-route filtered import, got nil")
		}
		if _, statErr := os.Stat(outDB); !os.IsNotExist(statErr) {
			t.Errorf("expected %s not to exist after rejected import, stat err=%v", outDB, statErr)
		}
		if _, statErr := os.Stat(outDB + ".tmp"); !os.IsNotExist(statErr) {
			t.Errorf("expected %s.tmp to be removed after rejected import, stat err=%v", outDB, statErr)
		}
	})

	// 2b. Zero-route filtered import preserves an existing valid database.
	t.Run("routeFilter_no_match_preserves_existing_db", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "preserve_routes.zip")
		outDB := filepath.Join(tmpDir, "preserve_routes.db")
		writeTestZip(t, zipPath, baseValidFeed())

		if err := importGTFSContext(context.Background(), "rubibus", zipPath, outDB, nil, "", ""); err != nil {
			t.Fatalf("seed valid db: %v", err)
		}
		fiBefore, err := os.Stat(outDB)
		if err != nil {
			t.Fatalf("stat seed db: %v", err)
		}

		err = importGTFSContext(context.Background(), "rubibus", zipPath, outDB, nil, "", "agency:NO_SUCH_")
		if err == nil {
			t.Fatal("expected error when routeFilter matches 0 routes")
		}
		if _, statErr := os.Stat(outDB + ".tmp"); !os.IsNotExist(statErr) {
			t.Errorf("expected .tmp removed, stat err=%v", statErr)
		}
		fiAfter, err := os.Stat(outDB)
		if err != nil {
			t.Fatalf("stat preserved db: %v", err)
		}
		if !fiAfter.ModTime().Equal(fiBefore.ModTime()) {
			t.Errorf("existing db mtime changed: %v -> %v", fiBefore.ModTime(), fiAfter.ModTime())
		}
		db, err := sql.Open("sqlite", outDB)
		if err != nil {
			t.Fatalf("open preserved db: %v", err)
		}
		defer db.Close()
		var routes, trips int
		_ = db.QueryRow("SELECT COUNT(*) FROM routes").Scan(&routes)
		_ = db.QueryRow("SELECT COUNT(*) FROM trips").Scan(&trips)
		if routes == 0 || trips == 0 {
			t.Fatalf("preserved db was emptied: routes=%d trips=%d", routes, trips)
		}
	})

	// 2c. Zero-trip import rejects and preserves an existing valid database.
	t.Run("zero_trips_preserves_existing_db", func(t *testing.T) {
		validZip := filepath.Join(tmpDir, "preserve_trips_valid.zip")
		emptyTripsZip := filepath.Join(tmpDir, "preserve_trips_empty.zip")
		outDB := filepath.Join(tmpDir, "preserve_trips.db")
		writeTestZip(t, validZip, baseValidFeed())
		noTripsFeed := baseValidFeed()
		noTripsFeed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,direction_id\n"
		writeTestZip(t, emptyTripsZip, noTripsFeed)

		if err := importGTFSContext(context.Background(), "rubibus", validZip, outDB, nil, "", ""); err != nil {
			t.Fatalf("seed valid db: %v", err)
		}
		err := importGTFSContext(context.Background(), "rubibus", emptyTripsZip, outDB, nil, "", "")
		if err == nil {
			t.Fatal("expected error when import keeps 0 trips")
		}
		if _, statErr := os.Stat(outDB + ".tmp"); !os.IsNotExist(statErr) {
			t.Errorf("expected .tmp removed, stat err=%v", statErr)
		}
		db, err := sql.Open("sqlite", outDB)
		if err != nil {
			t.Fatalf("open preserved db: %v", err)
		}
		defer db.Close()
		var trips int
		_ = db.QueryRow("SELECT COUNT(*) FROM trips").Scan(&trips)
		if trips == 0 {
			t.Fatal("expected existing trips to be preserved")
		}
	})

	// 2d. Rubíbus agency-name fallback imports routes when agency_id prefix is renamed.
	t.Run("rubibus_agency_name_fallback", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "rubibus_renamed.zip")
		outDB := filepath.Join(tmpDir, "rubibus_renamed.db")
		feed := baseValidFeed()
		feed["agency.txt"] = strings.Join([]string{
			"agency_id,agency_name,agency_url,agency_timezone",
			"TUS_109,TUS Sabadell,https://tus.cat,Europe/Madrid",
			"AVZ_99,Autobusos Urbans de Rubí,https://rubi.avanzagrupo.com,Europe/Madrid",
			"FIG_47,TEISA Figueres,https://teisa-bus.com,Europe/Madrid",
		}, "\n") + "\n"
		feed["routes.txt"] = strings.Join([]string{
			"route_id,agency_id,route_short_name,route_long_name,route_type",
			"TUS_R1,TUS_109,L1,Sabadell L1,3",
			"AVZ_L1,AVZ_99,L1,Can Serrafossà - El Pinar,3",
			"FIG_R1,FIG_47,L1,Figueres L1,3",
		}, "\n") + "\n"
		feed["trips.txt"] = strings.Join([]string{
			"route_id,service_id,trip_id,trip_headsign,direction_id",
			"TUS_R1,S1,T_TUS,Sabadell,0",
			"AVZ_L1,S1,T_RUB,El Pinar,0",
			"FIG_R1,S1,T_FIG,Figueres,0",
		}, "\n") + "\n"
		feed["stop_times.txt"] = strings.Join([]string{
			"trip_id,arrival_time,departure_time,stop_id,stop_sequence",
			"T_TUS,08:00:00,08:00:00,ST1,1",
			"T_TUS,08:10:00,08:10:00,ST2,2",
			"T_RUB,08:00:00,08:00:00,ST1,1",
			"T_RUB,08:10:00,08:10:00,ST2,2",
			"T_FIG,08:00:00,08:00:00,ST1,1",
			"T_FIG,08:10:00,08:10:00,ST2,2",
		}, "\n") + "\n"
		writeTestZip(t, zipPath, feed)

		if err := importGTFSContext(context.Background(), rubibusAgencyID, zipPath, outDB, nil, "", rubibusFilter); err != nil {
			t.Fatalf("importGTFSContext(rubibus fallback): %v", err)
		}
		db, err := sql.Open("sqlite", outDB)
		if err != nil {
			t.Fatalf("open outDB: %v", err)
		}
		defer db.Close()
		var keptRoute string
		var routeCount int
		_ = db.QueryRow("SELECT COUNT(*) FROM routes").Scan(&routeCount)
		_ = db.QueryRow("SELECT route_id FROM routes LIMIT 1").Scan(&keptRoute)
		if routeCount != 1 || keptRoute != "AVZ_L1" {
			t.Fatalf("got routeCount=%d keptRoute=%q, want 1 and AVZ_L1", routeCount, keptRoute)
		}
	})

	// 3. Pre-cancelled context fails immediately before opening zip.
	t.Run("pre_cancelled_context", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "cancel_pre.zip")
		outDB := filepath.Join(tmpDir, "cancel_pre.db")
		writeTestZip(t, zipPath, baseValidFeed())

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := importGTFSContextWithMeta(ctx, "test_agency", zipPath, outDB, nil, "", "", defaultGTFSZipLimits, gtfsHTTPValidators{})
		if err != context.Canceled {
			t.Fatalf("got err=%v, want context.Canceled", err)
		}
		if _, statErr := os.Stat(outDB); !os.IsNotExist(statErr) {
			t.Errorf("expected %s not to exist", outDB)
		}
	})

	// 4. Context cancelled after index creation hits post-index ctx.Err() guard.
	t.Run("post_index_cancelled_context", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "cancel_post.zip")
		probeDB := filepath.Join(tmpDir, "cancel_probe.db")
		outDB := filepath.Join(tmpDir, "cancel_post.db")
		writeTestZip(t, zipPath, baseValidFeed())

		// First measure how many ctx.Err() calls happen up to completion (no cancellation).
		probeCtx := &failOnNthErrCtx{Context: context.Background(), failAt: 1 << 30}
		if err := importGTFSContextWithMeta(probeCtx, "test_agency", zipPath, probeDB, nil, "", "", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != nil {
			t.Fatalf("probe import failed: %v", err)
		}
		totalCalls := int(probeCtx.calls.Load())
		if totalCalls < 2 {
			t.Fatalf("expected at least 2 ctx.Err() checks, got %d", totalCalls)
		}

		// Cancel on the final ctx.Err() check (the pre-rename check).
		cancelCtx := &failOnNthErrCtx{Context: context.Background(), failAt: totalCalls}
		err := importGTFSContextWithMeta(cancelCtx, "test_agency", zipPath, outDB, nil, "", "", defaultGTFSZipLimits, gtfsHTTPValidators{})
		if err != context.Canceled {
			t.Fatalf("got err=%v, want context.Canceled", err)
		}
		if _, statErr := os.Stat(outDB); !os.IsNotExist(statErr) {
			t.Errorf("expected %s not to exist after cancellation", outDB)
		}
		if _, statErr := os.Stat(outDB + ".tmp"); !os.IsNotExist(statErr) {
			t.Errorf("expected %s.tmp not to exist after cancellation", outDB)
		}
	})

	// 5. Cancellation inside eachCSV stops scanning immediately.
	t.Run("eachCSV_cancellation", func(t *testing.T) {
		zipPath := filepath.Join(tmpDir, "cancel_eachcsv.zip")
		feed := baseValidFeed()
		feed["stops.txt"] = "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Stop 1,41.38,2.17,0,\n" +
			"S2,Stop 2,41.39,2.18,0,\n" +
			"S3,Stop 3,41.40,2.19,0,\n"
		writeTestZip(t, zipPath, feed)

		zr, err := zip.OpenReader(zipPath)
		if err != nil {
			t.Fatalf("open zip: %v", err)
		}
		defer zr.Close()
		stopsFile := findZipFile(&zr.Reader, "stops.txt")

		ctx, cancel := context.WithCancel(context.Background())
		rows := 0
		err = eachCSV(ctx, stopsFile, newGTFSReadBudget(defaultGTFSZipLimits), func(*csvRow) error {
			rows++
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got err=%v, want context.Canceled", err)
		}
		if rows != 1 {
			t.Fatalf("scanned %d rows after cancellation, want 1", rows)
		}
	})

	// 6. Cancellation across every stage: eachCSV pre-filter scans (routeFilter + bbox),
	//    table inserts, inferDirections, gtfs_meta, ANALYZE, and pre-rename guard.
	t.Run("all_stages_cancellation_and_cleanup", func(t *testing.T) {
		stageDir := t.TempDir()
		zipPath := filepath.Join(stageDir, "stages.zip")
		feed := baseValidFeed()
		feed["agency.txt"] = "agency_id,agency_name,agency_url,agency_timezone\nA1,Agency 1,http://example.com,Europe/Madrid\n"
		feed["routes.txt"] = "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"R1,A1,L1,Line 1,3,FF0000,FFFFFF\n" +
			"R2,A1,L2,Line 2,3,00FF00,FFFFFF\n"
		feed["stops.txt"] = "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S1,Stop 1,41.38,2.17,0,\n" +
			"S2,Stop 2,41.39,2.18,0,\n"
		// Omit direction_id so inferDirections processes both routes R1 and R2.
		feed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"R1,SVC1,T1,, ,SH1\n" +
			"R1,SVC1,T2,, ,SH1\n" +
			"R2,SVC1,T3,, ,SH1\n" +
			"R2,SVC1,T4,, ,SH1\n"
		feed["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,S1,1\n" +
			"T1,08:10:00,08:10:00,S2,2\n" +
			"T2,09:00:00,09:00:00,S2,1\n" +
			"T2,09:10:00,09:10:00,S1,2\n" +
			"T3,10:00:00,10:00:00,S1,1\n" +
			"T3,10:10:00,10:10:00,S2,2\n" +
			"T4,11:00:00,11:00:00,S2,1\n" +
			"T4,11:10:00,11:10:00,S1,2\n"
		writeTestZip(t, zipPath, feed)

		bbox, err := parseBBox("41.0,42.0,2.0,3.0")
		if err != nil {
			t.Fatalf("parseBBox: %v", err)
		}

		probeDB := filepath.Join(stageDir, "probe.db")
		probeCtx := &failOnNthErrCtx{Context: context.Background(), failAt: 1 << 30}
		if err := importGTFSContextWithMeta(probeCtx, "test_agency", zipPath, probeDB, bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != nil {
			t.Fatalf("probe import failed: %v", err)
		}
		totalErrChecks := int(probeCtx.calls.Load())
		if totalErrChecks < 10 {
			t.Fatalf("expected many ctx.Err() checks across all stages, got %d", totalErrChecks)
		}

		var sawInfer, sawMeta, sawAnalyze, sawPreRename bool
		// Sweep explicit ctx.Err() checkpoints (eachCSV, inferDirections, pre-commit, post-index, pre-rename).
		for failAt := 1; failAt <= totalErrChecks; failAt++ {
			runDir := filepath.Join(stageDir, fmt.Sprintf("fail_err_%d", failAt))
			outDB := filepath.Join(runDir, "out.db")
			cancelCtx := &failOnNthErrCtx{Context: context.Background(), failAt: failAt}
			err := importGTFSContextWithMeta(cancelCtx, "test_agency", zipPath, outDB, bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{})
			if err == nil && int(cancelCtx.calls.Load()) < failAt {
				// Async sql.Rows.awaitDone can add +/-1 ctx.Err() call on the probe run.
				continue
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("failAt=%d: got err=%v, want context.Canceled", failAt, err)
			}
			msg := err.Error()
			switch {
			case strings.Contains(msg, "infer directions:"):
				sawInfer = true
			}
			if _, statErr := os.Stat(outDB); !os.IsNotExist(statErr) {
				t.Fatalf("failAt=%d: expected %s not to exist", failAt, outDB)
			}
			if entries, rdErr := os.ReadDir(runDir); rdErr == nil {
				for _, e := range entries {
					if isGTFSTempFile(e.Name()) {
						t.Fatalf("failAt=%d: leftover temp file %s", failAt, e.Name())
					}
				}
			}
		}

		// The importer's own last checkpoint is the one right before the rename.
		importProbe := &failOnNthImportErrCtx{Context: context.Background(), failAt: 1 << 30}
		if err := importGTFSContextWithMeta(importProbe, "test_agency", zipPath, filepath.Join(stageDir, "import_probe.db"), bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != nil {
			t.Fatalf("import probe failed: %v", err)
		}
		preRenameDir := filepath.Join(stageDir, "fail_pre_rename")
		preRenameDB := filepath.Join(preRenameDir, "out.db")
		preRenameCtx := &failOnNthImportErrCtx{Context: context.Background(), failAt: int(importProbe.calls.Load())}
		preRenameCtx.onFail = func() {
			// ANALYZE is the last SQL stage; its table proves nothing but the rename is left.
			entries, _ := os.ReadDir(preRenameDir)
			for _, e := range entries {
				if !isGTFSTempFile(e.Name()) || strings.HasSuffix(e.Name(), "-wal") || strings.HasSuffix(e.Name(), "-shm") {
					continue
				}
				db, err := sql.Open("sqlite", filepath.Join(preRenameDir, e.Name()))
				if err != nil {
					continue
				}
				var n int
				if db.QueryRow("SELECT COUNT(*) FROM sqlite_stat1").Scan(&n) == nil && n > 0 {
					sawPreRename = true
				}
				db.Close()
			}
		}
		if err := importGTFSContextWithMeta(preRenameCtx, "test_agency", zipPath, preRenameDB, bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != context.Canceled {
			t.Fatalf("pre-rename: got err=%v, want a bare context.Canceled", err)
		}
		if _, statErr := os.Stat(preRenameDB); !os.IsNotExist(statErr) {
			t.Fatalf("pre-rename: expected %s not to exist", preRenameDB)
		}
		if entries, rdErr := os.ReadDir(preRenameDir); rdErr == nil {
			for _, e := range entries {
				if isGTFSTempFile(e.Name()) {
					t.Fatalf("pre-rename: leftover temp file %s", e.Name())
				}
			}
		}

		// Sweep real context.WithCancel via ctx.Done() checkpoints to verify SQL ExecContext
		// cancellation in prepared inserts, inferDirections, gtfs_meta, and ANALYZE.
		doneProbeBase, doneProbeCancel := context.WithCancel(context.Background())
		defer doneProbeCancel()
		doneProbeCtx := &cancelOnNthDoneCtx{Context: doneProbeBase, cancel: doneProbeCancel, failAt: 1 << 30}
		if err := importGTFSContextWithMeta(doneProbeCtx, "test_agency", zipPath, filepath.Join(stageDir, "done_probe.db"), bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != nil {
			t.Fatalf("done probe import failed: %v", err)
		}
		totalDoneChecks := int(doneProbeCtx.calls.Load())
		if totalDoneChecks < 10 {
			t.Fatalf("expected many ctx.Done() checks across SQL stages, got %d", totalDoneChecks)
		}
		for failAt := 1; failAt <= totalDoneChecks; failAt++ {
			runDir := filepath.Join(stageDir, fmt.Sprintf("fail_done_%d", failAt))
			outDB := filepath.Join(runDir, "out.db")
			baseCtx, cancel := context.WithCancel(context.Background())
			cancelCtx := &cancelOnNthDoneCtx{Context: baseCtx, cancel: cancel, failAt: failAt}
			err := importGTFSContextWithMeta(cancelCtx, "test_agency", zipPath, outDB, bbox, "41.0,42.0,2.0,3.0", "agency:A1", defaultGTFSZipLimits, gtfsHTTPValidators{})
			canceled := baseCtx.Err() == context.Canceled
			cancel()
			if err == nil && !canceled {
				continue
			}
			if err == nil {
				// database/sql calls ctx.Done() from its own awaitDone goroutines, so the
				// Nth call (and the cancel) can land after the import's last checkpoint;
				// the synchronous ctx.Err() sweep above covers every checkpoint. A late
				// cancel is fine as long as the import really completed.
				db, oerr := sql.Open("sqlite", outDB)
				if oerr != nil {
					t.Fatalf("done failAt=%d: open completed import: %v", failAt, oerr)
				}
				var trips int
				qerr := db.QueryRow("SELECT COUNT(*) FROM trips").Scan(&trips)
				db.Close()
				if qerr != nil || trips == 0 {
					t.Fatalf("done failAt=%d: import returned nil after cancel but output is incomplete (trips=%d, err=%v)", failAt, trips, qerr)
				}
				continue
			}
			// Concurrent tx rollback on ctx cancel can return sql: statement is closed / sql.ErrTxDone.
			if !errors.Is(err, context.Canceled) && !canceled {
				t.Fatalf("done failAt=%d: got err=%v, want context.Canceled", failAt, err)
			}
			msg := err.Error()
			switch {
			case strings.Contains(msg, "infer directions:"):
				sawInfer = true
			case strings.Contains(msg, "meta:"):
				sawMeta = true
			case strings.Contains(msg, "analyze:"):
				sawAnalyze = true
			}
			if _, statErr := os.Stat(outDB); !os.IsNotExist(statErr) {
				t.Fatalf("done failAt=%d: expected %s not to exist", failAt, outDB)
			}
			if entries, rdErr := os.ReadDir(runDir); rdErr == nil {
				for _, e := range entries {
					if isGTFSTempFile(e.Name()) {
						t.Fatalf("done failAt=%d: leftover temp file %s", failAt, e.Name())
					}
				}
			}
		}
		if !sawInfer || !sawMeta || !sawAnalyze || !sawPreRename {
			t.Fatalf("missing stage cancellation coverage: infer=%v meta=%v analyze=%v preRename=%v",
				sawInfer, sawMeta, sawAnalyze, sawPreRename)
		}
	})
}

func TestGtfsImport_ConcurrentUniqueTempFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "feed.zip")
	outDB := filepath.Join(dir, "concurrent.db")
	writeTestZip(t, zipPath, baseValidFeed())

	const workers = 6
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = importGTFSContextWithMeta(context.Background(), "test_agency", zipPath, outDB, nil, "", "", defaultGTFSZipLimits, gtfsHTTPValidators{})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open outDB: %v", err)
	}
	defer db.Close()
	var stops int
	if err := db.QueryRow("SELECT COUNT(*) FROM stops").Scan(&stops); err != nil {
		t.Fatalf("query stops: %v", err)
	}
	if stops != 2 {
		t.Fatalf("stops = %d, want 2", stops)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if isGTFSTempFile(e.Name()) {
			t.Errorf("leftover temp file after concurrent imports: %s", e.Name())
		}
	}
}

func TestGtfsImport_MalformedCSVRowSkipCounters(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		file      string
		content   string
		table     string
		wantCount int
	}{
		{
			name: "trips missing required fields and invalid direction_id",
			file: "trips.txt",
			content: "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
				",S1,T_NOROUTE,Bad,0,\n" +
				"R1,,T_NOSVC,Bad,0,\n" +
				"R1,S1,,Bad,0,\n" +
				"R1,S1,T_BADDIR,Bad,not_an_int,\n" +
				"R1,S1,T1,Station,0,SH1\n",
			table:     "trips",
			wantCount: 1,
		},
		{
			name: "stop_times missing fields bad sequence and invalid times",
			file: "stop_times.txt",
			content: "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
				",08:00:00,08:00:00,ST1,1\n" +
				"T1,08:00:00,08:00:00,,1\n" +
				"T1,08:00:00,08:00:00,ST1,badseq\n" +
				"T1,99:99:99,08:00:00,ST1,1\n" +
				"T1,08:00:00,badtime,ST1,1\n" +
				"T1,08:00:00,08:00:00,ST1,1\n" +
				"T1,08:15:00,08:15:00,ST2,2\n",
			table:     "stop_times",
			wantCount: 2,
		},
		{
			name: "stops missing id bad coords and bad location_type",
			file: "stops.txt",
			content: "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
				",No ID,41.53,2.44,0,\n" +
				"ST_BADLAT,Bad Lat,notfloat,2.44,0,\n" +
				"ST_BADLON,Bad Lon,41.53,notfloat,0,\n" +
				"ST_BADLOC,Bad Loc,41.53,2.44,notint,\n" +
				"ST1,Stop One,41.5381,2.4447,0,\n" +
				"ST2,Stop Two,41.5400,2.4500,0,\n",
			table:     "stops",
			wantCount: 2,
		},
		{
			name: "routes missing id and bad route_type",
			file: "routes.txt",
			content: "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
				",A1,X,No ID,3\n" +
				"R_BADTYPE,A1,Y,Bad Type,notint\n" +
				"R1,A1,1,Route 1,3\n",
			table:     "routes",
			wantCount: 1,
		},
		{
			name: "agency missing agency_name",
			file: "agency.txt",
			content: "agency_id,agency_name,agency_url,agency_timezone\n" +
				"A_NONAME,,http://example.com,Europe/Madrid\n" +
				"A1,Test Agency,http://example.com,Europe/Madrid\n",
			table:     "agencies",
			wantCount: 1,
		},
		{
			name: "calendar missing required fields and bad weekday bit",
			file: "calendar.txt",
			content: "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
				",1,1,1,1,1,0,0,20260101,20261231\n" +
				"S_NOSTART,1,1,1,1,1,0,0,,20261231\n" +
				"S_NOEND,1,1,1,1,1,0,0,20260101,\n" +
				"S_BADWD,1,1,bad,1,1,0,0,20260101,20261231\n" +
				"S1,1,1,1,1,1,0,0,20260101,20261231\n",
			table:     "calendar",
			wantCount: 1,
		},
		{
			name: "calendar_dates missing fields and bad exception_type",
			file: "calendar_dates.txt",
			content: "service_id,date,exception_type\n" +
				",20260501,1\n" +
				"S1,,1\n" +
				"S1,20260501,notint\n" +
				"S1,20260502,2\n",
			table:     "calendar_dates",
			wantCount: 1,
		},
		{
			name: "frequencies missing fields bad times bad headway and bad exact_times",
			file: "frequencies.txt",
			content: "trip_id,start_time,end_time,headway_secs,exact_times\n" +
				",08:00:00,10:00:00,600,0\n" +
				"T1,bad,10:00:00,600,0\n" +
				"T1,08:00:00,bad,600,0\n" +
				"T1,08:00:00,10:00:00,notint,0\n" +
				"T1,08:00:00,10:00:00,600,notint\n" +
				"T1,08:00:00,10:00:00,600,1\n",
			table:     "frequencies",
			wantCount: 1,
		},
		{
			name: "shapes missing id and bad sequence or coordinates",
			file: "shapes.txt",
			content: "shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n" +
				",1,41.53,2.44\n" +
				"SH1,notint,41.53,2.44\n" +
				"SH1,1,notfloat,2.44\n" +
				"SH1,1,41.53,notfloat\n" +
				"SH1,1,41.5381,2.4447\n",
			table:     "shapes",
			wantCount: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			zipPath := filepath.Join(tmpDir, "malformed.zip")
			outDB := filepath.Join(tmpDir, "out.db")

			feed := baseValidFeed()
			feed[tc.file] = tc.content
			writeTestZip(t, zipPath, feed)

			if err := importGTFS("test_agency", zipPath, outDB, nil, ""); err != nil {
				t.Fatalf("importGTFS: %v", err)
			}
			db, err := sql.Open("sqlite", outDB)
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			defer db.Close()

			var got int
			if err := db.QueryRow("SELECT COUNT(*) FROM " + tc.table).Scan(&got); err != nil {
				t.Fatalf("count %s: %v", tc.table, err)
			}
			if got != tc.wantCount {
				t.Errorf("%s row count = %d, want %d", tc.table, got, tc.wantCount)
			}
		})
	}
}

func TestGtfsImport_GencatBusShortNameDisambiguation(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "gencat_dup.zip")
	outDB := filepath.Join(tmpDir, "gencat_dup.db")

	feed := baseValidFeed()
	feed["routes.txt"] = "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
		"R1,A1,L1,First L1,3\n" +
		"R2,A1, L1 ,Duplicate L1,3\n" +
		"R3,A1,   ,Empty Short Name,3\n"
	feed["trips.txt"] = "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
		"R1,S1,T1,Station,0,\n" +
		"R2,S1,T2,Station,0,\n" +
		"R3,S1,T3,Station,0,\n"
	feed["stop_times.txt"] = "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
		"T1,08:00:00,08:00:00,ST1,1\n" +
		"T1,08:15:00,08:15:00,ST2,2\n" +
		"T2,09:00:00,09:00:00,ST1,1\n" +
		"T2,09:15:00,09:15:00,ST2,2\n" +
		"T3,10:00:00,10:00:00,ST1,1\n" +
		"T3,10:15:00,10:15:00,ST2,2\n"
	writeTestZip(t, zipPath, feed)

	if err := importGTFS(gencatBusAgencyID, zipPath, outDB, nil, ""); err != nil {
		t.Fatalf("importGTFS(gencat_bus): %v", err)
	}
	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	want := map[string]string{
		"R1": "L1",
		"R2": "R2",
		"R3": "R3",
	}
	for rid, wantShort := range want {
		var got string
		if err := db.QueryRow("SELECT short_name FROM routes WHERE route_id = ?", rid).Scan(&got); err != nil {
			t.Fatalf("query route %s: %v", rid, err)
		}
		if got != wantShort {
			t.Errorf("route %s short_name = %q, want %q", rid, got, wantShort)
		}
	}
}

func TestParseGTFSTime(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		wantSec int
		wantErr bool
	}{
		{name: "midnight", input: "00:00:00", wantSec: 0},
		{name: "trimmed valid", input: " 08:15:30 ", wantSec: 8*3600 + 15*60 + 30},
		{name: "tab padded valid", input: "\t 09:05:07 \r\n", wantSec: 9*3600 + 5*60 + 7},
		{name: "single digit components", input: "8:5:9", wantSec: 8*3600 + 5*60 + 9},
		{name: "post-midnight", input: "25:59:59", wantSec: 25*3600 + 59*60 + 59},
		{name: "multi-day hours", input: "100:00:00", wantSec: 100 * 3600},
		{name: "empty", input: "", wantErr: true},
		{name: "whitespace only", input: "   ", wantErr: true},
		{name: "too few parts", input: "08:15", wantErr: true},
		{name: "too many parts", input: "08:15:00:00", wantErr: true},
		{name: "empty hour", input: ":00:00", wantErr: true},
		{name: "empty minute", input: "08::00", wantErr: true},
		{name: "empty second", input: "08:00:", wantErr: true},
		{name: "internal space", input: "08 :00:00", wantErr: true},
		{name: "non-numeric hour", input: "ab:00:00", wantErr: true},
		{name: "non-numeric minute", input: "08:cd:00", wantErr: true},
		{name: "non-numeric second", input: "08:00:ef", wantErr: true},
		{name: "negative hour", input: "-1:00:00", wantErr: true},
		{name: "negative minute", input: "08:-1:00", wantErr: true},
		{name: "minute 60", input: "08:60:00", wantErr: true},
		{name: "negative second", input: "08:00:-1", wantErr: true},
		{name: "second 60", input: "08:00:60", wantErr: true},
		{name: "overflow hour", input: "99999999999999999999:00:00", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseGTFSTime(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseGTFSTime(%q) = (%d, nil), want error", tc.input, got)
				}
				return
			}
			if err != nil || got != tc.wantSec {
				t.Fatalf("parseGTFSTime(%q) = (%d, %v), want (%d, nil)", tc.input, got, err, tc.wantSec)
			}
		})
	}
}

func TestGtfsImport_AtmUrbanTorredembarraAndTorderaIsolation(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "atm_urban.zip")
	outDB := filepath.Join(tmpDir, "atm_urban.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"TOR_1,HIFE,https://www.hife.es/,Europe/Madrid\n" +
			"TRD_,Autocares Barrera SL,https://www.autocarsbarrera.cat/,Europe/Madrid\n" +
			// The two towns have had each other's ids: the company decides.
			"TOR_B,Autocares Barrera SL,https://www.autocarsbarrera.cat/,Europe/Madrid\n" +
			"TTS_1,HIFE,https://www.hife.es/,Europe/Madrid\n" +
			"HIF_1,HIFE Legacy,https://www.hife.es/,Europe/Madrid\n" +
			"AMB_44,AMB,https://www.amb.cat/,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"TOR_fzvo,TOR_1,L1,Pl. del Mar - Rotonda N-340 (C. Comercial),3,98dfbf,000000\n" +
			"TOR_zrwf,TOR_1,L2,Pl. del Mar - Rotonda N-340 (C. Comercial) per Poligon Centre Onada,3,7393f3,ffffff\n" +
			"TRD_1,TRD_,U1,Urbanitzacions 1,3,0066cc,ffffff\n" +
			"TRD_5,TRD_,Citybus,,3,0066cc,ffffff\n" +
			"TOR_B9,TOR_B,L9,Ruta 9,3,0066cc,ffffff\n" +
			"TTS_2,TTS_1,L2,Línia 2,3,cc0000,ffffff\n" +
			"TRD_fzvo,HIF_1,L1,Stale legacy Torredembarra ID,3,98dfbf,000000\n" +
			"AMB_B25,AMB_44,B25,Badalona - Barcelona,3,ff0000,ffffff\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"TOR_fzvo,S1,T_TOR1,Rotonda N-340,0,\n" +
			"TOR_zrwf,S1,T_TOR2,Centre Onada,0,\n" +
			"TRD_1,S1,T_TRD1,Urbanitzacions 1,0,\n" +
			"TRD_5,S1,T_TRD5,Citybus,0,\n" +
			"TOR_B9,S1,T_TORB9,Ruta 9,0,\n" +
			"TTS_2,S1,T_TTS2,Línia 2,0,\n" +
			"TRD_fzvo,S1,T_STALE,Stale,0,\n" +
			"AMB_B25,S1,T_AMB,Barcelona,0,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"TOR_1070,Pl. del Mar,41.1603,1.4312,0,\n" +
			"TOR_1071,Rotonda N-340,41.1471,1.4004,0,\n" +
			"TRD_S1,Tordera Centre,41.7010,2.7180,0,\n" +
			"TTS_S1,Tortosa Centre,40.8125,0.5216,0,\n" +
			"AMB_S1,Barcelona,41.3870,2.1700,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_TOR1,08:00:00,08:00:00,TOR_1070,1\n" +
			"T_TOR1,08:15:00,08:15:00,TOR_1071,2\n" +
			"T_TOR2,08:30:00,08:30:00,TOR_1070,1\n" +
			"T_TOR2,08:45:00,08:45:00,TOR_1071,2\n" +
			"T_TRD1,09:00:00,09:00:00,TRD_S1,1\n" +
			"T_TRD5,09:15:00,09:15:00,TRD_S1,1\n" +
			"T_TORB9,09:20:00,09:20:00,TRD_S1,1\n" +
			"T_TTS2,09:30:00,09:30:00,TTS_S1,1\n" +
			"T_STALE,10:00:00,10:00:00,TOR_1070,1\n" +
			"T_AMB,10:15:00,10:15:00,AMB_S1,1\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,0,0,20260101,20261231\n",
	}
	writeTestZip(t, zipPath, feed)

	if err := importGTFSContext(context.Background(), atmUrbanAgencyID, zipPath, outDB, nil, "", atmUrbanFilter); err != nil {
		t.Fatalf("importGTFSContext(atm_urban): %v", err)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT route_id, short_name, long_name FROM routes ORDER BY route_id`)
	if err != nil {
		t.Fatalf("query routes: %v", err)
	}
	defer rows.Close()

	got := map[string][2]string{}
	for rows.Next() {
		var rid, sn, ln string
		if err := rows.Scan(&rid, &sn, &ln); err != nil {
			t.Fatalf("scan route: %v", err)
		}
		got[rid] = [2]string{sn, ln}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}

	want := map[string][2]string{
		"TOR_fzvo": {"TDB-L1", "Torredembarra · Pl. del Mar - Rotonda N-340 (C. Comercial)"},
		"TOR_zrwf": {"TDB-L2", "Torredembarra · Pl. del Mar - Rotonda N-340 (C. Comercial) per Poligon Centre Onada"},
		"TRD_1":    {"TRD-U1", "Tordera · Urbanitzacions 1"},
		"TRD_5":    {"TRD-Citybus", "Tordera · Citybus"},
		"TOR_B9":   {"TRD-L9", "Tordera · Ruta 9"},
		"TTS_2":    {"TOR-L2", "Tortosa · Línia 2"},
	}
	if len(got) != len(want) {
		t.Fatalf("imported %d routes (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for rid, w := range want {
		if g, ok := got[rid]; !ok || g != w {
			t.Errorf("route %q = %v (ok=%v), want %v", rid, g, ok, w)
		}
	}

	var savedFilter string
	if err := db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'route_filter'`).Scan(&savedFilter); err != nil {
		t.Fatalf("query gtfs_meta route_filter: %v", err)
	}
	if savedFilter != atmUrbanFilter {
		t.Errorf("gtfs_meta route_filter = %q, want %q", savedFilter, atmUrbanFilter)
	}
}

func TestParseGTFSTimeZeroAllocs(t *testing.T) {
	inputs := []string{"00:00:00", " 08:15:30 ", "25:59:59", "100:00:00"}
	for _, in := range inputs {
		allocs := testing.AllocsPerRun(100, func() {
			if _, err := parseGTFSTime(in); err != nil {
				t.Fatalf("parseGTFSTime(%q): %v", in, err)
			}
		})
		if allocs != 0 {
			t.Errorf("parseGTFSTime(%q) allocated %.1f times/call, want 0", in, allocs)
		}
	}
}

func TestGtfsImport_SQLitePragmas(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "pragmas.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(gtfsImportPragmas + gtfsSchema); err != nil {
		t.Fatalf("exec pragmas+schema: %v", err)
	}
	var cacheSize, tempStore int
	if err := db.QueryRow("PRAGMA cache_size").Scan(&cacheSize); err != nil {
		t.Fatalf("PRAGMA cache_size: %v", err)
	}
	if err := db.QueryRow("PRAGMA temp_store").Scan(&tempStore); err != nil {
		t.Fatalf("PRAGMA temp_store: %v", err)
	}
	if cacheSize >= 0 {
		t.Errorf("PRAGMA cache_size = %d, want negative KiB limit", cacheSize)
	}
	// SQLite temp_store=FILE is 1.
	if tempStore != 1 {
		t.Errorf("PRAGMA temp_store = %d, want 1 (FILE)", tempStore)
	}
}

func TestEachCSVReuseRecordAndMalformedRows(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "eachcsv.zip")

	// Include BOM, quoted commas, and rows with varying column counts so we
	// verify ReuseRecord=true never leaks fields from a longer row into a
	// subsequent shorter row.
	csvContent := "\xef\xbb\xbfid,name,extra\n" +
		"1,\"Alpha, One\",a\n" +
		"2,Beta\n" +
		"3,\"Gamma, Three\",c,ignored_extra\n" +
		"4,Delta\n" +
		"5,Epsilon,e\n"
	writeTestZip(t, zipPath, map[string]string{"sample.txt": csvContent})

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()

	zf := findZipFile(&zr.Reader, "sample.txt")
	if zf == nil {
		t.Fatal("sample.txt not found")
	}

	type parsedRow struct {
		id, name, extra string
	}
	var got []parsedRow
	if err := eachCSV(context.Background(), zf, newGTFSReadBudget(defaultGTFSZipLimits), func(r *csvRow) error {
		got = append(got, parsedRow{
			id:    r.get("id"),
			name:  r.get("name"),
			extra: r.get("extra"),
		})
		return nil
	}); err != nil {
		t.Fatalf("eachCSV: %v", err)
	}

	want := []parsedRow{
		{id: "1", name: "Alpha, One", extra: "a"},
		{id: "2", name: "Beta", extra: ""},
		{id: "3", name: "Gamma, Three", extra: "c"},
		{id: "4", name: "Delta", extra: ""},
		{id: "5", name: "Epsilon", extra: "e"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows (%+v), want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("row[%d] = %+v, want %+v", i, got[i], w)
		}
	}
}

func BenchmarkParseGTFSTime(b *testing.B) {
	inputs := []string{"00:00:00", " 08:15:30 ", "25:59:59", "14:05:00"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		sec, err := parseGTFSTime(inputs[i&3])
		if err != nil {
			b.Fatal(err)
		}
		sink += sec
	}
	if sink < 0 {
		b.Fatal("unexpected negative sink")
	}
}

func BenchmarkEachCSV(b *testing.B) {
	tmpDir := b.TempDir()
	zipPath := filepath.Join(tmpDir, "bench_csv.zip")
	var sb strings.Builder
	sb.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&sb, "T%04d,08:%02d:%02d,08:%02d:%02d,ST%03d,%d\n", i/20, (i/60)%60, i%60, (i/60)%60, i%60, i%200, (i%20)+1)
	}
	writeTestZip(b, zipPath, map[string]string{"stop_times.txt": sb.String()})

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		b.Fatalf("open zip: %v", err)
	}
	defer zr.Close()
	zf := findZipFile(&zr.Reader, "stop_times.txt")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var rows int
		if err := eachCSV(context.Background(), zf, newGTFSReadBudget(defaultGTFSZipLimits), func(r *csvRow) error {
			if r.get("trip_id") != "" && r.get("stop_id") != "" {
				rows++
			}
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		if rows != 5000 {
			b.Fatalf("rows = %d, want 5000", rows)
		}
	}
}

func buildBenchGTFSZip(tb testing.TB, zipPath string, routes, tripsPerRoute, stopsPerTrip int) {
	tb.Helper()
	var agencies, routesBuf, stopsBuf, tripsBuf, stBuf, calBuf, calDatesBuf, freqBuf, shapesBuf strings.Builder
	agencies.WriteString("agency_id,agency_name,agency_url,agency_timezone\n")
	agencies.WriteString("A_IN,Inside Agency,http://example.com,Europe/Madrid\n")
	agencies.WriteString("A_OUT,Outside Agency,http://example.com,Europe/Madrid\n")

	routesBuf.WriteString("route_id,agency_id,route_short_name,route_long_name,route_type\n")
	stopsBuf.WriteString("stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n")
	tripsBuf.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n")
	stBuf.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	calBuf.WriteString("service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n")
	calDatesBuf.WriteString("service_id,date,exception_type\n")
	freqBuf.WriteString("trip_id,start_time,end_time,headway_secs,exact_times\n")
	shapesBuf.WriteString("shape_id,shape_pt_sequence,shape_pt_lat,shape_pt_lon\n")

	for s := 0; s < stopsPerTrip*2; s++ {
		lat, lon := 41.52+float64(s)*0.001, 2.42+float64(s)*0.001
		if s >= stopsPerTrip {
			lat, lon = 40.10+float64(s)*0.001, 1.10+float64(s)*0.001
		}
		fmt.Fprintf(&stopsBuf, "P_%03d,Parent %d,%.4f,%.4f,1,\n", s, s, lat, lon)
		fmt.Fprintf(&stopsBuf, "ST_%03d,Stop %d,%.4f,%.4f,0,P_%03d\n", s, s, lat, lon, s)
	}
	for r := 0; r < routes; r++ {
		ag := "A_IN"
		stopOffset := 0
		if r%2 == 1 {
			ag = "A_OUT"
			stopOffset = stopsPerTrip
		}
		fmt.Fprintf(&routesBuf, "R_%03d,%s,L%d,Line %d,3\n", r, ag, r, r)
		fmt.Fprintf(&calBuf, "SVC_%03d,1,1,1,1,1,0,0,20260101,20261231\n", r)
		fmt.Fprintf(&calDatesBuf, "SVC_%03d,20260501,2\n", r)
		for pt := 1; pt <= 10; pt++ {
			fmt.Fprintf(&shapesBuf, "SH_%03d,%d,%.4f,%.4f\n", r, pt, 41.52+float64(pt)*0.001, 2.42+float64(pt)*0.001)
		}
		for t := 0; t < tripsPerRoute; t++ {
			tid := fmt.Sprintf("T_%03d_%03d", r, t)
			fmt.Fprintf(&tripsBuf, "R_%03d,SVC_%03d,%s,Dest %d,%d,SH_%03d\n", r, r, tid, r, t%2, r)
			if t == 0 {
				fmt.Fprintf(&freqBuf, "%s,06:00:00,22:00:00,900,0\n", tid)
			}
			base := 6*3600 + t*600
			for seq := 0; seq < stopsPerTrip; seq++ {
				sec := base + seq*180
				ts := fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
				fmt.Fprintf(&stBuf, "%s,%s,%s,ST_%03d,%d\n", tid, ts, ts, stopOffset+seq, seq+1)
			}
		}
	}

	writeTestZip(tb, zipPath, map[string]string{
		"agency.txt":         agencies.String(),
		"routes.txt":         routesBuf.String(),
		"stops.txt":          stopsBuf.String(),
		"trips.txt":          tripsBuf.String(),
		"stop_times.txt":     stBuf.String(),
		"calendar.txt":       calBuf.String(),
		"calendar_dates.txt": calDatesBuf.String(),
		"frequencies.txt":    freqBuf.String(),
		"shapes.txt":         shapesBuf.String(),
	})
}

func BenchmarkImportGTFSFiltered(b *testing.B) {
	tmpDir := b.TempDir()
	zipPath := filepath.Join(tmpDir, "bench_gtfs.zip")
	buildBenchGTFSZip(b, zipPath, 20, 25, 15)
	bbox, err := parseBBox("41.50,41.60,2.40,2.50")
	if err != nil {
		b.Fatalf("parseBBox: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		outDB := filepath.Join(tmpDir, fmt.Sprintf("out_%d.db", i))
		if err := importGTFSContextWithMeta(context.Background(), "bench_agency", zipPath, outDB, bbox, "41.50,41.60,2.40,2.50", "agency:A_IN", defaultGTFSZipLimits, gtfsHTTPValidators{}); err != nil {
			b.Fatal(err)
		}
		_ = os.Remove(outDB)
	}
}

func TestGtfsImport_AtmUrbanPyreneesRoutesAndExclusions(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	zipPath := filepath.Join(tmpDir, "atm_urban_pyrenees.zip")
	outDB := filepath.Join(tmpDir, "atm_urban_pyrenees.db")

	feed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"ALS_720,ALSINA GRAELLS,https://www.alsa.es/,Europe/Madrid\n" +
			"BLB_1,ALSA - Nex Continental,https://www.alsa.es/,Europe/Madrid\n" +
			"LIO_31,.liO 31,https://www.lio-occitanie.fr/,Europe/Paris\n" +
			"LIO_66,.liO 66,https://www.lio-occitanie.fr/,Europe/Paris\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"ALS_3229,ALS_720,L1-L4,Urb. Balaguer Ruta Principal Linea 1 Y 4,3,,\n" +
			"ALS_3703,ALS_720,L2-L3,Urb. Balaguer Escolar Linea 2 Y 3,3,,\n" +
			"BLB_1,BLB_1,Bos-Bau,Bossòst - Les - Bausen,3,,\n" +
			"BLB_2,BLB_1,Bau-Bos,Basuen - Les - Bossòst,3,,\n" +
			"ALS_9403,ALS_720,Arro,Arro-Arros-Vila-Vielha,3,,\n" +
			"ALS_9404,ALS_720,Canejan,Canejan-Les-Bossost,3,,\n" +
			"ALS_9405,ALS_720,Arros,Arros-Vila-Vielha,3,,\n" +
			"ALS_2241,ALS_720,Bcn-Andor,Barcelona-Andorra Internaciona,3,,\n" +
			"ALS_2251,ALS_720,And-Bcn I,Andorra-Barcelona Intern.,3,,\n" +
			"ALS_2267,ALS_720,Bcn-Ball-A,Barcelona-Balltarga-Andorra,3,,\n" +
			"ALS_2209,ALS_720,Llei-Andor,Lleida-Andorra Int,3,,\n" +
			"ALS_2219,ALS_720,And-Lleida,Andorra-Lleida Int.,3,,\n" +
			"LIO_395,LIO_31,395,LES (VAL D'ARAN) - BARBAZAN - SAINT-GAUDENS,3,,\n" +
			"LIO_566,LIO_66,566,BOURG MADAME - MONT LOUIS,3,,\n" +
			"LIO_569,LIO_66,569,FORMIGUERES - ERR,3,,\n" +
			"ALS_2244,ALS_720,Bcn-Viellh,Barcelona-Vielha,3,,\n" +
			"ALS_2225,ALS_720,Seu-Puig,Circular La Seu - Puigcerdà,3,,\n" +
			"ALS_2235,ALS_720,Puig-Seu,Circular Puigcerdà - La Seu,3,,\n" +
			"ALS_9999,ALS_720,9999,Unlisted ALSA Route,3,,\n" +
			"LIO_999,LIO_66,999,Unlisted liO Route,3,,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"ALS_3229,S1,T_3229,Balaguer,0,\n" +
			"ALS_3703,S1,T_3703,Balaguer,0,\n" +
			"BLB_1,S1,T_BLB1,Bausen,0,\n" +
			"BLB_2,S1,T_BLB2,Bossòst,0,\n" +
			"ALS_9403,S1,T_9403,Vielha,0,\n" +
			"ALS_9404,S1,T_9404,Bossòst,0,\n" +
			"ALS_9405,S1,T_9405,Vielha,0,\n" +
			"ALS_2241,S1,T_2241,Andorra,0,\n" +
			"ALS_2251,S1,T_2251,Barcelona,0,\n" +
			"ALS_2267,S1,T_2267,Andorra,0,\n" +
			"ALS_2209,S1,T_2209,Andorra,0,\n" +
			"ALS_2219,S1,T_2219,Lleida,0,\n" +
			"LIO_395,S1,T_395,Saint-Gaudens,0,\n" +
			"LIO_566,S1,T_566,Mont-Louis,0,\n" +
			"LIO_569,S1,T_569,Err,0,\n" +
			"ALS_2244,S1,T_2244,Vielha,0,\n" +
			"ALS_2225,S1,T_2225,Puigcerdà,0,\n" +
			"ALS_2235,S1,T_2235,La Seu,0,\n" +
			"ALS_9999,S1,T_9999,Other,0,\n" +
			"LIO_999,S1,T_L999,Other,0,\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"S_BAL,Balaguer,41.7912,0.8056,0,\n" +
			"S_ARAN,Vielha,42.7029,0.7956,0,\n" +
			"S_SEU,la Seu d'Urgell,42.3588,1.4614,0,\n" +
			"S_PUIG,Puigcerdà,42.4317,1.9281,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_3229,08:00:00,08:00:00,S_BAL,1\n" +
			"T_3703,08:10:00,08:10:00,S_BAL,1\n" +
			"T_BLB1,08:20:00,08:20:00,S_ARAN,1\n" +
			"T_BLB2,08:30:00,08:30:00,S_ARAN,1\n" +
			"T_9403,08:40:00,08:40:00,S_ARAN,1\n" +
			"T_9404,08:50:00,08:50:00,S_ARAN,1\n" +
			"T_9405,09:00:00,09:00:00,S_ARAN,1\n" +
			"T_2241,09:10:00,09:10:00,S_SEU,1\n" +
			"T_2251,09:20:00,09:20:00,S_SEU,1\n" +
			"T_2267,09:30:00,09:30:00,S_SEU,1\n" +
			"T_2209,09:40:00,09:40:00,S_SEU,1\n" +
			"T_2219,09:50:00,09:50:00,S_SEU,1\n" +
			"T_395,10:00:00,10:00:00,S_ARAN,1\n" +
			"T_566,10:10:00,10:10:00,S_PUIG,1\n" +
			"T_569,10:20:00,10:20:00,S_PUIG,1\n" +
			"T_2244,10:30:00,10:30:00,S_ARAN,1\n" +
			"T_2225,10:40:00,10:40:00,S_PUIG,1\n" +
			"T_2235,10:50:00,10:50:00,S_SEU,1\n" +
			"T_9999,11:00:00,11:00:00,S_BAL,1\n" +
			"T_L999,11:10:00,11:10:00,S_PUIG,1\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,0,0,20260101,20261231\n",
	}
	writeTestZip(t, zipPath, feed)

	if err := importGTFSContext(context.Background(), atmUrbanAgencyID, zipPath, outDB, nil, "", atmUrbanFilter); err != nil {
		t.Fatalf("importGTFSContext(atm_urban pyrenees): %v", err)
	}

	db, err := sql.Open("sqlite", outDB)
	if err != nil {
		t.Fatalf("open out db: %v", err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT route_id, short_name, long_name FROM routes ORDER BY route_id`)
	if err != nil {
		t.Fatalf("query routes: %v", err)
	}
	defer rows.Close()

	got := map[string][2]string{}
	for rows.Next() {
		var rid, sn, ln string
		if err := rows.Scan(&rid, &sn, &ln); err != nil {
			t.Fatalf("scan route: %v", err)
		}
		got[rid] = [2]string{sn, ln}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}

	want := map[string][2]string{
		"ALS_3229": {"BAL-L1-L4", "Urb. Balaguer Ruta Principal Linea 1 Y 4"},
		"ALS_3703": {"BAL-L2-L3", "Urb. Balaguer Escolar Linea 2 Y 3"},
		"BLB_1":    {"ARAN-Bos-Bau", "Val d'Aran · Bossòst - Les - Bausen"},
		"BLB_2":    {"ARAN-Bau-Bos", "Val d'Aran · Bausen - Les - Bossòst"},
		"ALS_9403": {"ARAN-Arro", "Val d'Aran · Arro-Arros-Vila-Vielha"},
		"ALS_9404": {"ARAN-Canejan", "Val d'Aran · Canejan-Les-Bossost"},
		"ALS_9405": {"ARAN-Arros", "Val d'Aran · Arros-Vila-Vielha"},
		"ALS_2241": {"AND-Bcn-Andor", "Barcelona-Andorra Internacional"},
		"ALS_2251": {"AND-And-Bcn I", "Andorra-Barcelona Intern."},
		"ALS_2267": {"AND-Bcn-Ball-A", "Barcelona-Balltarga-Andorra"},
		"ALS_2209": {"AND-Llei-Andor", "Lleida-Andorra Int"},
		"ALS_2219": {"AND-And-Lleida", "Andorra-Lleida Int."},
		"LIO_395":  {"LIO-395", "LES (VAL D'ARAN) - BARBAZAN - SAINT-GAUDENS"},
		"LIO_566":  {"LIO-566", "BOURG MADAME - MONT LOUIS"},
		"LIO_569":  {"LIO-569", "FORMIGUERES - ERR"},
	}
	if len(got) != len(want) {
		t.Fatalf("imported %d routes (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for rid, w := range want {
		if g, ok := got[rid]; !ok || g != w {
			t.Errorf("route %q = %v (ok=%v), want %v", rid, g, ok, w)
		}
	}
	for _, excluded := range []string{"ALS_2244", "ALS_2225", "ALS_2235", "ALS_9999", "LIO_999"} {
		if _, ok := got[excluded]; ok {
			t.Errorf("excluded route %q was unexpectedly imported", excluded)
		}
	}
}

// Renfe's stop_times.txt covers all of Spain and outgrew the first limit
// (273 MB on 2026-12-21), which stopped the Rodalies timetable from refreshing.
func TestGTFSLimitsFitTheRodaliesTimetable(t *testing.T) {
	entry := func(name string, size, compressed uint64) *zip.File {
		return &zip.File{FileHeader: zip.FileHeader{Name: name, UncompressedSize64: size, CompressedSize64: compressed}}
	}
	if err := validateGTFSZipEntries(defaultGTFSZipLimits, entry("stop_times.txt", 273296561, 13652669), entry("trips.txt", 19744156, 809124)); err != nil {
		t.Fatal(err)
	}
	if err := validateGTFSZipEntries(defaultGTFSZipLimits, entry("stop_times.txt", 600<<20, 30<<20)); err == nil {
		t.Fatal("an oversized file must still be refused")
	}
}
