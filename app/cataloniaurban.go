package main

// Additional official Catalonia municipal urban bus networks (>10,000 inh.):
//   - TUS Sabadell (tus_sabadell): 24 urban lines via ATM/T-mobilitat CGIM (NAP 2059, agency TUS_)
//   - TMESA Terrassa (tmesa_terrassa): 17 urban lines via NAP 1175
//   - Rubíbus (rubibus): 7 urban lines via ATM/T-mobilitat CGIM (NAP 2059, agency RUB_); its live GPS is in rubibus.go
//   - Urbans i altres (atm_urban): 26 municipal urban networks and 13 cross-border or Pyrenean routes of
//     about 20 companies via ATM/T-mobilitat CGIM (NAP 2059); operatornames.go names each line's company:
//       Barcelona: Vilafranca del Penedès (VFP_), Martorell (SSL_), Cubelles (CUB_), Abrera (ABR_),
//                  Tordera (TRD_ or TOR_, see torderaOrTorredembarra), Piera (PIE_), Súria (SUR_), Fogars de la Selva (FOG_)
//       Girona:    Figueres (FIG_), Olot (OLO_, TEI_529..TEI_532), Banyoles (TEI_1648), Roses (ROS_),
//                  Castelló d'Empúries/Empuriabrava (EMP_), Puigcerdà (PUI_), Maçanet de la Selva (MAC_)
//       Tarragona: Tortosa (TTS_), Calafell (CAL_), Valls (VAL_), Amposta (AMP_),
//                  Torredembarra (TOR_ or TRD_), Cunit (CUN_), Mont-roig del Camp (MON_),
//                  Vandellòs i l'Hospitalet de l'Infant (VHI_), la Bisbal del Penedès (BIS_),
//                  Móra d'Ebre (MOR_)
//       Lleida:    Balaguer (ALS_3229, ALS_3703), Val d'Aran (BLB_1, BLB_2, ALS_9403..ALS_9405)
//       Cross-border: Andorra (ALS_2209, ALS_2219, ALS_2241, ALS_2251, ALS_2267),
//                     Occitanie liO (LIO_395, LIO_566, LIO_569)
//       Barcelona by motorway: Soler i Sauret L57A and L61A (SSI_649, SSI_650), which the Generalitat's
//                  file does not have; their live GPS is the AMB's
//
// All are official NAP static GTFS feeds (no public real-time source is known for
// the others; noHistory: true). Opt-in with ARRIBO_CATALONIA_URBAN=1 (on in compose)
// and requires NAP_API_KEY.

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	tusSabadellAgencyID   = "tus_sabadell"
	tmesaTerrassaAgencyID = "tmesa_terrassa"
	rubibusAgencyID       = "rubibus"
	atmUrbanAgencyID      = "atm_urban"

	atmCGIMNapURL       = "https://nap.transportes.gob.es/api/Fichero/download/2059"
	tmesaTerrassaNapURL = "https://nap.transportes.gob.es/api/Fichero/download/1175"

	tusSabadellFilter = "agency:TUS_"
	rubibusFilter     = "agency:RUB_;agency_name:rubí,rubibus"
	// Saved timetables carry this text: they are imported again when it changes.
	atmUrbanFilter = "agency:VFP_,CUB_,SSL_,ABR_,FIG_,OLO_,ROS_,EMP_,PUI_,TTS_,CAL_,VAL_,AMP_,TOR_,TRD_,CUN_,MON_,PIE_,VHI_,MAC_,SUR_,FOG_,BIS_,MOR_;route:TEI_1648,TEI_529,TEI_530,TEI_531,TEI_532,ALS_3229,ALS_3703,BLB_1,BLB_2,ALS_9403,ALS_9404,ALS_9405,ALS_2241,ALS_2251,ALS_2267,ALS_2209,ALS_2219,LIO_395,LIO_566,LIO_569,SSI_649,SSI_650"
)

var (
	tusSabadellOperator = operatorInfo{
		ID: tusSabadellAgencyID, Name: "TUS Sabadell", ShortName: "Sabadell",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de TUS Sabadell via ATM/T-mobilitat (NAP 2059; sense API pública de temps real).",
	}
	tmesaTerrassaOperator = operatorInfo{
		ID: tmesaTerrassaAgencyID, Name: "TMESA Terrassa", ShortName: "Terrassa",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de TMESA Terrassa via NAP 1175 (sense API pública de temps real).",
	}
	atmUrbanOperator = operatorInfo{
		ID: atmUrbanAgencyID, Name: "Urbans i altres (dades de l'ATM)", ShortName: "Urbans i altres",
		Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS de 26 xarxes urbanes municipals (Figueres, Olot, Banyoles, Roses, Empuriabrava, Puigcerdà, Maçanet de la Selva, Tortosa, Calafell, Valls, Amposta, Torredembarra, Cunit, Mont-roig, Vandellòs i l'Hospitalet de l'Infant, la Bisbal del Penedès, Móra d'Ebre, Vilafranca, Martorell, Cubelles, Abrera, Tordera, Piera, Súria, Fogars de la Selva i Balaguer) i 13 rutes pirinenques i transfrontereres (Val d'Aran, Andorra i liO Occitanie) i les línies per autopista L57A i L61A de Soler i Sauret via ATM/T-mobilitat (NAP 2059); a Calafell, posició GPS del web d'HIFE i, a les línies per autopista, de l'AMB; a Abrera, estimada amb les previsions del web de Monbus; a Figueres, temps d'arribada del web de Fisersa en obrir una parada (fonts no oficials).",
	}
)

var cataloniaUrbanOperators = []operatorInfo{
	teisaOperator, // before the files that repeat its lines
	tusSabadellOperator,
	tmesaTerrassaOperator,
	rubibusOperator,
	atmUrbanOperator,
}

func cataloniaUrbanSources() []rtSource {
	if os.Getenv("ARRIBO_CATALONIA_URBAN") != "1" {
		return nil
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return nil
	}
	hdr := map[string]string{"ApiKey": napKey}
	return []rtSource{
		{
			AgencyID:          tusSabadellAgencyID,
			Mode:              "bus",
			vehicleEvery:      time.Minute,
			tripEvery:         time.Minute,
			staticURL:         atmCGIMNapURL,
			staticHeaders:     hdr,
			staticRouteFilter: tusSabadellFilter,
			noHistory:         true,
		},
		{
			AgencyID:      tmesaTerrassaAgencyID,
			Mode:          "bus",
			vehicleEvery:  time.Minute,
			tripEvery:     time.Minute,
			staticURL:     tmesaTerrassaNapURL,
			staticHeaders: hdr,
			noHistory:     true,
		},
		{
			AgencyID:          rubibusAgencyID,
			Mode:              "bus",
			vehicleEvery:      time.Minute,
			tripEvery:         time.Minute,
			staticURL:         atmCGIMNapURL,
			staticHeaders:     hdr,
			staticRouteFilter: effectiveRubibusFilter(),
			noHistory:         true,
		},
		{
			AgencyID:          atmUrbanAgencyID,
			Mode:              "bus",
			vehicleEvery:      time.Minute,
			tripEvery:         time.Minute,
			staticURL:         atmCGIMNapURL,
			staticHeaders:     hdr,
			staticRouteFilter: atmUrbanFilter,
			noHistory:         true,
		},
	}
}

// effectiveRubibusFilter returns ARRIBO_RUBIBUS_FILTER when set, otherwise the
// default rubibusFilter.
func effectiveRubibusFilter() string {
	if v := strings.TrimSpace(os.Getenv("ARRIBO_RUBIBUS_FILTER")); v != "" {
		return v
	}
	return rubibusFilter
}

// matchGtfsRouteFilter evaluates a semicolon-separated filter spec like
// "agency:VFP_,FIG_;route:TEI_1648,ALS_3229;agency_name:rubí,rubibus" against
// a route's agency_id, route_id, and optional agency_name from agency.txt.
func matchGtfsRouteFilter(spec, gtfsAgencyID, routeID string, agencyName ...string) bool {
	if spec == "" {
		return true
	}
	var lowerName string
	if len(agencyName) > 0 {
		lowerName = strings.ToLower(strings.TrimSpace(agencyName[0]))
	}
	for _, clause := range strings.Split(spec, ";") {
		clause = strings.TrimSpace(clause)
		if strings.HasPrefix(clause, "agency:") {
			for _, pref := range strings.Split(strings.TrimPrefix(clause, "agency:"), ",") {
				pref = strings.TrimSpace(pref)
				if pref != "" && strings.HasPrefix(gtfsAgencyID, pref) {
					return true
				}
			}
		} else if strings.HasPrefix(clause, "route:") {
			for _, exact := range strings.Split(strings.TrimPrefix(clause, "route:"), ",") {
				exact = strings.TrimSpace(exact)
				if exact != "" && (routeID == exact || strings.HasPrefix(routeID, exact+".")) {
					return true
				}
			}
		} else if strings.HasPrefix(clause, "agency_name:") {
			if lowerName == "" {
				continue
			}
			for _, tok := range strings.Split(strings.TrimPrefix(clause, "agency_name:"), ",") {
				tok = strings.ToLower(strings.TrimSpace(tok))
				if tok != "" && strings.Contains(lowerName, tok) {
					return true
				}
			}
		}
	}
	return false
}

func sanitizeGtfsLogToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func gtfsAgencyPrefix(gid string) string {
	gid = sanitizeGtfsLogToken(gid)
	if gid == "" {
		return ""
	}
	if i := strings.IndexByte(gid, '_'); i >= 0 {
		return gid[:i+1]
	}
	return gid
}

func formatGtfsLogList(items []string, limit int) string {
	if len(items) == 0 {
		return ""
	}
	slices.Sort(items)
	if len(items) > limit {
		return strings.Join(items[:limit], ", ") + fmt.Sprintf(" (+%d more)", len(items)-limit)
	}
	return strings.Join(items, ", ")
}

func logUnmatchedGtfsRouteFilter(agencyID, routeFilter string, routeCount int, seenAgencyIDs idSet, agencyNames map[string]string) {
	prefSet := make(map[string]struct{})
	nameSet := make(map[string]struct{})
	for gid := range seenAgencyIDs {
		if p := gtfsAgencyPrefix(gid); p != "" {
			prefSet[p] = struct{}{}
		}
	}
	for gid, name := range agencyNames {
		if p := gtfsAgencyPrefix(gid); p != "" {
			prefSet[p] = struct{}{}
		}
		if n := sanitizeGtfsLogToken(name); n != "" {
			nameSet[n] = struct{}{}
		}
	}
	prefs := make([]string, 0, len(prefSet))
	for p := range prefSet {
		prefs = append(prefs, p)
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		names = append(names, n)
	}
	log.Printf("[GTFS] %s: routeFilter %q matched 0 of %d routes; agency_prefixes=[%s] agency_names=[%s]",
		sanitizeGtfsLogToken(agencyID), sanitizeGtfsLogToken(routeFilter), routeCount,
		formatGtfsLogList(prefs, 60), formatGtfsLogList(names, 60))
}

type atmUrbanCityMeta struct {
	tag  string
	city string
}

// atmUrbanRouteOverride maps exact route IDs (ignoring any "." suffix) before
// prefix matching, distinguishing shared-prefix operators such as TEISA
// (Banyoles vs. Olot weekdays).
var atmUrbanRouteOverride = map[string]atmUrbanCityMeta{
	"TEI_1648": {"BAN", "Banyoles"},
	"TEI_529":  {"OLO", "Olot"},
	"TEI_530":  {"OLO", "Olot"},
	"TEI_531":  {"OLO", "Olot"},
	"TEI_532":  {"OLO", "Olot"},
	"BLB_1":    {"ARAN", "Val d'Aran"},
	"BLB_2":    {"ARAN", "Val d'Aran"},
	"ALS_9403": {"ARAN", "Val d'Aran"},
	"ALS_9404": {"ARAN", "Val d'Aran"},
	"ALS_9405": {"ARAN", "Val d'Aran"},
	"ALS_2241": {"AND", "Andorra"},
	"ALS_2251": {"AND", "Andorra"},
	"ALS_2267": {"AND", "Andorra"},
	"ALS_2209": {"AND", "Andorra"},
	"ALS_2219": {"AND", "Andorra"},
	"LIO_395":  {"LIO", ""}, // liO Occitanie: the company says it
	"LIO_566":  {"LIO", ""},
	"LIO_569":  {"LIO", ""},
}

var atmUrbanCityPrefix = map[string]atmUrbanCityMeta{
	"VFP_": {"VFP", "Vilafranca del Penedès"},
	"CUB_": {"CUB", "Cubelles"},
	"SSL_": {"MAR", "Martorell"},
	"ABR_": {"ABR", "Abrera"},
	"FIG_": {"FIG", "Figueres"},
	"OLO_": {"OLO", "Olot"},
	"ROS_": {"ROS", "Roses"},
	"EMP_": {"EMP", "Empuriabrava"},
	"PUI_": {"PUI", "Puigcerdà"},
	"TTS_": {"TOR", "Tortosa"},
	"CAL_": {"CAL", "Calafell"},
	"VAL_": {"VAL", "Valls"},
	"AMP_": {"AMP", "Amposta"},
	"CUN_": {"CUN", "Cunit"},
	"MON_": {"MON", "Mont-roig del Camp"},
	"ALS_": {"BAL", "Balaguer"},
	"PIE_": {"PIE", "Piera"},
	"VHI_": {"VHI", "Vandellòs i l'Hospitalet de l'Infant"},
	"MAC_": {"MAC", "Maçanet de la Selva"},
	"SUR_": {"SUR", "Súria"},
	"FOG_": {"FOG", "Fogars de la Selva"},
	"BIS_": {"BIS", "la Bisbal del Penedès"},
	"MOR_": {"MOR", "Móra d'Ebre"},
}

// torderaOrTorredembarra tells apart the two towns whose TRD_ and TOR_ ids the
// ATM has swapped at least once: by the company (HIFE runs Torredembarra,
// Barrera runs Tordera), else by the line codes (L1, L2 are Torredembarra's).
func torderaOrTorredembarra(agencyName, shortName string) atmUrbanCityMeta {
	name := strings.ToLower(agencyName)
	hife := strings.Contains(name, "hife") || strings.Contains(name, "fuente en segures")
	if hife || (!strings.Contains(name, "barrera") && reUrbanLCode.MatchString(shortName)) {
		return torredembarra
	}
	return tordera
}

var (
	tordera       = atmUrbanCityMeta{"TRD", "Tordera"}
	torredembarra = atmUrbanCityMeta{"TDB", "Torredembarra"}
	reUrbanLCode  = regexp.MustCompile(`^L\d$`)
)

// formatAtmUrbanRoute namespaces each municipal urban line code with its city
// tag (e.g. "FIG-L1", "CAL-L1") so identical short names across cities never
// collide in rtCatalog, prepends the city name to route_long_name, and corrects
// two published names.
func formatAtmUrbanRoute(gtfsAgencyID, agencyName, routeID, shortName, longName string) (string, string) {
	shortName = strings.TrimSpace(shortName)
	longName = strings.TrimSpace(longName)
	longName = strings.ReplaceAll(longName, "Basuen", "Bausen")
	if strings.HasSuffix(longName, "Internaciona") {
		longName += "l"
	}
	if shortName == "" {
		shortName = routeID
	}
	apply := func(meta atmUrbanCityMeta) (string, string) {
		sn := shortName
		if pref := meta.tag + "_"; len(sn) > len(pref) && strings.EqualFold(sn[:len(pref)], pref) {
			if trimmed := strings.TrimSpace(sn[len(pref):]); trimmed != "" {
				sn = trimmed
			}
		}
		code := meta.tag + "-" + sn
		name := longName
		if name == "" {
			name = strings.TrimPrefix(meta.city+" · "+sn, " · ")
		} else if !strings.Contains(strings.ToLower(name), strings.ToLower(meta.city)) {
			name = meta.city + " · " + name
		}
		return code, name
	}
	baseRouteID, _, _ := strings.Cut(strings.TrimSpace(routeID), ".")
	if meta, ok := atmUrbanRouteOverride[baseRouteID]; ok {
		return apply(meta)
	}
	for _, pref := range []string{"TRD_", "TOR_"} {
		if strings.HasPrefix(gtfsAgencyID, pref) || strings.HasPrefix(routeID, pref) {
			return apply(torderaOrTorredembarra(agencyName, shortName))
		}
	}
	for pref, meta := range atmUrbanCityPrefix {
		if strings.HasPrefix(gtfsAgencyID, pref) || strings.HasPrefix(routeID, pref) {
			return apply(meta)
		}
	}
	return shortName, longName
}

var atmUrbanCityTags = func() map[string]bool {
	tags := make(map[string]bool, len(atmUrbanCityPrefix)+len(atmUrbanRouteOverride)+2)
	tags[tordera.tag], tags[torredembarra.tag] = true, true
	for _, meta := range atmUrbanCityPrefix {
		if meta.tag != "" {
			tags[meta.tag] = true
		}
	}
	for _, meta := range atmUrbanRouteOverride {
		if meta.tag != "" {
			tags[meta.tag] = true
		}
	}
	return tags
}()

// atmUrbanCrossBorderTags marks cross-border atm_urban route prefixes whose
// lines must never register unprefixed codes (e.g. LIO-566 vs sagales/gencat_bus
// 566) or suppress domestic gencat_bus border routes (e.g. L0393, L0395).
var atmUrbanCrossBorderTags = map[string]bool{
	"AND": true,
	"LIO": true,
}

func isAtmUrbanCrossBorderCode(code string) bool {
	tag, rest, ok := strings.Cut(strings.TrimSpace(code), "-")
	return ok && rest != "" && atmUrbanCrossBorderTags[strings.ToUpper(tag)]
}

// atmUrbanUnprefixedCode extracts the municipal short name from a city-tagged
// atm_urban code (e.g. "FIG-L1" -> "L1", "CAL-L1" -> "L1") when the prefix
// matches a known atm_urban municipal city tag generated by formatAtmUrbanRoute.
func atmUrbanUnprefixedCode(code string) string {
	tag, rest, ok := strings.Cut(strings.TrimSpace(code), "-")
	if !ok || rest == "" {
		return ""
	}
	upper := strings.ToUpper(tag)
	if !atmUrbanCityTags[upper] || atmUrbanCrossBorderTags[upper] {
		return ""
	}
	return strings.TrimSpace(rest)
}
