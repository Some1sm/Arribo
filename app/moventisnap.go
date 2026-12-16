package main

// Additional Moventis Catalonia bus networks via official NAP static GTFS
// feeds (all include road shapes, stops, and timetables; noHistory: true):
//   - NAP 1576: Moventis Sarfa (27 routes — Costa Brava & Girona)
//   - NAP 1577: Moventis Costa / Pujol (10 routes — Blanes, Lloret, Tossa, Malgrat)
//   - NAP 1579: Moventis Autobusos de Lleida (14 routes — Lleida urban)
//   - NAP 1580: Moventis TCC (8 routes — Sitges, Sant Sadurní, Garraf)
//   - NAP 1581: Moventis Sarbus (12 routes — AMB Sud: L16, L20, L21, L22, LH1, LH2, M12, M14, M15, PR1, PR2, X30)
//
// Empresa Casas (NAP 1578, Maresme C-10..C-22) stays on the live moventis.es
// poller (app/moventis.go) so Mataró/Maresme lines are not duplicated.
// Opt-in with ARRIBO_MOVENTIS_ALL=1 (on in compose) and requires NAP_API_KEY.

import (
	"os"
	"strings"
	"time"
)

const (
	movSarfaAgencyID  = "moventis_sarfa"
	movCostaAgencyID  = "moventis_costa"
	movLleidaAgencyID = "moventis_lleida"
	movTccAgencyID    = "moventis_tcc"
	movSarbusAgencyID = "moventis_sarbus"
)

var movSarfaOperator = operatorInfo{
	ID: movSarfaAgencyID, Name: "Moventis Sarfa", ShortName: "Sarfa",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real de Moventis Sarfa (Costa Brava i Girona, moventis.es, font no oficial) i horaris oficials GTFS via NAP 1576. Sense GPS.",
}

var movCostaOperator = operatorInfo{
	ID: movCostaAgencyID, Name: "Moventis Costa", ShortName: "M. Costa",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real de Moventis Costa (Blanes, Lloret, Tossa, Malgrat, moventis.es, font no oficial) i horaris oficials GTFS via NAP 1577. Sense GPS.",
}

var movLleidaOperator = operatorInfo{
	ID: movLleidaAgencyID, Name: "Moventis Lleida", ShortName: "Lleida",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real d'Autobusos de Lleida (moventis.es, font no oficial) i horaris oficials GTFS via NAP 1579. Sense GPS.",
}

var movTccOperator = operatorInfo{
	ID: movTccAgencyID, Name: "Moventis TCC", ShortName: "M. TCC",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real de Moventis TCC (Sitges, Sant Sadurní i Garraf, moventis.es, font no oficial) i horaris oficials GTFS via NAP 1580. Sense GPS.",
}

var movSarbusOperator = operatorInfo{
	ID: movSarbusAgencyID, Name: "Moventis Sarbus", ShortName: "Sarbus",
	Mode: "bus", Tier: "predicted", Method: "operator_prediction",
	Source: "Previsions en temps real de Moventis Sarbus (AMB Sud, moventis.es, font no oficial), GPS AMB (font no oficial) quan és actiu i horaris oficials GTFS via NAP 1581.",
}

var moventisNapOperators = []operatorInfo{
	movSarfaOperator,
	movCostaOperator,
	movLleidaOperator,
	movTccOperator,
	movSarbusOperator,
}

var moventisNapFeeds = []struct {
	agencyID string
	napID    string
}{
	{movSarfaAgencyID, "1576"},
	{movCostaAgencyID, "1577"},
	{movLleidaAgencyID, "1579"},
	{movTccAgencyID, "1580"},
	{movSarbusAgencyID, "1581"},
}

func isMoventisNapAgency(id string) bool {
	switch id {
	case movSarfaAgencyID, movCostaAgencyID, movLleidaAgencyID, movTccAgencyID, movSarbusAgencyID:
		return true
	default:
		return false
	}
}

const napDownloadBaseURL = "https://nap.transportes.gob.es/api/Fichero/download/"

func moventisNapSources() []rtSource {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") != "1" {
		return nil
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return nil
	}
	out := make([]rtSource, 0, len(moventisNapFeeds))
	for _, f := range moventisNapFeeds {
		out = append(out, rtSource{
			AgencyID:      f.agencyID,
			Mode:          "bus",
			vehicleEvery:  time.Minute,
			tripEvery:     time.Minute,
			staticURL:     napDownloadBaseURL + f.napID,
			staticHeaders: map[string]string{"ApiKey": napKey},
			noHistory:     true,
		})
	}
	return out
}
