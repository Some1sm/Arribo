package main

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupOfflinePollerTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("ARRIBO_MOVENTIS", "1")
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	t.Setenv("ARRIBO_REUS", "1")

	offlineTR := gtfsRtRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})
	withTestRTTransport(t, offlineTR)
	origMovTR := movHTTP.Transport
	movHTTP.Transport = offlineTR
	origDL := gtfsDownloadTransport
	gtfsDownloadTransport = offlineTR
	t.Cleanup(func() {
		movHTTP.Transport = origMovTR
		gtfsDownloadTransport = origDL
	})

	prevMovLive := movLive.Swap(nil)
	prevMovAlerts := movAlertsLive.Swap(nil)
	prevGirona := gironaFleetLive.Swap(nil)
	prevLleida := lleidaFleetLive.Swap(nil)
	prevReus := reusFleetLive.Swap(nil)
	prevMovNap := movNapFleetLive.Swap(nil)
	prevLleidaStatic := movLleidaInterurbanStatic.Swap(nil)
	prevMovCat, hadMovCat := rtCatalog.Load(movAgencyID)
	prevVallesCat, hadVallesCat := rtCatalog.Load(movVallesAgencyID)
	prevLleidaCat, hadLleidaCat := rtCatalog.Load(movLleidaAgencyID)
	rtCatalog.Delete(movAgencyID)
	rtCatalog.Delete(movVallesAgencyID)

	t.Cleanup(func() {
		movLive.Store(prevMovLive)
		movAlertsLive.Store(prevMovAlerts)
		gironaFleetLive.Store(prevGirona)
		lleidaFleetLive.Store(prevLleida)
		reusFleetLive.Store(prevReus)
		movNapFleetLive.Store(prevMovNap)
		movLleidaInterurbanStatic.Store(prevLleidaStatic)
		if hadMovCat {
			rtCatalog.Store(movAgencyID, prevMovCat)
		} else {
			rtCatalog.Delete(movAgencyID)
		}
		if hadVallesCat {
			rtCatalog.Store(movVallesAgencyID, prevVallesCat)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleidaCat {
			rtCatalog.Store(movLleidaAgencyID, prevLleidaCat)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
	})
}

func TestPollerOwnerDelayedStopPreservesReplacementState(t *testing.T) {
	setupOfflinePollerTestEnv(t)

	// Start poller instance A across all five bus poller modules.
	stopMovA := startMoventisPoller()
	stopGirA := startGironaPoller()
	stopLleA := startLleidaPoller()
	stopReuA := startReusPoller()
	stopNapA := startMovNapLivePoller()

	movGenA := movOwner.current()
	girGenA := gironaOwner.current()
	lleGenA := lleidaOwner.current()
	reuGenA := reusOwner.current()
	napGenA := movNapOwner.current()

	// Start replacement poller instance B before A finishes teardown.
	stopMovB := startMoventisPoller()
	stopGirB := startGironaPoller()
	stopLleB := startLleidaPoller()
	stopReuB := startReusPoller()
	stopNapB := startMovNapLivePoller()
	t.Cleanup(func() {
		stopMovB()
		stopGirB()
		stopLleB()
		stopReuB()
		stopNapB()
	})

	// Publish instance B state into all six globals and both rtCatalog entries.
	now := time.Now()
	alertsB := []railAlert{{ID: "alert-B", AgencyID: movAgencyID, Header: "Replacement alert"}}
	movAlertsLive.Store(&alertsB)
	movCatB := &rtCatalogOp{AgencyID: movAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "C-10", Name: "B"}}}
	rtCatalog.Store(movAgencyID, movCatB)

	girSnapB := &gironaFleetSnap{at: now, vehicles: []estimatedBusRecord{{}}}
	gironaFleetLive.Store(girSnapB)

	lleSnapB := &lleidaFleetSnap{at: now, vehicles: []estimatedBusRecord{{}}}
	lleidaFleetLive.Store(lleSnapB)

	reuSnapB := &reusFleetSnap{at: now, vehicles: []estimatedBusRecord{{}}}
	reusFleetLive.Store(reuSnapB)

	napSnapB := &movNapFleetSnap{at: now, vehicles: []estimatedBusRecord{{}}}
	movNapFleetLive.Store(napSnapB)

	vallesCatB := &rtCatalogOp{AgencyID: movVallesAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "CV1", Name: "B"}}}
	rtCatalog.Store(movVallesAgencyID, vallesCatB)

	lleidaStaticB := &movStatic{FetchedAt: now, Lines: map[int]movLine{1: {ID: 1, Code: "120"}}}
	movLleidaInterurbanStatic.Store(lleidaStaticB)

	// Simulate draining writes from superseded instance A: none may overwrite B.
	var lastErr string
	movAlertsBodyOwned([]byte(`[{"nid":"999","title":"Stale A","body":"old"}]`), &lastErr, movGenA)
	publishMovCatalogOwned(movGenA, &movStatic{
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10", Name: "Stale A"}},
		Routes: map[int][]movRoute{53: {{Trayecto: 1, Dest: "Stale", Stops: []movStop{{ID: 1, Name: "S1", Lat: 41.5, Lon: 2.4}}}}},
	}, []int{53})
	storeGironaFleetOwned(girGenA, &gironaFleetSnap{at: now.Add(-time.Minute)})
	storeLleidaFleetOwned(lleGenA, &lleidaFleetSnap{at: now.Add(-time.Minute)})
	storeReusFleetOwned(reuGenA, &reusFleetSnap{at: now.Add(-time.Minute)})
	storeMovNapFleetOwned(napGenA, &movNapFleetSnap{at: now.Add(-time.Minute)})
	publishMovVallesAndLleidaStaticOwned(&movStatic{
		FetchedAt: now.Add(-time.Minute),
		Lines:     map[int]movLine{501: {ID: 501, Code: "CV1", Name: "Stale A"}},
		Routes:    map[int][]movRoute{501: {{Trayecto: 1, Dest: "Stale", Stops: []movStop{{ID: 1, Name: "S1", Lat: 41.5, Lon: 2.1}}}}},
	}, napGenA)

	// Run delayed stop hooks from instance A after instance B published data.
	stopMovA()
	stopGirA()
	stopLleA()
	stopReuA()
	stopNapA()

	if got := movAlertsLive.Load(); got != &alertsB {
		t.Fatalf("movAlertsLive overwritten/cleared by stale stop: got %v, want %p", got, &alertsB)
	}
	if v, ok := rtCatalog.Load(movAgencyID); !ok || v != movCatB {
		t.Fatalf("rtCatalog[%s] overwritten/deleted by stale stop: got %v (ok=%v), want %p", movAgencyID, v, ok, movCatB)
	}
	if got := gironaFleetLive.Load(); got != girSnapB {
		t.Fatalf("gironaFleetLive overwritten/cleared by stale stop: got %v, want %p", got, girSnapB)
	}
	if got := lleidaFleetLive.Load(); got != lleSnapB {
		t.Fatalf("lleidaFleetLive overwritten/cleared by stale stop: got %v, want %p", got, lleSnapB)
	}
	if got := reusFleetLive.Load(); got != reuSnapB {
		t.Fatalf("reusFleetLive overwritten/cleared by stale stop: got %v, want %p", got, reuSnapB)
	}
	if got := movNapFleetLive.Load(); got != napSnapB {
		t.Fatalf("movNapFleetLive overwritten/cleared by stale stop: got %v, want %p", got, napSnapB)
	}
	if v, ok := rtCatalog.Load(movVallesAgencyID); !ok || v != vallesCatB {
		t.Fatalf("rtCatalog[%s] overwritten/deleted by stale stop: got %v (ok=%v), want %p", movVallesAgencyID, v, ok, vallesCatB)
	}
	if got := movLleidaInterurbanStatic.Load(); got != lleidaStaticB {
		t.Fatalf("movLleidaInterurbanStatic overwritten/cleared by stale stop: got %v, want %p", got, lleidaStaticB)
	}

	// Verify lleidaFleetLive remains compatible with external hub ingestion
	// from lleidaIngestExternalHubObs while replacement poller B is active.
	rtCatalog.Store(movLleidaAgencyID, &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "L1", Name: "L1"}},
		Profiles: map[string]*rtLineProfile{},
	})
	lleidaIngestExternalHubObs("STOP_EXT_1", now, nil, now)
	if got := lleidaFleetLive.Load(); got == nil || got == lleSnapB {
		t.Fatalf("expected lleidaIngestExternalHubObs to publish a fresh snapshot, got %v", got)
	}
}

func TestPollerOwnerNormalShutdownClearsAllState(t *testing.T) {
	setupOfflinePollerTestEnv(t)

	stopMov := startMoventisPoller()
	stopGir := startGironaPoller()
	stopLle := startLleidaPoller()
	stopReu := startReusPoller()
	stopNap := startMovNapLivePoller()

	now := time.Now()
	alerts := []railAlert{{ID: "alert-1", AgencyID: movAgencyID, Header: "Active"}}
	movAlertsLive.Store(&alerts)
	rtCatalog.Store(movAgencyID, &rtCatalogOp{AgencyID: movAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "C-10"}}})
	gironaFleetLive.Store(&gironaFleetSnap{at: now})
	lleidaFleetLive.Store(&lleidaFleetSnap{at: now})
	reusFleetLive.Store(&reusFleetSnap{at: now})
	movNapFleetLive.Store(&movNapFleetSnap{at: now})
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{AgencyID: movVallesAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "CV1"}}})
	movLleidaInterurbanStatic.Store(&movStatic{FetchedAt: now})

	stopMov()
	stopGir()
	stopLle()
	stopReu()
	stopNap()

	if got := movAlertsLive.Load(); got != nil {
		t.Errorf("expected movAlertsLive nil after normal stop, got %v", got)
	}
	if _, ok := rtCatalog.Load(movAgencyID); ok {
		t.Errorf("expected rtCatalog[%s] deleted after normal stop", movAgencyID)
	}
	if got := gironaFleetLive.Load(); got != nil {
		t.Errorf("expected gironaFleetLive nil after normal stop, got %v", got)
	}
	if got := lleidaFleetLive.Load(); got != nil {
		t.Errorf("expected lleidaFleetLive nil after normal stop, got %v", got)
	}
	if got := reusFleetLive.Load(); got != nil {
		t.Errorf("expected reusFleetLive nil after normal stop, got %v", got)
	}
	if got := movNapFleetLive.Load(); got != nil {
		t.Errorf("expected movNapFleetLive nil after normal stop, got %v", got)
	}
	if _, ok := rtCatalog.Load(movVallesAgencyID); ok {
		t.Errorf("expected rtCatalog[%s] deleted after normal stop", movVallesAgencyID)
	}
	if got := movLleidaInterurbanStatic.Load(); got != nil {
		t.Errorf("expected movLleidaInterurbanStatic nil after normal stop, got %v", got)
	}
}

func TestGtfsRtPollersConcurrentStartStopAndReaders(t *testing.T) {
	origLive := rtLivePollers.Swap(nil)
	t.Cleanup(func() { rtLivePollers.Store(origLive) })

	tmp := t.TempDir()
	t.Setenv("DATA_DIR", tmp)
	t.Setenv("ARRIBO_GTFSRT", "1")
	for _, k := range []string{
		"ARRIBO_RENFE_MAP", "ARRIBO_AMB", "ARRIBO_TRAM", "ARRIBO_TMB",
		"ARRIBO_GIRONA", "ARRIBO_MOVENTIS_ALL", "ARRIBO_GENCAT_BUS",
		"ARRIBO_TARRAGONA", "ARRIBO_REUS", "ARRIBO_CATALONIA_URBAN",
	} {
		t.Setenv(k, "")
	}

	offlineTR := gtfsRtRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})
	withTestRTTransport(t, offlineTR)
	origDL := gtfsDownloadTransport
	gtfsDownloadTransport = offlineTR
	t.Cleanup(func() { gtfsDownloadTransport = origDL })

	dbPath := filepath.Join(tmp, "rt_race.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
	w := &World{}
	d := &IngestionDaemon{w: w, db: h}

	done := make(chan struct{})
	var readers sync.WaitGroup

	// Concurrent report reader: gtfsRtFeedStats (no worker lock, like k.w.await).
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-done:
				return
			default:
				_ = gtfsRtFeedStats()
			}
		}
	}()

	// Concurrent rail daemon drain tasks.
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-done:
				return
			default:
				w.mu.Lock()
				d.writeRailVisits()
				d.writeRailCancels()
				d.writeRailPlatforms()
				d.writeRailGaps()
				w.mu.Unlock()
			}
		}
	}()

	// Repeatedly start and overlap-stop GTFS-RT pollers to stress concurrent restarts.
	var prevStop func()
	for i := 0; i < 6; i++ {
		stop := startGtfsRtPollers()
		if prevStop != nil {
			prevStop()
		}
		prevStop = stop
		time.Sleep(5 * time.Millisecond)
	}
	if prevStop != nil {
		prevStop()
	}

	close(done)
	readers.Wait()

	if got := currentRtLivePollers(); len(got) != 0 {
		t.Fatalf("expected currentRtLivePollers empty after final stop, got %d", len(got))
	}
}
