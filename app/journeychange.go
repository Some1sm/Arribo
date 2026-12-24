package main

// The time to change from one stop to another: what the operator's file says of its
// stations (gtfschanges.go), else by what kind of places they are, and the walk.

import (
	"context"
	"math"
	"slices"

	"arribo/internal/sqlitec"
)

const (
	// changeStreetSec is between two buses or trams, or two trains of one platform.
	changeStreetSec = 120
	// railChangeSec is in a station: stairs, gates, another platform.
	railChangeSec = 180
	// bookedExtraSec is more before a long-distance train: its doors close early, and
	// some stations check the luggage.
	bookedExtraSec = 420
)

// bigStations are those where another platform takes longer than railChangeSec.
var bigStations = map[string]uint16{
	"renfe_rodalies\x0071801": 300, // Barcelona-Sants, seven platforms with their own stairs from the hall
}

// fileChange is what a file says of two of its stops: seconds, -1 for never.
type fileChange struct {
	to     uint16
	stairs bool // with steps on every way
	sec    int32
}

func (t *rtTimetable) importFormat(ctx context.Context) int64 {
	format, _ := t.lookupInt64(ctx, "\x04format", `SELECT CAST(value AS INTEGER) FROM gtfs_meta WHERE key = 'import_format'`)
	return format
}

// readChanges reads them, by the first stop. A pair said one way is so both ways, and
// one said of a station is of its platforms.
func (n *netTimetable) readChanges(ctx context.Context) error {
	if n.tt.importFormat(ctx) < 9 {
		return nil // imported before; it is renewed soon
	}
	byKey := map[string][]uint16{}
	for i := range n.stops.all {
		s := &n.stops.all[i]
		if n.atFrom[i] < n.atFrom[i+1] {
			byKey[s.key] = append(byKey[s.key], uint16(i))
		}
	}
	platforms := func(id string) []uint16 {
		if i, ok := n.stops.byID[id]; ok && n.atFrom[i] < n.atFrom[i+1] {
			return []uint16{uint16(i)}
		}
		return byKey[id]
	}
	n.changes = map[uint16][]fileChange{}
	say := func(a, b uint16, sec int32, stairs bool) {
		list := n.changes[a]
		i := slices.IndexFunc(list, func(c fileChange) bool { return c.to == b })
		if i < 0 {
			n.changes[a] = append(list, fileChange{b, stairs, sec})
		} else if list[i].sec >= 0 && (sec < 0 || sec > list[i].sec) {
			list[i].sec = sec
			list[i].stairs = list[i].stairs || stairs
		} else {
			list[i].stairs = list[i].stairs || stairs
		}
	}
	return eachRow(ctx, n.tt.db, `SELECT from_stop_id, to_stop_id, sec, COALESCE(stepfree, 0) = 2 FROM changes`, nil, func(w *sqlitec.Row) bool {
		from, to, sec := platforms(string(w.Bytes(0))), platforms(string(w.Bytes(1))), int32(w.Int(2))
		if sec == 0 {
			return true
		}
		for _, a := range from {
			for _, b := range to {
				say(a, b, sec, w.Int(3) != 0)
				if a != b {
					say(b, a, sec, w.Int(3) != 0)
				}
			}
		}
		return true
	})
}

// station is whether trains or the metro call at a stop.
func (n *netTimetable) station(stop int32) bool {
	return slices.ContainsFunc(n.at[n.atFrom[stop]:n.atFrom[stop+1]], func(c netCall) bool {
		kind := n.routes[n.patterns[c.pattern].route].kind
		return kind == 1 || kind == 2 || kind == 7 || kind == 12
	})
}

// changeSec is the time to change between two stops, without the walk.
func (j *journeyNet) changeSec(a, b int32, inside []bool) uint16 {
	sec := uint16(changeStreetSec)
	if a != b && (inside[a] || inside[b]) {
		sec = railChangeSec
	}
	for _, s := range []int32{a, b} {
		stop := j.stop(s)
		if a == b && inside[a] && stop.key == stop.id {
			sec = railChangeSec // the whole station is one stop
		}
		sec = max(sec, bigStations[j.ops[j.opOf[s]].agency+"\x00"+stop.key])
	}
	return sec
}

// saidBy puts in the walks from a stop what its file says of them.
func (j *journeyNet) saidBy(s int32, walks []netWalk) []netWalk {
	op := j.opOf[s]
	n, base := j.ops[op], j.base[op]
	for _, c := range n.changes[uint16(s-base)] {
		to := base + int32(c.to)
		i := slices.IndexFunc(walks, func(w netWalk) bool { return w.to == to })
		if c.sec < 0 {
			if i >= 0 && to != s {
				walks = slices.Delete(walks, i, i+1)
			}
			continue
		}
		if i < 0 {
			i = len(walks)
			walks = append(walks, netWalk{to: to, metres: uint16(min(math.Round(distM(j.lat[s], j.lon[s], j.lat[to], j.lon[to])), math.MaxUint16))})
		}
		// The walk is in the time said, but who walks slower takes longer.
		walks[i].secs = uint16(max(0, float64(c.sec)-walkSecsFor(float64(walks[i].metres), 80)))
	}
	return walks
}

// again is between's for boarding where one got off.
func (j *journeyNet) again(stop int32) int32 {
	return int32(j.walks[j.walkFrom[stop]].secs) + j.extra[j.opOf[stop]]
}

// between is the least time from getting off at a stop to being able to leave from
// another, the walk of so many metres not counted.
func (j *journeyNet) between(from, to int32) int32 {
	extra := j.extra[j.opOf[to]]
	for _, w := range j.walks[j.walkFrom[from]:j.walkFrom[from+1]] {
		if w.to == to {
			return int32(w.secs) + extra
		}
	}
	return railChangeSec + extra
}
