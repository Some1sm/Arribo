package main

// The departures of a place, of all its lines together, live where the
// operators give it: /api/stop/<town>/<stop>. What each line answers comes from
// the same board its own page shows.

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"sync"
	"time"
)

const (
	stopBoardAsks    = 14               // boards of lines, the ones that leave first
	stopBoardAtOnce  = 5                // of them
	stopBoardAhead   = 90 * time.Minute // a line that leaves later has only its timetable
	stopBoardRows    = 24
	stopBoardKept    = 10 * time.Second
	stopBoardTimeout = 9 * time.Second
	stopBoardsMax    = 200
)

// stopBoardVisits is how many live boards a minute one address gets: each can
// ask several operators. An open page asks for three.
var stopBoardVisits = newPageVisits(40)

type stopBoard struct {
	done chan struct{}
	at   time.Time
	out  *Obj
}

// stopBoards shares a place's board between those looking at it.
var stopBoards = struct {
	mu sync.Mutex
	of map[string]*stopBoard
}{of: map[string]*stopBoard{}}

func (s *Server) hStopBoard(q *xreq, res *xres) error {
	res.h.Set("Cache-Control", "no-store")
	slug := jsString(q.params.Get("a")) + "/" + jsString(q.params.Get("b"))
	allowed := stopBoardVisits.allow(clientKey(q.ip), nowMs())
	var out *Obj
	s.w.await(func() {
		st := currentPages().stopAt[slug]
		if st == nil {
			return
		}
		stopBoards.mu.Lock()
		b := stopBoards.of[slug]
		mine := b == nil || !b.at.IsZero() && time.Since(b.at) > stopBoardKept
		if mine && !allowed {
			stopBoards.mu.Unlock()
			out = s.boardOf(context.Background(), st, time.UnixMilli(nowMs()), false)
			return
		}
		if mine {
			if len(stopBoards.of) >= stopBoardsMax {
				for k, o := range stopBoards.of {
					if !o.at.IsZero() && time.Since(o.at) > stopBoardKept {
						delete(stopBoards.of, k)
					}
				}
			}
			b = &stopBoard{done: make(chan struct{})}
			stopBoards.of[slug] = b
		}
		stopBoards.mu.Unlock()
		if !mine {
			select {
			case <-b.done:
				out = b.out
			case <-q.r.Context().Done():
			}
			return
		}
		defer func() {
			stopBoards.mu.Lock()
			b.at, b.out = time.Now(), out
			stopBoards.mu.Unlock()
			close(b.done)
		}()
		// Not the visitor's own context: others may be waiting for it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(q.r.Context()), stopBoardTimeout)
		defer cancel()
		out = s.boardOf(ctx, st, time.UnixMilli(nowMs()), true)
	})
	if out == nil {
		res.status = 404
		res.json(O("success", false, "error", "Unknown stop"))
		return nil
	}
	res.json(out)
	return nil
}

// lineAsk is the board of one line in one direction at a place.
type lineAsk struct {
	line   *pageLine
	stopID string
	dir    string
	next   int  // seconds of its next departure in the timetable, or a high number
	live   bool // near enough to ask the operator
	day    *stopLineDay
	got    *Obj // nil when there was no answer
}

// boardOf is what leaves from a place; without live, by the timetable alone.
func (s *Server) boardOf(ctx context.Context, st *pageStop, now time.Time, live bool) *Obj {
	asks := st.asks(stopDayOf(st, now), now)
	slots := make(chan struct{}, stopBoardAtOnce)
	var wait sync.WaitGroup
	for i, a := range asks {
		if !live || !a.live || i >= stopBoardAsks {
			continue
		}
		wait.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			got, err := s.mcpAsk(ctx, "/api/stop", url.Values{"direction": {a.dir}}, O("lineId", a.line.Ref, "stopId", a.stopID), s.hLineStopDepartures)
			if err == nil {
				a.got = got.ObjAt("data")
			}
		})
	}
	wait.Wait()
	out := joinBoards(st, asks, now)
	addLaterOfPlace(ctx, out, st, now)
	return out
}

// addLaterOfPlace puts the next departures of all its lines in an empty board.
func addLaterOfPlace(ctx context.Context, board *Obj, st *pageStop, now time.Time) {
	if len(board.Arr("departures")) > 0 {
		return
	}
	lines := board.Arr("lines")
	list := setLater(ctx, board, currentPages(), st, "", st.Lines, allTheirDays, now, now, now)
	for i, x := range board.Arr("laterDepartures") {
		l := list[i].day.Line
		at := slices.IndexFunc(lines, func(o any) bool { return o.(*Obj).Str("ref") == l.Ref })
		if at < 0 {
			at = len(lines)
			lines = append(lines, l.boardLine())
		}
		x.(*Obj).Set("line", float64(at))
	}
	board.Set("lines", lines)
}

func allTheirDays(*stopLineDay) bool { return true }

// boardLine is how a board names a line.
func (l *pageLine) boardLine() *Obj {
	bg, ink := l.colors()
	return O("ref", l.Ref, "code", l.Code, "name", l.Name, "color", bg, "ink", ink, "page", l.Slug)
}

// asks is the lines that still leave today, or may, the first ones first.
func (st *pageStop) asks(days []*stopLineDay, now time.Time) []*lineAsk {
	const unknown = 1 << 29
	at := int(now.Unix()-serviceNoon(now).Unix()) + 12*3600
	var out []*lineAsk
	i := 0
	for _, l := range st.Lines {
		for di := range l.Dirs {
			d := &l.Dirs[di]
			stop := slices.Index(d.Stops, st)
			if stop < 0 {
				continue
			}
			day := days[i] // stopDay goes through them in this order
			i++
			if day.Ends {
				continue
			}
			next := unknown
			for _, day := range withShort(days[i-1 : i]) {
				for _, secs := range [][]int{day.Secs, day.Night} {
					if i := slices.IndexFunc(secs, func(sec int) bool { return sec >= at-20*60 }); i >= 0 { // one that is late
						next = min(next, secs[i])
					}
				}
			}
			if next == unknown && !day.Unknown {
				continue
			}
			live := next == unknown || next <= at+int(stopBoardAhead/time.Second)
			out = append(out, &lineAsk{line: l, stopID: d.stopID(stop), dir: d.ID, next: next, live: live, day: day})
		}
	}
	slices.SortStableFunc(out, func(a, b *lineAsk) int { return cmp.Compare(a.next, b.next) })
	return out
}

// board is what a line's timetable says, for when its board does not answer.
func (d *stopLineDay) board(now time.Time) *Obj {
	start := serviceNoon(now).Add(-12 * time.Hour)
	deps := []any{}
	for _, n := range nextOf([]*stopLineDay{d}, now, railDepShown) {
		at := start.Add(time.Duration(n.sec) * time.Second)
		if at.Before(now) {
			continue
		}
		o := predictedDeparture("timetable", time.Time{}, &railDeparture{DepartUnix: at.Unix()}, n.day.Toward, "", nil, now)
		if n.day.Approx {
			o.Set("isApproximate", true)
		}
		deps = append(deps, o)
	}
	return O("departures", deps)
}

// joinBoards puts the departures of the lines together, in order.
func joinBoards(st *pageStop, asks []*lineAsk, now time.Time) *Obj {
	type row struct {
		at int64
		o  *Obj
	}
	var rows []row
	var sources []any
	lines, seen := []any{}, map[*pageLine]float64{}
	pending, down := false, false
	for _, a := range asks {
		if a.got == nil {
			a.got = a.day.board(now)
		}
		pending = pending || a.got.Bool("livePending")
		down = down || a.got.Bool("sourceDown")
		if s, _ := a.got.Get("attribution").(string); s != "" && !slices.Contains(sources, any(s)) {
			sources = append(sources, s)
		}
		n, ok := seen[a.line]
		if !ok {
			n = float64(len(lines))
			seen[a.line] = n
			lines = append(lines, a.line.boardLine())
		}
		for _, x := range a.got.Arr("departures") {
			d, _ := x.(*Obj)
			if d == nil {
				continue
			}
			when, ok := parseDateJS(d.Str("expectedIso"))
			if mins, isNum := d.Get("minutesAway").(float64); !ok && isNum {
				when, ok = now.UnixMilli()+int64(mins*60_000), true
			}
			if !ok || when < now.UnixMilli()-60_000 {
				continue
			}
			d.Set("line", n)
			if !truthy(d.Get("destination")) {
				for i := range a.line.Dirs {
					if a.line.Dirs[i].ID == a.dir {
						d.Set("destination", a.line.toward(&a.line.Dirs[i]))
					}
				}
			}
			rows = append(rows, row{when, d})
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int { return cmp.Compare(a.at, b.at) })
	deps := []any{}
	for _, r := range rows[:min(stopBoardRows, len(rows))] {
		deps = append(deps, r.o)
	}
	out := O("success", true, "stop", O("name", st.Name, "slug", st.Slug, "lat", st.Lat, "lon", st.Lon),
		"at", float64(now.UnixMilli()), "lines", lines, "departures", deps, "sources", sources)
	if pending {
		out.Set("livePending", true)
	}
	if down {
		out.Set("sourceDown", true) // one of its lines at least
	}
	return out
}
