package main

import (
	"testing"
	"time"
)

func TestMoventisSubeBajaAndServiceWindow(t *testing.T) {
	raw := `[
		{
			"ID_TRAYECTO": 1,
			"DESC_TRAYECTO": "(C10) MATARÓ - BCN (PER LA NII)",
			"DESC_REDUCIDA": "MAT-BCN (NII)",
			"PRINCIPAL": "S",
			"SENTIDO": "I",
			"INI_TRAYECTO": 495,
			"FIN_TRAYECTO": 1305,
			"TrayectosDet": [
				{"ID_TRAYECTO": 1, "SECUENCIA": 1, "NKM_ORIGEN": 0, "SUBE_BAJA": 2, "Parada": {"ID_PARADA": 7340, "COD_PARADA": 7340, "DESC_PARADA": "Hospital", "MUNICIPIO": "Mataró", "ZONA": "3E", "LATITUD": 41.55, "LONGITUD": 2.43}},
				{"ID_TRAYECTO": 1, "SECUENCIA": 2, "NKM_ORIGEN": 5.0, "SUBE_BAJA": 1, "Parada": {"ID_PARADA": 7187, "COD_PARADA": 7187, "DESC_PARADA": "Vilassar", "MUNICIPIO": "Vilassar", "LATITUD": 41.50, "LONGITUD": 2.39}},
				{"ID_TRAYECTO": 1, "SECUENCIA": 3, "NKM_ORIGEN": 25.0, "SUBE_BAJA": 3, "Parada": {"ID_PARADA": 19946, "COD_PARADA": 19946, "DESC_PARADA": "Metro la Pau", "MUNICIPIO": "Barcelona", "LATITUD": 41.42, "LONGITUD": 2.20}}
			]
		}
	]`
	routes, err := parseMovRoutes(53, []byte(raw))
	if err != nil || len(routes) != 1 {
		t.Fatalf("parseMovRoutes: err=%v len=%d", err, len(routes))
	}
	rt := routes[0]
	if !rt.Principal || rt.Sentido != "I" || movMinToHHMM(rt.FirstMin) != "08:15" || movMinToHHMM(rt.LastMin) != "21:45" {
		t.Fatalf("unexpected route meta: %+v", rt)
	}
	if rt.Stops[0].SubeBaja != movSubeBajaBoardOnly || rt.Stops[1].SubeBaja != movSubeBajaBoth || rt.Stops[2].SubeBaja != movSubeBajaAlightOnly {
		t.Fatalf("unexpected SUBE_BAJA: %+v", rt.Stops)
	}
	if rt.Stops[0].Zone != "3E" || rt.Stops[0].StopCode != "7340" {
		t.Fatalf("unexpected stop zone/code: %+v", rt.Stops[0])
	}

	// Verify planner enforcement via movLegAllowed.
	p := &movPoller{}
	p.snap.Store(&movSnapshot{
		Lines: []int{53},
		Static: &movStatic{
			Lines:  map[int]movLine{53: {ID: 53, Code: "C-10"}},
			Routes: map[int][]movRoute{53: routes},
		},
	})
	prev := movLive.Swap(p)
	defer movLive.Store(prev)

	// Board at Hospital (board-only=2), alight at Vilassar (both=1) -> allowed.
	if !movLegAllowed("C-10", 41.55, 2.43, 41.50, 2.39) {
		t.Fatal("expected board(2) -> alight(1) to be allowed")
	}
	// Board at Hospital (2), alight at Metro la Pau (3) -> allowed.
	if !movLegAllowed("C-10", 41.55, 2.43, 41.42, 2.20) {
		t.Fatal("expected board(2) -> alight(3) to be allowed")
	}
	// Alight at board-only stop -> forbidden (simulated with two board-only stops).
	rt2 := rt
	rt2.Stops = []movStop{
		{ID: 1, Lat: 41.55, Lon: 2.43, SubeBaja: movSubeBajaBoardOnly},
		{ID: 2, Lat: 41.54, Lon: 2.44, SubeBaja: movSubeBajaBoardOnly},
		{ID: 3, Lat: 41.42, Lon: 2.20, SubeBaja: movSubeBajaAlightOnly},
		{ID: 4, Lat: 41.41, Lon: 2.19, SubeBaja: movSubeBajaAlightOnly},
	}
	p.snap.Store(&movSnapshot{
		Lines:  []int{53},
		Static: &movStatic{Lines: map[int]movLine{53: {ID: 53, Code: "C-10"}}, Routes: map[int][]movRoute{53: {rt2}}},
	})
	if movLegAllowed("C-10", 41.55, 2.43, 41.54, 2.44) {
		t.Fatal("expected alighting at board-only stop to be forbidden")
	}
	if movLegAllowed("C-10", 41.42, 2.20, 41.41, 2.19) {
		t.Fatal("expected boarding at alight-only stop to be forbidden")
	}
}

func TestMoventisAdaptadaAndFeaturedAlerts(t *testing.T) {
	body := `[{"idLinea":53,"trayectos":{"Mataró":[{"minutos":"12 min 00.0 s","adaptada":"S","real":"S"},{"minutos":"05 min 00.0 s","adaptada":"N","real":"S"}]}}]`
	etas, err := parseMovStopTimes([]byte(body))
	if err != nil || len(etas) != 1 || len(etas[0].EtaSec) != 2 || len(etas[0].Accessible) != 2 {
		t.Fatalf("parseMovStopTimes: err=%v etas=%+v", err, etas)
	}
	// Sorted by ETA: 5 min (false) comes before 12 min (true).
	if etas[0].Accessible[0] == nil || *etas[0].Accessible[0] != false {
		t.Fatalf("expected first sorted bus accessible=false, got %v", etas[0].Accessible[0])
	}
	if etas[0].Accessible[1] == nil || *etas[0].Accessible[1] != true {
		t.Fatalf("expected second sorted bus accessible=true, got %v", etas[0].Accessible[1])
	}

	alertsRaw := `[
		{"nid":"1","destacada":"0","TITLE_INCIDENCIA":"Normal","RESUMEN_INCIDENCIA":"Normal","CODE_LINEA":"C-10","ENDATE":"2099-01-01 00:00:00"},
		{"nid":"2","destacada":"1","TITLE_INCIDENCIA":"Urgent","RESUMEN_INCIDENCIA":"Urgent","CODE_LINEA":"C-10","ENDATE":"2099-01-01 00:00:00"}
	]`
	parsed, err := parseMovAlerts([]byte(alertsRaw), time.Now())
	if err != nil || len(parsed) != 2 {
		t.Fatalf("parseMovAlerts: err=%v len=%d", err, len(parsed))
	}
	if parsed[0].Featured || !parsed[1].Featured {
		t.Fatalf("expected featured flag on nid 2: %+v", parsed)
	}
	prevAlerts := movAlertsLive.Swap(newAlertSnapshot(parsed, time.Now(), 0, movAlertsMaxAge))
	defer movAlertsLive.Store(prevAlerts)
	out := moventisAlertsFor(movAgencyID, "C-10", time.Now())
	if len(out) != 2 || out[0].(*Obj).Get("id") != "moventis:2" {
		t.Fatalf("expected featured alert sorted first, got %+v", out)
	}
}

func TestSagalesScheduleClicCatAndAlerts(t *testing.T) {
	raw := `{
		"linia":{"id":"346","shortName":"346","longName":"Test","color":"009485","textColor":"FFFFFF"},
		"ruta":{"shapes":"","stops":[{"id":1,"stopCode":"1","stopName":"A","stopLat":41.5,"stopLon":2.4,"stopsequence":1},{"id":2,"stopCode":"2","stopName":"B","stopLat":41.51,"stopLon":2.41,"stopsequence":2}]},
		"schedule":{"anada":true,"tornada":true,"clicCat":true,"routeDirectionAnada":"Mollet","incidencies":[{"id":"99","title":"Obres carrer Major"}]}
	}`
	meta, code, _, _, _, _, _, err := parseSagalesResponse(346, 0, "346", nil, []byte(raw), time.Now())
	if err != nil || meta == nil || code != "346" {
		t.Fatalf("parseSagalesResponse: err=%v meta=%+v", err, meta)
	}
	if !meta.ClicCat || meta.Headsign != "Mollet" || len(meta.Alerts) != 1 || meta.Alerts[0].Header != "Obres carrer Major" {
		t.Fatalf("unexpected sagales meta: %+v", meta)
	}
}

func TestRenfeVisorEnrichmentAndGeotrenExtras(t *testing.T) {
	now := time.Now()
	flota := `{"trenes":[{"tripId":"3041M23637R1","codTren":"23637","codLinea":"R1","nucleo":"50","retrasoMin":"6","porAvanc":"E","via":"2","nextVia":"4","codEstAct":"79600","codEstSig":"79601","latitud":41.53,"longitud":2.44,"accesible":true}]}`
	comm, err := parseRenfeFlota([]byte(flota))
	if err != nil || len(comm) != 1 {
		t.Fatalf("parseRenfeFlota: err=%v len=%d", err, len(comm))
	}
	snap := &renfeMapSnapshot{Commuter: comm, At: now, CommuterAt: now}
	if dm, ok := renfeMapDelayFor(snap, "3041M23637R1", "", now); !ok || dm != 6 {
		t.Fatalf("expected delay 6, got %v %v", dm, ok)
	}
	if st := renfeMapStatusFor(snap, "3041M23637R1", "", now); st != "STOPPED_AT" {
		t.Fatalf("expected STOPPED_AT, got %q", st)
	}
	rodInfo := operatorInfo{ID: "renfe_rodalies", Name: "Rodalies"}
	fb := renfeMapFallbackBuses(snap, rodInfo, "R1", "rodalies:R1", now)
	if len(fb) != 1 || fb[0].(*Obj).Get("unofficial") != true {
		t.Fatalf("expected 1 unofficial fallback train, got %+v", fb)
	}
	// Verify railLineTrains actually invokes the visor fallback for renfe_rodalies when GTFS-RT has no vehicles.
	lineBuses, _ := railLineTrains(rodInfo, "R1", "rodalies:R1", "both", nil, []trainFeed{
		{info: rodInfo, snap: &rtSnapshot{RenfeMap: snap}},
	}, now)
	if len(lineBuses) != 1 || lineBuses[0].(*Obj).Get("unofficial") != true {
		t.Fatalf("expected railLineTrains to fall back to visor for renfe_rodalies, got %+v", lineBuses)
	}

	geo := `{"results":[{"ut":"u1","tipus_unitat":"113","en_hora":"True","estacionat_a":"EN","origen":"PC","desti":"NA","properes_parades":"{\"parada\": \"SR\"};{\"parada\": \"NA\"}","ocupacio_m1_percent":"25"}]}`
	units, err := parseGeotren([]byte(geo), now)
	if err != nil || len(units) != 1 {
		t.Fatalf("parseGeotren: err=%v len=%d", err, len(units))
	}
	uj := fgcUnitJSON(units, "u1", now)
	if uj == nil || uj.Get("onTime") != true || uj.Get("stoppedAt") != "EN" {
		t.Fatalf("unexpected geotren JSON: %+v", uj)
	}
	ns, _ := uj.Get("nextStops").([]any)
	if len(ns) != 2 || ns[0] != "SR" || ns[1] != "NA" {
		t.Fatalf("unexpected nextStops: %+v", ns)
	}
}

func TestFgcRidershipMergeAndLookup(t *testing.T) {
	raw := `{"results":[
		{"any":"2023","linia":"Barcelona-Vallès","estacio":"GRÀCIA","total":3000000},
		{"any":"2024","linia":"Barcelona-Vallès","estacio":"GRÀCIA","total":3251842},
		{"any":"2024","linia":"Barcelona-Vallès","estacio":"PLAÇA CATALUNYA","total":12500000}
	]}`
	rows, err := parseFgcRidershipPage([]byte(raw))
	if err != nil || len(rows) != 3 {
		t.Fatalf("parseFgcRidershipPage: err=%v len=%d", err, len(rows))
	}
	snap := &fgcRidershipCache{FetchedAt: time.Now(), ByStation: mergeFgcRidership(rows)}
	prev := fgcRidershipLive.Swap(snap)
	defer fgcRidershipLive.Store(prev)

	r, ok := fgcStationRidership("Gràcia")
	if !ok || r.Year != "2024" || r.Total != 3251842 {
		t.Fatalf("unexpected ridership lookup: ok=%v r=%+v", ok, r)
	}
	top := fgcTopRidership(1)
	if len(top) != 1 || top[0].Total != 12500000 {
		t.Fatalf("unexpected top ridership: %+v", top)
	}
}

func TestMoventisTurnaroundLateDelay(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 10, 0, 0, madrid)
	routes := []movRoute{
		{
			LineID: 53, Trayecto: 1, Dest: "Barcelona",
			Stops: []movStop{
				{ID: 7340, Name: "Hospital", Lat: 41.55, Lon: 2.43, Km: 0},
				{ID: 19946, Name: "Metro la Pau", Lat: 41.42, Lon: 2.20, Km: 25.0},
			},
		},
		{
			LineID: 53, Trayecto: 2, Dest: "Mataró",
			Stops: []movStop{
				{ID: 19946, Name: "Metro la Pau", Lat: 41.42, Lon: 2.20, Km: 0},
				{ID: 4030, Name: "Av. Pi i Margall", Lat: 41.43, Lon: 2.22, Km: 2.5},
			},
		},
	}
	// Incoming bus reaches Metro la Pau in 15 min (18:25); dwell 2 min + ~5 min to stop 4030 -> ~18:32.
	ta := O("etaUnixMs", float64(now.Add(15*time.Minute).UnixMilli()))
	// Scheduled departure at 18:22 -> should be flagged ~10 min late (and stay isTheoretical=true).
	depLate := movTheoDep("Mataró", "1", now.Add(12*time.Minute), now)
	movAnnotateTurnaroundDelay(53, 4030, routes, "1", []any{depLate}, ta, now)
	if !truthy(depLate.Get("isTheoretical")) || truthy(depLate.Get("isRealTime")) {
		t.Fatalf("turnaround annotation must keep isTheoretical=true and isRealTime=false")
	}
	if lm, ok := depLate.Get("turnaroundDelayMins").(float64); !ok || lm < 5 {
		t.Fatalf("expected turnaroundDelayMins >= 5, got %v", depLate.Get("turnaroundDelayMins"))
	}
	// Scheduled departure at 18:50 (40 min away) -> bus arrives plenty early -> no delay flag!
	depOnTime := movTheoDep("Mataró", "1", now.Add(40*time.Minute), now)
	movAnnotateTurnaroundDelay(53, 4030, routes, "1", []any{depOnTime}, ta, now)
	if !isNullish(depOnTime.Get("turnaroundDelayMins")) {
		t.Fatalf("expected no turnaroundDelayMins when bus arrives early, got %v", depOnTime.Get("turnaroundDelayMins"))
	}
}

func TestMoventisUpstreamPropagatesOnTimeAndMonotonic(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 21, 0, 0, madrid)
	routes := []movRoute{
		{
			LineID: 53, Trayecto: 2, Dest: "Mataró",
			Stops: []movStop{
				{ID: 7192, Name: "Francesc Macià", Lat: 41.445, Lon: 2.245, Km: 5.0},
				{ID: 7193, Name: "Francesc Layret", Lat: 41.448, Lon: 2.248, Km: 5.3},
			},
		},
	}
	sched := newMovSchedStore("")
	// Seed Stop #8 scheduled at 19:00 so movEstimateDelay matches it (dMin = 0, on time).
	sched.record(7192, []movStopETA{{LineID: 53, Dest: "Mataró", Sched: []string{"19:00"}}}, now)
	p := &movPoller{sched: sched}
	// Upstream Stop #8 has a live bus at 19:00 (39 min away, 0 min delay).
	preds := map[[3]int]movPrediction{
		{53, 2, 7192}: {At: now, EtaSec: []float64{39 * 60}},
	}
	// Downstream Stop #9 theoretical slot is 19:01 (40 min away).
	dep := movTheoDep("Mataró", "0", now.Add(40*time.Minute), now)
	movPropagateUpstreamDelay(p, preds, 53, 7193, routes, []any{dep}, now)
	if !truthy(dep.Get("isEstimated")) || truthy(dep.Get("isTheoretical")) {
		t.Fatalf("expected on-time upstream live bus to upgrade downstream stop to isEstimated=true")
	}
	if jsString(dep.Get("delaySource")) != "upstream_propagated" {
		t.Fatalf("expected delaySource=upstream_propagated, got %v", dep.Get("delaySource"))
	}
}
