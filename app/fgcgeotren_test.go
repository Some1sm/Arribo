package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const geotrenSample = `{"total_count": 2, "results": [
 {"id": "6c4b|6a2d", "lin": "S1", "tipus_unitat": "112", "ut": "1f2cc5fd027c",
  "ocupacio_mi_percent": "39", "ocupacio_mi_tram": "2", "ocupacio_ri_percent": "41", "ocupacio_m1_percent": "30", "ocupacio_m2_percent": "x"},
 {"id": "6c4b|682d", "lin": "S2", "tipus_unitat": "213", "ut": ""}]}`

func TestParseGeotren(t *testing.T) {
	at := time.Unix(1795546731, 0)
	units, err := parseGeotren([]byte(geotrenSample), at)
	if err != nil {
		t.Fatal(err)
	}
	u, ok := units["1f2cc5fd027c"]
	if len(units) != 1 || !ok || u.Series != "112" || len(u.Cars) != 3 || u.Cars[0].Car != "M1" || u.Cars[2].Car != "RI" {
		t.Fatalf("units: %+v", units)
	}
	o := fgcUnitJSON(units, "1f2cc5fd027c", at.Add(time.Minute))
	if o == nil || o.Get("series") != "112" || o.Get("occupancyPercent") != 37.0 || o.Get("occupancyBand") != "medium" || len(o.Get("cars").([]any)) != 3 {
		t.Errorf("unit: %s", toJSON(o))
	}
	if mi := o.Get("cars").([]any)[1].(*Obj); mi.Get("car") != "MI" || mi.Get("percent") != 39.0 || mi.Get("band") != "medium" {
		t.Errorf("MI car band missing: %s", toJSON(mi))
	}
	if byTrip := fgcUnitForDeparture(units, "6c4b|6a2d", "", at.Add(time.Minute)); byTrip == nil || byTrip.Get("occupancyBand") != "medium" {
		t.Errorf("fgcUnitForDeparture by tripId failed: %s", toJSON(byTrip))
	}
	if fgcUnitJSON(units, "1f2cc5fd027c", at.Add(fgcGeotrenMaxAge+time.Second)) != nil {
		t.Errorf("an old record is not shown")
	}
	if fgcUnitJSON(units, "", at) != nil || fgcUnitJSON(units, "nope", at) != nil {
		t.Errorf("unknown vehicle")
	}
	snap := &rtSnapshot{Units: units}
	v := &rtVehicle{VehicleID: "1f2cc5fd027c", LineCode: "S1", ObservedAt: at.Unix()}
	if j := trainJSON(reportOperators[1], snap, v, at); j.Get("unit") == nil {
		t.Errorf("trainJSON has no unit: %s", toJSON(j))
	}
}

func geotrenPageJSON(t *testing.T, offset, count int) []byte {
	t.Helper()
	results := make([]map[string]any, 0, count)
	for i := 0; i < count; i++ {
		id := offset + i
		results = append(results, map[string]any{
			"id":                  fmt.Sprintf("rec-%d", id),
			"lin":                 "S1",
			"tipus_unitat":        "112",
			"ut":                  fmt.Sprintf("ut-%04d", id),
			"ocupacio_m1_percent": "25",
		})
	}
	b, err := json.Marshal(map[string]any{
		"total_count": count,
		"results":     results,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPollGeotrenPartialFailurePreservesUnitsAndDrivesBackoff(t *testing.T) {
	var page0Mode, page1Mode atomic.Int32 // page0: 0=100 units, 1=503; page1: 0=2 units, 1=429(300s), 2=503, 3=malformed
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("offset") {
		case "":
			switch page0Mode.Load() {
			case 0:
				_, _ = w.Write(geotrenPageJSON(t, 0, 100))
			default:
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			}
		case "100":
			switch page1Mode.Load() {
			case 0:
				_, _ = w.Write(geotrenPageJSON(t, 100, 2))
			case 1:
				w.Header().Set("Retry-After", "300")
				http.Error(w, "rate limited", http.StatusTooManyRequests)
			case 2:
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			case 3:
				_, _ = w.Write([]byte(`{malformed-json`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}
	p := &rtPoller{
		src: rtSource{
			AgencyID:   "fgc",
			geotrenURL: srv.URL + "/records?limit=100",
		},
		guard: guard,
	}
	const geoKey = "rt:fgc:geotren"

	// 1. Page 1 HTTP 429 with Retry-After: 300 stores page 0 partial units and
	// returns the HTTP error to rtNextInterval without double-recording in guard.
	page0Mode.Store(0)
	page1Mode.Store(1)
	err := p.pollGeotren(context.Background())
	if err == nil {
		t.Fatal("expected error on page 1 HTTP 429")
	}
	var he *upstreamHTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusTooManyRequests || !he.HasRetry || he.RetryAfter != 300*time.Second {
		t.Fatalf("unexpected page 1 429 error: %#v", err)
	}
	gotUnits := p.geotren.Load()
	if gotUnits == nil || len(*gotUnits) != 100 {
		t.Fatalf("expected 100 partial units stored from page 0, got %v", gotUnits)
	}
	if guard.inCooldown(geoKey) {
		t.Fatal("pollGeotren must not record geoKey backoff directly before rtNextInterval")
	}
	// rtNextInterval records attempt 1 (Base=6m, Min=3m, rand=0.5 -> 270s) and honors Retry-After=300s.
	if d := rtNextInterval(guard, geoKey, fgcGeotrenEvery, err); d != 300*time.Second {
		t.Fatalf("rtNextInterval(page 1 429) = %v, want 300s", d)
	}

	// 2. Page 1 HTTP 503 stores partial units and escalates exponential backoff
	// (attempt 2: exp=12m, Min=3m, rand=0.5 -> 7m30s).
	page1Mode.Store(2)
	err = p.pollGeotren(context.Background())
	if err == nil {
		t.Fatal("expected error on page 1 HTTP 503")
	}
	if gotUnits = p.geotren.Load(); gotUnits == nil || len(*gotUnits) != 100 {
		t.Fatalf("expected 100 partial units stored on page 1 503, got %v", gotUnits)
	}
	if d := rtNextInterval(guard, geoKey, fgcGeotrenEvery, err); d != 450*time.Second {
		t.Fatalf("rtNextInterval(page 1 503 attempt 2) = %v, want 450s", d)
	}

	// 3. Page 1 parse error stores partial units and returns parse error.
	page1Mode.Store(3)
	err = p.pollGeotren(context.Background())
	if err == nil {
		t.Fatal("expected parse error on page 1 malformed JSON")
	}
	if gotUnits = p.geotren.Load(); gotUnits == nil || len(*gotUnits) != 100 {
		t.Fatalf("expected 100 partial units stored on page 1 parse error, got %v", gotUnits)
	}

	// 4. Full pagination recovery stores all 102 units and resets rtNextInterval.
	page1Mode.Store(0)
	if err = p.pollGeotren(context.Background()); err != nil {
		t.Fatalf("expected full pagination recovery, got %v", err)
	}
	snapFull := p.geotren.Load()
	if snapFull == nil || len(*snapFull) != 102 {
		t.Fatalf("expected 102 units on recovery, got %v", snapFull)
	}
	if d := rtNextInterval(guard, geoKey, fgcGeotrenEvery, nil); d != fgcGeotrenEvery {
		t.Fatalf("rtNextInterval(recovery) = %v, want %v", d, fgcGeotrenEvery)
	}
	if guard.inCooldown(geoKey) {
		t.Fatal("geoKey cooldown should clear after recovery")
	}

	// 5. Page 0 HTTP 503 preserves prior snapshot pointer and returns error.
	page0Mode.Store(1)
	if err = p.pollGeotren(context.Background()); err == nil {
		t.Fatal("expected error on page 0 HTTP 503")
	}
	if p.geotren.Load() != snapFull {
		t.Fatal("page 0 failure must preserve previous snapshot pointer")
	}
}

func TestPollGeotrenCanceledContextDoesNotActivateCooldown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(geotrenPageJSON(t, 0, 2))
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	guard := newUpstreamBackoff()
	p := &rtPoller{
		src: rtSource{
			AgencyID:   "fgc",
			geotrenURL: srv.URL + "/records?limit=100",
		},
		guard: guard,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.pollGeotren(ctx); err == nil {
		t.Fatal("expected error for canceled context")
	}
	if guard.inCooldown("rt:fgc:geotren") {
		t.Fatal("canceled context must not activate geotren cooldown")
	}
}

func TestParseGeotrenEdgeCases(t *testing.T) {
	at := time.Unix(1795546731, 0)

	if _, err := parseGeotren([]byte(`{bad json`), at); err == nil {
		t.Fatal("expected error for malformed JSON")
	}

	payload := `{"results": [
		{"ut": "u-str-true", "tipus_unitat": "113", "en_hora": "Sí", "estacionat_a": " PC ", "properes_parades": "[{\"parada\":\"PR\"},{\"parada\":\"GR\"}]", "origen": "PC", "desti": "NA", "dir": "A", "ocupacio_m1_percent": "-5", "ocupacio_m2_percent": "250", "ocupacio_ri_percent": "50"},
		{"ut": "u-str-false", "en_hora": "FALSE"},
		{"ut": "u-str-zero", "en_hora": "0"},
		{"ut": "u-str-no", "en_hora": " no "},
		{"ut": "u-str-unknown", "en_hora": "maybe"},
		{"ut": "u-bool-true", "en_hora": true},
		{"ut": "u-bool-false", "en_hora": false}
	]}`
	units, err := parseGeotren([]byte(payload), at)
	if err != nil {
		t.Fatalf("parseGeotren failed: %v", err)
	}

	uTrue := units["u-str-true"]
	if uTrue.OnTime == nil || !*uTrue.OnTime {
		t.Errorf("u-str-true OnTime = %v, want true", uTrue.OnTime)
	}
	if uTrue.StoppedAt != "PC" || uTrue.Origin != "PC" || uTrue.Destination != "NA" || uTrue.Dir != "A" {
		t.Errorf("unexpected metadata: %+v", uTrue)
	}
	if len(uTrue.NextStops) != 2 || uTrue.NextStops[0] != "PR" || uTrue.NextStops[1] != "GR" {
		t.Errorf("unexpected NextStops: %+v", uTrue.NextStops)
	}
	if len(uTrue.Cars) != 1 || uTrue.Cars[0].Car != "RI" || uTrue.Cars[0].Percent != 50 {
		t.Errorf("expected out-of-range occupancy filtered, got cars: %+v", uTrue.Cars)
	}
	if j := fgcUnitJSON(units, "u-str-true", at); j == nil || j.Get("onTime") != true || j.Get("stoppedAt") != "PC" || j.Get("origin") != "PC" || j.Get("destination") != "NA" {
		t.Errorf("unexpected fgcUnitJSON: %s", toJSON(j))
	}

	for _, id := range []string{"u-str-false", "u-str-zero", "u-str-no", "u-bool-false"} {
		u := units[id]
		if u.OnTime == nil || *u.OnTime {
			t.Errorf("%s OnTime = %v, want false", id, u.OnTime)
		}
	}
	if u := units["u-bool-true"]; u.OnTime == nil || !*u.OnTime {
		t.Errorf("u-bool-true OnTime = %v, want true", u.OnTime)
	}
	if u := units["u-str-unknown"]; u.OnTime != nil {
		t.Errorf("u-str-unknown OnTime = %v, want nil", u.OnTime)
	}
}

func geotrenTestPageJSON(start, count int) []byte {
	var b strings.Builder
	b.WriteString(`{"results":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"ut":"UT-%03d","tipus_unitat":"113","ocupacio_m1_percent":"25"}`, start+i)
	}
	b.WriteString(`]}`)
	return []byte(b.String())
}

func TestPollGeotrenPaginationAndErrors(t *testing.T) {
	t.Run("multi-page offset pagination with and without query string", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			suffix string
		}{
			{"with query", "/records?limit=100"},
			{"without query", "/records"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var offsets []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					off := r.URL.Query().Get("offset")
					offsets = append(offsets, off)
					w.Header().Set("Content-Type", "application/json")
					switch off {
					case "":
						_, _ = w.Write(geotrenTestPageJSON(0, 100))
					case "100":
						_, _ = w.Write(geotrenTestPageJSON(100, 2))
					default:
						http.Error(w, "unexpected offset", http.StatusBadRequest)
					}
				}))
				defer srv.Close()
				withTestRTTransport(t, srv.Client().Transport)

				p := &rtPoller{src: rtSource{AgencyID: "fgc", geotrenURL: srv.URL + tc.suffix}}
				if err := p.pollGeotren(context.Background()); err != nil {
					t.Fatalf("pollGeotren failed: %v", err)
				}
				got := p.geotren.Load()
				if got == nil || len(*got) != 102 {
					t.Fatalf("expected 102 merged units, got %v", got)
				}
				if _, ok := (*got)["UT-000"]; !ok {
					t.Error("missing unit from page 0")
				}
				if _, ok := (*got)["UT-101"]; !ok {
					t.Error("missing unit from page 1")
				}
				if len(offsets) != 2 || offsets[0] != "" || offsets[1] != "100" {
					t.Errorf("unexpected offsets: %v", offsets)
				}
			})
		}
	})

	t.Run("page-zero HTTP and JSON failures preserve prior snapshot", func(t *testing.T) {
		var mode atomic.Int32 // 0 = HTTP 503, 1 = malformed JSON
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if mode.Load() == 0 {
				http.Error(w, "upstream down", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{not-json`))
		}))
		defer srv.Close()
		withTestRTTransport(t, srv.Client().Transport)

		prior := map[string]fgcUnit{"PRIOR-UT": {Series: "112", At: time.Now()}}
		p := &rtPoller{src: rtSource{AgencyID: "fgc", geotrenURL: srv.URL + "/records?limit=100"}}
		p.geotren.Store(&prior)

		if err := p.pollGeotren(context.Background()); err == nil {
			t.Fatal("expected error on page-0 HTTP 503")
		}
		if cur := p.geotren.Load(); cur == nil || len(*cur) != 1 || (*cur)["PRIOR-UT"].Series != "112" {
			t.Fatalf("prior snapshot lost after HTTP error: %+v", cur)
		}

		mode.Store(1)
		if err := p.pollGeotren(context.Background()); err == nil {
			t.Fatal("expected error on page-0 malformed JSON")
		}
		if cur := p.geotren.Load(); cur == nil || len(*cur) != 1 || (*cur)["PRIOR-UT"].Series != "112" {
			t.Fatalf("prior snapshot lost after JSON error: %+v", cur)
		}
	})

	t.Run("mid-pagination HTTP and JSON errors keep page-zero units", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			badJSON bool
		}{
			{"page-1 HTTP error", false},
			{"page-1 malformed JSON", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Query().Get("offset") == "" {
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write(geotrenTestPageJSON(0, 100))
						return
					}
					if tc.badJSON {
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`{"results":[`))
						return
					}
					http.Error(w, "page 1 error", http.StatusBadGateway)
				}))
				defer srv.Close()
				withTestRTTransport(t, srv.Client().Transport)

				p := &rtPoller{src: rtSource{AgencyID: "fgc", geotrenURL: srv.URL + "/records?limit=100"}}
				if err := p.pollGeotren(context.Background()); err == nil {
					t.Fatalf("expected error on mid-pagination break, got nil")
				}
				got := p.geotren.Load()
				if got == nil || len(*got) != 100 {
					t.Fatalf("expected 100 page-0 units stored, got %v", got)
				}
			})
		}
	})

	// Ensure json import is exercised via a round-trip check.
	var doc struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(geotrenTestPageJSON(0, 1), &doc); err != nil || len(doc.Results) != 1 {
		t.Fatalf("unexpected geotrenTestPageJSON output: err=%v len=%d", err, len(doc.Results))
	}
}

func TestFgcLiveCanBeOffWhereTheQuotaIsShared(t *testing.T) {
	src := rtSource{AgencyID: "fgc", staticURL: "timetable", geotrenURL: fgcGeotrenURL,
		tripURL: func(context.Context) (string, error) { return "x", nil }}
	if got := fgcQuota(src); got.tripURL == nil || got.geotrenURL == "" {
		t.Fatal("FGC must be asked unless it is switched off")
	}
	t.Setenv("ARRIBO_FGC_LIVE", "0")
	got := fgcQuota(src)
	if got.vehicleURL != nil || got.tripURL != nil || got.alertURL != nil || got.geotrenURL != "" {
		t.Error("switched off, but it would still ask FGC")
	}
	if got.staticURL != "timetable" {
		t.Error("the timetable must stay")
	}
}
