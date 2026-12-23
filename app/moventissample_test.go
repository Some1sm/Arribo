package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The preview's Moventis lines come from saved files: they are listed, they
// say they are not live, and moventis.es is never asked.
func TestMoventisSampleListsWithoutAsking(t *testing.T) {
	var asked atomic.Int32
	prevHTTP, prevLive, prevOp := movHTTP, movLive.Load(), movOperator
	movHTTP = &http.Client{Transport: movRoundTripFunc(func(*http.Request) (*http.Response, error) {
		asked.Add(1)
		return movResp(http.StatusOK, `[]`, nil), nil
	})}
	t.Cleanup(func() {
		movHTTP = prevHTTP
		movLive.Store(prevLive)
		movOperator = prevOp
		rtCatalog.Delete(movAgencyID)
	})
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	t.Setenv("ARRIBO_MOVENTIS", "0")
	t.Setenv("ARRIBO_MOVENTIS_SAMPLE", "1")
	movLive.Store(nil)

	// Without files there are no lines, and no error.
	startMoventis()()
	if movLive.Load() != nil || asked.Load() != 0 {
		t.Fatalf("no files: live %v, asked %d", movLive.Load() != nil, asked.Load())
	}

	stops := []movStop{{ID: 1, Name: "A", Lat: 41.5, Lon: 2.4}, {ID: 2, Name: "B", Lat: 41.6, Lon: 2.5}}
	// Months old: a live poller would ask for it again at once.
	saved := movStatic{FetchedAt: time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC),
		Lines:  map[int]movLine{53: {ID: 53, Code: "C-10", Name: "MATARÓ - BCN"}},
		Routes: map[int][]movRoute{53: {{LineID: 53, Trayecto: 1, Desc: "A - B", Stops: stops, Geometry: [][2]float64{{41.5, 2.4}, {41.6, 2.5}}}}},
	}
	b, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(movCacheDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	file := (&movPoller{dir: movCacheDir()}).cachePath()
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}

	stop := startMoventis()
	p := movLive.Load()
	if !p.isSample() {
		t.Fatal("the saved lines are not there")
	}
	v, ok := rtCatalog.Load(movAgencyID)
	if !ok || v.(*rtCatalogOp).Profiles["C-10"] == nil {
		t.Fatal("C-10 is not in the catalogue")
	}
	if !strings.Contains(movOperator.Name, "no en directe") || !strings.Contains(movOperator.Source, "Mostra desada") {
		t.Errorf("the operator does not say what it is: %q, %q", movOperator.Name, movOperator.Source)
	}
	if got := operatorProvenanceFor(movOperator).Realtime; got != catalogRealtimeTimetable {
		t.Errorf("realtime = %q, want timetable", got)
	}
	if buses := movLineBuses("C-10", "both", time.Now()); len(buses) != 0 {
		t.Errorf("%d buses out of saved files", len(buses))
	}

	// A press on a stop, a forced request: nothing goes out.
	movOnDemandMu.Lock()
	clear(movOnDemandCache)
	movOnDemandMu.Unlock()
	if _, _, ok := movFetchStopLive(context.Background(), p, p.static, 53, 1, time.Now()); ok {
		t.Error("a stop answered live")
	}
	if _, err := p.getInteractive(context.Background(), "/api/json/GetTiemposParada/ca/1/53/0"); err == nil {
		t.Error("a request was let through")
	}
	if asked.Load() != 0 {
		t.Errorf("moventis.es was asked %d times", asked.Load())
	}

	stop()
	after, err := os.ReadFile(file)
	if err != nil || string(after) != string(b) {
		t.Errorf("the saved file changed: %v", err)
	}
	if movLive.Load() != nil || movOperator.Name != prevOp.Name {
		t.Error("stopping left the sample in place")
	}
	// The live poller goes first.
	t.Setenv("ARRIBO_MOVENTIS", "1")
	t.Setenv("ARRIBO_MOVENTIS_LINES", "0")
	stopLive := startMoventis()
	if movLive.Load().isSample() {
		t.Error("a sample although the poller is on")
	}
	stopLive()
}
