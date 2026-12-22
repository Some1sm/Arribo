package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// rvFeed builds a Renfe-style feed: each trip lists stops with predicted
// time and delay.
func rvFeed(trips map[string][][3]int64) *FeedMessage {
	fm := &FeedMessage{}
	for trip, stops := range trips {
		tu := &TripUpdate{Trip: TripDescriptor{TripID: trip}}
		for _, s := range stops { // {stop id number, predicted unix, delay s}
			t, d := s[1], int32(s[2])
			tu.StopTimeUpdates = append(tu.StopTimeUpdates, StopTimeUpdate{
				StopID: "S" + string(rune('0'+s[0])), Arrival: &StopTimeEvent{Time: t, hasTime: true, Delay: d, hasDelay: true},
			})
		}
		fm.Entities = append(fm.Entities, Entity{ID: trip, TripUpdate: tu})
	}
	return fm
}

func TestRailVisitTracker(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("renfe_rodalies", "rail")
	t0 := time.Unix(1795100000, 0)

	// Poll 1: trip A next stop S1 (+60 s), trip B next stop S1 (+12000 s, implausible), trip C next stop S2.
	got := tr.observe(ctx, t0, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 120, 60}},
		"B": {{1, t0.Unix() + 300, 12000}},
		"C": {{2, t0.Unix() + 600, 0}},
	}))
	if len(got) != 0 {
		t.Fatalf("poll 1 closed %v", got)
	}
	// Poll 2 (+30 s): A's S1 updated to +90 s and still listed; B moved on to S2 (S1 closes, implausible); C unchanged.
	t1 := t0.Add(30 * time.Second)
	got = tr.observe(ctx, t1, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 150, 90}},
		"B": {{2, t0.Unix() + 900, 12000}},
		"C": {{2, t0.Unix() + 600, 0}},
	}))
	if len(got) != 0 || tr.Implausible != 1 {
		t.Fatalf("poll 2: closed %v, implausible %d", got, tr.Implausible)
	}
	// Poll 3 (+60 s): A moved on to S2, so A@S1 closes with its last delay (90 s); C vanished from the feed.
	t2 := t0.Add(60 * time.Second)
	got = tr.observe(ctx, t2, nil, rvFeed(map[string][][3]int64{
		"A": {{2, t0.Unix() + 400, 100}},
		"B": {{2, t0.Unix() + 900, 12000}},
	}))
	if len(got) != 1 || got[0].TripID != "A" || got[0].StopID != "S1" || got[0].DelaySec != 90 ||
		got[0].ActualUnix != t0.Unix()+150 || got[0].ScheduledUnix != t0.Unix()+60 || got[0].AgencyID != "renfe_rodalies" || got[0].Mode != "rail" {
		t.Fatalf("poll 3 closed %+v", got)
	}
	// Poll 4 (+20 min): A still lists S2 but predicted 13+ min ago -> closes by time.
	// C has been gone > 10 min and its S2 (t0+600) is in the past -> closes too.
	// B's S2 closes by time as implausible.
	t3 := t0.Add(20 * time.Minute)
	got = tr.observe(ctx, t3, nil, rvFeed(map[string][][3]int64{
		"A": {{2, t0.Unix() + 400, 100}},
	}))
	if len(got) != 2 || tr.Implausible != 2 {
		t.Fatalf("poll 4 closed %+v implausible %d", got, tr.Implausible)
	}
	if len(tr.open) != 0 {
		t.Fatalf("still open: %d", len(tr.open))
	}

	// A trip that disappears before its stop's predicted time gives no visit.
	tr2 := newRailVisitTracker("x", "rail")
	tr2.observe(ctx, t0, nil, rvFeed(map[string][][3]int64{"D": {{3, t0.Unix() + 3600, 0}}}))
	got = tr2.observe(ctx, t0.Add(11*time.Minute), nil, &FeedMessage{})
	if len(got) != 0 || len(tr2.open) != 0 {
		t.Fatalf("vanished trip: closed %v, open %d", got, len(tr2.open))
	}
}

// TestStuTimesTimetableChecks: trip "long" of the rail test timetable leaves
// A at 09:00 and reaches B at 09:05 and C at 09:09, every day.
func TestStuTimesTimetableChecks(t *testing.T) {
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	ref, err := gtfsServiceDayRef("20261123")
	if err != nil {
		t.Fatal(err)
	}
	at := func(hms int64) int64 { return ref.Unix() + hms }
	stu := func(stop string, tm *int64, d *int32) StopTimeUpdate {
		ev := &StopTimeEvent{}
		if tm != nil {
			ev.Time, ev.hasTime = *tm, true
		}
		if d != nil {
			ev.Delay, ev.hasDelay = *d, true
		}
		return StopTimeUpdate{StopID: stop, Arrival: ev}
	}
	i64 := func(v int64) *int64 { return &v }
	i32 := func(v int32) *int32 { return &v }
	renfe := &TripUpdate{Trip: TripDescriptor{TripID: "long"}}
	fgc := &TripUpdate{Trip: TripDescriptor{TripID: "long", StartDate: "20261123"}}
	b, c := int64(9*3600+5*60), int64(9*3600+9*60)
	cases := []struct {
		name        string
		tu          *TripUpdate
		s           StopTimeUpdate
		ok          bool
		sched, pred int64
	}{
		{"feed delay agrees", renfe, stu("B", i64(at(b+120)), i32(120)), true, at(b), at(b + 120)},
		{"feed rounding: timetable's seconds kept", renfe, stu("B", i64(at(b+130)), i32(120)), true, at(b), at(b + 130)},
		{"before the origin departure", renfe, stu("B", i64(at(b-15*60)), i32(-900)), false, 0, 0},
		{"within the origin slack", renfe, stu("B", i64(at(9*3600-30)), i32(-330)), true, at(b), at(9*3600 - 30)},
		{"feed delay contradicts its time", renfe, stu("B", i64(at(b+840)), i32(-360)), false, 0, 0},
		{"origin stop itself may be early", renfe, stu("A", i64(at(9*3600-120)), i32(-120)), true, at(9 * 3600), at(9*3600 - 120)},
		{"stop not in the timetable: feed as sent", renfe, stu("Z", i64(at(b)), i32(60)), true, at(b - 60), at(b)},
		{"time only with start_date", fgc, stu("C", i64(at(c+60)), nil), true, at(c), at(c + 60)},
		{"time only, before the origin departure", fgc, stu("C", i64(at(8*3600)), nil), false, 0, 0},
	}
	for _, k := range cases {
		sched, pred, ok := stuTimes(ctx, tt, k.tu, k.s)
		if ok != k.ok || (ok && (sched != k.sched || pred != k.pred)) {
			t.Errorf("%s: got %v %d %d, want %v %d %d", k.name, ok, sched-ref.Unix(), pred-ref.Unix(), k.ok, k.sched-ref.Unix(), k.pred-ref.Unix())
		}
	}
}

func TestRailVisitTrackerClosedKeyDedup(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("renfe_rodalies", "rail")
	t0 := time.Unix(1795100000, 0)

	// Poll 1: normal stop A@S1 and implausible stop B@S1.
	feed := rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 60}},
		"B": {{1, t0.Unix() + 60, 12000}},
	})
	if got := tr.observe(ctx, t0, nil, feed); len(got) != 0 {
		t.Fatalf("poll 1 closed %+v, want none", got)
	}

	// Poll 2 (+5 min): both are past railPastGrace while still listed -> close by time.
	t1 := t0.Add(5 * time.Minute)
	got := tr.observe(ctx, t1, nil, feed)
	if len(got) != 1 || got[0].TripID != "A" || got[0].StopID != "S1" {
		t.Fatalf("poll 2 closed %+v, want only A@S1", got)
	}
	if tr.Implausible != 1 {
		t.Fatalf("poll 2 implausible = %d, want 1", tr.Implausible)
	}
	if len(tr.open) != 0 {
		t.Fatalf("poll 2 open = %d, want 0", len(tr.open))
	}

	// Polls 3..5: past stops remain in the feed every 30 s -> must not re-open,
	// emit duplicates, or increment Implausible.
	for i := 1; i <= 3; i++ {
		ti := t1.Add(time.Duration(i) * 30 * time.Second)
		if dup := tr.observe(ctx, ti, nil, feed); len(dup) != 0 {
			t.Fatalf("poll %d re-emitted %+v, want none", i+2, dup)
		}
		if len(tr.open) != 0 {
			t.Fatalf("poll %d re-opened %d keys, want 0", i+2, len(tr.open))
		}
		if tr.Implausible != 1 {
			t.Fatalf("poll %d implausible = %d, want 1", i+2, tr.Implausible)
		}
	}
}

func TestRailVisitTrackerInvalidStuTimesStaysOpen(t *testing.T) {
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	ref, err := gtfsServiceDayRef("20261123")
	if err != nil {
		t.Fatal(err)
	}
	at := func(hms int64) int64 { return ref.Unix() + hms }
	bSched := int64(9*3600 + 5*60) // trip "long" arrives at B at 09:05
	cSched := int64(9*3600 + 9*60) // trip "long" arrives at C at 09:09

	makeFeed := func(stops ...StopTimeUpdate) *FeedMessage {
		return &FeedMessage{
			Entities: []Entity{{
				ID: "long",
				TripUpdate: &TripUpdate{
					Trip:            TripDescriptor{TripID: "long"},
					StopTimeUpdates: stops,
				},
			}},
		}
	}

	tr := newRailVisitTracker("renfe_rodalies", "rail")
	t0 := time.Unix(at(bSched-120), 0) // 09:03

	// Poll 1: valid prediction for stop B (+60 s -> 09:06).
	got := tr.observe(ctx, t0, tt, makeFeed(StopTimeUpdate{
		StopID:  "B",
		Arrival: &StopTimeEvent{Time: at(bSched + 60), hasTime: true, Delay: 60, hasDelay: true},
	}))
	if len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("poll 1: closed=%d open=%d, want 0/1", len(got), len(tr.open))
	}

	// Poll 2 (+30 s): stop B is still listed but with contradictory delay (rejected by stuTimes).
	// Must stay open rather than closing via passedByList.
	got = tr.observe(ctx, t0.Add(30*time.Second), tt, makeFeed(StopTimeUpdate{
		StopID:  "B",
		Arrival: &StopTimeEvent{Time: at(bSched + 840), hasTime: true, Delay: -360, hasDelay: true},
	}))
	if len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("poll 2 (contradictory): closed=%+v open=%d, want 0/1", got, len(tr.open))
	}

	// Poll 3 (+60 s): stop B is listed with missing Arrival/Departure times (rejected by stuTimes).
	// Must still stay open.
	got = tr.observe(ctx, t0.Add(60*time.Second), tt, makeFeed(StopTimeUpdate{
		StopID: "B",
	}))
	if len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("poll 3 (missing times): closed=%+v open=%d, want 0/1", got, len(tr.open))
	}

	// Poll 4 (+90 s): valid prediction returns (+120 s -> 09:07).
	got = tr.observe(ctx, t0.Add(90*time.Second), tt, makeFeed(StopTimeUpdate{
		StopID:  "B",
		Arrival: &StopTimeEvent{Time: at(bSched + 120), hasTime: true, Delay: 120, hasDelay: true},
	}))
	if len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("poll 4 (valid returns): closed=%+v open=%d, want 0/1", got, len(tr.open))
	}

	// Poll 5 (+120 s): train moves on to stop C (B leaves list) -> B closes once with +120 s.
	got = tr.observe(ctx, t0.Add(120*time.Second), tt, makeFeed(StopTimeUpdate{
		StopID:  "C",
		Arrival: &StopTimeEvent{Time: at(cSched + 120), hasTime: true, Delay: 120, hasDelay: true},
	}))
	if len(got) != 1 || got[0].StopID != "B" || got[0].DelaySec != 120 {
		t.Fatalf("poll 5: closed=%+v, want B with delay 120", got)
	}

	// Also verify a stop with persistent invalid times eventually closes via passedByTime
	// once railPastGrace expires, using its last valid prediction.
	tPast := time.Unix(at(cSched+120), 0).Add(railPastGrace + time.Second)
	got = tr.observe(ctx, tPast, tt, makeFeed(StopTimeUpdate{
		StopID: "C",
	}))
	if len(got) != 1 || got[0].StopID != "C" || got[0].DelaySec != 120 {
		t.Fatalf("past grace with invalid times: closed=%+v, want C with delay 120", got)
	}
}

func TestRailVisitTrackerClosedPruning(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("fgc", "rail")
	t0 := time.Unix(1795100000, 0)

	// Day 1: open and close A@S1.
	tr.observe(ctx, t0, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 30}},
	}))
	tClose := t0.Add(5 * time.Minute)
	got := tr.observe(ctx, tClose, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 30}},
	}))
	if len(got) != 1 || len(tr.closed) != 1 {
		t.Fatalf("day 1 close: closed=%d closedMap=%d, want 1/1", len(got), len(tr.closed))
	}

	// Just before retention expires: replaying Day 1's scheduled timestamp is still suppressed.
	tBefore := tClose.Add(railClosedRetention - time.Minute)
	got = tr.observe(ctx, tBefore, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 30}},
	}))
	if len(got) != 0 || len(tr.open) != 0 || len(tr.closed) != 1 {
		t.Fatalf("before retention: closed=%d open=%d closedMap=%d, want 0/0/1", len(got), len(tr.open), len(tr.closed))
	}

	// At retention expiry: expired entry prunes and same key opens again.
	tNextDay := tClose.Add(railClosedRetention)
	got = tr.observe(ctx, tNextDay, nil, rvFeed(map[string][][3]int64{
		"A": {{1, tNextDay.Unix() + 60, 45}},
	}))
	if len(got) != 0 || len(tr.open) != 1 || len(tr.closed) != 0 {
		t.Fatalf("next day open: closed=%d open=%d closedMap=%d, want 0/1/0", len(got), len(tr.open), len(tr.closed))
	}

	// Day 2 stop closes normally.
	got = tr.observe(ctx, tNextDay.Add(5*time.Minute), nil, rvFeed(map[string][][3]int64{
		"A": {{2, tNextDay.Unix() + 600, 45}},
	}))
	if len(got) != 1 || got[0].TripID != "A" || got[0].StopID != "S1" || got[0].DelaySec != 45 {
		t.Fatalf("day 2 close: got %+v, want A@S1 delay 45", got)
	}
}

func TestRailVisitTrackerConsecutiveDayAfterLateDay1(t *testing.T) {
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	ref1, err := gtfsServiceDayRef("20261123")
	if err != nil {
		t.Fatal(err)
	}
	ref2, err := gtfsServiceDayRef("20261124")
	if err != nil {
		t.Fatal(err)
	}
	bSched := int64(9*3600 + 5*60) // trip "long" arrives at B at 09:05
	cSched := int64(9*3600 + 9*60) // trip "long" arrives at C at 09:09

	fgcFeed := func(startDate string, stopID string, predUnix int64) *FeedMessage {
		return &FeedMessage{
			Entities: []Entity{{
				ID: "long",
				TripUpdate: &TripUpdate{
					Trip: TripDescriptor{TripID: "long", StartDate: startDate},
					StopTimeUpdates: []StopTimeUpdate{{
						StopID:  stopID,
						Arrival: &StopTimeEvent{Time: predUnix, hasTime: true},
					}},
				},
			}},
		}
	}

	tr := newRailVisitTracker("fgc", "rail")

	// Day 1: train runs 20 min late at B (scheduled 09:05, predicted 09:25) and closes at 09:28.
	day1Pred := ref1.Unix() + bSched + 20*60
	tDay1Observe := time.Unix(ref1.Unix()+bSched+15*60, 0)
	if got := tr.observe(ctx, tDay1Observe, tt, fgcFeed("20261123", "B", day1Pred)); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("day 1 open: closed=%d open=%d, want 0/1", len(got), len(tr.open))
	}
	tDay1Close := time.Unix(day1Pred, 0).Add(railPastGrace + time.Minute) // 09:28
	got := tr.observe(ctx, tDay1Close, tt, fgcFeed("20261123", "B", day1Pred))
	if len(got) != 1 || got[0].DelaySec != 20*60 {
		t.Fatalf("day 1 close: got %+v, want delay 1200", got)
	}

	// Day 2: same trip_id runs on time at B (09:05), observed at 09:03 (< 24 h after Day 1 close).
	day2Sched := ref2.Unix() + bSched
	tDay2Observe := time.Unix(day2Sched-2*60, 0)
	if tDay2Observe.Sub(tDay1Close) >= railClosedRetention {
		t.Fatalf("test setup error: expected Day 2 observe within railClosedRetention of Day 1 close")
	}
	if got := tr.observe(ctx, tDay2Observe, tt, fgcFeed("20261124", "B", day2Sched)); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("day 2 open: closed=%d open=%d, want 0/1", len(got), len(tr.open))
	}

	// Day 2: train moves on to C -> B closes on time (delay 0).
	tDay2Close := time.Unix(day2Sched+60, 0)
	got = tr.observe(ctx, tDay2Close, tt, fgcFeed("20261124", "C", ref2.Unix()+cSched))
	if len(got) != 1 || got[0].StopID != "B" || got[0].ScheduledUnix != day2Sched || got[0].DelaySec != 0 {
		t.Fatalf("day 2 close: got %+v, want B at %d delay 0", got, day2Sched)
	}

	// Replaying Day 2's closed stop B alongside upcoming stop C stays deduplicated.
	replayFeed := &FeedMessage{
		Entities: []Entity{{
			ID: "long",
			TripUpdate: &TripUpdate{
				Trip: TripDescriptor{TripID: "long", StartDate: "20261124"},
				StopTimeUpdates: []StopTimeUpdate{
					{StopID: "B", Arrival: &StopTimeEvent{Time: day2Sched, hasTime: true}},
					{StopID: "C", Arrival: &StopTimeEvent{Time: ref2.Unix() + cSched, hasTime: true}},
				},
			},
		}},
	}
	if got := tr.observe(ctx, tDay2Close.Add(30*time.Second), tt, replayFeed); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("day 2 replay: closed=%+v open=%d, want 0/1 (only C open)", got, len(tr.open))
	}
}

func TestRailVisitTrackerSpringForwardDST(t *testing.T) {
	tt := openRailTestTimetable(t)
	ctx := context.Background()
	// Europe/Madrid springs forward on Sunday 2026-03-29 (02:00 -> 03:00),
	// making 2026-03-28 09:05 CET to 2026-03-29 09:05 CEST a 23-hour interval.
	ref1, err := gtfsServiceDayRef("20260328")
	if err != nil {
		t.Fatal(err)
	}
	ref2, err := gtfsServiceDayRef("20260329")
	if err != nil {
		t.Fatal(err)
	}
	bSched := int64(9*3600 + 5*60)
	cSched := int64(9*3600 + 9*60)
	day1Sched := ref1.Unix() + bSched
	day2Sched := ref2.Unix() + bSched
	if day2Sched-day1Sched != 23*3600 {
		t.Fatalf("expected 23h spring-forward interval, got %ds", day2Sched-day1Sched)
	}

	fgcFeed := func(startDate, stopID string, predUnix int64) *FeedMessage {
		return &FeedMessage{
			Entities: []Entity{{
				ID: "long",
				TripUpdate: &TripUpdate{
					Trip: TripDescriptor{TripID: "long", StartDate: startDate},
					StopTimeUpdates: []StopTimeUpdate{{
						StopID:  stopID,
						Arrival: &StopTimeEvent{Time: predUnix, hasTime: true},
					}},
				},
			}},
		}
	}

	tr := newRailVisitTracker("fgc", "rail")

	// Day 1 (2026-03-28): on-time visit at B closes by time at 09:08 CET.
	tr.observe(ctx, time.Unix(day1Sched-60, 0), tt, fgcFeed("20260328", "B", day1Sched))
	got := tr.observe(ctx, time.Unix(day1Sched, 0).Add(railPastGrace+time.Minute), tt, fgcFeed("20260328", "B", day1Sched))
	if len(got) != 1 || got[0].StopID != "B" || got[0].DelaySec != 0 {
		t.Fatalf("day 1 close: got %+v, want B delay 0", got)
	}

	// Day 2 (2026-03-29): on-time visit at B opens 23 h later (within 24 h retention) and closes normally.
	if got := tr.observe(ctx, time.Unix(day2Sched-60, 0), tt, fgcFeed("20260329", "B", day2Sched)); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("day 2 open: closed=%+v open=%d, want 0/1", got, len(tr.open))
	}
	got = tr.observe(ctx, time.Unix(day2Sched+60, 0), tt, fgcFeed("20260329", "C", ref2.Unix()+cSched))
	if len(got) != 1 || got[0].StopID != "B" || got[0].ScheduledUnix != day2Sched || got[0].DelaySec != 0 {
		t.Fatalf("day 2 close: got %+v, want B at %d delay 0", got, day2Sched)
	}
}

func TestRailVisitTrackerTripGoneRecoveryBeforeArrival(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("fgc", "rail")
	t0 := time.Unix(1795100000, 0)

	// Poll 1: trip A has future stop S1 predicted 30 min ahead (+60 s delay).
	if got := tr.observe(ctx, t0, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 30*60, 60}},
	})); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("poll 1: closed=%d open=%d, want 0/1", len(got), len(tr.open))
	}

	// Poll 2 (+11 min): feed outage exceeds railTripGone while S1 is still 19 min in the future.
	// Must drop from open without poisoning t.closed.
	tOutage := t0.Add(11 * time.Minute)
	if got := tr.observe(ctx, tOutage, nil, &FeedMessage{}); len(got) != 0 || len(tr.open) != 0 || len(tr.closed) != 0 {
		t.Fatalf("outage poll: closed=%d open=%d closedMap=%d, want 0/0/0", len(got), len(tr.open), len(tr.closed))
	}

	// Poll 3 (+25 min): feed recovers before arrival with updated delay (+120 s).
	tRecover := t0.Add(25 * time.Minute)
	if got := tr.observe(ctx, tRecover, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 31*60, 120}},
	})); len(got) != 0 || len(tr.open) != 1 {
		t.Fatalf("recovery poll: closed=%d open=%d, want 0/1", len(got), len(tr.open))
	}

	// Poll 4 (+32 min): train moves on to S2 -> S1 closes normally and enters t.closed.
	tPass := t0.Add(32 * time.Minute)
	got := tr.observe(ctx, tPass, nil, rvFeed(map[string][][3]int64{
		"A": {{2, t0.Unix() + 40*60, 120}},
	}))
	if len(got) != 1 || got[0].TripID != "A" || got[0].StopID != "S1" || got[0].DelaySec != 120 {
		t.Fatalf("pass poll: got %+v, want A@S1 delay 120", got)
	}
	if len(tr.closed) != 1 {
		t.Fatalf("pass poll closedMap = %d, want 1", len(tr.closed))
	}
}

func TestRailVisitTrackerClosedSchedTolerance(t *testing.T) {
	ctx := context.Background()
	tr := newRailVisitTracker("renfe_rodalies", "rail")
	t0 := time.Unix(1795100000, 0)

	// Without a static timetable, sched = ev.Time - ev.Delay (here t0 + 0).
	tr.observe(ctx, t0, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 60}},
	}))
	tClose := t0.Add(5 * time.Minute)
	got := tr.observe(ctx, tClose, nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 60, 60}},
	}))
	if len(got) != 1 {
		t.Fatalf("close: got %+v, want 1 visit", got)
	}

	// Replaying the past stop with feed rounding shifting sched by +3 min (within 1 h tolerance)
	// must remain suppressed.
	got = tr.observe(ctx, tClose.Add(time.Minute), nil, rvFeed(map[string][][3]int64{
		"A": {{1, t0.Unix() + 240, 60}},
	}))
	if len(got) != 0 || len(tr.open) != 0 {
		t.Fatalf("jitter replay: closed=%+v open=%d, want 0/0", got, len(tr.open))
	}
}

func TestWriteRailVisitsRollbackAndRetry(t *testing.T) {
	dir := t.TempDir()
	h := &HistoryDB{
		dbPath:                 filepath.Join(dir, "rail_retry.db"),
		snapshotRetentionHours: 6,
		delayRetentionDays:     30,
	}
	if !h.init() {
		t.Fatal("HistoryDB init failed")
	}
	t.Cleanup(h.close)

	w := &World{}
	d := newIngestionDaemon(w, h, nil)

	poller := &rtPoller{}
	prevPollers := gtfsRtPollers
	gtfsRtPollers = []*rtPoller{poller}
	t.Cleanup(func() { gtfsRtPollers = prevPollers })

	now := time.Now().Unix()
	poller.mu.Lock()
	poller.pending = []railVisit{
		{AgencyID: "renfe_rodalies", Mode: "rail", TripID: "T1", StopID: "S1", LineCode: "R1", StopName: "Mataró", ScheduledUnix: now - 120, ActualUnix: now - 60, DelaySec: 60},
		{AgencyID: "renfe_rodalies", Mode: "rail", TripID: "T2", StopID: "S2", LineCode: "R1", StopName: "Vilassar", ScheduledUnix: now - 120, ActualUnix: now, DelaySec: 120},
		{AgencyID: "renfe_rodalies", Mode: "rail", TripID: "T3", StopID: "S3", LineCode: "R1", StopName: "Premià", ScheduledUnix: now - 120, ActualUnix: now + 60, DelaySec: 180},
	}
	poller.mu.Unlock()

	// Fail on the 2nd insert so we verify the 1st insert is rolled back by withTx.
	if err := h.exec(`CREATE TRIGGER fail_t2 BEFORE INSERT ON visits WHEN (SELECT vehicle_id FROM vehicles WHERE id = NEW.vehicle) = 'T2' BEGIN SELECT RAISE(ABORT, 'injected write failure'); END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	w.mu.Lock()
	d.writeRailVisits()
	w.mu.Unlock()

	row, err := h.get("SELECT COUNT(*) AS n FROM stop_visits")
	if err != nil {
		t.Fatalf("count stop_visits: %v", err)
	}
	if row.Num("n") != 0 {
		t.Fatalf("stop_visits count after failed batch = %v, want 0 (rollback)", row.Num("n"))
	}
	if len(d.retryRailVisits) != 3 {
		t.Fatalf("retryRailVisits len = %d, want 3", len(d.retryRailVisits))
	}

	// Remove the failure trigger and verify the next cycle drains retryRailVisits.
	if err := h.exec(`DROP TRIGGER fail_t2;`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	w.mu.Lock()
	d.writeRailVisits()
	w.mu.Unlock()

	row, err = h.get("SELECT COUNT(*) AS n FROM stop_visits")
	if err != nil {
		t.Fatalf("count stop_visits after retry: %v", err)
	}
	if row.Num("n") != 3 {
		t.Fatalf("stop_visits count after retry = %v, want 3", row.Num("n"))
	}
	if len(d.retryRailVisits) != 0 {
		t.Fatalf("retryRailVisits len after retry = %d, want 0", len(d.retryRailVisits))
	}

	// Verify the 2000-visit retry cap drops the oldest visits on persistent failure.
	if err := h.exec(`CREATE TRIGGER fail_all BEFORE INSERT ON visits BEGIN SELECT RAISE(ABORT, 'injected persistent failure'); END;`); err != nil {
		t.Fatalf("create fail_all trigger: %v", err)
	}
	bigBatch := make([]railVisit, 2005)
	for i := range bigBatch {
		bigBatch[i] = railVisit{
			AgencyID:      "fgc",
			Mode:          "rail",
			TripID:        fmt.Sprintf("V%d", i),
			StopID:        "S1",
			LineCode:      "S1",
			StopName:      "Sarrià",
			ScheduledUnix: now - 60,
			ActualUnix:    now,
			DelaySec:      60,
		}
	}
	poller.mu.Lock()
	poller.pending = bigBatch
	poller.mu.Unlock()

	w.mu.Lock()
	d.writeRailVisits()
	w.mu.Unlock()

	if len(d.retryRailVisits) != 2000 {
		t.Fatalf("retryRailVisits capped len = %d, want 2000", len(d.retryRailVisits))
	}
	if d.retryRailVisits[0].TripID != "V5" || d.retryRailVisits[1999].TripID != "V2004" {
		t.Fatalf("retryRailVisits kept [%s..%s], want [V5..V2004]", d.retryRailVisits[0].TripID, d.retryRailVisits[1999].TripID)
	}
}
