package main

// Vallès Occidental Sarbus (moventis_valles) and Lleida interurban (120, 121,
// 122, 401 merged into moventis_lleida) via moventis.es GetTrayectos (20-hour
// disk cache) + GetTiemposParada on-demand stop boards (60 s cache) + bounded
// greedy set-cover hub polling (<= 12 interchange hubs combined, interleaved
// into startMovNapLivePoller).
//
// Opt-in with ARRIBO_MOVENTIS_VALLES=1. All moventis.es requests go through
// the shared serialized movLive limiter (Crawl-delay: 10, movMinGap = 11 s +
// 0-2 s jitter, adaptive 1-10 min backoff on "A" placeholders or HTTP 429).
// Every live ETA and estimated vehicle is classified as predicted
// (isEstimated: true, isRealTime: false on vehicles), tagged unofficial: true
// with "font no oficial", and never written to SQLite history (noHistory).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	movVallesAgencyID         = "moventis_valles"
	movVallesAttribution      = "Moventis Sarbus (Vallès Occidental, Sant Cugat i Cerdanyola) · Previsions en temps real (font no oficial)"
	movVallesMaxHubs          = 12
	movLleidaInterurbanMaxHub = 2
)

var movVallesOperator = operatorInfo{
	ID: movVallesAgencyID, Name: "Moventis Sarbus Vallès", ShortName: "Sarbus Vallès",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real de Moventis Sarbus (Vallès Occidental, moventis.es, font no oficial) i recorreguts via GetTrayectos. Posició: GPS de l'app de l'AMB (font no oficial) quan n'hi ha; si no, estimada.",
}

// movVallesSeedLines lists the Vallès Occidental Sarbus interurban routes
// (Moventis Zones 7/8 and 8/5 plus Barberà LB1 and Polígon Sant Joan SJ),
// the 15 regular Sant Cugat del Vallès urban bus lines (Zone 8/3, verified
// live real:"S" predictions via GetTiemposParada), and the 5 Cerdanyola del
// Vallès urban bus lines (Zone 8/1, CV1-CV5, IDs 718-722, verified live
// real:"S" predictions via GetTiemposParada). Valldoreix (Zone 8/8,
// verified idLinea:"N" / no live SAE) and Sant Cugat TAD demand-responsive
// services are excluded.
var movVallesSeedLines = []movLine{
	// Sant Cugat del Vallès urban bus (Zone 8/3, live real:"S" via GetTiemposParada).
	// First, because lines are read in this order, minutes apart, and no other file has these.
	{ID: 24, Code: "L1", Name: "SANT CUGAT: MIRA-SOL - NUCLI - TORRENT DE FERRUSSONS", Color: "#F70023", TextColor: "#FFFFFF"},
	{ID: 388, Code: "L2A", Name: "SANT CUGAT: NUCLI - COLOMER", Color: "#6735A1", TextColor: "#FFFFFF"},
	{ID: 389, Code: "L2B", Name: "SANT CUGAT: NUCLI - TURÓ DE CAN MATES", Color: "#6735A1", TextColor: "#FFFFFF"},
	{ID: 26, Code: "L3", Name: "SANT CUGAT: LES PLANES - LA FLORESTA - FGC SANT CUGAT", Color: "#17CF00", TextColor: "#000000"},
	{ID: 28, Code: "L4", Name: "SANT CUGAT: LA FLORESTA", Color: "#FFFF40", TextColor: "#000000"},
	{ID: 29, Code: "L5", Name: "SANT CUGAT: LES PLANES", Color: "#6C4836", TextColor: "#FFFFFF"},
	{ID: 343, Code: "L7A", Name: "SANT CUGAT: RBLA. CELLER - COLL FAVÀ - VOLPELLERES - SANT JOAN", Color: "#5700D6", TextColor: "#FFFFFF"},
	{ID: 175, Code: "L7B", Name: "SANT CUGAT: RBLA. CELLER - COLL FAVÀ - VOLPELLERES C.C.", Color: "#5700D6", TextColor: "#FFFFFF"},
	{ID: 344, Code: "L7C", Name: "SANT CUGAT: RBLA. CELLER - COLL FAVÀ - VOLPELLERES - H. GENERAL", Color: "#5700D6", TextColor: "#FFFFFF"},
	{ID: 183, Code: "L8", Name: "SANT CUGAT: NUCLI - ESADE - TORRENT DE FERRUSSONS", Color: "#0B3EBA", TextColor: "#FFFFFF"},
	{ID: 259, Code: "L9", Name: "SANT CUGAT: RBLA. CELLER - VOLPELLERES CENTRE COMERCIAL", Color: "#0BA5BA", TextColor: "#FFFFFF"},
	{ID: 334, Code: "L10", Name: "SANT CUGAT: CAN TRABAL", Color: "#FF69FF", TextColor: "#000000"},
	{ID: 296, Code: "L11", Name: "SANT CUGAT: MIRA-SOL - TURÓ DE CAN MATES", Color: "#088C00", TextColor: "#FFFFFF"},
	{ID: 362, Code: "R9", Name: "SANT CUGAT: RBLA. CELLER - LA GUINARDERA", Color: "#0BA5BA", TextColor: "#FFFFFF"},
	{ID: 375, Code: "PR", Name: "SANT CUGAT: LLANÇADORA ROQUETES CENTRE", Color: "#FF0E23", TextColor: "#FFFFFF"},
	// Exprés.cat Vallès
	{ID: 297, Code: "e1", Name: "BARCELONA - SABADELL - CASTELLAR DEL VALLÈS", Color: "#0A8BA0", TextColor: "#FFFFFF"},
	{ID: 298, Code: "e2.1", Name: "BARCELONA - TERRASSA", Color: "#0A8AB0", TextColor: "#FFFFFF"},
	{ID: 360, Code: "e2.2", Name: "TERRASSA - ZONA UNIVERSITÀRIA", Color: "#0A8AB0", TextColor: "#FFFFFF"},
	{ID: 299, Code: "e3", Name: "BARCELONA - CERDANYOLA - UAB", Color: "#0A8BAA", TextColor: "#FFFFFF"},
	// Barcelona - Vallès A-series
	{ID: 19, Code: "A1", Name: "SABADELL - BARCELONA", Color: "#F70010", TextColor: "#FFFFFF"},
	{ID: 16, Code: "A2", Name: "BADIA - BARCELONA", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 12, Code: "A4", Name: "SANT CUGAT DEL VALLÈS - BARCELONA", Color: "#F70008", TextColor: "#FFFFFF"},
	{ID: 20, Code: "A6", Name: "BARCELONA (LESSEPS) - SANT CUGAT", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 21, Code: "A7", Name: "CERDANYOLA - BARCELONA PER HORTA", Color: "#F70010", TextColor: "#FFFFFF"},
	// Vallès interurban B-series
	{ID: 14, Code: "B1", Name: "BADIA - SABADELL", Color: "#F70004", TextColor: "#FFFFFF"},
	{ID: 15, Code: "B2", Name: "SABADELL - RIPOLLET", Color: "#F70023", TextColor: "#FFFFFF"},
	{ID: 18, Code: "B3", Name: "SABADELL - MATADEPERA", Color: "#F70000", TextColor: "#FFFFFF"},
	{ID: 22, Code: "B4", Name: "BADIA - CERDANYOLA", Color: "#F70010", TextColor: "#FFFFFF"},
	{ID: 339, Code: "B5", Name: "RIPOLLET A SABADELL (DIRECTE)", Color: "#FF050D", TextColor: "#FFFFFF"},
	{ID: 4, Code: "B6", Name: "UAB - BADIA - SABADELL", Color: "#F7004E", TextColor: "#FFFFFF"},
	{ID: 184, Code: "B7", Name: "CERDANYOLA - S. CUGAT - RUBÍ", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 32, Code: "B8", Name: "TERRASSA - RUBÍ - SANT CUGAT DEL VALLÈS", Color: "#F70000", TextColor: "#FFFFFF"},
	{ID: 361, Code: "B9", Name: "CAN BARATA - SANT QUIRZE - TERRASSA", Color: "#F70004", TextColor: "#FFFFFF"},
	// Vallès interurban C-series & UAB 648
	{ID: 1, Code: "C1", Name: "SABADELL - CASTELLAR", Color: "#F70046", TextColor: "#FFFFFF"},
	{ID: 2, Code: "C2", Name: "SABADELL - TERRASSA - MARTORELL", Color: "#F70000", TextColor: "#FFFFFF"},
	{ID: 3, Code: "C3", Name: "SABADELL - CASTELLAR - SANT LLORENÇ", Color: "#F70000", TextColor: "#FFFFFF"},
	{ID: 5, Code: "C4", Name: "CASTELLAR - EL BALCÓ - ST. FELIU DEL RACÓ", Color: "#F70023", TextColor: "#FFFFFF"},
	{ID: 44, Code: "C5", Name: "SABADELL - TERRASSA", Color: "#F7002F", TextColor: "#FFFFFF"},
	{ID: 249, Code: "C7", Name: "CAN RULL - HOSP. TERRASSA - CASTELLBISBAL", Color: "#F70010", TextColor: "#FFFFFF"},
	{ID: 103, Code: "648", Name: "MONTCADA - UAB - BELLATERRA", Color: "#F70000", TextColor: "#FFFFFF"},
	// Night Vallès N6x
	{ID: 36, Code: "N61", Name: "BARCELONA - RUBÍ - TERRASSA - SABADELL - BARCELONA", Color: "#6DD700", TextColor: "#FFFFFF"},
	{ID: 37, Code: "N62", Name: "BARCELONA - UAB - SANT CUGAT (NOC.)", Color: "#8C6A00", TextColor: "#FFFFFF"},
	{ID: 39, Code: "N64", Name: "BARCELONA - SABADELL - TERRASSA - RUBÍ - BARCELONA", Color: "#28A300", TextColor: "#FFFFFF"},
	{ID: 8, Code: "N65", Name: "BARCELONA - SABADELL - CASTELLAR (NOC.)", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 38, Code: "N66", Name: "TERRASSA - MATADEPERA (NOC.)", Color: "#56009A", TextColor: "#FFFFFF"},
	{ID: 10, Code: "N67", Name: "TERRASSA - VACARISSES (NOC.)", Color: "#7B5700", TextColor: "#FFFFFF"},
	// Barberà & Polígon Sant Joan (present in gencat_bus)
	{ID: 30, Code: "LB1", Name: "PL. ESPANYA - BARICENTRO", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 45, Code: "SJ", Name: "POLÍGON SANT JOAN", Color: "#F7000C", TextColor: "#FFFFFF"},
	// Cerdanyola del Vallès urban bus (Zone 8/1, live real:"S" via GetTiemposParada)
	{ID: 719, Code: "CV1", Name: "CERDANYOLA: CAP CANALETES - CAN COLL", Color: "#107E00", TextColor: "#FFFFFF"},
	{ID: 720, Code: "CV2", Name: "CERDANYOLA: FARIGOLA - BELLATERRA (PL. GRECO)", Color: "#F7000C", TextColor: "#FFFFFF"},
	{ID: 722, Code: "CV3", Name: "CERDANYOLA: CAP CANALETES - RENFE CERDANYOLA UNIVERSITAT", Color: "#9A008D", TextColor: "#FFFFFF"},
	{ID: 721, Code: "CV4", Name: "CERDANYOLA: FARIGOLA - CAN CERDÀ", Color: "#FF8D0C", TextColor: "#000000"},
	{ID: 718, Code: "CV5", Name: "CERDANYOLA: FGC BELLATERRA - PARC DE L'ALBA - PARC TECNOLÒGIC", Color: "#FF5EFF", TextColor: "#000000"},
}

// movLleidaInterurbanSeedLines lists the 4 Lleida interurban lines served by
// Moventis (Zone 2/1) that are not in NAP 1579 and are merged into moventis_lleida.
var movLleidaInterurbanSeedLines = []movLine{
	{ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS", Color: "#EF0C00", TextColor: "#FFFFFF"},
	{ID: 177, Code: "121", Name: "LLEIDA - EL COGUL", Color: "#FC8B00", TextColor: "#FFFFFF"},
	{ID: 180, Code: "122", Name: "LLEIDA - TORRES DE SEGRE", Color: "#1844FF", TextColor: "#FFFFFF"},
	{ID: 181, Code: "401", Name: "ALCARRÀS - TORRES DE SEGRE", Color: "#4AD800", TextColor: "#FFFFFF"},
}

var movLleidaInterurbanStatic atomic.Pointer[movStatic]

type movEnrichedLineEntry struct {
	agencyID  string
	gencatOp  *rtCatalogOp
	routesPtr *movRoute
	routesLen int
	line      movLine
	route     rtRoute
	profile   *rtLineProfile
}

type movEnrichedProfileCache struct {
	mu      sync.Mutex
	entries map[int]movEnrichedLineEntry
}

var movVallesProfileCache = &movEnrichedProfileCache{
	entries: map[int]movEnrichedLineEntry{},
}

var (
	movVallesEnrichCalls  atomic.Int64
	movVallesPublishCalls atomic.Int64
	movVallesSaveCalls    atomic.Int64
)

func currentGencatBusCatalog() *rtCatalogOp {
	if v, ok := rtCatalog.Load(gencatBusAgencyID); ok {
		if op, ok := v.(*rtCatalogOp); ok {
			return op
		}
	}
	return nil
}

func (c *movEnrichedProfileCache) reset() {
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}

func (c *movEnrichedProfileCache) prune(agencyID string, activeSeeds map[int]struct{}, liveGencatOp *rtCatalogOp) {
	c.mu.Lock()
	for seedID, e := range c.entries {
		if e.gencatOp != nil && e.gencatOp != liveGencatOp {
			delete(c.entries, seedID)
			continue
		}
		if agencyID != "" && e.agencyID == agencyID {
			if _, ok := activeSeeds[seedID]; !ok {
				delete(c.entries, seedID)
			}
		}
	}
	c.mu.Unlock()
}

func buildMovLineRouteAndProfile(agencyID string, seedID int, l movLine, routes []movRoute) (rtRoute, *rtLineProfile) {
	route := rtRoute{
		RouteIDs:  []string{strconv.Itoa(seedID)},
		Code:      l.Code,
		Name:      tidyName(l.Name),
		Color:     strings.ToUpper(l.Color),
		TextColor: strings.ToUpper(l.TextColor),
		RouteType: 3,
	}
	prof := &rtLineProfile{Code: l.Code}
	for i, rt := range movOrderedRoutes(routes) {
		d := rtLineDirection{
			DirectionID:       i,
			Headsign:          movTitle(rt.Dest),
			FirstService:      movMinToHHMM(rt.FirstMin),
			LastService:       movMinToHHMM(rt.LastMin),
			Principal:         rt.Principal,
			Sentido:           rt.Sentido,
			GeometryFromStops: true,
		}
		for _, st := range rt.Stops {
			d.Stops = append(d.Stops, &rtLineStop{
				ID:       strconv.Itoa(st.ID),
				Name:     cleanMovStopName(st.Name),
				Lat:      st.Lat,
				Lon:      st.Lon,
				SubeBaja: st.SubeBaja,
				Zone:     st.Zone,
				StopCode: st.StopCode,
			})
			d.Geometry = append(d.Geometry, [2]float64{st.Lat, st.Lon})
		}
		prof.Directions = append(prof.Directions, d)
	}
	enrichMovProfileWithGencatGeometryForAgency(agencyID, l.Code, prof)
	completeLines(followRoads(prof))
	return route, prof
}

func (c *movEnrichedProfileCache) getOrBuild(agencyID string, seedID int, l movLine, routes []movRoute, gencatOp *rtCatalogOp) (rtRoute, *rtLineProfile) {
	routesPtr := &routes[0]
	routesLen := len(routes)
	c.mu.Lock()
	if e, ok := c.entries[seedID]; ok &&
		e.agencyID == agencyID &&
		e.gencatOp == gencatOp &&
		e.routesPtr == routesPtr &&
		e.routesLen == routesLen &&
		e.line == l {
		c.mu.Unlock()
		return e.route, e.profile
	}
	c.mu.Unlock()

	route, prof := buildMovLineRouteAndProfile(agencyID, seedID, l, routes)
	c.mu.Lock()
	if currentGencatBusCatalog() == gencatOp {
		c.entries[seedID] = movEnrichedLineEntry{
			agencyID:  agencyID,
			gencatOp:  gencatOp,
			routesPtr: routesPtr,
			routesLen: routesLen,
			line:      l,
			route:     route,
			profile:   prof,
		}
	}
	c.mu.Unlock()
	return route, prof
}

func cloneMovStaticShallow(s *movStatic) *movStatic {
	if s == nil {
		return nil
	}
	cp := &movStatic{
		FetchedAt: s.FetchedAt,
		Lines:     make(map[int]movLine, len(s.Lines)),
		Routes:    make(map[int][]movRoute, len(s.Routes)),
	}
	for k, v := range s.Lines {
		cp.Lines[k] = v
	}
	for k, v := range s.Routes {
		cp.Routes[k] = v
	}
	return cp
}

func movVallesCachePath() string {
	return filepath.Join(movCacheDir(), "valles_static.json")
}

// movVallesOutsideNap holds the Moventis ID_LINEA of the Vallès seed lines that
// have never been in the Sarbus timetable (moventis_sarbus): the Cerdanyola del
// Vallès urban lines CV1-CV5.
var movVallesOutsideNap = map[int]bool{718: true, 719: true, 720: true, 721: true, 722: true}

// movSarbusLineIDs returns the Moventis line ids of the Sarbus timetable, none
// while it has not been read.
func movSarbusLineIDs() map[int]string {
	v, ok := rtCatalog.Load(movSarbusAgencyID)
	if !ok {
		return nil
	}
	ids, _ := movNapLineMaps(v.(*rtCatalogOp))
	return ids
}

// movVallesOwns reports whether a Vallès seed line is moventis_valles' own right
// now, on the GetTrayectos path: every line the Sarbus timetable does not have.
// Until that timetable has been read, only CV1-CV5 are sure.
func movVallesOwns(id int, sarbus map[int]string) bool {
	if movVallesOutsideNap[id] {
		return true
	}
	_, has := sarbus[id]
	return len(sarbus) > 0 && !has
}

// movVallesRouteActive reports whether a moventis_valles catalog route is owned
// by moventis_valles right now. While the Sarbus timetable (moventis_sarbus) is
// active, its lines are not active here, so they cannot be polled or listed twice.
func movVallesRouteActive(r rtRoute) bool {
	if !movSarbusNapActive() {
		return true
	}
	sarbus := movSarbusLineIDs()
	for _, raw := range r.RouteIDs {
		if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && movVallesOwns(id, sarbus) {
			return true
		}
	}
	switch strings.ToUpper(strings.TrimSpace(r.Code)) {
	case "CV1", "CV2", "CV3", "CV4", "CV5":
		return true
	}
	return false
}

// filterMovVallesOpForNap returns vallesOp unchanged when the Sarbus timetable
// is inactive, or a shallow copy without its routes (nil if none is left).
func filterMovVallesOpForNap(vallesOp *rtCatalogOp) *rtCatalogOp {
	if vallesOp == nil || !movSarbusNapActive() {
		return vallesOp
	}
	filtered := &rtCatalogOp{
		AgencyID: vallesOp.AgencyID,
		Mode:     vallesOp.Mode,
		Profiles: map[string]*rtLineProfile{},
	}
	for _, r := range vallesOp.Lines {
		if !movVallesRouteActive(r) {
			continue
		}
		filtered.Lines = append(filtered.Lines, r)
		if vallesOp.Profiles != nil {
			if p := vallesOp.Profiles[r.Code]; p != nil {
				filtered.Profiles[r.Code] = p
			}
		}
	}
	if len(filtered.Lines) == 0 {
		return nil
	}
	return filtered
}

// movVallesActiveSeedLines returns the Vallès seed lines that moventis_valles
// owns right now: all of them while the Sarbus timetable is inactive, otherwise
// only the lines it does not have.
func movVallesActiveSeedLines() []movLine {
	if !movSarbusNapActive() {
		out := make([]movLine, len(movVallesSeedLines))
		copy(out, movVallesSeedLines)
		return out
	}
	sarbus := movSarbusLineIDs()
	out := make([]movLine, 0, len(movVallesSeedLines))
	for _, l := range movVallesSeedLines {
		if movVallesOwns(l.ID, sarbus) {
			out = append(out, l)
		}
	}
	return out
}

func movVallesAllSeedLines() []movLine {
	valles := movVallesActiveSeedLines()
	out := make([]movLine, 0, len(valles)+len(movLleidaInterurbanSeedLines))
	out = append(out, valles...)
	out = append(out, movLleidaInterurbanSeedLines...)
	return out
}

func loadMovVallesStaticCache(path string) *movStatic {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s movStatic
	if json.Unmarshal(b, &s) != nil || len(s.Routes) == 0 {
		return nil
	}
	for id, rs := range s.Routes {
		for i := range rs {
			for j := range rs[i].Stops {
				rs[i].Stops[j].Name = cleanMovStopName(rs[i].Stops[j].Name)
			}
			rs[i].Dest = movRouteDest(rs[i])
		}
		s.Routes[id] = rs
	}
	return &s
}

func saveMovVallesStaticCache(path string, s *movStatic) {
	if s == nil || path == "" {
		return
	}
	movVallesSaveCalls.Add(1)
	_, _ = writeJSONAtomic(path, s)
}

func movVallesStaticHasAllSeeds(s *movStatic, seeds []movLine) bool {
	if s == nil {
		return false
	}
	for _, seed := range seeds {
		if len(s.Routes[seed.ID]) == 0 {
			return false
		}
	}
	return true
}

func movVallesStaticNeedsRefresh(s *movStatic, now time.Time) bool {
	if s == nil || s.FetchedAt.IsZero() || now.Sub(s.FetchedAt) > movStaticMaxAge {
		return true
	}
	return !movVallesStaticHasAllSeeds(s, movVallesAllSeedLines())
}

// buildMovCatalogFromStatic constructs an rtCatalogOp from a movStatic cache
// for the given seed lines, storing numeric Moventis ID_LINEA in RouteIDs so
// movNapLineMaps works identically to NAP GTFS operators.
func buildMovCatalogFromStatic(agencyID string, seeds []movLine, s *movStatic) *rtCatalogOp {
	op := &rtCatalogOp{
		AgencyID: agencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	if s == nil {
		return op
	}
	gencatOp := currentGencatBusCatalog()
	activeSeeds := make(map[int]struct{}, len(seeds))
	for _, seed := range seeds {
		routes := s.Routes[seed.ID]
		if len(routes) == 0 {
			continue
		}
		activeSeeds[seed.ID] = struct{}{}
		l := seed
		if fresh, ok := s.Lines[seed.ID]; ok {
			if fresh.Code != "" {
				l.Code = fresh.Code
			}
			if fresh.Name != "" {
				l.Name = fresh.Name
			}
			if fresh.Color != "" {
				l.Color = fresh.Color
			}
			if fresh.TextColor != "" {
				l.TextColor = fresh.TextColor
			}
		}
		route, prof := movVallesProfileCache.getOrBuild(agencyID, seed.ID, l, routes, gencatOp)
		op.Lines = append(op.Lines, route)
		op.Profiles[l.Code] = prof
	}
	movVallesProfileCache.prune(agencyID, activeSeeds, currentGencatBusCatalog())
	return op
}

// enrichMovProfileWithGencatGeometry replaces stop-to-stop straight-line
// geometry on Moventis Vallès / Lleida interurban directions with the matching
// Generalitat interurban GTFS road shape when available in rtCatalog.
func enrichMovProfileWithGencatGeometry(code string, prof *rtLineProfile) {
	enrichMovProfileWithGencatGeometryForAgency("", code, prof)
}

func enrichMovProfileWithGencatGeometryForAgency(agencyID, code string, prof *rtLineProfile) {
	movVallesEnrichCalls.Add(1)
	if prof == nil || len(prof.Directions) == 0 {
		return
	}
	_, gbProf, ok := findGencatBusScheduleMatch(agencyID, code, prof)
	if !ok || gbProf == nil || len(gbProf.Directions) == 0 {
		return
	}
	const maxOffM = 200.0
	const minFitShare = 0.70

	for di := range prof.Directions {
		d := &prof.Directions[di]
		if !d.GeometryFromStops || len(d.Stops) < 2 {
			continue
		}
		movStops := make([]movStop, len(d.Stops))
		for i, st := range d.Stops {
			movStops[i] = movStop{Lat: st.Lat, Lon: st.Lon}
		}
		var bestShape [][2]float64
		var bestAlong, bestCum []float64
		bestFit, bestOff := 0, math.Inf(1)

		for gi := range gbProf.Directions {
			gd := &gbProf.Directions[gi]
			if gd.GeometryFromStops || gd.pathLen() < 2 {
				continue
			}
			shape := gd.path()
			along, off, cum := gcFitWithSlack(shape, movStops, 50.0)
			if len(along) != len(movStops) || len(cum) != len(shape) {
				continue
			}
			// Require forward progress from first to last stop along the candidate shape.
			if along[len(along)-1] <= along[0] {
				continue
			}
			fit, sum := 0, 0.0
			for _, o := range off {
				if o <= maxOffM {
					fit++
				}
				sum += o
			}
			if fit > bestFit || (fit == bestFit && sum < bestOff) {
				bestFit, bestOff = fit, sum
				bestShape, bestAlong, bestCum = shape, along, cum
			}
		}
		if len(bestShape) < 2 || float64(bestFit) < minFitShare*float64(len(movStops)) {
			continue
		}
		trimmed := movShapeTrim(movRoute{
			Shape:      bestShape,
			ShapeAlong: bestAlong,
			ShapeCum:   bestCum,
		})
		if len(trimmed) >= 2 {
			d.Geometry = trimmed
			d.GeometryFromStops, d.GeometryByRoad = false, false
		}
	}
}

// mergeLleidaInterurbanCatalog returns a copy of base with the 4 Lleida
// interurban lines (120, 121, 122, 401) merged in when loaded.
func mergeLleidaInterurbanCatalog(base *rtCatalogOp) *rtCatalogOp {
	s := movLleidaInterurbanStatic.Load()
	if s == nil {
		return base
	}
	extra := buildMovCatalogFromStatic(movLleidaAgencyID, movLleidaInterurbanSeedLines, s)
	if len(extra.Lines) == 0 {
		return base
	}
	merged := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	seenIdx := map[string]int{}
	if base != nil {
		if base.Mode != "" {
			merged.Mode = base.Mode
		}
		for _, r := range base.Lines {
			key := strings.ToUpper(strings.TrimSpace(r.Code))
			seenIdx[key] = len(merged.Lines)
			merged.Lines = append(merged.Lines, r)
		}
		for k, p := range base.Profiles {
			merged.Profiles[k] = p
		}
	}
	for _, r := range extra.Lines {
		key := strings.ToUpper(strings.TrimSpace(r.Code))
		if idx, ok := seenIdx[key]; ok {
			if isLleidaInterurbanCode(r.Code) {
				merged.Lines[idx] = r
				if p := extra.Profiles[r.Code]; p != nil {
					merged.Profiles[r.Code] = p
				}
			}
			continue
		}
		seenIdx[key] = len(merged.Lines)
		merged.Lines = append(merged.Lines, r)
		if p := extra.Profiles[r.Code]; p != nil {
			merged.Profiles[r.Code] = p
		}
	}
	return merged
}

func publishMovVallesAndLleidaStatic(s *movStatic) {
	if s == nil {
		return
	}
	movVallesPublishCalls.Add(1)
	snap := cloneMovStaticShallow(s)
	movLleidaInterurbanStatic.Store(snap)
	// With the Sarbus timetable active only the lines it does not have remain
	// here, so Sarbus routes are never listed twice.
	vallesOp := buildMovCatalogFromStatic(movVallesAgencyID, movVallesActiveSeedLines(), snap)
	if len(vallesOp.Lines) > 0 {
		storeRTCatalog(movVallesAgencyID, vallesOp)
	} else if movSarbusNapActive() {
		rtCatalog.Delete(movVallesAgencyID)
		movVallesProfileCache.prune(movVallesAgencyID, nil, currentGencatBusCatalog())
	}
	var baseLleida *rtCatalogOp
	if v, ok := rtCatalog.Load(movLleidaAgencyID); ok {
		baseLleida = v.(*rtCatalogOp)
	}
	if merged := mergeLleidaInterurbanCatalog(baseLleida); merged != nil && len(merged.Lines) > 0 {
		storeRTCatalog(movLleidaAgencyID, merged)
	}
}

func syncMovVallesOnCatalogStore(agencyID string) {
	switch agencyID {
	case movSarbusAgencyID:
		// The timetable now owns its lines: shrink moventis_valles to the ones
		// it does not have, or drop it if none loaded.
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
			movVallesProfileCache.prune(movVallesAgencyID, nil, currentGencatBusCatalog())
		}
	case gencatBusAgencyID:
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		} else {
			movVallesProfileCache.prune("", nil, currentGencatBusCatalog())
		}
	}
}

// movVallesFetchStaticPath performs a polite background GET against moventis.es
// routed through the shared serialized movLive limiter (or movNapStopCache's
// movMinGap fallback with upstreamGuard backoff if movLive is not running).
func movVallesFetchStaticPath(ctx context.Context, path string) ([]byte, error) {
	if p := movLive.Load(); p != nil {
		return p.get(ctx, path)
	}
	backoffKey := "movnap:" + upstreamHostKey(movBase)
	if upstreamGuard.inCooldown(backoffKey) {
		return nil, errMovRateLimited
	}
	var wait time.Duration
	func() {
		movNapStopCache.mu.Lock()
		defer movNapStopCache.mu.Unlock()
		slot := movNapStopCache.until
		nowWall := time.Now()
		if nowWall.After(slot) {
			slot = nowWall
		}
		movNapStopCache.until = slot.Add(movMinGap)
		wait = slot.Sub(nowWall)
	}()
	if wait > 0 {
		if !sleepWithContext(ctx, wait) {
			return nil, ctx.Err()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, movBase+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", movUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := movHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if isRetryableHTTPStatus(resp.StatusCode) {
		raHeader := resp.Header.Get("Retry-After")
		ra, hasRA := parseRetryAfter(raHeader, upstreamGuard.now(), movBackoffMax)
		wait := upstreamGuard.recordFailure(backoffKey, resp.StatusCode, raHeader, upstreamBackoffConfig{
			Base: movBackoffMin,
			Min:  movBackoffMin / 2,
			Max:  movBackoffMax,
		})
		func() {
			movNapStopCache.mu.Lock()
			defer movNapStopCache.mu.Unlock()
			if until := time.Now().Add(wait); until.After(movNapStopCache.until) {
				movNapStopCache.until = until
			}
		}()
		httpErr := &upstreamHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: ra,
			HasRetry:   hasRA,
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("%w: %w", errMovRateLimited, httpErr)
		}
		return nil, httpErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &upstreamHTTPError{StatusCode: resp.StatusCode}
	}
	upstreamGuard.recordSuccess(backoffKey)
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func isMovVallesAbortError(err error) bool {
	return errors.Is(err, errMovRateLimited) || errors.Is(err, errMovThrottled) || isUpstreamRetryableError(err)
}

func fetchMovVallesLineRoutes(ctx context.Context, id int, fetch func(context.Context, string) ([]byte, error)) ([]movRoute, error) {
	today := time.Now().In(madrid)
	for d := 0; d < 3; d++ {
		date := today.AddDate(0, 0, d).Format("20060102")
		body, err := fetch(ctx, fmt.Sprintf("/api/json/GetTrayectos/%d/%s", id, date))
		if err != nil {
			return nil, err
		}
		if routes, err := parseMovRoutes(id, body); err == nil {
			if p := movLive.Load(); p != nil {
				p.ok()
			}
			return routes, nil
		}
	}
	return nil, errMovNoRoutes
}

// refreshMovVallesStatic loads static routes from GetTrayectos for all Vallès
// and Lleida interurban lines, reusing fresh cached routes and persisting the
// updated cache to disk.
func refreshMovVallesStatic(ctx context.Context, cachePath string, prev *movStatic, fetch func(context.Context, string) ([]byte, error)) *movStatic {
	s := &movStatic{
		FetchedAt: time.Now(),
		Lines:     map[int]movLine{},
		Routes:    map[int][]movRoute{},
	}
	seeds := movVallesAllSeedLines()
	for _, seed := range seeds {
		s.Lines[seed.ID] = seed
	}
	if body, err := fetch(ctx, "/es/moventis/ca/lines"); err == nil {
		if parsed, perr := parseMovLines(body); perr == nil {
			if p := movLive.Load(); p != nil {
				p.ok()
			}
			for _, seed := range seeds {
				if l, ok := parsed[seed.ID]; ok {
					s.Lines[seed.ID] = l
				}
			}
		} else if errors.Is(perr, errMovThrottled) {
			if p := movLive.Load(); p != nil {
				p.throttled()
			} else {
				backoffKey := "movnap:" + upstreamHostKey(movBase)
				wait := upstreamGuard.recordFailure(backoffKey, http.StatusTooManyRequests, "", upstreamBackoffConfig{
					Base: movBackoffMin,
					Min:  movBackoffMin / 2,
					Max:  movBackoffMax,
				})
				func() {
					movNapStopCache.mu.Lock()
					defer movNapStopCache.mu.Unlock()
					if until := time.Now().Add(wait); until.After(movNapStopCache.until) {
						movNapStopCache.until = until
					}
				}()
			}
			return prev
		}
	} else if ctx.Err() != nil || isMovVallesAbortError(err) {
		return prev
	}

	reusePrev := prev != nil && !prev.FetchedAt.IsZero() && time.Since(prev.FetchedAt) <= movStaticMaxAge
	warmRefresh := movVallesStaticHasAllSeeds(prev, seeds)
	loaded := 0
	aborted := false
	for _, seed := range seeds {
		if reusePrev && len(prev.Routes[seed.ID]) > 0 {
			s.Routes[seed.ID] = prev.Routes[seed.ID]
			continue
		}
		routes, err := fetchMovVallesLineRoutes(ctx, seed.ID, fetch)
		if err == nil && len(routes) > 0 {
			s.Routes[seed.ID] = routes
			loaded++
			// Publish and persist periodically during cold load so lines appear progressively.
			// During a warm 20-hour refresh with a complete prev cache, keep serving the
			// existing catalog and publish/persist once at completion, cancellation, or abort.
			if !warmRefresh && loaded%5 == 0 {
				publishMovVallesAndLleidaStatic(s)
				saveMovVallesStaticCache(cachePath, s)
			}
		} else if ctx.Err() != nil {
			if warmRefresh && prev != nil {
				if len(s.Routes) == 0 {
					return prev
				}
				for id, routes := range prev.Routes {
					if len(s.Routes[id]) == 0 && len(routes) > 0 {
						s.Routes[id] = routes
					}
				}
			}
			if len(s.Routes) > 0 {
				publishMovVallesAndLleidaStatic(s)
				saveMovVallesStaticCache(cachePath, s)
			}
			return s
		} else if isMovVallesAbortError(err) {
			aborted = true
			break
		} else if prev != nil && len(prev.Routes[seed.ID]) > 0 {
			s.Routes[seed.ID] = prev.Routes[seed.ID]
		}
	}
	if aborted {
		if prev != nil {
			for id, routes := range prev.Routes {
				if len(s.Routes[id]) == 0 && len(routes) > 0 {
					s.Routes[id] = routes
				}
			}
		}
		if loaded > 0 {
			publishMovVallesAndLleidaStatic(s)
			saveMovVallesStaticCache(cachePath, s)
			return s
		}
		return prev
	}
	if len(s.Routes) > 0 {
		publishMovVallesAndLleidaStatic(s)
		saveMovVallesStaticCache(cachePath, s)
		log.Printf("[MoventisValles] static routes ready: %d/%d lines cached", len(s.Routes), len(seeds))
	}
	return s
}

func runMovVallesStaticSync(ctx context.Context) {
	cachePath := movVallesCachePath()
	var cur *movStatic
	recoverRun("MoventisValles:init", func() {
		cur = loadMovVallesStaticCache(cachePath)
		if cur != nil {
			publishMovVallesAndLleidaStatic(cur)
		}
	})
	for {
		wait := time.Hour
		recoverRun("MoventisValles:sync", func() {
			if movVallesStaticNeedsRefresh(cur, time.Now()) {
				cur = refreshMovVallesStatic(ctx, cachePath, cur, movVallesFetchStaticPath)
			}
			if cur != nil && !cur.FetchedAt.IsZero() && !movVallesStaticNeedsRefresh(cur, time.Now()) {
				if rem := movStaticMaxAge - time.Since(cur.FetchedAt); rem > time.Minute {
					wait = rem
				}
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// movPickVallesLleidaHubs selects a bounded greedy set-cover of at most
// maxHubs (12) interchange hubs across Vallès Sarbus and the 4 Lleida
// interurban lines combined. Up to movLleidaInterurbanMaxHub (2) hubs are
// allocated to Lleida interurban so its 4 lines are not starved by Vallès,
// and the remaining budget goes to Vallès Sarbus.
func movPickVallesLleidaHubs(vallesOp, lleidaOp *rtCatalogOp, maxHubs int) []movNapHubStop {
	if maxHubs <= 0 {
		return nil
	}
	var lleidaHubs []movNapHubStop
	if lleidaOp != nil && lleidaOp.Profiles != nil {
		interOp := &rtCatalogOp{
			AgencyID: movLleidaAgencyID,
			Mode:     "bus",
			Profiles: map[string]*rtLineProfile{},
		}
		for _, r := range lleidaOp.Lines {
			if !isLleidaInterurbanCode(r.Code) {
				continue
			}
			// Ensure numeric Moventis ID_LINEA is present in RouteIDs for movNapPickHubStops.
			rr := r
			if len(rr.RouteIDs) == 0 {
				if id, ok := lleidaMovLineID[strings.ToUpper(strings.TrimSpace(r.Code))]; ok && id > 0 {
					rr.RouteIDs = []string{strconv.Itoa(id)}
				}
			}
			interOp.Lines = append(interOp.Lines, rr)
			if prof := lleidaOp.Profiles[r.Code]; prof != nil {
				interOp.Profiles[r.Code] = prof
			}
		}
		lleidaCap := movLleidaInterurbanMaxHub
		if lleidaCap > maxHubs {
			lleidaCap = maxHubs
		}
		lleidaHubs = movNapPickHubStops(movLleidaAgencyID, interOp, lleidaCap)
	}
	vallesOp = filterMovVallesOpForNap(vallesOp)
	vallesCap := maxHubs - len(lleidaHubs)
	var vallesHubs []movNapHubStop
	if vallesCap > 0 && vallesOp != nil {
		vallesHubs = movNapPickHubStops(movVallesAgencyID, vallesOp, vallesCap)
	}
	out := make([]movNapHubStop, 0, len(vallesHubs)+len(lleidaHubs))
	// Interleave Vallès and Lleida interurban hubs while strictly respecting maxHubs.
	for i := 0; i < len(vallesHubs) || i < len(lleidaHubs); i++ {
		if i < len(vallesHubs) && len(out) < maxHubs {
			out = append(out, vallesHubs[i])
		}
		if i < len(lleidaHubs) && len(out) < maxHubs {
			out = append(out, lleidaHubs[i])
		}
	}
	return out
}
