package main

import (
	"math/rand"
	"slices"
	"testing"
)

// The newest rows are the first n of the whole list sorted newest first, ties
// by the higher id, whatever order the rows come in.
func TestNewestRowsKeepsTheNewest(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for _, c := range []struct{ rows, n int }{{0, 5}, {4, 5}, {5, 5}, {6, 5}, {40, 1}, {5000, 1200}, {9000, 3001}} {
		var all []incRow
		s := newestIncRows(c.n)
		for i := range c.rows {
			d := delayRow{id: int64(i), ts: float64(rnd.Intn(1 + c.rows/3)), vehicle: int64(i % 7), vehicleID: string(rune('a' + i%7))}
			s.add(&d)
			all = append(all, incRow{id: d.id, ts: d.ts})
		}
		slices.SortFunc(all, func(a, b incRow) int {
			if a.before(&b) {
				return -1
			}
			return 1
		})
		got := s.sorted()
		if want := all[:min(c.n, c.rows)]; len(got) != len(want) {
			t.Fatalf("%d of %d rows: got %d", c.n, c.rows, len(got))
		} else {
			for i := range want {
				if got[i].id != want[i].id || s.vehicles[got[i].vehicle] != string(rune('a'+want[i].id%7)) {
					t.Fatalf("%d of %d rows: row %d is %d, want %d", c.n, c.rows, i, got[i].id, want[i].id)
				}
			}
		}
	}
}
