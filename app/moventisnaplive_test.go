package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseMovNapStopTimes(t *testing.T) {
	body := []byte(`[
		{"idLinea": 73, "trayectos": {"GIRONA - PALAFRUGELL": [{"minutos": "12 min 30 s", "real": "S"}]}},
		{"idLinea": 431, "trayectos": {"LLORET - BLANES RENFE": [{"minutos": "20 min 39 s", "real": "S"}, {"minutos": "45 min 00 s", "real": "N"}]}}
	]`)
	arr, err := parseMovNapStopTimes(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arr) != 3 {
		t.Fatalf("expected 3 arrivals, got %d", len(arr))
	}
	if arr[0].MovLineID != 73 || !arr[0].RealTime || arr[0].EtaSec != 750 {
		t.Fatalf("unexpected first arrival: %+v", arr[0])
	}
	if arr[1].MovLineID != 431 || !arr[1].RealTime || arr[1].EtaSec != 1239 {
		t.Fatalf("unexpected second arrival: %+v", arr[1])
	}
	if arr[2].MovLineID != 431 || arr[2].RealTime {
		t.Fatalf("unexpected third arrival: %+v", arr[2])
	}

	throttled := []byte(`[{"idLinea": "A", "trayectos": {"A": [{"minutos": "A", "real": "A"}]}}]`)
	if _, err := parseMovNapStopTimes(throttled); err != errMovThrottled {
		t.Fatalf("expected errMovThrottled, got %v", err)
	}
}

func TestMovNapPickHubsAndEstimate(t *testing.T) {
	op := &rtCatalogOp{
		AgencyID: movSarfaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"73"}, Code: "1", Name: "Aeroport BCN - Costa Brava Centre", Color: "#FF6B00", TextColor: "#FFFFFF"},
			{RouteIDs: []string{"342"}, Code: "44", Name: "E3 Girona - Palamós", Color: "#7CBA07", TextColor: "#FFFFFF"},
		},
		Profiles: map[string]*rtLineProfile{
			"1": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
			"44": {
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Palafrugell",
					Stops: []rtLineStop{
						{ID: "10001", Name: "Girona Estació", Lat: 41.979, Lon: 2.817},
						{ID: "10545", Name: "Palamós Centre", Lat: 41.848, Lon: 3.129},
						{ID: "10999", Name: "Palafrugell", Lat: 41.917, Lon: 3.163},
					},
				}},
			},
		},
	}

	byID, byCode := movNapLineMaps(op)
	if byID[73] != "1" || byCode["44"] != 342 {
		t.Fatalf("unexpected line maps: byID=%v byCode=%v", byID, byCode)
	}

	hubs := movNapPickHubStops(movSarfaAgencyID, op, 12)
	if len(hubs) != 1 || hubs[0].stopID != "10545" {
		t.Fatalf("expected 1 hub stop 10545 covering both routes, got %+v", hubs)
	}

	now := time.Now()
	obs := map[string]movNapHubObs{
		"10545": {
			stopID: "10545",
			at:     now.Add(-30 * time.Second),
			arrivals: []movNapArrival{
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 600, RealTime: true},
				{MovLineID: 73, Headsign: "Palafrugell", EtaSec: 1200, RealTime: false},
			},
		},
	}
	cfg := movNapLiveCfgs[movSarfaAgencyID]
	buses := movNapEstimateLineBuses(cfg, op.Lines[0], 73, op.Profiles["1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Sarfa bus, got %d", len(buses))
	}
	if buses[0].Str("agencyId") != movSarfaAgencyID || buses[0].Str("lineRef") != "moventis_sarfa:1" {
		t.Fatalf("unexpected bus identity: agencyId=%q lineRef=%q", buses[0].Str("agencyId"), buses[0].Str("lineRef"))
	}
	if buses[0].Str("positionSource") != "moventis_sarfa_predictions" {
		t.Fatalf("unexpected positionSource: %q", buses[0].Str("positionSource"))
	}
}

func TestMovMaresmeExtraLinesExpanded(t *testing.T) {
	seen := map[int]bool{}
	for _, id := range movMaresmeExtraLines {
		seen[id] = true
	}
	for _, want := range []int{49, 70, 266, 335, 603, 623} {
		if !seen[want] {
			t.Fatalf("expected Maresme line ID %d in movMaresmeExtraLines", want)
		}
	}
}

type movNapRoundTripFunc func(*http.Request) (*http.Response, error)

func (f movNapRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestMovNapLleidaStaticLineMapping(t *testing.T) {
	if !isMovNapLiveAgency(movLleidaAgencyID) {
		t.Fatalf("expected %s to be registered in movNapLiveCfgs", movLleidaAgencyID)
	}
	for _, agID := range movNapLiveOrder {
		if agID == movLleidaAgencyID {
			t.Fatalf("expected %s to stay outside regional movNapLiveOrder", movLleidaAgencyID)
		}
	}
	cfg := movNapLiveCfgs[movLleidaAgencyID]
	byID, byCode := movNapCfgLineMaps(cfg, nil)
	if len(byID) != len(lleidaMovLineID) || len(byCode) != len(lleidaMovLineID) {
		t.Fatalf("expected %d static line mappings, got byID=%d byCode=%d", len(lleidaMovLineID), len(byID), len(byCode))
	}
	if byCode["1"] != 129 || byID[129] != "1" || byCode["N1"] != 717 || byID[717] != "N1" {
		t.Fatalf("unexpected static Lleida line maps: byID=%v byCode=%v", byID, byCode)
	}
}

func TestMovNapLleidaLiveDeparturesSourceTag(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	origHTTP := movHTTP
	origLive := movLive.Load()
	movLive.Store(nil)
	rtCatalog.Delete(movLleidaAgencyID)
	movNapStopCache.mu.Lock()
	origEntries := movNapStopCache.entries
	origUntil := movNapStopCache.until
	movNapStopCache.entries = map[string]movNapStopCacheEntry{}
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	t.Cleanup(func() {
		movHTTP = origHTTP
		movLive.Store(origLive)
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = origEntries
		movNapStopCache.until = origUntil
		movNapStopCache.mu.Unlock()
	})

	movHTTP = &http.Client{
		Transport: movNapRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(`[
					{"idLinea": 129, "trayectos": {"ESTACIO": [{"minutos": "4 min 00 s", "real": "S"}]}}
				]`)),
			}, nil
		}),
	}

	stop := rtLineStop{ID: "10380", Name: "Universitat", Lat: 41.615, Lon: 0.623}
	res := movNapLiveDepartures(context.Background(), movLleidaAgencyID, stop, "1", "0", time.Now())
	if res == nil {
		t.Fatal("expected live Lleida departures even before rtCatalog is loaded")
	}
	if got := res.Str("source"); got != "moventis_lleida_unofficial" {
		t.Fatalf("source = %q, want moventis_lleida_unofficial", got)
	}
	if got := res.Str("attribution"); got != lleidaAttribution {
		t.Fatalf("attribution = %q, want %q", got, lleidaAttribution)
	}
	deps, _ := res.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("expected 1 departure, got %d", len(deps))
	}
	dep, _ := deps[0].(*Obj)
	if got := dep.Str("delaySource"); got != "moventis_lleida_unofficial" {
		t.Fatalf("delaySource = %q, want moventis_lleida_unofficial", got)
	}
}

func TestFetchMovNapStopTimes429Backoff(t *testing.T) {
	origHTTP := movHTTP
	origLive := movLive.Load()
	movNapStopCache.mu.Lock()
	origEntries := movNapStopCache.entries
	origUntil := movNapStopCache.until
	movNapStopCache.mu.Unlock()
	t.Cleanup(func() {
		movHTTP = origHTTP
		movLive.Store(origLive)
		movNapStopCache.mu.Lock()
		movNapStopCache.entries = origEntries
		movNapStopCache.until = origUntil
		movNapStopCache.mu.Unlock()
	})

	cases := []struct {
		name       string
		retryAfter string
		wantWait   time.Duration
	}{
		{name: "below min clamped", retryAfter: "5", wantWait: movBackoffMin},
		{name: "within bounds", retryAfter: "120", wantWait: 120 * time.Second},
		{name: "above max clamped", retryAfter: "9999", wantWait: movBackoffMax},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			movLive.Store(nil)
			movNapStopCache.mu.Lock()
			movNapStopCache.entries = map[string]movNapStopCacheEntry{}
			movNapStopCache.until = time.Time{}
			movNapStopCache.mu.Unlock()

			poller := &movPoller{}
			movHTTP = &http.Client{
				Transport: movNapRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					// Simulate movLive becoming active while fallback request is in flight
					// so we can assert movLiveBackoff(wait) is called.
					movLive.Store(poller)
					h := make(http.Header)
					h.Set("Retry-After", tc.retryAfter)
					return &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Header:     h,
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				}),
			}

			before := time.Now()
			_, _, ok := fetchMovNapStopTimes(context.Background(), "10380", 129, false, before)
			if ok {
				t.Fatal("expected fetchMovNapStopTimes to fail on HTTP 429")
			}

			movNapStopCache.mu.Lock()
			gotCacheUntil := movNapStopCache.until
			movNapStopCache.mu.Unlock()

			wantMin := before.Add(tc.wantWait - 2*time.Second)
			wantMax := time.Now().Add(tc.wantWait + 2*time.Second)
			if gotCacheUntil.Before(wantMin) || gotCacheUntil.After(wantMax) {
				t.Fatalf("cache until = %v, want within [%v, %v]", gotCacheUntil, wantMin, wantMax)
			}

			poller.mu.Lock()
			gotPollerUntil := poller.until
			gotPollerThrottled := poller.throttledUntil
			poller.mu.Unlock()
			if gotPollerUntil.Before(wantMin) || gotPollerUntil.After(wantMax) {
				t.Fatalf("movLiveBackoff until = %v, want within [%v, %v]", gotPollerUntil, wantMin, wantMax)
			}
			if gotPollerThrottled.Before(wantMin) || gotPollerThrottled.After(wantMax) {
				t.Fatalf("movLiveBackoff throttledUntil = %v, want within [%v, %v]", gotPollerThrottled, wantMin, wantMax)
			}
		})
	}
}
