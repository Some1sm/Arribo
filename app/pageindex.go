package main

// Every line, stop and town that has a page of its own, and its address:
// /linia/moventis/c-10, /parada/mataro/estacio, /poble/mataro. Made from the
// catalog when it changes, and read without locks.

import (
	"cmp"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

// pageAgencySlugs names the operators whose id says little to a rider. The
// others use theirs. An address is kept for good: never change one.
var pageAgencySlugs = map[string]string{
	mataroAgencySlugID:    "mataro-bus",
	"renfe_rodalies":      "rodalies",
	renfeLDAgencyID:       "renfe",
	tramTbxAgencyID:       "trambaix",
	tramTbsAgencyID:       "trambesos",
	gencatBusAgencyID:     "interurba",
	atmUrbanAgencyID:      "urba",
	tusSabadellAgencyID:   "tus-sabadell",
	tmesaTerrassaAgencyID: "tmesa-terrassa",
	gironaAgencyID:        "girona",
	reusAgencyID:          "reus",
	emtTarragonaAgencyID:  "emt-tarragona",
}

const mataroAgencySlugID = "mataro"

func pageAgencySlug(id string) string {
	if s := pageAgencySlugs[id]; s != "" {
		return s
	}
	return strings.ReplaceAll(id, "_", "-")
}

// pageLine is a line with a page.
type pageLine struct {
	Ref        string // as /api/line/:lineId takes it: "moventis:C-10", "3"
	Agency     string
	Slug       string // after /linia/: "moventis/c-10"
	Code, Name string
	Company    string
	Color, Ink string
	Mode       string
	Dirs       []pageDir
	Towns      []*town // in the order it reaches them
	info       operatorInfo
	became     string // the reference of the line listed instead: only its address is kept
}

type pageDir struct {
	ID, Name string
	key      string // the direction in the timetable of Mataró
	Stops    []*pageStop
	rail     *rtLineDirection // one of the two
	mataro   *SchedDirection
}

// stopID is the operator's id of the i-th stop.
func (d *pageDir) stopID(i int) string {
	if d.rail != nil {
		return d.rail.Stops[i].ID
	}
	return d.mataro.Stops[i].ID
}

// toward is where a direction goes: its sign, or its last stop.
func (l *pageLine) toward(d *pageDir) string {
	name := strings.Join(strings.Fields(d.Name), " ")
	if rest, ok := strings.CutPrefix(name, "Cap a "); ok {
		name = rest
	}
	if name == "" && d.Stops[len(d.Stops)-1] != nil {
		name = d.Stops[len(d.Stops)-1].Name
	}
	return name
}

// pageStop is a place where lines call: the stops with one name on both sides
// of a street, or of several operators, are one.
type pageStop struct {
	Name     string
	Slug     string // after /parada/: "mataro/estacio"
	Mode     string
	Lat, Lon float64
	Town     *town // nil outside Catalonia
	Lines    []*pageLine
	fold     string
	order    int
	shared   bool // another place of the town has its name
}

// lasting is an address to print. Which of two places of one name has the plain
// one can change with the timetables; the number at the operator does not.
func (s *pageStop) lasting() string {
	if s.shared {
		for _, l := range s.Lines {
			for i := range l.Dirs {
				if at := slices.Index(l.Dirs[i].Stops, s); at >= 0 {
					return "id/" + url.PathEscape(l.Ref) + "~" + url.PathEscape(l.Dirs[i].stopID(at))
				}
			}
		}
	}
	return s.Slug
}

type pageTown struct {
	*town
	Lines []*pageLine
	Stops []*pageStop // those with more lines first
	fold  string
}

type pageIndex struct {
	key    string
	at     time.Time
	lines  []*pageLine
	stops  []*pageStop
	towns  []*pageTown
	bySlug map[string]*pageLine
	byRef  map[string]*pageLine
	moved  map[string]*pageLine // by the address a line had in another file
	stopAt map[string]*pageStop
	townAt map[string]*pageTown
	sent   sync.Map // what the sitemaps and preview pictures keep of it
}

// noTown takes the place of the town in the address of a stop outside Catalonia.
const noTown = "fora"

var (
	pageIndexMu    sync.Mutex
	pageIndexCache atomic.Pointer[pageIndex]
)

// pageIndexEvery limits how often it is made again while the timetables are
// still loading, one operator after another.
const pageIndexEvery = 5 * time.Second

// currentPages is the index of the catalog as published now. Call it without
// the World lock: the first one after a change takes tens of milliseconds.
func currentPages() *pageIndex {
	st := currentCatalog()
	key := st.key + "|" + madridDateKey(nowMs())
	if x := pageIndexCache.Load(); x != nil && (x.key == key || time.Since(x.at) < pageIndexEvery) {
		return x
	}
	pageIndexMu.Lock()
	defer pageIndexMu.Unlock()
	if x := pageIndexCache.Load(); x != nil && x.key == key {
		return x
	}
	x := buildPageIndex(st.ops, st.loaded, gridFor(""), catalanTowns())
	x.key = key
	pageIndexCache.Store(x)
	return x
}

// keepPagesReady makes the index as the timetables load and when they change,
// so that no visitor waits for it.
func keepPagesReady() {
	for {
		currentPages()
		time.Sleep(pageIndexEvery)
	}
}

type pageStopKey struct {
	town       *town
	mode, name string
}

type pageIndexBuilder struct {
	x      *pageIndex
	towns  *townMap
	places map[pageStopKey][]*pageStop
	folds  map[string]string
}

// samePlaceM is how far apart stops of one name in one town are still one place.
const samePlaceM = 300

func (b *pageIndexBuilder) stop(name, mode string, lat, lon float64) *pageStop {
	f, ok := b.folds[name]
	if !ok {
		f = foldStationName(name)
		b.folds[name] = f
	}
	if f == "" {
		return nil
	}
	k := pageStopKey{b.towns.at(lat, lon), mode, f}
	for _, s := range b.places[k] {
		if distM(s.Lat, s.Lon, lat, lon) <= samePlaceM {
			return s
		}
	}
	s := &pageStop{Name: name, Mode: mode, Lat: lat, Lon: lon, Town: k.town, fold: f, order: len(b.x.stops)}
	b.places[k] = append(b.places[k], s)
	b.x.stops = append(b.x.stops, s)
	return s
}

func (b *pageIndexBuilder) add(l *pageLine) {
	kept := l.Dirs[:0]
	for _, d := range l.Dirs {
		if len(d.Stops) > 1 {
			kept = append(kept, d)
		}
	}
	l.Dirs = kept
	if len(kept) == 0 {
		return
	}
	seen := map[*pageStop]bool{}
	for _, d := range l.Dirs {
		for _, s := range d.Stops {
			if s == nil || seen[s] {
				continue
			}
			seen[s] = true
			s.Lines = append(s.Lines, l)
			if s.Town != nil && !slices.Contains(l.Towns, s.Town) {
				l.Towns = append(l.Towns, s.Town)
			}
		}
	}
	b.x.lines = append(b.x.lines, l)
}

var reMataroStopCode = regexp.MustCompile(` - \d{4}$`)

func buildPageIndex(ops []operatorInfo, loaded []*rtCatalogOp, grid *schedGrid, towns *townMap) *pageIndex {
	b := &pageIndexBuilder{x: &pageIndex{at: time.Now()}, towns: towns, places: map[pageStopKey][]*pageStop{}, folds: map[string]string{}}
	if grid != nil {
		for _, k := range grid.keys {
			b.mataroLine(k, grid.lines[k])
		}
	}
	dedup := getBusDedupSnapshotFor(ops, loaded)
	for i, info := range ops {
		op := loaded[i]
		if op == nil {
			continue
		}
		ended := timetableEnds(info.ID)
		for _, r := range op.Lines {
			prof := op.Profiles[r.Code]
			mode := routeModeFor(info, r.displayCode())
			if own := teisaCopies[info.ID+":"+r.Code]; own != "" && dedup.isSuppressed(info.ID, r.Code) {
				b.x.lines = append(b.x.lines, &pageLine{Ref: info.ID + ":" + r.Code, Agency: info.ID, Code: r.displayCode(), Name: r.Name, became: teisaAgencyID + ":" + own})
				continue
			}
			if prof == nil || mode == "bus" && dedup.isSuppressed(info.ID, r.Code) || ended(r.Code) != "" {
				continue
			}
			l := &pageLine{Ref: info.ID + ":" + r.Code, Agency: info.ID, Code: r.displayCode(), Name: r.Name,
				Company: lineCompany(info, r), Color: r.Color, Ink: r.TextColor, Mode: mode, info: info}
			for di := range prof.Directions {
				rd := &prof.Directions[di]
				d := pageDir{ID: jsString(float64(rd.DirectionID)), Name: rd.Headsign, rail: rd}
				for _, st := range rd.Stops {
					d.Stops = append(d.Stops, b.stop(st.Name, mode, st.Lat, st.Lon))
				}
				l.Dirs = append(l.Dirs, d)
			}
			b.add(l)
		}
	}
	b.x.nameLines()
	b.x.nameStops()
	b.x.nameTowns()
	return b.x
}

func (b *pageIndexBuilder) mataroLine(key string, sl *SchedLine) {
	if sl == nil {
		return
	}
	l := &pageLine{Ref: key, Agency: mataroAgencySlugID, Code: "L" + key, Name: sl.LineName, Company: "Mataró Bus", Color: sl.Color, Mode: "bus"}
	order := sl.DirKeys
	if sl.HasIndexOrder {
		order = sl.DirectionIndexOrder
	}
	for i, dk := range order {
		sd := sl.Directions[dk]
		if sd == nil || sd.Invalid != "" {
			continue
		}
		d := pageDir{ID: jsString(float64(i)), Name: sd.DirectionName, key: dk, mataro: sd}
		for _, st := range sd.Stops {
			d.Stops = append(d.Stops, b.stop(reMataroStopCode.ReplaceAllString(st.Name, ""), "bus", st.Lat, st.Lon))
		}
		l.Dirs = append(l.Dirs, d)
	}
	b.add(l)
}

// nameLines gives each line its address: its code, with its name where an
// operator has several lines of one code.
func (x *pageIndex) nameLines() {
	x.bySlug, x.byRef, x.moved = map[string]*pageLine{}, map[string]*pageLine{}, map[string]*pageLine{}
	same := map[string][]*pageLine{}
	var order []string
	for _, l := range x.lines {
		code := slugOf(l.Code)
		if code == "" {
			code = slugOf(l.Name)
		}
		base := pageAgencySlug(l.Agency) + "/" + code
		if same[base] == nil {
			order = append(order, base)
		}
		same[base] = append(same[base], l)
		x.byRef[strings.ToLower(l.Ref)] = l
	}
	for _, base := range order {
		for _, l := range same[base] {
			slug := base
			if len(same[base]) > 1 {
				slug = strings.TrimRight(base+"-"+shortSlug(slugOf(l.Name)), "-")
			}
			if x.bySlug[slug] != nil {
				_, code, _ := strings.Cut(l.Ref, ":")
				slug += "-" + slugOf(code)
			}
			if x.bySlug[slug] != nil {
				continue // the same line twice
			}
			l.Slug = slug
			x.bySlug[slug] = l
		}
	}
	for _, l := range x.lines {
		if l.became == "" {
			continue
		}
		delete(x.bySlug, l.Slug)
		delete(x.byRef, strings.ToLower(l.Ref))
		if now := x.byRef[strings.ToLower(l.became)]; now != nil {
			x.moved[l.Slug], x.byRef[strings.ToLower(l.Ref)] = now, now
		}
	}
	x.lines = slices.DeleteFunc(x.lines, func(l *pageLine) bool { return l.Slug == "" || l.became != "" })
}

// shortSlug keeps the whole words of a slug that fit in an address.
func shortSlug(s string) string {
	const most = 48
	if len(s) <= most {
		return s
	}
	return s[:max(strings.LastIndexByte(s[:most+1], '-'), 1)]
}

// nameStops gives each stop its address. Of several with one name in a town the
// one with trains keeps it, and then the one with more lines.
func (x *pageIndex) nameStops() {
	x.stopAt = make(map[string]*pageStop, len(x.stops))
	x.stops = slices.DeleteFunc(x.stops, func(s *pageStop) bool { return len(s.Lines) == 0 })
	same := map[string][]*pageStop{}
	var order []string
	for _, s := range x.stops {
		where := noTown
		name := slugOf(s.Name)
		if s.Town != nil {
			where = s.Town.Slug
			if rest, ok := strings.CutPrefix(name, where+"-"); ok && rest != "" {
				name = rest
			}
			if name == where && s.Mode == "rail" {
				name = "estacio"
			}
		}
		base := where + "/" + name
		if same[base] == nil {
			order = append(order, base)
		}
		same[base] = append(same[base], s)
	}
	for _, base := range order {
		group := same[base]
		slices.SortStableFunc(group, func(a, b *pageStop) int {
			return cmp.Or(cmp.Compare(modeSearchRank(a.Mode), modeSearchRank(b.Mode)), cmp.Compare(len(b.Lines), len(a.Lines)), cmp.Compare(a.order, b.order))
		})
		for _, s := range group {
			slug := base
			if x.stopAt[slug] != nil {
				slug = base + "-" + s.Mode
			}
			for n := 2; x.stopAt[slug] != nil; n++ {
				slug = base + "-" + jsString(float64(n))
			}
			s.Slug, s.shared = slug, len(group) > 1
			x.stopAt[slug] = s
		}
	}
}

func (x *pageIndex) nameTowns() {
	x.townAt = map[string]*pageTown{}
	for _, s := range x.stops {
		if s.Town == nil {
			continue
		}
		t := x.townAt[s.Town.Slug]
		if t == nil {
			t = &pageTown{town: s.Town, fold: foldStationName(s.Town.Name)}
			x.townAt[s.Town.Slug] = t
			x.towns = append(x.towns, t)
		}
		t.Stops = append(t.Stops, s)
		for _, l := range s.Lines {
			if l.Slug != "" && !slices.Contains(t.Lines, l) {
				t.Lines = append(t.Lines, l)
			}
		}
	}
	for _, t := range x.towns {
		slices.SortStableFunc(t.Stops, func(a, b *pageStop) int {
			return cmp.Compare(b.weight(), a.weight())
		})
	}
	slices.SortFunc(x.towns, func(a, b *pageTown) int { return cmp.Compare(a.Slug, b.Slug) })
}

// The two addresses the browser works out by itself, from what the catalog
// says of the line (pageOf in web/src/shared/api/linePages.ts).
const (
	pageByCode = "code" // <operator's page>/<code>
	pageByName = "name" // <operator's page>/<code>-<name>
)

// shortPage is how the catalog says the address of a line: all of them in full
// would be a sixth of what the first visit downloads of the catalog.
func shortPage(l *pageLine, agencyID, code, name string) string {
	if !plainLetters(code) || !plainLetters(name) || slugOf(code) == "" {
		return l.Slug
	}
	base := pageAgencySlug(agencyID) + "/" + slugOf(code)
	switch l.Slug {
	case base:
		return pageByCode
	case base + "-" + slugOf(name):
		return pageByName
	}
	return l.Slug
}

// plainLetters says whether a browser folds the text as slugOf does.
func plainLetters(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII && !strings.ContainsRune("àáèéìíòóùúïüçñÀÁÈÉÌÍÒÓÙÚÏÜÇÑ·'’–—ºª", r) {
			return false
		}
	}
	return true
}

// addTo gives each line of the catalog the address of its page, and each
// operator the beginning of its lines'.
func (x *pageIndex) addTo(lines, operators []any) {
	for _, v := range operators {
		if o, _ := v.(*Obj); o != nil {
			o.Set("page", pageAgencySlug(jsString(o.Get("id"))))
		}
	}
	for _, v := range lines {
		o, _ := v.(*Obj)
		if o == nil {
			continue
		}
		ref := jsString(or(o.Get("lineRef"), o.Get("id")))
		if l := x.byRef[strings.ToLower(ref)]; l != nil && l.Slug != "" {
			o.Set("page", shortPage(l, jsString(o.Get("agencyId")), jsString(o.Get("code")), jsString(o.Get("name"))))
		}
	}
}

// searchTowns finds towns by the beginning of their name, or of a word of it.
func (x *pageIndex) searchTowns(q string, limit int) []any {
	out := []any{}
	want := foldStationName(q)
	if utf16Count(want) < 2 {
		return out
	}
	rank := func(t *pageTown) int {
		switch {
		case t.fold == want:
			return 0
		case strings.HasPrefix(t.fold, want):
			return 1
		case strings.Contains(t.fold, " "+want):
			return 2
		}
		return 3
	}
	for r := range 3 {
		var hits []*pageTown
		for _, t := range x.towns {
			if rank(t) == r {
				hits = append(hits, t)
			}
		}
		slices.SortStableFunc(hits, func(a, b *pageTown) int { return cmp.Compare(len(b.Lines), len(a.Lines)) })
		for _, t := range hits {
			if len(out) == limit {
				return out
			}
			out = append(out, O("name", t.Name, "comarca", t.Comarca, "lines", float64(len(t.Lines)), "stops", float64(len(t.Stops)), "page", t.Slug))
		}
	}
	return out
}

// near is the other places within m metres, nearest first.
func (x *pageIndex) near(s *pageStop, m float64, limit int) []*pageStop {
	t := x.townAt[noTown]
	if s.Town != nil {
		t = x.townAt[s.Town.Slug]
	}
	if t == nil {
		return nil
	}
	type hit struct {
		s *pageStop
		m float64
	}
	var hits []hit
	for _, o := range t.Stops {
		if o != s && math.Abs(o.Lat-s.Lat) < 0.01 {
			if d := distM(s.Lat, s.Lon, o.Lat, o.Lon); d <= m {
				hits = append(hits, hit{o, d})
			}
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return cmp.Compare(a.m, b.m) })
	out := make([]*pageStop, 0, limit)
	for _, h := range hits[:min(limit, len(hits))] {
		out = append(out, h.s)
	}
	return out
}
