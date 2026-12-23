package main

// Preparation of Renfe's long-distance GTFS (AVE, Avant, Euromed, Intercity
// and the regional trains), which lists one route per pair of end stations,
// repeats trains and pads every field with spaces. It writes ordinary small
// GTFS zips that the general importer reads:
//
//   - for renfe_rodalies: the commuter zip plus the regional trains it does
//     not have, on the line their itinerary makes certain;
//   - for renfe_ld: the other trains that serve Catalonia, one route per
//     corridor, and whatever renfe_rodalies did not take.
//
// A train is compared per service day: by its number, and for regional trains
// also by station and time (another number, same train).

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ldWindowDays = 180 // how far ahead of the file's first day trips are kept
	ldSameMin    = 3 * 60
	ldCopyMin    = 5 * 60
	ldPartSuffix = "-p" // a trimmed portion: never matched by train number
)

type ldCall struct {
	stop     string
	arr, dep int
}

// ldRun is one trip of a timetable with the days it runs.
type ldRun struct {
	id, number, product, route, shape, line, headsign string
	calls                                             []ldCall
	dates                                             map[string]bool
}

type ldStop struct {
	name     string
	lat, lon float64
}

type ldFeed struct {
	runs  []*ldRun
	stops map[string]ldStop
}

// ldAragon are stations inside the Catalan bounding box that are in Aragon.
var ldAragon = map[string]bool{"78301": true, "78302": true, "71207": true, "71208": true}

var (
	ldBarcelona = []string{"71801", "71802", "79400", "79004", "79009"}
	ldBorder    = map[string]bool{"79315": true, "79316": true} // Portbou, Cerbère
	reRodTrip   = regexp.MustCompile(`^\d+[LMXJVSD](\d{5})(R[A-Z0-9]+)$`)
)

func (f *ldFeed) inCatalonia(r *ldRun) bool {
	for _, c := range r.calls {
		if s, ok := f.stops[c.stop]; ok && !ldAragon[c.stop] && cataloniaBounds.contains(s.lat, s.lon) {
			return true
		}
	}
	return false
}

// gtfsCalendarDates expands calendar and calendar_dates to the days of each
// service within [from, to].
func gtfsCalendarDates(ctx context.Context, zr *zip.Reader, budget *gtfsReadBudget, from, to string) (map[string]map[string]bool, string, string, error) {
	type span struct {
		id, start, end string
		days           [7]bool
	}
	var spans []span
	first, last := "", ""
	err := eachCSV(ctx, findZipFile(zr, "calendar.txt"), budget, func(r *csvRow) error {
		s := span{id: r.get("service_id"), start: r.get("start_date"), end: r.get("end_date")}
		for i, d := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
			s.days[i] = r.get(d) == "1"
		}
		if first == "" || s.start < first {
			first = s.start
		}
		last = max(last, s.end)
		spans = append(spans, s)
		return nil
	})
	if err != nil {
		return nil, "", "", err
	}
	if from == "" {
		from = first
	}
	if to == "" {
		to = last
		if t, err := time.ParseInLocation("20060102", from, madrid); err == nil {
			to = min(to, t.AddDate(0, 0, ldWindowDays).Format("20060102"))
		}
	}
	out := map[string]map[string]bool{}
	set := func(id, date string, on bool) {
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		if on {
			out[id][date] = true
		} else {
			delete(out[id], date)
		}
	}
	for _, s := range spans {
		t, err := time.ParseInLocation("20060102", max(s.start, from), madrid)
		if err != nil {
			continue
		}
		for d := t.Format("20060102"); d <= min(s.end, to); d = t.Format("20060102") {
			if s.days[t.Weekday()] {
				set(s.id, d, true)
			}
			t = t.AddDate(0, 0, 1)
		}
	}
	err = eachCSV(ctx, findZipFile(zr, "calendar_dates.txt"), budget, func(r *csvRow) error {
		if d := r.get("date"); d >= from && d <= to {
			set(r.get("service_id"), d, r.get("exception_type") == "1")
		}
		return nil
	})
	return out, from, to, err
}

// readLDFeed reads the trips of a GTFS zip that keep accepts (by route id),
// with their days within [from, to] ("" = the file's own start, capped).
func readLDFeed(ctx context.Context, path, from, to string, keep func(routeID string) bool) (*ldFeed, string, string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", "", fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()
	budget := newGTFSReadBudget(defaultGTFSZipLimits)
	read := func(name string, fn func(*csvRow)) error {
		zf := findZipFile(&zr.Reader, name)
		if zf == nil {
			return fmt.Errorf("missing %s", name)
		}
		return eachCSV(ctx, zf, budget, func(r *csvRow) error { fn(r); return nil })
	}
	services, from, to, err := gtfsCalendarDates(ctx, &zr.Reader, budget, from, to)
	if err != nil {
		return nil, "", "", err
	}
	f := &ldFeed{stops: map[string]ldStop{}}
	products := map[string]string{}
	trips := map[string]*ldRun{}
	err = errors.Join(
		read("stops.txt", func(r *csvRow) {
			lat, ok1 := parseFloat(r.get("stop_lat"))
			lon, ok2 := parseFloat(r.get("stop_lon"))
			if ok1 && ok2 {
				f.stops[r.get("stop_id")] = ldStop{r.get("stop_name"), lat, lon}
			}
		}),
		read("routes.txt", func(r *csvRow) { products[r.get("route_id")] = r.get("route_short_name") }),
		read("trips.txt", func(r *csvRow) {
			id, route, dates := r.get("trip_id"), r.get("route_id"), services[r.get("service_id")]
			if id == "" || len(dates) == 0 || (keep != nil && !keep(route)) {
				return
			}
			t := &ldRun{id: id, route: route, product: products[route], number: r.get("trip_short_name"), shape: r.get("shape_id"), dates: dates}
			if m := reRodTrip.FindStringSubmatch(id); m != nil {
				t.number, t.line = m[1], m[2]
			}
			trips[id] = t
			f.runs = append(f.runs, t)
		}),
	)
	if err != nil {
		return nil, "", "", err
	}
	type row struct {
		seq int
		ldCall
	}
	calls := map[string][]row{}
	err = read("stop_times.txt", func(r *csvRow) {
		id := r.get("trip_id")
		if trips[id] == nil {
			return
		}
		seq, ok := parseInt(r.get("stop_sequence"))
		arr, err1 := parseGTFSTime(r.get("arrival_time"))
		dep, err2 := parseGTFSTime(r.get("departure_time"))
		if ok && err1 == nil && err2 == nil {
			calls[id] = append(calls[id], row{seq, ldCall{r.get("stop_id"), arr, dep}})
		}
	})
	if err != nil {
		return nil, "", "", err
	}
	for id, t := range trips {
		rows := calls[id]
		sort.Slice(rows, func(i, j int) bool { return rows[i].seq < rows[j].seq })
		for _, c := range rows {
			t.calls = append(t.calls, c.ldCall)
		}
	}
	f.runs = slices.DeleteFunc(f.runs, func(t *ldRun) bool { return len(t.calls) < 2 })
	sort.Slice(f.runs, func(i, j int) bool { return f.runs[i].id < f.runs[j].id })
	return f, from, to, nil
}

// ldTaken is what another timetable already has, per day.
type ldTaken struct {
	numbers map[string]bool     // date|train number
	calls   map[string][]string // date|stop -> "departure|trip"
}

func newLDTaken(runs []*ldRun) ldTaken {
	t := ldTaken{numbers: map[string]bool{}, calls: map[string][]string{}}
	for _, r := range runs {
		for d := range r.dates {
			if r.number != "" {
				t.numbers[d+"|"+r.number] = true
			}
			for _, c := range r.calls {
				k := d + "|" + c.stop
				t.calls[k] = append(t.calls[k], strconv.Itoa(c.dep)+"|"+r.id)
			}
		}
	}
	return t
}

// has reports whether run r on date is already there: the same number, or a
// trip that leaves two of its stations within ldSameMin of it.
func (t ldTaken) has(r *ldRun, date string) bool {
	if t.numbers[date+"|"+r.number] {
		return true
	}
	if r.product != "Regional" {
		return false
	}
	seen := map[string]int{}
	for _, c := range r.calls {
		here := map[string]bool{}
		for _, v := range t.calls[date+"|"+c.stop] {
			dep, trip, _ := strings.Cut(v, "|")
			if s, err := strconv.Atoi(dep); err == nil && absInt(s-c.dep) <= ldSameMin && !here[trip] {
				here[trip] = true
				if seen[trip]++; seen[trip] == 2 {
					return true
				}
			}
		}
	}
	return false
}

// ldSharedEnd counts the calls a and b share from their first (or, reversed,
// their last) stop, leaving within tol seconds of each other.
func ldSharedEnd(a, b []ldCall, tol int, reversed bool) int {
	n := 0
	for n < len(a) && n < len(b) {
		x, y := a[n], b[n]
		if reversed {
			x, y = a[len(a)-1-n], b[len(b)-1-n]
		}
		if x.stop != y.stop || absInt(x.dep-y.dep) > tol {
			break
		}
		n++
	}
	return n
}

// ldContains reports whether a calls wherever and whenever b does (b's last
// call may give the arrival as its time).
func ldContains(a, b []ldCall, tol int) bool {
	for i, c := range b {
		if !slices.ContainsFunc(a, func(x ldCall) bool {
			return x.stop == c.stop && (absInt(x.dep-c.dep) <= tol || (i == len(b)-1 && absInt(x.arr-c.arr) <= tol))
		}) {
			return false
		}
	}
	return true
}

// dedupeLDRuns leaves one copy of each train per day. Renfe lists a train more
// than once: a shorter copy of a longer trip, under the same number or another
// (the Avant numbers of an AVE's Catalan stretch), and portions that split or
// join (00621; 03940 and 03990). The copy that goes furthest stays whole; a
// portion keeps only its own part, so a shared stretch is listed once.
func dedupeLDRuns(runs []*ldRun, stops map[string]ldStop) []*ldRun {
	byDate := map[string][]*ldRun{}
	for _, r := range runs {
		for d := range r.dates {
			byDate[d] = append(byDate[d], r)
		}
	}
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	variants := map[string]*ldRun{}
	branchDays := map[*ldRun]map[string]int{} // train -> end of a branch -> on how many of its days
	var order []string
	for _, date := range dates {
		group := byDate[date]
		sort.SliceStable(group, func(i, j int) bool {
			if a, b := len(group[i].calls), len(group[j].calls); a != b {
				return a > b
			}
			return group[i].id < group[j].id
		})
		at := map[string][]*ldRun{} // stop -> trains kept so far that day
		branches := map[*ldRun][]string{}
		for _, r := range group {
			from, to := 0, len(r.calls)
			copyOf := false
			for _, end := range []ldCall{r.calls[0], r.calls[len(r.calls)-1]} {
				for _, a := range at[end.stop] {
					// Another number is the same train only to the minute or two.
					tol := 2 * 60
					if a.number == r.number {
						tol = ldCopyMin
					}
					if ldContains(a.calls, r.calls, tol) {
						copyOf = true
						break
					}
					if n := ldSharedEnd(a.calls, r.calls, tol, false); n > 1 {
						if n-1 > from {
							from = n - 1
							branches[a] = append(branches[a], stops[r.calls[len(r.calls)-1].stop].name)
						}
					} else if n := ldSharedEnd(a.calls, r.calls, tol, true); n > 1 {
						to = min(to, len(r.calls)-n+1)
					}
				}
			}
			if copyOf || to-from < 2 {
				continue
			}
			for _, c := range r.calls {
				at[c.stop] = append(at[c.stop], r)
			}
			key := fmt.Sprintf("%s|%d|%d", r.id, from, to)
			v := variants[key]
			if v == nil {
				c, id := *r, r.id
				c.calls, c.dates = r.calls[from:to], map[string]bool{}
				if from > 0 || to < len(r.calls) {
					id += ldPartSuffix
				}
				for variants["id:"+id] != nil {
					id += ldPartSuffix
				}
				c.id = id
				v = &c
				variants[key], variants["id:"+id] = v, v
				order = append(order, key)
			}
			v.dates[date] = true
		}
		for a, ends := range branches {
			if v := variants[fmt.Sprintf("%s|0|%d", a.id, len(a.calls))]; v != nil && v.headsign == "" {
				if branchDays[v] == nil {
					branchDays[v] = map[string]int{}
				}
				sort.Strings(ends)
				for _, name := range slices.Compact(ends) {
					branchDays[v][name]++
				}
			}
		}
	}
	// One trip stands for all its days: a branch is on the sign if it always runs.
	for v, days := range branchDays {
		last := stops[v.calls[len(v.calls)-1].stop].name
		names := []string{}
		for name, n := range days {
			if n == len(v.dates) && name != last {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			sort.Strings(names)
			v.headsign = strings.Join(append([]string{last}, names...), " / ")
		}
	}
	out := make([]*ldRun, 0, len(order))
	for _, k := range order {
		out = append(out, variants[k])
	}
	return out
}

// ldSubsequence reports whether calls stops at stations of pattern, in order.
func ldSubsequence(pattern, calls []ldCall) bool {
	i := 0
	for _, c := range calls {
		for i < len(pattern) && pattern[i].stop != c.stop {
			i++
		}
		if i == len(pattern) {
			return false
		}
		i++
	}
	return true
}

// rodaliesLineFor picks the commuter line of a regional train whose itinerary
// makes it certain: the trip of that line to copy route and shape from, or nil.
// Trains through Barcelona are Catalan lines; of the others only the Lleida
// lines (RL3, RL4) and the Portbou-Cerbère shuttle (R11) are. When several
// lines serve every stop, the one that starts and ends where the train does
// wins; if that is not exactly one, none does.
func rodaliesLineFor(r *ldRun, patterns []*ldRun) *ldRun {
	barcelona := slices.ContainsFunc(r.calls, func(c ldCall) bool { return slices.Contains(ldBarcelona, c.stop) })
	border := !slices.ContainsFunc(r.calls, func(c ldCall) bool { return !ldBorder[c.stop] })
	all, ends := map[string]*ldRun{}, map[string]*ldRun{}
	for _, p := range patterns {
		if !barcelona && !(strings.HasPrefix(p.line, "RL") || (border && p.line == "R11")) {
			continue
		}
		if !ldSubsequence(p.calls, r.calls) {
			continue
		}
		if have := all[p.line]; have == nil || len(p.calls) < len(have.calls) {
			all[p.line] = p
		}
		if p.calls[0].stop == r.calls[0].stop && p.calls[len(p.calls)-1].stop == r.calls[len(r.calls)-1].stop {
			ends[p.line] = p
		}
	}
	for _, m := range []map[string]*ldRun{all, ends} {
		if len(m) == 1 {
			for _, p := range m {
				return p
			}
		}
	}
	return nil
}

// ---- renfe_rodalies: the commuter zip plus the regional trains it lacks ----

// gtfsRows are rows to append to one file of a zip, by column name.
type gtfsRows []map[string]string

func writeCSVRows(w io.Writer, header []string, rows gtfsRows) error {
	cw := csv.NewWriter(w)
	for _, row := range rows {
		rec := make([]string, len(header))
		for i, h := range header {
			rec[i] = row[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))]
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

type lastByteWriter struct {
	w    io.Writer
	last byte
}

func (l *lastByteWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		l.last = p[len(p)-1]
	}
	return l.w.Write(p)
}

// appendGTFSZip copies the zip at src to w, adding rows to the named files
// (and creating those it lacks, with the given header).
func appendGTFSZip(src string, w io.Writer, rows map[string]gtfsRows, headers map[string][]string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	zw := zip.NewWriter(w)
	done := map[string]bool{}
	for _, f := range zr.File {
		add := rows[f.Name]
		if add == nil {
			if err := zw.Copy(f); err != nil {
				return err
			}
			continue
		}
		done[f.Name] = true
		if err := func() error {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			out, err := zw.Create(f.Name)
			if err != nil {
				return err
			}
			head := make([]byte, 4096)
			n, err := io.ReadFull(rc, head)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
				return err
			}
			first, _, _ := strings.Cut(string(head[:n]), "\n")
			tail := &lastByteWriter{w: out}
			if _, err := tail.Write(head[:n]); err != nil {
				return err
			}
			if _, err := io.Copy(tail, io.LimitReader(rc, gtfsMaxEntryBytes)); err != nil {
				return err
			}
			if tail.last != '\n' {
				if _, err := io.WriteString(out, "\n"); err != nil {
					return err
				}
			}
			return writeCSVRows(out, strings.Split(strings.TrimRight(first, "\r"), ","), add)
		}(); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(rows))
	for name := range rows {
		if !done[name] && headers[name] != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		out, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, strings.Join(headers[name], ",")+"\n"); err != nil {
			return err
		}
		if err := writeCSVRows(out, headers[name], rows[name]); err != nil {
			return err
		}
	}
	return zw.Close()
}

var gtfsHeaders = map[string][]string{
	"agency.txt":         {"agency_id", "agency_name", "agency_url", "agency_timezone"},
	"routes.txt":         {"route_id", "agency_id", "route_short_name", "route_long_name", "route_type", "route_color", "route_text_color"},
	"stops.txt":          {"stop_id", "stop_name", "stop_lat", "stop_lon"},
	"trips.txt":          {"route_id", "service_id", "trip_id", "trip_headsign", "shape_id"},
	"stop_times.txt":     {"trip_id", "arrival_time", "departure_time", "stop_id", "stop_sequence"},
	"calendar_dates.txt": {"service_id", "date", "exception_type"},
}

func gtfsClock(sec int) string {
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

// ldRows turns runs into trip, stop_times and calendar_dates rows; trips that
// run on the same days share a service.
func ldRows(rows map[string]gtfsRows, runs []*ldRun, servicePrefix string) {
	services := map[string]string{}
	for _, r := range runs {
		dates := make([]string, 0, len(r.dates))
		for d := range r.dates {
			dates = append(dates, d)
		}
		sort.Strings(dates)
		key := strings.Join(dates, ",")
		sid := services[key]
		if sid == "" {
			sid = servicePrefix + strconv.Itoa(len(services)+1)
			services[key] = sid
			for _, d := range dates {
				rows["calendar_dates.txt"] = append(rows["calendar_dates.txt"], map[string]string{"service_id": sid, "date": d, "exception_type": "1"})
			}
		}
		rows["trips.txt"] = append(rows["trips.txt"], map[string]string{"route_id": r.route, "service_id": sid, "trip_id": r.id, "trip_headsign": r.headsign, "shape_id": r.shape})
		for i, c := range r.calls {
			rows["stop_times.txt"] = append(rows["stop_times.txt"], map[string]string{
				"trip_id": r.id, "arrival_time": gtfsClock(c.arr), "departure_time": gtfsClock(c.dep),
				"stop_id": c.stop, "stop_sequence": strconv.Itoa(i + 1),
			})
		}
	}
}

// renfeRodaliesZip writes to w the commuter zip plus the regional trains of
// the long-distance zip that it lacks and that belong to one of its lines.
// It returns how many trips it added.
func renfeRodaliesZip(ctx context.Context, cerZip, ldZip string, w io.Writer) (int, error) {
	// The Catalan routes of the commuter file all start with "51" (its
	// Barcelona network, which includes the Girona, Tarragona and Lleida lines).
	cer, from, to, err := readLDFeed(ctx, cerZip, "", "99999999", func(route string) bool { return strings.HasPrefix(route, "51") })
	if err != nil {
		return 0, fmt.Errorf("commuter feed: %w", err)
	}
	to = ""
	for _, r := range cer.runs {
		for d := range r.dates {
			to = max(to, d)
		}
	}
	if to == "" {
		return 0, errors.New("commuter feed: no Catalan trips")
	}
	ld, _, _, err := readLDFeed(ctx, ldZip, from, to, nil)
	if err != nil {
		return 0, fmt.Errorf("long-distance feed: %w", err)
	}
	taken := newLDTaken(cer.runs)
	var regional []*ldRun
	for _, r := range dedupeLDRuns(ld.runs, ld.stops) {
		if r.product != "Regional" || !ld.inCatalonia(r) {
			continue
		}
		for d := range r.dates {
			if taken.has(r, d) {
				delete(r.dates, d)
			}
		}
		if len(r.dates) > 0 {
			regional = append(regional, r)
		}
	}
	var add []*ldRun
	needStops := map[string]bool{}
	for _, r := range regional {
		p := rodaliesLineFor(r, cer.runs)
		if p == nil || len(r.number) != 5 {
			continue
		}
		c := *r
		c.id = fmt.Sprintf("%dM%s%s", 90000+len(add), r.number, p.line)
		c.route, c.shape = p.route, p.shape
		add = append(add, &c)
		for _, call := range c.calls {
			if _, ok := cer.stops[call.stop]; !ok {
				needStops[call.stop] = true
			}
		}
	}
	rows := map[string]gtfsRows{}
	ldRows(rows, add, "LD")
	for id := range needStops {
		s := ld.stops[id]
		rows["stops.txt"] = append(rows["stops.txt"], map[string]string{"stop_id": id, "stop_name": s.name,
			"stop_lat": strconv.FormatFloat(s.lat, 'f', -1, 64), "stop_lon": strconv.FormatFloat(s.lon, 'f', -1, 64)})
	}
	return len(add), appendGTFSZip(cerZip, w, rows, gtfsHeaders)
}

// ---- renfe_ld: everything else that serves Catalonia ----

type ldLine struct{ code, name, color string }

// The lines of renfe_ld. Their names are station and product names, the same
// in Catalan, Spanish and English.
var ldLines = []ldLine{
	{"AVL", "Barcelona – Camp de Tarragona – Lleida (Avant)", "7A1F5C"},
	{"AVG", "Barcelona – Girona – Figueres (Avant)", "7A1F5C"},
	{"AVT", "Barcelona – Tarragona – Tortosa (Avant Exprés)", "7A1F5C"},
	{"AVEM", "Figueres – Barcelona – Zaragoza – Madrid (AVE, Avlo)", "5B2A86"},
	{"AVEA", "Barcelona – Zaragoza – Sevilla / Málaga / Granada (AVE)", "5B2A86"},
	{"AVEF", "Barcelona – Girona – Perpignan – Lyon / Marseille (AVE)", "5B2A86"},
	{"EM", "Figueres – Barcelona – València – Alacant (Euromed)", "1F4E79"},
	{"ICN", "Barcelona – Zaragoza – Bilbao / Irun / Vigo (Intercity)", "8A4B08"},
	{"ICS", "Barcelona – València – Alacant / Córdoba (Intercity)", "8A4B08"},
	{"MDV", "Tortosa – València (Regional)", "4A5560"},
	{"MDZ", "Lleida / Móra la Nova – Zaragoza (Regional)", "4A5560"},
	{"MD", "Regional", "4A5560"},
}

// ldLineCode is the corridor a train belongs to.
func ldLineCode(r *ldRun, stops map[string]ldStop) string {
	calls := func(ids ...string) bool {
		return slices.ContainsFunc(r.calls, func(c ldCall) bool { return slices.Contains(ids, c.stop) })
	}
	latBelow := func(lat float64) bool {
		return slices.ContainsFunc(r.calls, func(c ldCall) bool { s, ok := stops[c.stop]; return ok && s.lat < lat })
	}
	abroad := slices.ContainsFunc(r.calls, func(c ldCall) bool {
		s, ok := stops[c.stop]
		return ok && s.lat > 42.45
	})
	switch product := strings.ToUpper(r.product); {
	case strings.HasPrefix(product, "AVANT"):
		switch {
		case calls("78400"):
			return "AVL"
		case calls("65400", "65402"):
			return "AVT"
		case calls("79300", "04307"):
			return "AVG"
		}
		return "AVL"
	case strings.Contains(product, "EUROMED"):
		return "EM"
	case strings.HasPrefix(product, "AVE") || strings.HasPrefix(product, "AVLO"):
		switch {
		case abroad && latBelow(43.8) && calls("04307", "79300", "71801"):
			return "AVEF"
		case latBelow(38.5):
			return "AVEA"
		}
		return "AVEM"
	case product == "REGIONAL":
		switch {
		case latBelow(40.45):
			return "MDV"
		case calls("04040"):
			return "MDZ"
		}
		return "MD"
	case latBelow(40.45):
		return "ICS"
	}
	return "ICN"
}

// renfeLDZip writes to w the long-distance trains that serve Catalonia and
// that taken (the imported renfe_rodalies timetable) does not have, on the
// corridor lines. Regional trains are limited to the days up to until, the
// end of that timetable: beyond it nothing says whether it has them.
func renfeLDZip(ctx context.Context, ldZip string, taken []*ldRun, until string, w io.Writer) (int, error) {
	ld, _, _, err := readLDFeed(ctx, ldZip, "", "", nil)
	if err != nil {
		return 0, fmt.Errorf("long-distance feed: %w", err)
	}
	have := newLDTaken(taken)
	var runs []*ldRun
	for _, r := range ld.runs {
		if !ld.inCatalonia(r) {
			continue
		}
		runs = append(runs, r)
	}
	var keep []*ldRun
	used, needStops := map[string]bool{}, map[string]bool{}
	for _, r := range dedupeLDRuns(runs, ld.stops) {
		for d := range r.dates {
			if have.has(r, d) || (r.product == "Regional" && d > until) {
				delete(r.dates, d)
			}
		}
		if len(r.dates) == 0 {
			continue
		}
		r.route, r.shape = ldLineCode(r, ld.stops), ""
		used[r.route] = true
		keep = append(keep, r)
		for _, c := range r.calls {
			needStops[c.stop] = true
		}
	}
	rows := map[string]gtfsRows{"agency.txt": {{"agency_id": "renfe", "agency_name": "Renfe Operadora", "agency_url": "https://www.renfe.com", "agency_timezone": "Europe/Madrid"}}}
	for _, l := range ldLines {
		if used[l.code] {
			rows["routes.txt"] = append(rows["routes.txt"], map[string]string{"route_id": l.code, "agency_id": "renfe", "route_short_name": l.code,
				"route_long_name": l.name, "route_type": "2", "route_color": l.color, "route_text_color": "FFFFFF"})
		}
	}
	ids := make([]string, 0, len(needStops))
	for id := range needStops {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if s, ok := ld.stops[id]; ok {
			rows["stops.txt"] = append(rows["stops.txt"], map[string]string{"stop_id": id, "stop_name": s.name,
				"stop_lat": strconv.FormatFloat(s.lat, 'f', -1, 64), "stop_lon": strconv.FormatFloat(s.lon, 'f', -1, 64)})
		}
	}
	ldRows(rows, keep, "S")
	zw := zip.NewWriter(w)
	names := make([]string, 0, len(gtfsHeaders))
	for name := range gtfsHeaders {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out, err := zw.Create(name)
		if err != nil {
			return 0, err
		}
		if _, err := io.WriteString(out, strings.Join(gtfsHeaders[name], ",")+"\n"); err != nil {
			return 0, err
		}
		if err := writeCSVRows(out, gtfsHeaders[name], rows[name]); err != nil {
			return 0, err
		}
	}
	return len(keep), zw.Close()
}

func absInt(n int) int { return max(n, -n) }
