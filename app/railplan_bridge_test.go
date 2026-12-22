package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

// bridgeRailItin is a one-train itinerary in the regional planner's format.
func bridgeRailItin(id string, board, alight int64, walkM float64) *Obj {
	var walk any
	if walkM > 0 {
		walk = O("distanceMeters", walkM, "durationSeconds", walkM/80*60)
	}
	return O("id", id, "type", "direct", "transfersCount", 0.0, "stopsCount", 9.0,
		"walkToFirstStop", walk, "walkFromLastStop", nil,
		"legs", []any{O("mode", "rail", "agencyId", "renfe_rodalies", "lineCode", id,
			"boardAt", isoString(board), "alightAt", isoString(alight), "waitMinutes", 0.0,
			"durationMinutes", float64(alight-board)/60000)},
		"arrivalAt", isoString(alight), "walkingDistanceMeters", walkM, "walkingMinutes", walkM/80,
		"isRealTime", false, "timingSource", "timetable")
}

type bridgePlan struct {
	Success     bool
	Itineraries []struct {
		ID          string
		ArrivalAt   string
		InitialWait float64 `json:"initialWaitMinutes"`
		NextMins    float64 `json:"nextDepartureMinutes"`
		Legs        []struct {
			AgencyID, LineCode, BoardAt, AlightAt string
			NextDepartureMinutes, WaitMinutes     float64
		}
	}
}

// The regional planner does not know Mataró's own buses. What it finds instead
// (a walk to another town's bus) must not hide the journey with them.
func TestPlanComparesTheCityBusWithWhatTheRegionalPlannerFinds(t *testing.T) {
	const day = "2026-06-15"
	prevRoot := appRoot
	t.Cleanup(func() { appRoot = prevRoot })
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	appRoot = root
	ensurePlannerTestSchedules(t)
	noon, err := requestedInstant(day, "12:00", 0)
	if err != nil {
		t.Fatal(err)
	}
	at := func(min int64) int64 { return int64(noon) + min*60000 }
	ask := func(t *testing.T, target string) (bridgePlan, int) {
		w := newWorld("bridge") // the timetables of the repository
		fromStation := 0
		s := &Server{w: w, router: newTransitRouter(w.tracker), registry: newTrackerRegistry(w.tracker),
			historyQueryFn: func(_ context.Context, _ string, args any, _ float64) (any, error) {
				a := args.(*Obj)
				far := bridgeRailItin("FAR", at(5+20), at(300), 1500)
				far.Set("transfersCount", 1.0)
				list := []any{far}
				if a.ObjAt("to").Str("name") == mataroRodaliesRailName {
					list = []any{bridgeRailItin("R1", at(10), at(60), 0)}
				}
				if a.ObjAt("from").Str("name") == mataroRodaliesRailName {
					fromStation++
					ready := int64(a.Num("departUnix")) * 1000
					list = []any{bridgeRailItin("R1", ready+60000, at(150), 0), bridgeRailItin("R1B", at(200), at(260), 0)}
				}
				return O("itineraries", list, "originFound", true, "destFound", true), nil
			}}
		var got bridgePlan
		if err := json.Unmarshal(runHandlerReq(t, s, "GET", target, nil, s.hPlan).body, &got); err != nil {
			t.Fatal(err)
		}
		return got, fromStation
	}
	tail := "&to=Sants&toLat=41.3790&toLon=2.1400&departureDate=" + day + "&departureTime=12:00"

	got, asked := ask(t, "/api/plan?from=Roca+Blanca&fromLat=41.5449&fromLon=2.42533"+tail)
	if !got.Success || asked == 0 || len(got.Itineraries) == 0 {
		t.Fatalf("success %v, %d trains asked from the station, %d journeys", got.Success, asked, len(got.Itineraries))
	}
	first := got.Itineraries[0]
	if len(first.Legs) != 2 || first.Legs[0].AgencyID != mataroAgency.ID || first.Legs[1].LineCode != "R1" {
		t.Fatalf("the first journey is not the city bus and the train: %+v", first)
	}
	for _, it := range got.Itineraries {
		if it.ID == "FAR" {
			t.Fatal("the slower journey with the long walk is still offered")
		}
		prev := int64(0)
		for i, l := range it.Legs {
			board, _ := parseDateJS(l.BoardAt)
			if board < prev {
				t.Errorf("%s: leg %d leaves before the one before it arrives", it.ID, i)
			}
			if want := float64(board-at(0)) / 60000; l.NextDepartureMinutes < want || l.NextDepartureMinutes >= want+1 {
				t.Errorf("%s: leg %d leaves in %v min, said %v", it.ID, i, want, l.NextDepartureMinutes)
			}
			prev, _ = parseDateJS(l.AlightAt)
		}
	}

	// And the way back: the train to Mataró, then the city bus.
	got, asked = ask(t, "/api/plan?from=Sants&fromLat=41.3790&fromLon=2.1400&to=Roca+Blanca&toLat=41.5449&toLon=2.42533&departureDate="+day+"&departureTime=12:00")
	if asked != 0 || len(got.Itineraries) == 0 {
		t.Fatalf("way back: %d trains asked from the station, %d journeys", asked, len(got.Itineraries))
	}
	if legs := got.Itineraries[0].Legs; len(legs) != 2 || legs[1].AgencyID != mataroAgency.ID {
		t.Fatalf("the way back does not end with the city bus: %+v", got.Itineraries[0])
	}

	// A typed name can be a loose match: the regional answer stands.
	got, asked = ask(t, "/api/plan?from=Roca+Blanca"+tail)
	if asked != 0 || len(got.Itineraries) != 1 || got.Itineraries[0].ID != "FAR" {
		t.Fatalf("typed name: %d asked, %+v", asked, got.Itineraries)
	}
}

func TestBusForTrainTakesTheLastOneThatArrives(t *testing.T) {
	bus := func(board, ready, walk float64) bridgeBus {
		return bridgeBus{board: int64(board), ready: ready, totalWalksM: walk}
	}
	buses := []bridgeBus{bus(10e3, 100e3, 100), bus(20e3, 200e3, 150), bus(30e3, 300e3, 150), bus(25e3, 210e3, 900)}
	for leave, want := range map[int64]int64{100e3: 10e3, 199e3: 20e3, 250e3: 20e3, 400e3: 30e3} {
		if got := busForTrain(buses, leave).board; got != want {
			t.Errorf("train at %d: bus at %d, want %d", leave, got, want)
		}
	}
}

func TestJoinBridgedDropsOnlyBeatenJourneys(t *testing.T) {
	const m = int64(60000)
	base := int64(1781517600000)
	ids := func(list []any) (out string) {
		for _, x := range list {
			out += x.(*Obj).Str("id") + " "
		}
		return out
	}
	near := bridgeRailItin("near", base+10*m, base+90*m, 100)
	same := bridgeRailItin("same", base+10*m, base+90*m, 100)
	later := bridgeRailItin("later", base+60*m, base+120*m, 1500)
	worse := bridgeRailItin("worse", base+35*m, base+100*m, 1600) // leaves 5 minutes after near
	if got := ids(joinBridged([]any{later, worse}, []any{near, same}, "fastest")); got != "near same later " {
		t.Errorf("fastest: %q", got)
	}
	if got := ids(joinBridged([]any{worse}, nil, "fastest")); got != "worse " {
		t.Errorf("nothing bridged: %q", got)
	}
}
