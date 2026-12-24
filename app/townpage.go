package main

// The page of a town, /poble/mataro, and the list of them all, /pobles.

import (
	"cmp"
	"html"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	townMainStops = 8
	townBoards    = 3 // of the main stops, those with their next departures
	townBoardRows = 4
	townAllStops  = 160
	townDirect    = 8
)

// weight orders the stops of a town: stations, and stops with more lines.
func (s *pageStop) weight() int {
	w := len(s.Lines)
	switch s.Mode {
	case "rail":
		w = w*4 + 20
	case "metro":
		w = w*3 + 8
	case "tram":
		w = w*2 + 4
	default:
		if isMajorBusHubName(s.fold) {
			w += 12
		}
	}
	return w
}

func (s *Server) writeTown(p *page) (bool, string) {
	t := p.index.townAt[p.slug]
	if t == nil {
		return false, ""
	}
	l := p.l
	companies := companiesOf(t.Lines)
	shown := companies
	if len(shown) > 5 {
		shown = append(shown[:4:4], strconv.Itoa(len(companies)-4)+" "+map[pageLang]string{pageCa: "empreses més", pageEs: "empresas más", pageEn: "more companies"}[l])
	}
	goals := p.goals(t)
	about := "townAbout"
	fill := []string{"n", l.number(len(t.Lines)), "town", t.Name, "comarca", t.Comarca, "companies", l.list(shown), "places", ""}
	names := make([]string, len(goals))
	for i, g := range goals {
		names[i] = g.Name
	}
	fill[9] = l.list(names)
	switch {
	case len(goals) == 0:
		about = "townAboutHere"
	case len(t.Lines) == 1:
		about = "townAbout1"
	}
	p.title, p.about = l.t("townTitle", "town", t.Name), l.t(about, fill...)

	p.raw(`<article class="facts facts-town" id="facts" data-kind="town" data-lang="`, l.String(), `">`)
	p.crumbs(crumb{l.t("towns"), p.url("towns", "")}, crumb{t.Name, ""})
	p.el(`h1 class="facts-title"`, l.t("townHeading", "town", t.Name))
	p.raw(`<p class="facts-sub">`)
	p.link(p.url("towns", "")+"#"+slugOf(t.Comarca), "", t.Comarca)
	p.raw(` · `, l.n("nLines", len(t.Lines)), ` · `, l.n("nStops", len(t.Stops)), `</p>`)

	main := t.Stops[:min(townMainStops, len(t.Stops))]
	p.raw(`<div class="facts-columns"><section>`)
	p.el("h2", l.t("mainStops"))
	p.raw(`<ol class="facts-list facts-numbered">`)
	for _, st := range main {
		p.raw("<li>")
		p.link(p.url("stop", st.Slug), "", st.Name)
		p.raw(` <small>`, html.EscapeString(p.kindOf(st)), ` · `, html.EscapeString(p.lineNames(st.Lines, 6)), `</small></li>`)
	}
	p.raw(`</ol></section>`)
	p.townMap(t, main)
	p.raw(`</div>`)

	p.el("h2", l.t("next"))
	p.el(`p class="facts-from"`, l.t("nextSub"))
	boards := main[:min(townBoards, len(main))]
	days := make([][]*stopLineDay, len(boards))
	var wait sync.WaitGroup
	for i, st := range boards {
		wait.Go(func() { days[i] = stopDayOf(st, p.now) })
	}
	wait.Wait()
	p.raw(`<div class="facts-boards">`)
	for i, st := range boards {
		p.raw(`<section><h3>`)
		p.link(p.url("stop", st.Slug), "", st.Name)
		p.raw(`</h3>`)
		p.nextDepartures(days[i], townBoardRows, true)
		p.raw(`</section>`)
	}
	p.raw(`</div>`)

	for _, g := range goals {
		p.wayTo(t, g)
	}

	p.el("h2", l.t("townLines"))
	for _, c := range companies {
		p.raw(`<section class="facts-dir">`)
		p.el("h3", c)
		p.raw(`<ul class="facts-lines">`)
		for _, line := range t.Lines {
			if line.Company == c {
				p.raw("<li>")
				p.lineLink(line)
				p.raw("</li>")
			}
		}
		p.raw(`</ul></section>`)
	}
	if len(t.Stops) > len(main) {
		p.el("h2", l.t("allStops"))
		all := slices.Clone(t.Stops[:min(townAllStops, len(t.Stops))])
		slices.SortStableFunc(all, func(a, b *pageStop) int { return cmp.Compare(a.fold, b.fold) })
		p.raw(`<ul class="facts-pills">`)
		for _, st := range all {
			p.raw("<li>")
			p.link(p.url("stop", st.Slug), "", st.Name)
			p.raw("</li>")
		}
		p.raw(`</ul>`)
		if more := len(t.Stops) - len(all); more > 0 {
			p.el(`p class="facts-from"`, l.t("moreStops", "n", l.number(more)))
		}
	}
	p.el(`p class="facts-source"`, l.t("stopSource", "company", l.list(shown))+" "+l.t("borders"))
	p.raw(`</article>`)
	return true, ""
}

const barcelonaTown = "080193"

// goals is where a town page says how to get to: the capital of its comarca and
// Barcelona.
func (p *page) goals(t *pageTown) []*town {
	towns := catalanTowns()
	var out []*town
	for _, id := range []string{t.SeatID, barcelonaTown} {
		if g := towns.byID[id]; g != nil && g != t.town && !slices.Contains(out, g) && p.index.townAt[g.Slug] != nil {
			out = append(out, g)
		}
	}
	return out
}

type directLine struct {
	line *pageLine
	from *pageStop
}

// directTo is the lines that go from one town to another without a change.
func (t *pageTown) directTo(g *town) []directLine {
	var out []directLine
	for _, l := range t.Lines {
		if from := l.boards(t.town, g); from != nil {
			out = append(out, directLine{l, from})
		}
	}
	slices.SortStableFunc(out, func(a, b directLine) int {
		return cmp.Or(cmp.Compare(modeSearchRank(a.line.Mode), modeSearchRank(b.line.Mode)), cmp.Compare(b.line.trips(), a.line.trips()))
	})
	return out
}

// boards is the main stop of a town where the line takes people to another;
// nil when it does not go there.
func (l *pageLine) boards(from, to *town) *pageStop {
	var best *pageStop
	for i := range l.Dirs {
		d := &l.Dirs[i]
		var here *pageStop
		for at, st := range d.Stops {
			if st == nil {
				continue
			}
			only := 0 // 2 boards only, 3 leaves only
			if d.rail != nil {
				only = d.rail.Stops[at].SubeBaja
			}
			if st.Town == from && only != 3 && (here == nil || st.weight() > here.weight()) {
				here = st
			}
			if here != nil && st.Town == to && only != 2 {
				if best == nil || here.weight() > best.weight() {
					best = here
				}
				break
			}
		}
	}
	return best
}

func (l *pageLine) trips() int {
	n := 0
	for i := range l.Dirs {
		if l.Dirs[i].rail != nil {
			n += l.Dirs[i].rail.Trips
		}
	}
	return n
}

func (p *page) wayTo(t *pageTown, g *town) {
	p.raw(`<section>`)
	p.el("h2", p.l.t("goTo", "to", g.Name))
	if direct := t.directTo(g); len(direct) > 0 {
		p.el(`p class="facts-from"`, p.l.t("direct"))
		p.raw(`<ul class="facts-lines">`)
		for _, d := range direct[:min(townDirect, len(direct))] {
			p.raw("<li>")
			p.lineLink(d.line)
			p.raw(` <small>`)
			p.link(p.url("stop", d.from.Slug), "", d.from.Name)
			p.raw(`</small></li>`)
		}
		p.raw(`</ul>`)
	} else {
		p.el(`p class="facts-from"`, p.l.t("noDirect"))
	}
	// In the fragment, which no robot asks for.
	v := url.Values{}
	for side, place := range map[string]*town{"from": t.town, "to": g} {
		v.Set(side, place.Name)
		v.Set(side+"Lat", coordText(place.At.Lat))
		v.Set(side+"Lon", coordText(place.At.Lon))
	}
	p.raw(`<p>`)
	p.link("/plan#"+v.Encode(), "btn btn-secondary", p.l.t("planTrip", "to", g.Name))
	p.raw(`</p></section>`)
}

// townMap draws the town's border, its railways and its main stops.
func (p *page) townMap(t *pageTown, stops []*pageStop) {
	const width = 360.0
	k := math.Cos(t.At.Lat * math.Pi / 180)
	minLat, maxLat, minLon, maxLon := float64(t.minLat), float64(t.maxLat), float64(t.minLon), float64(t.maxLon)
	if t.Area > 0 {
		// A large town with its stops in one corner: closer to them.
		sLat, SLat, sLon, SLon := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, s := range stops {
			sLat, SLat = math.Min(sLat, s.Lat*townUnit), math.Max(SLat, s.Lat*townUnit)
			sLon, SLon = math.Min(sLon, s.Lon*townUnit), math.Max(SLon, s.Lon*townUnit)
		}
		pad := math.Max(math.Max(SLat-sLat, (SLon-sLon)*k)*0.35, 700)
		minLat, maxLat = math.Max(minLat, sLat-pad), math.Min(maxLat, SLat+pad)
		minLon, maxLon = math.Max(minLon, sLon-pad/k), math.Min(maxLon, SLon+pad/k)
	}
	if maxLat <= minLat || maxLon <= minLon {
		return
	}
	scale := width / ((maxLon - minLon) * k)
	height := math.Min((maxLat-minLat)*scale, width*1.1)
	if (maxLat-minLat)*scale > height {
		scale = height / (maxLat - minLat)
	}
	left := (width - (maxLon-minLon)*k*scale) / 2
	at := func(lat, lon float64) (string, string) {
		n := func(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }
		return n(left + (lon-minLon)*k*scale), n((maxLat - lat) * scale)
	}
	p.raw(`<figure class="facts-map"><svg viewBox="0 0 `, strconv.Itoa(int(width)), ` `, strconv.Itoa(int(height)), `" role="img" aria-label="`, html.EscapeString(p.l.t("mapOf", "town", t.Name)), `"><path class="facts-map-land" d="`)
	for _, r := range t.rings {
		px, py := "", ""
		for i := 0; i+1 < len(r); i += 2 {
			x, y := at(float64(r[i]), float64(r[i+1]))
			if x == px && y == py {
				continue
			}
			if i == 0 {
				p.raw("M", x, " ", y)
			} else {
				p.raw("L", x, " ", y)
			}
			px, py = x, y
		}
		p.raw("Z")
	}
	p.raw(`"/>`)
	p.railways(t, at)
	for i, s := range stops {
		x, y := at(s.Lat*townUnit, s.Lon*townUnit)
		n := strconv.Itoa(i + 1)
		p.raw(`<a href="`, p.url("stop", s.Slug), `" tabindex="-1" aria-hidden="true"><circle class="facts-map-stop" cx="`, x, `" cy="`, y, `" r="9"/><text x="`, x, `" y="`, y, `" dy="3.5">`, n, `</text></a>`)
	}
	p.raw(`</svg></figure>`)
}

// railways draws the tracks of the trains and trams that stop in the town.
func (p *page) railways(t *pageTown, at func(lat, lon float64) (string, string)) {
	drawn := 0
	for _, l := range t.Lines {
		if l.Mode == "bus" || len(l.Dirs) == 0 || l.Dirs[0].rail == nil || drawn == 12 {
			continue
		}
		drawn++
		p.raw(`<path class="facts-map-rail" d="`)
		in, px, py := false, "", ""
		for _, pt := range l.Dirs[0].rail.path() {
			la, lo := pt[0]*townUnit, pt[1]*townUnit
			const margin = 1500
			if la < float64(t.minLat)-margin || la > float64(t.maxLat)+margin || lo < float64(t.minLon)-margin || lo > float64(t.maxLon)+margin {
				in = false
				continue
			}
			x, y := at(la, lo)
			if in && x == px && y == py {
				continue
			}
			if in {
				p.raw("L", x, " ", y)
			} else {
				p.raw("M", x, " ", y)
			}
			in, px, py = true, x, y
		}
		p.raw(`"/>`)
	}
}

func (s *Server) writeTowns(p *page) (bool, string) {
	l, x := p.l, p.index
	p.title, p.about = l.t("townsTitle"), l.t("townsAbout", "n", l.number(len(x.towns)))
	p.raw(`<article class="facts facts-town" id="facts" data-kind="towns" data-lang="`, l.String(), `">`)
	p.crumbs(crumb{l.t("towns"), ""})
	p.el(`h1 class="facts-title"`, l.t("townsHeading"))
	p.el(`p class="facts-sub"`, p.about)
	by := map[string][]*pageTown{}
	var comarques []string
	for _, t := range x.towns {
		if by[t.Comarca] == nil {
			comarques = append(comarques, t.Comarca)
		}
		by[t.Comarca] = append(by[t.Comarca], t)
	}
	order := func(name string) string {
		name = foldAccents(name)
		for _, article := range []string{"l'", "la ", "les ", "el ", "els "} {
			if rest, ok := strings.CutPrefix(name, article); ok {
				return rest
			}
		}
		return name
	}
	slices.SortFunc(comarques, func(a, b string) int { return cmp.Compare(order(a), order(b)) })
	for _, c := range comarques {
		slices.SortFunc(by[c], func(a, b *pageTown) int { return cmp.Compare(order(a.Name), order(b.Name)) })
		p.raw(`<section class="facts-dir" id="`, slugOf(c), `">`)
		p.el("h2", c)
		p.raw(`<ul class="facts-pills">`)
		for _, t := range by[c] {
			p.raw("<li>")
			p.link(p.url("town", t.Slug), "", t.Name)
			p.raw("</li>")
		}
		p.raw(`</ul></section>`)
	}
	p.el(`p class="facts-source"`, l.t("borders"))
	p.raw(`</article>`)
	return true, ""
}
