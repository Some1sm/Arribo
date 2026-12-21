package main

// Rolling 24-hour per-stop schedule cache for Moventis lines
// (DATA_DIR/moventis/schedules.json).
//
// Every GetTiemposParada response (both background poller and interactive stop
// clicks) returns today's scheduled departure times ("real":"N", "hora":"HH:MM").
// Previously those were discarded after 30 seconds. This cache merges them by
// (lineID, stopID, dayType) and expires each stop on a staggered 20–24 h TTL
// (deterministic per stopID) so schedules drop off and refresh gradually across
// the day instead of all expiring at once, while never mixing weekday,
// Saturday, and Sunday timetables.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	movSchedMinTTL  = 20 * time.Hour
	movSchedJitterM = 240 // 0..239 min -> staggered 20h..24h expiry
	movSchedSaveGap = 2 * time.Minute
)

// movSchedEntry stores scheduled "HH:MM" departures by destination for one
// (lineID, stopID, dayType).
type movSchedEntry struct {
	ByDest    map[string][]string `json:"byDest"`
	FetchedAt time.Time           `json:"fetchedAt"`
	ExpiresAt time.Time           `json:"expiresAt"`
}

type movSchedStore struct {
	mu       sync.Mutex
	saveMu   sync.Mutex
	path     string
	entries  map[string]*movSchedEntry // "lineID:stopID:dayType"
	dirty    bool
	lastSave time.Time
}

type movSchedFile struct {
	UpdatedAt time.Time                 `json:"updatedAt"`
	Entries   map[string]*movSchedEntry `json:"entries"`
}

func newMovSchedStore(dir string) *movSchedStore {
	s := &movSchedStore{
		entries: map[string]*movSchedEntry{},
	}
	if dir != "" {
		s.path = filepath.Join(dir, "schedules.json")
		s.load()
	}
	return s
}

// movDayType classifies a Madrid-local timestamp so weekday, Saturday, and
// Sunday/holiday schedules never bleed into each other.
func movDayType(now time.Time) string {
	if isRegionalHoliday(now.UnixMilli()) {
		return "sun"
	}
	switch now.In(madrid).Weekday() {
	case time.Saturday:
		return "sat"
	case time.Sunday:
		return "sun"
	default:
		return "wkd"
	}
}

func movSchedKey(lineID, stopID int, dayType string) string {
	return strconv.Itoa(lineID) + ":" + strconv.Itoa(stopID) + ":" + dayType
}

// movSchedTTL returns a deterministic 20–24 h TTL per stop so cached
// schedules expire gradually over the day instead of all at once.
func movSchedTTL(stopID int) time.Duration {
	if stopID < 0 {
		stopID = -stopID
	}
	jitter := time.Duration((stopID*37)%movSchedJitterM) * time.Minute
	return movSchedMinTTL + jitter
}

func (s *movSchedStore) load() {
	if s.path == "" {
		return
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var f movSchedFile
	if err := json.Unmarshal(b, &f); err != nil || f.Entries == nil {
		return
	}
	now := time.Now()
	for k, e := range f.Entries {
		if e != nil && len(e.ByDest) > 0 && now.Before(e.ExpiresAt) {
			s.entries[k] = e
		}
	}
}

func (s *movSchedStore) save(force bool) {
	s.saveAt(force, time.Now())
}

func (s *movSchedStore) saveAt(force bool, now time.Time) {
	if s == nil || s.path == "" {
		return
	}
	s.mu.Lock()
	if !s.dirty || (!force && time.Since(s.lastSave) < movSchedSaveGap) {
		s.mu.Unlock()
		return
	}
	cp := make(map[string]*movSchedEntry, len(s.entries))
	for k, e := range s.entries {
		if e == nil || now.After(e.ExpiresAt) {
			delete(s.entries, k)
			continue
		}
		bd := make(map[string][]string, len(e.ByDest))
		for d, times := range e.ByDest {
			bd[d] = append([]string(nil), times...)
		}
		cp[k] = &movSchedEntry{ByDest: bd, FetchedAt: e.FetchedAt, ExpiresAt: e.ExpiresAt}
	}
	s.dirty = false
	s.lastSave = time.Now()
	s.mu.Unlock()

	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	writeJSONAtomicWithRetry(s.path, movSchedFile{UpdatedAt: now, Entries: cp}, "[MovSched]", &s.mu, func() {
		s.dirty = true
		s.lastSave = time.Time{}
	})
}

// record merges any scheduled ("real":"N") departures from a GetTiemposParada
// response into the rolling cache. Existing times for the same dayType are
// merged so repeated observations over the day accumulate the full day's
// timetable, while expired entries are replaced cleanly.
func (s *movSchedStore) record(stopID int, etas []movStopETA, now time.Time) {
	if s == nil || stopID <= 0 || len(etas) == 0 {
		return
	}
	dt := movDayType(now)
	changed := false
	s.mu.Lock()
	for _, e := range etas {
		if e.LineID <= 0 || len(e.Sched) == 0 {
			continue
		}
		k := movSchedKey(e.LineID, stopID, dt)
		ent := s.entries[k]
		if ent == nil || now.After(ent.ExpiresAt) {
			ent = &movSchedEntry{
				ByDest:    map[string][]string{},
				FetchedAt: now,
				ExpiresAt: now.Add(movSchedTTL(stopID)),
			}
			s.entries[k] = ent
		}
		dest := strings.TrimSpace(e.Dest)
		seen := map[string]bool{}
		for _, t := range ent.ByDest[dest] {
			seen[t] = true
		}
		added := false
		for _, t := range e.Sched {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				ent.ByDest[dest] = append(ent.ByDest[dest], t)
				added = true
			}
		}
		if added {
			sort.Strings(ent.ByDest[dest])
			ent.FetchedAt = now
			changed = true
		}
	}
	if changed {
		s.dirty = true
	}
	s.mu.Unlock()
	if changed {
		s.saveAt(false, now)
	}
}

// lookup returns cached scheduled departures (by destination) for
// (lineID, stopID) on now's dayType, or nil if absent or expired.
func (s *movSchedStore) lookup(lineID, stopID int, now time.Time) map[string][]string {
	return s.lookupForDay(lineID, stopID, now, now)
}

// lookupForDay returns cached scheduled departures (by destination) for
// (lineID, stopID) on day's dayType, validating expiry against now.
func (s *movSchedStore) lookupForDay(lineID, stopID int, day, now time.Time) map[string][]string {
	if s == nil || lineID <= 0 || stopID <= 0 {
		return nil
	}
	k := movSchedKey(lineID, stopID, movDayType(day))
	s.mu.Lock()
	defer s.mu.Unlock()
	ent := s.entries[k]
	if ent == nil {
		return nil
	}
	if now.After(ent.ExpiresAt) {
		delete(s.entries, k)
		s.dirty = true
		return nil
	}
	out := make(map[string][]string, len(ent.ByDest))
	for d, times := range ent.ByDest {
		out[d] = append([]string(nil), times...)
	}
	return out
}

// movMatchRouteStrict finds the best direction index and clean destination label
// for a Moventis trayecto string (handling both short destinations like
// "Barcelona" and full route labels like "(C10) BCN - MATARÓ (PER LA NII)"),
// returning ok=false when no static route matches.
func movMatchRouteStrict(routes []movRoute, dest string) (string, string, bool) {
	// If the label has "ORIGIN - DEST", match the destination side first so
	// "(C10) BCN - MATARÓ" matches Mataró rather than BCN.
	destSide := dest
	if idx := strings.Index(dest, " - "); idx >= 0 {
		destSide = dest[idx+3:]
	}
	matchIn := func(candidate string) *movRoute {
		norm := foldStationName(candidate)
		if norm == "" {
			return nil
		}
		for i := range routes {
			rd := foldStationName(routes[i].Dest)
			if rd == "" {
				continue
			}
			if rd == norm || strings.Contains(norm, rd) || strings.Contains(rd, norm) ||
				(rd == "bcn" && strings.Contains(norm, "barcelona")) ||
				(rd == "barcelona" && strings.Contains(norm, "bcn")) {
				return &routes[i]
			}
		}
		return nil
	}
	rt := matchIn(destSide)
	if rt == nil && destSide != dest {
		rt = matchIn(dest)
	}
	if rt != nil {
		return numToString(float64(movDirectionOf(routes, rt.Trayecto))), movCleanDest(dest, rt), true
	}
	return "", movCleanDest(dest, nil), false
}

// movCachedSchedForDirDay returns cached HH:MM departures for (lineID, stopID)
// matching dirStr on day's dayType (validated against now), skipping entries
// whose destination does not strictly match any static route.
func movCachedSchedForDirDay(store *movSchedStore, lineID, stopID int, dirStr string, routes []movRoute, day, now time.Time) []string {
	if store == nil {
		return nil
	}
	byDest := store.lookupForDay(lineID, stopID, day, now)
	if len(byDest) == 0 {
		return nil
	}
	var out []string
	for dest, times := range byDest {
		if d, _, ok := movMatchRouteStrict(routes, dest); ok && d == dirStr {
			out = append(out, times...)
		}
	}
	return out
}

// movSchedForDirDay returns a per-day schedule resolver for matchMovSchedByDay
// that applies liveSched only on days matching now's dayType and merges cached
// schedules for each candidate day.
func movSchedForDirDay(store *movSchedStore, lineID, stopID int, dirStr string, routes []movRoute, liveSched []string, now time.Time) func(time.Time) []string {
	nowDayType := movDayType(now)
	return func(day time.Time) []string {
		var merged []string
		if len(liveSched) > 0 && movDayType(day) == nowDayType {
			merged = append(merged, liveSched...)
		}
		if cached := movCachedSchedForDirDay(store, lineID, stopID, dirStr, routes, day, now); len(cached) > 0 {
			merged = append(merged, cached...)
		}
		return merged
	}
}
