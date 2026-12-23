package main

import (
	"context"
	"slices"
)

// railLegsQuery reads the legs touching the given stops of one timetable,
// on the service days covering [from, to] (absolute unix seconds).
// leaving=true: legs boarding at stops (all later alightings); false: legs
// alighting at stops (all earlier boardings). Platforms of the same parent
// station count as the station.
func (t *rtTimetable) railLegsQuery(ctx context.Context, agency string, stops []string, leaving bool, from, to int64) ([]railLeg, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	ids, err := t.stationPlatforms(ctx, stops)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return t.railLegsQueryWithPlatforms(ctx, agency, ids, leaving, from, to)
}

// railLegsQueryWithPlatforms executes railLegsQuery using pre-expanded platform
// stop IDs so callers that already expanded platforms do not query stops twice.
// It leaves out the unsure rides: here are no operator's rides to settle them.
func (t *rtTimetable) railLegsQueryWithPlatforms(ctx context.Context, agency string, ids []string, leaving bool, from, to int64) ([]railLeg, error) {
	look, err := t.railLegsLook(ctx, agency, ids, leaving, from, to, nil)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(look.legs, func(l railLeg) bool { return l.Unsure }), nil
}
