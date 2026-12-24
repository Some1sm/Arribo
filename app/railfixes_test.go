package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var railFixT0 = time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)

// tripFeedAt is a trip feed of one trip with the predictions of its stops.
func tripFeedAt(header time.Time, canceled bool, at map[string]time.Time, delay int32) *FeedMessage {
	tu := &TripUpdate{}
	tu.Trip.TripID = "T"
	if canceled {
		tu.Trip.ScheduleRelationship = gtfsTripCanceled
	}
	for _, s := range []string{"A", "B", "C"} {
		if when, ok := at[s]; ok {
			tu.StopTimeUpdates = append(tu.StopTimeUpdates, StopTimeUpdate{StopID: s, Arrival: &StopTimeEvent{Time: when.Unix(), Delay: delay, hasTime: true, hasDelay: true}})
		}
	}
	fm := &FeedMessage{Entities: []Entity{{ID: "1", TripUpdate: tu}}}
	fm.Header.Timestamp = uint64(header.Unix())
	return fm
}

func afterMin(m int) time.Time { return railFixT0.Add(time.Duration(m) * time.Minute) }

func TestTrainCancelledLateHasNoVisits(t *testing.T) {
	tr := newRailVisitTracker("x", "rail")
	tr.observe(context.Background(), railFixT0, nil, tripFeedAt(railFixT0, false, map[string]time.Time{"A": afterMin(2), "B": afterMin(5), "C": afterMin(20)}, 0))
	for m := 1; m <= 40; m++ {
		if got := tr.observe(context.Background(), afterMin(m), nil, tripFeedAt(afterMin(m), true, nil, 0)); len(got) != 0 {
			t.Fatalf("+%d min: a cancelled train visited %s", m, got[0].StopID)
		}
	}
}

func TestFrozenTripFeedIsNotRecorded(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("x", "rail")
	tr.observe(ctx, railFixT0, nil, tripFeedAt(railFixT0, false, map[string]time.Time{"A": afterMin(10), "B": afterMin(20)}, 0))
	tr.feedFrozen(railFixT0.Unix())
	// The feed is back at +31: the train really is 40 minutes late.
	got := 0
	for m := 31; m <= 70; m++ {
		for _, v := range tr.observe(ctx, afterMin(m), nil, tripFeedAt(afterMin(m), false, map[string]time.Time{"A": afterMin(50), "B": afterMin(60)}, 2400)) {
			got++
			if v.DelaySec != 2400 {
				t.Errorf("visit at %s with a delay of %d s", v.StopID, v.DelaySec)
			}
		}
	}
	if got != 2 {
		t.Errorf("%d real visits recorded, want 2", got)
	}
}

func TestStopsPassedBeforeAStartAreNotRecordedAgain(t *testing.T) {
	at := map[string]time.Time{"A": afterMin(-30), "B": afterMin(-20), "C": afterMin(1)}
	tr := newRailVisitTracker("x", "rail")
	got := tr.observe(context.Background(), railFixT0, nil, tripFeedAt(railFixT0, false, at, 60))
	for m := 1; m <= 6; m++ {
		got = append(got, tr.observe(context.Background(), afterMin(m), nil, tripFeedAt(afterMin(m), false, at, 60))...)
	}
	if len(got) != 1 || got[0].StopID != "C" {
		t.Errorf("recorded %+v, want only C", got)
	}
}

// boardOf is the board of station 79500 for one trip.
func boardOf(snap *rtSnapshot, trip string, aimed, now time.Time, startUnix int64) []any {
	row := O("tripId", trip, "headsign", "X", "directionId", 0.0, "departUnix", float64(aimed.Unix()), "stopId", "79500", "platform", "", "startUnix", float64(startUnix))
	return railDeparturesResponse(reportOperators[0], rtLineStop{ID: "79500", Name: "S"}, []any{row}, snap, nil, nil, now).Arr("departures")
}

func freshSnap(now time.Time, vehicles ...rtVehicle) *rtSnapshot {
	return &rtSnapshot{AgencyID: "renfe_rodalies", FetchedAt: now, FeedTimestamp: uint64(now.Unix()), TripsFetchedAt: now, TripFeedTimestamp: uint64(now.Unix()), Vehicles: vehicles}
}

func TestLateRegionalTrainStaysOnTheBoard(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 5, 0, 0, madrid)
	d, dm := int32(25*60), 25.0
	const trip = "5127M15001R11"
	train := rtVehicle{AgencyID: "renfe_rodalies", TripID: trip, Label: "15001", Feed: feedLDVisor, ObservedAt: now.Unix() - 10, DelaySec: &d, HasDelayFromTripUpdate: true, LineCode: "R11"}
	visor := freshSnap(now, train)
	visor.RenfeMap = &renfeMapSnapshot{At: now, LDAt: now, CommuterAt: now, LD: map[string]renfeLDTrain{"15001": {DelayMins: &dm, ObservedSec: now.Unix() - 10}}}
	train.Feed, train.FeedTS = "ld", uint64(now.Unix())
	official := freshSnap(now, train)
	official.LDTripsFetchedAt, official.LDTripFeedTimestamp = now, uint64(now.Unix())
	for name, snap := range map[string]*rtSnapshot{"web map": visor, "long-distance feed": official} {
		for _, mins := range []int{2, -5} {
			got := boardOf(snap, trip, now.Add(time.Duration(mins)*time.Minute), now, 0)
			if len(got) != 1 {
				t.Errorf("%s, scheduled %+d min: %d rows, want 1", name, mins, len(got))
				continue
			}
			if row := got[0].(*Obj); row.Get("delayMins") != 25.0 || row.Get("isRealTime") != true || (row.Get("unofficial") == true) != (name == "web map") {
				t.Errorf("%s, scheduled %+d min: %s", name, mins, toJSON(row))
			}
		}
	}
	official.LDTripFeedTimestamp = uint64(now.Add(-time.Hour).Unix())
	if got := boardOf(official, trip, now.Add(2*time.Minute), now, 0); len(got) != 1 || got[0].(*Obj).Get("delayMins") != nil {
		t.Errorf("an hour-old long-distance delay is still used: %s", toJSON(got))
	}
}

func TestTrainThatLeftDoesNotComeBack(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 12, 0, 0, madrid)
	aimed := now.Add(-12 * time.Minute)
	start := aimed.Add(-10 * time.Minute).Unix()
	snap := freshSnap(now, rtVehicle{AgencyID: "renfe_rodalies", TripID: "T1", StopID: "79501", ObservedAt: now.Unix() - 10, nextAfterStart: 14 * 60})
	snap.TripDelays = map[string]int32{"T1": 15 * 60}
	if got := boardOf(snap, "T1", aimed, now, start); len(got) != 0 {
		t.Errorf("held at the next station, still on this board: %s", toJSON(got))
	}
	snap.Vehicles[0].nextAfterStart = 9 * 60 // still on its way here
	if got := boardOf(snap, "T1", aimed, now, start); len(got) != 1 {
		t.Errorf("a late train that has not come yet: %d rows, want 1", len(got))
	}
}

func TestDelayOfAStuckFeedIsNotShown(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, madrid)
	d := int32(1500)
	snap := freshSnap(now, rtVehicle{AgencyID: "renfe_rodalies", TripID: "T", LineCode: "R1", ObservedAt: now.Unix() - 10, DelaySec: &d, HasDelayFromTripUpdate: true})
	if got := trainJSON(reportOperators[0], snap, &snap.Vehicles[0], now).Get("delayMins"); got != 25.0 {
		t.Errorf("fresh feed: delay %v, want 25", got)
	}
	snap.TripFeedTimestamp = uint64(now.Add(-2 * time.Hour).Unix())
	if got := trainJSON(reportOperators[0], snap, &snap.Vehicles[0], now); got.Get("delayMins") != nil || got.Get("delaySource") != nil {
		t.Errorf("trip feed two hours old: %v from %v", got.Get("delayMins"), got.Get("delaySource"))
	}
}

func TestShortRunningTrainKeepsItsOwnDestination(t *testing.T) {
	now := time.Now()
	info := reportOperators[0]
	snap := freshSnap(now,
		rtVehicle{TripID: "SHORT", LineCode: "R1", ObservedAt: now.Unix(), headsign: "Mataró"},
		rtVehicle{TripID: "LONG", LineCode: "R1", ObservedAt: now.Unix()})
	buses, _ := railLineTrains(info, "R1", "renfe_rodalies:R1", "both", map[int]string{0: "Maçanet"}, []trainFeed{{info: info, snap: snap}}, now)
	if len(buses) != 2 || buses[0].(*Obj).Str("destination") != "Mataró" || buses[1].(*Obj).Str("destination") != "Maçanet" {
		t.Errorf("destinations: %s", toJSON(buses))
	}
}

func TestUsualPlatformFollowsAChange(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "h.db")
	t.Setenv("DB_PATH", dbPath)
	h := openSeededTestHistoryDB(t, dbPath, defaultSnapshotHours, 30)
	now := int64(nowMs() / 1000)
	if err := h.withTx(func() error {
		for d := 120; d >= 0; d-- {
			platform := "1"
			if d < 25 {
				platform = "2"
			}
			for i := 0; i < 4; i++ {
				h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: platform, Seen: now - int64(d)*86400})
			}
		}
		// One stray train on the old platform.
		h.recordRailPlatformLocked(railPlatformSighting{AgencyID: "renfe_rodalies", StopID: "79500", Line: "R1", Platform: "1", Seen: now})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.usualPlatforms("renfe_rodalies", "79500", "R1")["0"]; got != "2" {
		t.Errorf("usual platform %q, want 2", got)
	}
}

func TestBoardWindowKeepsTheTrainsToCome(t *testing.T) {
	now := railFixT0
	var deps []railDeparture
	for m := -180; m < 180; m++ {
		deps = append(deps, railDeparture{DepartUnix: afterMin(m).Unix()})
	}
	got := boardWindow(deps, now)
	if len(got) != 300 || got[0].DepartUnix != afterMin(-150).Unix() || got[299].DepartUnix != afterMin(149).Unix() {
		t.Errorf("%d rows", len(got))
	}
	if short := boardWindow(deps[175:182], now); len(short) != 7 {
		t.Errorf("a quiet line: %d rows, want 7", len(short))
	}
}

func TestFgcRidershipReadsEveryPage(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		off := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("offset"), &off)
		var rows []string
		for i := off; i < off+100 && i < 250; i++ {
			total := 1000 + i
			if i == 7 {
				total = 0
			}
			rows = append(rows, fmt.Sprintf(`{"any":"2024","linia":"BV","estacio":"Estacio %d","total":%d}`, i, total))
		}
		fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(rows, ","))
	}))
	defer srv.Close()
	transport, base, live := rtHTTP.Transport, fgcRidershipBaseURL, fgcRidershipLive.Load()
	t.Cleanup(func() {
		rtHTTP.Transport, fgcRidershipBaseURL = transport, base
		fgcRidershipLive.Store(live)
	})
	rtHTTP.Transport = http.DefaultTransport
	fgcRidershipBaseURL = srv.URL + "/x?limit=100"
	fgcRidershipLive.Store(nil)
	upstreamGuard.recordSuccess(fgcMetaBackoffKey)
	refreshFgcRidership(context.Background(), "")
	s := fgcRidershipLive.Load()
	if s == nil || calls != 3 || len(s.ByStation) != 249 {
		t.Errorf("%d requests", calls)
	}
}
