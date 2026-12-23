package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveBoardsWithin(t *testing.T) {
	l := &liveBoards{tasks: map[string]*liveTask{}}
	ctx := context.Background()
	quick := func(context.Context) *Obj { return O("n", 1.0) }
	if v, pending := l.within(ctx, "quick", time.Second, time.Second, quick); pending || v.Num("n") != 1 {
		t.Fatalf("a quick answer: %v, %v", v, pending)
	}

	var asked atomic.Int32
	release := make(chan struct{})
	slow := func(ctx context.Context) *Obj {
		asked.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return O("n", 2.0)
	}
	// The one who asked first going away does not stop the request.
	first, cancel := context.WithCancel(ctx)
	cancel()
	if v, pending := l.within(first, "slow", time.Second, 5*time.Second, slow); !pending || v != nil {
		t.Fatalf("a visitor who left: %v, %v", v, pending)
	}
	if v, pending := l.within(ctx, "slow", time.Millisecond, 5*time.Second, slow); !pending || v != nil {
		t.Fatalf("a slow answer should be pending: %v, %v", v, pending)
	}
	time.AfterFunc(liveWait+50*time.Millisecond, func() { close(release) })
	if v, pending := l.within(ctx, "slow", 5*time.Second, 5*time.Second, slow); pending || v.Num("n") != 2 {
		t.Fatalf("the late answer: %v, %v", v, pending)
	}
	if v, pending := l.within(ctx, "slow", time.Second, time.Second, slow); pending || v.Num("n") != 2 {
		t.Fatalf("a late answer is kept for whoever comes back: %v, %v", v, pending)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the operator was asked %d times, want 1", n)
	}

	if v, pending := l.within(ctx, "panic", time.Second, time.Second, func(context.Context) *Obj { panic("x") }); v != nil || pending {
		t.Errorf("a panic: %v, %v", v, pending)
	}
}

// A slow Avanza does not hold back the timetable, and its answer is there for
// the next request.
func TestStopBoardDoesNotWaitForSlowArrivals(t *testing.T) {
	w, stops := newTestNearbyWorld(1)
	release := make(chan struct{})
	var asked atomic.Int32
	expected := isoString(nowMs() + 4*60*1000)
	w.siri.soap = func(action, _ string) (int, string, error) {
		if action != "GetStopMonitoring" {
			return 200, `<VehicleMonitoringDelivery><Status>true</Status></VehicleMonitoringDelivery>`, nil
		}
		asked.Add(1)
		<-release
		return 200, `<StopMonitoringDelivery><Status>true</Status><MonitoredStopVisit><LineRef>1</LineRef><PublishedLineName>L1</PublishedLineName>
			<DirectionName>Anada</DirectionName><DestinationName>Dest</DestinationName><VehicleRef>V1</VehicleRef>
			<ExpectedArrivalTime>` + expected + `</ExpectedArrivalTime><AimedArrivalTime>` + expected + `</AimedArrivalTime></MonitoredStopVisit></StopMonitoringDelivery>`, nil
	}
	board := func() *Obj {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.tracker.getStopDepartures(stops[0], "", Undefined, O("liveUntil", float64(time.Now().Add(30*time.Millisecond).UnixMilli())))
	}
	started := time.Now()
	if b := board(); !b.Bool("livePending") {
		t.Errorf("the first board should say live times are on their way: %s", toJSON(b))
	}
	if b := board(); !b.Bool("livePending") {
		t.Errorf("a pending board must not be remembered: %s", toJSON(b))
	}
	if d := time.Since(started); d > time.Second {
		t.Errorf("two boards took %v", d)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	b := board()
	for b.Bool("livePending") && time.Now().Before(deadline) {
		b = board()
	}
	if deps := b.Arr("departures"); b.Has("livePending") || len(deps) != 1 || !truthy(asObj(deps[0]).Get("isRealTime")) {
		t.Errorf("the live board: %s", toJSON(b))
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("Avanza was asked %d times, want 1", n)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.tracker.arrivalTasks) != 0 {
		t.Errorf("tasks left: %v", w.tracker.arrivalTasks)
	}
}

// The other operators: the timetable first, marked, then the live board.
func TestRailDeparturesPending(t *testing.T) {
	stop := rtLineStop{ID: "1000", Name: "Plaça", Lat: 41.5, Lon: 2.1}
	op := &rtCatalogOp{AgencyID: tmbAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "H8"}},
		Profiles: map[string]*rtLineProfile{"H8": {Code: "H8", Directions: []rtLineDirection{{Stops: []*rtLineStop{&stop}}}}}}
	info := operatorInfo{ID: tmbAgencyID, Name: "TMB"}
	s := newTestServer(t, func(string, any, float64) (any, error) {
		return O("departures", []any{O("tripId", "T", "headsign", "Fòrum", "directionId", 0.0, "departUnix", float64(nowMs()/1000+600), "stopId", "1000", "platform", "")}), nil
	})
	ask := func() *Obj {
		return answered(t, s, "/api/line/tmb:H8/stop/1000/departures?direction=0", func(q *xreq, res *xres) error {
			q.params.Set("stopId", "1000")
			s.railDepartures(q, res, info, op, "H8")
			return nil
		}).ObjAt("data")
	}
	key := tmbAgencyID + "\x00H8\x001000\x000"
	task := &liveTask{done: make(chan struct{})} // a request that is taking long
	func() {
		liveDepartureBoards.mu.Lock()
		defer liveDepartureBoards.mu.Unlock()
		liveDepartureBoards.tasks[key] = task
	}()
	t.Cleanup(func() {
		liveDepartureBoards.mu.Lock()
		defer liveDepartureBoards.mu.Unlock()
		delete(liveDepartureBoards.tasks, key)
	})
	if d := ask(); !d.Bool("livePending") || len(d.Arr("departures")) != 1 {
		t.Errorf("the timetable while live times are on their way: %s", toJSON(d))
	}
	task.val = O("departures", []any{}, "source", "live")
	close(task.done)
	if d := ask(); d.Has("livePending") || d.Str("source") != "live" {
		t.Errorf("the live board: %s", toJSON(d))
	}
}

// A board that came in time is forgotten before anyone gets it: whoever asks
// next asks again, and is not given the one before.
func TestLiveBoardsAskAgainAfterAnAnswer(t *testing.T) {
	boards := &liveBoards{tasks: map[string]*liveTask{}}
	for i := range 5000 {
		got, pending := boards.within(context.Background(), "k", time.Minute, time.Minute, func(context.Context) *Obj { return O("n", float64(i)) })
		if pending || got.Num("n") != float64(i) {
			t.Fatalf("request %d: got %v, pending %v", i, got, pending)
		}
	}
}
