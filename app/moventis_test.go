package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Answers captured from moventis.es on 2026-11-23 (C-10, line 53).
const (
	movTestPlaceholder = `[{"idLinea":"A","desc_linea":"A","trayectos":{"A":{"0A":{"minutos":"' ''","adaptada":"A","real":"N","hora":"A","tiempo":"A h  min"}}},"incidencias":null,"selected":0}]`
	movTestTimetable   = `[{"idLinea":53,"desc_linea":"C-10","trayectos":{"(C10) BCN - MATARÓ (PER LA NII)":{"00044":{"minutos":"44' 00''","adaptada":null,"real":"N","hora":"22:08","tiempo":"00 h 44 min"}}},"incidencias":null,"selected":1}]`
	movTestTwoBuses    = `[{"idLinea":53,"desc_linea":"C-10","trayectos":{"Mataró":[{"minutos":"26 min 42.3781659 s","adaptada":null,"real":"S"},{"minutos":"37 min 05.0064306 s","adaptada":null,"real":"S"}]},"incidencias":null,"selected":1}]`
	movTestMixed       = `[{"idLinea":53,"desc_linea":"C-10","trayectos":{"Mataró":[{"minutos":"00 min 45.0624534 s","adaptada":null,"real":"S"}],"(C10) BCN - MATARÓ (PER LA NII)":{"00049":{"minutos":"49' 00''","adaptada":null,"real":"N","hora":"22:14","tiempo":"00 h 49 min"}}},"incidencias":null,"selected":1},{"idLinea":59,"desc_linea":"C-30","trayectos":{"Vilassar de Mar":[{"minutos":"37 min 59.3 s","adaptada":null,"real":"S"}]},"incidencias":null,"selected":0}]`
)

func movTestRoutes(t *testing.T) []movRoute {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "moventis_c10_trayectos.json"))
	if err != nil {
		t.Fatal(err)
	}
	routes, err := parseMovRoutes(53, b)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

func TestMovParseRoutes(t *testing.T) {
	routes := movTestRoutes(t)
	if len(routes) != 2 {
		t.Fatalf("routes: %d", len(routes))
	}
	var toMataro *movRoute
	for i := range routes {
		if routes[i].Trayecto == 2 {
			toMataro = &routes[i]
		}
	}
	if toMataro == nil || toMataro.Dest != "MATARÓ" || len(toMataro.Stops) < 30 || toMataro.Stops[0].ID != 19946 {
		t.Fatalf("route 2: %+v", toMataro)
	}
	for i := 1; i < len(toMataro.Stops); i++ {
		if toMataro.Stops[i].Km < toMataro.Stops[i-1].Km {
			t.Errorf("stops out of order at %d", i)
		}
	}
	if _, err := parseMovRoutes(53, []byte(`[{"numLinea":"53"}]`)); !errors.Is(err, errMovNoRoutes) {
		t.Errorf("empty answer: %v", err)
	}
}

func TestMovParseArrayTrayecto(t *testing.T) {
	// C-20 encodes ID_TRAYECTO as an array ([1, 2] for concatenated loop, [3] for single).
	raw := `[
		{"ID_TRAYECTO":[1,2],"DESC_TRAYECTO":"(C20) MATARÓ - LLAVANERES - SANT VICENÇ D MONTALT","TrayectosDet":[
			{"ID_TRAYECTO":1,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":7340,"DESC_PARADA":"Hospital","MUNICIPIO":"MATARÓ","LATITUD":41.555,"LONGITUD":2.428}},
			{"ID_TRAYECTO":1,"SECUENCIA":20,"NKM_ORIGEN":14.6,"Parada":{"ID_PARADA":7400,"DESC_PARADA":"Can Cinto","MUNICIPIO":"SANT VICENÇ DE MONTALT","LATITUD":41.580,"LONGITUD":2.505}},
			{"ID_TRAYECTO":2,"SECUENCIA":30,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":7400,"DESC_PARADA":"Can Cinto","MUNICIPIO":"SANT VICENÇ DE MONTALT","LATITUD":41.580,"LONGITUD":2.505}},
			{"ID_TRAYECTO":2,"SECUENCIA":40,"NKM_ORIGEN":10.7,"Parada":{"ID_PARADA":7340,"DESC_PARADA":"Hospital","MUNICIPIO":"MATARÓ","LATITUD":41.555,"LONGITUD":2.428}}
		]},
		{"ID_TRAYECTO":[3],"DESC_TRAYECTO":"(C20) MATARÓ - LLAVANERES","TrayectosDet":[
			{"ID_TRAYECTO":3,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":7340,"DESC_PARADA":"Hospital","MUNICIPIO":"MATARÓ","LATITUD":41.555,"LONGITUD":2.428}},
			{"ID_TRAYECTO":3,"SECUENCIA":20,"NKM_ORIGEN":11.5,"Parada":{"ID_PARADA":7380,"DESC_PARADA":"Clòsens","MUNICIPIO":"SANT ANDREU DE LLAVANERES","LATITUD":41.573,"LONGITUD":2.482}}
		]}
	]`
	routes, err := parseMovRoutes(57, []byte(raw))
	if err != nil {
		t.Fatalf("parseMovRoutes C-20 array: %v", err)
	}
	if len(routes) != 3 {
		t.Fatalf("want 3 routes (trayectos 1, 2, 3), got %d: %+v", len(routes), routes)
	}
	if routes[0].Trayecto != 1 || routes[0].Dest != "SANT VICENÇ D MONTALT" || len(routes[0].Stops) != 2 {
		t.Errorf("route 0: %+v", routes[0])
	}
	if routes[1].Trayecto != 2 || routes[1].Dest != "MATARÓ" || len(routes[1].Stops) != 2 || routes[1].Stops[0].Km != 0 {
		t.Errorf("route 1: %+v", routes[1])
	}
	if routes[2].Trayecto != 3 || routes[2].Dest != "LLAVANERES" || len(routes[2].Stops) != 2 {
		t.Errorf("route 2: %+v", routes[2])
	}
}

func TestMovParseStopTimes(t *testing.T) {
	if _, err := parseMovStopTimes([]byte(movTestPlaceholder)); !errors.Is(err, errMovThrottled) {
		t.Errorf("placeholder: %v", err)
	}
	// Timetable-only times are not predictions: no EtaSec, only Sched.
	if e, err := parseMovStopTimes([]byte(movTestTimetable)); err != nil || len(e) != 1 || len(e[0].EtaSec) != 0 || len(e[0].Sched) != 1 || e[0].Sched[0] != "22:08" {
		t.Errorf("timetable-only times: %+v %v", e, err)
	}
	e, err := parseMovStopTimes([]byte(movTestTwoBuses))
	if err != nil || len(e) != 1 || e[0].LineID != 53 || e[0].Dest != "Mataró" || len(e[0].EtaSec) != 2 || math.Abs(e[0].EtaSec[0]-1602.378) > 0.01 {
		t.Errorf("two buses: %+v %v", e, err)
	}
	e, err = parseMovStopTimes([]byte(movTestMixed))
	if err != nil || len(e) != 3 {
		t.Fatalf("mixed: %+v %v", e, err)
	}
	for _, x := range e {
		if x.LineID == 53 && x.Dest == "Mataró" && (len(x.EtaSec) != 1 || math.Abs(x.EtaSec[0]-45.06) > 0.01) {
			t.Errorf("C-10 at the stop: %+v", x)
		}
	}
}

func TestMovSamples(t *testing.T) {
	routes := movTestRoutes(t)
	s := &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}}, Routes: map[int][]movRoute{53: routes}}
	sm := movSamples(s, []int{53})
	seen := map[int]bool{}
	for _, x := range sm {
		if seen[x.StopID] {
			t.Errorf("stop %d asked twice", x.StopID)
		}
		seen[x.StopID] = true
	}
	for _, rt := range routes {
		if !seen[rt.Stops[0].ID] || !seen[rt.Stops[len(rt.Stops)-1].ID] {
			t.Errorf("route %d: first or last stop not sampled", rt.Trayecto)
		}
	}
	// C-10 (about 27 km a direction, 26-minute day-average headway at
	// 22 km/h) is sampled about every 7.6 km: 4 or 5 stops a direction, not
	// the 19 or 20 of the old fixed 1.5 km spacing.
	total := len(routes[0].Stops) + len(routes[1].Stops)
	if len(sm) > 12 || len(sm) < 6 {
		t.Errorf("%d samples of %d stops, want 6..12", len(sm), total)
	}
	for _, rt := range routes {
		spacing := movSpacingKm(53, rt.Stops[len(rt.Stops)-1].Km)
		last := math.Inf(-1)
		for i, st := range rt.Stops {
			if !seen[st.ID] || i == len(rt.Stops)-1 {
				continue
			}
			// a stop may be picked from the window [spacing/2, spacing]
			if i > 0 && st.Km-last < spacing/2 {
				t.Errorf("route %d: stop %d at %.1f km is %.1f km after the previous sample (spacing %.1f)", rt.Trayecto, st.ID, st.Km, st.Km-last, spacing)
			}
			last = st.Km
		}
	}
}

// TestMovSpacingKm: speed x headway x factor, clamped to [1.5 km, route/2].
func TestMovSpacingKm(t *testing.T) {
	cases := []struct {
		line    int
		routeKm float64
		want    float64
	}{
		{53, 27, 22 * 26.0 / 60 * movSpacingFactor}, // C-10
		{47, 32, 40 * 8.0 / 60 * movSpacingFactor},  // e11.1, every 8 minutes
		{68, 38, 19}, // N-80: capped at half the route
		{999, 20, 22 * 15.0 / 60 * movSpacingFactor}, // an unlisted line: the defaults
		{53, 2, movStopSpacingKm},                    // never under 1.5 km
	}
	for _, c := range cases {
		if got := movSpacingKm(c.line, c.routeKm); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("movSpacingKm(%d, %v) = %v, want %v", c.line, c.routeKm, got, c.want)
		}
	}
}

// TestMovEstimate: the probe's C-10 countdowns towards Mataró give one bus,
// just before El Masnou (0:45 from Camil Fabra); the bus 20 minutes from the
// route's second stop has not left its terminus and is not drawn. Positions
// run with the countdown, and never go behind the previous sampled stop.
func TestMovEstimate(t *testing.T) {
	routes := movTestRoutes(t)
	s := &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10", Color: "#9AFF1F"}}, Routes: map[int][]movRoute{53: routes}}
	at := time.Date(2026, 11, 23, 21, 25, 0, 0, madrid)
	eta := map[int]float64{7187: 1252, 7188: 1602, 7189: 1740, 7190: 1826, 7191: 2018, 7192: 2221, 7193: 2273, 7194: 2453, 7201: 45, 7204: 242, 7205: 279}
	preds := map[[3]int]movPrediction{}
	for stop, e := range eta {
		preds[[3]int{53, 2, stop}] = movPrediction{LineID: 53, Trayecto: 2, StopID: stop, EtaSec: []float64{e}, At: at}
	}
	vs := movEstimate(s, []int{53}, preds, at)
	if len(vs) != 1 {
		t.Fatalf("buses: %s", toJSON(vs))
	}
	v := vs[0].(*Obj)
	if v.Get("stopName") != "C. de Camil Fabra (Laboratoris Alcon-Cusí)" || v.Get("isEstimated") != true || v.Get("positionSource") != "stop_predictions" || v.Get("lineRef") != "moventis:C-10" {
		t.Errorf("bus: %s", toJSON(v))
	}
	// Between St.Bru/Prim (the previous sampled stop) and Camil Fabra.
	if lat := jsNumber(v.Get("lat")); lat < 41.453 || lat > 41.4724 {
		t.Errorf("position: %s", toJSON(v))
	}
	// A minute later the countdown has passed: the bus is at the stop.
	later := movEstimate(s, []int{53}, preds, at.Add(time.Minute))
	if len(later) != 1 || jsNumber(later[0].(*Obj).Get("nextStopEtaSec")) != 0 {
		t.Errorf("a minute later: %s", toJSON(later))
	}
	// Predictions older than movObsMaxAge are not used.
	if old := movEstimate(s, []int{53}, preds, at.Add(movObsMaxAge+time.Minute)); len(old) != 0 {
		t.Errorf("stale predictions used: %s", toJSON(old))
	}
}

// TestMovRouteFor: a prediction at a stop both directions share goes to the
// route whose destination matches.
func TestMovRouteFor(t *testing.T) {
	routes := movTestRoutes(t)
	s := &movStatic{Routes: map[int][]movRoute{53: routes}}
	if rt, ok := s.routeFor(53, 7201, "Mataró"); !ok || rt.Trayecto != 2 {
		t.Errorf("only route through the stop: %+v %v", rt.Trayecto, ok)
	}
	if _, ok := s.routeFor(53, 999999, "Mataró"); ok {
		t.Error("unknown stop matched")
	}
}

func TestMovRouteDest(t *testing.T) {
	cases := map[string]string{
		"(C10) BCN - MATARÓ (PER LA NII)": "MATARÓ",
		"865 MATARÓ-BELLATERRA":           "BELLATERRA",
		"(C30) MATARÓ - VILASSAR DE DALT": "VILASSAR DE DALT",
	}
	for desc, want := range cases {
		if got := movRouteDest(movRoute{Desc: desc}); got != want {
			t.Errorf("%q -> %q, want %q", desc, got, want)
		}
	}
}

func TestMovKML(t *testing.T) {
	kml := []byte(`<kml><Document><Placemark><LineString><coordinates>
	  2.4416,41.5398,0 2.4420,41.5401,0
	  2.4431,41.5409,0</coordinates></LineString></Placemark></Document></kml>`)
	pts := parseMovKML(kml)
	if len(pts) != 3 || pts[0] != [2]float64{41.5398, 2.4416} {
		t.Errorf("points: %v", pts)
	}
	if parseMovKML([]byte(`<kml><name>x</name></kml>`)) != nil {
		t.Error("no coordinates should give nil")
	}

	// Malformed tuples and out-of-bounds coordinates (outside lat [35,45], lon [-5,5]) are skipped.
	mixed := []byte(`<kml><coordinates>
		badtuple abc,41.54 2.44,notanumber
		10.0,41.54,0 2.44,50.0,0 -6.0,41.54,0 2.44,34.0,0
		2.4416,41.5398,0 2.4431,41.5409,0
	</coordinates></kml>`)
	pts = parseMovKML(mixed)
	if len(pts) != 2 || pts[0] != [2]float64{41.5398, 2.4416} || pts[1] != [2]float64{41.5409, 2.4431} {
		t.Errorf("mixed malformed/out-of-bounds points: %v", pts)
	}

	// Single valid point returns nil.
	single := []byte(`<kml><coordinates>2.4416,41.5398,0 99.0,99.0,0</coordinates></kml>`)
	if got := parseMovKML(single); got != nil {
		t.Errorf("single valid point should give nil, got %v", got)
	}

	// More than rtMaxShapePoints points are thinned to exactly rtMaxShapePoints preserving endpoints.
	var sb strings.Builder
	sb.WriteString(`<kml><coordinates>`)
	totalPts := rtMaxShapePoints + 50
	for i := 0; i < totalPts; i++ {
		lat := 41.40 + float64(i)*0.0005
		lon := 2.15 + float64(i)*0.0005
		fmt.Fprintf(&sb, "%.6f,%.6f,0 ", lon, lat)
	}
	sb.WriteString(`</coordinates></kml>`)
	thinned := parseMovKML([]byte(sb.String()))
	if len(thinned) != rtMaxShapePoints {
		t.Fatalf("thinned len=%d, want %d", len(thinned), rtMaxShapePoints)
	}
	wantFirst := [2]float64{41.40, 2.15}
	wantLast := [2]float64{41.40 + float64(totalPts-1)*0.0005, 2.15 + float64(totalPts-1)*0.0005}
	if math.Abs(thinned[0][0]-wantFirst[0]) > 1e-6 || math.Abs(thinned[0][1]-wantFirst[1]) > 1e-6 {
		t.Errorf("thinned first=%v, want %v", thinned[0], wantFirst)
	}
	last := thinned[len(thinned)-1]
	if math.Abs(last[0]-wantLast[0]) > 1e-6 || math.Abs(last[1]-wantLast[1]) > 1e-6 {
		t.Errorf("thinned last=%v, want %v", last, wantLast)
	}
}

// TestMovCatalog: the followed lines go into the line catalog with their
// routes as directions, and "moventis:C-10" opens like a train line.
func TestMovCatalog(t *testing.T) {
	routes := movTestRoutes(t)
	s := &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10", Name: "MATARO - BARCELONA (PER N-II)", Color: "#9AFF1F"}}, Routes: map[int][]movRoute{53: routes}}
	s.publishCatalog([]int{53})
	defer rtCatalog.Delete(movAgencyID)
	if ops := lineOperators(); len(ops) != len(reportOperators)+1 || ops[len(ops)-1].ID != movAgencyID {
		t.Fatalf("operators: %+v", ops)
	}
	info, op, code, ok := railLineRef("moventis:c-10")
	if !ok || info.ID != movAgencyID || code != "C-10" {
		t.Fatalf("line ref: %v %v %v", info.ID, code, ok)
	}
	prof := op.Profiles["C-10"]
	if prof == nil || len(prof.Directions) != 2 || prof.Directions[0].Headsign != "Barcelona" || prof.Directions[1].Headsign != "Mataró" {
		t.Fatalf("profile: %+v", prof)
	}
	if !prof.Directions[1].GeometryFromStops || len(prof.Directions[1].Stops) < 30 {
		t.Errorf("direction 1: %d stops, from stops %v", len(prof.Directions[1].Stops), prof.Directions[1].GeometryFromStops)
	}
	d := railLineDetails(info, op, code, "1", nil, time.Now())
	if d.Get("mode") != "Bus" || d.Get("lineId") != "moventis:C-10" {
		t.Errorf("line view: mode %v id %v", d.Get("mode"), d.Get("lineId"))
	}
}

// movTestRoute builds a route of stops one km apart, ids from firstID, with
// the stop at km sharedKm replaced by sharedID.
func movTestRoute(line, trayecto, firstID, km, sharedKm, sharedID int) movRoute {
	rt := movRoute{LineID: line, Trayecto: trayecto}
	for k := 0; k <= km; k++ {
		id := firstID + k
		if k == sharedKm {
			id = sharedID
		}
		rt.Stops = append(rt.Stops, movStop{ID: id, Km: float64(k)})
	}
	return rt
}

// TestMovSamplesSharedStop: two lines whose routes share a stop at km 3 (the
// window for the first sample is km 2.2 to 4.4): the shared stop is asked
// instead of the stop further on, once.
func TestMovSamplesSharedStop(t *testing.T) {
	a := movTestRoute(901, 1, 1000, 20, 3, 500)
	b := movTestRoute(902, 1, 2000, 20, 3, 500)
	s := &movStatic{Routes: map[int][]movRoute{901: {a}, 902: {b}}}
	sm := movSamples(s, []int{901, 902})
	count := map[int]int{}
	for _, x := range sm {
		count[x.StopID]++
	}
	if count[500] != 1 {
		t.Errorf("shared stop asked %d times, want 1", count[500])
	}
	for _, id := range []int{1004, 2004, 1002, 2002} {
		if count[id] != 0 {
			t.Errorf("stop %d sampled although the shared stop is in its window", id)
		}
	}
	for _, rt := range []movRoute{a, b} {
		if count[rt.Stops[0].ID] != 1 || count[rt.Stops[len(rt.Stops)-1].ID] != 1 {
			t.Errorf("first or last stop of line %d missing", rt.LineID)
		}
	}
	for id, n := range count {
		if n > 1 {
			t.Errorf("stop %d asked %d times", id, n)
		}
	}
	// With nothing shared the furthest stop of the window wins the tie.
	c := movTestRoute(903, 1, 3000, 20, -1, 0)
	sm = movSamples(&movStatic{Routes: map[int][]movRoute{903: {c}}}, []int{903})
	if len(sm) < 3 || sm[1].StopID != 3004 {
		t.Errorf("tie: want the furthest stop (3004), got %+v", sm)
	}
}

func TestMovNextSched(t *testing.T) {
	at := time.Date(2026, 11, 23, 21, 25, 0, 0, madrid)
	if got := movNextSched([]string{"22:30", "22:08"}, at); !got.Equal(time.Date(2026, 11, 23, 22, 8, 0, 0, madrid)) {
		t.Errorf("same day: %v", got)
	}
	late := time.Date(2026, 11, 23, 23, 50, 0, 0, madrid)
	if got := movNextSched([]string{"00:05"}, late); !got.Equal(time.Date(2026, 11, 24, 0, 5, 0, 0, madrid)) {
		t.Errorf("after midnight: %v", got)
	}
	if !movNextSched([]string{"A", "7:5"}, at).IsZero() {
		t.Error("bad times parsed")
	}
}

func TestMovShouldAsk(t *testing.T) {
	now := time.Date(2026, 11, 23, 13, 0, 0, 0, madrid)
	obs := func(age time.Duration, o map[int]movLineObs) movStopObs {
		return movStopObs{At: now.Add(-age), Lines: o}
	}
	idle := map[int]movLineObs{53: {NextSched: now.Add(90 * time.Minute)}, 57: {}}
	followed := []int{53, 57}
	if movShouldAsk(now, obs(10*time.Minute, idle), true, followed, nil) {
		t.Error("no bus due: should skip")
	}
	if !movShouldAsk(now, movStopObs{}, false, followed, nil) {
		t.Error("never asked: should ask")
	}
	live := map[int]movLineObs{53: {Live: true}, 57: {}}
	if !movShouldAsk(now, obs(10*time.Minute, live), true, followed, nil) {
		t.Error("live bus seen: should ask")
	}
	soon := map[int]movLineObs{53: {NextSched: now.Add(40 * time.Minute)}}
	if !movShouldAsk(now, obs(10*time.Minute, soon), true, followed, nil) {
		t.Error("departure within 60 min: should ask")
	}
	if !movShouldAsk(now, obs(31*time.Minute, idle), true, followed, nil) {
		t.Error("30 minutes unasked: should ask")
	}
	if movShouldAsk(now, obs(29*time.Minute, idle), true, followed, nil) {
		t.Error("29 minutes: still skipped")
	}
}

func TestCleanMovStopName(t *testing.T) {
	cases := map[string]string{
		"Pg. de Prat de la Riba (Estació D¿Ocata)":           "Pg. de Prat de la Riba (Estació d'Ocata)",
		"Pg. de la Riera / Pl. U D¿Octubre":                  "Pg. de la Riera / Pl. U d'Octubre",
		"Camí Ral / Pl. de L´Ajuntament":                     "Camí Ral / Pl. de l'Ajuntament",
		"Baldomer Solà/Torrent D´En Valls":                   "Baldomer Solà/Torrent d'en Valls",
		"Rda. D´O`Donnell (Biblioteca Pompeu Fabra)":         "Rda. d'O'Donnell (Biblioteca Pompeu Fabra)",
		"Rbla. de  Guipúscoa (Metro la Pau)":                 "Rbla. de Guipúscoa (Metro la Pau)",
		"(Torrent de L´Ase) Prat de la Riba/Mare Déu  Núria": "(Torrent de l'Ase) Prat de la Riba/Mare Déu Núria",
		"Av. del Marquès de Mont-Roig/Pl. Països Catalans (": "Av. del Marquès de Mont-Roig/Pl. Països Catalans",
		"C. de Brusel.Les (Centre Comercial)":                "C. de Brussel·les (Centre Comercial)",
		"Pl.De França":                                       "Pl. de França",
		"Ctra. N-II (Centre Comercialcarrefour)":             "Ctra. N-II (Centre Comercial Carrefour)",
	}
	for in, want := range cases {
		if got := cleanMovStopName(in); got != want {
			t.Errorf("cleanMovStopName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMovRecordFansOutAllFollowedLines(t *testing.T) {
	// A single GetTiemposParada response for stop 7340 returns all 4 lines
	// serving that stop (53, 57, 59, 68). record() must fan the board out to
	// p.preds and p.obs[7340].Lines for every followed line.
	const stopID = 7340
	lineIDs := []int{53, 57, 59, 68}
	static := &movStatic{
		Lines:  map[int]movLine{},
		Routes: map[int][]movRoute{},
	}
	for _, id := range lineIDs {
		static.Lines[id] = movLine{ID: id, Code: "L" + numToString(float64(id))}
		static.Routes[id] = []movRoute{{
			LineID:   id,
			Trayecto: 1,
			Dest:     "MATARO",
			Stops:    []movStop{{ID: stopID, Name: "Shared Stop", Km: 5.0}},
		}}
	}
	body := []byte(`[
		{"idLinea":53,"desc_linea":"C-10","trayectos":{"MATARO":[{"minutos":"04 min 10.0 s","adaptada":null,"real":"S"}]}},
		{"idLinea":57,"desc_linea":"C-20","trayectos":{"MATARO":[{"minutos":"07 min 00.0 s","adaptada":null,"real":"S"}]}},
		{"idLinea":59,"desc_linea":"C-30","trayectos":{"MATARO":[{"minutos":"11 min 30.0 s","adaptada":null,"real":"S"}]}},
		{"idLinea":68,"desc_linea":"E11.1","trayectos":{"MATARO":[{"minutos":"15 min 00.0 s","adaptada":null,"real":"S"}]}}
	]`)
	etas, err := parseMovStopTimes(body)
	if err != nil {
		t.Fatalf("parseMovStopTimes: %v", err)
	}
	p := &movPoller{
		lineIDs: lineIDs,
		preds:   map[[3]int]movPrediction{},
		obs:     map[int]movStopObs{},
	}
	now := time.Now()
	p.record(static, stopID, etas, now)

	obs, ok := p.obs[stopID]
	if !ok {
		t.Fatalf("expected p.obs[%d] to be populated", stopID)
	}
	for _, id := range lineIDs {
		pr, ok := p.preds[[3]int{id, 1, stopID}]
		if !ok || len(pr.EtaSec) == 0 {
			t.Errorf("line %d missing prediction after single stop-7340 fan-out", id)
		}
		if !obs.Lines[id].Live {
			t.Errorf("line %d expected Live=true in p.obs[%d].Lines", id, stopID)
		}
	}
}

type movRoundTripFunc func(*http.Request) (*http.Response, error)

func (f movRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func swapMovHTTP(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	prev := movHTTP
	movHTTP = &http.Client{Transport: rt}
	t.Cleanup(func() { movHTTP = prev })
}

func movResp(status int, body string, hdr http.Header) *http.Response {
	if hdr == nil {
		hdr = http.Header{}
	}
	return &http.Response{
		StatusCode: status,
		Header:     hdr,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type movZeroReader struct {
	rem int
}

func (r *movZeroReader) Read(p []byte) (int, error) {
	if r.rem <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if n > r.rem {
		n = r.rem
	}
	clear(p[:n])
	r.rem -= n
	return n, nil
}

type movErrReader struct {
	err error
}

func (r movErrReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestMovPollerEffectiveGapLocked(t *testing.T) {
	p := &movPoller{}
	p.mu.Lock()
	defer p.mu.Unlock()

	// Zero or negative minGap falls back to movMinGap.
	for _, mg := range []time.Duration{0, -5 * time.Second} {
		p.minGap = mg
		for i := 0; i < 20; i++ {
			g := p.effectiveGapLocked()
			if g < movMinGap || g >= movMinGap+movGapJitterMs*time.Millisecond {
				t.Fatalf("minGap=%v: effectiveGapLocked()=%v out of [%v, %v)", mg, g, movMinGap, movMinGap+movGapJitterMs*time.Millisecond)
			}
		}
	}

	// Positive minGap is preserved plus [0, movGapJitterMs) jitter.
	p.minGap = 22 * time.Second
	for i := 0; i < 20; i++ {
		g := p.effectiveGapLocked()
		if g < 22*time.Second || g >= 22*time.Second+movGapJitterMs*time.Millisecond {
			t.Fatalf("minGap=22s: effectiveGapLocked()=%v out of [22s, 24s)", g)
		}
	}
}

func TestMovPollerThrottledBackoffAndMinGapGrowth(t *testing.T) {
	p := &movPoller{
		minGap:   movMinGap,
		okStreak: 3,
	}

	wantBackoffs := []time.Duration{
		1 * time.Minute,
		2 * time.Minute,
		4 * time.Minute,
		8 * time.Minute,
		10 * time.Minute,
		10 * time.Minute,
	}
	wantMinGaps := []time.Duration{
		22 * time.Second,
		30 * time.Second,
		30 * time.Second,
		30 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}

	for i := range wantBackoffs {
		before := time.Now()
		p.throttled()
		after := time.Now()

		if p.backoff != wantBackoffs[i] {
			t.Fatalf("step %d: backoff=%v, want %v", i, p.backoff, wantBackoffs[i])
		}
		if p.minGap != wantMinGaps[i] {
			t.Fatalf("step %d: minGap=%v, want %v", i, p.minGap, wantMinGaps[i])
		}
		if p.okStreak != 0 {
			t.Fatalf("step %d: okStreak=%d, want 0", i, p.okStreak)
		}
		if p.stats.Throttled != i+1 {
			t.Fatalf("step %d: stats.Throttled=%d, want %d", i, p.stats.Throttled, i+1)
		}
		if p.lastThrottle.Before(before) || p.lastThrottle.After(after) {
			t.Fatalf("step %d: lastThrottle=%v not in [%v, %v]", i, p.lastThrottle, before, after)
		}
		if !p.until.Equal(p.throttledUntil) {
			t.Fatalf("step %d: until=%v != throttledUntil=%v", i, p.until, p.throttledUntil)
		}
		if p.until.Before(before.Add(wantBackoffs[i]/2-time.Second)) || p.until.After(after.Add(wantBackoffs[i]+time.Second)) {
			t.Fatalf("step %d: until=%v out of expected range", i, p.until)
		}
	}
}

func TestMovPollerOkHysteresisRecovery(t *testing.T) {
	// With backoff == 0, ok() only records LastOK and increments okStreak.
	p := &movPoller{minGap: movMinGap}
	p.ok()
	if p.stats.LastOK.IsZero() || p.okStreak != 1 || p.backoff != 0 {
		t.Fatalf("clean ok: lastOK=%v streak=%d backoff=%v", p.stats.LastOK, p.okStreak, p.backoff)
	}

	// While within the 10x quiet window, even 6 clean answers do NOT reset backoff or minGap.
	p.backoff = movBackoffMin
	p.minGap = 22 * time.Second
	p.okStreak = 0
	p.lastThrottle = time.Now().Add(-5 * movBackoffMin)
	for i := 1; i <= 6; i++ {
		p.ok()
		if p.backoff != movBackoffMin || p.minGap != 22*time.Second {
			t.Fatalf("within quiet window hit %d: unexpectedly cleared backoff=%v minGap=%v", i, p.backoff, p.minGap)
		}
		if p.okStreak != i {
			t.Fatalf("within quiet window hit %d: okStreak=%d", i, p.okStreak)
		}
	}

	// Once past 10x quiet window, 1..4 clean answers keep backoff; the 5th resets it.
	p.okStreak = 0
	p.lastThrottle = time.Now().Add(-(10*movBackoffMin + time.Second))
	for i := 1; i <= 4; i++ {
		p.ok()
		if p.backoff != movBackoffMin || p.minGap != 22*time.Second {
			t.Fatalf("quiet hit %d: cleared prematurely backoff=%v minGap=%v", i, p.backoff, p.minGap)
		}
		if p.okStreak != i {
			t.Fatalf("quiet hit %d: okStreak=%d, want %d", i, p.okStreak, i)
		}
	}
	p.ok()
	if p.backoff != 0 || p.okStreak != 0 || p.minGap != movMinGap {
		t.Fatalf("5th quiet hit did not reset: backoff=%v okStreak=%d minGap=%v", p.backoff, p.okStreak, p.minGap)
	}

	// Zero lastThrottle also counts as quiet after 5 clean hits.
	p.backoff = 2 * time.Minute
	p.minGap = movMaxMinGap
	p.okStreak = 0
	p.lastThrottle = time.Time{}
	for i := 0; i < 4; i++ {
		p.ok()
	}
	if p.backoff == 0 {
		t.Fatalf("zero lastThrottle cleared before 5 hits")
	}
	p.ok()
	if p.backoff != 0 || p.okStreak != 0 || p.minGap != movMinGap {
		t.Fatalf("zero lastThrottle 5th hit did not reset: backoff=%v okStreak=%d minGap=%v", p.backoff, p.okStreak, p.minGap)
	}
}

func TestMovPollerFailed(t *testing.T) {
	p := &movPoller{minGap: movMinGap}
	before := time.Now()
	p.failed(errors.New("dial tcp timeout"))
	if p.stats.Errors != 1 || p.stats.LastError == "" {
		t.Fatalf("failed stats: errors=%d lastError=%q", p.stats.Errors, p.stats.LastError)
	}
	if p.until.Before(before.Add(movBackoffMin)) {
		t.Fatalf("failed did not advance until by movBackoffMin: until=%v before=%v", p.until, before)
	}

	// A later until must not be shrunk by failed().
	later := time.Now().Add(5 * time.Minute)
	p.until = later
	p.failed(errors.New("second error"))
	if p.stats.Errors != 2 || !p.until.Equal(later) {
		t.Fatalf("failed shrank later until: errors=%d until=%v want=%v", p.stats.Errors, p.until, later)
	}
}

func TestMovPollerDoGet(t *testing.T) {
	t.Run("200_updates_gap_and_headers", func(t *testing.T) {
		var gotURL, gotUA, gotAccept string
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			gotURL = req.URL.String()
			gotUA = req.Header.Get("User-Agent")
			gotAccept = req.Header.Get("Accept")
			return movResp(http.StatusOK, `{"ok":true}`, nil), nil
		}))

		p := &movPoller{minGap: movMinGap}
		before := time.Now()
		body, err := p.doGet(context.Background(), "/api/test", true)
		if err != nil {
			t.Fatalf("doGet 200: %v", err)
		}
		if string(body) != `{"ok":true}` {
			t.Fatalf("body=%q", string(body))
		}
		if gotURL != movBase+"/api/test" || gotUA != movUserAgent || gotAccept != "application/json" {
			t.Fatalf("request mismatch: url=%q ua=%q accept=%q", gotURL, gotUA, gotAccept)
		}
		if p.stats.Requests != 1 {
			t.Fatalf("requests=%d, want 1", p.stats.Requests)
		}
		if p.until.Before(before.Add(movMinGap)) {
			t.Fatalf("updateMinGap=true did not advance until: %v", p.until)
		}

		// updateMinGap=false must not touch until.
		p2 := &movPoller{minGap: movMinGap}
		if _, err := p2.doGet(context.Background(), "/api/test", false); err != nil {
			t.Fatalf("doGet 200 no-gap: %v", err)
		}
		if !p2.until.IsZero() || p2.stats.Requests != 1 {
			t.Fatalf("updateMinGap=false altered until=%v requests=%d", p2.until, p2.stats.Requests)
		}
	})

	t.Run("429_retry_after_parsing_and_clamping", func(t *testing.T) {
		cases := []struct {
			name        string
			retryAfter  string
			wantMinWait time.Duration
			wantMaxWait time.Duration
		}{
			{"valid_seconds", "120", 119 * time.Second, 125 * time.Second},
			{"clamped_to_max", "9999", movBackoffMax - time.Second, movBackoffMax + 5*time.Second},
			{"missing_falls_back", "", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"invalid_http_date_falls_back", "Wed, 21 Oct 2026 07:28:00 GMT", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"zero_falls_back", "0", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"negative_falls_back", "-15", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				upstreamGuard.resetAll()
				t.Cleanup(upstreamGuard.resetAll)
				swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					h := http.Header{}
					if tc.retryAfter != "" {
						h.Set("Retry-After", tc.retryAfter)
					}
					return movResp(http.StatusTooManyRequests, "slow down", h), nil
				}))
				p := &movPoller{minGap: movMinGap}
				before := time.Now()
				_, err := p.doGet(context.Background(), "/api/429", false)
				if !errors.Is(err, errMovRateLimited) {
					t.Fatalf("got err=%v, want errMovRateLimited", err)
				}
				dUntil := p.until.Sub(before)
				dThrottled := p.throttledUntil.Sub(before)
				if dUntil < tc.wantMinWait || dUntil > tc.wantMaxWait {
					t.Fatalf("until delta=%v not in [%v, %v]", dUntil, tc.wantMinWait, tc.wantMaxWait)
				}
				if dThrottled < tc.wantMinWait || dThrottled > tc.wantMaxWait {
					t.Fatalf("throttledUntil delta=%v not in [%v, %v]", dThrottled, tc.wantMinWait, tc.wantMaxWait)
				}
			})
		}

		// Does not shrink an already-later deadline.
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			h := http.Header{}
			h.Set("Retry-After", "30")
			return movResp(http.StatusTooManyRequests, "", h), nil
		}))
		later := time.Now().Add(8 * time.Minute)
		p := &movPoller{minGap: movMinGap, until: later, throttledUntil: later}
		if _, err := p.doGet(context.Background(), "/api/429", false); !errors.Is(err, errMovRateLimited) {
			t.Fatalf("got err=%v, want errMovRateLimited", err)
		}
		if !p.until.Equal(later) || !p.throttledUntil.Equal(later) {
			t.Fatalf("429 shrank later deadlines: until=%v throttledUntil=%v want=%v", p.until, p.throttledUntil, later)
		}
	})

	t.Run("non_200_transport_and_body_limits", func(t *testing.T) {
		// Non-200 HTTP error.
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusServiceUnavailable, "unavailable", nil), nil
		}))
		p := &movPoller{minGap: movMinGap}
		if _, err := p.doGet(context.Background(), "/api/503", false); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
			t.Fatalf("expected HTTP 503 error, got %v", err)
		}

		// Transport error.
		boom := errors.New("connection reset")
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, boom
		}))
		if _, err := p.doGet(context.Background(), "/api/err", false); !errors.Is(err, boom) {
			t.Fatalf("expected transport error, got %v", err)
		}

		// 8 MiB body cap exceeded.
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(&movZeroReader{rem: (8 << 20) + 1}),
			}, nil
		}))
		if _, err := p.doGet(context.Background(), "/api/big", false); err == nil || !strings.Contains(err.Error(), "exceeded") {
			t.Fatalf("expected 8 MiB exceeded error, got %v", err)
		}

		// Body read error.
		readBoom := errors.New("read interrupted")
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(movErrReader{err: readBoom}),
			}, nil
		}))
		if _, err := p.doGet(context.Background(), "/api/readerr", false); !errors.Is(err, readBoom) {
			t.Fatalf("expected read error, got %v", err)
		}

		// Invalid URL path fails NewRequestWithContext.
		if _, err := p.doGet(context.Background(), "/\x7f", false); err == nil {
			t.Fatalf("expected invalid URL error")
		}
	})
}

func TestMovPollerGetAndGetInteractive(t *testing.T) {
	t.Run("get_immediate_and_canceled_wait", func(t *testing.T) {
		calls := 0
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return movResp(http.StatusOK, "ok", nil), nil
		}))

		p := &movPoller{minGap: movMinGap}
		before := time.Now()
		body, err := p.get(context.Background(), "/api/bg")
		if err != nil || string(body) != "ok" || calls != 1 {
			t.Fatalf("get immediate: body=%q err=%v calls=%d", string(body), err, calls)
		}
		if p.until.Before(before.Add(movMinGap)) {
			t.Fatalf("get did not advance until: %v", p.until)
		}

		// Canceled context during wait must return immediately without HTTP call.
		p.until = time.Now().Add(5 * time.Minute)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := p.get(ctx, "/api/bg"); !errors.Is(err, context.Canceled) {
			t.Fatalf("get canceled wait: got %v, want context.Canceled", err)
		}
		if calls != 1 {
			t.Fatalf("canceled get should not have called movHTTP (calls=%d)", calls)
		}
	})

	t.Run("getInteractive_fast_fail_immediate_and_canceled", func(t *testing.T) {
		calls := 0
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return movResp(http.StatusOK, "live", nil), nil
		}))

		// Fast-fail when throttledUntil is in the future.
		p := &movPoller{
			minGap:         movMinGap,
			throttledUntil: time.Now().Add(time.Minute),
		}
		if _, err := p.getInteractive(context.Background(), "/api/click"); !errors.Is(err, errMovThrottled) {
			t.Fatalf("throttled getInteractive: got %v, want errMovThrottled", err)
		}
		if calls != 0 {
			t.Fatalf("throttled getInteractive should not call movHTTP (calls=%d)", calls)
		}

		// Clear throttle: immediate call succeeds and sets interactiveUntil (~800ms),
		// leaving background until untouched even if background until is far in the future.
		bgUntil := time.Now().Add(10 * time.Second)
		p.throttledUntil = time.Time{}
		p.until = bgUntil
		before := time.Now()
		body, err := p.getInteractive(context.Background(), "/api/click")
		if err != nil || string(body) != "live" || calls != 1 {
			t.Fatalf("getInteractive ok: body=%q err=%v calls=%d", string(body), err, calls)
		}
		if p.interactiveUntil.Before(before.Add(750 * time.Millisecond)) {
			t.Fatalf("interactiveUntil not advanced by ~800ms: %v", p.interactiveUntil.Sub(before))
		}
		if !p.until.Equal(bgUntil) {
			t.Fatalf("getInteractive modified background until: got %v want %v", p.until, bgUntil)
		}

		// Canceled context while waiting on interactiveUntil returns immediately without HTTP call.
		p.interactiveUntil = time.Now().Add(5 * time.Minute)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := p.getInteractive(ctx, "/api/click"); !errors.Is(err, context.Canceled) {
			t.Fatalf("getInteractive canceled wait: got %v, want context.Canceled", err)
		}
		if calls != 1 {
			t.Fatalf("canceled getInteractive should not call movHTTP (calls=%d)", calls)
		}
	})
}

func TestHMoventisIncludeVehiclesFalse(t *testing.T) {
	now := time.Now()
	routes := movTestRoutes(t)
	static := &movStatic{
		FetchedAt: now,
		Lines: map[int]movLine{
			53: {ID: 53, Code: "C-10", Name: "Mataró - Barcelona", Color: "#0066CC", TextColor: "#FFFFFF"},
			59: {ID: 59, Code: "C-30", Name: "Mataró - Vilassar", Color: "#009966", TextColor: "#FFFFFF"},
		},
		Routes: map[int][]movRoute{
			53: routes,
			59: {{
				LineID:   59,
				Trayecto: 1,
				Desc:     "Mataró - Vilassar",
				Dest:     "VILASSAR",
				Stops: []movStop{
					{ID: 8001, Name: "Stop A", Km: 0.0, Lat: 41.54, Lon: 2.44},
					{ID: 8002, Name: "Stop B", Km: 2.0, Lat: 41.52, Lon: 2.41},
				},
			}},
		},
	}

	// Pick two stops on C-10 route 0 so movEstimate produces 2 buses on C-10,
	// plus 1 bus on C-30 -> 3 Moventis buses total.
	r0 := routes[0]
	preds := map[[3]int]movPrediction{
		{53, r0.Trayecto, r0.Stops[1].ID}: {At: now, EtaSec: []float64{60}},
		{53, r0.Trayecto, r0.Stops[5].ID}: {At: now, EtaSec: []float64{20}},
		{59, 1, 8002}:                     {At: now, EtaSec: []float64{120}},
	}

	p := &movPoller{
		lineIDs: []int{53, 59},
		static:  static,
		preds:   preds,
		stats:   movStats{Requests: 12, LastOK: now, SampledStops: 10},
	}
	p.publish(now)
	prevMov := movLive.Swap(p)
	t.Cleanup(func() { movLive.Store(prevMov) })

	// Populate a regional fleet (Sagalés) to prove includeVehicles=false skips it
	// while the default /api/moventis endpoint still includes it.
	sp := &sagalesPoller{
		lineIDs: []int{680},
		buses: map[string][]sagalesBus{
			"680:0": {
				{VehicleID: "sag-1", LineCode: "N82", RouteID: 680, DirID: 0, Lat: 41.53, Lon: 2.44, ObservedMs: now.Add(-5 * time.Second).UnixMilli()},
				{VehicleID: "sag-2", LineCode: "N82", RouteID: 680, DirID: 0, Lat: 41.55, Lon: 2.45, ObservedMs: now.Add(-5 * time.Second).UnixMilli()},
			},
		},
	}
	prevSag := sagalesLive.Swap(sp)
	t.Cleanup(func() { sagalesLive.Store(prevSag) })

	prevAmb := ambVehLive.Swap(nil)
	t.Cleanup(func() { ambVehLive.Store(prevAmb) })

	s := newTestServer(t, nil)

	// 1. Default GET /api/moventis (no includeVehicles param): includes full Moventis + Sagalés vehicles
	// and does not add vehicleCount / vehicleCountsByLine.
	fullRes := runHandlerReq(t, s, http.MethodGet, "/api/moventis?hours=24", nil, s.hMoventis)
	if fullRes.status != http.StatusOK {
		t.Fatalf("full /api/moventis status = %d", fullRes.status)
	}
	var fullBody map[string]any
	if err := json.Unmarshal(fullRes.body, &fullBody); err != nil {
		t.Fatalf("unmarshal full response: %v", err)
	}
	fullVehicles, ok := fullBody["vehicles"].([]any)
	if !ok {
		t.Fatalf("full vehicles missing or not array: %#v", fullBody["vehicles"])
	}
	if len(fullVehicles) != 5 {
		t.Fatalf("full /api/moventis vehicles len = %d, want 5 (3 Moventis + 2 Sagalés)", len(fullVehicles))
	}
	if _, hasCount := fullBody["vehicleCount"]; hasCount {
		t.Errorf("default /api/moventis should not expose vehicleCount")
	}
	if _, hasByLine := fullBody["vehicleCountsByLine"]; hasByLine {
		t.Errorf("default /api/moventis should not expose vehicleCountsByLine")
	}

	// 2. Summary GET /api/moventis?hours=24&includeVehicles=false: skips regional fleets,
	// returns empty vehicles[], and populates vehicleCount + vehicleCountsByLine.
	sumRes := runHandlerReq(t, s, http.MethodGet, "/api/moventis?hours=24&includeVehicles=false", nil, s.hMoventis)
	if sumRes.status != http.StatusOK {
		t.Fatalf("summary /api/moventis status = %d", sumRes.status)
	}
	var sumBody map[string]any
	if err := json.Unmarshal(sumRes.body, &sumBody); err != nil {
		t.Fatalf("unmarshal summary response: %v", err)
	}
	if sumBody["enabled"] != true {
		t.Fatalf("summary enabled = %#v, want true", sumBody["enabled"])
	}
	sumVehicles, ok := sumBody["vehicles"].([]any)
	if !ok || len(sumVehicles) != 0 {
		t.Fatalf("summary vehicles = %#v, want empty []", sumBody["vehicles"])
	}
	if got := sumBody["vehicleCount"]; got != float64(3) {
		t.Fatalf("summary vehicleCount = %#v, want 3 (Moventis only, excluding Sagalés)", got)
	}
	byLine, ok := sumBody["vehicleCountsByLine"].(map[string]any)
	if !ok {
		t.Fatalf("summary vehicleCountsByLine missing or not object: %#v", sumBody["vehicleCountsByLine"])
	}
	if byLine["C-10"] != float64(2) || byLine["C-30"] != float64(1) || len(byLine) != 2 {
		t.Fatalf("summary vehicleCountsByLine = %#v, want {C-10:2, C-30:1}", byLine)
	}
	if len(sumRes.body) >= len(fullRes.body) {
		t.Errorf("expected summary payload (%d bytes) to be smaller than full payload (%d bytes)",
			len(sumRes.body), len(fullRes.body))
	}
	t.Logf("/api/moventis payload bytes: full=%d, includeVehicles=false=%d",
		len(fullRes.body), len(sumRes.body))
}

func TestParseMovLinesAndMovHex(t *testing.T) {
	hexCases := map[string]string{
		"#fff":      "#fff",
		" #0A8ba0 ": "#0A8ba0",
		"#AbC":      "#AbC",
		"0A8BA0":    "",
		"#1234":     "",
		"#GGGGGG":   "",
		"":          "",
	}
	for in, want := range hexCases {
		if got := movHex(in); got != want {
			t.Errorf("movHex(%q) = %q, want %q", in, got, want)
		}
	}

	raw := []byte(`[
		{"ID_LINEA":"53","COD_LINEA":" C-10 ","DESC_LINEA":" MATARÓ - BARCELONA ","COLOR":"#9Af","TEXT_COLOR":"#FFFFFF"},
		{"ID_LINEA":"53","COD_LINEA":"DUP","DESC_LINEA":"DUPLICATE IGNORED","COLOR":"#000000","TEXT_COLOR":"#000"},
		{"ID_LINEA":"57","COD_LINEA":"C-20","DESC_LINEA":"MATARÓ - SANT VICENÇ","COLOR":"not-hex","TEXT_COLOR":123},
		{"ID_LINEA":"0","COD_LINEA":"ZERO","DESC_LINEA":"IGNORED","COLOR":"#111","TEXT_COLOR":"#222"},
		{"ID_LINEA":"-5","COD_LINEA":"NEG","DESC_LINEA":"IGNORED","COLOR":"#111","TEXT_COLOR":"#222"},
		{"ID_LINEA":"abc","COD_LINEA":"BAD","DESC_LINEA":"IGNORED","COLOR":"#111","TEXT_COLOR":"#222"}
	]`)
	lines, err := parseMovLines(raw)
	if err != nil {
		t.Fatalf("parseMovLines valid: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("parseMovLines len=%d, want 2", len(lines))
	}
	l53 := lines[53]
	if l53.Code != "C-10" || l53.Name != "MATARÓ - BARCELONA" || l53.Color != "#9Af" || l53.TextColor != "#FFFFFF" {
		t.Fatalf("unexpected line 53: %+v", l53)
	}
	l57 := lines[57]
	if l57.Code != "C-20" || l57.Color != "" || l57.TextColor != "" {
		t.Fatalf("unexpected line 57: %+v", l57)
	}

	// Invalid JSON returns unmarshal error.
	if _, err := parseMovLines([]byte(`not-json`)); err == nil {
		t.Fatalf("expected error on invalid JSON")
	}

	// Empty or all-invalid rows return errMovThrottled.
	for _, body := range []string{`[]`, `[{"ID_LINEA":"0","COD_LINEA":"X"}]`, `[{"ID_LINEA":"A","COD_LINEA":"A"}]`} {
		if _, err := parseMovLines([]byte(body)); !errors.Is(err, errMovThrottled) {
			t.Fatalf("parseMovLines(%s): got %v, want errMovThrottled", body, err)
		}
	}
}

func TestMovPollerLoadAndSaveCache(t *testing.T) {
	dir := t.TempDir()
	p := &movPoller{dir: dir}

	// Missing cache file returns nil.
	if got := p.loadCache(); got != nil {
		t.Fatalf("missing cache should return nil, got %+v", got)
	}

	// Corrupted JSON returns nil.
	if err := os.WriteFile(p.cachePath(), []byte(`{corrupt`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p.loadCache(); got != nil {
		t.Fatalf("corrupted cache should return nil, got %+v", got)
	}

	// Empty routes map returns nil.
	if err := os.WriteFile(p.cachePath(), []byte(`{"FetchedAt":"2026-10-07T10:00:00Z","Routes":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p.loadCache(); got != nil {
		t.Fatalf("empty routes cache should return nil, got %+v", got)
	}

	// Save and reload with >= 2 geometry points: atomic .tmp rename, stop name cleaning, Dest recomputed, FetchedAt kept.
	fetchedAt := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	withGeom := &movStatic{
		FetchedAt: fetchedAt,
		Lines:     map[int]movLine{53: {ID: 53, Code: "C-10", Name: "MATARÓ - BCN", Color: "#9AFF1F"}},
		Routes: map[int][]movRoute{
			53: {{
				LineID:   53,
				Trayecto: 1,
				Desc:     "(C10) BCN - MATARÓ (PER LA NII)",
				Dest:     "OLD DEST",
				Stops:    []movStop{{ID: 7340, Name: "Pl.De  França (Estació D¿Ocata)", Lat: 41.5398, Lon: 2.4416}},
				Geometry: [][2]float64{{41.5398, 2.4416}, {41.5409, 2.4431}},
			}},
		},
	}
	p.saveCache(withGeom)
	if _, err := os.Stat(p.cachePath() + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file to be renamed away")
	}
	loaded := p.loadCache()
	if loaded == nil {
		t.Fatalf("loadCache returned nil for valid cache")
	}
	if !loaded.FetchedAt.Equal(fetchedAt) {
		t.Fatalf("FetchedAt=%v, want %v", loaded.FetchedAt, fetchedAt)
	}
	rt := loaded.Routes[53][0]
	if rt.Dest != "MATARÓ" {
		t.Fatalf("Dest=%q, want MATARÓ", rt.Dest)
	}
	if rt.Stops[0].Name != "Pl. de França (Estació d'Ocata)" {
		t.Fatalf("stop name not cleaned: %q", rt.Stops[0].Name)
	}

	// Geometry with < 2 points resets FetchedAt to zero while still returning cached routes.
	noGeom := &movStatic{
		FetchedAt: fetchedAt,
		Lines:     withGeom.Lines,
		Routes: map[int][]movRoute{
			53: {{
				LineID:   53,
				Trayecto: 1,
				Desc:     "(C10) BCN - MATARÓ",
				Stops:    []movStop{{ID: 7340, Name: "Mataró", Lat: 41.5398, Lon: 2.4416}},
				Geometry: [][2]float64{{41.5398, 2.4416}}, // < 2 points
			}},
		},
	}
	p.saveCache(noGeom)
	loadedNoGeom := p.loadCache()
	if loadedNoGeom == nil || len(loadedNoGeom.Routes[53]) != 1 {
		t.Fatalf("expected routes to still be returned when geometry < 2 points")
	}
	if !loadedNoGeom.FetchedAt.IsZero() {
		t.Fatalf("expected FetchedAt to be reset to zero when no route has geometry >= 2 points, got %v", loadedNoGeom.FetchedAt)
	}

	// Partial missing geometry (e.g. a route whose KML is empty) preserves FetchedAt
	// so restarts do not re-fetch all lines for 20+ min and starve stop predictions.
	partialGeom := &movStatic{
		FetchedAt: fetchedAt,
		Lines: map[int]movLine{
			53: {ID: 53, Code: "C-10", Name: "Mataró - Barcelona"},
			67: {ID: 67, Code: "C-21", Name: "Urbà"},
		},
		Routes: map[int][]movRoute{
			53: withGeom.Routes[53],
			67: {{
				LineID:   67,
				Trayecto: 13,
				Desc:     "(C21) URBÀ",
				Stops:    []movStop{{ID: 9001, Name: "Stop", Lat: 41.54, Lon: 2.44}},
			}},
		},
	}
	p.saveCache(partialGeom)
	loadedPartial := p.loadCache()
	if loadedPartial == nil || len(loadedPartial.Routes[53]) != 1 || len(loadedPartial.Routes[67]) != 1 {
		t.Fatalf("expected all routes to be returned for partial geometry cache")
	}
	if !loadedPartial.FetchedAt.Equal(fetchedAt) {
		t.Fatalf("partial geometry cache FetchedAt=%v, want %v", loadedPartial.FetchedAt, fetchedAt)
	}
}

func newZeroSleepMovPoller(t *testing.T, lineIDs []int, handler func(req *http.Request) (*http.Response, error)) *movPoller {
	t.Helper()
	var p *movPoller
	p = &movPoller{
		dir:     t.TempDir(),
		lineIDs: lineIDs,
		minGap:  movMinGap,
		guard: &upstreamBackoff{
			entries: map[string]*upstreamBackoffEntry{},
			nowFn:   func() time.Time { return time.Now().Add(-time.Hour) },
		},
		client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			p.mu.Lock()
			p.until = time.Time{}
			p.mu.Unlock()
			return handler(req)
		})},
	}
	return p
}

func TestMovPollerRefreshStaticFetchRoutesAndRetryMissing(t *testing.T) {
	const sampleLinesJSON = `[
		{"ID_LINEA":"53","COD_LINEA":"C-10","DESC_LINEA":"MATARÓ - BARCELONA","COLOR":"#9AFF1F","TEXT_COLOR":"#000"},
		{"ID_LINEA":"57","COD_LINEA":"C-20","DESC_LINEA":"MATARÓ - SANT VICENÇ","COLOR":"#0077CC","TEXT_COLOR":"#FFF"}
	]`
	const sampleTrayectos53 = `[{
		"ID_TRAYECTO": 1,
		"DESC_TRAYECTO": "(C10) BCN - MATARÓ",
		"TrayectosDet": [
			{"ID_TRAYECTO":1,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":7340,"DESC_PARADA":"Barcelona","MUNICIPIO":"BARCELONA","LATITUD":41.400,"LONGITUD":2.180}},
			{"ID_TRAYECTO":1,"SECUENCIA":20,"NKM_ORIGEN":30,"Parada":{"ID_PARADA":7350,"DESC_PARADA":"Mataró","MUNICIPIO":"MATARÓ","LATITUD":41.5398,"LONGITUD":2.4416}}
		]
	}]`
	const sampleTrayectos57 = `[{
		"ID_TRAYECTO": 2,
		"DESC_TRAYECTO": "(C20) MATARÓ - LLAVANERES",
		"TrayectosDet": [
			{"ID_TRAYECTO":2,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":7350,"DESC_PARADA":"Mataró","MUNICIPIO":"MATARÓ","LATITUD":41.5398,"LONGITUD":2.4416}},
			{"ID_TRAYECTO":2,"SECUENCIA":20,"NKM_ORIGEN":11,"Parada":{"ID_PARADA":7380,"DESC_PARADA":"Llavaneres","MUNICIPIO":"LLAVANERES","LATITUD":41.573,"LONGITUD":2.482}}
		]
	}]`
	const sampleKML = `<kml><coordinates>2.180,41.400,0 2.4416,41.5398,0</coordinates></kml>`

	t.Run("fetchRoutes_3day_fallback_KML_and_cancel", func(t *testing.T) {
		dayCalls := 0
		kmlCalls := 0
		p := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(req.URL.Path, "/GetTrayectos/53/"):
				dayCalls++
				if dayCalls == 1 {
					return movResp(http.StatusOK, `[{"numLinea":"53"}]`, nil), nil
				}
				return movResp(http.StatusOK, sampleTrayectos53, nil), nil
			case strings.Contains(req.URL.Path, "/GetKMLs/53/1"):
				kmlCalls++
				return movResp(http.StatusOK, sampleKML, nil), nil
			default:
				return movResp(http.StatusNotFound, "", nil), nil
			}
		})

		routes, err := p.fetchRoutes(context.Background(), 53)
		if err != nil || len(routes) != 1 || dayCalls != 2 || kmlCalls != 1 {
			t.Fatalf("fetchRoutes 3-day fallback: routes=%d err=%v dayCalls=%d kmlCalls=%d", len(routes), err, dayCalls, kmlCalls)
		}
		if len(routes[0].Geometry) != 2 {
			t.Fatalf("expected 2 KML geometry points, got %v", routes[0].Geometry)
		}

		// Context canceled during GetKMLs returns ctx.Err().
		ctx, cancel := context.WithCancel(context.Background())
		pCancel := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/GetTrayectos/53/") {
				return movResp(http.StatusOK, sampleTrayectos53, nil), nil
			}
			cancel()
			return nil, ctx.Err()
		})
		if _, err := pCancel.fetchRoutes(ctx, 53); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled during GetKMLs, got %v", err)
		}

		// All 3 days empty returns errMovNoRoutes.
		emptyDays := 0
		pEmpty := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			emptyDays++
			return movResp(http.StatusOK, `[{"numLinea":"53"}]`, nil), nil
		})
		if _, err := pEmpty.fetchRoutes(context.Background(), 53); !errors.Is(err, errMovNoRoutes) || emptyDays != 3 {
			t.Fatalf("all 3 days empty: err=%v days=%d", err, emptyDays)
		}
	})

	t.Run("refreshStatic_cold_fresh_stale_and_errors", func(t *testing.T) {
		// 1) Cold load succeeds for 53 and fails for 57 (falls back to stale prev for 57).
		p := newZeroSleepMovPoller(t, []int{53, 57}, func(req *http.Request) (*http.Response, error) {
			switch {
			case req.URL.Path == "/es/moventis/ca/lines":
				return movResp(http.StatusOK, sampleLinesJSON, nil), nil
			case strings.Contains(req.URL.Path, "/GetTrayectos/53/"):
				return movResp(http.StatusOK, sampleTrayectos53, nil), nil
			case strings.Contains(req.URL.Path, "/GetKMLs/53/1"):
				return movResp(http.StatusOK, sampleKML, nil), nil
			case strings.Contains(req.URL.Path, "/GetTrayectos/57/"):
				return movResp(http.StatusOK, `[{"numLinea":"57"}]`, nil), nil
			default:
				return movResp(http.StatusNotFound, "", nil), nil
			}
		})
		stalePrev := &movStatic{
			FetchedAt: time.Now().Add(-25 * time.Hour),
			Routes: map[int][]movRoute{
				57: {{LineID: 57, Trayecto: 9, Desc: "STALE C20"}},
			},
		}
		res, err := p.refreshStatic(context.Background(), stalePrev)
		if err != nil {
			t.Fatalf("refreshStatic with stale fallback: %v", err)
		}
		if len(res.Routes[53]) != 1 || len(res.Routes[53][0].Geometry) != 2 {
			t.Fatalf("expected fresh route+KML for line 53, got %+v", res.Routes[53])
		}
		if len(res.Routes[57]) != 1 || res.Routes[57][0].Trayecto != 9 {
			t.Fatalf("expected stale fallback for line 57, got %+v", res.Routes[57])
		}

		// 2) Fresh prev reuses cached routes without calling GetTrayectos.
		trayectosCalls := 0
		pFresh := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/es/moventis/ca/lines" {
				return movResp(http.StatusOK, sampleLinesJSON, nil), nil
			}
			trayectosCalls++
			return movResp(http.StatusInternalServerError, "", nil), nil
		})
		freshPrev := &movStatic{
			FetchedAt: time.Now(),
			Routes:    map[int][]movRoute{53: res.Routes[53]},
		}
		if out, err := pFresh.refreshStatic(context.Background(), freshPrev); err != nil || len(out.Routes[53]) != 1 || trayectosCalls != 0 {
			t.Fatalf("fresh prev reuse: err=%v calls=%d", err, trayectosCalls)
		}

		// 3) Throttled lines list returns errMovThrottled.
		pThrot := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, `[]`, nil), nil
		})
		if _, err := pThrot.refreshStatic(context.Background(), nil); !errors.Is(err, errMovThrottled) {
			t.Fatalf("throttled lines: got %v, want errMovThrottled", err)
		}

		// 4) All lines failing with no prev returns errMovNoRoutes.
		pNoRoutes := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/es/moventis/ca/lines" {
				return movResp(http.StatusOK, sampleLinesJSON, nil), nil
			}
			return movResp(http.StatusOK, `[{"numLinea":"53"}]`, nil), nil
		})
		if _, err := pNoRoutes.refreshStatic(context.Background(), nil); !errors.Is(err, errMovNoRoutes) {
			t.Fatalf("no routes: got %v, want errMovNoRoutes", err)
		}

		// 5) Context canceled during route fetch returns ctx.Err().
		ctx, cancel := context.WithCancel(context.Background())
		pCancel := newZeroSleepMovPoller(t, []int{53}, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/es/moventis/ca/lines" {
				return movResp(http.StatusOK, sampleLinesJSON, nil), nil
			}
			cancel()
			return nil, ctx.Err()
		})
		if _, err := pCancel.refreshStatic(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled refreshStatic: got %v, want context.Canceled", err)
		}
	})

	t.Run("retryMissing_throttling_and_copy_on_write", func(t *testing.T) {
		calls := 0
		p := newZeroSleepMovPoller(t, []int{53, 57}, func(req *http.Request) (*http.Response, error) {
			calls++
			switch {
			case strings.Contains(req.URL.Path, "/GetTrayectos/57/"):
				return movResp(http.StatusOK, sampleTrayectos57, nil), nil
			case strings.Contains(req.URL.Path, "/GetKMLs/57/2"):
				return movResp(http.StatusOK, sampleKML, nil), nil
			default:
				return movResp(http.StatusNotFound, "", nil), nil
			}
		})

		orig := &movStatic{
			FetchedAt: time.Now(),
			Lines:     map[int]movLine{53: {ID: 53, Code: "C-10"}, 57: {ID: 57, Code: "C-20"}},
			Routes:    map[int][]movRoute{53: {{LineID: 53, Trayecto: 1, Desc: "C-10"}}},
		}

		// Within movRetryMissing cooldown: returns orig immediately with 0 HTTP calls.
		p.lastRetry = time.Now()
		if got := p.retryMissing(context.Background(), orig); got != orig || calls != 0 {
			t.Fatalf("throttled retryMissing: same=%v calls=%d", got == orig, calls)
		}

		// Once cooldown has passed: fetches missing line 57, returns new copy, preserves orig, and saves cache.
		p.lastRetry = time.Now().Add(-movRetryMissing - time.Minute)
		updated := p.retryMissing(context.Background(), orig)
		if updated == orig {
			t.Fatalf("expected new *movStatic copy after adding missing line 57")
		}
		if len(orig.Routes) != 1 {
			t.Fatalf("orig.Routes mutated in place: len=%d", len(orig.Routes))
		}
		if len(updated.Routes[57]) != 1 || len(updated.Routes[57][0].Geometry) != 2 {
			t.Fatalf("missing line 57 not populated with KML: %+v", updated.Routes[57])
		}
		if _, err := os.Stat(p.cachePath()); err != nil {
			t.Fatalf("expected retryMissing to persist cache at %s: %v", p.cachePath(), err)
		}

		// When missing line still fails, returns original static unchanged.
		pFail := newZeroSleepMovPoller(t, []int{53, 57}, func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusOK, `[{"numLinea":"57"}]`, nil), nil
		})
		if got := pFail.retryMissing(context.Background(), orig); got != orig {
			t.Fatalf("failed retryMissing should return orig unchanged")
		}
	})
}

func TestStartMoventisPollerEnvGating(t *testing.T) {
	prevLive := movLive.Load()
	prevAlerts := movAlertsLive.Load()
	prevHTTP := movHTTP
	prevJitter := movGapJitterMaxMs
	prevBMin, prevBMax := movBackoffMin, movBackoffMax
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movAlertsLive.Store(prevAlerts)
		movHTTP = prevHTTP
		movGapJitterMaxMs = prevJitter
		movBackoffMin = prevBMin
		movBackoffMax = prevBMax
		rtCatalog.Delete(movAgencyID)
	})

	movLive.Store(nil)
	movAlertsLive.Store(nil)
	movGapJitterMaxMs = 0
	movBackoffMin = 2 * time.Millisecond
	movBackoffMax = 6 * time.Millisecond
	movHTTP = &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(req.URL.Path, "/lines"):
			return movResp(http.StatusOK, `[{"ID_LINEA":"53","COD_LINEA":"C-10","DESC_LINEA":"BCN - MATARÓ","COLOR":"#FF0000","TEXT_COLOR":"#FFFFFF"}]`, nil), nil
		case strings.Contains(req.URL.Path, "/GetTrayectos/"):
			return movResp(http.StatusOK, `[]`, nil), nil
		case strings.Contains(req.URL.Path, "/GetTiemposParada/"):
			return movResp(http.StatusOK, `[]`, nil), nil
		default:
			return movResp(http.StatusOK, `[]`, nil), nil
		}
	})}

	t.Run("disabled_when_unset", func(t *testing.T) {
		t.Setenv("ARRIBO_MOVENTIS", "")
		stop := startMoventisPoller()
		if movLive.Load() != nil {
			stop()
			t.Fatalf("expected movLive == nil when ARRIBO_MOVENTIS is unset")
		}
		stop()
	})

	t.Run("default_seven_lines", func(t *testing.T) {
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("ARRIBO_MOVENTIS", "1")
		t.Setenv("ARRIBO_MOVENTIS_LINES", "")
		t.Setenv("ARRIBO_MOVENTIS_MARESME", "")
		stop := startMoventisPoller()
		p := movLive.Load()
		if p == nil {
			t.Fatalf("expected movLive to be populated when ARRIBO_MOVENTIS=1")
		}
		if len(p.lineIDs) != len(movDefaultLines) || len(p.primary) != len(movDefaultLines) {
			stop()
			t.Fatalf("expected %d default/primary lines, got lineIDs=%d primary=%d", len(movDefaultLines), len(p.lineIDs), len(p.primary))
		}
		stop()
		if movLive.Load() != nil {
			t.Fatalf("expected stop() to clear movLive")
		}
	})

	t.Run("maresme_extra_lines", func(t *testing.T) {
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("ARRIBO_MOVENTIS", "1")
		t.Setenv("ARRIBO_MOVENTIS_LINES", "")
		t.Setenv("ARRIBO_MOVENTIS_MARESME", "1")
		stop := startMoventisPoller()
		p := movLive.Load()
		if p == nil {
			t.Fatalf("expected movLive to be populated")
		}
		want := len(movDefaultLines) + len(movMaresmeExtraLines)
		if len(p.lineIDs) != want || len(p.primary) != len(movDefaultLines) {
			stop()
			t.Fatalf("expected %d total lines (%d primary), got %d (%d primary)", want, len(movDefaultLines), len(p.lineIDs), len(p.primary))
		}
		stop()
	})

	t.Run("custom_lines_override", func(t *testing.T) {
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("ARRIBO_MOVENTIS", "1")
		t.Setenv("ARRIBO_MOVENTIS_LINES", "53, 57, bad, -1, 47")
		t.Setenv("ARRIBO_MOVENTIS_MARESME", "1")
		stop := startMoventisPoller()
		p := movLive.Load()
		if p == nil {
			t.Fatalf("expected movLive to be populated")
		}
		if len(p.lineIDs) != 3 || p.lineIDs[0] != 53 || p.lineIDs[1] != 57 || p.lineIDs[2] != 47 || p.primary != nil {
			stop()
			t.Fatalf("unexpected custom lines: lineIDs=%v primary=%v", p.lineIDs, p.primary)
		}
		stop()
	})
}

func TestMovPollerRunOffline(t *testing.T) {
	prevJitter := movGapJitterMaxMs
	prevBMin, prevBMax := movBackoffMin, movBackoffMax
	gcOnce.Do(func() {})
	prevGC := gcLoaded
	t.Cleanup(func() {
		movGapJitterMaxMs = prevJitter
		movBackoffMin = prevBMin
		movBackoffMax = prevBMax
		gcLoaded = prevGC
		rtCatalog.Delete(movAgencyID)
	})
	movGapJitterMaxMs = 0
	movBackoffMin = 2 * time.Millisecond
	movBackoffMax = 6 * time.Millisecond
	gcLoaded = nil

	const trayectos53 = `[{
		"numLinea": "53",
		"trayectos": [{
			"ID_TRAYECTO": "1",
			"DESC_TRAYECTO": "BCN - MATARÓ",
			"DESC_CORTA": "MATARÓ",
			"PRINCIPAL": "S",
			"SENTIDO": "I",
			"PARADAS": [
				{"ID_PARADA": "7100", "NOMBRE": "Pl. Tetuan", "POBLACION": "Barcelona", "LATITUD": "41.3948", "LONGITUD": "2.1757", "KM": "0.0"},
				{"ID_PARADA": "7101", "NOMBRE": "Estació Mataró", "POBLACION": "Mataró", "LATITUD": "41.5345", "LONGITUD": "2.4446", "KM": "3.0"}
			]
		}]
	}]`

	t.Run("cache_hydration_refresh_throttle_429_and_recovery", func(t *testing.T) {
		var linesCalls, stopCalls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/lines"):
				n := linesCalls.Add(1)
				switch n {
				case 1:
					// Placeholder answer -> errMovThrottled in refreshStatic
					_, _ = w.Write([]byte(`[{"ID_LINEA":"A","COD_LINEA":"A","DESC_LINEA":"A"}]`))
				case 2:
					w.WriteHeader(http.StatusInternalServerError)
				default:
					_, _ = w.Write([]byte(`[{"ID_LINEA":"53","COD_LINEA":"C-10","DESC_LINEA":"BCN - MATARÓ","COLOR":"#FF0000","TEXT_COLOR":"#FFFFFF"}]`))
				}
			case strings.Contains(r.URL.Path, "/GetTrayectos/53/"):
				_, _ = w.Write([]byte(trayectos53))
			case strings.Contains(r.URL.Path, "/GetKMLs/"):
				_, _ = w.Write([]byte(`<?xml version="1.0"?><kml><Document><Placemark><LineString><coordinates>2.1757,41.3948,0 2.4446,41.5345,0</coordinates></LineString></Placemark></Document></kml>`))
			case strings.Contains(r.URL.Path, "/GetTiemposParada/"):
				n := stopCalls.Add(1)
				switch n {
				case 1:
					w.Header().Set("Retry-After", "1")
					w.WriteHeader(http.StatusTooManyRequests)
				case 2:
					_, _ = w.Write([]byte(movTestPlaceholder))
				case 3:
					_, _ = w.Write([]byte(`not-valid-json`))
				default:
					_, _ = w.Write([]byte(movTestTwoBuses))
					if n >= 5 {
						cancel()
					}
				}
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		dir := t.TempDir()
		p := &movPoller{
			lineIDs: []int{53},
			dir:     dir,
			baseURL: srv.URL,
			client:  srv.Client(),
			guard:   newUpstreamBackoff(),
			delays:  newMovDelayTracker(dir),
			sched:   newMovSchedStore(dir),
			preds:   map[[3]int]movPrediction{},
			minGap:  time.Millisecond,
		}
		// Pre-populate stale cache so init hydrates it immediately, then cycle refreshes it.
		p.saveCache(&movStatic{
			FetchedAt: time.Now().Add(-2 * movStaticMaxAge),
			Lines:     map[int]movLine{53: {ID: 53, Code: "C-10", Name: "Old"}},
			Routes: map[int][]movRoute{
				53: {{LineID: 53, Trayecto: 1, Dest: "Mataró", Stops: []movStop{
					{ID: 7100, Name: "Pl. Tetuan", Lat: 41.3948, Lon: 2.1757, Km: 0},
					{ID: 7101, Name: "Estació Mataró", Lat: 41.5345, Lon: 2.4446, Km: 3},
				}}},
			},
		})

		done := make(chan struct{})
		go func() {
			defer close(done)
			p.run(ctx)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("movPoller.run did not finish in time")
		}

		p.mu.Lock()
		st := p.stats
		predCount := len(p.preds)
		p.mu.Unlock()
		if st.Throttled < 2 || st.Errors < 2 || st.LastOK.IsZero() {
			t.Fatalf("expected throttled>=2, errors>=2, and LastOK set; got %+v", st)
		}
		if predCount == 0 {
			t.Fatalf("expected recorded live predictions after recovery, got 0")
		}
	})

	t.Run("maresme_odd_even_skip_and_should_ask_hysteresis", func(t *testing.T) {
		var mu sync.Mutex
		hitsByStop := map[string]int{}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/GetTiemposParada/ca/") {
				parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/json/GetTiemposParada/ca/"), "/")
				stopID := parts[0]
				mu.Lock()
				hitsByStop[stopID]++
				total7100 := hitsByStop["7100"]
				mu.Unlock()
				if stopID == "7100" {
					_, _ = w.Write([]byte(movTestTwoBuses))
				} else {
					_, _ = w.Write([]byte(`[]`))
				}
				if total7100 >= 3 {
					cancel()
				}
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}))
		defer srv.Close()

		dir := t.TempDir()
		p := &movPoller{
			lineIDs: []int{53, 55},
			primary: map[int]bool{53: true},
			dir:     dir,
			baseURL: srv.URL,
			client:  srv.Client(),
			guard:   newUpstreamBackoff(),
			preds:   map[[3]int]movPrediction{},
			minGap:  time.Millisecond,
		}
		p.saveCache(&movStatic{
			FetchedAt: time.Now(),
			Lines: map[int]movLine{
				53: {ID: 53, Code: "C-10"},
				55: {ID: 55, Code: "C-12"},
			},
			Routes: map[int][]movRoute{
				53: {{LineID: 53, Trayecto: 1, Dest: "Mataró", Stops: []movStop{
					{ID: 7100, Name: "Primary Stop", Lat: 41.54, Lon: 2.44, Km: 0},
				}}},
				55: {{LineID: 55, Trayecto: 2, Dest: "Argentona", Stops: []movStop{
					{ID: 7200, Name: "Secondary Stop", Lat: 41.55, Lon: 2.41, Km: 0},
				}}},
			},
		})

		done := make(chan struct{})
		go func() {
			defer close(done)
			p.run(ctx)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("movPoller.run odd/even test timed out")
		}

		mu.Lock()
		pHits, sHits := hitsByStop["7100"], hitsByStop["7200"]
		mu.Unlock()
		if pHits < 3 || sHits >= pHits {
			t.Fatalf("expected primary stop 7100 polled more than secondary stop 7200 (odd-cycle skip): primary=%d secondary=%d", pHits, sHits)
		}
	})

	t.Run("empty_samples_and_panic_recovery", func(t *testing.T) {
		// 1. Empty samples -> sleeps movBackoffMax and exits cleanly on cancel.
		dirEmpty := t.TempDir()
		pEmpty := &movPoller{
			lineIDs: []int{53},
			dir:     dirEmpty,
			baseURL: "http://127.0.0.1:1",
			client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				return movResp(http.StatusOK, `[]`, nil), nil
			})},
			guard:  newUpstreamBackoff(),
			preds:  map[[3]int]movPrediction{},
			minGap: time.Millisecond,
		}
		pEmpty.saveCache(&movStatic{
			FetchedAt: time.Now(),
			Lines:     map[int]movLine{53: {ID: 53, Code: "C-10"}},
			Routes:    map[int][]movRoute{},
		})
		ctxEmpty, cancelEmpty := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancelEmpty()
		pEmpty.run(ctxEmpty)

		// 2. Panic inside GetTiemposParada transport is caught by recoverRun("Moventis:stop") and poller continues.
		var calls atomic.Int32
		ctxPanic, cancelPanic := context.WithCancel(context.Background())
		defer cancelPanic()
		dirPanic := t.TempDir()
		pPanic := &movPoller{
			lineIDs: []int{53},
			dir:     dirPanic,
			baseURL: "http://127.0.0.1:1",
			client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				n := calls.Add(1)
				if n == 1 {
					panic("simulated transport panic")
				}
				cancelPanic()
				return movResp(http.StatusOK, movTestTwoBuses, nil), nil
			})},
			guard:  newUpstreamBackoff(),
			preds:  map[[3]int]movPrediction{},
			minGap: time.Millisecond,
		}
		pPanic.saveCache(&movStatic{
			FetchedAt: time.Now(),
			Lines:     map[int]movLine{53: {ID: 53, Code: "C-10"}},
			Routes: map[int][]movRoute{
				53: {{LineID: 53, Trayecto: 1, Dest: "Mataró", Stops: []movStop{
					{ID: 7100, Name: "Pl. Tetuan", Lat: 41.3948, Lon: 2.1757, Km: 0},
				}}},
			},
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			pPanic.run(ctxPanic)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cancelPanic()
			t.Fatal("movPoller.run panic recovery test timed out")
		}
		if calls.Load() < 2 {
			t.Fatalf("expected poller to recover from panic and issue subsequent poll, got %d calls", calls.Load())
		}
	})
}

func TestParseMovHora(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		wantHH int
		wantMM int
		wantOK bool
	}{
		{name: "midnight", in: "00:00", wantHH: 0, wantMM: 0, wantOK: true},
		{name: "single digit hour", in: "9:05", wantHH: 9, wantMM: 5, wantOK: true},
		{name: "padded hour", in: "09:05", wantHH: 9, wantMM: 5, wantOK: true},
		{name: "last minute of day", in: "23:59", wantHH: 23, wantMM: 59, wantOK: true},
		{name: "surrounding whitespace", in: " \t 14:30 \n ", wantHH: 14, wantMM: 30, wantOK: true},
		{name: "hour 24 out of range", in: "24:00", wantOK: false},
		{name: "hour 25 out of range", in: "25:15", wantOK: false},
		{name: "minute 60 out of range", in: "12:60", wantOK: false},
		{name: "minute 99 out of range", in: "08:99", wantOK: false},
		{name: "single digit minute", in: "12:5", wantOK: false},
		{name: "negative hour", in: "-1:00", wantOK: false},
		{name: "seconds included", in: "12:30:00", wantOK: false},
		{name: "empty string", in: "", wantOK: false},
		{name: "non numeric", in: "ab:cd", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hh, mm, ok := parseMovHora(tc.in)
			if ok != tc.wantOK || hh != tc.wantHH || mm != tc.wantMM {
				t.Errorf("parseMovHora(%q) = (%d, %d, %v), want (%d, %d, %v)",
					tc.in, hh, mm, ok, tc.wantHH, tc.wantMM, tc.wantOK)
			}
		})
	}
}

func TestMovPollerGetContextSafeSlotRollback(t *testing.T) {
	prevJitter := movGapJitterMaxMs
	movGapJitterMaxMs = 0
	t.Cleanup(func() { movGapJitterMaxMs = prevJitter })

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	newPoller := func(until time.Time) *movPoller {
		return &movPoller{
			baseURL: srv.URL,
			client:  srv.Client(),
			guard:   newUpstreamBackoff(),
			minGap:  50 * time.Millisecond,
			until:   until,
			preds:   map[[3]int]movPrediction{},
		}
	}

	t.Run("already_canceled_ctx_does_not_advance_until", func(t *testing.T) {
		prevSlot := time.Now().Add(80 * time.Millisecond)
		p := newPoller(prevSlot)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := p.get(ctx, "/test"); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		p.mu.Lock()
		got := p.until
		p.mu.Unlock()
		if !got.Equal(prevSlot) {
			t.Fatalf("p.until advanced on canceled ctx: got %v, want %v", got, prevSlot)
		}
	})

	t.Run("deadline_before_slot_does_not_advance_until", func(t *testing.T) {
		prevSlot := time.Now().Add(250 * time.Millisecond)
		p := newPoller(prevSlot)
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		if _, err := p.get(ctx, "/test"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		p.mu.Lock()
		got := p.until
		p.mu.Unlock()
		if !got.Equal(prevSlot) {
			t.Fatalf("p.until advanced when deadline preceded slot: got %v, want %v", got, prevSlot)
		}
	})

	t.Run("canceled_during_wait_rolls_back_until", func(t *testing.T) {
		prevSlot := time.Now().Add(200 * time.Millisecond)
		p := newPoller(prevSlot)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(25 * time.Millisecond)
			cancel()
		}()
		if _, err := p.get(ctx, "/test"); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		p.mu.Lock()
		got := p.until
		p.mu.Unlock()
		if !got.Equal(prevSlot) {
			t.Fatalf("p.until did not roll back: got %v, want %v", got, prevSlot)
		}
	})

	t.Run("canceled_during_wait_preserves_later_caller_slot", func(t *testing.T) {
		prevSlot := time.Now().Add(200 * time.Millisecond)
		p := newPoller(prevSlot)
		ctx, cancel := context.WithCancel(context.Background())
		laterSlot := prevSlot.Add(100 * time.Millisecond)
		go func() {
			time.Sleep(20 * time.Millisecond)
			p.mu.Lock()
			p.until = laterSlot
			p.mu.Unlock()
			cancel()
		}()
		if _, err := p.get(ctx, "/test"); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		p.mu.Lock()
		got := p.until
		p.mu.Unlock()
		if !got.Equal(laterSlot) {
			t.Fatalf("p.until clobbered later caller slot: got %v, want %v", got, laterSlot)
		}
	})

	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls across rejected/canceled waits, got %d", calls.Load())
	}
}
