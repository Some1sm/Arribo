package main

// Where the trams are. The operator's vehicle positions come first. When they
// fail, stop moving or come empty while trams run, the trams are placed from
// the predicted times at the stops: those carry feedTramPredicted and are shown
// as estimated, never as a position the operator gave.
//
// The feed's time of a position is close to, not exactly, when the tram was
// there (400 m within 18 s of "time" were seen), so no speed is read off it.

import "time"

const feedTramPredicted = "tram_predictions"

// fillTramPredictions puts the estimated trams in s when it has no usable
// positions. Snapshots of other operators are left alone.
func (s *rtSnapshot) fillTramPredictions(synth []rtVehicle, tripTS uint64, now time.Time) {
	if !isTramAgency(s.AgencyID) || len(synth) == 0 {
		return
	}
	for i := range s.Vehicles {
		if _, _, _, stale := rtVehicleAgeAndStale(s.AgencyID, s, &s.Vehicles[i], now); !stale && s.Vehicles[i].Feed == "" {
			return
		}
	}
	s.Vehicles, s.FeedTimestamp = synth, tripTS
}

// positionsEstimated says whether this vehicle was placed by calculation, and
// the name of the source to show.
func (v *rtVehicle) positionsEstimated(prov operatorProvenance) (bool, string) {
	if v.Feed == feedTramPredicted {
		return true, feedTramPredicted
	}
	return prov.RailPositionsEstimated, prov.RailPositionSource
}

// estimatedCount is how many of the snapshot's vehicles are estimated.
func (s *rtSnapshot) estimatedCount(prov operatorProvenance) int {
	n := 0
	for i := range s.Vehicles {
		if est, _ := s.Vehicles[i].positionsEstimated(prov); est {
			n++
		}
	}
	return n
}
