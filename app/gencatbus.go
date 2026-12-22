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
	Source: "Recorreguts i horaris oficials GTFS dels autobusos interurbans de tot Catalunya (Generalitat de Catalunya, incloent Pirineus, Val d'Aran, Lleida, Girona i Tarragona); posició GPS només a les línies que surten a l'app de l'AMB (font no oficial); a les de Monbus, estimada amb les previsions del seu web (font no oficial).",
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
	reGencatExpresPrefix  = regexp.MustCompile(`(?i)^expr[eéè]s\.cat\s+\(?(e\d+(?:\.\d+)?)\)?(?:\s+(.+))?$`)
	reGencatNumericPrefix = regexp.MustCompile(`^(\d{1,4}(?:\.\d+)?)\s+(.+)$`)
)

// isMonbusSubAgency reports whether a GTFS sub-agency name belongs to the
// Monbus group in Catalonia (Monbus, La Hispano Igualadina, Castromil, Bus Manresa).
func isMonbusSubAgency(subAgency string) bool {
	ag := strings.ToLower(strings.TrimSpace(subAgency))
	if ag == "" {
		return false
	}
	return strings.Contains(ag, "hispano igualadina") ||
		strings.Contains(ag, "hispano-igualadina") ||
		strings.Contains(ag, "monbus") ||
		strings.Contains(ag, "castromil") ||
		strings.Contains(ag, "bus manresa")
}

// gencatSubOperatorLabel returns a clean rider-facing sub-operator label for a
// Generalitat or ATM urban GTFS sub-agency, normalizing Monbus group brands
// while passing through other concessionaires unchanged.
func gencatSubOperatorLabel(subAgency string) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(subAgency)), " ")
	if clean == "" {
		return ""
	}
	ag := strings.ToLower(clean)
	switch {
	case strings.Contains(ag, "hispano igualadina") || strings.Contains(ag, "hispano-igualadina"):
		return "Monbus (La Hispano Igualadina)"
	case strings.Contains(ag, "bus manresa"):
		return "Monbus (Bus Manresa)"
	case strings.Contains(ag, "castromil"):
		return "Monbus (Castromil)"
	case strings.Contains(ag, "monbus"):
		return "Monbus"
	default:
		return clean
	}
}

// gencatBusLineAttribution combines explicit sub-operator attribution with the
// official Generalitat de Catalunya open-data credit.
func gencatBusLineAttribution(subAgency string) string {
	if label := gencatSubOperatorLabel(subAgency); label != "" {
		return label + " · " + gencatBusAttribution
	}
	return gencatBusAttribution
}

// enrichCatalogLineMeta attaches an additive rider-facing sub-operator label
// to gencat_bus and atm_urban catalog entries. The licence attribution and the
// realtime tier stay on the operator entry and in the line details: a
// per-line copy would repeat the same text on every line, and the operator
// tier is wrong for the gencat_bus lines that carry Girona predictions.
func enrichCatalogLineMeta(lineObj *Obj, info operatorInfo, r rtRoute, disp string) *Obj {
	if subLabel := catalogSubOperatorLabel(info, r.SubAgency, disp); subLabel != "" {
		lineObj.Set("subAgency", subLabel)
	}
	return lineObj
}

// catalogSubOperatorLabel is the sub-operator label of a gencat_bus or
// atm_urban line; Abrera urban lines (ABR-) are Monbus even when the feed
// leaves the sub-agency out.
func catalogSubOperatorLabel(info operatorInfo, subAgency, disp string) string {
	switch info.ID {
	case gencatBusAgencyID:
		return gencatSubOperatorLabel(subAgency)
	case atmUrbanAgencyID:
		if label := gencatSubOperatorLabel(subAgency); label != "" {
			return label
		}
		if strings.HasPrefix(strings.ToUpper(disp), "ABR-") {
			return "Monbus (La Hispano Igualadina)"
		}
	}
	return ""
}

// defaultAtmUrbanRouteColor supplies Monbus magenta branding for Abrera urban
// routes (ABR-) and any Monbus-operated atm_urban route lacking route_color.
func defaultAtmUrbanRouteColor(subAgency, code string) string {
	cu := strings.ToUpper(strings.TrimSpace(code))
	if strings.HasPrefix(cu, "ABR-") || strings.HasPrefix(cu, "ABR_") || isMonbusSubAgency(subAgency) {
		return "#D50055"
	}
	return ""
}

// parseGencatBusRouteCode extracts the rider-facing line code from Generalitat
// interurban GTFS routes, where route_short_name is an internal 4-digit id
// (e.g. "0498" or "L0885") and route_long_name starts with "(221) Sabadell -
// Bigues", a malformed "Expres.cat E#" prefix (e.g. "Expres.cat E4 Girona -
// Lloret", "Expres.cat E3) Palafrugell - Girona", or "Exprés.cat (e5) Igualada
// - Barcelona"), an unparenthesized numeric prefix (e.g. "389.2 Sant Fost
// centre - La Conreria"), or a repeated shortName prefix (e.g. "L1114
// Esparreguera - Martorell").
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
	if shortName != "" && len(longName) > len(shortName) && strings.EqualFold(longName[:len(shortName)], shortName) {
		tail := longName[len(shortName):]
		if tail[0] == ' ' || tail[0] == '-' || tail[0] == ':' {
			rest := strings.TrimSpace(strings.TrimLeft(tail, " -–:"))
			if rest != "" {
				return shortName, rest
			}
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
