package main

// The lines, routes and stops of Moventis: fetched, kept on disk and put
// in the catalog.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --------------------------------------------------------------- static

func (p *movPoller) cachePath() string { return filepath.Join(p.dir, "static.json") }

func (p *movPoller) loadCache() *movStatic {
	b, err := os.ReadFile(p.cachePath())
	if err != nil {
		return nil
	}
	var s movStatic
	if json.Unmarshal(b, &s) != nil || len(s.Routes) == 0 {
		return nil
	}
	// Destinations follow the current rule, not the one the cache was written with.
	hasAnyPath := false
	for id, rs := range s.Routes {
		for i := range rs {
			for j := range rs[i].Stops {
				rs[i].Stops[j].Name = cleanMovStopName(rs[i].Stops[j].Name)
			}
			rs[i].Dest = movRouteDest(rs[i])
			if len(rs[i].Geometry) >= 2 {
				hasAnyPath = true
			}
		}
		s.Routes[id] = rs
	}
	if !hasAnyPath {
		// A cache written before route paths were fetched: refresh it now
		// (it is still used until the refresh succeeds).
		s.FetchedAt = time.Time{}
	}
	return &s
}

func (p *movPoller) saveCache(s *movStatic) {
	if p.dir == "" {
		return
	}
	_, _ = writeJSONAtomic(p.cachePath(), s)
}

// refreshStatic fetches the lines list and the followed lines' routes. A
// line whose routes cannot be fetched keeps the cached ones.
func (p *movPoller) refreshStatic(ctx context.Context, prev *movStatic) (*movStatic, error) {
	body, err := p.get(ctx, "/es/moventis/ca/lines")
	if err != nil {
		return nil, err
	}
	lines, err := parseMovLines(body)
	if err != nil {
		return nil, err
	}
	s := &movStatic{FetchedAt: time.Now(), Lines: map[int]movLine{}, Routes: map[int][]movRoute{}}
	reusePrev := prev != nil && time.Since(prev.FetchedAt) <= movStaticMaxAge
	if reusePrev {
		// Copied routes keep their date, or they would never be read again.
		s.FetchedAt = prev.FetchedAt
	}
	for _, id := range p.lineIDs {
		if l, ok := lines[id]; ok {
			s.Lines[id] = l
		}
		if reusePrev && len(prev.Routes[id]) > 0 {
			s.Routes[id] = prev.Routes[id]
			continue
		}
		if routes, err := p.fetchRoutes(ctx, id); err == nil {
			s.Routes[id] = routes
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, ok := s.Routes[id]; !ok && prev != nil && len(prev.Routes[id]) > 0 {
			s.Routes[id] = prev.Routes[id]
		}
	}
	if len(s.Routes) == 0 {
		return nil, errMovNoRoutes
	}
	n := 0
	for _, rs := range s.Routes {
		n += len(rs)
	}
	log.Printf("[Moventis] routes loaded: %d lines, %d routes", len(s.Routes), n)
	return s, nil
}

// fetchRoutes is a line's routes (the same every day) from today's answer,
// else the next days' (a line may have no service left today).
func (p *movPoller) fetchRoutes(ctx context.Context, id int) ([]movRoute, error) {
	today := time.Now().In(madrid)
	for d := 0; d < 3; d++ {
		date := today.AddDate(0, 0, d).Format("20060102")
		body, err := p.get(ctx, fmt.Sprintf("/api/json/GetTrayectos/%d/%s", id, date))
		if err != nil {
			return nil, err
		}
		if routes, err := parseMovRoutes(id, body); err == nil {
			p.ok()
			for i := range routes {
				if b, err := p.get(ctx, fmt.Sprintf("/api/json/GetKMLs/%d/%d", id, routes[i].Trayecto)); err == nil {
					routes[i].Geometry = parseMovKML(b)
				} else if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			return routes, nil
		}
	}
	return nil, errMovNoRoutes
}

var reMovKMLCoords = regexp.MustCompile(`(?s)<coordinates>(.*?)</coordinates>`)

// parseMovKML is the path of a route's KML (lon,lat[,alt] tuples), as
// [lat, lon], at most rtMaxShapePoints points; nil when there is none.
func parseMovKML(b []byte) [][2]float64 {
	var pts [][2]float64
	for _, m := range reMovKMLCoords.FindAllSubmatch(b, -1) {
		for _, tuple := range strings.Fields(string(m[1])) {
			parts := strings.Split(tuple, ",")
			if len(parts) < 2 {
				continue
			}
			lon, err1 := strconv.ParseFloat(parts[0], 64)
			lat, err2 := strconv.ParseFloat(parts[1], 64)
			if err1 != nil || err2 != nil || lat < 35 || lat > 45 || lon < -5 || lon > 5 {
				continue
			}
			pts = append(pts, [2]float64{lat, lon})
		}
	}
	if len(pts) < 2 {
		return nil
	}
	if len(pts) > rtMaxShapePoints {
		step := float64(len(pts)-1) / float64(rtMaxShapePoints-1)
		thin := make([][2]float64, 0, rtMaxShapePoints)
		for i := 0; i < rtMaxShapePoints-1; i++ {
			thin = append(thin, pts[int(float64(i)*step)])
		}
		pts = append(thin, pts[len(pts)-1])
	}
	return pts
}

// movOperator is Moventis in the line catalog (catalogOperators). It is
// not in reportOperators: Dades has no delays for it (its predictions come
// without the scheduled time).
var movOperator = operatorInfo{ID: movAgencyID, Name: "Moventis", ShortName: "Moventis", Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions de pas del web de Moventis (font no oficial), comparades amb l'horari. La posició és el GPS de l'app de l'AMB (font no oficial) a les línies que hi surten; a la resta s'estima amb les previsions."}

// publishCatalog puts the followed lines in the line catalog (rtCatalog):
// code, name, colours, and per route its stops and path, as the train
// lines' profiles. Directions are the routes in trayecto order (0, 1...).
func (s *movStatic) publishCatalog(lineIDs []int) {
	op := &rtCatalogOp{AgencyID: movAgencyID, Mode: "bus", Profiles: map[string]*rtLineProfile{}}
	for _, id := range lineIDs {
		l, ok := s.Lines[id]
		routes := s.Routes[id]
		if !ok || l.Code == "" || len(routes) == 0 {
			continue
		}
		op.Lines = append(op.Lines, rtRoute{Code: l.Code, Name: l.Name, Color: strings.ToUpper(l.Color), TextColor: strings.ToUpper(l.TextColor), RouteType: 3})
		prof := &rtLineProfile{Code: l.Code}
		for i, rt := range movOrderedRoutes(routes) {
			d := rtLineDirection{
				DirectionID:  i,
				Headsign:     movTitle(rt.Dest),
				FirstService: movMinToHHMM(rt.FirstMin),
				LastService:  movMinToHHMM(rt.LastMin),
				Principal:    rt.Principal,
				Sentido:      rt.Sentido,
			}
			for _, st := range rt.Stops {
				d.Stops = append(d.Stops, &rtLineStop{
					ID:       numToString(float64(st.ID)),
					Name:     cleanMovStopName(st.Name),
					Lat:      st.Lat,
					Lon:      st.Lon,
					SubeBaja: st.SubeBaja,
					Zone:     st.Zone,
					StopCode: st.StopCode,
				})
				if len(rt.Geometry) < 2 && len(rt.Shape) < 2 {
					d.Geometry = append(d.Geometry, [2]float64{st.Lat, st.Lon})
				}
			}
			if len(rt.Shape) >= 2 {
				d.Geometry = movShapeTrim(rt) // the Generalitat road shape, first to last stop
			} else if len(rt.Geometry) >= 2 {
				d.Geometry = rt.Geometry
			} else {
				d.GeometryFromStops = true
			}
			prof.Directions = append(prof.Directions, d)
		}
		op.Profiles[l.Code] = followRoads(prof)
	}
	if len(op.Lines) > 0 {
		storeRTCatalog(movAgencyID, completeOperator(op))
	}
}

// movOrderedRoutes is a line's routes in trayecto order: their index is
// the line view's direction id.
func movOrderedRoutes(routes []movRoute) []movRoute {
	out := append([]movRoute(nil), routes...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Trayecto < out[j].Trayecto })
	return out
}

// movDirectionOf is the direction id (movOrderedRoutes index) of a route.
func movDirectionOf(routes []movRoute, trayecto int) int {
	for i, rt := range movOrderedRoutes(routes) {
		if rt.Trayecto == trayecto {
			return i
		}
	}
	return -1
}

var (
	reMovBrokenQMark = regexp.MustCompile(`(\p{L})¿(\p{L})`)
	reMovElidedD     = regexp.MustCompile(`(^|[\s/(.])D'(\p{L})`)
	reMovElidedL     = regexp.MustCompile(`([\s/.])L'(\p{L})`)
	reMovElidedDEn   = regexp.MustCompile(`(?i)(^|[\s/(.])d'en(\s)`)
	reMovJoinedPrep  = regexp.MustCompile(`(?i)\b(Pl|C|Av|Pg|Rda|Ctra)\.(De|Del|La|El)\b`)
	reMovBruselLes   = regexp.MustCompile(`(?i)\bBrusel\.Les\b`)
	reMovComCarref   = regexp.MustCompile(`(?i)Comercialcarrefour`)
)

// cleanMovStopName repairs legacy Moventis encoding artifacts in stop names:
// broken apostrophes ("D¿Ocata", "L´Ajuntament", "O`Donnell"), title-cased
// Catalan elisions ("D'Ocata" -> "d'Ocata", "de L'Ajuntament" -> "de l'Ajuntament",
// "d'En Valls" -> "d'en Valls"), joined abbreviations ("Pl.De" -> "Pl. de",
// "Comercialcarrefour" -> "Comercial Carrefour"), truncated trailing "(",
// and runs of multiple spaces.
func cleanMovStopName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = reMovBrokenQMark.ReplaceAllString(s, "$1'$2")
	s = strings.ReplaceAll(s, "´", "'")
	s = strings.ReplaceAll(s, "`", "'")
	s = reMovElidedD.ReplaceAllString(s, "${1}d'${2}")
	s = reMovElidedL.ReplaceAllString(s, "${1}l'${2}")
	s = reMovElidedDEn.ReplaceAllString(s, "${1}d'en${2}")
	s = reMovJoinedPrep.ReplaceAllStringFunc(s, func(m string) string {
		dot := strings.IndexByte(m, '.')
		if dot < 0 {
			return m
		}
		return m[:dot+1] + " " + strings.ToLower(m[dot+1:])
	})
	s = reMovBruselLes.ReplaceAllString(s, "Brussel·les")
	s = reMovComCarref.ReplaceAllString(s, "Comercial Carrefour")
	s = strings.Join(strings.Fields(s), " ")
	if strings.HasSuffix(s, "(") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "("))
	}
	return tidyName(s)
}

// movTitle writes a headsign ("VILASSAR DE DALT") as names are shown,
// whatever case the source used.
func movTitle(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "BCN") {
		return "Barcelona"
	}
	return tidyName(strings.ToUpper(s))
}

// retryMissing asks again for the followed lines that have no routes
// (the site may have held them back), at most every movRetryMissing. The
// published static data is never changed in place (the server reads it):
// a new copy is returned when something was added.
func (p *movPoller) retryMissing(ctx context.Context, s *movStatic) *movStatic {
	if time.Since(p.lastRetry) < movRetryMissing {
		return s
	}
	p.lastRetry = time.Now()
	var next *movStatic
	for _, id := range p.lineIDs {
		if len(s.Routes[id]) > 0 {
			continue
		}
		routes, err := p.fetchRoutes(ctx, id)
		if err != nil {
			continue
		}
		if next == nil {
			next = &movStatic{FetchedAt: s.FetchedAt, Lines: s.Lines, Routes: map[int][]movRoute{}}
			for k, v := range s.Routes {
				next.Routes[k] = v
			}
		}
		next.Routes[id] = routes
	}
	if next == nil {
		return s
	}
	p.saveCache(next)
	log.Printf("[Moventis] routes added for lines that had none: now %d lines", len(next.Routes))
	return next
}
