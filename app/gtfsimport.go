package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "arribo/internal/sqlitec"
)

// runGtfsImport handles CLI dispatch for:
// arribo gtfs-import <agency_id> <gtfs.zip> <out.db> [--bbox minLat,maxLat,minLon,maxLon]
// Exit codes: 0 ok, 1 usage error, 2 import error.
func runGtfsImport(args []string) int {
	usage := func() {
		fmt.Fprintln(os.Stderr, "Usage: arribo gtfs-import <agency_id> <gtfs.zip> <out.db> [--bbox minLat,maxLat,minLon,maxLon]")
	}
	var bboxStr string
	var pos []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--bbox" {
			if i+1 >= len(args) {
				usage()
				return 1
			}
			i++
			bboxStr = args[i]
		} else if strings.HasPrefix(args[i], "--bbox=") {
			bboxStr = strings.TrimPrefix(args[i], "--bbox=")
		} else if strings.HasPrefix(args[i], "-") {
			usage()
			return 1
		} else {
			pos = append(pos, args[i])
		}
	}
	if len(pos) != 3 || pos[0] == "" || pos[1] == "" || pos[2] == "" {
		usage()
		return 1
	}
	var bbox *bboxFilter
	if bboxStr != "" {
		var err error
		if bbox, err = parseBBox(bboxStr); err != nil {
			fmt.Fprintf(os.Stderr, "invalid --bbox: %v\n", err)
			usage()
			return 1
		}
	}
	if err := importGTFS(pos[0], pos[1], pos[2], bbox, bboxStr); err != nil {
		fmt.Fprintf(os.Stderr, "gtfs-import error: %v\n", err)
		return 2
	}
	return 0
}

type bboxFilter struct {
	minLat, maxLat, minLon, maxLon float64
}

func parseBBox(s string) (*bboxFilter, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return nil, fmt.Errorf("expected minLat,maxLat,minLon,maxLon")
	}
	p := make([]float64, 4)
	for i, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid coordinate numbers")
		}
		p[i] = v
	}
	if p[0] > p[1] || p[2] > p[3] {
		return nil, fmt.Errorf("min coordinates must be <= max coordinates")
	}
	return &bboxFilter{minLat: p[0], maxLat: p[1], minLon: p[2], maxLon: p[3]}, nil
}

func (b *bboxFilter) contains(lat, lon float64) bool {
	return lat >= b.minLat && lat <= b.maxLat && lon >= b.minLon && lon <= b.maxLon
}

func parseFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func parseInt(s string) (int, bool) {
	v, err := strconv.Atoi(s)
	return v, err == nil
}

type csvRow struct {
	rec    []string
	header map[string]int
}

func (r *csvRow) get(col string) string {
	idx, ok := r.header[col]
	if !ok || idx >= len(r.rec) {
		return ""
	}
	return strings.TrimSpace(r.rec[idx])
}

const (
	gtfsMaxEntryBytes       = 512 << 20 // 512 MiB max uncompressed size per GTFS ZIP entry
	gtfsMaxTotalBytes       = 768 << 20 // 768 MiB max aggregate uncompressed size across GTFS ZIP entries
	gtfsMaxCompressionRatio = 100       // max uncompressed/compressed ratio for entries above gtfsRatioMinBytes
	gtfsRatioMinBytes       = 1 << 20   // 1 MiB minimum uncompressed bytes before enforcing compression ratio
)

type gtfsZipLimits struct {
	maxEntryBytes int64
	maxTotalBytes int64
	maxRatio      uint64
	ratioMinBytes uint64
}

var defaultGTFSZipLimits = gtfsZipLimits{
	maxEntryBytes: gtfsMaxEntryBytes,
	maxTotalBytes: gtfsMaxTotalBytes,
	maxRatio:      gtfsMaxCompressionRatio,
	ratioMinBytes: gtfsRatioMinBytes,
}

// gtfsReadBudget tracks actual decompressed bytes across an import.
// Unique archive entries are tracked by their maximum bytes read so multi-pass
// imports (--bbox / routeFilter) do not double-count legitimate re-reads.
type gtfsReadBudget struct {
	limits       gtfsZipLimits
	entryMaxRead map[*zip.File]int64
	totalRead    int64
}

func newGTFSReadBudget(limits gtfsZipLimits) *gtfsReadBudget {
	return &gtfsReadBudget{
		limits:       limits,
		entryMaxRead: make(map[*zip.File]int64),
	}
}

type boundedZipReader struct {
	zf        *zip.File
	budget    *gtfsReadBudget
	lr        io.Reader
	prevMax   int64
	entryRead int64
}

func (b *gtfsReadBudget) wrap(zf *zip.File, rc io.Reader) io.Reader {
	prevMax := b.entryMaxRead[zf]
	readLimit := b.limits.maxEntryBytes
	remTotal := b.limits.maxTotalBytes - b.totalRead
	if remTotal < 0 {
		remTotal = 0
	}
	if prevMax <= math.MaxInt64-remTotal {
		if totalCap := prevMax + remTotal; totalCap < readLimit {
			readLimit = totalCap
		}
	}
	if b.limits.maxRatio > 0 {
		ratioCap := b.limits.ratioMinBytes
		if c := zf.CompressedSize64; c > 0 {
			if c > math.MaxUint64/b.limits.maxRatio {
				ratioCap = math.MaxUint64
			} else if prod := c * b.limits.maxRatio; prod > ratioCap {
				ratioCap = prod
			}
		}
		if ratioCap < uint64(readLimit) {
			readLimit = int64(ratioCap)
		}
	}
	return &boundedZipReader{
		zf:      zf,
		budget:  b,
		lr:      io.LimitReader(rc, readLimit+1),
		prevMax: prevMax,
	}
}

func (r *boundedZipReader) checkLimits() error {
	if r.entryRead > r.budget.limits.maxEntryBytes {
		return fmt.Errorf("uncompressed size exceeds limit of %d bytes", r.budget.limits.maxEntryBytes)
	}
	if r.budget.totalRead > r.budget.limits.maxTotalBytes {
		return fmt.Errorf("total uncompressed archive size exceeds limit of %d bytes", r.budget.limits.maxTotalBytes)
	}
	if exceedsCompressionRatio(uint64(r.entryRead), r.zf.CompressedSize64, r.budget.limits.maxRatio, r.budget.limits.ratioMinBytes) {
		return fmt.Errorf("compression ratio exceeds limit of %dx (read=%d, compressed=%d)", r.budget.limits.maxRatio, r.entryRead, r.zf.CompressedSize64)
	}
	return nil
}

func (r *boundedZipReader) Read(p []byte) (int, error) {
	n, err := r.lr.Read(p)
	if n > 0 {
		r.entryRead += int64(n)
		if r.entryRead > r.prevMax {
			delta := r.entryRead - r.prevMax
			r.budget.totalRead += delta
			r.prevMax = r.entryRead
			r.budget.entryMaxRead[r.zf] = r.prevMax
		}
		if limitErr := r.checkLimits(); limitErr != nil {
			return 0, limitErr
		}
	}
	return n, err
}

func eachCSV(ctx context.Context, zf *zip.File, budget *gtfsReadBudget, fn func(*csvRow) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if zf == nil {
		return nil
	}
	if budget == nil {
		budget = newGTFSReadBudget(defaultGTFSZipLimits)
	}
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	cr := csv.NewReader(budget.wrap(zf, rc))
	cr.FieldsPerRecord, cr.LazyQuotes = -1, true
	headers, err := cr.Read()
	if err == io.EOF {
		return nil // empty file
	}
	if err != nil {
		return fmt.Errorf("%s: header: %w", zf.Name, err)
	}
	hmap := make(map[string]int, len(headers))
	for i, h := range headers {
		h = strings.TrimSpace(h)
		if i == 0 {
			h = strings.TrimPrefix(h, "\ufeff") // strip UTF-8 BOM
		}
		hmap[h] = i
	}
	cr.ReuseRecord = true
	row := &csvRow{header: hmap}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		// A malformed CSV row is skipped (the callback is told with a nil
		// record, so it counts it); any other read error, such as a corrupt
		// zip stream, fails the import instead of silently truncating it.
		var perr *csv.ParseError
		if errors.As(err, &perr) {
			row.rec = nil
		} else if err != nil {
			return fmt.Errorf("%s: %w", zf.Name, err)
		} else {
			row.rec = rec
		}
		if err := fn(row); err != nil {
			return err
		}
	}
	return nil
}

func findZipFile(zr *zip.Reader, name string) *zip.File {
	target := strings.ToLower(name)
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "__MACOSX") || strings.HasPrefix(filepath.Base(f.Name), "._") {
			continue
		}
		if strings.ToLower(filepath.Base(f.Name)) == target {
			return f
		}
	}
	return nil
}

type idSet map[string]struct{}

func (s idSet) has(id string) bool {
	if s == nil {
		return true
	}
	_, ok := s[id]
	return ok
}

const (
	gtfsImportPragmas = "PRAGMA journal_mode = OFF; PRAGMA synchronous = OFF; PRAGMA cache_size = -4096; PRAGMA temp_store = FILE; "
	gtfsSchema        = `
CREATE TABLE gtfs_meta (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE agencies (agency_id TEXT, gtfs_agency_id TEXT, name TEXT, url TEXT, timezone TEXT);
CREATE TABLE routes (agency_id TEXT, route_id TEXT, gtfs_agency_id TEXT, short_name TEXT, long_name TEXT, route_type INTEGER, color TEXT, text_color TEXT);
CREATE TABLE stops (agency_id TEXT, stop_id TEXT, name TEXT, lat REAL, lon REAL, location_type INTEGER, parent_station TEXT, platform_code TEXT, stop_code TEXT, wheelchair INTEGER);
CREATE TABLE trips (agency_id TEXT, trip_id TEXT, route_id TEXT, service_id TEXT, headsign TEXT, direction_id INTEGER, shape_id TEXT, max_stop_sequence INTEGER, stop_count INTEGER, wheelchair INTEGER);
CREATE TABLE stop_times (agency_id TEXT, trip_id TEXT, stop_sequence INTEGER, stop_id TEXT, arrival_sec INTEGER, departure_sec INTEGER);
CREATE TABLE calendar (agency_id TEXT, service_id TEXT, monday INTEGER, tuesday INTEGER, wednesday INTEGER, thursday INTEGER, friday INTEGER, saturday INTEGER, sunday INTEGER, start_date TEXT, end_date TEXT);
CREATE TABLE calendar_dates (agency_id TEXT, service_id TEXT, date TEXT, exception_type INTEGER);
CREATE TABLE frequencies (agency_id TEXT, trip_id TEXT, start_sec INTEGER, end_sec INTEGER, headway_secs INTEGER, exact_times INTEGER);
CREATE TABLE changes (from_stop_id TEXT, to_stop_id TEXT, sec INTEGER, stepfree INTEGER);
CREATE TABLE shapes (agency_id TEXT, shape_id TEXT, seq INTEGER, lat REAL, lon REAL);
`
	gtfsIndexes = `
CREATE INDEX idx_stop_times_stop ON stop_times(stop_id, departure_sec, trip_id, stop_sequence);
CREATE INDEX idx_stop_times_stop_arr ON stop_times(stop_id, arrival_sec, trip_id, stop_sequence);
CREATE INDEX idx_stop_times_trip ON stop_times(trip_id, stop_sequence);
CREATE INDEX idx_trips_route ON trips(route_id);
CREATE INDEX idx_trips_trip ON trips(trip_id, route_id, service_id);
CREATE INDEX idx_trips_service ON trips(service_id);
CREATE INDEX idx_calendar_dates_service ON calendar_dates(service_id, date);
CREATE INDEX idx_calendar_dates_date ON calendar_dates(date, exception_type, service_id);
CREATE INDEX idx_shapes_shape_seq ON shapes(shape_id, seq);
CREATE INDEX idx_stops_stop ON stops(stop_id);
CREATE INDEX idx_stops_parent ON stops(parent_station);
CREATE INDEX idx_routes_route ON routes(route_id);
`
)

type gtfsHTTPValidators struct {
	ETag         string
	LastModified string
}

func importGTFS(agencyID, zipPath, outPath string, bbox *bboxFilter, bboxStr string) error {
	return importGTFSContext(context.Background(), agencyID, zipPath, outPath, bbox, bboxStr, "")
}

func importGTFSContext(ctx context.Context, agencyID, zipPath, outPath string, bbox *bboxFilter, bboxStr, routeFilter string) error {
	return importGTFSContextWithLimits(ctx, agencyID, zipPath, outPath, bbox, bboxStr, routeFilter, defaultGTFSZipLimits)
}

func importGTFSContextWithLimits(ctx context.Context, agencyID, zipPath, outPath string, bbox *bboxFilter, bboxStr, routeFilter string, limits gtfsZipLimits) error {
	return importGTFSContextWithMeta(ctx, agencyID, zipPath, outPath, bbox, bboxStr, routeFilter, limits, gtfsHTTPValidators{})
}

func importGTFSContextWithMeta(ctx context.Context, agencyID, zipPath, outPath string, bbox *bboxFilter, bboxStr, routeFilter string, limits gtfsZipLimits, validators gtfsHTTPValidators) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	startTime := time.Now()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	file := func(name string) *zip.File { return findZipFile(&zr.Reader, name) }
	stopsFile, routesFile, tripsFile, stopTimesFile := file("stops.txt"), file("routes.txt"), file("trips.txt"), file("stop_times.txt")
	calFile, calDatesFile, agencyFile := file("calendar.txt"), file("calendar_dates.txt"), file("agency.txt")
	freqFile, shapesFile, feedInfoFile := file("frequencies.txt"), file("shapes.txt"), file("feed_info.txt")
	transfersFile, pathwaysFile := file("transfers.txt"), file("pathways.txt")

	if stopsFile == nil || routesFile == nil || tripsFile == nil || stopTimesFile == nil {
		return fmt.Errorf("missing required GTFS file (stops, routes, trips, or stop_times)")
	}
	if calFile == nil && calDatesFile == nil {
		return fmt.Errorf("missing calendar: requires calendar.txt or calendar_dates.txt")
	}
	if err := validateGTFSZipEntries(limits, stopsFile, routesFile, tripsFile, stopTimesFile, calFile, calDatesFile, agencyFile, freqFile, shapesFile, feedInfoFile, transfersFile, pathwaysFile); err != nil {
		return fmt.Errorf("zip limits: %w", err)
	}
	budget := newGTFSReadBudget(limits)

	outDir := filepath.Dir(outPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(outDir, filepath.Base(outPath)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp db: %w", err)
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp db: %w", err)
	}
	var db *sql.DB
	success := false
	defer func() {
		if db != nil {
			_ = db.Close()
		}
		if !success {
			_ = os.Remove(tmpPath)
		}
	}()
	db, err = sql.Open("sqlite", tmpPath)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	// One connection, so the PRAGMAs below apply to the connection the import
	// transaction runs on.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, gtfsImportPragmas+gtfsSchema); err != nil {
		return fmt.Errorf("init db: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if !success {
			_ = tx.Rollback()
		}
	}()

	var stmts []*sql.Stmt
	defer func() {
		for _, s := range stmts {
			_ = s.Close()
		}
	}()
	prep := func(q string) *sql.Stmt {
		if err != nil {
			return nil
		}
		var s *sql.Stmt
		if s, err = tx.PrepareContext(ctx, q); err == nil {
			stmts = append(stmts, s)
		}
		return s
	}

	stmtAgency := prep("INSERT INTO agencies (agency_id, gtfs_agency_id, name, url, timezone) VALUES (?, ?, ?, ?, ?)")
	stmtRoute := prep("INSERT INTO routes (agency_id, route_id, gtfs_agency_id, short_name, long_name, route_type, color, text_color) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	stmtStop := prep("INSERT INTO stops (agency_id, stop_id, name, lat, lon, location_type, parent_station, platform_code, stop_code, wheelchair) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	stmtTrip := prep("INSERT INTO trips (agency_id, trip_id, route_id, service_id, headsign, direction_id, shape_id, wheelchair) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	stmtStopTime := prep("INSERT INTO stop_times (agency_id, trip_id, stop_sequence, stop_id, arrival_sec, departure_sec) VALUES (?, ?, ?, ?, ?, ?)")
	stmtCalendar := prep("INSERT INTO calendar (agency_id, service_id, monday, tuesday, wednesday, thursday, friday, saturday, sunday, start_date, end_date) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	stmtCalendarDate := prep("INSERT INTO calendar_dates (agency_id, service_id, date, exception_type) VALUES (?, ?, ?, ?)")
	stmtFreq := prep("INSERT INTO frequencies (agency_id, trip_id, start_sec, end_sec, headway_secs, exact_times) VALUES (?, ?, ?, ?, ?, ?)")
	stmtShape := prep("INSERT INTO shapes (agency_id, shape_id, seq, lat, lon) VALUES (?, ?, ?, ?, ?)")
	stmtMeta := prep("INSERT OR REPLACE INTO gtfs_meta (key, value) VALUES (?, ?)")
	if err != nil {
		return fmt.Errorf("prepare statements: %w", err)
	}

	kept, skipped := make(map[string]int), make(map[string]int)
	var keptTripIDs, keptRouteIDs, keptServiceIDs, keptShapeIDs, keptStopIDs, keptGtfsAgencyIDs idSet
	parentOf := make(map[string]string)
	filtered := bbox != nil || routeFilter != ""

	agencyNamesByID := make(map[string]string)
	if routeFilter != "" {
		if err := eachCSV(ctx, agencyFile, budget, func(r *csvRow) error {
			if name := strings.TrimSpace(r.get("agency_name")); name != "" {
				agencyNamesByID[r.get("agency_id")] = name
			}
			return nil
		}); err != nil {
			return err
		}
		keptRouteIDs, keptGtfsAgencyIDs = make(idSet), make(idSet)
		seenRouteCount, seenRouteAgencyIDs := 0, make(idSet)
		if err := eachCSV(ctx, routesFile, budget, func(r *csvRow) error {
			rid, gid := r.get("route_id"), r.get("agency_id")
			if rid != "" {
				seenRouteCount++
				if gid != "" {
					seenRouteAgencyIDs[gid] = struct{}{}
				}
			}
			if rid != "" && matchGtfsRouteFilter(routeFilter, gid, rid, agencyNamesByID[gid]) {
				keptRouteIDs[rid] = struct{}{}
				if gid != "" {
					keptGtfsAgencyIDs[gid] = struct{}{}
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if len(keptRouteIDs) == 0 {
			logUnmatchedGtfsRouteFilter(agencyID, routeFilter, seenRouteCount, seenRouteAgencyIDs, agencyNamesByID)
			return fmt.Errorf("%w for %s: routeFilter %q matched 0 routes", errEmptyImport, agencyID, routeFilter)
		}
		keptTripIDs, keptServiceIDs, keptShapeIDs = make(idSet), make(idSet), make(idSet)
		if err := eachCSV(ctx, tripsFile, budget, func(r *csvRow) error {
			tid, rid := r.get("trip_id"), r.get("route_id")
			if tid != "" && keptRouteIDs.has(rid) {
				keptTripIDs[tid] = struct{}{}
			}
			return nil
		}); err != nil {
			return err
		}
		if err := eachCSV(ctx, stopsFile, budget, func(r *csvRow) error {
			id := r.get("stop_id")
			if p := r.get("parent_station"); id != "" && p != "" {
				parentOf[id] = p
			}
			return nil
		}); err != nil {
			return err
		}
	}

	if bbox != nil {
		insideStops := make(map[string]bool)
		if err := eachCSV(ctx, stopsFile, budget, func(r *csvRow) error {
			id := r.get("stop_id")
			lat, ok1 := parseFloat(r.get("stop_lat"))
			lon, ok2 := parseFloat(r.get("stop_lon"))
			if id == "" || !ok1 || !ok2 {
				return nil
			}
			if p := r.get("parent_station"); p != "" {
				parentOf[id] = p
			}
			if bbox.contains(lat, lon) {
				insideStops[id] = true
			}
			return nil
		}); err != nil {
			return err
		}

		bboxTrips := make(idSet)
		if err := eachCSV(ctx, stopTimesFile, budget, func(r *csvRow) error {
			tid, sid := r.get("trip_id"), r.get("stop_id")
			if tid != "" && sid != "" && insideStops[sid] && (keptTripIDs == nil || keptTripIDs.has(tid)) {
				bboxTrips[tid] = struct{}{}
			}
			return nil
		}); err != nil {
			return err
		}
		keptTripIDs = bboxTrips
		keptRouteIDs, keptServiceIDs, keptShapeIDs, keptGtfsAgencyIDs = make(idSet), make(idSet), make(idSet), make(idSet)
	}

	if err := eachCSV(ctx, tripsFile, budget, func(r *csvRow) error {
		id, rid, sid := r.get("trip_id"), r.get("route_id"), r.get("service_id")
		if id == "" || rid == "" || sid == "" {
			skipped["trips"]++
			return nil
		}
		var dir any
		if s := r.get("direction_id"); s != "" {
			d, ok := parseInt(s)
			if !ok {
				skipped["trips"]++
				return nil
			}
			dir = d
		}
		if !keptTripIDs.has(id) {
			return nil
		}
		sh := r.get("shape_id")
		if filtered {
			keptRouteIDs[rid], keptServiceIDs[sid] = struct{}{}, struct{}{}
			if sh != "" {
				keptShapeIDs[sh] = struct{}{}
			}
		}
		kept["trips"]++
		_, err := stmtTrip.ExecContext(ctx, agencyID, id, rid, sid, r.get("trip_headsign"), dir, sh, wheelchairOf(r.get("wheelchair_accessible")))
		return err
	}); err != nil {
		return fmt.Errorf("trips: %w", err)
	}

	usedStopIDs := make(idSet)
	if err := eachCSV(ctx, stopTimesFile, budget, func(r *csvRow) error {
		tid, sid := r.get("trip_id"), r.get("stop_id")
		seq, ok := parseInt(r.get("stop_sequence"))
		if tid == "" || sid == "" || !ok {
			skipped["stop_times"]++
			return nil
		}
		arrStr, depStr := r.get("arrival_time"), r.get("departure_time")
		var arrSec, depSec any
		if arrStr == "" && depStr == "" {
			// timepoint-less stop
		} else {
			if arrStr == "" {
				arrStr = depStr
			}
			if depStr == "" {
				depStr = arrStr
			}
			a, err1 := parseGTFSTime(arrStr)
			d, err2 := parseGTFSTime(depStr)
			if err1 != nil || err2 != nil {
				skipped["stop_times"]++
				return nil
			}
			arrSec, depSec = a, d
		}
		if !keptTripIDs.has(tid) {
			return nil
		}
		if filtered {
			usedStopIDs[sid] = struct{}{}
		}
		kept["stop_times"]++
		_, err := stmtStopTime.ExecContext(ctx, agencyID, tid, seq, sid, arrSec, depSec)
		return err
	}); err != nil {
		return fmt.Errorf("stop_times: %w", err)
	}

	if filtered {
		keptStopIDs = make(idSet)
		for sid := range usedStopIDs {
			for curr := sid; curr != ""; curr = parentOf[curr] {
				if _, seen := keptStopIDs[curr]; seen {
					break
				}
				keptStopIDs[curr] = struct{}{}
			}
		}
	}
	usedStopIDs, parentOf = nil, nil
	places := stationPlaces{}

	if err := eachCSV(ctx, stopsFile, budget, func(r *csvRow) error {
		id := r.get("stop_id")
		lat, ok1 := parseFloat(r.get("stop_lat"))
		lon, ok2 := parseFloat(r.get("stop_lon"))
		if id == "" || !ok1 || !ok2 {
			skipped["stops"]++
			return nil
		}
		locType := 0
		if s := r.get("location_type"); s != "" {
			v, ok := parseInt(s)
			if !ok {
				skipped["stops"]++
				return nil
			}
			locType = v
		}
		if !keptStopIDs.has(id) {
			return nil
		}
		kept["stops"]++
		lat, lon = rightStopPlace(agencyID, id, lat, lon)
		if pathwaysFile != nil {
			places[id] = stationPlace{lat, lon, locType == 0}
		}
		_, err := stmtStop.ExecContext(ctx, agencyID, id, r.get("stop_name"), lat, lon, locType, r.get("parent_station"), r.get("platform_code"), r.get("stop_code"), wheelchairOf(r.get("wheelchair_boarding")))
		return err
	}); err != nil {
		return fmt.Errorf("stops: %w", err)
	}
	changes, err := readStopChanges(ctx, transfersFile, pathwaysFile, budget, places)
	if err == nil {
		kept["changes"], err = writeStopChanges(ctx, tx, changes, keptStopIDs)
	}
	if err != nil {
		return fmt.Errorf("changes: %w", err)
	}
	keptStopIDs = nil

	seenGencatShort := map[string]bool{}
	if err := eachCSV(ctx, routesFile, budget, func(r *csvRow) error {
		id := r.get("route_id")
		rt, ok := parseInt(r.get("route_type"))
		if id == "" || !ok {
			skipped["routes"]++
			return nil
		}
		if !keptRouteIDs.has(id) {
			return nil
		}
		gid := r.get("agency_id")
		if filtered && gid != "" {
			keptGtfsAgencyIDs[gid] = struct{}{}
		}
		kept["routes"]++
		shortName, longName := r.get("route_short_name"), r.get("route_long_name")
		if agencyID == gencatBusAgencyID {
			shortName = strings.TrimSpace(shortName)
			if shortName == "" || seenGencatShort[shortName] {
				shortName = id
			}
			seenGencatShort[shortName] = true
		} else if agencyID == atmUrbanAgencyID {
			shortName, longName = formatAtmUrbanRoute(gid, agencyNamesByID[gid], id, shortName, longName)
		}
		_, err := stmtRoute.ExecContext(ctx, agencyID, id, gid, shortName, longName, rt, r.get("route_color"), r.get("route_text_color"))
		return err
	}); err != nil {
		return fmt.Errorf("routes: %w", err)
	}
	seenGencatShort = nil

	if err := eachCSV(ctx, agencyFile, budget, func(r *csvRow) error {
		name := r.get("agency_name")
		if name == "" {
			skipped["agencies"]++
			return nil
		}
		gid := r.get("agency_id")
		if filtered && len(keptRouteIDs) > 0 && len(keptGtfsAgencyIDs) > 0 && !keptGtfsAgencyIDs.has(gid) {
			return nil
		}
		if filtered && len(keptRouteIDs) == 0 {
			return nil
		}
		kept["agencies"]++
		_, err := stmtAgency.ExecContext(ctx, agencyID, gid, name, r.get("agency_url"), r.get("agency_timezone"))
		return err
	}); err != nil {
		return fmt.Errorf("agency: %w", err)
	}
	keptRouteIDs, keptGtfsAgencyIDs = nil, nil

	if err := eachCSV(ctx, calFile, budget, func(r *csvRow) error {
		id, sd, ed := r.get("service_id"), r.get("start_date"), r.get("end_date")
		if id == "" || sd == "" || ed == "" {
			skipped["calendar"]++
			return nil
		}
		days := make([]any, 7)
		for i, day := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
			v, ok := parseInt(r.get(day))
			if !ok {
				skipped["calendar"]++
				return nil
			}
			days[i] = v
		}
		if !keptServiceIDs.has(id) {
			return nil
		}
		kept["calendar"]++
		_, err := stmtCalendar.ExecContext(ctx, append([]any{agencyID, id}, append(days, sd, ed)...)...)
		return err
	}); err != nil {
		return fmt.Errorf("calendar: %w", err)
	}

	if err := eachCSV(ctx, calDatesFile, budget, func(r *csvRow) error {
		id, d := r.get("service_id"), r.get("date")
		et, ok := parseInt(r.get("exception_type"))
		if id == "" || d == "" || !ok {
			skipped["calendar_dates"]++
			return nil
		}
		if !keptServiceIDs.has(id) {
			return nil
		}
		kept["calendar_dates"]++
		_, err := stmtCalendarDate.ExecContext(ctx, agencyID, id, d, et)
		return err
	}); err != nil {
		return fmt.Errorf("calendar_dates: %w", err)
	}
	keptServiceIDs = nil

	if err := eachCSV(ctx, freqFile, budget, func(r *csvRow) error {
		id, hwStr := r.get("trip_id"), r.get("headway_secs")
		hw, ok := parseInt(hwStr)
		startSec, err1 := parseGTFSTime(r.get("start_time"))
		endSec, err2 := parseGTFSTime(r.get("end_time"))
		if id == "" || !ok || err1 != nil || err2 != nil {
			skipped["frequencies"]++
			return nil
		}
		et := 0
		if s := r.get("exact_times"); s != "" {
			if v, ok := parseInt(s); ok {
				et = v
			} else {
				skipped["frequencies"]++
				return nil
			}
		}
		if !keptTripIDs.has(id) {
			return nil
		}
		kept["frequencies"]++
		_, err := stmtFreq.ExecContext(ctx, agencyID, id, startSec, endSec, hw, et)
		return err
	}); err != nil {
		return fmt.Errorf("frequencies: %w", err)
	}
	keptTripIDs = nil

	if err := eachCSV(ctx, shapesFile, budget, func(r *csvRow) error {
		id := r.get("shape_id")
		seq, ok1 := parseInt(r.get("shape_pt_sequence"))
		lat, ok2 := parseFloat(r.get("shape_pt_lat"))
		lon, ok3 := parseFloat(r.get("shape_pt_lon"))
		if id == "" || !ok1 || !ok2 || !ok3 {
			skipped["shapes"]++
			return nil
		}
		if !keptShapeIDs.has(id) {
			return nil
		}
		kept["shapes"]++
		_, err := stmtShape.ExecContext(ctx, agencyID, id, seq, lat, lon)
		return err
	}); err != nil {
		return fmt.Errorf("shapes: %w", err)
	}
	keptShapeIDs = nil

	var feedVersion, feedStartDate, feedEndDate string
	if err := eachCSV(ctx, feedInfoFile, budget, func(r *csvRow) error {
		if feedVersion == "" && feedStartDate == "" && feedEndDate == "" {
			feedVersion, feedStartDate, feedEndDate = r.get("feed_version"), r.get("feed_start_date"), r.get("feed_end_date")
		}
		return nil
	}); err != nil {
		return fmt.Errorf("feed_info: %w", err)
	}

	tableNames := []string{"agencies", "routes", "stops", "trips", "stop_times", "calendar", "calendar_dates", "frequencies", "shapes", "changes"}
	meta := [][2]string{
		{"agency_id", agencyID},
		{"source_file", filepath.Base(zipPath)},
		{"imported_at", time.Now().UTC().Format(time.RFC3339)},
	}
	if bboxStr != "" {
		meta = append(meta, [2]string{"bbox", bboxStr})
	}
	if routeFilter != "" {
		meta = append(meta, [2]string{"route_filter", routeFilter})
	}
	if feedVersion != "" {
		meta = append(meta, [2]string{"feed_version", feedVersion})
	}
	if feedStartDate != "" {
		meta = append(meta, [2]string{"feed_start_date", feedStartDate})
	}
	if feedEndDate != "" {
		meta = append(meta, [2]string{"feed_end_date", feedEndDate})
	}
	if etag := strings.TrimSpace(validators.ETag); etag != "" {
		meta = append(meta, [2]string{"http_etag", etag})
	}
	if lastMod := strings.TrimSpace(validators.LastModified); lastMod != "" {
		meta = append(meta, [2]string{"http_last_modified", lastMod})
	}
	for _, tbl := range tableNames {
		c := strconv.Itoa(kept[tbl])
		meta = append(meta, [2]string{"rows_" + tbl, c}, [2]string{"count_" + tbl, c})
	}
	for _, p := range meta {
		if _, err := stmtMeta.ExecContext(ctx, p[0], p[1]); err != nil {
			return err
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if kept["routes"] == 0 || kept["trips"] == 0 {
		return fmt.Errorf("%w for %s: kept %d routes, %d trips", errEmptyImport, agencyID, kept["routes"], kept["trips"])
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	if agencyID == movSarbusAgencyID {
		if err := movSarbusOwnIDs(ctx, db); err != nil {
			return fmt.Errorf("sarbus ids: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, gtfsIndexes); err != nil {
		return fmt.Errorf("create indexes: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	inferred, err := inferDirections(ctx, db)
	if err != nil {
		return fmt.Errorf("infer directions: %w", err)
	}
	// Precompute each trip's last stop_sequence (for terminal-arrival exclusion
	// in departure boards and schedules) and exact stop_count (for lineProfiles)
	// in one correlated scan over stop_times.
	if _, err := db.ExecContext(ctx, `UPDATE trips SET (max_stop_sequence, stop_count) = (SELECT MAX(stop_sequence), COUNT(*) FROM stop_times st WHERE st.trip_id = trips.trip_id)`); err != nil {
		return fmt.Errorf("fill max_stop_sequence and stop_count: %w", err)
	}
	// A trip without a headsign (all of Renfe's) gets its own last station's
	// name, so departures and trains show where they go.
	filled, err := db.ExecContext(ctx, `UPDATE trips SET headsign = (SELECT s.name FROM stop_times st JOIN stops s ON s.stop_id = st.stop_id
	  WHERE st.trip_id = trips.trip_id ORDER BY st.stop_sequence DESC LIMIT 1) WHERE COALESCE(headsign, '') = ''`)
	if err != nil {
		return fmt.Errorf("fill headsigns: %w", err)
	}
	nFilled, _ := filled.RowsAffected()
	if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO gtfs_meta (key, value) VALUES ('import_format', ?), ('directions_inferred', ?), ('headsigns_from_last_stop', ?)`,
		gtfsImportFormat, strconv.Itoa(inferred), strconv.FormatInt(nFilled, 10)); err != nil {
		return fmt.Errorf("meta: %w", err)
	}
	if err := fixHolidays(ctx, db); err != nil {
		return fmt.Errorf("holidays: %w", err)
	}
	if _, err := db.ExecContext(ctx, "ANALYZE"); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("analyze: %w", ctxErr)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("analyze: %w", err)
		}
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close db: %w", err)
	}
	db = nil

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("rename to %s: %w", outPath, err)
	}
	success = true

	elapsed := time.Since(startTime)
	fmt.Printf("Imported GTFS in %v:\n", elapsed.Round(time.Millisecond))
	for _, tbl := range tableNames {
		fmt.Printf("  %-16s %7d kept, %5d skipped\n", tbl+":", kept[tbl], skipped[tbl])
	}
	return nil
}
