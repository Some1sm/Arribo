package main

import (
	"errors"
	"strings"
)

// planQueryParams holds validated timing and transit mode filter parameters
// parsed from /api/mataro/plan query strings.
type planQueryParams struct {
	timeMode    string // "depart_at" or "arrive_by"
	targetMs    float64
	depDate     any
	depTime     any
	arrDate     any
	arrTime     any
	modes       map[string]bool
	modesList   []string
	hasModeFilt bool
}

// parsePlanModes parses a comma-separated list of transit modes
// ("bus", "rail"/"train", "metro", "tram") into a canonical filter set.
// Empty input returns nil (all modes enabled).
func parsePlanModes(raw any) (map[string]bool, []string, error) {
	if isNullish(raw) {
		return nil, nil, nil
	}
	s := strings.TrimSpace(jsString(raw))
	if s == "" {
		return nil, nil, nil
	}
	parts := strings.Split(s, ",")
	set := make(map[string]bool, len(parts))
	order := []string{"bus", "rail", "metro", "tram"}
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		if tok == "train" {
			tok = "rail"
		}
		switch tok {
		case "bus", "rail", "metro", "tram":
			set[tok] = true
		default:
			return nil, nil, errors.New("Mode de transport no vàlid.")
		}
	}
	if len(set) == 0 {
		return nil, nil, nil
	}
	list := make([]string, 0, len(set))
	for _, m := range order {
		if set[m] {
			list = append(list, m)
		}
	}
	return set, list, nil
}

// parsePlanQuery parses and validates timeMode, departure/arrival date & time,
// and transit mode filters while preserving full backwards compatibility with
// callers that only pass departureDate/date and departureTime/time.
func parsePlanQuery(q *xreq, now float64) (planQueryParams, error) {
	rawMode := ""
	if v := qv(q, "timeMode"); !isNullish(v) {
		rawMode = strings.ToLower(strings.TrimSpace(jsString(v)))
	}
	depDate := or(qv(q, "departureDate"), qv(q, "date"))
	depTime := or(qv(q, "departureTime"), qv(q, "time"))
	arrDate := qv(q, "arrivalDate")
	arrTime := qv(q, "arrivalTime")

	mode := "depart_at"
	switch rawMode {
	case "", "now", "depart_at", "future":
		if rawMode == "" && (truthy(arrDate) || truthy(arrTime)) && !truthy(depDate) && !truthy(depTime) {
			mode = "arrive_by"
		} else {
			mode = "depart_at"
		}
	case "arrive_by":
		mode = "arrive_by"
	default:
		return planQueryParams{}, errors.New("Mode d'horari no vàlid.")
	}

	var targetMs float64
	var err error
	if mode == "arrive_by" {
		effDate := or(arrDate, depDate)
		effTime := or(arrTime, depTime)
		targetMs, err = requestedInstant(effDate, effTime, now)
		if err != nil {
			return planQueryParams{}, err
		}
		arrDate = effDate
		arrTime = effTime
	} else {
		targetMs, err = requestedInstant(depDate, depTime, now)
		if err != nil {
			return planQueryParams{}, err
		}
	}

	modes, modesList, err := parsePlanModes(qv(q, "modes"))
	if err != nil {
		return planQueryParams{}, err
	}

	return planQueryParams{
		timeMode:    mode,
		targetMs:    targetMs,
		depDate:     or(depDate, nil),
		depTime:     or(depTime, nil),
		arrDate:     or(arrDate, nil),
		arrTime:     or(arrTime, nil),
		modes:       modes,
		modesList:   modesList,
		hasModeFilt: len(modes) > 0,
	}, nil
}

// modeAllowed checks whether a canonical transit mode ("bus", "rail", "metro", "tram")
// is allowed by the active mode filter (nil/empty filter allows all modes).
func modeAllowed(modes map[string]bool, mode string) bool {
	if len(modes) == 0 {
		return true
	}
	if mode == "train" {
		mode = "rail"
	}
	return modes[mode]
}

// resolveScheduledLocalTime converts a Europe/Madrid wall-clock time (1-indexed
// month) to UTC epoch milliseconds, rejecting nonexistent spring-forward gap
// times and disambiguating fall-back hours to their first (CEST) occurrence.
func resolveScheduledLocalTime(y, m, d, h, mi, s int) (float64, bool) {
	candidate := float64(localTimeToUtcDate(y, m-1, d, h, mi, s))
	matches := func(v float64) bool {
		k := getDateComponents(int64(v))
		return k.Year == y && k.Month == m && k.Day == d && k.Hour%24 == h && k.Minute == mi && k.Second == s
	}
	if !matches(candidate) {
		return 0, false
	}
	if matches(candidate - 3600000) {
		return candidate - 3600000, true
	}
	return candidate, true
}
