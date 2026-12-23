package main

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A wider look that goes on from an earlier one has the rides of one whole look.
func TestRailLegsLookGoesOn(t *testing.T) {
	var trips, times strings.Builder
	trips.WriteString("route_id,service_id,trip_id,trip_headsign,direction_id\n")
	times.WriteString("trip_id,arrival_time,departure_time,stop_id,stop_sequence\n")
	for i := 0; i < 80; i++ { // every 20 minutes from 00:10 to 26:30, across midnight
		sec := 600 + i*1200
		fmt.Fprintf(&trips, "R,DAILY,t%d,End,0\n", i)
		for j, stop := range []string{"A", "B", "C"} {
			at := gtfsClock(sec + j*600)
			fmt.Fprintf(&times, "t%d,%s,%s,%s,%d\n", i, at, at, stop, j+1)
		}
	}
	feed := map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nX,X,http://example.com,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\nR,X,R1,R,3,E30613,FFFFFF\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\nA,A,41.4920,2.0320,0,\nB,B,41.5020,2.0420,0,\nC,C,41.5120,2.0520,0,\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nDAILY,1,1,1,1,1,1,1,20260101,20261231\n",
		"trips.txt":      trips.String(),
		"stop_times.txt": times.String(),
	}
	tt, _ := importRailPlanTestTimetable(t, t.TempDir(), "rubibus", feed)
	ctx := context.Background()
	for _, start := range []time.Time{
		time.Date(2026, 5, 12, 9, 0, 0, 0, madrid),
		time.Date(2026, 5, 12, 0, 30, 0, 0, madrid),   // yesterday's late trips too
		time.Date(2026, 5, 12, 20, 0, 0, 0, madrid),   // the wider look reaches tomorrow
		time.Date(2026, 10, 24, 22, 20, 0, 0, madrid), // the night of the clock change
		time.Date(2026, 3, 28, 22, 20, 0, 0, madrid),
	} {
		from := start.Unix()
		for _, leaving := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/leaving=%v", start.Format("0102-1504"), leaving), func(t *testing.T) {
				var look *railLook
				for _, hours := range []int64{1, 4, 12} {
					var err error
					before := look
					if look, err = tt.railLegsLook(ctx, "rubibus", []string{"B", "C"}, leaving, from, from+hours*3600, look); err != nil {
						t.Fatal(err)
					}
					whole, err := tt.railLegsQueryWithPlatforms(ctx, "rubibus", []string{"B", "C"}, leaving, from, from+hours*3600)
					if err != nil || len(whole) == 0 {
						t.Fatalf("the whole look: %d rides, %v", len(whole), err)
					}
					if before != nil && !before.goesOn(tt, from, look.to) {
						t.Fatal("the first look should have been gone on from")
					}
					if !reflect.DeepEqual(sortRailLegsCanonical(look.legs), sortRailLegsCanonical(whole)) {
						t.Fatalf("%d hours: %d rides in steps, %d at once", hours, len(look.legs), len(whole))
					}
				}
			})
		}
	}
	if (&railLook{of: tt, from: 1, to: 2, legs: make([]railLeg, 1), otherDay: true}).goesOn(tt, 1, 3) {
		t.Error("rides of another date must not be gone on from")
	}
}

// Live delays are written into the rides a plan works with, not into the look.
func TestMergeRailLooksCopies(t *testing.T) {
	look := &railLook{legs: []railLeg{{Trip: "a"}}}
	for _, looks := range [][]*railLook{{look, nil}, {look, {legs: []railLeg{{Trip: "b"}}}}} {
		legs := mergeRailLooks(looks, true)
		legs[0].Trip = "changed"
		if look.legs[0].Trip != "a" {
			t.Fatal("the look changed with the plan's rides")
		}
		if n := len(mergeRailLooks(looks, false)); n == 0 || looks[0] != nil {
			t.Fatalf("%d rides, and the look is still held: %v", n, looks[0] != nil)
		}
	}
}
