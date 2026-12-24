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
// the operator's word against itself, so it is kept and told apart (hinted).
//
// A sample of the stops is enough: arrivalSample and arrivalMaxWaits bound the
// work and the memory (under 2 MB). Older weeks count half as much each week.
// In DATA_DIR/arrival_errors.json, never in SQLite (noHistory: the TRAM).

import (
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	arrivalMaxWaits  = 6000
	arrivalWaitMax   = 60 * 60 // s a prediction is waited for
	arrivalSaveEvery = 30 * time.Minute
	arrivalMinShown  = 40 // comparisons before a figure is given
	arrivalMaxErrMin = 45 // a bigger one is another vehicle
)

// arrivalAhead are the minutes ahead a prediction is looked at.
var arrivalAhead = [...]int{2, 5, 10, 20, 30}

// The three times that are compared.
const (
	arrivalShown = iota // what the board says
	arrivalOperator
	arrivalTimetable
	arrivalKinds
)

var arrivalKindNames = [arrivalKinds]string{"shown", "operator", "timetable"}

// arrivalSample is one stop in how many is looked at, by operator; 1 elsewhere.
var arrivalSample = map[string]uint32{ambAgencyID: 12, tmbAgencyID: 16, sagalesAgencyID: 3, "renfe_rodalies": 3, "fgc": 4, "tram_tbx": 2, "tram_tbs": 2, gencatBusAgencyID: 2}

// Errors are counted in steps: a quarter of a minute up to 5, a minute beyond.
const (
	arrivalFine  = 5
	arrivalBins  = 2*(4*arrivalFine) + 2*(arrivalMaxErrMin-arrivalFine)
	arrivalWeeks = 7 * 24 * time.Hour
)

func arrivalBin(mins float64) (int, bool) {
	if !(math.Abs(mins) < arrivalMaxErrMin) {
		return 0, false
	}
	const mid = arrivalMaxErrMin - arrivalFine // bins below -5
	switch {
	case mins < -arrivalFine:
		return int(math.Floor(mins)) + arrivalMaxErrMin, true
	case mins >= arrivalFine:
		return mid + 8*arrivalFine + int(math.Floor(mins)) - arrivalFine, true
	}
	return mid + int(math.Floor((mins+arrivalFine)*4)), true
}

// arrivalBinMid is the middle of a bin, in minutes.
func arrivalBinMid(i int) float64 {
	const mid = arrivalMaxErrMin - arrivalFine
	switch {
	case i < mid:
		return float64(i-arrivalMaxErrMin) + 0.5
	case i >= mid+8*arrivalFine:
		return float64(i-mid-8*arrivalFine+arrivalFine) + 0.5
	}
	return float64(i-mid)/4 - arrivalFine + 0.125
}

type arrivalTally [arrivalKinds][len(arrivalAhead)]arrivalErrs

type arrivalAgency struct {
	hinted bool
	hours  [24]*arrivalTally
}

type arrivalKey struct{ agencyID, run, stop string }

// arrivalWait is a vehicle on its way to a stop.
type arrivalWait struct {
	seen int64
	at   [len(arrivalAhead)][arrivalKinds]int32 // predicted, seconds since base; 0 not known
	base int64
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
	n := arrivalSample[agencyID]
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
type arrivalTimes struct{ shown, operator, timetable int64 }

// note takes in what is said now of a run's arrival at a stop.
func (c *arrivalCheck) note(agencyID, run, stop string, t arrivalTimes, now time.Time) {
	if !c.wants(agencyID, run, stop) || t.shown == 0 {
		return
	}
	sec := now.Unix()
	left := float64(t.shown-sec) / 60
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
	if w != nil && sec-w.seen > arrivalWaitMax {
		delete(c.waits, key)
		w = nil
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
		w = &arrivalWait{base: sec - 1}
		c.waits[key] = w
	}
	w.seen = sec
	if w.at[slot][arrivalShown] != 0 {
		return
	}
	for k, at := range [arrivalKinds]int64{t.shown, t.operator, t.timetable} {
		if d := at - w.base; at != 0 && d != 0 && d > -7200 && d < 3*3600 {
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

// passed compares what was said with the moment a run passed the stop.
func (c *arrivalCheck) passed(agencyID, run, stop string, at float64, hinted bool) {
	if c == nil || at <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := arrivalKey{agencyID, run, stop}
	w := c.waits[key]
	if w == nil {
		return
	}
	delete(c.waits, key)
	a := c.by[agencyID]
	if a == nil {
		a = &arrivalAgency{}
		c.by[agencyID] = a
	}
	a.hinted = hinted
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
