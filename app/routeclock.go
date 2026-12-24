package main

// The time a bus needs to a stop ahead when its trip is not known: along the
// road of its line, by the seconds the line's buses usually take between stops.

import (
	"math"
	"strconv"
	"time"
)

const (
	routeUsualAge  = 3 * time.Hour
	routeClockLast = 2 * time.Minute // an older reading does not say where the bus is
)

// usualSecs is how long each section of a route takes, per stop from the one
// before; a section nobody knows goes at the pace of the rest.
func (r *busSpeedRoute) usualSecs(sums map[speedKey]*speedSum) []float64 {
	type section struct{ from, to string }
	by := map[section]speedSum{}
	metres, real := 0.0, 0.0
	for k, v := range sums {
		if k.Dir == r.dir {
			key := section{k.From, k.To}
			s := by[key]
			s.add(*v)
			by[key] = s
			metres, real = metres+v.Metres, real+v.RealSec
		}
	}
	if metres < 5000 {
		return nil // too little is known of the line
	}
	out := make([]float64, len(r.stops))
	for i := 1; i < len(r.stops); i++ {
		a, b := r.stops[i-1], r.stops[i]
		pace := (b.along - a.along) * real / metres
		out[i] = pace
		if s := by[section{a.name, b.name}]; s.Runs >= usualRunMinRuns {
			n := float64(s.Runs)
			w := n / (n + usualRunTrust)
			out[i] = w*s.RealSec/n + (1-w)*pace
		}
	}
	return out
}

// secsTo is how long a bus takes from its last reading to a stop of its line,
// and when that reading was. ok is false when either is not known.
func (s *busSpeedStore) secsTo(agencyID, line, vehicle string, dir int, stopID string, now time.Time) (sec float64, at int64, ok bool) {
	if s == nil || vehicle == "" {
		return 0, 0, false
	}
	key := busSpeedLineKey{agencyID, line}
	s.mu.Lock()
	l := s.lines[key]
	old := l != nil && now.Sub(l.usualAt) > routeUsualAge
	s.mu.Unlock()
	if l == nil {
		return 0, 0, false
	}
	if old {
		sums, _ := s.sections(agencyID, line, now.AddDate(0, 0, -7*(busSpeedWeeks-1)))
		s.mu.Lock()
		l.usualAt = now
		for _, r := range l.routes {
			r.usual = r.usualSecs(sums)
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range l.routes {
		if r.dir != dir || len(r.usual) != len(r.stops) || len(r.stops) < 2 {
			continue
		}
		tr := s.buses[agencyID+"|"+line+"|"+vehicle+"|"+strconv.Itoa(i)]
		if tr == nil || !tr.placed || now.Unix()-tr.t > int64(routeClockLast/time.Second) || &tr.stops[0] != &r.stops[0] {
			continue
		}
		for j, st := range r.stops { // the first time it passes, where it does twice
			if st.id != stopID || st.along < tr.along-busSpeedParams.stationM {
				continue
			}
			total := 0.0
			for m := j; m > 0; m-- {
				a, b := r.stops[m-1].along, r.stops[m].along
				if b <= tr.along {
					break
				}
				total += r.usual[m] * math.Min(1, (b-math.Max(a, tr.along))/math.Max(1, b-a))
			}
			if g := gpsTripsLive.Load(); g != nil {
				total = atPace(total, g.pace.of(agencyID, float64(now.Unix())))
			}
			return total, tr.t, true
		}
	}
	return 0, 0, false
}

// movGpsEta is secsTo for a Moventis bus, from now on.
func movGpsEta(code string, v ambVeh, trayecto, stopID int, now time.Time) (float64, bool) {
	sec, at, ok := busSpeedsLive.Load().secsTo(movAgencyID, code, v.VehID, trayecto, strconv.Itoa(stopID), now)
	return math.Max(0, sec-float64(now.Unix()-at)), ok
}

// movGpsStopEta is how long a Moventis bus takes to a stop: as its line's buses
// usually do, or at the bus's own speed while that is not known.
func movGpsStopEta(code string, v ambVeh, trayecto, stopID int, km float64, stopsBetween int, now time.Time, age time.Duration) float64 {
	if sec, ok := movGpsEta(code, v, trayecto, stopID, now); ok {
		return sec
	}
	speedKmh := v.SpeedKmh
	if speedKmh < 12 || speedKmh > 65 {
		speedKmh = movDefaultSpeedKmh
	}
	speedKmh = math.Max(18, math.Min(50, speedKmh))
	return math.Max(0, (km/speedKmh)*3600+float64(stopsBetween)*15-math.Max(0, age.Seconds()))
}
