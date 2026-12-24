package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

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

// Mataró's own buses are not in any GTFS file. A journey with one of them and a
// train is found like any other, not hidden by a walk to another town's bus.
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
	// Trains of the R1 every quarter of an hour, both ways, and a slow bus from a
	// stop 1.5 km away from the door.
	var rides []railLeg
	for i := range int64(24) {
		out := railLeg{Agency: "renfe_rodalies", Trip: fmt.Sprint("out", i), Line: "R1", BoardStop: "MAT", AlightStop: "SANTS",
			BoardLat: 41.5333852, BoardLon: 2.44553025, AlightLat: 41.3790, AlightLon: 2.1400, Board: at(15*i) / 1000, Alight: at(15*i+45) / 1000}
		back := out
		back.Trip = fmt.Sprint("back", i)
		back.BoardStop, back.AlightStop = out.AlightStop, out.BoardStop
		back.BoardLat, back.BoardLon, back.AlightLat, back.AlightLon = out.AlightLat, out.AlightLon, out.BoardLat, out.BoardLon
		rides = append(rides, out, back)
	}
	far := railLeg{Agency: "gencat_bus", Trip: "far", Line: "FAR", BoardStop: "F", AlightStop: "S", BoardLat: 41.5584, BoardLon: 2.42533,
		AlightLat: 41.3790, AlightLon: 2.1400, Board: at(25) / 1000, Alight: at(300) / 1000}
	k, _ := setupMultiAgencyRailPlanEnv(t, feedsOfRides(append(rides, far)))
	ask := func(t *testing.T, target string) bridgePlan {
		w := newWorld("bridge") // the timetables of the repository
		s := &Server{w: w, router: newTransitRouter(w.tracker), registry: newTrackerRegistry(w.tracker),
			historyQueryFn: func(ctx context.Context, op string, args any, _ float64) (any, error) {
				if op != "planRail" {
					return nil, nil
				}
				return k.railPlanOp(ctx, args.(*Obj))
			}}
		var got bridgePlan
		if err := json.Unmarshal(runHandlerReq(t, s, "GET", target, nil, s.hPlan).body, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	tail := "&to=Sants&toLat=41.3790&toLon=2.1400&departureDate=" + day + "&departureTime=12:00"

	got := ask(t, "/api/plan?from=Roca+Blanca&fromLat=41.5449&fromLon=2.42533"+tail)
	if !got.Success || len(got.Itineraries) == 0 {
		t.Fatalf("success %v, %d journeys", got.Success, len(got.Itineraries))
	}
	first := got.Itineraries[0]
	if len(first.Legs) != 2 || first.Legs[0].AgencyID != mataroAgency.ID || first.Legs[1].LineCode != "R1" {
		t.Fatalf("the first journey is not the city bus and the train: %+v", first)
	}
	for _, it := range got.Itineraries {
		if it.Legs[0].LineCode == "FAR" {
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
	got = ask(t, "/api/plan?from=Sants&fromLat=41.3790&fromLon=2.1400&to=Roca+Blanca&toLat=41.5449&toLon=2.42533&departureDate="+day+"&departureTime=12:00")
	if len(got.Itineraries) == 0 {
		t.Fatal("no way back")
	}
	if legs := got.Itineraries[0].Legs; len(legs) != 2 || legs[1].AgencyID != mataroAgency.ID {
		t.Fatalf("the way back does not end with the city bus: %+v", got.Itineraries[0])
	}
}
