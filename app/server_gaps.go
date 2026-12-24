package main

// Routes: the places where buses lose their GPS.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

var reGapLine = regexp.MustCompile(`^L?[1-8]$`)

var reGapCatalogLine = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,15}$`)

var reGapVehicle = regexp.MustCompile(`^\d{3,6}$`)

var reGapCatalogVehicle = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func (s *Server) hGpsGaps(q *xreq, res *xres) error {
	days := clampHours(qv(q, "days"), 7, 30)
	// ?agency=<operator> reads that operator's GPS/signal losses (Mataró Bus,
	// Moventis, AMB Bus, Sagalés, Rodalies, FGC); without it, Mataró's buses.
	agency := ""
	if a := jsTrim(jsString(or(qv(q, "agency"), ""))); a != "" && a != mataroAgency.ID {
		if isBusGapStoreAgency(a) {
			agency = a
		} else {
			for _, op := range reportOperators {
				if op.ID == a {
					agency = a
				}
			}
		}
		if agency == "" {
			res.status = 400
			res.json(O("success", false, "error", "Unknown operator"))
			return nil
		}
	}
	signalMode := "gps"
	if strings.EqualFold(jsTrim(jsString(or(qv(q, "mode"), "gps"))), "stop") && agency == movAgencyID {
		signalMode = "stop"
	}
	rawLine := jsUpper(jsTrim(jsString(or(qv(q, "line"), "all"))))
	lineCode := ""
	if agency == "" && reGapLine.MatchString(rawLine) {
		lineCode = "L" + strings.TrimPrefix(rawLine, "L")
	} else if agency != "" && rawLine != "ALL" && reGapCatalogLine.MatchString(rawLine) {
		lineCode = rawLine
	}
	rawVehicle := jsTrim(jsString(or(qv(q, "vehicle"), "")))
	vehicleID := ""
	if agency == "" && reGapVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	} else if agency != "" && reGapCatalogVehicle.MatchString(rawVehicle) {
		vehicleID = rawVehicle
	}
	hideRaw := jsString(or(qv(q, "hide"), ""))
	hide := ""
	if hideRaw == "suspect" || hideRaw == "watch" {
		hide = hideRaw
	}
	now := float64(nowMs())
	// Server-side real-time bus feeds (Moventis GPS + per-stop, AMB GPS, Sagalés GPS).
	if isBusGapStoreAgency(agency) {
		cacheKey := fmt.Sprintf("busgap:%s:%s:%s:%s:%v", agency, signalMode, lineCode, vehicleID, days)
		if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
			res.h.Set("X-Cache", "HIT")
			res.json(cached)
			return nil
		}
		var data *Obj
		s.w.await(func() {
			data = busGapsLive.Load().hotspots(agency, signalMode, lineCode, vehicleID, days, now)
		})
		if len(data.Arr("lines")) == 0 {
			data.Set("lines", gapLinesForAgency(agency))
		}
		data.Set("availableAgencies", gapAgenciesMeta())
		body := spreadAny(O("success", true), data)
		s.storeGpsGapCache(cacheKey, body, now)
		res.h.Set("X-Cache", "MISS")
		res.json(body)
		return nil
	}
	data, status, err := s.cachedGpsGapHotspots(reqContext(q), agency, days, lineCode, vehicleID, hide)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "cells", []any{}, "gaps", []any{}, "totals", O()))
		return nil
	}
	body := spreadAny(O("success", true), data)
	body.Set("agency", or(strOrNil(agency), mataroAgency.ID))
	body.Set("signalMode", "gps")
	body.Set("lines", gapLinesForAgency(agency))
	body.Set("availableAgencies", gapAgenciesMeta())
	res.h.Set("X-Cache", string(status))
	res.json(body)
	return nil
}

// cachedGpsGapHotspots serves raw getGpsGapHotspots payloads through the shared
// 60s cache and singleflight group. Caller must hold s.w.mu.
func (s *Server) cachedGpsGapHotspots(ctx context.Context, agency string, days float64, lineCode, vehicleID, hide string) (any, cacheStatus, error) {
	if !isFinite(days) || days < 1 {
		days = 7
	} else if days > 30 {
		days = 30
	}
	agency = jsTrim(agency)
	if agency == mataroAgency.ID {
		agency = ""
	}
	rawLine := jsUpper(jsTrim(lineCode))
	normLine := ""
	if rawLine != "" && rawLine != "ALL" {
		if agency == "" && reGapLine.MatchString(rawLine) {
			normLine = "L" + strings.TrimPrefix(rawLine, "L")
		} else {
			normLine = rawLine
		}
	}
	vehicleID = jsTrim(vehicleID)
	if hide != "suspect" && hide != "watch" {
		hide = ""
	}

	keyLine, keyVeh, keyHide := normLine, vehicleID, hide
	if keyLine == "" {
		keyLine = "ALL"
	}
	if keyVeh == "" {
		keyVeh = "all"
	}
	if keyHide == "" {
		keyHide = "none"
	}
	cacheKey := keyLine + "_" + numToString(days) + "_" + keyVeh + "_" + keyHide
	if agency != "" {
		cacheKey = agency + ":" + cacheKey
	}
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		return cached, cacheHit, nil
	}
	args := O("days", days, "lineCode", normLine, "vehicleId", vehicleID, "hide", hide)
	if agency != "" {
		args.Set("agency", agency)
	}
	data, err := s.singleflightQuery(ctx, "gpsgaps:"+cacheKey, "getGpsGapHotspots", args, 15000)
	if err != nil {
		return nil, cacheMiss, err
	}
	if truthy(data) && isUndef(field(data, "error")) {
		s.storeGpsGapCache(cacheKey, data, float64(nowMs()))
	}
	return data, cacheMiss, nil
}

// gapIDs is the ?ids= list: unique positive integers, at most 12.
func gapIDs(v any) []any {
	out := []any{}
	seen := map[float64]bool{}
	for _, part := range strings.Split(jsString(or(v, "")), ",") {
		n := stringToNumber(jsTrim(part))
		if !isFinite(n) || math.Trunc(n) != n || !(n > 0) || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func gapIDsKey(ids []any) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = numToString(jsNumber(id))
	}
	return strings.Join(parts, ",")
}

func (s *Server) hGpsGapPaths(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "paths", []any{}))
		return nil
	}
	cacheKey := "paths:" + gapIDsKey(ids)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	paths, err := s.singleflightQuery(reqContext(q), "gpsgappaths:"+cacheKey, "getGpsGapPaths", O("ids", ids), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "paths", []any{}))
		return nil
	}
	if _, ok := paths.([]any); !ok {
		paths = []any{}
	}
	body := O("success", true, "paths", paths)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}

func (s *Server) hGpsGapPasses(q *xreq, res *xres) error {
	ids := gapIDs(qv(q, "ids"))
	days := clampHours(qv(q, "days"), 7, 30)
	if len(ids) == 0 {
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(O("success", true, "stops", []any{}, "buses", []any{}, "totals", nil))
		return nil
	}
	cacheKey := "passes:" + gapIDsKey(ids) + ":" + numToString(days)
	now := float64(nowMs())
	if cached, ok := cacheGetFresh(s.gpsGapCache, cacheKey, now); ok {
		res.h.Set("X-Cache", "HIT")
		res.h.Set("Cache-Control", "public, max-age=60")
		res.json(cached)
		return nil
	}
	data, err := s.singleflightQuery(reqContext(q), "gpsgappasses:"+cacheKey, "getGpsGapPasses", O("ids", ids, "days", days), 15000)
	if err != nil {
		s.sendInternalError(q, res, err, O("success", false, "buses", []any{}))
		return nil
	}
	if errMsg := field(data, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), O("success", false, "buses", []any{}))
		return nil
	}
	body := spreadAny(O("success", true), data)
	s.storeGpsGapCache(cacheKey, body, now)
	res.h.Set("X-Cache", "MISS")
	res.h.Set("Cache-Control", "public, max-age=60")
	res.json(body)
	return nil
}
