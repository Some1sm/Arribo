package main

import (
	"sort"
	"time"
)

// A forecast belongs to a timetable departure at most this early or late.
const (
	forecastMaxEarlySec = 5 * 60
	forecastMaxLateSec  = 25 * 60
)

// matchForecasts pairs the predicted arrivals of a stop with its timetable. The
// operator does not say which trip each one is, so each takes the nearest
// departure. Two buses are never the same trip: the closer one keeps it and the
// other has no known delay. The result holds an index into deps, or -1; a zero
// time (nothing predicted) matches nothing.
func matchForecasts(expected []time.Time, deps []railDeparture) []int {
	type pair struct {
		forecast, dep int
		off           int64
	}
	matched := make([]int, len(expected))
	var pairs []pair
	for f, exp := range expected {
		matched[f] = -1
		if exp.IsZero() {
			continue
		}
		nearest := int64(forecastMaxLateSec)
		from := len(pairs)
		for i, d := range deps {
			late := exp.Unix() - d.DepartUnix
			if late < -forecastMaxEarlySec || late > forecastMaxLateSec {
				continue
			}
			off := max(late, -late)
			if off < nearest {
				nearest = off
				pairs = pairs[:from]
			}
			if off == nearest && off < forecastMaxLateSec {
				pairs = append(pairs, pair{f, i, off})
			}
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool { return pairs[a].off < pairs[b].off })
	taken := map[int]bool{}
	for _, p := range pairs {
		if matched[p.forecast] < 0 && !taken[p.dep] {
			matched[p.forecast] = p.dep
			taken[p.dep] = true
		}
	}
	return matched
}
