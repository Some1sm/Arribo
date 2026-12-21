package main

// Worker health payload, memory reporting, and DB_REQUEST RPC routing.

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var processBornWorker = time.Now()

func (k *Worker) pongPayload() *Obj {
	vehicles := k.w.fr.getAllVehicles()
	last := 0.0
	for _, raw := range vehicles {
		v, _ := raw.(*Obj)
		x := 0.0
		if v != nil {
			x = jsNumber(v.Get("observedAt"))
			if !truthyNum(x) {
				x = jsNumber(v.Get("timestamp"))
			}
			if !truthyNum(x) {
				x = nan
				if ms, ok := parseDateJS(jsString(v.Get("recordedAt"))); ok {
					x = float64(ms)
				}
			}
			if !truthyNum(x) {
				x = 0
			}
		}
		if x > last {
			last = x
		}
	}
	var lastObs any = nil
	if last != 0 {
		lastObs = last
	}
	return O(
		"timestamp", float64(nowMs()),
		"pid", float64(os.Getpid()),
		"memory", memoryUsage(),
		"uptime", time.Since(k.born).Seconds(),
		"activeVehicles", float64(len(vehicles)),
		"upstream", k.w.siri.getUpstreamStatus(),
		"noticesUpdatedAt", or(k.daemon.noticesUpdatedAt, nil),
		"upstreamCanary", or(k.daemon.upstreamCanary, nil),
		"fleetAnomaly", or(k.daemon.fleetAnomaly, nil),
		"scheduleDrift", or(k.daemon.scheduleDrift, nil),
		"lastObservationAt", lastObs,
	)
}

func truthyNum(x float64) bool { return x != 0 && !math.IsNaN(x) }

// memoryUsage has the shape of process.memoryUsage().
func memoryUsage() *Obj {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss := float64(ms.Sys)
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			if pages, err := strconv.ParseFloat(f[1], 64); err == nil {
				rss = pages * float64(os.Getpagesize())
			}
		}
	}
	return O(
		"rss", rss,
		"heapTotal", float64(ms.HeapSys),
		"heapUsed", float64(ms.HeapAlloc),
		"external", 0.0,
		"arrayBuffers", 0.0,
	)
}

func isReadOnlyDbOp(op string) bool {
	switch op {
	case "getVehicleTrail", "getLineDelayStats", "getJournalismReport", "getMonthlyReport",
		"exportDelayLogsCsv", "exportStopVisitsCsv", "getDelayIncidents", "inspectDelayIncident",
		"getRailLineStats", "getNetworkReport", "getRailHistory", "getOperatorLineReport",
		"getRailDepartures", "getOperatorReport", "getGpsGapHotspots", "getGpsGapPasses",
		"getGpsGapPaths", "getGtfsFeedHealth":
		return true
	}
	return false
}

func (k *Worker) executeDbOperation(ctx context.Context, op string, rawArgs any) (res any, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Worker] %s failed: %v", op, r)
			err = errors.New(jsString(r))
		}
	}()
	args, _ := rawArgs.(*Obj)
	if args == nil {
		args = O()
	}
	db := k.db
	siri := k.w.siri
	switch op {
	case "getVehicleTrail":
		vid := args.Get("vehicleId")
		mins := jsNumber(coalesce(args.Get("minutesBack"), 60.0))
		k.w.await(func() { res = db.getVehicleTrail(vid, mins) })
		return res, nil
	case "getLineDelayStats":
		lc := args.Get("lineCode")
		hrs := coalesce(args.Get("hours"), 24.0)
		lid := args.Get("lineId")
		k.w.await(func() { res = db.getLineDelayStats(lc, hrs, lid) })
		return res, nil
	case "getMataroAvisos":
		avisos := k.w.tracker.fetchAvisos()
		return O("avisos", avisos, "timestamp", k.w.tracker.avisosCacheTime), nil
	case "getMataroLiveVehicles":
		siri.lastError = nil
		r, err := siri.getLiveVehicles(jsString(or(args.Get("lineRef"), "")))
		if err != nil {
			return nil, err
		}
		if truthy(siri.lastError) {
			return nil, errors.New("SIRI " + jsString(siri.lastError))
		}
		return derefList(r), nil
	case "getMataroStopArrivals":
		siri.lastError = nil
		r, err := siri.getStopArrivalsOpt(jsString(or(args.Get("stopId"), "")), jsString(or(args.Get("lineRef"), "")), truthy(args.Get("bypassCache")), false)
		if err != nil {
			return nil, err
		}
		if truthy(siri.lastError) {
			return nil, errors.New("SIRI " + jsString(siri.lastError))
		}
		return derefList(r), nil
	case "getJournalismReport":
		hrs := args.Get("hours")
		cat := k.catalogArg(args)
		k.w.await(func() { res = db.getJournalismReport(hrs, cat) })
		return res, nil
	case "getMonthlyReport":
		month := args.Get("month")
		cat := k.catalogArg(args)
		k.w.await(func() { res = db.getMonthlyReport(month, cat) })
		return res, nil
	case "exportDelayLogsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res = db.exportDelayLogsCsv(hrs, page, pageSize, raw) })
		return res, nil
	case "exportStopVisitsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res = db.exportStopVisitsCsv(hrs, page, pageSize, raw) })
		return res, nil
	case "getDelayIncidents":
		k.w.await(func() { res = db.getDelayIncidents(args) })
		return res, nil
	case "inspectDelayIncident":
		k.w.await(func() { res = db.inspectDelayIncident(args) })
		return res, nil
	case "getRailLineStats":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		var st *Obj
		k.w.await(func() { st, err = db.getRailLineStats(agencyID, line, hrs) })
		if st == nil {
			return nil, err // an untyped nil: the answer is null
		}
		return st, err
	case "getNetworkReport":
		hrs := jsNumber(args.Get("hours"))
		k.w.await(func() {
			res, err = db.getNetworkReport(hrs, gtfsRtFeedStats(), k.railScheduledHours(ctx, hrs))
		})
		return res, err
	case "getRailHistory":
		agencyID, line, days := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("days"))
		k.w.await(func() { res, err = db.getRailHistory(agencyID, line, days) })
		return res, err
	case "getOperatorLineReport":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		k.w.await(func() { res, err = db.getOperatorLineReport(agencyID, line, hrs) })
		return res, err
	case "planRail":
		return k.railPlanOp(ctx, args)
	case "getRailDepartures":
		k.w.await(func() { res, err = k.railDeparturesOp(ctx, args) })
		return res, err
	case "getOperatorReport":
		hrs := jsNumber(args.Get("hours"))
		td := jsNumber(args.Get("trendDays"))
		k.w.await(func() {
			var rep *Obj
			rep, err = db.getOperatorReport(hrs, gtfsRtFeedStats())
			if err != nil || rep == nil {
				res = rep
				return
			}
			if td > 0 {
				for _, raw := range rep.Arr("operators") {
					op, ok := raw.(*Obj)
					if !ok || op == nil || op.Str("tier") == "timetable" || op.Get("hasHistory") == false {
						continue
					}
					id := op.Str("id")
					if hist, herr := db.getRailHistory(id, "", td); herr == nil && hist != nil {
						hist.Set("name", op.Get("name"))
						hist.Set("shortName", op.Get("shortName"))
						op.Set("trend", hist)
					}
				}
			}
			res = rep
		})
		return res, err
	case "getGpsGapHotspots":
		opts := gapOpts{days: args.Get("days"), lineCode: args.Get("lineCode"),
			vehicleID: args.Get("vehicleId"), hide: args.Get("hide"), now: float64(nowMs()), agency: jsString(or(args.Get("agency"), ""))}
		k.w.await(func() { res = db.getGpsGapHotspots(opts) })
		return res, nil
	case "getGpsGapPasses":
		ids, days := args.Get("ids"), args.Get("days")
		now := float64(nowMs())
		k.w.await(func() { res = db.getGpsGapPasses(ids, days, now) })
		return res, nil
	case "getGpsGapPaths":
		return k.gpsGapPaths(args.Get("ids"))
	case "getGtfsFeedHealth":
		ttPool := k.railTT
		if ttPool == nil {
			ttPool = &sharedRailTT
		}
		now := time.Now()
		if ms := jsNumber(args.Get("nowMs")); isFinite(ms) && ms > 0 {
			now = time.UnixMilli(int64(ms))
		}
		k.w.await(func() {
			if err = ctx.Err(); err != nil {
				return
			}
			list := gtfsFeedHealthListFrom(ctx, ttPool, now)
			if err = ctx.Err(); err != nil {
				return
			}
			res = list
		})
		return res, err
	case "generateReport":
		var catalog any
		if l, ok := args.Get("allLinesCatalog").([]any); ok {
			catalog = l
		} else {
			catalog = k.registry.getAllLines()
		}
		return k.reports.generateAndSaveReport(args.Get("hours"), catalog)
	case "checkScheduleDrift":
		return k.daemon.checkScheduleDriftCtx(ctx), nil
	}
	return nil, errors.New("Unknown DB operation: " + op)
}

func derefList(p *[]any) any {
	if p == nil {
		return nil
	}
	return *p
}

func (k *Worker) catalogArg(args *Obj) any {
	if c := args.Get("allLinesCatalog"); truthy(c) {
		return c
	}
	return k.registry.getAllLines()
}

// gapNorm is gapPath.js's norm(): {lat, lon} or {Latitude, Longitude}.
func gapNorm(c any) LatLon {
	o, _ := c.(*Obj)
	if o == nil {
		// Number(undefined.lat) throws in the source; a route point is
		// always an object.
		return LatLon{nan, nan}
	}
	lat := o.Get("lat")
	if isUndef(lat) {
		lat = o.Get("Latitude")
	}
	lon := o.Get("lon")
	if isUndef(lon) {
		lon = o.Get("Longitude")
	}
	return LatLon{jsNumber(lat), jsNumber(lon)}
}

func (k *Worker) gpsGapPaths(ids any) ([]any, error) {
	var gaps []*Obj
	var err error
	k.w.await(func() {
		gaps, err = k.db.getGpsGapsByIds(ids)
	})
	if err != nil {
		return nil, err
	}
	routesByCode := make(map[string][]*Obj, len(gaps))
	for _, g := range gaps {
		code := reLeadingUpperL.ReplaceAllString(jsString(g.Get("lineCode")), "")
		if _, ok := routesByCode[code]; !ok {
			routesByCode[code] = k.w.tracker.routes(code)
		}
	}
	var out []any
	k.w.await(func() {
		out = make([]any, 0, len(gaps))
		for _, g := range gaps {
			routes := routesByCode[reLeadingUpperL.ReplaceAllString(jsString(g.Get("lineCode")), "")]
			pref := jsNumber(g.Get("direction"))
			if !truthyNum(pref) {
				pref = 0
			}
			order := []float64{pref}
			for i := range routes {
				if float64(i) != pref {
					order = append(order, float64(i))
				}
			}
			lost := LatLon{g.Num("lostLat"), g.Num("lostLon")}
			reg := LatLon{g.Num("regainedLat"), g.Num("regainedLon")}
			found := false
			for _, i := range order {
				var coords []LatLon
				if i >= 0 && i == math.Trunc(i) && int(i) < len(routes) && routes[int(i)] != nil {
					raw, _ := routes[int(i)].Get("coords").([]any)
					coords = make([]LatLon, len(raw))
					for j, c := range raw {
						coords[j] = gapNorm(c)
					}
				}
				path, length, ok := gapPathCompute(coords, lost, reg, g.Num("gapSec"))
				if ok {
					out = append(out, O("id", g.Get("id"), "lineCode", g.Get("lineCode"), "vehicleId", g.Get("vehicleId"),
						"lostTs", g.Get("lostTs"), "gapSec", g.Get("gapSec"), "lengthM", length, "path", path))
					found = true
					break
				}
			}
			if !found {
				out = append(out, O("id", g.Get("id"), "lineCode", g.Get("lineCode"), "vehicleId", g.Get("vehicleId"),
					"lostTs", g.Get("lostTs"), "gapSec", g.Get("gapSec"), "lengthM", nil, "path", nil))
			}
		}
	})
	return out, nil
}
