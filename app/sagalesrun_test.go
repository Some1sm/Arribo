package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

func sagalesTestDirection(dirID int, stop string) *sagalesDirMeta {
	return &sagalesDirMeta{DirID: dirID, Headsign: "Calella", Stops: []sagalesStop{{ID: stop, Name: "Parada " + stop, Lat: 41.6, Lon: 2.6}}}
}

func TestSagalesDirectionsAgeOnTheirOwn(t *testing.T) {
	start := time.Now()
	p := &sagalesPoller{
		lines: map[int]*sagalesLineMeta{}, byCode: map[string][]int{}, stopName: map[string]string{},
		staticTried: map[string]bool{"691:0": true, "691:1": true},
	}
	line := sagalesLineMeta{Code: "691"}
	for d := 0; d < 2; d++ {
		p.storeStaticLocked(691, d, line, sagalesTestDirection(d, "1"), start)
	}
	later := start.Add(sagalesStaticMaxAge + time.Hour)
	p.storeStaticLocked(691, 0, line, sagalesTestDirection(0, "2"), later)
	if _, static := p.shouldPollDir(691, 0, 0, later); static {
		t.Fatal("direction 0 was just refreshed")
	}
	if _, static := p.shouldPollDir(691, 1, 0, later); !static {
		t.Fatal("direction 1 is old and must be refreshed too")
	}

	// A cache file written before each direction had its own time.
	p.lines[691].DirFetchedAt = [2]time.Time{}
	p.lines[691].FetchedAt = start
	p.storeStaticLocked(691, 0, line, sagalesTestDirection(0, "2"), later)
	if _, static := p.shouldPollDir(691, 1, 0, later); !static {
		t.Fatal("refreshing direction 0 hid the age of direction 1")
	}
}

func TestSagalesCatalogVersionOnlyMovesOnAChange(t *testing.T) {
	now := time.Now()
	p := &sagalesPoller{lines: map[int]*sagalesLineMeta{}, byCode: map[string][]int{}, stopName: map[string]string{}}
	store := func(from sagalesLineMeta, meta *sagalesDirMeta) bool {
		before := p.catalogVer
		p.storeStaticLocked(691, 0, from, meta, now)
		return p.catalogVer != before
	}
	line := sagalesLineMeta{Code: "691", Name: "Pineda - Calella", Color: "#111111"}
	if !store(line, sagalesTestDirection(0, "1")) {
		t.Fatal("a new line is a change")
	}
	if store(line, sagalesTestDirection(0, "1")) || store(sagalesLineMeta{}, nil) {
		t.Fatal("the same data again is no change")
	}
	alert := sagalesTestDirection(0, "1")
	alert.Alerts = []railAlert{{Header: "Desviament"}}
	if store(line, alert) {
		t.Fatal("the catalog does not hold alerts")
	}
	if len(p.lines[691].Dirs[0].Alerts) != 1 {
		t.Fatal("the new alert was not kept")
	}
	if !store(line, sagalesTestDirection(0, "2")) {
		t.Fatal("another stop is a change")
	}
	line.Color = "#222222"
	if !store(line, sagalesTestDirection(0, "2")) {
		t.Fatal("another colour is a change")
	}
}

// A round over lines that did not change must not publish the catalog again
// (it empties the route caches), and what was fetched is saved when the
// server stops in the middle of it.
func TestSagalesRunPublishesChangesAndSavesOnStop(t *testing.T) {
	previous, had := rtCatalog.Load(sagalesAgencyID)
	defer func() {
		if had {
			rtCatalog.Store(sagalesAgencyID, previous)
		} else {
			rtCatalog.Delete(sagalesAgencyID)
		}
	}()
	asked := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"linia":{"shortName":"691","longName":"Pineda - Calella"}}`)
		asked <- r.URL.Path
	}))
	defer srv.Close()
	p := &sagalesPoller{
		lineIDs: []int{691}, baseURL: srv.URL, client: srv.Client(), guard: newUpstreamBackoff(), cacheDir: t.TempDir(),
		lines: map[int]*sagalesLineMeta{}, byCode: map[string][]int{}, buses: map[string][]sagalesBus{},
		preds: map[int]map[string][]sagalesStopPred{}, stopName: map[string]string{},
		lastActive: map[string]time.Time{}, staticTried: map[string]bool{},
	}
	// The same line, already known and too old.
	p.storeStaticLocked(691, 0, sagalesLineMeta{Code: "691", Name: "Pineda - Calella"}, sagalesTestDirection(0, "1"), time.Now().Add(-2*sagalesStaticMaxAge))
	p.publishCatalog()
	published, _ := rtCatalog.Load(sagalesAgencyID)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)
	<-asked
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(p.cachePath()); err == nil {
		t.Error("saved before the round ended")
	}
	cancel()
	wg.Wait()
	if _, err := os.Stat(p.cachePath()); err != nil {
		t.Errorf("not saved when stopping: %v", err)
	}
	if now, _ := rtCatalog.Load(sagalesAgencyID); now != published {
		t.Error("published again although nothing changed")
	}
}
