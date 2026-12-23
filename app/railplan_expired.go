package main

// Timetables that ran out long ago are not planned with: their buses would be
// shown as if they ran today.

import (
	"context"
	"slices"
	"strings"
	"time"
)

// railExpiredGraceDays is how long after its last day a timetable is still
// used, so that a late refresh does not take a network out of the planner.
const railExpiredGraceDays = 30

// railExpiredText is translated by the page (plan.server.expired).
const railExpiredText = "L'horari publicat ha caducat i no el fem servir per planificar"

// railAnswer is what the train and bus search says besides its routes.
type railAnswer struct {
	originFound, destFound bool
	expired                []any // names of the operators left out
}

func (a railAnswer) or(origin, dest bool) railAnswer {
	a.originFound, a.destFound = a.originFound || origin, a.destFound || dest
	return a
}

func (k *Worker) timetableExpired(ctx context.Context, agency string, now int64) (expired bool) {
	// A broken timetable is the queries' to report, one operator at a time.
	recoverRun("RailPlan:expired", func() {
		tt, err := k.railTT.get(agency)
		if err != nil {
			return
		}
		limit := time.Unix(now, 0).In(madrid).AddDate(0, 0, -railExpiredGraceDays)
		end := tt.feedHorizon(ctx).scheduleEndDate()
		expired = isValidGtfsDate(end) && end < limit.Format("20060102")
	})
	return expired
}

// expiredOps are the operators looked at for one request: true for those whose
// timetable has run out.
type expiredOps map[string]bool

func (x expiredOps) names() []any {
	var names []any
	for _, info := range railPlanOperators() {
		if x[info.ID] && !slices.Contains(names, any(info.Name)) {
			names = append(names, info.Name)
		}
	}
	return names
}

// noteExpired adds the operators of ends to ranOut, and says whether one of
// them has run out.
func (k *Worker) noteExpired(ctx context.Context, ends map[string]railEnd, now int64, ranOut expiredOps) bool {
	found := false
	for _, e := range ends {
		gone, known := ranOut[e.Agency]
		if !known {
			gone = k.timetableExpired(ctx, e.Agency, now)
			ranOut[e.Agency] = gone
		}
		found = found || gone
	}
	return found
}

// sayExpired tells a visitor who got no route that a timetable ran out, which
// is why.
func sayExpired(plan *Obj, names []any) {
	if len(names) == 0 || len(plan.Arr("itineraries")) > 0 {
		return
	}
	list := make([]string, len(names))
	for i, n := range names {
		list[i] = jsString(n)
	}
	plan.Set("success", true)
	plan.Delete("error")
	plan.Set("itineraries", []any{})
	plan.Set("message", railExpiredText+": "+strings.Join(list, ", ")+".")
}

// cityBusHours is whether Mataró's own buses are about all the time. Late at
// night they are not, and the night buses of other operators are asked too.
func cityBusHours(at int64) bool {
	h := time.Unix(at, 0).In(madrid).Hour()
	return h >= 6 && h < 22
}

// railQuickEnough is whether the first, short look already holds the answer:
// every journey arriving by until was seen, so a full list of them, one of
// them without changes, is the list the whole window would give.
func railQuickEnough(itins []railItin, until int64, preference string) bool {
	if preference == "least_walking" || len(itins) < railPlanMaxResults {
		return false
	}
	direct := false
	for _, it := range itins {
		if it.Arrive > until {
			return false
		}
		direct = direct || len(it.Legs) == 1
	}
	return direct
}
