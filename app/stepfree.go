package main

// Which stops and trips one can use without taking steps: what each timetable says of
// its own, and of the stops it says nothing of, what is on the map
// (src/data/stop_access.json, by scripts/stop_access.js from OpenStreetMap).

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"

	"arribo/internal/sqlitec"
)

type stepFree uint8

const (
	stepsUnknown stepFree = iota
	stepsNone
	stepsNeeded
	stepsPartly // some of it can be used without steps
)

func (s stepFree) String() string {
	return [...]string{"unknown", "yes", "no", "partly"}[s]
}

// legAccess is what is known of a ride for who cannot take steps.
type legAccess struct{ from, to, vehicle stepFree }

func (a *legAccess) json() *Obj {
	return O("from", a.from.String(), "to", a.to.String(), "vehicle", a.vehicle.String())
}

func readStopAccess(path string) (map[string]map[string]stepFree, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct {
		Stops map[string]struct{ Yes, Partly, No []string }
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	out := map[string]map[string]stepFree{}
	for agency, of := range file.Stops {
		out[agency] = map[string]stepFree{}
		for say, ids := range map[stepFree][]string{stepsNone: of.Yes, stepsPartly: of.Partly, stepsNeeded: of.No} {
			for _, id := range ids {
				out[agency][id] = say
			}
		}
	}
	return out, nil
}

var knownStopAccess = sync.OnceValue(func() map[string]map[string]stepFree {
	m, err := readStopAccess(filepath.Join(srcDataDir(), "stop_access.json"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[Planner] Could not load stop_access.json: %v", err)
	}
	return m
})

// readAccess notes what the timetable says of its stops and trips. A platform it says
// nothing of is as its station.
func (n *netTimetable) readAccess(ctx context.Context) error {
	n.stopSteps = make([]stepFree, len(n.stops.all))
	if n.tt.importFormat(ctx) >= 9 { // before, it was not kept
		says := map[string]stepFree{}
		if err := eachRow(ctx, n.tt.db, `SELECT stop_id, wheelchair FROM stops WHERE wheelchair IN (1, 2)`, nil, func(w *sqlitec.Row) bool {
			says[string(w.Bytes(0))] = stepFree(w.Int(1))
			return true
		}); err != nil {
			return err
		}
		for i := range n.stops.all {
			s := &n.stops.all[i]
			if n.stopSteps[i] = says[s.id]; n.stopSteps[i] == stepsUnknown {
				n.stopSteps[i] = says[s.key]
			}
		}
		if err := eachRow(ctx, n.tt.db, `SELECT rowid, wheelchair FROM trips WHERE wheelchair IN (1, 2)`, nil, func(w *sqlitec.Row) bool {
			if n.tripSteps == nil {
				n.tripSteps = make([]stepFree, len(n.trips))
			}
			if row := w.Int(0); row < int64(len(n.byRow)) && n.byRow[row] >= 0 {
				n.tripSteps[n.byRow[row]] = stepFree(w.Int(1))
			}
			return true
		}); err != nil {
			return err
		}
	}
	onMap := knownStopAccess()[n.agency]
	for i := range n.stops.all {
		if n.stopSteps[i] == stepsUnknown {
			n.stopSteps[i] = onMap[n.stops.all[i].id]
		}
	}
	return nil
}

func (n *netTimetable) stepsAt(stop uint16) stepFree {
	if int(stop) < len(n.stopSteps) {
		return n.stopSteps[stop]
	}
	return stepsUnknown // Mataró's are not on the map
}

func (n *netTimetable) stepsOf(trip int32) stepFree {
	if n.tripSteps == nil {
		return stepsUnknown
	}
	return n.tripSteps[trip]
}

// noSteps is a day without the trips one has to climb into.
func (n *netTimetable) noSteps(d *netDay) *netDay {
	if n.tripSteps == nil {
		return d
	}
	out := *d
	out.from, out.lanes = make([]int32, len(d.from)), make([]netLane, 0, len(d.lanes))
	for i := range len(d.from) - 1 {
		out.from[i] = int32(len(out.lanes))
		for _, l := range d.lanes[d.from[i]:d.from[i+1]] {
			trips := make([]int32, 0, len(l.trips))
			for _, t := range l.trips {
				if n.tripSteps[t] != stepsNeeded {
					trips = append(trips, t)
				}
			}
			if len(trips) > 0 {
				out.lanes = append(out.lanes, netLane{trips: trips, last: l.last})
			}
		}
	}
	out.from[len(d.from)-1] = int32(len(out.lanes))
	return &out
}

// climb is whether one has to take steps at a stop.
func (j *journeyNet) climb(stop int32) bool {
	op := j.opOf[stop]
	return j.ops[op].stepsAt(uint16(stop-j.base[op])) == stepsNeeded
}

// stairs is whether the only way between two stops of a station has steps.
func (j *journeyNet) stairs(from, to int32) bool {
	op := j.opOf[from]
	if j.opOf[to] != op || j.ops[op].changes == nil {
		return false
	}
	for _, c := range j.ops[op].changes[uint16(from-j.base[op])] {
		if int32(c.to) == to-j.base[op] {
			return c.stairs
		}
	}
	return false
}

// level leaves out the ends one cannot use without steps.
func (j *journeyNet) level(ends []journeyEnd) []journeyEnd {
	var out []journeyEnd
	for _, e := range ends {
		if !j.climb(e.stop) {
			out = append(out, e)
		}
	}
	return out
}
