package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLioParsesCrossBorderVehicles(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 0, 0, 0, madrid)
	// Build a minimal GTFS-RT FeedMessage with one matching route (566) and one unrelated route (402).
	var p pbuf
	p.msg(1, func(hdr *pbuf) {
		hdr.str(1, "2.0").num(3, now.Unix())
	})

	addVeh := func(id, routeID, tripID string, dir int64, lat, lon float64, ts int64) {
		p.msg(2, func(ent *pbuf) {
			ent.str(1, id).msg(4, func(vp *pbuf) {
				vp.msg(1, func(td *pbuf) { td.str(1, tripID).str(5, routeID).num(6, dir) })
				vp.msg(8, func(vd *pbuf) { vd.str(1, id).str(2, "BUS-"+id) })
				vp.msg(2, func(pos *pbuf) { pos.float(1, lat).float(2, lon).float(3, 120) })
				vp.num(5, ts)
			})
		})
	}
	addVeh("v1", "566", "566|trip1", 1, 42.435, 1.975, now.Add(-20*time.Second).Unix())
	addVeh("v2", "402", "402|trip2", 0, 43.1, 1.5, now.Add(-10*time.Second).Unix())
	addVeh("v3", "569", "569|stale", 0, 42.5, 2.0, now.Add(-10*time.Minute).Unix())

	buses, err := parseLioVehicles(p, now)
	if err != nil {
		t.Fatalf("parseLioVehicles: %v", err)
	}
	if len(buses) != 1 || buses[0].line != "LIO-566" || buses[0].dir != 1 || buses[0].id != "LIO_v1" {
		t.Fatalf("unexpected buses: %+v", buses)
	}

	op := &rtCatalogOp{
		AgencyID: atmUrbanAgencyID,
		Lines:    []rtRoute{{Code: "LIO-566", Name: "Bourg Madame - Mont Louis"}},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(atmUrbanAgencyID, op)
	defer rtCatalog.Delete(atmUrbanAgencyID)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(p)
	}))
	defer srv.Close()

	c := newLioClient(srv.URL, srv.Client())
	if err := c.poll(context.Background(), now); err != nil {
		t.Fatalf("poll: %v", err)
	}
	lioLive.Store(c)
	defer lioLive.Store(nil)

	got, ok := lioLineBuses(op, atmUrbanAgencyID, "LIO-566", "1", now)
	if !ok || len(got) != 1 {
		t.Fatalf("lioLineBuses: ok=%v len=%d", ok, len(got))
	}
	o := got[0].(*Obj)
	if o.Get("isRealTime") != true || o.Get("unofficial") != false || o.Get("positionSource") != lioSourceName {
		t.Errorf("unexpected liO bus json: %s", toJSON(o))
	}
	if _, ok := lioLineBuses(op, atmUrbanAgencyID, "CAL-L1", "0", now); ok {
		t.Error("lioLineBuses should ignore non-LIO lines")
	}
	if cnt := lioVehicleCounts(now); cnt.Total != 1 || cnt.LiveGps != 1 {
		t.Errorf("unexpected counts: %+v", cnt)
	}
}

func TestTmesaParsesSiriVehiclesAndStopMonitoring(t *testing.T) {
	now := time.Date(2026, 12, 25, 13, 55, 0, 0, time.UTC)
	vmXML := `<Siri><ServiceDelivery xmlns="http://www.siri.org.uk/siri"><VehicleMonitoringDelivery>
	  <VehicleActivity>
	    <RecordedAtTime>2026-12-25T13:54:40Z</RecordedAtTime>
	    <MonitoredVehicleJourney>
	      <LineRef>3</LineRef><DirectionRef>Inbound</DirectionRef><DestinationName>Borges Blanques</DestinationName>
	      <Monitored>true</Monitored>
	      <VehicleLocation><Latitude>41.56632</Latitude><Longitude>2.01478</Longitude></VehicleLocation>
	      <Bearing>151</Bearing><Delay>PT2M</Delay><VehicleRef>2229</VehicleRef>
	    </MonitoredVehicleJourney>
	  </VehicleActivity>
	  <VehicleActivity>
	    <RecordedAtTime>2026-12-24T20:53:09Z</RecordedAtTime>
	    <MonitoredVehicleJourney>
	      <LineRef>3</LineRef><DirectionRef>Outbound</DirectionRef><Monitored>true</Monitored>
	      <VehicleLocation><Latitude>41.566</Latitude><Longitude>2.014</Longitude></VehicleLocation>
	      <VehicleRef>9999</VehicleRef>
	    </MonitoredVehicleJourney>
	  </VehicleActivity>
	</VehicleMonitoringDelivery></ServiceDelivery></Siri>`

	smXML := `<Siri><ServiceDelivery xmlns="http://www.siri.org.uk/siri"><StopMonitoringDelivery>
	  <MonitoredStopVisit>
	    <MonitoredVehicleJourney>
	      <LineRef>3</LineRef><DirectionRef>Inbound</DirectionRef><DestinationName>Borges Blanques</DestinationName>
	      <VehicleRef>2229</VehicleRef>
	      <MonitoredCall><ExpectedArrivalTime>2026-12-25T14:00:00Z</ExpectedArrivalTime></MonitoredCall>
	    </MonitoredVehicleJourney>
	  </MonitoredStopVisit>
	</StopMonitoringDelivery></ServiceDelivery></Siri>`

	var gotUA, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if strings.Contains(r.URL.Path, "stopmonitoring") {
			_, _ = w.Write([]byte(smXML))
			return
		}
		_, _ = w.Write([]byte(vmXML))
	}))
	defer srv.Close()

	c := newTmesaClient(srv.URL, "test-acct", "test-secret", srv.Client())
	if err := c.poll(context.Background(), now); err != nil {
		t.Fatalf("tmesa poll: %v", err)
	}
	if gotUA != tmesaUserAgent || !strings.Contains(gotBody, "<AccountId>test-acct</AccountId>") {
		t.Errorf("unexpected SIRI request headers/body: ua=%q body=%q", gotUA, gotBody)
	}
	tmesaLive.Store(c)
	defer tmesaLive.Store(nil)

	op := &rtCatalogOp{
		AgencyID: tmesaTerrassaAgencyID,
		Lines:    []rtRoute{{Code: "3", Name: "La Grípia - La Maurina"}},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(tmesaTerrassaAgencyID, op)
	defer rtCatalog.Delete(tmesaTerrassaAgencyID)

	buses, ok := tmesaLineBuses(op, "3", "1", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("tmesaLineBuses: ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("vehicleRef") != "2229" || o.Num("delayMins") != 2 || o.Get("positionSource") != tmesaSourceName {
		t.Errorf("unexpected TMESA bus: %s", toJSON(o))
	}

	board := tmesaLiveDepartures(context.Background(), rtLineStop{ID: "4302", StopCode: "4302", Name: "Parada"}, "3", "1", now)
	if board == nil || len(board.Arr("departures")) != 1 {
		t.Fatalf("tmesaLiveDepartures: %v", board)
	}
	if cnt := tmesaVehicleCounts(now); cnt.Total != 1 || cnt.LiveGps != 1 {
		t.Errorf("unexpected TMESA counts: %+v", cnt)
	}

	// Credentials must be required for tmesaEnabled().
	t.Setenv("ARRIBO_TMESA", "1")
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	t.Setenv("TMESA_SIRI_ACCOUNT_ID", "")
	t.Setenv("TMESA_SIRI_ACCOUNT_KEY", "")
	if tmesaEnabled() {
		t.Error("tmesaEnabled must be false without credentials")
	}
	t.Setenv("TMESA_SIRI_ACCOUNT_ID", "id")
	t.Setenv("TMESA_SIRI_ACCOUNT_KEY", "key")
	if !tmesaEnabled() {
		t.Error("tmesaEnabled must be true with flag and credentials")
	}
}

func TestTusDeparturesAndAuthGating(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 51, 9, 0, madrid)
	payload := `{"departureTimes":[
	  {"vehicleId":"3968","departureTime":120,"lineCode":"1801","stopCode":"1","timeStamp":"2026-12-25 14:51:09","routeDest":"Estació Sud","GTFSTripId":"2640098360","theoricTime":"1798206780","tripStart":"53580","online":true,"vehicleCode":"186","lineName":"F1"},
	  {"vehicleId":"3969","departureTime":300,"lineCode":"1801","stopCode":"1","timeStamp":"2026-12-25 14:51:09","online":false,"lineName":"F1"}
	]}`
	seen, err := parseTusDepartures([]byte(payload), now)
	if err != nil || len(seen) != 1 || seen[0].line != "F1" || seen[0].gtfsTrip != "2640098360" {
		t.Fatalf("parseTusDepartures: %+v err=%v", seen, err)
	}
	if got := tusStopCode("TUS_42", ""); got != "42" {
		t.Errorf("tusStopCode = %q, want 42", got)
	}

	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	c := newTusClient(srv.URL, "u", "p", srv.Client())
	tusLive.Store(c)
	defer tusLive.Store(nil)

	board := tusLiveDepartures(context.Background(), rtLineStop{ID: "TUS_1", Name: "Can Deu"}, "F1", "0", now)
	if board == nil || len(board.Arr("departures")) != 1 {
		t.Fatalf("tusLiveDepartures: %v", board)
	}
	if gotAuth != wantAuth {
		t.Errorf("auth header = %q, want %q", gotAuth, wantAuth)
	}

	// Provenance: timetable when disabled, predicted+estimated when enabled.
	t.Setenv("ARRIBO_TUS", "1")
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	t.Setenv("TUS_AUTH", "")
	if tusEnabled() {
		t.Error("tusEnabled must be false without TUS_AUTH")
	}
	if p := operatorProvenanceFor(tusSabadellOperatorInfo()); p.Realtime != catalogRealtimeTimetable || p.Positions != catalogPositionsNone {
		t.Errorf("disabled TUS provenance: %+v", p)
	}
	t.Setenv("TUS_AUTH", "u:p")
	if !tusEnabled() {
		t.Error("tusEnabled must be true with TUS_AUTH")
	}
	if p := operatorProvenanceFor(tusSabadellOperatorInfo()); p.Realtime != catalogRealtimePredicted || p.Positions != catalogPositionsEstimated {
		t.Errorf("enabled TUS provenance: %+v", p)
	}
}

func TestMonbusGPSParsesAndResolvesRoutes(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 51, 0, 0, madrid)
	op := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines:    []rtRoute{{Code: "L1492", Name: "(530) Manresa - Barcelona", SubAgency: "La Hispano Igualadina"}},
		Profiles: map[string]*rtLineProfile{
			"L1492": {
				Code: "L1492",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops:       []*rtLineStop{{ID: "S1", Name: "Plaça del Pi", Lat: 41.724, Lon: 1.822}},
				}},
			},
		},
	}
	rtCatalog.Store(gencatBusAgencyID, op)
	defer rtCatalog.Delete(gencatBusAgencyID)

	posJSON := `[
	  {"bus_id":9841,"latitude":41.72395,"longitude":1.82162,"speed":6.6,"time":"2026-12-25 14:50:45","delay":300,"lost":false,"expedition_start_time":49200,"station":"Plaça del Pi","route_id":"11123"},
	  {"bus_id":9842,"latitude":41.72395,"longitude":1.82162,"speed":0,"time":"2026-12-25 14:50:45","delay":0,"lost":true,"route_id":"11123"}
	]`
	linesJSON := `[{"code":"0530","routes":[{"routeId":11123}]}]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lines" {
			_, _ = w.Write([]byte(linesJSON))
			return
		}
		_, _ = w.Write([]byte(posJSON))
	}))
	defer srv.Close()

	c := newMonbusGPSClient(srv.URL, srv.URL+"/lines", "u", "p", srv.Client())
	if err := c.poll(context.Background(), now); err != nil {
		t.Fatalf("monbusGPS poll: %v", err)
	}
	monbusGPSLive.Store(c)
	defer monbusGPSLive.Store(nil)

	buses, ok := monbusGPSLineBuses(op, "L1492", "0", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("monbusGPSLineBuses(dir=0): ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("vehicleRef") != "9841" || o.Num("delayMins") != 5 || o.Get("positionSource") != monbusGPSSourceName {
		t.Errorf("unexpected Monbus GPS bus: %s", toJSON(o))
	}

	// Spatial fallback without MONBUS_LINES_URL.
	c2 := newMonbusGPSClient(srv.URL, "", "u", "p", srv.Client())
	if err := c2.poll(context.Background(), now); err != nil {
		t.Fatalf("monbusGPS spatial poll: %v", err)
	}
	if live := c2.live(gencatBusAgencyID, "L1492", "both", now); len(live) != 1 {
		t.Errorf("expected spatial fallback match for L1492, got %+v", live)
	}
}

func TestTeisaLiveParsesGPSAndHeaders(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 51, 0, 0, madrid)
	posJSON := `[
	  {"bus_id":56,"bus_code":"3438KDD","latitude":41.96304,"longitude":2.77253,"bearing":173.0,"time":"2026-12-25 14:50:40","delay":120,"lost":false,"expedition_start_time":50400,"route_id":"1654"},
	  {"bus_id":57,"bus_code":"9999XXX","latitude":41.96304,"longitude":2.77253,"time":"2026-12-25 14:50:40","lost":true,"route_id":"1654"}
	]`
	var gotIDHdr, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIDHdr = r.Header.Get("id")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(posJSON))
	}))
	defer srv.Close()

	op := &rtCatalogOp{
		AgencyID: teisaAgencyID,
		Lines:    []rtRoute{{Code: "L3", Name: "Girona - Salt"}},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(teisaAgencyID, op)
	defer rtCatalog.Delete(teisaAgencyID)

	c := newTeisaLiveClient(srv.URL, "u", "p", "48", "56,57", srv.Client())
	if err := c.poll(context.Background(), now); err != nil {
		t.Fatalf("teisa poll: %v", err)
	}
	if gotIDHdr != "48" || !strings.HasPrefix(gotAuth, "Basic ") {
		t.Errorf("unexpected TEISA headers: id=%q auth=%q", gotIDHdr, gotAuth)
	}
	teisaLiveLive.Store(c)
	defer teisaLiveLive.Store(nil)

	buses, ok := teisaLiveLineBuses(op, "L3", "1", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("teisaLiveLineBuses: ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("vehicleRef") != "3438KDD" || o.Num("delayMins") != 2 || o.Get("positionSource") != teisaLiveSourceName {
		t.Errorf("unexpected TEISA bus: %s", toJSON(o))
	}
	// Line without active GPS must return ok=false so girona predictions still serve it.
	if _, ok := teisaLiveLineBuses(op, "L16", "both", now); ok {
		t.Error("L16 with no GPS must fall through")
	}
}

func TestActioSaeTgoAndMasats(t *testing.T) {
	now := time.Date(2026, 12, 25, 13, 46, 0, 0, time.UTC)
	op := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines: []rtRoute{
			{Code: "L0085", Name: "(L67) Castellbisbal - Barcelona", SubAgency: "Transportes Generales de Olesa"},
			{Code: "L1082", Name: "(LC1) Urbà d'Igualada", SubAgency: "Masats Transports Generals"},
		},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(gencatBusAgencyID, op)
	defer rtCatalog.Delete(gencatBusAgencyID)

	var gotPkg, gotCert, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPkg = r.Header.Get("X-Android-Package")
		gotCert = r.Header.Get("X-Android-Cert")
		gotKey = r.URL.Query().Get("key")
		if strings.HasSuffix(r.URL.Path, "/route/list") {
			_, _ = w.Write([]byte(`{"routes":[{"routeId":"L67"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"gpsPositions":[{"latitude":41.474118,"longitude":1.977566,"timestamp":"2026-12-25T13:45:10Z","routeId":"L67","orientation":67.1,"vehicleId":"505","vehicleName":"9929-KDC"}]}`))
	}))
	defer srv.Close()

	c := newActioClient(tgoConfig, srv.URL, "dummy-key", "DUMMYCERT", srv.Client(), &tgoSource)
	c.step(context.Background(), now)
	if gotPkg != "com.geoactio.tgo" || gotCert != "DUMMYCERT" || gotKey != "dummy-key" {
		t.Errorf("unexpected ActioSAE headers/query: pkg=%q cert=%q key=%q", gotPkg, gotCert, gotKey)
	}
	buses, ok := c.lineBuses(op, op.Lines[0], "0", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("tgo lineBuses(dir=0): ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("vehicleRef") != "9929-KDC" || o.Get("positionSource") != "tgo_gps" {
		t.Errorf("unexpected TGO bus: %s", toJSON(o))
	}
	if _, ok := c.lineBuses(op, op.Lines[1], "both", now); ok {
		t.Error("TGO client must not claim Masats line")
	}

	// Masats line resolution check.
	cm := newActioClient(masatsConfig, srv.URL, "k", "C", srv.Client(), &masatsSource)
	if resolved := cm.resolveLine(op, "LC1"); resolved != "L1082" {
		t.Errorf("masats resolveLine(LC1) = %q, want L1082", resolved)
	}
}

func TestActioSaeLiveStopArrivals(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)
	op := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines:    []rtRoute{{Code: "L0085", Name: "(L67) Castellbisbal - Barcelona", SubAgency: "Transportes Generales de Olesa"}},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(gencatBusAgencyID, op)
	defer rtCatalog.Delete(gencatBusAgencyID)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Android-Package") != "com.geoactio.tgo" || r.Header.Get("X-Android-Cert") != "CERT" || r.URL.Query().Get("key") != "K" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/stop/list") {
			_, _ = w.Write([]byte(`{"stops":[{"stopId":"201376","stopName":"Pl. Lluís Companys","stopLat":"41.478053","stopLon":"1.982312"}]}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/arrivals/201376") {
			_, _ = w.Write([]byte(`[
			  {"directionId":"0","route":{"routeId":"L67","routeShortName":"L67"},"arrivalTime":"2026-12-25T15:08:00.000Z","arrivalTimeMinutes":8,"isEstimated":true,"vehicleId":"505"},
			  {"directionId":"0","route":{"routeId":"L67","routeShortName":"L67"},"arrivalTime":"2026-12-25T16:00:00.000Z","arrivalTimeMinutes":60,"isEstimated":false,"hasAssignment":false,"vehicleId":null}
			]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := newActioClient(tgoConfig, srv.URL, "K", "CERT", srv.Client(), &tgoSource)
	board := c.liveDepartures(context.Background(), op, rtLineStop{ID: "OTHER", Name: "Pl. Lluís Companys", Lat: 41.47805, Lon: 1.98231}, "L0085", "0", now)
	if board == nil || len(board.Arr("departures")) != 1 {
		t.Fatalf("expected 1 live estimated arrival (filtering theoretical row), got %v", board)
	}
}

func TestValdaranLiveStopEstimations(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, madrid)
	authCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/authenticate"):
			authCalls++
			_, _ = w.Write([]byte(`{"errorId":0,"sessionKey":"sk-1","domain":{"id":1,"name":"VALLE DE ARAN"}}`))
		case strings.HasSuffix(r.URL.Path, "/getAllStops"):
			// Baqueira in radians: 42.70014 deg = 0.74525802 rad, 0.92929 deg = 0.0162191 rad.
			_, _ = w.Write([]byte(`{"errorId":0,"stops":[{"id":1,"name":"BAQUEIRA","latitude":0.74525802,"longitude":0.0162191}]}`))
		case strings.HasSuffix(r.URL.Path, "/getEstimations"):
			_, _ = w.Write([]byte(`{"errorId":0,"estimations":[{"name":"BAQUEIRA-LES","destinationName":"LES","arrivalTime":"7"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("ARRIBO_VALDARAN", "1")
	t.Setenv("ARRIBO_CATALONIA_URBAN", "1")
	t.Setenv("VALDARAN_RTI_AUTH", "testuser:testpass")

	c := newValdaranClient(srv.URL, "testuser", "testpass", 1, srv.Client())
	valdaranLive.Store(c)
	defer valdaranLive.Store(nil)

	board := valdaranLiveDepartures(context.Background(), rtLineStop{ID: "BLB_1", Name: "Baqueira", Lat: 42.70014, Lon: 0.92929}, "ARAN-Bau-Bos", "0", now)
	if board == nil || len(board.Arr("departures")) != 1 {
		t.Fatalf("valdaranLiveDepartures: got %v", board)
	}
	if authCalls != 1 {
		t.Errorf("expected 1 authenticate call (cached session), got %d", authCalls)
	}
	t.Setenv("VALDARAN_RTI_AUTH", "")
	if valdaranEnabled() {
		t.Error("valdaranEnabled must be false without VALDARAN_RTI_AUTH")
	}
}

func TestTarragonaLivePredictionsAndFallbackPositions(t *testing.T) {
	now := time.Date(2026, 12, 25, 16, 49, 44, 0, madrid)
	payload := `{"parada":{"codigo":"25915","nombre":"Via Roma, 14"},"lineas":[
	  {"linea":{"codigo":"06","numero":"6","origendestino":"Campclar >> Coop."},"tiempo":"138"},
	  {"linea":{"codigo":"03","numero":"3","origendestino":"Sector Nord >> Colom"},"tiempo":"78"}
	]}`
	seen, err := parseTarragonaStopLines([]byte(payload), now)
	if err != nil || len(seen) != 2 || seen[0].line != "3" || seen[0].etaSec != 78 || seen[1].line != "6" {
		t.Fatalf("parseTarragonaStopLines: %+v err=%v", seen, err)
	}

	op := &rtCatalogOp{
		AgencyID: emtTarragonaAgencyID,
		Lines:    []rtRoute{{Code: "6", Name: "Campclar - St. Pere i St. Pau"}},
		Profiles: map[string]*rtLineProfile{
			"6": {
				Code: "6",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Coop. Tàrraco",
					Stops: []*rtLineStop{
						{ID: "25800", Name: "Campclar", Lat: 41.115, Lon: 1.210},
						{ID: "25825", Name: "Ctra. València", Lat: 41.117, Lon: 1.230},
						{ID: "25915", Name: "Via Roma, 14", Lat: 41.119, Lon: 1.248},
					},
				}},
			},
		},
	}
	rtCatalog.Store(emtTarragonaAgencyID, op)
	defer rtCatalog.Delete(emtTarragonaAgencyID)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	c := newTarragonaClient(srv.URL, srv.Client())
	c.hubs = []tarragonaHub{{stopID: "25915", stopName: "Via Roma, 14"}}
	tarragonaLive.Store(c)
	defer tarragonaLive.Store(nil)

	c.step(context.Background(), now)
	buses, ok := tarragonaLineBuses(op, "6", "0", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("tarragonaLineBuses: ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("isEstimated") != true || o.Get("isRealTime") != false || o.Get("positionSource") != tarragonaLiveSourceName {
		t.Errorf("unexpected EMT Tarragona bus: %s", toJSON(o))
	}
	board := tarragonaLiveDepartures(context.Background(), rtLineStop{ID: "25915", Name: "Via Roma, 14"}, "6", "0", now)
	if board == nil || len(board.Arr("departures")) != 1 {
		t.Fatalf("tarragonaLiveDepartures: %v", board)
	}
	if cnt := tarragonaVehicleCounts(now); cnt.Total != 1 || cnt.Estimated != 1 || cnt.LiveGps != 0 {
		t.Errorf("unexpected EMT Tarragona counts: %+v", cnt)
	}

	t.Setenv("ARRIBO_GTFSRT", "1")
	t.Setenv("ARRIBO_TARRAGONA", "1")
	t.Setenv("ARRIBO_TARRAGONA_LIVE", "")
	if p := operatorProvenanceFor(emtTarragonaOperatorInfo()); p.Realtime != catalogRealtimeTimetable || p.Positions != catalogPositionsNone {
		t.Errorf("disabled EMT Tarragona provenance: %+v", p)
	}
	t.Setenv("ARRIBO_TARRAGONA_LIVE", "1")
	if p := operatorProvenanceFor(emtTarragonaOperatorInfo()); p.Realtime != catalogRealtimePredicted || p.Positions != catalogPositionsEstimated {
		t.Errorf("enabled EMT Tarragona provenance: %+v", p)
	}
}

func TestLocactioAutocorbAndMontferri(t *testing.T) {
	now := time.Date(2026, 12, 25, 14, 50, 0, 0, madrid)
	gencatOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines: []rtRoute{
			{Code: "L0946", Name: "(L1) Urbà de Corbera", SubAgency: "Autocorb"},
			{Code: "L0215", Name: "(C1) Capellades - FGC", SubAgency: "Montferri Hermanos"},
		},
		Profiles: map[string]*rtLineProfile{},
	}
	urbanOp := &rtCatalogOp{
		AgencyID: atmUrbanAgencyID,
		Lines:    []rtRoute{{Code: "PIE-P1", Name: "Piera · Línia P1", SubAgency: "Montferri Hermanos"}},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(gencatBusAgencyID, gencatOp)
	rtCatalog.Store(atmUrbanAgencyID, urbanOp)
	defer rtCatalog.Delete(gencatBusAgencyID)
	defer rtCatalog.Delete(atmUrbanAgencyID)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "lineas") {
			_, _ = w.Write([]byte(`{"status":0,"success":true,"message":[{"route_id":"urbaL1"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":0,"success":true,"message":[{"id_vehicle":"12","latitude_mdeg":"41.417","longitude_mdeg":"1.932","pos_time":"2026-12-25 14:49:30","matricula":"1234ABC","trip_headsign":"Cases Pairals","ang":"90"}]}`))
	}))
	defer srv.Close()

	ca := newLocactioClient(autocorbConfig, srv.URL, "u", "p", srv.Client(), &autocorbSource)
	ca.step(context.Background(), now)
	buses, ok := ca.lineBuses(gencatOp, gencatOp.Lines[0], "both", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("autocorb lineBuses: ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("vehicleRef") != "1234ABC" || o.Get("positionSource") != "autocorb_gps" {
		t.Errorf("unexpected Autocorb bus: %s", toJSON(o))
	}

	cm := newLocactioClient(montferriConfig, srv.URL, "u", "p", srv.Client(), &montferriSource)
	if ag, code := cm.resolveLine("P1"); ag != atmUrbanAgencyID || code != "PIE-P1" {
		t.Errorf("montferri resolveLine(P1) = (%q, %q), want (atm_urban, PIE-P1)", ag, code)
	}
	if ag, code := cm.resolveLine("C1"); ag != gencatBusAgencyID || code != "L0215" {
		t.Errorf("montferri resolveLine(C1) = (%q, %q), want (gencat_bus, L0215)", ag, code)
	}
}

func TestSolerLiveGPS(t *testing.T) {
	now := time.Date(2026, 12, 25, 19, 25, 0, 0, madrid)
	gencatOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines: []rtRoute{
			{Code: "L0103", DisplayCode: "L64", Name: "(L64) Barcelona (Francesc Macià) - Martorell", SubAgency: "Soler i Sauret"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0103": {
				Code: "L0103",
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Martorell", Stops: []*rtLineStop{{ID: "1", Lat: 41.380, Lon: 2.050}}},
					{DirectionID: 1, Headsign: "Barcelona (Francesc Macià)", Stops: []*rtLineStop{{ID: "2", Lat: 41.380, Lon: 2.050}}},
				},
			},
		},
	}
	urbanOp := &rtCatalogOp{
		AgencyID: atmUrbanAgencyID,
		Lines: []rtRoute{
			{Code: "L57A", Name: "Barcelona (F. Macià)-Avinyonet per autopista", SubAgency: "Soler i Sauret"},
		},
		Profiles: map[string]*rtLineProfile{},
	}
	rtCatalog.Store(gencatBusAgencyID, gencatOp)
	rtCatalog.Store(atmUrbanAgencyID, urbanOp)
	defer rtCatalog.Delete(gencatBusAgencyID)
	defer rtCatalog.Delete(atmUrbanAgencyID)

	var authed, signedOut bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/PiuAuten.asmx"):
			action := r.Header.Get("SOAPAction")
			if strings.Contains(action, "SignOut") {
				signedOut = true
				_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><SignOutResponse xmlns="http://tempuri.org/"/></s:Body></s:Envelope>`))
				return
			}
			authed = true
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><AutenticarResponse xmlns="http://tempuri.org/"><AutenticarResult>true</AutenticarResult></AutenticarResponse></s:Body></s:Envelope>`))
		case strings.HasSuffix(r.URL.Path, "/PiuService.asmx"):
			// Two stops for the same vehicle (152) to test deduplication + comma decimal + stale fix filtering + L57A urban match
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><GetAllArrivalTimesGetMaxPositioningResponse xmlns="http://tempuri.org/"><GetAllArrivalTimesGetMaxPositioningResult>
				<ExtendedArrivalTimePositioningAmbDto><arrivalTime>1159</arrivalTime><lineCode>L64</lineCode><routeId>14640002</routeId><routeDescr>Barcelona (Francesc Macià)</routeDescr><stopCode>2920</stopCode><tripId>t1</tripId><sVehicleCode>152</sVehicleCode><iFleetID>2</iFleetID><sLatitudeGPS>41,3794718</sLatitudeGPS><sLongitudeGPS>2,0504133</sLongitudeGPS><dtTimeStampGPS>2026-12-25T18:24:55Z</dtTimeStampGPS></ExtendedArrivalTimePositioningAmbDto>
				<ExtendedArrivalTimePositioningAmbDto><arrivalTime>300</arrivalTime><lineCode>L64</lineCode><routeId>14640002</routeId><routeDescr>Barcelona (Francesc Macià)</routeDescr><stopCode>2910</stopCode><tripId>t1</tripId><sVehicleCode>152</sVehicleCode><iFleetID>2</iFleetID><sLatitudeGPS>41.3794718</sLatitudeGPS><sLongitudeGPS>2.0504133</sLongitudeGPS><dtTimeStampGPS>2026-12-25T18:24:55Z</dtTimeStampGPS></ExtendedArrivalTimePositioningAmbDto>
				<ExtendedArrivalTimePositioningAmbDto><arrivalTime>120</arrivalTime><lineCode>L57A</lineCode><routeId>14570001</routeId><routeDescr>Avinyonet</routeDescr><stopCode>3001</stopCode><tripId>t2</tripId><sVehicleCode>141</sVehicleCode><iFleetID>2</iFleetID><sLatitudeGPS>41.3858</sLatitudeGPS><sLongitudeGPS>2.0079</sLongitudeGPS><dtTimeStampGPS>2026-12-25T18:24:50Z</dtTimeStampGPS></ExtendedArrivalTimePositioningAmbDto>
				<ExtendedArrivalTimePositioningAmbDto><arrivalTime>60</arrivalTime><lineCode>L64</lineCode><routeId>14640002</routeId><routeDescr>Stale</routeDescr><stopCode>2910</stopCode><tripId>t3</tripId><sVehicleCode>199</sVehicleCode><iFleetID>2</iFleetID><sLatitudeGPS>41.379</sLatitudeGPS><sLongitudeGPS>2.050</sLongitudeGPS><dtTimeStampGPS>2026-12-25T18:00:00Z</dtTimeStampGPS></ExtendedArrivalTimePositioningAmbDto>
			</GetAllArrivalTimesGetMaxPositioningResult></GetAllArrivalTimesGetMaxPositioningResponse></s:Body></s:Envelope>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newSolerClient(srv.URL, "u", "p", srv.Client())
	if err := c.poll(context.Background(), now); err != nil {
		t.Fatalf("soler poll error: %v", err)
	}
	if !authed || !signedOut {
		t.Fatalf("expected Autenticar and SignOut calls: authed=%v signedOut=%v", authed, signedOut)
	}
	solerLive.Store(c)
	defer solerLive.Store(nil)

	buses, ok := solerLineBuses(gencatOp, gencatBusAgencyID, "L0103", "1", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("solerLineBuses(L0103, dir=1): ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("isRealTime") != true || o.Get("isEstimated") != false || o.Get("positionSource") != solerSourceName || o.Get("vehicleRef") != "152" {
		t.Errorf("unexpected Soler bus: %s", toJSON(o))
	}
	all := solerAllVehicles(now, nil)
	if len(all) != 2 {
		t.Fatalf("solerAllVehicles len=%d, want 2 (L64 + L57A, stale 199 dropped)", len(all))
	}
	if cnt := solerVehicleCounts(now); cnt.Total != 2 || cnt.LiveGps != 2 || cnt.Estimated != 0 {
		t.Errorf("unexpected Soler counts: %+v", cnt)
	}

	t.Setenv("ARRIBO_SOLER", "1")
	t.Setenv("ARRIBO_GTFSRT", "1")
	t.Setenv("ARRIBO_GENCAT_BUS", "1")
	t.Setenv("SOLER_PIU_AUTH", "")
	if solerEnabled() {
		t.Error("solerEnabled must be false without SOLER_PIU_AUTH")
	}
}

func TestAlsaSignTokenAndLiveGPS(t *testing.T) {
	now := time.Date(2026, 12, 25, 19, 30, 0, 0, madrid)
	auth, err := alsaSignToken("TESTSECRET", now, 123456)
	if err != nil {
		t.Fatalf("alsaSignToken error: %v", err)
	}
	const wantHex = "9833CFEFDE4A6D73C5644C07C7CA9BDDB17E33DDEACAA2F8"
	if auth.Token != wantHex || auth.Date != 20261225 || auth.Time != 193000 || auth.Operation != 123456 || auth.Provider != "ABAMOBILE" {
		t.Fatalf("alsaSignToken = %+v, want token %s", auth, wantHex)
	}
	if !isAlsaSubAgency("ALSA (Alsina Graells)") || !isAlsaSubAgency("ALSA") || isAlsaSubAgency("Cots Alsina") {
		t.Fatal("unexpected isAlsaSubAgency classification")
	}

	gencatOp := &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Lines: []rtRoute{
			{Code: "L0162", Name: "Barcelona - Berga", SubAgency: "ALSA (Alsina Graells)"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0162": {
				Code: "L0162",
				Directions: []rtLineDirection{
					{DirectionID: 0, Headsign: "Berga", Stops: []*rtLineStop{{ID: "1", Lat: 41.393, Lon: 2.146}}},
					{DirectionID: 1, Headsign: "Barcelona", Stops: []*rtLineStop{{ID: "2", Lat: 42.100, Lon: 1.844}}},
				},
			},
		},
	}
	rtCatalog.Store(gencatBusAgencyID, gencatOp)
	defer rtCatalog.Delete(gencatBusAgencyID)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "v4/getTimeTable/"):
			_, _ = w.Write([]byte(`{"status":"ok","info":[{"tray":[{"orig":"BARCELONA (NORD)","dest":"BERGA","oriCod":"595","desCod":"8563","horaPaso":"19:30","fechaPaso":"25/12/2026","horaLlega":"21:06","fechaLlega":"25/12/2026","linea":"3705","nomLinea":"BARCELONA-BERGA","expedicion":"29"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "v9/getItinerary/"):
			_, _ = w.Write([]byte(`{"status":"ok","info":{"itinerary":[{"nom":"BARCELONA (NORD)"},{"nom":"BERGA"}],"shapes":[{"linCod":"3705","itiCod":"29","coche":{"mat":"6328JFZ","latGPS":"0.72244693","lonGPS":"0.03744784"}}]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"ok","info":[]}`))
		}
	}))
	defer srv.Close()

	c := newAlsaClient(srv.URL, "TESTSECRET", 10900, srv.Client(), nil, []alsaCorridor{{595, 8563}})
	if err := c.pollCorridor(context.Background(), alsaCorridor{595, 8563}, now); err != nil {
		t.Fatalf("alsa pollCorridor error: %v", err)
	}
	tr := c.nextDueTrip(now)
	if tr == nil {
		t.Fatal("expected active ALSA expedition from timetable")
	}
	if err := c.pollTrip(context.Background(), tr, now); err != nil {
		t.Fatalf("alsa pollTrip error: %v", err)
	}
	alsaLive.Store(c)
	defer alsaLive.Store(nil)

	buses, ok := alsaLineBuses(gencatOp, gencatBusAgencyID, "L0162", "0", now)
	if !ok || len(buses) != 1 {
		t.Fatalf("alsaLineBuses(L0162, dir=0): ok=%v len=%d", ok, len(buses))
	}
	o := buses[0].(*Obj)
	if o.Get("isRealTime") != true || o.Get("isEstimated") != false || o.Get("positionSource") != alsaSourceName || o.Get("vehicleRef") != "6328JFZ" {
		t.Errorf("unexpected ALSA bus: %s", toJSON(o))
	}
	if lat := o.Num("lat"); lat < 41.39 || lat > 41.40 {
		t.Errorf("expected radian-converted lat ~41.393, got %v", lat)
	}
	if cnt := alsaVehicleCounts(now); cnt.Total != 1 || cnt.LiveGps != 1 || cnt.Estimated != 0 {
		t.Errorf("unexpected ALSA counts: %+v", cnt)
	}

	t.Setenv("ARRIBO_ALSA", "1")
	t.Setenv("ARRIBO_GTFSRT", "1")
	t.Setenv("ARRIBO_GENCAT_BUS", "1")
	t.Setenv("ALSA_TOKEN_SECRET", "")
	if alsaEnabled() {
		t.Error("alsaEnabled must be false without ALSA_TOKEN_SECRET")
	}
}
