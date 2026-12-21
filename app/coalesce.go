package main

import (
	"context"
	"math"
	"sync"
	"time"
)

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// getNetworkVehiclesSnapshot serves or builds the precompressed
// /api/network/vehicles snapshot with waiter reference counting and orphaned
// flight cancellation so disconnected clients return immediately without
// aborting a shared flight still awaited by another caller.
func (s *Server) getNetworkVehiclesSnapshot(ctx context.Context) (*netVehiclesSnapshot, error) {
	ctx = nonNilContext(ctx)
	if snap := s.netVehiclesSnap; snap != nil && time.Since(snap.at) < netVehiclesCacheTTL {
		return snap, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f := s.netVehiclesFlight
	if f == nil {
		flightCtx, cancel := context.WithCancel(context.Background())
		f = &netVehiclesFlight{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		s.netVehiclesFlight = f
		s.w.spawn(func() {
			defer func() {
				cancel()
				if s.netVehiclesFlight == f {
					s.netVehiclesFlight = nil
				}
				close(f.done)
			}()

			type lineTarget struct {
				id   string
				code any
				res  *lineResolution
			}
			var targets []lineTarget
			resolveErr := tryJS(func() {
				for _, x := range s.registry.getAllLines() {
					l, _ := x.(*Obj)
					if l == nil {
						continue
					}
					id := jsString(l.Get("id"))
					r, rerr := s.registry.getTrackerForLine(id)
					if rerr != nil || r == nil || r.Tracker == nil {
						continue
					}
					targets = append(targets, lineTarget{
						id:   id,
						code: or(l.Get("code"), id),
						res:  r,
					})
				}
			})
			if resolveErr != nil {
				f.err = resolveErr
				return
			}

			slots := make([]any, len(targets))
			slotErrs := make([]error, len(targets))
			if len(targets) > 0 {
				var wg sync.WaitGroup
				wg.Add(len(targets))
				for i, target := range targets {
					i, target := i, target
					s.w.spawn(func() {
						defer wg.Done()
						slotErrs[i] = tryJS(func() {
							buses := []any{}
							if summary := target.res.Tracker.getFleetSummaryContext(flightCtx, target.res.LineID, "both", nil); summary != nil && summary.activeBuses != nil {
								buses = mapStandardize(summary.activeBuses)
							}
							slots[i] = O("id", target.id, "code", target.code, "activeBuses", buses)
						})
					})
				}
				wgDone := make(chan struct{})
				go func() {
					wg.Wait()
					close(wgDone)
				}()
				s.w.await(func() {
					select {
					case <-wgDone:
					case <-flightCtx.Done():
					}
				})
			}

			if err := flightCtx.Err(); err != nil {
				f.err = err
				return
			}
			for _, serr := range slotErrs {
				if serr != nil {
					f.err = serr
					return
				}
			}

			body := O("success", true, "timestamp", float64(nowMs()), "lines", slots)
			var raw, gz []byte
			var eRaw, eGz string
			s.w.await(func() {
				raw = toJSON(body)
				gz = gzipBytes(raw)
				eRaw = weakETagBytes(raw)
				eGz = weakETagBytes(gz)
			})
			if err := flightCtx.Err(); err != nil {
				f.err = err
				return
			}

			snap := &netVehiclesSnapshot{
				at:      time.Now(),
				raw:     raw,
				gz:      gz,
				etagRaw: eRaw,
				etagGz:  eGz,
			}
			s.netVehiclesSnap = snap
			f.snap = snap
		})
	} else {
		f.waiters++
	}

	var canceled bool
	select {
	case <-f.done:
	default:
		s.w.await(func() {
			select {
			case <-f.done:
			case <-ctx.Done():
				canceled = true
			}
		})
	}
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if s.netVehiclesFlight == f {
				s.netVehiclesFlight = nil
			}
			f.cancel()
		}
		return nil, ctx.Err()
	}
	return f.snap, f.err
}

// getBucketedLineCacheContext centralizes 5-second bucketed caching,
// context-aware singleflight coalescing, revalidation, and 24-entry eviction
// for Mataró per-line views.
func (t *MataroTracker) getBucketedLineCacheContext(
	ctx context.Context,
	cache **JSMap,
	inflightMap *map[string]*inflight,
	lineID any,
	direction any,
	opts *Obj,
	computeBypass func(ctx context.Context, lineID any, direction any, opts *Obj) any,
	computeCached func(ctx context.Context, lID string, dirKey string) any,
) any {
	ctx = nonNilContext(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if isUndef(direction) {
		direction = "0"
	}
	direction, opts, notPlain := directionAsOptions(direction, opts)
	lID := t.normalizeLineId(lineID)
	if lID == "" {
		lID = "1"
	}
	if !mataroAgency.hasLine(lID) || notPlain || (opts != nil && opts.Len() > 0) {
		return computeBypass(ctx, lineID, direction, opts)
	}
	dirKey := "both"
	if direction != "both" {
		dirKey = numToString(parseIntOr(direction, 0))
	}
	if *cache == nil {
		*cache = newJSMap()
	}
	if *inflightMap == nil {
		*inflightMap = map[string]*inflight{}
	}
	now := float64(nowMs())
	nowSec := int64(math.Floor(now / 1000))
	bucket5 := nowSec / lineCacheBucketSec
	generation := t.lineCacheGen
	source := t.w.siri.cacheEntry("veh_" + lID)
	sourceFresh := source != nil && now-source.ts < t.w.siri.cacheTtlMs
	key := lID + "_" + dirKey
	if cv, ok := (*cache).Get(key); ok {
		c := cv.(*lineDetailsEntry)
		if sourceFresh && c.bucket/lineCacheBucketSec == bucket5 && c.source == source && c.generation == generation {
			return c.result
		}
	}
	inflightKey := key + "_" + numToString(float64(bucket5)) + "_" + numToString(float64(generation))
	pending := (*inflightMap)[inflightKey]
	if pending == nil || pending.source != source {
		flightCtx, cancel := context.WithCancel(context.Background())
		pending = &inflight{
			done:    make(chan struct{}),
			source:  source,
			waiters: 1,
			cancel:  cancel,
		}
		(*inflightMap)[inflightKey] = pending
		p := pending
		t.w.spawn(func() {
			defer func() {
				if r := recover(); r != nil {
					p.panicVal = r
				}
				cancel()
				if (*inflightMap)[inflightKey] == p {
					delete(*inflightMap, inflightKey)
				}
				close(p.done)
			}()
			result := computeCached(flightCtx, lID, dirKey)
			cur := t.w.siri.cacheEntry("veh_" + lID)
			if flightCtx.Err() == nil && result != nil && generation == t.lineCacheGen && bucket5 == lineCacheBucket5(float64(nowMs())) && cur != nil && (source == cur || !sourceFresh) {
				(*cache).Set(key, &lineDetailsEntry{result: result, source: cur, bucket: nowSec, generation: generation})
				if (*cache).Len() > 24 {
					(*cache).DeleteOldest()
				}
			}
			p.val = result
		})
	} else {
		pending.waiters++
	}
	p := pending
	var canceled bool
	select {
	case <-p.done:
	default:
		t.w.await(func() {
			select {
			case <-p.done:
			case <-ctx.Done():
				canceled = true
			}
		})
	}
	p.waiters--
	if canceled {
		if p.waiters == 0 {
			if (*inflightMap)[inflightKey] == p {
				delete(*inflightMap, inflightKey)
			}
			p.cancel()
		}
		return nil
	}
	if p.panicVal != nil {
		panic(p.panicVal)
	}
	return p.val
}

// waitSiriFlight waits for an existing siriFlight with waiter refcounting and
// cancels the flight when the last waiter disconnects.
func (c *SiriClient) waitSiriFlight(ctx context.Context, key string, f *siriFlight) (*[]any, error) {
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.waiters++
	var canceled bool
	select {
	case <-f.done:
	default:
		c.w.await(func() {
			select {
			case <-f.done:
			case <-ctx.Done():
				canceled = true
			}
		})
	}
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if c.inflight[key] == f {
				delete(c.inflight, key)
			}
			if f.cancel != nil {
				f.cancel()
			}
		}
		return nil, ctx.Err()
	}
	if f.panicVal != nil {
		panic(f.panicVal)
	}
	return f.val, nil
}

// coalesceContext runs fn once per key while it is pending; joiners share the
// same flight and disconnected callers exit immediately without canceling the
// flight while other waiters remain.
func (c *SiriClient) coalesceContext(ctx context.Context, key string, fn func(flightCtx context.Context) *[]any) (*[]any, error) {
	ctx = nonNilContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f := c.inflight[key]; f != nil {
		return c.waitSiriFlight(ctx, key, f)
	}
	flightCtx, cancel := context.WithCancel(context.Background())
	f := &siriFlight{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  cancel,
	}
	c.inflight[key] = f
	c.w.spawn(func() {
		defer func() {
			if r := recover(); r != nil {
				f.panicVal = r
			}
			cancel()
			if c.inflight[key] == f {
				delete(c.inflight, key)
			}
			close(f.done)
		}()
		f.val = fn(flightCtx)
	})
	var canceled bool
	select {
	case <-f.done:
	default:
		c.w.await(func() {
			select {
			case <-f.done:
			case <-ctx.Done():
				canceled = true
			}
		})
	}
	f.waiters--
	if canceled {
		if f.waiters == 0 {
			if c.inflight[key] == f {
				delete(c.inflight, key)
			}
			f.cancel()
		}
		return nil, ctx.Err()
	}
	if f.panicVal != nil {
		panic(f.panicVal)
	}
	return f.val, nil
}

// fetchAvisosContext returns the cached notices, refreshing them when stale.
// Concurrent callers coalesce onto a single flight whose context cancels only
// when zero waiters remain.
func (t *MataroTracker) fetchAvisosContext(ctx context.Context) ([]any, error) {
	ctx = nonNilContext(ctx)
	if t.hasAvisos && float64(nowMs())-t.avisosCacheTime < t.avisosCacheTtlMs {
		return t.avisosCache, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inf := t.avisosInflight
	if inf == nil {
		flightCtx, cancel := context.WithCancel(context.Background())
		inf = &inflight{
			done:    make(chan struct{}),
			waiters: 1,
			cancel:  cancel,
		}
		t.avisosInflight = inf
		p := inf
		t.w.spawn(func() {
			defer func() {
				if r := recover(); r != nil {
					p.panicVal = r
				}
				cancel()
				if t.avisosInflight == p {
					t.avisosInflight = nil
				}
				close(p.done)
			}()
			var result []any
			if t.avisosRpcBackend == nil {
				result = t.fetchAvisosDirect()
			} else {
				previousGen := t.avisosGen
				var res *Obj
				var err error
				backend := t.avisosRpcBackend
				t.w.await(func() { res, err = backend(flightCtx) })
				if err == nil && res != nil && t.avisosGen == previousGen {
					t.syncAvisos(res.Get("avisos"), res.Num("timestamp"))
				}
				result = t.avisosList()
			}
			p.val = result
		})
	} else {
		inf.waiters++
	}
	var canceled bool
	select {
	case <-inf.done:
	default:
		t.w.await(func() {
			select {
			case <-inf.done:
			case <-ctx.Done():
				canceled = true
			}
		})
	}
	inf.waiters--
	if canceled {
		if inf.waiters == 0 {
			if t.avisosInflight == inf {
				t.avisosInflight = nil
			}
			inf.cancel()
		}
		return nil, ctx.Err()
	}
	if inf.panicVal != nil {
		panic(inf.panicVal)
	}
	v, _ := inf.val.([]any)
	return v, nil
}

// Backwards-compatible non-context wrappers for background loops and unit tests.

func (f *FlightRecorder) getVehicleTrail(vehicleID any) (any, error) {
	return f.getVehicleTrailContext(context.Background(), vehicleID)
}

func (f *FlightRecorder) getLineStats(lineCode, lineID any) any {
	return f.getLineStatsContext(context.Background(), lineCode, lineID)
}

func (f *FlightRecorder) getJournalismReport(hours, catalog any) (any, error) {
	return f.getJournalismReportContext(context.Background(), hours, catalog)
}

func (f *FlightRecorder) exportCsv(hours, page any, raw bool) (any, error) {
	return f.exportCsvContext(context.Background(), hours, page, raw)
}

func (f *FlightRecorder) exportVisitsCsv(hours, page any, raw bool) (any, error) {
	return f.exportVisitsCsvContext(context.Background(), hours, page, raw)
}

func (c *SiriClient) getLiveVehicles(lineRef string) (*[]any, error) {
	return c.getLiveVehiclesContext(context.Background(), lineRef)
}

func (c *SiriClient) getStopArrivals(stopID, lineRef string) ([]any, error) {
	return c.getStopArrivalsContext(context.Background(), stopID, lineRef)
}

func (c *SiriClient) getStopArrivalsOpt(stopID, lineRef string, bypassCache, direct bool) (*[]any, error) {
	return c.getStopArrivalsOptContext(context.Background(), stopID, lineRef, bypassCache, direct)
}

func (t *MataroTracker) getFleetSummary(lineID any, direction any, opts *Obj) *fleetSummaryResult {
	return t.getFleetSummaryContext(context.Background(), lineID, direction, opts)
}

func (t *MataroTracker) getLineDetails(lineID any, direction any, opts *Obj) *Obj {
	return t.getLineDetailsContext(context.Background(), lineID, direction, opts)
}

func (t *MataroTracker) getTargetStopETA(lineID, stopID, direction any, opts *Obj) *Obj {
	return t.getTargetStopETAContext(context.Background(), lineID, stopID, direction, opts)
}

func (t *MataroTracker) getStopDepartures(stopID, lineID, direction any, opts *Obj) *Obj {
	return t.getStopDeparturesContext(context.Background(), stopID, lineID, direction, opts)
}

func (t *MataroTracker) getDisruptions(lineID any) []any {
	d, _ := t.getDisruptionsContext(context.Background(), lineID)
	return d
}

func (t *MataroTracker) fetchAvisos() []any {
	v, _ := t.fetchAvisosContext(context.Background())
	return v
}

func (c *SiriClient) coalesce(key string, fn func() *[]any) *[]any {
	v, _ := c.coalesceContext(context.Background(), key, func(context.Context) *[]any { return fn() })
	return v
}

func (c *SiriClient) soapRoundTripContext(ctx context.Context, action, envelope string) (int, string, error) {
	var status int
	var body string
	var err error
	c.w.await(func() { status, body, err = c.callSoapContext(ctx, action, envelope) })
	return status, body, err
}

func (s *Server) runRailLineSchedule(reqCtx context.Context, info operatorInfo, op *rtCatalogOp, code, stopID string, now time.Time) *Obj {
	var data *Obj
	run := func() {
		ctx, cancel := context.WithTimeout(reqCtx, 6*time.Second)
		data = buildRailLineSchedule(ctx, info, op, code, stopID, now)
		cancel()
	}
	if s != nil && s.w != nil {
		s.w.await(run)
	} else {
		run()
	}
	return data
}

func (k *Worker) execMataroAvisos(ctx context.Context) (any, error) {
	avisos, err := k.w.tracker.fetchAvisosContext(ctx)
	if err != nil {
		return nil, err
	}
	return O("avisos", avisos, "timestamp", k.w.tracker.avisosCacheTime), nil
}
