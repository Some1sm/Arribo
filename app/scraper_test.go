package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodeEntities(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "catalan_and_spanish_named_entities",
			in:   "Matar&oacute; &middot; Pla&ccedil;a d&agrave;l &eacute;s &egrave;poca &aacute;rea &iacute;ndex &ograve;ptica &uacute;s Espa&ntilde;a",
			want: "Mataró · Plaça dàl és època área índex òptica ús España",
		},
		{
			name: "uppercase_and_punctuation_named_entities",
			in:   "&Aacute;&Eacute;&Iacute;&Oacute;&Uacute;&nbsp;&ocute;&quot;&amp;",
			want: "ÁÉÍÓÚ ó\"&",
		},
		{
			name: "numeric_entities_and_wraparound",
			in:   "Matar&#243; &#231; &#65; &#65601;",
			want: "Mataró ç A A",
		},
		{
			name: "unknown_named_entities_pass_through",
			in:   "L&apos;Hospitalet &unknown; &copy; plain",
			want: "L&apos;Hospitalet &unknown; &copy; plain",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodeEntities(tc.in); got != tc.want {
				t.Fatalf("decodeEntities(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFetchTimetablePageRedirectsAndBackoff(t *testing.T) {
	prevRoot := appRoot
	appRoot = filepath.Clean("..")
	upstreamGuard.resetAll()
	t.Cleanup(func() {
		upstreamGuard.resetAll()
		appRoot = prevRoot
	})

	t.Run("follows_same_host_redirect", func(t *testing.T) {
		upstreamGuard.resetAll()
		var hops atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hops.Add(1)
			if r.URL.Path == "/start" {
				http.Redirect(w, r, "/final", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("horari final"))
		}))
		defer srv.Close()

		got, err := fetchTimetablePage(srv.URL + "/start")
		if err != nil {
			t.Fatalf("fetchTimetablePage failed: %v", err)
		}
		if got != "horari final" {
			t.Fatalf("got %q, want %q", got, "horari final")
		}
		if hops.Load() != 2 {
			t.Fatalf("hops = %d, want 2", hops.Load())
		}
	})

	t.Run("rejects_cross_host_and_non_http_redirects", func(t *testing.T) {
		for _, target := range []string{"http://evil.example/timetable", "ftp://127.0.0.1/timetable"} {
			t.Run(target, func(t *testing.T) {
				upstreamGuard.resetAll()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Location", target)
					w.WriteHeader(http.StatusFound)
				}))
				defer srv.Close()

				_, err := fetchTimetablePage(srv.URL + "/start")
				if err == nil || !strings.Contains(err.Error(), "outside allowed host") {
					t.Fatalf("err = %v, want 'outside allowed host'", err)
				}
			})
		}
	})

	t.Run("enforces_10_hop_redirect_cap", func(t *testing.T) {
		upstreamGuard.resetAll()
		var hops atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hops.Add(1)
			http.Redirect(w, r, "/loop/"+strconv.Itoa(int(n)), http.StatusFound)
		}))
		defer srv.Close()

		_, err := fetchTimetablePage(srv.URL + "/loop/0")
		if err == nil || !strings.Contains(err.Error(), "too many redirects") {
			t.Fatalf("err = %v, want 'too many redirects'", err)
		}
		if hops.Load() != 10 {
			t.Fatalf("hops = %d, want 10", hops.Load())
		}
	})

	t.Run("records_upstream_backoff_on_non_200", func(t *testing.T) {
		upstreamGuard.resetAll()
		t.Cleanup(func() { upstreamGuard.resetAll() })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatalf("url.Parse failed: %v", err)
		}
		backoffKey := "scraper:" + strings.ToLower(u.Hostname())

		_, err = fetchTimetablePage(srv.URL + "/timetable")
		if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
			t.Fatalf("err = %v, want HTTP 503 error", err)
		}
		if !upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected upstreamGuard cooldown recorded for %q", backoffKey)
		}
	})

	t.Run("rejects_invalid_initial_url", func(t *testing.T) {
		upstreamGuard.resetAll()
		_, err := fetchTimetablePage("://bad-url")
		if err == nil || !strings.Contains(err.Error(), "invalid timetable URL") {
			t.Fatalf("err = %v, want 'invalid timetable URL'", err)
		}
	})

	t.Run("rejects_bad_redirect_location_header", func(t *testing.T) {
		upstreamGuard.resetAll()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "://bad-redirect")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()

		_, err := fetchTimetablePage(srv.URL + "/start")
		if err == nil || (!strings.Contains(err.Error(), "Location") && !strings.Contains(err.Error(), "invalid redirect location")) {
			t.Fatalf("err = %v, want bad redirect location error", err)
		}
	})

	t.Run("waits_for_active_cooldown_and_clears_on_success", func(t *testing.T) {
		upstreamGuard.resetAll()
		t.Cleanup(func() { upstreamGuard.resetAll() })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = w.Write([]byte{'M', 'a', 't', 'a', 'r', 0xf3})
		}))
		defer srv.Close()

		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatalf("url.Parse failed: %v", err)
		}
		backoffKey := "scraper:" + strings.ToLower(u.Hostname())
		upstreamGuard.recordFailure(backoffKey, http.StatusServiceUnavailable, "", upstreamBackoffConfig{
			Base: 25 * time.Millisecond,
			Min:  25 * time.Millisecond,
			Max:  50 * time.Millisecond,
		})

		start := time.Now()
		got, err := fetchTimetablePage(srv.URL + "/ok")
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("fetchTimetablePage failed: %v", err)
		}
		if got != "Mataró" {
			t.Fatalf("got %q, want %q", got, "Mataró")
		}
		if elapsed < 15*time.Millisecond {
			t.Fatalf("expected cooldown wait >= 15ms, got %v", elapsed)
		}
		if upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected cooldown cleared after 200 OK")
		}
	})

	t.Run("returns_transport_error_on_closed_server", func(t *testing.T) {
		upstreamGuard.resetAll()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := srv.URL + "/closed"
		srv.Close()

		if _, err := fetchTimetablePage(closedURL); err == nil {
			t.Fatal("expected transport error against closed server")
		}
	})

	t.Run("rejects_oversized_response_body", func(t *testing.T) {
		upstreamGuard.resetAll()
		oversized := bytes.Repeat([]byte("a"), defaultMaxBodyBytes+1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(oversized)
		}))
		defer srv.Close()

		_, err := fetchTimetablePage(srv.URL + "/huge")
		if err == nil {
			t.Fatal("expected error for oversized body")
		}
	})
}

func TestDecodeTimetableBodyAndPaths(t *testing.T) {
	prevRoot := appRoot
	tmp := t.TempDir()
	appRoot = tmp
	t.Cleanup(func() { appRoot = prevRoot })

	if got := scraperOutputPath(); got != filepath.Join(tmp, "src", "data", "mataro_schedules.seasons.json") {
		t.Fatalf("scraperOutputPath() = %q", got)
	}
	if got := scraperCurrentPath(); got != filepath.Join(tmp, "src", "data", "mataro_schedules.json") {
		t.Fatalf("scraperCurrentPath() = %q", got)
	}

	latin1 := []byte{'M', 'a', 't', 'a', 'r', 0xf3}
	if got := decodeTimetableBody(latin1, "text/html; charset=iso-8859-1"); got != "Mataró" {
		t.Fatalf("iso-8859-1 decode = %q, want Mataró", got)
	}
	if got := decodeTimetableBody(latin1, ""); got != "Mataró" {
		t.Fatalf("invalid-utf8 fallback decode = %q, want Mataró", got)
	}
	if got := decodeTimetableBody([]byte("Mataró"), ""); got != "Mataró" {
		t.Fatalf("utf8 default decode = %q, want Mataró", got)
	}
	if got := decodeTimetableBody([]byte("Mataró"), "text/html; charset=utf8"); got != "Mataró" {
		t.Fatalf("utf8 explicit decode = %q, want Mataró", got)
	}
}

func TestMedianOffsetSec(t *testing.T) {
	cases := []struct {
		name string
		from []string
		to   []string
		want any
	}{
		{
			name: "all_invalid_returns_nil",
			from: []string{"", "--", "bad"},
			to:   []string{"08:05", "bad", ""},
			want: nil,
		},
		{
			name: "odd_count_with_length_mismatch",
			from: []string{"08:00", "09:00", "10:00", "11:00"},
			to:   []string{"08:10", "09:05", "10:20"},
			want: 600.0, // sorted diffs: [300, 600, 1200]
		},
		{
			name: "even_count_rounds_midpoint",
			from: []string{"08:00", "09:00", "10:00", "11:00"},
			to:   []string{"08:05", "09:06", "10:08", "11:10"},
			want: 420.0, // sorted diffs: [300, 360, 480, 600] -> (360+480)/2 = 420
		},
		{
			name: "midnight_rollover",
			from: []string{"23:55", "23:58"},
			to:   []string{"00:05", "00:09"},
			want: 630.0, // diffs: [600, 660] -> 630
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := medianOffsetSec(tc.from, tc.to)
			if got != tc.want {
				t.Fatalf("medianOffsetSec(%v, %v) = %#v, want %#v", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

func TestDirectionStopAndBlockHelpers(t *testing.T) {
	t.Run("directionsOf_errors_and_success", func(t *testing.T) {
		if _, err := directionsOf(nil); !errors.Is(err, errTypeError) {
			t.Fatalf("directionsOf(nil) err = %v, want errTypeError", err)
		}
		if _, err := directionsOf(O("directions", "bad")); !errors.Is(err, errTypeError) {
			t.Fatalf("directionsOf(bad) err = %v, want errTypeError", err)
		}
		d := O("0", O())
		got, err := directionsOf(O("directions", d))
		if err != nil || got != d {
			t.Fatalf("directionsOf(valid) = (%v, %v)", got, err)
		}
	})

	t.Run("realDirectionKeys_filtering_and_errors", func(t *testing.T) {
		if _, err := realDirectionKeys(nil); !errors.Is(err, errTypeError) {
			t.Fatalf("realDirectionKeys(nil) err = %v", err)
		}
		line := O("directions", O(
			"21", O("name", "legacy"),
			"0", O("_invalid", true),
			"11", O("name", "dirA"),
			"12", O("name", "dirB"),
		))
		got, err := realDirectionKeys(line)
		if err != nil {
			t.Fatalf("realDirectionKeys err = %v", err)
		}
		if !reflect.DeepEqual(got, []string{"11", "12"}) {
			t.Fatalf("realDirectionKeys = %v, want [11 12]", got)
		}

		badLine := O("directions", O("0", nil))
		if _, err := realDirectionKeys(badLine); !errors.Is(err, errTypeError) {
			t.Fatalf("realDirectionKeys(nil dir) err = %v, want errTypeError", err)
		}
	})

	t.Run("stopsOf_errors_and_success", func(t *testing.T) {
		if _, err := stopsOf(nil); !errors.Is(err, errTypeError) {
			t.Fatalf("stopsOf(nil) err = %v", err)
		}
		if _, err := stopsOf(O("stops", "not-slice")); !errors.Is(err, errTypeError) {
			t.Fatalf("stopsOf(bad) err = %v", err)
		}
		stops := []any{O("id", "S1")}
		got, err := stopsOf(O("stops", stops))
		if err != nil || len(got) != 1 {
			t.Fatalf("stopsOf(valid) = (%v, %v)", got, err)
		}
	})

	makeDir := func(origin string, stopIDs ...string) *Obj {
		stops := make([]any, len(stopIDs))
		for i, id := range stopIDs {
			stops[i] = O("id", id)
		}
		return O("originStop", O("name", origin), "stops", stops)
	}

	t.Run("resolveBlocks_cases", func(t *testing.T) {
		if _, err := resolveBlocks(nil, 4, "Stop A"); !errors.Is(err, errTypeError) {
			t.Fatalf("resolveBlocks(nil) err = %v", err)
		}

		oneDir := O("directions", O(
			"21", makeDir("Ignored", "X1"),
			"bad", O("_invalid", true),
			"0", makeDir("Stop A", "S1", "S2"),
		))
		b, err := resolveBlocks(oneDir, 2, "Stop A")
		if err != nil || !strings.Contains(b.err, "expected 2 real directions, found 1") {
			t.Fatalf("oneDir resolveBlocks = (%+v, %v)", b, err)
		}

		missingStopsA := O("directions", O("0", O("originStop", O("name", "A")), "1", makeDir("B", "S1")))
		if _, err := resolveBlocks(missingStopsA, 1, "A"); !errors.Is(err, errTypeError) {
			t.Fatalf("missingStopsA err = %v", err)
		}
		missingStopsB := O("directions", O("0", makeDir("A", "S1"), "1", O("originStop", O("name", "B"))))
		if _, err := resolveBlocks(missingStopsB, 1, "A"); !errors.Is(err, errTypeError) {
			t.Fatalf("missingStopsB err = %v", err)
		}

		twoDirs := O("directions", O(
			"0", makeDir("Plaça d'A", "S1", "S2", "S3"),
			"1", makeDir("Estació B", "S3", "S1"),
		))

		b, err = resolveBlocks(twoDirs, 4, "Plaça d'A")
		if err != nil || !strings.Contains(b.err, "column count 4 != 3 + 2 stops") {
			t.Fatalf("col mismatch = (%+v, %v)", b, err)
		}

		// Swapped origins: header matches second direction ("1") after normalization.
		b, err = resolveBlocks(twoDirs, 5, "ESTACIO B!")
		if err != nil || b.err != "" {
			t.Fatalf("swapped resolveBlocks failed: (%+v, %v)", b, err)
		}
		if !reflect.DeepEqual(b.order, []string{"1", "0"}) || b.offsets["1"] != 0 || b.offsets["0"] != 2 {
			t.Fatalf("swapped blocks = %+v, want order=[1 0] offsets={1:0 0:2}", b)
		}

		// Normal order: header matches first direction ("0").
		b, err = resolveBlocks(twoDirs, 5, "placa da")
		if err != nil || b.err != "" {
			t.Fatalf("normal resolveBlocks failed: (%+v, %v)", b, err)
		}
		if !reflect.DeepEqual(b.order, []string{"0", "1"}) || b.offsets["0"] != 0 || b.offsets["1"] != 3 {
			t.Fatalf("normal blocks = %+v, want order=[0 1] offsets={0:0 1:3}", b)
		}

		// Unmatched header origin.
		b, err = resolveBlocks(twoDirs, 5, "Unknown Terminal")
		if err != nil || !strings.Contains(b.err, "matches neither direction") {
			t.Fatalf("unmatched header = (%+v, %v)", b, err)
		}

		// Missing originStop on first or second direction.
		noOriginA := O("directions", O("0", O("stops", []any{O("id", "S1")}), "1", makeDir("B", "S2")))
		if _, err := resolveBlocks(noOriginA, 2, "B"); !errors.Is(err, errTypeError) {
			t.Fatalf("noOriginA err = %v", err)
		}
		noOriginB := O("directions", O("0", makeDir("A", "S1"), "1", O("stops", []any{O("id", "S2")})))
		if _, err := resolveBlocks(noOriginB, 2, "B"); !errors.Is(err, errTypeError) {
			t.Fatalf("noOriginB err = %v", err)
		}
	})
}

func TestBuildSeasonDiffFieldsAndScrapeSeasons(t *testing.T) {
	makeTwoDirLine := func() *Obj {
		return O("directions", O(
			"0", O(
				"originStop", O("name", "Origin A"),
				"stops", []any{O("id", "A1"), O("id", "A2"), O("id", "A3")},
			),
			"1", O(
				"originStop", O("name", "Origin B"),
				"stops", []any{O("id", "B1"), O("id", "B2")},
			),
		))
	}

	makeHTML := func(origin, scriptBody string) string {
		return `<html><body><table><tr><td colspan="2" class="tc"><select></select></td><td colspan="4">` +
			origin + `</td></tr></table><script>` + scriptBody + `</script></body></html>`
	}

	t.Run("midnight_rollover_sorting_and_partial_rows", func(t *testing.T) {
		// Dir 0 has 3 stops (cols 00..02), Dir 1 has 2 stops (cols 03..04).
		// Row 0: midnight rollover 23:55 -> 00:05 -> 00:15
		// Row 1: earlier trip 08:00 -> 08:05 -> 08:12 (tests sorting before 23:55)
		// Row 2: empty/non-time row (skipped via !anyTime)
		// Row 3: partial trip with missing origin (included in dayTrips, skipped in departures)
		// Saturday (slot b) has only non-origin times -> len(departures)==0 -> omitted from schedules.
		html := makeHTML("Origin A", strings.Join([]string{
			`s00a = new Array('23:55','08:00','--','--');`,
			`s01a = new Array('00:05','08:05','--','09:10');`,
			`s02a = new Array('00:15','08:12','--','09:15');`,
			`s00b = new Array('--'); s01b = new Array('10:05'); s02b = new Array('10:10');`,
			`s03a = new Array('08:30'); s04a = new Array('08:40');`,
		}, "\n"))

		dirs, layoutErr, err := buildSeasonDiffFields(html, makeTwoDirLine())
		if err != nil || layoutErr != "" {
			t.Fatalf("buildSeasonDiffFields failed: layoutErr=%q err=%v", layoutErr, err)
		}
		d0 := dirs.ObjAt("0")
		deps := d0.ObjAt("schedules").Arr("weekday")
		if len(deps) != 2 || deps[0] != "08:00" || deps[1] != "23:55" {
			t.Fatalf("weekday departures = %v, want [08:00 23:55]", deps)
		}
		if !d0.ObjAt("schedules").IsUndef("saturday") {
			t.Fatalf("expected saturday schedule omitted when no origin departures")
		}
		trips := d0.ObjAt("dayTrips").Arr("weekday")
		if len(trips) != 3 {
			t.Fatalf("expected 3 weekday trips (sorted), got %d", len(trips))
		}
		// Last trip is the 23:55 rollover: [86100, 86700, 87300]
		rollTrip := trips[2].(*Obj).Arr("s")
		if rollTrip[0] != 86100.0 || rollTrip[1] != 86700.0 || rollTrip[2] != 87300.0 {
			t.Fatalf("rollover trip times = %v, want [86100 86700 87300]", rollTrip)
		}
		travel := d0.ObjAt("dayStopTravelSec").ObjAt("weekday")
		if travel.Num("A1") != 0 || travel.Num("A2") != 450 || travel.Num("A3") != 960 {
			t.Fatalf("travel offsets = %s, want A1=0 A2=450 A3=960", toJSON(travel))
		}
	})

	t.Run("misaligned_stop_offsets_returns_layout_error", func(t *testing.T) {
		// Stop A2 is +10m (600s), Stop A3 is +5m (300s) -> offsets decrease.
		html := makeHTML("Origin A", strings.Join([]string{
			`s00a = new Array('08:00');`,
			`s01a = new Array('08:10');`,
			`s02a = new Array('08:05');`,
			`s03a = new Array('08:00');`,
			`s04a = new Array('08:05');`,
		}, "\n"))
		_, layoutErr, err := buildSeasonDiffFields(html, makeTwoDirLine())
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !strings.Contains(layoutErr, "offsets decrease at stop A3") {
			t.Fatalf("layoutErr = %q, want offsets decrease error", layoutErr)
		}
	})

	t.Run("trip_times_decrease_over_60s_and_clamp_within_60s", func(t *testing.T) {
		// 25:00 (90000s) -> 00:00 (0s + 86400 = 86400s): prev - cur = 3600 > 60 -> misaligned layout error.
		htmlErr := makeHTML("Origin A", strings.Join([]string{
			`s00a = new Array('25:00');`,
			`s01a = new Array('00:00');`,
			`s02a = new Array('00:10');`,
			`s03a = new Array('08:00');`,
			`s04a = new Array('08:05');`,
		}, "\n"))
		_, layoutErr, err := buildSeasonDiffFields(htmlErr, makeTwoDirLine())
		if err != nil || !strings.Contains(layoutErr, "trip times decrease at stop A2") {
			t.Fatalf("expected trip times decrease layout error, got layoutErr=%q err=%v", layoutErr, err)
		}

		// 24:01 (86460s) -> 00:00 (86400s): prev - cur = 60 (not > 60) -> clamped to prev (86460s).
		// Include two normal trips so medianOffsetSec remains positive and non-decreasing.
		htmlClamp := makeHTML("Origin A", strings.Join([]string{
			`s00a = new Array('08:00','09:00','24:01');`,
			`s01a = new Array('08:05','09:05','00:00');`,
			`s02a = new Array('08:10','09:10','00:05');`,
			`s03a = new Array('08:00');`,
			`s04a = new Array('08:05');`,
		}, "\n"))
		dirs, layoutErr, err := buildSeasonDiffFields(htmlClamp, makeTwoDirLine())
		if err != nil || layoutErr != "" {
			t.Fatalf("expected clamp path to succeed, got layoutErr=%q err=%v", layoutErr, err)
		}
		trips := dirs.ObjAt("0").ObjAt("dayTrips").Arr("weekday")
		trip := trips[2].(*Obj).Arr("s")
		if trip[0] != 86460.0 || trip[1] != 86460.0 {
			t.Fatalf("clamped trip = %v, want [86460 86460 ...]", trip)
		}
	})

	t.Run("missing_column_and_bad_stop_type_return_type_error", func(t *testing.T) {
		// 5 columns total, but numbered 10..14 so offset 00 is missing.
		htmlMissingCol := makeHTML("Origin A", strings.Join([]string{
			`s10a = new Array('08:00'); s11a = new Array('08:05'); s12a = new Array('08:10');`,
			`s13a = new Array('08:00'); s14a = new Array('08:05');`,
		}, "\n"))
		if _, _, err := buildSeasonDiffFields(htmlMissingCol, makeTwoDirLine()); !errors.Is(err, errTypeError) {
			t.Fatalf("missing col err = %v, want errTypeError", err)
		}

		// Non-*Obj stop entry triggers stopID errTypeError.
		badStopLine := O("directions", O(
			"0", O("originStop", O("name", "Origin A"), "stops", []any{"not-an-obj"}),
			"1", O("originStop", O("name", "Origin B"), "stops", []any{O("id", "B1")}),
		))
		html2 := makeHTML("Origin A", `s00a = new Array('08:00'); s01a = new Array('08:05');`)
		if _, _, err := buildSeasonDiffFields(html2, badStopLine); !errors.Is(err, errTypeError) {
			t.Fatalf("bad stop err = %v, want errTypeError", err)
		}
	})

	t.Run("scrapeSeasons_fetch_error_type_error_and_layout_error", func(t *testing.T) {
		// Fetch error propagation.
		fetchErr := errors.New("boom")
		if _, err := scrapeSeasons(O(), func(string) (string, error) { return "", fetchErr }); !errors.Is(err, fetchErr) {
			t.Fatalf("scrapeSeasons fetch err = %v, want boom", err)
		}

		// Nil current -> buildSeasonDiffFields returns errTypeError.
		if _, err := scrapeSeasons(nil, func(string) (string, error) { return "", nil }); !errors.Is(err, errTypeError) {
			t.Fatalf("scrapeSeasons(nil) err = %v, want errTypeError", err)
		}

		// Layout error -> returns O("error", "L1 winter: ...") with nil error.
		cur := O("1", makeTwoDirLine())
		res, err := scrapeSeasons(cur, func(string) (string, error) { return "<html></html>", nil })
		if err != nil {
			t.Fatalf("scrapeSeasons layoutErr returned err = %v", err)
		}
		if !strings.HasPrefix(res.Str("error"), "L1 winter: ") {
			t.Fatalf("scrapeSeasons layoutErr = %s", toJSON(res))
		}
	})
}

func TestDiffAgainstShippedBranches(t *testing.T) {
	makeDirData := func(dep string, offset float64, tripTimes []any) *Obj {
		return O(
			"schedules", O("weekday", []any{dep}),
			"dayStopTravelSec", O("weekday", O("S1", 0.0, "S2", offset)),
			"dayTrips", O("weekday", []any{O("s", tripTimes)}),
		)
	}

	makeSeasons := func(dir0 *Obj) *Obj {
		winter := O()
		summer := O()
		for L := 1; L <= 8; L++ {
			lineObj := O("directions", O("0", dir0, "1", makeDirData("09:00", 300, []any{32400.0, 32700.0})))
			winter.Set(itoa(L), lineObj)
			summer.Set(itoa(L), lineObj)
		}
		return O("winter", winter, "summer", summer)
	}

	t.Run("nullish_inputs_return_type_error", func(t *testing.T) {
		if _, err := diffAgainstShipped(nil, O()); !errors.Is(err, errTypeError) {
			t.Fatalf("nil shipped err = %v", err)
		}
		if _, err := diffAgainstShipped(O(), Undefined); !errors.Is(err, errTypeError) {
			t.Fatalf("undef fresh err = %v", err)
		}
	})

	t.Run("missing_line_and_missing_direction", func(t *testing.T) {
		baseDir := makeDirData("08:00", 300, []any{28800.0, 29100.0})
		shipped := makeSeasons(baseDir)
		fresh := makeSeasons(baseDir)

		// Remove line 1 from shipped winter and direction "0" from shipped summer line 2.
		shipped.ObjAt("winter").Delete("1")
		shipped.ObjAt("summer").ObjAt("2").ObjAt("directions").Delete("0")

		diffs, err := diffAgainstShipped(shipped, fresh)
		if err != nil {
			t.Fatalf("diffAgainstShipped err = %v", err)
		}
		var sawMissingLine, sawMissingDir bool
		for _, d := range diffs {
			o := d.(*Obj)
			if o.Str("field") == "line" && o.Str("diff") == "Missing line" {
				sawMissingLine = true
			}
			if o.Str("field") == "direction" && o.Str("diff") == "Missing direction" {
				sawMissingDir = true
			}
		}
		if !sawMissingLine || !sawMissingDir {
			t.Fatalf("expected Missing line and Missing direction diffs, got %s", toJSON(diffs))
		}
	})

	t.Run("schedules_offsets_trip_count_and_trip_stop_times_diffs", func(t *testing.T) {
		shipped := makeSeasons(makeDirData("08:00", 300, []any{28800.0, 29100.0}))
		fresh := makeSeasons(makeDirData("08:00", 300, []any{28800.0, 29100.0}))

		// Line 1 winter dir 0: different departure, different offset, different trip stop time.
		fresh.ObjAt("winter").ObjAt("1").ObjAt("directions").Set("0", makeDirData("08:05", 360, []any{28800.0, 29160.0}))

		// Line 2 winter dir 0: different trip count.
		l2Dir := makeDirData("08:00", 300, []any{28800.0, 29100.0})
		l2Dir.ObjAt("dayTrips").Set("weekday", []any{
			O("s", []any{28800.0, 29100.0}),
			O("s", []any{30000.0, 30300.0}),
		})
		fresh.ObjAt("winter").ObjAt("2").ObjAt("directions").Set("0", l2Dir)

		diffs, err := diffAgainstShipped(shipped, fresh)
		if err != nil {
			t.Fatalf("diffAgainstShipped err = %v", err)
		}
		seen := map[string]bool{}
		for _, d := range diffs {
			o := d.(*Obj)
			seen[o.Str("field")+":"+o.Str("diff")] = true
		}
		for _, want := range []string{
			"schedules:departures: 1 shipped vs 1 fresh",
			"dayStopTravelSec:stop travel offsets differ",
			"dayTrips:trip stop times differ",
			"dayTrips:trip count: 1 shipped vs 2 fresh",
		} {
			if !seen[want] {
				t.Fatalf("missing diff %q in %s", want, toJSON(diffs))
			}
		}
	})

	t.Run("nullish_trip_element_returns_type_error", func(t *testing.T) {
		shipped := makeSeasons(makeDirData("08:00", 300, []any{28800.0, 29100.0}))
		fresh := makeSeasons(makeDirData("08:00", 300, []any{28800.0, 29100.0}))
		fresh.ObjAt("winter").ObjAt("1").ObjAt("directions").ObjAt("0").ObjAt("dayTrips").Set("weekday", []any{nil})

		if _, err := diffAgainstShipped(shipped, fresh); !errors.Is(err, errTypeError) {
			t.Fatalf("expected errTypeError on nullish trip element, got %v", err)
		}
	})
}

func TestFetchTimetablePageCtxAndScrapeSeasonsCtxDeadline(t *testing.T) {
	if driftCheckTotalTimeout != 60*time.Second {
		t.Fatalf("driftCheckTotalTimeout = %v, want 60s", driftCheckTotalTimeout)
	}
	if driftCheckPageTimeout != 30*time.Second {
		t.Fatalf("driftCheckPageTimeout = %v, want 30s", driftCheckPageTimeout)
	}

	t.Run("fetchTimetablePageCtx_respects_shorter_parent_deadline", func(t *testing.T) {
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(unblock)
			srv.Close()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := fetchTimetablePageCtx(ctx, srv.URL+"/slow")
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("fetchTimetablePageCtx took %v, expected abort near 80ms", elapsed)
		}
	})

	t.Run("scrapeSeasonsCtx_sequential_and_bounded_by_shared_deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
		defer cancel()

		var active atomic.Int32
		var maxConcurrent atomic.Int32
		var calls atomic.Int32

		start := time.Now()
		_, err := scrapeSeasonsCtx(ctx, O(), func(callCtx context.Context, _ string) (string, error) {
			cur := active.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer active.Add(-1)
			calls.Add(1)
			select {
			case <-callCtx.Done():
				return "", callCtx.Err()
			case <-time.After(5 * time.Second):
				return "<html></html>", nil
			}
		})
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("scrapeSeasonsCtx took %v, expected abort near 120ms", elapsed)
		}
		if maxConcurrent.Load() != 1 {
			t.Fatalf("expected sequential scraping (maxConcurrent=1), got %d", maxConcurrent.Load())
		}
		if calls.Load() != 1 {
			t.Fatalf("expected scrape to abort on first stalled page, got %d calls", calls.Load())
		}
	})
}
