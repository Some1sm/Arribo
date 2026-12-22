package main

// FGC train series and occupancy (plan step 6.4) from FGC's open dataset
// "posicionament-dels-trens" (Geotren) on dadesobertes.fgc.cat: per train in
// service, its unit type (tipus_unitat, the series: 112, 113, 114, 115,
// 213...) and the occupancy FGC reports per car (ocupacio_<car>_percent).
// Its `ut` is the GTFS-RT vehicle id and its `id` the trip id, so it joins
// the FGC trains exactly. The dataset shares FGC's 5 000 anonymous requests
// a day with the GTFS-RT polling (about 4 130 a day): one request every
// fgcGeotrenEvery adds 480. A record older than fgcGeotrenMaxAge is not shown.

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
// requests are counted per address, and one server needs about 4 600: a second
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
	Car     string // FGC's car code, upper case (MI, RI, M1, M2...)
	Percent float64
}

// fgcUnit is what Geotren says about one train.
type fgcUnit struct {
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
		for k, v := range rec {
			if !strings.HasPrefix(k, "ocupacio_") || !strings.HasSuffix(k, "_percent") {
				continue
			}
			s, _ := v.(string)
			p, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil || p < 0 || p > 200 {
				continue
			}
			car := strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(k, "ocupacio_"), "_percent"))
			u.Cars = append(u.Cars, fgcCar{Car: car, Percent: p})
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

// fgcUnitJSON is the additive "unit" key of an FGC train (nil when Geotren
// has no fresh record for it): the series, per-car occupancy, punctuality,
// docked station, and remaining stop sequence as FGC reports them.
func fgcUnitJSON(units map[string]fgcUnit, vehicleID string, now time.Time) *Obj {
	u, ok := units[vehicleID]
	if !ok || vehicleID == "" || now.Sub(u.At) > fgcGeotrenMaxAge {
		return nil
	}
	cars := []any{}
	sum := 0.0
	for _, c := range u.Cars {
		cars = append(cars, O("car", c.Car, "percent", c.Percent))
		sum += c.Percent
	}
	var mean any
	if len(u.Cars) > 0 {
		mean = jsRound(sum / float64(len(u.Cars)))
	}
	o := O("series", strOrNil(u.Series), "occupancyPercent", mean, "cars", cars,
		"observedAt", float64(u.At.UnixMilli()), "source", "fgc_geotren")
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
