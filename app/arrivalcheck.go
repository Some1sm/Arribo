package main

// How right the arrival times are. Whenever a board's time for a stop first
// comes to 30, 20, 10, 5 and 2 minutes ahead it is noted down, together with
// the operator's own prediction and the timetable's time at that moment; when
// the vehicle passes the stop, each is compared with what happened. What is
// kept is only how often each error came up, per operator, hour of the day and
// minutes ahead.
//
// "Passed" is read off the vehicle's GPS wherever there is one. Without one
// the last time predicted before the stop left the feed stands for it: that is
// the operator's word against itself, so it is kept apart (noteHinted).
//
// A sample of the stops is enough: arrivalSample and arrivalMaxWaits bound the
// work and the memory (under 2 MB). Older weeks count half as much each week.
// In DATA_DIR/arrival_errors.json, never in SQLite (noHistory: the TRAM).

import (
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	arrivalMaxWaits  = 4000
	arrivalWaitMax   = 60 * 60 // s a prediction is waited for
	arrivalSaveEvery = 30 * time.Minute
	arrivalMinShown  = 40 // comparisons before a figure is given
	arrivalLap       = 2 * 60
	arrivalGone      = 3 * 60 // s without a word of a stop: it is behind
	arrivalHint      = "~"    // after an agency's id: measured with its last prediction
)

// arrivalAhead are the minutes ahead a prediction is looked at.
var arrivalAhead = [...]int{2, 5, 10, 20, 30}

// The times that are compared.
const (
	arrivalShown = iota // what the board says
	arrivalOperator
	arrivalOurs // worked out here from the vehicle's position
	arrivalTimetable
	arrivalKinds
)

var arrivalKindNames = [arrivalKinds]string{"shown", "operator", "ours", "timetable"}

// arrivalSample is one stop in how many is looked at, by operator; 1 elsewhere.
var arrivalSample = map[string]uint32{ambAgencyID: 12, tmbAgencyID: 16, sagalesAgencyID: 3, "renfe_rodalies": 3, "fgc": 4, "tram_tbx": 2, "tram_tbs": 2, gencatBusAgencyID: 2}

const (
	arrivalBins  = 72
	arrivalWeeks = 7 * 24 * time.Hour
)

// arrivalEdges are where the steps errors are counted in begin, in minutes: a
// quarter up to 5, one up to 15, five up to 45. A bigger error is another vehicle.
var arrivalEdges = func() (edges [arrivalBins + 1]float64) {
	i := 0
	for at := -45.0; at < 45; i++ {
		edges[i] = at
		switch {
		case at >= -5 && at < 5:
			at += 0.25
		case at >= -15 && at < 15:
			at++
		default:
			at += 5
		}
	}
	edges[arrivalBins] = 45
	return edges
}()

func arrivalBin(mins float64) (int, bool) {
	if !(mins >= arrivalEdges[0] && mins < arrivalEdges[arrivalBins]) {
		return 0, false
	}
	return sort.Search(arrivalBins, func(i int) bool { return arrivalEdges[i+1] > mins }), true
}

// arrivalBinMid is the middle of a bin, in minutes.
func arrivalBinMid(i int) float64 { return (arrivalEdges[i] + arrivalEdges[i+1]) / 2 }

type arrivalTally [arrivalKinds][len(arrivalAhead)]arrivalErrs

type arrivalAgency struct {
	hours [24]*arrivalTally
}

type arrivalKey struct{ agencyID, run, stop string }

// arrivalWait is a vehicle on its way to a stop.
type arrivalWait struct {
	seen   int64
	slot   int // the last of arrivalAhead noted, at slotAt
	slotAt int64
	last   int64                                  // the last prediction
	at     [len(arrivalAhead)][arrivalKinds]int32 // predicted, seconds since base; 0 not known
	base   int64
}

type arrivalCheck struct {
	mu       sync.Mutex
	path     string
	waits    map[arrivalKey]*arrivalWait
	by       map[string]*arrivalAgency
	since    int64 // first comparison
	aged     int64 // last time the counts were halved
	dirty    bool
	lastSave time.Time
	saveMu   sync.Mutex
}

var arrivalsLive atomic.Pointer[arrivalCheck]

func newArrivalCheck(path string) *arrivalCheck {
	c := &arrivalCheck{path: path, waits: map[arrivalKey]*arrivalWait{}, by: map[string]*arrivalAgency{}, lastSave: time.Now()}
	c.load()
	return c
}

func startArrivalCheck() (stop func()) {
	c := newArrivalCheck(filepath.Join(serverDataDir(), "arrival_errors.json"))
	arrivalsLive.Store(c)
	return func() {
		c.save(true)
		arrivalsLive.CompareAndSwap(c, nil)
	}
}

// wants tells whether a stop of a run is in the sample, so that the callers
// need not work out times nobody will compare.
func (c *arrivalCheck) wants(agencyID, run, stop string) bool {
	if c == nil || run == "" || stop == "" {
		return false
	}
	n := arrivalSample[strings.TrimSuffix(agencyID, arrivalHint)]
	if n < 2 {
		return true
	}
	h := uint32(2166136261)
	for _, s := range [2]string{run, stop} {
		for i := 0; i < len(s); i++ {
			h = (h ^ uint32(s[i])) * 16777619
		}
	}
	return (h>>8)%n == 0
}

// arrivalTimes are a stop's predicted times, unix seconds; 0 for an unknown one.
type arrivalTimes struct{ shown, operator, ours, timetable int64 }

// best is the one that tells best how far the vehicle is.
func (t arrivalTimes) best() int64 {
	for _, at := range [...]int64{t.shown, t.operator, t.ours} {
		if at != 0 {
			return at
		}
	}
	return 0
}

// note takes in what is said now of a run's arrival at a stop. Who knows only
// some of the times gives those: another's fill in the rest.
func (c *arrivalCheck) note(agencyID, run, stop string, t arrivalTimes, now time.Time) {
	best := t.best()
	if best == 0 || !c.wants(agencyID, run, stop) {
		return
	}
	sec := now.Unix()
	left := float64(best-sec) / 60
	slot := -1
	for i, m := range arrivalAhead {
		// The first look at or just below the mark.
		if low := float64(m) - math.Max(1, float64(m)*0.15); left <= float64(m)+0.25 && left > low {
			slot = i
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := arrivalKey{agencyID, run, stop}
	w := c.waits[key]
	// Overdue and now far off again: it passed unseen, and this is its next lap.
	if w != nil && (sec-w.seen > arrivalWaitMax || w.last < sec-arrivalLap && best > sec+5*arrivalLap) {
		delete(c.waits, key)
		w = nil
	}
	if w != nil {
		w.seen, w.last = sec, best
		if t.shown == 0 && sec-w.slotAt <= 60 {
			slot = w.slot // another's word for the same moment
		}
	}
	if slot < 0 {
		return
	}
	if w == nil {
		if len(c.waits) >= arrivalMaxWaits {
			c.forgetLocked(sec)
			if len(c.waits) >= arrivalMaxWaits {
				return
			}
		}
		w = &arrivalWait{base: sec - 1, seen: sec, last: best}
		c.waits[key] = w
	}
	w.slot, w.slotAt = slot, sec
	for k, at := range [arrivalKinds]int64{t.shown, t.operator, t.ours, t.timetable} {
		if d := at - w.base; at != 0 && w.at[slot][k] == 0 && d != 0 && d > -7200 && d < 3*3600 {
			w.at[slot][k] = int32(d)
		}
	}
}

func (c *arrivalCheck) forgetLocked(now int64) {
	for k, w := range c.waits {
		if now-w.seen > arrivalWaitMax {
			delete(c.waits, k)
		}
	}
}

// noteHinted is note for a feed without positions; closeHinted then takes the
// last prediction of a stop no longer named for the moment it was passed.
func (c *arrivalCheck) noteHinted(agencyID, run, stop string, t arrivalTimes, now time.Time) {
	c.note(agencyID+arrivalHint, run, stop, t, now)
}

func (c *arrivalCheck) closeHinted(agencyID string, now time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, w := range c.waits {
		if key.agencyID != agencyID+arrivalHint {
			continue
		}
		switch sec := now.Unix(); {
		case w.last < sec-arrivalGone, sec-w.seen > arrivalGone && w.last <= w.seen+arrivalGone:
			c.passedLocked(key, float64(w.last))
		case sec-w.seen > arrivalGone:
			delete(c.waits, key) // it vanished on the way
		}
	}
}

// passed compares what was said with the moment a run passed the stop.
func (c *arrivalCheck) passed(agencyID, run, stop string, at float64) {
	if c == nil || at <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passedLocked(arrivalKey{agencyID, run, stop}, at)
}

func (c *arrivalCheck) passedLocked(key arrivalKey, at float64) {
	w := c.waits[key]
	if w == nil {
		return
	}
	delete(c.waits, key)
	a := c.by[key.agencyID]
	if a == nil {
		a = &arrivalAgency{}
		c.by[key.agencyID] = a
	}
	when := time.Unix(int64(at), 0)
	c.ageLocked(when.Unix())
	hour := when.In(madrid).Hour()
	h := a.hours[hour]
	if h == nil {
		h = &arrivalTally{}
		a.hours[hour] = h
	}
	for i := range w.at {
		for k, d := range w.at[i] {
			if d == 0 {
				continue
			}
			bin, ok := arrivalBin((at - float64(w.base+int64(d))) / 60)
			if !ok {
				continue
			}
			if h[k][i][bin] == math.MaxUint16 {
				h[k][i].halve()
			}
			h[k][i][bin]++
			c.dirty = true
		}
	}
	if c.since == 0 && c.dirty {
		c.since = when.Unix()
	}
}

type arrivalErrs [arrivalBins]uint16

func (t *arrivalTally) each(fn func(kind, ahead int, e *arrivalErrs)) {
	for k := range t {
		for i := range t[k] {
			fn(k, i, &t[k][i])
		}
	}
}
