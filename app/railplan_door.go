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

type railDoorStop struct {
	id, name string
	lat, lon float64
}

type railDoorList struct {
	of    *rtTimetable
	stops []railDoorStop // by latitude
}

var railDoorStops sync.Map // agency -> *railDoorList, replaced with its timetable

func doorStopsOf(ctx context.Context, agency string, t *rtTimetable) []railDoorStop {
	if v, ok := railDoorStops.Load(agency); ok && v.(*railDoorList).of == t {
		return v.(*railDoorList).stops
	}
	rows, err := t.db.QueryContext(ctx, `SELECT stop_id, COALESCE(name, stop_id), lat, lon FROM stops
	  WHERE lat != 0 AND EXISTS (SELECT 1 FROM stop_times st WHERE st.stop_id = stops.stop_id) ORDER BY lat`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []railDoorStop
	for rows.Next() {
		var s railDoorStop
		if rows.Scan(&s.id, &s.name, &s.lat, &s.lon) == nil {
			out = append(out, s)
		}
	}
	if rows.Err() != nil {
		return nil
	}
	railDoorStops.Store(agency, &railDoorList{t, out})
	return out
}

// addDoorStops adds to the ends of a point the stops right by it of every
// operator already looked at there.
func (k *Worker) addDoorStops(ctx context.Context, ends map[string]railEnd) {
	agencies := []string{}
	var lat, lon float64
	name := ""
	for _, e := range ends {
		if e.PointLat == 0 && e.PointLon == 0 {
			continue
		}
		lat, lon, name = e.PointLat, e.PointLon, e.PointName
		if !slices.Contains(agencies, e.Agency) {
			agencies = append(agencies, e.Agency)
		}
	}
	sort.Strings(agencies)
	span := railDoorM / 110574.0 * 1.05
	for _, ag := range agencies {
		recoverRun("RailPlan:doorStops", func() {
			t, err := k.railTT.get(ag)
			if err != nil {
				return
			}
			all := doorStopsOf(ctx, ag, t)
			from := sort.Search(len(all), func(i int) bool { return all[i].lat >= lat-span })
			var near []railEnd
			for _, s := range all[from:] {
				if s.lat > lat+span {
					break
				}
				m := distM(lat, lon, s.lat, s.lon)
				if _, known := ends[ag+"\x00"+s.id]; known || m > railDoorM {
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
			for _, e := range near[:min(len(near), railDoorPerOp)] {
				ends[ag+"\x00"+e.StopID] = e
			}
		})
	}
}
