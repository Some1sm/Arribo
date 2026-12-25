package main

// The page of a stop: /parada/mataro/estacio.

import (
	"context"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// stopDays keeps the timetable of the last stops asked for.
var stopDays = struct {
	mu   sync.Mutex
	date string
	of   map[*pageStop][]*stopLineDay
}{}

const stopDaysMax = 400

// stopDayOf is stopDay, kept for the day. Call it without the World lock.
func stopDayOf(s *pageStop, now time.Time) []*stopLineDay {
	date := gtfsDay(serviceNoon(now))
	stopDays.mu.Lock()
	if stopDays.date != date || len(stopDays.of) >= stopDaysMax {
		stopDays.date, stopDays.of = date, map[*pageStop][]*stopLineDay{}
	}
	days, ok := stopDays.of[s]
	stopDays.mu.Unlock()
	if ok {
		return days
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	days, err := stopDay(ctx, s, now)
	yesterday, err2 := stopDay(ctx, s, now.AddDate(0, 0, -1))
	for i, before := range yesterday {
		days[i].addNight(before)
	}
	if ctx.Err() == nil && err == nil && err2 == nil {
		stopDays.mu.Lock()
		if stopDays.date == date {
			stopDays.of[s] = days
		}
		stopDays.mu.Unlock()
	}
	return days
}

// kindOf is what a stop is, in words.
func (p *page) kindOf(s *pageStop) string {
	if s.Mode == "bus" && isMajorBusHubName(s.fold) {
		return p.l.t("kind.station")
	}
	return p.l.t("kind." + s.Mode)
}

func (p *page) townName(s *pageStop) string {
	if s.Town == nil {
		return p.l.t("outside")
	}
	return s.Town.Name
}

// companiesOf is the companies of some lines, those with more lines first.
func companiesOf(lines []*pageLine) []string {
	count := map[string]int{}
	var names []string
	for _, l := range lines {
		if count[l.Company]++; count[l.Company] == 1 {
			names = append(names, l.Company)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return count[b] - count[a] })
	return names
}

// lineNames is "la línia C-10", or "les línies C-10 i N80", for a sentence.
func (p *page) lineNames(lines []*pageLine, most int) string {
	var names []string
	for _, l := range lines {
		n := l.Code
		if n == noPublicCode {
			n = l.Name
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) > most {
		names = append(names[:most-1:most-1], p.l.t("nLines", "n", p.l.number(len(names)-most+1)))
	}
	return p.l.list(names)
}

func (s *Server) writeStop(p *page) (bool, string) {
	st := p.index.stopAt[p.slug]
	if st == nil {
		return false, p.index.stopMoved(p.slug)
	}
	town := p.townName(st)
	title := "stopTitle"
	if st.Town == nil || strings.EqualFold(st.Name, town) {
		title = "stopTitleOut"
	}
	p.title = p.l.t(title, "stop", st.Name, "town", town)
	p.about = p.l.t(map[bool]string{true: "stopAbout1", false: "stopAbout"}[len(st.Lines) == 1],
		"kind", p.kindOf(st), "stop", st.Name, "town", town, "lines", p.lineNames(st.Lines, 8))
	p.data = append(p.data, p.placeData(st))
	days := stopDayOf(st, p.now)

	p.raw(`<article class="facts facts-stop" id="facts" data-kind="stop" data-lang="`, p.l.String(), `" data-slug="`, st.Slug, `"`,
		` data-days="`, serviceNoon(p.now).Format(time.DateOnly), `" data-lat="`, coordText(st.Lat), `" data-lon="`, coordText(st.Lon), `" data-mode="`, st.Mode, `">`)
	var way []crumb
	if st.Town != nil {
		way = append(way, crumb{p.l.t("towns"), p.url("towns", "")}, crumb{st.Town.Name, p.url("town", st.Town.Slug)})
	}
	p.crumbs(append(way, crumb{st.Name, ""})...)
	p.el(`h1 class="facts-title"`, st.Name)
	p.raw(`<p class="facts-sub">`, html.EscapeString(p.kindOf(st)), ` · `)
	if st.Town != nil {
		p.link(p.url("town", st.Town.Slug), "", town)
	} else {
		p.text(town)
	}
	p.raw(`</p>`)

	p.raw(`<section class="facts-next" id="facts-next" aria-labelledby="facts-next-title"><h2 id="facts-next-title">`, p.l.t("next"), `</h2><div id="facts-board">`)
	p.nextDepartures(days, boardRows, false)
	if len(nextOf(days, p.now, 1)) == 0 {
		p.laterList(st)
	}
	p.raw(`</div></section>`)
	p.stopActions(st)

	p.el("h2", p.l.t("dayTimes", "date", p.l.day(serviceNoon(p.now))))
	for _, d := range withShort(days) {
		p.stopLine(d)
	}
	if near := p.index.near(st, 300, 8); len(near) > 0 {
		p.el("h2", p.l.t("nearStops"))
		p.raw(`<ul class="facts-list">`)
		for _, o := range near {
			p.raw("<li>")
			p.link(p.url("stop", o.Slug), "", o.Name)
			p.raw(` <small>`, p.l.t("metres", "n", strconv.Itoa(int(distM(st.Lat, st.Lon, o.Lat, o.Lon)/10)*10)), ` · `, html.EscapeString(p.lineNames(o.Lines, 6)), `</small></li>`)
		}
		p.raw("</ul>")
	}
	p.el(`p class="facts-source"`, p.l.t("stopSource", "company", p.l.list(companiesOf(st.Lines))))
	p.raw(`</article>`)
	return true, ""
}

func coordText(v float64) string { return strconv.FormatFloat(v, 'f', 5, 64) }

// stopActions are the links that also work without JavaScript. The app adds the
// others beside them.
func (p *page) stopActions(st *pageStop) {
	at := coordText(st.Lat) + "," + coordText(st.Lon)
	place := func(side string) string {
		v := url.Values{}
		v.Set(side, st.Name)
		v.Set(side+"Lat", coordText(st.Lat))
		v.Set(side+"Lon", coordText(st.Lon))
		return "/plan#" + v.Encode() // in the fragment, which no robot asks for
	}
	p.raw(`<div class="facts-actions" id="facts-actions">`)
	p.link(place("to"), "btn btn-primary", p.l.t("plan"))
	p.link(place("from"), "btn btn-secondary", p.l.t("planFrom"))
	p.raw(`<a class="btn btn-secondary" rel="noopener noreferrer" target="_blank" href="https://www.openstreetmap.org/?mlat=`, coordText(st.Lat), `&amp;mlon=`, coordText(st.Lon), `#map=18/`, strings.ReplaceAll(at, ",", "/"), `">`, p.l.t("onMap"), `</a>`)
	p.link("/codi/"+p.l.String()+"/"+st.Slug+".svg", "btn btn-secondary facts-qr", p.l.t("qr"))
	p.raw(`</div>`)
}

// boardRows is how many departures the first board has: as many as fit on a phone.
const boardRows = 8

type nextDeparture struct {
	day *stopLineDay
	sec int
}

// nextOf is the departures from now on, in order.
func nextOf(days []*stopLineDay, now time.Time, most int) []nextDeparture {
	noon := serviceNoon(now)
	at := int(now.Unix()-noon.Unix()) + 12*3600
	var out []nextDeparture
	for _, d := range withShort(days) {
		for _, secs := range [][]int{d.Night, d.Secs} {
			for _, sec := range secs {
				if sec >= at-30 {
					out = append(out, nextDeparture{d, sec})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b nextDeparture) int { return a.sec - b.sec })
	// The operator's file can have one bus twice, or in both directions of a circle.
	seen := map[string]bool{}
	out = slices.DeleteFunc(out, func(n nextDeparture) bool {
		key := n.day.Line.Slug + "|" + n.day.Toward + "|" + secClock(n.sec)
		again := seen[key]
		seen[key] = true
		return again
	})
	return out[:min(most, len(out))]
}

// clock is the hour as it is read; ≈ when it is worked out.
func (d *stopLineDay) clock(hour string) string {
	if d.Approx {
		return "≈ " + hour
	}
	return hour
}

func secClock(sec int) string {
	m := sec / 60 % 1440
	return string([]byte{byte('0' + m/600), byte('0' + m/60%10), ':', byte('0' + m%60/10), byte('0' + m%10)})
}

// nextDepartures writes the rows the app fills in later with what is live.
func (p *page) nextDepartures(days []*stopLineDay, most int, from bool) {
	next := nextOf(days, p.now, most)
	if len(next) == 0 {
		key := "noneKnown"
		for _, d := range days {
			if len(d.Secs) > 0 {
				key = "noneLeft"
				break
			}
			if !d.Unknown && !d.Ends {
				key = "noneToday"
			}
		}
		p.el(`p class="facts-note"`, p.l.t(key))
		return
	}
	p.raw(`<ol class="facts-board">`)
	for _, n := range next {
		p.raw(`<li><a href="`, p.url("line", n.day.Line.Slug), `">`)
		p.badge(n.day.Line, "facts-badge")
		p.raw(`<span class="facts-board-to">`, html.EscapeString(n.day.Toward), `</span>`,
			`<span class="facts-board-at"><strong>`, n.day.clock(secClock(n.sec)), `</strong><small>`, p.l.t("byTimetable"), `</small></span></a></li>`)
	}
	p.raw(`</ol>`)
}

// laterList are the next departures on another day, under "none left today".
func (p *page) laterList(st *pageStop) {
	ctx, cancel := context.WithTimeout(context.Background(), laterTimeout)
	defer cancel()
	next := laterDepartures(ctx, p.index, st, "", st.Lines, allTheirDays, p.now, p.now)
	if len(next) == 0 {
		return
	}
	p.el(`p class="facts-note"`, p.l.t("nextAfter"))
	p.raw(`<ol class="facts-board">`)
	for _, n := range next {
		p.raw(`<li><a href="`, p.url("line", n.day.Line.Slug), `">`)
		p.badge(n.day.Line, "facts-badge")
		p.raw(`<span class="facts-board-to">`, html.EscapeString(n.day.Toward), `</span>`,
			`<span class="facts-board-at"><strong>`, n.day.clock(n.at.In(madrid).Format("15:04")), `</strong><small>`, p.l.day(n.at.In(madrid)), `</small></span></a></li>`)
	}
	p.raw(`</ol>`)
}

// stopLine is what one line does here today.
func (p *page) stopLine(d *stopLineDay) {
	p.raw(`<section class="facts-dir" data-ref="`, html.EscapeString(d.Line.Ref), `" data-toward="`, html.EscapeString(d.Toward), `"`)
	if len(d.Night) > 0 { // for the page read without a connection in the small hours
		p.raw(` data-night="`)
		for i, sec := range d.Night {
			if i > 0 {
				p.raw(" ")
			}
			p.raw(secClock(sec))
		}
		p.raw(`"`)
	}
	p.raw(`><h3>`)
	p.lineLink(d.Line)
	p.raw(`</h3>`)
	switch {
	case d.Ends:
		p.el("p", p.l.t("endsHere"))
	case d.Unknown:
		p.el("p", p.l.t("toward", "to", d.Toward)+". "+p.l.t("noTimetable"))
	case len(d.Secs) == 0:
		p.el("p", p.l.t("toward", "to", d.Toward)+": "+strings.ToLower(p.l.t("noDeps")))
	default:
		p.el("p", p.l.t("toward", "to", d.Toward)+": "+p.depsText(len(d.Secs), secClock(d.Secs[0]), secClock(d.Secs[len(d.Secs)-1])))
		if d.Approx {
			p.el(`p class="facts-note"`, p.l.t("approxTimes"))
		}
		if d.StandIn {
			p.el(`p class="facts-note"`, p.l.t("standIn"))
		}
		if key := "service." + d.Doubt; pageTexts[key][0] != "" {
			p.el(`p class="facts-note"`, p.l.t(key))
		}
		list := make([]string, 0, len(d.Secs))
		for _, s := range d.Secs {
			if c := secClock(s); len(list) == 0 || list[len(list)-1] != c {
				list = append(list, c)
			}
		}
		p.times(list)
	}
	p.raw(`</section>`)
}

// placeData describes the stop to search engines, with what the page says.
func (p *page) placeData(st *pageStop) *Obj {
	kind := map[string]string{"bus": "BusStop", "rail": "TrainStation", "metro": "SubwayStation", "tram": "CivicStructure"}[st.Mode]
	if st.Mode == "bus" && isMajorBusHubName(st.fold) {
		kind = "BusStation"
	}
	o := O("@context", "https://schema.org", "@type", kind, "name", st.Name, "url", siteURL()+p.url("stop", st.Slug),
		"geo", O("@type", "GeoCoordinates", "latitude", math5(st.Lat), "longitude", math5(st.Lon)))
	if st.Town != nil {
		o.Set("address", O("@type", "PostalAddress", "addressLocality", st.Town.Name, "addressRegion", "Catalunya", "addressCountry", "ES"))
	}
	return o
}

func math5(v float64) float64 {
	n, _ := strconv.ParseFloat(coordText(v), 64)
	return n
}

// stopMoved is the present address of a stop. /parada/id/<line>~<stop> is the
// one other parts of the site use: they know a stop by its line and number.
func (x *pageIndex) stopMoved(slug string) string {
	where, name, ok := strings.Cut(slug, "/")
	if !ok {
		return ""
	}
	if where == "id" {
		ref, id, _ := strings.Cut(name, "~")
		if s := x.stopOf(ref, id); s != nil {
			return s.Slug
		}
		return ""
	}
	// The number or kind that told it from another with its name.
	if i := strings.LastIndexByte(name, '-'); i > 0 {
		if s := x.stopAt[where+"/"+name[:i]]; s != nil {
			if tail := name[i+1:]; tail == "bus" || tail == "rail" || tail == "metro" || tail == "tram" || isDigits(tail) && len(tail) < 3 {
				return s.Slug
			}
		}
	}
	return ""
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// stopOf is the place where a line calls at a stop of its operator.
func (x *pageIndex) stopOf(ref, id string) *pageStop {
	l := x.byRef[strings.ToLower(ref)]
	if l == nil {
		return nil
	}
	for i := range l.Dirs {
		for at, s := range l.Dirs[i].Stops {
			if s != nil && strings.EqualFold(l.Dirs[i].stopID(at), id) {
				return s
			}
		}
	}
	return nil
}
