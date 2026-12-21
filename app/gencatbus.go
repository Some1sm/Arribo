package main

// Generalitat de Catalunya interurban bus GTFS (open data, no API key):
//   https://territori.gencat.cat/.../busos-interurbans-GTFS.zip
//
// Scoped to the Barcelona ATM / Vallès / Maresme / Garraf / Baix Llobregat
// bounding box so every interurban bus relayed by AMB's live GPS feed (e.g.
// 221 Sabadell-Caldes-Bigues, Vallès Oriental/Occidental Sagalés/Monbus/TGO
// lines, etc.) gets its real road shape, stops, timetable, and single-line
// view without bloating memory. Opt-in with ARRIBO_GENCAT_BUS=1 (on in
// compose); requires ARRIBO_GTFSRT=1. No SQLite history writes.

import (
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	gencatBusAgencyID    = "gencat_bus"
	gencatBusURL         = "https://territori.gencat.cat/web/.content/home/serveis/visors-cartografia/bases-cartografiques/infraestructures-mobilitat/autobusos-interurbans/busos-interurbans-GTFS.zip"
	gencatBusBBox        = "40.50,42.90,0.15,3.35"
	gencatBusAttribution = "Generalitat de Catalunya (dades obertes)"
)

var gencatBusOperator = operatorInfo{
	ID: gencatBusAgencyID, Name: "Bus Interurbà (Generalitat)", ShortName: "Interurbà",
	Mode: "bus", Tier: "timetable", Method: "timetable",
	Source: "Recorreguts i horaris oficials GTFS dels autobusos interurbans de tot Catalunya (Generalitat de Catalunya, incloent Pirineus, Val d'Aran, Lleida, Girona i Tarragona); posició GPS en directe per a les línies amb seguiment AMB.",
}

func gencatBusSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_GENCAT_BUS") != "1" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:     gencatBusAgencyID,
		Mode:         "bus",
		vehicleEvery: time.Minute,
		tripEvery:    time.Minute,
		staticURL:    gencatBusURL,
		staticBBox:   gencatBusBBox,
		noHistory:    true,
	}, true
}

var (
	reGencatExpresPrefix  = regexp.MustCompile(`(?i)^expr[eéè]s\.cat\s+(e\d+(?:\.\d+)?)\)?(?:\s+(.+))?$`)
	reGencatNumericPrefix = regexp.MustCompile(`^(\d{1,4}(?:\.\d+)?)\s+(.+)$`)
)

// parseGencatBusRouteCode extracts the rider-facing line code from Generalitat
// interurban GTFS routes, where route_short_name is an internal 4-digit id
// (e.g. "0498" or "L0885") and route_long_name starts with "(221) Sabadell -
// Bigues", a malformed "Expres.cat E#" prefix (e.g. "Expres.cat E4 Girona -
// Lloret" or "Expres.cat E3) Palafrugell - Girona"), or an unparenthesized
// numeric prefix (e.g. "389.2 Sant Fost centre - La Conreria").
func parseGencatBusRouteCode(shortName, longName string) (code, cleanName string) {
	shortName = strings.TrimSpace(shortName)
	longName = strings.TrimSpace(longName)
	if strings.HasPrefix(longName, "(") {
		if closeIdx := strings.IndexByte(longName, ')'); closeIdx > 1 && closeIdx <= 18 {
			inner := strings.TrimSpace(longName[1:closeIdx])
			rest := strings.TrimSpace(longName[closeIdx+1:])
			if inner != "" {
				if rest == "" {
					rest = longName
				}
				return inner, rest
			}
		}
	}
	if m := reGencatExpresPrefix.FindStringSubmatch(longName); len(m) == 3 {
		inner := strings.TrimSpace(m[1])
		rest := strings.TrimSpace(m[2])
		if inner != "" {
			if rest == "" {
				rest = longName
			}
			return inner, rest
		}
	}
	if m := reGencatNumericPrefix.FindStringSubmatch(longName); len(m) == 3 {
		inner := strings.TrimSpace(m[1])
		rest := strings.TrimSpace(m[2])
		if inner != "" && rest != "" {
			return inner, rest
		}
	}
	return shortName, longName
}

func liveRTCatalogOps() map[*rtCatalogOp]struct{} {
	liveOps := map[*rtCatalogOp]struct{}{}
	rtCatalog.Range(func(_, v any) bool {
		if c, ok := v.(*rtCatalogOp); ok && c != nil {
			liveOps[c] = struct{}{}
		}
		return true
	})
	return liveOps
}
