package main

// What each outside source answers, in the shape its own answers have, for the
// network of standin_world_test.go.

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// standAnswer is an answer of an outside source.
type standAnswer struct {
	status int
	kind   string
	body   []byte
}

func standJSON(v any) *standAnswer {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return &standAnswer{200, "application/json", b}
}

func standText(kind, s string) *standAnswer { return &standAnswer{200, kind, []byte(s)} }
func standPB(b []byte) *standAnswer         { return &standAnswer{200, "application/x-protobuf", b} }

type obj = map[string]any

// standView is the network as one source sees it at one moment: skew is how
// wrong its clock is, and place what is wrong with its positions.
type standView struct {
	in    *standIn
	now   time.Time
	skew  time.Duration
	place string // "", "zero", "same" or "other"
	busy  bool   // false: it has no buses
}

func (v *standView) stamp(t time.Time) time.Time { return t.Add(v.skew) }

func (v *standView) runs(l *standLine) []standRun {
	if !v.busy {
		return nil
	}
	runs := l.running(v.now)
	for i := range runs {
		runs[i].lat, runs[i].lon = v.put(l, runs[i].lat, runs[i].lon)
	}
	return runs
}

func (v *standView) put(l *standLine, lat, lon float64) (float64, float64) {
	switch v.place {
	case "zero":
		return 0, 0
	case "same": // one point for all it runs
		depot := standLinesOf(l.file)[0]
		return depot.lat, depot.lon
	}
	return lat, lon
}

// code is a line's code in the answers; "other" gives another line's.
func (v *standView) code(l *standLine) string {
	if v.place != "other" {
		return l.code
	}
	same := standLinesOf(l.file)
	for i := range same {
		if same[i].route == l.route {
			return same[(i+1)%len(same)].code
		}
	}
	return l.code
}

func (v *standView) feed(entities []func(*pbuf)) *standAnswer {
	return standPB(standFeed(v.stamp(v.now), entities...))
}

func (v *standView) vehicles(file string, label func(standRun) string) []func(*pbuf) {
	var out []func(*pbuf)
	for _, l := range standLinesOf(file) {
		for _, r := range v.runs(&l) {
			if v.place == "other" {
				o := l
				o.route = standLinesOf(file)[0].route
				r.line = &o
			}
			out = append(out, r.vehicleEntity(label(r), v.stamp(v.now.Add(-15*time.Second))))
		}
	}
	return out
}

func (v *standView) trips(file, prefix string, withDelay bool) []func(*pbuf) {
	var out []func(*pbuf)
	for _, l := range standLinesOf(file) {
		for _, r := range v.runs(&l) {
			r.day = r.day.Add(v.skew)
			out = append(out, r.tripEntity(prefix+r.trip, withDelay))
		}
	}
	return out
}

func (v *standView) alerts(file, title string) []func(*pbuf) {
	return []func(*pbuf){standAlert("1", standLinesOf(file)[0].route, title, v.now.Add(-24*time.Hour), v.now.Add(48*time.Hour))}
}

func number(r standRun) string { return r.number }

// ---- Mataró ----

type standMataroRoute struct {
	Coords []struct{ Latitude, Longitude string }
	Stops  []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"stops"`
}

func loadStandMataro(t testing.TB) map[string][]standMataroRoute {
	b, err := os.ReadFile(filepath.Join(appRoot, "data", "cities", "mataro", "mataro_routes_full.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]standMataroRoute{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

var (
	reStandLineRef = regexp.MustCompile(`LineRef[^>]*>([^<]*)<`)
	reStandStopRef = regexp.MustCompile(`MonitoringRef[^>]*>([^<]*)<`)
)

func standSoap(action, inner string) *standAnswer {
	return standText("text/xml; charset=utf-8", `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><`+action+`Response xmlns="http://tempuri.org/"><`+action+`Result><Answer>`+inner+`</Answer></`+action+`Result></`+action+`Response></soap:Body></soap:Envelope>`)
}

func xmlTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (v *standView) siri(r *http.Request, body string) *standAnswer {
	ref := ""
	if m := reStandLineRef.FindStringSubmatch(body); m != nil {
		ref = strings.TrimPrefix(m[1], "L")
	}
	var acts strings.Builder
	if strings.Contains(body, "GetVehicleMonitoring") {
		for n := 1; n <= 8 && v.busy; n++ {
			line := fmt.Sprint(n)
			if ref != "" && ref != line {
				continue
			}
			for dir, way := range v.in.mataro[line] {
				for k := range 2 {
					// Round once in 40 minutes, the second bus half way behind.
					f := math.Mod(float64(v.now.Unix()%2400)/2400+float64(k)/2+float64(n)/10, 1)
					i := int(f * float64(len(way.Coords)-2))
					lat, _ := strconv.ParseFloat(way.Coords[i].Latitude, 64)
					lon, _ := strconv.ParseFloat(way.Coords[i].Longitude, 64)
					shown := line
					switch v.place {
					case "zero":
						lat, lon = 0, 0
					case "same":
						lat, lon = 41.54, 2.44
					case "other":
						shown = fmt.Sprint(n%8 + 1)
					}
					fmt.Fprintf(&acts, `<VehicleActivity><RecordedAtTime>%s</RecordedAtTime><MonitoredVehicleJourney><LineRef>%s</LineRef><DirectionName>%s</DirectionName><PublishedLineName>L%s</PublishedLineName><OriginName>%s</OriginName><DestinationName>%s</DestinationName><VehicleLocation><Longitude>%f</Longitude><Latitude>%f</Latitude></VehicleLocation><Bearing>90</Bearing><Velocity>6</Velocity><Delay>PT%dM</Delay><VehicleRef>%s%d%d</VehicleRef></MonitoredVehicleJourney></VehicleActivity>`,
						xmlTime(v.stamp(v.now.Add(-8*time.Second))), shown, []string{"Anada", "Tornada"}[dir%2], shown,
						way.Stops[0].Name, way.Stops[len(way.Stops)-1].Name, lon, lat, k*3, line, dir, k)
				}
			}
		}
		return standSoap("GetVehicleMonitoring", `<VehicleMonitoringDelivery><ResponseTimestamp>`+xmlTime(v.stamp(v.now))+`</ResponseTimestamp><Status>true</Status>`+acts.String()+`</VehicleMonitoringDelivery>`)
	}
	stop := ""
	if m := reStandStopRef.FindStringSubmatch(body); m != nil {
		stop = m[1]
	}
	for n := 1; n <= 8 && v.busy; n++ {
		line := fmt.Sprint(n)
		if ref != "" && ref != line {
			continue
		}
		for dir, way := range v.in.mataro[line] {
			for _, s := range way.Stops {
				if s.ID != stop {
					continue
				}
				off := int64(standHash(stop+line) % 720)
				aimed := time.Unix((v.now.Unix()/720)*720+off, 0)
				if aimed.Before(v.now) {
					aimed = aimed.Add(12 * time.Minute)
				}
				for k := range 2 {
					at := v.stamp(aimed.Add(time.Duration(k*12) * time.Minute))
					fmt.Fprintf(&acts, `<MonitoredStopVisit><RecordedAtTime>%s</RecordedAtTime><MonitoredVehicleJourney><LineRef>%s</LineRef><DirectionName>%s</DirectionName><PublishedLineName>L%s</PublishedLineName><DestinationName>%s</DestinationName><VehicleRef>%s%d%d</VehicleRef><MonitoredCall><DistanceFromStop>1200</DistanceFromStop><AimedArrivalTime>%s</AimedArrivalTime><ExpectedArrivalTime>%s</ExpectedArrivalTime></MonitoredCall></MonitoredVehicleJourney></MonitoredStopVisit>`,
						xmlTime(v.stamp(v.now)), line, []string{"Anada", "Tornada"}[dir%2], line, way.Stops[len(way.Stops)-1].Name, line, dir, k, xmlTime(at), xmlTime(at.Add(time.Minute)))
				}
				break
			}
		}
	}
	return standSoap("GetStopMonitoring", `<StopMonitoringDelivery><ResponseTimestamp>`+xmlTime(v.stamp(v.now))+`</ResponseTimestamp><Status>true</Status>`+acts.String()+`</StopMonitoringDelivery>`)
}

func (v *standView) avisos(r *http.Request, _ string) *standAnswer {
	const html = "text/html; charset=utf-8"
	title, text := "Desviament L3 per obres", "Del 21 de desembre al 31 de desembre, de 8:00 a 23:00, la línia L3 queda desviada."
	if strings.HasPrefix(r.URL.Path, "/ca/w/") {
		return standText(html, `<!doctype html><html><body><h1>`+title+`</h1><div data-lfr-editable-id="element-html"><p>`+text+`</p></div></body></html>`)
	}
	if !v.busy {
		return standText(html, `<!doctype html><html><body></body></html>`)
	}
	return standText(html, `<!doctype html><html><body><div class="aviso-card"><h3 class="aviso-card__titulo">`+title+`</h3><p class="aviso-card__resumen">`+text+`</p><a class="aviso-card__link" href="/ca/w/desviament-l3">Més</a></div></body></html>`)
}

// ---- trains, metro and tram ----

func (v *standView) renfe(r *http.Request, _ string) *standAnswer {
	label := func(r standRun) string { return r.line.code + "-28" + r.number[1:] + "-PLATF.(1)" }
	switch r.URL.Path {
	case "/vehicle_positions.pb":
		return v.feed(v.vehicles("renfe", label))
	case "/trip_updates.pb":
		return v.feed(v.trips("renfe", "", false))
	case "/alerts.pb":
		return v.feed(v.alerts("renfe", "Rodalies: obres"))
	}
	return nil
}

func (v *standView) renfeLD(r *http.Request, _ string) *standAnswer {
	h := v.now.In(madrid).Hour()
	y, m, d := v.now.In(madrid).Date()
	leaves := time.Date(y, m, d, h, 0, 0, 0, madrid)
	if !v.busy || h < 6 || h > 20 {
		return v.feed(nil)
	}
	trip := standLDTrip(h)
	if r.URL.Path == "/trip_updates_LD.pb" {
		return v.feed([]func(*pbuf){func(e *pbuf) {
			e.msg(3, func(u *pbuf) {
				standTrip(u, trip, leaves, "ave")
				u.msg(2, func(s *pbuf) {
					s.num(1, 2).msg(2, func(a *pbuf) { a.num(1, 300).num(2, v.stamp(leaves.Add(70*time.Minute)).Unix()) }).str(4, "78400")
				})
			})
		}})
	}
	lat, lon := 41.40, 2.0-float64(v.now.Sub(leaves).Minutes())/60
	if v.place == "zero" {
		lat, lon = 0, 0
	}
	return v.feed([]func(*pbuf){func(e *pbuf) {
		e.msg(4, func(p *pbuf) {
			standTrip(p, trip, leaves, "ave")
			p.msg(2, func(q *pbuf) { q.float(1, lat).float(2, lon) }).num(4, 2).num(5, v.stamp(v.now.Add(-20*time.Second)).Unix()).str(7, "78400")
			p.msg(8, func(q *pbuf) { q.str(1, fmt.Sprintf("%05d", 3000+h)).str(2, fmt.Sprintf("AVE-%05d", 3000+h)) })
		})
	}})
}

func (v *standView) renfeMap(r *http.Request, _ string) *standAnswer {
	trains := []obj{}
	if r.Host == "tiempo-real.largorecorrido.renfe.com" {
		if h := v.now.In(madrid).Hour(); v.busy && h >= 6 {
			trains = append(trains, obj{"codComercial": fmt.Sprintf("%05d", 3000+h), "codProduct": 2, "codEstAnt": "71801", "codEstSig": "78400", "codOrigen": "71801", "codDestino": "60000",
				"horaLlegadaSigEst": "10:05", "ultRetraso": "4", "latitud": 41.4, "longitud": 1.6, "time": v.stamp(v.now).Unix() - 20, "p": "2", "mat": "103-101", "accesible": true})
		}
		return standJSON(obj{"trenes": trains})
	}
	for _, l := range standLinesOf("renfe") {
		for _, run := range v.runs(&l) {
			prev, _ := l.stop(run.dir, run.next-1)
			next, _ := l.stop(run.dir, run.next)
			first, _ := l.stop(run.dir, 0)
			last, _ := l.stop(run.dir, standInStops-1)
			trains = append(trains, obj{"tripId": run.trip, "codTren": "28" + run.number[1:], "codLinea": l.code, "nucleo": "50", "via": "1", "nextVia": "2", "codEstAct": prev, "codEstSig": next, "codEstOrig": first, "codEstDest": last,
				"porAvanc": "A", "retrasoMin": fmt.Sprint(run.delay / 60), "horaLlegadaSigEst": run.due(run.next).In(madrid).Format("15:04"), "latitud": run.lat, "longitud": run.lon, "accesible": true})
		}
	}
	return standJSON(obj{"trenes": trains})
}

func (v *standView) fgc(r *http.Request, _ string) *standAnswer {
	path := r.URL.Path
	if _, ds, ok := strings.Cut(path, "/datasets/"); ok {
		ds, _, _ = strings.Cut(ds, "/")
		switch ds {
		case "posicionament-dels-trens":
			units := []obj{}
			for _, l := range standLinesOf("fgc") {
				for _, run := range v.runs(&l) {
					units = append(units, obj{"ut": run.number, "tipus_unitat": "213", "en_hora": "true", "estacionat_a": "", "properes_parades": `{"parada": "PC"}`, "origen": "PC", "desti": "TB", "dir": "A", "ocupacio_m1_percent": "35", "ocupacio_m2_percent": "80"})
				}
			}
			return standJSON(obj{"total_count": len(units), "results": units})
		case "demanda-mensual-per-estacio-2019-2024":
			return standJSON(obj{"total_count": 1, "results": []obj{{"any": "2024", "linia": "Barcelona-Vallès", "estacio": "Plaça Catalunya", "total": 1234567}}})
		case "accesibilidad-itinerarios":
			return standJSON(obj{"total_count": 1, "results": []obj{{"linea": "L6", "solucion_1": "Ascensor"}}})
		}
		return standJSON(obj{"results": []obj{{"file": obj{"url": "https://dadesobertes.fgc.cat/files/" + ds + ".pb"}}}})
	}
	switch {
	case strings.Contains(path, "vehicle-positions"):
		return v.feed(v.vehicles("fgc", number))
	case strings.Contains(path, "trip-updates"):
		return v.feed(v.trips("fgc", "", false))
	case strings.Contains(path, "alerts"):
		return v.feed(v.alerts("fgc", "FGC: obres"))
	}
	return nil
}

func (v *standView) tram(r *http.Request, _ string) *standAnswer {
	if r.URL.Path == "/connect/token" {
		return standJSON(obj{"access_token": "stand-in", "expires_in": 3600})
	}
	file := map[string]string{"1": "tbx", "2": "tbs"}[r.URL.Query().Get("networkId")]
	if strings.HasSuffix(r.URL.Path, "/vehicleUpdate") {
		return v.feed(v.vehicles(file, number))
	}
	return v.feed(v.trips(file, "", true))
}

func (v *standView) tmb(r *http.Request, _ string) *standAnswer {
	ms := func(t time.Time) int64 { return v.stamp(t).UnixMilli() }
	if strings.Contains(r.URL.Path, "/metro/") {
		l := standLinesOf("tmb")[0]
		stations := []obj{}
		for i := range standInStops {
			for dir := range 2 {
				next := []obj{}
				for _, run := range v.runs(&l) {
					for k := run.next; run.dir == dir && k < standInStops; k++ {
						if _, at := l.stop(dir, k); at == i {
							next = append(next, obj{"temps_arribada": ms(run.due(k)), "codi_servei": run.number})
						}
					}
				}
				stations = append(stations, obj{"codi_estacio": 111 + i, "codi_via": dir + 1, "id_sentit": dir + 1, "linies_trajectes": []obj{{"nom_linia": v.code(&l), "desti_trajecte": l.end(dir), "propers_trens": next}}})
			}
		}
		return standJSON(obj{"timestamp": ms(v.now), "linies": []obj{{"nom_linia": "L1", "estacions": stations}}})
	}
	code := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	var ways []obj
	for _, l := range standLinesOf("tmb")[1:] {
		for dir := range 2 {
			next := []obj{}
			for _, run := range v.runs(&l) {
				for k := run.next; run.dir == dir && k < standInStops; k++ {
					if id, _ := l.stop(dir, k); id == "2."+code {
						next = append(next, obj{"temps_arribada": ms(run.due(k)), "id_bus": 3000 + k})
					}
				}
			}
			if len(next) > 0 {
				ways = append(ways, obj{"transit_namespace": "tmb", "nom_linia": v.code(&l), "id_sentit": dir + 1, "desti_trajecte": l.end(dir), "propers_busos": next})
			}
		}
	}
	return standJSON(obj{"timestamp": ms(v.now), "parades": []obj{{"linies_trajectes": ways}}})
}

func (v *standView) tmobilitat(*http.Request, string) *standAnswer {
	return v.feed(v.trips("tmb", "TMB_", false))
}

// ---- AMB ----

func (v *standView) ambTrips(r *http.Request, _ string) *standAnswer {
	if strings.HasSuffix(r.URL.Path, "alerts.bin") {
		return v.feed(v.alerts("amb", "AMB: obres"))
	}
	return v.feed(v.trips("amb", "", true))
}

func (v *standView) ambApp(*http.Request, string) *standAnswer {
	buses := []obj{}
	for _, l := range append(standLinesOf("amb"), standLinesOf("moventis")...) {
		for _, run := range v.runs(&l) {
			buses = append(buses, obj{"line": strings.ReplaceAll(v.code(&l), "-", ""), "latitude": fmt.Sprintf("%.6f", run.lat), "longitude": fmt.Sprintf("%.6f", run.lon),
				"routeId": fmt.Sprintf("%d%d", 1195000, run.dir+1), "id": run.number})
		}
	}
	return standJSON(buses)
}

// ---- Moventis ----

func standMoventisLines() []standLine {
	var out []standLine
	for _, l := range standLines {
		switch l.file {
		case "moventis", "1576", "1577", "1579", "1580":
			out = append(out, l)
		case "2059":
			if l.agency == "SAB_1" {
				own := l
				own.route, own.stopID = "1", numbered("", 9401)
				out = append(out, own)
			}
		}
	}
	return out
}

var standMovLines = standMoventisLines()

func (v *standView) moventis(r *http.Request, _ string) *standAnswer {
	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	lineOf := func(id string) *standLine {
		for i := range standMovLines {
			if standMovLines[i].route == id {
				return &standMovLines[i]
			}
		}
		return nil
	}
	switch {
	case path == "es/moventis/ca/lines":
		var rows []obj
		for _, l := range standMovLines {
			rows = append(rows, obj{"ID_LINEA": l.route, "COD_LINEA": l.code, "DESC_LINEA": "Línia " + l.code, "COLOR": "#cc0000", "TEXT_COLOR": "#ffffff"})
		}
		return standJSON(rows)
	case path == "es/moventis/ca/incidencias":
		if !v.busy {
			return standJSON([]obj{})
		}
		return standJSON([]obj{{"nid": "901", "destacada": "1", "TITLE_INCIDENCIA": "Desviament per obres a la C-10", "RESUMEN_INCIDENCIA": "Parada anul·lada temporalment.", "CODE_LINEA": "C-10", "TITLE_LINEA": "C-10", "ENDATE": "31/12/2027"}})
	case strings.Contains(path, "GetTrayectos/") && len(parts) >= 4:
		l := lineOf(parts[3])
		ways := []obj{}
		for dir := 0; l != nil && dir < 2; dir++ {
			var stops []obj
			for k := range standInStops {
				id, at := l.stop(dir, k)
				n, _ := strconv.Atoi(id)
				lat, lon := l.stopPos(at)
				stops = append(stops, obj{"ID_TRAYECTO": dir + 1, "SECUENCIA": k + 1, "NKM_ORIGEN": float64(k) * 0.58, "SUBE_BAJA": 1,
					"Parada": obj{"ID_PARADA": n, "COD_PARADA": n, "DESC_PARADA": fmt.Sprintf("Parada %d de la %s", at+1, l.code), "MUNICIPIO": "PROVA", "ZONA": "1", "ID_ZONA": 1, "LATITUD": lat, "LONGITUD": lon}})
			}
			ways = append(ways, obj{"ID_TRAYECTO": dir + 1, "DESC_TRAYECTO": l.end(1-dir) + " - " + l.end(dir), "DESC_REDUCIDA": l.end(dir), "PRINCIPAL": "S", "SENTIDO": []string{"V", "T"}[dir], "INI_TRAYECTO": 300, "FIN_TRAYECTO": 1440, "TrayectosDet": stops})
		}
		return standJSON(ways)
	case strings.Contains(path, "GetKMLs/") && len(parts) >= 5:
		l := lineOf(parts[3])
		var pts []string
		for i := 0; l != nil && i < standInStops; i++ {
			lat, lon := l.stopPos(i)
			pts = append(pts, fmt.Sprintf("%f,%f,0", lon, lat))
		}
		return standText("application/vnd.google-earth.kml+xml", `<kml><Placemark><LineString><coordinates>`+strings.Join(pts, " ")+`</coordinates></LineString></Placemark></kml>`)
	case strings.Contains(path, "GetTiemposParada/ca/") && len(parts) >= 6:
		rows := []obj{}
		for i := range standMovLines {
			l := &standMovLines[i]
			ways := obj{}
			for dir := range 2 {
				var times []obj
				for _, run := range v.runs(l) {
					for k := run.next; run.dir == dir && k < standInStops; k++ {
						if id, _ := l.stop(dir, k); id == parts[4] {
							left := run.due(k).Sub(v.now).Seconds()
							times = append(times, obj{"minutos": fmt.Sprintf("%d min %.1f s", int(left)/60, math.Mod(left, 60)), "real": "S", "adaptada": "S"})
						}
					}
				}
				if times != nil {
					ways[l.end(dir)] = times
				}
			}
			for k := range standInStops {
				if l.stopID(k) == parts[4] {
					id, _ := strconv.Atoi(l.route)
					rows = append(rows, obj{"idLinea": id, "trayectos": ways})
				}
			}
		}
		return standJSON(rows)
	}
	return nil
}

// ---- Sagalés, Girona, Reus, Rubí, Calafell, Monbus, Figueres ----

func (v *standView) sagales(r *http.Request, _ string) *standAnswer {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 {
		return nil
	}
	dir, _ := strconv.Atoi(parts[3])
	for _, l := range standLinesOf("sagales") {
		if l.route != parts[2] {
			continue
		}
		var stops, buses []obj
		for k := range standInStops {
			id, at := l.stop(dir, k)
			lat, lon := l.stopPos(at)
			stops = append(stops, obj{"id": id, "stopCode": "S" + id, "stopName": fmt.Sprintf("Parada %d de la %s", at+1, l.code), "stopLat": fmt.Sprint(lat), "stopLon": fmt.Sprint(lon), "stopsequence": k + 1, "onDemand": 0})
		}
		for _, run := range v.runs(&l) {
			if run.dir != dir {
				continue
			}
			var times []obj
			for k := run.next; k < standInStops; k++ {
				id, _ := l.stop(dir, k)
				times = append(times, obj{"stopId": id, "realTime": true, "arrival": obj{"delay": run.delay, "time": v.stamp(run.due(k)).UnixMilli()}})
			}
			next, _ := l.stop(dir, run.next)
			buses = append(buses, obj{"id": run.trip, "tripUpdate": obj{"stopTimeUpdate": times}, "vehicle": obj{"currentStatus": "IN_TRANSIT_TO", "stopId": next, "timestamp": v.stamp(v.now.Add(-20 * time.Second)).UnixMilli(),
				"postion": obj{"latitude": run.lat, "longitude": run.lon, "bearing": run.bearing, "speed": 8}, "vehicle": obj{"id": run.number}, "trip": obj{"tripId": run.trip, "headSign": l.end(dir), "directionId": fmt.Sprint(dir)}}})
		}
		return standJSON(obj{"linia": obj{"id": l.route, "shortName": l.code, "longName": "Línia " + l.code, "color": "0055aa", "textColor": "ffffff"}, "ruta": obj{"shapes": "", "stops": stops}, "bus": obj{"entities": buses}})
	}
	return standJSON(obj{"linia": nil, "ruta": obj{"shapes": "", "stops": []obj{}}, "bus": obj{"entities": []obj{}}})
}

// minutesTo are the buses of a line and way due at a stop, in minutes.
func (v *standView) minutesTo(l *standLine, dir int, stop string) []int {
	var out []int
	for _, run := range v.runs(l) {
		for k := run.next; run.dir == dir && k < standInStops; k++ {
			if id, _ := l.stop(dir, k); id == stop {
				out = append(out, int(run.due(k).Sub(v.now).Minutes()))
			}
		}
	}
	return out
}

func (v *standView) girona(r *http.Request, _ string) *standAnswer {
	q := r.URL.Query()
	var line *standLine
	for _, l := range standLinesOf("1570") {
		if l.code == "L"+q.Get("linia") {
			line = &l
			break
		}
	}
	ways := []string{"anada", "tornada"}
	if strings.HasSuffix(r.URL.Path, "app_index.php") {
		var b strings.Builder
		b.WriteString(`<html>`)
		for dir := 0; line != nil && dir < 2; dir++ {
			fmt.Fprintf(&b, `<a id="boto_%s">%s</a><ul id="parades_%s">`, ways[dir], line.end(dir), ways[dir])
			for k := range standInStops {
				id, at := line.stop(dir, k)
				fmt.Fprintf(&b, `<li data-codi="%s" data-dir="%s"><p class="nom">%s | Parada %d de la %s</p></li>`, id, ways[dir], id, at+1, line.code)
			}
			b.WriteString(`</ul>`)
		}
		return standText("text/html; charset=utf-8", b.String()+`</html>`)
	}
	text := `<span>(sense informació)</span>`
	if line != nil {
		dir := 0
		if q.Get("dir") == ways[1] {
			dir = 1
		}
		if mins := v.minutesTo(line, dir, q.Get("codi")); len(mins) > 0 {
			text = ""
			for _, m := range mins {
				text += fmt.Sprintf(`<div class="temps">%d min</div>`, m)
			}
		}
	}
	return standJSON(obj{"contingut": text})
}

func (v *standView) reus(r *http.Request, _ string) *standAnswer {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	for _, l := range standLinesOf("1788") {
		if len(parts) == 3 && v.code(&l) == parts[1] {
			for dir := range 2 {
				if mins := v.minutesTo(&l, dir, parts[2]); len(mins) > 0 {
					return standJSON(obj{"timetoarrival": mins[0]})
				}
			}
		}
	}
	return standJSON(obj{"timetoarrival": "CONSULTEU HORARI"})
}

func (v *standView) rubibus(_ *http.Request, body string) *standAnswer {
	form, _ := url.ParseQuery(body)
	stop := ""
	for k, val := range form {
		if strings.HasSuffix(k, "_busStopID") {
			stop = "RUB_" + val[0]
		}
	}
	rows := []obj{}
	for _, l := range standLinesOf("2059") {
		if l.agency != "RUB_1" {
			continue
		}
		for _, run := range v.runs(&l) {
			for k := run.next; k < standInStops; k++ {
				if id, _ := l.stop(run.dir, k); id == stop {
					at := v.stamp(run.due(k))
					rows = append(rows, obj{"idBusLine": "L-" + l.code, "idBusSAE": v.rubiCode(l.code), "desArrivalBusStop": l.end(run.dir), "latitude": fmt.Sprintf("%.6f", run.lat), "longitude": fmt.Sprintf("%.6f", run.lon),
						"arrivalTime": at.In(madrid).Format("15:04:05"), "minutesArrive": int(run.due(k).Sub(v.now).Minutes())})
				}
			}
		}
	}
	b, _ := json.Marshal(rows)
	return standJSON(obj{"jsontraffics2": string(b)})
}

func (v *standView) rubiCode(code string) string {
	if v.place == "other" {
		return map[string]string{"1": "2", "2": "1"}[code]
	}
	return code
}

func (v *standView) hife(r *http.Request, _ string) *standAnswer {
	want := map[string]string{"0201": "CAL_1", "0202": "CAL_2"}[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]
	if v.place == "other" {
		want = map[string]string{"CAL_1": "CAL_2", "CAL_2": "CAL_1"}[want]
	}
	buses := []obj{}
	for _, l := range standLinesOf("2059") {
		if l.route != want {
			continue
		}
		for _, run := range v.runs(&l) {
			buses = append(buses, obj{"latitude": fmt.Sprintf("%.7f", run.lat), "longitude": fmt.Sprintf("%.7f", run.lon), "active": true})
		}
	}
	return standJSON(buses)
}

func (v *standView) monbus(r *http.Request, _ string) *standAnswer {
	stop, _ := url.PathUnescape(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
	// Each stop of the website sees one of the lines, at its fifth stop.
	lines := []struct{ code, route string }{{"0371", "g371"}, {"0377", "g377"}, {"Urbà Abrera", "ABR_1"}}
	pick := lines[standHash(stop)%len(lines)]
	rows := []obj{}
	for _, l := range standLines {
		if l.route != pick.route {
			continue
		}
		for _, run := range v.runs(&l) {
			const k = 5
			if run.next > k {
				continue
			}
			theoric := run.day.Add(time.Duration(run.start+k*standInHopSec) * time.Second)
			rows = append(rows, obj{"vehicleId": "1", "departureTime": int(run.due(k).Sub(v.now).Seconds()), "lineCode": pick.code, "timeStamp": v.stamp(v.now).In(madrid).Format("2006-01-02 15:04:05"),
				"theoricTime": fmt.Sprint(theoric.Unix()), "tripStart": fmt.Sprint(run.start), "online": true, "vehicleCode": run.number})
		}
	}
	return standJSON(obj{"departureTimes": rows})
}

func (v *standView) lio(*http.Request, string) *standAnswer {
	return v.feed(nil)
}

func (v *standView) tmesa(r *http.Request, _ string) *standAnswer {
	ts := v.stamp(v.now).UTC().Format(time.RFC3339)
	if strings.Contains(r.URL.Path, "stopmonitoring") {
		return standText("text/xml", `<Siri><ServiceDelivery xmlns="http://www.siri.org.uk/siri"><ResponseTimestamp>`+ts+`</ResponseTimestamp><StopMonitoringDelivery></StopMonitoringDelivery></ServiceDelivery></Siri>`)
	}
	return standText("text/xml", `<Siri><ServiceDelivery xmlns="http://www.siri.org.uk/siri"><ResponseTimestamp>`+ts+`</ResponseTimestamp><VehicleMonitoringDelivery></VehicleMonitoringDelivery></ServiceDelivery></Siri>`)
}

func (v *standView) tus(*http.Request, string) *standAnswer {
	return standJSON(obj{"departureTimes": []obj{}})
}

func (v *standView) monbusGPS(*http.Request, string) *standAnswer {
	return standJSON([]obj{})
}

func (v *standView) teisaLive(*http.Request, string) *standAnswer {
	return standJSON([]obj{})
}

func (v *standView) actioSae(r *http.Request, _ string) *standAnswer {
	if strings.Contains(r.URL.Path, "route/list") {
		return standJSON(obj{"routes": []obj{{"routeId": "L67"}}})
	}
	if strings.Contains(r.URL.Path, "stop/list") {
		return standJSON(obj{"stops": []obj{}})
	}
	if strings.Contains(r.URL.Path, "arrivals/") {
		return standJSON([]obj{})
	}
	return standJSON(obj{"gpsPositions": []obj{}})
}

func (v *standView) locactio(r *http.Request, _ string) *standAnswer {
	if strings.Contains(r.URL.Path, "lineas") {
		return standJSON(obj{"status": 0, "success": true, "message": []obj{{"route_id": "e8"}}})
	}
	return standJSON(obj{"status": 0, "success": true, "message": []obj{}})
}

func (v *standView) valdaran(r *http.Request, _ string) *standAnswer {
	switch {
	case strings.HasSuffix(r.URL.Path, "/authenticate"):
		return standJSON(obj{"errorId": 0, "sessionKey": "standin-session"})
	case strings.HasSuffix(r.URL.Path, "/getAllStops"):
		return standJSON(obj{"errorId": 0, "stops": []obj{}})
	default:
		return standJSON(obj{"errorId": 0, "estimations": []obj{}})
	}
}

func (v *standView) soler(r *http.Request, body string) *standAnswer {
	if strings.HasSuffix(r.URL.Path, "/PiuAuten.asmx") {
		if strings.Contains(body, "SignOut") {
			return standText("text/xml; charset=utf-8", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><SignOutResponse xmlns="http://tempuri.org/"/></s:Body></s:Envelope>`)
		}
		return standText("text/xml; charset=utf-8", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AutenticarResponse xmlns="http://tempuri.org/"><AutenticarResult>true</AutenticarResult></AutenticarResponse></s:Body></s:Envelope>`)
	}
	return standText("text/xml; charset=utf-8", `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><GetAllArrivalTimesGetMaxPositioningResponse xmlns="http://tempuri.org/"><GetAllArrivalTimesGetMaxPositioningResult/></GetAllArrivalTimesGetMaxPositioningResponse></s:Body></s:Envelope>`)
}

func (v *standView) alsa(r *http.Request, _ string) *standAnswer {
	if strings.Contains(r.URL.Path, "getItinerary") {
		return standJSON(obj{"status": "ok", "info": obj{"itinerary": []obj{}, "shapes": []obj{}}})
	}
	return standJSON(obj{"status": "ok", "info": []obj{}})
}

func (v *standView) tarragona(*http.Request, string) *standAnswer {
	return standJSON(obj{"lineas": []obj{}})
}

func (v *standView) figueres(r *http.Request, _ string) *standAnswer {
	num := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	rows := []obj{}
	for _, l := range standLinesOf("2059") {
		for k := 0; l.agency == "FIG_1" && k < standInStops; k++ {
			if fmt.Sprint(figueresStops[l.stopID(k)]) != num {
				continue
			}
			for dir := range 2 {
				for _, m := range v.minutesTo(&l, dir, l.stopID(k)) {
					rows = append(rows, obj{"id": len(rows) + 1, "linia": l.code, "idLine": 3401, "arribada": fmt.Sprintf("%d min", m), "vehicleId": 79})
				}
			}
		}
	}
	return standJSON(rows)
}

// ---- places and walks ----

func (v *standView) nominatim(r *http.Request, _ string) *standAnswer {
	return standJSON([]obj{{"place_id": 1, "lat": "41.5385", "lon": "2.4447", "display_name": r.URL.Query().Get("q") + ", Mataró, Maresme, Barcelona, Catalunya", "type": "residential", "class": "highway", "address": obj{"road": "Carrer de Prova", "city": "Mataró"}}})
}

func (v *standView) photon(r *http.Request, _ string) *standAnswer {
	return standJSON(obj{"features": []obj{{"type": "Feature", "geometry": obj{"type": "Point", "coordinates": []float64{2.4447, 41.5385}}, "properties": obj{"name": r.URL.Query().Get("q"), "street": "Carrer de Prova", "city": "Mataró", "county": "Maresme", "state": "Catalunya", "countrycode": "ES", "osm_key": "highway", "type": "street"}}}})
}

func (v *standView) walks(_ *http.Request, body string) *standAnswer {
	var q struct {
		Coordinates [][2]float64 `json:"coordinates"`
	}
	if json.Unmarshal([]byte(body), &q) != nil || len(q.Coordinates) < 2 {
		return nil
	}
	a, b := q.Coordinates[0], q.Coordinates[len(q.Coordinates)-1]
	d := math.Round(haversineKm(a[1], a[0], b[1], b[0]) * 1300)
	return standJSON(obj{"type": "FeatureCollection", "features": []obj{{"type": "Feature", "geometry": obj{"type": "LineString", "coordinates": [][2]float64{a, {(a[0] + b[0]) / 2, a[1]}, b}}, "properties": obj{"summary": obj{"distance": d + 0.4, "duration": d / 1.25}}}}})
}

// teisa has its notices: there is nothing else to ask it for.
func (v *standView) teisa(*http.Request, string) *standAnswer {
	return &standAnswer{200, "application/x-protobuf", encodeTestAlertFeed("1354", "L001", "ca", "Parada anul·lada")}
}

func (v *standView) files(r *http.Request, _ string) *standAnswer {
	file := map[string]string{
		"/ftransit/Fichero_CER_FOMENTO/fomento_transit.zip": "renfe", "/gtransit/Fichero_AV_LD/google_transit.zip": "renfe_ld", "/google/google_transit.zip": "fgc",
		"/OpenData/google_transit.zip": "amb", "/v1/static/datasets/gtfs.zip": "tmb", "/GTFS/zip/TBX.zip": "tbx", "/GTFS/zip/TBS.zip": "tbs",
		"/teisa-bus/teisa-dades-obertes/releases/latest/download/gtfs-teisa.zip": "teisa",
	}[r.URL.Path]
	if n, ok := strings.CutPrefix(r.URL.Path, "/api/Fichero/download/"); ok {
		file = n
	} else if strings.HasSuffix(r.URL.Path, "busos-interurbans-GTFS.zip") {
		file = "gencat"
	}
	if zip, ok := v.in.zips[file]; ok {
		return &standAnswer{200, "application/zip", zip}
	}
	return nil
}

func readAllString(r io.Reader) string {
	b, _ := io.ReadAll(r)
	return string(b)
}
