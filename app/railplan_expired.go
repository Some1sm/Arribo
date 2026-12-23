package main

// Timetables that ran out long ago are not planned with: their buses would be
// shown as if they ran today.

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// railExpiredGraceDays is how long after its last day a timetable is still
// used, so that a late refresh does not take a network out of the planner.
const railExpiredGraceDays = 30

// Translated by the page (plan.server.expired and .missing).
const (
	railExpiredText = "L'horari publicat ha caducat i no el fem servir per planificar"
	railMissingText = "L'horari publicat no té dades d'aquest dia"
)

// railAnswer is what the train and bus search says besides its routes.
type railAnswer struct {
	originFound, destFound bool
	// Names of the operators at either end that are not planned with: their
	// timetable is over, or has nothing for that day.
	expired, missing []any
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

// missingAt names the operators that have nothing in their timetable that day for
// a whole network that calls at one of the stops.
func (k *Worker) missingAt(ctx context.Context, day time.Time, ends ...map[string]railEnd) []any {
	stops := map[string][]string{}
	for _, m := range ends {
		for _, e := range m {
			stops[e.Agency] = append(stops[e.Agency], e.StopID)
		}
	}
	var names []any
	for _, info := range railPlanOperators() {
		if len(stops[info.ID]) == 0 {
			continue
		}
		recoverRun("RailPlan:missing", func() {
			tt, err := k.railTT.get(info.ID)
			if err != nil {
				return
			}
			empty := tt.watch(ctx).empty[gtfsDay(day)]
			if len(empty) == 0 {
				return
			}
			args := make([]any, len(stops[info.ID]))
			for i, id := range stops[info.ID] {
				args[i] = id
			}
			rows, err := tt.db.QueryContext(ctx, `SELECT DISTINCT COALESCE(r.gtfs_agency_id, ''), COALESCE(r.route_type, 3)
			  FROM stop_times st JOIN trips t ON t.trip_id = st.trip_id JOIN routes r ON r.route_id = t.route_id
			  WHERE st.stop_id IN (`+schedulePlaceholders(len(args))+`)`, args...)
			if err != nil {
				return
			}
			defer rows.Close()
			for rows.Next() {
				var n network
				if rows.Scan(&n.company, &n.mode) == nil && empty[n] {
					name := cmp.Or(tt.companyName(ctx, n.company), info.Name)
					names = append(names, name+" ("+networkWord(n.mode)+")")
				}
			}
		})
	}
	return names
}

// sayLeftOut tells a visitor which operators near the trip are not in the
// answer, and why. With no route at all it is the message.
func sayLeftOut(plan *Obj, rail railAnswer) {
	out, message := []any{}, []string{}
	for _, l := range []struct {
		reason, text string
		names        []any
	}{{"expired", railExpiredText, rail.expired}, {"missing", railMissingText, rail.missing}} {
		if len(l.names) == 0 {
			continue
		}
		out = append(out, O("reason", l.reason, "names", l.names))
		list := make([]string, len(l.names))
		for i, n := range l.names {
			list[i] = jsString(n)
		}
		message = append(message, l.text+": "+strings.Join(list, ", ")+".")
	}
	if len(out) == 0 {
		return
	}
	if len(plan.Arr("itineraries")) > 0 {
		plan.Set("leftOut", out)
		return
	}
	plan.Set("success", true)
	plan.Delete("error")
	plan.Set("itineraries", []any{})
	plan.Set("message", strings.Join(message, " "))
}

// cityBusHours is whether Mataró's own buses are about all the time. Late at
// night they are not, and the night buses of other operators are asked too.
func cityBusHours(at int64) bool {
	h := time.Unix(at, 0).In(madrid).Hour()
	return h >= 6 && h < 22
}
