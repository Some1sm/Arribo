package main

// /api/analytics/since: when the delays of each operator begin. A report over a
// period that starts earlier is only partly covered, and /dades says so for all
// its reports and downloads from this one answer.

import (
	"context"
	"errors"
	"maps"
	"slices"
)

// dataSince is the first visit and the first lost signal on record of each
// operator in the history.
func (h *HistoryDB) dataSince(ctx context.Context) (visits, gaps map[string]float64, err error) {
	if !h.ensureOpen() {
		return nil, nil, errors.New("database unavailable")
	}
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer r.close()
	visits, gaps = map[string]float64{}, map[string]float64{}
	err = r.each(`SELECT agency_id, (SELECT MIN(last_ts) FROM visits WHERE operator = operators.id) AS visit,
	    (SELECT MIN(lost_ts) FROM gps_gaps g WHERE g.agency_id = operators.agency_id) AS gap FROM operators`, nil,
		func(_ []string, vals []any) bool {
			setEarlier(visits, jsString(vals[0]), jsNumber(vals[1]))
			setEarlier(gaps, jsString(vals[0]), jsNumber(vals[2]))
			return true
		})
	return visits, gaps, err
}

// setEarlier keeps the earlier of two times; 0 and NaN are none.
func setEarlier(m map[string]float64, key string, ms float64) {
	if was, ok := m[key]; ms > 0 && (!ok || ms < was) {
		m[key] = ms
	}
}

func (k *Worker) dataSinceOp(ctx context.Context) (res any, err error) {
	k.w.await(func() {
		var visits, gaps map[string]float64
		if visits, gaps, err = k.db.dataSince(ctx); err == nil {
			res = O("delays", objOfNumbers(visits), "gaps", objOfNumbers(gaps))
		}
	})
	return res, err
}

func objOfNumbers(m map[string]float64) *Obj {
	out := O()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out.Set(k, m[k])
	}
	return out
}

// since is when an operator's rows begin (unix ms), 0 without rows.
func (s *liveDelaysStore) since(agency string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.byAgency[agency]
	if b == nil {
		return 0
	}
	if b.firstMs == 0 && len(b.samples) > 0 {
		return float64(b.samples[0].TsMs)
	}
	return float64(b.firstMs)
}

// since is when the delays begin (unix ms), 0 without any.
func (t *movDelayTracker) since() float64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	first := t.firstMs
	if first == 0 {
		for _, o := range t.byKey {
			if ms := o.ObservedAt * 1000; first == 0 || ms < first {
				first = ms
			}
		}
	}
	return float64(first)
}

// addFirstLosses adds the first lost signal of the operators kept in this store.
func (s *busGapStore) addFirstLosses(first map[string]float64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.recs {
		setEarlier(first, s.recs[i].AgencyID, s.recs[i].LostTs)
	}
}

// dataSince is every operator's first delay ("delays") and since when its lost
// signals are noted ("gaps"), cached for a minute.
func (s *Server) dataSince(ctx context.Context) (*Obj, error) {
	const key = "since"
	now := float64(nowMs())
	if data, ok := cacheGetFresh(s.operatorCache, key, now); ok {
		return data.(*Obj), nil
	}
	data, err := s.singleflightQuery(ctx, key, "getDataSince", O(), 10000)
	if err != nil {
		return nil, err
	}
	delays, gaps := map[string]float64{}, map[string]float64{}
	for name, into := range map[string]map[string]float64{"delays": delays, "gaps": gaps} {
		if first, ok := field(data, name).(*Obj); ok {
			for _, agency := range first.Keys() {
				into[agency] = first.Num(agency)
			}
		}
	}
	busGapsLive.Load().addFirstLosses(gaps)
	for _, op := range liveDelayOperators() {
		setEarlier(delays, op.ID, liveDelaysLive.since(op.ID))
	}
	if p := movLive.Load(); p != nil {
		setEarlier(delays, movAgencyID, p.delays.since())
	}
	// Whoever's delays were being noted had its signal watched too, even if
	// nothing was lost until later.
	for agency := range gaps {
		setEarlier(gaps, agency, delays[agency])
	}
	out := O("delays", objOfNumbers(delays), "gaps", objOfNumbers(gaps))
	s.storeOperatorCache(key, out, now)
	return out, nil
}

func (s *Server) hSince(q *xreq, res *xres) error {
	since, err := s.dataSince(reqContext(q))
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(spreadAny(O("success", true), since))
	return nil
}

// csvPeriod names the period of a download of Mataró's delays, and since when
// there is data if that is only part of it.
func (s *Server) csvPeriod(ctx context.Context, hours float64) string {
	name := numToString(hours) + "h"
	since, err := s.dataSince(ctx)
	if err != nil {
		return name
	}
	first := jsNumber(field(since.Get("delays"), mataroAgency.ID))
	if first > float64(nowMs())-hours*3600000+dataSinceSlackMs {
		name += "_since_" + madridTime(int64(first)).Format("2006-01-02_1504")
	}
	return name
}

// dataSinceSlackMs: less than this missing at the start is not worth a warning.
const dataSinceSlackMs = 3600000
