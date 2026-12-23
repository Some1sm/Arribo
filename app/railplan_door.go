package main

// The stops at the visitor's door, read from the timetables themselves: the
// catalog knows the stops of each line's main paths only, so a stop that just
// some trips call at is not in it.

import (
	"context"
	"math"
	"slices"
	"sort"
	"sync"
)

const (
	railDoorM     = 200.0 // a stop this close to the point is always looked at
	railDoorPerOp = 6
)

// railStop is what a ride says of a stop it starts or ends at.
type railStop struct {
	id, name string // the name tidied
	written  string // the name as the file has it
	key      string // station: the parent stop, or itself
	lat, lon float64
	used     bool // some trip calls at it
}

// railStops are a timetable's stops, read once for each imported file.
type railStops struct {
	of   *rtTimetable
	all  []railStop // by latitude
	byID map[string]int32
	// the latest second of the service day any trip calls anywhere
	latest int64
}

// stop is the one with that id; one the file does not describe is its own name.
func (r *railStops) stop(id string) railStop {
	if i, ok := r.byID[id]; ok {
		return r.all[i]
	}
	return railStop{name: tidyName(id), key: id}
}

var railStopCache sync.Map // agency -> *railStops, replaced with its timetable

func railStopsOf(ctx context.Context, agency string, t *rtTimetable) (*railStops, error) {
	if v, ok := railStopCache.Load(agency); ok && v.(*railStops).of == t {
		return v.(*railStops), nil
	}
	out := &railStops{of: t, byID: map[string]int32{}}
	texts := textsOnce{}
	rows, err := t.db.QueryContext(ctx, `SELECT stop_id, COALESCE(name, stop_id), COALESCE(NULLIF(parent_station, ''), stop_id),
	    COALESCE(lat, 0), COALESCE(lon, 0), EXISTS (SELECT 1 FROM stop_times st WHERE st.stop_id = stops.stop_id),
	    COALESCE((SELECT MAX(departure_sec) FROM stop_times st WHERE st.stop_id = stops.stop_id), 0),
	    COALESCE((SELECT MAX(arrival_sec) FROM stop_times st WHERE st.stop_id = stops.stop_id), 0)
	  FROM stops ORDER BY lat`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s railStop
		var dep, arr int64
		if rows.Scan(&s.id, &s.written, &s.key, &s.lat, &s.lon, &s.used, &dep, &arr) != nil {
			continue
		}
		out.latest = max(out.latest, dep, arr)
		s.id, s.written, s.key = texts.of(s.id), texts.of(s.written), texts.of(s.key)
		s.name = tidyName(s.written)
		out.byID[s.id] = int32(len(out.all))
		out.all = append(out.all, s)
	}
	out.all = slices.Clone(out.all) // without the room left for more
	if err := rows.Err(); err != nil {
		return nil, err // half the stops would put the others at the point 0, 0
	}
	railStopCache.Store(agency, out)
	return out, nil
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
				if !s.used || s.lat == 0 {
					continue
				}
				m := distM(lat, lon, s.lat, s.lon)
				if _, seen := ends[ag+"\x00"+s.id]; seen || m > railDoorM || railWalkExceedsMax(m, maxWalk) {
					continue
				}
				near = append(near, railEnd{Agency: ag, StopID: s.id, Name: s.written, Lat: s.lat, Lon: s.lon,
					PointLat: lat, PointLon: lon, PointName: name, WalkM: math.Round(m)})
			}
			sort.Slice(near, func(i, j int) bool {
				if near[i].WalkM != near[j].WalkM {
					return near[i].WalkM < near[j].WalkM
				}
				return near[i].StopID < near[j].StopID
			})
			for _, e := range near[:min(len(near), railDoorPerOp)] {
				ends[ag+"\x00"+e.StopID] = e
			}
			if i >= known && len(near) > 0 {
				known++
			}
		})
	}
}
