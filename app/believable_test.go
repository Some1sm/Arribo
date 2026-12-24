package main

import (
	"context"
	"errors"
	"math"
	"net/http"
	"testing"
	"time"
)

func TestAllAtOnePoint(t *testing.T) {
	a, b, c := LatLon{41.5, 2.1}, LatLon{41.6, 2.2}, LatLon{41.7, 2.3}
	day := time.Date(2026, 12, 24, 12, 0, 0, 0, madrid)
	for _, x := range []struct {
		name string
		at   []LatLon
		want bool
	}{
		{"none", nil, false},
		{"two waiting at a terminus", []LatLon{a, a}, false},
		{"three, and all there", []LatLon{a, a, a}, true},
		{"three at the depot and one on its way", []LatLon{a, a, a, b}, false},
		{"three of five", []LatLon{a, a, a, b, c}, false},
		{"four of five", []LatLon{a, a, a, a, b}, true},
	} {
		if got := allAtOnePoint(x.at, day); got != x.want {
			t.Errorf("%s: %v, want %v", x.name, got, x.want)
		}
	}
	night := day.Add(15 * time.Hour)
	if allAtOnePoint([]LatLon{a, a, a, a, a}, night) || !allAtOnePoint([]LatLon{a, a, a, a, a, a}, night) {
		t.Error("the last trains of the night stand together; six, and no other, do not")
	}
}

func TestPositionsAndClocksThatCannotBe(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, madrid)
	if !noPosition(0, 0) || !noPosition(math.NaN(), 2) || noPosition(41.5, 2.1) || noPosition(41.5, 0) {
		t.Error("only 0,0 and what is no number are no position: the meridian crosses the Ebre")
	}
	if clockAhead(now.Add(2*time.Minute), now) || !clockAhead(now.Add(time.Hour), now) || clockAhead(now.Add(-time.Hour), now) {
		t.Error("a clock two minutes off is no reason to drop a source; one hour ahead is")
	}
	// Waiting at the end of its line, the position is from now; after more than ten
	// minutes, from when it last moved.
	if got := positionTime(now, now.Add(-9*time.Minute)); !got.Equal(now) {
		t.Errorf("a wait at the end of its line: %s", got)
	}
	if got := positionTime(now, now.Add(-11*time.Minute)); !got.Equal(now.Add(-11 * time.Minute)) {
		t.Errorf("a long one: %s", got)
	}
}

func TestSameAnswers(t *testing.T) {
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, madrid)
	s := &sameAnswers{need: 2}
	ask := func(name, said string, min int) bool {
		return s.repeats(name, said, at.Add(time.Duration(min)*time.Minute))
	}

	for m := 0; m < 4; m++ {
		if ask("a", "3", m) || ask("b", "7", m) {
			t.Fatalf("minute %d: too soon to tell", m)
		}
	}
	ask("a", "3", 4)
	if !ask("b", "7", 5) {
		t.Error("two stops with the same minutes for four minutes: the source is stuck")
	}
	// One of them moves: the source is alive, and the other bus is just late.
	if ask("a", "2", 6) || ask("b", "7", 7) {
		t.Error("an answer changed a minute ago")
	}
	// A stop without buses says nothing, however often it is asked.
	quiet := &sameAnswers{need: 1}
	for m := 0; m < 60; m += 5 {
		if quiet.repeats("a", "", at.Add(time.Duration(m)*time.Minute)) {
			t.Fatal("no buses is an answer that may stay the same all night")
		}
	}
}

// Two visitors at two quiet stops see "5 min" now and, for the next bus, ten
// minutes later: that is a source that works.
func TestSameMinutesLater(t *testing.T) {
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, madrid)
	s := &sameAnswers{need: 2, gap: sameMinutesGap}
	for m := 0; m <= 30; m += 10 {
		now := at.Add(time.Duration(m) * time.Minute)
		if s.repeats("a", "5", now) || s.repeats("b", "7", now) {
			t.Fatalf("minute %d: nobody asked in between", m)
		}
	}
	stuck := false
	for m := 31; m < 40; m++ { // somebody looks at both
		now := at.Add(time.Duration(m) * time.Minute)
		s.repeats("a", "5", now)
		stuck = s.repeats("b", "7", now)
	}
	if !stuck {
		t.Error("five minutes to wait for eight minutes on end")
	}
}

// One lost request, or what sleeping buses look like, is not a source that is down.
func TestQuietSourcesAreNotSilent(t *testing.T) {
	was := sourcesHealth
	defer func() { sourcesHealth = was }()
	sourcesHealth = newSourceHealth()
	ctx, day, down := context.Background(), time.Date(2026, 12, 24, 12, 0, 0, 0, madrid), errors.New("down")
	silent := func(at time.Time) bool { return lineSilent(gironaAgencyID, "L1", false, at) }

	sourcesHealth.note(ctx, srcGirona, down, day)
	if !silent(day.Add(time.Minute)) || silent(day.Add(6*time.Minute)) {
		t.Error("one lost request says how it was at that moment")
	}
	sourcesHealth.note(ctx, srcGirona, down, day.Add(7*time.Minute))
	if !silent(day.Add(20*time.Minute)) || silent(day.Add(30*time.Minute)) {
		t.Error("several in a row say more, but not for hours")
	}

	sourcesHealth = newSourceHealth()
	night := day.Add(15 * time.Hour)
	for m := range 10 {
		sourcesHealth.note(ctx, srcGirona, errOnePlace, night.Add(time.Duration(m)*time.Minute))
	}
	if silent(night.Add(10 * time.Minute)) {
		t.Error("the buses are at the depot")
	}
	sourcesHealth.note(ctx, srcGirona, down, night.Add(10*time.Minute))
	if !silent(night.Add(10 * time.Minute)) {
		t.Error("a server that does not answer is down at night too")
	}
}

func TestSilentSources(t *testing.T) {
	was := sourcesHealth
	defer func() { sourcesHealth = was }()
	fresh := newSourceHealth
	sourcesHealth = fresh()
	ctx, now, down := context.Background(), time.Date(2026, 12, 24, 10, 0, 0, 0, madrid), errors.New("down")

	board := func(at time.Time, deps ...any) bool {
		o := O("departures", append([]any{}, deps...))
		noteSilent(o, sagalesAgencyID, "550", at)
		return o.Bool("sourceDown")
	}
	sourcesHealth.note(ctx, srcSagales, nil, now)
	sourcesHealth.note(ctx, srcSagales, down, now.Add(30*time.Second))
	if board(now.Add(time.Minute)) {
		t.Error("one lost request is nothing")
	}
	sourcesHealth.note(ctx, srcSagales, down, now.Add(3*time.Minute))
	if !board(now.Add(3 * time.Minute)) {
		t.Error("failing for three minutes, an empty board does not mean no buses")
	}
	if board(now.Add(3*time.Minute), O()) {
		t.Error("a board with departures has nothing to explain")
	}
	if lineSilent(reusAgencyID, "10", false, now.Add(3*time.Minute)) || lineSilent("tmb", "H8", false, now.Add(3*time.Minute)) {
		t.Error("another operator's failure says nothing of this one")
	}
	sourcesHealth.note(ctx, srcSagales, nil, now.Add(4*time.Minute))
	if board(now.Add(5 * time.Minute)) {
		t.Error("it answers again")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	sourcesHealth.note(gone, srcSagales, down, now)
	if board(now.Add(time.Hour)) {
		t.Error("a request given up because the visitor left is not a failure")
	}

	sourcesHealth.note(ctx, srcSagales, down, now.Add(20*time.Minute))
	if !board(now.Add(20 * time.Minute)) {
		t.Error("asked rarely: the first failure with nothing recent behind it already says we do not know")
	}

	// Sagalés answers, with buses of an hour ago.
	sourcesHealth = fresh()
	p := &sagalesPoller{lines: map[int]*sagalesLineMeta{1: nil, 2: nil, 3: nil, 4: nil}}
	bus := func(at time.Time) []sagalesBus { return []sagalesBus{{VehicleID: "1", ObservedMs: at.UnixMilli()}} }
	sourcesHealth.note(ctx, srcSagales, nil, now)
	p.noteAge(ctx, "550", bus(now), now.Add(-time.Hour))
	old := bus(now.Add(-time.Hour))
	p.noteAge(ctx, "550", old, now)
	p.noteAge(ctx, "551", old, now)
	if board(now) {
		t.Error("the buses of two lines have gone home")
	}
	p.noteAge(ctx, "552", old, now)
	if !board(now) {
		t.Error("nothing new on any line for an hour")
	}
	p.noteAge(ctx, "553", bus(now), now)
	if board(now) {
		t.Error("a line has a new bus")
	}
	// The next round brings nothing new: three minutes later an empty board says
	// so, and not before every line was asked again.
	for _, at := range []time.Duration{time.Minute, 4 * time.Minute} {
		for _, line := range []string{"550", "551", "552"} {
			p.noteAge(ctx, line, old, now.Add(at))
		}
		if p.cycles++; board(now.Add(at)) {
			t.Error("not all lines were asked since the last new bus")
		}
	}
	for _, line := range []string{"550", "551", "552"} {
		p.noteAge(ctx, line, old, now.Add(5*time.Minute))
	}
	if !board(now.Add(5 * time.Minute)) {
		t.Error("a whole round without news")
	}
	// Before the first buses of a Sunday, those of Saturday are listed.
	sourcesHealth = fresh()
	p.news = sagalesNews{}
	dawn := time.Date(2026, 12, 27, 7, 30, 0, 0, madrid)
	for _, line := range []string{"550", "551", "552"} {
		p.noteAge(ctx, line, bus(dawn.Add(-9*time.Hour)), dawn)
	}
	if board(dawn) {
		t.Error("the first bus has not left yet")
	}

	// AMB's app shows the buses of Moventis, not their times.
	appWas := ambVehLive.Load()
	defer ambVehLive.Store(appWas)
	ambVehLive.Store(&ambVehPoller{})
	sourcesHealth.note(ctx, srcMoventis, down, now)
	if lineSilent(movAgencyID, "C10", false, now) || !lineSilent(movAgencyID, "C10", true, now) {
		t.Error("with Moventis down the positions still come from AMB's app, the times do not")
	}
}

// Visitors opening stops do not make a site that fails work harder.
func TestMoventisClicksWaitWhileItFails(t *testing.T) {
	onVirtualClock(t, func(t *testing.T) {
		asked, up := 0, false
		p := &movPoller{baseURL: "https://moventis.example", client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			asked++
			if !up {
				return movResp(http.StatusOK, "<html>manteniment</html>", nil), nil
			}
			return movResp(http.StatusOK, "[]", nil), nil
		})}}
		click := func() error {
			_, err := p.getInteractive(t.Context(), "/api/json/GetTiemposParada/ca/1/2/0")
			return err
		}
		for range 600 { // a click each second for ten minutes
			if click() == nil {
				t.Fatal("a web page is no answer")
			}
			time.Sleep(time.Second)
		}
		if asked < 10 || asked > 20 {
			t.Errorf("asked %d times in ten minutes; about once a minute is right", asked)
		}
		up = true
		time.Sleep(time.Minute)
		for range 5 {
			if err := click(); err != nil {
				t.Errorf("it answers again: %v", err)
			}
		}
	})
}

func TestSagalesAllAtOnePoint(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, madrid).UnixMilli()
	p := &sagalesPoller{buses: map[string][]sagalesBus{"1:0": {{VehicleID: "a"}}}}
	at := func(id string, lat float64) []sagalesBus {
		return []sagalesBus{{VehicleID: id, Lat: lat, Lon: 2.2, ObservedMs: now}}
	}
	if p.onePlace(at("a", 41.6), now) || p.onePlace(at("b", 41.6), now) {
		t.Error("two buses may wait together")
	}
	// Each line is asked on its own: still not believed when its turn comes again.
	if !p.onePlace(at("c", 41.6), now) || !p.onePlace(at("a", 41.6), now) || len(p.buses["1:0"]) != 0 {
		t.Error("the buses of three lines at the same point, and none may be shown")
	}
	if p.onePlace(at("a", 41.7), now) {
		t.Error("they are apart again")
	}
}
