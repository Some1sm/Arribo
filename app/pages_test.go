package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// pagesTestServer has Mataró's own lines and one more: the Generalitat's C10,
// from Mataró to Barcelona by Vilassar, every day.
func pagesTestServer(t *testing.T) (*Server, *atomic.Int32) {
	t.Helper()
	return pagesTestServerWith(t, "A,06:05:00,06:05:00,S1,1\nA,06:20:00,06:20:00,S2,2\nA,06:50:00,06:50:00,S3,3\n"+
		"B,14:35:00,14:35:00,S1,1\nB,14:50:00,14:50:00,S2,2\nB,15:20:00,15:20:00,S3,3\n"+
		"N,24:15:00,24:15:00,S1,1\nN,24:30:00,24:30:00,S2,2\nN,25:00:00,25:00:00,S3,3\n"+
		"D,09:00:00,09:00:00,S1,1\nD,09:15:00,09:15:00,S2,2\n"+ // ends at Vilassar
		"C,07:10:00,07:10:00,S3,1\nC,07:40:00,07:40:00,S2,2\nC,07:55:00,07:55:00,S4,3\n")
}

// pagesTestServerWith has other calls of the same trips.
func pagesTestServerWith(t *testing.T, calls string) (*Server, *atomic.Int32) {
	t.Helper()
	data := t.TempDir()
	t.Setenv("DATA_DIR", data)
	t.Setenv("ARRIBO_GTFS_DIR", filepath.Join(data, "gtfs"))
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })
	asked := &atomic.Int32{}
	s := newNetworkVehiclesTestServer(t, func(string, *Obj) (any, error) {
		asked.Add(1)
		return []any{}, nil
	})
	s.historyQueryFn = func(context.Context, string, any, float64) (any, error) { return nil, fmt.Errorf("no history") }

	if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	tt, _ := importTestTimetableInDir(t, gtfsDir(), gencatBusAgencyID, map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\nAG,Empresa Casas,http://x,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color\nR1,AG,C10,Mataró - Barcelona,3,D50055\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon\nS1,Plaça <Tereses> & Cia,41.5400,2.4440\nS2,Vilassar de Mar - Estació,41.5030,2.3930\nS3,Barcelona - Ronda Sant Pere,41.3895,2.1735\n" +
			"S4,Plaça <Tereses> & Cia,41.5402,2.4443\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nSVC,1,1,1,1,1,1,1,20200101,20351231\n",
		"trips.txt":      "route_id,service_id,trip_id,direction_id,trip_headsign\nR1,SVC,A,0,Barcelona\nR1,SVC,B,0,Barcelona\nR1,SVC,N,0,Barcelona\nR1,SVC,D,0,Vilassar\nR1,SVC,C,1,Mataró\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" + calls,
	})
	ctx := context.Background()
	lines, err := tt.catalogRoutes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: gencatBusOperator.Mode, Lines: lines}
	profiles, err := tt.lineProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op.Profiles = profilesByCode(profiles, gencatBusOperator)
	before, had := rtCatalog.Load(gencatBusAgencyID)
	storeRTCatalog(gencatBusAgencyID, op.packPaths())
	pageIndexCache.Store(nil)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, before)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
		pageIndexCache.Store(nil)
	})

	s.publicDir = writePageFrames(t, t.TempDir())
	return s, asked
}

// writePageFrames makes dir a public/ with only the frames of the pages: Node
// builds the real one, which is not there when CI checks the Go code.
func writePageFrames(t testing.TB, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".pages"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"line", "stop", "town"} {
		for _, l := range pageLangs {
			frame := `<!DOCTYPE html><html lang="` + l.String() + `"><head>` + markHead + markHead2 + `</head><body>` + markFacts + `</body></html>`
			if err := os.WriteFile(filepath.Join(dir, ".pages", kind+"."+l.String()+".html"), []byte(frame), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func getPage(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	return serveReq(s, http.MethodGet, path, map[string]string{"Host": "arribo.cat"})
}

func onSite(s *Server, path, agent, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "arribo.cat"
	req.Header.Set("User-Agent", agent)
	if ip != "" {
		req.RemoteAddr = ip + ":40000"
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func findPages(t *testing.T) (line *pageLine, stop *pageStop, town *pageTown) {
	t.Helper()
	x := currentPages()
	if line = x.byRef[gencatBusAgencyID+":c10"]; line == nil {
		t.Fatalf("the C10 has no page; lines: %d", len(x.lines))
	}
	stop = line.Dirs[0].Stops[0]
	for _, candidate := range x.towns {
		if candidate.Name == "Mataró" {
			town = candidate
		}
	}
	if town == nil {
		t.Fatal("Mataró has no page")
	}
	return line, stop, town
}

func TestPageWordsAreTheSameInTheBrowser(t *testing.T) {
	src, err := os.ReadFile("../web/src/shared/address.ts")
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(src), "PAGE_WORDS = {")
	table, _, _ = strings.Cut(table, "} as const")
	rows := regexp.MustCompile(`(\w+): \['([^']*)', '([^']*)', '([^']*)'\]`).FindAllStringSubmatch(table, -1)
	if len(rows) != len(pageWords) {
		t.Fatalf("%d kinds of page in address.ts, %d in pagetext.go", len(rows), len(pageWords))
	}
	for _, r := range rows {
		if got := pageWords[r[1]]; got != [3]string{r[2], r[3], r[4]} {
			t.Errorf("%s: %q here, %q in the browser", r[1], got, r[2:])
		}
	}
}

func TestPageTextsAreComplete(t *testing.T) {
	hole := regexp.MustCompile(`\{\w+\}`)
	for key, texts := range pageTexts {
		want := hole.FindAllString(texts[0], -1)
		for i, text := range texts {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s has no text in %s", key, pageLangs[i])
			}
			for _, h := range want {
				if !strings.Contains(text, h) {
					t.Errorf("%s in %s has no %s", key, pageLangs[i], h)
				}
			}
		}
	}
}

func TestLinePageSaysWhatTheTimetableSays(t *testing.T) {
	s, _ := pagesTestServer(t)
	line, stop, _ := findPages(t)
	for i, l := range pageLangs {
		rec := onSite(s, l.path("line", line.Slug), "Mozilla/5.0", "")
		body := rec.Body.String()
		if rec.Code != 200 {
			t.Fatalf("%s: %d", l, rec.Code)
		}
		for _, want := range []string{
			`<html data-line="`, `<link rel="canonical" href="https://arribo.cat` + l.path("line", line.Slug) + `">`,
			"C10", "Barcelona", "06:05", "14:35", "00:15", "07:10", html.EscapeString("Plaça <Tereses> & Cia"),
			`href="` + l.path("stop", stop.Slug) + `"`, l.path("town", "mataro"), "Casas",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page does not have %q", l, want)
			}
		}
		for _, other := range pageLangs {
			if !strings.Contains(body, `hreflang="`+other.String()+`" href="https://arribo.cat`+other.path("line", line.Slug)+`"`) {
				t.Errorf("%s: no link to the page in %s", l, other)
			}
		}
		if strings.Contains(body, "<Tereses>") {
			t.Errorf("%s: a name is not escaped", l)
		}
		if got := rec.Header().Get("Content-Language"); got != pageLangs[i].String() {
			t.Errorf("Content-Language %q", got)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "" {
			t.Errorf("X-Robots-Tag %q on the site itself", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("Cache-Control %q: no-store keeps the browser from going back at once", got)
		}
	}
	if rec := serveReq(s, http.MethodGet, pageCa.path("line", line.Slug), nil); rec.Header().Get("X-Robots-Tag") != "noindex" {
		t.Error("a copy of the site under another name must stay out of search engines")
	}
}

func TestStopAndTownPages(t *testing.T) {
	s, _ := pagesTestServer(t)
	line, stop, town := findPages(t)
	// The two sides of the street are one place, in the town the borders say.
	if back := line.Dirs[1].Stops[2]; back != stop {
		t.Errorf("the stop of the way back has another page: %q and %q", back.Slug, stop.Slug)
	}
	if !strings.HasPrefix(stop.Slug, "mataro/") {
		t.Errorf("address %q", stop.Slug)
	}
	body := onSite(s, pageCa.path("stop", stop.Slug), "Mozilla/5.0", "").Body.String()
	for _, want := range []string{"06:05", "14:35", "00:15", pageCa.path("line", line.Slug), "/codi/ca/" + stop.Slug + ".svg", `"@type":"BusStop"`, "/plan#"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of the stop does not have %q", want)
		}
	}
	body = onSite(s, pageEn.path("town", town.Slug), "Mozilla/5.0", "").Body.String()
	for _, want := range []string{"Mataró", "C10", pageEn.path("line", line.Slug), "Institut Cartogràfic i Geològic de Catalunya"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of the town does not have %q", want)
		}
	}
	if rec := onSite(s, "/codi/ca/"+stop.Slug+".svg", "Mozilla/5.0", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "<svg") {
		t.Errorf("QR: %d", rec.Code)
	}
	if rec := onSite(s, "/imatge/linia/"+line.Slug+".png", "Mozilla/5.0", ""); rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "\x89PNG") {
		t.Errorf("picture: %d", rec.Code)
	}
}

func TestOldAddressesLeadToTheNewOnes(t *testing.T) {
	s, _ := pagesTestServer(t)
	line, stop, _ := findPages(t)
	for from, to := range map[string]string{
		"/?line=gencat_bus:C10":             pageCa.path("line", line.Slug),
		"/?line=GENCAT_BUS:c10&bus=7&dir=1": pageCa.path("line", line.Slug) + "?bus=7&dir=1",
		"/?line=3":                          "/linia/mataro-bus/l3",
		"/parada/id/gencat_bus:C10~S1":      pageCa.path("stop", stop.Slug),
		"/en/stop/id/gencat_bus:C10~S4":     pageEn.path("stop", stop.Slug),
	} {
		rec := onSite(s, from, "Mozilla/5.0", "")
		if got := rec.Header().Get("Location"); rec.Code != 301 || got != to {
			t.Errorf("%s: %d to %q, want 301 to %q", from, rec.Code, got, to)
		}
	}
	for _, path := range []string{"/linia/moventis/no-hi-es", "/es/parada/mataro/nada", "/en/town/nowhere", "/linia/a", "/codi/ca/mataro/res.svg", "/imatge/linia/a/b.png"} {
		pageStartedBefore(t)
		if rec := onSite(s, path, "Mozilla/5.0", ""); rec.Code != 404 {
			t.Errorf("%s: %d, want 404", path, rec.Code)
		}
	}
}

// pageStartedBefore makes the server old enough to know that a page is not
// just one whose timetable is still loading.
func pageStartedBefore(t *testing.T) {
	t.Helper()
	was := pageStarted
	pageStarted = pageStarted.Add(-2 * pagesLoading)
	t.Cleanup(func() { pageStarted = was })
}

func TestSitemapHasEveryPageOnce(t *testing.T) {
	s, _ := pagesTestServer(t)
	x := currentPages()
	robots := onSite(s, "/robots.txt", "Googlebot/2.1", "").Body.String()
	if !strings.Contains(robots, "Disallow: /api/") || !strings.Contains(robots, "Sitemap: https://arribo.cat/sitemap.xml") {
		t.Errorf("robots.txt: %s", robots)
	}
	if copied := serveReq(s, http.MethodGet, "/robots.txt", nil).Body.String(); !strings.Contains(copied, "Disallow: /\n") {
		t.Errorf("robots.txt of a copy: %s", copied)
	}
	var index struct {
		Parts []struct {
			Loc string `xml:"loc"`
		} `xml:"sitemap"`
	}
	if err := xml.Unmarshal(onSite(s, "/sitemap.xml", "Googlebot/2.1", "").Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, part := range index.Parts {
		var urls struct {
			URLs []struct {
				Loc string `xml:"loc"`
			} `xml:"url"`
		}
		rec := onSite(s, strings.TrimPrefix(part.Loc, "https://arribo.cat"), "Googlebot/2.1", "")
		if err := xml.Unmarshal(rec.Body.Bytes(), &urls); err != nil || rec.Code != 200 {
			t.Fatalf("%s: %d %v", part.Loc, rec.Code, err)
		}
		for _, u := range urls.URLs {
			if seen[u.Loc] {
				t.Errorf("%s twice", u.Loc)
			}
			seen[u.Loc] = true
		}
	}
	if want := len(pageLangs) * (len(x.lines) + len(x.stops) + len(x.towns) + 1); len(seen) != want+len(sitePages) {
		t.Errorf("%d addresses, want %d and the %d pages of the site", len(seen), want, len(sitePages))
	}
	if !seen["https://arribo.cat/linia/mataro-bus/l3"] || !seen["https://arribo.cat/"] {
		t.Error("the L3 or the home page is missing")
	}
}

// Ten thousand visits of robots and people, all over the pages: no operator is
// asked for anything and no history is read. The live data they could ask for
// is refused to robots.
func TestTenThousandPageVisitsAskNoOperator(t *testing.T) {
	s, asked := pagesTestServer(t)
	x := currentPages()
	pageStartedBefore(t)
	history := atomic.Int32{}
	s.historyQueryFn = func(context.Context, string, any, float64) (any, error) {
		history.Add(1)
		return nil, fmt.Errorf("no history")
	}
	dials := countDials(t)
	var paths []string
	for i, l := range x.lines {
		paths = append(paths, pageLangs[i%3].path("line", l.Slug), "/imatge/linia/"+l.Slug+".png", "/?line="+l.Ref)
	}
	for i, st := range x.stops {
		paths = append(paths, pageLangs[i%3].path("stop", st.Slug))
		if i%20 == 0 {
			paths = append(paths, "/codi/ca/"+st.Slug+".svg", "/api/stop/"+st.Slug)
		}
	}
	for i, tw := range x.towns {
		paths = append(paths, pageLangs[i%3].path("town", tw.Slug))
	}
	paths = append(paths, "/pobles", "/robots.txt", "/sitemap.xml", "/sitemap/linies.xml", "/linia/no/hi-es",
		"/api/lines", "/api/plan?from=41.5,2.4&to=41.4,2.2", "/api/line/gencat_bus:C10/vehicles", "/api/geocode?q=mataro", "/api/fleet/events", "/mcp")
	agents := []string{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "facebookexternalhit/1.1", "Mozilla/5.0 (compatible; bingbot/2.0)"}

	const all = 10_000
	var bad, refused, next atomic.Int32
	var wait sync.WaitGroup
	for range 4 {
		wait.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= all {
					return
				}
				path := paths[i%len(paths)]
				agent := agents[i%len(agents)]
				if !strings.HasPrefix(path, "/api/") && path != "/mcp" && i%4 == 0 {
					agent = "Mozilla/5.0 (Android 16) Chrome/159"
				}
				rec := onSite(s, path, agent, fmt.Sprintf("10.%d.%d.7", i/250, i%250))
				switch {
				case strings.HasPrefix(path, "/api/"):
					if rec.Code == 403 {
						refused.Add(1)
					} else {
						bad.Add(1)
						t.Errorf("%s answers a robot %d", path, rec.Code)
					}
				case path == "/linia/no/hi-es" && rec.Code == 404, strings.HasPrefix(path, "/?") && rec.Code == 301, path == "/mcp":
				case rec.Code != 200:
					bad.Add(1)
					t.Errorf("%s: %d", path, rec.Code)
				}
				if bad.Load() > 5 {
					return
				}
			}
		})
	}
	wait.Wait()
	if n := dials.Load(); n != 0 {
		t.Errorf("%d connections to other servers", n)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("%d requests to Mataró's operator", n)
	}
	if n := history.Load(); n != 0 {
		t.Errorf("%d queries to the history", n)
	}
	if refused.Load() == 0 {
		t.Error("no robot asked for live data: the test tests nothing")
	}
	t.Logf("%d different addresses, %d refusals", len(paths), refused.Load())
}

// Someone who opens page after page gets a limit; the others do not notice.
func TestPageVisitsAreLimitedByAddress(t *testing.T) {
	v := newPageVisits(240)
	for i := range 240 {
		if !v.allow("a", 1000) {
			t.Fatalf("refused at %d", i)
		}
	}
	if v.allow("a", 1000) || !v.allow("b", 1000) || !v.allow("a", 61_000) {
		t.Error("the limit is by address and by minute")
	}
}

// A page is read without a connection for days: it says what kind of day each
// one is, and leaves out those whose times it does not have.
func TestComingDaysOfASavedPage(t *testing.T) {
	at := func(month time.Month, day int) string {
		return comingDays(time.Date(2026, month, day, 11, 0, 0, 0, time.UTC))
	}
	if got, want := at(time.November, 12), "2026-11-12:weekday 2026-11-13:weekday 2026-11-14:saturday 2026-11-15:sunday"; !strings.HasPrefix(got, want) {
		t.Errorf("an ordinary week is %q, want it to begin with %q", got, want)
	}
	got := at(time.December, 22)
	for _, day := range []string{"12-24", "12-25", "12-26"} {
		if strings.Contains(got, "2026-"+day) {
			t.Errorf("%s has its own times and is in %q", day, got)
		}
	}
	if !strings.Contains(got, "2026-12-23:weekday") {
		t.Errorf("the day after is missing from %q", got)
	}
}

// The catalog says most addresses in a word; what a browser could write in
// another way goes in full. The other half is in web/test/line_pages.test.ts.
func TestShortPageOfTheCatalog(t *testing.T) {
	for _, c := range []struct{ slug, code, name, want string }{
		{"moventis/c-10", "C-10", "Mataró - Barcelona", "code"},
		{"moventis/l1-bus-urba-de-mollet-del-valles", "L1", "Bus Urbà de Mol·let del Vallès", "name"},
		{"moventis/l1-bus-urba", "L1", "Bus Urbà de Mollet", "moventis/l1-bus-urba"},
		{"moventis/l-1", "Ł 1", "", "moventis/l-1"},
		{"moventis/nit", "", "Nit", "moventis/nit"},
	} {
		if got := shortPage(&pageLine{Slug: c.slug}, "moventis", c.code, c.name); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.slug, c.code, got, c.want)
		}
	}
	operators := []any{O("id", "renfe_rodalies")}
	(&pageIndex{}).addTo(nil, operators)
	if got := operators[0].(*Obj).Get("page"); got != "rodalies" {
		t.Errorf("the operator's lines begin with %v", got)
	}
}
