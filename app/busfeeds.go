package main

// Where the buses of the operators without a public real-time file come from:
// their websites and apps, and open data. One row each, which is all that the
// map, a line's page, a stop's board, the notice that a source fails, the
// reports and /mcp need to know. docs/ADD_AN_OPERATOR.md says how to add one.

import (
	"context"
	"strings"
	"time"
)

// busFeed is one of them. What a row leaves out does not exist for it.
type busFeed struct {
	id, name string // how /mcp lists it

	start func() (stop func())
	on    func() bool // it is asked

	// follows says whose lines it follows, and health how it is called in
	// sourcesHealth: when all that follow a line fail, nobody can tell where its
	// buses are, and the page says so.
	follows func(agencyID, code string) bool
	health  string
	// whole says whose lines it follows all: the reports list those operators
	// before their first delay.
	whole func(agencyID string) bool

	line  func(l busLine) (buses []any, stale int, source string, ok bool) // !ok: the next one may know
	board func(ctx context.Context, l busLine, stop rtLineStop) *Obj       // asked when a stop is opened
	all   func(now time.Time, box *trainBox) []any
	count func(now time.Time) feedVehicleCounts
}

// busLine is a line that somebody looks at.
type busLine struct {
	info            operatorInfo
	op              *rtCatalogOp
	code, direction string
	now             time.Time
}

func (l busLine) route() rtRoute {
	for _, r := range l.op.Lines {
		if r.Code == l.code {
			return r
		}
	}
	return rtRoute{}
}

func askWithin(d time.Duration, ask func(context.Context) []any) []any {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return ask(ctx)
}

func isAgency(ids ...string) func(string) bool {
	return func(agencyID string) bool { return containsString(ids, agencyID) }
}

func allLines(of func(agencyID string) bool) func(string, string) bool {
	return func(agencyID, _ string) bool { return of(agencyID) }
}

func townLines(prefix string) func(string, string) bool {
	return func(agencyID, code string) bool {
		return agencyID == atmUrbanAgencyID && strings.HasPrefix(code, prefix)
	}
}

// busFeeds are asked for a line in this order: first who has measured positions
// of lines that others estimate.
var busFeeds []busFeed

func init() { // the rows lead back to busFeeds
	hifeFollows := townLines("CAL-")
	busFeeds = []busFeed{
		{
			follows: allLines(isAgency(movAgencyID)), health: srcMoventis,
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return movStopDepartures(ctx, stop, l.code, l.direction, l.now)
			},
		},
		{
			// It has some lines of these operators, and all of AMB's own.
			id: "amb_vehicles", name: "AMB Bus GPS (app API)",
			start: startAmbVehiclesPoller, on: func() bool { return ambVehLive.Load() != nil },
			follows: allLines(isAgency(movAgencyID, movVallesAgencyID)), health: srcAmbApp,
			line: func(l busLine) ([]any, int, string, bool) {
				own := l.info.ID == ambAgencyID
				if !own && l.info.ID != gencatBusAgencyID && l.info.ID != atmUrbanAgencyID && !isMovNapLiveAgency(l.info.ID) {
					return nil, 0, "", false
				}
				buses, stale := ambLineBuses(l.info.ID, l.code, l.direction, l.now)
				return buses, stale, "amb_gps_unofficial", len(buses) > 0 || own && ambVehLive.Load() != nil
			},
			all:   ambCatalogVehicles,
			count: func(now time.Time) feedVehicleCounts { return ambCatalogVehicleCounts(now, nil) },
		},
		{
			id: "sagales", name: "Sagalés Live GPS",
			start: startSagalesPoller, on: func() bool { return sagalesLive.Load() != nil },
			follows: allLines(isAgency(sagalesAgencyID)), whole: isAgency(sagalesAgencyID), health: srcSagales,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != sagalesAgencyID {
					return nil, 0, "", false
				}
				buses, stale := sagalesLineBuses(l.code, l.direction, l.now)
				return buses, stale, "sagales_gps_unofficial", true
			},
			all:   sagalesAllVehicles,
			count: func(now time.Time) feedVehicleCounts { return sagalesVehicleCounts(now, nil) },
		},
		{
			// TEISA live GPS (Girona/Salt/AVE); falls through to girona predictions when absent.
			id: "teisa_live", name: "TEISA Live GPS",
			start: startTeisaLivePoller, on: func() bool { return teisaLiveLive.Load() != nil },
			follows: isTeisaLiveLine, health: srcTeisaLive,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := teisaLiveLineBuses(l.op, l.code, l.direction, l.now)
				return buses, 0, teisaLiveSourceName, ok
			},
			all: teisaLiveAllVehicles, count: teisaLiveVehicleCounts,
		},
		{
			// TMG Girona and the TEISA lines of Girona and Salt: estimated from
			// what its web app predicts at some stops of the line.
			id: "girona", name: "TMG Girona",
			start: startGironaPoller, on: func() bool { return gironaFleetLive.Load() != nil },
			follows: isGironaAppBusLine, whole: isAgency(gironaAgencyID), health: srcGirona,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != gironaAgencyID && !((l.info.ID == gencatBusAgencyID || l.info.ID == teisaAgencyID) && isGironaAppBusLine(l.info.ID, l.code) && gironaEnabled()) {
					return nil, 0, "", false
				}
				return askWithin(4*time.Second, func(ctx context.Context) []any {
					return gironaBusLineBuses(ctx, l.info.ID, l.op, l.code, l.direction, l.now)
				}), 0, "girona_bus_predictions", true
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return gironaLiveDepartures(ctx, l.info.ID, stop, l.code, l.direction, l.now)
			},
			all:   gironaAllVehicles,
			count: func(now time.Time) feedVehicleCounts { return gironaVehicleCounts(now, nil) },
		},
		{
			id: "lleida", name: "Moventis Autobusos de Lleida",
			start: startLleidaPoller, on: func() bool { return lleidaFleetLive.Load() != nil },
			follows: allLines(isAgency(movLleidaAgencyID)), whole: isAgency(movLleidaAgencyID), health: srcMoventis,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != movLleidaAgencyID {
					return nil, 0, "", false
				}
				return askWithin(5*time.Second, func(ctx context.Context) []any {
					return lleidaBusLineBuses(ctx, l.op, l.code, l.direction, l.now)
				}), 0, "moventis_lleida_predictions", true
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return lleidaLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all:   lleidaAllVehicles,
			count: func(now time.Time) feedVehicleCounts { return lleidaVehicleCounts(now, nil) },
		},
		{
			id: "moventis_nap", name: "Moventis Sarfa / Costa / TCC / Sarbus",
			start: startMovNapLivePoller, on: func() bool { return movNapFleetLive.Load() != nil },
			follows: allLines(isMovNapLiveAgency), whole: isMovNapLiveAgency, health: srcMoventis,
			line: func(l busLine) ([]any, int, string, bool) {
				if !isMovNapLiveAgency(l.info.ID) {
					return nil, 0, "", false
				}
				return askWithin(5*time.Second, func(ctx context.Context) []any {
					return movNapBusLineBuses(ctx, l.info.ID, l.op, l.code, l.direction, l.now)
				}), 0, l.info.ID + "_predictions", true
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return movNapLiveDepartures(ctx, l.info.ID, stop, l.code, l.direction, l.now)
			},
			all:   movNapAllVehicles,
			count: func(now time.Time) feedVehicleCounts { return movNapVehicleCounts(now, nil) },
		},
		{
			id: "reus", name: "Reus Transport",
			start: startReusPoller, on: func() bool { return reusFleetLive.Load() != nil },
			follows: allLines(isAgency(reusAgencyID)), whole: isAgency(reusAgencyID), health: srcReus,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != reusAgencyID {
					return nil, 0, "", false
				}
				return askWithin(5*time.Second, func(ctx context.Context) []any {
					return reusBusLineBuses(ctx, l.op, l.code, l.direction, l.now)
				}), 0, "reus_bus_predictions", true
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return reusLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all:   reusAllVehicles,
			count: func(now time.Time) feedVehicleCounts { return reusVehicleCounts(now, nil) },
		},
		{
			id: "emt_tarragona", name: "EMT Tarragona",
			start: startTarragonaLivePoller, on: func() bool { return tarragonaLive.Load() != nil },
			follows: allLines(isAgency(emtTarragonaAgencyID)), whole: isAgency(emtTarragonaAgencyID), health: srcTarragona,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != emtTarragonaAgencyID {
					return nil, 0, "", false
				}
				buses, ok := tarragonaLineBuses(l.op, l.code, l.direction, l.now)
				return buses, 0, tarragonaLiveSourceName, ok
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return tarragonaLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all: tarragonaAllVehicles, count: tarragonaVehicleCounts,
		},
		{
			id: "rubibus", name: "Rubíbus GPS",
			start: startRubibusPoller, on: func() bool { return rubibusLive.Load() != nil },
			follows: allLines(isAgency(rubibusAgencyID)), whole: isAgency(rubibusAgencyID), health: srcRubibus,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != rubibusAgencyID || rubibusLive.Load() == nil {
					return nil, 0, "", false
				}
				return rubibusLineBuses(l.op, l.code, l.direction, l.now), 0, rubibusSourceName, true
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return rubibusLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all: rubibusAllVehicles, count: rubibusVehicleCounts,
		},
		{
			id: "hife", name: "HIFE Calafell GPS",
			start: startHifePoller, on: func() bool { return hifeLive.Load() != nil },
			follows: hifeFollows, health: srcHife,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := hifeLineBuses(l.op, l.info.ID, l.code, l.direction, l.now)
				return buses, 0, hifeSourceName, ok
			},
			all: hifeAllVehicles, count: hifeVehicleCounts,
		},
		{
			id: "lio", name: "liO Occitanie GTFS-RT GPS",
			start: startLioPoller, on: func() bool { return lioLive.Load() != nil },
			follows: townLines("LIO-"), health: srcLio,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := lioLineBuses(l.op, l.info.ID, l.code, l.direction, l.now)
				return buses, 0, lioSourceName, ok
			},
			all: lioAllVehicles, count: lioVehicleCounts,
		},
		{
			id: "tmesa", name: "TMESA Terrassa SIRI GPS",
			start: startTmesaPoller, on: func() bool { return tmesaLive.Load() != nil },
			follows: allLines(isAgency(tmesaTerrassaAgencyID)), whole: isAgency(tmesaTerrassaAgencyID), health: srcTmesa,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != tmesaTerrassaAgencyID {
					return nil, 0, "", false
				}
				buses, ok := tmesaLineBuses(l.op, l.code, l.direction, l.now)
				return buses, 0, tmesaSourceName, ok
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return tmesaLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all: tmesaAllVehicles, count: tmesaVehicleCounts,
		},
		{
			id: "tus", name: "TUS Sabadell",
			start: startTusPoller, on: func() bool { return tusLive.Load() != nil },
			follows: allLines(isAgency(tusSabadellAgencyID)), whole: isAgency(tusSabadellAgencyID), health: srcTus,
			line: func(l busLine) ([]any, int, string, bool) {
				if l.info.ID != tusSabadellAgencyID {
					return nil, 0, "", false
				}
				buses, ok := tusLineBuses(l.op, l.code, l.direction, l.now)
				return buses, 0, tusSourceName, ok
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return tusLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
			all: tusAllVehicles, count: tusVehicleCounts,
		},
		{
			id: "tgo", name: "TGO (Direxis) GPS",
			start: startTgoPoller, on: func() bool { return tgoLive.Load() != nil },
			follows: tgoConfig.followsLine, health: srcTgo,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := tgoLive.Load().lineBuses(l.op, l.route(), l.direction, l.now)
				return buses, 0, tgoConfig.sourceName, ok
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return tgoLive.Load().liveDepartures(ctx, l.op, stop, l.code, l.direction, l.now)
			},
			all:   func(now time.Time, box *trainBox) []any { return tgoLive.Load().allVehicles(now, box) },
			count: func(now time.Time) feedVehicleCounts { return tgoLive.Load().vehicleCounts(now) },
		},
		{
			id: "masats", name: "Masats (Direxis) GPS",
			start: startMasatsPoller, on: func() bool { return masatsLive.Load() != nil },
			follows: masatsConfig.followsLine, health: srcMasats,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := masatsLive.Load().lineBuses(l.op, l.route(), l.direction, l.now)
				return buses, 0, masatsConfig.sourceName, ok
			},
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return masatsLive.Load().liveDepartures(ctx, l.op, stop, l.code, l.direction, l.now)
			},
			all:   func(now time.Time, box *trainBox) []any { return masatsLive.Load().allVehicles(now, box) },
			count: func(now time.Time) feedVehicleCounts { return masatsLive.Load().vehicleCounts(now) },
		},
		{
			id: "autocorb", name: "Autocorb GPS",
			start: startAutocorbPoller, on: func() bool { return autocorbLive.Load() != nil },
			follows: func(agencyID, code string) bool { return false }, health: srcAutocorb,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := autocorbLive.Load().lineBuses(l.op, l.route(), l.direction, l.now)
				return buses, 0, autocorbConfig.sourceName, ok
			},
			all:   func(now time.Time, box *trainBox) []any { return autocorbLive.Load().allVehicles(now, box) },
			count: func(now time.Time) feedVehicleCounts { return autocorbLive.Load().vehicleCounts(now) },
		},
		{
			id: "montferri", name: "Montferri Hermanos GPS",
			start: startMontferriPoller, on: func() bool { return montferriLive.Load() != nil },
			follows: townLines("PIE-"), health: srcMontferri,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := montferriLive.Load().lineBuses(l.op, l.route(), l.direction, l.now)
				return buses, 0, montferriConfig.sourceName, ok
			},
			all:   func(now time.Time, box *trainBox) []any { return montferriLive.Load().allVehicles(now, box) },
			count: func(now time.Time) feedVehicleCounts { return montferriLive.Load().vehicleCounts(now) },
		},
		{
			id: "soler", name: "Soler i Sauret GPS",
			start: startSolerPoller, on: func() bool { return solerLive.Load() != nil },
			follows: solerFollowsLine, health: srcSoler,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := solerLineBuses(l.op, l.info.ID, l.code, l.direction, l.now)
				return buses, 0, solerSourceName, ok
			},
			all: solerAllVehicles, count: solerVehicleCounts,
		},
		{
			id: "alsa", name: "ALSA Catalunya GPS",
			start: startAlsaPoller, on: func() bool { return alsaLive.Load() != nil },
			follows: alsaFollowsLine, health: srcAlsa,
			line: func(l busLine) ([]any, int, string, bool) {
				buses, ok := alsaLineBuses(l.op, l.info.ID, l.code, l.direction, l.now)
				return buses, 0, alsaSourceName, ok
			},
			all: alsaAllVehicles, count: alsaVehicleCounts,
		},
		{
			// Monbus live GPS; falls through to monbus stop predictions when absent.
			id: "monbus_gps", name: "Monbus GPS",
			start: startMonbusGPSPoller, on: func() bool { return monbusGPSLive.Load() != nil },
			follows: townLines("ABR-"), health: srcMonbusGPS,
			line: func(l busLine) ([]any, int, string, bool) {
				if !(l.info.ID == atmUrbanAgencyID && l.code == monbusTownLines["Urbà Abrera"] ||
					l.info.ID == gencatBusAgencyID && isMonbusSubAgency(l.route().SubAgency)) {
					return nil, 0, "", false
				}
				buses, ok := monbusGPSLineBuses(l.op, l.code, l.direction, l.now)
				return buses, 0, monbusGPSSourceName, ok
			},
			all: monbusGPSAllVehicles, count: monbusGPSVehicleCounts,
		},
		{
			// The Generalitat's lines that Monbus runs, and the town bus of Abrera.
			id: "monbus", name: "Monbus",
			start: startMonbusPoller, on: func() bool { return monbusLive.Load() != nil },
			follows: townLines("ABR-"), health: srcMonbus,
			line: func(l busLine) ([]any, int, string, bool) {
				if monbusLive.Load() == nil || !(l.info.ID == atmUrbanAgencyID && l.code == monbusTownLines["Urbà Abrera"] ||
					l.info.ID == gencatBusAgencyID && isMonbusSubAgency(l.route().SubAgency)) {
					return nil, 0, "", false
				}
				return monbusLineBuses(l.op, l.code, l.direction, l.now), 0, monbusSourceName, true
			},
			all: monbusAllVehicles, count: monbusVehicleCounts,
		},
		{
			// T-mobilitat's file of predictions; for a line it lacks, TMB's own
			// predictions at some stops of the line.
			id: "tmb_bus", name: "TMB Bus (T-mobilitat)",
			start: startTmobPoller, on: func() bool { return tmobLive.Load() != nil },
			line: func(l busLine) (buses []any, _ int, _ string, ok bool) {
				if l.info.ID != tmbAgencyID {
					return nil, 0, "", false
				}
				if buses, ok = tmobLineBuses(l.op, l.code, l.direction, l.now); !ok && !tmbIsMetroCode(l.code) {
					ok = true
					buses = askWithin(4*time.Second, func(ctx context.Context) []any {
						return tmbBusLineBuses(ctx, l.op, l.code, l.direction, l.now)
					})
				}
				return buses, 0, "tmb_bus_predictions", ok
			},
			all: tmobAllVehicles, count: tmobVehicleCounts,
		},
		{
			follows: allLines(isAgency(tmbAgencyID)),
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return tmbLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
		},
		{
			// The minutes left at a stop of the town, asked when it is opened.
			follows: figueresBoard, health: srcFigueres,
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return figueresLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
		},
		{
			// Val d'Aran (ALSA) live stop arrival estimations, asked on demand.
			start: startValdaranFeed, on: func() bool { return valdaranLive.Load() != nil },
			follows: valdaranBoardFollows, health: srcValdaran,
			board: func(ctx context.Context, l busLine, stop rtLineStop) *Obj {
				return valdaranLiveDepartures(ctx, stop, l.code, l.direction, l.now)
			},
		},
	}
}

// startBusFeeds starts those that are configured, and returns what stops each.
func startBusFeeds() (stops []func()) {
	for i := range busFeeds {
		if start := busFeeds[i].start; start != nil {
			stops = append(stops, start())
		}
	}
	return stops
}

func busFeedsOn() bool {
	for i := range busFeeds {
		if on := busFeeds[i].on; on != nil && on() {
			return true
		}
	}
	return false
}

// followedWhole says whether an operator's buses are being followed now.
func followedWhole(agencyID string) bool {
	for i := range busFeeds {
		if f := &busFeeds[i]; f.whole != nil && f.whole(agencyID) && f.on() {
			return true
		}
	}
	return false
}

func followedVehicles(now time.Time, box *trainBox) (buses []any) {
	for i := range busFeeds {
		if all := busFeeds[i].all; all != nil {
			buses = append(buses, all(now, box)...)
		}
	}
	return buses
}

func followedLineBuses(l busLine) (buses []any, stale int, source string, ok bool) {
	for i := range busFeeds {
		if line := busFeeds[i].line; line != nil {
			if buses, stale, source, ok = line(l); ok {
				return buses, stale, source, true
			}
		}
	}
	return nil, 0, "", false
}

// onDemandBoard is how a stop's live departures are asked for at operators
// that are not polled, or only in part; nil when there is nothing to ask.
func onDemandBoard(l busLine, stop rtLineStop) func(context.Context) *Obj {
	for i := range busFeeds {
		if f := &busFeeds[i]; f.board != nil && f.follows(l.info.ID, l.code) {
			return func(ctx context.Context) *Obj { return f.board(ctx, l, stop) }
		}
	}
	return nil
}

// lineSources are the only sources of a bus line's positions, as sourcesHealth
// calls them. AMB's app knows where the buses of Moventis are, but not when they
// come: that is Moventis' alone.
func lineSources(agencyID, code string) (names []string) {
	for i := range busFeeds {
		if f := &busFeeds[i]; f.health != "" && f.follows(agencyID, code) && !containsString(names, f.health) {
			names = append(names, f.health)
		}
	}
	return names
}
