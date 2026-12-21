package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFeedFreshnessContractBoundsAndZeroTimestamps(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// Missing or non-positive timestamps always fail closed.
	if rtTimestampFresh("renfe_rodalies", 0, now) || rtTimestampFresh("fgc", -10, now) {
		t.Fatal("rtTimestampFresh must fail closed for zero/negative timestamps")
	}
	if rtTripFeedFresh("renfe_rodalies", now, 0, now) {
		t.Fatal("rtTripFeedFresh must fail closed when feedTS == 0 even if fetchedAt == now")
	}
	if tmbServerTimestampFresh(0, tmbMetroMaxAge, now) || tmbServerTimestampFresh(-1, tmbMetroMaxAge, now) {
		t.Fatal("tmbServerTimestampFresh must fail closed for zero/negative serverMs")
	}

	// Preserve operator-specific thresholds: Rodalies=180s, FGC=300s.
	age240 := uint64(now.Unix() - 240)
	if rtTripFeedFresh("renfe_rodalies", now, age240, now) {
		t.Error("renfe_rodalies trip_updates at 240s should be stale (>180s)")
	}
	if !rtTripFeedFresh("fgc", now, age240, now) {
		t.Error("fgc trip_updates at 240s should remain fresh (<=300s)")
	}
	if rtTripFeedFresh("fgc", now, uint64(now.Unix()-301), now) {
		t.Error("fgc trip_updates at 301s should be stale (>300s)")
	}
	if !tmbServerTimestampFresh(now.Add(-2*time.Minute).UnixMilli(), tmbMetroMaxAge, now) {
		t.Error("TMB serverMs at 2m should be fresh")
	}
	if tmbServerTimestampFresh(now.Add(-4*time.Minute).UnixMilli(), tmbMetroMaxAge, now) {
		t.Error("TMB serverMs at 4m should be stale")
	}
}

func TestFeedFreshnessRenfeLDIsolation(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// 1. Undated LD vehicle must never inherit commuter FeedTimestamp in rtVehicleObservedAt, trainJSON, or noteGaps.
	snap := &rtSnapshot{
		AgencyID:          "renfe_rodalies",
		FetchedAt:         now,
		FeedTimestamp:     uint64(now.Unix() - 10),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix() - 10),
		Vehicles: []rtVehicle{
			{
				AgencyID: "renfe_rodalies", Mode: "rail", VehicleID: "15916", Label: "15916",
				TripID: "5127M15916R11", LineCode: "R11", Lat: 41.98, Lon: 2.82,
				Feed: "ld", ObservedAt: 0, FeedTS: 0,
				DelaySec: i32(300), HasDelayFromTripUpdate: true,
			},
		},
	}
	if obs, src := rtVehicleObservedAt(snap, &snap.Vehicles[0]); obs != 0 || src != nil {
		t.Fatalf("undated LD vehicle inherited commuter timestamp: obs=%d src=%v", obs, src)
	}
	j := trainJSON(reportOperators[0], snap, &snap.Vehicles[0], now)
	if j.Get("stale") != true || j.Get("isRealTime") != false || j.Get("observedAt") != nil || j.Get("positionTimeSource") != nil {
		t.Fatalf("undated LD trainJSON should be stale and undated, got %s", toJSON(j))
	}
	if j.Get("delaySec") != nil || j.Get("delayMins") != nil {
		t.Fatalf("LD train with undated LD trip feed must not emit delay, got %s", toJSON(j))
	}

	// noteGaps must skip undated LD vehicle rather than observing it at commuter FeedTimestamp.
	p := &rtPoller{src: rtSource{AgencyID: "renfe_rodalies", Mode: "rail"}}
	p.noteGaps(snap)
	if p.gapDet != nil && len(p.gapDet.last) != 0 {
		t.Fatalf("noteGaps must not observe undated LD vehicle under commuter FeedTimestamp: %+v", p.gapDet.last)
	}

	// 2. appendLDVehicles rejects undated LD vehicle feeds (Header.Timestamp == 0).
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nA,A,http://e.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type\n51_R11,A,R11,R11,2\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n51_R11,S,5127M15916R11,X,0,\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n79300,Girona,41.98,2.82,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n5127M15916R11,08:00:00,08:00:00,79300,1\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20260101,20271231\n",
	}
	tt := openRailTestTimetableWith(t, feed)
	const d = "2026-11-23"

	var ldTripTS uint64
	var ldVehTS uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ld_veh":
			_, _ = w.Write(ldTestFeedBytes(ldVehTS, ldVP("15916", "1", d, 41.98, 2.82, "15916")))
		case "/ld_trip":
			_, _ = w.Write(ldTestFeedBytes(ldTripTS, ldTU("15916", "1", d, 240)))
		}
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	ldp := &rtPoller{
		src: rtSource{
			AgencyID: "renfe_rodalies", Mode: "rail",
			ldVehicleURL: srv.URL + "/ld_veh",
			ldTripURL:    srv.URL + "/ld_trip",
			bounds:       &cataloniaBounds,
		},
		tt: tt,
	}
	ctx := context.Background()

	// Seed fresh LD trip delay first, then serve frozen HTTP 200 LD trip feed -> must clear p.ldDelays.
	ldTripTS = uint64(time.Now().Unix())
	ldp.pollLDTrips(ctx)
	if ldp.ldDelays["15916"] != 240 {
		t.Fatalf("expected fresh LD delay 240, got %+v", ldp.ldDelays)
	}
	ldTripTS = uint64(time.Now().Add(-10 * time.Minute).Unix())
	ldp.pollLDTrips(ctx)
	if len(ldp.ldDelays) != 0 {
		t.Fatalf("frozen HTTP 200 LD trip_updates must clear ldDelays, got %+v", ldp.ldDelays)
	}

	// Undated LD vehicle feed (Header.Timestamp == 0) must be rejected.
	ldVehTS = 0
	outSnap := &rtSnapshot{FetchedAt: time.Now(), FeedTimestamp: uint64(time.Now().Unix())}
	ldp.appendLDVehicles(ctx, outSnap)
	if len(outSnap.Vehicles) != 0 || outSnap.LDErr == "" {
		t.Fatalf("undated LD vehicle feed should be rejected, got vehicles=%d err=%q", len(outSnap.Vehicles), outSnap.LDErr)
	}
}

func TestFeedFreshnessTramZeroTimestampFailsClosed(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	rtCatalog.Store(tramTbxAgencyID, &rtCatalogOp{
		AgencyID: tramTbxAgencyID,
		Mode:     "tram",
		Lines:    []rtRoute{{Code: "T1", Name: "T1", RouteIDs: []string{"1"}}},
		Profiles: map[string]*rtLineProfile{
			"T1": {
				Code: "T1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "S1", Name: "Francesc Macià", Lat: 41.392, Lon: 2.144},
						{ID: "S2", Name: "L'Illa", Lat: 41.389, Lon: 2.135},
					},
				}},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tramTbxAgencyID) })

	fm := &FeedMessage{
		Header: FeedHeader{Timestamp: 0},
		Entities: []Entity{{
			ID: "e1",
			TripUpdate: &TripUpdate{
				Trip:            TripDescriptor{TripID: "TR1", RouteID: "1"},
				StopTimeUpdates: []StopTimeUpdate{{StopID: "S2", Arrival: &StopTimeEvent{Time: now.Unix() + 30, hasTime: true}}},
			},
		}},
	}
	if vs := tramVehiclesFromFeed(context.Background(), tramTbxAgencyID, nil, fm, nil, nil, now); len(vs) != 0 {
		t.Fatalf("zero TRAM header timestamp must fail closed, got %+v", vs)
	}
}

func TestFeedFreshnessTripUpdatesIngestionAndConsumers(t *testing.T) {
	// 1. pollTrips rejects HTTP 200 frozen or zero header timestamps and clears stale state.
	var feedTS uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arr := int64(time.Now().Unix() + 120)
		feed := pollTestFeed(feedTS,
			pollTestTripEntity("e1", "T1", "R1", 0, i32Ptr(180), "V1", "BUS-1", false,
				pollTestStopTimeUpdate("ST1", nil, &arr, nil, nil)),
			pollTestTripEntity("e2", "T_CAN", "R1", gtfsTripCanceled, nil, "", "", false),
		)
		_, _ = w.Write(feed)
	}))
	defer srv.Close()
	withTestRTTransport(t, srv.Client().Transport)

	p := &rtPoller{src: rtSource{
		AgencyID:  ambAgencyID,
		Mode:      "bus",
		tripURL:   fixedURL(srv.URL),
		noHistory: true,
	}}
	ctx := context.Background()

	// Fresh poll populates trip delays, cancellations, tripVehicles, and tripStops.
	feedTS = uint64(time.Now().Unix())
	if err := p.pollTrips(ctx); err != nil {
		t.Fatalf("fresh pollTrips failed: %v", err)
	}
	if p.trip["T1"] != 180 || !p.canceled["T_CAN"] || p.tripVehicles["T1"] != "BUS-1" || len(p.tripStops["T1"]) == 0 {
		t.Fatalf("fresh pollTrips state incomplete: trip=%v canceled=%v veh=%v stops=%v", p.trip, p.canceled, p.tripVehicles, p.tripStops)
	}

	// Frozen HTTP 200 payload clears all stale trip state.
	feedTS = uint64(time.Now().Add(-10 * time.Minute).Unix())
	if err := p.pollTrips(ctx); err != nil {
		t.Fatalf("frozen pollTrips returned err: %v", err)
	}
	if len(p.trip) != 0 || len(p.canceled) != 0 || len(p.tripVehicles) != 0 || len(p.tripStops) != 0 {
		t.Fatalf("frozen HTTP 200 trip_updates leaked state: trip=%v canceled=%v veh=%v stops=%v", p.trip, p.canceled, p.tripVehicles, p.tripStops)
	}

	// Zero-timestamp HTTP 200 payload also fails closed.
	feedTS = 0
	if err := p.pollTrips(ctx); err != nil {
		t.Fatalf("zero-ts pollTrips returned err: %v", err)
	}
	if len(p.trip) != 0 || len(p.canceled) != 0 || len(p.tripVehicles) != 0 || len(p.tripStops) != 0 {
		t.Fatalf("zero-ts HTTP 200 trip_updates leaked state")
	}

	// 2. railDeparturesResponse gates labelPlatforms by rtVehicleFresh, and cancelled + TripStops by tripsFresh.
	now := time.Unix(1_800_000_000, 0)
	sched := []any{
		O("tripId", "t_plat", "headsign", "Sants", "directionId", 0.0, "departUnix", float64(now.Unix()+300), "stopId", "71801", "platform", "1"),
		O("tripId", "t_can", "headsign", "Sants", "directionId", 0.0, "departUnix", float64(now.Unix()+600), "stopId", "71801", "platform", "1"),
	}
	staleSnap := &rtSnapshot{
		AgencyID:          "renfe_rodalies",
		FetchedAt:         now,
		FeedTimestamp:     uint64(now.Unix() - 600),
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix() - 600),
		Vehicles: []rtVehicle{
			{TripID: "t_plat", StopID: "71801", Label: "R2S-25547-PLATF.(11)", ObservedAt: now.Unix() - 600},
		},
		TripDelays: map[string]int32{"t_plat": 240},
		Canceled:   map[string]bool{"t_can": true},
		TripStops:  map[string][]string{"t_plat": {"P9"}},
	}
	deps := railDeparturesResponse(reportOperators[0], rtLineStop{ID: "71801", Name: "Sants"}, sched, staleSnap, O("P9", "9"), nil, now).Arr("departures")
	if len(deps) != 2 {
		t.Fatalf("expected 2 timetable departures, got %d", len(deps))
	}
	dPlat, dCan := deps[0].(*Obj), deps[1].(*Obj)
	if dPlat.Get("platformSource") == "live" || dPlat.Str("platform") != "1" || dPlat.Get("isRealTime") != false {
		t.Fatalf("stale vehicle/trips leaked live platform or delay: %s", toJSON(dPlat))
	}
	if dCan.Get("isCancelled") != false || dCan.Str("delayStatus") != "scheduled" {
		t.Fatalf("stale trip_updates leaked cancellation: %s", toJSON(dCan))
	}

	// 3. ambLiveTripMap gates on rtTripsFresh even when cached.
	prevAmbCat, hadAmbCat := rtCatalog.Load(ambAgencyID)
	rtCatalog.Store(ambAgencyID, &rtCatalogOp{AgencyID: ambAgencyID})
	t.Cleanup(func() {
		if hadAmbCat {
			rtCatalog.Store(ambAgencyID, prevAmbCat)
		} else {
			rtCatalog.Delete(ambAgencyID)
		}
	})
	ambP := &rtPoller{src: rtSource{AgencyID: ambAgencyID}}
	ambSnap := &rtSnapshot{
		TripsFetchedAt:    now,
		TripFeedTimestamp: uint64(now.Unix() - 30),
		TripVehicles:      map[string]string{"T1": "4501"},
		TripDelays:        map[string]int32{"T1": 240},
		TripStops:         map[string][]string{"T1": {"S1"}},
	}
	ambP.snap.Store(ambSnap)
	pollers := []*rtPoller{ambP}
	prevRT := rtLivePollers.Swap(&pollers)
	t.Cleanup(func() { rtLivePollers.Store(prevRT) })

	if m := ambLiveTripMap(now); m == nil || !m["4501"].hasDelay {
		t.Fatalf("expected fresh ambLiveTripMap entry, got %+v", m)
	}
	// Advance time past 180s -> cached snapshot must now return nil.
	if m := ambLiveTripMap(now.Add(5 * time.Minute)); m != nil {
		t.Fatalf("stale ambLiveTripMap must return nil even after cache warm, got %+v", m)
	}
}

func TestFeedFreshnessOperatorMetaLivePositions(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)

	// Rodalies outage: 2 retained vehicles, both stale -> vehicles=2, livePositions=0.
	outage := trainFeed{
		info: reportOperators[0],
		snap: &rtSnapshot{
			AgencyID:      "renfe_rodalies",
			FetchedAt:     now,
			FeedTimestamp: uint64(now.Unix() - 600),
			VehiclesErr:   "HTTP 503",
			Vehicles: []rtVehicle{
				{VehicleID: "1", ObservedAt: now.Unix() - 600},
				{VehicleID: "2", ObservedAt: 0},
			},
		},
	}
	meta := trainOperatorMeta(outage, now)
	if meta.Num("vehicles") != 2 || meta.Num("livePositions") != 0 {
		t.Fatalf("outage meta: want vehicles=2 livePositions=0, got %s", toJSON(meta))
	}

	// FGC preserves 300s bound: 1 vehicle at 240s (fresh) + 1 at 350s (stale) -> vehicles=2, livePositions=1.
	fgcFeed := trainFeed{
		info: reportOperators[1],
		snap: &rtSnapshot{
			AgencyID:  "fgc",
			FetchedAt: now,
			Vehicles: []rtVehicle{
				{VehicleID: "f1", ObservedAt: now.Unix() - 240},
				{VehicleID: "f2", ObservedAt: now.Unix() - 350},
			},
		},
	}
	fgcMeta := trainOperatorMeta(fgcFeed, now)
	if fgcMeta.Num("vehicles") != 2 || fgcMeta.Num("livePositions") != 1 {
		t.Fatalf("fgc meta: want vehicles=2 livePositions=1, got %s", toJSON(fgcMeta))
	}

	// Estimated operator (TRAM): stale vehicles drop estimatedPositions to 0 while keeping vehicles count.
	tramFeed := trainFeed{
		info: tramTbxOperator,
		snap: &rtSnapshot{
			AgencyID:  tramTbxAgencyID,
			FetchedAt: now,
			Vehicles:  []rtVehicle{{VehicleID: "t1", ObservedAt: now.Unix() - 400}},
		},
	}
	tramMeta := trainOperatorMeta(tramFeed, now)
	if tramMeta.Num("vehicles") != 1 || tramMeta.Num("estimatedPositions") != 0 {
		t.Fatalf("tram meta: want vehicles=1 estimatedPositions=0, got %s", toJSON(tramMeta))
	}
}

func TestFeedFreshnessTmbUpstreamTimestamps(t *testing.T) {
	resetTmbStateForTest(t)
	now := time.UnixMilli(1_800_000_000_000)

	// 1. tmbMetroSnapshot.fresh rejects missing or stale ServerMs even when At == now.
	undated := &tmbMetroSnapshot{
		At:       now,
		ServerMs: 0,
		ByLineStation: map[string][]tmbArrival{
			"L1\x00111": {{Line: "L1", Direction: "0", ArriveMs: now.Add(2 * time.Minute).UnixMilli(), VehicleID: "101"}},
		},
	}
	if undated.fresh(now) {
		t.Fatal("tmbMetroSnapshot with ServerMs==0 must not be fresh")
	}
	staleMetro := &tmbMetroSnapshot{
		At:            now,
		ServerMs:      now.Add(-5 * time.Minute).UnixMilli(),
		ByLineStation: undated.ByLineStation,
	}
	if staleMetro.fresh(now) {
		t.Fatal("tmbMetroSnapshot with 5m-old ServerMs must not be fresh")
	}

	// tmbLiveDepartures returns nil (GTFS fallback) for stale Metro snapshot.
	old := tmbMetroLive.Swap(staleMetro)
	t.Cleanup(func() { tmbMetroLive.Store(old) })
	if res := tmbLiveDepartures(context.Background(), rtLineStop{ID: "1.111", Name: "Bellvitge"}, "L1", "", now); res != nil {
		t.Fatalf("stale TMB Metro must fall back to GTFS (nil), got %s", toJSON(res))
	}

	// tmbDeparturesResponse fails closed for zero or stale fetchedAt.
	if res := tmbDeparturesResponse(rtLineStop{ID: "1.111"}, undated.ByLineStation["L1\x00111"], "", time.Time{}, now); res != nil {
		t.Fatalf("tmbDeparturesResponse must return nil for zero timestamp, got %s", toJSON(res))
	}
	if res := tmbDeparturesResponse(rtLineStop{ID: "1.111"}, undated.ByLineStation["L1\x00111"], "", now.Add(-5*time.Minute), now); res != nil {
		t.Fatalf("tmbDeparturesResponse must return nil for stale timestamp, got %s", toJSON(res))
	}

	// 2. tmbMetroTrainFeed stamps ObservedAt from ServerMs (not snap.At) and rejects stale ServerMs.
	rtCatalog.Store(tmbAgencyID, &rtCatalogOp{
		AgencyID: tmbAgencyID,
		Mode:     "metro",
		Lines:    []rtRoute{{Code: "L1", Name: "L1"}},
		Profiles: map[string]*rtLineProfile{
			"L1": {
				Code: "L1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []rtLineStop{
						{ID: "1.111", Name: "Bellvitge", Lat: 41.344, Lon: 2.107},
						{ID: "1.112", Name: "Av. Carrilet", Lat: 41.351, Lon: 2.111},
					},
				}},
			},
		},
	})
	t.Cleanup(func() { rtCatalog.Delete(tmbAgencyID) })

	if _, ok := tmbMetroTrainFeed(now); ok {
		t.Fatal("tmbMetroTrainFeed must fail closed when ServerMs is stale")
	}

	serverTime := now.Add(-60 * time.Second)
	freshMetro := &tmbMetroSnapshot{
		At:       now,
		ServerMs: serverTime.UnixMilli(),
		ByLineStation: map[string][]tmbArrival{
			"L1\x00112": {{Line: "L1", Direction: "0", ArriveMs: serverTime.Add(45 * time.Second).UnixMilli(), VehicleID: "103"}},
		},
	}
	tmbMetroLive.Store(freshMetro)
	mf, ok := tmbMetroTrainFeed(now)
	if !ok || mf.snap == nil || len(mf.snap.Vehicles) != 1 {
		t.Fatalf("expected 1 fresh TMB metro train, got ok=%v snap=%+v", ok, mf.snap)
	}
	if mf.snap.Vehicles[0].ObservedAt != serverTime.Unix() {
		t.Fatalf("ObservedAt = %d, want upstream ServerMs/1000 = %d (not snap.At %d)", mf.snap.Vehicles[0].ObservedAt, serverTime.Unix(), now.Unix())
	}

	// 3. TMB iBus rejects missing or stale raw.Timestamp and falls back to GTFS.
	t.Setenv("ARRIBO_TMB", "1")
	t.Setenv("TMB_APP_ID", "id")
	t.Setenv("TMB_APP_KEY", "key")
	var busTS int64
	rtHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"timestamp":%d,"parades":[{"codi_parada":"108","linies_trajectes":[{"transit_namespace":"bus","nom_linia":"H10","id_sentit":1,"desti_trajecte":"Badalona","propers_busos":[{"temps_arribada":%d,"id_bus":1825}]}]}]}`,
			busTS, now.Add(3*time.Minute).UnixMilli())
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	busStop := rtLineStop{ID: "2.108", Name: "Mallorca"}

	busTS = 0
	if res := tmbLiveDepartures(context.Background(), busStop, "H10", "0", now); res != nil {
		t.Fatalf("undated TMB bus payload must fall back to GTFS (nil), got %s", toJSON(res))
	}
	busTS = now.Add(-5 * time.Minute).UnixMilli()
	if res := tmbLiveDepartures(context.Background(), rtLineStop{ID: "2.109", Name: "Urgell"}, "H10", "0", now); res != nil {
		t.Fatalf("stale TMB bus payload must fall back to GTFS (nil), got %s", toJSON(res))
	}
	busTS = now.Add(-30 * time.Second).UnixMilli()
	if res := tmbLiveDepartures(context.Background(), rtLineStop{ID: "2.110", Name: "Sants"}, "H10", "0", now); res == nil {
		t.Fatal("fresh TMB bus payload should return live departures")
	}
}
