package main

// Soler i Sauret live GPS from GMV's SOAP PIU service
// (https://saeiatm.gmv.com/ambpiuserviceapi/PiuAuten.asmx + PiuService.asmx,
// Autenticar -> GetAllArrivalTimesGetMaxPositioning -> SignOut).
//
// Static timetables are loaded from the Generalitat interurban GTFS
// (gencat_bus), ATM/T-mobilitat urban GTFS (atm_urban L57A/L61A), and AMB
// GTFS (amb). Credentials are supplied exclusively through SOLER_PIU_AUTH
// ("user:pass") and never committed.
//
// Opt-in with ARRIBO_SOLER=1 (requires ARRIBO_GTFSRT=1, SOLER_PIU_AUTH, and
// either ARRIBO_GENCAT_BUS=1 or ARRIBO_CATALONIA_URBAN=1).

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	solerHost        = "saeiatm.gmv.com"
	solerBaseURL     = "https://" + solerHost + "/ambpiuserviceapi"
	solerSourceName  = "soler_gps"
	solerAgencyName  = "Soler i Sauret"
	solerAttribution = "Soler i Sauret · Posició GPS en temps real"
	solerColor       = "#008C45"
	solerPollEvery   = 25 * time.Second
	solerMaxAge      = 3 * time.Minute
	solerFixMaxAge   = 5 * time.Minute
	solerSnapMaxKm   = 2.0
)

func isSolerSubAgency(subAgency string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(subAgency)), "soler")
}

func solerAuthPair() (user, pass string, ok bool) {
	return splitBasicAuthEnv("SOLER_PIU_AUTH")
}

func solerEnabled() bool {
	_, _, ok := solerAuthPair()
	return os.Getenv("ARRIBO_SOLER") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" &&
		(os.Getenv("ARRIBO_GENCAT_BUS") == "1" || os.Getenv("ARRIBO_CATALONIA_URBAN") == "1") &&
		ok
}

func solerFollowsLine(agencyID, code string) bool {
	if !solerEnabled() {
		return false
	}
	if agencyID != gencatBusAgencyID && agencyID != atmUrbanAgencyID {
		return false
	}
	op := catalogOp(agencyID)
	if op == nil {
		return false
	}
	for i := range op.Lines {
		if op.Lines[i].Code == code {
			return isSolerSubAgency(op.Lines[i].SubAgency)
		}
	}
	return false
}

type solerPosRow struct {
	ArrivalTime  int
	LineCode     string
	RouteID      int
	RouteDescr   string
	StopCode     int
	TripID       string
	VehicleCode  string
	FleetID      int
	Lat          float64
	Lon          float64
	TimeStampGPS string
	UpdatedTime  string
}

type solerBus struct {
	id, number string
	agencyID   string
	line, dest string
	routeID    int
	tripID     string
	etaSec     float64
	hasETA     bool
	lat, lon   float64
	at         time.Time
}

type solerSnapshot struct {
	at    time.Time
	buses []solerBus
}

func (s *solerSnapshot) fresh(now time.Time) bool {
	return s != nil && now.Sub(s.at) <= solerMaxAge
}

type solerClient struct {
	baseURL    string
	user, pass string
	http       *http.Client
	fails      pollFailures
	said       sameAnswers

	mu   sync.Mutex
	snap atomic.Pointer[solerSnapshot]
}

var (
	solerLive   atomic.Pointer[solerClient]
	solerSource = webSource{"soler:" + solerHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 8 << 20}
)

func newSolerClient(baseURL, user, pass string, client *http.Client) *solerClient {
	if client == nil {
		jar, _ := cookiejar.New(nil)
		client = &http.Client{
			Timeout:       20 * time.Second,
			Transport:     newTransport(nil),
			CheckRedirect: safeCheckRedirect,
			Jar:           jar,
		}
	}
	return &solerClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		user:    user,
		pass:    pass,
		http:    client,
		said:    sameAnswers{need: 2, age: samePlaceAge},
	}
}

func (c *solerClient) postSOAP(ctx context.Context, endpoint, contract, method, bodyXML string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/"+endpoint, strings.NewReader(bodyXML))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"http://tempuri.org/`+contract+`/`+method+`"`)
	return solerSource.ask(c.http, req)
}

func (c *solerClient) autenticar(ctx context.Context) error {
	env := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:tem="http://tempuri.org/">` +
		`<soapenv:Header/><soapenv:Body><tem:Autenticar>` +
		`<tem:username>` + xmlEscapeText(c.user) + `</tem:username>` +
		`<tem:pwd>` + xmlEscapeText(c.pass) + `</tem:pwd>` +
		`</tem:Autenticar></soapenv:Body></soapenv:Envelope>`
	body, err := c.postSOAP(ctx, "PiuAuten.asmx", "IPiuAutenContract", "Autenticar", env)
	if err != nil {
		return err
	}
	if !solerAuthOK(body) {
		return errors.New("soler authentication returned false")
	}
	return nil
}

func solerAuthOK(body []byte) bool {
	dec := xml.NewDecoder(bytes.NewReader(body))
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "AutenticarResult" {
			continue
		}
		var val string
		if err := dec.DecodeElement(&val, &se); err != nil {
			return false
		}
		return strings.EqualFold(strings.TrimSpace(val), "true")
	}
}

func (c *solerClient) signOut(ctx context.Context) {
	env := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:tem="http://tempuri.org/">` +
		`<soapenv:Header/><soapenv:Body><tem:SignOut/></soapenv:Body></soapenv:Envelope>`
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = c.postSOAP(sctx, "PiuAuten.asmx", "IPiuAutenContract", "SignOut", env)
}

func parseSolerFloat(s string) (float64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func parseSolerTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, madrid); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func parseSolerPositioning(body []byte) ([]solerPosRow, error) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	var rows []solerPosRow
	var cur *solerPosRow
	var field string
	var sawEnvelope bool
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("invalid soler XML")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			if local == "Envelope" || local == "GetAllArrivalTimesGetMaxPositioningResponse" {
				sawEnvelope = true
			}
			if local == "ExtendedArrivalTimePositioningAmbDto" {
				cur = &solerPosRow{ArrivalTime: -1}
				field = ""
			} else if cur != nil {
				field = local
			}
		case xml.EndElement:
			if t.Name.Local == "ExtendedArrivalTimePositioningAmbDto" && cur != nil {
				rows = append(rows, *cur)
				cur = nil
			}
			field = ""
		case xml.CharData:
			if cur == nil || field == "" {
				continue
			}
			val := strings.TrimSpace(string(t))
			if val == "" {
				continue
			}
			switch field {
			case "arrivalTime":
				if n, err := strconv.Atoi(val); err == nil {
					cur.ArrivalTime = n
				}
			case "lineCode":
				cur.LineCode = val
			case "routeId":
				if n, err := strconv.Atoi(val); err == nil {
					cur.RouteID = n
				}
			case "routeDescr":
				cur.RouteDescr = val
			case "stopCode":
				if n, err := strconv.Atoi(val); err == nil {
					cur.StopCode = n
				}
			case "tripId":
				cur.TripID = val
			case "sVehicleCode":
				cur.VehicleCode = val
			case "iFleetID":
				if n, err := strconv.Atoi(val); err == nil {
					cur.FleetID = n
				}
			case "sLatitudeGPS":
				if v, ok := parseSolerFloat(val); ok {
					cur.Lat = v
				}
			case "sLongitudeGPS":
				if v, ok := parseSolerFloat(val); ok {
					cur.Lon = v
				}
			case "dtTimeStampGPS":
				cur.TimeStampGPS = val
			case "updatedTime":
				cur.UpdatedTime = val
			}
		}
	}
	if !sawEnvelope {
		return nil, errors.New("unexpected soler SOAP response")
	}
	return rows, nil
}

func solerNormCode(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

func resolveSolerLine(lineCode string, lat, lon float64) (agencyID, code string) {
	want := solerNormCode(lineCode)
	if want == "" {
		return "", ""
	}
	// 1. ATM urban Soler lines (L57A, L61A)
	if op := catalogOp(atmUrbanAgencyID); op != nil {
		for i := range op.Lines {
			r := op.Lines[i]
			if isSolerSubAgency(r.SubAgency) &&
				(solerNormCode(r.Code) == want || solerNormCode(r.displayCode()) == want) {
				return atmUrbanAgencyID, r.Code
			}
		}
	}
	// 2. Generalitat interurban Soler lines (L50, L51, L57, L60..L69, N41, N50, N52, e17, e20, 567, 575, ValliBus)
	if op := catalogOp(gencatBusAgencyID); op != nil {
		bestCode := ""
		bestDist := 1e9
		for i := range op.Lines {
			r := op.Lines[i]
			if !isSolerSubAgency(r.SubAgency) {
				continue
			}
			if solerNormCode(r.displayCode()) != want && solerNormCode(r.Code) != want {
				parsed, _ := parseGencatBusRouteCode(r.Code, r.Name)
				if solerNormCode(parsed) != want {
					continue
				}
			}
			d := 0.0
			if prof := op.Profiles[r.Code]; prof != nil {
				d = minDistToProfileKm(prof, lat, lon)
			}
			if d < bestDist {
				bestDist = d
				bestCode = r.Code
			}
		}
		if bestCode != "" {
			return gencatBusAgencyID, bestCode
		}
	}
	// 3. AMB lines operated by Soler (e.g. L52, EP1, EP2, SF1..3, MB1..3, SB1..3) when close to profile
	if op := catalogOp(ambAgencyID); op != nil {
		for i := range op.Lines {
			r := op.Lines[i]
			if solerNormCode(r.displayCode()) != want && solerNormCode(r.Code) != want {
				parsed, _ := parseGencatBusRouteCode(r.Code, r.Name)
				if solerNormCode(parsed) != want {
					continue
				}
			}
			if prof := op.Profiles[r.Code]; prof != nil && minDistToProfileKm(prof, lat, lon) <= solerSnapMaxKm {
				return ambAgencyID, r.Code
			}
		}
	}
	return "", ""
}

func minDistToProfileKm(prof *rtLineProfile, lat, lon float64) float64 {
	best := 1e9
	for i := range prof.Directions {
		d := &prof.Directions[i]
		for j := range d.Stops {
			if km := haversineKm(lat, lon, d.Stops[j].Lat, d.Stops[j].Lon); km < best {
				best = km
			}
		}
		for _, pt := range d.path() {
			if km := haversineKm(lat, lon, pt[0], pt[1]); km < best {
				best = km
			}
		}
	}
	return best
}

func (c *solerClient) poll(ctx context.Context, now time.Time) error {
	if err := c.autenticar(ctx); err != nil {
		return err
	}
	defer c.signOut(ctx)

	env := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:tem="http://tempuri.org/">` +
		`<soapenv:Header/><soapenv:Body><tem:GetAllArrivalTimesGetMaxPositioning>` +
		`<tem:times>1</tem:times>` +
		`</tem:GetAllArrivalTimesGetMaxPositioning></soapenv:Body></soapenv:Envelope>`
	body, err := c.postSOAP(ctx, "PiuService.asmx", "IPiuInfoContract", "GetAllArrivalTimesGetMaxPositioning", env)
	if err != nil {
		return err
	}
	rows, err := parseSolerPositioning(body)
	if err != nil {
		return err
	}

	type dedupEntry struct {
		bus     solerBus
		arrival int
	}
	byVeh := map[string]dedupEntry{}
	for _, r := range rows {
		veh := strings.TrimSpace(r.VehicleCode)
		if veh == "" || veh == "0" || noPosition(r.Lat, r.Lon) {
			continue
		}
		if r.Lat < 40.4 || r.Lat > 42.9 || r.Lon < 0.1 || r.Lon > 3.4 {
			continue
		}
		at, ok := parseSolerTime(r.TimeStampGPS)
		if !ok {
			at, ok = parseSolerTime(r.UpdatedTime)
		}
		if !ok {
			at = now
		}
		if clockAhead(at, now) || now.Sub(at) > solerFixMaxAge {
			continue
		}
		agencyID, line := resolveSolerLine(r.LineCode, r.Lat, r.Lon)
		if agencyID == "" || line == "" {
			continue
		}
		key := agencyID + "|" + line + "|" + veh
		arr := r.ArrivalTime
		if prev, exists := byVeh[key]; exists {
			if prev.arrival >= 0 && (arr < 0 || arr >= prev.arrival) {
				continue
			}
		}
		b := solerBus{
			id:       "SOL_" + veh,
			number:   veh,
			agencyID: agencyID,
			line:     line,
			dest:     strings.TrimSpace(r.RouteDescr),
			routeID:  r.RouteID,
			tripID:   strings.TrimSpace(r.TripID),
			lat:      r.Lat,
			lon:      r.Lon,
			at:       at,
		}
		if arr >= 0 && arr <= 7200 {
			b.etaSec = float64(arr)
			b.hasETA = true
		}
		byVeh[key] = dedupEntry{bus: b, arrival: arr}
	}

	buses := make([]solerBus, 0, len(byVeh))
	points := make([]LatLon, 0, len(byVeh))
	for _, e := range byVeh {
		buses = append(buses, e.bus)
		points = append(points, LatLon{e.bus.lat, e.bus.lon})
	}
	if allAtOnePoint(points, now) {
		return errOnePlace
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("soler", said, now) {
		return errSameAnswer
	}
	c.snap.Store(&solerSnapshot{at: now, buses: buses})
	return nil
}

func (c *solerClient) step(ctx context.Context) time.Duration {
	now := time.Now()
	var err error
	if recoverRun("Soler", func() { err = c.poll(ctx, now) }) {
		err = errRecoveredPanic
	}
	sourcesHealth.note(ctx, srcSoler, err, now)
	c.fails.note(ctx, "[Soler]", err)
	return solerPollEvery
}

func startSolerPoller() (stop func()) {
	if !solerEnabled() {
		return func() {}
	}
	user, pass, _ := solerAuthPair()
	c := newSolerClient(solerBaseURL, user, pass, nil)
	solerLive.Store(c)
	log.Printf("[Soler] following live GPS from %s (ARRIBO_SOLER=1)", solerHost)
	return runPoller("Soler", 0, c.step, func() { solerLive.CompareAndSwap(c, nil) })
}

func inferSolerDirection(op *rtCatalogOp, b *solerBus, now time.Time) int {
	if dir := inferBusDirection(op, b.agencyID, b.line, b.id, b.lat, b.lon, 0, false, now); dir >= 0 {
		return dir
	}
	if op == nil || op.Profiles[b.line] == nil {
		return -1
	}
	ways := op.Profiles[b.line].Directions
	if b.dest != "" {
		bestDir, bestScore := -1, 0.35
		for i := range ways {
			if sc := monbusNameShare(b.dest, ways[i].Headsign); sc > bestScore {
				bestScore = sc
				bestDir = ways[i].DirectionID
			}
		}
		if bestDir >= 0 {
			return bestDir
		}
	}
	if rem := b.routeID % 10; rem == 1 || rem == 2 {
		want := rem - 1
		for i := range ways {
			if ways[i].DirectionID == want {
				return want
			}
		}
	}
	return -1
}

func solerToFeedBus(b *solerBus, op *rtCatalogOp, now time.Time) feedBus {
	dir := inferSolerDirection(op, b, now)
	return feedBus{
		agencyID:    b.agencyID,
		agencyName:  solerAgencyName,
		id:          b.id,
		number:      b.number,
		line:        b.line,
		tripID:      b.tripID,
		dest:        b.dest,
		dir:         dir,
		lat:         b.lat,
		lon:         b.lon,
		at:          b.at,
		unofficial:  true,
		source:      solerSourceName,
		attribution: solerAttribution,
		color:       solerColor,
	}
}

func solerCoveredByAMB(agencyID, line string, now time.Time) bool {
	if ambVehLive.Load() == nil {
		return false
	}
	buses, _ := ambLineBuses(agencyID, line, "both", now)
	return len(buses) > 0
}

func solerLineBuses(op *rtCatalogOp, agencyID, code, direction string, now time.Time) ([]any, bool) {
	c := solerLive.Load()
	if c == nil {
		return nil, false
	}
	snap := c.snap.Load()
	if !snap.fresh(now) {
		return nil, false
	}
	var out []any
	for i := range snap.buses {
		b := &snap.buses[i]
		if b.agencyID != agencyID || b.line != code {
			continue
		}
		fb := solerToFeedBus(b, op, now)
		if fb.dir >= 0 && !onDirection(fb.dir, direction) {
			continue
		}
		out = append(out, fb.toJSON(op, now))
	}
	if len(out) > 0 {
		return out, true
	}
	return nil, solerFollowsLine(agencyID, code)
}

func solerAllVehicles(now time.Time, box *trainBox) []any {
	c := solerLive.Load()
	if c == nil {
		return nil
	}
	snap := c.snap.Load()
	if !snap.fresh(now) {
		return nil
	}
	ambSeen := map[string]bool{}
	var out []any
	for i := range snap.buses {
		b := &snap.buses[i]
		if !box.has(b.lat, b.lon) {
			continue
		}
		key := b.agencyID + "|" + b.line
		covered, checked := ambSeen[key]
		if !checked {
			covered = solerCoveredByAMB(b.agencyID, b.line, now)
			ambSeen[key] = covered
		}
		if covered {
			continue
		}
		op := catalogOp(b.agencyID)
		fb := solerToFeedBus(b, op, now)
		out = append(out, fb.toJSON(op, now))
	}
	return out
}

func solerVehicleCounts(now time.Time) feedVehicleCounts {
	c := solerLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	snap := c.snap.Load()
	if !snap.fresh(now) {
		return feedVehicleCounts{}
	}
	ambSeen := map[string]bool{}
	var counts feedVehicleCounts
	for i := range snap.buses {
		b := &snap.buses[i]
		key := b.agencyID + "|" + b.line
		covered, checked := ambSeen[key]
		if !checked {
			covered = solerCoveredByAMB(b.agencyID, b.line, now)
			ambSeen[key] = covered
		}
		if covered {
			continue
		}
		counts.Total++
		counts.LiveGps++
	}
	return counts
}
