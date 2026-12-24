package main

import (
	"testing"
	"time"
)

func departureAt(t *testing.T, board *Obj, clock string) *Obj {
	t.Helper()
	for _, d := range append(board.Arr("departures"), board.Arr("upcomingDepartures")...) {
		if o := d.(*Obj); o.Str("departureTime") == clock {
			return o
		}
	}
	t.Fatalf("no departure at %s in %s", clock, toJSON(board))
	return nil
}

// On 23 December 2026 at 18:18 the board of Rosselló said "1 min" for a trip
// that had to leave Rodalies at 18:04 and that no bus was running.
func TestATripNobodySeesIsNotCountedDown(t *testing.T) {
	now := time.Date(2026, 12, 23, 18, 18, 30, 0, madrid)
	board := func(observed time.Duration) (*Obj, *Obj) {
		w := newBenchWorldWithSoap(t, now.UnixMilli(), true, func(action, _ string) (int, string, error) {
			d := map[bool]string{true: "StopMonitoringDelivery", false: "VehicleMonitoringDelivery"}[action == "GetStopMonitoring"]
			return 200, "<" + d + "><Status>true</Status></" + d + ">", nil
		})
		w.mu.Lock()
		defer w.mu.Unlock()
		if observed >= 0 {
			// The bus that passed at 18:10, by now well beyond the stop.
			at := float64(now.Add(-observed).UnixMilli())
			w.fr.ingestVehicle(O("vehicleId", "2671", "lineId", "1", "lineCode", "L1", "agency", "Mataró Bus", "direction", "0",
				"lat", 41.5331, "lon", 2.4451, "timestamp", at, "observedAt", at))
			w.siri.cache = map[string]*siriCacheEntry{}
		}
		opts := O("skipCache", true)
		return w.tracker.getStopDepartures("1024", "1", "0", opts), w.tracker.getTargetStopETA("1", "1024", "0", opts)
	}

	b, eta := board(20 * time.Second)
	if d := departureAt(t, b, "18:20"); !d.Bool("notSeen") {
		t.Errorf("nobody runs the 18:20 and the board does not say so: %s", toJSON(d))
	}
	if d := departureAt(t, b, "18:33"); d.Has("notSeen") {
		t.Errorf("the 18:33 has only just left its first stop: %s", toJSON(d))
	}
	if next := asObj(eta.Get("nextBus")); next.Str("departureTime") != "18:33" {
		t.Errorf("the next bus is not the one nobody sees: %s", toJSON(next))
	}

	for name, b := range map[string]*Obj{
		"no bus of the line":   first(board(-1)),
		"only an old position": first(board(5 * time.Minute)),
	} {
		if d := departureAt(t, b, "18:20"); d.Has("notSeen") {
			t.Errorf("%s: nothing is known of any bus, yet %s", name, toJSON(d))
		}
	}
}

func first(a, _ *Obj) *Obj { return a }

func TestATrainNobodySeesIsMarked(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	at := func(min int) float64 { return float64(now.Unix() + int64(min)*60) }
	row := func(trip string, start, here int) any {
		return O("tripId", trip, "headsign", "Centre", "directionId", 0.0, "departUnix", at(here), "startUnix", at(start))
	}
	sched := []any{
		row("passed", -30, -2), row("unseen", -20, 3), row("late", -4, 8), row("seen", -10, 12),
		row("noDelay", -10, 14), row("later", 20, 40),
		O("tripId", "noStart", "headsign", "Centre", "directionId", 0.0, "departUnix", at(5), "startUnix", 0.0),
	}
	snap := func(trips ...string) *rtSnapshot {
		s := &rtSnapshot{FeedTimestamp: uint64(now.Unix()), TripsFetchedAt: now, TripFeedTimestamp: uint64(now.Unix()), TripDelays: map[string]int32{"seen": 60, "passed": 0}}
		for _, id := range trips {
			s.Vehicles = append(s.Vehicles, rtVehicle{TripID: id})
		}
		return s
	}
	marked := func(s *rtSnapshot) map[string]bool {
		out := map[string]bool{}
		for _, d := range railDeparturesResponse(reportOperators[1], rtLineStop{ID: "A"}, sched, s, nil, nil, now).Arr("departures") {
			if o := d.(*Obj); o.Has("notSeen") {
				out[o.Str("tripId")] = true
			}
		}
		return out
	}
	for name, s := range map[string]*rtSnapshot{"one before it is seen": snap("passed", "noDelay"), "one after it is seen": snap("seen", "noDelay")} {
		got := marked(s)
		if name == "one after it is seen" && len(got) != 1 || !got["unseen"] || got["late"] || got["later"] || got["noDelay"] || got["noStart"] {
			t.Errorf("%s: marked %v", name, got)
		}
	}
	// Without another train seen there is nothing to compare with.
	for name, s := range map[string]*rtSnapshot{"no feed": nil, "nobody": snap(), "only one that has not left": snap("later")} {
		if got := marked(s); len(got) != 0 {
			t.Errorf("%s: marked %v", name, got)
		}
	}
}

func TestRunSecondsTo(t *testing.T) {
	s := &DirSchedule{Stops: []*SchedStop{{ID: "A"}, {ID: "B"}, {ID: "C"}}, StopTravelSecMap: O("B", 600.0), Departures: []string{"23:55", "10:00"}}
	if got := runSecondsTo(s, "B"); got["00:05"] != 600 || got["10:10"] != 600 {
		t.Errorf("from the travel time: %v", got)
	}
	if got := runSecondsTo(s, "Z"); len(got) != 0 {
		t.Errorf("a stop of another line: %v", got)
	}
}
