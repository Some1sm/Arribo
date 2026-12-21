package main

import (
	"database/sql"
	"math/rand"
	"sort"
	"testing"
)

// bruteEpisodes is the former SQL definition: per key, sort the timestamps and
// count rows with no predecessor or a gap to the predecessor > episodeGapMs.
func bruteEpisodes(byKey map[string][]float64) int {
	total := 0
	for _, ts := range byKey {
		s := append([]float64(nil), ts...)
		sort.Float64s(s)
		for i, t := range s {
			if i == 0 || t-s[i-1] > float64(episodeGapMs) {
				total++
			}
		}
	}
	return total
}

// TestDelayDataQualityAccEpisodesAnyOrder feeds the accumulator the same
// samples ascending, descending and shuffled: distinctEpisodes must equal the
// sorted LAG count each time, including the case that broke a reduced-state
// tracker (a late sample bridging runs that closed earlier).
func TestDelayDataQualityAccEpisodesAnyOrder(t *testing.T) {
	const min = 60 * 1000.0
	ns := func(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
	prov := ns("12:00")

	// Regression: runs at 0, 10 and 20 min; 5 min arrives last and joins 0 and 10.
	var acc delayDataQualityAcc
	for _, ts := range []float64{0, 10 * min, 20 * min, 5 * min} {
		acc.add(ns("L1"), ns("Stop"), ns("2601"), ts, prov, prov)
	}
	if got := acc.distinctEpisodes(); got != 2 {
		t.Fatalf("bridging late sample: distinctEpisodes = %d, want 2", got)
	}

	rng := rand.New(rand.NewSource(7))
	for iter := 0; iter < 300; iter++ {
		type row struct {
			line, veh, stop string
			ts              float64
		}
		var rows []row
		n := 1 + rng.Intn(60)
		for i := 0; i < n; i++ {
			veh := ""
			if rng.Intn(4) > 0 {
				veh = []string{"2601", "2602", "2603"}[rng.Intn(3)]
			}
			// Gaps straddle the 5-minute boundary, exact boundary included.
			ts := float64(rng.Intn(240)) * 30 * 1000
			rows = append(rows, row{line: []string{"L1", "L2"}[rng.Intn(2)], veh: veh, stop: []string{"A", "B"}[rng.Intn(2)], ts: ts})
		}
		byKey := map[string][]float64{}
		for _, r := range rows {
			k := r.line + "|veh:" + r.veh
			if r.veh == "" {
				k = r.line + "|__novehicle__:" + r.stop
			}
			byKey[k] = append(byKey[k], r.ts)
		}
		want := bruteEpisodes(byKey)
		for _, order := range []string{"asc", "desc", "shuffle"} {
			rs := append([]row(nil), rows...)
			switch order {
			case "asc":
				sort.SliceStable(rs, func(i, j int) bool { return rs[i].ts < rs[j].ts })
			case "desc":
				sort.SliceStable(rs, func(i, j int) bool { return rs[i].ts > rs[j].ts })
			default:
				rng.Shuffle(len(rs), func(i, j int) { rs[i], rs[j] = rs[j], rs[i] })
			}
			var a delayDataQualityAcc
			for _, r := range rs {
				a.add(ns(r.line), ns(r.stop), ns(r.veh), r.ts, prov, prov)
			}
			if got := a.distinctEpisodes(); got != want {
				t.Fatalf("iter %d order %s: distinctEpisodes = %d, want %d", iter, order, got, want)
			}
			if a.totalRawRows != len(rows) {
				t.Fatalf("iter %d: totalRawRows = %d, want %d", iter, a.totalRawRows, len(rows))
			}
		}
	}
}
