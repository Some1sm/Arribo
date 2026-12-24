package main

// Additional Moventis Catalonia bus networks via official NAP static GTFS
// feeds (all include road shapes, stops, and timetables; noHistory: true):
//   - NAP 1576: Moventis Sarfa (27 routes — Costa Brava & Girona)
//   - NAP 1577: Moventis Costa / Pujol (10 routes — Blanes, Lloret, Tossa, Malgrat)
//   - NAP 1579: Moventis Autobusos de Lleida (14 routes — Lleida urban)
//   - NAP 1580: Moventis TCC (8 routes — Sitges, Sant Sadurní, Garraf)
//   - NAP 2059 (ATM), routes SAB_*: Moventis Sarbus (28 routes — Sant Cugat, Valldoreix). Its own
//     file, NAP 1581, had 58 routes until 22 December 2026 and now has 13, all of them AMB lines.
//
// Empresa Casas (NAP 1578, Maresme C-10..C-22) stays on the live moventis.es
// poller (app/moventis.go) so Mataró/Maresme lines are not duplicated.
// Opt-in with ARRIBO_MOVENTIS_ALL=1 (on in compose) and requires NAP_API_KEY.

import (
	"context"
	"database/sql"
	"fmt"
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
	Source: "Previsions en temps real de Moventis Sarbus (Vallès Occidental i Sant Cugat, moventis.es, font no oficial), GPS AMB (font no oficial) quan és actiu i horaris oficials GTFS via ATM/T-mobilitat (NAP 2059).",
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
	filter   string
}{
	{movSarfaAgencyID, "1576", ""},
	{movCostaAgencyID, "1577", ""},
	{movLleidaAgencyID, "1579", ""},
	{movTccAgencyID, "1580", ""},
	{movSarbusAgencyID, "2059", movSarbusFilter},
}

// In the ATM's file every id of Sarbus is Moventis' own number with this in
// front: route SAB_24 is line 24 of moventis.es.
const (
	movSarbusIDPrefix = "SAB_"
	movSarbusFilter   = "agency:" + movSarbusIDPrefix
	// Sarbus in the ATM's file of 21 December 2026, to 17 March 2027. The next
	// day's came without Sant Cugat's and Valldoreix's lines, which still run.
	movSarbusBundle = "moventis_sarbus.zip"
)

// movSarbusOwnIDs takes the prefix off the ids of a Sarbus timetable being
// imported, because the predictions are asked for by Moventis' numbers, and the
// dot off a line published as ".B4".
func movSarbusOwnIDs(ctx context.Context, db *sql.DB) error {
	n := len(movSarbusIDPrefix)
	for _, c := range []struct{ table, column string }{
		{"routes", "route_id"}, {"trips", "route_id"},
		{"stops", "stop_id"}, {"stops", "parent_station"}, {"stop_times", "stop_id"},
		{"changes", "from_stop_id"}, {"changes", "to_stop_id"},
	} {
		if _, err := db.ExecContext(ctx, fmt.Sprintf("UPDATE %[1]s SET %[2]s = substr(%[2]s, %[3]d) WHERE substr(%[2]s, 1, %[4]d) = ?", c.table, c.column, n+1, n), movSarbusIDPrefix); err != nil {
			return err
		}
	}
	_, err := db.ExecContext(ctx, "UPDATE routes SET short_name = ltrim(short_name, '. ')")
	return err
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
		bundle := ""
		if f.agencyID == movSarbusAgencyID {
			bundle = movSarbusBundle
		}
		out = append(out, rtSource{
			AgencyID:      f.agencyID,
			Mode:          "bus",
			vehicleEvery:  time.Minute,
			tripEvery:     time.Minute,
			staticURL:     napDownloadBaseURL + f.napID,
			staticHeaders: map[string]string{"ApiKey": napKey},

			staticRouteFilter: f.filter,
			bundle:            bundle,
			noHistory:         true,
		})
	}
	return out
}

// movSarbusNapActive reports whether the Sarbus timetable (moventis_sarbus) is enabled via
// ARRIBO_MOVENTIS_ALL=1 + NAP_API_KEY or already loaded in rtCatalog.
func movSarbusNapActive() bool {
	if os.Getenv("ARRIBO_MOVENTIS_ALL") == "1" && strings.TrimSpace(os.Getenv("NAP_API_KEY")) != "" {
		return true
	}
	_, ok := rtCatalog.Load(movSarbusAgencyID)
	return ok
}

func isMovSarbusOnDemandRoute(r rtRoute) bool {
	code := strings.ToUpper(strings.TrimSpace(r.Code))
	name := strings.ToUpper(strings.TrimSpace(r.Name))
	return strings.HasPrefix(code, "TAD") || strings.Contains(name, "TRANSPORT A DEMANDA")
}

func isMovSarbusValldoreixCode(code string) bool {
	c := strings.ToUpper(strings.TrimSpace(code))
	if strings.HasPrefix(c, "LÍNIA V") || strings.HasPrefix(c, "LINIA V") {
		return true
	}
	switch c {
	case "V1", "V2", "V3", "V4", "V4.1", "V4.2":
		return true
	}
	return false
}

func isMovSarbusNonLiveRoute(code string, prof *rtLineProfile) bool {
	if prof != nil && prof.IsOnDemandService {
		return true
	}
	c := strings.ToUpper(strings.TrimSpace(code))
	return strings.HasPrefix(c, "TAD") || isMovSarbusValldoreixCode(c)
}

func profileTotalStops(prof *rtLineProfile) int {
	if prof == nil {
		return 0
	}
	total := 0
	for _, d := range prof.Directions {
		total += len(d.Stops)
	}
	return total
}

// normalizeMovSarbusCatalog classifies TAD routes as on-demand services and
// omits routes without stop profiles (totalStops == 0, such as TAD CB).
func normalizeMovSarbusCatalog(op *rtCatalogOp) *rtCatalogOp {
	if op == nil || op.Profiles == nil {
		return op
	}
	kept := make([]rtRoute, 0, len(op.Lines))
	for _, r := range op.Lines {
		prof := op.Profiles[r.Code]
		if profileTotalStops(prof) == 0 {
			delete(op.Profiles, r.Code)
			continue
		}
		if isMovSarbusOnDemandRoute(r) {
			prof.IsOnDemandService = true
		}
		kept = append(kept, r)
	}
	op.Lines = kept
	return op
}
