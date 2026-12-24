package main

// What visitors get while an outside source fails. For each source and each way
// to fail (standin_test.go) the whole server runs for hours of a virtual working
// day; the stand-in knows where every bus really is, so what the server says can
// be held against it:
//
//   - a bus shown with its own position was there when it says it was;
//   - the other operators go on;
//   - nobody is asked more often than when all is well;
//   - connections, goroutines and memory go back to what they were;
//   - and once the source answers again, so do we.
//
// OUTAGE=full tries every source with every fault (about 5 minutes on 16 cores);
// without it a deploy tries all of them at once with a web page in place of the
// data, the fault that is easiest to take for "no buses".

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var outageFull = os.Getenv("OUTAGE") == "full"

const (
	outageEnv  = "ARRIBO_OUTAGE_RUN" // "<file for the findings>|<source>|<fault>|<fault>…": this process is a run
	outageWarm = 30 * time.Minute
	outageLast = 25 * time.Minute
	outageCalm = 25 * time.Minute
)

// sourceAgencies are the operators whose live data a source gives, or part of it.
var sourceAgencies = map[string][]string{
	"mataro": {"mataro"}, "renfe": {"renfe_rodalies"}, "renfe long distance": {"renfe_ld", "renfe_rodalies"}, "renfe map": {"renfe_rodalies", "renfe_ld"}, "fgc": {"fgc"},
	"amb": {"amb"}, "amb app": {"amb", "moventis", "moventis_valles"}, "tram": {"tram_tbx", "tram_tbs"}, "tmb": {"tmb"}, "t-mobilitat": {"tmb"},
	"moventis": {"moventis", "moventis_sarfa", "moventis_costa", "moventis_lleida", "moventis_tcc", "moventis_sarbus", "moventis_valles"},
	"sagales":  {"sagales"}, "girona": {"girona", "gencat_bus"}, "reus": {"reus_transport"}, "rubibus": {"rubibus"}, "hife": {"atm_urban"}, "monbus": {"gencat_bus", "atm_urban"}, "figueres": {"atm_urban"},
}

func init() {
	all := []string{}
	for _, list := range sourceAgencies {
		all = append(all, list...)
	}
	sourceAgencies[standAll] = append(all, "tmesa_terrassa", "tus_sabadell", "emt_tarragona")
}

// shownBus is a bus or train as the public API gives it.
type shownBus struct {
	agency, id, line string
	lat, lon         float64
	gps              bool // shown as the bus's own position, not estimated
	stale            bool
	seen             time.Time
	raw              *Obj
}

func (s *standServer) shown(t testing.TB) []shownBus {
	var out []shownBus
	now := time.Now()
	for _, from := range [][2]string{{"/api/moventis", "vehicles"}, {"/api/trains", "trains"}, {"/api/vehicles", "vehicles"}} {
		for _, x := range s.getObj(t, from[0]).Arr(from[1]) {
			v := x.(*Obj)
			b := shownBus{agency: "mataro", id: v.Str("vehicleId"), line: v.Str("lineCode"), lat: v.Num("lat"), lon: v.Num("lon"),
				gps: v.Get("isEstimated") != true && v.Get("isTheoretical") != true && v.Get("isRealTime") == true, stale: v.Get("stale") == true, seen: now, raw: v}
			if a, ok := v.Get("agencyId").(string); ok {
				b.agency = a
			}
			if ms := v.Num("observedAt"); ms > 0 {
				b.seen = time.UnixMilli(int64(ms))
			} else if age := max(finiteOr(v.Get("ageSec"), 0.0).(float64), finiteOr(v.Get("predictionAgeSec"), 0.0).(float64)); b.gps {
				b.seen = now.Add(-time.Duration(age * float64(time.Second)))
			}
			out = append(out, b)
		}
	}
	return out
}

// trueLines are the lines of the stand-in network by the operator that shows them.
func trueLines(agency, code string) []*standLine {
	files := map[string][]string{"renfe_rodalies": {"renfe"}, "tram_tbx": {"tbx"}, "tram_tbs": {"tbs"}, "girona": {"1570"}, "reus_transport": {"1788"}, "moventis": {"moventis"},
		"amb": {"amb", "moventis"}, "moventis_valles": {"moventis", "2059"}, "rubibus": {"2059"}, "atm_urban": {"2059"}, "gencat_bus": {"gencat", "moventis"},
		"moventis_sarfa": {"1576"}, "moventis_costa": {"1577"}, "moventis_lleida": {"1579"}, "moventis_tcc": {"1580"}, "moventis_sarbus": {"2059", "moventis"}, "sagales": {"sagales"}}[agency]
	if files == nil {
		files = []string{agency}
	}
	var out []*standLine
	for i := range standLines {
		l := &standLines[i]
		if slices.Contains(files, l.file) && (l.code == code || strings.HasSuffix(l.route, code)) {
			out = append(out, l)
		}
	}
	return out
}

// kmOff is how far a bus is shown from the nearest one that was there then.
func (b *shownBus) kmOff() (float64, bool) {
	best := math.Inf(1)
	lines := trueLines(b.agency, b.line)
	for _, l := range lines {
		for _, ds := range []int{0, -20, -40, 20, -60} { // the operator's own position is some seconds old
			for _, r := range l.running(b.seen.Add(time.Duration(ds) * time.Second)) {
				best = min(best, haversineKm(b.lat, b.lon, r.lat, r.lon))
			}
		}
	}
	for _, l := range lines {
		for dir := range 2 {
			// One that is about to leave may be drawn at its first stop, and one that
			// has arrived stays at its last for a moment.
			for _, k := range []int{0, standInStops - 1} {
				_, at := l.stop(dir, k)
				lat, lon := l.stopPos(at)
				if k == 0 && !b.gps && l.nearDeparture(dir, 0, b.seen, 16*time.Minute) || k > 0 && l.nearDeparture(dir, k, b.seen.Add(-2*time.Minute), 2*time.Minute) {
					best = min(best, haversineKm(b.lat, b.lon, lat, lon))
				}
			}
		}
	}
	return best, len(lines) > 0
}

// most is how many buses of a line there can be: those on the road, those about
// to leave and those just arrived.
func most(lines []*standLine, now time.Time) int {
	n := 0
	for _, l := range lines {
		n += len(l.running(now))
		for dir := range 2 {
			for _, due := range l.dues(dir, 0, now) {
				if d := due.Sub(now); d > 0 && d < 16*time.Minute {
					n++
				}
			}
			if l.nearDeparture(dir, standInStops-1, now.Add(-3*time.Minute), 3*time.Minute) {
				n++
			}
		}
	}
	return n
}

// nearDeparture is whether a trip leaves the k-th stop of a direction in the time after at.
func (l *standLine) nearDeparture(dir, k int, at time.Time, within time.Duration) bool {
	for _, due := range l.dues(dir, k, at) {
		if d := due.Sub(at); d >= -time.Minute && d <= within {
			return true
		}
	}
	return false
}

// dues are the true times at the k-th stop of a direction, two hours around t.
func (l *standLine) dues(dir, k int, t time.Time) []time.Time {
	var out []time.Time
	y, m, d := t.In(madrid).Date()
	for _, day := range []time.Time{time.Date(y, m, d-1, 0, 0, 0, 0, madrid), time.Date(y, m, d, 0, 0, 0, 0, madrid)} {
		for start := standInFirst + dir*300; start < standInLast; start += standInEvery {
			at := day.Add(time.Duration(start+k*standInHopSec+standDelay(l.tripID(dir, start))) * time.Second)
			if at.Sub(t).Abs() < 2*time.Hour {
				out = append(out, at)
			}
		}
	}
	return out
}

// board holds the times at a stop against the true ones. It returns how many
// departures there are, and how many of them are live.
func (o *outageRunner) board(f standFault, agency, code string, k int, deps []any) (all, live int) {
	lines := trueLines(agency, code)
	for _, x := range deps {
		d := x.(*Obj)
		all++
		if d.Get("isRealTime") != true {
			continue
		}
		live++
		at, err := time.Parse(time.RFC3339, d.Str("expectedIso"))
		if len(lines) == 0 || f == faultOther && slices.Contains(sourceAgencies[o.source], agency) {
			continue
		}
		best := time.Duration(math.MaxInt64)
		for _, l := range lines {
			for dir := range 2 {
				_, k := l.stop(dir, k) // the same stop, counted from the start of the trip
				for _, due := range l.dues(dir, k, at) {
					best = min(best, due.Sub(at).Abs())
				}
			}
		}
		limit := 150 * time.Second
		if f == faultFrozen && time.Since(o.began) < 15*time.Minute {
			// A stop nobody asked about before has nothing to be compared with: it
			// takes the source some more answers to show that it stands still.
			limit = 6 * time.Minute
		}
		if err != nil || best > limit {
			o.found(f, "%s %s stop %d: a live time that is %.0f s off: %s", agency, code, k+1, best.Seconds(), toJSON(d))
		}
	}
	return all, live
}

// outageRun is one process: a server and a source that fails in turn in every
// way given. It prints what it finds as lines that start with "FOUND" or "NOTE".
func outageRun(t *testing.T, findings, source string, faults []standFault) {
	debug.SetGCPercent(50)
	dir := filepath.Join(filepath.Dir(findings), "data") // of the parent, which cleans it: this process never ends well
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	standEnv(dir)
	in := newStandIn(t)
	in.trust(t, dir)
	file, err := os.Create(findings)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewWriter(file)
	onVirtualClock(t, func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(out, "FOUND %s|panic: %v\n%s", source, r, debug.Stack())
			}
			out.Flush()
			syscall.Exit(0) // the server's goroutines never end
		}()
		time.Sleep(time.Until(time.Date(2026, 12, 21, 8, 30, 0, 0, madrid)))
		in.conns = make(chan net.Conn)
		if faults[0] == faultCold {
			in.set(standAll, faultRefused)
			o := &outageRunner{T: t, s: startStandServer(t, in), in: in, source: source, out: out, answers: map[string]int{}, boards: map[string]string{}}
			o.coldStart()
			return
		}
		s := startStandServer(t, in)
		time.Sleep(outageWarm)
		o := &outageRunner{T: t, s: s, in: in, source: source, out: out, answers: map[string]int{}, boards: map[string]string{}}
		o.calm = o.look("calm")
		in.requests()
		o.pages("calm")
		o.clicks = in.requests()
		time.Sleep(10 * time.Minute)
		o.pace = in.requests()
		o.calmConns, o.calmGoroutines = in.open.Load(), runtime.NumGoroutine()
		for _, f := range faults {
			o.try(f)
		}
	})
}

type outageRunner struct {
	*testing.T
	s              *standServer
	in             *standIn
	source         string
	out            *bufio.Writer
	calm           map[string]int
	pace           map[string]int // requests in ten minutes when all is well
	clicks         map[string]int // and those of opening every page once
	calmConns      int32
	calmGoroutines int
	began          time.Time         // the fault
	answers        map[string]int    // status by address when all is well
	boards         map[string]string // what the stop boards said then
}

func (o *outageRunner) found(f standFault, format string, args ...any) {
	fmt.Fprintf(o.out, "FOUND %s|%s|%s\n", o.source, f, fmt.Sprintf(format, args...))
}

func (o *outageRunner) note(f standFault, format string, args ...any) {
	fmt.Fprintf(o.out, "NOTE %s|%s|%s\n", o.source, f, fmt.Sprintf(format, args...))
}

// look counts the vehicles of each operator, "gps" and "estimated" apart, and
// reports those that are not where they are said to be.
func (o *outageRunner) look(when standFault) map[string]int {
	n, lines, guessed := map[string]int{}, map[[2]string]int{}, map[[2]string]bool{}
	reported := map[string]bool{}
	defer func() {
		for k, has := range lines {
			if guessed[k] {
				has -= 3 // told from the minutes at some stops: one bus can look like two
			}
			if real := trueLines(k[0], k[1]); len(real) > 0 && has > most(real, time.Now()) {
				o.found(when, "%s line %s has %d buses; %d run", k[0], k[1], has, most(real, time.Now()))
			}
		}
	}()
	shown := o.s.shown(o.T)
	fleet := map[string]int{}
	for _, b := range shown {
		fleet[b.agency]++
	}
	for _, b := range shown {
		kind := " estimated"
		if b.gps {
			kind = " gps"
		}
		if b.stale {
			kind += " stale"
		}
		n[b.agency+kind]++
		lines[[2]string{b.agency, b.line}]++
		if !b.gps {
			guessed[[2]string{b.agency, b.line}] = true
		}
		if b.agency == "mataro" || b.agency == "renfe_ld" {
			continue
		}
		if when == faultOther && slices.Contains(sourceAgencies[o.source], b.agency) {
			continue // nobody can tell
		}
		if when == faultSame && fleet[b.agency] <= parkedMax(time.Now()) {
			continue // two may wait at one stop
		}
		if late, ok := b.raw.Get("delayMins").(float64); ok && (late < -2 || late > 6) && b.raw.Str("positionSource") != monbusSourceName && !reported[b.agency+" late"] {
			reported[b.agency+" late"] = true
			o.found(when, "%s line %s: bus %s is shown %.0f min late; none is more than 4: %s", b.agency, b.line, b.id, late, toJSON(b.raw))
		}
		km, known := b.kmOff()
		limit := 0.35
		if !b.gps {
			limit = 1.5
		}
		if known && km > limit && !reported[b.agency+kind] {
			reported[b.agency+kind] = true
			o.found(when, "%s line %s%s: bus %s is %.1f km from any bus at %s (now %s): %s", b.agency, b.line, kind, b.id, km, b.seen.In(madrid).Format("15:04:05"), time.Now().In(madrid).Format("15:04:05"), toJSON(b.raw))
		}
	}
	return n
}

// coldStart is a server with no data of its own that finds nobody: it answers,
// and has everything an hour after the others are back.
func (o *outageRunner) coldStart() {
	for _, at := range []time.Duration{time.Minute, 20 * time.Minute} {
		time.Sleep(at)
		for _, path := range outagePages {
			if w := o.s.get(path); w.Code >= 500 && path != "/api/ready" && path != "/api/health" {
				o.found(faultCold, "%s answers %d: %.160s", path, w.Code, w.Body.String())
			} else {
				o.note(faultCold, "%s answers %d: %.200s", path, w.Code, w.Body.String())
			}
		}
	}
	o.in.set(standAll, "")
	for _, wait := range []time.Duration{15 * time.Minute, 45 * time.Minute} {
		time.Sleep(wait)
		n := o.look("back from: " + faultCold)
		o.note(faultCold, "%s", o.changes(n))
		for _, a := range sortedKeys(sourceAgenciesAll()) {
			if wait > 15*time.Minute && total(n, a) == 0 {
				o.found(faultCold, "%s has no vehicles an hour after everybody is back", a)
			}
		}
	}
	o.pages("calm")
}

func sourceAgenciesAll() map[string]bool {
	out := map[string]bool{}
	for source, list := range sourceAgencies {
		for _, a := range list {
			if source != standAll {
				out[a] = true
			}
		}
	}
	return out
}

func (o *outageRunner) try(f standFault) {
	o.in.requests()
	o.in.set(o.source, f)
	o.began = time.Now()
	passed := time.Duration(0)
	looks := []time.Duration{5 * time.Minute, 12 * time.Minute, outageLast}
	if !outageFull {
		looks = looks[1:]
	}
	for _, at := range looks {
		time.Sleep(at - passed)
		passed = at
		n := map[string]int{}
		if f == faultFrozen && at == 5*time.Minute {
			// The same data for four minutes may still be true.
			continue
		}
		n = o.look(f)
		o.note(f, "after %d min: %s", int(at.Minutes()), o.changes(n))
		if at == outageLast {
			o.others(f, n)
		}
		o.pages(f)
	}
	asked := o.in.requests()
	for _, name := range sortedKeys(asked) {
		if name != o.source && o.source != standAll {
			continue
		}
		if was, now := o.pace[name]*25/10+3*o.clicks[name], asked[name]; float64(now) > float64(was)*1.2+20 {
			o.found(f, "%s asked %d times in 25 minutes; %d when it answers", name, now, was)
		} else {
			o.note(f, "%s asked %d times in 25 minutes; %d when it answers", name, now, was)
		}
	}
	o.in.mu.Lock()
	if sent := o.in.sent[o.source]; sent > 0 {
		o.note(f, "read %d MB of the 200", sent>>20)
		o.in.sent[o.source] = 0
	}
	o.in.mu.Unlock()
	if c := o.in.open.Load(); c > o.calmConns+25 {
		o.found(f, "%d connections open; %d before", c, o.calmConns)
	}
	if g := runtime.NumGoroutine(); g > o.calmGoroutines+120 {
		o.found(f, "%d goroutines; %d before", g, o.calmGoroutines)
	}
	o.in.set(o.source, "")
	time.Sleep(outageCalm)
	n := o.look("back from: " + f)
	for _, a := range sourceAgencies[o.source] {
		if had, has := total(o.calm, a), total(n, a); had > 1 && has == 0 {
			o.found(f, "%s has %d vehicles 25 minutes after the source is back; %d before", a, has, had)
		}
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	o.note(f, "back: %s; heap %d MB, %d goroutines, %d connections", o.changes(n), m.HeapAlloc>>20, runtime.NumGoroutine(), o.in.open.Load())
}

func total(n map[string]int, agency string) int {
	return n[agency+" gps"] + n[agency+" estimated"] + n[agency+" gps stale"] + n[agency+" estimated stale"]
}

func (o *outageRunner) changes(n map[string]int) string {
	var out []string
	for _, a := range sourceAgencies[o.source] {
		out = append(out, a+":")
		for _, kind := range []string{" gps", " estimated", " gps stale", " estimated stale"} {
			if o.calm[a+kind] > 0 || n[a+kind] > 0 {
				out = append(out, fmt.Sprintf("%d%s (%d)", n[a+kind], kind, o.calm[a+kind]))
			}
		}
	}
	return strings.Join(out, " ")
}

// others are the operators that have nothing to do with the source.
func (o *outageRunner) others(f standFault, n map[string]int) {
	agencies := map[string]bool{}
	for k := range o.calm {
		a, _, _ := strings.Cut(k, " ")
		agencies[a] = true
	}
	for _, a := range sortedKeys(agencies) {
		if slices.Contains(sourceAgencies[o.source], a) {
			continue
		}
		if had, has := total(o.calm, a), total(n, a); had > 1 && has == 0 {
			o.found(f, "%s, which has nothing to do with it, has %d vehicles; %d before", a, has, had)
		}
	}
}

// outagePages are what visitors open: every kind of answer once.
var outagePages = []string{
	"/api/ready", "/api/health", "/api/data-health", "/api/lines", "/api/disruptions", "/api/rail/alerts", "/api/network/vehicles", "/api/fleet/live",
	"/api/line/3", "/api/line/3/vehicles", "/api/line/3/stop/1001/departures",
	"/api/plan?from=41.5553,2.42927&to=41.5386,2.4447", "/api/geocode?q=Carrer%20Major", "/api/search/stops?q=Parada", "/api/analytics/operators",
}

// outagePage is an address, and the stop it is about.
type outagePage struct {
	path, agency, code string
	stop               int
}

// linePages are the addresses of a line of every operator, and of a stop of it.
func (o *outageRunner) linePages() []outagePage {
	var out []outagePage
	seen := map[string]int{}
	for _, l := range currentPages().lines {
		if seen[l.Agency]++; seen[l.Agency] > 1 && l.Agency != "tmb" && l.Agency != "gencat_bus" && l.Agency != "atm_urban" || seen[l.Agency] > 8 || len(l.Dirs) == 0 || len(l.Dirs[0].Stops) < 5 {
			continue
		}
		stop := l.Dirs[0].Stops[4]
		line := "/api/line/" + url.PathEscape(l.Ref)
		for _, path := range []string{line, "/api/stop/" + stop.Slug, "/linia/" + l.Slug, "/parada/" + stop.Slug} {
			out = append(out, outagePage{path: path})
		}
		_, code, _ := strings.Cut(l.Ref, ":")
		out = append(out, outagePage{line + "/stop/" + url.PathEscape(l.Dirs[0].stopID(4)) + "/departures", l.Agency, code, 4})
	}
	return out
}

func (o *outageRunner) departures(f standFault, p outagePage, v *Obj) {
	data, _ := v.Get("data").(*Obj)
	if data == nil {
		o.found(f, "%s has no data: %.200s", p.path, toJSON(v))
		return
	}
	all, live := o.board(f, p.agency, p.code, p.stop, data.Arr("departures"))
	said := data.Clone()
	said.Delete("departures")
	said.Delete("stop")
	now := fmt.Sprintf("%d departures, %d live; %s", all, live, toJSON(said))
	if f == "calm" {
		o.boards[p.path] = now
		o.note(f, "%s: %s", p.path, now)
		return
	}
	// Empty is only right when no bus comes, or when the page says that nobody can
	// tell. A source that says itself that there are none cannot be seen through.
	due := false
	for _, l := range trueLines(p.agency, p.code) {
		due = due || l.nearDeparture(0, p.stop, time.Now().Add(2*time.Minute), 6*time.Minute)
	}
	if was := o.boards[p.path]; all == 0 && due && f != faultEmpty && data.Get("sourceDown") != true {
		o.found(f, "%s: %s; before: %s", p.path, now, was)
	} else if slices.Contains(sourceAgencies[o.source], p.agency) {
		o.note(f, "%s: %s", p.path, now)
	}
}

func (o *outageRunner) pages(f standFault) {
	pages := o.linePages()
	for _, path := range outagePages {
		pages = append(pages, outagePage{path: path})
	}
	for _, p := range pages {
		path := p.path
		started := time.Now()
		w := o.s.get(path)
		took := time.Since(started)
		if f == "calm" {
			o.answers[path] = w.Code
		}
		if p.agency != "" && w.Code == http.StatusOK {
			if bytes.Contains(w.Body.Bytes(), []byte(`"livePending":true`)) { // the page asks again
				time.Sleep(8 * time.Second)
				w = o.s.get(path)
			}
			v, _ := parseJSON(w.Body.Bytes())
			o.departures(f, p, v.(*Obj))
		}
		if was, known := o.answers[path]; w.Code != http.StatusOK && (!known || was != w.Code) {
			o.found(f, "%s answers %d: %.160s", path, w.Code, w.Body.String())
		}
		if took > 12*time.Second {
			o.found(f, "%s takes %.0f s", path, took.Seconds())
		} else if took > 3*time.Second {
			o.note(f, "%s takes %.1f s", path, took.Seconds())
		}
		if d := os.Getenv("OUTAGE_DUMP"); d != "" {
			name := strings.NewReplacer("/", "_", "?", "_", " ", "-").Replace(o.source + "~" + string(f) + "~" + time.Now().Format("1504") + path)
			_ = os.WriteFile(d+"/"+name, w.Body.Bytes(), 0o600)
		}
	}
}

// TestOutageRun is the body of the processes that TestSourcesThatFail starts.
func TestOutageRun(t *testing.T) {
	spec := strings.Split(os.Getenv(outageEnv), "|")
	if len(spec) < 3 {
		return
	}
	var faults []standFault
	for _, f := range spec[2:] {
		faults = append(faults, standFault(f))
	}
	outageRun(t, spec[0], spec[1], faults)
}

func TestSourcesThatFail(t *testing.T) {
	t.Parallel()
	only := os.Getenv("OUTAGE_SOURCE")
	turns := make(chan struct{}, max(2, runtime.GOMAXPROCS(0)-3))
	sources := []string{standAll}
	for _, src := range standSources {
		// maresme.net is read once a night, and nothing shown comes from it.
		if !slices.Contains(sources, src.name) && src.name != "maresme" {
			sources = append(sources, src.name)
		}
	}
	faults := slices.Clone(standFaults)
	if one := os.Getenv("OUTAGE_FAULT"); one != "" {
		faults = []standFault{standFault(one)}
	}
	if !outageFull {
		sources, faults = []string{standAll}, []standFault{faultWebPage}
	}
	for _, source := range sources {
		if only != "" && only != source {
			continue
		}
		runs := slices.Collect(slices.Chunk(faults, 9)) // a working day has time for nine
		if source == standAll && outageFull {
			runs = append(runs, []standFault{faultCold})
		}
		for i, faults := range runs {
			t.Run(fmt.Sprintf("%s %d", source, i+1), func(t *testing.T) {
				t.Parallel()
				turns <- struct{}{}
				defer func() { <-turns }()
				findings := filepath.Join(t.TempDir(), "findings")
				spec := findings + "|" + source
				for _, f := range faults {
					spec += "|" + string(f)
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestOutageRun$", "-test.timeout=12m")
				cmd.Env = append(os.Environ(), outageEnv+"="+spec, "ARRIBO_ROOT="+repoRoot())
				b, err := cmd.CombinedOutput()
				found, _ := os.ReadFile(findings)
				if d := os.Getenv("OUTAGE_LOG"); d != "" {
					name := filepath.Join(d, strings.ReplaceAll(source, " ", "_")+fmt.Sprint(i+1))
					_ = os.WriteFile(name+".log", b, 0o600)
					_ = os.WriteFile(name+".txt", found, 0o600)
				}
				if err != nil {
					t.Errorf("%v\n%s", err, bothEnds(b))
				}
				for line := range bytes.Lines(found) {
					if bytes.HasPrefix(line, []byte("FOUND ")) {
						t.Errorf("%s", bytes.TrimSpace(line[6:]))
					}
				}
			})
		}
	}
}
