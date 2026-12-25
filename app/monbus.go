package main

// Monbus and La Hispano Igualadina: arrival times from the operator's own
// public "Temps real" pages (catalunya.monbus.es/tempsreal, no login). The
// timetable is the Generalitat's (gencatbus.go).
//
//   GET servicesdkr.mybusmanage.com/monbus/<stop>   {"departureTimes":[…]}
//
// An answer lists the next departures of a stop: line, when the trip left its
// first stop, scheduled and predicted time here, the bus's number, and whether
// a bus is being followed ("online") or it is only the timetable. There are no
// coordinates and the trip numbers are not the Generalitat's: a trip is found by
// its line and the minute it starts. From there on the buses are placed as TMB's
// are (tripruns.go) and marked as estimated, and their delays reach the stop
// boards and the planner.
//
// The pace is low on purpose: one request every few seconds at most, and a stop
// where nothing is followed is asked every ten minutes.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	monbusHost        = "servicesdkr.mybusmanage.com"
	monbusAttribution = "Monbus · Previsions del seu web (font no oficial)"
	monbusSourceName  = "monbus_predictions"
	monbusRequestGap  = 5 * time.Second
	monbusLiveEvery   = time.Minute
	monbusQuietEvery  = 10 * time.Minute
	monbusLiveFor     = 20 * time.Minute // a stop is asked often this long after its last followed bus
	monbusAnswerAge   = 4 * time.Minute
	monbusMaxAhead    = 45 * 60 // seconds: the motorway stretches have no stops
	monbusNameTimeOff = 15 * 60 // seconds between the two timetables at one stop
)

func monbusEnabled() bool { return os.Getenv("ARRIBO_MONBUS") == "1" }

// monbusStop is a stop of the website and the name it gives it.
type monbusStop struct {
	code, name string
	agency     string // whose timetable its lines are in; the Generalitat's without one
}

type monbusTime int64

func (n *monbusTime) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err != nil {
		return nil // null or empty: 0
	}
	*n = monbusTime(v)
	return nil
}

type monbusRow struct {
	Line    string     `json:"lineCode"`
	Asked   string     `json:"timeStamp"`
	InSec   monbusTime `json:"departureTime"`
	Theoric monbusTime `json:"theoricTime"`
	Start   monbusTime `json:"tripStart"`
	Online  bool       `json:"online"`
	Number  string     `json:"vehicleCode"`
}

// monbusSeen is a followed bus due at a stop.
type monbusSeen struct {
	line, number string
	start        int64 // second of the service day the trip leaves
	day          time.Time
	theoric, at  int64
}

func parseMonbusTimes(body []byte, now time.Time) ([]monbusSeen, error) {
	var answer struct {
		Rows []monbusRow `json:"departureTimes"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, errors.New("unexpected answer")
	}
	var out []monbusSeen
	for _, r := range answer.Rows {
		if !r.Online || r.Line == "" || r.Theoric <= 0 || r.Start < 0 || r.InSec < 0 || r.InSec > 3*3600 {
			continue
		}
		asked, err := time.ParseInLocation("2006-01-02 15:04:05", r.Asked, madrid)
		if err != nil {
			asked = now
		} else if asked.Sub(now).Abs() > 10*time.Minute {
			continue // an old answer, or a clock that is wrong
		}
		// The service day is the one on which the trip left before this stop.
		theoric := time.Unix(int64(r.Theoric), 0).In(madrid)
		day := gtfsServiceDayRefDate(theoric.Year(), theoric.Month(), theoric.Day())
		if day.Unix()+int64(r.Start) > theoric.Unix() {
			prev := theoric.AddDate(0, 0, -1)
			day = gtfsServiceDayRefDate(prev.Year(), prev.Month(), prev.Day())
		}
		out = append(out, monbusSeen{
			line: strings.TrimSpace(r.Line), number: strings.TrimSpace(r.Number), start: int64(r.Start), day: day,
			theoric: int64(r.Theoric), at: asked.Unix() + int64(r.InSec),
		})
	}
	return out, nil
}

var (
	reMonbusNumber  = regexp.MustCompile(`^[Ll]?(\d{3,4})$`)
	reMonbusWord    = regexp.MustCompile(`[\p{L}\d]+`)
	reMonbusShelter = regexp.MustCompile(`^M[BL]\d{4}$`)
)

// monbusTownLines are the lines it calls by a name, by ours.
var monbusTownLines = map[string]string{"Urbà Esparreguera": "L1114", "Urbà Abrera": "ABR-Urbà"}

// monbusLineCode is our code of a line of the website: "0371" is the
// Generalitat's L0371; "e6" and "0490" are in the line's name, as "(e6) …".
func monbusLineCode(op *rtCatalogOp, theirs string) string {
	if op == nil {
		return ""
	}
	if town := monbusTownLines[theirs]; town != "" {
		if slices.ContainsFunc(op.Lines, func(r rtRoute) bool { return r.Code == town }) {
			return town
		}
		return ""
	}
	short := strings.TrimLeft(theirs, "0")
	want, label := "", "("+strings.ToLower(short)+")"
	if m := reMonbusNumber.FindStringSubmatch(theirs); m != nil {
		want = "L" + strings.Repeat("0", 4-len(m[1])) + m[1]
	}
	named := ""
	for i := range op.Lines {
		r := &op.Lines[i]
		if !isMonbusSubAgency(r.SubAgency) {
			continue
		}
		if r.Code == want {
			return want
		}
		if strings.HasPrefix(strings.ToLower(r.Name), label) || strings.EqualFold(r.sourceCode(), short) {
			named = r.Code
		}
	}
	return named
}

// monbusNameShare is how much two names of a stop have in common, 0 to 1. A
// number alone is nothing beside other words: many streets have a 7.
func monbusNameShare(a, b string) float64 {
	words := func(s string) map[string]bool {
		out := map[string]bool{}
		for _, w := range reMonbusWord.FindAllString(foldAccents(s), -1) {
			switch w {
			case "av", "avinguda", "avda", "c", "carrer", "pl", "placa", "ctra", "carretera", "de", "del", "la", "el", "d", "l", "les", "els", "sentit", "bcn", "barcelona", "parada":
			default:
				out[w] = true
			}
		}
		return out
	}
	x, y := words(a), words(b)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	n, worded := 0, len(x) == 1 && len(y) == 1
	for w := range x {
		if y[w] {
			n++
			worded = worded || strings.Trim(w, "0123456789") != ""
		}
	}
	if !worded {
		return 0
	}
	return float64(n) / float64(min(len(x), len(y)))
}

// monbusSameStop says how sure a stop of the website is one of the timetable:
// the shelter's number ("MB0233"), when it has one, ends the timetable's name.
func monbusSameStop(site monbusStop, name string) float64 {
	if reMonbusShelter.MatchString(site.code) && strings.HasSuffix(name, " "+site.code) {
		return 2
	}
	return monbusNameShare(site.name, name)
}

// callAt is the place of a trip the website's stop stands for: the one with its
// number or name at about its time. When none has it, the bus's delay is put on the stop
// it passes at that time.
func (t *plannedTrip) callAt(site monbusStop, s monbusSeen) (call tripCall, share float64) {
	sec := s.theoric - s.day.Unix()
	near := 0
	best, bestOff := -1, 0.0
	for i, st := range t.pat.stops {
		off := math.Abs(float64(int64(t.secs[i]) - sec))
		if off < math.Abs(float64(int64(t.secs[near])-sec)) {
			near = i
		}
		if off > monbusNameTimeOff {
			continue
		}
		if n := monbusSameStop(site, st.Name); n > share || (n > 0 && n == share && off < bestOff) {
			best, share, bestOff = i, n, off
		}
	}
	if best >= 0 && share >= 0.5 {
		return tripCall{best, s.at}, share
	}
	return tripCall{near, s.day.Unix() + int64(t.secs[near]) + s.at - s.theoric}, 0
}

type monbusAsked struct {
	at, liveAt time.Time
	failed     time.Time // the last try, when it got no answer
	seen       []monbusSeen
}

type monbusSnapshot struct {
	at   time.Time
	runs []tripRun
}

func (s *monbusSnapshot) fresh(now time.Time) bool {
	return s != nil && now.Sub(s.at) <= monbusAnswerAge
}

// monbusClient belongs to its poller; only the snapshots are read by others.
type monbusClient struct {
	baseURL string
	http    *http.Client
	stops   []monbusStop
	asked   []monbusAsked // one per stop
	nets    [len(monbusAgencies)]monbusNet
	fails   pollFailures
}

// monbusAgencies are the timetables its lines are in: Abrera's town bus is not
// in the Generalitat's.
var monbusAgencies = [...]string{gencatBusAgencyID, atmUrbanAgencyID}

type monbusNet struct {
	book  tripBook
	found map[string][]string // line, day and start -> the trips that leave then
	snap  atomic.Pointer[monbusSnapshot]
}

// net is the part of the client whose lines are in a timetable.
func (c *monbusClient) net(agencyID string) *monbusNet {
	for i, id := range monbusAgencies {
		if c != nil && id == agencyID {
			return &c.nets[i]
		}
	}
	return nil
}

func (s monbusStop) agencyID() string {
	if s.agency == "" {
		return gencatBusAgencyID
	}
	return s.agency
}

var (
	monbusLive   atomic.Pointer[monbusClient]
	monbusSource = webSource{"monbus:" + monbusHost, upstreamBackoffConfig{Base: time.Minute, Min: 30 * time.Second, Max: 30 * time.Minute}, 2 << 20}
)

func newMonbusClient(baseURL string, client *http.Client, stops []monbusStop) *monbusClient {
	return &monbusClient{baseURL: baseURL, http: client, stops: stops, asked: make([]monbusAsked, len(stops))}
}

func (c *monbusClient) ask(ctx context.Context, i int, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/monbus/"+url.PathEscape(c.stops[i].code), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	body, err := monbusSource.ask(c.http, req)
	if err != nil {
		return err
	}
	seen, err := parseMonbusTimes(body, now)
	if err != nil {
		return err
	}
	a := &c.asked[i]
	a.at, a.seen = now, seen
	for _, s := range seen {
		if s.day.Unix()+s.start <= now.Unix() {
			a.liveAt = now
		}
	}
	return nil
}

// due is the stop to ask next and how long until then.
func (c *monbusClient) due(now time.Time) (stop int, wait time.Duration) {
	wait = monbusQuietEvery
	for i := range c.asked {
		a := &c.asked[i]
		every := monbusQuietEvery
		if now.Sub(a.liveAt) <= monbusLiveFor {
			every = monbusLiveEvery
		}
		tried := a.at
		if a.failed.After(tried) {
			tried = a.failed
		}
		if left := tried.Add(every).Sub(now); left < wait {
			stop, wait = i, left
		}
	}
	return stop, wait
}

// tripsAt lists the trips of a line that leave their first stop at a second of
// a service day, with a minute to spare.
func (c *monbusNet) tripsAt(ctx context.Context, line string, day time.Time, start int64) ([]string, error) {
	date := day.Add(12 * time.Hour).In(madrid)
	ymd := date.Format("20060102")
	key := line + "|" + ymd + "|" + strconv.FormatInt(start, 10)
	if ids, ok := c.found[key]; ok {
		return ids, nil
	}
	rows, err := c.book.tt.db.QueryContext(ctx, `SELECT t.trip_id FROM routes r JOIN trips t ON t.route_id = r.route_id
		 WHERE r.short_name = ?1 AND t.service_id IN (
		    SELECT service_id FROM calendar WHERE start_date <= ?2 AND end_date >= ?2 AND `+gtfsWeekdayColumn[date.Weekday()]+` = 1
		    UNION SELECT service_id FROM calendar_dates WHERE date = ?2 AND exception_type = 1
		    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?2 AND exception_type = 2)
		   AND (SELECT COALESCE(st.departure_sec, st.arrival_sec) FROM stop_times st WHERE st.trip_id = t.trip_id ORDER BY st.stop_sequence LIMIT 1) BETWEEN ?3 - 60 AND ?3 + 60
		 ORDER BY t.trip_id`, line, ymd, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if c.found == nil || len(c.found) > 5000 {
		c.found = map[string][]string{}
	}
	c.found[key] = ids
	return ids, nil
}

// rebuild turns the answers of the last minutes into the trips on the road.
func (c *monbusClient) rebuild(ctx context.Context, tt *rtTimetable, op *rtCatalogOp, now time.Time) error {
	n := c.net(op.AgencyID)
	if n.book.tt != tt {
		clear(n.found)
	}
	n.book.use(tt)
	snap := &monbusSnapshot{}
	type sighting struct {
		call  tripCall
		asked time.Time
	}
	calls := map[string][]sighting{}
	runs := map[string]*tripRun{}
	lines := map[string]string{}
	for i := range c.asked {
		a := &c.asked[i]
		if now.Sub(a.at) > monbusAnswerAge || c.stops[i].agencyID() != op.AgencyID {
			continue
		}
		if a.at.After(snap.at) {
			snap.at = a.at
		}
		for _, s := range a.seen {
			line, ok := lines[s.line]
			if !ok {
				line = monbusLineCode(op, s.line)
				lines[s.line] = line
			}
			if line == "" {
				continue
			}
			ids, err := n.tripsAt(ctx, line, s.day, s.start)
			if err != nil {
				return err
			}
			var trip *plannedTrip
			var call tripCall
			best := -1.0
			for _, id := range ids { // both ways may leave at once: the name tells
				t, err := n.book.trip(ctx, id)
				if err != nil {
					return err
				}
				if t == nil {
					continue
				}
				if at, share := t.callAt(c.stops[i], s); share > best {
					trip, call, best = t, at, share
				}
			}
			if trip == nil || (len(ids) > 1 && best == 0) {
				continue
			}
			run := runs[trip.id]
			if run == nil {
				run = &tripRun{trip: trip, dayRef: s.day.Unix(), maxAhead: monbusMaxAhead, number: s.number}
				runs[trip.id] = run
			}
			if a.at.After(run.at) {
				run.at, run.number = a.at, s.number
			}
			calls[trip.id] = append(calls[trip.id], sighting{call, a.at})
		}
	}
	used := make(map[string]bool, len(runs))
	ids := make([]string, 0, len(runs))
	for id := range runs {
		used[id], ids = true, append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		run, list := runs[id], calls[id]
		// The newest answers decide; an older one stays only if it fits.
		sort.SliceStable(list, func(i, j int) bool { return list[i].asked.After(list[j].asked) })
		for _, s := range list {
			fits := true
			for _, had := range run.calls {
				if s.call.stop == had.stop || (s.call.stop < had.stop) != (s.call.at < had.at) {
					fits = false
				}
			}
			if fits {
				run.calls = append(run.calls, s.call)
			}
		}
		sort.Slice(run.calls, func(i, j int) bool { return run.calls[i].stop < run.calls[j].stop })
		if next := run.next(now); next >= 0 {
			run.doubtful = run.delaySec(next) < -runMaxEarly
		}
		snap.runs = append(snap.runs, *run)
	}
	n.book.keep(used)
	n.snap.Store(snap)
	recordRunDelays(op.AgencyID, snap.runs, now)
	return nil
}

func (c *monbusClient) step(ctx context.Context, now time.Time) time.Duration {
	i, wait := c.due(now)
	if wait > 0 {
		return max(wait, monbusRequestGap)
	}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := c.ask(rctx, i, now)
	c.fails.note(ctx, "[Monbus]", err)
	sourcesHealth.note(ctx, srcMonbus, err, now)
	if err != nil {
		c.asked[i].failed = now // its turn comes again; what it said before is no newer
		return min(monbusRequestGap<<min(int(c.fails), 7), monbusQuietEvery)
	}
	agencyID := c.stops[i].agencyID()
	if tt, err := sharedRailTT.get(agencyID); err == nil && catalogOp(agencyID) != nil {
		if err := c.rebuild(rctx, tt, catalogOp(agencyID), now); err != nil && ctx.Err() == nil {
			log.Printf("[Monbus] timetable: %v", err)
		}
	}
	return monbusRequestGap
}

// ---- what the website shows ----

// monbusSnap is what is known now of its lines in a timetable, nil without any.
func monbusSnap(agencyID string, now time.Time) *monbusSnapshot {
	if n := monbusLive.Load().net(agencyID); n != nil {
		if snap := n.snap.Load(); snap.fresh(now) {
			return snap
		}
	}
	return nil
}

func monbusBuses(agencyID, line, direction string, now time.Time) []feedBus {
	snap := monbusSnap(agencyID, now)
	if snap == nil {
		return nil
	}
	out := runBuses(snap.runs, line, direction, now)
	for i := range out {
		b := &out[i]
		b.agencyID, b.agencyName, b.source, b.attribution = agencyID, "Monbus", monbusSourceName, monbusAttribution
		b.color, b.unofficial = "#D50055", true
	}
	return out
}

func monbusLineBuses(op *rtCatalogOp, code, direction string, now time.Time) []any {
	return feedBusesJSON(monbusBuses(op.AgencyID, code, direction, now), op, nil, now)
}

// monbusAllVehicles leaves out the lines AMB or Monbus GPS gives the GPS of.
func monbusAllVehicles(now time.Time, box *trainBox) []any {
	measured := map[string]bool{}
	var kept []feedBus
	for _, b := range monbusBuses(gencatBusAgencyID, "", "both", now) {
		gps, known := measured[b.line]
		if !known {
			seen, _ := ambLineBuses(gencatBusAgencyID, b.line, "both", now)
			gps = len(seen) > 0
			if !gps {
				_, gps = monbusGPSLineBuses(catalogOp(gencatBusAgencyID), b.line, "both", now)
			}
			measured[b.line] = gps
		}
		if !gps {
			kept = append(kept, b)
		}
	}
	out := feedBusesJSON(kept, catalogOp(gencatBusAgencyID), box, now)
	if town := monbusBuses(atmUrbanAgencyID, "", "both", now); len(town) > 0 {
		if _, gps := monbusGPSLineBuses(catalogOp(atmUrbanAgencyID), monbusTownLines["Urbà Abrera"], "both", now); !gps {
			out = append(out, feedBusesJSON(town, catalogOp(atmUrbanAgencyID), box, now)...)
		}
	}
	return out
}

func monbusVehicleCounts(now time.Time) feedVehicleCounts {
	n := 0
	for _, id := range monbusAgencies {
		n += len(monbusBuses(id, "", "both", now))
	}
	return feedVehicleCounts{Total: n, Estimated: n}
}

func startMonbusPoller() (stop func()) {
	if !monbusEnabled() || os.Getenv("ARRIBO_GENCAT_BUS") != "1" || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	c := newMonbusClient("https://"+monbusHost, nodeRequestClient(monbusHost, srcDataDir(), 15*time.Second), monbusStops)
	monbusLive.Store(c)
	log.Printf("[Monbus] following %d stops (ARRIBO_MONBUS=1, font no oficial)", len(c.stops))
	return runPoller("Monbus", 25*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { monbusLive.CompareAndSwap(c, nil) })
}
