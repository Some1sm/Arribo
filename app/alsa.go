package main

// ALSA / Alsina Graells Catalunya live GPS from apps.alsa.es/rest/api/rti/
// (regZon=10900: v4/getTimeTable, v9/getDepartures, v9/getItinerary ->
// shapes[].coche latGPS/lonGPS/mat).
//
// Static timetables are loaded from the Generalitat interurban GTFS
// (gencat_bus) and ATM/T-mobilitat urban/Pyrenees GTFS (atm_urban AND-*,
// BAL-*, ARAN-*). The token signing key is supplied exclusively through
// ALSA_TOKEN_SECRET and never committed.
//
// Opt-in with ARRIBO_ALSA=1 (requires ARRIBO_GTFSRT=1, ALSA_TOKEN_SECRET, and
// either ARRIBO_GENCAT_BUS=1 or ARRIBO_CATALONIA_URBAN=1).

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/des"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	alsaHost            = "apps.alsa.es"
	alsaBaseURL         = "https://" + alsaHost + "/rest/api/rti/"
	alsaDefaultRegion   = 10900 // Catalunya
	alsaSourceName      = "alsa_gps"
	alsaAgencyName      = "ALSA (Alsina Graells)"
	alsaAttribution     = "ALSA · Posició GPS en temps real"
	alsaColor           = "#0055A5"
	alsaReqGap          = 2 * time.Second
	alsaTripPollEvery   = 30 * time.Second
	alsaHubPollEvery    = 4 * time.Minute
	alsaCorridorEvery   = 30 * time.Minute
	alsaBusMaxAge       = 3 * time.Minute
	alsaPreDepWindow    = 60 * time.Minute
	alsaPostArrWindow   = 25 * time.Minute
	alsaDefaultTripDur  = 2 * time.Hour
	alsaMaxTripsTracked = 256
	alsaRouteSnapMaxKm  = 4.0
)

type alsaHub struct {
	oriCod, paraCod int
}

type alsaCorridor struct {
	oriCod, desCod int
}

// Primary Catalonia hubs and bidirectional corridors in ALSA regZon=10900.
var alsaCatalunyaHubs = []alsaHub{
	{595, 1},   // Barcelona (Nord)
	{4398, 1},  // Passeig de Gràcia - Barcelona
	{4415, 1},  // Palau Reial - Barcelona
	{7182, 2},  // Barcelona Sants
	{8563, 1},  // Berga
	{8664, 1},  // Gironella
	{8770, 1},  // Puig-reig
	{8787, 1},  // Sallent
	{8541, 1},  // Bagà
	{1495, 1},  // Manresa
	{6887, 1},  // Manresa Pl. Espanya
	{8990, 3},  // Lleida Nova Estació
	{8990, 1},  // Lleida Estació
	{30527, 1}, // Balaguer Estació
	{8819, 3},  // Tàrrega Nova Estació
	{8608, 1},  // Cervera
	{8807, 1},  // Solsona
	{8760, 1},  // Ponts
	{8804, 1},  // Seu d'Urgell
	{9501, 1},  // Andorra
	{8769, 1},  // Puigcerdà
	{8780, 1},  // Ripoll
	{8750, 1},  // Pobla de Segur
	{8834, 1},  // Tremp
	{8810, 1},  // Sort
	{8853, 1},  // Vielha
	{8839, 1},  // Baqueira
}

var alsaCatalunyaCorridors = []alsaCorridor{
	{595, 8563}, {8563, 595}, // Barcelona <-> Berga
	{595, 8990}, {8990, 595}, // Barcelona <-> Lleida
	{595, 9501}, {9501, 595}, // Barcelona <-> Andorra
	{595, 8750}, {8750, 595}, // Barcelona <-> Pobla de Segur
	{595, 8853}, {8853, 595}, // Barcelona <-> Vielha
	{8990, 8853}, {8853, 8990}, // Lleida <-> Vielha
	{8990, 8804}, {8804, 8990}, // Lleida <-> Seu d'Urgell
	{8990, 30527}, {30527, 8990}, // Lleida <-> Balaguer
	{8990, 8819}, {8819, 8990}, // Lleida <-> Tàrrega
	{1495, 8563}, {8563, 1495}, // Manresa <-> Berga
	{8839, 8685}, {8685, 8839}, // Baqueira <-> Les (Val d'Aran)
	{8563, 8780}, {8780, 8563}, // Berga <-> Ripoll
}

func isAlsaSubAgency(subAgency string) bool {
	low := strings.ToLower(strings.TrimSpace(subAgency))
	if low == "" || strings.Contains(low, "cots alsina") {
		return false
	}
	return strings.Contains(low, "alsa") || strings.Contains(low, "alsina graells")
}

func alsaConfigEnv() (secret string, region int, ok bool) {
	secret = strings.TrimSpace(os.Getenv("ALSA_TOKEN_SECRET"))
	if secret == "" {
		return "", 0, false
	}
	region = alsaDefaultRegion
	if raw := strings.TrimSpace(os.Getenv("ALSA_REGION")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			region = n
		}
	}
	return secret, region, true
}

func alsaEnabled() bool {
	_, _, ok := alsaConfigEnv()
	return os.Getenv("ARRIBO_ALSA") == "1" &&
		os.Getenv("ARRIBO_GTFSRT") == "1" &&
		(os.Getenv("ARRIBO_GENCAT_BUS") == "1" || os.Getenv("ARRIBO_CATALONIA_URBAN") == "1") &&
		ok
}

func alsaFollowsLine(agencyID, code string) bool {
	if !alsaEnabled() {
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
			return isAlsaSubAgency(op.Lines[i].SubAgency)
		}
	}
	return false
}

type alsaAuthPayload struct {
	Token     string `json:"token"`
	Date      int    `json:"date"`
	Time      int    `json:"time"`
	Operation int    `json:"operation"`
	Provider  string `json:"provider"`
}

// alsaSignToken computes the DESede/CBC/PKCS5Padding request token using a
// 24-byte zero-padded key (secret + yyyyMMdd + HHmmss) and zero IV.
func alsaSignToken(secret string, now time.Time, op int) (alsaAuthPayload, error) {
	loc := now.In(madrid)
	dateStr := loc.Format("20060102")
	timeStr := loc.Format("150405")
	dateInt, _ := strconv.Atoi(dateStr)
	timeInt, _ := strconv.Atoi(timeStr)

	var key [24]byte
	copy(key[:], []byte(secret+dateStr+timeStr))
	block, err := des.NewTripleDESCipher(key[:])
	if err != nil {
		return alsaAuthPayload{}, err
	}
	plain := []byte(dateStr + timeStr + strconv.Itoa(op))
	pad := des.BlockSize - (len(plain) % des.BlockSize)
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	out := make([]byte, len(padded))
	var iv [des.BlockSize]byte
	cipher.NewCBCEncrypter(block, iv[:]).CryptBlocks(out, padded)

	return alsaAuthPayload{
		Token:     strings.ToUpper(hex.EncodeToString(out)),
		Date:      dateInt,
		Time:      timeInt,
		Operation: op,
		Provider:  "ABAMOBILE",
	}, nil
}

type alsaExpedition struct {
	key      string
	fecha    int
	oriCod   int
	desCod   int
	linCod   string
	exp      string
	linName  string
	destName string
	depAt    time.Time
	arrAt    time.Time
	polledAt time.Time
	failedAt time.Time
	hasBus   bool
	bus      alsaBus
}

type alsaBus struct {
	id, number string
	agencyID   string
	line, dest string
	linName    string
	lat, lon   float64
	at         time.Time
}

type alsaClient struct {
	baseURL   string
	secret    string
	region    int
	http      *http.Client
	hubs      []alsaHub
	corridors []alsaCorridor
	fails     pollFailures

	mu         sync.Mutex
	hubAt      []time.Time
	corridorAt []time.Time
	trips      map[string]*alsaExpedition
}

var (
	alsaLive   atomic.Pointer[alsaClient]
	alsaSource = webSource{"alsa:" + alsaHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newAlsaClient(baseURL, secret string, region int, client *http.Client, hubs []alsaHub, corridors []alsaCorridor) *alsaClient {
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	if region <= 0 {
		region = alsaDefaultRegion
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second, Transport: newTransport(nil), CheckRedirect: safeCheckRedirect}
	}
	return &alsaClient{
		baseURL:    baseURL,
		secret:     secret,
		region:     region,
		http:       client,
		hubs:       hubs,
		corridors:  corridors,
		hubAt:      make([]time.Time, len(hubs)),
		corridorAt: make([]time.Time, len(corridors)),
		trips:      map[string]*alsaExpedition{},
	}
}

func (c *alsaClient) post(ctx context.Context, path string, payload map[string]any, now time.Time) ([]byte, error) {
	op := 100000 + rand.IntN(900000)
	auth, err := alsaSignToken(c.secret, now, op)
	if err != nil {
		return nil, err
	}
	payload["authentication"] = auth
	payload["regZon"] = c.region
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return alsaSource.ask(c.http, req)
}

func parseAlsaDateTime(dateStr, timeStr string, fallback time.Time) (time.Time, int, bool) {
	dateStr = strings.TrimSpace(dateStr)
	timeStr = strings.TrimSpace(timeStr)
	parts := strings.Split(dateStr, "/")
	if len(parts) != 3 {
		return time.Time{}, 0, false
	}
	d, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || y < 2000 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, 0, false
	}
	fecha := y*10000 + m*100 + d
	tp := strings.Split(timeStr, ":")
	if len(tp) < 2 {
		return time.Time{}, fecha, false
	}
	hh, err4 := strconv.Atoi(tp[0])
	mm, err5 := strconv.Atoi(tp[1])
	ss := 0
	if len(tp) >= 3 {
		ss, _ = strconv.Atoi(tp[2])
	}
	if err4 != nil || err5 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return time.Time{}, fecha, false
	}
	return time.Date(y, time.Month(m), d, hh, mm, ss, 0, madrid), fecha, true
}

func (c *alsaClient) registerTrip(t *alsaExpedition, now time.Time) {
	if t.linCod == "" || t.exp == "" || t.oriCod <= 0 || t.desCod <= 0 || t.fecha <= 0 {
		return
	}
	if t.arrAt.IsZero() || !t.arrAt.After(t.depAt) {
		t.arrAt = t.depAt.Add(alsaDefaultTripDur)
	}
	// Only keep trips relevant to the current operating window.
	if now.After(t.arrAt.Add(alsaPostArrWindow)) || t.depAt.After(now.Add(4*time.Hour)) {
		return
	}
	t.key = fmt.Sprintf("%d|%s|%s", t.fecha, t.linCod, t.exp)
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.trips[t.key]; ok {
		if t.arrAt.After(prev.arrAt) {
			prev.arrAt = t.arrAt
		}
		if prev.linName == "" {
			prev.linName = t.linName
		}
		if prev.destName == "" {
			prev.destName = t.destName
		}
		return
	}
	if len(c.trips) >= alsaMaxTripsTracked {
		c.pruneLocked(now)
	}
	if len(c.trips) < alsaMaxTripsTracked {
		c.trips[t.key] = t
	}
}

func (c *alsaClient) pruneLocked(now time.Time) {
	for k, tr := range c.trips {
		if now.After(tr.arrAt.Add(alsaPostArrWindow)) {
			delete(c.trips, k)
		}
	}
}

func (c *alsaClient) pollCorridor(ctx context.Context, corr alsaCorridor, now time.Time) error {
	ymd, _ := strconv.Atoi(now.In(madrid).Format("20060102"))
	body, err := c.post(ctx, "v4/getTimeTable/", map[string]any{
		"oriCod":    corr.oriCod,
		"desCod":    corr.desCod,
		"depDate":   ymd,
		"depST":     0,
		"depET":     2359,
		"registros": 50,
	}, now)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var resp struct {
		Status string          `json:"status"`
		Info   json.RawMessage `json:"info"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return errors.New("unexpected alsa timetable answer")
	}
	if !strings.EqualFold(resp.Status, "ok") {
		return nil
	}
	var rows []struct {
		Tray []struct {
			Orig       string `json:"orig"`
			Dest       string `json:"dest"`
			OriCod     string `json:"oriCod"`
			DesCod     string `json:"desCod"`
			HoraPaso   string `json:"horaPaso"`
			FechaPaso  string `json:"fechaPaso"`
			HoraLlega  string `json:"horaLlega"`
			FechaLlega string `json:"fechaLlega"`
			Linea      string `json:"linea"`
			NomLinea   string `json:"nomLinea"`
			Expedicion string `json:"expedicion"`
		} `json:"tray"`
	}
	if err := json.Unmarshal(resp.Info, &rows); err != nil {
		return nil
	}
	for _, r := range rows {
		for _, leg := range r.Tray {
			ori, _ := strconv.Atoi(strings.TrimSpace(leg.OriCod))
			des, _ := strconv.Atoi(strings.TrimSpace(leg.DesCod))
			depAt, fecha, ok := parseAlsaDateTime(leg.FechaPaso, leg.HoraPaso, now)
			if !ok {
				continue
			}
			arrAt, _, arrOK := parseAlsaDateTime(leg.FechaLlega, leg.HoraLlega, now)
			if !arrOK {
				arrAt = depAt.Add(alsaDefaultTripDur)
			}
			c.registerTrip(&alsaExpedition{
				fecha:    fecha,
				oriCod:   ori,
				desCod:   des,
				linCod:   strings.TrimSpace(leg.Linea),
				exp:      strings.TrimSpace(leg.Expedicion),
				linName:  strings.TrimSpace(leg.NomLinea),
				destName: strings.TrimSpace(leg.Dest),
				depAt:    depAt,
				arrAt:    arrAt,
			}, now)
		}
	}
	return nil
}

func (c *alsaClient) pollHub(ctx context.Context, hub alsaHub, now time.Time) error {
	body, err := c.post(ctx, "v9/getDepartures/", map[string]any{
		"oriCod":    hub.oriCod,
		"paraCod":   hub.paraCod,
		"registros": 20,
		"idioma":    "ca",
	}, now)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var resp struct {
		Status string          `json:"status"`
		Info   json.RawMessage `json:"info"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return errors.New("unexpected alsa departures answer")
	}
	if !strings.EqualFold(resp.Status, "ok") {
		return nil
	}
	var deps []struct {
		Date    string `json:"date"`
		Time    string `json:"time"`
		OriCod  string `json:"oriCod"`
		DestCod string `json:"destCod"`
		Dest    string `json:"dest"`
		LinCod  string `json:"linCod"`
		Lin     string `json:"lin"`
		Expe    string `json:"expe"`
	}
	if err := json.Unmarshal(resp.Info, &deps); err != nil {
		return nil
	}
	for _, d := range deps {
		ori, _ := strconv.Atoi(strings.TrimSpace(d.OriCod))
		if ori <= 0 {
			ori = hub.oriCod
		}
		des, _ := strconv.Atoi(strings.TrimSpace(d.DestCod))
		depAt, fecha, ok := parseAlsaDateTime(d.Date, d.Time, now)
		if !ok {
			continue
		}
		c.registerTrip(&alsaExpedition{
			fecha:    fecha,
			oriCod:   ori,
			desCod:   des,
			linCod:   strings.TrimSpace(d.LinCod),
			exp:      strings.TrimSpace(d.Expe),
			linName:  strings.TrimSpace(d.Lin),
			destName: strings.TrimSpace(d.Dest),
			depAt:    depAt,
			arrAt:    depAt.Add(alsaDefaultTripDur),
		}, now)
	}
	return nil
}

type alsaParsedGPS struct {
	mat      string
	lat, lon float64
	dest     string
}

func parseAlsaItineraryGPS(body []byte) (alsaParsedGPS, bool, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return alsaParsedGPS{}, false, nil
	}
	var resp struct {
		Status string          `json:"status"`
		Info   json.RawMessage `json:"info"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return alsaParsedGPS{}, false, errors.New("unexpected alsa itinerary answer")
	}
	if !strings.EqualFold(resp.Status, "ok") {
		return alsaParsedGPS{}, false, nil
	}
	var info struct {
		Itinerary []struct {
			Nom string `json:"nom"`
		} `json:"itinerary"`
		Shapes []struct {
			Coche *struct {
				Mat    json.RawMessage `json:"mat"`
				LatGPS json.RawMessage `json:"latGPS"`
				LonGPS json.RawMessage `json:"lonGPS"`
			} `json:"coche"`
		} `json:"shapes"`
	}
	if err := json.Unmarshal(resp.Info, &info); err != nil {
		return alsaParsedGPS{}, false, nil
	}
	dest := ""
	if n := len(info.Itinerary); n > 0 {
		dest = strings.TrimSpace(info.Itinerary[n-1].Nom)
	}
	for _, sh := range info.Shapes {
		if sh.Coche == nil {
			continue
		}
		latRaw, err1 := strconv.ParseFloat(parseLocactioStr(sh.Coche.LatGPS), 64)
		lonRaw, err2 := strconv.ParseFloat(parseLocactioStr(sh.Coche.LonGPS), 64)
		if err1 != nil || err2 != nil {
			continue
		}
		lat, lon := valdaranCoordDegrees(latRaw), valdaranCoordDegrees(lonRaw)
		if noPosition(lat, lon) || lat < 40.4 || lat > 42.9 || lon < 0.1 || lon > 3.4 {
			continue
		}
		mat := strings.TrimSpace(parseLocactioStr(sh.Coche.Mat))
		return alsaParsedGPS{mat: mat, lat: lat, lon: lon, dest: dest}, true, nil
	}
	return alsaParsedGPS{}, false, nil
}

func resolveAlsaRoute(linName, destName string, lat, lon float64) (agencyID, code string) {
	query := strings.TrimSpace(linName + " " + destName)
	bestAgency, bestCode := "", ""
	bestScore := -1.0
	for _, ag := range []string{atmUrbanAgencyID, gencatBusAgencyID} {
		op := catalogOp(ag)
		if op == nil {
			continue
		}
		for i := range op.Lines {
			r := op.Lines[i]
			if !isAlsaSubAgency(r.SubAgency) {
				continue
			}
			prof := op.Profiles[r.Code]
			if prof == nil {
				continue
			}
			dist := minDistToProfileKm(prof, lat, lon)
			if dist > alsaRouteSnapMaxKm {
				continue
			}
			nameScore := monbusNameShare(query, r.Name+" "+r.displayCode())
			// Combine spatial proximity (0..1) and name overlap (0..2).
			score := (1.0 - dist/alsaRouteSnapMaxKm) + 2.0*nameScore
			if score > bestScore {
				bestScore = score
				bestAgency = ag
				bestCode = r.Code
			}
		}
	}
	if bestCode != "" {
		return bestAgency, bestCode
	}
	return gencatBusAgencyID, strings.TrimSpace(linName)
}

func (c *alsaClient) pollTrip(ctx context.Context, tr *alsaExpedition, now time.Time) error {
	c.mu.Lock()
	oriCod, desCod, fecha := tr.oriCod, tr.desCod, tr.fecha
	linCod, exp, linName, destName := tr.linCod, tr.exp, tr.linName, tr.destName
	c.mu.Unlock()

	body, err := c.post(ctx, "v9/getItinerary/", map[string]any{
		"oriCod": oriCod,
		"desCod": desCod,
		"fecha":  fecha,
		"idioma": "ca",
		"enlaces": []map[string]string{{
			"desCod": strconv.Itoa(desCod),
			"lin":    linCod,
			"exp":    exp,
		}},
	}, now)
	if err != nil {
		return err
	}
	gps, ok, err := parseAlsaItineraryGPS(body)
	if err != nil {
		return err
	}
	if !ok {
		c.mu.Lock()
		tr.polledAt = now
		c.mu.Unlock()
		return nil
	}
	vehID := gps.mat
	if vehID == "" {
		vehID = linCod + "_" + exp
	}
	dest := destName
	if dest == "" {
		dest = gps.dest
	}
	agencyID, line := resolveAlsaRoute(linName, dest, gps.lat, gps.lon)
	b := alsaBus{
		id:       "ALSA_" + vehID,
		number:   gps.mat,
		agencyID: agencyID,
		line:     line,
		dest:     dest,
		linName:  linName,
		lat:      gps.lat,
		lon:      gps.lon,
		at:       now,
	}
	c.mu.Lock()
	tr.polledAt = now
	tr.hasBus = true
	tr.bus = b
	c.mu.Unlock()
	return nil
}

func (c *alsaClient) nextDueTrip(now time.Time) *alsaExpedition {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	var pick *alsaExpedition
	var pickLast time.Time
	for _, tr := range c.trips {
		if now.Before(tr.depAt.Add(-alsaPreDepWindow)) || now.After(tr.arrAt.Add(alsaPostArrWindow)) {
			continue
		}
		last := tr.polledAt
		if tr.failedAt.After(last) {
			last = tr.failedAt
		}
		if now.Sub(last) < alsaTripPollEvery {
			continue
		}
		if pick == nil || last.Before(pickLast) {
			pick = tr
			pickLast = last
		}
	}
	return pick
}

func (c *alsaClient) nextDueCorridor(now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	best := -1
	for i := range c.corridors {
		if now.Sub(c.corridorAt[i]) < alsaCorridorEvery {
			continue
		}
		if best < 0 || c.corridorAt[i].Before(c.corridorAt[best]) {
			best = i
		}
	}
	return best
}

func (c *alsaClient) nextDueHub(now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	best := -1
	for i := range c.hubs {
		if now.Sub(c.hubAt[i]) < alsaHubPollEvery {
			continue
		}
		if best < 0 || c.hubAt[i].Before(c.hubAt[best]) {
			best = i
		}
	}
	return best
}

func (c *alsaClient) step(ctx context.Context) time.Duration {
	now := time.Now()
	var err error
	if tr := c.nextDueTrip(now); tr != nil {
		if recoverRun("ALSA", func() { err = c.pollTrip(ctx, tr, now) }) {
			err = errRecoveredPanic
		}
		if err != nil {
			c.mu.Lock()
			tr.failedAt = now
			c.mu.Unlock()
		}
		sourcesHealth.note(ctx, srcAlsa, err, now)
		c.fails.note(ctx, "[ALSA]", err)
		return alsaReqGap
	}
	if hi := c.nextDueHub(now); hi >= 0 {
		if recoverRun("ALSA", func() { err = c.pollHub(ctx, c.hubs[hi], now) }) {
			err = errRecoveredPanic
		}
		c.mu.Lock()
		c.hubAt[hi] = now
		c.mu.Unlock()
		sourcesHealth.note(ctx, srcAlsa, err, now)
		c.fails.note(ctx, "[ALSA]", err)
		return alsaReqGap
	}
	if ci := c.nextDueCorridor(now); ci >= 0 {
		if recoverRun("ALSA", func() { err = c.pollCorridor(ctx, c.corridors[ci], now) }) {
			err = errRecoveredPanic
		}
		c.mu.Lock()
		c.corridorAt[ci] = now
		c.mu.Unlock()
		sourcesHealth.note(ctx, srcAlsa, err, now)
		c.fails.note(ctx, "[ALSA]", err)
		return alsaReqGap
	}
	return 5 * time.Second
}

func startAlsaPoller() (stop func()) {
	if !alsaEnabled() {
		return func() {}
	}
	secret, region, _ := alsaConfigEnv()
	c := newAlsaClient(alsaBaseURL, secret, region, nil, alsaCatalunyaHubs, alsaCatalunyaCorridors)
	alsaLive.Store(c)
	log.Printf("[ALSA] following live GPS for regZon=%d from %s (ARRIBO_ALSA=1)", region, alsaHost)
	return runPoller("ALSA", 0, c.step, func() { alsaLive.CompareAndSwap(c, nil) })
}

func (c *alsaClient) freshBuses(now time.Time) []alsaBus {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	byID := map[string]alsaBus{}
	for _, tr := range c.trips {
		if !tr.hasBus || now.Sub(tr.bus.at) > alsaBusMaxAge {
			continue
		}
		if prev, ok := byID[tr.bus.id]; !ok || tr.bus.at.After(prev.at) {
			byID[tr.bus.id] = tr.bus
		}
	}
	out := make([]alsaBus, 0, len(byID))
	for _, b := range byID {
		out = append(out, b)
	}
	return out
}

func alsaToFeedBus(b *alsaBus, op *rtCatalogOp, now time.Time) feedBus {
	dir := inferBusDirection(op, b.agencyID, b.line, b.id, b.lat, b.lon, 0, false, now)
	if dir < 0 && op != nil && op.Profiles[b.line] != nil && b.dest != "" {
		bestDir, bestScore := -1, 0.35
		for i := range op.Profiles[b.line].Directions {
			if sc := monbusNameShare(b.dest, op.Profiles[b.line].Directions[i].Headsign); sc > bestScore {
				bestScore = sc
				bestDir = op.Profiles[b.line].Directions[i].DirectionID
			}
		}
		dir = bestDir
	}
	return feedBus{
		agencyID:    b.agencyID,
		agencyName:  alsaAgencyName,
		id:          b.id,
		number:      b.number,
		line:        b.line,
		dest:        b.dest,
		dir:         dir,
		lat:         b.lat,
		lon:         b.lon,
		at:          b.at,
		unofficial:  true,
		source:      alsaSourceName,
		attribution: alsaAttribution,
		color:       alsaColor,
	}
}

func alsaLineBuses(op *rtCatalogOp, agencyID, code, direction string, now time.Time) ([]any, bool) {
	c := alsaLive.Load()
	if c == nil {
		return nil, false
	}
	buses := c.freshBuses(now)
	var out []any
	for i := range buses {
		b := &buses[i]
		if b.agencyID != agencyID || b.line != code {
			continue
		}
		fb := alsaToFeedBus(b, op, now)
		if fb.dir >= 0 && !onDirection(fb.dir, direction) {
			continue
		}
		out = append(out, fb.toJSON(op, now))
	}
	if len(out) > 0 {
		return out, true
	}
	return nil, alsaFollowsLine(agencyID, code)
}

func alsaAllVehicles(now time.Time, box *trainBox) []any {
	c := alsaLive.Load()
	if c == nil {
		return nil
	}
	buses := c.freshBuses(now)
	out := make([]any, 0, len(buses))
	for i := range buses {
		b := &buses[i]
		if !box.has(b.lat, b.lon) {
			continue
		}
		op := catalogOp(b.agencyID)
		fb := alsaToFeedBus(b, op, now)
		out = append(out, fb.toJSON(op, now))
	}
	return out
}

func alsaVehicleCounts(now time.Time) feedVehicleCounts {
	c := alsaLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.freshBuses(now))
	return feedVehicleCounts{Total: n, LiveGps: n}
}
