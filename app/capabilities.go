package main

import "os"

// ambPositionSource returns the canonical railData/provenance position source
// for AMB Bus Metropolità based on whether the optional AMB GPS vehicle poller
// is active at runtime.
func ambPositionSource() string {
	if ambVehiclesActive() {
		return "amb_gps_unofficial"
	}
	return "amb_predictions"
}

// isLivePositionSource reports whether a line's resolved position source
// represents live vehicle positions rather than static timetables or
// prediction-only feeds without vehicle tracking.
func isLivePositionSource(source string) bool {
	switch source {
	case "timetable", "gtfs_schedule", "amb_predictions":
		return false
	default:
		return true
	}
}

func lleidaEnabled() bool {
	return os.Getenv("ARRIBO_MOVENTIS_ALL") == "1"
}

func movNapEnabled() bool {
	return os.Getenv("ARRIBO_MOVENTIS_ALL") == "1" || os.Getenv("ARRIBO_MOVENTIS_VALLES") == "1"
}

func reusEnabled() bool {
	return os.Getenv("ARRIBO_REUS") == "1"
}
