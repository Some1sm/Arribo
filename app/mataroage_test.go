package main

import (
	"errors"
	"testing"
	"time"
)

func TestLostBusesOfALineLeaveTheMap(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	w.siri.soap = func(string, string) (int, string, error) { return 0, "", errors.New("SIRI request timeout") }
	tr := w.tracker
	co := tr.routeCoords(tr.routes("1")[0])
	p := co[len(co)/2]
	t0 := time.Date(2026, 12, 22, 11, 0, 0, 0, madrid).UnixMilli()
	tr.vehicleHistory.Set("2670", O("vehicleId", "2670", "lineId", "1", "direction", "0", "lat", p.Lat, "lon", p.Lon, "bearing", 0.0,
		"speedKmh", 25.0, "hasSpeed", true, "delayMins", 2.0, "lastSeen", float64(t0), "observedAt", float64(t0)))
	empty := []any{}
	w.siri.setCache("veh_1", &siriCacheEntry{ts: float64(nowMs()), data: &empty})
	for s := int64(20); s <= 300; s += 20 {
		drawn := false
		for _, x := range tr.computeLineDetails("1", "both", O("dateObj", JSDate{float64(t0 + s*1000)})).Arr("activeBuses") {
			drawn = drawn || jsString(asObj(x).Get("vehicleId")) == "2670"
		}
		if drawn != (s <= 90) {
			t.Fatalf("%d s after its last sign: drawn %v", s, drawn)
		}
	}
}

func TestMinutesGoOnDuringAnOutage(t *testing.T) {
	_, c := newTestSiriClient(t)
	now := time.UnixMilli(nowMs())
	arrival := func(due time.Duration) *Obj {
		iso := now.Add(due).UTC().Format(time.RFC3339)
		return O("vehicleId", due.String(), "expectedIso", iso, "aimedIso", iso, "minutesAway", 30.0, "formattedStatus", "30 min",
			"freshness", O("source", "live", "fetchedAt", float64(now.UnixMilli()-540000)))
	}
	list := []any{arrival(-6 * time.Minute), arrival(-time.Minute), arrival(5 * time.Minute)}
	got := *c.staleArrivals(&siriCacheEntry{ts: float64(now.UnixMilli() - 540000), data: &list})
	if len(got) != 2 || asObj(got[0]).Num("minutesAway") != 0 || asObj(got[1]).Num("minutesAway") != 5 || asObj(got[1]).Get("formattedStatus") != formattedMinutes(5) {
		t.Fatalf("%s", toJSON(got))
	}
	if at := arrivalsAskedAt(got, float64(now.UnixMilli())); at != float64(now.UnixMilli()-540000) {
		t.Errorf("kept by the worker for 9 minutes, dated %v ms ago", float64(now.UnixMilli())-at)
	}
	fresh := []any{arrival(time.Minute)}
	if at := arrivalsAskedAt(fresh, 5); at != 5 {
		t.Errorf("a new answer dated %v", at)
	}
}

func TestAMovedBusIsNotMovedAgain(t *testing.T) {
	w := setupMataroBenchWorld(t, mataroBenchFixedMs)
	tr := w.tracker
	tr.vehicleHistory.Set("7", O("vehicleId", "7", "lat", 41.54, "lon", 2.44))
	at := func(lat float64, est bool) *Obj {
		return O("vehicleId", "7", "lat", lat, "lon", 2.44, "isEstimated", est)
	}
	if tr.movedSinceSeen(at(41.54, true)) || !tr.movedSinceSeen(at(41.55, true)) || tr.movedSinceSeen(at(41.55, false)) {
		t.Error("only a bus drawn away from where it was last seen has been moved")
	}
}
