package main

// The pages the server writes itself, for whoever arrives from a search or a
// shared link: they read well without JavaScript, and the app takes over from
// them. Nothing here asks an operator for anything: timetables, and what is
// already in memory. Addresses and texts are in pageindex.go and pagetext.go.

import (
	"html"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// siteURL is where the public site is. A copy of it anywhere else (the preview,
// a laptop) tells search engines to stay out.
var siteURL = sync.OnceValue(func() string {
	return strings.TrimRight(firstNonEmpty(os.Getenv("ARRIBO_SITE_URL"), "https://arribo.cat"), "/")
})

// page collects the HTML of one page.
type page struct {
	strings.Builder
	l           pageLang
	kind, slug  string
	title       string
	about       string
	picture     string    // address of its preview picture
	line        *pageLine // the line it is about
	data        []*Obj    // structured data
	now         time.Time
	index       *pageIndex
	hideFromBot bool
	town        []pageNotice // the notices of Mataró's buses for the line
}

func (p *page) raw(parts ...string) {
	for _, s := range parts {
		p.WriteString(s)
	}
}

// text writes a text, escaped.
func (p *page) text(s string) { p.WriteString(html.EscapeString(s)) }

// el writes one element with a text in it. open is its name and attributes.
func (p *page) el(open, text string) {
	name, _, _ := strings.Cut(open, " ")
	p.raw("<", open, ">", html.EscapeString(text), "</", name, ">")
}

func (p *page) link(href, class, text string) {
	p.raw(`<a href="`, html.EscapeString(href), `"`)
	if class != "" {
		p.raw(` class="`, class, `"`)
	}
	p.raw(">", html.EscapeString(text), "</a>")
}

func (p *page) url(kind, slug string) string { return p.l.path(kind, slug) }

// badge is a line's code in its colours.
func (p *page) badge(l *pageLine, class string) {
	color, ink := l.colors()
	p.raw(`<span class="`, class, `" style="background:`, color, `;color:`, ink, `">`, html.EscapeString(l.Code), `</span>`)
}

func (p *page) lineLink(l *pageLine) {
	p.raw(`<a class="facts-line" href="`, p.url("line", l.Slug), `">`)
	p.badge(l, "facts-badge")
	p.raw(`<span>`, html.EscapeString(l.Name), `</span></a>`)
}

type crumb struct{ name, path string }

// crumbs is the way down to this page, as links and as structured data.
func (p *page) crumbs(list ...crumb) {
	list = append([]crumb{{p.l.t("home"), "/"}}, list...)
	items := make([]any, 0, len(list))
	p.raw(`<nav class="facts-crumbs" aria-label="`, p.l.t("crumbs"), `"><ol>`)
	for i, c := range list {
		item := O("@type", "ListItem", "position", float64(i+1), "name", c.name)
		if i == len(list)-1 {
			p.raw(`<li aria-current="page">`, html.EscapeString(c.name), `</li>`)
		} else {
			p.raw(`<li>`)
			p.link(c.path, "", c.name)
			p.raw(`</li>`)
			item.Set("item", siteURL()+c.path)
		}
		items = append(items, item)
	}
	p.raw(`</ol></nav>`)
	p.data = append(p.data, O("@context", "https://schema.org", "@type", "BreadcrumbList", "itemListElement", items))
}

// head is the part of <head> that is this page's own.
func (p *page) head() string {
	var h page
	attr := func(open, value string) { h.raw("<", open, `"`, html.EscapeString(value), "\">\n  ") }
	h.el("title", p.title)
	h.raw("\n  ")
	attr(`meta name="description" content=`, p.about)
	if p.hideFromBot {
		attr(`meta name="robots" content=`, "noindex")
	}
	own := siteURL() + p.url(p.kind, p.slug)
	attr(`link rel="canonical" href=`, own)
	for _, l := range pageLangs {
		attr(`link rel="alternate" hreflang="`+l.String()+`" href=`, siteURL()+l.path(p.kind, p.slug))
	}
	attr(`link rel="alternate" hreflang="x-default" href=`, siteURL()+pageCa.path(p.kind, p.slug))
	attr(`meta property="og:type" content=`, "website")
	attr(`meta property="og:site_name" content=`, "Arribo!")
	attr(`meta property="og:title" content=`, p.title)
	attr(`meta property="og:description" content=`, p.about)
	attr(`meta property="og:url" content=`, own)
	attr(`meta property="og:locale" content=`, [...]string{"ca_ES", "es_ES", "en_GB"}[p.l])
	if p.picture != "" {
		attr(`meta property="og:image" content=`, siteURL()+p.picture)
		attr(`meta property="og:image:width" content=`, strconv.Itoa(previewW))
		attr(`meta property="og:image:height" content=`, strconv.Itoa(previewH))
		attr(`meta name="twitter:card" content=`, "summary_large_image")
	}
	for _, d := range p.data {
		// "<" cannot end the script: the JSON has it escaped.
		h.raw(`<script type="application/ld+json">`, strings.ReplaceAll(string(toJSON(d)), "<", `\u003c`), "</script>\n  ")
	}
	return strings.TrimSpace(h.String())
}

// ---- the frame around it: the built page of the app ----

const (
	markHead  = "<!--meta-->"
	markHead2 = "<!--/meta-->"
	markFacts = "<!--facts-->"
)

type pageFrame struct {
	mod                time.Time
	top, middle, below string // before <head>'s own part, between it and the facts, and after
}

var pageFrames = struct {
	mu sync.Mutex
	of map[string]*pageFrame
}{of: map[string]*pageFrame{}}

// frame is the built HTML of a kind of page in one language, cut where its own
// parts go. Nil when the build does not have it.
func (s *Server) frame(kind string, l pageLang) *pageFrame {
	name := kind + "." + l.String() + ".html"
	path := filepath.Join(s.publicDir, ".pages", name) // the server does not send what is in a hidden folder
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	pageFrames.mu.Lock()
	defer pageFrames.mu.Unlock()
	if f := pageFrames.of[path]; f != nil && f.mod.Equal(fi.ModTime()) {
		return f
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	top, rest, ok1 := strings.Cut(string(raw), markHead)
	_, rest, ok2 := strings.Cut(rest, markHead2)
	middle, below, ok3 := strings.Cut(rest, markFacts)
	if !ok1 || !ok2 || !ok3 {
		return nil
	}
	f := &pageFrame{mod: fi.ModTime(), top: top, middle: middle, below: below}
	pageFrames.of[path] = f
	return f
}

func (p *page) in(f *pageFrame) []byte {
	head := p.head()
	out := make([]byte, 0, len(f.top)+len(head)+len(f.middle)+p.Len()+len(f.below)+200)
	top := f.top
	if p.line != nil {
		// The script that runs before the first paint reads it.
		top = strings.Replace(top, "<html ", `<html data-line="`+html.EscapeString(string(toJSON(p.line.catalogEntry())))+`" `, 1)
	}
	out = append(out, top...)
	out = append(out, head...)
	out = append(out, f.middle...)
	out = append(out, p.String()...)
	return append(out, f.below...)
}

// ---- answering ----

const (
	// pageBuilders is how many pages are written at once: a robot reading them
	// all cannot take the processor from who waits for a bus.
	pageBuilders = 3
	pageWait     = 4 * time.Second
	// pagesLoading is how long after the start an unknown line can still be one
	// whose timetable is not loaded.
	pagesLoading = 5 * time.Minute
)

var (
	pageSlots   = make(chan struct{}, pageBuilders)
	pageStarted = time.Now()
)

// pageWriter fills in a page for a slug; false when nothing has it. to is where
// the page is now, when it moved.
type pageWriter func(s *Server, p *page) (ok bool, to string)

// pageCaching has the browser ask again on every visit, so a deploy is seen at
// once, but lets it keep the page to go back to it: with no-store it could not.
const pageCaching = "no-cache"

func (s *Server) pageRoutes() {
	s.siteRoutes()
	kinds := []struct {
		kind  string
		write pageWriter
	}{{"line", (*Server).writeLine}, {"stop", (*Server).writeStop}, {"town", (*Server).writeTown}}
	for _, k := range kinds {
		for _, l := range pageLangs {
			path := l.path(k.kind, "")
			handler := func(q *xreq, res *xres) error { return s.sendMadePage(q, res, k.kind, l, path, k.write) }
			if k.kind == "town" {
				s.get(p(path+":a"), handler)
			} else {
				s.get(p(path+":a/:b"), handler)
			}
		}
	}
	for _, l := range pageLangs {
		s.get(p(l.path("towns", "")), func(q *xreq, res *xres) error {
			return s.sendMadePage(q, res, "towns", l, "", (*Server).writeTowns)
		})
	}
}

func (s *Server) sendMadePage(q *xreq, res *xres, kind string, l pageLang, prefix string, write pageWriter) error {
	if !visits.allow(clientKey(q.ip), nowMs()) {
		res.h.Set("Retry-After", "60")
		res.status = 429
		res.h.Set("Cache-Control", "no-store")
		res.setContentType("text/plain")
		res.send([]byte("Too many pages; try again in a minute."))
		return nil
	}
	pg := &page{l: l, kind: kind, now: time.UnixMilli(nowMs())}
	if prefix != "" {
		pg.slug = strings.Trim(jsLower(jsString(q.params.Get("a"))+"/"+jsString(or(q.params.Get("b"), ""))), "/")
	}
	frameKind := kind
	if kind == "towns" {
		frameKind = "town"
	}
	f := s.frame(frameKind, l)
	if f == nil {
		return errNext
	}
	if code, isTown := strings.CutPrefix(pg.slug, "mataro-bus/"); isTown && kind == "line" {
		pg.town = s.townNotices(code, pg.now)
	}
	var body []byte
	ok, busy, to := false, false, ""
	s.w.await(func() {
		wait := time.NewTimer(pageWait)
		defer wait.Stop()
		select {
		case pageSlots <- struct{}{}:
			defer func() { <-pageSlots }()
		case <-wait.C:
			busy = true
			return
		}
		pg.index = currentPages()
		if ok, to = write(s, pg); ok {
			body = pg.in(f)
		}
	})
	switch {
	case busy || !ok && to == "" && time.Since(pageStarted) < pagesLoading && len(pg.slug) > 0 && s.pagesIncomplete():
		return s.sendBusy(res, l)
	case to != "":
		res.redirect(301, l.path(kind, to)+querySuffix(q))
		return nil
	case !ok:
		return s.sendNotFound(res, l)
	}
	if !s.isSite(q) {
		res.h.Set("X-Robots-Tag", "noindex")
	}
	// Kept by the browser to go back at once, asked again on every visit.
	res.h.Set("Cache-Control", pageCaching)
	res.h.Set("Content-Language", l.String())
	res.setContentType("text/html; charset=utf-8")
	res.send(body)
	return nil
}

func querySuffix(q *xreq) string {
	if _, query, ok := strings.Cut(q.url, "?"); ok && query != "" {
		return "?" + query
	}
	return ""
}

// isSite is whether the request is for the public site and not for a copy.
func (s *Server) isSite(q *xreq) bool {
	_, host, _ := strings.Cut(siteURL(), "://")
	return strings.EqualFold(q.r.Host, host)
}
