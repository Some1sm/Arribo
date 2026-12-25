package main

// EMT Tarragona — Empresa Municipal de Transports Públics de Tarragona:
//   - Official static GTFS via NAP feed 1694 (urban routes, stops,
//     shapes, timetables loaded dynamically; noHistory: true).
//   - That file lacks the network of 22 December 2026. EMT publishes it on its
//     website, a PDF and a map for each line; src/data/gtfs/emt_tarragona.zip is
//     made of them (scripts/build_tarragona_timetable.js) and used until the
//     file has the new lines (timetableguard.go) or its summer comes.
//   - No public real-time GPS or ETA API is currently published by EMT.
//   - Opt-in with ARRIBO_TARRAGONA=1 (on in compose) and requires NAP_API_KEY.

import (
	"os"
	"strings"
	"time"
)

const (
	emtTarragonaAgencyID    = "emt_tarragona"
	emtTarragonaNapURL      = napDownloadBaseURL + "1694"
	emtTarragonaBundle      = "emt_tarragona.zip"
	emtTarragonaAttribution = "EMT Tarragona · Horaris del seu web i dades GTFS (NAP 1694)"
)

// emtTarragonaLineColors fills in route colors the EMT Tarragona GTFS leaves
// out (see defaultRouteColor).
var emtTarragonaLineColors = map[string]string{"71": "#00A6A6", "72": "#D6006E", "73": "#F39200"}

var emtTarragonaOperator = operatorInfo{
	ID: emtTarragonaAgencyID, Name: "EMT Tarragona", ShortName: "Tarragona",
	Mode: "bus", Tier: "timetable", Method: "timetable",
	Source: "Xarxa del 22 de desembre de 2026: horaris i mapes que EMT Tarragona publica al seu web, fins que el fitxer oficial (GTFS, NAP 1694) la tingui. Sense font pública de temps real.",
}

func emtTarragonaSource() (rtSource, bool) {
	if os.Getenv("ARRIBO_TARRAGONA") != "1" {
		return rtSource{}, false
	}
	napKey := strings.TrimSpace(os.Getenv("NAP_API_KEY"))
	if napKey == "" {
		return rtSource{}, false
	}
	return rtSource{
		AgencyID:      emtTarragonaAgencyID,
		Mode:          "bus",
		vehicleEvery:  time.Minute,
		tripEvery:     time.Minute,
		staticURL:     emtTarragonaNapURL,
		staticHeaders: map[string]string{"ApiKey": napKey},
		bundle:        emtTarragonaBundle,
		noHistory:     true,
	}, true
}
