package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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
	withTestNodeClient(t, "127.0.0.1", srcDataDir(), 30*time.Second)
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
}
