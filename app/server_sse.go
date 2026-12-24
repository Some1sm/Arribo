package main

// The live stream of the fleet: who listens, what each is sent, and
// when a slow or silent one is let go.

import (
	"log"
	"net/http"
	"time"
)

// ---------------------------------------------------------------- SSE

var ssePingFrame = []byte(": ping\n\n")

type sseClient struct {
	key         string
	queue       *msgQueue[[]byte]
	rc          *http.ResponseController // guarded by queue.mu
	pingPending bool                     // guarded by queue.mu
	removed     bool
}

func (c *sseClient) extendWriteDeadline() *http.ResponseController {
	q := c.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || c.rc == nil {
		return nil
	}
	_ = c.rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	return c.rc
}

func (c *sseClient) closeAndAbort() {
	q := c.queue
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	rc := c.rc
	c.rc = nil
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now())
	}
	q.mu.Unlock()
}

func (c *sseClient) signalPing() {
	q := c.queue
	q.mu.Lock()
	if !q.closed {
		c.pingPending = true
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (c *sseClient) clearPing() {
	q := c.queue
	q.mu.Lock()
	c.pingPending = false
	q.mu.Unlock()
}

func (c *sseClient) nextFrame() (frame []byte, isPing bool, ok bool) {
	q := c.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.head == len(q.items) && !c.pingPending && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		c.pingPending = false
		return nil, false, false
	}
	if f, has := q.popLocked(); has {
		c.pingPending = false
		return f, false, true
	}
	if c.pingPending {
		c.pingPending = false
		return ssePingFrame, true, true
	}
	return nil, false, false
}

type fleetBroadcaster struct {
	s              *Server
	clients        []*sseClient
	perClient      map[string]int
	latestSnapshot *Obj   // latest immutable snapshot passed to broadcast; nil before first
	latest         []byte // cached JSON of latestSnapshot, lazily populated when a client connects
	stop           chan struct{}
	closed         bool
}

const sseMaxClients = 200

const sseMaxPerClient = 8

// sseMaxQueued frames may wait for a client before the backlog is replaced
// by the newest frame (each fleet frame is a full snapshot, so nothing is
// lost). sseWriteTimeout bounds one frame's write: a client that has stopped
// reading is dropped instead of holding its connection open indefinitely.
const sseMaxQueued = 4

const sseWriteTimeout = 30 * time.Second

func newFleetBroadcaster(s *Server) *fleetBroadcaster {
	return &fleetBroadcaster{s: s, perClient: map[string]int{}}
}

// fleetSnapshotReadyForSSE reports whether every vehicle in snapshot already
// omits "history" and has normalized lat/lon/latitude/longitude coordinates,
// allowing SSE framing to skip stripFleetHistory's per-vehicle rebuild.
func fleetSnapshotReadyForSSE(snapshot *Obj) bool {
	if snapshot == nil {
		return true
	}
	raw, ok := snapshot.Get("vehicles").([]any)
	if !ok || len(raw) == 0 {
		return true
	}
	for _, item := range raw {
		o, ok := item.(*Obj)
		if !ok || o == nil || o.fleetSnapshot {
			continue
		}
		if o.Has("history") {
			return false
		}
		if o.IsUndef("lat") {
			if rawLat := o.Get("latitude"); !isNullish(rawLat) && isFinite(jsNumber(rawLat)) {
				return false
			}
		}
		if o.IsUndef("lon") {
			if rawLon := o.Get("longitude"); !isNullish(rawLon) && isFinite(jsNumber(rawLon)) {
				return false
			}
		}
		if o.IsUndef("latitude") {
			if rawLat := o.Get("lat"); !isNullish(rawLat) && isFinite(jsNumber(rawLat)) {
				return false
			}
		}
		if o.IsUndef("longitude") {
			if rawLon := o.Get("lon"); !isNullish(rawLon) && isFinite(jsNumber(rawLon)) {
				return false
			}
		}
	}
	return true
}

func (b *fleetBroadcaster) frame() []byte {
	if b.latest == nil && b.latestSnapshot != nil {
		snap := b.latestSnapshot
		if !fleetSnapshotReadyForSSE(snap) {
			snap = stripFleetHistory(snap)
		}
		b.latest = toJSON(snap)
	}
	if b.latest != nil {
		return append(append([]byte("event: fleet\ndata: "), b.latest...), '\n', '\n')
	}
	return []byte("event: waiting\ndata: {}\n\n")
}

func (b *fleetBroadcaster) removeClient(c *sseClient) {
	if c.removed {
		return
	}
	c.removed = true
	for i, x := range b.clients {
		if x == c {
			b.clients = append(b.clients[:i:i], b.clients[i+1:]...)
			break
		}
	}
	left := b.perClient[c.key] - 1
	if _, ok := b.perClient[c.key]; !ok {
		left = 0
	}
	if left > 0 {
		b.perClient[c.key] = left
	} else {
		delete(b.perClient, c.key)
	}
	c.closeAndAbort()
}

// stripFleetHistory returns a shallow copy of the SSE fleet snapshot with
// each vehicle's breadcrumb "history" array omitted (~83% of raw frame bytes;
// unused by SSE clients, which fetch /api/vehicle/:id/trail on demand).
// The original in-memory flightRecorder objects are never mutated.
func stripFleetHistory(snapshot *Obj) *Obj {
	if snapshot == nil {
		return nil
	}
	raw, ok := snapshot.Get("vehicles").([]any)
	if !ok || len(raw) == 0 {
		return snapshot
	}
	slim := make([]any, len(raw))
	for i, item := range raw {
		o, ok := item.(*Obj)
		if !ok || o == nil {
			slim[i] = item
			continue
		}
		cp := O()
		for _, kv := range o.kvs {
			if kv.k == "history" {
				continue
			}
			cp.Set(kv.k, kv.v)
		}
		if cp.IsUndef("lat") {
			if rawLat := cp.Get("latitude"); !isNullish(rawLat) {
				if n := jsNumber(rawLat); isFinite(n) {
					cp.Set("lat", n)
				}
			}
		}
		if cp.IsUndef("lon") {
			if rawLon := cp.Get("longitude"); !isNullish(rawLon) {
				if n := jsNumber(rawLon); isFinite(n) {
					cp.Set("lon", n)
				}
			}
		}
		if cp.IsUndef("latitude") {
			if rawLat := cp.Get("lat"); !isNullish(rawLat) {
				if n := jsNumber(rawLat); isFinite(n) {
					cp.Set("latitude", n)
				}
			}
		}
		if cp.IsUndef("longitude") {
			if rawLon := cp.Get("lon"); !isNullish(rawLon) {
				if n := jsNumber(rawLon); isFinite(n) {
					cp.Set("longitude", n)
				}
			}
		}
		slim[i] = cp
	}
	out := O()
	for _, kv := range snapshot.kvs {
		if kv.k == "vehicles" {
			out.Set("vehicles", slim)
		} else {
			out.Set(kv.k, kv.v)
		}
	}
	return out
}

func (b *fleetBroadcaster) broadcast(snapshot *Obj) {
	b.latestSnapshot = snapshot
	b.latest = nil
	if len(b.clients) == 0 {
		return
	}
	f := b.frame()
	for _, c := range append([]*sseClient(nil), b.clients...) {
		c.queue.pushLatest(f, sseMaxQueued)
	}
}

func (b *fleetBroadcaster) handleRequest(q *xreq, res *xres) error {
	if q.method == "HEAD" {
		res.status = 405
		res.json(O("success", false, "error", "SSE stream requires GET."))
		return nil
	}
	if b.closed || (b.s != nil && b.s.shuttingDown) {
		res.status = 503
		res.json(O("success", false, "error", "Server is shutting down."))
		return nil
	}
	if len(b.clients) >= sseMaxClients {
		res.status = 503
		res.json(O("success", false, "error", "Too many fleet stream clients."))
		return nil
	}
	key := clientKey(q.ip)
	if b.perClient[key] >= sseMaxPerClient {
		res.status = 429
		res.json(O("success", false, "error", "Too many fleet streams from this client."))
		return nil
	}
	res.status = 200
	res.h.Set("Content-Type", "text/event-stream; charset=utf-8")
	res.h.Set("Cache-Control", "no-cache, no-store, no-transform")
	res.h.Set("Connection", "keep-alive")
	res.h.Set("X-Accel-Buffering", "no")
	var rc *http.ResponseController
	if res.w != nil {
		rc = http.NewResponseController(res.w)
	}
	c := &sseClient{key: key, queue: newMsgQueue[[]byte](), rc: rc}
	b.clients = append(b.clients, c)
	b.perClient[key]++
	res.sse = c
	c.queue.push(b.frame())
	return nil
}

// serve streams one client's frames, outside the world lock.
func (b *fleetBroadcaster) serve(res *xres) {
	c := res.sse
	done := make(chan struct{})
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SSE] Recovered panic in fleet stream: %v", r)
		}
		b.s.w.mu.Lock()
		b.removeClient(c)
		b.s.w.mu.Unlock()
		close(done)
	}()
	w := res.w
	res.h.Del("Connection") // hop-by-hop: net/http manages keep-alive itself
	rc := c.extendWriteDeadline()
	if rc == nil {
		return
	}
	w.WriteHeader(200)
	if err := rc.Flush(); err != nil {
		return
	}
	ctx := res.req.r.Context()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[SSE] Recovered panic in fleet disconnect watcher: %v", r)
			}
		}()
		select {
		case <-ctx.Done():
			b.s.w.mu.Lock()
			defer b.s.w.mu.Unlock()
			b.removeClient(c)
		case <-done:
			return
		}
	}()
	for {
		f, isPing, ok := c.nextFrame()
		if !ok {
			return
		}
		if c.extendWriteDeadline() == nil {
			return
		}
		if _, err := w.Write(f); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
		if !isPing {
			c.clearPing()
		}
	}
}

var ssePingInterval = 25 * time.Second

func (b *fleetBroadcaster) pingAll() {
	b.s.w.mu.Lock()
	defer b.s.w.mu.Unlock()
	for _, c := range append([]*sseClient(nil), b.clients...) {
		c.signalPing()
	}
}

func (b *fleetBroadcaster) start() {
	if b.closed || b.stop != nil {
		return
	}
	b.stop = make(chan struct{})
	stop, every := b.stop, ssePingInterval
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				recoverRun("SSE:pingAll", b.pingAll)
			}
		}
	}()
}

func (b *fleetBroadcaster) shutdown() {
	b.closed = true
	if b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
	for _, c := range append([]*sseClient(nil), b.clients...) {
		b.removeClient(c)
	}
}
