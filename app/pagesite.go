package main

// What search engines ask for: robots.txt and the sitemap. And the answers of
// a page that is not there.

import (
	"context"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sitemapPart is how many addresses go in one file of the sitemap; a file may
// have 50 000.
const sitemapPart = 12000

// reRobot knows the robots that say so. Browsers never do.
var reRobot = regexp.MustCompile(`(?i)bot\b|bot/|crawl|spider|slurp|externalhit|externalagent|scrap|bingpreview|archiver`)

// robotAPI is whether a robot is asking for live data: they have the pages.
// Each of those answers can mean a request to an operator, or a planner search.
func robotAPI(q *xreq) bool {
	// CUBOT is a make of phones.
	return reRobot.MatchString(strings.ReplaceAll(strings.ToLower(q.header("user-agent")), "cubot", ""))
}

// pageGate answers what must not go on: live data for a robot, and a link from
// before lines had a page. False when there was nothing to answer.
func (s *Server) pageGate(q *xreq, res *xres, isAPI bool) bool {
	if isAPI && robotAPI(q) {
		res.h.Set("Cache-Control", "no-store")
		res.status = 403
		res.json(O("success", false, "error", "Live data is not for robots: the pages have the timetables. See /robots.txt."))
		_ = res.flush()
		return true
	}
	if q.pathname != "/" || q.query.Get("line") == nil {
		return false
	}
	s.w.mu.Lock()
	to := s.oldLineLink(q)
	s.w.mu.Unlock()
	if to != "" {
		res.redirect(301, to)
		_ = res.flush()
	}
	return to != ""
}

func (s *Server) siteRoutes() {
	s.get(p("/robots.txt"), func(q *xreq, res *xres) error {
		text := "User-agent: *\nDisallow: /\n"
		if s.isSite(q) {
			text = "# The pages have the timetables. The rest asks the operators for live data.\n" +
				"User-agent: *\nDisallow: /api/\nDisallow: /mcp\nDisallow: /codi/\nDisallow: /plan?\nDisallow: /com-anar-hi?\n\nSitemap: " + siteURL() + "/sitemap.xml\n"
		}
		return sendKept(res, "text/plain; charset=utf-8", 3600, []byte(text))
	})
	s.get(p("/sitemap.xml"), s.hSitemapIndex)
	s.get(p("/sitemap/:part"), s.hSitemapPart)
	s.get(p("/imatge/linia/:a/:b"), s.hPreview)
	s.get(p("/codi/:l/:a/:b"), s.hQR)
}

// sendKept sends something that browsers may keep for some seconds.
func sendKept(res *xres, kind string, seconds int, body []byte) error {
	res.h.Set("Cache-Control", "public, max-age="+strconv.Itoa(seconds))
	res.h.Set("Content-Type", kind)
	res.send(body)
	return nil
}

// ---- the sitemap ----

type sitemapFile struct {
	name string
	urls []siteAddress
}

type siteAddress struct {
	kind, slug string
	changed    string // YYYY-MM-DD, or "" when we do not know
}

// timetableDates is the day each operator last changed its timetable.
func timetableDates(ctx context.Context, x *pageIndex) map[string]string {
	out := map[string]string{}
	for _, l := range x.lines {
		if _, done := out[l.Agency]; done {
			continue
		}
		out[l.Agency] = ""
		tt, err := sharedRailTT.get(l.Agency)
		if err != nil || tt == nil {
			continue
		}
		if at, err := http.ParseTime(tt.httpValidators(ctx).LastModified); err == nil && at.Before(time.Now()) {
			out[l.Agency] = at.In(madrid).Format(time.DateOnly)
		}
	}
	return out
}

// sitemap is every page there is, in files. It is kept with the index.
func (x *pageIndex) sitemap() []sitemapFile {
	if v, ok := x.sent.Load("sitemap"); ok {
		return v.([]sitemapFile)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dates := timetableDates(ctx, x)
	latest := func(lines []*pageLine) string {
		day := ""
		for _, l := range lines {
			day = max(day, dates[l.Agency])
		}
		return day
	}
	files := []sitemapFile{{name: "linies"}, {name: "pobles"}}
	for _, l := range x.lines {
		files[0].urls = append(files[0].urls, siteAddress{"line", l.Slug, dates[l.Agency]})
	}
	files[1].urls = append(files[1].urls, siteAddress{"towns", "", ""})
	for _, t := range x.towns {
		files[1].urls = append(files[1].urls, siteAddress{"town", t.Slug, latest(t.Lines)})
	}
	for part := range slices.Chunk(x.stops, sitemapPart/len(pageLangs)) {
		f := sitemapFile{name: "parades-" + strconv.Itoa(len(files)-1)}
		for _, st := range part {
			f.urls = append(f.urls, siteAddress{"stop", st.Slug, latest(st.Lines)})
		}
		files = append(files, f)
	}
	if ctx.Err() == nil {
		x.sent.Store("sitemap", files)
	}
	return files
}

const sitemapHead = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

var sitePages = [...]string{"/", "/plan", "/dades", "/fonts", "/sobre"}

func (s *Server) hSitemapIndex(q *xreq, res *xres) error {
	var files []sitemapFile
	s.w.await(func() { files = currentPages().sitemap() })
	var b strings.Builder
	b.WriteString(sitemapHead + `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	b.WriteString("<sitemap><loc>" + siteURL() + "/sitemap/web.xml</loc></sitemap>\n")
	for _, f := range files {
		b.WriteString("<sitemap><loc>" + siteURL() + "/sitemap/" + f.name + ".xml</loc>")
		changed := ""
		for _, u := range f.urls {
			changed = max(changed, u.changed)
		}
		if changed != "" {
			b.WriteString("<lastmod>" + changed + "</lastmod>")
		}
		b.WriteString("</sitemap>\n")
	}
	b.WriteString("</sitemapindex>\n")
	return sendKept(res, "application/xml; charset=utf-8", 3600, []byte(b.String()))
}

func (s *Server) hSitemapPart(q *xreq, res *xres) error {
	name, isXML := strings.CutSuffix(jsString(q.params.Get("part")), ".xml")
	if !isXML {
		return errNext
	}
	var b strings.Builder
	b.WriteString(sitemapHead + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	if name == "web" {
		for _, path := range sitePages {
			b.WriteString("<url><loc>" + siteURL() + path + "</loc></url>\n")
		}
	} else {
		var files []sitemapFile
		s.w.await(func() { files = currentPages().sitemap() })
		at := slices.IndexFunc(files, func(f sitemapFile) bool { return f.name == name })
		if at < 0 {
			return errNext
		}
		b.Grow(len(files[at].urls) * len(pageLangs) * 120)
		for _, u := range files[at].urls {
			for _, l := range pageLangs {
				b.WriteString("<url><loc>" + siteURL() + l.path(u.kind, u.slug) + "</loc>")
				if u.changed != "" {
					b.WriteString("<lastmod>" + u.changed + "</lastmod>")
				}
				b.WriteString("</url>\n")
			}
		}
	}
	b.WriteString("</urlset>\n")
	return sendKept(res, "application/xml; charset=utf-8", 3600, []byte(b.String()))
}

// ---- pictures ----

// drawSlots are apart from those of the pages: a picture takes longer, and
// someone asking for thousands must not leave the pages waiting.
var drawSlots = make(chan struct{}, 2)

// drawn runs some drawing without the World lock, a few at a time; false when
// too many are waiting, or one address asks for too many.
func (s *Server) drawn(q *xreq, draw func()) (ok bool) {
	if !visits.allow(clientKey(q.ip), nowMs()) {
		return false
	}
	s.w.await(func() {
		wait := time.NewTimer(pageWait)
		defer wait.Stop()
		select {
		case drawSlots <- struct{}{}:
			defer func() { <-drawSlots }()
			draw()
			ok = true
		case <-wait.C:
		}
	})
	return ok
}

func (s *Server) hPreview(q *xreq, res *xres) error {
	code, isPNG := strings.CutSuffix(jsString(q.params.Get("b")), ".png")
	var body []byte
	if isPNG && !s.drawn(q, func() {
		if l := currentPages().bySlug[jsString(q.params.Get("a"))+"/"+code]; l != nil {
			body = s.previewOf(l)
		}
	}) {
		return s.sendBusy(res, pageCa)
	}
	if body == nil {
		return errNext
	}
	return sendKept(res, "image/png", 7*24*3600, body)
}

func (s *Server) hQR(q *xreq, res *xres) error {
	name, isSVG := strings.CutSuffix(jsString(q.params.Get("b")), ".svg")
	at := slices.IndexFunc(pageLangs[:], func(l pageLang) bool { return l.String() == jsString(q.params.Get("l")) })
	if !isSVG || at < 0 {
		return errNext
	}
	var body []byte
	if !s.drawn(q, func() {
		if st := currentPages().stopAt[jsString(q.params.Get("a"))+"/"+name]; st != nil {
			address := siteURL() + pageLangs[at].path("stop", st.lasting())
			_, short, _ := strings.Cut(siteURL(), "://")
			pg := &page{l: pageLangs[at]}
			body = qrPicture(address, st.Name, pg.townName(st)+" · "+short)
		}
	}) {
		return s.sendBusy(res, pageLangs[at])
	}
	if body == nil {
		return errNext
	}
	return sendKept(res, "image/svg+xml", 24*3600, body)
}

// ---- answers without a page ----

func (res *xres) redirect(status int, to string) {
	res.status = status
	res.h.Set("Location", to)
	res.h.Set("Cache-Control", "no-cache")
	res.h.Set("Content-Type", "text/plain; charset=utf-8")
	res.send([]byte(http.StatusText(status) + ". " + to))
}

func (s *Server) sendNotFound(res *xres, l pageLang) error {
	res.status = 404
	res.h.Set("Content-Type", "text/html; charset=utf-8")
	res.h.Set("Cache-Control", "no-store")
	res.send([]byte(notFoundPage(l, 404)))
	return nil
}

// sendBusy says to come back: too many pages at once, or timetables that are
// still loading after a start.
func (s *Server) sendBusy(res *xres, l pageLang) error {
	res.status = 503
	res.h.Set("Retry-After", "120")
	res.h.Set("Cache-Control", "no-store")
	res.h.Set("Content-Type", "text/html; charset=utf-8")
	res.send([]byte(notFoundPage(l, 503)))
	return nil
}

func notFoundPage(l pageLang, status int) string {
	title, text := "404", l.t("notFound")
	if status == 503 {
		title, text = l.t("busy"), l.t("busyText")
	}
	body := notFoundHTML
	if l != pageCa {
		body = strings.Replace(body, `lang="ca"`, `lang="`+l.String()+`"`, 1)
	}
	body = strings.Replace(body, "<title>404 ", "<title>"+html.EscapeString(title)+" ", 1)
	i := strings.Index(body, "<main>")
	return body[:i] + "<main><h1>" + html.EscapeString(title) + "</h1><p>" + html.EscapeString(text) + `</p><nav><a href="/">` + l.t("home") + `</a><a href="` + l.path("towns", "") + `">` + l.t("towns") + `</a><a href="/plan">` + l.t("plan") + `</a></nav></main></body></html>`
}

// pagesIncomplete is whether some operator's timetable is still being loaded.
func (s *Server) pagesIncomplete() bool {
	st := currentCatalog()
	return len(st.loaded) == 0 || slices.Contains(st.loaded, nil)
}

// oldLineLink is where an address of before leads: /?line=moventis:C-10.
func (s *Server) oldLineLink(q *xreq) string {
	ref, _ := qv(q, "line").(string)
	if ref == "" || len(ref) > 80 {
		return ""
	}
	ref = currentLineRef(ref)
	to := ""
	s.w.await(func() {
		if l := currentPages().byRef[strings.ToLower(strings.TrimPrefix(ref, mataroAgencySlugID+":"))]; l != nil {
			to = l.Slug
		}
	})
	if to == "" {
		return ""
	}
	path := pageCa.path("line", to)
	var rest []string
	if _, query, ok := strings.Cut(q.url, "?"); ok {
		for _, part := range strings.Split(query, "&") {
			if part != "" && part != "line" && !strings.HasPrefix(part, "line=") {
				rest = append(rest, part)
			}
		}
	}
	if len(rest) > 0 {
		path += "?" + strings.Join(rest, "&")
	}
	return path
}

// pageVisits limits the pages one address asks for, apart from its live data.
type pageVisits struct {
	most  int // a minute, from one address
	mu    sync.Mutex
	since int64
	of    map[string]int
}

const pageVisitsClients = 20000

var visits = newPageVisits(240)

func newPageVisits(most int) *pageVisits { return &pageVisits{most: most, of: map[string]int{}} }

func (v *pageVisits) allow(key string, now int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if minute := now / 60000; minute != v.since {
		v.since = minute
		clear(v.of)
	}
	if len(v.of) >= pageVisitsClients && v.of[key] == 0 {
		return true
	}
	v.of[key]++
	return v.of[key] <= v.most
}
