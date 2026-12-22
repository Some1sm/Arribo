package main

// Train stations in the stop search. /api/search/stops only knew Mataró's
// bus stops, so a station such as Barcelona-Sants or Gràcia could not be
// found by name. This searches the stations of the train lines the line
// view can open (the line profiles in rtCatalog, built when a timetable
// opens): no database access and no World lock, like /api/lines.

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// railStationHit is one station: its name per operator, the lines that
// stop there (catalog order) and the stop id the first of them uses, which
// that line's departures and stop modal accept.
type railStationHit struct {
	agency     operatorInfo
	stopID     string
	name, fold string
	lat, lon   float64
	lines      []rtRoute
}

// searchCatalogStops returns up to limit stops across every openable operator
// in rtCatalog (Rodalies, FGC, TMB, TRAM, AMB, Moventis, Sagalés, Girona).
func searchCatalogStops(q string, limit int) []any {
	return searchOperatorStops(lineOperators(), q, limit)
}

// nearbyCatalogStops returns stops across all openable Catalonia operators in
// rtCatalog within radiusM metres of (lat, lon), nearest first.
func nearbyCatalogStops(lat, lon, radiusM float64, limit int) []*Obj {
	if math.IsNaN(lat) || math.IsNaN(lon) || radiusM <= 0 || limit <= 0 {
		return nil
	}
	snap := getCatalogSearchSnapshot()
	dLat := (radiusM / 110574.0) * 1.05
	cosLat := math.Cos(lat * math.Pi / 180)
	if cosLat < 0.1 {
		cosLat = 0.1
	}
	dLon := (radiusM / (111320.0 * cosLat)) * 1.05

	minCLat := int(math.Floor((lat - dLat) * 100))
	maxCLat := int(math.Floor((lat + dLat) * 100))
	minCLon := int(math.Floor((lon - dLon) * 100))
	maxCLon := int(math.Floor((lon + dLon) * 100))

	type nearbyHit struct {
		s    *indexedCatalogStop
		dist float64
	}
	var hits []nearbyHit
	for cLat := minCLat; cLat <= maxCLat; cLat++ {
		for cLon := minCLon; cLon <= maxCLon; cLon++ {
			for _, st := range snap.spatialMap[[2]int{cLat, cLon}] {
				if st.suppressed || math.Abs(st.lat-lat) > dLat || math.Abs(st.lon-lon) > dLon {
					continue
				}
				dist := distM(lat, lon, st.lat, st.lon)
				if dist <= radiusM {
					hits = append(hits, nearbyHit{s: st, dist: dist})
				}
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].dist != hits[j].dist {
			return hits[i].dist < hits[j].dist
		}
		return len(hits[i].s.lines) > len(hits[j].s.lines)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]*Obj, 0, len(hits))
	for _, nh := range hits {
		h := nh.s
		first := h.lines[0]
		primaryStopID := first.stopID
		if primaryStopID == "" {
			primaryStopID = h.stopID
		}
		lines := make([]any, 0, len(h.lines))
		for _, l := range h.lines {
			disp := l.displayCode()
			lines = append(lines, O(
				"id", h.agency.ID+":"+l.Code,
				"code", disp,
				"name", l.Name,
				"color", strOrNil(l.Color),
				"textColor", strOrNil(l.TextColor),
				"mode", routeModeFor(*h.agency, disp),
				"stopId", strOrNil(l.stopID),
			))
		}
		short := h.agency.ShortName
		if short == "" {
			short = h.agency.Name
		}
		short = stopCompanies(*h.agency, h.lines, short)
		out = append(out, O(
			"id", primaryStopID,
			"code", primaryStopID,
			"name", h.name,
			"lat", h.lat,
			"lon", h.lon,
			"lineId", h.agency.ID+":"+first.Code,
			"agency", short,
			"agencyId", h.agency.ID,
			"mode", h.mode,
			"lines", lines,
			"departures", []any{},
			"distanceMeters", jsRound(nh.dist),
			"walkingMinutes", math.Max(1, jsRound(nh.dist/80)),
		))
	}
	return out
}

func modeSearchRank(mode string) int {
	switch mode {
	case "rail":
		return 0
	case "metro":
		return 1
	case "tram":
		return 2
	default:
		return 3
	}
}

// searchCatalogLines returns up to limit openable lines across all non-Mataró
// operators in rtCatalog matching q by code, route name, or operator name.
func searchCatalogLines(q string, limit int) []any {
	fq := foldStationName(q)
	if fq == "" || limit <= 0 {
		return nil
	}
	fqCompact := strings.ReplaceAll(fq, " ", "")
	tokens := splitSearchTokens(fq)
	snap := getCatalogSearchSnapshot()
	type lineHit struct {
		l    *indexedCatalogLine
		rank int
	}
	var hits []lineHit
	for i := range snap.lines {
		l := &snap.lines[i]
		rank := -1
		switch {
		case l.fCode == fq || (fqCompact != "" && l.fCodeCompact == fqCompact):
			rank = 0
		case strings.HasPrefix(l.fCode, fq) || (fqCompact != "" && strings.HasPrefix(l.fCodeCompact, fqCompact)):
			rank = 1
		case strings.HasPrefix(l.fName, fq) || strings.HasPrefix(l.fAgency, fq) || (l.fShort != "" && strings.HasPrefix(l.fShort, fq)):
			rank = 2
		case strings.Contains(l.fCode, fq) || strings.Contains(l.fName, fq) || strings.Contains(l.fAgency, fq) || (l.fShort != "" && strings.Contains(l.fShort, fq)):
			rank = 3
		case len(tokens) > 1:
			allOK := true
			hasExactCode := false
			for _, tok := range tokens {
				m, ec := lineTokenMatches(tok, l.fCode, l.fCodeCompact, "", l.fName, l.fAgency, l.fShort)
				if !m {
					allOK = false
					break
				}
				if ec {
					hasExactCode = true
				}
			}
			if allOK {
				if hasExactCode {
					rank = 4
				} else {
					rank = 5
				}
			}
		}
		if rank >= 0 {
			hits = append(hits, lineHit{l: l, rank: rank})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank
		}
		mi, mj := modeSearchRank(hits[i].l.mode), modeSearchRank(hits[j].l.mode)
		if mi != mj {
			return mi < mj
		}
		if len(hits[i].l.r.displayCode()) != len(hits[j].l.r.displayCode()) {
			return len(hits[i].l.r.displayCode()) < len(hits[j].l.r.displayCode())
		}
		return hits[i].l.idx < hits[j].l.idx
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]any, 0, len(hits))
	for _, h := range hits {
		var color any
		if h.l.r.Color != "" {
			color = h.l.r.Color
		}
		short := h.l.info.ShortName
		if short == "" {
			short = h.l.info.Name
		}
		short = lineCompanyOr(*h.l.info, *h.l.r, short)
		out = append(out, O(
			"type", "line",
			"isLine", true,
			"lineId", h.l.info.ID+":"+h.l.r.Code,
			"lineCode", h.l.r.displayCode(),
			"lineName", h.l.r.Name,
			"lineColor", color,
			"agency", lineCompany(*h.l.info, *h.l.r),
			"agencyId", h.l.info.ID,
			"mode", h.l.mode,
			"isTrain", h.l.mode == "rail",
			"zone", short,
		))
	}
	return out
}

func isMajorBusHubName(fold string) bool {
	return strings.Contains(fold, "estacio d autobusos") ||
		strings.Contains(fold, "estacio autobusos") ||
		strings.Contains(fold, "estacio intermodal") ||
		strings.Contains(fold, "estacio del nord")
}

// foldStationName is a station name for matching: accents and case
// ignored, and any run of punctuation or spaces one space, so "Terrassa
// Rambla" finds FGC's "Terrassa - Rambla" and "Sants" finds "Barcelona-Sants".
func foldStationName(s string) string {
	f := foldAccents(s)
	var b strings.Builder
	space := false
	for _, r := range f {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
			continue
		}
		space = true
	}
	return b.String()
}
