package main

import (
	"context"
	"log"
	"math"
	"net/http"
	"testing"
	"time"
)

// What only the tests use.

// catalogRealtime says what an operator's live data is, from its canonical
// provenance: "gps" (its buses' own GPS), "positions" (vehicle positions the
// operator reports: Rodalies, FGC, TRAM), "estimated" (positions estimated from stop
// predictions: Moventis), "predicted" (predicted times at stops) or
// "timetable" (no live data).
func catalogRealtime(info operatorInfo) string {
	return operatorProvenanceFor(info).Realtime
}

// parseAvisosHTML turns the portal page into notices, preferring Liferay
// .aviso-card/.aviso-item markup and falling back to legacy .tab-pane markup.
func parseAvisosHTML(data string) []any {
	if cards := parseLiferayAvisosList(data, avisosURL); len(cards) > 0 {
		avisos := make([]any, 0, len(cards))
		for idx, c := range cards {
			avisos = append(avisos, buildAvisoNotice(idx, c.title, c.summary, c.url))
		}
		return avisos
	}
	return parseLegacyAvisosHTML(data)
}

func isGencatBusDuplicate(displayCode, subAgency string, prof *rtLineProfile, dedicated *dedicatedBusIndex) bool {
	_, dup := gencatBusDuplicateSuperseder(displayCode, subAgency, prof, dedicated)
	return dup
}

func (d *IngestionDaemon) warnThrottled(key, message string) {
	now := d.nowMsF()
	if now-d.lastWarnAt[key] < 5*60*1000 {
		return
	}
	d.lastWarnAt[key] = now
	log.Printf("[IngestionDaemon] ⚠️ [%s] %s", key, message)
}

func (d *IngestionDaemon) stop() {
	waitDone := d.beginStop()
	timeout := d.stopTimeout
	if timeout <= 0 {
		timeout = daemonStopTimeout
	}
	drain := func() {
		t := time.NewTimer(timeout)
		defer t.Stop()
		select {
		case <-waitDone:
		case <-t.C:
			log.Printf("[IngestionDaemon] Timed out after %s waiting for active tasks to drain; continuing", timeout)
		}
	}
	if d.w != nil {
		d.w.await(drain)
	} else {
		drain()
	}
	d.flushAllVisits()
	log.Printf("[IngestionDaemon] Ingestion Daemon Stopped.")
}

func (d *IngestionDaemon) flushAllVisits() {
	var records []*Obj
	for _, k := range d.openVisits.Keys() {
		raw, _ := d.openVisits.Get(k)
		if v, ok := raw.(*openVisit); ok && v != nil {
			if rec := d.buildStopVisitRecord(v); rec != nil {
				records = append(records, rec)
			}
		}
	}
	d.openVisits.Clear()
	if len(records) == 0 {
		return
	}
	d.w.await(func() {
		for _, rec := range records {
			d.db.recordStopVisit(rec)
		}
	})
}

func jsRoundTo(x float64, factor float64) float64 { return jsRound(x*factor) / factor }

// queryDayScheduleSecs runs the core SQLite departure query for (code, stopID, dir)
// using either the strict active calendar on queryDate (Pass 1) or the weekday
// bitmask alone ignoring date ranges (Pass 2).
func (t *rtTimetable) queryDayScheduleSecs(ctx context.Context, code, stopID string, dir int, col, queryDate string, ignoreDateRange bool) ([]int, error) {
	notLastCond := `EXISTS (SELECT 1 FROM stop_times st2 WHERE st2.trip_id = st.trip_id AND st2.stop_sequence > st.stop_sequence)`
	if t.hasMaxStopSeq(ctx) {
		notLastCond = `st.stop_sequence < t.max_stop_sequence`
	}
	var activeCTE string
	var args []any
	if ignoreDateRange {
		activeCTE = `WITH active(service_id) AS (
			    SELECT service_id FROM calendar WHERE ` + col + ` = 1
			  )`
		args = []any{stopID, code}
	} else {
		activeCTE = `WITH active(service_id) AS (
			    SELECT service_id FROM calendar WHERE start_date <= ?1 AND end_date >= ?1 AND ` + col + ` = 1
			    UNION SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 1
			    EXCEPT SELECT service_id FROM calendar_dates WHERE date = ?1 AND exception_type = 2
			  )`
		args = []any{queryDate, stopID, code}
	}
	pStop, pCode, pDir := "?2", "?3", "?4"
	if ignoreDateRange {
		pStop, pCode, pDir = "?1", "?2", "?3"
	}
	dirClause := ""
	if dir >= 0 {
		dirClause = " AND t.direction_id = " + pDir
		args = append(args, dir)
	}
	q := activeCTE + `, here(stop_id) AS (
		    SELECT stop_id FROM stops WHERE stop_id = ` + pStop + `
		    UNION SELECT stop_id FROM stops WHERE parent_station = ` + pStop + `
		    UNION SELECT s2.stop_id FROM stops s1 JOIN stops s2
		      ON s1.parent_station != '' AND s2.parent_station = s1.parent_station
		      WHERE s1.stop_id = ` + pStop + `
		  )
		  SELECT DISTINCT COALESCE(st.departure_sec, st.arrival_sec)
		  FROM stop_times st
		  JOIN here h ON h.stop_id = st.stop_id
		  JOIN trips t ON t.trip_id = st.trip_id
		  JOIN routes r ON r.route_id = t.route_id
		  JOIN active a ON a.service_id = t.service_id
		  WHERE (LOWER(COALESCE(NULLIF(r.short_name, ''), r.route_id)) = LOWER(` + pCode + `) OR LOWER(r.route_id) = LOWER(` + pCode + `))
		    AND COALESCE(st.departure_sec, st.arrival_sec) IS NOT NULL` + dirClause + `
		    AND ` + notLastCond + `
		  ORDER BY 1`
	rows, err := t.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var sec int
		if err := rows.Scan(&sec); err == nil {
			out = append(out, sec)
		}
	}
	return out, rows.Err()
}

// dayScheduleSecsStrict runs Pass 1 only (strict active calendar + calendar_dates
// on sampleDay) without invoking expired-calendar or past-date fallbacks.
func (t *rtTimetable) dayScheduleSecsStrict(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) ([]int, error) {
	date := sampleDay.Format("20060102")
	col := gtfsWeekdayColumn[sampleDay.Weekday()]
	return t.queryDayScheduleSecs(ctx, code, stopID, dir, col, date, false)
}

// dayScheduleSecsFallback runs horizon-gated fallbacks after strict active probing
// yields no trips. When feedExpired is false (active feed), Pass 2 and past-date
// Pass 3 are blocked so non-operating day types stay empty with calendarExpired=false,
// while forward-looking Pass 3 remains available for active calendar_dates-only feeds
// with single-day gaps (filtering out public holidays on regular weekdays).
func (t *rtTimetable) dayScheduleSecsFallback(ctx context.Context, code, stopID string, dir int, sampleDay time.Time, feedExpired bool) ([]int, bool, error) {
	date := sampleDay.Format("20060102")
	col := gtfsWeekdayColumn[sampleDay.Weekday()]

	if feedExpired {
		// Pass 2: Fallback for expired static calendars (e.g. TMESA Terrassa NAP 1175).
		fb, err := t.queryDayScheduleSecs(ctx, code, stopID, dir, col, date, true)
		if err != nil {
			return nil, false, err
		}
		if len(fb) > 0 {
			return fb, true, nil
		}
	}
	// Pass 3: Fallback for calendar_dates-only feeds (e.g. Generalitat interurban
	// or TMG Girona services whose calendar.days are all 0 and active dates live in
	// calendar_dates with gaps). Filter out public holidays on regular weekdays so
	// holiday-only exceptions never pollute weekday timetables, and only allow past
	// dates when the agency feed horizon is expired.
	skipHolidays := ordinaryDay(sampleDay)
	repDate, isPast := t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, sampleDay, skipHolidays, feedExpired)
	if repDate != "" && repDate != date {
		fb2, err2 := t.queryDayScheduleSecs(ctx, code, stopID, dir, gtfsDateColumn(repDate), repDate, false)
		if err2 == nil && len(fb2) > 0 {
			return fb2, isPast || feedExpired, nil
		}
	}
	return nil, false, nil
}

// dayScheduleSecsForHorizon runs strict active probing followed by horizon-gated fallback.
func (t *rtTimetable) dayScheduleSecsForHorizon(ctx context.Context, code, stopID string, dir int, sampleDay time.Time, feedExpired bool) ([]int, bool, error) {
	secs, err := t.dayScheduleSecsStrict(ctx, code, stopID, dir, sampleDay)
	if err != nil {
		return nil, false, err
	}
	if len(secs) > 0 {
		return secs, false, nil
	}
	return t.dayScheduleSecsFallback(ctx, code, stopID, dir, sampleDay, feedExpired)
}

// dayScheduleSecs queries all scheduled departure seconds (from service-day 00:00)
// for (code, stopID, dir) on sampleDay, gating expired fallbacks on the cached
// agency feed horizon.
func (t *rtTimetable) dayScheduleSecs(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) ([]int, bool, error) {
	h := t.feedHorizon(ctx)
	_, status := classifyGtfsFeedHorizon(h.scheduleEndDate(), sampleDay, gtfsExpiringSoonDays)
	return t.dayScheduleSecsForHorizon(ctx, code, stopID, dir, sampleDay, status == "expired")
}

func (t *rtTimetable) findNearestMatchingCalendarDate(ctx context.Context, code, stopID string, dir int, sampleDay time.Time) (string, bool) {
	return t.findNearestMatchingCalendarDateOpts(ctx, code, stopID, dir, sampleDay, false, true)
}

// daySecs resolves scheduled departure seconds for sampleDay from the preloaded
// batch, gating expired fallbacks on the cached agency feed horizon (matching
// dayScheduleSecs).
func (b *stopScheduleBatch) daySecs(sampleDay time.Time) ([]int, bool) {
	if b == nil || len(b.byService) == 0 {
		return nil, false
	}
	_, status := classifyGtfsFeedHorizon(b.horizonEnd, sampleDay, gtfsExpiringSoonDays)
	return b.daySecsForHorizon(sampleDay, status == "expired")
}

func getTripStopTime(lineID, direction, originDep, stopID, dayType, season string) (float64, bool) {
	return tripStopTimeFrom(getDirectionSchedule(lineID, direction, dayType, season), originDep, stopID)
}

func approximateWalk(from, to []float64, speed float64) (*walkResult, error) {
	if !validLatLon(from) || !validLatLon(to) || !isFinite(speed) || speed <= 0 {
		return nil, errInvalidWalk
	}
	return buildApproximateWalk(from, to, straightWalkM(from, to), speed), nil
}

// stringIndexOf is list.findIndex(x => String(x) === id).
func stringIndexOf(list []any, id string) int {
	for i, x := range list {
		if jsString(x) == id {
			return i
		}
	}
	return -1
}

func fallbackRideSec(leg *Obj) float64 {
	return math.Max(minRideSec, jsNumber(or(leg.Get("durationMinutes"), 3.0))*60)
}

// journeyOf reads a journey back from its JSON object.
func journeyOf(itin *Obj) *journey {
	j := &journey{object: func() *Obj { return itin }}
	legs := itin.Arr("legs")
	j.legs = make([]journeyLeg, len(legs))
	for i, lr := range legs {
		leg := lr.(*Obj)
		j.legs[i] = journeyLeg{
			lineID: leg.Str("lineId"), direction: leg.Str("direction"),
			fromID: leg.ObjAt("fromStop").Str("id"), toID: leg.ObjAt("toStop").Str("id"),
			fallbackSec: fallbackRideSec(leg),
		}
	}
	j.transfers = math.Max(0, float64(len(legs)-1))
	if v, ok := itin.Get("transfersCount").(float64); ok && isFinite(v) {
		j.transfers = v
	}
	for i, field := range walkFields {
		wo := objField(itin, field)
		if wo == nil {
			continue
		}
		wk := &j.walks[i]
		wk.present = true
		wk.from, _ = wo.Get("from").([]float64)
		wk.to, _ = wo.Get("to").([]float64)
		wk.meters = jsNumber(wo.Get("distanceMeters"))
		wk.seconds = durationSecondsOf(wo)
		wk.approx = truthy(wo.Get("approximate"))
	}
	return j
}

// evaluateJourneys times candidates given as JSON objects.
func evaluateJourneys(w *World, candidates []*Obj, trk *MataroTracker, opt planOptions) ([]*Obj, error) {
	js := make([]*journey, len(candidates))
	for i, itin := range candidates {
		js[i] = journeyOf(itin)
	}
	x, js, err := timeJourneys(w, js, trk, opt)
	if err != nil {
		return nil, err
	}
	return x.itineraries(js, opt), nil
}

// fetchTimetablePage downloads a page and decodes it as ISO-8859-1.
func fetchTimetablePage(u string) (string, error) {
	return fetchTimetablePageCtx(context.Background(), u)
}

// scrapeSeasons returns {seasons} or {error}; a download failure is an error.
func scrapeSeasons(current any, fetch func(string) (string, error)) (*Obj, error) {
	return scrapeSeasonsCtx(context.Background(), current, func(ctx context.Context, u string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return fetch(u)
	})
}

func (c *SiriClient) parseArrivals(envelope string) ([]any, error) {
	return c.parseArrivalsCtx(c.worldContext(), envelope)
}

func (c *SiriClient) newSoapRequest(action, soapXML, userAgent string) (*http.Request, error) {
	return c.newSoapRequestCtx(context.Background(), action, soapXML, userAgent)
}

func (c *SiriClient) postSoap(action, soapXML, userAgent string) (int, string, error) {
	return c.postSoapCtx(c.worldContext(), action, soapXML, userAgent)
}

// callSoap posts one envelope the way https.request does (3.5 s idle timeout).
// It runs with the world unlocked.
func (c *SiriClient) callSoap(action, soapXML string) (int, string, error) {
	return c.callSoapCtx(c.worldContext(), action, soapXML)
}

func (c *SiriClient) coalesce(key string, fn func() *[]any) *[]any {
	return c.coalesceCtx(c.worldContext(), key, fn)
}

func (c *SiriClient) parseVehicles(lineRef, ts, envelope string) ([]any, error) {
	return c.parseVehiclesCtx(c.worldContext(), lineRef, ts, envelope)
}

func newMataroTracker(w *World) *MataroTracker {
	return newMataroTrackerWithStatic(w, nil)
}

func (t *MataroTracker) recordVehicleState(v *Obj) {
	t.recordVehicleStateWithLastSeen(v, Undefined)
}

func (t *MataroTracker) fetchStopArrivals(stopID, lineID, direction any) []any {
	sID := t.normalizeStopId(stopID)
	deps := t.getStopDepartures(sID, lineID, direction, O())
	if a, ok := deps.Get("departures").([]any); ok {
		return a
	}
	return []any{}
}

func resetAvisosDetailCache() {
	avisosDetailCacheMu.Lock()
	avisosDetailCache = map[string]avisoDetailCacheEntry{}
	avisosDetailCacheMu.Unlock()
}

func fetchAvisoDetailPage(client *http.Client, detailURL string) (string, string, bool, error) {
	return fetchAvisoDetailPageCtx(context.Background(), client, detailURL)
}

// fetchAvisosOnline downloads and parses the portal page; nil on any failure.
func fetchAvisosOnline() []any {
	return fetchAvisosOnlineCtx(context.Background())
}

// findNearestSegment finds the stop segment a position is on and its progress.
func (t *MataroTracker) findNearestSegment(lat, lon float64, stops []*Obj) *Obj {
	return t.segmentFromStop(lat, lon, stops, nearestStopIndex(lat, lon, stops))
}

func (b *upstreamBackoff) reset(key string) {
	b.recordSuccess(key)
}

func (b *upstreamBackoff) resetAll() {
	b.mu.Lock()
	clear(b.entries)
	b.mu.Unlock()
}

func newWorker(out func(serverMsg)) *Worker {
	return newWorkerWithStatic(out, nil)
}

type liveDelayDiskFile struct {
	Samples map[string][]liveDelaySample `json:"samples"`
	Dropped map[string]int               `json:"dropped,omitempty"`
}

// ownLiveDelays gives a test an empty store of live delays, and takes what it
// notes there away with it.
func ownLiveDelays(t *testing.T) {
	t.Helper()
	was := liveDelaysLive
	liveDelaysLive = &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	t.Cleanup(func() { liveDelaysLive = was })
}
