package main

// Port of src/historyDb.js: GPS gap hotspots / passes / ids and
// getLineDelayStats.

import (
	"context"
	"database/sql"
	"log"
	"math"
	"regexp"
	"sort"

	"arribo/internal/sqlitec"
)

var (
	reSingleDigit = regexp.MustCompile(`^(\d)$`)
	reFleet3to6   = regexp.MustCompile(`^\d{3,6}$`)
	reAnyDigit    = regexp.MustCompile(`\d`)
)

// gpsGapPass margins: a gap lost within this window before/after a recorded
// pass means the vehicle was still on the way, not lost. Shared by the SQL
// filter and the Go post-filter so they cannot drift apart.
const (
	gpsGapPassMarginMs = 20 * 60 * 1000
	gpsGapPassTailMs   = 60 * 1000
)

func sortedUniqueStrings(xs []string) []any {
	seen := map[string]bool{}
	var u []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			u = append(u, x)
		}
	}
	sort.Strings(u)
	return stringsToAny(u)
}

func medianOrNull(xs []float64) any {
	if len(xs) == 0 {
		return nil
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return jsRound(s[m])
	}
	return jsRound((s[m-1] + s[m]) / 2)
}

func (h *HistoryDB) emptyGapHotspots(days any, now float64) *Obj {
	return O("days", days, "lineCode", "", "vehicleId", "", "hide", "", "hidden", []any{}, "since", 0.0, "until", now,
		"totals", O("gaps", 0.0, "mapped", 0.0, "atTerminal", 0.0, "feedWide", 0.0, "vehicles", 0.0, "medianGapSec", nil, "recurrentShare", nil),
		"cells", []any{}, "gaps", []any{}, "buses", []any{}, "fleet", O("inService", 0.0, "withoutLoss", 0.0))
}

type gapOpts struct {
	days, lineCode, vehicleID, hide any
	now                             float64
	agency                          string // whose gaps ("" = Mataró's buses)
}

func gapRowsFor(rows []*Obj, shared map[string]bool) []GapRow {
	out := make([]GapRow, len(rows))
	for i, r := range rows {
		out[i] = GapRow{ID: r.Get("id"), VehicleID: jsString(r.Get("vehicleId")), LineCode: jsString(r.Get("lineCode")),
			GapSec: jsNumber(r.Get("gapSec")), Shared: shared[jsString(r.Get("id"))]}
	}
	return out
}

func clusterInput(rows []*Obj) []*Obj {
	out := make([]*Obj, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		c := rows[i].Clone()
		c.Set("lat", rows[i].Get("lostLat"))
		c.Set("lon", rows[i].Get("lostLon"))
		out = append(out, c)
	}
	return out
}

func (h *HistoryDB) getGpsGapHotspotsCtx(ctx context.Context, o gapOpts) (*Obj, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if isUndef(o.days) {
		o.days = 7.0
	}
	if isUndef(o.lineCode) {
		o.lineCode = ""
	}
	if isUndef(o.vehicleID) {
		o.vehicleID = ""
	}
	if isUndef(o.hide) {
		o.hide = ""
	}
	now := o.now
	empty := h.emptyGapHotspots(o.days, now)
	if !h.ensureOpen() {
		return empty, nil
	}
	res, err := func() (*Obj, error) {
		d := math.Min(30, math.Max(1, jsRound(jsNumber(or(o.days, 0.0)))))
		if n := jsNumber(o.days); !truthy(n) || math.IsNaN(n) {
			d = math.Min(30, math.Max(1, 7))
		}
		since := now - d*86400*1000
		agency := o.agency
		if agency == "" {
			agency = mataroAgency.ID
		}
		code := jsUpper(jsTrim(jsString(or(o.lineCode, ""))))
		if agency == mataroAgency.ID {
			code = reSingleDigit.ReplaceAllString(code, "L$1")
		}
		// One operator's gaps: line codes repeat across operators (L6).
		lineSQL := " AND agency_id = ?"
		params := []any{since, now, agency}
		if code != "" && code != "ALL" {
			lineSQL += " AND line_code = ?"
			params = append(params, code)
		}
		rows, lineMapped, err := h.scanGapHotspotRowsCtx(ctx, lineSQL, params)
		if err != nil {
			return nil, err
		}
		shared := map[int64]bool{}
		allGroups := clusterGapHotspotRows(lineMapped, 100)
		for _, c := range allGroups {
			vs := map[string]bool{}
			for _, idx := range c.members {
				vs[lineMapped[idx].vehicleID.String] = true
			}
			if len(vs) >= 2 {
				for _, idx := range c.members {
					shared[lineMapped[idx].id] = true
				}
			}
		}
		visits, err := h.scanGapVisitCountsCtx(ctx, lineSQL, params[2:], since, now)
		if err != nil {
			return nil, err
		}
		ranked := rankBuses(gapRowsFromHotspots(lineMapped, shared), visits)
		buses, _ := anyList(ranked.Get("buses"))

		vehicle := ""
		if s := jsString(or(o.vehicleID, "")); s != "" {
			if agency == mataroAgency.ID {
				if reFleet3to6.MatchString(s) {
					vehicle = s
				}
			} else if reGapCatalogVehicle.MatchString(s) {
				vehicle = s
			}
		}
		var hideVerdicts []string
		switch o.hide {
		case "watch":
			hideVerdicts = []string{"suspect", "watch"}
		case "suspect":
			hideVerdicts = []string{"suspect"}
		}
		hidden := []any{}
		hiddenSet := map[string]bool{}
		if vehicle == "" {
			for _, x := range buses {
				b := asObj(x)
				for _, v := range hideVerdicts {
					if b.Get("verdict") == v {
						hidden = append(hidden, b.Get("vehicleId"))
						hiddenSet[jsString(b.Get("vehicleId"))] = true
						break
					}
				}
			}
		}
		keep := func(r *gapHotspotRow) bool {
			if vehicle != "" {
				return r.vehicleID.Valid && r.vehicleID.String == vehicle
			}
			return !hiddenSet[r.vehicleID.String]
		}
		narrowed := vehicle != "" || len(hidden) > 0
		shown, mapped := rows, lineMapped
		if narrowed {
			shown, mapped = nil, nil
			for i := range rows {
				if keep(&rows[i]) {
					shown = append(shown, rows[i])
				}
			}
			for i := range lineMapped {
				if keep(&lineMapped[i]) {
					mapped = append(mapped, lineMapped[i])
				}
			}
		}
		groupsC := allGroups
		if narrowed {
			groupsC = clusterGapHotspotRows(mapped, 100)
		}
		mode := func(xs []string) string {
			counts := make(map[string]int, len(xs))
			order := make([]string, 0, len(xs))
			for _, x := range xs {
				if x == "" {
					continue
				}
				if _, ok := counts[x]; !ok {
					order = append(order, x)
				}
				counts[x]++
			}
			best, n := "", 0
			for _, k := range order {
				if counts[k] > n {
					best, n = k, counts[k]
				}
			}
			return best
		}
		type cellT struct {
			o         *Obj
			count     float64
			vehicles  float64
			lastTs    float64
			memberIDs []int64
		}
		var cells []*cellT
		for _, g := range groupsC {
			rs := g.members
			vs := map[string]bool{}
			lines := make([]string, 0, len(rs))
			gaps := make([]float64, 0, len(rs))
			names := make([]string, 0, len(rs))
			maxGap, lastTs := math.Inf(-1), math.Inf(-1)
			ids := make([]int64, 0, len(rs))
			var sumLostLat, sumLostLon, sumRegLat, sumRegLon float64
			for _, idx := range rs {
				r := &mapped[idx]
				vs[r.vehicleID.String] = true
				lines = append(lines, r.lineCode.String)
				gs := r.gapSec.f
				gaps = append(gaps, gs)
				maxGap = math.Max(maxGap, gs)
				lastTs = math.Max(lastTs, r.lostTs.f)
				if r.stopName.Valid && r.stopName.String != "" {
					names = append(names, r.stopName.String)
				}
				ids = append(ids, r.id)
				sumLostLat += r.lostLat.f
				sumLostLon += r.lostLon.f
				sumRegLat += r.regainedLat.f
				sumRegLon += r.regainedLon.f
			}
			n := float64(len(rs))
			meanVal := func(sum float64) float64 { return jsRound(sum/n*1e6) / 1e6 }
			byTs := append([]int(nil), rs...)
			sort.SliceStable(byTs, func(i, j int) bool { return mapped[byTs[i]].lostTs.f > mapped[byTs[j]].lostTs.f })
			var gapIDs []any
			for i, idx := range byTs {
				if i >= 12 {
					break
				}
				gapIDs = append(gapIDs, boxNumber(float64(mapped[idx].id)))
			}
			if gapIDs == nil {
				gapIDs = []any{}
			}
			nv := float64(len(vs))
			c := &cellT{count: n, vehicles: nv, lastTs: lastTs, memberIDs: ids}
			c.o = O(
				"lat", meanVal(sumLostLat),
				"lon", meanVal(sumLostLon),
				"regainedLat", meanVal(sumRegLat),
				"regainedLon", meanVal(sumRegLon),
				"count", n,
				"vehicles", nv,
				"lines", sortedUniqueStrings(lines),
				"medianGapSec", medianOrNull(gaps),
				"maxGapSec", maxGap,
				"stopName", mode(names),
				"lastTs", lastTs,
				"recurrent", n >= 3 && nv >= 2,
				"gapIds", gapIDs,
			)
			cells = append(cells, c)
		}
		sort.SliceStable(cells, func(i, j int) bool {
			a, b := cells[i], cells[j]
			if d := b.count - a.count; d != 0 {
				return d < 0
			}
			if d := b.vehicles - a.vehicles; d != 0 {
				return d < 0
			}
			return b.lastTs-a.lastTs < 0
		})
		inRecurrent := 0.0
		for _, c := range cells {
			if truthy(c.o.Get("recurrent")) {
				inRecurrent += c.count
			}
		}
		cellOf := map[int64]float64{}
		top := cells
		if len(top) > 80 {
			top = top[:80]
		}
		for i, c := range top {
			for _, id := range c.memberIDs {
				cellOf[id] = float64(i)
			}
		}
		cellsOut := make([]any, len(top))
		for i, c := range top {
			cellsOut[i] = c.o
		}
		atTerminal, feedWide := 0.0, 0.0
		for i := range shown {
			if shown[i].atTerminal {
				atTerminal++
			} else if shown[i].feedWide {
				feedWide++
			}
		}
		mv := map[string]bool{}
		mgaps := make([]float64, 0, len(mapped))
		for i := range mapped {
			mv[mapped[i].vehicleID.String] = true
			mgaps = append(mgaps, mapped[i].gapSec.f)
		}
		var share any
		if len(mapped) > 0 {
			share = jsRound(inRecurrent / float64(len(mapped)) * 100)
		}
		lc := ""
		if code != "" && code != "ALL" {
			lc = code
		}
		hideOut := any("")
		if len(hideVerdicts) > 0 {
			hideOut = o.hide
		}
		busesOut := buses
		if len(busesOut) > 20 {
			busesOut = busesOut[:20]
		}
		gapsOut := []any{}
		for i := range mapped {
			if i >= 400 {
				break
			}
			r := &mapped[i]
			var cell any
			if c, ok := cellOf[r.id]; ok {
				cell = c
			}
			gapsOut = append(gapsOut, O("cell", cell, "vehicleId", nullStrToAny(r.vehicleID), "lineCode", nullStrToAny(r.lineCode), "gapSec", numScanToAny(r.gapSec),
				"lostLat", numScanToAny(r.lostLat), "lostLon", numScanToAny(r.lostLon), "regainedLat", numScanToAny(r.regainedLat), "regainedLon", numScanToAny(r.regainedLon)))
		}
		return O(
			"days", d,
			"lineCode", lc,
			"vehicleId", vehicle,
			"hide", hideOut,
			"hidden", hidden,
			"since", since,
			"until", now,
			"totals", O(
				"gaps", float64(len(shown)),
				"mapped", float64(len(mapped)),
				"atTerminal", atTerminal,
				"feedWide", feedWide,
				"vehicles", float64(len(mv)),
				"medianGapSec", medianOrNull(mgaps),
				"recurrentShare", share,
			),
			"cells", cellsOut,
			"buses", busesOut,
			"fleet", O("inService", ranked.Get("inService"), "withoutLoss", ranked.Get("withoutLoss")),
			"gaps", gapsOut,
		), nil
	}()
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getGpsGapHotspots error: %s", err.Error())
		return empty, nil
	}
	return res, nil
}

// busPasses is how a bus passed some stops with GPS.
type busPasses struct {
	name   string
	lines  []any
	passes float64

	kinds map[*visitKind]bool
	lost  map[string][]float64 // when it lost its signal on the way, per stop
	// The first pass, stop by stop.
	stop string
	ts   float64
	id   int64
}

// busPassesAtStopsCtx counts the visits of Mataró's buses at stops, without
// those just after a loss of signal: lost has the times per bus and stop. The
// buses come in the order of their first pass, stop by stop.
func (h *HistoryDB) busPassesAtStopsCtx(ctx context.Context, stops []string, since, until float64, lost map[string]map[string][]float64) ([]*busPasses, error) {
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	buses := map[int64]*busPasses{}
	for name, at := range lost {
		ids, err := r.queryInt64s("SELECT id FROM vehicles WHERE vehicle_id = ?", name)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			buses[id] = &busPasses{lost: at, kinds: map[*visitKind]bool{}}
		}
	}
	if err := r.eachVisit(visitScan{rowScope: rowScope{since: since, until: until, untilOpen: true, anyDelay: true,
		where: " AND stop_name IN (" + sqlPlaceholders(len(stops)) + ")" + mataroAgencySQL, args: stringsToAny(stops)}}, func(v *visitRow) error {
		b := buses[v.vehicle]
		if b == nil {
			b = &busPasses{kinds: map[*visitKind]bool{}}
			buses[v.vehicle] = b
		}
		stop := v.kind.stopName.String
		if b.lost != nil {
			for _, t := range b.lost[stop] {
				if t >= v.firstTs-gpsGapPassMarginMs && t <= v.lastTs+gpsGapPassTailMs {
					return nil
				}
			}
		}
		if b.passes == 0 || stop < b.stop || (stop == b.stop && (v.lastTs < b.ts || (v.lastTs == b.ts && v.id < b.id))) {
			b.stop, b.ts, b.id = stop, v.lastTs, v.id
		}
		b.passes++
		if !b.kinds[v.kind] {
			b.kinds[v.kind] = true
			b.lines = append(b.lines, v.kind.lineAny)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var out []*busPasses
	for id, b := range buses {
		if b.passes == 0 {
			continue
		}
		if err := r.scan("SELECT vehicle_id FROM vehicles WHERE id = ?", []any{id}, func(w *sqlitec.Row) bool {
			b.name = w.Text(0)
			return true
		}); err != nil {
			return nil, err
		}
		if reAnyDigit.MatchString(b.name) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.stop != b.stop {
			return a.stop < b.stop
		}
		if a.ts != b.ts {
			return a.ts < b.ts
		}
		return a.id < b.id
	})
	return out, nil
}

func (h *HistoryDB) getGpsGapPassesCtx(ctx context.Context, ids any, days any, now float64) (*Obj, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	empty := func() *Obj {
		return O("stops", []any{}, "buses", []any{}, "totals", O("buses", 0.0, "lossBuses", 0.0, "cleanBuses", 0.0, "gpsPasses", 0.0, "lost", 0.0))
	}
	if !h.ensureOpen() {
		return empty().Set("error", "History database unavailable"), nil
	}
	res, err := func() (*Obj, error) {
		here, err := h.getGpsGapsByIdsECtx(ctx, ids)
		if err != nil {
			return nil, err
		}
		var stops []string
		seen := map[string]bool{}
		for _, g := range here {
			if s := g.Get("stopName"); truthy(s) && !seen[jsString(s)] {
				seen[jsString(s)] = true
				stops = append(stops, jsString(s))
			}
		}
		if len(stops) == 0 {
			return empty(), nil
		}
		if isUndef(days) {
			days = 7.0
		}
		d := math.Min(30, math.Max(1, jsRound(jsNumber(days))))
		if n := jsNumber(days); !truthy(n) || math.IsNaN(n) {
			d = 7
		}
		since := now - d*86400*1000
		marks := sqlPlaceholders(len(stops))
		isFleet := func(v any) bool { return reAnyDigit.MatchString(jsString(or(v, ""))) }
		args := stringsToAny(stops)
		onTheWay := map[string]map[string][]float64{}
		if err := func() error {
			rows, cancel, err := h.queryRowsCtx(ctx, `
        SELECT vehicle_id AS vehicleId, stop_name AS stopName, lost_ts AS lostTs
        FROM gps_gaps WHERE stop_name IN (`+marks+`) AND lost_ts >= ? AND lost_ts < ?`+mataroAgencySQL+`
      `, append(append([]any{}, args...), since-gpsGapPassMarginMs, now)...)
			if err != nil {
				return err
			}
			defer cancel()
			defer rows.Close()
			var (
				vehNS, stopNS sql.NullString
				lostTs        numScan
			)
			for rows.Next() {
				if err := rows.Scan(&vehNS, &stopNS, &lostTs); err != nil {
					return normalizeCtxErr(ctx, err)
				}
				at := onTheWay[vehNS.String]
				if at == nil {
					at = map[string][]float64{}
					onTheWay[vehNS.String] = at
				}
				at[stopNS.String] = append(at[stopNS.String], lostTs.f)
			}
			return normalizeCtxErr(ctx, rows.Err())
		}(); err != nil {
			return nil, err
		}
		type busT struct {
			id        any
			lines     []string
			lineSet   map[string]bool
			gpsPasses float64
			lost      float64
		}
		byBus := newJSMap()
		bus := func(id any) *busT {
			k := jsString(id)
			if b, ok := byBus.Get(k); ok {
				return b.(*busT)
			}
			b := &busT{id: id, lineSet: map[string]bool{}}
			byBus.Set(k, b)
			return b
		}
		addLine := func(b *busT, l any) {
			s := jsString(l)
			if !b.lineSet[s] {
				b.lineSet[s] = true
				b.lines = append(b.lines, s)
			}
		}
		passes, err := h.busPassesAtStopsCtx(ctx, stops, since, now, onTheWay)
		if err != nil {
			return nil, err
		}
		for _, p := range passes {
			b := bus(p.name)
			b.gpsPasses = p.passes
			for _, l := range p.lines {
				addLine(b, l)
			}
		}
		for _, g := range here {
			if !isFleet(g.Get("vehicleId")) {
				continue
			}
			b := bus(g.Get("vehicleId"))
			b.lost++
			addLine(b, g.Get("lineCode"))
		}
		var list []*busT
		for _, k := range byBus.Keys() {
			b, _ := byBus.Get(k)
			list = append(list, b.(*busT))
		}
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if d := b.lost - a.lost; d != 0 {
				return d < 0
			}
			return b.gpsPasses-a.gpsPasses < 0
		})
		busesOut := []any{}
		lossBuses, cleanBuses, gpsPasses, lost := 0.0, 0.0, 0.0, 0.0
		for _, b := range list {
			l := append([]string(nil), b.lines...)
			sort.Strings(l)
			busesOut = append(busesOut, O("vehicleId", b.id, "lines", stringsToAny(l), "gpsPasses", b.gpsPasses, "lost", b.lost))
			if b.lost != 0 {
				lossBuses++
			} else if b.gpsPasses != 0 {
				cleanBuses++
			}
			gpsPasses += b.gpsPasses
			lost += b.lost
		}
		return O("stops", stringsToAny(stops), "buses", busesOut, "totals", O(
			"buses", float64(len(busesOut)), "lossBuses", lossBuses, "cleanBuses", cleanBuses, "gpsPasses", gpsPasses, "lost", lost)), nil
	}()
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getGpsGapPasses error: %s", err.Error())
		return empty().Set("error", "GPS gap passes query failed"), nil
	}
	return res, nil
}
