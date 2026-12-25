package main

// TMESA Terrassa (Transports Municipals d'Ègara): real GPS and stop arrival
// predictions via SIRI 2.0 XML (proxyapp.avanzagrupo.com). Static timetables
// are loaded from Spain NAP 1175 (cataloniaurban.go).
//
// Credentials are supplied exclusively through environment variables
// (TMESA_SIRI_ACCOUNT_ID and TMESA_SIRI_ACCOUNT_KEY) and never committed.
// Opt-in with ARRIBO_TMESA=1 (requires ARRIBO_CATALONIA_URBAN=1 and both
// credential variables).

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	tmesaHost        = "proxyapp.avanzagrupo.com"
	tmesaBaseURL     = "https://" + tmesaHost
	tmesaUserAgent   = "tmesa-android"
	tmesaAttribution = "TMESA Terrassa · Posició GPS i previsions (SIRI)"
	tmesaSourceName  = "tmesa_siri_gps"
	tmesaPollEvery   = 20 * time.Second
	tmesaBusMaxAge   = 3 * time.Minute
	tmesaBoardTTL    = 20 * time.Second
	tmesaColor       = "#E30613"
)

func tmesaCredentials() (id, key string) {
	return strings.TrimSpace(os.Getenv("TMESA_SIRI_ACCOUNT_ID")),
		strings.TrimSpace(os.Getenv("TMESA_SIRI_ACCOUNT_KEY"))
}

func tmesaEnabled() bool {
	id, key := tmesaCredentials()
	return os.Getenv("ARRIBO_TMESA") == "1" &&
		os.Getenv("ARRIBO_CATALONIA_URBAN") == "1" &&
		id != "" && key != ""
}

func tmesaTerrassaOperatorInfo() operatorInfo {
	info := operatorInfo{
		ID: tmesaTerrassaAgencyID, Name: "TMESA Terrassa", ShortName: "Terrassa",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de TMESA Terrassa via NAP 1175.",
	}
	if tmesaEnabled() {
		info.Tier, info.Method = "measured", "operator_gps"
		info.Source = "Posició GPS i previsions de pas en temps real de TMESA Terrassa (SIRI); recorreguts i horaris oficials GTFS via NAP 1175."
	}
	return info
}

func tmesaLineAttribution() string {
	if tmesaEnabled() {
		return tmesaAttribution + " · Dades GTFS NAP 1175"
	}
	return "TMESA Terrassa · Dades GTFS NAP 1175"
}

type tmesaBus struct {
	id, number string
	line, dest string
	dir        int
	lat, lon   float64
	bearing    float64
	hasBrg     bool
	delayMins  any
	at         time.Time
}

type tmesaFleet struct {
	at    time.Time
	buses []tmesaBus
}

type tmesaStopVisit struct {
	line, dest string
	dir        int
	vehicle    string
	at         time.Time
}

type tmesaBoard struct {
	at     time.Time
	visits []tmesaStopVisit
}

func (b tmesaBoard) when() time.Time { return b.at }

type tmesaClient struct {
	baseURL string
	id, key string
	http    *http.Client
	fleet   atomic.Pointer[tmesaFleet]
	boards  *answers[tmesaBoard]
	fails   pollFailures
	said    sameAnswers
}

var (
	tmesaLive   atomic.Pointer[tmesaClient]
	tmesaSource = webSource{"tmesa:" + tmesaHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 4 << 20}
)

func newTmesaClient(baseURL, id, key string, client *http.Client) *tmesaClient {
	return &tmesaClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		id:      id,
		key:     key,
		http:    client,
		boards:  newAnswers[tmesaBoard](tmesaBoardTTL, 256),
		said:    sameAnswers{need: 2, age: samePlaceAge},
	}
}

func xmlEscapeText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (c *tmesaClient) postXML(ctx context.Context, method, inner string) ([]byte, error) {
	payload := `<?xml version='1.0' encoding='UTF-8'?><Siri version='2.0'><ServiceRequest xmlns='http://www.siri.org.uk/siri' version='2.0'><AccountId>` +
		xmlEscapeText(c.id) + `</AccountId><AccountKey>` + xmlEscapeText(c.key) + `</AccountKey>` +
		inner + `</ServiceRequest></Siri>`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/"+method+"/xml", strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml")
	req.Header.Set("User-Agent", tmesaUserAgent)
	return tmesaSource.ask(c.http, req)
}

type tmesaSiriVM struct {
	Activities []struct {
		RecordedAtTime string `xml:"RecordedAtTime"`
		Journey        struct {
			LineRef         string `xml:"LineRef"`
			DirectionRef    string `xml:"DirectionRef"`
			DestinationName string `xml:"DestinationName"`
			Monitored       string `xml:"Monitored"`
			Location        struct {
				Latitude  string `xml:"Latitude"`
				Longitude string `xml:"Longitude"`
			} `xml:"VehicleLocation"`
			Bearing    string `xml:"Bearing"`
			Delay      string `xml:"Delay"`
			VehicleRef string `xml:"VehicleRef"`
		} `xml:"MonitoredVehicleJourney"`
	} `xml:"ServiceDelivery>VehicleMonitoringDelivery>VehicleActivity"`
}

func tmesaDir(ref string) int {
	switch strings.ToLower(strings.TrimSpace(ref)) {
	case "outbound", "0":
		return 0
	case "inbound", "1":
		return 1
	default:
		return -1
	}
}

func parseTmesaTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, madrid); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func parseTmesaVehicles(body []byte, now time.Time) ([]tmesaBus, error) {
	var doc tmesaSiriVM
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	seen := map[string]int{}
	var out []tmesaBus
	var points []LatLon
	for _, a := range doc.Activities {
		j := a.Journey
		line := strings.TrimSpace(j.LineRef)
		veh := strings.TrimSpace(j.VehicleRef)
		if line == "" || veh == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(j.Monitored), "false") {
			continue
		}
		at, ok := parseTmesaTime(a.RecordedAtTime)
		if !ok || clockAhead(at, now) || now.Sub(at) > tmesaBusMaxAge {
			continue
		}
		lat, e1 := strconv.ParseFloat(strings.TrimSpace(j.Location.Latitude), 64)
		lon, e2 := strconv.ParseFloat(strings.TrimSpace(j.Location.Longitude), 64)
		if e1 != nil || e2 != nil || noPosition(lat, lon) || haversineKm(lat, lon, 41.563, 2.008) > 35 {
			continue
		}
		b := tmesaBus{
			id:     veh,
			number: veh,
			line:   line,
			dest:   strings.TrimSpace(j.DestinationName),
			dir:    tmesaDir(j.DirectionRef),
			lat:    lat,
			lon:    lon,
			at:     at,
		}
		if brg, err := strconv.ParseFloat(strings.TrimSpace(j.Bearing), 64); err == nil && brg >= 0 && brg <= 360 {
			b.bearing, b.hasBrg = brg, true
		}
		if d := (*SiriClient)(nil).parseDurationMinutes(strings.TrimSpace(j.Delay)); !math.IsNaN(d) && d >= -15 && d <= 90 {
			b.delayMins = d
		}
		if prev, dup := seen[veh]; dup {
			if b.at.After(out[prev].at) {
				out[prev] = b
				points[prev] = LatLon{lat, lon}
			}
			continue
		}
		seen[veh] = len(out)
		out = append(out, b)
		points = append(points, LatLon{lat, lon})
	}
	if allAtOnePoint(points, now) {
		return nil, errOnePlace
	}
	return out, nil
}

type tmesaSiriSM struct {
	Visits []struct {
		Journey struct {
			LineRef         string `xml:"LineRef"`
			DirectionRef    string `xml:"DirectionRef"`
			DestinationName string `xml:"DestinationName"`
			VehicleRef      string `xml:"VehicleRef"`
			Call            struct {
				AimedArrival      string `xml:"AimedArrivalTime"`
				ExpectedArrival   string `xml:"ExpectedArrivalTime"`
				ExpectedDeparture string `xml:"ExpectedDepartureTime"`
				AimedDeparture    string `xml:"AimedDepartureTime"`
			} `xml:"MonitoredCall"`
		} `xml:"MonitoredVehicleJourney"`
	} `xml:"ServiceDelivery>StopMonitoringDelivery>MonitoredStopVisit"`
}

func parseTmesaStopVisits(body []byte, now time.Time) ([]tmesaStopVisit, error) {
	var doc tmesaSiriSM
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	var out []tmesaStopVisit
	for _, v := range doc.Visits {
		j := v.Journey
		line := strings.TrimSpace(j.LineRef)
		if line == "" {
			continue
		}
		var at time.Time
		var ok bool
		for _, raw := range []string{j.Call.ExpectedArrival, j.Call.ExpectedDeparture, j.Call.AimedArrival, j.Call.AimedDeparture} {
			if t, good := parseTmesaTime(raw); good {
				at, ok = t, true
				break
			}
		}
		if !ok || at.Before(now.Add(-time.Minute)) || at.After(now.Add(3*time.Hour)) {
			continue
		}
		out = append(out, tmesaStopVisit{
			line:    line,
			dest:    strings.TrimSpace(j.DestinationName),
			dir:     tmesaDir(j.DirectionRef),
			vehicle: strings.TrimSpace(j.VehicleRef),
			at:      at,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

func (c *tmesaClient) poll(ctx context.Context, now time.Time) error {
	body, err := c.postXML(ctx, "vehiclemonitoring", "<VehicleMonitoringRequest></VehicleMonitoringRequest>")
	if err != nil {
		return err
	}
	buses, err := parseTmesaVehicles(body, now)
	if err != nil {
		return err
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("tmesa", said, now) {
		return errSameAnswer
	}
	c.fleet.Store(&tmesaFleet{at: now, buses: buses})
	return nil
}

func (c *tmesaClient) step(ctx context.Context, now time.Time) time.Duration {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := c.poll(rctx, now)
	c.fails.note(ctx, "[TMESA]", err)
	sourcesHealth.note(ctx, srcTmesa, err, now)
	if err != nil {
		return min(tmesaPollEvery<<min(int(c.fails), 5), 10*time.Minute)
	}
	if f := c.fleet.Load(); f != nil && len(f.buses) > 0 {
		fixes := make([]busFix, 0, len(f.buses))
		for _, b := range f.buses {
			fixes = append(fixes, busFix{
				agencyID: tmesaTerrassaAgencyID, line: b.line, vehicle: b.id,
				lat: b.lat, lon: b.lon, at: b.at.Unix(), dir: b.dir,
			})
		}
		followBuses(ctx, fixes)
	}
	return tmesaPollEvery
}

func (c *tmesaClient) live(line, direction string, now time.Time) []feedBus {
	if c == nil {
		return nil
	}
	f := c.fleet.Load()
	if f == nil || now.Sub(f.at) > tmesaBusMaxAge {
		return nil
	}
	op := catalogOp(tmesaTerrassaAgencyID)
	var out []feedBus
	for _, b := range f.buses {
		if (line != "" && !strings.EqualFold(b.line, line)) || now.Sub(b.at) > tmesaBusMaxAge || !onDirection(b.dir, direction) {
			continue
		}
		fb := feedBus{
			agencyID: tmesaTerrassaAgencyID, agencyName: "TMESA Terrassa",
			id: b.id, number: b.number, line: b.line, dest: b.dest, dir: b.dir,
			lat: b.lat, lon: b.lon, bearing: b.bearing, hasBrg: b.hasBrg,
			delayMins: b.delayMins, at: b.at, seen: f.at, unofficial: true,
			source: tmesaSourceName, attribution: tmesaAttribution, color: tmesaColor,
		}
		if way := profileDirection(op, b.line, b.dir); way != nil {
			fb.bearing, fb.hasBrg = ambBearingNearProfile(way, b.lat, b.lon, b.bearing, b.hasBrg), true
		}
		out = append(out, fb)
	}
	return out
}

func tmesaLineBuses(op *rtCatalogOp, code, direction string, now time.Time) ([]any, bool) {
	c := tmesaLive.Load()
	if c == nil {
		return nil, false
	}
	return feedBusesJSON(c.live(code, direction, now), op, nil, now), true
}

func tmesaAllVehicles(now time.Time, box *trainBox) []any {
	c := tmesaLive.Load()
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.live("", "both", now), catalogOp(tmesaTerrassaAgencyID), box, now)
}

func tmesaVehicleCounts(now time.Time) feedVehicleCounts {
	c := tmesaLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.live("", "both", now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}

func tmesaLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	c := tmesaLive.Load()
	if c == nil {
		return nil
	}
	ref := strings.TrimSpace(stop.StopCode)
	if ref == "" {
		ref = strings.TrimSpace(stop.ID)
	}
	if ref == "" {
		return nil
	}
	board, ok := c.boards.get(ctx, ref, now, func() (tmesaBoard, time.Duration, bool) {
		rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		body, err := c.postXML(rctx, "stopmonitoring", "<StopMonitoringRequest><MonitoringRef>"+xmlEscapeText(ref)+"</MonitoringRef></StopMonitoringRequest>")
		if err != nil {
			sourcesHealth.note(ctx, srcTmesa, err, now)
			return tmesaBoard{}, tmesaBoardTTL, false
		}
		visits, err := parseTmesaStopVisits(body, now)
		sourcesHealth.note(ctx, srcTmesa, err, now)
		return tmesaBoard{at: now, visits: visits}, tmesaBoardTTL, err == nil
	})
	if !ok {
		return nil
	}
	var expected []time.Time
	for _, v := range board.visits {
		if !strings.EqualFold(v.line, code) || !onDirection(v.dir, direction) {
			continue
		}
		if v.at.After(now.Add(-30 * time.Second)) {
			expected = append(expected, v.at)
		}
	}
	return forecastBoard(ctx, tmesaTerrassaAgencyID, code, direction, stop, expected, tmesaSourceName, tmesaAttribution, now)
}

func startTmesaPoller() (stop func()) {
	if os.Getenv("ARRIBO_TMESA") != "1" || os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return func() {}
	}
	id, key := tmesaCredentials()
	if id == "" || key == "" {
		log.Printf("[TMESA] ARRIBO_TMESA=1 but TMESA_SIRI_ACCOUNT_ID/TMESA_SIRI_ACCOUNT_KEY empty — off")
		return func() {}
	}
	c := newTmesaClient(tmesaBaseURL, id, key, nodeRequestClient(tmesaHost, srcDataDir(), 15*time.Second))
	tmesaLive.Store(c)
	log.Printf("[TMESA] following SIRI live GPS & stop boards (ARRIBO_TMESA=1)")
	return runPoller("TMESA", 20*time.Second, func(ctx context.Context) time.Duration { return c.step(ctx, time.Now()) },
		func() { tmesaLive.CompareAndSwap(c, nil) })
}
