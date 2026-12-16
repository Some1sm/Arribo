package main

// EMT Tarragona — Empresa Municipal de Transports Públics de Tarragona:
//   - Official static GTFS via NAP feed 1694 (21 urban routes, 407 stops,
//     shapes, timetables; noHistory: true).
//   - No public real-time GPS or ETA API is currently published by EMT.
//   - Opt-in with ARRIBO_TARRAGONA=1 (on in compose) and requires NAP_API_KEY.

const (
	emtTarragonaAgencyID    = "emt_tarragona"
	emtTarragonaNapURL      = napDownloadBaseURL + "1694"
	emtTarragonaAttribution = "EMT Tarragona · Dades GTFS (NAP 1694)"
)

var emtTarragonaOperator = operatorInfo{
	ID: emtTarragonaAgencyID, Name: "EMT Tarragona", ShortName: "Tarragona",
	Mode: "bus", Tier: "timetable", Method: "timetable",
	Source: "Recorreguts i horaris oficials GTFS d'EMT Tarragona via NAP 1694 (sense font pública de temps real).",
}

func emtTarragonaSource() (rtSource, bool) {
	return napBusSource("ARRIBO_TARRAGONA", emtTarragonaAgencyID, emtTarragonaNapURL)
}
