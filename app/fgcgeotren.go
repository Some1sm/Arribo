package main

// FGC train series and occupancy (plan step 6.4) from FGC's open dataset
// "posicionament-dels-trens" (Geotren) on dadesobertes.fgc.cat: per train in
// service, its unit type (tipus_unitat, the series: 112, 113, 114, 115,
// 213...) and the occupancy FGC reports per car (ocupacio_<car>_percent).
// Its `ut` is the GTFS-RT vehicle id and its `id` the trip id, so it joins
// the FGC trains exactly. The dataset shares FGC's 5 000 anonymous requests
// a day with the GTFS-RT polling (fgcbudget.go). A record older than
// fgcGeotrenMaxAge is not shown.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fgcQuota leaves FGC with its timetable only when ARRIBO_FGC_LIVE=0. The 5 000
// requests are counted per address, and one server needs about 3 900: a second
// one behind the same address (the preview) would leave both without trains.
func fgcQuota(src rtSource) rtSource {
	if os.Getenv("ARRIBO_FGC_LIVE") == "0" {
		src.vehicleURL, src.vehicleReset, src.tripURL, src.tripReset, src.alertURL, src.alertReset, src.geotrenURL = nil, nil, nil, nil, nil, nil, ""
	}
	return src
}

const (
	fgcGeotrenURL    = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/posicionament-dels-trens/records?limit=100"
	fgcGeotrenMaxAge = 7 * time.Minute
)

var fgcGeotrenEvery = 3 * time.Minute

var reFgcNextStop = regexp.MustCompile(`"parada"\s*:\s*"([^"]+)"`)

// fgcCar is one car's occupancy as FGC reports it.
type fgcCar struct {
	Car     string  // FGC's car code, upper case (MI, RI, M1, M2...)
	Percent float64 // 0..200 (-1 when percent was not reported)
	Tram    int     // FGC's discrete band: 1=low, 2=medium, 3=high (0 when absent)
}

// fgcUnit is what Geotren says about one train.
type fgcUnit struct {
	TripID      string
	Series      string
	Cars        []fgcCar
	OnTime      *bool
	StoppedAt   string
	NextStops   []string
	Origin      string
	Destination string
	Dir         string
	At          time.Time // when it was fetched
}

func fgcTramBand(tram int) string {
	switch tram {
	case 1:
		return "low"
	case 2:
		return "medium"
	case 3:
		return "high"
	default:
		return ""
	}
}

func parseFgcTram(v any) int {
	switch x := v.(type) {
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil && n >= 1 && n <= 3 {
			return n
		}
	case float64:
		n := int(x)
		if float64(n) == x && n >= 1 && n <= 3 {
			return n
		}
	}
	return 0
}

// parseGeotren reads a records answer into units by vehicle id (ut).
func parseGeotren(b []byte, at time.Time) (map[string]fgcUnit, error) {
	var r struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := map[string]fgcUnit{}
	for _, rec := range r.Results {
		ut, _ := rec["ut"].(string)
		if ut == "" {
			continue
		}
		u := fgcUnit{At: at}
		if tid, ok := rec["id"].(string); ok {
			u.TripID = strings.TrimSpace(tid)
		}
		u.Series, _ = rec["tipus_unitat"].(string)
		if st, ok := rec["estacionat_a"].(string); ok {
			u.StoppedAt = strings.TrimSpace(st)
		}
		if eh, ok := rec["en_hora"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(eh)) {
			case "true", "1", "si", "sí":
				b := true
				u.OnTime = &b
			case "false", "0", "no":
				b := false
				u.OnTime = &b
			}
		} else if ehb, ok := rec["en_hora"].(bool); ok {
			b := ehb
			u.OnTime = &b
		}
		if pp, ok := rec["properes_parades"].(string); ok && pp != "" {
			for _, m := range reFgcNextStop.FindAllStringSubmatch(pp, -1) {
				if len(m) > 1 && strings.TrimSpace(m[1]) != "" {
					u.NextStops = append(u.NextStops, strings.TrimSpace(m[1]))
				}
			}
		}
		u.Origin, _ = rec["origen"].(string)
		u.Destination, _ = rec["desti"].(string)
		u.Dir, _ = rec["dir"].(string)
		carsByName := map[string]*fgcCar{}
		getCar := func(name string) *fgcCar {
			c, ok := carsByName[name]
			if !ok {
				c = &fgcCar{Car: name, Percent: -1}
				carsByName[name] = c
			}
			return c
		}
		for k, v := range rec {
			if !strings.HasPrefix(k, "ocupacio_") {
				continue
			}
			switch {
			case strings.HasSuffix(k, "_percent"):
				var p float64
				var ok bool
				switch x := v.(type) {
				case string:
					if pf, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
						p, ok = pf, true
					}
				case float64:
					p, ok = x, true
				}
				if !ok || p < 0 || p > 200 {
					continue
				}
				car := strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(k, "ocupacio_"), "_percent"))
				getCar(car).Percent = p
			case strings.HasSuffix(k, "_tram"):
				tram := parseFgcTram(v)
				if tram == 0 {
					continue
				}
				car := strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(k, "ocupacio_"), "_tram"))
				getCar(car).Tram = tram
			}
		}
		for _, c := range carsByName {
			if c.Percent >= 0 || c.Tram > 0 {
				u.Cars = append(u.Cars, *c)
			}
		}
		sort.Slice(u.Cars, func(i, j int) bool { return u.Cars[i].Car < u.Cars[j].Car })
		out[ut] = u
	}
	return out, nil
}

// pollGeotren refreshes the units with offset pagination; a failure keeps the
// last snapshot (which ages out after fgcGeotrenMaxAge).
func (p *rtPoller) pollGeotren(ctx context.Context) error {
	now := time.Now()
	merged := map[string]fgcUnit{}
	const pageLimit = 100
	const maxPages = 5
	for page := 0; page < maxPages; page++ {
		u := p.src.geotrenURL
		if page > 0 {
			sep := "&"
			if !strings.Contains(u, "?") {
				sep = "?"
			}
			u = fmt.Sprintf("%s%soffset=%d", u, sep, page*pageLimit)
		}
		b, err := rtFetchAuthWithNow(ctx, u, "", p.backoffGuard().now)
		if err != nil {
			log.Printf("[GTFS-RT] %s: geotren fetch failed (page %d): %v", p.src.AgencyID, page, err)
			if page > 0 && len(merged) > 0 {
				p.geotren.Store(&merged)
			}
			return err
		}
		units, err := parseGeotren(b, now)
		if err != nil {
			log.Printf("[GTFS-RT] %s: geotren parse failed (page %d): %v", p.src.AgencyID, page, err)
			if page > 0 && len(merged) > 0 {
				p.geotren.Store(&merged)
			}
			return err
		}
		for k, v := range units {
			merged[k] = v
		}
		if len(units) < pageLimit {
			break
		}
	}
	p.geotren.Store(&merged)
	return nil
}

// fgcUnitObj formats one fresh fgcUnit as the additive "unit" JSON object.
func fgcUnitObj(u fgcUnit, now time.Time) *Obj {
	if now.Sub(u.At) > fgcGeotrenMaxAge {
		return nil
	}
	cars := []any{}
	pctSum, pctN := 0.0, 0
	tramSum, tramN := 0, 0
	for _, c := range u.Cars {
		co := O("car", c.Car)
		if c.Percent >= 0 {
			co.Set("percent", c.Percent)
			pctSum += c.Percent
			pctN++
		}
		if band := fgcTramBand(c.Tram); band != "" {
			co.Set("band", band)
			tramSum += c.Tram
			tramN++
		}
		cars = append(cars, co)
	}
	var mean any
	if pctN > 0 {
		mean = jsRound(pctSum / float64(pctN))
	}
	o := O("series", strOrNil(u.Series), "occupancyPercent", mean, "cars", cars,
		"observedAt", float64(u.At.UnixMilli()), "source", "fgc_geotren")
	if tramN > 0 {
		avgTram := int(jsRound(float64(tramSum) / float64(tramN)))
		if band := fgcTramBand(avgTram); band != "" {
			o.Set("occupancyBand", band)
		}
	}
	if u.OnTime != nil {
		o.Set("onTime", *u.OnTime)
	}
	if u.StoppedAt != "" {
		o.Set("stoppedAt", u.StoppedAt)
	}
	if len(u.NextStops) > 0 {
		ns := make([]any, len(u.NextStops))
		for i, s := range u.NextStops {
			ns[i] = s
		}
		o.Set("nextStops", ns)
	}
	if u.Origin != "" {
		o.Set("origin", u.Origin)
	}
	if u.Destination != "" {
		o.Set("destination", u.Destination)
	}
	return o
}

// fgcUnitJSON is the additive "unit" key of an FGC train (nil when Geotren
// has no fresh record for it): the series, per-car occupancy, punctuality,
// docked station, and remaining stop sequence as FGC reports them.
func fgcUnitJSON(units map[string]fgcUnit, vehicleID string, now time.Time) *Obj {
	if vehicleID == "" {
		return nil
	}
	u, ok := units[vehicleID]
	if !ok {
		return nil
	}
	return fgcUnitObj(u, now)
}

// fgcUnitForDeparture matches an FGC departure by vehicle id first, then by
// Geotren trip id (rec["id"]).
func fgcUnitForDeparture(units map[string]fgcUnit, tripID, vehicleID string, now time.Time) *Obj {
	if len(units) == 0 {
		return nil
	}
	if u := fgcUnitJSON(units, vehicleID, now); u != nil {
		return u
	}
	if tripID == "" {
		return nil
	}
	for _, u := range units {
		if u.TripID == tripID {
			return fgcUnitObj(u, now)
		}
	}
	return nil
}
