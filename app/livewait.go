package main

// Departure boards answer from the timetable when an operator's live server
// is slow: after liveWait the board goes out marked livePending, the live
// request carries on, and the browser asks again to pick its answer up.

import (
	"context"
	"log"
	"sync"
	"time"
)

const (
	liveWait     = 800 * time.Millisecond
	liveKeep     = 5 * time.Second // an answer that came late waits this long to be picked up
	liveMaxTasks = 512
)

type liveTask struct {
	done chan struct{}
	val  *Obj
}

// liveBoards shares one request to an operator between those asking for the
// same board.
type liveBoards struct {
	mu    sync.Mutex
	tasks map[string]*liveTask
}

var liveDepartureBoards = &liveBoards{tasks: map[string]*liveTask{}}

// within runs ask, or joins the one running for key, and waits for it at
// most wait. pending says it is still running. The answer is shared: read only.
func (l *liveBoards) within(ctx context.Context, key string, wait, timeout time.Duration, ask func(context.Context) *Obj) (val *Obj, pending bool) {
	l.mu.Lock()
	t := l.tasks[key]
	if t == nil {
		if len(l.tasks) >= liveMaxTasks {
			l.mu.Unlock()
			return nil, false
		}
		t = &liveTask{done: make(chan struct{})}
		l.tasks[key] = t
		go l.run(context.WithoutCancel(ctx), key, t, timeout, ask)
	}
	l.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-t.done:
		return t.val, false
	case <-ctx.Done():
	case <-timer.C:
	}
	return nil, true
}

func (l *liveBoards) run(ctx context.Context, key string, t *liveTask, timeout time.Duration, ask func(context.Context) *Obj) {
	started := time.Now()
	forget := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.tasks[key] == t {
			delete(l.tasks, key)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[LiveBoards] Recovered panic: %v", r)
		}
		// One that came in time is in its operator's own cache; a late one is
		// what the next request comes for, also when it is empty. Forgotten
		// first, so that whoever gets it and asks again is not given it twice.
		if time.Since(started) < liveWait {
			forget()
		} else {
			time.AfterFunc(liveKeep, forget)
		}
		close(t.done)
	}()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t.val = ask(ctx)
}

// onDemandBoard is how a stop's live departures are asked for at operators
// that are not polled, or only in part; nil when there is nothing to ask.
func onDemandBoard(info operatorInfo, stop rtLineStop, code, direction string, now time.Time) func(context.Context) *Obj {
	switch {
	case info.ID == movAgencyID:
		return func(ctx context.Context) *Obj { return movStopDepartures(ctx, stop, code, direction, now) }
	case info.ID == tmbAgencyID:
		return func(ctx context.Context) *Obj { return tmbLiveDepartures(ctx, stop, code, direction, now) }
	case isGironaAppBusLine(info.ID, code):
		return func(ctx context.Context) *Obj { return gironaLiveDepartures(ctx, info.ID, stop, code, direction, now) }
	case info.ID == movLleidaAgencyID:
		return func(ctx context.Context) *Obj { return lleidaLiveDepartures(ctx, stop, code, direction, now) }
	case isMovNapLiveAgency(info.ID):
		return func(ctx context.Context) *Obj { return movNapLiveDepartures(ctx, info.ID, stop, code, direction, now) }
	case info.ID == rubibusAgencyID && rubibusLive.Load() != nil:
		return func(ctx context.Context) *Obj { return rubibusLiveDepartures(ctx, stop, code, direction, now) }
	case figueresBoard(info.ID, code):
		return func(ctx context.Context) *Obj { return figueresLiveDepartures(ctx, stop, code, direction, now) }
	case info.ID == reusAgencyID:
		return func(ctx context.Context) *Obj { return reusLiveDepartures(ctx, stop, code, direction, now) }
	}
	return nil
}

type cachedOnlyKey struct{}

// cachedOnly is a context under which Moventis is not asked: its board is
// made of what is known already.
func cachedOnly(ctx context.Context) bool { return ctx.Value(cachedOnlyKey{}) != nil }

// ---- Mataró ----

// liveWaitOpts are the options of a board a browser waits for.
// A stop also looks at the boards of its lines' first stops: liveUntil (unix
// ms of the real clock) bounds them all together.
func liveWaitOpts() *Obj { return O("liveUntil", float64(time.Now().Add(liveWait).UnixMilli())) }

// arrivalTask is one request for a stop's arrivals that boards wait for;
// guarded by the world.
type arrivalTask struct {
	done chan struct{}
	val  []any
	err  error
}

// arrivalSlots bounds how many of them ask Avanza at once: fifty favourite
// stops make fifty requests.
var arrivalSlots = make(chan struct{}, 6)

// stopArrivalsFor asks Avanza for a stop's arrivals; with liveUntil among the
// options it waits no longer than that, and the request goes on.
func (t *MataroTracker) stopArrivalsFor(stopID, lineID string, opts *Obj) (arrivals []any, pending bool, err error) {
	c := t.w.siri
	until := opts.Num("liveUntil")
	if !(until > 0) {
		arrivals, err = c.getStopArrivals(stopID, lineID)
		return arrivals, false, err
	}
	key := stopID + "\x00" + lineID
	task := t.arrivalTasks[key]
	if task == nil {
		task = &arrivalTask{done: make(chan struct{})}
		if t.arrivalTasks == nil {
			t.arrivalTasks = map[string]*arrivalTask{}
		}
		t.arrivalTasks[key] = task
		t.w.spawn(func() {
			defer func() {
				delete(t.arrivalTasks, key)
				close(task.done)
			}()
			select {
			case arrivalSlots <- struct{}{}:
			default:
				t.w.await(func() { arrivalSlots <- struct{}{} })
			}
			defer func() { <-arrivalSlots }()
			var p *[]any
			if p, task.err = c.getStopArrivalsOpt(stopID, lineID, false, false); p != nil {
				task.val = *p
			}
		})
	}
	select {
	case <-task.done:
	default:
		t.w.await(func() {
			timer := time.NewTimer(time.Until(time.UnixMilli(int64(until))))
			defer timer.Stop()
			select {
			case <-task.done:
			case <-timer.C:
				pending = true
			}
		})
	}
	if pending {
		return nil, true, nil
	}
	return task.val, false, task.err
}

// withLivePending passes a board's mark on to an answer made from it.
func withLivePending(board, out *Obj) *Obj {
	if board.Bool("livePending") {
		out.Set("livePending", true)
	}
	return out
}
