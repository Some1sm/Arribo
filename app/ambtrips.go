package main

// Which bus of AMB's vehicles is on which trip of its open feed.

import (
	"math"
	"sync"
)

type ambVehTripLive struct {
	delayMins float64
	hasDelay  bool
}

var (
	ambVehLiveJoinMu   sync.RWMutex
	ambVehLiveJoinSnap *rtSnapshot
	ambVehLiveJoinMap  map[string]ambVehTripLive
)

// ambLiveTripMap resolves the active AMB GTFS-RT trip-to-vehicle map once per
// request so callers do not scan liveLineFeeds() inside per-vehicle loops.
func ambLiveTripMap() map[string]ambVehTripLive {
	var snap *rtSnapshot
	for _, f := range liveLineFeeds() {
		if f.info.ID == ambAgencyID {
			snap = f.snap
			break
		}
	}
	if snap == nil || len(snap.TripVehicles) == 0 {
		return nil
	}
	ambVehLiveJoinMu.RLock()
	if ambVehLiveJoinSnap == snap && ambVehLiveJoinMap != nil {
		m := ambVehLiveJoinMap
		ambVehLiveJoinMu.RUnlock()
		return m
	}
	ambVehLiveJoinMu.RUnlock()

	m := make(map[string]ambVehTripLive, len(snap.TripVehicles))
	for tripID, vLabel := range snap.TripVehicles {
		if vLabel == "" || (snap.TripRunning != nil && !snap.TripRunning[tripID]) {
			continue
		}
		var info ambVehTripLive
		if dSec, ok := snap.TripDelays[tripID]; ok && int(dSec) >= railMinDelaySec && int(dSec) <= railMaxDelaySec {
			info.delayMins = math.Round(float64(dSec) / 60.0)
			info.hasDelay = true
		}
		if info.hasDelay {
			m[vLabel] = info
		}
	}
	ambVehLiveJoinMu.Lock()
	ambVehLiveJoinSnap = snap
	ambVehLiveJoinMap = m
	ambVehLiveJoinMu.Unlock()
	return m
}
