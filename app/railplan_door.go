package main

// The stops at the visitor's door, read from the timetables themselves: the
// catalog knows the stops of each line's main paths only, so a stop that just
// some trips call at is not in it.

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

const (
	railDoorM     = 200.0 // a stop this close to the point is always looked at
	railDoorPerOp = 6
)

// railStop is what a ride says of a stop it starts or ends at.
type railStop struct {
	id, name string // the name as the file has it
	key      string // station: the parent stop, or itself
	lat, lon float64
}

// railCalls are the first and last seconds of the service day at which trips
// leave a stop and reach it; first is after last when none does.
type railCalls struct{ left, reached [2]int64 }

// railStops are a timetable's stops, read once for each imported file.
type railStops struct {
	of   *rtTimetable
	all  []railStop // by latitude
	byID map[string]int32

	mu    sync.Mutex
	calls map[string]railCalls // by stop, read when first asked for
}

// stop is the one with that id; one the file does not describe is its own name.
func (r *railStops) stop(id string) railStop {
	if i, ok := r.byID[id]; ok {
		return r.all[i]
	}
	return railStop{name: id, key: id}
}

var railStopCache sync.Map // agency -> *railStops, replaced with its timetable

// callsAt reads when trips call at the given stops.
func (r *railStops) callsAt(ctx context.Context, ids []string) ([]railCalls, error) {
	out := make([]railCalls, len(ids))
	var missing []string
	r.mu.Lock()
	for i, id := range ids {
		var ok bool
		if out[i], ok = r.calls[id]; !ok {
			missing = append(missing, id)
		}
	}
	r.mu.Unlock()
	if len(missing) == 0 {
		return out, nil
	}
	never := railCalls{left: [2]int64{1, 0}, reached: [2]int64{1, 0}}
	read := make(map[string]railCalls, len(missing))
	err := eachRow(ctx, r.of.db, `SELECT value,
	    (SELECT MIN(departure_sec) FROM stop_times WHERE stop_id = value), (SELECT MAX(departure_sec) FROM stop_times WHERE stop_id = value),
	    (SELECT MIN(arrival_sec) FROM stop_times WHERE stop_id = value), (SELECT MAX(arrival_sec) FROM stop_times WHERE stop_id = value)
	  FROM json_each(?)`, []any{string(toJSON(missing))}, func(w *sqlitec.Row) bool {
		c := never
		if !w.Null(1) && !w.Null(2) {
			c.left = [2]int64{w.Int(1), w.Int(2)}
		}
		if !w.Null(3) && !w.Null(4) {
			c.reached = [2]int64{w.Int(3), w.Int(4)}
		}
		read[strings.Clone(w.Text(0))] = c
		return true
	})
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, id := range ids {
		if c, ok := read[id]; ok {
			out[i], r.calls[id] = c, c
		}
	}
	return out, nil
}

// calledAt are the stops trips leave (or reach) in [lo, hi] of a service day.
func (r *railStops) calledAt(ctx context.Context, ids []string, leaving bool, lo, hi int64) ([]string, error) {
	calls, err := r.callsAt(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ids))
	for i, c := range calls {
		at := c.reached
		if leaving {
			at = c.left
		}
		if at[0] <= at[1] && at[0] <= hi && at[1] >= lo {
			out = append(out, ids[i])
		}
	}
	return out, nil
}

func railStopsOf(ctx context.Context, agency string, t *rtTimetable) (*railStops, error) {
	if v, ok := railStopCache.Load(agency); ok && v.(*railStops).of == t {
		return v.(*railStops), nil
	}
	out := &railStops{of: t, byID: map[string]int32{}, calls: map[string]railCalls{}}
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
		if journeyPlanner {
			recoverRun("RailPlan:readAhead", func() {
				if _, err := sharedRailTT.journeys.renew(ctx, &sharedRailTT); err == nil {
					sharedRailTT.journeys.kept.Store(true)
				}
			})
		}
		wait.Reset(railWarmEvery)
	}
}

// railTidyNames tidies each headsign once, not on every row that carries it.
type railTidyNames map[string]string

func (c railTidyNames) tidy(raw string) string {
	s, ok := c[raw]
	if !ok {
		s = tidyName(raw)
		c[raw] = s
	}
	return s
}

// addDoorStops adds to the ends of a point the stops right by it, of every
// operator: a village can be served only by a path the catalog does not list.
// Operators already looked at there come first; new ones up to the usual limit.
func (k *Worker) addDoorStops(ctx context.Context, ends map[string]railEnd, lat, lon float64, name string, maxWalk float64, ranOut expiredOps) {
	agencies := []string{}
	for _, e := range ends {
		if !slices.Contains(agencies, e.Agency) {
			agencies = append(agencies, e.Agency)
		}
	}
	sort.Strings(agencies)
	known, others := len(agencies), []string{}
	for _, op := range railPlanOperators() {
		if !ranOut[op.ID] && !slices.Contains(agencies, op.ID) {
			others = append(others, op.ID)
		}
	}
	sort.Strings(others)
	span := railDoorM / 110574.0 * 1.05
	for i, ag := range append(agencies, others...) {
		if i >= known && known >= railEndpointMaxOps {
			break
		}
		recoverRun("RailPlan:doorStops", func() {
			t, err := k.railTT.get(ag)
			if err != nil {
				return
			}
			stops, err := railStopsOf(ctx, ag, t)
			if err != nil {
				return
			}
			all := stops.all
			from := sort.Search(len(all), func(i int) bool { return all[i].lat >= lat-span })
			var near []railEnd
			for _, s := range all[from:] {
				if s.lat > lat+span {
					break
				}
				if s.lat == 0 {
					continue
				}
				m := distM(lat, lon, s.lat, s.lon)
				if _, seen := ends[ag+"\x00"+s.id]; seen || m > railDoorM || railWalkExceedsMax(m, maxWalk) {
					continue
				}
				near = append(near, railEnd{Agency: ag, StopID: s.id, Name: s.name, Lat: s.lat, Lon: s.lon,
					PointLat: lat, PointLon: lon, PointName: name, WalkM: math.Round(m)})
			}
			sort.Slice(near, func(i, j int) bool {
				if near[i].WalkM != near[j].WalkM {
					return near[i].WalkM < near[j].WalkM
				}
				return near[i].StopID < near[j].StopID
			})
			ids := make([]string, len(near))
			for j, e := range near {
				ids[j] = e.StopID
			}
			calls, err := stops.callsAt(ctx, ids)
			if err != nil {
				return
			}
			added := 0
			for j, e := range near {
				if c := calls[j]; added < railDoorPerOp && (c.left[0] <= c.left[1] || c.reached[0] <= c.reached[1]) {
					ends[ag+"\x00"+e.StopID] = e
					added++
				}
			}
			if i >= known && added > 0 {
				known++
			}
		})
	}
}
