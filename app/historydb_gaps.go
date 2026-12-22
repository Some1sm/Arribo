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
	"strings"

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

var reHyphenWS = jsRe(`[-_\s]`)
var reUpToUnderscore = regexp.MustCompile(`^.*_`)

func pctOf(n, total any) float64 { return jsRound(jsNumber(n) / jsNumber(total) * 100) }

func clampPct(n, total any) float64 {
	return math.Max(0, math.Min(100, pctOf(n, total)))
}

type lineStatsCandidates struct {
	codeWithL       string
	visitLineCodes  []string
	logLineCodes    []string
	logLineIDs      []string
	hourlyLineCodes []string
}

func uniqueNonEmptyStrings(vals ...string) []string {
	seen := make(map[string]struct{}, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func buildLineStatsCandidates(lineCode, lineID any) lineStatsCandidates {
	raw := jsTrim(jsString(or(lineCode, "")))
	codeUpper := jsUpper(raw)
	codeNoHyphen := reHyphenWS.ReplaceAllLiteralString(codeUpper, "")
	codeWithL, codeWithoutL := "L"+codeUpper, codeUpper
	if strings.HasPrefix(codeUpper, "L") {
		codeWithL, codeWithoutL = codeUpper, codeUpper[1:]
	}
	noHyphenWithL, noHyphenWithoutL := "", ""
	if codeNoHyphen != "" {
		if strings.HasPrefix(codeNoHyphen, "L") {
			noHyphenWithL, noHyphenWithoutL = codeNoHyphen, codeNoHyphen[1:]
		} else {
			noHyphenWithL, noHyphenWithoutL = "L"+codeNoHyphen, codeNoHyphen
		}
	}
	rawID := ""
	idUpper := codeUpper
	if truthy(lineID) {
		rawID = jsTrim(jsString(lineID))
		idUpper = jsUpper(rawID)
	}
	idClean := reUpToUnderscore.ReplaceAllLiteralString(strings.Replace(idUpper, "CAT_GEN_", "", 1), "")
	visitCodes := uniqueNonEmptyStrings(codeUpper, codeNoHyphen, codeWithL, codeWithoutL, noHyphenWithL, noHyphenWithoutL)
	logCodes := uniqueNonEmptyStrings(append(append([]string{}, visitCodes...), idClean)...)
	logIDs := uniqueNonEmptyStrings(idUpper, codeUpper, rawID)
	hourlyCodes := uniqueNonEmptyStrings(codeUpper, codeNoHyphen, codeWithL, noHyphenWithL)
	return lineStatsCandidates{
		codeWithL:       codeWithL,
		visitLineCodes:  visitCodes,
		logLineCodes:    logCodes,
		logLineIDs:      logIDs,
		hourlyLineCodes: hourlyCodes,
	}
}

type lineDelayStatsRawSpec struct {
	src              string
	totalSamplesExpr string
	table            string
	filterCol        string
	tsCol            string
	extraFilter      string
}

func lineDelayStatsRawQuery(spec lineDelayStatsRawSpec, values []string, cutoff, until float64) (string, []any) {
	sql := `
        SELECT
          '` + spec.src + `' as src,
          COUNT(*) as totalVisits,
          ` + spec.totalSamplesExpr + ` as totalSamples,
          AVG(delay_mins) as avgDelayMins,
          MAX(delay_mins) as maxDelayMins,
          SUM(CASE WHEN ` + onTimeSQL + ` THEN 1 ELSE 0 END) as onTimeCount,
          SUM(CASE WHEN ` + earlySQL + ` THEN 1 ELSE 0 END) as earlyCount,
          SUM(CASE WHEN ` + lateSQL + ` THEN 1 ELSE 0 END) as lateCount,
          SUM(CASE WHEN delay_mins > 3 AND delay_mins < 5 THEN 1 ELSE 0 END) as moderateLateCount,
          SUM(CASE WHEN ` + severeLateSQL + ` THEN 1 ELSE 0 END) as severeLateCount,
          0 as legacyHours
        FROM ` + spec.table + `
        WHERE ` + spec.filterCol + ` IN (` + sqlPlaceholders(len(values)) + `) AND ` + spec.tsCol + ` >= ? AND ` + spec.tsCol + ` <= ? AND ` + validDelaySQL + spec.extraFilter + `
        HAVING COUNT(*) > 0`
	args := append(stringsToAny(values), cutoff, until)
	return sql, args
}

func lineDelayStatsStopVisitsQuery(codes []string, cutoff, until float64, serviceVisits string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "stop_visits",
		totalSamplesExpr: "SUM(sample_count)",
		table:            "stop_visits",
		filterCol:        "line_code",
		tsCol:            "last_ts",
		extraFilter:      mataroAgencySQL + serviceVisits,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByCodeQuery(codes []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_code",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, codes, cutoff, until)
}

func lineDelayStatsDelayLogsByIDQuery(ids []string, cutoff, until float64, serviceLogs string) (string, []any) {
	return lineDelayStatsRawQuery(lineDelayStatsRawSpec{
		src:              "delay_logs",
		totalSamplesExpr: "COUNT(*)",
		table:            "delay_logs",
		filterCol:        "line_id",
		tsCol:            "timestamp",
		extraFilter:      mataroAgencySQL + serviceLogs,
	}, ids, cutoff, until)
}

func lineDelayStatsHourlyVisitsQuery(codes []string, cutoff float64) (string, []any) {
	cutoffHour, _ := railHourCutoff(cutoff)
	sql := `
        SELECT
          'hourly_visits' as src,
          SUM(visit_count) as totalVisits,
          SUM(sample_count) as totalSamples,
          -- Weighted by volume: a plain AVG of hourly averages counts an hour
          -- with one visit as much as an hour with two hundred.
          SUM(delay_sum) * 1.0 / NULLIF(SUM(visit_count), 0) as avgDelayMins,
          MAX(max_delay_mins) as maxDelayMins,
          SUM(on_time_count) as onTimeCount,
          SUM(early_count) as earlyCount,
          SUM(late_count) as lateCount,
          NULL as moderateLateCount,
          NULL as severeLateCount,
          0 as legacyHours
        FROM hourly_line_visit_stats
        WHERE agency_id = ? AND line_code IN (` + sqlPlaceholders(len(codes)) + `) AND date_hour >= ? AND timestamp >= ?
        HAVING SUM(visit_count) > 0`
	args := make([]any, 0, len(codes)+3)
	args = append(args, mataroAgency.ID)
	args = append(args, stringsToAny(codes)...)
	args = append(args, cutoffHour, cutoff)
	return sql, args
}

func lineDelayStatsHourlyLogsQuery(codes []string, cutoff float64) (string, []any) {
	cutoffHour, _ := railHourCutoff(cutoff)
	sql := `
        SELECT
          'hourly_logs' as src,
          SUM(sample_count) as totalVisits,
          SUM(sample_count) as totalSamples,
          SUM(COALESCE(delay_sum, avg_delay_mins * sample_count)) * 1.0 / NULLIF(SUM(sample_count), 0) as avgDelayMins,
          MAX(max_delay_mins) as maxDelayMins,
          SUM(on_time_count) as onTimeCount,
          SUM(early_count) as earlyCount,
          SUM(late_count) as lateCount,
          NULL as moderateLateCount,
          NULL as severeLateCount,
          SUM(CASE WHEN early_count IS NULL OR delay_sum IS NULL THEN 1 ELSE 0 END) as legacyHours
        FROM hourly_line_stats
        WHERE agency_id = ? AND line_code IN (` + sqlPlaceholders(len(codes)) + `) AND date_hour >= ? AND timestamp >= ?
        HAVING SUM(sample_count) > 0`
	args := make([]any, 0, len(codes)+3)
	args = append(args, mataroAgency.ID)
	args = append(args, stringsToAny(codes)...)
	args = append(args, cutoffHour, cutoff)
	return sql, args
}

func (h *HistoryDB) getLineDelayStatsCtx(ctx context.Context, lineCode, hoursBack, lineID any) (*Obj, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if isUndef(hoursBack) {
		hoursBack = 24.0
	}
	if isUndef(lineID) {
		lineID = nil
	}
	if !h.ensureOpen() {
		return noLineStatsDB(), nil
	}
	res, err := func() (*Obj, error) {
		now := float64(nowMs())
		cutoff := now - jsNumber(hoursBack)*3600*1000
		until := now
		cand := buildLineStatsCandidates(lineCode, lineID)
		r, err := h.acquireReaderCtx(ctx)
		if err != nil {
			return nil, err
		}
		defer r.close()
		var row *Obj
		if err := r.withDeferredTx(func() error {
			var idx *anomalyIndex
			if len(cand.visitLineCodes) > 0 || len(cand.logLineCodes) > 0 || len(cand.logLineIDs) > 0 {
				var err error
				idx, err = r.prepareRelinkIndex(serviceFilterOpts{
					since:     cutoff,
					until:     until,
					lineCodes: cand.logLineCodes,
					lineIDs:   cand.logLineIDs,
				})
				if err != nil {
					return err
				}
			}
			if len(cand.visitLineCodes) > 0 {
				var err error
				row, err = r.scanLineDelayStatsVisits(cand.visitLineCodes, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.logLineCodes) > 0 {
				var err error
				row, err = r.scanLineDelayStatsLogs("line_code", cand.logLineCodes, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.logLineIDs) > 0 {
				var err error
				row, err = r.scanLineDelayStatsLogs("line_id", cand.logLineIDs, cutoff, until, idx)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.hourlyLineCodes) > 0 {
				q, args := lineDelayStatsHourlyVisitsQuery(cand.hourlyLineCodes, cutoff)
				row, err = r.get(q, args...)
				if err != nil {
					return err
				}
			}
			if row == nil && len(cand.hourlyLineCodes) > 0 {
				q, args := lineDelayStatsHourlyLogsQuery(cand.hourlyLineCodes, cutoff)
				row, err = r.get(q, args...)
				if err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if row == nil {
			return noLineStatsDB(), nil
		}
		switch row.Str("src") {
		case "stop_visits":
			total := row.Get("totalVisits")
			return O(
				"totalVisits", total,
				"totalSamples", or(row.Get("totalSamples"), total),
				"sampleCount", or(row.Get("totalSamples"), total),
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", pctOf(row.Get("onTimeCount"), total),
				"earlyPct", pctOf(row.Get("earlyCount"), total),
				"latePct", pctOf(row.Get("lateCount"), total),
				"moderateLatePct", pctOf(row.Get("moderateLateCount"), total),
				"severeLatePct", pctOf(row.Get("severeLateCount"), total),
				"severitySplitMeasured", true,
			), nil
		case "delay_logs":
			total := row.Get("totalSamples")
			return O(
				"totalVisits", total,
				"totalSamples", total,
				"sampleCount", total,
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", pctOf(row.Get("onTimeCount"), total),
				"earlyPct", pctOf(row.Get("earlyCount"), total),
				"latePct", pctOf(row.Get("lateCount"), total),
				"moderateLatePct", pctOf(row.Get("moderateLateCount"), total),
				"severeLatePct", pctOf(row.Get("severeLateCount"), total),
				"severitySplitMeasured", true,
			), nil
		case "hourly_visits":
			total := row.Get("totalVisits")
			return O(
				"totalVisits", total,
				"totalSamples", or(row.Get("totalSamples"), total),
				"sampleCount", or(row.Get("totalSamples"), total),
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", clampPct(row.Get("onTimeCount"), total),
				"earlyPct", clampPct(row.Get("earlyCount"), total),
				"latePct", clampPct(row.Get("lateCount"), total),
				"moderateLatePct", nil,
				"severeLatePct", nil,
				"severitySplitMeasured", false,
				"severitySplitNote", "hourly rollups keep a single late bucket (> 3 min)",
			), nil
		case "hourly_logs":
			total := row.Get("totalSamples")
			split := !truthy(row.Get("legacyHours"))
			var onTime, early any
			note := "rolled-up hours before early buses were counted apart: on-time and early cannot be separated"
			if split {
				onTime = clampPct(row.Get("onTimeCount"), total)
				early = clampPct(or(row.Get("earlyCount"), 0.0), total)
				note = ""
			}
			return O(
				"totalVisits", total,
				"totalSamples", total,
				"sampleCount", total,
				"avgDelayMins", jsRound(jsNumber(or(row.Get("avgDelayMins"), 0.0))*10)/10,
				"maxDelayMins", or(row.Get("maxDelayMins"), 0.0),
				"onTimePct", onTime,
				"earlyPct", early,
				"latePct", clampPct(row.Get("lateCount"), total),
				"moderateLatePct", nil,
				"severeLatePct", nil,
				"severitySplitMeasured", false,
				"severitySplitNote", `hourly_line_stats keeps a single "late > 3 min" bucket, so the moderate/severe split cannot be measured for rolled-up hours`,
				"earlySplitNote", note,
			), nil
		}
		return noLineStatsDB(), nil
	}()
	if err != nil {
		if isCtxErr(err) {
			return nil, err
		}
		log.Printf("[HistoryDB] getLineDelayStats error: %s", err.Error())
		return noLineStatsDB(), nil
	}
	return res, nil
}
