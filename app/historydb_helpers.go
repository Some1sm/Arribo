package main

// Provenance helpers, Mataró scope filters, data version cache, Europe/Madrid
// month range math, JS-to-SQL value converters, and anomaly predicates.

import (
	"database/sql/driver"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	timesSourceDerivedLive     = "derived_timetable"
	timesSourceDerivedBackfill = "derived_timetable_backfill"
	provObserved               = "observed"
	provMixed                  = "mixed"
	provNone                   = "none"
)

func hasStoredTimes(row *Obj) bool {
	if row == nil {
		return false
	}
	return truthy(row.Get("scheduledTime")) && row.Get("scheduledTime") != "" && truthy(row.Get("actualTime")) && row.Get("actualTime") != ""
}

func classifyTimes(row *Obj) string {
	if !hasStoredTimes(row) {
		return provNone
	}
	ts := row.Get("timesSource")
	if ts == timesSourceDerivedBackfill {
		return timesSourceDerivedBackfill
	}
	if ts == timesSourceDerivedLive {
		return timesSourceDerivedLive
	}
	return provObserved
}

type provCounts struct{ observed, derived, backfill, none float64 }

func countTimesProvenance(rows []*Obj) provCounts {
	var c provCounts
	for _, r := range rows {
		switch classifyTimes(r) {
		case provObserved:
			c.observed++
		case timesSourceDerivedLive:
			c.derived++
		case timesSourceDerivedBackfill:
			c.backfill++
		default:
			c.none++
		}
	}
	return c
}

func summariseTimesProvenance(c provCounts) string {
	var present []string
	if c.observed > 0 {
		present = append(present, provObserved)
	}
	if c.derived > 0 {
		present = append(present, timesSourceDerivedLive)
	}
	if c.backfill > 0 {
		present = append(present, timesSourceDerivedBackfill)
	}
	if len(present) == 0 {
		return provNone
	}
	if len(present) == 1 {
		return present[0]
	}
	return provMixed
}

var mataroLineIDs = mataroAgency.LineIDs
var mataroLineCodes = func() []string {
	out := make([]string, len(mataroLineIDs))
	for i, id := range mataroLineIDs {
		out[i] = "L" + id
	}
	return out
}()

func quotedList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = "'" + x + "'"
	}
	return strings.Join(q, ", ")
}

// The "all lines" scope of the delay_logs and stop_visits reports: Mataró's rows
// (agency_id) on Mataró's line codes. Every row is Mataró's today, so the
// agency_id term changes no result; it keeps the reports Mataró-only once
// other operators are ingested.
var mataroScopeSQL = " AND agency_id = '" + mataroAgency.ID + "' AND (line_code IN (" + quotedList(mataroLineCodes) + ") AND line_id IN (" +
	quotedList(append(append([]string{}, mataroLineIDs...), mataroLineCodes...)) + "))"
var mataroVisitsScopeSQL = " AND agency_id = '" + mataroAgency.ID + "' AND (line_code IN (" + quotedList(mataroLineCodes) + "))"

// mataroAgencySQL keeps a per-line or per-stop Mataró query on Mataró's
// rows. stop_visits also holds the GTFS-RT operators' station visits under
// their own line codes, and FGC's L6, L7 and L8 share Mataró's codes: a
// filter on line_code alone mixed FGC trains into Mataró's lines 6-8.
var mataroAgencySQL = " AND agency_id = '" + mataroAgency.ID + "'"

func appendMataroScope(where string, isAll bool) string {
	if isAll {
		return where + mataroScopeSQL
	}
	return where
}

const (
	episodeGapMs         = 5 * 60 * 1000
	worstHourMinVisits   = 20
	snapshotContextMs    = 5 * 60 * 1000
	edgeCaseLimit        = 150
	signalMarginMs       = 60 * 1000
	inRelinkSQL          = "EXISTS (SELECT 1 FROM temp.relink_windows rw WHERE rw.vehicle_id = delay_logs.vehicle_id AND rw.line_code = UPPER(delay_logs.line_code) AND delay_logs.timestamp BETWEEN rw.from_ts AND rw.to_ts)"
	visitInRelinkSQL     = "EXISTS (SELECT 1 FROM temp.relink_windows rw WHERE rw.vehicle_id = stop_visits.vehicle_id AND rw.line_code = UPPER(stop_visits.line_code) AND stop_visits.first_ts <= rw.to_ts AND stop_visits.last_ts >= rw.from_ts)"
	defaultSnapshotHours = 6
)

func noLineStatsDB() *Obj {
	return O("totalVisits", 0.0, "totalSamples", 0.0, "sampleCount", 0.0, "avgDelayMins", nil, "maxDelayMins", nil,
		"onTimePct", nil, "earlyPct", nil, "latePct", nil, "moderateLatePct", nil, "severeLatePct", nil, "isBaseline", true)
}

var (
	dataVersionOnce sync.Once
	dataVersion     string
)

// getDataVersion: the source asks git, then package.json. The image has no
// git, so the package.json version is what production reports.
func getDataVersion() string {
	dataVersionOnce.Do(func() {
		if v := os.Getenv("ARRIBO_DATA_VERSION"); v != "" {
			dataVersion = v
			return
		}
		b, err := os.ReadFile(filepath.Join(appRoot, "package.json"))
		if err == nil {
			if pkg, ok := parseJSONValue(b).(*Obj); ok && !isUndef(pkg.Get("version")) {
				dataVersion = "v" + jsString(pkg.Get("version"))
				return
			}
		}
		dataVersion = "v3.0.0"
	})
	return dataVersion
}

func matchesMadridHour(t time.Time, yr, mo, da, hr int) bool {
	return t.Year() == yr && int(t.Month()) == mo && t.Day() == da && t.Hour() == hr && t.Minute() == 0 && t.Second() == 0
}

// toMadridUtcEpoch converts a Europe/Madrid wall-clock hour (yr-mo-da hr:00:00)
// to UTC epoch milliseconds. Nonexistent spring-forward hours return ok=false,
// and repeated autumn fall-back hours resolve to the earlier occurrence.
func toMadridUtcEpoch(yr, mo, da, hr int) (float64, bool) {
	ms := localTimeToUtcDate(yr, mo-1, da, hr, 0, 0)
	if earlier := ms - 3600000; matchesMadridHour(madridTime(earlier), yr, mo, da, hr) {
		ms = earlier
	}
	if !matchesMadridHour(madridTime(ms), yr, mo, da, hr) {
		return 0, false
	}
	return float64(ms), true
}

var reMonthStr = regexp.MustCompile(`^\d{4}-\d{2}$`)

type monthRange struct {
	Year, Month    int
	MonthStr       string
	StartTs, EndTs float64
}

func getMadridMonthRange(monthStr any) monthRange {
	var y, m int
	if s, ok := monthStr.(string); ok && reMonthStr.MatchString(s) {
		y = int(parseIntJS(s[:4]))
		m = int(parseIntJS(s[5:]))
	} else {
		t := madridTime(nowMs())
		y, m = t.Year(), int(t.Month())
	}
	nextY, nextM := y, m+1
	if m == 12 {
		nextY, nextM = y+1, 1
	}
	startTs, _ := toMadridUtcEpoch(y, m, 1, 0)
	endTs, _ := toMadridUtcEpoch(nextY, nextM, 1, 0)
	return monthRange{
		Year: y, Month: m,
		MonthStr: numToString(float64(y)) + "-" + padStart(numToString(float64(m)), 2, "0"),
		StartTs:  startTs,
		EndTs:    endTs,
	}
}

// jsDateMs is new Date(n).getTime(), ok=false for an Invalid Date.
func jsDateMs(n float64) (int64, bool) {
	if !isFinite(n) || math.Abs(n) > 8.64e15 {
		return 0, false
	}
	return int64(math.Trunc(n)), true
}

func sqlArgToJS(v driver.Value) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		return float64(x)
	case float64:
		return x
	case string:
		return v // already boxed
	case []byte:
		return string(x)
	case bool:
		if x {
			return 1.0
		}
		return 0.0
	case time.Time:
		return float64(x.UnixMilli())
	}
	return v
}

// argTruthy and argNum are truthy / Number() of a SQL function argument as
// the JS callback sees it (sqlArgToJS), without boxing the common numbers.
func argTruthy(v driver.Value) bool {
	switch x := v.(type) {
	case nil:
		return false
	case int64:
		return x != 0
	case float64:
		return truthyNum(x)
	}
	return truthy(sqlArgToJS(v))
}

func argNum(v driver.Value) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return jsNumber(sqlArgToJS(v))
}

// depotName is /cotxeres|depot|taller/ on the lower-cased name. For ASCII
// names it compares without building the lower-cased copy.
func depotName(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			l := jsLower(name)
			return strings.Contains(l, "cotxeres") || strings.Contains(l, "depot") || strings.Contains(l, "taller")
		}
	}
	return asciiContainsFold(name, "cotxeres") || asciiContainsFold(name, "depot") || asciiContainsFold(name, "taller")
}

// asciiContainsFold: ASCII s contains lower-case ASCII pat, ignoring case.
func asciiContainsFold(s, pat string) bool {
	for i := 0; i+len(pat) <= len(s); i++ {
		j := 0
		for ; j < len(pat); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != pat[j] {
				break
			}
		}
		if j == len(pat) {
			return true
		}
	}
	return false
}

var errInvalidTime = errors.New("Invalid time value")

func madridHourAny(v any) (string, error) {
	if !truthy(v) {
		return "00", nil
	}
	ms, ok := jsDateMs(jsNumber(v))
	if !ok {
		return "", errInvalidTime
	}
	return pad2(madridTime(ms).Hour()), nil
}

func madridDatetimeAny(v any) (string, error) {
	if !truthy(v) {
		return "", nil
	}
	ms, ok := jsDateMs(jsNumber(v))
	if !ok {
		return "", errInvalidTime
	}
	return madridTime(ms).Format("2006-01-02 15:04:05"), nil
}

func isTelemetryAnomalyValues(tsTruthy bool, t, d float64, stopName string, lineCode any) bool {
	if !tsTruthy {
		return false
	}
	if depotName(stopName) {
		return true
	}
	if isOutsideRevenueService(lineCode, t) {
		return true
	}
	if isFinite(d) && d >= 10 && isServiceStartup(lineCode, t, float64(startupWindowMin)) {
		return true
	}
	return false
}

func isTelemetryAnomalyAny(ts, delay, stopName, lineCode any) bool {
	if !truthy(ts) {
		return false
	}
	name := ""
	if nv, ok := stopName.(string); ok {
		name = nv
	} else {
		name = jsString(or(stopName, ""))
	}
	return isTelemetryAnomalyValues(true, jsNumber(ts), jsNumber(delay), name, lineCode)
}

// parseJSONValue is JSON.parse for a file's bytes (undefined on error).
func parseJSONValue(b []byte) any {
	v, err := parseJSON(b)
	if err != nil {
		return Undefined
	}
	return v
}
