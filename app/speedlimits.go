package main

// What the road (or the track) allows between two stops, and what that says of
// a timetable. src/data/speed_limits.csv is written by scripts/speed_limits.js
// from OpenStreetMap.
//
// Timetables go in whole minutes, so between two stops 400 m apart they may ask
// for 80 km/h in a town and, on the motorway that follows, for 40. The minutes
// themselves are right over a longer stretch. spreadSchedule therefore joins
// short sections until their time means something and shares it out by how long
// each takes at its limit. Nothing is added or taken: a line's total stays.

import (
	"bufio"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	limitStopM      = 50.0  // a stop may have moved this much since the file was written
	limitDetour     = 1.35  // a way this much longer or shorter is another one
	spreadMinSec    = 300.0 // from here on the minutes of a timetable are precise enough
	spreadMaxSec    = 1200.0
	spreadRound     = 30.0 // the median of two whole minutes may be a half
	limitSureShare  = 50.0 // % of a way whose limit is on the map, to call a timetable impossible
	limitTightShare = 0.95
	realOverLimit   = 1.2 // drivers do pass the limit; beyond this it is the measurement
	realOverGuess   = 2.0 // where the limit is only the general one
)

type speedLimit struct {
	from, to               [2]float64
	metres                 float64
	average                float64 // km/h, driving at the limit all the way
	low, high, knownOnRoad float64
}

type limitIndex map[[2]int][]speedLimit

func readSpeedLimits(path string) (limitIndex, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	idx := limitIndex{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		parts := strings.Split(lines.Text(), ",")
		if strings.HasPrefix(lines.Text(), "#") || len(parts) != 9 {
			continue
		}
		var n [9]float64
		for i, p := range parts {
			if n[i], err = strconv.ParseFloat(p, 64); err != nil {
				return nil, err
			}
		}
		if n[4] <= 0 || n[5] <= 0 {
			continue
		}
		l := speedLimit{from: [2]float64{n[0] / 1e5, n[1] / 1e5}, to: [2]float64{n[2] / 1e5, n[3] / 1e5},
			metres: n[4], average: n[5], low: n[6], high: n[7], knownOnRoad: n[8]}
		c := roadCell(l.from)
		idx[c] = append(idx[c], l)
	}
	return idx, lines.Err()
}

var speedLimits = sync.OnceValue(func() limitIndex {
	idx, err := readSpeedLimits(filepath.Join(srcDataDir(), "speed_limits.csv"))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("[Speeds] Could not load speed_limits.csv: %v", err)
	}
	return idx
})

// between is the limit of the way from a to b, nil if it is not known.
func (idx limitIndex) between(a, b LatLon, metres float64) *speedLimit {
	cell := roadCell([2]float64{a.Lat, a.Lon})
	var best *speedLimit
	bestOff := math.Inf(1)
	for y := cell[0] - 1; y <= cell[0]+1; y++ {
		for x := cell[1] - 1; x <= cell[1]+1; x++ {
			for i := range idx[[2]int{y, x}] {
				l := &idx[[2]int{y, x}][i]
				da, db := distM(a.Lat, a.Lon, l.from[0], l.from[1]), distM(b.Lat, b.Lon, l.to[0], l.to[1])
				if da > limitStopM || db > limitStopM || da+db >= bestOff {
					continue
				}
				if metres > 0 && (metres > l.metres*limitDetour+100 || l.metres > metres*limitDetour+100) {
					continue
				}
				best, bestOff = l, da+db
			}
		}
	}
	return best
}

// drivePace is how a kind of vehicle moves between two stops.
type drivePace struct {
	accel, stopSec float64 // m/s2 off and to a stop; the usual time at one
	usualKmh       float64 // stands in where the limit is not known
}

var (
	busPace  = drivePace{accel: 1.0, stopSec: 15, usualKmh: 50}
	railPace = drivePace{accel: 0.8, stopSec: 35, usualKmh: 90}
)

// quickest is the time from standing to standing without passing the limit.
func (p drivePace) quickest(metres, kmh float64) float64 {
	v := kmh / 3.6
	if metres < v*v/p.accel {
		return 2 * math.Sqrt(metres/p.accel)
	}
	return metres/v + v/p.accel
}

func paceOf(agencyID string) drivePace {
	if speedAgencies[agencyID] || isTramAgency(agencyID) {
		return railPace
	}
	return busPace
}

// timedSection is a section with a time: what a timetable gives it, or what
// it really took.
type timedSection struct {
	metres, sec float64 // sec < 0: not known
	limit       *speedLimit
	shared      float64 // what sharing out makes of sec; < 0 if it means nothing
	overLimit   bool    // too little even without stopping at the limit all the way
}

type sectionGroup struct {
	from, to              int // sections[from:to]
	sec, soonest, weight  float64
	legal, metres, onSure float64 // time at the limit without a stop; metres whose limit is on the map
}

func (g sectionGroup) with(b sectionGroup) sectionGroup {
	return sectionGroup{min(g.from, b.from), max(g.to, b.to), g.sec + b.sec, g.soonest + b.soonest, g.weight + b.weight,
		g.legal + b.legal, g.metres + b.metres, g.onSure + b.onSure}
}

// shareOut joins the groups tooShort says with the neighbour that has more time
// to spare, and gives each section its part of the time of its group.
func shareOut(sections []timedSection, pace drivePace, tooShort func(sectionGroup) bool, done func(sectionGroup)) {
	finish := func(groups []sectionGroup) {
		spare := func(i int) float64 { return groups[i].sec / groups[i].weight }
		for len(groups) > 1 {
			worst := -1
			for i, g := range groups {
				if tooShort(g) && (worst < 0 || spare(i) < spare(worst)) {
					worst = i
				}
			}
			if worst < 0 {
				break
			}
			left := worst - 1
			if left < 0 || (worst+1 < len(groups) && spare(worst+1) > spare(left)) {
				left = worst
			}
			groups[left] = groups[left].with(groups[left+1])
			groups = append(groups[:left+1], groups[left+2:]...)
		}
		for _, g := range groups {
			for i := g.from; i < g.to; i++ {
				sections[i].shared = g.sec * sections[i].weight(pace) / g.weight
			}
			done(g)
		}
	}
	var run []sectionGroup
	for i := range sections {
		s := &sections[i]
		if s.shared = s.sec; s.sec < 0 || !(s.metres > 0) {
			finish(run)
			run = nil
			continue
		}
		g := sectionGroup{from: i, to: i + 1, sec: s.sec, weight: s.weight(pace), metres: s.metres}
		if s.limit != nil {
			g.soonest, g.legal = pace.quickest(s.metres, s.limit.average), s.metres/s.limit.average*3.6
			g.onSure = s.metres * s.limit.knownOnRoad / 100
		}
		run = append(run, g)
	}
	finish(run)
}

func (s *timedSection) weight(pace drivePace) float64 {
	kmh := pace.usualKmh
	if s.limit != nil {
		kmh = s.limit.average
	}
	return pace.quickest(s.metres, kmh) + pace.stopSec
}

// spreadSchedule shares out the times of a timetable.
func spreadSchedule(sections []timedSection, pace drivePace) {
	rounded := true
	for _, s := range sections {
		rounded = rounded && (s.sec < 0 || math.Mod(s.sec, spreadRound) == 0)
	}
	short := func(g sectionGroup) bool { return rounded && g.sec < spreadMinSec }
	shareOut(sections, pace, func(g sectionGroup) bool {
		return short(g) || (g.sec < g.soonest*limitTightShare && g.sec < spreadMaxSec)
	}, func(g sectionGroup) {
		if g.sec >= g.legal*limitTightShare {
			return
		}
		for i := g.from; i < g.to; i++ {
			if short(g) {
				sections[i].shared = -1 // a minute or two on its own: rounding, not a demand
			} else {
				sections[i].overLimit = g.onSure*100 >= g.metres*limitSureShare
			}
		}
	})
}

// spreadReal does it for measured times. A vehicle is taken to move evenly
// between two readings, which moves seconds from a section to the next: one
// passed far faster than its limit allows took them from its neighbours.
func spreadReal(sections []timedSection, pace drivePace) {
	shareOut(sections, pace, func(g sectionGroup) bool {
		over := realOverLimit
		if g.onSure*100 < g.metres*limitSureShare {
			over = realOverGuess
		}
		return g.sec*over < g.soonest && g.sec < spreadMinSec
	}, func(sectionGroup) {})
}
