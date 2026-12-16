package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func writeGtfsTimetableForAgency(t *testing.T, dataDir, agencyID string, feed map[string]string) string {
	t.Helper()
	dbPath := filepath.Join(dataDir, "gtfs", agencyID+".db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatalf("mkdir gtfs dir: %v", err)
	}
	zipPath := filepath.Join(t.TempDir(), agencyID+".zip")
	writeTestZip(t, zipPath, feed)
	if code := runGtfsImport([]string{agencyID, zipPath, dbPath}); code != 0 {
		t.Fatalf("runGtfsImport(%s) exit %d", agencyID, code)
	}
	return dbPath
}

func makeServerAndWorkerWithBridge(t *testing.T, dataDir string) (*Server, *Worker) {
	t.Helper()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("DB_PATH", filepath.Join(dataDir, "history.db"))

	w := newWorld("server")
	s := &Server{w: w}
	b := newWorkerBridge(w, newReportCache(w))
	s.bridge = b

	k := newWorker(func(m serverMsg) { b.outbox.push(m) })
	b.mu.Lock()
	b.worker = k
	b.mu.Unlock()
	if !k.db.init() {
		t.Fatal("worker HistoryDB init failed")
	}
	go b.consume()
	go k.dispatch()

	t.Cleanup(func() {
		// Ensure worker and bridge goroutines exit cleanly if test didn't already shut down.
		select {
		case <-k.exited:
		default:
			k.inbox.push(workerMsg{typ: "SHUTDOWN"})
			<-k.exited
		}
		b.outbox.close()
	})
	return s, k
}

func TestHLineScheduleProxiesThroughWorkerBridgeWithOrderedJSON(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := writeGtfsTimetableForAgency(t, dataDir, "fgc", railTestFeed())
	tt, err := openRtTimetable(dbPath)
	if err != nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()
	profs, err := tt.lineProfiles(context.Background())
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	op := &rtCatalogOp{
		AgencyID: "fgc",
		Lines:    []rtRoute{{Code: "L6", Name: "Sarrià - Pl. Catalunya", Color: "#7C7CBF", TextColor: "#FFFFFF"}},
		Profiles: map[string]*rtLineProfile{"L6": &profs[0]},
	}
	prev, hadPrev := rtCatalog.Load("fgc")
	rtCatalog.Store("fgc", op)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store("fgc", prev)
		} else {
			rtCatalog.Delete("fgc")
		}
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
		lineScheduleCache.mu.Unlock()
	})
	lineScheduleCache.mu.Lock()
	lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
	lineScheduleCache.mu.Unlock()

	// 1. Verify hLineSchedule invokes s.historyQuery("getRailLineSchedule", ...).
	s, k := makeServerAndWorkerWithBridge(t, dataDir)
	var calledOp string
	var calledLineID, calledStopID string
	var callCount atomic.Int32
	s.historyQueryFn = func(opName string, args any, timeoutMs float64) (any, error) {
		callCount.Add(1)
		calledOp = opName
		if o, ok := args.(*Obj); ok {
			calledLineID = o.Str("lineId")
			calledStopID = o.Str("stopId")
		}
		// Forward through the real bridge so passJSON cloning & worker railTT are exercised.
		var res any
		var qerr error
		s.w.await(func() { res, qerr = s.bridge.historyQuery(opName, args, timeoutMs) })
		return res, qerr
	}

	req := &xreq{params: O("lineId", "fgc:L6"), query: O("stopId", "A")}
	rec := httptest.NewRecorder()
	res := newXres(rec, req)
	s.w.mu.Lock()
	err = s.hLineSchedule(req, res)
	s.w.mu.Unlock()
	if err != nil {
		t.Fatalf("hLineSchedule error: %v", err)
	}
	if res.status != 200 {
		t.Fatalf("status = %d, want 200; body = %s", res.status, string(res.body))
	}
	if calledOp != "getRailLineSchedule" || calledLineID != "fgc:L6" || calledStopID != "A" {
		t.Fatalf("unexpected bridge call: op=%q lineId=%q stopId=%q", calledOp, calledLineID, calledStopID)
	}
	if callCount.Load() != 1 {
		t.Fatalf("callCount = %d, want 1", callCount.Load())
	}

	// 2. Compare ordered JSON output byte-for-byte with direct buildRailLineSchedule.
	direct := buildRailLineSchedule(context.Background(), k.railTT, reportOperators[1], op, "L6", "A", time.Now())
	wantBody := string(toJSON(O("success", true, "data", direct)))
	if gotBody := string(res.body); gotBody != wantBody {
		t.Fatalf("ordered JSON mismatch:\n got: %s\nwant: %s", gotBody, wantBody)
	}
	if !strings.Contains(wantBody, `"lineId":"fgc:L6","code":"L6","name":"Sarrià - Pl. Catalunya","agency":"Ferrocarrils de la Generalitat (FGC)","source":"gtfs_timetable"`) {
		t.Fatalf("unexpected key order in JSON: %s", wantBody)
	}

	// 3. Second request hits lineScheduleCache and does not call bridge IPC.
	rec2 := httptest.NewRecorder()
	res2 := newXres(rec2, req)
	s.w.mu.Lock()
	err = s.hLineSchedule(req, res2)
	s.w.mu.Unlock()
	if err != nil || res2.status != 200 {
		t.Fatalf("cached hLineSchedule failed: err=%v code=%d", err, res2.status)
	}
	if callCount.Load() != 1 {
		t.Fatalf("expected cache hit to skip bridge IPC, callCount = %d", callCount.Load())
	}
	if string(res2.body) != wantBody {
		t.Fatalf("cached body mismatch")
	}
}

func TestRegionalRailDeparturesOverlayBridgeDataWithoutServerSQLite(t *testing.T) {
	// Point DATA_DIR to an empty directory with NO SQLite files so any direct
	// SQLite open on the server world would fail.
	emptyDir := t.TempDir()
	t.Setenv("DATA_DIR", emptyDir)
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("ARRIBO_REUS", "1")

	now := time.UnixMilli(nowMs())
	schedUnix := now.Add(4 * time.Minute).Unix()
	laterUnix := now.Add(24 * time.Minute).Unix()

	// Seed per-stop live prediction caches so no external HTTP calls occur.
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|101"] = gironaCacheEntry{
		at:       now,
		arrivals: []gironaArrival{{MinutesAway: 7, RealTime: true, Direction: "0"}},
	}
	gironaCache.mu.Unlock()

	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries["201"] = lleidaStopCacheEntry{
		at:       now,
		arrivals: []lleidaArrival{{LineCode: "1", Headsign: "Estació", EtaSec: 7 * 60, RealTime: true}},
	}
	lleidaStopCache.mu.Unlock()

	movNapStopCache.mu.Lock()
	movNapStopCache.entries["301"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 7 * 60, RealTime: true}},
	}
	movNapStopCache.mu.Unlock()

	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|401"] = reusCacheEntry{
		at:   now,
		mins: 7,
		live: true,
	}
	reusStopCache.mu.Unlock()

	t.Cleanup(func() {
		gironaCache.mu.Lock()
		delete(gironaCache.entries, "1|anada|101")
		gironaCache.mu.Unlock()
		lleidaStopCache.mu.Lock()
		delete(lleidaStopCache.entries, "201")
		lleidaStopCache.mu.Unlock()
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "301")
		movNapStopCache.mu.Unlock()
		reusStopCache.mu.Lock()
		delete(reusStopCache.entries, "L10|401")
		reusStopCache.mu.Unlock()
	})

	// Register Sarfa catalog so movNapLiveDepartures resolves line code "1" -> MovLineID 73.
	sarfaOp := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Lines:    []rtRoute{{RouteIDs: []string{"73"}, Code: "1", Name: "Costa Brava"}},
		Profiles: map[string]*rtLineProfile{
			"1": {Code: "1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "301", Name: "Palamós"}}}}},
		},
	}
	prevSarfa, hadSarfa := rtCatalog.Load(movSarfaAgencyID)
	rtCatalog.Store(movSarfaAgencyID, sarfaOp)
	t.Cleanup(func() {
		if hadSarfa {
			rtCatalog.Store(movSarfaAgencyID, prevSarfa)
		} else {
			rtCatalog.Delete(movSarfaAgencyID)
		}
	})

	cases := []struct {
		name     string
		info     operatorInfo
		op       *rtCatalogOp
		code     string
		stopID   string
		dir      string
		wantDeps int
	}{
		{
			name: "girona",
			info: gironaOperator,
			op: &rtCatalogOp{
				AgencyID: gironaAgencyID,
				Lines:    []rtRoute{{Code: "L1", Name: "Montjuïc"}},
				Profiles: map[string]*rtLineProfile{"L1": {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "101", Name: "Estació"}}}}}},
			},
			code: "L1", stopID: "101", dir: "0", wantDeps: 1,
		},
		{
			name: "lleida",
			info: movLleidaOperator,
			op: &rtCatalogOp{
				AgencyID: movLleidaAgencyID,
				Lines:    []rtRoute{{Code: "1", Name: "Interior"}},
				Profiles: map[string]*rtLineProfile{"1": {Code: "1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "201", Name: "Universitat"}}}}}},
			},
			code: "1", stopID: "201", dir: "0", wantDeps: 1,
		},
		{
			name: "moventis_sarfa",
			info: movSarfaOperator,
			op:   sarfaOp,
			code: "1", stopID: "301", dir: "0", wantDeps: 1,
		},
		{
			name: "reus",
			info: reusOperator,
			op: &rtCatalogOp{
				AgencyID: reusAgencyID,
				Lines:    []rtRoute{{Code: "L10", Name: "Montserrat"}},
				Profiles: map[string]*rtLineProfile{"L10": {Code: "L10", Directions: []rtLineDirection{{DirectionID: 0, Stops: []rtLineStop{{ID: "401", Name: "Oques"}}}}}},
			},
			code: "L10", stopID: "401", dir: "0", wantDeps: 2, // 1 live + 1 subsequent scheduled GTFS departure
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{w: newWorld("server")}
			bridgeCalled := false
			s.historyQueryFn = func(opName string, args any, timeoutMs float64) (any, error) {
				if opName != "getRailDepartures" {
					t.Errorf("unexpected op %q, want getRailDepartures", opName)
				}
				o := args.(*Obj)
				if o.Str("agencyId") != tc.info.ID || o.Str("code") != tc.code || o.Str("stopId") != tc.stopID {
					t.Errorf("unexpected bridge args: %s", toJSON(o))
				}
				bridgeCalled = true
				return O(
					"departures", []any{
						O("tripId", "t1", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(schedUnix), "stopId", tc.stopID, "platform", ""),
						O("tripId", "t2", "headsign", "Dest", "directionId", 0.0, "departUnix", float64(laterUnix), "stopId", tc.stopID, "platform", ""),
					},
					"platforms", O(),
					"usualPlatforms", O(),
				), nil
			}

			req := &xreq{params: O("stopId", tc.stopID), query: O("direction", tc.dir)}
			rec := httptest.NewRecorder()
			res := newXres(rec, req)
			s.w.mu.Lock()
			s.railDepartures(req, res, tc.info, tc.op, tc.code)
			s.w.mu.Unlock()

			if !bridgeCalled {
				t.Fatalf("expected getRailDepartures bridge call for %s", tc.name)
			}
			if res.status != 200 {
				t.Fatalf("status = %d, want 200; body = %s", res.status, string(res.body))
			}
			parsed, err := parseJSON(res.body)
			if err != nil {
				t.Fatalf("parseJSON: %v", err)
			}
			body := parsed.(*Obj)
			data := body.Get("data").(*Obj)
			deps := data.Arr("departures")
			if len(deps) != tc.wantDeps {
				t.Fatalf("departures len = %d, want %d; body = %s", len(deps), tc.wantDeps, string(res.body))
			}
			first := deps[0].(*Obj)
			if first.Get("isRealTime") != true {
				t.Fatalf("first departure should be real-time: %s", toJSON(first))
			}
			// Live ETA is +7 min vs scheduled +4 min -> delayMins == 3, delaySource == "timetable".
			if first.Str("delaySource") != "timetable" || first.Num("delayMins") != 3 {
				t.Fatalf("expected timetable delay of +3 min from bridge data, got source=%q delayMins=%v (%s)",
					first.Str("delaySource"), first.Get("delayMins"), toJSON(first))
			}
			if tc.name == "reus" {
				second := deps[1].(*Obj)
				if second.Get("isTheoretical") != true || second.Str("tripId") != "t2" {
					t.Fatalf("expected second Reus departure to be scheduled t2, got %s", toJSON(second))
				}
			}
		})
	}
}

func TestRailLineDetailsSkipsLiveDelayWhileWorkerPollerRecordsIt(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("ARRIBO_REUS", "1")

	now := time.Now()
	schedTime := now.Add(5 * time.Minute).In(madrid)
	startHHMMSS := schedTime.Add(-3 * time.Minute).Format("15:04:05")
	midHHMMSS := schedTime.Format("15:04:05")
	endHHMMSS := schedTime.Add(5 * time.Minute).Format("15:04:05")

	makeBusFeed := func(agency, routeCode, stop1, stop2, stop3 string) map[string]string {
		return map[string]string{
			"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\n" + agency + "," + agency + ",http://example.com,Europe/Madrid\n",
			"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\nR1," + agency + "," + routeCode + ",Line " + routeCode + ",3\n",
			"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id\nR1,S,T1,End,0\n",
			"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" + stop1 + ",Stop1,41.98,2.82,0,\n" + stop2 + ",Stop2,41.975,2.815,0,\n" + stop3 + ",Stop3,41.97,2.81,0,\n",
			"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1," + startHHMMSS + "," + startHHMMSS + "," + stop1 + ",1\nT1," + midHHMMSS + "," + midHHMMSS + "," + stop2 + ",2\nT1," + endHHMMSS + "," + endHHMMSS + "," + stop3 + ",3\n",
			"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
		}
	}

	writeGtfsTimetableForAgency(t, dataDir, gironaAgencyID, makeBusFeed("TMG", "L1", "10", "11", "12"))
	writeGtfsTimetableForAgency(t, dataDir, reusAgencyID, makeBusFeed("REUS", "L10", "20", "21", "22"))

	// Seed live prediction caches on the middle stop (index 1, sampled by tmbSampleStopIndices).
	gironaCache.mu.Lock()
	gironaCache.entries["1|anada|11"] = gironaCacheEntry{at: now, arrivals: []gironaArrival{{MinutesAway: 8, RealTime: true, Direction: "0"}}}
	gironaCache.entries["1|anada|12"] = gironaCacheEntry{at: now, arrivals: nil}
	gironaCache.mu.Unlock()
	reusStopCache.mu.Lock()
	reusStopCache.entries["L10|21"] = reusCacheEntry{at: now, mins: 8, live: true}
	reusStopCache.entries["L10|22"] = reusCacheEntry{at: now, mins: 0, live: false}
	reusStopCache.mu.Unlock()

	clearCaches := func() {
		gironaLineCache.mu.Lock()
		gironaLineCache.entries = map[string]gironaLineCacheEntry{}
		gironaLineCache.mu.Unlock()
		reusLineCache.mu.Lock()
		reusLineCache.entries = map[string]reusLineCacheEntry{}
		reusLineCache.mu.Unlock()
	}
	clearCaches()

	// Isolate liveDelaysLive for this test.
	liveDelaysLive.mu.Lock()
	savedBuckets := liveDelaysLive.byAgency
	liveDelaysLive.byAgency = map[string]*liveDelayBucket{}
	liveDelaysLive.mu.Unlock()
	t.Cleanup(func() {
		liveDelaysLive.mu.Lock()
		liveDelaysLive.byAgency = savedBuckets
		liveDelaysLive.mu.Unlock()
		clearCaches()
		gironaCache.mu.Lock()
		delete(gironaCache.entries, "1|anada|11")
		delete(gironaCache.entries, "1|anada|12")
		gironaCache.mu.Unlock()
		reusStopCache.mu.Lock()
		delete(reusStopCache.entries, "L10|21")
		delete(reusStopCache.entries, "L10|22")
		reusStopCache.mu.Unlock()
	})

	girOp := &rtCatalogOp{
		AgencyID: gironaAgencyID,
		Lines:    []rtRoute{{Code: "L1", Name: "Girona L1"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Headsign: "End", Stops: []rtLineStop{
				{ID: "10", Name: "Stop1", Lat: 41.98, Lon: 2.82},
				{ID: "11", Name: "Stop2", Lat: 41.975, Lon: 2.815},
				{ID: "12", Name: "Stop3", Lat: 41.97, Lon: 2.81},
			}}}},
		},
	}
	reusOp := &rtCatalogOp{
		AgencyID: reusAgencyID,
		Lines:    []rtRoute{{Code: "L10", Name: "Reus L10"}},
		Profiles: map[string]*rtLineProfile{
			"L10": {Code: "L10", Directions: []rtLineDirection{{DirectionID: 0, Headsign: "End", Stops: []rtLineStop{
				{ID: "20", Name: "Stop1", Lat: 41.15, Lon: 1.10},
				{ID: "21", Name: "Stop2", Lat: 41.155, Lon: 1.105},
				{ID: "22", Name: "Stop3", Lat: 41.16, Lon: 1.11},
			}}}},
		},
	}

	countLiveSamples := func(agencyID string) int {
		liveDelaysLive.mu.Lock()
		defer liveDelaysLive.mu.Unlock()
		if b := liveDelaysLive.byAgency[agencyID]; b != nil {
			return len(b.samples)
		}
		return 0
	}

	// 1. Server-world railLineDetails must NOT record live delays into liveDelaysLive.
	_ = railLineDetails(gironaOperator, girOp, "L1", "0", nil, now)
	_ = railLineDetails(reusOperator, reusOp, "L10", "0", nil, now)
	if gN, rN := countLiveSamples(gironaAgencyID), countLiveSamples(reusAgencyID); gN != 0 || rN != 0 {
		t.Fatalf("expected server railLineDetails to skip recordScheduleLiveDelay, got girona=%d reus=%d", gN, rN)
	}

	// 2. Worker-world poller calls with worker-owned railTT DO record live delays.
	clearCaches()
	workerTT := &railTimetables{}
	defer workerTT.close()
	_ = gironaBusLineBuses(context.Background(), girOp, "L1", "0", now, workerTT)
	_ = reusBusLineBuses(context.Background(), reusOp, "L10", "0", now, workerTT)

	if gN, rN := countLiveSamples(gironaAgencyID), countLiveSamples(reusAgencyID); gN == 0 || rN == 0 {
		t.Fatalf("expected worker poller to record live delays for girona and reus, got girona=%d reus=%d", gN, rN)
	}
}

func TestConcurrentBridgeGTFSReadsDuringWorkerShutdown(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := writeGtfsTimetableForAgency(t, dataDir, "fgc", railTestFeed())
	tt, err := openRtTimetable(dbPath)
	if err != nil {
		t.Fatalf("openRtTimetable: %v", err)
	}
	defer tt.db.Close()
	profs, err := tt.lineProfiles(context.Background())
	if err != nil {
		t.Fatalf("lineProfiles: %v", err)
	}
	op := &rtCatalogOp{
		AgencyID: "fgc",
		Lines:    []rtRoute{{Code: "L6", Name: "Sarrià - Pl. Catalunya"}},
		Profiles: map[string]*rtLineProfile{"L6": &profs[0]},
	}
	prev, hadPrev := rtCatalog.Load("fgc")
	rtCatalog.Store("fgc", op)
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store("fgc", prev)
		} else {
			rtCatalog.Delete("fgc")
		}
	})

	s, k := makeServerAndWorkerWithBridge(t, dataDir)

	// Warm up worker railTT with one query before starting the concurrent shutdown race.
	if _, err := s.bridge.historyQuery("getRailDepartures", O("agencyId", "fgc", "code", "L6", "stopId", "A", "direction", "0"), 5000); err != nil {
		t.Fatalf("warmup getRailDepartures: %v", err)
	}

	const workers = 12
	var wg sync.WaitGroup
	var closedErrs atomic.Int32
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				var qerr error
				if (id+j)%2 == 0 {
					_, qerr = s.bridge.historyQuery("getRailLineSchedule", O("lineId", "fgc:L6", "stopId", "A"), 3000)
				} else {
					_, qerr = s.bridge.historyQuery("getRailDepartures", O("agencyId", "fgc", "code", "L6", "stopId", "A", "direction", "0"), 3000)
				}
				if qerr != nil && strings.Contains(qerr.Error(), "database is closed") {
					closedErrs.Add(1)
					t.Errorf("got closed-DB error during shutdown: %v", qerr)
				}
			}
		}(i)
	}

	close(start)
	// Trigger worker SHUTDOWN mid-flight while bridge queries are hammering getRailLineSchedule and getRailDepartures.
	time.Sleep(5 * time.Millisecond)
	k.inbox.push(workerMsg{typ: "SHUTDOWN"})
	<-k.exited

	// Fail any remaining pending bridge requests as handleWorkerExit does in production.
	s.bridge.mu.Lock()
	s.bridge.worker = nil
	for id, ch := range s.bridge.pending {
		ch <- dbResult{err: context.Canceled}
		delete(s.bridge.pending, id)
	}
	s.bridge.mu.Unlock()

	wg.Wait()
	if n := closedErrs.Load(); n != 0 {
		t.Fatalf("observed %d sql: database is closed errors during concurrent shutdown", n)
	}
}
