package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestPruneBigTablesInBatches prunes both history tables across operators and
// vehicles: only expired rows go, at most batchSize at a time.
func TestPruneBigTablesInBatches(t *testing.T) {
	const n, batch = 100, 7
	cutoff := float64(nowMs())
	for _, spec := range []struct {
		view, table, tsCol, insert string
	}{
		{"delay_logs", "delays", "timestamp", `INSERT INTO delay_logs (vehicle_id, agency_id, line_id, line_code, stop_name, delay_mins, timestamp)
			VALUES (?, ?, '1', 'L1', 'Rodalies', 2, ?)`},
		{"stop_visits", "visits", "last_ts", `INSERT INTO stop_visits (vehicle_id, agency_id, line_code, stop_name, first_ts, last_ts, delay_mins, sample_count)
			VALUES (?, ?, 'L1', 'Rodalies', 0, ?, 2, 1)`},
	} {
		t.Run(spec.view, func(t *testing.T) {
			h := newTestHistoryDB(t)
			var keep []string
			expired := 0
			for i := range n {
				// Every third row is recent, one of them exactly at the cutoff.
				ts := cutoff - float64(1000+i)
				if i%3 == 0 {
					ts = cutoff + float64(i)
				}
				veh := fmt.Sprintf("v%d", i%9)
				if _, err := h.run(spec.insert, veh, []string{"mataro", "renfe_rodalies", "fgc"}[i%3%2+i%2], ts); err != nil {
					t.Fatalf("seed: %v", err)
				}
				if ts >= cutoff {
					keep = append(keep, fmt.Sprintf("%s@%.0f", veh, ts))
				} else {
					expired++
				}
			}
			batches := 0
			h.onQuery = func(q string) {
				if strings.Contains(q, "DELETE FROM "+spec.table+" ") {
					batches++
				}
			}
			deleted, err := h.pruneTableBatched(spec.view, spec.tsCol, cutoff, batch)
			h.onQuery = nil
			if err != nil || deleted != float64(expired) {
				t.Fatalf("pruned %v rows (err %v), want %d", deleted, err, expired)
			}
			if want := expired/batch + 1; batches != want {
				t.Errorf("batches = %d, want %d", batches, want)
			}
			rows, err := h.all("SELECT vehicle_id AS v, " + spec.tsCol + " AS ts FROM " + spec.view)
			if err != nil {
				t.Fatalf("read back: %v", err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, fmt.Sprintf("%s@%.0f", r.Str("v"), r.Num("ts")))
			}
			slices.Sort(got)
			slices.Sort(keep)
			if !slices.Equal(got, keep) {
				t.Errorf("remaining rows differ: %d, want %d", len(got), len(keep))
			}
			again, err := h.pruneTableBatched(spec.view, spec.tsCol, cutoff, batch)
			if err != nil || again != 0 {
				t.Errorf("second prune deleted %v (err %v), want 0", again, err)
			}
		})
	}
}
