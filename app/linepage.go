package main

// The page of a line: /linia/moventis/c-10.

import (
	"context"
	"html"
	"slices"
	"strings"
	"time"
)

// colors are a line's colour and the ink that reads on it.
func (l *pageLine) colors() (string, string) {
	bg := l.Color
	if !reHexColor.MatchString(bg) {
		bg = "#009485"
	}
	if reHexColor.MatchString(l.Ink) && contrastOf(bg, l.Ink) >= 4.5 {
		return bg, l.Ink
	}
	if contrastOf(bg, "#111315") >= contrastOf(bg, "#ffffff") {
		return bg, "#111315"
	}
	return bg, "#ffffff"
}

// catalogEntry is the line as /api/lines has it, with what the app needs to open
// it before that list has arrived.
func (l *pageLine) catalogEntry() *Obj {
	color, ink := l.colors()
	o := O("id", l.Ref, "code", l.Code, "name", l.Name, "color", color, "textColor", ink,
		"agency", l.Company, "agencyId", l.Agency, "page", l.Slug)
	dirs := make([]any, len(l.Dirs))
	for i, d := range l.Dirs {
		dirs[i] = O("dirId", d.ID, "name", d.Name)
	}
	o.Set("directions", dirs)
	if _, code, rail := strings.Cut(l.Ref, ":"); rail {
		o.Set("id", code)
		o.Set("mode", catalogLineModeLabel(l.info, l.Code))
		o.Set("trackable", false)
		o.Set("lineRef", l.Ref)
		o.Set("openable", true)
	}
	return o
}

// title is "C-10 Mataró - Barcelona"; a line without a public code has a name.
func (l *pageLine) title() string {
	code, name := strings.TrimSpace(l.Code), strings.TrimSpace(l.Name)
	if name == "" || strings.EqualFold(name, code) {
		return code
	}
	if code == "" || strings.HasPrefix(strings.ToLower(name), strings.ToLower(code)+" ") {
		return name
	}
	return code + " " + name
}

// spoken is the line in a sentence.
func (p *page) spoken(l *pageLine) string {
	if l.Code == noPublicCode {
		return p.l.t("theBus", "name", l.Name)
	}
	if l.Name == "" {
		return l.Code
	}
	return p.l.t("theLine", "code", l.Code, "name", l.Name)
}

func (l *pageLine) rail() bool { return l.Mode == "rail" || l.Mode == "metro" }

var pageDayTypes = [...]string{"weekday", "saturday", "sunday"}

// lineTimetable is the answer of /api/line/:lineId/schedule. Call it without
// the World lock.
func (s *Server) lineTimetable(l *pageLine, now time.Time) *Obj {
	// Read and not kept: a robot reading every line would empty it.
	if data, ok := cachedSchedule(scheduleCacheKey(l.Ref, "", now), now); ok {
		return data
	}
	var data *Obj
	if info, op, code, ok := railLineRef(l.Ref); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		data = buildRailLineSchedule(ctx, info, op, code, "", now)
		cancel()
	} else {
		data = s.buildMataroLineSchedule(l.Ref, "", now)
	}
	return data
}

func (s *Server) writeLine(p *page) (bool, string) {
	l := p.index.bySlug[p.slug]
	if l == nil {
		return false, p.index.lineMoved(p.slug)
	}
	p.line = l
	sched := s.lineTimetable(l, p.now)
	stops, kind := p.l.t("stops"), "stopsOf"
	if l.rail() {
		stops, kind = p.l.t("stations"), "stationsOf"
	}
	p.title = p.l.t("lineTitle", "line", l.title(), "stops", stops, "company", l.Company)
	p.about = p.lineAbout(l, sched)
	p.picture = "/imatge/linia/" + l.Slug + ".png"

	// The same card the app draws first: nothing moves when it takes over.
	p.raw(`<section class="line-selector-section facts-banner"><div class="line-selector-card"><h1 class="line-selector-heading"><span class="line-selector-current">`)
	color, ink := l.colors()
	p.raw(`<span class="line-badge-hero line-badge-hero-default" style="background:`, color, `;color:`, ink, `">`, html.EscapeString(l.Code), `</span>`,
		`<span class="line-selector-info"><span class="line-selector-city-tag"><span class="city-dot"></span><span>`, html.EscapeString(l.Company), `</span></span>`,
		`<span class="line-selector-title">`, html.EscapeString(l.appTitle()), `</span></span></span></h1></div></section>`)
	p.raw(`<div class="line-view-loading facts-app"></div>`)

	p.raw(`<article class="facts" id="facts" data-kind="line" data-lang="`, p.l.String(), `" data-slug="`, l.Slug, `" data-days="`, comingDays(p.now), `">`)
	var way []crumb
	if len(l.Towns) > 0 {
		way = append(way, crumb{l.Towns[0].Name, p.url("town", l.Towns[0].Slug)})
	}
	p.crumbs(append(way, crumb{l.title(), ""})...)
	p.el("h2", p.l.t("lineTimes")+": "+l.title())
	p.serviceNote(sched)
	p.notices(append(p.town, s.lineNotices(l, p.now)...))
	if sched == nil || len(sched.Arr("directions")) == 0 {
		p.el(`p class="facts-note"`, p.l.t("noTimetable"))
	}
	for i := range l.Dirs {
		p.lineDirection(l, i, sched, kind)
	}
	if len(l.Towns) > 1 {
		p.el("h3", p.l.t("lineTowns"))
		p.raw(`<ul class="facts-pills">`)
		for _, t := range l.Towns {
			p.raw("<li>")
			p.link(p.url("town", t.Slug), "", t.Name)
			p.raw("</li>")
		}
		p.raw("</ul>")
	}
	p.el(`p class="facts-source"`, p.l.t("lineSource", "company", l.Company))
	p.raw(`</article>`)
	return true, ""
}

// appTitle is the title as the app writes it (lineTitle in Page.tsx).
func (l *pageLine) appTitle() string {
	code, name := strings.TrimSpace(l.Code), strings.TrimSpace(l.Name)
	if name != "" && code == noPublicCode {
		return name
	}
	if name == "" || strings.EqualFold(name, code) {
		return code
	}
	if code == "" || strings.HasPrefix(strings.ToLower(name), strings.ToLower(code)) {
		return name
	}
	return code + " — " + name
}

// lineAbout is the line in two sentences, with what its timetable says.
func (p *page) lineAbout(l *pageLine, sched *Obj) string {
	out := p.l.t("lineAbout", "line", p.spoken(l), "company", l.Company)
	if dirs := sched.dirs(); len(dirs) > 0 {
		for _, day := range pageDayTypes {
			if n, first, last := dayFigures(dirs[0], day); n > 0 {
				out += p.l.t("aboutDay", "day", p.l.t(day), "deps", p.depsText(n, first, last))
				break
			}
		}
	}
	if n := len(l.Towns); n > 1 {
		names := make([]string, 0, 7)
		for _, t := range l.Towns {
			names = append(names, t.Name)
		}
		if n > 6 {
			names = append(names[:5:5], p.l.t("nTowns", "n", p.l.number(n-5)))
		}
		out += p.l.t("aboutTowns", "towns", p.l.list(names))
	}
	return out
}

// comingDays is the kind of each of the next days, for a page kept and read
// without a connection: "2026-12-21:weekday 2026-12-22:weekday". Left out
// are holidays, 24 and 31 December and the days of another season: their times
// are not on the page.
func comingDays(now time.Time) string {
	var out []string
	noon := serviceNoon(now)
	season := resolveSeason(noon.UnixMilli()).Season
	for i := range 7 {
		day := noon.AddDate(0, 0, i)
		if i > 0 && (isRegionalHoliday(day.UnixMilli()) || resolveSeason(day.UnixMilli()).Season != season || day.Month() == time.December && (day.Day() == 24 || day.Day() == 31)) {
			continue
		}
		out = append(out, day.Format(time.DateOnly)+":"+todayScheduleDayType(day))
	}
	return strings.Join(out, " ")
}

// dirs is the directions of a schedule; none without one.
func (o *Obj) dirs() []*Obj {
	if o == nil {
		return nil
	}
	var out []*Obj
	for _, x := range o.Arr("directions") {
		if d, _ := x.(*Obj); d != nil {
			out = append(out, d)
		}
	}
	return out
}

func dayFigures(dir *Obj, day string) (n int, first, last string) {
	d := field(dir.Get("days"), day)
	times, _ := field(d, "times").([]any)
	if len(times) == 0 {
		return 0, "", ""
	}
	return len(times), jsString(times[0]), jsString(times[len(times)-1])
}

func (p *page) depsText(n int, first, last string) string {
	if n == 1 {
		return p.l.t("deps1", "first", first)
	}
	return p.l.t("deps", "n", p.l.number(n), "first", first, "last", last)
}

func (p *page) lineDirection(l *pageLine, i int, sched *Obj, kind string) {
	d := &l.Dirs[i]
	name := p.l.t("toward", "to", l.toward(d))
	if d.Stops[0] == d.Stops[len(d.Stops)-1] && d.Stops[0] != nil {
		name = p.l.t("circular") + " · " + l.toward(d)
	}
	p.raw(`<section class="facts-dir">`)
	p.el("h3", name)
	dir := l.scheduleDir(d, sched)
	if dir == nil && len(sched.dirs()) > 0 {
		p.el(`p class="facts-note"`, p.l.t("noTimetable"))
	}
	if dir != nil {
		p.dayTimes(dir, sched, func() { p.shortTrips(d, jsString(field(dir.Get("selectedStop"), "id"))) })
	}
	p.el("h4", p.l.t(kind))
	p.raw(`<ol class="facts-stops">`)
	var in *town
	for _, st := range d.Stops {
		if st == nil {
			continue
		}
		p.raw("<li>")
		p.link(p.url("stop", st.Slug), "", st.Name)
		if st.Town != nil && st.Town != in && len(l.Towns) > 1 {
			p.raw(" <small>", html.EscapeString(st.Town.Name), "</small>")
		}
		in = st.Town
		p.raw("</li>")
	}
	p.raw("</ol></section>")
}

// shortTrips says which of today's departures do not go to the end of the line.
func (p *page) shortTrips(d *pageDir, from string) {
	var at *pageStop
	for i, st := range d.Stops {
		if st != nil && d.stopID(i) == from {
			at = st
			break
		}
	}
	if at == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	days, err := stopDayOfLines(ctx, at, []*pageLine{p.line}, p.now)
	if err != nil {
		return
	}
	for _, day := range days {
		if day.Dir != d {
			continue
		}
		for _, s := range day.Short {
			list := make([]string, 0, len(s.Secs))
			for _, sec := range s.Secs {
				list = append(list, secClock(sec))
			}
			if len(list) > 0 {
				p.el(`p class="facts-from facts-short"`, p.l.t("endsBefore", "to", s.Toward, "times", strings.Join(list, ", ")))
			}
		}
	}
}

// dayTimes writes a direction's three kinds of day, today's first.
func (p *page) dayTimes(dir, sched *Obj, short func()) {
	today := jsString(sched.Get("todayDayType"))
	missing := sched.Arr("missingDays")
	p.el(`p class="facts-from"`, p.l.t("from", "stop", jsString(field(dir.Get("selectedStop"), "name"))))
	if truthy(dir.Get("approximate")) {
		p.el(`p class="facts-note"`, p.l.t("approxTimes"))
	}
	order := slices.Clone(pageDayTypes[:])
	slices.SortStableFunc(order, func(a, b string) int {
		switch {
		case a == today:
			return -1
		case b == today:
			return 1
		}
		return 0
	})
	for _, day := range order {
		p.raw(`<div class="facts-day`)
		if day == today {
			p.raw(` is-today`)
		}
		p.raw(`" data-day="`, day, `"><h4>`, p.l.t(day))
		if day == today {
			p.raw(` <span class="facts-today">`, p.l.t("today"), `</span>`)
		}
		p.raw(`</h4>`)
		times, _ := field(field(dir.Get("days"), day), "times").([]any)
		switch {
		case len(times) > 0:
			n, first, last := dayFigures(dir, day)
			p.el("p", p.depsText(n, first, last))
			list := make([]string, len(times))
			for i, t := range times {
				list[i] = jsString(t)
			}
			p.times(list)
			if day == today {
				short()
			}
		case slices.Contains(missing, any(day)):
			p.el("p", p.l.t("unknownDay"))
		default:
			p.el("p", p.l.t("noDeps"))
		}
		p.raw(`</div>`)
	}
}

// times writes hours, those of one hour together.
func (p *page) times(list []string) {
	p.raw(`<p class="facts-times">`)
	hour := ""
	for i, t := range list {
		if h, _, _ := strings.Cut(t, ":"); h != hour {
			if hour != "" {
				p.raw(`</span> `)
			}
			hour = h
			p.raw(`<span>`)
		} else if i > 0 {
			p.raw(" ")
		}
		p.raw(html.EscapeString(t))
	}
	if hour != "" {
		p.raw(`</span>`)
	}
	p.raw(`</p>`)
}

// serviceNote says when the times are not certain, and why, as the app does.
func (p *page) serviceNote(o *Obj) {
	if o == nil {
		return
	}
	note := ""
	if none, _ := o.Get("noServiceToday").(*Obj); none != nil {
		switch {
		case truthy(none.Get("ended")):
			note = p.l.t("service.ended", "date", p.l.dayISO(jsString(none.Get("ended")), p.now))
		case truthy(none.Get("next")):
			note = p.l.t("service.noneUntil", "date", p.l.dayISO(jsString(none.Get("next")), p.now))
		default:
			note = p.l.t("service.none")
		}
	} else if o.Get("calendarExpired") == true {
		note = p.l.t("service.expired")
	}
	if note != "" {
		p.el(`p class="facts-note"`, note)
	}
	if h, _ := o.Get("holiday").(*Obj); h != nil {
		if key := "service." + jsString(h.Get("kind")); pageTexts[key][0] != "" {
			p.el(`p class="facts-note"`, p.l.t(key))
		}
	}
}

// ---- notices, from what is in memory ----

const pageNoticesShown = 4

type pageNotice struct{ title, body, lang, url string }

func (s *Server) lineNotices(l *pageLine, now time.Time) []pageNotice {
	if l.Agency == mataroAgencySlugID {
		return nil // its own are in page.town
	}
	_, code, _ := strings.Cut(l.Ref, ":")
	ids := map[string]bool{}
	for i := range l.Dirs {
		for at := range l.Dirs[i].Stops {
			ids[l.Dirs[i].stopID(at)] = true
		}
	}
	return noticesOf(railAlertsJSON(l.Agency, code, ids, now))
}

// townNotices is the notices of a line of Mataró's buses. Call it with the World
// lock: it reads the list the worker sent last, and asks for nothing.
func (s *Server) townNotices(line string, now time.Time) []pageNotice {
	if s.w.tracker == nil {
		return nil
	}
	list := s.w.tracker.avisosFor(s.w.tracker.avisosList(), line)
	return noticesOf(append(list[:len(list):len(list)], calendarNotices(s.w.tracker.normalizeLineId(line), now.UnixMilli())...))
}

func noticesOf(list []any) []pageNotice {
	var out []pageNotice
	for _, x := range list {
		o, _ := x.(*Obj)
		if o == nil {
			continue
		}
		str := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := o.Get(k).(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
			return ""
		}
		n := pageNotice{title: str("header", "title"), body: str("description"), lang: str("lang"), url: str("url")}
		if n.title == "" || strings.HasPrefix(n.body, strings.TrimRight(n.title, ".… ")) {
			n.title = "" // some operators send the beginning of the text as its title
		}
		if n.title != "" || n.body != "" {
			out = append(out, n)
		}
	}
	return out
}

func (p *page) notices(list []pageNotice) {
	if len(list) == 0 {
		return
	}
	p.raw(`<section class="facts-notices">`)
	p.el("h3", p.l.t("notices"))
	for _, n := range list[:min(pageNoticesShown, len(list))] {
		p.raw(`<details`)
		if n.lang != "" {
			p.raw(` lang="`, html.EscapeString(n.lang), `"`)
		}
		p.raw(`><summary>`)
		title, body := plainNotice(n.title), plainNotice(n.body)
		if title == "" {
			title, body = firstSentence(body)
		}
		p.text(title)
		p.raw(`</summary>`)
		if body != "" {
			p.el("p", body)
		}
		p.raw(`</details>`)
	}
	if more := len(list) - pageNoticesShown; more > 0 {
		p.el("p", p.l.t("moreNotices", "n", p.l.number(more)))
	}
	p.raw(`</section>`)
}

// plainNotice is an operator's text without its markup.
func plainNotice(s string) string {
	return strings.Join(strings.Fields(ambAlertText(s)), " ")
}

// firstSentence splits a long text for the line that opens it.
func firstSentence(s string) (string, string) {
	if i := strings.Index(s, ". "); i > 0 && i < 160 {
		return s[:i+1], s[i+2:]
	}
	r := []rune(s)
	if len(r) <= 160 {
		return s, ""
	}
	cut := strings.LastIndexByte(string(r[:150]), ' ')
	return s[:max(cut, 1)] + "…", s
}

// lineMoved is the present address of a line whose old one was asked for.
func (x *pageIndex) lineMoved(slug string) string {
	agency, code, ok := strings.Cut(slug, "/")
	if !ok {
		return ""
	}
	if l := x.moved[slug]; l != nil {
		return l.Slug
	}
	for old, now := range renamedLineRefs {
		oldAgency, oldCode, _ := strings.Cut(old, ":")
		if l := x.byRef[strings.ToLower(now)]; l != nil && code == slugOf(oldCode) && agency == pageAgencySlug(oldAgency) {
			return l.Slug
		}
	}
	// By the operator's id, as in the older links: /linia/renfe_rodalies/r1.
	if l := x.byRef[agency+":"+code]; l != nil {
		return l.Slug
	}
	if agency == mataroAgencySlugID || agency == "mataro-bus" {
		if l := x.byRef[code]; l != nil {
			return l.Slug
		}
	}
	// A code that several lines share now, or that one no longer shares.
	base := pageAgencySlug(agency) + "/" + slugOf(code)
	for at, tail := base, ""; ; {
		if l := x.bySlug[at]; l != nil && at != slug && sharesWord(tail, slugOf(l.Name)) {
			return l.Slug
		}
		i := strings.LastIndexByte(at, '-')
		if i <= strings.IndexByte(at, '/') {
			break
		}
		at, tail = at[:i], strings.Trim(at[i+1:]+"-"+tail, "-")
	}
	for _, l := range x.lines {
		if pageAgencySlug(l.Agency)+"/"+slugOf(l.Code) == base {
			return l.Slug
		}
	}
	return ""
}

// sharesWord is whether what followed a line's code was its name: an address
// that only begins like one of ours is of nothing.
func sharesWord(tail, name string) bool {
	if tail == "" {
		return true
	}
	words := strings.Split(name, "-")
	return slices.ContainsFunc(strings.Split(tail, "-"), func(w string) bool { return len(w) > 3 && slices.Contains(words, w) })
}
