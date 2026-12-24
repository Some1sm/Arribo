package main

// What a source says that cannot be true. A source that fails is easy: it does
// not answer. One that is broken goes on answering, and these are the ways that
// would put a bus where there is none:
//
//   - its clock is ahead, and every bus looks an hour late;
//   - it repeats an answer for hours, and "in 3 minutes" is always in 3 minutes;
//   - every bus is at the same point, or at 0,0.
//
// Such an answer counts as none: what the source said before gets old, and the
// boards go back to the timetable, as when it does not answer.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sync"
	"time"
)

const (
	clockAheadMax = 5 * time.Minute
	// Buses wait at a stop and a minute is a minute long: nothing is told from
	// the same answer before this.
	sameAnswerAge = 4 * time.Minute
	sameAnswerMax = 2000
	// Where the answer has the positions, or the time of day a bus comes: both
	// stay as they are while it waits at the end of its line.
	samePlaceAge = 6 * time.Minute
	// Minutes to wait may be the same a while later, for the next bus. An answer
	// says something of the one before only when little time went by.
	sameMinutesGap = 2 * time.Minute
)

var (
	errClockAhead  = errors.New("its clock is ahead of ours")
	errSameAnswer  = errors.New("the same answer again and again")
	errOnePlace    = errors.New("every vehicle at the same point")
	errOldAnswer   = errors.New("an answer that is long out of date")
	errNotData     = errors.New("an answer that is not data")
	moventisAnswer = &sameAnswers{need: 2}
	gironaAnswer   = &sameAnswers{need: 2, gap: sameMinutesGap}
	reusAnswer     = &sameAnswers{need: 2, gap: sameMinutesGap}
)

// asleep is whether it is night, when the few buses there are stand at the depot:
// together, unmoved, and repeated for hours by a source that works.
func asleep(now time.Time) bool {
	h := now.In(madrid).Hour()
	return h >= 23 || h < 7
}

// soundsParked is whether vehicles at rest would look like this too.
func soundsParked(err error) bool {
	return errors.Is(err, errSameAnswer) || errors.Is(err, errOnePlace) || errors.Is(err, errOldAnswer)
}

// parkedMax is how many vehicles may stand still or together without it meaning anything.
func parkedMax(now time.Time) int {
	if asleep(now) {
		return 5
	}
	return 2
}

func clockAhead(at, now time.Time) bool { return at.Sub(now) > clockAheadMax }

func noPosition(lat, lon float64) bool {
	return math.Abs(lat) < 0.01 && math.Abs(lon) < 0.01 || math.IsNaN(lat) || math.IsNaN(lon)
}

// allAtOnePoint is whether the vehicles of a source, or most of them, are at exactly
// the same point: a depot or a default, not where they are.
func allAtOnePoint(at []LatLon, now time.Time) bool {
	n, most := map[LatLon]int{}, 0
	for _, p := range at {
		n[p]++
		most = max(most, n[p])
	}
	parked := parkedMax(now)
	return most > parked && most == len(at) || most > parked+1 && most*10 > len(at)*6
}

// positionTime is from when a position is, where the source gives no time: a bus
// that has stood for ten minutes may be waiting, or its receiver silent.
func positionTime(seen, moved time.Time) time.Time {
	if seen.Sub(moved) > 10*time.Minute {
		return moved
	}
	return seen
}

// sameAnswers notices a source that repeats itself. Each answer has a name (the
// stop it is for) and what it says that must change with time; "" when it says
// nothing of the kind, as a stop without buses.
type sameAnswers struct {
	need int           // answers that have not changed before none is believed
	age  time.Duration // for how long; 0: sameAnswerAge
	gap  time.Duration // between two requests that can be compared; 0: any

	mu      sync.Mutex
	last    map[string]sameAnswer
	changed time.Time // when any of them last did
}

type sameAnswer struct {
	sum          uint64
	since, asked time.Time
}

// repeats takes in an answer and says whether the source is stuck.
func (s *sameAnswers) repeats(name, said string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = map[string]sameAnswer{}
	}
	if said == "" {
		delete(s.last, name)
		return false
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(said))
	age := s.age
	if age == 0 {
		age = sameAnswerAge
	}
	a, known := s.last[name]
	if s.gap > 0 && now.Sub(a.asked) > s.gap {
		known = false
	}
	switch {
	case !known:
		a = sameAnswer{h.Sum64(), now, now}
	case a.sum != h.Sum64():
		a, s.changed = sameAnswer{h.Sum64(), now, now}, now
	}
	a.asked = now
	stuck := 0
	for k, o := range s.last {
		if now.Sub(o.asked) > 4*age {
			delete(s.last, k)
		} else if k != name && o.asked.Sub(o.since) >= age {
			stuck++
		}
	}
	if len(s.last) < sameAnswerMax || known {
		s.last[name] = a
	}
	if a.asked.Sub(a.since) >= age {
		stuck++
	}
	return stuck >= max(1, s.need) && now.Sub(s.changed) >= age
}

// decodeLive reads a GTFS-Realtime feed of vehicles or trips. A feed that cannot
// be true is an error, and a vehicle without a fix has no position.
func decodeLive(b []byte, now time.Time) (*FeedMessage, error) {
	fm, err := decodeGtfsRealtime(b)
	if err != nil {
		return nil, err
	}
	if clockAhead(time.Unix(int64(fm.Header.Timestamp), 0), now) {
		return nil, errClockAhead
	}
	var at []LatLon
	for _, e := range fm.Entities {
		if e.Vehicle == nil || e.Vehicle.Position == nil {
			continue
		}
		p := LatLon{float64(e.Vehicle.Position.Latitude), float64(e.Vehicle.Position.Longitude)}
		if noPosition(p.Lat, p.Lon) {
			e.Vehicle.Position = nil
			continue
		}
		at = append(at, p)
	}
	if allAtOnePoint(at, now) {
		return nil, errOnePlace
	}
	return fm, nil
}

func moventisTimesBelieved(path string, body []byte, now time.Time) error {
	if !json.Valid(body) {
		return errNotData
	}
	said := ""
	if bytes.Contains(body, []byte(`"real":"S"`)) {
		said = string(body)
	}
	if moventisAnswer.repeats(path, said, now) {
		return errSameAnswer
	}
	return nil
}

// gironaSaid is what must change from one answer to the next.
func gironaSaid(arr []gironaArrival) string {
	said := ""
	for _, a := range arr {
		if a.RealTime {
			said += fmt.Sprintln(a.MinutesAway)
		}
	}
	return said
}

func tmbMetroNow(b []byte, now time.Time) (*tmbMetroSnapshot, error) {
	snap, err := parseTmbMetro(b, now)
	if err == nil && clockAhead(time.UnixMilli(snap.ServerMs), now) {
		return nil, errClockAhead
	}
	return snap, err
}

func tmbBusStopNow(b []byte, skipAmb bool, now time.Time) ([]tmbArrival, error) {
	arr, at, err := parseTmbBusStop(b, skipAmb)
	if err == nil && clockAhead(time.UnixMilli(at), now) {
		return nil, errClockAhead
	}
	return arr, err
}
