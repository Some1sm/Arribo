package main

// TMB's city buses from the open data of T-mobilitat (ATM): one file with the
// next stops of every trip and when the bus gets there, renewed every minute,
// no key needed (t-mobilitat.cat/opendata, GTFS-RT trip updates).
//
// It names no line, stop or bus. A trip's number is "TMB_" and that of TMB's
// own timetable, and a stop is its place in the trip, so everything else is
// read off the timetable. TMB publishes no positions: a bus is drawn between
// two stops, by the time it has left to the next one listed (not always the next
// one it reaches: then the timetable says how far back that is), and is marked
// as estimated. The delay is the one at its next stop; TMB gives the
// scheduled time of about one stop in five, so the others are worked out by
// distance between those.
//
// Lines the file does not have keep the stop-by-stop predictions of tmb.go.

import (
	"context"
	"log"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	tmobTripURL     = "https://t-mobilitat.cat/opendata/trip_updates/user/token/open"
	tmobTmbPrefix   = "TMB_"
	tmobEvery       = time.Minute
	tmobMaxAge      = 4 * time.Minute // of the file's own time
	tmobMaxAhead    = 20 * 60         // seconds: a bus this far from the next stop listed could be anywhere
	tmobAttribution = "Dades obertes de T-mobilitat (ATM)"
)

func tmobEnabled() bool { return os.Getenv("ARRIBO_TMOBILITAT") == "1" }

type tmobSnapshot struct {
	at    time.Time // the file's own time
	runs  []tripRun
	lines map[string]bool // lines with a trip in the file
}

func (s *tmobSnapshot) fresh(now time.Time) bool {
	return s != nil && now.Sub(s.at) <= tmobMaxAge
}

type tmobClient struct {
	fetch func(context.Context) ([]byte, error)
	snap  atomic.Pointer[tmobSnapshot]
	book  tripBook
	fails pollFailures
}

var tmobLive atomic.Pointer[tmobClient]

func (c *tmobClient) poll(ctx context.Context, now time.Time) error {
	tt, err := sharedRailTT.get(tmbAgencyID)
	if err != nil {
		return nil // no TMB timetable here
	}
	body, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	fm, err := decodeGtfsRealtime(body)
	if err != nil {
		return err
	}
	c.book.use(tt)
	snap, err := c.read(ctx, fm, now)
	if err != nil {
		return err
	}
	c.snap.Store(snap)
	recordRunDelays(tmbAgencyID, snap.runs, now)
	return nil
}

func (c *tmobClient) read(ctx context.Context, fm *FeedMessage, now time.Time) (*tmobSnapshot, error) {
	snap := &tmobSnapshot{at: now, lines: map[string]bool{}}
	if ts := int64(fm.Header.Timestamp); ts > 0 && ts < now.Unix() {
		snap.at = time.Unix(ts, 0)
	}
	used := map[string]bool{}
	for i := range fm.Entities {
		tu := fm.Entities[i].TripUpdate
		if tu == nil || fm.Entities[i].IsDeleted || tu.Trip.ScheduleRelationship == gtfsTripCanceled {
			continue
		}
		id, ok := strings.CutPrefix(tu.Trip.TripID, tmobTmbPrefix)
		if !ok {
			continue
		}
		used[id] = true
		trip, err := c.book.trip(ctx, id)
		if err != nil {
			return nil, err
		}
		ref, err := gtfsServiceDayRef(tu.Trip.StartDate)
		if trip == nil || err != nil {
			continue
		}
		run := tripRun{trip: trip, calls: trip.callsOf(tu), dayRef: ref.Unix(), maxAhead: tmobMaxAhead, at: snap.at}
		if len(run.calls) == 0 {
			continue
		}
		run.doubtful = c.book.inNextSlot(ctx, tu.Trip.StartDate, &run, now)
		snap.lines[trip.line] = true
		snap.runs = append(snap.runs, run)
	}
	c.book.keep(used)
	return snap, nil
}

// callsOf turns the stops of an update into places of the trip, in order and
// never going back in time.
func (t *plannedTrip) callsOf(tu *TripUpdate) []tripCall {
	calls := make([]tripCall, 0, len(tu.StopTimeUpdates))
	for _, s := range tu.StopTimeUpdates {
		ev := s.Arrival
		if ev == nil || !ev.hasTime {
			ev = s.Departure
		}
		if ev == nil || !ev.hasTime || !s.hasStopSequence {
			continue
		}
		i, ok := sort.Find(len(t.pat.seqs), func(i int) int { return int(s.StopSequence) - int(t.pat.seqs[i]) })
		if !ok {
			continue
		}
		if n := len(calls); n > 0 && (i <= calls[n-1].stop || ev.Time < calls[n-1].at) {
			continue
		}
		calls = append(calls, tripCall{i, ev.Time})
	}
	return calls
}

func (c *tmobClient) buses(line, direction string, now time.Time) []feedBus {
	snap := c.snap.Load()
	if !snap.fresh(now) {
		return nil
	}
	out := runBuses(snap.runs, line, direction, now)
	attribution := tmbAttributionWithDate(now) + " · " + tmobAttribution
	for i := range out {
		b := &out[i]
		b.agencyID, b.agencyName, b.source, b.attribution, b.color = tmbAgencyID, tmbOperator.Name, "tmb_stop_predictions", attribution, "#E2001A"
	}
	return out
}

// tmobLineBuses is a line's buses; ok is false when the file says nothing about
// the line, which leaves the caller with the predictions stop by stop.
func tmobLineBuses(op *rtCatalogOp, code, direction string, now time.Time) (buses []any, ok bool) {
	c := tmobLive.Load()
	if c == nil {
		return nil, false
	}
	if snap := c.snap.Load(); !snap.fresh(now) || !snap.lines[code] {
		return nil, false
	}
	return feedBusesJSON(c.buses(code, direction, now), op, nil, now), true
}

func tmobAllVehicles(now time.Time, box *trainBox) []any {
	c := tmobLive.Load()
	if c == nil {
		return nil
	}
	return feedBusesJSON(c.buses("", "both", now), catalogOp(tmbAgencyID), box, now)
}

func tmobVehicleCounts(now time.Time) feedVehicleCounts {
	c := tmobLive.Load()
	if c == nil {
		return feedVehicleCounts{}
	}
	n := len(c.buses("", "both", now))
	return feedVehicleCounts{Total: n, Estimated: n}
}

// tmobDelayOperator is TMB's buses in the punctuality reports: the metro has no
// delays there.
func tmobDelayOperator() operatorInfo {
	op := tmbOperator
	op.Name, op.ShortName, op.Mode = "TMB Bus", "TMB Bus", "bus"
	op.Source = "Previsions de pas de cada viatge (GTFS-RT, dades obertes de T-mobilitat) comparades amb l'horari de TMB; entre parades amb hora publicada, l'horari es reparteix per distància."
	return op
}

// ---- the poller ----

func startTmobPoller() (stop func()) {
	if _, _, ok := tmbCredentials(); !ok || !tmobEnabled() || os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	c := &tmobClient{fetch: func(ctx context.Context) ([]byte, error) { return rtFetch(ctx, tmobTripURL) }}
	tmobLive.Store(c)
	log.Printf("[T-mobilitat] TMB buses from the open data feed (ARRIBO_TMOBILITAT=1)")
	return runPoller("T-mobilitat", 20*time.Second, func(ctx context.Context) time.Duration {
		rctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		err := c.poll(rctx, time.Now())
		c.fails.note(ctx, "[T-mobilitat]", err)
		return rtNextInterval(nil, "tmobilitat:trips", tmobEvery, err)
	}, func() { tmobLive.CompareAndSwap(c, nil) })
}
