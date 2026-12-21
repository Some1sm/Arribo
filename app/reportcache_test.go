package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestReportCache(t *testing.T, dir string) (*ReportCache, *World) {
	t.Helper()
	t.Setenv("REPORTS_DIR", dir)
	w := newWorld("test")
	c := newReportCache(w)
	return c, w
}

func TestReportCacheLoadReportFileAndDiskRecovery(t *testing.T) {
	dir := t.TempDir()

	// 1. Direct loadReportFile tests: valid JSON, cache hit + one-shot eviction, invalid JSON, non-object JSON, missing file.
	validPath := filepath.Join(dir, "direct_valid.json")
	validBytes := []byte(`{"summary":{"totalRecordedArrivals":42},"meta":{"generatedAt":"2026-11-10T10:00:00.000Z","generatedTimestamp":1794304800000}}`)
	if err := os.WriteFile(validPath, validBytes, 0o644); err != nil {
		t.Fatalf("write validPath: %v", err)
	}
	rf := reportFile{filename: "direct_valid.json", fullPath: validPath, mtime: 1001}
	e1, err := loadReportFile(rf)
	if err != nil || e1 == nil {
		t.Fatalf("loadReportFile(valid) = (%v, %v)", e1, err)
	}
	if !e1.hasMetaTs || e1.metaTs != 1794304800000 {
		t.Fatalf("unexpected metaTs: has=%v ts=%v", e1.hasMetaTs, e1.metaTs)
	}
	// Second read hits reportFileCache and returns the exact same pointer, then removes it from cache.
	e2, err := loadReportFile(rf)
	if err != nil || e2 != e1 {
		t.Fatalf("expected cache hit returning same *reportEntry, got e2=%p e1=%p err=%v", e2, e1, err)
	}

	// Non-object JSON -> error.
	arrPath := filepath.Join(dir, "array.json")
	if err := os.WriteFile(arrPath, []byte(`[1,2,3]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReportFile(reportFile{filename: "array.json", fullPath: arrPath, mtime: 1002}); err == nil {
		t.Fatalf("expected error for non-object JSON")
	}

	// Corrupt JSON -> error.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"summary":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReportFile(reportFile{filename: "bad.json", fullPath: badPath, mtime: 1003}); err == nil {
		t.Fatalf("expected error for corrupt JSON")
	}

	// Missing file -> error.
	if _, err := loadReportFile(reportFile{filename: "missing.json", fullPath: filepath.Join(dir, "missing.json"), mtime: 1004}); err == nil {
		t.Fatalf("expected error for missing file")
	}

	// Pretty-printed legacy JSON file -> compacted and parsed directly without *Obj round-trip.
	prettyPath := filepath.Join(dir, "legacy_pretty.json")
	prettyBytes := []byte("{\n  \"summary\": {\n    \"totalRecordedArrivals\": 99\n  },\n  \"meta\": {\n    \"generatedTimestamp\": 1794304900000\n  }\n}\n")
	if err := os.WriteFile(prettyPath, prettyBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	ePretty, err := loadReportFile(reportFile{filename: "legacy_pretty.json", fullPath: prettyPath, mtime: 1005})
	if err != nil || ePretty == nil {
		t.Fatalf("loadReportFile(pretty) = (%v, %v)", ePretty, err)
	}
	if !ePretty.hasMetaTs || ePretty.metaTs != 1794304900000 || !ePretty.hasSummary {
		t.Fatalf("unexpected pretty metadata: hasMetaTs=%v ts=%v hasSummary=%v", ePretty.hasMetaTs, ePretty.metaTs, ePretty.hasSummary)
	}
	if sum, _ := ePretty.get("summary").(*Obj); sum == nil || sum.Num("totalRecordedArrivals") != 99 {
		t.Fatalf("unexpected pretty summary: %s", toJSON(sum))
	}

	// Trailing tokens -> error.
	trailingPath := filepath.Join(dir, "trailing.json")
	if err := os.WriteFile(trailingPath, []byte(`{"summary":{"totalRecordedArrivals":1}}{"extra":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReportFile(reportFile{filename: "trailing.json", fullPath: trailingPath, mtime: 1006}); err == nil {
		t.Fatalf("expected error for trailing JSON tokens")
	}

	// Fill >8 entries in reportFileCache to exercise cache clear path.
	for i := 0; i < 9; i++ {
		p := filepath.Join(dir, fmt.Sprintf("fill_%d.json", i))
		if err := os.WriteFile(p, []byte(`{"summary":{"totalRecordedArrivals":1}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadReportFile(reportFile{filename: filepath.Base(p), fullPath: p, mtime: float64(2000 + i)}); err != nil {
			t.Fatalf("loadReportFile fill %d: %v", i, err)
		}
	}

	// 2. loadLatestFromDisk recovery: newest is corrupt JSON, second newest has empty summary, third newest is valid.
	recDir := t.TempDir()
	now := time.Now()
	oldest := filepath.Join(recDir, "journalism_report_24h_1000.json")
	middle := filepath.Join(recDir, "journalism_report_24h_2000.json")
	newest := filepath.Join(recDir, "journalism_report_24h_3000.json")

	if err := os.WriteFile(oldest, validBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(middle, []byte(`{"summary":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newest, []byte(`{corrupt`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(oldest, now.Add(-3*time.Minute), now.Add(-3*time.Minute))
	_ = os.Chtimes(middle, now.Add(-2*time.Minute), now.Add(-2*time.Minute))
	_ = os.Chtimes(newest, now.Add(-1*time.Minute), now.Add(-1*time.Minute))

	// Initialize ReportCache with maxRetention >= 3 first via manual struct so init doesn't prune oldest before load.
	t.Setenv("REPORTS_DIR", recDir)
	c := &ReportCache{
		w:                   newWorld("test"),
		reportsDir:          recDir,
		maxRetention:        3,
		supportedHours:      []int{24, 48, 168},
		cached:              map[string]*reportEntry{},
		consecutiveFailures: map[string]int{},
	}
	c.loadLatestFromDisk()
	loaded := c.cached["24"]
	if loaded == nil {
		t.Fatalf("expected loadLatestFromDisk to skip corrupt and empty files and load oldest valid report")
	}
	sum, _ := loaded.get("summary").(*Obj)
	if sum == nil || sum.Num("totalRecordedArrivals") != 42 {
		t.Fatalf("unexpected loaded summary: %s", toJSON(sum))
	}
}

func TestReportCachePruneOldReportsAndLegacyCleanup(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	// Create 4 files for 24h with ordered mtimes, plus 1 legacy filename and 1 unrelated file.
	names := []string{
		"journalism_report_24h_1000.json",
		"journalism_report_24h_2000.json",
		"journalism_report_24h_3000.json",
		"journalism_report_24h_4000.json",
	}
	for i, n := range names {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte(`{"summary":{"totalRecordedArrivals":1}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	legacy := filepath.Join(dir, "journalism_report_1700000000000.json")
	if err := os.WriteFile(legacy, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	c, _ := newTestReportCache(t, dir)
	if c.maxRetention != 2 {
		t.Fatalf("expected default maxRetention=2, got %d", c.maxRetention)
	}

	// Oldest 2 files and legacy file must be pruned; newest 2 and unrelated file must remain.
	for _, removed := range []string{names[0], names[1], filepath.Base(legacy)} {
		if _, err := os.Stat(filepath.Join(dir, removed)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be pruned, stat err=%v", removed, err)
		}
	}
	for _, kept := range []string{names[2], names[3], "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("expected %s to remain, stat err=%v", kept, err)
		}
	}
}

func TestReportCacheEmptySkeletonAndHelpers(t *testing.T) {
	skel := emptyReportSkeleton()
	for _, k := range []string{
		"summary", "hourlyDelays", "peakHours", "rankingMostDelayed",
		"rankingBestPunctuality", "rankingWorstStops", "allStopDelays", "agencyStats",
	} {
		if skel.IsUndef(k) {
			t.Errorf("emptyReportSkeleton missing key %q", k)
		}
	}

	// reportEntryFromJSON edge cases & spreadInto
	if _, err := reportEntryFromJSON([]byte(`[]`)); err == nil {
		t.Error("expected error for array JSON")
	}
	if _, err := reportEntryFromJSON([]byte(`{"a":1}{"b":2}`)); err == nil {
		t.Error("expected error for trailing JSON data")
	}
	if e := newReportEntry(nil); e != nil {
		t.Errorf("expected nil from newReportEntry(nil), got %v", e)
	}
	entry := newReportEntry(O("summary", O("totalRecordedArrivals", 5.0), "tag", "ok"))
	if entry == nil {
		t.Fatal("newReportEntry returned nil")
	}
	if entry.get("missing") != Undefined {
		t.Errorf("expected Undefined for missing key")
	}
	merged := entry.spreadInto(O("extra", true))
	if merged.Get("extra") != true || merged.IsUndef("summary") || merged.IsUndef("tag") {
		t.Errorf("unexpected spreadInto result: %s", toJSON(merged))
	}

	c, _ := newTestReportCache(t, t.TempDir())
	if c.normalizeHours(12) != 24 || c.normalizeHours(36) != 24 || c.normalizeHours(48) != 48 ||
		c.normalizeHours(96) != 48 || c.normalizeHours(168) != 168 || c.normalizeHours("999") != 168 {
		t.Errorf("unexpected normalizeHours mapping")
	}
	c.updateMemoryCache(48, nil) // no-op
	if c.cached["48"] != nil {
		t.Errorf("expected nil updateMemoryCache to be ignored")
	}
	c.updateMemoryCache(48, entry)
	if c.cached["48"] != entry {
		t.Errorf("expected updateMemoryCache to store entry")
	}
	if maxF(3, 5) != 5 || maxF(9, 2) != 9 {
		t.Errorf("maxF mismatch")
	}
}

func TestReportCacheGenerateAndSaveRecoveryAndAllReports(t *testing.T) {
	ensureIncidentTestSchedules(t)
	dir := t.TempDir()
	c, w := newTestReportCache(t, dir)

	// 1. No DB configured -> returns errNoReportDB.
	w.mu.Lock()
	_, err := c.generateAndSaveReport(24, nil)
	w.mu.Unlock()
	if err != errNoReportDB {
		t.Fatalf("expected errNoReportDB when db==nil, got %v", err)
	}

	// 2. Closed DB causes getJournalismReport to fail -> falls back to emptyReportSkeleton() when uncached.
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "closed.db"))
	closedDB := newHistoryDB()
	closedDB.close()
	c.setDatabase(closedDB)

	w.mu.Lock()
	res1, err := c.generateAndSaveReport(24, nil)
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("expected nil error on skeleton fallback, got %v", err)
	}
	if _, ok := res1.(*Obj); !ok {
		t.Fatalf("expected *Obj skeleton fallback, got %T", res1)
	}
	if c.consecutiveFailures["24"] != 1 {
		t.Fatalf("consecutiveFailures[24] = %d, want 1", c.consecutiveFailures["24"])
	}

	// 3. With a cached report present, failure falls back to the stale cached *reportEntry.
	staleEntry := newReportEntry(O("summary", O("totalRecordedArrivals", 7.0), "meta", O("generatedTimestamp", 1000.0)))
	c.cached["24"] = staleEntry

	w.mu.Lock()
	res2, err := c.generateAndSaveReport(24, nil)
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("expected nil error on stale cache fallback, got %v", err)
	}
	if res2 != staleEntry {
		t.Fatalf("expected stale cached *reportEntry fallback, got %v", res2)
	}
	if c.consecutiveFailures["24"] != 2 {
		t.Fatalf("consecutiveFailures[24] = %d, want 2", c.consecutiveFailures["24"])
	}

	// 4. Open temporary SQLite DB -> generation succeeds, writes file, emits IPC, resets consecutiveFailures.
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "open.db"))
	openDB := newHistoryDB()
	if !openDB.init() {
		t.Fatal("openDB.init failed")
	}
	t.Cleanup(func() { openDB.close() })
	c.setDatabase(openDB)

	var ipcEvents []string
	c.setIpcCallback(func(typ string, payload any) {
		ipcEvents = append(ipcEvents, typ)
	})

	w.mu.Lock()
	res3, err := c.generateAndSaveReport(24, []any{O("id", "1", "code", "L1")})
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("generateAndSaveReport(openDB): %v", err)
	}
	entry3, ok := res3.(*reportEntry)
	if !ok || entry3 == nil || !entry3.hasMetaTs {
		t.Fatalf("expected *reportEntry with metaTs, got %T (%v)", res3, res3)
	}
	if _, stillFailing := c.consecutiveFailures["24"]; stillFailing {
		t.Fatalf("expected consecutiveFailures[24] to be cleared after recovery")
	}
	if len(ipcEvents) != 1 || ipcEvents[0] != "REPORT_CACHE_UPDATE" {
		t.Fatalf("expected 1 REPORT_CACHE_UPDATE IPC event, got %v", ipcEvents)
	}
	if files := c.getReportFilesForHours(24); len(files) != 1 {
		t.Fatalf("expected 1 saved 24h report file on disk, got %d", len(files))
	}

	// 5. generateAllReports: re-entrancy guard, full batch run, and closed DB early exit.
	c.isGenerating = true
	w.mu.Lock()
	c.generateAllReports(nil) // no-op while isGenerating
	w.mu.Unlock()
	c.isGenerating = false

	w.mu.Lock()
	c.generateAllReports([]any{})
	w.mu.Unlock()
	if c.isGenerating {
		t.Fatalf("expected isGenerating=false after generateAllReports")
	}
	for _, h := range []string{"24", "48", "168"} {
		if c.cached[h] == nil {
			t.Errorf("expected cached[%s] to be populated after generateAllReports", h)
		}
	}

	// Closed DB early exit in generateAllReports.
	c.setDatabase(closedDB)
	w.mu.Lock()
	c.generateAllReports(nil)
	w.mu.Unlock()
	if c.isGenerating {
		t.Fatalf("expected isGenerating=false after closed-DB generateAllReports")
	}
}

func TestReportCacheGetLatestReportFreshnessAndStaleness(t *testing.T) {
	c, _ := newTestReportCache(t, t.TempDir())
	now := float64(nowMs())

	// Empty cache -> miss.
	if got := c.getLatestReport(24); got != nil {
		t.Fatalf("expected nil on empty cache, got %v", got)
	}

	// Fresh report (5 min old) -> hit.
	fresh := newReportEntry(O("summary", O("totalRecordedArrivals", 1.0), "meta", O("generatedTimestamp", now-5*60*1000)))
	c.cached["24"] = fresh
	if got := c.getLatestReport(24); got != fresh {
		t.Fatalf("expected fresh report hit, got %v", got)
	}

	// Stale report (45 min old > 30 min TTL) -> nil.
	stale := newReportEntry(O("summary", O("totalRecordedArrivals", 1.0), "meta", O("generatedTimestamp", now-45*60*1000)))
	c.cached["48"] = stale
	if got := c.getLatestReport(48); got != nil {
		t.Fatalf("expected nil for stale report, got %v", got)
	}

	// Missing meta.generatedTimestamp -> treated as stale -> nil.
	noTs := newReportEntry(O("summary", O("totalRecordedArrivals", 1.0)))
	c.cached["168"] = noTs
	if got := c.getLatestReport(168); got != nil {
		t.Fatalf("expected nil for report without generatedTimestamp, got %v", got)
	}

	// Verify getFreshnessStatus aligns with fresh/stale/missing states.
	status := c.getFreshnessStatus()
	if len(status) != 3 {
		t.Fatalf("expected 3 freshness status entries, got %d", len(status))
	}
	if asObj(status[0]).Get("fresh") != true {
		t.Errorf("expected 24h fresh=true: %s", toJSON(status[0]))
	}
	if asObj(status[1]).Get("fresh") != false {
		t.Errorf("expected 48h fresh=false: %s", toJSON(status[1]))
	}
	if asObj(status[2]).Get("fresh") != false || asObj(status[2]).Get("generatedTimestamp") != nil {
		t.Errorf("expected 168h fresh=false and nil generatedTimestamp: %s", toJSON(status[2]))
	}
}

func TestReportEntryPrecompressedMetadataAndBytes(t *testing.T) {
	// 1. Large valid report (>= 1024 bytes): precompressed gzip stored, respRaw left nil to save RAM.
	stops := make([]any, 60)
	for i := range stops {
		stops[i] = O("stopId", fmt.Sprintf("S%03d", i), "stopName", fmt.Sprintf("Parada de prova %d", i), "avgDelaySec", float64(i*3))
	}
	large := newReportEntry(O(
		"summary", O("totalRecordedArrivals", 420.0, "avgDelaySec", 35.5),
		"meta", O("generatedTimestamp", float64(nowMs())),
		"rankingMostDelayed", []any{O("lineCode", "L1", "avgDelaySec", 42.0)},
		"agencyStats", []any{O("agencyId", "mataro", "visits", 420.0)},
		"termometre", O("grade", "B", "punctualityPct", 84.5),
		"hourlyDelays", []any{O("hour", 8.0, "avgDelaySec", 30.0)},
		"allStopDelays", stops,
	))
	if large == nil {
		t.Fatal("newReportEntry(large) returned nil")
	}
	if !large.hasSummary {
		t.Errorf("expected large.hasSummary=true")
	}
	if large.errorMsg != "" {
		t.Errorf("expected empty errorMsg, got %q", large.errorMsg)
	}
	if len(large.respGz) == 0 {
		t.Fatalf("expected non-empty respGz for large report")
	}
	if large.respRaw != nil {
		t.Errorf("expected respRaw=nil when respGz is populated, got len=%d", len(large.respRaw))
	}
	// Precompressed entry must drop bulky fields like allStopDelays/hourlyDelays from e.fields
	// while retaining summary, meta, rankingMostDelayed, agencyStats, and termometre.
	for _, dropped := range []string{"allStopDelays", "hourlyDelays"} {
		if large.get(dropped) != Undefined {
			t.Errorf("expected precompressed reportEntry to drop %q from fields", dropped)
		}
	}
	for _, kept := range []string{"summary", "meta", "rankingMostDelayed", "agencyStats", "termometre"} {
		if large.get(kept) == Undefined {
			t.Errorf("expected precompressed reportEntry to retain %q in fields", kept)
		}
	}
	if !strings.HasPrefix(large.respETagGz, `W/"`) || large.respETagGz != weakETagBytes(large.respGz) {
		t.Errorf("unexpected respETagGz=%q", large.respETagGz)
	}
	raw := gunzipBytes(large.respGz)
	if len(raw) < 1024 {
		t.Fatalf("expected gunzipped raw >= 1024 bytes, got %d", len(raw))
	}
	if large.respETagRaw != weakETagBytes(raw) {
		t.Errorf("respETagRaw=%q, want %q", large.respETagRaw, weakETagBytes(raw))
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal gunzipped response: %v", err)
	}
	if len(decoded) != 2 || decoded["success"] != true || decoded["report"] == nil {
		t.Fatalf("expected single-copy {success:true, report:{...}}, got keys=%v", decoded)
	}
	if rep, ok := decoded["report"].(map[string]any); !ok || rep["allStopDelays"] == nil || rep["hourlyDelays"] == nil {
		t.Fatalf("expected gunzipped respGz to still contain full report including allStopDelays and hourlyDelays")
	}

	// 2. Small valid report (< 1024 bytes): skips gzip and keeps respRaw directly.
	small := newReportEntry(O("summary", O("totalRecordedArrivals", 5.0)))
	if small == nil {
		t.Fatal("newReportEntry(small) returned nil")
	}
	if !small.hasSummary || small.errorMsg != "" {
		t.Errorf("unexpected small metadata: hasSummary=%v errorMsg=%q", small.hasSummary, small.errorMsg)
	}
	if small.respGz != nil || small.respETagGz != "" {
		t.Errorf("expected no gzip for small report, got len(respGz)=%d etag=%q", len(small.respGz), small.respETagGz)
	}
	if len(small.respRaw) == 0 || small.respETagRaw != weakETagBytes(small.respRaw) {
		t.Errorf("unexpected small respRaw/respETagRaw: len=%d etag=%q", len(small.respRaw), small.respETagRaw)
	}

	// 3. Empty or missing summary -> hasSummary=false.
	emptySum := newReportEntry(O("summary", O()))
	if emptySum == nil || emptySum.hasSummary {
		t.Errorf("expected hasSummary=false for empty summary")
	}
	noSum := newReportEntry(O("meta", O("generatedTimestamp", 1.0)))
	if noSum == nil || noSum.hasSummary {
		t.Errorf("expected hasSummary=false for missing summary")
	}

	// 4. Error report -> errorMsg populated and no precompressed response cached.
	errEntry := newReportEntry(O("summary", O("totalRecordedArrivals", 1.0), "error", "Query failed"))
	if errEntry == nil {
		t.Fatal("newReportEntry(errEntry) returned nil")
	}
	if errEntry.errorMsg != "Query failed" {
		t.Errorf("errorMsg=%q, want %q", errEntry.errorMsg, "Query failed")
	}
	if errEntry.respRaw != nil || errEntry.respGz != nil || errEntry.respETagRaw != "" || errEntry.respETagGz != "" {
		t.Errorf("error report should not cache response bytes or ETags")
	}
}
