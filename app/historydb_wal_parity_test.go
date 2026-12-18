package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func anchorServiceDaytimeMs(t testing.TB) float64 {
	t.Helper()
	dataDir := filepath.Join("..", "src", "data")
	if err := loadSchedules(filepath.Join(dataDir, "mataro_schedules.seasons.json"), filepath.Join(dataDir, "mataro_schedules.json")); err != nil {
		t.Fatalf("loadSchedules: %v", err)
	}
	now := nowMs()
	nowT := madridTime(now)
	// Pick a daytime service hour strictly before now (same day if >= 11:00,
	// otherwise yesterday at 12:00 unless today is the 1st of the month, in
	// which case use today 09:00 or 2 minutes before now if in service).
	cand := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 10, 0, 0, 0, madrid)
	if !cand.Before(nowT.Add(-2 * time.Minute)) {
		if nowT.Day() > 1 {
			cand = time.Date(nowT.Year(), nowT.Month(), nowT.Day()-1, 12, 0, 0, 0, madrid)
		} else {
			cand = nowT.Add(-5 * time.Minute)
		}
	}
	return float64(cand.UnixMilli())
}

func TestWithDeferredTxReentrantAndSnapshotIsolation(t *testing.T) {
	h := newTestHistoryDB(t)
	ts := anchorServiceDaytimeMs(t)

	if _, err := h.run(`
		INSERT INTO stop_visits
		(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
		VALUES ('2601', 'L1', '0', 'Pl. Tereses', ?, ?, 1, 1, 1, 'live', 'mataro', 'bus')`,
		ts-1000, ts,
	); err != nil {
		t.Fatalf("seed stop_visits: %v", err)
	}

	r, err := h.acquireReader()
	if err != nil {
		t.Fatalf("acquireReader: %v", err)
	}
	defer r.close()

	// 1) Nested withDeferredTx joins the outer WAL read snapshot without error.
	err = r.withDeferredTx(func() error {
		c1, err := r.get("SELECT COUNT(*) AS n FROM stop_visits")
		if err != nil {
			return err
		}
		if c1.Num("n") != 1 {
			t.Fatalf("initial count = %v, want 1", c1.Num("n"))
		}

		// Concurrent writer commits a new row while outer deferred tx is active.
		if _, err := h.run(`
			INSERT INTO stop_visits
			(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
			VALUES ('2602', 'L1', '0', 'Cotxeres Mataró', ?, ?, 40, 1, 1, 'live', 'mataro', 'bus')`,
			ts-500, ts+1000,
		); err != nil {
			return err
		}

		// Nested withDeferredTx must succeed and still see the outer WAL snapshot (1 row).
		return r.withDeferredTx(func() error {
			c2, err := r.get("SELECT COUNT(*) AS n FROM stop_visits")
			if err != nil {
				return err
			}
			if c2.Num("n") != 1 {
				t.Fatalf("nested tx saw %v rows, want 1 (WAL snapshot broken)", c2.Num("n"))
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("outer withDeferredTx: %v", err)
	}
	if r.inDeferredTx {
		t.Fatal("inDeferredTx remained true after commit")
	}

	// After commit, a fresh read sees both rows.
	cAfter, err := r.get("SELECT COUNT(*) AS n FROM stop_visits")
	if err != nil {
		t.Fatalf("post-commit count: %v", err)
	}
	if cAfter.Num("n") != 2 {
		t.Fatalf("post-commit count = %v, want 2", cAfter.Num("n"))
	}

	// 2) Error inside nested withDeferredTx rolls back outer tx and resets inDeferredTx.
	sentinel := errors.New("nested failure")
	err = r.withDeferredTx(func() error {
		return r.withDeferredTx(func() error {
			return sentinel
		})
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel", err)
	}
	if r.inDeferredTx {
		t.Fatal("inDeferredTx remained true after rollback")
	}
	// Subsequent transaction succeeds cleanly.
	if err := r.withDeferredTx(func() error {
		_, err := r.get("SELECT 1")
		return err
	}); err != nil {
		t.Fatalf("subsequent withDeferredTx failed: %v", err)
	}
}

func TestGetLineDelayStatsAliasParityAndAgencyScoping(t *testing.T) {
	ts := anchorServiceDaytimeMs(t)

	t.Run("stop_visits_alias_parity_excludes_depot_anomaly", func(t *testing.T) {
		h := newTestHistoryDB(t)
		// Normal L1 visit (delay=1) + Cotxeres Mataró depot anomaly on L1 (delay=35).
		if _, err := h.run(`
			INSERT INTO stop_visits
			(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
			VALUES
			  ('2601', 'L1', '0', 'Pl. Tereses', ?, ?, 1, 1, 1, 'live', 'mataro', 'bus'),
			  ('2602', 'L1', '0', 'Cotxeres Mataró', ?, ?, 35, 1, 1, 'live', 'mataro', 'bus')`,
			ts-1000, ts, ts-1000, ts+1000,
		); err != nil {
			t.Fatalf("seed stop_visits: %v", err)
		}

		want := h.getLineDelayStats("L1", 48.0, "1")
		if want.Num("totalVisits") != 1 || want.Num("maxDelayMins") != 1 {
			t.Fatalf("L1 stats = %s, want totalVisits=1 maxDelayMins=1", toJSON(want))
		}
		for _, alias := range []string{"L-1", "l-1", "1", "l1"} {
			got := h.getLineDelayStats(alias, 48.0, "1")
			if got.Num("totalVisits") != want.Num("totalVisits") || got.Num("maxDelayMins") != want.Num("maxDelayMins") {
				t.Fatalf("getLineDelayStats(%q) = %s, want parity with L1 (%s)", alias, toJSON(got), toJSON(want))
			}
		}
	})

	t.Run("delay_logs_by_code_excludes_non_mataro_and_depot", func(t *testing.T) {
		h := newTestHistoryDB(t)
		if _, err := h.run(`
			INSERT INTO delay_logs
			(timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime)
			VALUES
			  (?, '2601', '6', 'L6', 'Mataró Bus', 'mataro', 'Pl. Tereses', 1, 1),
			  (?, '2602', '6', 'L6', 'Mataró Bus', 'mataro', 'Cotxeres Mataró', 35, 1),
			  (?, 'fgc-1', 'L6', 'L6', 'FGC', 'fgc', 'Sarrià', 45, 1)`,
			ts, ts+1000, ts+2000,
		); err != nil {
			t.Fatalf("seed delay_logs: %v", err)
		}
		for _, alias := range []string{"L6", "L-6"} {
			got := h.getLineDelayStats(alias, 48.0, "6")
			if got.Num("totalSamples") != 1 || got.Num("maxDelayMins") != 1 {
				t.Fatalf("getLineDelayStats(%q) = %s, want totalSamples=1 maxDelayMins=1", alias, toJSON(got))
			}
		}
	})

	t.Run("delay_logs_by_id_excludes_non_mataro_and_mataro_anomalies", func(t *testing.T) {
		h := newTestHistoryDB(t)
		if _, err := h.run(`
			INSERT INTO delay_logs
			(timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime)
			VALUES
			  (?, '2601', 'CAT_GEN_3', 'LEGACY_3', 'Mataró Bus', 'mataro', 'Pl. Tereses', 1, 1),
			  (?, '2602', 'CAT_GEN_3', 'LEGACY_3', 'Mataró Bus', 'mataro', 'Cotxeres Mataró', 35, 1),
			  (?, 'fgc-3', 'CAT_GEN_3', 'LEGACY_3', 'FGC', 'fgc', 'Sarrià', 45, 1)`,
			ts, ts+1000, ts+2000,
		); err != nil {
			t.Fatalf("seed delay_logs by id: %v", err)
		}
		for _, alias := range []string{"L3", "L-3"} {
			got := h.getLineDelayStats(alias, 48.0, "cat_gen_3")
			if got.Num("totalSamples") != 1 || got.Num("maxDelayMins") != 1 {
				t.Fatalf("getLineDelayStats(%q, cat_gen_3) = %s, want totalSamples=1 maxDelayMins=1", alias, toJSON(got))
			}
		}
	})
}

func TestConcurrentWALWritesExcludedAfterServiceFilter(t *testing.T) {
	ts := anchorServiceDaytimeMs(t)
	nowT := madridTime(nowMs())
	monthStr := fmt.Sprintf("%04d-%02d", nowT.Year(), int(nowT.Month()))
	// Also test an off-hours timestamp inside the same 48h window / current month.
	offHoursT := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 3, 15, 0, 0, madrid)
	if offHoursT.After(nowT) && nowT.Day() > 1 {
		offHoursT = offHoursT.AddDate(0, 0, -1)
	}
	offHoursTs := float64(offHoursT.UnixMilli())

	seedBase := func(t *testing.T) *HistoryDB {
		t.Helper()
		h := newTestHistoryDB(t)
		if _, err := h.run(`
			INSERT INTO stop_visits
			(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
			VALUES ('2601', 'L1', '0', 'Pl. Tereses', ?, ?, 6, 1, 1, 'live', 'mataro', 'bus')`,
			ts-1000, ts,
		); err != nil {
			t.Fatalf("seed stop_visits: %v", err)
		}
		if _, err := h.run(`
			INSERT INTO delay_logs
			(timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime, direction)
			VALUES (?, '2601', '1', 'L1', 'Mataró Bus', 'mataro', 'Pl. Tereses', 6, 1, '0')`,
			ts,
		); err != nil {
			t.Fatalf("seed delay_logs: %v", err)
		}
		return h
	}

	// Inject both a backdated depot row (ts <= now, tests WAL snapshot) and a
	// fresh off-hours / future-ish row (ts > now, tests <= until + WAL snapshot)
	// immediately after serviceFilter finishes populating temp.excluded_visits.
	installConcurrentInjector := func(t *testing.T, h *HistoryDB) *atomic.Bool {
		t.Helper()
		var injected atomic.Bool
		h.queryHook = func(q string) {
			if injected.Load() {
				return
			}
			// Fires right after serviceFilter clears/populates temp.excluded_visits
			// and right before the downstream stop_visits scan executes.
			if strings.Contains(q, "FROM stop_visits") && strings.Contains(q, "temp.excluded_visits") {
				if injected.CompareAndSwap(false, true) {
					if _, err := h.run(`
						INSERT INTO stop_visits
						(vehicle_id, line_code, direction, stop_name, first_ts, last_ts, delay_mins, sample_count, is_realtime, source, agency_id, mode)
						VALUES
						  ('2699', 'L1', '0', 'Cotxeres Mataró', ?, ?, 40, 1, 1, 'live', 'mataro', 'bus'),
						  ('2698', 'L1', '0', 'Pl. Tereses', ?, ?, 38, 1, 1, 'live', 'mataro', 'bus')`,
						ts-500, ts+500, offHoursTs-500, offHoursTs,
					); err != nil {
						t.Errorf("concurrent stop_visits insert failed: %v", err)
					}
					if _, err := h.run(`
						INSERT INTO delay_logs
						(timestamp, vehicle_id, line_id, line_code, agency, agency_id, stop_name, delay_mins, is_realtime, direction)
						VALUES
						  (?, '2699', '1', 'L1', 'Mataró Bus', 'mataro', 'Cotxeres Mataró', 40, 1, '0'),
						  (?, '2698', '1', 'L1', 'Mataró Bus', 'mataro', 'Pl. Tereses', 38, 1, '0')`,
						ts+500, offHoursTs,
					); err != nil {
						t.Errorf("concurrent delay_logs insert failed: %v", err)
					}
				}
			}
		}
		t.Cleanup(func() { h.queryHook = nil })
		return &injected
	}

	t.Run("journalismReport", func(t *testing.T) {
		h := seedBase(t)
		injected := installConcurrentInjector(t, h)
		rep, err := h.journalismReport(48.0, nil)
		if err != nil {
			t.Fatalf("journalismReport: %v", err)
		}
		if !injected.Load() {
			t.Fatal("concurrent injector did not fire")
		}
		sum := asObj(rep.Get("summary"))
		if sum.Num("totalRecordedArrivals") != 1 || sum.Num("networkMaxDelay") != 6 {
			t.Fatalf("journalismReport leaked concurrent anomaly: %s", toJSON(sum))
		}
	})

	t.Run("monthlyReport", func(t *testing.T) {
		h := seedBase(t)
		injected := installConcurrentInjector(t, h)
		rep, err := h.monthlyReport(monthStr)
		if err != nil {
			t.Fatalf("monthlyReport: %v", err)
		}
		if !injected.Load() {
			t.Fatal("concurrent injector did not fire")
		}
		sum := asObj(rep.Get("summary"))
		if sum.Num("totalVisits") != 1 || sum.Num("maxDelayMins") != 6 {
			t.Fatalf("monthlyReport leaked concurrent anomaly: %s", toJSON(sum))
		}
	})

	t.Run("getLineDelayStats", func(t *testing.T) {
		h := seedBase(t)
		injected := installConcurrentInjector(t, h)
		st := h.getLineDelayStats("L-1", 48.0, "1")
		if !injected.Load() {
			t.Fatal("concurrent injector did not fire")
		}
		if st.Num("totalVisits") != 1 || st.Num("maxDelayMins") != 6 {
			t.Fatalf("getLineDelayStats leaked concurrent anomaly: %s", toJSON(st))
		}
	})

	t.Run("delayIncidents", func(t *testing.T) {
		h := seedBase(t)
		injected := installConcurrentInjector(t, h)
		res, err := h.delayIncidents("L1", 48.0, 20.0, 5.0)
		if err != nil {
			t.Fatalf("delayIncidents: %v", err)
		}
		if !injected.Load() {
			t.Fatal("concurrent injector did not fire")
		}
		sum := asObj(res.Get("summary"))
		if sum.Num("totalRecordedIncidents") != 1 || sum.Num("maxDelayMins") != 6 || sum.Str("worstStop") != "Pl. Tereses" || sum.Num("worstStopCount") != 1 {
			t.Fatalf("delayIncidents leaked concurrent anomaly: %s", toJSON(sum))
		}
	})
}
