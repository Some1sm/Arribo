package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestUsualPlatforms: a usual platform is named only with enough
// announcements and a clear majority, per direction; stale ones do not count.
func TestUsualPlatforms(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "h.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}
	defer h.close()
	now := nowMs() / 1000
	rec := func(dir int, platform string, n int, seen int64) {
		if err := h.withTx(func() error {
			for i := 0; i < n; i++ {
				h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: platform, Dir: dir, Seen: seen})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	rec(0, "1", 6, now) // direction 0: 6 of 7 on platform 1
	rec(0, "2", 1, now)
	rec(1, "2", 3, now) // direction 1: 3 vs 3, no clear majority
	rec(1, "3", 3, now)
	rec(-1, "4", 4, now) // unknown direction: too few
	if err := h.withTx(func() error {
		h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79501", Line: "R1", Platform: "5", Dir: 0, Seen: now - 40*86400})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	got := h.usualPlatforms("renfe_rodalies", "79500", "R1")
	if len(got) != 1 || got["0"] != "1" {
		t.Errorf("usual: %v", got)
	}
	if err := h.withTx(func() error {
		for i := 0; i < 9; i++ { // old station row refreshed only by stale sightings
			h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79501", Line: "R1", Platform: "5", Dir: 0, Seen: now - 40*86400})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.usualPlatforms("renfe_rodalies", "79501", "R1"); len(got) != 0 {
		t.Errorf("stale counted: %v", got)
	}
}

// TestNotePlatformsOncePerTrip: a train keeps its platform label for several
// polls; it counts once per trip and station.
func TestNotePlatformsOncePerTrip(t *testing.T) {
	p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	v := []rtVehicle{{TripID: "t1", StopID: "79500", LineCode: "R1", DirectionID: 0, Label: "R1-25547-PLATF.(2)"}}
	now := time.Unix(1_800_000_000, 0)
	p.notePlatforms(v, now)
	p.notePlatforms(v, now.Add(20*time.Second))
	v[0].StopID = "79501" // next station
	p.notePlatforms(v, now.Add(60*time.Second))
	got := p.takeRailPlatforms()
	if len(got) != 2 || got[0].Platform != "2" || got[1].StopID != "79501" {
		t.Errorf("sightings: %+v", got)
	}
	if len(p.takeRailPlatforms()) != 0 {
		t.Error("queue not emptied")
	}
}

// TestRailDeparturesUsualPlatform: the usual platform fills in only where
// neither the timetable nor a live announcement names one, and is labelled.
func TestRailDeparturesUsualPlatform(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "t1", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "79500", "platform", ""),
		O("tripId", "t2", "headsign", "Y", "directionId", 1.0, "departUnix", float64(now.Unix()+600), "stopId", "79500", "platform", ""),
		O("tripId", "t3", "headsign", "X", "directionId", 0.0, "departUnix", float64(now.Unix()+900), "stopId", "79500", "platform", ""),
	}
	snap := &rtSnapshot{Vehicles: []rtVehicle{{TripID: "t3", StopID: "79500", Label: "R1-1-PLATF.(4)"}}}
	usual := O("0", "1")
	deps := railDeparturesResponse(reportOperators[0], rtLineStop{ID: "79500", Name: "Mataró"}, sched, snap, nil, usual, now).Get("departures").([]any)
	if d := deps[0].(*Obj); d.Get("platform") != "1" || d.Get("platformSource") != "usual" || d.Get("platformChanged") != false {
		t.Errorf("usual: %s", toJSON(d))
	}
	if d := deps[1].(*Obj); d.Get("platform") != nil {
		t.Errorf("other direction got a platform: %s", toJSON(d))
	}
	if d := deps[2].(*Obj); d.Get("platform") != "4" || d.Get("platformSource") != "live" {
		t.Errorf("announced must win: %s", toJSON(d))
	}
}

func TestNotePlatformsEvictionAndCap(t *testing.T) {
	t.Run("evicts platSeen entries older than 6 hours", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
		v := []rtVehicle{{TripID: "t1", StopID: "79500", LineCode: "R1", DirectionID: 0, Label: "R1-25547-PLATF.(2)"}}
		t0 := time.Unix(1_800_000_000, 0)

		p.notePlatforms(v, t0)
		if got := p.takeRailPlatforms(); len(got) != 1 {
			t.Fatalf("initial sightings = %d, want 1", len(got))
		}
		// Within 6 hours: still deduplicated.
		p.notePlatforms(v, t0.Add(6*time.Hour))
		if got := p.takeRailPlatforms(); len(got) != 0 {
			t.Fatalf("within 6h sightings = %d, want 0", len(got))
		}
		// Past 6 hours: eviction loop removes the stale key.
		p.notePlatforms(nil, t0.Add(6*time.Hour+time.Second))
		if len(p.platSeen) != 0 {
			t.Fatalf("platSeen not evicted after >6h: %v", p.platSeen)
		}
		// Re-announcement after eviction is recorded again.
		p.notePlatforms(v, t0.Add(6*time.Hour+2*time.Second))
		if got := p.takeRailPlatforms(); len(got) != 1 || got[0].Platform != "2" {
			t.Fatalf("post-eviction sightings = %+v, want 1", got)
		}
	})

	t.Run("truncates pendingPlatforms to rtMaxPendingPlatforms", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
		const extra = 9
		total := rtMaxPendingPlatforms + extra
		vehicles := make([]rtVehicle, total)
		for i := 0; i < total; i++ {
			vehicles[i] = rtVehicle{
				TripID:      fmt.Sprintf("trip_%04d", i),
				StopID:      fmt.Sprintf("S%04d", i),
				LineCode:    "R1",
				DirectionID: 0,
				Label:       "R1-100-PLATF.(3)",
			}
		}
		p.notePlatforms(vehicles, time.Unix(1_800_000_000, 0))
		drained := p.takeRailPlatforms()
		if len(drained) != rtMaxPendingPlatforms {
			t.Fatalf("drained len = %d, want %d", len(drained), rtMaxPendingPlatforms)
		}
		wantFirst := fmt.Sprintf("S%04d", extra)
		wantLast := fmt.Sprintf("S%04d", total-1)
		if drained[0].StopID != wantFirst || drained[len(drained)-1].StopID != wantLast {
			t.Fatalf("truncation range = [%s .. %s], want [%s .. %s]",
				drained[0].StopID, drained[len(drained)-1].StopID, wantFirst, wantLast)
		}
		if rem := p.takeRailPlatforms(); len(rem) != 0 {
			t.Fatalf("queue not emptied after drain: %d remaining", len(rem))
		}
	})
}

func TestWriteRailPlatformsAndRecordGuard(t *testing.T) {
	// Nil conn guard returns cleanly without panicking.
	(&HistoryDB{}).recordRailPlatformLocked(railPlatformSighting{
		AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "1", Dir: 0, Seen: 1_800_000_000,
	})

	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "railplatforms.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	t.Cleanup(func() { h.close() })

	prevPollers := gtfsRtPollers
	t.Cleanup(func() { gtfsRtPollers = prevPollers })

	pRenfe := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	gtfsRtPollers = []*rtPoller{pRenfe, pFGC}

	w := &World{}
	d := &IngestionDaemon{w: w, db: h}

	// Empty queues is a no-op.
	w.mu.Lock()
	d.writeRailPlatforms()
	w.mu.Unlock()
	row, err := h.get(`SELECT COUNT(*) AS n FROM rail_platforms`)
	if err != nil {
		t.Fatalf("count rail_platforms: %v", err)
	}
	if row.Num("n") != 0 {
		t.Fatalf("expected 0 rail_platforms rows after empty batch, got %v", row.Num("n"))
	}

	// Multi-poller persistence.
	t0 := time.Unix(1_800_000_000, 0)
	pRenfe.notePlatforms([]rtVehicle{
		{TripID: "r1", StopID: "79500", LineCode: "R1", DirectionID: 0, Label: "R1-101-PLATF.(2)"},
	}, t0)
	pFGC.notePlatforms([]rtVehicle{
		{TripID: "f1", StopID: "GR", LineCode: "L6", DirectionID: 1, Label: "L6-201-PLATF.(4)"},
	}, t0)

	w.mu.Lock()
	d.writeRailPlatforms()
	w.mu.Unlock()

	if len(pRenfe.takeRailPlatforms()) != 0 || len(pFGC.takeRailPlatforms()) != 0 {
		t.Fatal("poller platform queues were not drained")
	}
	rows, err := h.all(`SELECT agency_id, stop_id, line_code, direction, platform, sightings, last_seen FROM rail_platforms ORDER BY agency_id`)
	if err != nil {
		t.Fatalf("query rail_platforms: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rail_platforms rows = %d, want 2 (%s)", len(rows), toJSON(rows))
	}
	if rows[0].Str("agency_id") != "fgc" || rows[0].Str("platform") != "4" || rows[0].Num("sightings") != 1 {
		t.Errorf("fgc row = %s", toJSON(rows[0]))
	}
	if rows[1].Str("agency_id") != "renfe_rodalies" || rows[1].Str("platform") != "2" || rows[1].Num("sightings") != 1 {
		t.Errorf("renfe row = %s", toJSON(rows[1]))
	}

	// Upsert sighting increment with a later Seen timestamp.
	t1 := t0.Add(10 * time.Minute)
	pRenfe.notePlatforms([]rtVehicle{
		{TripID: "r2", StopID: "79500", LineCode: "R1", DirectionID: 0, Label: "R1-102-PLATF.(2)"},
	}, t1)
	w.mu.Lock()
	d.writeRailPlatforms()
	w.mu.Unlock()

	updated, err := h.get(`SELECT sightings, last_seen FROM rail_platforms WHERE agency_id = 'renfe_rodalies' AND stop_id = '79500' AND platform = '2'`)
	if err != nil {
		t.Fatalf("query updated rail_platforms: %v", err)
	}
	if updated.Num("sightings") != 2 || updated.Num("last_seen") != float64(t1.Unix()*1000) {
		t.Errorf("upserted row = %s, want sightings=2 last_seen=%d", toJSON(updated), t1.Unix()*1000)
	}

	var logBuf bytes.Buffer
	prevLogOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLogOut) })

	// Upsert SQL error path via injected trigger.
	if err := h.exec(`CREATE TRIGGER fail_rail_plat BEFORE INSERT ON rail_platforms WHEN NEW.stop_id = 'ERR_STOP' BEGIN SELECT RAISE(ABORT, 'injected platform error'); END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	pRenfe.notePlatforms([]rtVehicle{
		{TripID: "r_err_upsert", StopID: "ERR_STOP", LineCode: "R1", DirectionID: 0, Label: "R1-999-PLATF.(9)"},
	}, t1)
	w.mu.Lock()
	d.writeRailPlatforms()
	w.mu.Unlock()
	if !strings.Contains(logBuf.String(), "[RailPlatforms] upsert renfe_rodalies/ERR_STOP:") {
		t.Errorf("expected upsert error log, got: %q", logBuf.String())
	}

	// Batch transaction error path via closed DB.
	logBuf.Reset()
	h.close()
	pRenfe.notePlatforms([]rtVehicle{
		{TripID: "r_err_tx", StopID: "79502", LineCode: "R1", DirectionID: 0, Label: "R1-998-PLATF.(5)"},
	}, t1)
	w.mu.Lock()
	d.writeRailPlatforms()
	w.mu.Unlock()
	if !strings.Contains(logBuf.String(), "[RailPlatforms] write batch:") {
		t.Errorf("expected write batch error log, got: %q", logBuf.String())
	}
}

func TestWorkerUsualPlatformsFor(t *testing.T) {
	ctx := context.Background()

	// Nil db returns an empty object.
	nilWorker := &Worker{db: nil}
	empty := nilWorker.usualPlatformsFor(ctx, "renfe_rodalies", "79500", "R1")
	if len(empty.Keys()) != 0 {
		t.Fatalf("nil db usualPlatformsFor = %s, want empty", toJSON(empty))
	}

	// Populated db returns qualifying directions ("-1", "0", "1") and omits others.
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "worker_platforms.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	t.Cleanup(func() { h.close() })

	now := nowMs() / 1000
	if err := h.withTx(func() error {
		for i := 0; i < 6; i++ {
			h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "1", Dir: 0, Seen: now})
			h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "3", Dir: -1, Seen: now})
		}
		// Direction 1 has a 3-vs-3 tie (50% < 60% threshold) and must be omitted.
		for i := 0; i < 3; i++ {
			h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "2", Dir: 1, Seen: now})
			h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "4", Dir: 1, Seen: now})
		}
		return nil
	}); err != nil {
		t.Fatalf("seed rail_platforms: %v", err)
	}

	k := &Worker{db: h}
	got := k.usualPlatformsFor(ctx, "renfe_rodalies", "79500", "R1")
	if got.Get("0") != "1" || got.Get("-1") != "3" || got.Has("1") {
		t.Fatalf("usualPlatformsFor = %s, want {\"-1\":\"3\",\"0\":\"1\"}", toJSON(got))
	}
}
