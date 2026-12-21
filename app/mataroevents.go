package main

// Dated Mataró Bus diversions and stop closures (plan step 5.2) from the
// checked-in src/data/mataro_events.json. While its window is open, an event
// is served as a notice shaped like Avanza's (same keys) plus
// "source": "calendar", "startsAt" and "confidence", so the line view, its
// banner and /api/disruptions show it with no new client code; the stops it
// names are marked closed ("Desviada") in the line view.
//
// The events are added where the server reads notices (getDisruptions and
// the line view), never into the worker's Avanza notice list, so they are not
// re-parsed for validity from their text and nothing is stored in history.

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type mataroEvent struct {
	ID             string                       `json:"id"`
	Title          string                       `json:"title"`
	Start          string                       `json:"start"` // Madrid local "YYYY-MM-DD HH:MM"
	End            string                       `json:"end"`   // exclusive
	Lines          []string                     `json:"lines"`
	Stops          []string                     `json:"stops"`
	LastDepartures map[string]map[string]string `json:"lastDepartures,omitempty"`
	Description    string                       `json:"description"`
	Source         string                       `json:"source"`
	Confidence     string                       `json:"confidence"`

	startMs, endMs int64
	lastDepSec     map[string]map[string]float64
}

var (
	mataroEventsOnce sync.Once
	mataroEventList  []mataroEvent
)

// parseMadridMinute reads "YYYY-MM-DD HH:MM" as Europe/Madrid local time
// (a time that does not exist in spring, or that does not parse, is refused).
func parseMadridMinute(s string) (int64, bool) {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		return 0, false
	}
	ms := localTimeToUtcDate(t.Year(), int(t.Month())-1, t.Day(), t.Hour(), t.Minute(), 0)
	back := time.UnixMilli(ms).In(madrid)
	if back.Hour() != t.Hour() || back.Minute() != t.Minute() {
		return 0, false
	}
	return ms, true
}

func readMataroEvents(path string) ([]mataroEvent, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Events []mataroEvent `json:"events"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	out := make([]mataroEvent, 0, len(f.Events))
	for _, e := range f.Events {
		s, ok1 := parseMadridMinute(e.Start)
		en, ok2 := parseMadridMinute(e.End)
		if !ok1 || !ok2 || en <= s || e.ID == "" || e.Title == "" {
			log.Printf("[Events] Skipping event %q: bad id, title or window", e.ID)
			continue
		}
		e.startMs, e.endMs = s, en
		if len(e.LastDepartures) > 0 {
			parsed := make(map[string]map[string]float64, len(e.LastDepartures))
			for lineID, dirs := range e.LastDepartures {
				dm := make(map[string]float64, len(dirs))
				for dirKey, hhmm := range dirs {
					t, err := time.Parse("15:04", strings.TrimSpace(hhmm))
					if err != nil {
						log.Printf("[Events] Skipping bad lastDeparture %q for %s L%s dir %s", hhmm, e.ID, lineID, dirKey)
						continue
					}
					dm[dirKey] = float64(t.Hour()*3600 + t.Minute()*60)
				}
				if len(dm) > 0 {
					parsed[lineID] = dm
				}
			}
			e.lastDepSec = parsed
		}
		out = append(out, e)
	}
	return out, nil
}

func mataroEvents() []mataroEvent {
	mataroEventsOnce.Do(func() {
		list, err := readMataroEvents(filepath.Join(srcDataDir(), "mataro_events.json"))
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[Events] Could not load mataro_events.json: %v", err)
			}
			return
		}
		mataroEventList = list
	})
	return mataroEventList
}

func (e *mataroEvent) activeAt(ms int64) bool { return ms >= e.startMs && ms < e.endMs }

func (e *mataroEvent) hasLine(lineID string) bool {
	for _, l := range e.Lines {
		if l == lineID {
			return true
		}
	}
	return false
}

func (e *mataroEvent) notice() *Obj {
	affected := any("Informació General")
	if len(e.Lines) > 0 {
		parts := make([]string, len(e.Lines))
		for i, l := range e.Lines {
			parts[i] = "L" + l
		}
		affected = strings.Join(parts, ", ")
	}
	return O(
		"id", "calendar_"+e.ID,
		"agencyId", "mataro",
		"title", e.Title,
		"description", e.Description,
		"linesAffected", stringsToAny(e.Lines),
		"affectedLines", affected,
		"agency", "Ajuntament de Mataró",
		"severity", "warning",
		"isSpecific", len(e.Lines) > 0,
		"url", strOrNil(e.Source),
		"expiresAt", isoString(e.endMs),
		"active", true,
		"source", "calendar",
		"startsAt", isoString(e.startMs),
		"confidence", strOrNil(e.Confidence),
	)
}

// calendarNotices is the events open at ms as notices: for a line (lineID
// not ""), those naming it, as getDisruptions does for Avanza's warnings;
// otherwise all of them.
func calendarNotices(lineID string, ms int64) []any {
	out := []any{}
	for i := range mataroEvents() {
		e := &mataroEventList[i]
		if !e.activeAt(ms) || (lineID != "" && !e.hasLine(lineID)) {
			continue
		}
		out = append(out, e.notice())
	}
	return out
}

// calendarClosedStops is the stops of a line closed by an event open at ms
// (stop id -> event title). An event with no lines closes its stops on every
// line.
func calendarClosedStops(lineID string, ms int64) map[string]string {
	var out map[string]string
	for i := range mataroEvents() {
		e := &mataroEventList[i]
		if !e.activeAt(ms) || len(e.Stops) == 0 || (len(e.Lines) > 0 && !e.hasLine(lineID)) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		for _, s := range e.Stops {
			if _, seen := out[s]; !seen {
				out[s] = e.Title
			}
		}
	}
	return out
}

// calendarLastDeparture returns the earliest active origin-departure cutoff
// (seconds of day, Europe/Madrid) configured for lineID/dirKey at ms.
func calendarLastDeparture(lineID, dirKey string, ms int64) (float64, bool) {
	found := false
	best := 0.0
	for i := range mataroEvents() {
		e := &mataroEventList[i]
		if !e.activeAt(ms) || e.lastDepSec == nil {
			continue
		}
		dirs := e.lastDepSec[lineID]
		if dirs == nil {
			continue
		}
		sec, ok := dirs[dirKey]
		if !ok {
			continue
		}
		if !found || sec < best {
			best = sec
			found = true
		}
	}
	if found {
		return best, true
	}
	return liveLastDeparture(madridDateKey(ms), lineID, dirKey)
}

// applyLastDepartureCutoff returns a copy of ds with origin departures after
// cutoffSec (Europe/Madrid seconds-of-day) removed. Cached slices are never mutated.
func applyLastDepartureCutoff(ds *DirSchedule, cutoffSec float64) *DirSchedule {
	if ds == nil {
		return nil
	}
	cp := *ds
	if len(ds.Departures) > 0 {
		deps := make([]string, 0, len(ds.Departures))
		for _, dep := range ds.Departures {
			if timeStringToSec(dep) <= cutoffSec {
				deps = append(deps, dep)
			}
		}
		cp.Departures = deps
	}
	if len(ds.Trips) > 0 {
		trips := make([]tripRow, 0, len(ds.Trips))
		for _, t := range ds.Trips {
			if len(t.S) == 0 || math.IsNaN(t.S[0]) || t.S[0] <= cutoffSec {
				trips = append(trips, t)
			}
		}
		cp.Trips = trips
	}
	cp.TripsCount = len(cp.Departures)
	cp.FirstTrip, cp.LastTrip = nil, nil
	if len(cp.Departures) > 0 {
		if cp.Departures[0] != "" {
			cp.FirstTrip = cp.Departures[0]
		}
		if cp.Departures[len(cp.Departures)-1] != "" {
			cp.LastTrip = cp.Departures[len(cp.Departures)-1]
		}
	}
	return &cp
}

// getDirectionScheduleOn loads the direction schedule and applies any active
// per-date lastDeparture cutoff from src/data/mataro_events.json at serviceDateMs.
// Uses ds.PathID ("11"/"12") so callers passing "0"/"1" aliases still match cleanly.
func getDirectionScheduleOn(lineID, direction, dayType, season string, serviceDateMs int64) *DirSchedule {
	ds := getDirectionSchedule(lineID, direction, dayType, season)
	if ds == nil {
		return nil
	}
	key := ds.PathID
	if key == "" {
		key = ds.DirID
	}
	if cutoff, ok := calendarLastDeparture(ds.LineID, key, serviceDateMs); ok {
		return applyLastDepartureCutoff(ds, cutoff)
	}
	return ds
}

func getTripsServingStop(lineID, direction, stopID, dayType, season string) []TripAtStop {
	return tripsServingStopFrom(getDirectionSchedule(lineID, direction, dayType, season), stopID)
}

func getTripStopTime(lineID, direction, originDep, stopID, dayType, season string) (float64, bool) {
	return tripStopTimeFrom(getDirectionSchedule(lineID, direction, dayType, season), originDep, stopID)
}

func getDeparturesForStop(lineID, direction, stopID, dayType, season string) []string {
	return departuresForStopFrom(getDirectionSchedule(lineID, direction, dayType, season), stopID)
}
