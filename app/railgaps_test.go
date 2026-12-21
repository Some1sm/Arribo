package main

import (
	"bytes"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"testing"
)

// TestRailGapsDetected: a Rodalies train missing for longer than the
// operator's staleness bound is a loss; the same pause on FGC (whose bound
// is longer) is not; another train reporting meanwhile makes it not
// feed-wide.
func TestRailGapsDetected(t *testing.T) {
	base := int64(1_800_000_000)
	train := func(trip string, at int64, lat float64) rtVehicle {
		return rtVehicle{TripID: trip, LineCode: "R1", StopName: "Mataró", Lat: lat, Lon: 2.4, ObservedAt: at, DirectionID: 0}
	}
	renfe := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
	renfe.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("t77001", base, 41.50), train("t77002", base, 41.30)}})
	renfe.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("t77002", base+100, 41.31)}}) // t77001 missing
	renfe.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("t77001", base+200, 41.52), train("t77002", base+200, 41.32)}})
	gaps := renfe.takeRailGaps()
	if len(gaps) != 1 {
		t.Fatalf("gaps: %d", len(gaps))
	}
	g := gaps[0]
	if g.Get("vehicleId") != "t77001" || g.Get("gapSec") != 200.0 || g.Get("agencyId") != "renfe_rodalies" || g.Get("mode") != "rail" || g.Get("feedWide") != false {
		t.Errorf("gap: %s", toJSON(g))
	}

	fgc := &rtPoller{src: rtSource{AgencyID: "fgc"}}
	fgc.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("f1", base, 41.40)}})
	fgc.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("f1", base+200, 41.41)}})
	if n := len(fgc.takeRailGaps()); n != 0 {
		t.Errorf("FGC 200 s pause recorded as a loss (%d)", n)
	}
	fgc.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{train("f1", base+600, 41.42)}})
	if g := fgc.takeRailGaps(); len(g) != 1 || g[0].Get("feedWide") != true {
		t.Errorf("FGC 400 s loss, alone on the feed: %s", toJSON(g))
	}
}

// TestGapReadersPerOperator: the gap views read one operator: Mataró's
// buses by default, a train operator when asked; a shared line code (L6)
// does not mix them.
func TestGapReadersPerOperator(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
	now := float64(nowMs())
	gap := func(agency, mode, vehicle string, lat float64) {
		h.recordGpsGap(O("vehicleId", vehicle, "lineCode", "L6", "lostTs", now-3600000, "regainedTs", now-3500000, "gapSec", 100.0,
			"lostLat", lat, "lostLon", 2.44, "regainedLat", lat+0.001, "regainedLon", 2.44, "stopName", "X", "agencyId", agency, "mode", mode))
	}
	gap("mataro", "bus", "1234", 41.54)
	gap("fgc", "rail", "trip9", 41.40)
	count := func(o *Obj) float64 {
		gs, _ := o.Get("gaps").([]any)
		return float64(len(gs))
	}
	bus := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L6", now: now})
	rail := h.getGpsGapHotspots(gapOpts{days: 7.0, lineCode: "L6", now: now, agency: "fgc"})
	if count(bus) != 1 || count(rail) != 1 {
		t.Fatalf("bus %v, fgc %v: %s / %s", count(bus), count(rail), toJSON(bus.Get("gaps")), toJSON(rail.Get("gaps")))
	}
	if field(bus.Get("gaps").([]any)[0], "vehicleId") != "1234" || field(rail.Get("gaps").([]any)[0], "vehicleId") != "trip9" {
		t.Errorf("mixed: %s / %s", toJSON(bus.Get("gaps")), toJSON(rail.Get("gaps")))
	}
}

func TestNoteGapsEdgeCasesAndCap(t *testing.T) {
	base := int64(1_800_000_000)

	t.Run("nil snapshot, VehicleID fallback, zero coords, and timestamp fallbacks", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies"}}
		// Nil snapshot is a no-op and does not initialize detector or queue.
		p.noteGaps(nil)
		if got := p.takeRailGaps(); len(got) != 0 {
			t.Fatalf("nil snapshot queued %d gaps, want 0", len(got))
		}

		// Initial poll:
		// - empty TripID + VehicleID -> skipped
		// - zero Lat & Lon -> skipped
		// - empty TripID with VehicleID fallback, ObservedAt==0 -> uses snap.FeedTimestamp
		// - Feed=="ld" with ObservedAt==0 and FeedTS>0 -> uses v.FeedTS
		p.noteGaps(&rtSnapshot{
			FeedTimestamp: uint64(base),
			Vehicles: []rtVehicle{
				{LineCode: "R1", Lat: 41.50, Lon: 2.40, ObservedAt: base},                                                           // no key -> skip
				{TripID: "zero_coord", LineCode: "R1", Lat: 0, Lon: 0, ObservedAt: base},                                            // (0,0) -> skip
				{VehicleID: "veh_101", LineCode: "R2", StopName: "Sants", Lat: 41.38, Lon: 2.14},                                    // ObservedAt==0 -> FeedTimestamp
				{TripID: "ld_1", LineCode: "AVE", StopName: "Girona", Lat: 41.98, Lon: 2.82, Feed: "ld", FeedTS: uint64(base + 10)}, // Feed=="ld" -> FeedTS
			},
		})
		// Second poll after staleness bound (180s for renfe_rodalies):
		p.noteGaps(&rtSnapshot{
			FeedTimestamp: uint64(base + 220),
			Vehicles: []rtVehicle{
				{TripID: "zero_coord", LineCode: "R1", Lat: 0, Lon: 0, ObservedAt: base + 220},
				{VehicleID: "veh_101", LineCode: "R2", StopName: "Clot", Lat: 41.41, Lon: 2.19},
				{TripID: "ld_1", LineCode: "AVE", StopName: "Figueres", Lat: 42.26, Lon: 2.94, Feed: "ld", FeedTS: uint64(base + 250)},
			},
		})
		gaps := p.takeRailGaps()
		if len(gaps) != 2 {
			t.Fatalf("gaps len = %d, want 2: %s", len(gaps), toJSON(gaps))
		}
		byVeh := map[string]*Obj{}
		for _, g := range gaps {
			byVeh[g.Str("vehicleId")] = g
		}
		if g := byVeh["veh_101"]; g == nil || g.Get("gapSec") != 220.0 || g.Get("agencyId") != "renfe_rodalies" || g.Get("mode") != "rail" {
			t.Errorf("veh_101 gap = %s, want gapSec=220", toJSON(g))
		}
		if g := byVeh["ld_1"]; g == nil || g.Get("gapSec") != 240.0 || g.Get("agencyId") != "renfe_rodalies" {
			t.Errorf("ld_1 gap = %s, want gapSec=240 (FeedTS fallback)", toJSON(g))
		}
	})

	t.Run("pending queue truncates oldest beyond rtMaxPendingGaps", func(t *testing.T) {
		p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail"}}
		const extra = 7
		total := rtMaxPendingGaps + extra
		first := make([]rtVehicle, total)
		second := make([]rtVehicle, total)
		for i := 0; i < total; i++ {
			id := fmt.Sprintf("t_%04d", i)
			first[i] = rtVehicle{TripID: id, LineCode: "R1", StopName: "Mataró", Lat: 41.50, Lon: 2.40, ObservedAt: base, DirectionID: 0}
			second[i] = rtVehicle{TripID: id, LineCode: "R1", StopName: "Vilassar", Lat: 41.51, Lon: 2.41, ObservedAt: base + 200, DirectionID: 0}
		}
		p.noteGaps(&rtSnapshot{Vehicles: first})
		p.noteGaps(&rtSnapshot{Vehicles: second})
		drained := p.takeRailGaps()
		if len(drained) != rtMaxPendingGaps {
			t.Fatalf("drained len = %d, want %d", len(drained), rtMaxPendingGaps)
		}
		wantFirst := fmt.Sprintf("t_%04d", extra)
		wantLast := fmt.Sprintf("t_%04d", total-1)
		if drained[0].Str("vehicleId") != wantFirst || drained[len(drained)-1].Str("vehicleId") != wantLast {
			t.Fatalf("truncation range = [%s .. %s], want [%s .. %s]",
				drained[0].Str("vehicleId"), drained[len(drained)-1].Str("vehicleId"), wantFirst, wantLast)
		}
		if rem := p.takeRailGaps(); len(rem) != 0 {
			t.Fatalf("queue not emptied after drain: %d remaining", len(rem))
		}
	})
}

func TestWriteRailGaps(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "railgaps.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)

	pRenfe := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail"}}
	pFGC := &rtPoller{src: rtSource{AgencyID: "fgc", Mode: "rail"}}
	pollers := []*rtPoller{pRenfe, pFGC}
	prevPollers := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(prevPollers) })

	w := &World{}
	d := &IngestionDaemon{w: w, db: h}

	// Empty queues across pollers is a no-op.
	w.mu.Lock()
	d.writeRailGaps()
	w.mu.Unlock()
	row, err := h.get(`SELECT COUNT(*) AS n FROM gps_gaps`)
	if err != nil {
		t.Fatalf("count gps_gaps: %v", err)
	}
	if row.Num("n") != 0 {
		t.Fatalf("expected 0 gps_gaps after empty batch, got %v", row.Num("n"))
	}

	// Queue gaps on both pollers and verify multi-poller batch persistence.
	base := int64(1_800_000_000)
	pRenfe.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{
		{TripID: "r_trip_1", LineCode: "R1", StopName: "Mataró", Lat: 41.53, Lon: 2.44, ObservedAt: base, DirectionID: 0},
	}})
	pRenfe.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{
		{TripID: "r_trip_1", LineCode: "R1", StopName: "Premià", Lat: 41.49, Lon: 2.36, ObservedAt: base + 210, DirectionID: 0},
	}})
	pFGC.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{
		{TripID: "f_trip_1", LineCode: "L6", StopName: "Gràcia", Lat: 41.40, Lon: 2.15, ObservedAt: base, DirectionID: 1},
	}})
	pFGC.noteGaps(&rtSnapshot{Vehicles: []rtVehicle{
		{TripID: "f_trip_1", LineCode: "L6", StopName: "Sarrià", Lat: 41.39, Lon: 2.12, ObservedAt: base + 360, DirectionID: 1},
	}})

	w.mu.Lock()
	d.writeRailGaps()
	w.mu.Unlock()

	if len(pRenfe.takeRailGaps()) != 0 || len(pFGC.takeRailGaps()) != 0 {
		t.Fatal("poller gap queues were not drained")
	}
	rows, err := h.all(`SELECT agency_id, mode, vehicle_id, line_code, gap_sec FROM gps_gaps ORDER BY agency_id`)
	if err != nil {
		t.Fatalf("query gps_gaps: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("gps_gaps rows = %d, want 2 (%s)", len(rows), toJSON(rows))
	}
	if rows[0].Str("agency_id") != "fgc" || rows[0].Str("vehicle_id") != "f_trip_1" || rows[0].Num("gap_sec") != 360 {
		t.Errorf("fgc row = %s", toJSON(rows[0]))
	}
	if rows[1].Str("agency_id") != "renfe_rodalies" || rows[1].Str("vehicle_id") != "r_trip_1" || rows[1].Num("gap_sec") != 210 {
		t.Errorf("renfe row = %s", toJSON(rows[1]))
	}

	// Closed DB triggers withTx error logging in writeRailGaps.
	h.close()
	pRenfe.mu.Lock()
	pRenfe.pendingGaps = []*Obj{O("vehicleId", "r_err", "lineCode", "R1", "lostTs", float64(base*1000), "regainedTs", float64((base+200)*1000), "gapSec", 200.0, "agencyId", "renfe_rodalies", "mode", "rail")}
	pRenfe.mu.Unlock()

	var logBuf bytes.Buffer
	prevLogOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevLogOut) })

	w.mu.Lock()
	d.writeRailGaps()
	w.mu.Unlock()

	if !strings.Contains(logBuf.String(), "[RailGaps] write batch:") {
		t.Errorf("expected write batch error log, got: %q", logBuf.String())
	}
}
