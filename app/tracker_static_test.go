package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func withRepoAppRoot(t *testing.T) {
	t.Helper()
	prev := appRoot
	absRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	appRoot = absRoot
	t.Cleanup(func() { appRoot = prev })
}

// TestNewServerLoadsStaticDatasetsOnceAndSharesWithWorker verifies AC1 & AC2:
// newServer logs [MataroTracker] Loaded and [MataroTracker] ⚡ Pre-compiled
// exactly once across full server + in-process worker startup, and both worlds
// point to the exact same *mataroStaticData snapshot while owning independent
// mutable tracker state.
func TestNewServerLoadsStaticDatasetsOnceAndSharesWithWorker(t *testing.T) {
	withRepoAppRoot(t)
	loadTestSchedules(t)

	tmpData := t.TempDir()
	tmpReports := t.TempDir()
	t.Setenv("DATA_DIR", tmpData)
	t.Setenv("REPORTS_DIR", tmpReports)
	t.Setenv("ARRIBO_OFFLINE", "1")
	t.Setenv("DISABLE_EXTERNAL_POLLERS", "1")
	t.Setenv("ARRIBO_GTFSRT", "0")
	t.Setenv("ARRIBO_MOVENTIS", "0")
	t.Setenv("ARRIBO_SAGALES", "0")
	t.Setenv("ARRIBO_AMB_VEHICLES", "0")
	t.Setenv("ARRIBO_GIRONA", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	t.Setenv("ARRIBO_REUS", "0")

	var logBuf bytes.Buffer
	var logMu sync.Mutex
	origWriter := log.Writer()
	log.SetOutput(&syncWriter{mu: &logMu, buf: &logBuf})
	defer log.SetOutput(origWriter)

	s, err := newServer()
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}
	defer s.shutdown(nil, time.Now().Add(5*time.Second))

	s.bridge.mu.Lock()
	worker := s.bridge.worker
	s.bridge.mu.Unlock()
	if worker == nil {
		t.Fatal("expected initial worker to be spawned by newServer")
	}

	serverTracker := s.w.tracker
	workerTracker := worker.w.tracker

	if serverTracker.static == nil {
		t.Fatal("expected non-nil serverTracker.static")
	}
	if serverTracker.static != workerTracker.static {
		t.Fatalf("server and worker trackers have different *mataroStaticData pointers: %p != %p", serverTracker.static, workerTracker.static)
	}
	if len(serverTracker.linesData) == 0 || serverTracker.allStopsMap.Len() == 0 || serverTracker.staticLineCache.Len() == 0 {
		t.Fatalf("expected populated static datasets, got lines=%d stops=%d templates=%d",
			len(serverTracker.linesData), serverTracker.allStopsMap.Len(), serverTracker.staticLineCache.Len())
	}

	// Mutable per-world state must be strictly distinct between server and worker.
	if serverTracker.vehicleHistory == workerTracker.vehicleHistory {
		t.Fatal("vehicleHistory must not be shared between server and worker")
	}
	if serverTracker.ghostHysteresisMemory == workerTracker.ghostHysteresisMemory {
		t.Fatal("ghostHysteresisMemory must not be shared between server and worker")
	}
	if serverTracker.stopDeparturesMemoryCache == workerTracker.stopDeparturesMemoryCache {
		t.Fatal("stopDeparturesMemoryCache must not be shared between server and worker")
	}
	if serverTracker.lineDetailsCache == workerTracker.lineDetailsCache {
		t.Fatal("lineDetailsCache must not be shared between server and worker")
	}
	if serverTracker.fleetSummaryCache == workerTracker.fleetSummaryCache {
		t.Fatal("fleetSummaryCache must not be shared between server and worker")
	}

	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()

	if got := strings.Count(logs, "[MataroTracker] Loaded"); got != 1 {
		t.Fatalf("expected [MataroTracker] Loaded once during newServer, got %d\nlogs:\n%s", got, logs)
	}
	if got := strings.Count(logs, "[MataroTracker] ⚡ Pre-compiled"); got != 1 {
		t.Fatalf("expected [MataroTracker] ⚡ Pre-compiled once during newServer, got %d\nlogs:\n%s", got, logs)
	}
}

type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// TestWorkerBridgeRestartReusesServerStaticSnapshot verifies AC2:
// initial spawn and subsequent worker restarts through WorkerBridge.spawnWorker
// reuse the exact same *mataroStaticData with zero extra dataset parsing while
// giving each replacement worker fresh mutable state.
func TestWorkerBridgeRestartReusesServerStaticSnapshot(t *testing.T) {
	withRepoAppRoot(t)
	t.Setenv("REPORTS_DIR", t.TempDir())

	serverWorld := newWorld("server")
	reports := newReportCache(serverWorld)
	b := newWorkerBridge(serverWorld, reports)
	defer func() {
		// restartTimer/stabilityTimer/isShuttingDown are guarded by the server world
		// lock (handleWorkerExit runs under b.s.mu); take it before b.mu, as the bridge does.
		serverWorld.mu.Lock()
		b.mu.Lock()
		b.isShuttingDown = true
		if b.restartTimer != nil {
			b.restartTimer.Stop()
		}
		if b.stabilityTimer != nil {
			b.stabilityTimer.Stop()
		}
		b.mu.Unlock()
		serverWorld.mu.Unlock()
		b.outbox.close()
		<-b.consumeDone
	}()

	var mu sync.Mutex
	var spawned []*Worker
	b.bootWorkerFn = func(k *Worker) {
		mu.Lock()
		spawned = append(spawned, k)
		mu.Unlock()
	}
	b.afterFunc = func(_ time.Duration, _ func()) *time.Timer {
		return newStoppedTimer()
	}

	var logBuf bytes.Buffer
	var logMu sync.Mutex
	origWriter := log.Writer()
	log.SetOutput(&syncWriter{mu: &logMu, buf: &logBuf})
	defer log.SetOutput(origWriter)

	// Spawn initial worker.
	serverWorld.mu.Lock()
	b.spawnWorker()
	serverWorld.mu.Unlock()

	mu.Lock()
	if len(spawned) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 spawned worker, got %d", len(spawned))
	}
	first := spawned[0]
	mu.Unlock()

	if first.w.tracker.static != serverWorld.tracker.static {
		t.Fatalf("initial worker static pointer mismatch: got %p, want %p", first.w.tracker.static, serverWorld.tracker.static)
	}

	// Mutate first worker's mutable state, then simulate exit and respawn.
	first.w.tracker.vehicleHistory.Set("2601", O("vehicleId", "2601"))
	first.w.tracker.lineCacheGen = 42
	first.w.tracker.isInitialized = true

	b.mu.Lock()
	b.worker = nil
	b.mu.Unlock()

	serverWorld.mu.Lock()
	b.spawnWorker()
	serverWorld.mu.Unlock()

	mu.Lock()
	if len(spawned) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 spawned workers after restart, got %d", len(spawned))
	}
	second := spawned[1]
	mu.Unlock()

	// Exit both synthetic workers cleanly so exit-watcher goroutines terminate.
	first.exit()
	second.exit()

	if second.w.tracker.static != serverWorld.tracker.static {
		t.Fatalf("restarted worker static pointer mismatch: got %p, want %p", second.w.tracker.static, serverWorld.tracker.static)
	}
	if second.w.tracker.vehicleHistory.Has("2601") {
		t.Fatal("restarted worker leaked vehicleHistory from previous worker")
	}
	if second.w.tracker.lineCacheGen != 0 || second.w.tracker.isInitialized {
		t.Fatalf("restarted worker leaked mutable flags: gen=%d init=%v", second.w.tracker.lineCacheGen, second.w.tracker.isInitialized)
	}

	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	if strings.Contains(logs, "[MataroTracker] Loaded") || strings.Contains(logs, "[MataroTracker] ⚡ Pre-compiled") {
		t.Fatalf("worker spawn/restart should not re-parse static datasets, got logs:\n%s", logs)
	}
}

// TestSharedStaticSnapshotFreezesRouteCachesAndIsRaceFree verifies AC3:
// routeCoords and routePolyTable handle unknown/synthetic *Obj routes on a
// shared snapshot without writing to shared coordsCache/polyTableCache maps,
// even under concurrent access from server and worker worlds.
func TestSharedStaticSnapshotFreezesRouteCachesAndIsRaceFree(t *testing.T) {
	withRepoAppRoot(t)

	serverWorld := newWorld("server")
	workerWorld := newWorldWithStatic("worker", serverWorld.tracker.static)

	if serverWorld.tracker.static != workerWorld.tracker.static {
		t.Fatal("expected shared *mataroStaticData")
	}

	coordsLenBefore := len(serverWorld.tracker.coordsCache)
	polyLenBefore := len(serverWorld.tracker.polyTableCache)

	synthetic := O("id", "synth", "coords", []any{
		O("Latitude", 41.5400, "Longitude", 2.4400),
		O("Latitude", 41.5410, "Longitude", 2.4410),
		O("Latitude", 41.5420, "Longitude", 2.4420),
	})

	var wg sync.WaitGroup
	for _, tr := range []*MataroTracker{serverWorld.tracker, workerWorld.tracker} {
		wg.Add(1)
		go func(tracker *MataroTracker) {
			defer wg.Done()
			knownRoutes := tracker.routes("1")
			for range 200 {
				// Read precompiled routes concurrently.
				for _, r := range knownRoutes {
					raw, tbl := tracker.routePolyTable(r)
					if len(raw) < 2 || tbl.Total <= 0 {
						t.Errorf("invalid precompiled routePolyTable: len=%d total=%v", len(raw), tbl.Total)
						return
					}
				}
				// Read unknown/synthetic route concurrently without writing to shared maps.
				raw, tbl := tracker.routePolyTable(synthetic)
				if len(raw) != 3 || tbl.Total <= 0 {
					t.Errorf("invalid synthetic routePolyTable: len=%d total=%v", len(raw), tbl.Total)
					return
				}
			}
		}(tr)
	}
	wg.Wait()

	if len(serverWorld.tracker.coordsCache) != coordsLenBefore {
		t.Fatalf("coordsCache mutated on frozen snapshot: got %d, want %d", len(serverWorld.tracker.coordsCache), coordsLenBefore)
	}
	if len(serverWorld.tracker.polyTableCache) != polyLenBefore {
		t.Fatalf("polyTableCache mutated on frozen snapshot: got %d, want %d", len(serverWorld.tracker.polyTableCache), polyLenBefore)
	}
	if _, ok := serverWorld.tracker.coordsCache[synthetic]; ok {
		t.Fatal("synthetic route was unexpectedly written into shared coordsCache")
	}
	if _, ok := serverWorld.tracker.polyTableCache[synthetic]; ok {
		t.Fatal("synthetic route was unexpectedly written into shared polyTableCache")
	}
}

// TestStandaloneWorldsKeepPrivateStaticSnapshotsAndRespectAppRoot verifies
// test isolation: standalone newWorld/newMataroTracker calls never share static
// state across worlds and never cache stale data when appRoot changes.
func TestStandaloneWorldsKeepPrivateStaticSnapshotsAndRespectAppRoot(t *testing.T) {
	withRepoAppRoot(t)

	w1 := newWorld("isolated-1")
	w2 := newWorld("isolated-2")

	if w1.tracker.static == w2.tracker.static {
		t.Fatal("standalone newWorld calls must create private *mataroStaticData snapshots")
	}

	w1.tracker.allStopsMap.Set("TEST_ISOLATION_STOP", O("id", "TEST_ISOLATION_STOP", "name", "Private"))
	w1.tracker.routesByID["TEST_LINE"] = []*Obj{O("id", "0")}
	if w2.tracker.allStopsMap.Has("TEST_ISOLATION_STOP") {
		t.Fatal("allStopsMap mutation leaked between standalone worlds")
	}
	if len(w2.tracker.routes("TEST_LINE")) != 0 {
		t.Fatal("routesByID mutation leaked between standalone worlds")
	}

	// Overriding appRoot to an empty directory must load empty datasets (no global cache).
	emptyRoot := t.TempDir()
	prevRoot := appRoot
	appRoot = emptyRoot
	defer func() { appRoot = prevRoot }()

	if _, err := os.Stat(filepath.Join(emptyRoot, "data")); !os.IsNotExist(err) {
		t.Fatalf("expected empty temp dir without data/")
	}
	wEmpty := newWorld("empty-root")
	if len(wEmpty.tracker.linesData) != 0 || wEmpty.tracker.allStopsMap.Len() != 0 {
		t.Fatalf("expected empty tracker for empty appRoot, got lines=%d stops=%d",
			len(wEmpty.tracker.linesData), wEmpty.tracker.allStopsMap.Len())
	}
}

// BenchmarkWorldStartup compares allocations when creating a worker world with
// a private static snapshot vs injecting the server's shared static snapshot.
func BenchmarkWorldStartup(b *testing.B) {
	prev := appRoot
	absRoot, err := filepath.Abs("..")
	if err != nil {
		b.Fatalf("resolve repo root: %v", err)
	}
	appRoot = absRoot
	defer func() { appRoot = prev }()

	origWriter := log.Writer()
	log.SetOutput(bytes.NewBuffer(nil))
	defer log.SetOutput(origWriter)

	shared := loadMataroStaticData()

	b.Run("PrivateSnapshot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = newWorld("worker")
		}
	})

	b.Run("SharedSnapshot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = newWorldWithStatic("worker", shared)
		}
	})
}
