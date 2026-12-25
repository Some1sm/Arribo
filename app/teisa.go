package main

// TEISA (Transports Elèctrics Interurbans, SA): the buses of Girona, la
// Garrotxa, el Ripollès, el Pla de l'Estany and Figueres, and the town buses of
// Olot, Banyoles, Roses and Empuriabrava, from the data the company publishes
// itself (github.com/teisa-bus/teisa-dades-obertes, CC BY 4.0):
//   - its timetable, a GTFS file with the calendar of the whole next year;
//   - its notices, GTFS-RT alerts written again every 12 hours.
//
// It gives no positions and no delays. The Generalitat's and the ATM's files
// have most of these lines too, under other codes and with the Sunday timetable
// on every holiday: teisaCopies says which, and they are listed once, from here.
// The five lines of Girona and Salt keep the city's predictions (girona.go).
// Opt-in with ARRIBO_TEISA=1 (on in compose).

import (
	"os"
	"strings"
	"time"
)

const (
	teisaAgencyID    = "teisa"
	teisaStaticURL   = "https://github.com/teisa-bus/teisa-dades-obertes/releases/latest/download/gtfs-teisa.zip"
	teisaAlertsURL   = "https://teisa-bus.github.io/teisa-dades-obertes/alertes.pb"
	teisaAlertsEvery = time.Hour
	teisaAttribution = "TEISA (Transports Elèctrics Interurbans, SA) · Dades obertes (CC BY 4.0)"
	teisaRed         = "#C8102E" // its file leaves most lines white
)

var teisaOperator = operatorInfo{
	ID: teisaAgencyID, Name: "TEISA", ShortName: "TEISA",
	Mode: "bus", Tier: "timetable", Method: "timetable",
	Source: "Horaris, recorreguts i avisos que TEISA publica en obert (GTFS i GTFS-RT, CC BY 4.0). No en publica la posició ni els retards; a les línies L3, L4, L6, L9 i L16, previsions del web de Girona (font no oficial).",
}

func teisaSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_TEISA") != "1" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:     teisaAgencyID,
		Mode:         "bus",
		vehicleEvery: time.Minute,
		tripEvery:    time.Minute,
		alertURL:     fixedURL(teisaAlertsURL),
		alertEvery:   teisaAlertsEvery,
		staticURL:    teisaStaticURL,
		noHistory:    true,
	}, true
}

// teisaCopies are the lines of other files that are one of TEISA's, compared
// trip by trip on 25 December 2026. Not here, because TEISA's file does not have
// them: L0062 (Banyoles - Olot per Mieres) and L0322 (Girona - Sant Esteve de
// Llémena). Sarfa's night line 59 shares its road with L041, but not its trips.
var teisaCopies = map[string]string{
	"gencat_bus:L0326": "L001", "gencat_bus:L1696": "L002", "gencat_bus:L0334": "L003",
	"gencat_bus:L0803": "L004", "gencat_bus:L0536": "L005", "gencat_bus:L0442": "L008",
	"gencat_bus:L0542": "L009", "gencat_bus:L0534": "L010", "gencat_bus:L0333": "L011",
	"gencat_bus:L0541": "L015", "gencat_bus:L0537": "L018", "gencat_bus:L0539": "L019",
	"gencat_bus:L0208": "L020", "gencat_bus:L0691": "L021", "gencat_bus:L0330": "L022",
	"gencat_bus:L0210": "L023", "gencat_bus:L1861": "L025", "gencat_bus:L0535": "L026",
	"gencat_bus:L0540": "L027", "gencat_bus:L0301": "L029", "gencat_bus:L0577": "L032",
	"gencat_bus:L0544": "L036", "gencat_bus:L0163": "L037", "gencat_bus:L0027": "L039",
	"gencat_bus:L0682": "L042", "gencat_bus:L0824": "L043", "gencat_bus:L0547": "L046",
	"gencat_bus:L0327": "L048", "gencat_bus:L0980": "L052", "gencat_bus:L1424": "L052",
	"gencat_bus:L1423": "L053", "gencat_bus:L1742": "L059", "gencat_bus:L1666": "L061",
	"gencat_bus:L0466": "L073", "gencat_bus:L1755": "L074", "gencat_bus:L0305": "L076",
	"gencat_bus:L1947": "L080", "gencat_bus:L1512": "AVE",
	// Girona and Salt.
	"gencat_bus:L0968": "L3", "gencat_bus:L1383": "L4", "gencat_bus:L1665": "L6",
	"gencat_bus:L0335": "L6", "gencat_bus:L1800": "L9", "gencat_bus:L2021": "L16",
	// Clic.cat, on demand.
	"gencat_bus:L1838": "PE1", "gencat_bus:L1839": "PE2", "gencat_bus:L1840": "PE3",
	"gencat_bus:L1881": "GX1", "gencat_bus:L1898": "RP1", "gencat_bus:L1899": "RP2",
	"gencat_bus:L1900": "RP3", "gencat_bus:L1901": "RP4", "gencat_bus:L2181": "RP5",
	"gencat_bus:L1835": "GI1", "gencat_bus:L1836": "GI2", "gencat_bus:L1834": "GI3",
	"gencat_bus:L2263": "VL1", "gencat_bus:L2260": "VL2",
	// La Hispano Hilarienca and Estarriol, which it runs now.
	"gencat_bus:L0661": "L062", "gencat_bus:L2238": "L063", "gencat_bus:L1560": "L064",
	"gencat_bus:L0659": "L065", "gencat_bus:L0319": "L066", "gencat_bus:L0660": "L067",
	"gencat_bus:L1765": "L069", "gencat_bus:L2207": "L081", "gencat_bus:L0887": "L121",
	"gencat_bus:L1066": "L122",
	// Town buses.
	"atm_urban:OLO-LA": "LA", "atm_urban:OLO-LB": "LB", "atm_urban:OLO-LC": "LC", "atm_urban:OLO-LD": "LD",
	"atm_urban:BAN-L053": "L053", "atm_urban:ROS-L1": "L1", "atm_urban:ROS-L2": "L2",
	"atm_urban:EMP-Verda": "Verda", "atm_urban:EMP-Groga": "Groga",
	"atm_urban:EMP-VermellaDLLDISS": "Vermella", "atm_urban:EMP-VermellaDMGFEST": "Vermella",
}

// teisaHas says whether the line is a copy of one that TEISA's own file has now.
func teisaHas(agencyID, code string, listed *dedicatedBusIndex) bool {
	own := teisaCopies[agencyID+":"+code]
	if own == "" {
		return false
	}
	for _, l := range listed.byAgency[teisaAgencyID] {
		if l.code == own {
			return true
		}
	}
	return false
}

// teisaDuplicate: the one line of TEISA's file that another operator lists first,
// Girona - Lleida, which Sagalés runs too (L-28). Its codes start again in every
// town, so an equal code says nothing.
func teisaDuplicate(code string, prof *rtLineProfile, listed *dedicatedBusIndex) (string, bool) {
	if code != "L028" {
		return "", false
	}
	return findSameStopsLine("l28", profileStopPoints(prof), listed)
}

// isTeisaOnDemand: the lines that only run when somebody books them. Others have
// a stretch or a stop on demand (L005, L025, L042, L053, L081).
func isTeisaOnDemand(code string) bool {
	switch code {
	case "L026", "L031", "L068", "SE1":
		return true
	}
	return len(code) == 3 && strings.Contains(" PE GX RP GI VL ", " "+code[:2]+" ")
}

func markTeisaOnDemand(op *rtCatalogOp) {
	for code, prof := range op.Profiles {
		prof.IsOnDemandService = prof.IsOnDemandService || isTeisaOnDemand(code)
	}
}
