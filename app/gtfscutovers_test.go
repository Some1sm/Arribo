package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

func setTestGtfsCutovers(t *testing.T, list []gtfsCutover) {
	t.Helper()
	gtfsCutoversMu.Lock()
	prev := gtfsCutoversOverride
	copied := make([]gtfsCutover, len(list))
	copy(copied, list)
	gtfsCutoversOverride = &copied
	gtfsCutoversMu.Unlock()
	t.Cleanup(func() {
		gtfsCutoversMu.Lock()
		gtfsCutoversOverride = prev
		gtfsCutoversMu.Unlock()
	})
}

func TestGtfsCutoversCheckedInFile(t *testing.T) {
	list, err := readGtfsCutovers("../src/data/gtfs_cutovers.json")
	if err != nil {
		t.Fatalf("readGtfsCutovers failed: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("expected at least one cutover entry in src/data/gtfs_cutovers.json")
	}
	var found *gtfsCutover
	for i := range list {
		if list[i].AgencyID == emtTarragonaAgencyID {
			found = &list[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("missing %s entry in src/data/gtfs_cutovers.json", emtTarragonaAgencyID)
	}
	if found.EffectiveDate != "2026-12-22" {
		t.Fatalf("effectiveDate = %q, want 2026-12-22", found.EffectiveDate)
	}
	if len(found.ExpectedRoutes) != 1 || found.ExpectedRoutes[0] != "20" {
		t.Fatalf("expectedRoutes = %v, want [20]", found.ExpectedRoutes)
	}
	if len(found.RetiredRoutes) != 3 || found.RetiredRoutes[0] != "21" || found.RetiredRoutes[1] != "23" || found.RetiredRoutes[2] != "30" {
		t.Fatalf("retiredRoutes = %v, want [21 23 30]", found.RetiredRoutes)
	}
	if found.ReferenceURL == "" {
		t.Fatal("expected non-empty referenceUrl for emt_tarragona cutover")
	}
	for _, lang := range []string{"ca", "es", "en"} {
		if found.Notices[lang] == "" {
			t.Fatalf("missing localized notice for %q", lang)
		}
	}
}

func makeTestEmtCatalogOp(routeCode string) *rtCatalogOp {
	return &rtCatalogOp{
		Lines: []rtRoute{
			{Code: routeCode, Name: "Line " + routeCode},
		},
		Profiles: map[string]*rtLineProfile{
			routeCode: {
				Code: routeCode,
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Headsign:    "Centre",
						Stops: []rtLineStop{
							{ID: "ST1", Name: "Stop 1"},
							{ID: "ST2", Name: "Stop 2"},
						},
					},
				},
			},
		},
	}
}

func TestGtfsCutoverHealthScheduleAndSelfClearing(t *testing.T) {
	cutovers, err := readGtfsCutovers("../src/data/gtfs_cutovers.json")
	if err != nil {
		t.Fatalf("readGtfsCutovers: %v", err)
	}
	setTestGtfsCutovers(t, cutovers)

	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	// 1. Import pre-cutover EMT Tarragona DB (routes 21, 23, 30; calendar through 2026-12-31).
	importTestTimetableInDir(t, tmpDir, emtTarragonaAgencyID, makeExpiringFeed([]string{"21", "23", "30"}, "20261231"))

	// Before effectiveDate (2026-12-21): no cutover_stale, no cutoverWarning.
	beforeCutover := time.Date(2026, 12, 21, 10, 0, 0, 0, madrid)
	healthBefore := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, beforeCutover)
	if len(healthBefore) != 1 {
		t.Fatalf("len(healthBefore) = %d, want 1", len(healthBefore))
	}
	if got := healthBefore[0].(*Obj).Str("status"); got != "expiring_soon" {
		t.Fatalf("before cutover status = %q, want expiring_soon", got)
	}
	schedBefore := buildRailLineSchedule(context.Background(), emtTarragonaOperator, makeTestEmtCatalogOp("21"), "21", "", beforeCutover)
	if schedBefore == nil {
		t.Fatal("schedBefore returned nil")
	}
	if schedBefore.Bool("calendarExpired") {
		t.Fatal("before cutover calendarExpired = true, want false")
	}
	if schedBefore.Has("cutoverWarning") {
		t.Fatalf("before cutover unexpectedly had cutoverWarning: %v", schedBefore.Get("cutoverWarning"))
	}

	// 2. On effectiveDate (2026-12-22): pre-cutover DB reports cutover_stale and cutoverWarning + calendarExpired: true.
	onCutover := time.Date(2026, 12, 22, 9, 0, 0, 0, madrid)
	healthOn := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, onCutover)
	if len(healthOn) != 1 {
		t.Fatalf("len(healthOn) = %d, want 1", len(healthOn))
	}
	entry := healthOn[0].(*Obj)
	if got := entry.Str("status"); got != "cutover_stale" {
		t.Fatalf("on cutover status = %q, want cutover_stale", got)
	}
	if got := entry.Str("cutoverEffectiveDate"); got != "2026-12-22" {
		t.Fatalf("cutoverEffectiveDate = %q, want 2026-12-22", got)
	}

	schedOn := buildRailLineSchedule(context.Background(), emtTarragonaOperator, makeTestEmtCatalogOp("21"), "21", "", onCutover)
	if schedOn == nil {
		t.Fatal("schedOn returned nil")
	}
	if !schedOn.Bool("calendarExpired") {
		t.Fatal("on cutover calendarExpired = false, want true")
	}
	cw, ok := schedOn.Get("cutoverWarning").(*Obj)
	if !ok || cw == nil {
		t.Fatalf("expected cutoverWarning object on 2026-12-22, got %#v", schedOn.Get("cutoverWarning"))
	}
	if got := cw.Str("effectiveDate"); got != "2026-12-22" {
		t.Fatalf("cutoverWarning.effectiveDate = %q, want 2026-12-22", got)
	}
	if got := cw.Str("agencyId"); got != emtTarragonaAgencyID {
		t.Fatalf("cutoverWarning.agencyId = %q, want %q", got, emtTarragonaAgencyID)
	}
	if cw.Str("referenceUrl") == "" {
		t.Fatal("expected non-empty cutoverWarning.referenceUrl")
	}

	// Verify /api/data-health surfaces cutover_stale via the HTTP handler + worker bridge.
	s := newNetworkVehiclesTestServer(t, func(_ context.Context, op string, args *Obj) (any, error) {
		return []any{}, nil
	})
	k := newWorker(func(m serverMsg) {
		s.bridge.outbox.push(m)
	})
	k.railTT = &railTimetables{}
	s.bridge.mu.Lock()
	s.bridge.worker = k
	s.bridge.mu.Unlock()
	go k.dispatch()
	t.Cleanup(func() {
		k.exit()
		s.bridge.outbox.close()
		<-s.bridge.consumeDone
		k.railTT.close()
	})
	// Use a cutover effectiveDate already in the past relative to wall-clock time.Now()
	// so /api/data-health (which uses current wall time) triggers cutover_stale.
	pastCutover := make([]gtfsCutover, len(cutovers))
	copy(pastCutover, cutovers)
	pastCutover[0].EffectiveDate = "2026-01-01"
	setTestGtfsCutovers(t, pastCutover)

	rec := serveReq(s, http.MethodGet, "/api/data-health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/data-health status = %d, want 200", rec.Code)
	}
	var payload struct {
		Success   bool `json:"success"`
		GtfsFeeds []struct {
			AgencyID             string   `json:"agencyId"`
			Status               string   `json:"status"`
			CutoverEffectiveDate string   `json:"cutoverEffectiveDate"`
			MissingExpected      []string `json:"missingExpectedRoutes"`
			PresentRetired       []string `json:"presentRetiredRoutes"`
		} `json:"gtfsFeeds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal /api/data-health: %v", err)
	}
	if !payload.Success || len(payload.GtfsFeeds) != 1 {
		t.Fatalf("/api/data-health gtfsFeeds = %+v, want 1 entry", payload.GtfsFeeds)
	}
	if payload.GtfsFeeds[0].Status != "cutover_stale" || payload.GtfsFeeds[0].CutoverEffectiveDate != "2026-01-01" {
		t.Fatalf("/api/data-health entry = %+v, want cutover_stale / 2026-01-01", payload.GtfsFeeds[0])
	}

	// Restore real 2026-12-22 cutover for self-clearing check.
	setTestGtfsCutovers(t, cutovers)

	// 3. Self-clearing: import post-cutover DB containing route 20 and excluding 21, 23, 30.
	importTestTimetableInDir(t, tmpDir, emtTarragonaAgencyID, makeExpiringFeed([]string{"20", "71", "72", "73"}, "20261231"))
	// Advance mtime by 2s so sharedRailTT detects the replaced SQLite file immediately.
	futureMod := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(gtfsTimetablePath(emtTarragonaAgencyID), futureMod, futureMod); err != nil {
		t.Fatalf("chtimes post-cutover db: %v", err)
	}

	healthAfter := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, onCutover)
	if len(healthAfter) != 1 {
		t.Fatalf("len(healthAfter) = %d, want 1", len(healthAfter))
	}
	afterEntry := healthAfter[0].(*Obj)
	if got := afterEntry.Str("status"); got != "expiring_soon" {
		t.Fatalf("post-cutover status = %q, want expiring_soon (self-cleared)", got)
	}
	if afterEntry.Has("cutoverEffectiveDate") {
		t.Fatalf("post-cutover entry still has cutoverEffectiveDate: %v", afterEntry)
	}

	schedAfter := buildRailLineSchedule(context.Background(), emtTarragonaOperator, makeTestEmtCatalogOp("20"), "20", "", onCutover)
	if schedAfter == nil {
		t.Fatal("schedAfter returned nil")
	}
	if schedAfter.Bool("calendarExpired") {
		t.Fatal("post-cutover calendarExpired = true, want false")
	}
	if schedAfter.Has("cutoverWarning") {
		t.Fatalf("post-cutover schedule still has cutoverWarning: %v", schedAfter.Get("cutoverWarning"))
	}
}

func TestGtfsCutoverEmptyRegistryZeroRegressions(t *testing.T) {
	setTestGtfsCutovers(t, []gtfsCutover{})

	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	importTestTimetableInDir(t, tmpDir, emtTarragonaAgencyID, makeExpiringFeed([]string{"21", "23", "30"}, "20261231"))

	onCutover := time.Date(2026, 12, 22, 9, 0, 0, 0, madrid)
	health := gtfsFeedHealthListFrom(context.Background(), &sharedRailTT, onCutover)
	if len(health) != 1 || health[0].(*Obj).Str("status") != "expiring_soon" {
		t.Fatalf("empty registry health = %v, want expiring_soon", health)
	}
	sched := buildRailLineSchedule(context.Background(), emtTarragonaOperator, makeTestEmtCatalogOp("21"), "21", "", onCutover)
	if sched == nil || sched.Bool("calendarExpired") || sched.Has("cutoverWarning") {
		t.Fatalf("empty registry schedule = %v, want calendarExpired=false and no cutoverWarning", sched)
	}
}
