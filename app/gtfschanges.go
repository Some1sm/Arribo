package main

// What a timetable file says of changing inside its stations: transfers.txt (the
// least time between two stops) and pathways.txt (the corridors, stairs and lifts
// between entrances and platforms). The import keeps one row for each pair of
// stops, for the planner (journeylinks.go).

import (
	"archive/zip"
	"cmp"
	"context"
	"database/sql"
	"math"
	"slices"
)

const (
	// changeMaxSec is the longest time to change a file can be right about.
	changeMaxSec = 1800
	// pathLiftSec is for a lift whose time is not given.
	pathLiftSec = 60
	pathWalkMPS = 1.1
	pathStairs  = 1.5 // steps a second
)

type stopChange struct{ from, to string }

type stopChangeSay struct {
	sec      int64 // -1: one cannot change there
	stepFree int   // as GTFS has it: 0 not known, 1 yes, 2 no
}

// stationPath is one corridor, stair or lift.
type stationPath struct {
	to   string
	sec  float64
	step bool // one has to take steps
}

type stationPlace struct {
	lat, lon float64
	platform bool
}

type stationPlaces map[string]stationPlace

// wheelchairOf is GTFS's 1 (yes) or 2 (no), and nothing when the file does not say.
func wheelchairOf(s string) any {
	switch s {
	case "1":
		return 1
	case "2":
		return 2
	}
	return nil
}

// readStopChanges reads both files. transfers.txt, meant for travellers, wins.
func readStopChanges(ctx context.Context, transfers, pathways *zip.File, budget *gtfsReadBudget, places stationPlaces) (map[stopChange]stopChangeSay, error) {
	out := map[stopChange]stopChangeSay{}
	paths := map[string][]stationPath{}
	if err := eachCSV(ctx, pathways, budget, func(r *csvRow) error {
		from, to := r.get("from_stop_id"), r.get("to_stop_id")
		if from == "" || to == "" {
			return nil
		}
		mode, _ := parseInt(r.get("pathway_mode"))
		p := stationPath{to: to, step: mode == 2 || mode == 4}
		sec, timed := parseFloat(r.get("traversal_time"))
		length, measured := parseFloat(r.get("length"))
		steps, _ := parseInt(r.get("stair_count"))
		switch {
		case timed && sec >= 0:
			p.sec = sec
		case mode == 5:
			p.sec = pathLiftSec
		case measured && length > 0:
			p.sec = length / pathWalkMPS
		case steps != 0:
			p.sec = math.Abs(float64(steps)) / pathStairs
		default:
			a, okA := places[from]
			b, okB := places[to]
			if okA && okB {
				p.sec = distM(a.lat, a.lon, b.lat, b.lon) * railWalkDetour / pathWalkMPS
			}
		}
		paths[from] = append(paths[from], p)
		if both, _ := parseInt(r.get("is_bidirectional")); both == 1 {
			back := p
			back.to = from
			paths[to] = append(paths[to], back)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for from := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !places[from].platform {
			continue
		}
		quick, level := quickestPaths(paths, from, true), quickestPaths(paths, from, false)
		for to, sec := range quick {
			if to == from || !places[to].platform || sec > changeMaxSec {
				continue
			}
			say := stopChangeSay{sec: int64(math.Ceil(sec)), stepFree: 2}
			if _, ok := level[to]; ok {
				say.stepFree = 1
			}
			out[stopChange{from, to}] = say
		}
	}
	err := eachCSV(ctx, transfers, budget, func(r *csvRow) error {
		from, to := r.get("from_stop_id"), r.get("to_stop_id")
		if from == "" || to == "" || r.get("from_route_id")+r.get("to_route_id")+r.get("from_trip_id")+r.get("to_trip_id") != "" {
			return nil // of two lines only
		}
		kind, _ := parseInt(r.get("transfer_type"))
		sec, ok := parseInt(r.get("min_transfer_time"))
		say := out[stopChange{from, to}]
		switch {
		case kind == 3:
			say.sec = -1
		case kind == 2 && ok && sec > 0 && sec <= changeMaxSec:
			say.sec = int64(sec)
		default:
			return nil
		}
		out[stopChange{from, to}] = say
		return nil
	})
	return out, err
}

// quickestPaths is how long it takes to every place of a station, with or without steps.
func quickestPaths(paths map[string][]stationPath, from string, steps bool) map[string]float64 {
	done := map[string]float64{}
	open := map[string]float64{from: 0}
	for len(open) > 0 {
		at, best := "", math.Inf(1)
		for k, sec := range open {
			if sec < best || sec == best && k < at {
				at, best = k, sec
			}
		}
		delete(open, at)
		done[at] = best
		for _, p := range paths[at] {
			if _, seen := done[p.to]; seen || p.step && !steps {
				continue
			}
			if old, ok := open[p.to]; !ok || best+p.sec < old {
				open[p.to] = best + p.sec
			}
		}
	}
	return done
}

func writeStopChanges(ctx context.Context, tx *sql.Tx, changes map[stopChange]stopChangeSay, kept idSet) (int, error) {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO changes (from_stop_id, to_stop_id, sec, stepfree) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	keys := make([]stopChange, 0, len(changes))
	for k := range changes {
		if kept.has(k.from) && kept.has(k.to) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b stopChange) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to)) })
	for _, k := range keys {
		if _, err := stmt.ExecContext(ctx, k.from, k.to, changes[k].sec, changes[k].stepFree); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}
