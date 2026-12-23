package main

// Moventis' own delays (moventisdelays.go) keep their week in the same files as
// the other operators' (livedelayarchive.go), under DATA_DIR/moventis/delays/.
// delays.json holds the ones that a newer prediction can still change.

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	movDelayArchive = "delays"
	// A delay is last changed movDelayMaxLate after the time in the timetable,
	// which is at most movDelayMaxApproach + movDelayMaxEarly after the first
	// time it was seen: 55 minutes.
	movDelaySettled = time.Hour
	movDelayNameSep = "\x1f"
)

// startMovDelayTracker is newMovDelayTracker with the week in files.
func startMovDelayTracker(dir string) *movDelayTracker {
	t := newMovDelayTracker(dir)
	if dir == "" {
		return t
	}
	keepOldDelayFile(t.path(), filepath.Join(dir, movDelayArchive))
	err := t.openArchive()
	if err == nil {
		err = t.archive(time.Now())
	}
	if err != nil {
		log.Printf("[MovDelays] archive: %s", nodeErrMessage(err))
	}
	return t
}

func (t *movDelayTracker) openArchive() error {
	first, through, err := checkLiveDelayFiles(filepath.Join(t.dir, movDelayArchive))
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.archiving, t.firstMs, t.archivedTo = true, first, through
	t.forgetArchived()
	return nil
}

// forgetArchived takes what the files have out of byKey; the caller holds mu.
func (t *movDelayTracker) forgetArchived() {
	for k, o := range t.byKey {
		if o.ObservedAt*1000 < t.archivedTo {
			delete(t.byKey, k)
		}
	}
}

// movDelayRow is a delay as a row of the files: everything but the time the bus
// still needed, which only decides whether a newer prediction is better. The
// delay is in seconds instead of tenths of a minute, and the place of the trip
// is for the time in the timetable.
func movDelayRow(o *movDelayObs) liveDelaySample {
	return liveDelaySample{
		TsMs:      o.ObservedAt * 1000,
		Line:      o.LineCode + movDelayNameSep + strconv.Itoa(o.LineID) + movDelayNameSep + o.Source,
		Stop:      strconv.Itoa(o.StopID),
		trip:      uint32(o.SchedUnix),
		DelayMins: float64(o.DelaySec) / 10,
	}
}

// archive moves the settled delays of the finished hours to the files.
func (t *movDelayTracker) archive(now time.Time) error {
	t.saveMu.Lock()
	defer t.saveMu.Unlock()
	settled := now.Add(-movDelaySettled).UnixMilli()
	through := settled - settled%liveDelayHourMs
	var rows []liveDelaySample
	t.mu.Lock()
	if !t.archiving || t.archivedTo >= through {
		t.mu.Unlock()
		return nil
	}
	for _, o := range t.byKey {
		if o.ObservedAt*1000 < through {
			rows = append(rows, movDelayRow(&o))
		}
	}
	t.mu.Unlock()
	if len(rows) > 0 {
		slices.SortFunc(rows, func(a, b liveDelaySample) int {
			if a.TsMs != b.TsMs {
				return int(a.TsMs - b.TsMs)
			}
			if a.Line != b.Line {
				return strings.Compare(a.Line, b.Line)
			}
			return strings.Compare(a.Stop, b.Stop)
		})
		if err := writeLiveDelayRows(t.dir, movDelayArchive, rows, through); err != nil {
			return err
		}
		t.moveMu.Lock()
		t.mu.Lock()
		t.archivedTo = through
		if t.firstMs == 0 {
			t.firstMs = rows[0].TsMs
		}
		t.forgetArchived()
		t.dirty = true
		t.mu.Unlock()
		t.moveMu.Unlock()
	}
	if first, dropped := dropOldLiveDelayFiles(filepath.Join(t.dir, movDelayArchive), now); dropped {
		t.mu.Lock()
		t.firstMs = first
		t.mu.Unlock()
	}
	return nil
}

// each calls fn for every delay seen since cutoff (unix s), in no order. fn must
// not keep the pointer or call the tracker.
func (t *movDelayTracker) each(cutoff int64, fn func(*movDelayObs)) {
	if t == nil {
		return
	}
	t.moveMu.RLock()
	defer t.moveMu.RUnlock()
	t.mu.Lock()
	recent := make([]movDelayObs, 0, len(t.byKey))
	for _, o := range t.byKey {
		if o.ObservedAt >= cutoff {
			recent = append(recent, o)
		}
	}
	archivedTo := t.archivedTo
	t.mu.Unlock()
	for i := range recent {
		fn(&recent[i])
	}
	if cutoff*1000 >= archivedTo {
		return
	}
	names := map[string]movDelayObs{}
	eachLiveDelayRow(t.dir, movDelayArchive, cutoff*1000, archivedTo, "", func(sm *liveDelaySample) {
		o, ok := names[sm.Line]
		if !ok {
			parts := strings.SplitN(sm.Line, movDelayNameSep, 3)
			if len(parts) == 3 {
				o.LineCode, o.Source = parts[0], parts[2]
				o.LineID, _ = strconv.Atoi(parts[1])
			}
			names[sm.Line] = o
		}
		o.StopID, _ = strconv.Atoi(sm.Stop)
		o.SchedUnix, o.ObservedAt = int64(sm.trip), sm.TsMs/1000
		o.DelaySec = int(math.Round(sm.DelayMins * 10))
		fn(&o)
	})
}

// coveredFrom is liveDelaysStore.coveredFrom, with the cutoff in unix s.
func (t *movDelayTracker) coveredFrom(cutoff int64) any {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	first := t.firstMs
	if first == 0 {
		for _, o := range t.byKey {
			if ms := o.ObservedAt * 1000; first == 0 || ms < first {
				first = ms
			}
		}
	}
	if first <= cutoff*1000 {
		return nil
	}
	return float64(first)
}

// exportMovDelays writes delays.json as it was before the files.
func exportMovDelays(dir, to string) error {
	t := newMovDelayTracker(dir)
	if err := t.openArchive(); err != nil {
		return err
	}
	list := []movDelayObs{}
	t.each(time.Now().Add(-movDelayRetention).Unix(), func(o *movDelayObs) { list = append(list, *o) })
	slices.SortFunc(list, func(a, b movDelayObs) int { return int(a.ObservedAt - b.ObservedAt) })
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	fmt.Printf("moventis: %d\n", len(list))
	return os.WriteFile(to, b, 0o644)
}
