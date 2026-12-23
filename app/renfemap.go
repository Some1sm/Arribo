package main

// Renfe's public web-map JSON feeds (plan steps 3.1, 3.2, 3.4):
//   - Commuter map (flota.json): núcleo 50 (Rodalies de Catalunya) gives
//     nextVia / via (announced platform) and accesible (wheelchair flag).
//   - Long-distance map (flotaLD.json): gives mat (physical unit numbers,
//     comma-separated when coupled), codProduct, p (platform) and accesible
//     for Catalan regional trains (R11, R13-R17, RG1, RL3/RL4, RT1/RT2).
//
// Both feeds are undocumented unofficial sources behind Renfe's public visors.
// Gated behind ARRIBO_RENFE_MAP=1, polled gently every 30 s, and every field
// derived from them is tagged source="renfe_visor_unofficial" so the UI labels
// it "font no oficial". Official GTFS-RT fields always win when present.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	renfeFlotaURL        = "https://tiempo-real.renfe.com/renfe-visor/flota.json"
	renfeFlotaLDURL      = "https://tiempo-real.largorecorrido.renfe.com/renfe-visor/flotaLD.json"
	renfeMapMaxAge       = 3 * time.Minute
	renfeMapSourceTag    = "renfe_visor_unofficial"
	renfeCataloniaNucleo = "50"
)

var renfeMapEvery = 30 * time.Second

func renfeMapEnabled() bool {
	return os.Getenv("ARRIBO_RENFE_MAP") == "1"
}

type renfeFlotaTrain struct {
	CodTren           string
	TripID            string
	CodLinea          string
	Via               string
	NextVia           string
	CodEstAct         string
	CodEstSig         string
	CodEstOrig        string
	CodEstDest        string
	PorAvanc          string // "E" = at station (STOPPED_AT), "A" = advancing (IN_TRANSIT_TO)
	HoraLlegadaSigEst string
	DelayMins         *float64
	Lat               float64
	Lon               float64
	Accessible        *bool
}

type renfeLDTrain struct {
	CodComercial      string
	Units             []string
	Series            string
	ProductCode       int
	Platform          string
	CodEstAnt         string
	CodEstSig         string
	CodOrigen         string
	CodDestino        string
	HoraLlegadaSigEst string
	DelayMins         *float64
	Lat               float64
	Lon               float64
	ObservedSec       int64
	Accessible        *bool
}

type renfeMapSnapshot struct {
	Commuter   map[string]renfeFlotaTrain // keyed by codTren (5-digit train number)
	LD         map[string]renfeLDTrain    // keyed by codComercial (5-digit train number)
	At         time.Time                  // latest successful fetch (legacy/compat)
	CommuterAt time.Time
	LDAt       time.Time
}

func (m *renfeMapSnapshot) commuterFresh(now time.Time) bool {
	if m == nil {
		return false
	}
	t := m.CommuterAt
	if t.IsZero() {
		t = m.At
	}
	return !t.IsZero() && now.Sub(t) <= renfeMapMaxAge
}

func (m *renfeMapSnapshot) ldFresh(now time.Time) bool {
	if m == nil {
		return false
	}
	t := m.LDAt
	if t.IsZero() {
		t = m.At
	}
	return !t.IsZero() && now.Sub(t) <= renfeMapMaxAge
}

// fresh reports whether an individual flotaLD.json train's ObservedSec (when
// present) is within renfeMapMaxAge of now.
func (ld renfeLDTrain) fresh(now time.Time) bool {
	if ld.ObservedSec <= 0 {
		return true
	}
	return now.Sub(time.Unix(ld.ObservedSec, 0)) <= renfeMapMaxAge
}

// parseRenfeFlota parses Renfe's commuter visor flota.json, keeping only
// núcleo 50 (Rodalies de Catalunya).
func parseRenfeFlota(b []byte) (map[string]renfeFlotaTrain, error) {
	var doc struct {
		Trenes []struct {
			TripID            string  `json:"tripId"`
			CodTren           string  `json:"codTren"`
			CodLinea          string  `json:"codLinea"`
			Nucleo            string  `json:"nucleo"`
			Via               string  `json:"via"`
			NextVia           string  `json:"nextVia"`
			CodEstAct         string  `json:"codEstAct"`
			CodEstSig         string  `json:"codEstSig"`
			CodEstOrig        string  `json:"codEstOrig"`
			CodEstDest        string  `json:"codEstDest"`
			PorAvanc          string  `json:"porAvanc"`
			RetrasoMin        string  `json:"retrasoMin"`
			HoraLlegadaSigEst string  `json:"horaLlegadaSigEst"`
			Latitud           float64 `json:"latitud"`
			Longitud          float64 `json:"longitud"`
			Accessible        *bool   `json:"accesible"`
		} `json:"trenes"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	out := map[string]renfeFlotaTrain{}
	for _, t := range doc.Trenes {
		if strings.TrimSpace(t.Nucleo) != renfeCataloniaNucleo {
			continue
		}
		num := strings.TrimSpace(t.CodTren)
		if num == "" {
			continue
		}
		var dPtr *float64
		if s := strings.TrimSpace(t.RetrasoMin); s != "" {
			if v, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
				dPtr = &v
			}
		}
		out[num] = renfeFlotaTrain{
			CodTren:           num,
			TripID:            strings.TrimSpace(t.TripID),
			CodLinea:          strings.TrimSpace(t.CodLinea),
			Via:               strings.TrimSpace(t.Via),
			NextVia:           strings.TrimSpace(t.NextVia),
			CodEstAct:         strings.TrimSpace(t.CodEstAct),
			CodEstSig:         strings.TrimSpace(t.CodEstSig),
			CodEstOrig:        strings.TrimSpace(t.CodEstOrig),
			CodEstDest:        strings.TrimSpace(t.CodEstDest),
			PorAvanc:          strings.ToUpper(strings.TrimSpace(t.PorAvanc)),
			HoraLlegadaSigEst: strings.TrimSpace(t.HoraLlegadaSigEst),
			DelayMins:         dPtr,
			Lat:               t.Latitud,
			Lon:               t.Longitud,
			Accessible:        t.Accessible,
		}
	}
	return out, nil
}

// parseRenfeFlotaLD parses Renfe's long-distance visor flotaLD.json.
func parseRenfeFlotaLD(b []byte) (map[string]renfeLDTrain, error) {
	var doc struct {
		Trenes []struct {
			CodComercial      string  `json:"codComercial"`
			CodProduct        int     `json:"codProduct"`
			CodEstAnt         string  `json:"codEstAnt"`
			CodEstSig         string  `json:"codEstSig"`
			CodOrigen         string  `json:"codOrigen"`
			CodDestino        string  `json:"codDestino"`
			HoraLlegadaSigEst string  `json:"horaLlegadaSigEst"`
			UltRetraso        string  `json:"ultRetraso"`
			Latitud           float64 `json:"latitud"`
			Longitud          float64 `json:"longitud"`
			Time              int64   `json:"time"`
			Platform          string  `json:"p"`
			Mat               string  `json:"mat"`
			Accessible        *bool   `json:"accesible"`
		} `json:"trenes"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	out := map[string]renfeLDTrain{}
	for _, t := range doc.Trenes {
		num := strings.TrimSpace(t.CodComercial)
		if num == "" {
			continue
		}
		var units []string
		for _, part := range strings.Split(t.Mat, ",") {
			if u := strings.TrimSpace(part); u != "" {
				units = append(units, u)
			}
		}
		series := ""
		if len(units) > 0 {
			series = renfeUnitSeries(units[0])
		}
		var dPtr *float64
		if s := strings.TrimSpace(t.UltRetraso); s != "" {
			if v, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
				dPtr = &v
			}
		}
		out[num] = renfeLDTrain{
			CodComercial:      num,
			Units:             units,
			Series:            series,
			ProductCode:       t.CodProduct,
			Platform:          strings.TrimSpace(t.Platform),
			CodEstAnt:         strings.TrimSpace(t.CodEstAnt),
			CodEstSig:         strings.TrimSpace(t.CodEstSig),
			CodOrigen:         strings.TrimSpace(t.CodOrigen),
			CodDestino:        strings.TrimSpace(t.CodDestino),
			HoraLlegadaSigEst: strings.TrimSpace(t.HoraLlegadaSigEst),
			DelayMins:         dPtr,
			Lat:               t.Latitud,
			Lon:               t.Longitud,
			ObservedSec:       t.Time,
			Accessible:        t.Accessible,
		}
	}
	return out, nil
}

// renfeUnitSeries extracts the 3-digit series code from a Renfe unit number
// (e.g. "449027" -> "449", "470095" -> "470").
func renfeUnitSeries(unit string) string {
	u := strings.TrimSpace(unit)
	if len(u) < 3 {
		return ""
	}
	for i := 0; i < 3; i++ {
		if u[i] < '0' || u[i] > '9' {
			return ""
		}
	}
	return u[:3]
}

// renfeTrainNumber recovers the 5-digit train number from a vehicle label
// ("R2S-25547-PLATF.(11)"), Rodalies static trip id ("5127M15916R11"), or LD id.
// The label first: Renfe's web map has its number, and a few trips of the
// timetable have another one ("5156X30531R15" is the train "R15-15031").
func renfeTrainNumber(tripID, label string) string {
	if m := reLabelNumber.FindStringSubmatch(label); m != nil {
		return m[1]
	}
	if m := reStaticNumber.FindStringSubmatch(tripID); m != nil {
		return m[1]
	}
	return ldTrainNumber(tripID, label)
}

// pollRenfeMap fetches flota.json and flotaLD.json independently; a transient
// error on one keeps the other's fresh data.
func (p *rtPoller) pollRenfeMap(ctx context.Context) error {
	now := time.Now()
	prev := p.renfeMap.Load()
	next := &renfeMapSnapshot{At: now}
	updated := false
	var firstErr error

	if p.src.renfeMapURL != "" {
		commuterKey := "rt:" + p.src.AgencyID + ":renfemap:commuter"
		if b, err := p.rtFetchGuarded(ctx, commuterKey, p.src.renfeMapURL, renfeMapEvery); err != nil {
			if !errors.Is(err, errRTSubfeedCooldown) {
				log.Printf("[GTFS-RT] %s: flota.json fetch failed: %v", p.src.AgencyID, err)
			}
			firstErr = err
			if prev != nil {
				next.Commuter = prev.Commuter
				next.CommuterAt = prev.CommuterAt
			}
		} else if m, err := parseRenfeFlota(b); err != nil {
			log.Printf("[GTFS-RT] %s: flota.json parse failed: %v", p.src.AgencyID, err)
			firstErr = err
			if prev != nil {
				next.Commuter = prev.Commuter
				next.CommuterAt = prev.CommuterAt
			}
		} else {
			next.Commuter = m
			next.CommuterAt = now
			updated = true
		}
	}

	if p.src.renfeMapLDURL != "" {
		ldKey := "rt:" + p.src.AgencyID + ":renfemap:ld"
		if b, err := p.rtFetchGuarded(ctx, ldKey, p.src.renfeMapLDURL, renfeMapEvery); err != nil {
			if !errors.Is(err, errRTSubfeedCooldown) {
				log.Printf("[GTFS-RT] %s: flotaLD.json fetch failed: %v", p.src.AgencyID, err)
			}
			if firstErr == nil {
				firstErr = err
			}
			if prev != nil {
				next.LD = prev.LD
				next.LDAt = prev.LDAt
			}
		} else if m, err := parseRenfeFlotaLD(b); err != nil {
			log.Printf("[GTFS-RT] %s: flotaLD.json parse failed: %v", p.src.AgencyID, err)
			if firstErr == nil {
				firstErr = err
			}
			if prev != nil {
				next.LD = prev.LD
				next.LDAt = prev.LDAt
			}
		} else {
			next.LD = m
			next.LDAt = now
			updated = true
		}
	}

	if updated {
		p.renfeMap.Store(next)
		return nil
	}
	return firstErr
}

// renfeMapPlatformFor returns the platform announced in Renfe's unofficial
// visor feeds for a train at/approaching stopID ("" when absent or stale).
func renfeMapPlatformFor(m *renfeMapSnapshot, tripID, label, stopID, status string, now time.Time) string {
	if m == nil {
		return ""
	}
	num := renfeTrainNumber(tripID, label)
	if num == "" {
		return ""
	}
	if m.commuterFresh(now) {
		if c, ok := m.Commuter[num]; ok {
			if status == "STOPPED_AT" && c.Via != "" && (stopID == "" || c.CodEstAct == "" || c.CodEstAct == stopID) {
				return c.Via
			}
			if c.NextVia != "" && (stopID == "" || c.CodEstSig == "" || c.CodEstSig == stopID) {
				return c.NextVia
			}
			if stopID != "" && c.CodEstAct == stopID && c.Via != "" {
				return c.Via
			}
		}
	}
	if m.ldFresh(now) {
		if ld, ok := m.LD[num]; ok && ld.fresh(now) && ld.Platform != "" {
			if stopID == "" || ld.CodEstSig == "" || ld.CodEstSig == stopID {
				return ld.Platform
			}
		}
	}
	return ""
}

// renfeMapUnitJSON builds the additive "unit" object for a Rodalies regional
// train found in flotaLD.json, enriched with static facts from renfe_fleet.json.
func renfeMapUnitJSON(m *renfeMapSnapshot, tripID, label string, now time.Time) *Obj {
	if !m.ldFresh(now) {
		return nil
	}
	num := renfeTrainNumber(tripID, label)
	if num == "" {
		return nil
	}
	ld, ok := m.LD[num]
	if !ok || !ld.fresh(now) || len(ld.Units) == 0 {
		return nil
	}
	units := make([]any, len(ld.Units))
	for i, u := range ld.Units {
		units[i] = u
	}
	obsAt := m.LDAt
	if obsAt.IsZero() {
		obsAt = m.At
	}
	o := O(
		"series", strOrNil(ld.Series),
		"units", units,
		"coupledCount", float64(len(ld.Units)),
		"observedAt", float64(obsAt.UnixMilli()),
		"source", renfeMapSourceTag,
		"unofficial", true,
	)
	if spec, ok := renfeSeriesSpecFor(ld.Series); ok {
		if spec.Manufacturer != "" {
			o.Set("manufacturer", spec.Manufacturer)
		}
		if spec.Cars != nil {
			o.Set("cars", spec.Cars)
		}
		if spec.LowFloor != nil {
			o.Set("lowFloor", spec.LowFloor)
		}
	}
	return o
}

// renfeMapAccessible returns the wheelchair accessibility flag from Renfe's
// visor feeds when explicitly reported (nil when unknown or stale).
func renfeMapAccessible(m *renfeMapSnapshot, tripID, label string, now time.Time) *bool {
	if m == nil {
		return nil
	}
	num := renfeTrainNumber(tripID, label)
	if num == "" {
		return nil
	}
	if m.commuterFresh(now) {
		if c, ok := m.Commuter[num]; ok && c.Accessible != nil {
			return c.Accessible
		}
	}
	if m.ldFresh(now) {
		if ld, ok := m.LD[num]; ok && ld.fresh(now) && ld.Accessible != nil {
			return ld.Accessible
		}
	}
	return nil
}

// renfeMapDelayFor returns the live delay (minutes) reported by Renfe's
// unofficial visor feeds when official GTFS-RT has no update for the train.
func renfeMapDelayFor(m *renfeMapSnapshot, tripID, label string, now time.Time) (float64, bool) {
	if m == nil {
		return 0, false
	}
	num := renfeTrainNumber(tripID, label)
	if num == "" {
		return 0, false
	}
	if m.commuterFresh(now) {
		if c, ok := m.Commuter[num]; ok && c.DelayMins != nil {
			return *c.DelayMins, true
		}
	}
	if m.ldFresh(now) {
		if ld, ok := m.LD[num]; ok && ld.fresh(now) && ld.DelayMins != nil {
			return *ld.DelayMins, true
		}
	}
	return 0, false
}

// renfeMapStatusFor maps Renfe's porAvanc ("E"=at station, "A"=advancing) to
// GTFS-RT currentStatus strings when official GTFS-RT omits currentStatus.
func renfeMapStatusFor(m *renfeMapSnapshot, tripID, label string, now time.Time) string {
	if !m.commuterFresh(now) {
		return ""
	}
	num := renfeTrainNumber(tripID, label)
	if num == "" {
		return ""
	}
	if c, ok := m.Commuter[num]; ok {
		switch c.PorAvanc {
		case "E":
			return "STOPPED_AT"
		case "A":
			return "IN_TRANSIT_TO"
		}
	}
	return ""
}

// renfeMapFallbackBuses builds read-only fallback train markers from Renfe's
// unofficial flota.json ONLY when official GTFS-RT vehicle_positions.pb returns
// zero active trains for a Rodalies line. Never written to SQLite history.db.
func renfeMapFallbackBuses(m *renfeMapSnapshot, info operatorInfo, lineCode, ref string, now time.Time) []any {
	if !m.commuterFresh(now) {
		return nil
	}
	want := strings.ToUpper(strings.TrimSpace(lineCode))
	if want == "" {
		return nil
	}
	obsAt := m.CommuterAt
	if obsAt.IsZero() {
		obsAt = m.At
	}
	ageSec := math.Max(0, math.Round(now.Sub(obsAt).Seconds()))
	stale := now.Sub(obsAt) > renfeMapMaxAge
	var out []any
	for _, c := range m.Commuter {
		if !strings.EqualFold(c.CodLinea, want) {
			continue
		}
		if c.Lat == 0 && c.Lon == 0 {
			continue
		}
		var dMins any
		if c.DelayMins != nil {
			dMins = *c.DelayMins
		}
		status, badge := railDelayLabel(dMins, false)
		curStatus := ""
		if c.PorAvanc == "E" {
			curStatus = "STOPPED_AT"
		} else if c.PorAvanc == "A" {
			curStatus = "IN_TRANSIT_TO"
		}
		o := O(
			"vehicleId", c.CodTren,
			"tripId", strOrNil(c.TripID),
			"lineId", ref,
			"lineCode", lineCode,
			"lat", c.Lat,
			"lon", c.Lon,
			"currentStatus", strOrNil(curStatus),
			"platform", strOrNil(orStr(c.NextVia, c.Via)),
			"delayMins", dMins,
			"delayMinutes", dMins,
			"delayStatus", status,
			"delayBadgeText", badge,
			"delayFormatted", badge,
			"delaySource", renfeMapSourceTag,
			"source", renfeMapSourceTag,
			"positionSource", renfeMapSourceTag,
			"unofficial", true,
			"isRealTime", !stale,
			"isGhostVehicle", false,
			"isEstimated", false,
			"isTheoretical", false,
			"stale", stale,
			"ageSec", ageSec,
			"observedAt", float64(obsAt.UnixMilli()),
			"agency", info.Name,
			"attribution", trainAttribution[info.ID],
		)
		if c.Accessible != nil {
			o.Set("accessible", *c.Accessible)
		}
		out = append(out, o)
	}
	return out
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
