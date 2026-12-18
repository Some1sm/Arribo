package main

// Static disk caching, catalog publishing, and stop sampling loop for moventis.es.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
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
	paths := true
	for id, rs := range s.Routes {
		for i := range rs {
			for j := range rs[i].Stops {
				rs[i].Stops[j].Name = cleanMovStopName(rs[i].Stops[j].Name)
			}
			rs[i].Dest = movRouteDest(rs[i])
			if len(rs[i].Geometry) < 2 {
				paths = false
			}
		}
		s.Routes[id] = rs
	}
	if !paths {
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

// movOperator is Moventis in the line catalog (catalogOperators). It is
// not in reportOperators: Dades has no delays for it (its predictions come
// without the scheduled time).
var movOperator = operatorInfo{ID: movAgencyID, Name: "Moventis", ShortName: "Moventis", Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions d'arribada a cada parada que Moventis publica al seu web de temps real; la posició dels busos s'estima a partir d'aquestes previsions."}

// lineOperators is the operators whose lines the catalog lists and the
// line view opens: the train operators, and Moventis and AMB while their
// lines are in the catalog.
func lineOperators() []operatorInfo {
	extras := append([]operatorInfo{movOperator, ambOperator, tramTbxOperator, tramTbsOperator, tmbOperator, sagalesOperator, gironaOperator, emtTarragonaOperator, reusOperator}, cataloniaUrbanOperators...)
	extras = append(extras, moventisNapOperators...)
	extras = append(extras, movVallesOperator)
	extras = append(extras, gencatBusOperator)
	ops := make([]operatorInfo, len(reportOperators), len(reportOperators)+len(extras))
	copy(ops, reportOperators)
	for _, extra := range extras {
		if _, ok := rtCatalog.Load(extra.ID); ok {
			ops = append(ops, extra)
		}
	}
	return ops
}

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
				d.Stops = append(d.Stops, rtLineStop{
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
		op.Profiles[l.Code] = prof
	}
	if len(op.Lines) > 0 {
		rtCatalog.Store(movAgencyID, op)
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
	return s
}

// movTitle turns "VILASSAR DE DALT" into "Vilassar De Dalt"-like title case
// for headsigns, keeping short words lower case ("de", "del", "la").
func movTitle(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "BCN") {
		return "Barcelona"
	}
	words := strings.Fields(strings.ToLower(s))
	small := map[string]bool{"de": true, "del": true, "la": true, "les": true, "el": true, "els": true, "i": true, "d'": true}
	for i, w := range words {
		if i > 0 && small[w] {
			continue
		}
		r := []rune(w)
		if len(r) > 0 {
			r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		}
		words[i] = string(r)
	}
	return strings.Join(words, " ")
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

// --------------------------------------------------------------- polling

// movSample is one unique stop to ask. LineID rides along for the
// GetTiemposParada path segment (which must be a valid line id — 0 returns
// an empty "N" placeholder — even though the response includes every line
// serving the stop).
type movSample struct {
	StopID, LineID int
}

// movStopLines maps each stop id to the followed lines that serve it.
func movStopLines(s *movStatic, lineIDs []int) map[int][]int {
	out := map[int][]int{}
	for _, id := range lineIDs {
		for _, rt := range s.Routes[id] {
			for _, st := range rt.Stops {
				ls := out[st.ID]
				if len(ls) == 0 || ls[len(ls)-1] != id {
					dup := false
					for _, l := range ls {
						if l == id {
							dup = true
						}
					}
					if !dup {
						out[st.ID] = append(ls, id)
					}
				}
			}
		}
	}
	return out
}

// movPickStops chooses the stops to sample on one route: the first and last
// always; between them, from each window [last+spacing/2, last+spacing] the
// stop that serves the most followed lines (the furthest on a tie), so a
// stop shared by several lines answers for all of them. When the window
// holds no stop, the first stop at least spacing away.
func movPickStops(stops []movStop, spacing float64, lines map[int][]int) []int {
	n := len(stops)
	if n == 0 {
		return nil
	}
	picks := []int{0}
	last := 0
	for last < n-1 {
		best, bestN := -1, -1
		next := -1
		for j := last + 1; j < n-1; j++ {
			d := stops[j].Km - stops[last].Km
			if d >= spacing/2 && d <= spacing {
				if c := len(lines[stops[j].ID]); c >= bestN {
					best, bestN = j, c
				}
			}
			if d > spacing {
				next = j
				break
			}
		}
		if best < 0 {
			best = next
		}
		if best < 0 {
			break
		}
		picks = append(picks, best)
		last = best
	}
	return append(picks, n-1)
}

// samples picks the stops to ask: per route the first and last stop and
// about one every movSpacingKm (the distance between consecutive buses),
// preferring stops shared by several followed lines, each stop once (a stop
// answers for every line serving it), the routes interleaved so every line
// is refreshed throughout a cycle.
func movSamples(s *movStatic, lineIDs []int) []movSample {
	stopLines := movStopLines(s, lineIDs)
	var perRoute [][]movSample
	for _, id := range lineIDs {
		for _, rt := range s.Routes[id] {
			var picks []movSample
			routeKm := 0.0
			if n := len(rt.Stops); n > 0 {
				routeKm = rt.Stops[n-1].Km
			}
			for _, i := range movPickStops(rt.Stops, movSpacingKm(id, routeKm), stopLines) {
				picks = append(picks, movSample{StopID: rt.Stops[i].ID, LineID: id})
			}
			perRoute = append(perRoute, picks)
		}
	}
	seen := map[int]bool{}
	var out []movSample
	for k := 0; ; k++ {
		added := false
		for _, picks := range perRoute {
			if k < len(picks) {
				added = true
				if !seen[picks[k].StopID] {
					seen[picks[k].StopID] = true
					out = append(out, picks[k])
				}
			}
		}
		if !added {
			return out
		}
	}
}

// Skipping stops with no bus due: a sampled stop is not asked in a cycle
// when its last answer showed no live bus for any followed line and none is
// scheduled within movSkipAhead, except that every stop is asked at least
// every movMaxAskGap, to notice extra trips.
const (
	movSkipAhead  = 60 * time.Minute // next timetable departure further than this
	movObsFresh   = 60 * time.Minute // an answer older than this tells nothing
	movMaxAskGap  = 30 * time.Minute // longest a stop goes unasked
	movIdleAskGap = 2 * time.Hour    // the same while the timetable has nothing due there
)

// movLineObs is what a stop's answer showed for one followed line.
type movLineObs struct {
	Live      bool      // a tracked bus (real:"S") was listed
	NextSched time.Time // the soonest timetable departure listed; zero if none
}

// movStopObs is a stop's last answer.
type movStopObs struct {
	At    time.Time
	Lines map[int]movLineObs
}

// movNextSched is the soonest of the "HH:MM" Madrid times at or after at
// (a time more than 10 minutes past is read as the next day; the answer
// carries no date), zero when none parses.
func movNextSched(horas []string, at time.Time) time.Time {
	var best time.Time
	c := getDateComponents(at.UnixMilli())
	for _, h := range horas {
		hh, mm, ok := parseMovHora(h)
		if !ok {
			continue
		}
		t := time.UnixMilli(localTimeToUtcDate(c.Year, c.MonthIndex, c.Day, hh, mm, 0))
		if t.Before(at.Add(-10 * time.Minute)) {
			t = time.UnixMilli(localTimeToUtcDate(c.Year, c.MonthIndex, c.Day+1, hh, mm, 0))
		}
		if best.IsZero() || t.Before(best) {
			best = t
		}
	}
	return best
}

// movShouldAsk decides whether a sampled stop is asked at now. followed are
// the followed lines serving it; obs is its last answer (ok false: never
// asked, or forgotten). due, when not nil, is the Generalitat timetable: when
// a line is next due at the stop (ok false: it does not know). A stop is
// asked when a bus was live there, or a departure is due within
// movSkipAhead by the last answer or by the timetable, and at least every
// movMaxAskGap to notice extra trips; that gap stretches to movIdleAskGap
// while the timetable knows every followed line there and has none due.
func movShouldAsk(now time.Time, obs movStopObs, ok bool, followed []int, due func(lineID int) (time.Time, bool)) bool {
	if !ok || obs.At.IsZero() {
		return true
	}
	age := now.Sub(obs.At)
	if age < 0 {
		return true
	}
	if age < movObsFresh {
		for _, l := range followed {
			o := obs.Lines[l] // a line the answer did not list: no bus shown
			if o.Live {
				return true
			}
			if !o.NextSched.IsZero() && o.NextSched.Sub(now) <= movSkipAhead {
				return true
			}
		}
	}
	idle := due != nil && len(followed) > 0
	for _, l := range followed {
		if due == nil {
			break
		}
		t, known := due(l)
		if known && !t.IsZero() && t.Sub(now) <= movSkipAhead {
			return true
		}
		if !known || !t.IsZero() && t.Sub(now) <= movIdleAskGap {
			idle = false
		}
	}
	if idle {
		return age >= movIdleAskGap
	}
	return age >= movMaxAskGap
}

// routeFor is the route of a followed line that a prediction at stopID
// towards dest belongs to: the only route of the line through that stop,
// else the one whose destination matches.
func (s *movStatic) routeFor(lineID, stopID int, dest string) (movRoute, bool) {
	var cands []movRoute
	for _, rt := range s.Routes[lineID] {
		for _, st := range rt.Stops {
			if st.ID == stopID {
				cands = append(cands, rt)
				break
			}
		}
	}
	if len(cands) == 1 {
		return cands[0], true
	}
	nd := movNorm(dest)
	for _, rt := range cands {
		if nd != "" && (strings.Contains(movNorm(rt.Dest), nd) || strings.Contains(nd, movNorm(rt.Dest))) {
			return rt, true
		}
	}
	return movRoute{}, false
}

func (p *movPoller) run(ctx context.Context) {
	var static *movStatic
	// enriched is the last static given the Generalitat shapes (gencatEnrich
	// makes a new value, so a changed static is noticed by its pointer).
	var enriched *movStatic
	enrich := func() {
		if static != nil && static != enriched {
			static = gencatEnrich(static)
			enriched = static
		}
	}
	recoverRun("Moventis:init", func() {
		static = p.loadCache()
		enrich()
		if static != nil {
			// The cached lines are listed at once, also while a refresh runs.
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.static = static
			}()
			static.publishCatalog(p.lineIDs)
		}
		p.publish(time.Now())
	})
	cycle := 0
	for ctx.Err() == nil {
		var samples []movSample
		var needSleep time.Duration
		panicked := recoverRun("Moventis:cycle", func() {
			if static == nil || time.Since(static.FetchedAt) > movStaticMaxAge || movStaticMissingLines(static, p.lineIDs) {
				fresh, err := p.refreshStatic(ctx, static)
				switch {
				case err == nil:
					static = fresh
					p.saveCache(static)
				case errors.Is(err, errMovThrottled):
					p.throttled()
				case ctx.Err() == nil:
					p.failed(err)
				}
				p.publish(time.Now())
				if static == nil {
					needSleep = movBackoffMin
					return
				}
			}
			enrich()
			if static != nil {
				static = p.retryMissing(ctx, static)
				enrich()
			}
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.static = static
			}()
			static.publishCatalog(p.lineIDs)
			p.publish(time.Now())
			samples = movSamples(static, p.lineIDs)
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.stats.SampledStops = len(samples)
				p.stats.CycleStarted = time.Now()
			}()
			if len(samples) == 0 {
				needSleep = movBackoffMax
			}
		})
		if panicked {
			if !movSleep(ctx, movBackoffMin) {
				return
			}
			continue
		}
		if needSleep > 0 {
			if !movSleep(ctx, needSleep) {
				return
			}
			continue
		}
		start := time.Now()
		var stopLines map[int][]int
		if recoverRun("Moventis:stopLines", func() {
			stopLines = movStopLines(static, p.lineIDs)
		}) {
			if !movSleep(ctx, movBackoffMin) {
				return
			}
			continue
		}
		asked, skipped := 0, 0
		for _, sm := range samples {
			if ctx.Err() != nil {
				return
			}
			// Secondary-only Maresme stops are polled on even cycles so the
			// primary Mataró lines keep their ~6 min refresh cadence.
			if cycle%2 == 1 && !movStopIsPrimary(stopLines[sm.StopID], p.primary) {
				skipped++
				continue
			}
			var obs movStopObs
			var seenBefore bool
			func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				obs, seenBefore = p.obs[sm.StopID]
			}()
			if now := time.Now(); !movShouldAsk(now, obs, seenBefore, stopLines[sm.StopID], movDueFunc(sm.StopID, now)) {
				skipped++
				continue
			}
			asked++
			recoverRun("Moventis:stop", func() {
				body, err := p.get(ctx, fmt.Sprintf("/api/json/GetTiemposParada/ca/%d/%d/0", sm.StopID, sm.LineID))
				if err != nil {
					if errors.Is(err, errMovRateLimited) {
						p.throttled()
					} else if ctx.Err() == nil {
						p.failed(err)
					}
					return
				}
				etas, err := parseMovStopTimes(body)
				if errors.Is(err, errMovThrottled) {
					p.throttled()
					return
				}
				if err != nil {
					p.failed(err)
					return
				}
				p.ok()
				p.record(static, sm.StopID, etas, time.Now())
				p.publish(time.Now())
			})
		}
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.stats.LastCycleSec = math.Round(time.Since(start).Seconds())
			p.stats.AskedStops, p.stats.SkippedStops = asked, skipped
		}()
		cycle++
		if asked == 0 && !movSleep(ctx, movBackoffMin) {
			return // nothing due: do not spin
		}
		recoverRun("Moventis:retryMissing", func() {
			static = p.retryMissing(ctx, static)
		})
	}
}

func movSleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// record fans a single multi-line stop board out to every followed line at
// stopID. A followed line at the stop with no tracked bus clears its entry
// for the stop (no bus is coming soon).
func (p *movPoller) record(s *movStatic, stopID int, etas []movStopETA, at time.Time) {
	if p.sched != nil {
		p.sched.record(stopID, etas, at)
	}
	if bg := busGapsLive.Load(); bg != nil {
		bg.observeMovStopArrivals(s, stopID, etas, at)
	}
	followed := map[int]bool{}
	for _, id := range p.lineIDs {
		followed[id] = true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Clear what this stop said before, for every followed line.
	for k := range p.preds {
		if k[2] == stopID {
			delete(p.preds, k)
		}
	}
	// Collect scheduled HH:MM departures per (line, direction) from both this
	// stop's response and the 24h schedule cache so opposite directions never
	// cross-contaminate delay scoring.
	schedByLineDir := map[[2]string][]string{}
	for _, e := range etas {
		if followed[e.LineID] && len(e.Sched) > 0 {
			dirStr, _ := movMatchRoute(s.Routes[e.LineID], e.Dest)
			k := [2]string{strconv.Itoa(e.LineID), dirStr}
			schedByLineDir[k] = append(schedByLineDir[k], e.Sched...)
		}
	}
	ob := movStopObs{At: at, Lines: map[int]movLineObs{}}
	for _, e := range etas {
		if !followed[e.LineID] {
			continue
		}
		lo := ob.Lines[e.LineID]
		lo.Live = lo.Live || len(e.EtaSec) > 0
		if t := movNextSched(e.Sched, at); !t.IsZero() && (lo.NextSched.IsZero() || t.Before(lo.NextSched)) {
			lo.NextSched = t
		}
		ob.Lines[e.LineID] = lo
		if len(e.EtaSec) == 0 {
			continue
		}
		rt, ok := s.routeFor(e.LineID, stopID, e.Dest)
		if !ok {
			continue
		}
		k := [3]int{e.LineID, rt.Trayecto, stopID}
		p.preds[k] = movPrediction{LineID: e.LineID, Trayecto: rt.Trayecto, StopID: stopID, EtaSec: e.EtaSec, At: at}
		if p.delays != nil {
			code := ""
			if s != nil {
				code = s.Lines[e.LineID].Code
			}
			dirStr := numToString(float64(movDirectionOf(s.Routes[e.LineID], rt.Trayecto)))
			dirKey := [2]string{strconv.Itoa(e.LineID), dirStr}
			lineSched := schedByLineDir[dirKey]
			if p.sched != nil {
				if cached := p.sched.lookup(e.LineID, stopID, at); len(cached) > 0 {
					merged := make([]string, 0, len(lineSched)+8)
					merged = append(merged, lineSched...)
					for dest, list := range cached {
						if d, _ := movMatchRoute(s.Routes[e.LineID], dest); d == dirStr {
							merged = append(merged, list...)
						}
					}
					lineSched = merged
				}
			}
			gc := gencatData()
			gcDir := -1
			if gc != nil {
				gcDir = gc.dirIDForRoute(e.LineID, rt)
			}
			p.delays.observeDir(e.LineID, code, stopID, gcDir, e.EtaSec, lineSched, at, gc)
		}
	}
	if p.obs == nil {
		p.obs = map[int]movStopObs{}
	}
	p.obs[stopID] = ob
	// Drop predictions too old to use.
	for k, v := range p.preds {
		if at.Sub(v.At) > movObsMaxAge {
			delete(p.preds, k)
		}
	}
}

// movCacheDir is where the routes are cached: DATA_DIR/moventis (the data
// directory, like the history database), not under the timetables' folder.
func movCacheDir() string {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "moventis")
}
