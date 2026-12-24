package main

// The last answers of /api/line/:lineId/schedule.

import (
	"context"
	"log"
	"sync"
	"time"
)

const (
	lineScheduleCacheTTL = 10 * time.Minute
	lineScheduleCacheMax = 128
)

type lineScheduleCacheEntry struct {
	at   time.Time
	data *Obj
}

var lineScheduleCache = struct {
	mu      sync.Mutex
	entries map[string]lineScheduleCacheEntry
}{entries: map[string]lineScheduleCacheEntry{}}

func scheduleCacheKey(lineID, stopID string, now time.Time) string {
	return lineID + "\x00" + stopID + "\x00" + now.In(madrid).Format("2006-01-02")
}

func cachedSchedule(key string, now time.Time) (*Obj, bool) {
	lineScheduleCache.mu.Lock()
	defer lineScheduleCache.mu.Unlock()
	e, hit := lineScheduleCache.entries[key]
	return e.data, hit && now.Sub(e.at) <= lineScheduleCacheTTL
}

func keepSchedule(key string, data *Obj, now time.Time) {
	lineScheduleCache.mu.Lock()
	defer lineScheduleCache.mu.Unlock()
	if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
		for k, v := range lineScheduleCache.entries {
			if now.Sub(v.at) > lineScheduleCacheTTL {
				delete(lineScheduleCache.entries, k)
			}
		}
		if len(lineScheduleCache.entries) >= lineScheduleCacheMax {
			oldest := ""
			for k, v := range lineScheduleCache.entries {
				if oldest == "" || v.at.Before(lineScheduleCache.entries[oldest].at) {
					oldest = k
				}
			}
			delete(lineScheduleCache.entries, oldest)
		}
	}
	lineScheduleCache.entries[key] = lineScheduleCacheEntry{at: now, data: data}
}

func (s *Server) hLineSchedule(q *xreq, res *xres) error {
	lineID := jsTrim(jsString(q.params.Get("lineId")))
	stopID := jsTrim(qvStr(q, "stopId"))
	if lineID == "" {
		res.status = 400
		res.json(O("success", false, "error", "Missing lineId"))
		return nil
	}
	now := time.UnixMilli(nowMs())
	data, err := s.keptSchedule(lineID, stopID, now)
	if err != nil {
		log.Printf("[sched] line=%q: %v", lineID, err)
		res.h.Set("Cache-Control", "no-store")
		res.status = 503
		res.json(O("success", false, "error", "The timetable could not be read; retry shortly."))
		return nil
	}
	if data == nil {
		res.status = 404
		res.json(O("success", false, "error", "Schedule not available for this line"))
		return nil
	}
	res.h.Set("Cache-Control", "public, max-age=120")
	res.json(O("success", true, "data", data))
	return nil
}

// keptSchedule is the line's timetable at a stop, remembered. A stop the line
// does not have gets that of no stop, so that made-up ones cost nothing.
func (s *Server) keptSchedule(lineID, stopID string, now time.Time) (*Obj, error) {
	key := scheduleCacheKey(lineID, stopID, now)
	if data, hit := cachedSchedule(key, now); hit {
		return data, nil
	}
	info, op, code, rail := railLineRef(lineID)
	if stopID != "" && !(rail && lineCallsAt(op, code, stopID)) {
		data, err := s.keptSchedule(lineID, "", now)
		if err != nil || data == nil || !scheduleListsStop(data, stopID) {
			return data, err
		}
	}
	var (
		data *Obj
		err  error
	)
	if rail {
		run := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			data, err = railLineSchedule(ctx, info, op, code, stopID, now)
		}
		if s != nil && s.w != nil {
			s.w.await(run)
		} else {
			run()
		}
	} else {
		data = s.buildMataroLineSchedule(lineID, stopID, now)
	}
	if data != nil && err == nil {
		keepSchedule(key, data, now)
	}
	return data, err
}

func lineCallsAt(op *rtCatalogOp, code, stopID string) bool {
	prof := op.Profiles[code]
	if prof == nil {
		return false
	}
	for _, d := range prof.Directions {
		for _, st := range d.Stops {
			if st.ID == stopID {
				return true
			}
		}
	}
	return false
}

// scheduleListsStop tells whether a timetable has the stop in its lists.
func scheduleListsStop(data *Obj, stopID string) bool {
	for _, d := range data.Arr("directions") {
		dir, _ := d.(*Obj)
		for _, x := range dir.Arr("stops") {
			if st, _ := x.(*Obj); st != nil && strictEq(st.Get("id"), stopID) {
				return true
			}
		}
	}
	return false
}
