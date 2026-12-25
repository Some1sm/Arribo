package main

// Val d'Aran (ALSA) live stop arrival estimations from
// POST https://apps.alsa.es/gdws/api/rti/ (authenticate, getAllStops,
// getEstimations). Static timetables are in cataloniaurban.go (atm_urban
// ARAN-* lines).
//
// Credentials are supplied exclusively through VALDARAN_RTI_AUTH ("user:pass",
// plus optional VALDARAN_RTI_DOMAIN, default 1) and never committed.
// Opt-in with ARRIBO_VALDARAN=1 (requires ARRIBO_CATALONIA_URBAN=1 and
// VALDARAN_RTI_AUTH).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	valdaranHost        = "apps.alsa.es"
	valdaranBaseURL     = "https://" + valdaranHost + "/gdws/api/rti/"
	valdaranAttribution = "Val d'Aran (ALSA) · Previsions en temps real"
	valdaranSourceName  = "valdaran_rti"
	valdaranSessionTTL  = 30 * time.Minute
	valdaranStopsAge    = 6 * time.Hour
	valdaranBoardTTL    = 20 * time.Second
	valdaranMaxSnapKm   = 0.25
	valdaranMaxMinutes  = 180
)

func valdaranAuthConfig() (user, pass string, domain int, ok bool) {
	u, p, has := splitBasicAuthEnv("VALDARAN_RTI_AUTH")
	if !has {
		return "", "", 0, false
	}
	dom := 1
	if raw := strings.TrimSpace(os.Getenv("VALDARAN_RTI_DOMAIN")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			dom = n
		}
	}
	return u, p, dom, true
}

func valdaranEnabled() bool {
	_, _, _, ok := valdaranAuthConfig()
	return os.Getenv("ARRIBO_VALDARAN") == "1" &&
		os.Getenv("ARRIBO_CATALONIA_URBAN") == "1" && ok
}

func valdaranBoardFollows(agencyID, code string) bool {
	return agencyID == atmUrbanAgencyID && strings.HasPrefix(code, "ARAN-") && valdaranEnabled()
}

type valdaranStop struct {
	ID   int
	Name string
	Lat  float64 // degrees
	Lon  float64 // degrees
}

type valdaranEstimation struct {
	Line string
	Dest string
	Mins int
}

type valdaranBoard struct {
	at   time.Time
	ests []valdaranEstimation
}

func (b valdaranBoard) when() time.Time { return b.at }

type valdaranClient struct {
	baseURL    string
	user, pass string
	domain     int
	http       *http.Client
	boards     *answers[valdaranBoard]

	mu         sync.Mutex
	sessionKey string
	sessionAt  time.Time
	stops      []valdaranStop
	stopsAt    time.Time
}

var (
	valdaranLive   atomic.Pointer[valdaranClient]
	valdaranSource = webSource{"valdaran:" + valdaranHost, upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 2 << 20}
)

func newValdaranClient(baseURL, user, pass string, domain int, client *http.Client) *valdaranClient {
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	if domain <= 0 {
		domain = 1
	}
	return &valdaranClient{
		baseURL: baseURL,
		user:    user,
		pass:    pass,
		domain:  domain,
		http:    client,
		boards:  newAnswers[valdaranBoard](valdaranBoardTTL, 128),
	}
}

func (c *valdaranClient) postJSON(ctx context.Context, method string, payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+method, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return valdaranSource.ask(c.http, req)
}

func (c *valdaranClient) ensureSession(ctx context.Context, now time.Time, force bool) (string, error) {
	c.mu.Lock()
	if !force && c.sessionKey != "" && now.Sub(c.sessionAt) < valdaranSessionTTL {
		sk := c.sessionKey
		c.mu.Unlock()
		return sk, nil
	}
	c.mu.Unlock()

	body, err := c.postJSON(ctx, "authenticate", map[string]any{
		"username": c.user,
		"password": base64.StdEncoding.EncodeToString([]byte(c.pass)),
		"domain":   c.domain,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		ErrorID    int    `json:"errorId"`
		SessionKey string `json:"sessionKey"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", errors.New("unexpected authenticate answer")
	}
	if resp.ErrorID != 0 || strings.TrimSpace(resp.SessionKey) == "" {
		return "", errors.New("valdaran authentication failed")
	}
	sk := strings.TrimSpace(resp.SessionKey)
	c.mu.Lock()
	c.sessionKey = sk
	c.sessionAt = now
	c.mu.Unlock()
	return sk, nil
}

func valdaranCoordDegrees(v float64) float64 {
	// The RTI API returns coordinates in radians (~0.74 rad lat, ~0.016 rad lon);
	// if degrees are ever returned directly, pass them through unchanged.
	if math.Abs(v) < 2.0 {
		return v * 180.0 / math.Pi
	}
	return v
}

func (c *valdaranClient) ensureStops(ctx context.Context, now time.Time) ([]valdaranStop, error) {
	c.mu.Lock()
	if len(c.stops) > 0 && now.Sub(c.stopsAt) < valdaranStopsAge {
		out := c.stops
		c.mu.Unlock()
		return out, nil
	}
	c.mu.Unlock()

	sk, err := c.ensureSession(ctx, now, false)
	if err != nil {
		return nil, err
	}
	body, err := c.postJSON(ctx, "getAllStops", map[string]any{"sessionKey": sk})
	if err != nil {
		return nil, err
	}
	var resp struct {
		ErrorID int `json:"errorId"`
		Stops   []struct {
			ID   int     `json:"id"`
			Name string  `json:"name"`
			Lat  float64 `json:"latitude"`
			Lon  float64 `json:"longitude"`
		} `json:"stops"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("unexpected getAllStops answer")
	}
	if resp.ErrorID != 0 {
		sk, err = c.ensureSession(ctx, now, true)
		if err != nil {
			return nil, err
		}
		body, err = c.postJSON(ctx, "getAllStops", map[string]any{"sessionKey": sk})
		if err != nil {
			return nil, err
		}
		resp.Stops = nil
		if err := json.Unmarshal(body, &resp); err != nil || resp.ErrorID != 0 {
			return nil, errors.New("valdaran getAllStops failed")
		}
	}
	out := make([]valdaranStop, 0, len(resp.Stops))
	for _, s := range resp.Stops {
		lat, lon := valdaranCoordDegrees(s.Lat), valdaranCoordDegrees(s.Lon)
		if s.ID <= 0 || noPosition(lat, lon) {
			continue
		}
		out = append(out, valdaranStop{ID: s.ID, Name: strings.TrimSpace(s.Name), Lat: lat, Lon: lon})
	}
	c.mu.Lock()
	c.stops = out
	c.stopsAt = now
	c.mu.Unlock()
	return out, nil
}

func (c *valdaranClient) matchStopID(ctx context.Context, stop rtLineStop, now time.Time) (int, bool) {
	stops, err := c.ensureStops(ctx, now)
	if err != nil || len(stops) == 0 {
		return 0, false
	}
	bestID := 0
	bestScore := valdaranMaxSnapKm
	for _, s := range stops {
		km := haversineKm(stop.Lat, stop.Lon, s.Lat, s.Lon)
		if km > valdaranMaxSnapKm {
			continue
		}
		score := km
		if monbusNameShare(stop.Name, s.Name) >= 0.5 {
			score *= 0.5
		}
		if score < bestScore {
			bestScore = score
			bestID = s.ID
		}
	}
	return bestID, bestID > 0
}

func parseValdaranEstimations(body []byte) ([]valdaranEstimation, int, error) {
	var resp struct {
		ErrorID     int `json:"errorId"`
		Estimations []struct {
			Name        string          `json:"name"`
			Destination string          `json:"destinationName"`
			ArrivalTime json.RawMessage `json:"arrivalTime"`
		} `json:"estimations"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, -1, errors.New("unexpected getEstimations answer")
	}
	if resp.ErrorID != 0 {
		return nil, resp.ErrorID, nil
	}
	out := make([]valdaranEstimation, 0, len(resp.Estimations))
	for _, e := range resp.Estimations {
		raw := parseLocactioStr(e.ArrivalTime)
		mins, err := strconv.Atoi(raw)
		if err != nil || mins > valdaranMaxMinutes {
			continue
		}
		if mins < 0 {
			mins = 0
		}
		out = append(out, valdaranEstimation{
			Line: strings.TrimSpace(e.Name),
			Dest: strings.TrimSpace(e.Destination),
			Mins: mins,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Mins < out[j].Mins })
	return out, 0, nil
}

func (c *valdaranClient) estimations(ctx context.Context, stopID int, now time.Time) ([]valdaranEstimation, error) {
	sk, err := c.ensureSession(ctx, now, false)
	if err != nil {
		return nil, err
	}
	reqBody := func(key string) map[string]any {
		return map[string]any{"domain": c.domain, "post": stopID, "itinerary": false, "sessionKey": key}
	}
	body, err := c.postJSON(ctx, "getEstimations", reqBody(sk))
	if err != nil {
		return nil, err
	}
	ests, code, err := parseValdaranEstimations(body)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		sk, err = c.ensureSession(ctx, now, true)
		if err != nil {
			return nil, err
		}
		body, err = c.postJSON(ctx, "getEstimations", reqBody(sk))
		if err != nil {
			return nil, err
		}
		ests, code, err = parseValdaranEstimations(body)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, errors.New("valdaran getEstimations error")
		}
	}
	return ests, nil
}

func valdaranLiveDepartures(ctx context.Context, stop rtLineStop, code, direction string, now time.Time) *Obj {
	c := valdaranLive.Load()
	if c == nil || !valdaranBoardFollows(atmUrbanAgencyID, code) {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	stopID, ok := c.matchStopID(rctx, stop, now)
	if !ok {
		return nil
	}
	board, ok := c.boards.get(ctx, strconv.Itoa(stopID), now, func() (valdaranBoard, time.Duration, bool) {
		ests, err := c.estimations(rctx, stopID, now)
		sourcesHealth.note(ctx, srcValdaran, err, now)
		return valdaranBoard{at: now, ests: ests}, valdaranBoardTTL, err == nil
	})
	if !ok || len(board.ests) == 0 {
		return nil
	}
	expected := make([]time.Time, 0, len(board.ests))
	for _, e := range board.ests {
		expected = append(expected, now.Add(time.Duration(e.Mins)*time.Minute))
	}
	return forecastBoard(ctx, atmUrbanAgencyID, code, direction, stop, expected, valdaranSourceName, valdaranAttribution, now)
}

func startValdaranFeed() (stop func()) {
	if os.Getenv("ARRIBO_VALDARAN") != "1" || os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return func() {}
	}
	user, pass, domain, ok := valdaranAuthConfig()
	if !ok {
		log.Printf("[Valdaran] ARRIBO_VALDARAN=1 but VALDARAN_RTI_AUTH is empty or invalid — off")
		return func() {}
	}
	c := newValdaranClient(valdaranBaseURL, user, pass, domain, nodeRequestClient(valdaranHost, srcDataDir(), 15*time.Second))
	valdaranLive.Store(c)
	log.Printf("[Valdaran] serving live stop estimations on demand (ARRIBO_VALDARAN=1, domain=%d)", domain)
	return func() { valdaranLive.CompareAndSwap(c, nil) }
}
