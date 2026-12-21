package main

// World helpers, unbounded IPC queues, and server/worker message types.

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"strconv"
	"sync"
	"time"
)

var (
	nan = math.NaN()
	inf = math.Inf(1)
)

func itoa(n int) string { return strconv.Itoa(n) }

// readFileIfExists is fs.existsSync + readFileSync: nil, nil when absent.
func readFileIfExists(p string) ([]byte, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func newWorld(name string) *World {
	w := &World{name: name}
	w.siri = newSiriClient(w)
	w.fr = newFlightRecorder(w)
	w.tracker = newMataroTracker(w)
	return w
}

// spawn calls an async function: f runs at once, holding the lock the caller
// holds, until its first await or its end; then the caller carries on.
func (w *World) spawn(f func()) {
	ch := make(chan struct{})
	w.handoffs = append(w.handoffs, ch)
	go func() {
		defer w.release()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[World:%s] Recovered panic in spawned task: %v", w.name, r)
			}
		}()
		f()
	}()
	<-ch
}

// msgQueue is an unbounded FIFO: senders never block, as process.send does
// not.
type msgQueue[T any] struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []T
	head   int
	closed bool
}

func newMsgQueue[T any]() *msgQueue[T] {
	q := &msgQueue[T]{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *msgQueue[T]) push(v T) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.items = append(q.items, v)
	q.cond.Signal()
	return true
}

// pushLatest is push for a queue whose items supersede each other (SSE fleet
// snapshots): when max items are already waiting, they are dropped
// and only v is kept, so a reader that stalls holds one frame, not a backlog.
func (q *msgQueue[T]) pushLatest(v T, max int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(q.items)-q.head >= max {
		var zero T
		for i := q.head; i < len(q.items); i++ {
			q.items[i] = zero
		}
		q.items = q.items[:0]
		q.head = 0
	}
	q.items = append(q.items, v)
	q.cond.Signal()
	return true
}

func (q *msgQueue[T]) popLocked() (T, bool) {
	var zero T
	if q.head == len(q.items) {
		return zero, false
	}
	v := q.items[q.head]
	q.items[q.head] = zero
	q.head++
	if q.head == len(q.items) {
		if cap(q.items) > 1024 {
			q.items = nil
		} else {
			q.items = q.items[:0]
		}
		q.head = 0
	} else if q.head >= 64 && q.head*2 >= len(q.items) {
		n := copy(q.items, q.items[q.head:])
		for i := n; i < len(q.items); i++ {
			q.items[i] = zero
		}
		q.items = q.items[:n]
		q.head = 0
	}
	return v, true
}

func (q *msgQueue[T]) pop() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.head == len(q.items) && !q.closed {
		q.cond.Wait()
	}
	return q.popLocked()
}

func (q *msgQueue[T]) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// passJSON is what a value looks like after Node's IPC: JSON.parse of its
// JSON. Undefined stays Undefined (the key is simply absent); a report entry
// is already JSON.
func passJSON(v any) any {
	switch x := v.(type) {
	case undefinedT:
		return Undefined
	case *reportEntry:
		if x == nil {
			return nil
		}
		return x
	}
	return jsonClone(v)
}

// workerMsg is a message from the server to the worker.
type workerMsg struct {
	typ       string
	requestID float64
	op        string
	args      any
	ctx       context.Context
	deadline  time.Time
}

// serverMsg is a message from the worker to the server.
type serverMsg struct {
	typ     string
	payload any
	report  *reportEntry // REPORT_CACHE_UPDATE
	sender  *Worker
	// DB_RESPONSE
	requestID float64
	ok        bool
	result    any
	errMsg    string
}
