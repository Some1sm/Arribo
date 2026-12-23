package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseMovAlertsDedupAndMatch(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 0, 0, 0, madrid)
	body := []byte(`[
		{"nid":"170166","TITLE_INCIDENCIA":"BADALONA. Tall carrer Francesc Layret (obres).","RESUMEN_INCIDENCIA":"<p>Desviament provisional</p>","CODE_LINEA":"C-10","ENDATE":"2026-12-31 12:30:00"},
		{"nid":"170166","TITLE_INCIDENCIA":"BADALONA. Tall carrer Francesc Layret (obres).","RESUMEN_INCIDENCIA":"<p>Desviament provisional</p>","CODE_LINEA":"C-10","ENDATE":"2026-12-31 12:30:00"},
		{"nid":"170166","TITLE_INCIDENCIA":"BADALONA. Tall carrer Francesc Layret (obres).","RESUMEN_INCIDENCIA":"<p>Desviament provisional</p>","CODE_LINEA":"N-80","ENDATE":"2026-12-31 12:30:00"},
		{"nid":"100001","TITLE_INCIDENCIA":"Expired alert","RESUMEN_INCIDENCIA":"Old","CODE_LINEA":"C-10","ENDATE":"2025-01-01 00:00:00"}
	]`)
	alerts, err := parseMovAlerts(body, now)
	if err != nil {
		t.Fatalf("parseMovAlerts: %v", err)
	}
	if len(alerts) != 1 {
		t.Fatalf("expected 1 active deduplicated alert, got %d: %+v", len(alerts), alerts)
	}
	a := alerts[0]
	if a.Cause != "CONSTRUCTION" || a.Effect != "DETOUR" {
		t.Errorf("cause/effect = %s/%s", a.Cause, a.Effect)
	}
	if a.Description != "Desviament provisional" {
		t.Errorf("HTML not stripped: %q", a.Description)
	}
	if len(a.Lines) != 2 || a.Lines[0] != "C-10" || a.Lines[1] != "N-80" {
		t.Errorf("lines = %v", a.Lines)
	}

	movAlertsLive.Store(&alerts)
	t.Cleanup(func() { movAlertsLive.Store(nil) })

	if got := listedAlerts(moventisAlertsFor, "moventis", "c10", now); len(got) != 1 {
		t.Fatalf("expected C-10 match, got %d", len(got))
	}
	if got := listedAlerts(moventisAlertsFor, "moventis", "e11.1", now); len(got) != 0 {
		t.Fatalf("unexpected match for e11.1: %d", len(got))
	}
	if got := listedAlerts(moventisAlertsFor, "renfe_rodalies", "R1", now); len(got) != 0 {
		t.Fatalf("unexpected match for renfe_rodalies: %d", len(got))
	}
}

func TestMovAlertsBodyAndRecovery(t *testing.T) {
	prevAlerts := movAlertsLive.Load()
	movAlertsLive.Store(nil)
	t.Cleanup(func() { movAlertsLive.Store(prevAlerts) })

	// Malformed JSON must leave movAlertsLive nil and keep lastErr intact.
	lastErr := "HTTP 503"
	movAlertsBody([]byte(`not-json`), &lastErr)
	if movAlertsLive.Load() != nil {
		t.Fatalf("expected movAlertsLive to stay nil on invalid JSON")
	}
	if lastErr != "HTTP 503" {
		t.Fatalf("expected lastErr to stay set on invalid JSON, got %q", lastErr)
	}

	// Valid JSON stores parsed alerts and clears lastErr on recovery.
	futureEnd := time.Now().Add(24 * time.Hour).In(madrid).Format("2006-01-02 15:04:05")
	valid := []byte(`[{"nid":"9001","TITLE_INCIDENCIA":"Desviament C-10","RESUMEN_INCIDENCIA":"Parada anul·lada","CODE_LINEA":"C-10","ENDATE":"` + futureEnd + `"}]`)
	movAlertsBody(valid, &lastErr)
	if lastErr != "" {
		t.Fatalf("expected lastErr to clear on recovery, got %q", lastErr)
	}
	stored := movAlertsLive.Load()
	if stored == nil || len(*stored) != 1 || (*stored)[0].ID != "moventis:9001" {
		t.Fatalf("unexpected stored alerts: %+v", stored)
	}

	// Subsequent clean body when lastErr is already empty still updates movAlertsLive.
	movAlertsBody([]byte(`[]`), &lastErr)
	if lastErr != "" {
		t.Fatalf("expected lastErr to remain empty, got %q", lastErr)
	}
	stored = movAlertsLive.Load()
	if stored == nil || len(*stored) != 0 {
		t.Fatalf("expected empty alerts slice, got %+v", stored)
	}
}

func TestMovLiveBackoff(t *testing.T) {
	prevLive := movLive.Load()
	t.Cleanup(func() { movLive.Store(prevLive) })

	// Nil movLive must be a safe no-op.
	movLive.Store(nil)
	movLiveBackoff(2 * time.Minute)

	// Advances both until and throttledUntil when earlier.
	p := &movPoller{minGap: movMinGap}
	movLive.Store(p)
	before := time.Now()
	movLiveBackoff(2 * time.Minute)
	if p.until.Before(before.Add(2*time.Minute)) || p.throttledUntil.Before(before.Add(2*time.Minute)) {
		t.Fatalf("movLiveBackoff did not advance deadlines: until=%v throttledUntil=%v", p.until, p.throttledUntil)
	}

	// Must not shrink already-later deadlines (test both independently).
	laterUntil := time.Now().Add(8 * time.Minute)
	earlierThrottled := time.Now().Add(10 * time.Second)
	p.until = laterUntil
	p.throttledUntil = earlierThrottled
	before2 := time.Now()
	movLiveBackoff(3 * time.Minute)
	if !p.until.Equal(laterUntil) {
		t.Fatalf("movLiveBackoff shrank later until: got %v want %v", p.until, laterUntil)
	}
	if p.throttledUntil.Before(before2.Add(3 * time.Minute)) {
		t.Fatalf("movLiveBackoff did not advance earlier throttledUntil: %v", p.throttledUntil)
	}

	laterThrottled := time.Now().Add(9 * time.Minute)
	p.until = time.Now().Add(10 * time.Second)
	p.throttledUntil = laterThrottled
	before3 := time.Now()
	movLiveBackoff(3 * time.Minute)
	if p.until.Before(before3.Add(3 * time.Minute)) {
		t.Fatalf("movLiveBackoff did not advance earlier until: %v", p.until)
	}
	if !p.throttledUntil.Equal(laterThrottled) {
		t.Fatalf("movLiveBackoff shrank later throttledUntil: got %v want %v", p.throttledUntil, laterThrottled)
	}
}

func TestParseMovAlertsStrikeAndFeaturedPromotion(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 0, 0, 0, madrid)
	body := []byte(`[
		{"nid":"   ","TITLE_INCIDENCIA":"Missing NID","RESUMEN_INCIDENCIA":"Skip me","CODE_LINEA":"C-10"},
		{"nid":"200001","TITLE_INCIDENCIA":"   ","RESUMEN_INCIDENCIA":"<p> </p>","CODE_LINEA":"C-10"},
		{"nid":"200002","destacada":"0","TITLE_INCIDENCIA":"Vaga general al transport","RESUMEN_INCIDENCIA":"Serveis mínims","CODE_LINEA":"C-10","ENDATE":"2026-12-31 23:59:00"},
		{"nid":"200002","destacada":"1","TITLE_INCIDENCIA":"Vaga general al transport","RESUMEN_INCIDENCIA":"Serveis mínims","CODE_LINEA":"C-20","ENDATE":"2026-12-31 23:59:00"},
		{"nid":"200003","destacada":"0","TITLE_INCIDENCIA":"Aviso de huelga","RESUMEN_INCIDENCIA":"Reducción de expediciones","CODE_LINEA":"C-30","ENDATE":"2026-12-31 23:59:00"}
	]`)
	alerts, err := parseMovAlerts(body, now)
	if err != nil {
		t.Fatalf("parseMovAlerts: %v", err)
	}
	if len(alerts) != 2 {
		t.Fatalf("expected 2 strike alerts, got %d: %+v", len(alerts), alerts)
	}
	if alerts[0].ID != "moventis:200002" || !alerts[0].Featured {
		t.Errorf("duplicate NID did not promote Featured=true: %+v", alerts[0])
	}
	if alerts[0].Cause != "STRIKE" || alerts[0].Effect != "REDUCED_SERVICE" {
		t.Errorf("vaga cause/effect = %s/%s, want STRIKE/REDUCED_SERVICE", alerts[0].Cause, alerts[0].Effect)
	}
	if len(alerts[0].Lines) != 2 || alerts[0].Lines[0] != "C-10" || alerts[0].Lines[1] != "C-20" {
		t.Errorf("vaga lines = %v, want [C-10 C-20]", alerts[0].Lines)
	}
	if alerts[1].ID != "moventis:200003" || alerts[1].Cause != "STRIKE" || alerts[1].Effect != "REDUCED_SERVICE" {
		t.Errorf("huelga alert = %+v, want STRIKE/REDUCED_SERVICE", alerts[1])
	}

	// moventisAlertsFor skips expired alerts already stored in movAlertsLive.
	prevAlerts := movAlertsLive.Load()
	t.Cleanup(func() { movAlertsLive.Store(prevAlerts) })
	stored := []railAlert{
		{
			ID:       "moventis:expired",
			AgencyID: movAgencyID,
			Header:   "Old alert",
			Lines:    []string{"C-10"},
			Periods:  []TimeRange{{End: uint64(now.Add(-time.Hour).Unix())}},
		},
	}
	movAlertsLive.Store(&stored)
	if got := listedAlerts(moventisAlertsFor, "moventis", "C-10", now); len(got) != 0 {
		t.Fatalf("expected expired stored alert to be filtered out, got %d", len(got))
	}
}

func TestPollMovAlertsDirectDefaultsErrorsAndStatus(t *testing.T) {
	prevHTTP := movHTTP
	prevLive := movLive.Swap(nil)
	prevAlerts := movAlertsLive.Load()
	movAlertsLive.Store(nil)
	t.Cleanup(func() {
		movHTTP = prevHTTP
		movLive.Store(prevLive)
		movAlertsLive.Store(prevAlerts)
		upstreamGuard.recordSuccess("moventis_alerts:" + upstreamHostKey(movBase))
	})

	// 1. Default parameter fallbacks (guard == nil, client == nil, baseURL == "")
	// intercepted offline via stubbed movHTTP transport.
	var defaultHits atomic.Int32
	movHTTP = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			defaultHits.Add(1)
			if req.URL.String() != movBase+movAlertsPath {
				return nil, errors.New("unexpected URL: " + req.URL.String())
			}
			return makeJSONResponse(http.StatusOK, `[]`), nil
		}),
	}
	var lastErr string
	wait := pollMovAlertsDirect(context.Background(), nil, nil, "", &lastErr)
	if wait != movAlertsGap || defaultHits.Load() != 1 {
		t.Fatalf("default fallback: wait=%v hits=%d, want %v and 1", wait, defaultHits.Load(), movAlertsGap)
	}
	if stored := movAlertsLive.Load(); stored == nil || len(*stored) != 0 {
		t.Fatalf("expected empty alerts published on 200 OK, got %+v", stored)
	}

	// 2. Invalid baseURL fails http.NewRequestWithContext and returns movAlertsGap.
	guard := &upstreamBackoff{entries: map[string]*upstreamBackoffEntry{}}
	if w := pollMovAlertsDirect(context.Background(), guard, movHTTP, "://bad-url", &lastErr); w != movAlertsGap {
		t.Fatalf("invalid baseURL wait = %v, want %v", w, movAlertsGap)
	}

	// 3. Transport error deduplication against lastErr.
	errClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp: connection refused")
		}),
	}
	lastErr = ""
	if w := pollMovAlertsDirect(context.Background(), guard, errClient, "http://127.0.0.1:1", &lastErr); w != movAlertsGap {
		t.Fatalf("transport error wait = %v, want %v", w, movAlertsGap)
	}
	if lastErr != "dial tcp: connection refused" {
		t.Fatalf("lastErr after first transport error = %q", lastErr)
	}
	// Repeating the same error keeps lastErr identical without clearing it.
	if w := pollMovAlertsDirect(context.Background(), guard, errClient, "http://127.0.0.1:1", &lastErr); w != movAlertsGap {
		t.Fatalf("repeated transport error wait = %v, want %v", w, movAlertsGap)
	}
	if lastErr != "dial tcp: connection refused" {
		t.Fatalf("lastErr after repeated transport error = %q", lastErr)
	}

	// 4. Non-200 non-retryable HTTP status (e.g. 404) returns movAlertsGap and does not publish.
	movAlertsLive.Store(nil)
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv404.Close()
	if w := pollMovAlertsDirect(context.Background(), guard, srv404.Client(), srv404.URL, &lastErr); w != movAlertsGap {
		t.Fatalf("404 wait = %v, want %v", w, movAlertsGap)
	}
	if movAlertsLive.Load() != nil {
		t.Fatalf("expected movAlertsLive to stay nil on 404")
	}
}

func TestStartMovAlertsPollerThrottledErrorDedupAndPublish(t *testing.T) {
	prevLive := movLive.Load()
	prevAlerts := movAlertsLive.Load()
	prevGap := movAlertsGap
	prevJitter := movGapJitterMaxMs
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movAlertsLive.Store(prevAlerts)
		movAlertsGap = prevGap
		movGapJitterMaxMs = prevJitter
	})

	movAlertsLive.Store(nil)
	movAlertsGap = 15 * time.Millisecond
	movGapJitterMaxMs = 0

	var phase atomic.Int32 // 0 = return 404 (error dedup), 1 = return 200 with alert
	var errHits atomic.Int32
	var okHits atomic.Int32
	twoErrs := make(chan struct{})
	published := make(chan struct{})
	var closeErrOnce, closePubOnce sync.Once

	futureEnd := time.Now().Add(24 * time.Hour).In(madrid).Format("2006-01-02 15:04:05")
	alertBody := `[{"nid":"77001","TITLE_INCIDENCIA":"Vaga C-10","RESUMEN_INCIDENCIA":"Serveis mínims","CODE_LINEA":"C-10","ENDATE":"` + futureEnd + `"}]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != movAlertsPath {
			http.NotFound(w, r)
			return
		}
		if phase.Load() == 0 {
			if errHits.Add(1) >= 2 {
				closeErrOnce.Do(func() { close(twoErrs) })
			}
			http.NotFound(w, r)
			return
		}
		okHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(alertBody))
	}))
	defer srv.Close()

	p := &movPoller{
		baseURL:        srv.URL,
		client:         srv.Client(),
		guard:          &upstreamBackoff{entries: map[string]*upstreamBackoffEntry{}},
		minGap:         time.Millisecond,
		throttledUntil: time.Now().Add(time.Hour),
	}
	movLive.Store(p)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	startMovAlertsPoller(ctx, &wg)

	// Phase A: while p.throttledUntil is in the future, poller skips p.get completely.
	time.Sleep(50 * time.Millisecond)
	if errHits.Load() != 0 || okHits.Load() != 0 {
		cancel()
		wg.Wait()
		t.Fatalf("expected 0 requests while throttledUntil active, got errHits=%d okHits=%d", errHits.Load(), okHits.Load())
	}

	// Phase B: clear throttledUntil -> poller hits server and deduplicates repeated 404 errors.
	p.mu.Lock()
	p.throttledUntil = time.Time{}
	p.mu.Unlock()

	select {
	case <-twoErrs:
	case <-time.After(3 * time.Second):
		cancel()
		wg.Wait()
		t.Fatalf("timed out waiting for 2 error polls (errHits=%d)", errHits.Load())
	}
	if movAlertsLive.Load() != nil {
		cancel()
		wg.Wait()
		t.Fatalf("expected movAlertsLive to stay nil during error phase")
	}

	// Phase C: switch server to 200 OK -> poller publishes alert via movAlertsBody.
	phase.Store(1)
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if lp := movAlertsLive.Load(); lp != nil && len(*lp) == 1 && (*lp)[0].ID == "moventis:77001" {
				closePubOnce.Do(func() { close(published) })
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	select {
	case <-published:
	case <-time.After(3 * time.Second):
		cancel()
		wg.Wait()
		t.Fatalf("timed out waiting for movAlertsLive publication (okHits=%d)", okHits.Load())
	}

	cancel()
	wg.Wait()
}
