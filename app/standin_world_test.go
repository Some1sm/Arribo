package main

// The network the stand-in operators run: a few lines of each, every 15 minutes
// both ways from 05:00 to 24:00, eight stops 3 minutes apart. Where a bus is and
// how late depends on the clock alone, so two runs of the server get the same
// answers. The live answers (standin_sources_test.go) and the timetables the
// server imports are both made from it.

import (
	"archive/zip"
	"bytes"
	"fmt"
	"hash/crc32"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	standInStops   = 8
	standInHopSec  = 3 * 60
	standInEvery   = 15 * 60
	standInFirst   = 5 * 3600
	standInLast    = 24 * 3600
	standInFileEnd = "20270630"
)

// standLine is one line of the stand-in network.
type standLine struct {
	file      string // of the timetable: the last part of its address
	agency    string // agency_id in it
	company   string
	route     string // route_id
	code      string
	kind      int // route_type
	lat, lon  float64
	stopID    func(i int) string // 0..7 in direction 0
	tripStart string             // before the trip ids
	seqFrom   int
}

func numbered(prefix string, first int) func(int) string {
	return func(i int) string { return fmt.Sprintf("%s%d", prefix, first+i) }
}

// standLines has at least one line of every source of the server.
var standLines = func() []standLine {
	rail := func(file, route, code string, lat, lon float64, first int, trip string) standLine {
		return standLine{file: file, agency: "A", company: "Ferrocarrils", route: route, code: code, kind: 2, lat: lat, lon: lon, stopID: numbered("", first), tripStart: trip, seqFrom: 1}
	}
	bus := func(file, agency, company, route, code string, lat, lon float64, stop func(int) string) standLine {
		return standLine{file: file, agency: agency, company: company, route: route, code: code, kind: 3, lat: lat, lon: lon, stopID: stop, seqFrom: 1}
	}
	lines := []standLine{
		rail("renfe", "51T0001R1", "R1", 41.45, 2.25, 79400, "5156X28"),
		rail("renfe", "51T0002R2", "R2", 41.36, 2.05, 71800, "5156X27"),
		rail("fgc", "S1", "S1", 41.40, 2.13, 500, "f"),
		rail("fgc", "L8", "L8", 41.36, 2.10, 520, "g"),
		bus("amb", "AMB", "AMB", "M28", "M28", 41.42, 2.18, numbered("", 101000)),
		bus("amb", "AMB", "AMB", "L80", "L80", 41.30, 2.02, numbered("", 102000)),
		{file: "tbx", agency: "T", company: "TRAM", route: "T1", code: "T1", kind: 0, lat: 41.37, lon: 2.09, stopID: numbered("", 100), seqFrom: 1},
		{file: "tbs", agency: "T", company: "TRAM", route: "T4", code: "T4", kind: 0, lat: 41.41, lon: 2.20, stopID: numbered("", 200), seqFrom: 1},
		{file: "tmb", agency: "TMB", company: "TMB", route: "1.1.1", code: "L1", kind: 1, lat: 41.38, lon: 2.14, stopID: numbered("1.", 111), seqFrom: 1},
		{file: "tmb", agency: "TMB", company: "TMB", route: "2.7.1", code: "7", kind: 3, lat: 41.39, lon: 2.16, stopID: numbered("2.", 2108), seqFrom: 1},
		{file: "tmb", agency: "TMB", company: "TMB", route: "2.212.1", code: "H12", kind: 3, lat: 41.37, lon: 2.15, stopID: numbered("2.", 2208), seqFrom: 1},
		bus("1570", "GIR", "TMG", "G1", "L1", 41.98, 2.81, numbered("", 101)),
		bus("1570", "GIR", "TMG", "G2", "L2", 41.97, 2.82, numbered("", 121)),
		bus("1788", "REU", "Reus Transport", "10", "10", 41.15, 1.10, numbered("", 301)),
		bus("1788", "REU", "Reus Transport", "30", "30", 41.16, 1.11, numbered("", 321)),
		bus("1694", "EMT", "EMT Tarragona", "1", "1", 41.11, 1.24, numbered("", 401)),
		bus("1576", "SAR", "Sarfa", "90", "90", 41.90, 3.10, numbered("", 9001)),
		bus("1577", "COS", "Costa", "91", "91", 41.68, 2.80, numbered("", 9101)),
		bus("1579", "LLE", "Lleida", "129", "1", 41.61, 0.62, numbered("", 9201)),
		bus("1579", "LLE", "Lleida", "130", "2", 41.62, 0.63, numbered("", 9221)),
		bus("1580", "TCC", "TCC", "92", "92", 41.23, 1.80, numbered("", 9301)),
		bus("1175", "TMESA", "TMESA", "TM1", "L1", 41.56, 2.01, numbered("T", 501)),
		bus("2059", "TUS_1", "TUS", "TUS_1", "L1", 41.54, 2.10, numbered("TUS_", 1)),
		bus("2059", "RUB_1", "Rubíbus", "RUB_1", "1", 41.485, 2.02, numbered("RUB_", 1)),
		bus("2059", "RUB_1", "Rubíbus", "RUB_2", "2", 41.49, 2.03, numbered("RUB_", 21)),
		bus("2059", "SAB_1", "Sarbus", "SAB_1", "C1", 41.55, 2.11, numbered("SAB_", 9401)),
		bus("2059", "CAL_1", "HIFE", "CAL_1", "L1", 41.19, 1.57, numbered("CAL_", 1)),
		bus("2059", "CAL_1", "HIFE", "CAL_2", "L2", 41.20, 1.58, numbered("CAL_", 21)),
		bus("2059", "ABR_1", "La Hispano Igualadina", "ABR_1", "Urbà", 41.51, 1.90, numbered("ABR_", 1)),
		bus("2059", "FIG_1", "Fisersa", "FIG_1", "L1", 42.26, 2.96, numbered("FIG_", 5574)),
		bus("gencat", "HI", "La Hispano Igualadina, SL", "g371", "L0371", 41.58, 1.62, numbered("g", 1)),
		bus("gencat", "HI", "La Hispano Igualadina, SL", "g377", "L0377", 41.47, 1.92, numbered("g", 21)),
		bus("gencat", "TEI", "Teisa", "g968", "L0968", 42.05, 2.60, numbered("g", 41)),
		bus("teisa", "98", "Transports Elèctrics Interurbans SA", "L001", "L001", 42.12, 2.70, numbered("P", 1)),
		bus("teisa", "98", "Transports Elèctrics Interurbans SA", "L3", "L3", 41.97, 2.80, numbered("P", 21)),
		// Not in any timetable file: the operator's own website has the route.
		bus("moventis", "CAS", "Casas", "53", "C-10", 41.52, 2.42, numbered("", 19901)),
		bus("moventis", "CAS", "Casas", "47", "e11.1", 41.53, 2.40, numbered("", 19921)),
		bus("moventis", "CAS", "Casas", "19", "A1", 41.50, 2.12, numbered("", 19941)),
		bus("sagales", "SAG", "Sagalés", "550", "550", 41.57, 2.36, numbered("", 55001)),
		bus("sagales", "SAG", "Sagalés", "551", "551", 41.60, 2.29, numbered("", 55101)),
		bus("sagales", "SAG", "Sagalés", "211", "e21", 41.72, 2.29, numbered("", 21101)),
	}
	return lines
}()

func standLinesOf(file string) []standLine {
	var out []standLine
	for _, l := range standLines {
		if l.file == file {
			out = append(out, l)
		}
	}
	return out
}

func standHash(s string) int { return int(crc32.ChecksumIEEE([]byte(s)) & 0x7fffffff) }

func (l *standLine) stopPos(i int) (lat, lon float64) {
	return l.lat + 0.005*float64(i), l.lon + 0.002*float64(i)
}

// stop is the id of the k-th stop of a direction, and its place in the line.
func (l *standLine) stop(dir, k int) (id string, at int) {
	if dir == 1 {
		k = standInStops - 1 - k
	}
	return l.stopID(k), k
}

func (l *standLine) end(dir int) string {
	return fmt.Sprintf("%s %s", l.code, map[int]string{0: "Nord", 1: "Sud"}[dir])
}

// standRun is a trip on the road, or about to leave.
type standRun struct {
	line     *standLine
	trip     string
	dir      int
	day      time.Time // the service day's midnight
	start    int       // second of the day it leaves
	delay    int       // seconds
	lat, lon float64
	bearing  float64
	next     int // the place in the trip of the stop ahead
	number   string
}

func (r *standRun) due(k int) time.Time {
	return r.day.Add(time.Duration(r.start+k*standInHopSec+r.delay) * time.Second)
}

func (l *standLine) tripID(dir, start int) string {
	return fmt.Sprintf("%s%s-%d-%02d%02d", l.tripStart, l.route, dir, start/3600, start/60%60)
}

// standDelay is how many seconds late a trip runs, from start to end.
func standDelay(trip string) int { return []int{0, 60, 120, 240, 30}[standHash(trip)%5] }

// running are the trips of a line under way at t.
func (l *standLine) running(t time.Time) []standRun {
	var out []standRun
	y, m, d := t.In(madrid).Date()
	for _, day := range []time.Time{time.Date(y, m, d-1, 0, 0, 0, 0, madrid), time.Date(y, m, d, 0, 0, 0, 0, madrid)} {
		since := int(t.Sub(day).Seconds())
		for dir := range 2 {
			offset := dir * 5 * 60
			for start := standInFirst + offset; start < standInLast; start += standInEvery {
				trip := l.tripID(dir, start)
				delay := standDelay(trip)
				gone := since - start - delay
				if gone < 0 || gone >= (standInStops-1)*standInHopSec {
					continue
				}
				r := standRun{line: l, trip: trip, dir: dir, day: day, start: start, delay: delay, next: gone/standInHopSec + 1,
					number: fmt.Sprint(1000 + standHash(l.route)%800 + dir*20 + (start/standInEvery)%7)}
				along := float64(gone) / standInHopSec
				if dir == 1 {
					along, r.bearing = float64(standInStops-1)-along, 197
				} else {
					r.bearing = 17
				}
				r.lat, r.lon = l.lat+0.005*along, l.lon+0.002*along
				out = append(out, r)
			}
		}
	}
	return out
}

// standTimetable writes the zip of one timetable file.
func standTimetable(t testing.TB, file string) []byte {
	t.Helper()
	rows := map[string]*strings.Builder{}
	add := func(name, format string, args ...any) {
		if rows[name] == nil {
			rows[name] = &strings.Builder{}
		}
		fmt.Fprintf(rows[name], format+"\n", args...)
	}
	add("agency.txt", "agency_id,agency_name,agency_url,agency_timezone")
	add("routes.txt", "route_id,agency_id,route_short_name,route_long_name,route_type,route_color")
	add("stops.txt", "stop_id,stop_code,stop_name,stop_lat,stop_lon")
	add("trips.txt", "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id")
	add("stop_times.txt", "trip_id,arrival_time,departure_time,stop_id,stop_sequence")
	add("shapes.txt", "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence")
	add("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nD,1,1,1,1,1,1,1,20260101,%s", standInFileEnd)
	var companies []string
	for _, l := range standLinesOf(file) {
		if !slices.Contains(companies, l.agency) {
			companies = append(companies, l.agency)
			add("agency.txt", `%s,"%s",https://example.invalid,Europe/Madrid`, l.agency, l.company)
		}
		add("routes.txt", "%s,%s,%s,Línia %s de prova,%d,0055aa", l.route, l.agency, l.code, l.code, l.kind)
		for i := range standInStops {
			lat, lon := l.stopPos(i)
			id := l.stopID(i)
			add("stops.txt", "%s,%s,Parada %d de la %s,%.6f,%.6f", id, id[strings.LastIndex(id, ".")+1:], i+1, l.code, lat, lon)
		}
		for dir := range 2 {
			shape := fmt.Sprintf("%s-%d", l.route, dir)
			for k := range standInStops {
				_, at := l.stop(dir, k)
				lat, lon := l.stopPos(at)
				add("shapes.txt", "%s,%.6f,%.6f,%d", shape, lat, lon, k+1)
			}
			for start := standInFirst + dir*5*60; start < standInLast; start += standInEvery {
				trip := l.tripID(dir, start)
				add("trips.txt", "%s,D,%s,%s,%d,%s", l.route, trip, l.end(dir), dir, shape)
				for k := range standInStops {
					id, _ := l.stop(dir, k)
					s := start + k*standInHopSec
					at := fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
					add("stop_times.txt", "%s,%s,%s,%s,%d", trip, at, at, id, k+l.seqFrom)
				}
			}
		}
	}
	return standZip(t, rows)
}

func standZip(t testing.TB, rows map[string]*strings.Builder) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, text := range rows {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(text.String()))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// standLongDistance is Renfe's long-distance file: one train an hour.
func standLongDistance(t testing.TB) []byte {
	rows := map[string]*strings.Builder{}
	put := func(name string, lines ...string) {
		rows[name] = &strings.Builder{}
		rows[name].WriteString(strings.Join(lines, "\n") + "\n")
	}
	put("agency.txt", "agency_id,agency_name,agency_url,agency_timezone", "1071,RENFE,https://example.invalid,Europe/Madrid")
	put("routes.txt", "route_id,route_short_name,route_type", "ave,AVE,2")
	put("stops.txt", "stop_id,stop_name,stop_lat,stop_lon", "71801,Barcelona-Sants,41.379,2.140", "78400,Lleida-Pirineus,41.620,0.632", "60000,Madrid-Atocha,40.406,-3.690", "79300,Girona,41.979,2.817")
	put("calendar.txt", "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date", "a,1,1,1,1,1,1,1,20261201,20270131")
	trips, times := []string{"route_id,service_id,trip_id,trip_short_name"}, []string{"trip_id,arrival_time,departure_time,stop_id,stop_sequence"}
	for h := 6; h < 21; h++ {
		id := standLDTrip(h)
		trips = append(trips, fmt.Sprintf("ave,a,%s,%05d", id, 3000+h))
		for i, stop := range []string{"71801", "78400", "60000"} {
			at := fmt.Sprintf("%02d:%02d:00", h+[]int{0, 1, 3}[i], []int{0, 5, 0}[i])
			times = append(times, fmt.Sprintf("%s,%s,%s,%s,%d", id, at, at, stop, i+1))
		}
	}
	put("trips.txt", trips...)
	put("stop_times.txt", times...)
	return standZip(t, rows)
}

func standLDTrip(hour int) string { return fmt.Sprintf("%05d12026-12-21", 3000+hour) }

// ---- protocol buffers ----

type pbuf []byte

func (b *pbuf) varint(v uint64) {
	for v >= 0x80 {
		*b = append(*b, byte(v)|0x80)
		v >>= 7
	}
	*b = append(*b, byte(v))
}

func (b *pbuf) num(field int, v int64) *pbuf {
	b.varint(uint64(field) << 3)
	b.varint(uint64(v))
	return b
}

func (b *pbuf) bytes(field int, v []byte) *pbuf {
	b.varint(uint64(field)<<3 | 2)
	b.varint(uint64(len(v)))
	*b = append(*b, v...)
	return b
}

func (b *pbuf) str(field int, v string) *pbuf { return b.bytes(field, []byte(v)) }

func (b *pbuf) float(field int, v float64) *pbuf {
	bits := math.Float32bits(float32(v))
	b.varint(uint64(field)<<3 | 5)
	*b = append(*b, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
	return b
}

func (b *pbuf) msg(field int, fill func(*pbuf)) *pbuf {
	var in pbuf
	fill(&in)
	return b.bytes(field, in)
}

// standFeed is a GTFS-RT message made at t.
func standFeed(t time.Time, entities ...func(*pbuf)) []byte {
	var b pbuf
	b.msg(1, func(h *pbuf) { h.str(1, "2.0").num(2, 0).num(3, t.Unix()) })
	for i, e := range entities {
		b.msg(2, func(m *pbuf) { m.str(1, fmt.Sprintf("e%d", i)); e(m) })
	}
	return b
}

func standTrip(b *pbuf, id string, day time.Time, route string) {
	b.msg(1, func(m *pbuf) { m.str(1, id).str(3, day.Format("20060102")).num(4, 0).str(5, route) })
}

func (r *standRun) vehicleEntity(label string, seen time.Time) func(*pbuf) {
	return func(e *pbuf) {
		e.msg(4, func(v *pbuf) {
			standTrip(v, r.trip, r.day, r.line.route)
			v.msg(2, func(p *pbuf) { p.float(1, r.lat).float(2, r.lon).float(3, r.bearing).float(5, 8) })
			id, _ := r.line.stop(r.dir, r.next)
			v.num(3, int64(r.next+r.line.seqFrom)).num(4, 2).num(5, seen.Unix()).str(7, id)
			v.msg(8, func(d *pbuf) { d.str(1, r.number).str(2, label) })
		})
	}
}

// tripEntity gives the times at the stops ahead; delays too when with is set.
func (r *standRun) tripEntity(tripID string, withDelay bool) func(*pbuf) {
	return func(e *pbuf) {
		e.msg(3, func(u *pbuf) {
			standTrip(u, tripID, r.day, r.line.route)
			for k := r.next; k < standInStops; k++ {
				u.msg(2, func(s *pbuf) {
					id, _ := r.line.stop(r.dir, k)
					s.num(1, int64(k+r.line.seqFrom))
					s.msg(2, func(a *pbuf) {
						if withDelay {
							a.num(1, int64(r.delay))
						}
						a.num(2, r.due(k).Unix())
					})
					s.str(4, id)
				})
			}
			u.msg(3, func(d *pbuf) { d.str(1, r.number).str(2, r.number) })
		})
	}
}

func standAlert(id, route, title string, from, to time.Time) func(*pbuf) {
	text := func(s string) func(*pbuf) {
		return func(m *pbuf) { m.msg(1, func(t *pbuf) { t.str(1, s).str(2, "ca") }) }
	}
	return func(e *pbuf) {
		e.msg(5, func(a *pbuf) {
			a.msg(1, func(p *pbuf) { p.num(1, from.Unix()).num(2, to.Unix()) })
			a.msg(5, func(s *pbuf) { s.str(2, route) })
			a.num(6, 10).num(7, 4)
			a.msg(10, text(title+" "+id)).msg(11, text("Obres a la via. Possibles retards."))
		})
	}
}
