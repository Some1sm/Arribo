package main

// What is missing from each imported timetable, written into it when it is
// imported: its holes (timetableholes.go) and the last day of each line. The
// boards, the timetables and the planner read it to say "no data" where they
// would say "no service"; the health page and the log warn of the next weeks.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"arribo/internal/sqlitec"
)

// watchKey is where it is kept in gtfs_meta, so that it is read with the last
// day of the timetable.
const watchKey = "watch"

// watchPastDays is how many days before the import are looked at too: they
// say what is normal.
const watchPastDays = 56

// last is the last day the service runs, YYYYMMDD; "" when never.
func (s *serviceDays) last() string {
	out := ""
	for d := range s.added {
		if d > out && !s.removed[d] {
			out = d
		}
	}
	for _, w := range s.weeks {
		end, err := time.ParseInLocation("20060102", w.end, madrid)
		if err != nil {
			continue
		}
		for n := 0; n < 60; n++ { // the end of a file is seldom one of its days
			date := gtfsDay(end.AddDate(0, 0, -n))
			if date <= out || date < w.start {
				break
			}
			if s.on(end.AddDate(0, 0, -n), date) {
				out = date
				break
			}
		}
	}
	return out
}

type watchFile struct {
	Holes []watchHole `json:"holes"`
	Lines []watchLine `json:"lines"`
}

type watchHole struct {
	Date    string `json:"d"`
	Company string `json:"c"`
	Mode    int    `json:"m"`
	Kind    string `json:"k"`
	Trips   int    `json:"t"`
	Normal  int    `json:"n"`
	Lines   int    `json:"l"`
}

type watchLine struct {
	Name    string `json:"n"`
	Route   string `json:"r"`
	Company string `json:"c"`
	Mode    int    `json:"m"`
	Last    string `json:"e"`
}

// writeWatch looks for what a timetable misses and writes it.
func writeWatch(ctx context.Context, db dbRunner, services map[string]*serviceDays, lines []routeService, from, to string) error {
	var f watchFile
	start := gtfsDay(serviceNoon(time.UnixMilli(nowMs())).AddDate(0, 0, -watchPastDays))
	for _, h := range findTimetableHoles(services, lines, max(from, start), to) {
		f.Holes = append(f.Holes, watchHole{h.date, h.company, h.mode, h.kind, h.trips, h.normal, h.lines})
	}
	lastOf := map[string]string{}
	for _, l := range lines { // in order of route
		if n := len(f.Lines); n == 0 || f.Lines[n-1].Route != l.route {
			f.Lines = append(f.Lines, watchLine{Name: l.name, Route: l.route, Company: l.company, Mode: l.mode})
		}
		last, known := lastOf[l.service]
		if s := services[l.service]; !known && s != nil {
			last = s.last()
			lastOf[l.service] = last
		}
		at := &f.Lines[len(f.Lines)-1]
		at.Last = max(at.Last, last)
	}
	text, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO gtfs_meta (key, value) VALUES (?, ?)`, watchKey, string(text))
	return err
}

// ---- reading it ----

type watchedLine struct {
	name, last string
	networks   []network
}

// timetableWatch is what writeWatch found, by the names lines are asked with.
type timetableWatch struct {
	holes []timetableHole // in order of date
	empty map[string]map[network]bool
	lines map[string]*watchedLine // lowercase short name and route id

	stopsMu sync.Mutex
	stops   map[network]map[string]bool // of the networks in empty, see holeStops
}

// noWatch is a timetable imported before it was looked at.
var noWatch = &timetableWatch{}

func readWatch(text string) *timetableWatch {
	var f watchFile
	if text == "" || json.Unmarshal([]byte(text), &f) != nil {
		return noWatch
	}
	w := &timetableWatch{empty: map[string]map[network]bool{}, lines: make(map[string]*watchedLine, 2*len(f.Lines))}
	for _, x := range f.Holes {
		h := timetableHole{network: network{x.Company, x.Mode}, date: x.Date, kind: x.Kind, trips: x.Trips, normal: x.Normal, lines: x.Lines}
		w.holes = append(w.holes, h)
		if h.kind == holeNone {
			if w.empty[h.date] == nil {
				w.empty[h.date] = map[network]bool{}
			}
			w.empty[h.date][h.network] = true
		}
	}
	for _, x := range f.Lines {
		name, route := strings.ToLower(x.Name), strings.ToLower(x.Route)
		for _, k := range slices.Compact([]string{name, route}) {
			l := w.lines[k]
			if l == nil {
				l = &watchedLine{name: x.Name}
				w.lines[k] = l
			}
			l.last = max(l.last, x.Last)
			if n := (network{x.Company, x.Mode}); !slices.Contains(l.networks, n) {
				l.networks = append(l.networks, n)
			}
		}
	}
	return w
}

func (t *rtTimetable) watch(ctx context.Context) *timetableWatch {
	if t == nil || t.db == nil {
		return noWatch
	}
	if w := t.feedHorizon(ctx).watch; w != nil {
		return w
	}
	return noWatch
}

// holeStops are the stops of each network that has nothing on some day. Reading
// the calls of a stop takes long at a busy one, so one trip of each path is read,
// once per timetable.
func (t *rtTimetable) holeStops(ctx context.Context) map[network]map[string]bool {
	w := t.watch(ctx)
	if len(w.empty) == 0 {
		return nil
	}
	w.stopsMu.Lock()
	defer w.stopsMu.Unlock()
	if w.stops != nil {
		return w.stops
	}
	out := map[network]map[string]bool{}
	for _, day := range w.empty {
		for n := range day {
			out[n] = map[string]bool{}
		}
	}
	for n, at := range out {
		err := eachRow(ctx, t.db, `SELECT DISTINCT st.stop_id FROM (
		    SELECT MIN(t.trip_id) AS trip FROM routes r JOIN trips t ON t.route_id = r.route_id
		    WHERE COALESCE(r.gtfs_agency_id, '') = ? AND COALESCE(r.route_type, 3) = ?
		    GROUP BY t.route_id, t.direction_id, t.shape_id, t.headsign, t.stop_count
		  ) p JOIN stop_times st ON st.trip_id = p.trip`, []any{n.company, n.mode}, func(row *sqlitec.Row) bool {
			at[strings.Clone(row.Text(0))] = true
			return true
		})
		if err != nil {
			return nil // asked for again by the next search
		}
	}
	w.stops = out
	return out
}

// missing is whether the timetable has nothing that day for the network of a
// line, which normally runs.
func (w *timetableWatch) missing(code string, day time.Time) bool {
	empty := w.empty[gtfsDay(day)]
	if len(empty) == 0 {
		return false
	}
	l := w.lines[strings.ToLower(code)]
	return l != nil && !slices.ContainsFunc(l.networks, func(n network) bool { return !empty[n] })
}

// ended is the last day of a line whose timetable is over by that day, "" when
// it is not.
func (w *timetableWatch) ended(code string, day time.Time) string {
	if l := w.lines[strings.ToLower(code)]; l != nil && isValidGtfsDate(l.last) && l.last < gtfsDay(day) {
		return l.last
	}
	return ""
}

// timetableEnds tells the last day of an operator's lines whose timetable is
// over, all of it or their own.
func timetableEnds(agency string) func(code string) string {
	day := serviceNoon(time.UnixMilli(nowMs()))
	tt, err := sharedRailTT.get(agency)
	if err != nil || tt == nil {
		return func(string) string { return "" }
	}
	ctx := context.Background()
	if end := tt.feedHorizon(ctx).scheduleEndDate(); isValidGtfsDate(end) && end < gtfsDay(day) {
		return func(string) string { return end }
	}
	return func(code string) string { return tt.watch(ctx).ended(code, day) }
}

// ---- the next weeks, for the health page and the log ----

// aheadHole is a network with holes in the days ahead.
type aheadHole struct {
	timetableHole
	dates []string
}

func (w *timetableWatch) ahead(now time.Time) []*aheadHole {
	from, to := gtfsDay(serviceNoon(now)), gtfsDay(serviceNoon(now).AddDate(0, 0, holeLookAhead))
	var out []*aheadHole
	for _, h := range w.holes {
		if h.date < from || h.date > to {
			continue
		}
		i := slices.IndexFunc(out, func(o *aheadHole) bool { return o.network == h.network && o.kind == h.kind })
		if i < 0 {
			i = len(out)
			out = append(out, &aheadHole{timetableHole: h})
		}
		out[i].dates = append(out[i].dates, h.date)
	}
	return out
}

// lineEnd is the lines whose timetable ends on one day.
type lineEnd struct {
	date  string
	codes []string
}

// linesEnding are the lines that end before the timetable does, in the days
// ahead that a visitor would notice.
func (w *timetableWatch) linesEnding(now time.Time, feedEnd string) []lineEnd {
	from, to := gtfsDay(serviceNoon(now)), gtfsDay(serviceNoon(now).AddDate(0, 0, gtfsExpiringSoonDays))
	byDate := map[string][]string{}
	for k, l := range w.lines {
		if k == strings.ToLower(l.name) && l.last >= from && l.last <= to && l.last < feedEnd {
			byDate[l.last] = append(byDate[l.last], l.name)
		}
	}
	var out []lineEnd
	for d, codes := range byDate {
		slices.Sort(codes)
		out = append(out, lineEnd{d, codes})
	}
	slices.SortFunc(out, func(a, b lineEnd) int { return strings.Compare(a.date, b.date) })
	return out
}

func networkWord(mode int) string {
	switch {
	case mode == 0 || mode >= 900 && mode < 1000:
		return "tram"
	case mode == 1 || mode >= 400 && mode < 500:
		return "metro"
	case mode == 2 || mode >= 100 && mode < 200:
		return "train"
	}
	return "bus"
}

func (t *rtTimetable) companyName(ctx context.Context, id string) string {
	var name sql.NullString
	_ = t.db.QueryRowContext(ctx, `SELECT name FROM agencies WHERE gtfs_agency_id = ? LIMIT 1`, id).Scan(&name)
	return name.String
}

// addWatch puts the holes of the days ahead in a timetable's health entry.
func (t *rtTimetable) addWatch(ctx context.Context, entry *Obj, now time.Time, feedEnd string) {
	addKept(entry, jsString(entry.Get("agencyId")))
	w := t.watch(ctx)
	holes := []any{}
	for _, h := range w.ahead(now) {
		dates := make([]any, len(h.dates))
		for i, d := range h.dates {
			dates[i] = formatGtfsDateISO(d)
		}
		var company any
		if name := t.companyName(ctx, h.company); name != "" {
			company = name
		}
		holes = append(holes, O("kind", h.kind, "mode", networkWord(h.mode), "company", company, "lines", float64(h.lines),
			"trips", float64(h.trips), "normalTrips", float64(h.normal), "dates", dates))
	}
	if len(holes) > 0 {
		entry.Set("holes", holes)
	}
	ending := []any{}
	for _, e := range w.linesEnding(now, feedEnd) {
		ending = append(ending, O("date", formatGtfsDateISO(e.date), "lines", stringSliceToAny(e.codes)))
	}
	if len(ending) > 0 {
		entry.Set("linesEnding", ending)
	}
}

// watchSaid keeps the log to one warning a day for each timetable, and one more
// when it changes.
var watchSaid = struct {
	sync.Mutex
	text map[string]string
}{text: map[string]string{}}

// warnTimetables writes what is wrong with the timetables of the days ahead in
// the log.
func warnTimetables(ctx context.Context, pool *railTimetables, now time.Time) {
	for _, info := range allGTFSFeedOperators() {
		if ctx.Err() != nil {
			return
		}
		tt, err := pool.get(info.ID)
		if err != nil || tt == nil {
			continue
		}
		text := timetableWarning(ctx, tt, now)
		watchSaid.Lock()
		said := watchSaid.text[info.ID]
		key := gtfsDay(serviceNoon(now)) + text
		watchSaid.text[info.ID] = key
		watchSaid.Unlock()
		if text != "" && said != key {
			log.Printf("[GTFS] WARNING %s: %s", info.ID, text)
		}
	}
}

func timetableWarning(ctx context.Context, tt *rtTimetable, now time.Time) string {
	h := tt.feedHorizon(ctx)
	var parts []string
	switch days, status := classifyGtfsFeedHorizon(h.EffectiveEndDate, now, gtfsExpiringSoonThreshold(h)); status {
	case "expired":
		parts = append(parts, "its timetable ended on "+h.EffectiveEndDate)
	case "expiring_soon":
		parts = append(parts, fmt.Sprintf("its timetable ends on %s, in %v days", h.EffectiveEndDate, days))
	case "unknown":
		parts = append(parts, "its timetable has no last day")
	}
	w := tt.watch(ctx)
	for _, a := range w.ahead(now) {
		what := "no " + networkWord(a.mode) + " trips"
		if a.kind == holeFew {
			what = fmt.Sprintf("%d %s trips of %d", a.trips, networkWord(a.mode), a.normal)
		}
		parts = append(parts, fmt.Sprintf("%s on %d days from %s (%d lines normally)", what, len(a.dates), a.dates[0], a.lines))
	}
	for _, e := range w.linesEnding(now, h.EffectiveEndDate) {
		parts = append(parts, fmt.Sprintf("%d lines end on %s", len(e.codes), e.date))
	}
	return strings.Join(parts, "; ")
}

// probeAround moves the days a timetable is read for off the holes of the
// line's network, and lists the day types that are nothing but holes.
func (t *rtTimetable) probeAround(ctx context.Context, code, end string, weekdays *[]time.Time, sat, sun *time.Time) []string {
	w, first := t.watch(ctx), t.feedHorizon(ctx).FirstDay
	if len(w.empty) == 0 && !slices.ContainsFunc(*weekdays, func(d time.Time) bool { return gtfsDay(d) < first }) {
		return nil
	}
	var gaps []string
	hole := func(d time.Time) bool { return w.missing(code, d) || gtfsDay(d) < first }
	if kept := slices.DeleteFunc(slices.Clone(*weekdays), hole); len(kept) > 0 {
		*weekdays = kept
	} else {
		gaps = append(gaps, "weekday")
	}
	for i, day := range []*time.Time{sat, sun} {
		d := *day
		for n := 0; n < holeLookAhead/7 && (hole(d) || isRegionalHoliday(d.UnixMilli())); n++ {
			d = d.AddDate(0, 0, 7)
		}
		if !hole(d) && (end == "" || gtfsDay(d) <= end) {
			*day = d
		} else if hole(*day) {
			gaps = append(gaps, []string{"saturday", "sunday"}[i])
		}
	}
	return gaps
}
