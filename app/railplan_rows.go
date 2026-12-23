package main

// Turning the rows of a timetable into rides. A search reads tens of thousands,
// and a row mostly repeats the one before it: only what changed is looked at.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"time"

	"arribo/internal/sqlitec"
)

// eachRow runs a query and calls fn for every row until it returns false,
// without building a value per column.
func eachRow(ctx context.Context, db *sql.DB, q string, args []any, fn func(*sqlitec.Row) bool) error {
	named := make([]driver.NamedValue, len(args))
	for i, a := range args {
		v, err := driver.DefaultParameterConverter.ConvertValue(a)
		if err != nil {
			return err
		}
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return withDriverConn(conn, func(c *sqlitec.Conn) error { return c.Each(ctx, q, named, fn) })
}

// railRowStop is a stop as the rides of one operator carry it.
type railRowStop struct {
	railStop
	id, key string
}

// railRowLine is what all rides of a line have in common on one day. The rows come
// by time, so the line is another one at nearly every trip.
type railRowLine struct {
	name    string
	twin    bool
	cover   *railCover // when published twice
	shut    *lineShut
	dayOnly legHoliday
}

type railRowReader struct {
	agency     string
	leaving    bool
	stops      *railStops
	known      map[string]*railRowStop
	headsigns  railTidyNames
	hidden     map[string]string // lines published twice -> their operator
	mov        *movSnapshot
	movAllowed map[movLegKey]bool

	holiday       *holidayDay // of the day being read; nil when ordinary
	reduced       reducedDay  // of that day
	notices       *noticeIndex
	tracks        map[string][]*trackClosure // with trains through a closed section
	standIn       legHoliday                 // the rows are not that day's: rideEnded or rideGap
	lines         map[string]*railRowLine    // of that day
	line          *railRowLine               // of the last row
	headsign      string
	board, alight *railRowStop // nil before the first row
	last          railLeg
}

// instantRideM is the longest ride of no seconds, between stops with the same minute.
// Above it the trip has one time for all its stops: a bus on request that goes only
// where it was booked (l'Alta Anoia's, 48 villages at 11:00).
const instantRideM = 700

type movLegKey struct{ line, boardStop, alightStop string }

func newRailRowReader(agency string, stops *railStops, leaving bool) *railRowReader {
	r := &railRowReader{agency: agency, leaving: leaving, stops: stops, known: map[string]*railRowStop{}, headsigns: railTidyNames{}, notices: notices(),
		hidden: plannerSuppressedLinesForAgency(agency), movAllowed: map[movLegKey]bool{}}
	r.last.Agency = agency
	if agency == gencatBusAgencyID || strings.HasPrefix(agency, "moventis") {
		if p := movLive.Load(); p != nil {
			if snap := p.snap.Load(); snap != nil && snap.Static != nil {
				r.mov = snap
			}
		}
	}
	return r
}

// on says which day the rows that follow are of.
func (r *railRowReader) on(day time.Time, holiday *holidayDay) {
	r.reduced, r.holiday, r.board = reducedOn(r.agency, day), holiday, nil
	r.lines, r.line = map[string]*railRowLine{}, &railRowLine{}
}

func (r *railRowReader) lineOf(name []byte) *railRowLine {
	l := r.lines[string(name)]
	if l != nil {
		return l
	}
	l = &railRowLine{name: string(name)}
	r.lines[l.name] = l
	switch {
	case r.standIn != 0:
		l.dayOnly = r.standIn
	default:
		l.dayOnly = legHolidayOf(r.holiday.kind(l.name))
		if l.dayOnly == 0 && r.reduced.notice(l.name) != nil {
			l.dayOnly = legHolidayOf(holidayReduced)
		}
	}
	l.shut = r.notices.shutLine(r.agency, l.name, r.tracks)
	operator, hidden := r.hidden[l.name]
	if l.twin = hidden; hidden {
		l.cover = railCoverOf(operator)
	}
	return l
}

func (r *railRowReader) stop(id []byte) *railRowStop {
	s, ok := r.known[string(id)]
	if !ok {
		s = &railRowStop{id: string(id)}
		s.railStop = r.stops.stop(s.id)
		s.name = tidyName(s.name)
		s.key = r.agency + ":" + s.railStop.key
		r.known[s.id] = s
	}
	return s
}

// ride is the ride of one row of buildRailLegsSQL, valid until the next; nil
// when it cannot be taken.
func (r *railRowReader) ride(w *sqlitec.Row, day int64) *railLeg {
	if w.Null(5) || w.Null(7) {
		return nil
	}
	l := &r.last
	if r.board == nil || string(w.Bytes(0)) != l.Trip {
		l.Trip = w.Text(0)
		if name := w.Bytes(1); r.board == nil || string(name) != r.line.name {
			r.line = r.lineOf(name)
			l.Line, l.Holiday, l.Twin = r.line.name, r.line.dayOnly, r.line.twin
		}
		if string(w.Bytes(2)) != r.headsign {
			r.headsign = w.Text(2)
			l.Headsign = r.headsigns.tidy(r.headsign)
		}
		l.Dir = int(w.Int(3))
	}
	if id := w.Bytes(4); r.board == nil || string(id) != r.board.id {
		r.board = r.stop(id)
		l.BoardStop, l.BoardName, l.BoardKey, l.BoardLat, l.BoardLon = r.board.id, r.board.name, r.board.key, r.board.lat, r.board.lon
	}
	if id := w.Bytes(6); r.alight == nil || string(id) != r.alight.id {
		r.alight = r.stop(id)
		l.AlightStop, l.AlightName, l.AlightKey, l.AlightLat, l.AlightLon = r.alight.id, r.alight.name, r.alight.key, r.alight.lat, r.alight.lon
	}
	if w.Int(7) == w.Int(5) && distM(l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon) > instantRideM {
		return nil
	}
	if l.Twin {
		l.Unsure = r.line.cover.joins(r.agency, r.board.railStop, r.alight.railStop)
		if l.Unsure && (!r.leaving || r.agency != gencatBusAgencyID) {
			return nil
		}
	} else {
		l.Unsure = false
	}
	if r.mov != nil {
		key := movLegKey{line: l.Line, boardStop: l.BoardStop, alightStop: l.AlightStop}
		allowed, ok := r.movAllowed[key]
		if !ok {
			allowed = movLegAllowedInSnapshot(r.mov, l.Line, l.BoardLat, l.BoardLon, l.AlightLat, l.AlightLon)
			r.movAllowed[key] = allowed
		}
		if !allowed {
			return nil
		}
	}
	l.Board, l.Alight, l.Stops = day+w.Int(5), day+w.Int(7), int(w.Int(8))
	if shut := r.line.shut; shut != nil {
		l.Holiday = r.line.dayOnly
		if why, _ := shut.ride(l.Trip, l.BoardStop, l.AlightStop, l.Board); why != "" {
			l.Holiday = legHolidayOf(why)
		}
	}
	return l
}
