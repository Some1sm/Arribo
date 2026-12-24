package main

// Can the delay of a line be known? Girona, Lleida, Reus and the like only say
// "a bus in 4 minutes", not which one, so it is set against the timetabled time
// nearest to it. On a line of every 20 minutes whose buses run up to 10 late that
// tells nothing: a bus 12 late is taken for the next one 8 early, and the "on
// time" that came out was close to what chance gives (Reus, December 2026).
//
// It shows in where the buses fall between one timetabled time and the next.
// Where they keep to their times there is a gap that no bus falls in; where they
// do not they fill all of it alike. A line without a gap has its delays left out
// until it has one again.

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	delayPhases      = 10  // parts between one timetabled time and the next
	delayPhaseMin    = 60  // buses before anything is said
	delayPhaseFilled = 0.5 // the emptiest place has this much of the usual: no gap
	delayPhaseFade   = 7 * 24 * time.Hour
	delayPhaseSave   = 10 * time.Minute
)

type delayPhase struct {
	Bins [delayPhases]float64 `json:"bins"`
	At   int64                `json:"at"` // unix s
}

// filled tells that buses pass at any time between two of the timetable.
func (p *delayPhase) filled() bool {
	n, low := 0.0, math.Inf(1)
	for i, v := range p.Bins {
		n += v
		low = math.Min(low, (v+p.Bins[(i+1)%delayPhases])/2)
	}
	return n >= delayPhaseMin && low > delayPhaseFilled*n/delayPhases
}

type delayMatching struct {
	mu    sync.Mutex
	path  string
	lines map[string]map[string]*delayPhase // operator, line
	saved time.Time
}

var delayMatches = sync.OnceValue(func() *delayMatching {
	return newDelayMatching(filepath.Join(serverDataDir(), "delay_matching.json"))
})

func newDelayMatching(path string) *delayMatching {
	m := &delayMatching{path: path, lines: map[string]map[string]*delayPhase{}, saved: time.Now()}
	if b, err := os.ReadFile(path); err == nil {
		err := json.Unmarshal(b, &m.lines)
		if err != nil {
			keepUnreadable(path, err)
		}
		if err != nil || m.lines == nil {
			m.lines = map[string]map[string]*delayPhase{}
		}
	}
	return m
}

// knowable takes in how far a bus is from the nearest time of the timetable
// (seconds, above 0 when after it), with the time to the ones before and after,
// and says whether that can be taken for its delay.
func (m *delayMatching) knowable(agencyID, line string, off, before, after int64, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	by := m.lines[agencyID]
	if by == nil {
		by = map[string]*delayPhase{}
		m.lines[agencyID] = by
	}
	p := by[line]
	if p == nil {
		p = &delayPhase{At: now.Unix()}
		by[line] = p
	}
	w := math.Exp(-math.Max(0, float64(now.Unix()-p.At)) / delayPhaseFade.Seconds())
	for i := range p.Bins {
		p.Bins[i] *= w
	}
	p.At = max(p.At, now.Unix())
	gap := after
	if off < 0 {
		gap = before
	}
	if gap > 0 {
		phase := float64(off)/float64(gap) + 0.5
		p.Bins[int(math.Max(0, math.Min(delayPhases-1, phase*delayPhases)))]++
	}
	if m.path != "" && now.Sub(m.saved) > delayPhaseSave {
		m.saved = now
		if b, err := json.Marshal(m.lines); err == nil {
			go writeJSONAtomicWithRetry(m.path, json.RawMessage(b), "[LiveDelays]", nil, nil)
		}
	}
	return !p.filled()
}

// delaysByGPS tells whether a line's delays are those of the trips its buses are
// seen on, and not of times set against the timetable.
func delaysByGPS(agencyID, line string) bool {
	return gpsDelaysCounted[agencyID] && busSpeedsLive.Load().measures(agencyID, line)
}

// isUnknown tells whether a line's delays cannot be known.
func (m *delayMatching) isUnknown(agencyID, line string) bool {
	m.mu.Lock()
	p := m.lines[agencyID][strings.ToUpper(line)]
	unknown := p != nil && p.filled()
	m.mu.Unlock()
	return unknown && !delaysByGPS(agencyID, line)
}

// unknown lists the lines of an operator whose delays cannot be known.
func (m *delayMatching) unknown(agencyID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var lines []string
	for line, p := range m.lines[agencyID] {
		if p.filled() && !delaysByGPS(agencyID, line) {
			lines = append(lines, line)
		}
	}
	sort.Strings(lines)
	return lines
}

// onlyKnowable leaves out the rows of such lines from before it was noticed.
func onlyKnowable(agencyID string, fn func(*liveDelaySample)) func(*liveDelaySample) {
	unknown := delayMatches().unknown(agencyID)
	if len(unknown) == 0 {
		return fn
	}
	return func(sm *liveDelaySample) {
		if !slices.Contains(unknown, sm.Line) {
			fn(sm)
		}
	}
}

func unknownDelayLines(agencyID string) []any {
	out := []any{}
	own := ownLineCodes(agencyID)
	for _, line := range delayMatches().unknown(agencyID) {
		out = append(out, own(line))
	}
	return out
}
