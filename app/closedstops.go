package main

// The stops a line does not call at for now. Some operators take a closed stop
// out of their data as if it had never been there: the line's page puts it back,
// said to be closed, with the stop to go to when it is known.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// Moventis writes it before the name of a stop that stands in for a closed
	// one, and gives it the closed one's number.
	movStandInMark = "(Habilitada)"
	// The one a stop stands in for is not further away.
	movStandInM = 1500
	// A notice names its lines and its stops apart. A stop is one of the line's
	// when the line passes this near, and the same stop as another one nearer than
	// the second.
	closedNearLineM = 300
	closedSameM     = 25
)

// closedStop is a stop that is closed, and is not among those of its line.
type closedStop struct {
	rtLineStop
	Dir    string      // of the line, "" when it is not known
	Before string      // the stop it comes before; "" when its place is not known
	Use    *rtLineStop // the one to go to instead
	notice *readAlert
}

// movClosedStops are the stops of a Moventis line whose stand-in is open.
func movClosedStops(g *gcData, code string, prof *rtLineProfile) (out []closedStop) {
	if g == nil || prof == nil {
		return nil
	}
	for i := range prof.Directions {
		d := &prof.Directions[i]
		for _, use := range d.Stops {
			if !strings.HasPrefix(use.Name, movStandInMark) || use.StopCode == "" {
				continue
			}
			was := g.stopWithCode(code, use.StopCode)
			if was == nil || distM(was.Lat, was.Lon, use.Lat, use.Lon) > movStandInM ||
				slices.ContainsFunc(d.Stops, func(s *rtLineStop) bool {
					return s != use && (s.StopCode == was.Code || distM(s.Lat, s.Lon, was.Lat, was.Lon) < closedSameM)
				}) {
				continue
			}
			out = append(out, closedStop{
				rtLineStop: rtLineStop{ID: was.ID, Name: was.Name, Lat: was.Lat, Lon: was.Lon, StopCode: was.Code, Zone: use.Zone},
				Dir:        numToString(float64(d.DirectionID)), Before: use.ID, Use: use,
			})
		}
	}
	return out
}

// stopWithCode is the stop of a line with a number, in the bundled file.
func (g *gcData) stopWithCode(code, number string) *gcStop {
	for i := range g.Lines {
		if ambNormLine(g.Lines[i].Code) != ambNormLine(code) {
			continue
		}
		for _, d := range g.Lines[i].Directions {
			for j := range d.Stops {
				if d.Stops[j].Code == number {
					return &d.Stops[j]
				}
			}
		}
	}
	return nil
}

// closedByNotice is, of the stops a line still has, the notice that closes each.
func closedByNotice(agency, code string, now time.Time) map[string]*readAlert {
	if of, ok := noticeLineOf(agency, code); !ok || of != agency {
		return nil // the ids are the operator's own, not the Generalitat's
	}
	var out map[string]*readAlert
	for id, list := range notices().shut[noticeKey(agency, code)] {
		for i := range list {
			if list[i].inForce(list[i].railAlert, now.Unix()) {
				if out == nil {
					out = map[string]*readAlert{}
				}
				out[id] = &list[i]
				break
			}
		}
	}
	return out
}

// shutStops keeps where the stops of the notices are, by operator.
var shutStops = struct {
	sync.Mutex
	of map[string]shutStopsOf
}{of: map[string]shutStopsOf{}}

type shutStopsOf struct {
	from  *noticeIndex
	tt    *rtTimetable
	stops map[string]rtLineStop
}

// closedStopsOf reads every closed stop of an operator from its timetable, which
// keeps those that no trip calls at.
func closedStopsOf(ctx context.Context, agency string) map[string]rtLineStop {
	tt, err := sharedRailTT.get(agency)
	if err != nil || tt == nil {
		return nil
	}
	x := notices()
	shutStops.Lock()
	kept := shutStops.of[agency]
	shutStops.Unlock()
	if kept.from == x && kept.tt == tt {
		return kept.stops
	}
	ids := map[string]bool{}
	var args []any
	for k, stops := range x.shut {
		if of, _, _ := strings.Cut(k, "\x00"); of != noticeAgency(agency) {
			continue
		}
		for id := range stops {
			if !ids[id] {
				ids[id] = true
				args = append(args, id)
			}
		}
	}
	out := map[string]rtLineStop{}
	for part := range slices.Chunk(args, 400) {
		rows, err := tt.db.QueryContext(ctx, `SELECT stop_id, COALESCE(name, ''), COALESCE(lat, 0), COALESCE(lon, 0) FROM stops WHERE stop_id IN (`+schedulePlaceholders(len(part))+`)`, part...)
		if err != nil {
			return nil
		}
		for rows.Next() {
			var s rtLineStop
			if rows.Scan(&s.ID, &s.Name, &s.Lat, &s.Lon) == nil && s.Name != "" && (s.Lat != 0 || s.Lon != 0) {
				out[s.ID] = s
			}
		}
		if err := rows.Close(); err != nil {
			return nil
		}
	}
	shutStops.Lock()
	shutStops.of[agency] = shutStopsOf{x, tt, out}
	shutStops.Unlock()
	return out
}

// closedStops are the closed stops that are not among those of a line any more.
func closedStops(ctx context.Context, agency, code string, prof *rtLineProfile, now time.Time) []closedStop {
	if prof == nil {
		return nil
	}
	var out []closedStop
	if agency == movAgencyID {
		out = movClosedStops(gencatData(), code, prof)
	}
	shut := closedByNotice(agency, code, now)
	for i := range prof.Directions {
		for _, s := range prof.Directions[i].Stops {
			delete(shut, s.ID)
		}
	}
	if len(shut) == 0 {
		return out
	}
	where := closedStopsOf(ctx, agency)
	var gone []closedStop
	for id, notice := range shut {
		s, ok := where[id]
		if ok && lineGoesBy(prof, s) {
			gone = append(gone, closedStop{rtLineStop: s, notice: notice})
		}
	}
	slices.SortFunc(gone, func(a, b closedStop) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	return append(out, gone...)
}

// lineGoesBy is whether a line passes near a stop that is none of its own.
func lineGoesBy(prof *rtLineProfile, s rtLineStop) bool {
	near := false
	for i := range prof.Directions {
		d := &prof.Directions[i]
		for _, o := range d.Stops {
			if distM(o.Lat, o.Lon, s.Lat, s.Lon) < closedSameM {
				return false // the same one with another number
			}
		}
		if near {
			continue
		}
		path := d.path()
		coords := make([]LatLon, len(path))
		for j, p := range path {
			coords[j] = LatLon{p[0], p[1]}
		}
		cum := cumulativeM(coords)
		if len(cum) > 1 {
			_, m := nearestAlong(LatLon{s.Lat, s.Lon}, coords, cum, 0, cum[len(cum)-1])
			near = m <= closedNearLineM
		}
	}
	return near
}

// why sets what the notice says of a closed stop.
func (a *readAlert) why(o *Obj) {
	if a == nil {
		return
	}
	o.Set("cancelledReason", strOrNil(firstNonEmpty(a.Header, a.Description)))
	o.Set("lang", strOrNil(a.lang))
	o.Set("url", strOrNil(a.URL))
}

func (c *closedStop) json() *Obj {
	o := O("id", c.ID, "name", c.Name, "lat", c.Lat, "lon", c.Lon, "code", or(strOrNil(c.StopCode), c.ID), "zone", strOrNil(c.Zone),
		"isCancelled", true, "cancelledReason", nil, "dirId", strOrNil(c.Dir), "beforeId", strOrNil(c.Before), "useStop", nil)
	if c.Use != nil {
		o.Set("useStop", O("id", c.Use.ID, "name", standInName(c.Use.Name)))
	}
	c.notice.why(o)
	return o
}

// standInName is the name of a stop without the operator's mark.
func standInName(name string) string {
	return strings.TrimSpace(strings.TrimPrefix(name, movStandInMark))
}

// closedBoard is the board of a closed stop that is none of the line's; nil for
// one that is not known.
func closedBoard(ctx context.Context, agency, code, stopID string, prof *rtLineProfile, now time.Time) *Obj {
	for _, c := range closedStops(ctx, agency, code, prof, now) {
		if c.ID == stopID {
			return O("stop", O("id", c.ID, "name", c.Name, "lat", c.Lat, "lon", c.Lon, "agencyId", agency),
				"departures", []any{}, "stopClosed", c.json())
		}
	}
	return nil
}
