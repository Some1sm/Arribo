package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRailCancellationsStoredAndCounted(t *testing.T) {
	data := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(data, "mataro_schedules.seasons.json"), filepath.Join(data, "mataro_schedules.json")); err != nil {
		t.Fatalf("schedules: %v", err)
	}
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "h.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("init")
	}
	defer h.close()
	now := nowMs() / 1000
	c := railCancel{AgencyID: "renfe_rodalies", TripID: "t1", ServiceDate: "20261123", Line: "R1", Headsign: "Mataró", Start: now - 600, Seen: now - 900}
	c2 := c
	c2.Seen = now - 300 // seen again: same row, later last_seen
	if err := h.withTx(func() error {
		h.recordRailCancelLocked(c)
		h.recordRailCancelLocked(c2)
		h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "t2", ServiceDate: "20261123", Line: "R4", Start: now - 1200, Seen: now})
		h.recordRailCancelLocked(railCancel{AgencyID: "fgc", TripID: "f1", ServiceDate: "20261123", Line: "S1", Start: now - 60, Seen: now})
		h.recordRailCancelLocked(railCancel{AgencyID: "renfe_rodalies", TripID: "old", ServiceDate: "20261101", Line: "R1", Start: now - 30*86400, Seen: now - 30*86400})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	total, byLine := h.railCancelCounts("renfe_rodalies", float64((now-86400)*1000), float64(now*1000))
	if total != 2 || byLine["R1"] != 1 || byLine["R4"] != 1 {
		t.Fatalf("counts: %v %v", total, byLine)
	}
	row, _ := h.get(`SELECT COUNT(*) AS n, MAX(last_seen) AS ls FROM rail_cancellations WHERE trip_id = 't1'`)
	if row.Num("n") != 1 || int64(row.Num("ls")) != (now-300)*1000 {
		t.Errorf("upsert: %s", toJSON(row))
	}
	// The report carries the totals, and a line with only cancellations.
	rep, err := h.getOperatorReport(24, nil)
	if err != nil {
		t.Fatal(err)
	}
	js := string(toJSON(rep))
	if !strings.Contains(js, `"cancelled":2`) || !strings.Contains(js, `"line":"R4","visits":0`) || !strings.Contains(js, `"cancelled":1`) {
		t.Errorf("report: %s", js)
	}
}

func TestCancelForServiceDay(t *testing.T) {
	tt := openRailTestTimetable(t) // trip "long" leaves A at 09:00, every day
	ctx := context.Background()
	at := func(s string) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04", s, madrid)
		return v
	}
	// Seen at 08:30: today's 09:00 departure.
	c, ok := cancelFor(ctx, tt, "fgc", TripDescriptor{TripID: "long"}, at("2026-11-23 08:30"))
	if !ok || c.ServiceDate != "20261123" || c.Line != "L6" || c.Headsign != "Pl. Catalunya" {
		t.Errorf("morning: %+v %v", c, ok)
	}
	// Seen at 23:50: tomorrow's 09:00 is nearer than today's.
	if c, ok := cancelFor(ctx, tt, "fgc", TripDescriptor{TripID: "long"}, at("2026-11-23 23:50")); !ok || c.ServiceDate != "20261124" {
		t.Errorf("late night: %+v %v", c, ok)
	}
	// A start_date in the feed wins.
	if c, ok := cancelFor(ctx, tt, "fgc", TripDescriptor{TripID: "long", StartDate: "20261125"}, at("2026-11-23 08:30")); !ok || c.ServiceDate != "20261125" {
		t.Errorf("start_date: %+v %v", c, ok)
	}
	if _, ok := cancelFor(ctx, tt, "fgc", TripDescriptor{TripID: "nowhere"}, at("2026-11-23 08:30")); ok {
		t.Error("a trip outside the timetable is not kept")
	}
}

func TestQueueAndTakeRailCancels(t *testing.T) {
	p := &rtPoller{}

	// Empty enqueue is a no-op.
	p.queueCancels(nil)
	p.queueCancels([]railCancel{})
	if got := p.takeRailCancels(); len(got) != 0 {
		t.Fatalf("empty queue drained %d items", len(got))
	}

	// Normal enqueue and atomic drain.
	p.queueCancels([]railCancel{
		{AgencyID: "fgc", TripID: "t1", ServiceDate: "20261123", Line: "L6"},
		{AgencyID: "fgc", TripID: "t2", ServiceDate: "20261123", Line: "L6"},
	})
	first := p.takeRailCancels()
	if len(first) != 2 || first[0].TripID != "t1" || first[1].TripID != "t2" {
		t.Fatalf("first drain = %+v", first)
	}
	if second := p.takeRailCancels(); len(second) != 0 {
		t.Fatalf("second drain should be empty, got %d", len(second))
	}

	// Overflow past rtMaxPendingCancels keeps the newest 2000 entries.
	const extra = 50
	overflow := make([]railCancel, rtMaxPendingCancels+extra)
	for i := range overflow {
		overflow[i] = railCancel{
			AgencyID:    "renfe_rodalies",
			TripID:      "trip_" + itoa(i),
			ServiceDate: "20261123",
			Line:        "R1",
		}
	}
	p.queueCancels(overflow)
	drained := p.takeRailCancels()
	if len(drained) != rtMaxPendingCancels {
		t.Fatalf("overflow drain len = %d, want %d", len(drained), rtMaxPendingCancels)
	}
	if drained[0].TripID != "trip_"+itoa(extra) || drained[len(drained)-1].TripID != "trip_"+itoa(rtMaxPendingCancels+extra-1) {
		t.Fatalf("overflow kept wrong range: first=%s last=%s", drained[0].TripID, drained[len(drained)-1].TripID)
	}
	if again := p.takeRailCancels(); len(again) != 0 {
		t.Fatalf("post-overflow drain should be empty, got %d", len(again))
	}
}

func TestWriteRailCancels(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "cancels.db"))
	h := newHistoryDB()
	if !h.init() {
		t.Fatal("history db init failed")
	}
	defer h.close()

	prevPollers := gtfsRtPollers
	t.Cleanup(func() { gtfsRtPollers = prevPollers })

	p := &rtPoller{}
	gtfsRtPollers = []*rtPoller{p}
	w := &World{}
	d := &IngestionDaemon{w: w, db: h}

	// Empty queue is a no-op.
	w.mu.Lock()
	d.writeRailCancels()
	w.mu.Unlock()

	row, _ := h.get(`SELECT COUNT(*) AS n FROM rail_cancellations`)
	if row.Num("n") != 0 {
		t.Fatalf("expected 0 rows after empty batch, got %v", row.Num("n"))
	}

	const baseSec int64 = 1_800_000_000
	p.queueCancels([]railCancel{
		{AgencyID: "renfe_rodalies", TripID: "skip_empty_line", ServiceDate: "20261123", Line: "", Start: baseSec, Seen: baseSec},
		{AgencyID: "renfe_rodalies", TripID: "t1", ServiceDate: "20261123", Line: "R1", Headsign: "Mataró", Start: baseSec + 600, Seen: baseSec + 100},
		{AgencyID: "fgc", TripID: "t2", ServiceDate: "20261123", Line: "L6", Headsign: "Sarrià", Start: baseSec + 900, Seen: baseSec + 200},
	})

	w.mu.Lock()
	d.writeRailCancels()
	w.mu.Unlock()

	if rem := p.takeRailCancels(); len(rem) != 0 {
		t.Fatalf("poller queue not drained: %d remaining", len(rem))
	}
	row, _ = h.get(`SELECT COUNT(*) AS n FROM rail_cancellations`)
	if row.Num("n") != 2 {
		t.Fatalf("expected 2 persisted rows (empty Line skipped), got %v", row.Num("n"))
	}

	// Re-queue t1 with a later Seen timestamp -> ON CONFLICT updates last_seen without duplicating.
	p.queueCancels([]railCancel{
		{AgencyID: "renfe_rodalies", TripID: "t1", ServiceDate: "20261123", Line: "R1", Headsign: "Mataró", Start: baseSec + 600, Seen: baseSec + 500},
	})
	w.mu.Lock()
	d.writeRailCancels()
	w.mu.Unlock()

	row, _ = h.get(`SELECT COUNT(*) AS n, first_seen AS fs, last_seen AS ls FROM rail_cancellations WHERE agency_id = 'renfe_rodalies' AND trip_id = 't1'`)
	if row.Num("n") != 1 {
		t.Fatalf("conflict created duplicate row: %s", toJSON(row))
	}
	if int64(row.Num("fs")) != (baseSec+100)*1000 || int64(row.Num("ls")) != (baseSec+500)*1000 {
		t.Fatalf("unexpected timestamps after conflict update: %s", toJSON(row))
	}
}
