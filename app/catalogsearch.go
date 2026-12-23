package main

// What the search box and the trip planner look up in the catalog of lines
// and stops of every operator: built once per catalog, and read without locks.

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

type catalogState struct {
	ops    []operatorInfo // reportOperators, and the others with a catalog
	loaded []*rtCatalogOp // one per operator of ops; nil without a catalog
	key    string

	planOps []operatorInfo // those with a timetable the planner can read
	planIDs map[string]bool

	candidates []catalogCandidate
}

type catalogCandidate struct {
	op    *rtCatalogOp
	lines int
}

var catalogNow atomic.Pointer[catalogState]

// catalogOperatorList is every operator that can have lines in the catalog,
// after reportOperators, which are always listed.
var catalogOperatorList = sync.OnceValue(func() []operatorInfo {
	extras := append([]operatorInfo{movOperator, ambOperator, tramTbxOperator, tramTbsOperator, tmbOperator, sagalesOperator, gironaOperator, emtTarragonaOperator, reusOperator, renfeLDOperator}, cataloniaUrbanOperators...)
	extras = append(extras, moventisNapOperators...)
	extras = append(extras, movVallesOperator, gencatBusOperator)
	return append(slices.Clone(reportOperators), extras...)
})

// currentCatalog is the catalog as published now. It is worked out again only
// when an operator publishes a new one.
func currentCatalog() *catalogState {
	all := catalogOperatorList()
	was := catalogNow.Load()
	same := was != nil
	var buf [64]catalogCandidate
	now := buf[:0]
	for i := range all {
		var c catalogCandidate
		if v, ok := rtCatalog.Load(all[i].ID); ok {
			c.op = v.(*rtCatalogOp)
			c.lines = len(c.op.Lines)
		}
		now = append(now, c)
		same = same && was.candidates[i] == c
	}
	if same {
		return was
	}
	st := &catalogState{candidates: slices.Clone(now), planIDs: map[string]bool{}}
	for i, c := range now {
		if c.op == nil && i >= len(reportOperators) {
			continue
		}
		st.ops = append(st.ops, all[i])
		st.loaded = append(st.loaded, c.op)
		switch all[i].ID {
		case movAgencyID, sagalesAgencyID, movVallesAgencyID:
			// No local GTFS timetable: read from the operator's web.
		default:
			st.planOps = append(st.planOps, all[i])
			st.planIDs[all[i].ID] = true
		}
	}
	st.ops, st.planOps = slices.Clip(st.ops), slices.Clip(st.planOps)
	st.key = catalogKey(st.ops, st.loaded)
	catalogNow.Store(st)
	return st
}

func catalogKey(ops []operatorInfo, loaded []*rtCatalogOp) string {
	var b strings.Builder
	for i, op := range loaded {
		if op != nil {
			fmt.Fprintf(&b, "%s:%p:%d|", ops[i].ID, op, len(op.Lines))
		}
	}
	return b.String()
}

// lineOperators is the operators whose lines the catalog lists and the
// line view opens: the train operators, and the others while their lines are
// in the catalog. The list is shared: do not change it.
func lineOperators() []operatorInfo { return currentCatalog().ops }

// railRoutesCatalogKey names the published catalogs of ops, and returns them.
func railRoutesCatalogKey(ops []operatorInfo) (string, []*rtCatalogOp) {
	if st := catalogNow.Load(); st != nil && len(ops) == len(st.ops) && len(ops) > 0 && &ops[0] == &st.ops[0] {
		return st.key, st.loaded
	}
	loaded := make([]*rtCatalogOp, len(ops))
	for i, info := range ops {
		if v, ok := rtCatalog.Load(info.ID); ok {
			loaded[i] = v.(*rtCatalogOp)
		}
	}
	return catalogKey(ops, loaded), loaded
}

type indexedCatalogLine struct {
	info         *operatorInfo
	r            *rtRoute
	mode         string
	fCode        string
	fCodeCompact string
	fName        string
	fAgency      string
	fShort       string
	idx          int
}

// catalogStopLine is a line that calls at a stop, and the line's id for it.
type catalogStopLine struct {
	*rtRoute
	stopID string
}

type indexedCatalogStop struct {
	agency     *operatorInfo
	mode       string
	stopID     string
	name       string
	fold       string // foldStationName of name
	lat        float64
	lon        float64
	lines      []catalogStopLine
	suppressed bool     // only for the planner: its lines are listed under another operator
	poles      []string // the other stops of this name here, such as the one across the street
}

func (h *indexedCatalogStop) addLine(r *rtRoute, stopID string) {
	for i := len(h.lines) - 1; i >= 0; i-- {
		if h.lines[i].Code == r.Code {
			return
		}
	}
	h.lines = append(h.lines, catalogStopLine{r, stopID})
}

// catalogStopNames is an operator's stops with their folded names, and their
// folded ids, in one text each: searching it is one pass over memory. Entries
// follow a line break, which no folded name holds.
type catalogStopNames struct {
	stops           []*indexedCatalogStop
	names, ids      string
	nameEnd, idsEnd []uint32
}

func (x *catalogStopNames) build() {
	var names, ids strings.Builder
	for _, h := range x.stops {
		names.WriteByte('\n')
		ids.WriteByte('\n')
		if h.fold != "" {
			names.WriteString(h.fold)
			ids.WriteString(foldStationName(h.stopID))
		}
		x.nameEnd = append(x.nameEnd, uint32(names.Len()))
		x.idsEnd = append(x.idsEnd, uint32(ids.Len()))
	}
	x.names, x.ids = strings.Clone(names.String()), strings.Clone(ids.String()) // without the room left for more
	x.nameEnd, x.idsEnd = slices.Clone(x.nameEnd), slices.Clone(x.idsEnd)
	start := uint32(0)
	for i, h := range x.stops {
		h.fold = x.names[start+1 : x.nameEnd[i]]
		start = x.nameEnd[i]
	}
}

// stopHit is a stop that matches a search. A lower rank is a better match.
type stopHit struct {
	*indexedCatalogStop
	rank uint64
}

// nextMatch is the first entry from i on that holds want, or len(ends).
func nextMatch(text string, ends []uint32, i int, want string) int {
	if i >= len(ends) {
		return len(ends)
	}
	from := 0
	if i > 0 {
		from = int(ends[i-1])
	}
	at := strings.Index(text[from:], want)
	if at < 0 {
		return len(ends)
	}
	k, _ := slices.BinarySearch(ends, uint32(from+at+1))
	return k
}

// search adds the stops whose name holds fq, or whose id begins with it.
func (x *catalogStopNames) search(fq string, hits []stopHit) []stopHit {
	idWant := "\n" + fq
	byName, byID := nextMatch(x.names, x.nameEnd, 0, fq), nextMatch(x.ids, x.idsEnd, 0, idWant)
	for {
		i := min(byName, byID)
		if i >= len(x.stops) {
			return hits
		}
		h := x.stops[i]
		if h.fold != "" {
			hits = append(hits, stopHit{h, stopSearchRank(h, fq)})
		}
		if byName == i {
			byName = nextMatch(x.names, x.nameEnd, i+1, fq)
		}
		if byID == i {
			byID = nextMatch(x.ids, x.idsEnd, i+1, idWant)
		}
	}
}

type catalogSearchSnapshot struct {
	key        string
	lines      []indexedCatalogLine
	stopsByOp  map[string]*catalogStopNames
	spatialMap map[[2]int][]*indexedCatalogStop // 0.01° cells (~1.1 km), suppressed stops too
}

var (
	catSearchMu    sync.Mutex // one build at a time
	catSearchCache atomic.Pointer[catalogSearchSnapshot]
)

func getCatalogSearchSnapshot() *catalogSearchSnapshot {
	st := currentCatalog()
	if snap := catSearchCache.Load(); snap != nil && snap.key == st.key {
		return snap
	}
	catSearchMu.Lock()
	defer catSearchMu.Unlock()
	if snap := catSearchCache.Load(); snap != nil && snap.key == st.key {
		return snap
	}
	snap := buildCatalogSearchSnapshot(st.key, st.ops, st.loaded)
	catSearchCache.Store(snap)
	return snap
}

func buildCatalogSearchSnapshot(key string, ops []operatorInfo, loaded []*rtCatalogOp) *catalogSearchSnapshot {
	snap := &catalogSearchSnapshot{
		key:        key,
		stopsByOp:  map[string]*catalogStopNames{},
		spatialMap: map[[2]int][]*indexedCatalogStop{},
	}
	dedup := getBusDedupSnapshotFor(ops, loaded)
	lineIdx := 0
	type stopKey struct {
		mode, name string
		located    bool
		lat, lon   int // cells of 0.004°
	}
	for i := range ops {
		info, op := &ops[i], loaded[i]
		if op == nil {
			continue
		}
		fAgency := foldStationName(info.Name)
		fShort := foldStationName(info.ShortName)
		if info.ID == gencatBusAgencyID || info.ID == atmUrbanAgencyID {
			fShort = foldStationName(info.ShortName + " " + info.Name)
		}
		byKey := map[stopKey]*indexedCatalogStop{}
		planByKey := map[stopKey]*indexedCatalogStop{}
		folds := map[string]string{}
		var listed []*indexedCatalogStop
		for li := range op.Lines {
			r := &op.Lines[li]
			lineIdx++
			prof := op.Profiles[r.Code]
			if prof == nil {
				continue
			}
			disp := r.displayCode()
			mode := routeModeFor(*info, disp)
			suppressed := mode == "bus" && dedup.isSuppressed(info.ID, r.Code)
			if !suppressed {
				fCode := foldStationName(r.searchCode())
				fCompany := fAgency
				if company := lineCompany(*info, *r); company != info.Name {
					fCompany = foldStationName(company)
				}
				snap.lines = append(snap.lines, indexedCatalogLine{
					info:         info,
					r:            r,
					mode:         mode,
					fCode:        fCode,
					fCodeCompact: strings.ReplaceAll(fCode, " ", ""),
					fName:        foldStationName(r.Name),
					fAgency:      fCompany,
					fShort:       fShort,
					idx:          lineIdx,
				})
			}
			for di := range prof.Directions {
				stops := prof.Directions[di].Stops
				for si := range stops {
					st := stops[si]
					f, ok := folds[st.Name]
					if !ok {
						f = foldStationName(st.Name)
						folds[st.Name] = f
					}
					k := stopKey{mode: mode, name: f}
					if f == "" {
						k.name = st.ID
					}
					if st.Lat != 0 || st.Lon != 0 {
						k.located, k.lat, k.lon = true, int(math.Round(st.Lat*250)), int(math.Round(st.Lon*250))
					}
					known := byKey
					if suppressed {
						// Bus routes listed under another operator (e.g. gencat_bus
						// C10/e11/557) stay out of the lists, but the planner can
						// still route from their stops.
						if info.ID == movAgencyID || info.ID == sagalesAgencyID || info.ID == movVallesAgencyID {
							continue
						}
						if _, exists := byKey[k]; exists {
							continue
						}
						known = planByKey
					}
					h := known[k]
					if h == nil {
						h = &indexedCatalogStop{agency: info, mode: mode, stopID: st.ID, name: st.Name, fold: f,
							lat: st.Lat, lon: st.Lon, suppressed: suppressed}
						known[k] = h
						if !suppressed {
							listed = append(listed, h)
						}
						if k.located {
							cell := [2]int{int(math.Floor(st.Lat * 100)), int(math.Floor(st.Lon * 100))}
							snap.spatialMap[cell] = append(snap.spatialMap[cell], h)
						}
					}
					h.addLine(r, st.ID)
					if st.ID != h.stopID && !slices.Contains(h.poles, st.ID) {
						h.poles = append(h.poles, st.ID)
					}
				}
			}
		}
		if len(listed) > 0 {
			x := &catalogStopNames{stops: listed}
			x.build()
			snap.stopsByOp[info.ID] = x
		}
	}
	return snap
}

// stopSearchTier orders stop matches so major city/rail stations (e.g.
// Barcelona-Sants, Barcelona - Plaça Catalunya) and bus stations rank ahead of
// small local bus stops in other towns that share the city's name.
func stopSearchTier(h *indexedCatalogStop, fq string) int {
	exact := h.fold == fq
	prefix := strings.HasPrefix(h.fold, fq)
	isHub := h.mode == "bus" && isMajorBusHubName(h.fold)
	switch {
	case exact && h.mode != "bus":
		return 0
	case prefix && h.mode == "rail":
		return 1
	case exact && isHub:
		return 2
	case prefix && (h.mode == "metro" || h.mode == "tram"):
		return 2
	case prefix && isHub:
		return 3
	case exact && h.mode == "bus":
		return 4
	case prefix && h.mode == "bus":
		return 5
	case h.mode == "rail":
		return 6
	default:
		return 7
	}
}

// stopSearchRank orders matches: tier, exact names, names that begin with fq,
// trains first, and then stops with more lines.
func stopSearchRank(h *indexedCatalogStop, fq string) uint64 {
	rank := uint64(stopSearchTier(h, fq)) << 2
	if h.fold != fq {
		rank |= 2
	}
	if !strings.HasPrefix(h.fold, fq) {
		rank |= 1
	}
	rank = rank<<2 | uint64(modeSearchRank(h.mode))
	return rank<<32 | uint64(math.MaxUint32-uint32(len(h.lines)))
}

func searchOperatorStops(ops []operatorInfo, q string, limit int) []any {
	fq := foldQuery(q)
	if utf16Count(fq) < 2 || limit <= 0 {
		return nil
	}
	snap := getCatalogSearchSnapshot()
	var hits []stopHit
	for _, info := range ops {
		if x := snap.stopsByOp[info.ID]; x != nil {
			hits = x.search(fq, hits)
		}
	}
	slices.SortStableFunc(hits, func(a, b stopHit) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		return strings.Compare(a.fold, b.fold)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]any, 0, len(hits))
	for _, h := range hits {
		first := h.lines[0]
		codes := make([]any, 0, len(h.lines))
		names := make([]string, 0, len(h.lines))
		for _, l := range h.lines {
			disp := l.displayCode()
			if !slices.Contains(codes, any(disp)) {
				codes = append(codes, disp)
				if disp != noPublicCode {
					names = append(names, disp)
				}
			}
		}
		var color any
		if first.Color != "" {
			color = first.Color
		}
		short := h.agency.ShortName
		if short == "" {
			short = h.agency.Name
		}
		zone := stopCompanies(*h.agency, h.lines, short)
		if len(names) > 0 {
			zone += " · " + strings.Join(names, ", ")
		}
		out = append(out, O(
			"type", "stop",
			"lineId", h.agency.ID+":"+first.Code,
			"lineCode", first.displayCode(),
			"lineName", first.Name,
			"lineColor", color,
			"stopId", h.stopID,
			"stopName", h.name,
			"code", h.stopID,
			"zone", zone,
			"directionText", "",
			"destinations", []any{},
			"isTrain", h.mode == "rail",
			"agency", stopCompanies(*h.agency, h.lines, h.agency.Name),
			"agencyId", h.agency.ID,
			"mode", h.mode,
			"lines", codes,
			"lat", h.lat,
			"lon", h.lon,
		))
	}
	return out
}

// orderSearchResults puts the lines before the stops for somebody who typed a
// line's code, and the stops first for anything else: a town or a stop name
// can match dozens of lines.
func orderSearchResults(q string, townLines, lines, townStops, stops []any) []any {
	out := make([]any, 0, len(townLines)+len(lines)+len(townStops)+len(stops))
	first, second := [][]any{townStops, stops}, [][]any{townLines, lines}
	if isLineCodeQuery(q, townLines, lines) {
		first, second = second, first
	}
	for _, part := range append(first, second...) {
		out = append(out, part...)
	}
	return out
}

// isLineCodeQuery reports whether q is shaped like a line code (a few
// characters with a number), or is the code of one of the lines found.
func isLineCodeQuery(q string, found ...[]any) bool {
	compact := func(s string) string { return strings.ReplaceAll(foldStationName(s), " ", "") }
	want := compact(q)
	if len(want) <= 5 && strings.ContainsAny(want, "0123456789") {
		return true
	}
	for _, lines := range found {
		for _, x := range lines {
			if line, ok := x.(*Obj); ok && line.Str("lineCode") != noPublicCode && compact(line.Str("lineCode")) == want {
				return true
			}
		}
	}
	return false
}
