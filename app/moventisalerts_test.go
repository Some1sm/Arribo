package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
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

	if got := moventisAlertsFor("moventis", "c10", now); len(got) != 1 {
		t.Fatalf("expected C-10 match, got %d", len(got))
	}
	if got := moventisAlertsFor("moventis", "e11.1", now); len(got) != 0 {
		t.Fatalf("unexpected match for e11.1: %d", len(got))
	}
	if got := moventisAlertsFor("renfe_rodalies", "R1", now); len(got) != 0 {
		t.Fatalf("unexpected match for renfe_rodalies: %d", len(got))
	}
}

func TestMovAlertsDirectPollRejectsNon200BeforeFullRead(t *testing.T) {
	origLive := movLive.Swap(nil)
	origAlerts := movAlertsLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(origLive)
		movAlertsLive.Store(origAlerts)
	})

	payload := bytes.Repeat([]byte("x"), 256<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var readN atomic.Int64
	var closed atomic.Bool
	origHTTP := movHTTP
	movHTTP = &http.Client{
		Timeout: 5 * time.Second,
		Transport: &rewriteRoundTripper{
			base:    srv.Client().Transport,
			target:  target,
			readN:   &readN,
			closed:  &closed,
			onClose: cancel,
		},
	}
	t.Cleanup(func() { movHTTP = origHTTP })

	var wg sync.WaitGroup
	startMovAlertsPoller(ctx, &wg)
	wg.Wait()

	if !closed.Load() {
		t.Fatal("response body was not closed")
	}
	if got := readN.Load(); got > 64<<10 {
		t.Fatalf("non-200 alerts response read %d bytes, want <= %d (drain cap)", got, 64<<10)
	}
	if movAlertsLive.Load() != nil {
		t.Fatal("movAlertsLive should remain nil after non-200 response")
	}
}

func TestMovAlertsDirectPollRejectsOversizedBody(t *testing.T) {
	origLive := movLive.Swap(nil)
	origAlerts := movAlertsLive.Swap(nil)
	t.Cleanup(func() {
		movLive.Store(origLive)
		movAlertsLive.Store(origAlerts)
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("["))
		_, _ = w.Write(bytes.Repeat([]byte(" "), (4<<20)-1))
		_, _ = w.Write([]byte("]"))
	}))
	defer srv.Close()

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var readN atomic.Int64
	var closed atomic.Bool
	origHTTP := movHTTP
	movHTTP = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &rewriteRoundTripper{
			base:    srv.Client().Transport,
			target:  target,
			readN:   &readN,
			closed:  &closed,
			onClose: cancel,
		},
	}
	t.Cleanup(func() { movHTTP = origHTTP })

	var wg sync.WaitGroup
	startMovAlertsPoller(ctx, &wg)
	wg.Wait()

	if !closed.Load() {
		t.Fatal("response body was not closed")
	}
	if movAlertsLive.Load() != nil {
		t.Fatal("oversized alerts response should be rejected instead of published")
	}
}
