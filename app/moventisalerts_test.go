package main

import (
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
