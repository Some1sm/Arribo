package main

// Estimated positions for Moventis buses from the arrival predictions the
// poller collects (moventis.go). Along a route, in stop order, each sampled
// stop says when its next tracked bus arrives. Stops a bus has already
// passed show the following bus, so going along the route the countdown
// grows while the stops lie ahead of one bus and drops where they start to
// lie ahead of the next: a bus sits just before every stop where the
// countdown drops (and before the first sampled stop). Its distance back
// from that stop is the countdown at the route's speed, never behind the
// previous sampled stop. Positions move between requests as the countdowns
// run down. Nothing here is observed: every bus says isEstimated, its
// source, and how old the prediction behind it is.

import (
	"context"
	"errors"
	"math"
	"net/url"
	"sort"
	"sync"
	"time"
)

const (
	movDefaultSpeedKmh = 22.0
	movPassedTolSec    = 60.0 // a bus predicted up to a minute ago may still be at the stop
	movDropSec         = 30.0 // a countdown must drop by this much to mark another bus
	movMaxApproachKm   = 0.3  // a bus estimated this far before the route's start is not shown
)

// movSnapshot is what the server reads: the static data and predictions as
// of the last answer, and the poller's state.
type movSnapshot struct {
	Static  *movStatic
	Preds   map[[3]int]movPrediction
	Lines   []int
	Stats   movStats
	Backoff time.Duration
	Until   time.Time

	routesByNormOnce sync.Once
	routesByNorm     map[string][]movRoute
}

// routesForNormLine returns all routes in the snapshot whose line code matches
// the already-normalized line code want, preserving snap.Lines iteration order.
func (s *movSnapshot) routesForNormLine(want string) []movRoute {
	if s == nil || s.Static == nil || want == "" {
		return nil
	}
	s.routesByNormOnce.Do(func() {
		if len(s.Lines) == 0 {
			return
		}
		idx := make(map[string][]movRoute, len(s.Lines))
		for _, id := range s.Lines {
			l := s.Static.Lines[id]
			norm := ambNormLine(l.Code)
			if norm == "" {
				continue
			}
			routes := s.Static.Routes[id]
			if len(routes) == 0 {
				continue
			}
			idx[norm] = append(idx[norm], routes...)
		}
		s.routesByNorm = idx
	})
	return s.routesByNorm[want]
}

// publish stores the current state for the server world.
func (p *movPoller) publish(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	preds := make(map[[3]int]movPrediction, len(p.preds))
	for k, v := range p.preds {
		preds[k] = v
	}
	p.snap.Store(&movSnapshot{Static: p.static, Preds: preds, Lines: append([]int(nil), p.lineIDs...), Stats: p.stats, Backoff: p.backoff, Until: p.until})
}

type movPoint struct {
	stop movStop
	t    float64 // seconds until the next tracked bus, now
	age  float64 // seconds since the prediction was observed
}

type feedVehicleCounts struct {
	Total     int
	LiveGps   int
	Estimated int
}

// countSnapshotVehicles counts vehicles in a pre-built snapshot slice directly
// without allocating an intermediate []any copy.
func countSnapshotVehicles(vehicles []*Obj, box *trainBox) feedVehicleCounts {
	var c feedVehicleCounts
	for _, o := range vehicles {
		if o == nil {
			if box == nil {
				c.Total++
			}
			continue
		}
		if box != nil && !box.has(o.Num("lat"), o.Num("lon")) {
			continue
		}
		c.Total++
		if truthy(o.Get("isRealTime")) && !truthy(o.Get("isEstimated")) {
			c.LiveGps++
		} else {
			c.Estimated++
		}
	}
	return c
}

const estimatedBusElapsedGraceSec = -30.0

const (
	movNapHubPollTimeout  = 45 * time.Second
	movNapHubStepMin      = 25 * time.Second
	movNapTargetCycle     = 18 * time.Minute
	movNapMinObsRetention = 20 * time.Minute
)

// movNapTargetHubStep adapts the target per-hub interval to hubCount so a full
// rotation completes near movNapTargetCycle while staying within
// [movNapHubStepMin, movNapHubPollStep]. Tests overriding movNapHubPollStep
// below movNapHubStepMin keep their configured step.
func movNapTargetHubStep(hubCount int) time.Duration {
	maxStep := movNapHubPollStep
	if maxStep <= 0 {
		return 0
	}
	if hubCount <= 0 || maxStep <= movNapHubStepMin {
		return maxStep
	}
	step := movNapTargetCycle / time.Duration(hubCount)
	if step < movNapHubStepMin {
		return movNapHubStepMin
	}
	if step > maxStep {
		return maxStep
	}
	return step
}

// movNapCycleTTL returns 1.35x the expected rotation duration across hubCount
// hubs at step, capped at movObsMaxAge (40m).
func movNapCycleTTL(hubCount int, step time.Duration) time.Duration {
	if hubCount <= 0 || step <= 0 {
		return 0
	}
	ttl := time.Duration(hubCount) * step * 135 / 100
	if ttl > movObsMaxAge {
		return movObsMaxAge
	}
	return ttl
}

// movNapObsRetention returns the byStp cache retention window, floored at
// movNapMinObsRetention (20m) and capped at movObsMaxAge (40m).
func movNapObsRetention(hubCount int, step time.Duration) time.Duration {
	ret := movNapCycleTTL(hubCount, step)
	if ret < movNapMinObsRetention {
		return movNapMinObsRetention
	}
	return ret
}

// movNapEffectiveObsMaxAge aligns a per-agency obsMaxAge floor with the active
// rotation cycleTTL, capped at movObsMaxAge.
func movNapEffectiveObsMaxAge(base, cycleTTL time.Duration) time.Duration {
	if cycleTTL > base {
		base = cycleTTL
	}
	if base > movObsMaxAge {
		return movObsMaxAge
	}
	return base
}

// movNapCurrentObsRetention returns the active Moventis NAP rotation retention
// window for cross-poller consumers such as Lleida interurban hubs.
func movNapCurrentObsRetention() time.Duration {
	movNapObsState.mu.Lock()
	ttl := movNapObsState.cycleTTL
	movNapObsState.mu.Unlock()
	if ttl < movNapMinObsRetention {
		return movNapMinObsRetention
	}
	if ttl > movObsMaxAge {
		return movObsMaxAge
	}
	return ttl
}

// reserveSlot reserves the next polite movPoller background slot, rejecting
// immediately if ctx is done or its deadline precedes the slot, and rolling
// p.until back if ctx is cancelled during the wait and no later caller advanced it.
func (p *movPoller) reserveSlot(ctx context.Context) error {
	var (
		wait          time.Duration
		prevUntil     time.Time
		reservedUntil time.Time
		slotErr       error
	)
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			slotErr = err
			return
		}
		now := time.Now()
		nextAt := now
		if p.until.After(nextAt) {
			nextAt = p.until
		}
		wait = nextAt.Sub(now)
		if deadline, ok := ctx.Deadline(); ok && (nextAt.After(deadline) || (wait > 0 && !nextAt.Before(deadline))) {
			slotErr = context.DeadlineExceeded
			return
		}
		prevUntil = p.until
		reservedUntil = nextAt.Add(p.effectiveGapLocked())
		p.until = reservedUntil
	}()
	if slotErr != nil {
		return slotErr
	}
	if wait > 0 && !sleepWithContext(ctx, wait) {
		p.mu.Lock()
		if p.until == reservedUntil {
			p.until = prevUntil
		}
		p.mu.Unlock()
		return ctx.Err()
	}
	return nil
}

func movNapObsRecordAndPrune(stopID string, at time.Time, arrs []movNapArrival, now time.Time, cycleTTL, retention time.Duration) map[string]movNapHubObs {
	movNapObsState.mu.Lock()
	defer movNapObsState.mu.Unlock()
	movNapObsState.cycleTTL = cycleTTL
	movNapObsState.byStp[stopID] = movNapHubObs{stopID: stopID, at: at, arrivals: arrs}
	for k, o := range movNapObsState.byStp {
		if now.Sub(o.at) > retention {
			delete(movNapObsState.byStp, k)
		}
	}
	obsCopy := make(map[string]movNapHubObs, len(movNapObsState.byStp))
	for k, o := range movNapObsState.byStp {
		obsCopy[k] = o
	}
	return obsCopy
}

func movNapPollWait(iterStart time.Time, hubCount, errStreak int) time.Duration {
	step := movNapTargetHubStep(hubCount)
	if errStreak > 0 {
		return step * time.Duration(1<<min(errStreak, 3))
	}
	if elapsed := time.Since(iterStart); step > elapsed {
		return step - elapsed
	}
	return 0
}

func (o lleidaHubObs) effectiveMaxAge() time.Duration {
	if o.maxAge > lleidaObsMaxAge {
		return o.maxAge
	}
	return lleidaObsMaxAge
}

func lleidaObsRecordAndPrune(stopID string, at time.Time, arrs []lleidaArrival, now time.Time, maxAge time.Duration) map[string]lleidaHubObs {
	lleidaObsState.mu.Lock()
	defer lleidaObsState.mu.Unlock()
	lleidaObsState.byStp[stopID] = lleidaHubObs{stopID: stopID, at: at, arrivals: arrs, maxAge: maxAge}
	for k, o := range lleidaObsState.byStp {
		if now.Sub(o.at) > o.effectiveMaxAge() {
			delete(lleidaObsState.byStp, k)
		}
	}
	obsCopy := make(map[string]lleidaHubObs, len(lleidaObsState.byStp))
	for k, o := range lleidaObsState.byStp {
		obsCopy[k] = o
	}
	return obsCopy
}

// estimatedBusRecord caches a prebuilt estimated bus *Obj alongside its
// original observation timestamp, base next-stop ETA at observation time, and
// agency maxAge so concurrent readers can age predictionAgeSec and
// nextStopEtaSec and drop expired/elapsed vehicles at read time without
// mutating the shared *Obj.
type estimatedBusRecord struct {
	base           *Obj
	obsAt          time.Time
	baseEtaSec     float64
	hasEta         bool
	maxAge         time.Duration
	lat            float64
	lon            float64
	isLiveGps      bool
	predAgeIdx     int
	nextStopEtaIdx int
}

func newEstimatedBusRecord(base *Obj, obsAt time.Time, baseEtaSec float64, hasEta bool, maxAge time.Duration) estimatedBusRecord {
	rec := estimatedBusRecord{
		base:           base,
		obsAt:          obsAt,
		baseEtaSec:     baseEtaSec,
		hasEta:         hasEta,
		maxAge:         maxAge,
		predAgeIdx:     -1,
		nextStopEtaIdx: -1,
	}
	if base != nil {
		rec.lat = base.Num("lat")
		rec.lon = base.Num("lon")
		rec.isLiveGps = truthy(base.Get("isRealTime")) && !truthy(base.Get("isEstimated"))
		rec.predAgeIdx = base.find("predictionAgeSec")
		rec.nextStopEtaIdx = base.find("nextStopEtaSec")
		if !hasEta && rec.nextStopEtaIdx >= 0 {
			if v, ok := base.kvs[rec.nextStopEtaIdx].v.(float64); ok {
				rec.baseEtaSec = v
				rec.hasEta = true
			}
		}
	}
	return rec
}

func (rec *estimatedBusRecord) evalFreshness(now time.Time) (ageSec, remSec float64, ok bool) {
	if rec == nil || rec.base == nil {
		return 0, 0, false
	}
	var age time.Duration
	if !rec.obsAt.IsZero() {
		age = now.Sub(rec.obsAt)
		if age < 0 {
			age = 0
		}
		if rec.maxAge > 0 && age > rec.maxAge {
			return 0, 0, false
		}
	}
	ageSec = age.Seconds()
	if rec.hasEta {
		remSec = rec.baseEtaSec - ageSec
		if remSec < estimatedBusElapsedGraceSec {
			return 0, 0, false
		}
		if remSec < 0 {
			remSec = 0
		}
	}
	return ageSec, remSec, true
}

// toJSON evaluates rec at now and returns a shallow-copied *Obj with updated
// predictionAgeSec and clamped nextStopEtaSec, or nil when expired/elapsed.
func (rec *estimatedBusRecord) toJSON(now time.Time) *Obj {
	ageSec, remSec, ok := rec.evalFreshness(now)
	if !ok {
		return nil
	}
	kvs := make([]objKV, len(rec.base.kvs))
	copy(kvs, rec.base.kvs)
	out := &Obj{kvs: kvs, nIdx: rec.base.nIdx}
	roundedAge := jsRound(ageSec)
	if rec.predAgeIdx >= 0 {
		out.kvs[rec.predAgeIdx].v = roundedAge
	} else {
		out.Set("predictionAgeSec", roundedAge)
	}
	if rec.hasEta {
		roundedEta := jsRound(remSec)
		if rec.nextStopEtaIdx >= 0 {
			out.kvs[rec.nextStopEtaIdx].v = roundedEta
		} else {
			out.Set("nextStopEtaSec", roundedEta)
		}
	}
	return out
}

func materializeEstimatedBusRecords(records []estimatedBusRecord, now time.Time, box *trainBox) []any {
	var out []any
	for i := range records {
		rec := &records[i]
		if box != nil && !box.has(rec.lat, rec.lon) {
			continue
		}
		o := rec.toJSON(now)
		if o == nil {
			continue
		}
		if out == nil {
			out = make([]any, 0, len(records)-i)
		}
		out = append(out, o)
	}
	return out
}

func countEstimatedBusRecords(records []estimatedBusRecord, now time.Time, box *trainBox) feedVehicleCounts {
	var c feedVehicleCounts
	for i := range records {
		rec := &records[i]
		if box != nil && !box.has(rec.lat, rec.lon) {
			continue
		}
		if _, _, ok := rec.evalFreshness(now); !ok {
			continue
		}
		c.Total++
		if rec.isLiveGps {
			c.LiveGps++
		} else {
			c.Estimated++
		}
	}
	return c
}

type movEstCandidate struct {
	lineID   int
	line     movLine
	rt       movRoute
	pt       movPoint
	km       float64
	dirID    int
	lineCode string
	lat      float64 // rounded to 1e-6 to match movVehicleJSON
	lon      float64 // rounded to 1e-6 to match movVehicleJSON
	bearing  float64
}

// movEstimateWalk runs the core Moventis stop-prediction estimation and passes
// each active estimated bus candidate to fn without formatting *Obj JSON or
// computing schedule delays.
func movEstimateWalk(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time, fn func(c *movEstCandidate)) {
	if s == nil {
		return
	}
	for _, id := range lineIDs {
		line := s.Lines[id]
		routes := s.Routes[id]
		for _, rt := range routes {
			pts := movRoutePoints(rt, preds, now)
			if len(pts) == 0 {
				continue
			}
			v := movRouteSpeed(pts)
			dirID := movDirectionOf(routes, rt.Trayecto)
			code := line.Code
			if code == "" {
				code = numToString(float64(rt.LineID))
			}
			var prev *movPoint
			for i := range pts {
				pt := &pts[i]
				dropTol := movDropSec
				if prev != nil {
					dropTol = math.Max(movDropSec, math.Abs(pt.age-prev.age)*0.15)
				}
				if prev == nil || pt.t < prev.t-dropTol {
					km := pt.stop.Km - pt.t/3600*v
					if prev == nil {
						if km < rt.Stops[0].Km-movMaxApproachKm {
							prev = pt
							continue // not on the route yet (not departed)
						}
						km = math.Max(km, rt.Stops[0].Km)
					} else {
						km = math.Min(math.Max(km, prev.stop.Km), pt.stop.Km)
					}
					lat, lon, bearing := movAt(rt, km)
					cand := movEstCandidate{
						lineID:   id,
						line:     line,
						rt:       rt,
						pt:       *pt,
						km:       km,
						dirID:    dirID,
						lineCode: code,
						lat:      jsRound(lat*1e6) / 1e6,
						lon:      jsRound(lon*1e6) / 1e6,
						bearing:  bearing,
					}
					fn(&cand)
				}
				prev = pt
			}
		}
	}
}

// movEstimate is the estimated buses of the followed lines at now.
func movEstimate(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time) []any {
	out := []any{}
	movEstimateWalk(s, lineIDs, preds, now, func(c *movEstCandidate) {
		b := movVehicleJSON(s, c.line, c.rt, &c.pt, c.km, now)
		b.Set("directionId", numToString(float64(c.dirID)))
		out = append(out, b)
	})
	return out
}

// movRoutePoints is the route's sampled stops with a usable prediction, in
// route order, each with the countdown of its next tracked bus at now.
func movRoutePoints(rt movRoute, preds map[[3]int]movPrediction, now time.Time) []movPoint {
	var pts []movPoint
	for _, st := range rt.Stops {
		pr, ok := preds[[3]int{rt.LineID, rt.Trayecto, st.ID}]
		if !ok {
			continue
		}
		age := now.Sub(pr.At).Seconds()
		if age > movObsMaxAge.Seconds() || age < -5 {
			continue
		}
		t := math.NaN()
		for _, e := range pr.EtaSec {
			if left := e - age; left >= -movPassedTolSec {
				t = math.Max(left, 0)
				break
			}
		}
		if math.IsNaN(t) {
			continue
		}
		pts = append(pts, movPoint{stop: st, t: t, age: age})
	}
	return pts
}

// movRouteSpeed is the route's bus speed (km/h) from consecutive sampled
// stops whose countdowns grow (the same bus reaching one after the other):
// the median of plausible values, else movDefaultSpeedKmh.
func movRouteSpeed(pts []movPoint) float64 {
	var vs []float64
	for i := 1; i < len(pts); i++ {
		dt := pts[i].t - pts[i-1].t
		dkm := pts[i].stop.Km - pts[i-1].stop.Km
		if dt > 30 && dkm > 0.2 {
			if v := dkm / (dt / 3600); v >= 8 && v <= 70 {
				vs = append(vs, v)
			}
		}
	}
	if len(vs) == 0 {
		return movDefaultSpeedKmh
	}
	sort.Float64s(vs)
	return vs[len(vs)/2]
}

// movAt is the position at km along the route (between its stops) and the
// heading there: on the Generalitat road shape when one fits the route,
// else on the straight line between the two stops.
func movAt(rt movRoute, km float64) (lat, lon, bearing float64) {
	st := rt.Stops
	if len(st) == 0 {
		return 0, 0, 0
	}
	for i := 1; i < len(st); i++ {
		a, b := st[i-1], st[i]
		if km <= b.Km || i == len(st)-1 {
			f := 0.0
			if b.Km > a.Km {
				f = math.Min(math.Max((km-a.Km)/(b.Km-a.Km), 0), 1)
			}
			if len(rt.Shape) >= 2 && len(rt.ShapeCum) == len(rt.Shape) && len(rt.ShapeAlong) == len(st) {
				// Along the road: the same share of the way between the two
				// stops, measured on the Generalitat shape.
				m := rt.ShapeAlong[i-1] + f*(rt.ShapeAlong[i]-rt.ShapeAlong[i-1])
				return movShapeAt(rt.Shape, rt.ShapeCum, m)
			}
			lat = a.Lat + (b.Lat-a.Lat)*f
			lon = a.Lon + (b.Lon-a.Lon)*f
			y := math.Sin((b.Lon-a.Lon)*math.Pi/180) * math.Cos(b.Lat*math.Pi/180)
			x := math.Cos(a.Lat*math.Pi/180)*math.Sin(b.Lat*math.Pi/180) - math.Sin(a.Lat*math.Pi/180)*math.Cos(b.Lat*math.Pi/180)*math.Cos((b.Lon-a.Lon)*math.Pi/180)
			bearing = math.Mod(math.Atan2(y, x)*180/math.Pi+360, 360)
			return
		}
	}
	return st[0].Lat, st[0].Lon, 0
}

func movVehicleJSON(s *movStatic, line movLine, rt movRoute, pt *movPoint, km float64, now time.Time) *Obj {
	lat, lon, bearing := movAt(rt, km)
	code := line.Code
	if code == "" {
		code = numToString(float64(rt.LineID))
	}
	var totalProgress any = nil
	var fromSeq any = nil
	if len(rt.Stops) >= 2 {
		endKm := rt.Stops[len(rt.Stops)-1].Km
		if endKm > rt.Stops[0].Km {
			pct := math.Round((km - rt.Stops[0].Km) / (endKm - rt.Stops[0].Km) * 100)
			totalProgress = math.Max(0, math.Min(100, pct))
		}
		for i, st := range rt.Stops {
			if st.ID == pt.stop.ID {
				seq := i
				if seq < 1 {
					seq = 1
				}
				fromSeq = float64(seq)
				break
			}
		}
	}
	var delayMins any = nil
	delayStatus := "unknown"
	delayBadge := "Sense dada de retard"
	delayFormatted := "Sense dada de retard"
	var delaySource any = nil
	if s != nil {
		dirStr := numToString(float64(movDirectionOf(s.Routes[rt.LineID], rt.Trayecto)))
		expected := now.Add(time.Duration(math.Max(0, pt.t)) * time.Second)
		if _, hasMatch, _, _, dMins, dStatus, dBadge, dSrc := movEstimateDelay(movLive.Load(), rt.LineID, pt.stop.ID, dirStr, s.Routes[rt.LineID], expected, now, nil); hasMatch && dMins != nil {
			delayMins = dMins
			delayStatus = dStatus
			delayBadge = dBadge
			delayFormatted = movFormatDelayText(dStatus, dMins)
			delaySource = strOrNil(dSrc)
		}
	}
	return O(
		"id", "EST_MOV_"+numToString(float64(rt.LineID))+"_"+numToString(float64(rt.Trayecto))+"_"+numToString(float64(pt.stop.ID)),
		"agencyId", movAgencyID,
		"mode", "bus",
		"lineId", float64(rt.LineID),
		"lineCode", code,
		"lineRef", movAgencyID+":"+code,
		"lineName", strOrNil(line.Name),
		"color", strOrNil(line.Color),
		"textColor", strOrNil(line.TextColor),
		"direction", numToString(float64(rt.Trayecto)),
		"destination", strOrNil(rt.Dest),
		"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
		"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
		"bearing", jsRound(bearing),
		"compass", getCompassDirection(bearing),
		"totalProgress", totalProgress,
		"fromSeq", fromSeq,
		"currentStopSeq", fromSeq,
		"stopName", strOrNil(pt.stop.Name),
		"nextStopEtaSec", jsRound(pt.t),
		"currentStatus", "IN_TRANSIT_TO",
		// The position is estimated from the operator's tracked arrival
		// predictions; it was not observed.
		"isEstimated", true,
		"isRealTime", false,
		"isTheoretical", false,
		"positionSource", "stop_predictions",
		"predictionAgeSec", jsRound(pt.age),
		"delayMins", delayMins,
		"delayMinutes", delayMins,
		"delayStatus", delayStatus,
		"delayBadgeText", delayBadge,
		"delayFormatted", delayFormatted,
		"delaySource", delaySource,
		"stale", false,
	)
}

// movErrText is an error without the URL net/http puts in it.
func movErrText(err error) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue != nil && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}

// hMoventis serves /api/moventis: the followed Moventis lines, live regional
// and metropolitan buses (Moventis + AMB GPS + Sagalés GPS, optionally filtered
// to ?bbox=minLat,minLon,maxLat,maxLon) and the Moventis poller's state. When
// ?includeVehicles=false is set, regional map fleets are skipped, vehicles is
// returned empty, and vehicleCount + vehicleCountsByLine report active tracked
// Moventis buses. No lock, no database: it reads the pollers' published snapshots.
func (s *Server) hMoventis(q *xreq, res *xres) error {
	p := movLive.Load()
	box := parseTrainBox(qvStr(q, "bbox"))
	includeVehicles := qvStr(q, "includeVehicles") != "false"
	now := time.Now()
	var extraBuses []any
	if includeVehicles {
		extraBuses = ambCatalogVehicles(now, box)
		extraBuses = append(extraBuses, sagalesAllVehicles(now, box)...)
		extraBuses = append(extraBuses, gironaAllVehicles(now, box)...)
		extraBuses = append(extraBuses, lleidaAllVehicles(now, box)...)
		extraBuses = append(extraBuses, movNapAllVehicles(now, box)...)
		extraBuses = append(extraBuses, reusAllVehicles(now, box)...)
	}
	if p == nil && len(extraBuses) == 0 && ambVehLive.Load() == nil && sagalesLive.Load() == nil && gironaFleetLive.Load() == nil && lleidaFleetLive.Load() == nil && movNapFleetLive.Load() == nil && reusFleetLive.Load() == nil {
		disabled := O("success", true, "enabled", false, "lines", []any{}, "vehicles", []any{})
		if !includeVehicles {
			disabled.Set("vehicleCount", 0.0)
			disabled.Set("vehicleCountsByLine", O())
		}
		res.json(disabled)
		return nil
	}
	var snap *movSnapshot
	if p != nil {
		snap = p.snap.Load()
	}
	lines := []any{}
	vehicles := []any{}
	vehicleCount := 0
	liveGpsCount := 0
	var countsByLine map[string]int
	if !includeVehicles {
		countsByLine = map[string]int{}
	}
	status := O("requests", 0.0)
	if snap != nil && snap.Static != nil {
		if includeVehicles {
			for _, v := range movVehiclesWithAMB(snap.Static, snap.Lines, snap.Preds, now) {
				o, _ := v.(*Obj)
				if box != nil && o != nil && !box.has(o.Num("lat"), o.Num("lon")) {
					continue
				}
				vehicles = append(vehicles, v)
			}
		} else {
			summary := movVehiclesWithAMBSummary(snap.Static, snap.Lines, snap.Preds, now, box, countsByLine)
			vehicleCount = summary.Total
			liveGpsCount = summary.LiveGps
		}
	}
	if includeVehicles {
		vehicles = append(vehicles, extraBuses...)
	}
	if snap != nil {
		for _, id := range snap.Lines {
			if snap.Static == nil {
				break
			}
			l := snap.Static.Lines[id]
			routes := []any{}
			for _, rt := range snap.Static.Routes[id] {
				routes = append(routes, O("trayecto", float64(rt.Trayecto), "desc", rt.Desc, "dest", rt.Dest, "stops", float64(len(rt.Stops))))
			}
			lines = append(lines, O("id", float64(id), "code", strOrNil(l.Code), "name", strOrNil(l.Name), "color", strOrNil(l.Color),
				"textColor", strOrNil(l.TextColor), "lineRef", movAgencyID+":"+l.Code, "routes", routes))
		}
		// The live counters (a short lock on the poller, no database).
		p.mu.Lock()
		st, until, bo := p.stats, p.until, p.backoff
		p.mu.Unlock()
		backoff := 0.0
		if until.After(now) && bo > 0 {
			backoff = math.Round(until.Sub(now).Seconds())
		}
		var lastOK any
		if !st.LastOK.IsZero() {
			lastOK = float64(st.LastOK.UnixMilli())
		}
		status = O("requests", float64(st.Requests), "throttled", float64(st.Throttled), "errors", float64(st.Errors),
			"lastOkAt", lastOK, "lastError", strOrNil(st.LastError), "backoffSec", backoff,
			"sampledStops", float64(st.SampledStops), "askedStops", float64(st.AskedStops), "skippedStops", float64(st.SkippedStops),
			"lastCycleSec", st.LastCycleSec,
			"requestGapSec", movMinGap.Seconds(), "staticAt", movStaticAt(snap.Static))
	}
	hours := clampHours(qv(q, "hours"), 24, 168)
	var delaysObj any
	if p != nil && p.delays != nil && qvStr(q, "includeDelays") != "false" {
		var st *movStatic
		if snap != nil {
			st = snap.Static
		}
		delaysObj = cachedMovDelayReport(p.delays, hours, now, st)
	}
	positionsEstimated := liveGpsCount == 0
	if includeVehicles {
		positionsEstimated = !anyMeasured(vehicles)
	}
	payload := O("success", true, "enabled", true, "agencyId", movAgencyID, "mode", "bus",
		"attribution", movAttributionText(),
		"bbox", boxJSON(box),
		"positionsEstimated", positionsEstimated, "lines", lines, "vehicles", vehicles, "status", status, "delays", delaysObj)
	if !includeVehicles {
		countsObj := O()
		emitted := map[string]bool{}
		if snap != nil && snap.Static != nil {
			for _, id := range snap.Lines {
				code := snap.Static.Lines[id].Code
				if code != "" && countsByLine[code] > 0 && !emitted[code] {
					countsObj.Set(code, float64(countsByLine[code]))
					emitted[code] = true
				}
			}
		}
		var extraCodes []string
		for code := range countsByLine {
			if !emitted[code] {
				extraCodes = append(extraCodes, code)
			}
		}
		sort.Strings(extraCodes)
		for _, code := range extraCodes {
			countsObj.Set(code, float64(countsByLine[code]))
		}
		payload.Set("vehicleCount", float64(vehicleCount))
		payload.Set("vehicleCountsByLine", countsObj)
	}
	res.json(payload)
	return nil
}

func movStaticAt(s *movStatic) any {
	if s == nil {
		return nil
	}
	return float64(s.FetchedAt.UnixMilli())
}

type movDelayReportCacheEnt struct {
	at   time.Time
	data any
}

var (
	movDelayReportCacheMu sync.Mutex
	movDelayReportCache   = map[float64]movDelayReportCacheEnt{}
)

func cachedMovDelayReport(t *movDelayTracker, hours float64, now time.Time, st *movStatic) any {
	movDelayReportCacheMu.Lock()
	if ent, ok := movDelayReportCache[hours]; ok && now.Sub(ent.at) < 60*time.Second {
		movDelayReportCacheMu.Unlock()
		return ent.data
	}
	movDelayReportCacheMu.Unlock()
	data := t.reportWithStatic(hours, now, st)
	movDelayReportCacheMu.Lock()
	movDelayReportCache[hours] = movDelayReportCacheEnt{at: now, data: data}
	movDelayReportCacheMu.Unlock()
	return data
}
