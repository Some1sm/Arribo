package main

// /api/analytics/compare?lines=<agency>:<line>,...&hours=24|48|168: the delays of
// up to four lines side by side, whoever runs them. Every operator is
// measured with the same rule here (on time: from 1 minute early to
// compareOnTimeMax late), unlike in its own report, where trains get 5
// minutes and buses 3: a comparison with two yardsticks would say nothing.
// What the delays are made of still differs, so each line says its tier.

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	compareMaxLines  = 4
	compareOnTimeMax = 3
	compareMinHour   = 3 // observations an hour of the day needs to be shown
)

// delayProfile counts a line's delays in whole minutes, overall and per
// Madrid hour of the day.
type delayProfile struct {
	hist            map[int]int
	hours           [24]struct{ n, sum, onTime float64 }
	firstMs, lastMs float64
}

func (p *delayProfile) add(delayMins, tsMs float64, hour int) {
	if p.hist == nil {
		p.hist = map[int]int{}
	}
	m := int(math.Round(delayMins))
	p.hist[m]++
	if hour >= 0 && hour < 24 {
		h := &p.hours[hour]
		h.n++
		h.sum += float64(m)
		if m >= -1 && m <= compareOnTimeMax {
			h.onTime++
		}
	}
	if p.firstMs == 0 || tsMs < p.firstMs {
		p.firstMs = tsMs
	}
	p.lastMs = max(p.lastMs, tsMs)
}

func (p *delayProfile) toObj(o *Obj) *Obj {
	mins := make([]int, 0, len(p.hist))
	n, sum, early, onTime := 0, 0, 0, 0
	for m, c := range p.hist {
		mins = append(mins, m)
		n += c
		sum += m * c
		switch {
		case m < -1:
			early += c
		case m <= compareOnTimeMax:
			onTime += c
		}
	}
	sort.Ints(mins)
	at := func(share float64) any {
		left := int(math.Ceil(share * float64(n)))
		for _, m := range mins {
			if left -= p.hist[m]; left <= 0 {
				return float64(m)
			}
		}
		return nil
	}
	o.Set("samples", float64(n))
	if n == 0 {
		o.Set("byHour", []any{})
		return o
	}
	total := float64(n)
	hours := []any{}
	for h := range p.hours {
		if x := p.hours[h]; x.n >= compareMinHour {
			hours = append(hours, O("hour", pad2(h), "samples", x.n, "avgDelay", round1(x.sum/x.n), "onTimePct", liveDelayPct(x.onTime, x.n)))
		}
	}
	for _, f := range []struct {
		k string
		v any
	}{
		{"avgDelay", round1(float64(sum) / total)}, {"medianDelay", at(0.5)}, {"p90Delay", at(0.9)},
		{"onTimePct", liveDelayPct(float64(onTime), total)}, {"earlyPct", liveDelayPct(float64(early), total)}, {"latePct", liveDelayPct(total-float64(onTime+early), total)},
		{"firstTs", p.firstMs}, {"lastTs", p.lastMs}, {"byHour", hours},
	} {
		o.Set(f.k, f.v)
	}
	return o
}

// lineDelayProfile reads a line's visits from the history. Mataró's leave out
// what its own reports leave out.
func (h *HistoryDB) lineDelayProfile(ctx context.Context, agencyID, line string, hours float64) (*delayProfile, error) {
	if !h.ensureOpen() {
		return nil, errors.New("database unavailable")
	}
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	now := float64(nowMs())
	sc := rowScope{since: now - hours*3600000, until: now, where: " AND agency_id = ? AND line_code = ?", args: []any{agencyID, line}}
	var p delayProfile
	err = r.withDeferredTx(func() error {
		exclude := func(*visitRow) bool { return false }
		if agencyID == "mataro" {
			cand := buildLineStatsCandidates(line, nil)
			idx, err := r.prepareRelinkIndex(serviceFilterOpts{since: sc.since, until: sc.until, lineCodes: cand.logLineCodes, lineIDs: cand.logLineIDs})
			if err != nil {
				return err
			}
			x, err := r.newRowExcluder(idx)
			if err != nil {
				return err
			}
			exclude = x.visit
		}
		return r.eachVisit(visitScan{rowScope: sc}, func(v *visitRow) error {
			if !exclude(v) {
				_, hour := madridDayHour(int64(v.lastTs))
				p.add(v.delay, v.lastTs, int(hour))
			}
			return nil
		})
	})
	return &p, err
}

// lineDelayProfileOp answers getLineDelayProfile.
func (k *Worker) lineDelayProfileOp(ctx context.Context, agencyID, line string, hours float64) (res any, err error) {
	k.w.await(func() {
		var p *delayProfile
		if p, err = k.db.lineDelayProfile(ctx, agencyID, line, hours); err == nil {
			res = p.toObj(O())
		}
	})
	return res, err
}

// lineProfile is lineDelayProfile for an operator kept in memory only.
func (s *liveDelaysStore) lineProfile(agencyID, line string, hours float64, now time.Time) *delayProfile {
	var p delayProfile
	s.forEachSampleSince(agencyID, now.UnixMilli()-int64(hours*3600000), line, nil, func(sm *liveDelaySample) {
		_, hour := madridDayHour(sm.TsMs)
		p.add(sm.DelayMins, float64(sm.TsMs), int(hour))
	})
	return &p
}

// lineProfile is the same for a Moventis line.
func (t *movDelayTracker) lineProfile(line string, hours float64, now time.Time) *delayProfile {
	var p delayProfile
	if t == nil {
		return &p
	}
	cutoff := now.Unix() - int64(hours*3600)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, o := range t.byKey {
		if o.ObservedAt >= cutoff && strings.EqualFold(o.LineCode, line) {
			_, hour := madridDayHour(o.SchedUnix * 1000)
			p.add(float64(o.DelaySec)/60, float64(o.ObservedAt*1000), int(hour))
		}
	}
	return &p
}

// comparedLine describes one requested line; nil when it does not exist.
func (s *Server) comparedLine(ref string) *Obj {
	agency, line, ok := strings.Cut(ref, ":")
	line = jsTrim(line)
	if !ok || !reRailLineCode.MatchString(line) {
		return nil
	}
	if agency == "mataro" {
		id := reLeadingL.ReplaceAllString(line, "")
		if len(s.w.tracker.routes(id)) == 0 {
			return nil
		}
		return O("agencyId", agency, "line", "L"+id, "operator", "Mataró Bus", "tier", "measured", "history", true)
	}
	if agency == movAgencyID {
		return O("agencyId", agency, "line", line, "operator", "Moventis", "tier", "predicted", "history", false)
	}
	for i := range reportOperators {
		if op := &reportOperators[i]; op.ID == agency {
			return catalogComparedLine(op, line, true)
		}
	}
	if op, ok := isLiveDelayOperator(agency); ok {
		return catalogComparedLine(&op, line, false)
	}
	return nil
}

func catalogComparedLine(op *operatorInfo, line string, history bool) *Obj {
	if v, loaded := rtCatalog.Load(op.ID); loaded {
		found := false
		for _, r := range v.(*rtCatalogOp).Lines {
			found = found || r.Code == line
		}
		if !found {
			return nil
		}
	}
	return O("agencyId", op.ID, "line", line, "operator", lineCompanyByCode(*op, line, op.ShortName), "tier", op.Tier, "history", history)
}

func (s *Server) hCompare(q *xreq, res *xres) error {
	bad := func(msg string) error {
		res.status = 400
		res.json(O("success", false, "error", msg))
		return nil
	}
	var lines []*Obj
	seen := map[string]bool{}
	for _, ref := range strings.Split(jsString(or(qv(q, "lines"), "")), ",") {
		if ref = jsTrim(ref); ref == "" {
			continue
		}
		l := s.comparedLine(ref)
		if l == nil {
			return bad("Unknown operator or line")
		}
		if key := l.Str("agencyId") + ":" + l.Str("line"); !seen[key] {
			seen[key] = true
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 || len(lines) > compareMaxLines {
		return bad("Between 1 and 4 lines")
	}
	hours := 168.0
	if h := parseIntOr(qv(q, "hours"), 24); h <= 24 {
		hours = 24
	} else if h <= 48 {
		hours = 48
	}
	now := float64(nowMs())
	out := make([]any, 0, len(lines))
	for _, l := range lines {
		agency, line := l.Str("agencyId"), l.Str("line")
		key := "profile:" + agency + ":" + line + ":" + numToString(hours)
		data, ok := cacheGetFresh(s.operatorCache, key, now)
		if !ok {
			at := time.UnixMilli(nowMs())
			switch {
			case l.Get("history") == true:
				var err error
				if data, err = s.singleflightQuery(reqContext(q), key, "getLineDelayProfile", O("agencyId", agency, "line", line, "hours", hours), 15000); err != nil {
					s.sendInternalError(q, res, err, O("success", false))
					return nil
				}
			case agency == movAgencyID:
				var t *movDelayTracker
				if p := movLive.Load(); p != nil {
					t = p.delays
				}
				data = t.lineProfile(line, hours, at).toObj(O())
			default:
				data = liveDelaysLive.lineProfile(agency, line, hours, at).toObj(O())
			}
			s.storeOperatorCache(key, data, now)
		}
		l.Delete("history")
		out = append(out, spreadAny(l, data))
	}
	res.json(O("success", true, "hours", hours, "onTimeMinMins", -1.0, "onTimeMaxMins", float64(compareOnTimeMax), "lines", out))
	return nil
}
