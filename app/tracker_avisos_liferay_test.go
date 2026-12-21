package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type avisosLiferayRoundTripFunc func(*http.Request) (*http.Response, error)

func (f avisosLiferayRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type avisosErrReadCloser struct {
	err error
}

func (e avisosErrReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (e avisosErrReadCloser) Close() error             { return nil }

func TestExtractBalancedTagInner(t *testing.T) {
	hasTarget := func(openTag string) bool {
		return hasHTMLClass(openTag, "target")
	}

	cases := []struct {
		name string
		doc  string
		tag  string
		pred func(string) bool
		want []string
	}{
		{
			name: "nested same-tag depth tracking",
			doc:  `<div class="target">outer <div class="inner">mid <div>deep</div> end</div> tail</div>`,
			tag:  "div",
			pred: hasTarget,
			want: []string{`outer <div class="inner">mid <div>deep</div> end</div> tail`},
		},
		{
			name: "outer and inner tag-name prefix boundaries ignored",
			doc:  `<divx class="target">skip</divx><div class="target">a<divx>b</divx>c</div>`,
			tag:  "div",
			pred: hasTarget,
			want: []string{`a<divx>b</divx>c`},
		},
		{
			name: "unclosed outer opening tag stops scan",
			doc:  `<div class="target" data-x="1"`,
			tag:  "div",
			pred: hasTarget,
			want: nil,
		},
		{
			name: "unclosed element with no closing tag",
			doc:  `<div class="target">unclosed content without end`,
			tag:  "div",
			pred: hasTarget,
			want: nil,
		},
		{
			name: "nested unclosed element advances past outer open tag",
			doc:  `<div class="target">outer <div class="target">inner</div>`,
			tag:  "div",
			pred: hasTarget,
			want: []string{`inner`},
		},
		{
			name: "malformed closing tag prefix inside body is ignored until real close",
			doc:  `<div class="target">before</divx>after</div>`,
			tag:  "div",
			pred: hasTarget,
			want: []string{`before</divx>after`},
		},
		{
			name: "closing tag with whitespace and missing closing angle bracket",
			doc:  `<div class="target">truncated close</div `,
			tag:  "div",
			pred: hasTarget,
			want: []string{`truncated close`},
		},
		{
			name: "nil predicate matches all balanced tags case-insensitively",
			doc:  `<SPAN>one</SPAN><spanx>skip</spanx><span>two</span>`,
			tag:  "span",
			pred: nil,
			want: []string{"one", "two"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractBalancedTagInner(tc.doc, tc.tag, tc.pred)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("extractBalancedTagInner(%q, %q) = %#v, want %#v", tc.doc, tc.tag, got, tc.want)
			}
		})
	}
}

func TestNormalizeAvisoDetailURL(t *testing.T) {
	origURL := avisosURL
	t.Cleanup(func() {
		avisosURL = origURL
	})
	avisosURL = "https://portal.example.test/ca/avisos"

	const httpsBase = "https://portal.example.test/ca/avisos"

	cases := []struct {
		name    string
		rawHref string
		baseURL string
		want    string
	}{
		{
			name:    "empty href",
			rawHref: "",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "whitespace-only href",
			rawHref: "   \t\n ",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "empty baseURL falls back to avisosURL",
			rawHref: "/w/tall-linia-1",
			baseURL: "",
			want:    "https://portal.example.test/ca/w/tall-linia-1",
		},
		{
			name:    "invalid baseURL parse error",
			rawHref: "/w/tall-linia-1",
			baseURL: "://invalid-base",
			want:    "",
		},
		{
			name:    "hostless baseURL rejected",
			rawHref: "/w/tall-linia-1",
			baseURL: "/relative/base",
			want:    "",
		},
		{
			name:    "invalid rawHref parse error",
			rawHref: "://invalid-ref",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "non-http javascript scheme rejected",
			rawHref: "javascript:alert(1)",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "non-http mailto scheme rejected",
			rawHref: "mailto:info@portal.example.test",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "non-http ftp scheme rejected",
			rawHref: "ftp://portal.example.test/w/tall",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "https to http downgrade rejected",
			rawHref: "http://portal.example.test/ca/w/tall",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "cross-host url rejected",
			rawHref: "https://other.example.test/ca/w/tall",
			baseURL: httpsBase,
			want:    "",
		},
		{
			name:    "same-host /w/ path rewritten with /ca prefix",
			rawHref: "/w/tall-carrer-galicia",
			baseURL: httpsBase,
			want:    "https://portal.example.test/ca/w/tall-carrer-galicia",
		},
		{
			name:    "same-host /w/ with percent-encoded RawPath rewritten with /ca prefix",
			rawHref: "/w/tall%2Fcarrer-galicia",
			baseURL: httpsBase,
			want:    "https://portal.example.test/ca/w/tall%2Fcarrer-galicia",
		},
		{
			name:    "already /ca/w/ path preserved",
			rawHref: "/ca/w/tall-carrer-galicia",
			baseURL: httpsBase,
			want:    "https://portal.example.test/ca/w/tall-carrer-galicia",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeAvisoDetailURL(tc.rawHref, tc.baseURL)
			if got != tc.want {
				t.Errorf("normalizeAvisoDetailURL(%q, %q) = %q, want %q", tc.rawHref, tc.baseURL, got, tc.want)
			}
		})
	}
}

func TestHasHTMLClassAndExtractHref(t *testing.T) {
	classCases := []struct {
		name      string
		openTag   string
		className string
		want      bool
	}{
		{
			name:      "double-quoted match",
			openTag:   `<div class="alpha aviso-card beta">`,
			className: "aviso-card",
			want:      true,
		},
		{
			name:      "single-quoted match",
			openTag:   `<div class='alpha aviso-card beta'>`,
			className: "aviso-card",
			want:      true,
		},
		{
			name:      "missing class attribute",
			openTag:   `<div id="aviso-card">`,
			className: "aviso-card",
			want:      false,
		},
		{
			name:      "substring class name does not match",
			openTag:   `<div class='aviso-card__titulo'>`,
			className: "aviso-card",
			want:      false,
		},
	}

	for _, tc := range classCases {
		t.Run("hasHTMLClass/"+tc.name, func(t *testing.T) {
			if got := hasHTMLClass(tc.openTag, tc.className); got != tc.want {
				t.Errorf("hasHTMLClass(%q, %q) = %v, want %v", tc.openTag, tc.className, got, tc.want)
			}
		})
	}

	hrefCases := []struct {
		name    string
		openTag string
		want    string
	}{
		{
			name:    "double-quoted href with entity",
			openTag: `<a class="link" href=" /w/aviso?a=1&amp;b=2 ">`,
			want:    "/w/aviso?a=1&b=2",
		},
		{
			name:    "single-quoted href with entity",
			openTag: `<a class='link' href=' /w/single&amp;ok=1 '>`,
			want:    "/w/single&ok=1",
		},
		{
			name:    "missing href attribute",
			openTag: `<a class="link" title="no href">`,
			want:    "",
		},
	}

	for _, tc := range hrefCases {
		t.Run("extractHref/"+tc.name, func(t *testing.T) {
			if got := extractHref(tc.openTag); got != tc.want {
				t.Errorf("extractHref(%q) = %q, want %q", tc.openTag, got, tc.want)
			}
		})
	}
}

func TestParseLiferayAvisosListEdgeCases(t *testing.T) {
	const base = "https://portal.example.test/ca/avisos"

	cases := []struct {
		name string
		html string
		want []avisoCard
	}{
		{
			name: "aviso-card fallback anchor in title and empty card skipped",
			html: `
				<div class='aviso-card'>
					<h3 class='aviso-card__titulo'><a href='/w/from-title'>Tall Línia 1</a></h3>
				</div>
				<div class="aviso-card">
					<div class="aviso-card__titulo">   </div>
				</div>
			`,
			want: []avisoCard{
				{
					title:   "Tall Línia 1",
					summary: "",
					url:     "https://portal.example.test/ca/w/from-title",
				},
			},
		},
		{
			name: "aviso-item fallback anchor in block and empty item skipped",
			html: `
				<div class='aviso-item'>
					<span class='aviso-item__titulo'>Desviament L2</span>
					<a href='/w/item-fallback'>Llegir més</a>
				</div>
				<div class="aviso-item">
					<span class="aviso-item__titulo"></span>
				</div>
			`,
			want: []avisoCard{
				{
					title:   "Desviament L2",
					summary: "",
					url:     "https://portal.example.test/ca/w/item-fallback",
				},
			},
		},
		{
			name: "duplicate URL backfills missing title and summary",
			html: `
				<div class="aviso-card">
					<a class="aviso-card__link" href="/w/dup-notice">Obrir</a>
				</div>
				<div class="aviso-card">
					<h3 class="aviso-card__titulo">Títol recuperat</h3>
					<p class="aviso-card__resumen">Resum recuperat</p>
					<a class="aviso-card__link" href="/ca/w/dup-notice">Obrir</a>
				</div>
			`,
			want: []avisoCard{
				{
					title:   "Títol recuperat",
					summary: "Resum recuperat",
					url:     "https://portal.example.test/ca/w/dup-notice",
				},
			},
		},
		{
			name: "only empty cards returns nil",
			html: `<div class="aviso-card"></div><div class="aviso-item"></div>`,
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseLiferayAvisosList(tc.html, base)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseLiferayAvisosList() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseLiferayDetailHTMLEdgeCases(t *testing.T) {
	cases := []struct {
		name      string
		html      string
		wantTitle string
		wantPlain string
		wantOK    bool
	}{
		{
			name: "prefers editable component-html over plain component-html",
			html: `
				<h2 class='component-heading'>Avís principal</h2>
				<div class="component-html">ignored plain</div>
				<div class='component-html' data-lfr-editable-id='element-html'><p>Cos editable</p></div>
			`,
			wantTitle: "Avís principal",
			wantPlain: "Cos editable",
			wantOK:    true,
		},
		{
			name: "falls back to non-editable component-html",
			html: `
				<h2 class="component-heading">Avís fallback</h2>
				<div class="component-html"><p>Cos no editable<br/>Línia 3</p></div>
			`,
			wantTitle: "Avís fallback",
			wantPlain: "Cos no editable\nLínia 3",
			wantOK:    true,
		},
		{
			name:      "empty or unrelated detail page returns false",
			html:      `<div class="other-widget"><p>Sense contingut d'avís</p></div>`,
			wantTitle: "",
			wantPlain: "",
			wantOK:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, plain, ok := parseLiferayDetailHTML(tc.html)
			if title != tc.wantTitle || plain != tc.wantPlain || ok != tc.wantOK {
				t.Errorf("parseLiferayDetailHTML() = (%q, %q, %v), want (%q, %q, %v)",
					title, plain, ok, tc.wantTitle, tc.wantPlain, tc.wantOK)
			}
		})
	}
}

func TestSetCachedAvisoDetailEvictionAndExpiry(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)

	origTTL := avisosDetailCacheTTL
	t.Cleanup(func() {
		avisosDetailCacheTTL = origTTL
	})
	avisosDetailCacheTTL = 5 * time.Minute

	baseNow := int64(1_700_000_000_000)

	// 1. Expired entries are purged on the next write.
	setCachedAvisoDetail("https://portal.example.test/ca/w/expired-1", "Old 1", "Body 1", baseNow)
	setCachedAvisoDetail("https://portal.example.test/ca/w/expired-2", "Old 2", "Body 2", baseNow+1000)

	afterExpiry := baseNow + avisosDetailCacheTTL.Milliseconds() + 2000
	setCachedAvisoDetail("https://portal.example.test/ca/w/fresh-0", "Fresh 0", "Fresh body", afterExpiry)

	if _, ok := getCachedAvisoDetail("https://portal.example.test/ca/w/expired-1", afterExpiry); ok {
		t.Errorf("expected expired-1 to be purged")
	}
	if _, ok := getCachedAvisoDetail("https://portal.example.test/ca/w/expired-2", afterExpiry); ok {
		t.Errorf("expected expired-2 to be purged")
	}
	if entry, ok := getCachedAvisoDetail("https://portal.example.test/ca/w/fresh-0", afterExpiry); !ok || entry.title != "Fresh 0" {
		t.Errorf("expected fresh-0 to be cached, got (%+v, %v)", entry, ok)
	}

	// 2. Filling beyond avisosDetailCacheMaxEntries (64) evicts the oldest fresh entry.
	resetAvisosDetailCache()
	t0 := baseNow + 10_000_000
	oldestURL := "https://portal.example.test/ca/w/entry-10"
	for i := 0; i < avisosDetailCacheMaxEntries; i++ {
		u := fmt.Sprintf("https://portal.example.test/ca/w/entry-%02d", i)
		ts := t0 + int64(i+1)*1000
		if i == 10 {
			// Make entry-10 strictly the oldest timestamp to ensure eviction checks fetchedAt, not map order.
			ts = t0
		}
		setCachedAvisoDetail(u, fmt.Sprintf("Title %d", i), fmt.Sprintf("Body %d", i), ts)
	}

	newestNow := t0 + int64(avisosDetailCacheMaxEntries+5)*1000
	overflowURL := "https://portal.example.test/ca/w/entry-overflow"
	setCachedAvisoDetail(overflowURL, "Overflow", "Overflow body", newestNow)

	avisosDetailCacheMu.Lock()
	cacheLen := len(avisosDetailCache)
	avisosDetailCacheMu.Unlock()
	if cacheLen != avisosDetailCacheMaxEntries {
		t.Errorf("cache len = %d, want %d", cacheLen, avisosDetailCacheMaxEntries)
	}
	if _, ok := getCachedAvisoDetail(oldestURL, newestNow); ok {
		t.Errorf("expected oldest entry %s to be evicted", oldestURL)
	}
	if entry, ok := getCachedAvisoDetail(overflowURL, newestNow); !ok || entry.title != "Overflow" {
		t.Errorf("expected overflow entry to be cached, got (%+v, %v)", entry, ok)
	}
	if entry, ok := getCachedAvisoDetail("https://portal.example.test/ca/w/entry-00", newestNow); !ok || entry.title != "Title 0" {
		t.Errorf("expected non-oldest entry-00 to remain cached, got (%+v, %v)", entry, ok)
	}
}

func TestFetchAvisoDetailPageErrorsAndRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing-location":
			w.WriteHeader(http.StatusFound)
		case "/malformed-location":
			w.Header().Set("Location", "://bad-location")
			w.WriteHeader(http.StatusMovedPermanently)
		case "/cross-host-redirect":
			w.Header().Set("Location", "https://other.example.test/ca/w/target")
			w.WriteHeader(http.StatusFound)
		case "/non-http-redirect":
			w.Header().Set("Location", "javascript:alert(1)")
			w.WriteHeader(http.StatusFound)
		case "/same-host-redirect":
			w.Header().Set("Location", "/ca/w/ok")
			w.WriteHeader(http.StatusFound)
		case "/ca/w/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<h2 class="component-heading">Avís OK</h2><div class="component-html"><p>Detall complet</p></div>`))
		case "/http-500":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	noAutoRedirectClient := &http.Client{
		Transport: srv.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	transportErrClient := &http.Client{
		Transport: avisosLiferayRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("synthetic transport failure")
		}),
	}

	bodyErrClient := &http.Client{
		Transport: avisosLiferayRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       avisosErrReadCloser{err: errors.New("synthetic body read error")},
			}, nil
		}),
	}

	cases := []struct {
		name      string
		client    *http.Client
		url       string
		wantTitle string
		wantPlain string
		wantOK    bool
		wantErr   string
	}{
		{
			name:    "invalid detail URL",
			client:  noAutoRedirectClient,
			url:     "://bad-url",
			wantErr: "missing protocol scheme",
		},
		{
			name:    "transport error",
			client:  transportErrClient,
			url:     srv.URL + "/ca/w/ok",
			wantErr: "TLS request failed",
		},
		{
			name:    "302 redirect missing Location header",
			client:  noAutoRedirectClient,
			url:     srv.URL + "/missing-location",
			wantErr: "HTTP 302 without Location",
		},
		{
			name:    "301 redirect malformed Location header",
			client:  noAutoRedirectClient,
			url:     srv.URL + "/malformed-location",
			wantErr: "TLS request failed",
		},
		{
			name:    "cross-host redirect refused",
			client:  noAutoRedirectClient,
			url:     srv.URL + "/cross-host-redirect",
			wantErr: "refused cross-host or invalid redirect",
		},
		{
			name:    "non-http scheme redirect refused",
			client:  noAutoRedirectClient,
			url:     srv.URL + "/non-http-redirect",
			wantErr: "refused cross-host or invalid redirect",
		},
		{
			name:    "non-200 response returns HTTP error",
			client:  noAutoRedirectClient,
			url:     srv.URL + "/http-500",
			wantErr: "HTTP 500",
		},
		{
			name:    "body read error",
			client:  bodyErrClient,
			url:     srv.URL + "/ca/w/ok",
			wantErr: "synthetic body read error",
		},
		{
			name:      "same-host redirect succeeds",
			client:    noAutoRedirectClient,
			url:       srv.URL + "/same-host-redirect",
			wantTitle: "Avís OK",
			wantPlain: "Detall complet",
			wantOK:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, plain, ok, err := fetchAvisoDetailPage(tc.client, tc.url)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (title=%q, plain=%q, ok=%v)", tc.wantErr, title, plain, ok)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if title != tc.wantTitle || plain != tc.wantPlain || ok != tc.wantOK {
				t.Errorf("got (%q, %q, %v), want (%q, %q, %v)", title, plain, ok, tc.wantTitle, tc.wantPlain, tc.wantOK)
			}
		})
	}
}

func TestParseAvisoValidityEdgeCases(t *testing.T) {
	refMs := time.Date(2026, 12, 20, 12, 0, 0, 0, madrid).UnixMilli()

	t.Run("invalid day and unknown month skipped in datetime pattern", func(t *testing.T) {
		cases := []struct {
			name string
			desc string
		}{
			{
				name: "invalid day 32",
				desc: "El 32/05/2026 de 09:00 a 12:00 tall de carrer",
			},
			{
				name: "unknown catalan month name",
				desc: "El 10 de mesinventat de 2026 de 09:00 a 12:00 tall de carrer",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				v := parseAvisoValidity("Avís", tc.desc, refMs)
				if !v.IsOngoing || v.HasStart || v.HasExpiry || len(v.Windows) != 0 {
					t.Errorf("expected invalid date to be skipped and fall back to ongoing, got %+v", v)
				}
			})
		}
	})

	t.Run("numeric date range year inference and cross-year rollovers", func(t *testing.T) {
		cases := []struct {
			name      string
			desc      string
			wantStart string
			wantEnd   string
		}{
			{
				name:      "end year only with cross-year rollover decrements start year",
				desc:      "Del 28/12 al 05/01/2027 afectació L1",
				wantStart: "2026-12-28",
				wantEnd:   "2027-01-05",
			},
			{
				name:      "end year only within same year",
				desc:      "Del 05/03 al 10/03/2027 afectació L1",
				wantStart: "2027-03-05",
				wantEnd:   "2027-03-10",
			},
			{
				name:      "start year only with cross-year rollover increments end year",
				desc:      "Del 28/12/2026 al 05/01 afectació L1",
				wantStart: "2026-12-28",
				wantEnd:   "2027-01-05",
			},
			{
				name:      "start year only within same year",
				desc:      "Del 05/03/2026 al 10/03 afectació L1",
				wantStart: "2026-03-05",
				wantEnd:   "2026-03-10",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				v := parseAvisoValidity("Tall", tc.desc, refMs)
				if !v.HasStart || !v.HasExpiry {
					t.Fatalf("expected start and expiry, got %+v", v)
				}
				gotStart := madridDateKey(v.StartsAt)
				gotEnd := madridDateKey(v.Expiry)
				if gotStart != tc.wantStart || gotEnd != tc.wantEnd {
					t.Errorf("dates = %s..%s, want %s..%s", gotStart, gotEnd, tc.wantStart, tc.wantEnd)
				}
			})
		}
	})
}

func TestSyncAvisosEdgeCases(t *testing.T) {
	saveAndRestoreAvisosGlobals(t)

	w, _ := newTestNearbyWorld(0)
	tr := w.tracker

	// 1. Valid slice with a nil element skips nil and registers season notice for valid element.
	tr.syncAvisos([]any{
		nil,
		O(
			"id", "summer_1",
			"title", "Horari d'estiu 2027",
			"description", "Del 24 de juny al 31 d'agost de 2027",
		),
	}, 1000)
	if !tr.hasAvisos || len(tr.avisosCache) != 2 {
		t.Fatalf("expected hasAvisos=true and 2 cached items, got hasAvisos=%v len=%d", tr.hasAvisos, len(tr.avisosCache))
	}
	noticeWindowsMu.Lock()
	registeredCount := len(noticeWindows)
	noticeWindowsMu.Unlock()
	if registeredCount != 1 {
		t.Errorf("expected 1 season notice registered while skipping nil element, got %d", registeredCount)
	}

	// 2. Nullish inputs (nil and undef) clear cache and mark hasAvisos=false.
	for _, tc := range []struct {
		name string
		in   any
	}{
		{name: "nil", in: nil},
		{name: "Undefined", in: Undefined},
	} {
		t.Run("nullish/"+tc.name, func(t *testing.T) {
			tr.syncAvisos([]any{O("id", "seed")}, 1500)
			prevGen := tr.avisosGen
			tr.syncAvisos(tc.in, 2000)
			if tr.hasAvisos {
				t.Errorf("expected hasAvisos=false after nullish sync")
			}
			if tr.avisosCache != nil {
				t.Errorf("expected avisosCache=nil after nullish sync, got %#v", tr.avisosCache)
			}
			if tr.avisosGen != prevGen+1 {
				t.Errorf("expected avisosGen incremented to %d, got %d", prevGen+1, tr.avisosGen)
			}
		})
	}

	// 3. Non-array input coerces to an empty slice with hasAvisos=true.
	tr.syncAvisos("not-an-array", 3000)
	if !tr.hasAvisos {
		t.Errorf("expected hasAvisos=true after non-array coercion")
	}
	if tr.avisosCache == nil || len(tr.avisosCache) != 0 {
		t.Errorf("expected empty non-nil avisosCache after non-array coercion, got %#v", tr.avisosCache)
	}
}
