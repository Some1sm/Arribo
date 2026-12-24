package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// setupGironaTestEnv isolates DATA_DIR, enables ARRIBO_GIRONA=1, clears all
// Girona caches (including gironaCatalog.savedAt), and registers t.Cleanup to
// restore package-level globals and upstreamGuard entries.
func setupGironaTestEnv(t *testing.T) string {
	t.Helper()
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)
	t.Setenv("ARRIBO_GIRONA", "1")

	origIdxURL := gironaAppIndexURL
	origBusURL := gironaAppBusURL
	origDelay := gironaCatalogFetchDelay

	resetAll := func() {
		resetGironaCachesForTest()
		gironaCatalog.mu.Lock()
		gironaCatalog.savedAt = time.Time{}
		gironaCatalog.mu.Unlock()
	}
	resetAll()

	t.Cleanup(func() {
		gironaAppIndexURL = origIdxURL
		gironaAppBusURL = origBusURL
		gironaCatalogFetchDelay = origDelay
		upstreamGuard.reset("girona:" + upstreamHostKey(origIdxURL))
		upstreamGuard.reset("girona:" + upstreamHostKey(origBusURL))
		resetAll()
	})
	return tmpDir
}

// seedGironaRTCatalog stores op under agencyID in rtCatalog and restores the
// previous value during t.Cleanup.
func seedGironaRTCatalog(t *testing.T, agencyID string, op *rtCatalogOp) {
	t.Helper()
	prev, had := rtCatalog.Load(agencyID)
	rtCatalog.Store(agencyID, op)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(agencyID, prev)
		} else {
			rtCatalog.Delete(agencyID)
		}
	})
}

// makeFullGironaCatalogLines returns a synthetic 13-line appbus catalog
// covering every entry in gironaAppBusAllLines.
func makeFullGironaCatalogLines() map[string]*gironaAppBusLineCatalog {
	lines := make(map[string]*gironaAppBusLineCatalog, len(gironaAppBusAllLines))
	for _, ln := range gironaAppBusAllLines {
		lines[ln] = &gironaAppBusLineCatalog{
			LineNum:      ln,
			AnadaLabel:   "Destinació A" + ln,
			TornadaLabel: "Destinació B" + ln,
			AnadaStops:   []gironaAppBusStop{{Codi: "10" + ln, Name: "Stop A" + ln}},
			TornadaStops: []gironaAppBusStop{{Codi: "20" + ln, Name: "Stop B" + ln}},
		}
	}
	return lines
}

// --- 1. Catalog lifecycle, disk persistence, HTML parsing, and sync ---

func TestGironaCatalogStopsAndLookupHelpers(t *testing.T) {
	setupGironaTestEnv(t)

	cat := &gironaAppBusLineCatalog{
		LineNum: "1",
		AnadaStops: []gironaAppBusStop{
			{Codi: "15001", Name: "Montjuïc"},
		},
		TornadaStops: []gironaAppBusStop{
			{Codi: "15002", Name: "Avellaneda"},
		},
	}

	t.Run("stopsForDir", func(t *testing.T) {
		var nilCat *gironaAppBusLineCatalog
		cases := []struct {
			name     string
			cat      *gironaAppBusLineCatalog
			dirWord  string
			wantLen  int
			wantCode string
		}{
			{"nil receiver", nilCat, "anada", 0, ""},
			{"anada", cat, "anada", 1, "15001"},
			{"tornada", cat, "tornada", 1, "15002"},
			{"empty combines both", cat, "", 2, "15001"},
			{"unknown combines both", cat, "both", 2, "15001"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := tc.cat.stopsForDir(tc.dirWord)
				if len(got) != tc.wantLen {
					t.Fatalf("len(stopsForDir(%q)) = %d, want %d", tc.dirWord, len(got), tc.wantLen)
				}
				if tc.wantCode != "" && got[0].Codi != tc.wantCode {
					t.Errorf("got[0].Codi = %q, want %q", got[0].Codi, tc.wantCode)
				}
			})
		}
	})

	t.Run("stopNameByCodi", func(t *testing.T) {
		var nilCat *gironaAppBusLineCatalog
		cases := []struct {
			name    string
			cat     *gironaAppBusLineCatalog
			dirWord string
			codi    string
			want    string
		}{
			{"nil receiver", nilCat, "anada", "15001", ""},
			{"empty codi", cat, "anada", "", ""},
			{"found in anada", cat, "anada", "15001", "Montjuïc"},
			{"found in combined", cat, "", "15002", "Avellaneda"},
			{"missing codi", cat, "anada", "99999", ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := tc.cat.stopNameByCodi(tc.dirWord, tc.codi); got != tc.want {
					t.Errorf("stopNameByCodi(%q, %q) = %q, want %q", tc.dirWord, tc.codi, got, tc.want)
				}
			})
		}
	})

	t.Run("gironaCatalogGetLine", func(t *testing.T) {
		if got := gironaCatalogGetLine(""); got != nil {
			t.Fatalf("expected nil for empty lineNum, got %+v", got)
		}
		gironaCatalog.mu.Lock()
		gironaCatalog.loaded = true
		gironaCatalog.loadedPath = gironaCatalogPath()
		gironaCatalog.lines["1"] = cat
		gironaCatalog.mu.Unlock()

		if got := gironaCatalogGetLine("1"); got == nil || got.LineNum != "1" {
			t.Fatalf("expected cached line 1, got %+v", got)
		}
		if got := gironaCatalogGetLine("99"); got != nil {
			t.Fatalf("expected nil for unknown line, got %+v", got)
		}
	})
}

func TestGironaCatalogDiskLoadAndSave(t *testing.T) {
	t.Run("loadGironaCatalogFromDisk edge cases", func(t *testing.T) {
		cases := []struct {
			name         string
			payload      string
			wantCount    int
			wantLine1Num string
		}{
			{
				name:      "corrupt JSON resets cleanly",
				payload:   `{"savedAt": "not-json`,
				wantCount: 0,
			},
			{
				name:      "empty lines map",
				payload:   `{"savedAt":"2026-12-17T08:00:00Z","lines":{}}`,
				wantCount: 0,
			},
			{
				name: "skips nil and empty-stop entries and backfills LineNum",
				payload: `{
					"savedAt":"2026-12-17T08:00:00Z",
					"lines":{
						"1":{"anadaStops":[{"codi":"15001","name":"Stop 1"}]},
						"2":null,
						"3":{"lineNum":"3","anadaStops":[],"tornadaStops":[]}
					}
				}`,
				wantCount:    1,
				wantLine1Num: "1",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setupGironaTestEnv(t)
				catPath := gironaCatalogPath()
				if err := os.MkdirAll(filepath.Dir(catPath), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(catPath, []byte(tc.payload), 0o644); err != nil {
					t.Fatalf("write: %v", err)
				}
				got := loadGironaCatalogFromDisk()
				if got != tc.wantCount {
					t.Fatalf("loadGironaCatalogFromDisk() = %d, want %d", got, tc.wantCount)
				}
				if tc.wantLine1Num != "" {
					l1 := gironaCatalogGetLine("1")
					if l1 == nil || l1.LineNum != tc.wantLine1Num {
						t.Fatalf("expected LineNum backfilled to %q, got %+v", tc.wantLine1Num, l1)
					}
					if gironaCatalogGetLine("2") != nil || gironaCatalogGetLine("3") != nil {
						t.Fatal("expected nil/empty-stop lines to be skipped")
					}
				}
			})
		}
	})

	t.Run("saveGironaCatalogToDisk empty no-op", func(t *testing.T) {
		setupGironaTestEnv(t)
		if err := saveGironaCatalogToDisk(); err != nil {
			t.Fatalf("expected nil error on empty catalog save, got %v", err)
		}
		if _, err := os.Stat(gironaCatalogPath()); !os.IsNotExist(err) {
			t.Fatalf("expected no catalog file created for empty catalog, err=%v", err)
		}
	})

	t.Run("saveGironaCatalogToDisk auto-fills zero SavedAt", func(t *testing.T) {
		setupGironaTestEnv(t)
		gironaCatalog.mu.Lock()
		gironaCatalog.savedAt = time.Time{}
		gironaCatalog.lines = map[string]*gironaAppBusLineCatalog{
			"1": {LineNum: "1", AnadaStops: []gironaAppBusStop{{Codi: "15001", Name: "Stop 1"}}},
		}
		gironaCatalog.mu.Unlock()

		if err := saveGironaCatalogToDisk(); err != nil {
			t.Fatalf("saveGironaCatalogToDisk failed: %v", err)
		}
		raw, err := os.ReadFile(gironaCatalogPath())
		if err != nil {
			t.Fatalf("read saved catalog: %v", err)
		}
		var disk gironaAppBusCatalogFile
		if err := json.Unmarshal(raw, &disk); err != nil {
			t.Fatalf("unmarshal saved catalog: %v", err)
		}
		if disk.SavedAt.IsZero() {
			t.Fatal("expected SavedAt to be auto-filled when zero")
		}
	})

	t.Run("saveGironaCatalogToDisk atomic write failure", func(t *testing.T) {
		tmpDir := setupGironaTestEnv(t)
		// Place a regular file where DATA_DIR/girona directory must be created.
		blocker := filepath.Join(tmpDir, "girona")
		if err := os.WriteFile(blocker, []byte("not-a-dir"), 0o644); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
		gironaCatalog.mu.Lock()
		gironaCatalog.savedAt = time.Date(2026, 12, 17, 9, 0, 0, 0, madrid)
		gironaCatalog.lines = map[string]*gironaAppBusLineCatalog{
			"1": {LineNum: "1", AnadaStops: []gironaAppBusStop{{Codi: "15001", Name: "Stop 1"}}},
		}
		gironaCatalog.mu.Unlock()

		if err := saveGironaCatalogToDisk(); err == nil || !strings.Contains(err.Error(), "girona catalog") {
			t.Fatalf("expected wrapped girona catalog write error, got %v", err)
		}
	})
}

func TestGironaCatalogNeedsSync(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, madrid)
	cases := []struct {
		name    string
		lines   map[string]*gironaAppBusLineCatalog
		savedAt time.Time
		want    bool
	}{
		{
			name:    "missing lines",
			lines:   map[string]*gironaAppBusLineCatalog{"1": {LineNum: "1"}},
			savedAt: now.Add(-1 * time.Hour),
			want:    true,
		},
		{
			name:    "full lines with zero savedAt",
			lines:   makeFullGironaCatalogLines(),
			savedAt: time.Time{},
			want:    true,
		},
		{
			name:    "full lines with expired TTL",
			lines:   makeFullGironaCatalogLines(),
			savedAt: now.Add(-gironaCatalogRefresh),
			want:    true,
		},
		{
			name:    "full lines fresh within TTL",
			lines:   makeFullGironaCatalogLines(),
			savedAt: now.Add(-gironaCatalogRefresh + time.Minute),
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupGironaTestEnv(t)
			gironaCatalog.mu.Lock()
			gironaCatalog.loaded = true
			gironaCatalog.loadedPath = gironaCatalogPath()
			gironaCatalog.lines = tc.lines
			gironaCatalog.savedAt = tc.savedAt
			gironaCatalog.mu.Unlock()

			if got := gironaCatalogNeedsSync(now); got != tc.want {
				t.Errorf("gironaCatalogNeedsSync() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGironaAppIndexHTMLAndFetchErrors(t *testing.T) {
	t.Run("parseGironaAppIndexHTML skips li without data-codi and supports ul-less fallback", func(t *testing.T) {
		raw := `<html><body>
			<li class="header">No codi attribute here</li>
			<li data-codi="15101" data-dir="anada"><p class="nom"><span>15101 |</span> Plaça Catalunya</p></li>
			<li data-codi="15102" data-dir="tornada"><p class="nom">Estació Renfe</p></li>
		</body></html>`
		cat, err := parseGironaAppIndexHTML("1", []byte(raw))
		if err != nil {
			t.Fatalf("parseGironaAppIndexHTML failed: %v", err)
		}
		if len(cat.AnadaStops) != 1 || cat.AnadaStops[0].Codi != "15101" ||
			len(cat.TornadaStops) != 1 || cat.TornadaStops[0].Codi != "15102" {
			t.Fatalf("unexpected parsed stops: %+v", cat)
		}
	})

	t.Run("fetchGironaAppIndexLine invalid URL", func(t *testing.T) {
		setupGironaTestEnv(t)
		gironaAppIndexURL = "http://[::1]:badport"
		if _, err := fetchGironaAppIndexLine(context.Background(), "1"); err == nil {
			t.Fatal("expected error for invalid URL")
		}
	})

	t.Run("fetchGironaAppIndexLine transport error", func(t *testing.T) {
		setupGironaTestEnv(t)
		gironaAppIndexURL = "http://girona-index-err.test/app_index.php"
		backoffKey := "girona:" + upstreamHostKey(gironaAppIndexURL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("dial tcp refused")
		}))
		if _, err := fetchGironaAppIndexLine(context.Background(), "1"); err == nil {
			t.Fatal("expected transport error")
		}
	})

	t.Run("fetchGironaAppIndexLine body read error", func(t *testing.T) {
		setupGironaTestEnv(t)
		gironaAppIndexURL = "http://girona-index-body.test/app_index.php"
		backoffKey := "girona:" + upstreamHostKey(gironaAppIndexURL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       errReadCloser{err: io.ErrUnexpectedEOF},
				Header:     make(http.Header),
			}, nil
		}))
		if _, err := fetchGironaAppIndexLine(context.Background(), "1"); err == nil {
			t.Fatal("expected body read error")
		}
	})

	t.Run("syncGironaAppBusCatalog pre-cancelled context", func(t *testing.T) {
		setupGironaTestEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if n := syncGironaAppBusCatalog(ctx, time.Now()); n != 0 {
			t.Fatalf("expected 0 synced lines for cancelled ctx, got %d", n)
		}
	})

	t.Run("syncGironaAppBusCatalog cancelled during fetch delay", func(t *testing.T) {
		setupGironaTestEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<ul id="parades_anada"><li data-codi="15001" data-dir="anada">Stop 1</li></ul>`))
			if calls.Add(1) == 1 {
				// Let line 1 finish reading and enter the inter-line delay select, then cancel.
				go func() {
					time.Sleep(20 * time.Millisecond)
					cancel()
				}()
			}
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)
		gironaAppIndexURL = srv.URL
		gironaCatalogFetchDelay = 5 * time.Second
		backoffKey := "girona:" + upstreamHostKey(srv.URL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		n := syncGironaAppBusCatalog(ctx, time.Date(2026, 12, 17, 9, 0, 0, 0, madrid))
		if n != 1 {
			t.Fatalf("expected 1 synced line before delay cancellation, got %d", n)
		}
	})

	t.Run("syncGironaAppBusCatalog nil map init, positive delay, and disk save error", func(t *testing.T) {
		tmpDir := setupGironaTestEnv(t)
		// Block DATA_DIR/girona with a regular file so saveGironaCatalogToDisk fails and logs.
		if err := os.WriteFile(filepath.Join(tmpDir, "girona"), []byte("blocker"), 0o644); err != nil {
			t.Fatalf("write blocker: %v", err)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ln := r.URL.Query().Get("linia")
			if ln != "1" && ln != "2" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprintf(w, `<ul id="parades_anada"><li data-codi="1500%s" data-dir="anada">Stop %s</li></ul>`, ln, ln)
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)
		gironaAppIndexURL = srv.URL
		gironaCatalogFetchDelay = time.Millisecond
		backoffKey := "girona:" + upstreamHostKey(srv.URL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		// Force gironaCatalog.lines = nil while already marked loaded so sync initializes it.
		gironaCatalog.mu.Lock()
		gironaCatalog.loaded = true
		gironaCatalog.loadedPath = gironaCatalogPath()
		gironaCatalog.lines = nil
		gironaCatalog.mu.Unlock()

		n := syncGironaAppBusCatalog(context.Background(), time.Date(2026, 12, 17, 10, 0, 0, 0, madrid))
		if n != 2 {
			t.Fatalf("expected 2 synced lines, got %d", n)
		}
		if gironaCatalogGetLine("1") == nil || gironaCatalogGetLine("2") == nil {
			t.Fatal("expected lines 1 and 2 populated in memory despite disk save failure")
		}
	})
}

// --- 2. Direction resolution, stop matching, and live departure edge branches ---

func TestGironaStopMatchingAndProfileHelpers(t *testing.T) {
	setupGironaTestEnv(t)

	t.Run("gironaStopCodi non-numeric ID fallback", func(t *testing.T) {
		if got := gironaStopCodi(gironaAgencyID, rtLineStop{ID: "STOP_ALPHA", StopCode: "non-numeric"}); got != "" {
			t.Errorf("expected empty codi for non-numeric TMG stop, got %q", got)
		}
	})

	t.Run("gironaNormTokens and gironaNameSimilarity blanks", func(t *testing.T) {
		if got := gironaNormTokens("   (parenthetical only) --- "); got != nil {
			t.Errorf("expected nil tokens for blank normalized name, got %v", got)
		}
		if got := gironaNormTokens("C. de la Girona"); len(got) == 0 {
			t.Errorf("expected fallback raw fields when all tokens are stopwords, got %v", got)
		}
		if sim := gironaNameSimilarity("", "Montjuïc"); sim != 0 {
			t.Errorf("expected 0 similarity for empty input, got %v", sim)
		}
		if sim := gironaNameSimilarity("Montjuïc", "() ---"); sim != 0 {
			t.Errorf("expected 0 similarity for punctuation-only input, got %v", sim)
		}
	})

	t.Run("gironaIsWeekendOnlyStop via catName on weekday", func(t *testing.T) {
		wed := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
		sun := time.Date(2026, 12, 20, 10, 0, 0, 0, madrid)
		if !gironaIsWeekendOnlyStop("Cementiri", "Cementiri (només dissabtes i festius)", wed) {
			t.Fatal("expected true when catName marks weekend-only on weekday")
		}
		if gironaIsWeekendOnlyStop("Cementiri", "Cementiri (només dissabtes i festius)", sun) {
			t.Fatal("expected false on Sunday")
		}
	})

	t.Run("gironaStopCodiForLine empty dirStops fallback and blank name", func(t *testing.T) {
		gironaCatalog.mu.Lock()
		gironaCatalog.loaded = true
		gironaCatalog.loadedPath = gironaCatalogPath()
		gironaCatalog.lines["5"] = &gironaAppBusLineCatalog{
			LineNum:    "5",
			AnadaStops: []gironaAppBusStop{{Codi: "15501", Name: "Germans Sàbat"}},
			// TornadaStops intentionally empty to trigger fallback to stopsForDir("").
		}
		gironaCatalog.mu.Unlock()

		// Tornada has no stops -> falls back to combined stops and resolves by name.
		if got := gironaStopCodiForLine(gironaAgencyID, "5", "tornada", rtLineStop{ID: "X", Name: "Germans Sàbat"}, 0, 1); got != "15501" {
			t.Errorf("expected fallback codi 15501, got %q", got)
		}
		// Blank stop name with non-matching code returns "".
		if got := gironaStopCodiForLine(gironaAgencyID, "5", "anada", rtLineStop{ID: "99999", Name: "   "}, 0, 1); got != "" {
			t.Errorf("expected empty codi for blank stop name, got %q", got)
		}
	})

	t.Run("gironaResolveDirectionMap non-0/1 direction IDs", func(t *testing.T) {
		prof := &rtLineProfile{
			Code: "L1",
			Directions: []rtLineDirection{
				{DirectionID: 2, Headsign: "Special", Stops: []*rtLineStop{{ID: "15001", Name: "Stop 1"}}},
			},
		}
		cat := &gironaAppBusLineCatalog{
			LineNum:    "1",
			AnadaStops: []gironaAppBusStop{{Codi: "15001", Name: "Stop 1"}},
		}
		got := gironaResolveDirectionMap(gironaAgencyID, prof, cat)
		if got["0"] != "anada" || got["1"] != "tornada" {
			t.Errorf("expected default direction map for non-0/1 IDs, got %v", got)
		}
	})

	t.Run("gironaProfileForLine nil op, nil Profiles, EqualFold, missing", func(t *testing.T) {
		seedGironaRTCatalog(t, "girona_nil_op", nil)
		if got := gironaProfileForLine("girona_nil_op", "L1"); got != nil {
			t.Errorf("expected nil for nil *rtCatalogOp, got %+v", got)
		}

		seedGironaRTCatalog(t, "girona_nil_profiles", &rtCatalogOp{AgencyID: "girona_nil_profiles", Profiles: nil})
		if got := gironaProfileForLine("girona_nil_profiles", "L1"); got != nil {
			t.Errorf("expected nil for nil Profiles map, got %+v", got)
		}

		l1Prof := &rtLineProfile{Code: "L1"}
		seedGironaRTCatalog(t, gironaAgencyID, &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Profiles: map[string]*rtLineProfile{"L1": l1Prof},
		})
		if got := gironaProfileForLine(gironaAgencyID, "l1"); got != l1Prof {
			t.Errorf("expected case-insensitive EqualFold match for l1, got %+v", got)
		}
		if got := gironaProfileForLine(gironaAgencyID, "L99"); got != nil {
			t.Errorf("expected nil for missing line code, got %+v", got)
		}
	})
}

func TestGironaBusosParsingAndFetchEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 16, 23, 55, 0, 0, madrid)

	t.Run("parseGironaBusosJSON invalid JSON, out-of-range mins, overnight rollover", func(t *testing.T) {
		if _, err := parseGironaBusosJSON([]byte(`not-json`), "0", now); err == nil {
			t.Fatal("expected error for invalid JSON")
		}

		// 250 min (>180) and duplicate 5 min are skipped.
		arr, err := parseGironaBusosJSON([]byte(`{"contingut":"<div>250 min</div><div>5 min</div><div>5 min</div>"}`), "0", now)
		if err != nil || len(arr) != 1 || arr[0].MinutesAway != 5 {
			t.Fatalf("expected single 5-min arrival, got %+v err=%v", arr, err)
		}

		// Overnight rollover: at 23:55, "00:10" rolls over to next day (+15 min).
		overnight, err := parseGironaBusosJSON([]byte(`{"contingut":"<p>00:10</p>"}`), "1", now)
		if err != nil || len(overnight) != 1 || overnight[0].MinutesAway != 15 || overnight[0].ClockHHMM != "00:10" {
			t.Fatalf("expected 15-min overnight rollover for 00:10 at 23:55, got %+v err=%v", overnight, err)
		}
	})

	t.Run("stampGironaArrivalsDir empty inputs", func(t *testing.T) {
		if got := stampGironaArrivalsDir(nil, "0"); len(got) != 0 {
			t.Fatalf("expected empty slice, got %+v", got)
		}
		in := []gironaArrival{{MinutesAway: 3, Direction: "0"}}
		if got := stampGironaArrivalsDir(in, ""); len(got) != 1 || got[0].Direction != "0" {
			t.Fatalf("expected unchanged slice for empty gtfsDir, got %+v", got)
		}
	})

	t.Run("fetchGironaAppBus tornada and fetchGironaAppBusWithDir empty gtfsDir", func(t *testing.T) {
		setupGironaTestEnv(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"contingut":"<div>3 min</div>"}`))
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)
		gironaAppBusURL = srv.URL
		backoffKey := "girona:" + upstreamHostKey(srv.URL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		arr, _, ok := fetchGironaAppBus(context.Background(), "1", "tornada", "15001", now)
		if !ok || len(arr) != 1 || arr[0].Direction != "1" {
			t.Fatalf("fetchGironaAppBus tornada = %+v ok=%v, want dir 1", arr, ok)
		}
		// Empty gtfsDir defaults from dirWord ("tornada" -> "1", "anada" -> "0").
		arr2, _, ok2 := fetchGironaAppBusWithDir(context.Background(), "1", "tornada", "", "15002", now)
		if !ok2 || len(arr2) != 1 || arr2[0].Direction != "1" {
			t.Fatalf("fetchGironaAppBusWithDir empty gtfsDir tornada = %+v ok=%v", arr2, ok2)
		}
		arr3, _, ok3 := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "", "15003", now)
		if !ok3 || len(arr3) != 1 || arr3[0].Direction != "0" {
			t.Fatalf("fetchGironaAppBusWithDir empty gtfsDir anada = %+v ok=%v", arr3, ok3)
		}
	})

	t.Run("fetchGironaAppBusWithDir negative cache hit and expiry", func(t *testing.T) {
		setupGironaTestEnv(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"contingut":"<div>4 min</div>"}`))
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)
		gironaAppBusURL = srv.URL
		backoffKey := "girona:" + upstreamHostKey(srv.URL)
		upstreamGuard.reset(backoffKey)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		key := "1|anada|15010"
		gironaCache.mu.Lock()
		gironaCache.negUntil[key] = now.Add(10 * time.Second)
		gironaCache.mu.Unlock()

		// Active negative cache returns false immediately.
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15010", now); ok {
			t.Fatal("expected false on active negative cache hit")
		}
		// Expired negative cache entry is deleted and upstream is fetched.
		if arr, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15010", now.Add(20*time.Second)); !ok || len(arr) != 1 {
			t.Fatalf("expected fetch after negUntil expiry, got arr=%+v ok=%v", arr, ok)
		}
	})

	t.Run("fetchGironaAppBusWithDir inflight waiter wake-up and ctx cancellation", func(t *testing.T) {
		setupGironaTestEnv(t)
		key := "1|anada|15020"

		// Case A: waiter wakes up when inflight closes and reads populated cache entry.
		chA := make(chan struct{})
		gironaCache.mu.Lock()
		gironaCache.inflight[key] = chA
		gironaCache.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(1)
		var gotArr []gironaArrival
		var gotOK bool
		go func() {
			defer wg.Done()
			gotArr, _, gotOK = fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15020", now)
		}()
		time.Sleep(15 * time.Millisecond)
		gironaCache.mu.Lock()
		gironaCache.entries[key] = gironaCacheEntry{at: now, arrivals: []gironaArrival{{MinutesAway: 7, RealTime: true}}}
		delete(gironaCache.inflight, key)
		gironaCache.mu.Unlock()
		close(chA)
		wg.Wait()
		if !gotOK || len(gotArr) != 1 || gotArr[0].MinutesAway != 7 {
			t.Fatalf("expected waiter to get cached 7-min arrival, got %+v ok=%v", gotArr, gotOK)
		}

		// Case B: waiter cancels while inflight channel remains open.
		keyB := "1|anada|15021"
		chB := make(chan struct{})
		gironaCache.mu.Lock()
		gironaCache.inflight[keyB] = chB
		gironaCache.mu.Unlock()
		t.Cleanup(func() {
			gironaCache.mu.Lock()
			delete(gironaCache.inflight, keyB)
			gironaCache.mu.Unlock()
			close(chB)
		})

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, ok := fetchGironaAppBusWithDir(ctx, "1", "anada", "0", "15021", now); ok {
			t.Fatal("expected false when waiter context is cancelled")
		}
	})

	t.Run("fetchGironaAppBusWithDir error branches", func(t *testing.T) {
		// 1. Invalid URL
		setupGironaTestEnv(t)
		gironaAppBusURL = "http://[::1]:badport"
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15030", now); ok {
			t.Fatal("expected false for invalid URL")
		}

		// 2. Transport error sets negUntil
		setupGironaTestEnv(t)
		gironaAppBusURL = "http://girona-bus-err.test/busos_json.php"
		bk1 := "girona:" + upstreamHostKey(gironaAppBusURL)
		upstreamGuard.reset(bk1)
		t.Cleanup(func() { upstreamGuard.reset(bk1) })
		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("network unreachable")
		}))
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15031", now); ok {
			t.Fatal("expected false on transport error")
		}

		// 3. Retryable HTTP 429 with Retry-After > gironaNegTTL
		setupGironaTestEnv(t)
		gironaAppBusURL = "http://girona-bus-429.test/busos_json.php"
		bk2 := "girona:" + upstreamHostKey(gironaAppBusURL)
		upstreamGuard.reset(bk2)
		t.Cleanup(func() { upstreamGuard.reset(bk2) })
		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			h := make(http.Header)
			h.Set("Retry-After", "60")
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Body:       io.NopCloser(strings.NewReader("")),
				Header:     h,
			}, nil
		}))
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15032", now); ok {
			t.Fatal("expected false on 429")
		}

		// 4. Body read error
		setupGironaTestEnv(t)
		gironaAppBusURL = "http://girona-bus-bodyerr.test/busos_json.php"
		bk3 := "girona:" + upstreamHostKey(gironaAppBusURL)
		upstreamGuard.reset(bk3)
		t.Cleanup(func() { upstreamGuard.reset(bk3) })
		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       errReadCloser{err: io.ErrUnexpectedEOF},
				Header:     make(http.Header),
			}, nil
		}))
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15033", now); ok {
			t.Fatal("expected false on body read error")
		}

		// 5. Invalid JSON payload on HTTP 200
		setupGironaTestEnv(t)
		gironaAppBusURL = "http://girona-bus-badjson.test/busos_json.php"
		bk4 := "girona:" + upstreamHostKey(gironaAppBusURL)
		upstreamGuard.reset(bk4)
		t.Cleanup(func() { upstreamGuard.reset(bk4) })
		withTestRTTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("{bad-json")),
				Header:     make(http.Header),
			}, nil
		}))
		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15034", now); ok {
			t.Fatal("expected false on invalid JSON body")
		}
	})

	t.Run("fetchGironaAppBusWithDir cache TTL purge and oldest eviction", func(t *testing.T) {
		setupGironaTestEnv(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"contingut":"<div>2 min</div>"}`))
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)
		gironaAppBusURL = srv.URL
		bk := "girona:" + upstreamHostKey(srv.URL)
		upstreamGuard.reset(bk)
		t.Cleanup(func() { upstreamGuard.reset(bk) })

		// Fill with gironaCacheMaxEntries expired entries -> purged on write.
		gironaCache.mu.Lock()
		for i := 0; i < gironaCacheMaxEntries; i++ {
			gironaCache.entries[fmt.Sprintf("expired|%d", i)] = gironaCacheEntry{at: now.Add(-2 * time.Minute)}
		}
		gironaCache.mu.Unlock()

		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15040", now); !ok {
			t.Fatal("expected fetch ok after expired cache purge")
		}
		gironaCache.mu.Lock()
		gotAfterPurge := len(gironaCache.entries)
		gironaCache.mu.Unlock()
		if gotAfterPurge != 1 {
			t.Fatalf("expected 1 entry after expired purge, got %d", gotAfterPurge)
		}

		// Fill with gironaCacheMaxEntries fresh entries -> oldest entry is evicted.
		gironaCache.mu.Lock()
		gironaCache.entries = map[string]gironaCacheEntry{}
		for i := 0; i < gironaCacheMaxEntries; i++ {
			gironaCache.entries[fmt.Sprintf("fresh|%d", i)] = gironaCacheEntry{
				at: now.Add(-time.Duration(i+1) * time.Millisecond),
			}
		}
		gironaCache.mu.Unlock()

		if _, _, ok := fetchGironaAppBusWithDir(context.Background(), "1", "anada", "0", "15041", now); !ok {
			t.Fatal("expected fetch ok after oldest-entry eviction")
		}
		gironaCache.mu.Lock()
		_, oldestStillPresent := gironaCache.entries[fmt.Sprintf("fresh|%d", gironaCacheMaxEntries-1)]
		finalLen := len(gironaCache.entries)
		gironaCache.mu.Unlock()
		if oldestStillPresent {
			t.Fatal("expected oldest entry to be evicted when cache is full of fresh entries")
		}
		if finalLen != gironaCacheMaxEntries {
			t.Fatalf("expected cache len %d after eviction, got %d", gironaCacheMaxEntries, finalLen)
		}
	})
}

func TestGironaLiveDeparturesEdgePaths(t *testing.T) {
	t.Run("disabled flag and unmapped line return nil", func(t *testing.T) {
		setupGironaTestEnv(t)
		t.Setenv("ARRIBO_GIRONA", "0")
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, madrid)
		if got := gironaLiveDepartures(context.Background(), gironaAgencyID, rtLineStop{ID: "15001"}, "L1", "0", now); got != nil {
			t.Fatalf("expected nil when ARRIBO_GIRONA=0, got %s", toJSON(got))
		}

		t.Setenv("ARRIBO_GIRONA", "1")
		if got := gironaLiveDepartures(context.Background(), gironaAgencyID, rtLineStop{ID: "15001"}, "R1", "0", now); got != nil {
			t.Fatalf("expected nil for unmapped line R1, got %s", toJSON(got))
		}
	})

	t.Run("zero fetchedAt and a.FetchedAt defaults across single, opposite-dir, and multi-dir paths plus ClockHHMM", func(t *testing.T) {
		setupGironaTestEnv(t)
		zeroNow := time.Time{}
		stop := rtLineStop{ID: "15001", Name: "Stop 1"}

		// 1. Single-direction path with zero fetchedAt, zero a.FetchedAt, and a ClockHHMM scheduled entry alongside live.
		gironaCache.mu.Lock()
		gironaCache.entries["1|anada|15001"] = gironaCacheEntry{
			at: zeroNow,
			arrivals: []gironaArrival{
				{MinutesAway: 4, RealTime: true, Direction: "0"},
				{MinutesAway: 12, RealTime: false, ClockHHMM: "10:12", Direction: "0"},
			},
		}
		gironaCache.mu.Unlock()

		outSingle := gironaLiveDepartures(context.Background(), gironaAgencyID, stop, "L1", "0", zeroNow)
		if outSingle == nil {
			t.Fatal("expected single-direction departures")
		}
		deps := outSingle.Arr("departures")
		if len(deps) != 2 || deps[1].(*Obj).Str("departureTime") != "10:12" {
			t.Fatalf("expected 2 departures with ClockHHMM 10:12, got %s", toJSON(deps))
		}

		// 2. Opposite-direction fallback path with zero altFetchedAt and zero a.FetchedAt.
		resetGironaCachesForTest()
		gironaCache.mu.Lock()
		gironaCache.entries["1|anada|15001"] = gironaCacheEntry{
			at:       zeroNow,
			arrivals: []gironaArrival{{MinutesAway: 15, RealTime: false, ClockHHMM: "10:15", Direction: "0"}},
		}
		gironaCache.entries["1|tornada|15001"] = gironaCacheEntry{
			at:       zeroNow,
			arrivals: []gironaArrival{{MinutesAway: 3, RealTime: true, Direction: "1"}},
		}
		gironaCache.mu.Unlock()

		outFallback := gironaLiveDepartures(context.Background(), gironaAgencyID, stop, "L1", "0", zeroNow)
		if outFallback == nil {
			t.Fatal("expected opposite-direction fallback departures")
		}
		if fbDeps := outFallback.Arr("departures"); len(fbDeps) != 1 || fbDeps[0].(*Obj).Str("direction") != "0" {
			t.Fatalf("expected fallback departure stamped with requested dir 0, got %s", toJSON(fbDeps))
		}

		// 3. Multi-direction concurrent path (direction="") with zero fetchedAt and zero a.FetchedAt.
		outMulti := gironaLiveDepartures(context.Background(), gironaAgencyID, stop, "L1", "", zeroNow)
		if outMulti == nil || len(outMulti.Arr("departures")) != 2 {
			t.Fatalf("expected 2 multi-direction departures, got %v", outMulti)
		}
	})
}

// --- 3. Live bus estimation, line caching, and poller backoff helpers ---

func TestGironaEstimateLineBusRecordsEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	stops := []*rtLineStop{
		{ID: "S1", Name: "Stop 1", Lat: 41.970, Lon: 2.820},
		{ID: "S2", Name: "Stop 2", Lat: 41.980, Lon: 2.825},
		{ID: "S3", Name: "Stop 3", Lat: 41.990, Lon: 2.830},
	}

	t.Run("empty inputs and empty slice materialization", func(t *testing.T) {
		if got := gironaEstimateLineBusRecords("", rtRoute{Code: "L1"}, nil, "both", nil, now); len(got) != 0 {
			t.Fatalf("expected empty records for nil profile, got %d", len(got))
		}
		out := gironaEstimateLineBusesFromSamples("", rtRoute{Code: "L1"}, &rtLineProfile{}, "both", nil, now)
		if out == nil || len(out) != 0 {
			t.Fatalf("expected non-nil empty []any slice, got %#v", out)
		}
	})

	t.Run("defaults, direction filter, empty stops, age and remaining-seconds clamping", func(t *testing.T) {
		prof := &rtLineProfile{
			Code: "L1",
			Directions: []rtLineDirection{
				{DirectionID: 0, Headsign: "Dir 0", Stops: stops},
				{DirectionID: 1, Headsign: "Dir 1", Stops: stops}, // skipped by direction="0"
				{DirectionID: 0, Headsign: "Empty", Stops: nil},   // skipped by len(d.Stops)==0
			},
		}
		samples := map[string][]gironaArrival{
			// Future FetchedAt -> ageSec < 0 clamped to 0.
			"0\x00S2": {
				{MinutesAway: 4, RealTime: true, FetchedAt: now.Add(30 * time.Second)},
			},
			// Stale (> gironaLineMaxAge) skipped; elapsed (< -30s) skipped;
			// slightly negative remSec (-10s >= -30s) clamped to 0 -> STOPPED_AT.
			"0\x00S3": {
				{MinutesAway: 5, RealTime: true, FetchedAt: now.Add(-gironaLineMaxAge - time.Second)},
				{MinutesAway: 0, RealTime: true, FetchedAt: now.Add(-45 * time.Second)},
				{MinutesAway: 0, RealTime: true, FetchedAt: now.Add(-10 * time.Second)},
			},
			"1\x00S2": {
				{MinutesAway: 3, RealTime: true, FetchedAt: now},
			},
		}

		// Empty agencyID, Color, and TextColor exercise default fallbacks.
		recs := gironaEstimateLineBusRecords("", rtRoute{Code: "L1"}, prof, "0", samples, now)
		if len(recs) != 2 {
			t.Fatalf("expected 2 records (clamped STOPPED_AT + future-clamped IN_TRANSIT_TO), got %d", len(recs))
		}

		var sawStopped, sawInTransit bool
		for _, r := range recs {
			if r.base.Str("agencyId") != gironaAgencyID {
				t.Errorf("expected default agencyId %q, got %q", gironaAgencyID, r.base.Str("agencyId"))
			}
			if r.base.Str("color") != "#007a5a" || r.base.Str("textColor") != "#FFFFFF" {
				t.Errorf("expected default colors, got color=%q textColor=%q", r.base.Str("color"), r.base.Str("textColor"))
			}
			if r.base.Str("direction") != "0" {
				t.Errorf("expected only direction 0, got %q", r.base.Str("direction"))
			}
			switch r.base.Str("currentStatus") {
			case "STOPPED_AT":
				sawStopped = true
			case "IN_TRANSIT_TO":
				sawInTransit = true
				if r.base.Num("predictionAgeSec") != 0 {
					t.Errorf("expected negative age clamped to 0, got %v", r.base.Get("predictionAgeSec"))
				}
			}
		}
		if !sawStopped || !sawInTransit {
			t.Fatalf("expected both STOPPED_AT and IN_TRANSIT_TO records, got sawStopped=%v sawInTransit=%v", sawStopped, sawInTransit)
		}
	})
}

func TestGironaBusLineBusRecordsEdgePaths(t *testing.T) {
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, madrid)

	t.Run("early guard returns and empty slice materialization", func(t *testing.T) {
		setupGironaTestEnv(t)
		op := &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Profiles: map[string]*rtLineProfile{
				"L1": {Code: "L1", Directions: nil},
			},
		}

		// Disabled flag
		t.Setenv("ARRIBO_GIRONA", "0")
		if got := gironaBusLineBuses(context.Background(), gironaAgencyID, op, "L1", "both", now); got == nil || len(got) != 0 {
			t.Fatalf("expected non-nil empty []any when disabled, got %#v", got)
		}
		t.Setenv("ARRIBO_GIRONA", "1")

		// Nil op / nil Profiles
		if got := gironaBusLineBusRecords(context.Background(), gironaAgencyID, nil, "L1", "both", now); got != nil {
			t.Fatalf("expected nil for nil op, got %+v", got)
		}
		// Empty agencyID defaults to gironaAgencyID; unmapped line returns nil.
		if got := gironaBusLineBusRecords(context.Background(), "", op, "R1", "both", now); got != nil {
			t.Fatalf("expected nil for unmapped line R1, got %+v", got)
		}
		// Missing profile and empty Directions profile return nil.
		if got := gironaBusLineBusRecords(context.Background(), gironaAgencyID, op, "L2", "both", now); got != nil {
			t.Fatalf("expected nil for missing profile L2, got %+v", got)
		}
		if got := gironaBusLineBusRecords(context.Background(), gironaAgencyID, op, "L1", "both", now); got != nil {
			t.Fatalf("expected nil for empty Directions profile, got %+v", got)
		}
	})

	t.Run("missing route fallback, direction filter, dirWord fallback, empty stop ID, zero reqs", func(t *testing.T) {
		setupGironaTestEnv(t)
		op := &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Lines:    nil, // forces route.Code = code fallback
			Profiles: map[string]*rtLineProfile{
				"L1": {
					Code: "L1",
					Directions: []rtLineDirection{
						{DirectionID: 1, Stops: []*rtLineStop{{ID: "15001", Name: "Skipped Dir"}}},
						{DirectionID: 2, Stops: []*rtLineStop{{ID: "", Name: "Empty ID"}, {ID: "BAD_CODE", Name: "Unmapped"}}},
					},
				},
			},
		}
		// Requesting direction="2" skips dir 1, falls back dirWord="anada" for dir 2,
		// skips empty stop ID and non-numeric BAD_CODE -> zero reqs -> returns nil.
		if got := gironaBusLineBusRecords(context.Background(), "", op, "L1", "2", now); got != nil {
			t.Fatalf("expected nil when zero eligible stops remain, got %+v", got)
		}
	})

	t.Run("cancelled context in semaphore wait", func(t *testing.T) {
		setupGironaTestEnv(t)
		// 6 stops so >4 goroutines contend on the 4-slot semaphore while ctx is cancelled.
		stops := make([]*rtLineStop, 6)
		for i := range stops {
			stops[i] = &rtLineStop{
				ID:   fmt.Sprintf("1510%d", i),
				Name: fmt.Sprintf("Stop %d", i),
				Lat:  41.97 + float64(i)*0.005,
				Lon:  2.82,
			}
		}
		op := &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Profiles: map[string]*rtLineProfile{
				"L1": {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: stops}}},
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = gironaBusLineBusRecords(ctx, gironaAgencyID, op, "L1", "0", now)
	})

	t.Run("zero fetchedAt defaults, TMG live hit, and gironaLineCache TTL purge + full eviction", func(t *testing.T) {
		setupGironaTestEnv(t)
		zeroNow := time.Time{}
		op := &rtCatalogOp{
			AgencyID: gironaAgencyID,
			Lines:    nil, // exercises route.Code = code
			Profiles: map[string]*rtLineProfile{
				"L1": {
					Code: "L1",
					Directions: []rtLineDirection{{
						DirectionID: 0,
						Headsign:    "Avellaneda",
						Stops: []*rtLineStop{
							{ID: "15201", Name: "Stop 1", Lat: 41.970, Lon: 2.820},
							{ID: "15202", Name: "Stop 2", Lat: 41.985, Lon: 2.825},
						},
					}},
				},
			},
		}
		gironaCache.mu.Lock()
		gironaCache.entries["1|anada|15201"] = gironaCacheEntry{
			at:       zeroNow,
			arrivals: []gironaArrival{{MinutesAway: 4, RealTime: true}},
		}
		gironaCache.entries["1|anada|15202"] = gironaCacheEntry{
			at:       zeroNow,
			arrivals: []gironaArrival{{MinutesAway: 8, RealTime: true}},
		}
		gironaCache.mu.Unlock()

		// 1. Fill gironaLineCache with gironaLineCacheMax expired entries -> purged on write.
		gironaLineCache.mu.Lock()
		for i := 0; i < gironaLineCacheMax; i++ {
			gironaLineCache.entries[fmt.Sprintf("expired|%d", i)] = gironaLineCacheEntry{at: zeroNow.Add(-2 * time.Minute)}
		}
		gironaLineCache.mu.Unlock()

		recs := gironaBusLineBusRecords(context.Background(), gironaAgencyID, op, "L1", "0", zeroNow)
		if len(recs) == 0 {
			t.Fatal("expected estimated bus records from zero-timestamp cache entries")
		}
		gironaLineCache.mu.Lock()
		lenAfterPurge := len(gironaLineCache.entries)
		gironaLineCache.mu.Unlock()
		if lenAfterPurge != 1 {
			t.Fatalf("expected 1 line-cache entry after expired purge, got %d", lenAfterPurge)
		}

		// 2. Fill gironaLineCache with gironaLineCacheMax fresh entries -> the oldest goes on write.
		gironaLineCache.mu.Lock()
		gironaLineCache.entries = map[string]gironaLineCacheEntry{}
		for i := 0; i < gironaLineCacheMax; i++ {
			gironaLineCache.entries[fmt.Sprintf("fresh|%d", i)] = gironaLineCacheEntry{at: zeroNow.Add(time.Duration(i-gironaLineCacheMax) * time.Millisecond)}
		}
		gironaLineCache.mu.Unlock()

		recs2 := gironaBusLineBusRecords(context.Background(), gironaAgencyID, op, "L1", "0", zeroNow)
		if len(recs2) == 0 {
			t.Fatal("expected estimated bus records after full line-cache eviction")
		}
		gironaLineCache.mu.Lock()
		lenAfterEvict := len(gironaLineCache.entries)
		_, oldest := gironaLineCache.entries["fresh|0"]
		_, second := gironaLineCache.entries["fresh|1"]
		_, asked := gironaLineCache.entries[gironaAgencyID+"\x00L1\x000"]
		gironaLineCache.mu.Unlock()
		if lenAfterEvict != gironaLineCacheMax || oldest || !second || !asked {
			t.Fatalf("a full gironaLineCache gives the place of its oldest line to the new one: %d lines, oldest %v, second %v, new %v", lenAfterEvict, oldest, second, asked)
		}
	})
}

func TestGironaPollerBackoffAndInterleaveBounds(t *testing.T) {
	t.Run("gironaInterleavePollTargets with longer TEISA slice", func(t *testing.T) {
		tmg := []gironaPollTarget{{agencyID: gironaAgencyID, code: "L1"}}
		teisa := []gironaPollTarget{
			{agencyID: gencatBusAgencyID, code: "L0968"},
			{agencyID: gencatBusAgencyID, code: "L1383"},
			{agencyID: gencatBusAgencyID, code: "L1665"},
		}
		got := gironaInterleavePollTargets(tmg, teisa)
		want := []string{"girona:L1", "gencat_bus:L0968", "gencat_bus:L1383", "gencat_bus:L1665"}
		if len(got) != len(want) {
			t.Fatalf("len = %d, want %d", len(got), len(want))
		}
		for i, w := range want {
			if s := got[i].agencyID + ":" + got[i].code; s != w {
				t.Errorf("got[%d] = %q, want %q", i, s, w)
			}
		}
	})

	t.Run("recordResult shift capped at 3", func(t *testing.T) {
		b := newGironaPollerBackoff()
		now := time.Date(2026, 12, 17, 10, 0, 0, 0, madrid)
		// 10 consecutive empty polls -> streak=10, shift=6 -> capped at 3 (1<<3 = 8 * gironaPollStep).
		for i := 0; i < 10; i++ {
			b.recordResult(gironaAgencyID, "girona:L1", 0, now)
		}
		wantDue := now.Add(gironaPollStep * 8)
		if got := b.nextDue[gironaAgencyID]; !got.Equal(wantDue) {
			t.Errorf("nextDue = %v, want %v (capped at 8*gironaPollStep)", got, wantDue)
		}
	})

	t.Run("pickNext empty targets and wait bounds", func(t *testing.T) {
		b := newGironaPollerBackoff()
		now := time.Date(2026, 12, 17, 10, 0, 0, 0, madrid)
		cursor := 0

		// Empty target slice -> ok=false, wait=gironaPollStep.
		if _, ok, wait := b.pickNext(nil, &cursor, now); ok || wait != gironaPollStep {
			t.Fatalf("empty targets: got ok=%v wait=%v, want false, %v", ok, wait, gironaPollStep)
		}

		targets := []gironaPollTarget{{agencyID: gironaAgencyID, code: "L1"}}

		// Wait smaller than gironaPollStep is clamped up to gironaPollStep.
		b.nextDue[gironaAgencyID] = now.Add(2 * time.Second)
		if _, ok, wait := b.pickNext(targets, &cursor, now); ok || wait != gironaPollStep {
			t.Fatalf("short wait clamp: got ok=%v wait=%v, want false, %v", ok, wait, gironaPollStep)
		}

		// Wait larger than gironaPollStep*8 is clamped down to gironaPollStep*8.
		b.nextDue[gironaAgencyID] = now.Add(10 * time.Minute)
		if _, ok, wait := b.pickNext(targets, &cursor, now); ok || wait != gironaPollStep*8 {
			t.Fatalf("long wait clamp: got ok=%v wait=%v, want false, %v", ok, wait, gironaPollStep*8)
		}
	})
}
