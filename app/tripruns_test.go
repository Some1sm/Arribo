package main

import (
	"context"
	"testing"
)

// The book keeps the trips, so their names stay out of the timetable's cache.
func TestTripBookLeavesNoNames(t *testing.T) {
	tt := speedTestTimetable(t)
	var c tripBook
	c.use(tt)
	p, err := c.trip(context.Background(), "t")
	if err != nil || p == nil || p.line != "T1" || p.dir != 0 || p.dest != "" {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err := c.trip(context.Background(), "nothing"); err != nil || p != nil {
		t.Fatalf("%+v %v", p, err)
	}
	if len(tt.names) != 0 {
		t.Errorf("cached %v", tt.names)
	}
}

func TestTripBookDropsUnusedPatterns(t *testing.T) {
	var c tripBook
	c.use(speedTestTimetable(t))
	if p, err := c.trip(context.Background(), "t"); err != nil || p == nil {
		t.Fatalf("%+v %v", p, err)
	}
	c.keep(nil) // just asked for: it may be asked for again
	if len(c.patterns) != 1 {
		t.Fatalf("%d patterns of a trip just asked for, want 1", len(c.patterns))
	}
	if p, err := c.trip(context.Background(), "t"); err != nil || p == nil {
		t.Fatalf("%+v %v", p, err)
	}
	c.keep(map[string]bool{"t": true})
	if len(c.patterns) != 1 {
		t.Fatalf("%d patterns of a kept trip, want 1", len(c.patterns))
	}
	c.keep(nil)
	if len(c.patterns) != 0 {
		t.Errorf("%d patterns of no trip", len(c.patterns))
	}
}
