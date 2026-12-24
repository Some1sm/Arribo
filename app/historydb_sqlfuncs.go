package main

// The functions our SQL calls, and how SQL values become JavaScript ones.

import (
	"database/sql/driver"
	"errors"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"arribo/internal/sqlitec"
)

var sqlFuncsOnce sync.Once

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

func registerSQLFunctions() {
	sqlFuncsOnce.Do(func() {
		one := func(f func(any) (string, error)) sqlitec.Function {
			return func(args []driver.Value) (driver.Value, error) {
				return f(sqlArgToJS(args[0]))
			}
		}
		sqlitec.RegisterLocalTime("madrid_hour", "madrid_datetime", madrid, one(madridHourAny), one(madridDatetimeAny))
		sqlitec.RegisterFunction("faded_sightings", 3, func(args []driver.Value) (driver.Value, error) {
			return fadedSightings(argNum(args[0]), argNum(args[1]), argNum(args[2])), nil
		})
		sqlitec.RegisterFunction("is_telemetry_anomaly", 4, func(args []driver.Value) (driver.Value, error) {
			if !argTruthy(args[0]) {
				return 0.0, nil
			}
			name := ""
			if nv, ok := args[2].(string); ok {
				name = nv
			} else {
				name = jsString(or(sqlArgToJS(args[2]), ""))
			}
			if isTelemetryAnomalyValues(true, argNum(args[0]), argNum(args[1]), name, sqlArgToJS(args[3])) {
				return 1.0, nil
			}
			return 0.0, nil
		})
	})
}
