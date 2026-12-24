package main

// What the history is asked, one word for each question.

import (
	"context"
	"errors"
	"log"
	"math"
	"time"
)

func (k *Worker) executeDbOperation(ctx context.Context, op string, rawArgs any) (res any, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	seen := historyDamageSeen.Load()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[Worker] %s failed: %v", op, r)
			err = errors.New(jsString(r))
		}
		res, err = k.db.answered(op, seen, res, err)
	}()
	args, _ := rawArgs.(*Obj)
	if args == nil {
		args = O()
	}
	db := k.db
	if needsHistory(op) && !db.ensureOpen() {
		return nil, errNoHistory
	}
	siri := k.w.siri
	switch op {
	case "getVehicleTrail":
		vid := args.Get("vehicleId")
		mins := jsNumber(coalesce(args.Get("minutesBack"), 60.0))
		k.w.await(func() { res, err = db.getVehicleTrailCtx(ctx, vid, mins) })
		return res, err
	case "getLineDelayStats":
		lc := args.Get("lineCode")
		hrs := coalesce(args.Get("hours"), 24.0)
		lid := args.Get("lineId")
		k.w.await(func() { res, err = db.getLineDelayStatsCtx(ctx, lc, hrs, lid) })
		return res, err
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
		k.w.await(func() { res, err = db.getJournalismReportCtx(ctx, hrs, cat) })
		return res, err
	case "getMonthlyReport":
		month := args.Get("month")
		cat := k.catalogArg(args)
		k.w.await(func() { res, err = db.getMonthlyReportCtx(ctx, month, cat) })
		return res, err
	case "exportDelayLogsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res, err = db.exportDelayLogsCsvCtx(ctx, hrs, page, pageSize, raw) })
		return res, err
	case "exportStopVisitsCsv":
		hrs, page, pageSize, raw := args.Get("hours"), args.Get("page"), args.Get("pageSize"), args.Get("raw")
		k.w.await(func() { res, err = db.exportStopVisitsCsvCtx(ctx, hrs, page, pageSize, raw) })
		return res, err
	case "getDelayIncidents":
		k.w.await(func() {
			if err = takeHeavyRead(ctx); err == nil {
				defer func() { <-heavyReads }()
				res, err = db.getDelayIncidentsCtx(ctx, args)
			}
		})
		return res, err
	case "inspectDelayIncident":
		k.w.await(func() { res, err = db.inspectDelayIncidentCtx(ctx, args) })
		return res, err
	case "getRailLineStats":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		var st *Obj
		k.w.await(func() { st, err = db.getRailLineStatsCtx(ctx, agencyID, line, hrs) })
		if st == nil {
			return nil, err // an untyped nil: the answer is null
		}
		return st, err
	case "getNetworkReport":
		hrs := jsNumber(args.Get("hours"))
		k.w.await(func() {
			res, err = db.getNetworkReportCtx(ctx, hrs, gtfsRtFeedStats(), k.railScheduledHours(ctx, hrs))
		})
		return res, err
	case "getRailHistory":
		agencyID, line, days := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("days"))
		k.w.await(func() { res, err = db.getRailHistoryCtx(ctx, agencyID, line, days) })
		return res, err
	case "getOperatorLineReport":
		agencyID, line, hrs := jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours"))
		k.w.await(func() { res, err = db.getOperatorLineReportCtx(ctx, agencyID, line, hrs) })
		return res, err
	case "getSpeedSections":
		return k.speedSectionsOp(ctx, jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("days")))
	case "getDataSince":
		return k.dataSinceOp(ctx)
	case "getLineDelayProfile":
		return k.lineDelayProfileOp(ctx, jsString(args.Get("agencyId")), jsString(args.Get("line")), jsNumber(args.Get("hours")))
	case "planRail":
		return k.railPlanOp(ctx, args)
	case "getRailDepartures":
		k.w.await(func() { res, err = k.railDeparturesOp(ctx, args) })
		return res, err
	case "getOperatorReport":
		hrs := jsNumber(args.Get("hours"))
		td := jsNumber(args.Get("trendDays"))
		k.w.await(func() { res, err = k.operatorReportOp(ctx, hrs, td) })
		return res, err
	case "getGpsGapHotspots":
		opts := gapOpts{days: args.Get("days"), lineCode: args.Get("lineCode"),
			vehicleID: args.Get("vehicleId"), hide: args.Get("hide"), now: float64(nowMs()), agency: jsString(or(args.Get("agency"), ""))}
		k.w.await(func() { res, err = db.getGpsGapHotspotsCtx(ctx, opts) })
		return res, err
	case "getGpsGapPasses":
		ids, days := args.Get("ids"), args.Get("days")
		now := float64(nowMs())
		k.w.await(func() { res, err = db.getGpsGapPassesCtx(ctx, ids, days, now) })
		return res, err
	case "getGpsGapPaths":
		return k.gpsGapPaths(ctx, args.Get("ids"))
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

func (k *Worker) gpsGapPaths(ctx context.Context, ids any) ([]any, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var gaps []*Obj
	var err error
	k.w.await(func() {
		gaps, err = k.db.getGpsGapsByIdsCtx(ctx, ids)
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
