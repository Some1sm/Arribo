package main

import (
	"reflect"
	"testing"
	"time"
)

func TestMatchForecastsGivesEachTripToOneBus(t *testing.T) {
	at := func(min int) time.Time { return time.Unix(int64(1_700_000_000+min*60), 0) }
	timetable := func(mins ...int) (deps []railDeparture) {
		for _, m := range mins {
			deps = append(deps, railDeparture{DepartUnix: at(m).Unix()})
		}
		return deps
	}
	for _, c := range []struct {
		name     string
		expected []time.Time
		deps     []railDeparture
		want     []int
	}{
		{"one minute late, and a second bus of an unknown trip", []time.Time{at(1), at(7)}, timetable(0, 15), []int{0, -1}},
		{"the closer bus keeps the trip, whatever the order", []time.Time{at(7), at(1)}, timetable(0, 15), []int{-1, 0}},
		{"each its own", []time.Time{at(2), at(16)}, timetable(0, 15), []int{0, 1}},
		{"two trips at the same minute", []time.Time{at(1), at(2)}, timetable(0, 0), []int{0, 1}},
		{"too early, too late, nothing predicted", []time.Time{at(-6), at(26), {}}, timetable(0), []int{-1, -1, -1}},
		{"no timetable", []time.Time{at(1)}, nil, []int{-1}},
	} {
		if got := matchForecasts(c.expected, c.deps); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
