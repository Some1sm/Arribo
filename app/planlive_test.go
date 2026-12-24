package main

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func pollerWith(t *testing.T, agency string, delays map[string]int32, canceled map[string]bool) {
	t.Helper()
	now := time.UnixMilli(nowMs())
	s := &rtSnapshot{FetchedAt: now, TripsFetchedAt: now, FeedTimestamp: uint64(now.Unix()), TripFeedTimestamp: uint64(now.Unix()), TripDelays: delays, Canceled: canceled}
	for id := range delays {
		s.Vehicles = append(s.Vehicles, rtVehicle{VehicleID: "v" + id, TripID: id, ObservedAt: now.Unix()})
	}
	p := &rtPoller{src: rtSource{AgencyID: agency}}
	p.snap.Store(s)
	old := rtLivePollers.Load()
	t.Cleanup(func() { rtLivePollers.Store(old) })
	pollers := []*rtPoller{p}
	rtLivePollers.Store(&pollers)
}

// tripParam is the page's question for two trains with so many minutes between them,
// a walk of one minute and three to change.
func tripParam(first, second string, between int64) string {
	at := nowMs() / 60000 * 60000
	ride := func(id string, board, alight int64) *Obj {
		return O("agencyId", "renfe_rodalies", "tripId", id, "lineCode", "R1", "fromStop", "A", "toStop", "B", "boardAt", isoString(board), "alightAt", isoString(alight), "walkSeconds", 60.0, "needSeconds", 180.0)
	}
	return "/api/plan/live?trip=" + url.QueryEscape(string(toJSON([]any{ride(first, at, at+600000), ride(second, at+600000+between*60000, at+1800000)})))
}

func TestPlanLiveSaysHowTheTripGoes(t *testing.T) {
	s, _, _ := newRouteMatrixServers(t)
	pollerWith(t, "renfe_rodalies", map[string]int32{"late": 180, "later": 420, "ok": 0}, map[string]bool{"gone": true})
	ask := func(path string) *Obj {
		t.Helper()
		rec := serveReq(s, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d, %v", rec.Code, rec.Header())
		}
		return decodeObj(t, rec.Body.Bytes())
	}
	for _, c := range []struct {
		name, first, second      string
		between                  int64
		risk, missed, canceled   bool
		minutes, late, delayShow float64
	}{
		{"on time", "ok", "unknown", 4, false, false, false, 4, 0, 0},
		{"little to spare", "late", "unknown", 7, true, false, false, 4, 3, 3},
		{"too late", "later", "unknown", 7, true, true, false, 0, 7, 7},
		{"both late", "later", "later", 7, false, false, false, 7, 7, 7},
		{"cancelled", "gone", "unknown", 7, false, false, true, 7, 0, 0},
	} {
		o := ask(tripParam(c.first, c.second, c.between))
		change := o.Arr("connections")[0].(*Obj)
		leg := o.Arr("legs")[0].(*Obj)
		if change.Get("atRisk") != c.risk || o.Get("missed") != c.missed || o.Get("canceled") != c.canceled || change.Num("minutes") != c.minutes || leg.Num("delayMinutes") != c.delayShow {
			t.Errorf("%s: %s", c.name, toJSON(o))
		}
		if c.risk && change.Num("lateMinutes") != c.late {
			t.Errorf("%s: %s", c.name, toJSON(o))
		}
	}
	for _, bad := range []string{"", "?trip=x", "?trip=%5B%5D", "?trip=%5B1%5D", "?trip=%5B%7B%22agencyId%22%3A%22mataro%22%2C%22boardAt%22%3A%222026-12-22T08%3A00%3A00Z%22%2C%22alightAt%22%3A%222026-12-22T08%3A10%3A00Z%22%7D%5D"} {
		if rec := serveReq(s, http.MethodGet, "/api/plan/live"+bad, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d", bad, rec.Code)
		}
	}
}

// A bus placed by its predicted times (tripruns.go) has no name, and is followed too.
func TestPlanLiveFollowsBusesWithoutAName(t *testing.T) {
	now := time.UnixMilli(nowMs())
	s := &rtSnapshot{FetchedAt: now, TripsFetchedAt: now, FeedTimestamp: uint64(now.Unix()), TripFeedTimestamp: uint64(now.Unix()),
		TripDelays: map[string]int32{"run": 300, "stray": 300}, TripVehicles: map[string]string{"run": ""}}
	p := &rtPoller{src: rtSource{AgencyID: "tmb"}}
	p.snap.Store(s)
	pollers := []*rtPoller{p}
	prev := rtLivePollers.Swap(&pollers)
	defer rtLivePollers.Store(prev)
	if late, live, gone := tripNow("tmb", "run", now); late != 300 || !live || gone {
		t.Errorf("run: %d %v %v", late, live, gone)
	}
	if late, live, _ := tripNow("tmb", "stray", now); late != 0 || live {
		t.Errorf("stray: %d %v", late, live)
	}
}
