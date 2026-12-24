package main

// The stops of each timetable, and what is read before the first visitor asks.

import (
	"context"
	"slices"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

// railStop is what a ride says of a stop it starts or ends at.
type railStop struct {
	id, name string // the name as the file has it
	key      string // station: the parent stop, or itself
	lat, lon float64
}

// railStops are a timetable's stops, read once for each imported file.
type railStops struct {
	of   *rtTimetable
	all  []railStop // by latitude
	byID map[string]int32
}

// stop is the one with that id; one the file does not describe is its own name.
func (r *railStops) stop(id string) railStop {
	if i, ok := r.byID[id]; ok {
		return r.all[i]
	}
	return railStop{name: id, key: id}
}

var railStopCache sync.Map // agency -> *railStops, replaced with its timetable

func railStopsOf(ctx context.Context, agency string, t *rtTimetable) (*railStops, error) {
	if v, ok := railStopCache.Load(agency); ok && v.(*railStops).of == t {
		return v.(*railStops), nil
	}
	out := &railStops{of: t, byID: map[string]int32{}}
	texts := textsOnce{}
	// Any error is one: half the stops would put the others at the point 0, 0.
	err := eachRow(ctx, t.db, `SELECT stop_id, COALESCE(name, stop_id), COALESCE(NULLIF(parent_station, ''), stop_id),
	    COALESCE(lat, 0), COALESCE(lon, 0)
	  FROM stops ORDER BY lat`, nil, func(w *sqlitec.Row) bool {
		s := railStop{id: texts.of(w.Text(0)), name: texts.of(w.Text(1)), key: texts.of(w.Text(2)), lat: w.Float(3), lon: w.Float(4)}
		out.byID[s.id] = int32(len(out.all))
		out.all = append(out.all, s)
		return true
	})
	if err != nil {
		return nil, err
	}
	out.all = slices.Clone(out.all) // without the room left for more
	railStopCache.Store(agency, out)
	return out, nil
}

const railWarmEvery = 5 * time.Second

// keepPlannerReady reads what the planner needs to know of its timetables, and
// of the places a search can name, after a start and when a new file arrives, so
// that no visitor waits for it. Once read, a round costs next to nothing.
func keepPlannerReady(ctx context.Context) {
	defer sharedRailTT.journeys.kept.Store(false)
	wait := time.NewTimer(3 * time.Second)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		for _, op := range railPlanOperators() {
			if ctx.Err() != nil {
				return
			}
			recoverRun("RailPlan:readAhead", func() {
				if t, err := sharedRailTT.get(op.ID); err == nil {
					if _, err := railStopsOf(ctx, op.ID, t); err == nil {
						t.holeStops(ctx)
						notices().tracks(ctx, op.ID, t)
					}
				}
			})
		}
		recoverRun("RailPlan:readAhead", func() { getCatalogSearchSnapshot() })
		recoverRun("RailPlan:readAhead", func() {
			if _, err := sharedRailTT.journeys.renew(ctx, &sharedRailTT); err == nil {
				sharedRailTT.journeys.kept.Store(true)
			}
		})
		wait.Reset(railWarmEvery)
	}
}
