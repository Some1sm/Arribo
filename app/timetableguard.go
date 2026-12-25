package main

// A new timetable much worse than the one in use does not take its place
// silently: on 22 December 2026 the ATM's file came without Sant Cugat's 28
// lines. The old one is kept, marked on the health page and warned of in the
// log, until the new files are good again, it runs out, or the operator has
// sent the same for two weeks and so must mean it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	guardDays    = 14                  // of service that are compared
	guardKeepFor = 14 * 24 * time.Hour // how long the old one is kept at most
	guardLines   = 4                   // a smaller network may well change by half
)

// keptTimetable is why a timetable was not replaced, in a file beside it.
type keptTimetable struct {
	Since  time.Time `json:"since"`
	Reason string    `json:"reason"` // lines, trips, days or cutover
	Lines  [2]int    `json:"lines"`  // that run in those days: ours, and the new file's
	Trips  [2]int    `json:"trips"`
}

func keptPath(db string) string { return strings.TrimSuffix(db, ".db") + ".kept.json" }

func readKept(db string) *keptTimetable {
	b, err := os.ReadFile(keptPath(db))
	if err != nil {
		return nil
	}
	var k keptTimetable
	if json.Unmarshal(b, &k) != nil {
		return nil
	}
	return &k
}

func writeKept(db string, k keptTimetable) error {
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return os.WriteFile(keptPath(db), b, 0o644)
}

// timetableLoad is what a timetable has for the days ahead.
type timetableLoad struct {
	lines, trips int
	byDay        [guardDays]int
}

func loadAhead(ctx context.Context, path string, now time.Time) (l timetableLoad, err error) {
	tt, err := openRtTimetable(path)
	if err != nil {
		return l, err
	}
	if tt == nil {
		return l, os.ErrNotExist
	}
	defer tt.db.Close()
	services, lines, _, _, err := readServices(ctx, tt.db)
	if err != nil {
		return l, err
	}
	run := map[string]bool{}
	for n := range guardDays {
		d := serviceNoon(now).AddDate(0, 0, n)
		date, on := gtfsDay(d), map[string]bool{}
		for id, s := range services {
			on[id] = s.on(d, date)
		}
		for _, r := range lines {
			if on[r.service] {
				l.byDay[n] += r.trips
				run[r.route] = true
			}
		}
		l.trips += l.byDay[n]
	}
	l.lines = len(run)
	return l, nil
}

// worse says why next must not replace now without a look: "" when it may.
func (now timetableLoad) worse(next timetableLoad) string {
	week := 0
	for n := range guardDays {
		if now.byDay[n] > 0 && next.byDay[n] == 0 {
			week++
		} else {
			week = 0
		}
		if week == 7 {
			return "days"
		}
	}
	// Only the days that ours has too: it may be about to end.
	ours, theirs := 0, 0
	for n, trips := range now.byDay {
		if trips > 0 {
			ours += trips
			theirs += next.byDay[n]
		}
	}
	switch {
	case now.lines < guardLines:
	case next.lines*2 <= now.lines:
		return "lines"
	case theirs*2 <= ours:
		return "trips"
	}
	return ""
}

// errEmptyImport is a file with none of the lines asked for.
var errEmptyImport = errors.New("empty GTFS import")

// beforeCutover is whether a timetable still has the lines of before an announced
// change (gtfscutovers.go).
func beforeCutover(ctx context.Context, agency, db string, now time.Time) (bool, error) {
	tt, err := openRtTimetable(db)
	if err != nil || tt == nil {
		return false, err
	}
	defer tt.db.Close()
	return evaluateGtfsCutover(ctx, agency, tt, now) != nil, nil
}

// bundlesLookedAt has the bundles compared with the operator's file since the start.
var bundlesLookedAt sync.Map

// awaitsBundle is whether the timetable in use is of before a change that the one
// that comes with Arribo already has: asking "is there a newer file?" would only
// hear no, and keep the old lines.
func awaitsBundle(ctx context.Context, src rtSource, db string, now time.Time) bool {
	if src.bundle == "" || readKept(db) != nil {
		return false
	}
	if _, looked := bundlesLookedAt.Load(src.bundle); looked {
		return false // it was of no use then: the file is asked for as any other
	}
	stale, err := beforeCutover(ctx, src.AgencyID, db, now)
	return err == nil && stale
}

// useBundle puts the timetable that comes with Arribo over the one just
// imported to next when that one is much worse, or still that of before an
// announced change, and says why. It stops by itself: the operator's file is
// good again, or the bundled one has ended.
func useBundle(ctx context.Context, src rtSource, next string, validators gtfsHTTPValidators, empty bool) (*keptTimetable, error) {
	if src.bundle == "" {
		return nil, nil
	}
	bundlesLookedAt.Store(src.bundle, true)
	own := next + "-bundle"
	defer os.Remove(own)
	zip := filepath.Join(srcDataDir(), "gtfs", src.bundle)
	if err := importGTFSContextWithMeta(ctx, src.AgencyID, zip, own, nil, src.staticBBox, src.staticRouteFilter, defaultGTFSZipLimits, validators); err != nil {
		return nil, err
	}
	now := gtfsRefreshNow()
	ours, err := loadAhead(ctx, own, now)
	if err != nil {
		return nil, err
	}
	var theirs timetableLoad // nothing, when the file has none of our lines
	if !empty {
		if theirs, err = loadAhead(ctx, next, now); err != nil {
			return nil, err
		}
	}
	why := ours.worse(theirs)
	if ours.trips > 0 && !empty {
		stale, err := beforeCutover(ctx, src.AgencyID, next, now)
		if err != nil {
			return nil, err
		}
		if stale {
			why = "cutover"
		}
	}
	if why == "" {
		return nil, nil
	}
	k := keptTimetable{Since: now, Reason: why, Lines: [2]int{ours.lines, theirs.lines}, Trips: [2]int{ours.trips, theirs.trips}}
	if old := readKept(gtfsTimetablePath(src.AgencyID)); old != nil {
		k.Since = old.Since
	}
	log.Printf("[GTFS] WARNING %s: the operator's timetable has %d lines and %d trips in %d days; using the one that comes with Arribo (%s: %d and %d)",
		src.AgencyID, theirs.lines, theirs.trips, guardDays, src.bundle, ours.lines, ours.trips)
	return &k, os.Rename(own, next)
}

// replaceTimetable puts the timetable imported to next in the place of the one
// at db, unless it is much worse. The old one must still have service this week
// and be made as we make them now.
func replaceTimetable(ctx context.Context, src rtSource, next, db string) error {
	old, now := readKept(db), gtfsRefreshNow()
	if gtfsImportCurrent(db, src.staticBBox, src.staticRouteFilter) && gtfsPreparedAs(db, src) {
		ours, err := loadAhead(ctx, db, now)
		if err == nil && ours.byDay[0]+ours.byDay[1]+ours.byDay[2]+ours.byDay[3]+ours.byDay[4]+ours.byDay[5]+ours.byDay[6] > 0 {
			theirs, err := loadAhead(ctx, next, now)
			if err != nil {
				return fmt.Errorf("look at the new timetable: %w", err)
			}
			if why := ours.worse(theirs); why != "" && (old == nil || now.Sub(old.Since) < guardKeepFor) {
				return keepTimetable(db, old, keptTimetable{Since: now, Reason: why, Lines: [2]int{ours.lines, theirs.lines}, Trips: [2]int{ours.trips, theirs.trips}})
			} else if why != "" {
				log.Printf("[GTFS] WARNING %s: the new timetable has been as much smaller for two weeks (%d lines, we had %d): used from now", src.AgencyID, theirs.lines, ours.lines)
			}
		}
	}
	if err := os.Rename(next, db); err != nil {
		return err
	}
	if old != nil {
		_ = os.Remove(keptPath(db))
	}
	return nil
}

// errTimetableKept is that a new timetable was read and not used.
type errTimetableKept struct{ keptTimetable }

func (e errTimetableKept) Error() string {
	return fmt.Sprintf("the new timetable is much worse (%s) and is not used: %d lines and %d trips in %d days, ours has %d and %d",
		e.Reason, e.Lines[1], e.Trips[1], guardDays, e.Lines[0], e.Trips[0])
}

func keepTimetable(db string, old *keptTimetable, k keptTimetable) error {
	if old != nil {
		k.Since = old.Since
	}
	if err := writeKept(db, k); err != nil {
		return err
	}
	// Asked for again when it is due, not every hour.
	at := time.Now()
	if err := os.Chtimes(db, at, at); err != nil {
		return err
	}
	return errTimetableKept{k}
}

// addKept says it in a timetable's health entry.
func addKept(entry *Obj, agency string) {
	if k := readKept(gtfsTimetablePath(agency)); k != nil {
		entry.Set("kept", O("since", k.Since.UTC().Format(time.RFC3339), "reason", k.Reason,
			"lines", float64(k.Lines[0]), "newLines", float64(k.Lines[1]), "trips", float64(k.Trips[0]), "newTrips", float64(k.Trips[1])))
	}
}
