package main

import "sync"

// pollerOwner tracks the active monotonic generation of a background poller so
// a superseded worker's draining goroutines or delayed stop hook cannot
// overwrite or clear package-global state belonging to a replacement worker.
//
// The mutex only guards tiny in-memory generation checks paired with atomic
// pointer stores or rtCatalog updates; lock-free readers continue using
// atomic.Pointer.Load() and rtCatalog.Load() directly.
type pollerOwner struct {
	mu     sync.Mutex
	seq    uint64
	active uint64
}

// claim advances the monotonic generation counter and marks it active.
func (o *pollerOwner) claim() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	o.active = o.seq
	return o.active
}

// current returns the active poller generation (0 if none is active).
func (o *pollerOwner) current() uint64 {
	o.mu.Lock()
	gen := o.active
	o.mu.Unlock()
	return gen
}

// isOwner reports whether gen is still the active poller generation.
func (o *pollerOwner) isOwner(gen uint64) bool {
	if gen == 0 {
		return false
	}
	o.mu.Lock()
	ok := o.active == gen
	o.mu.Unlock()
	return ok
}

// ifOwner executes fn while holding the ownership lock iff gen is still active.
func (o *pollerOwner) ifOwner(gen uint64, fn func()) bool {
	if gen == 0 {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active != gen {
		return false
	}
	if fn != nil {
		fn()
	}
	return true
}

// releaseIfOwner clears active ownership and executes fn while holding the
// ownership lock iff gen is still active.
func (o *pollerOwner) releaseIfOwner(gen uint64, fn func()) bool {
	if gen == 0 {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active != gen {
		return false
	}
	o.active = 0
	if fn != nil {
		fn()
	}
	return true
}

var (
	movOwner    pollerOwner
	gironaOwner pollerOwner
	lleidaOwner pollerOwner
	reusOwner   pollerOwner
	movNapOwner pollerOwner
)

func publishMovCatalogOwned(gen uint64, s *movStatic, lineIDs []int) {
	if s == nil {
		return
	}
	if gen == 0 {
		s.publishCatalog(lineIDs)
		return
	}
	movOwner.ifOwner(gen, func() { s.publishCatalog(lineIDs) })
}

func clearMovPollerState(gen uint64) {
	movOwner.releaseIfOwner(gen, func() {
		movAlertsLive.Store(nil)
		rtCatalog.Delete(movAgencyID)
	})
}

func storeGironaFleetOwned(gen uint64, snap *gironaFleetSnap) {
	gironaOwner.ifOwner(gen, func() { gironaFleetLive.Store(snap) })
}

func clearGironaFleetOwned(gen uint64) {
	gironaOwner.releaseIfOwner(gen, func() { gironaFleetLive.Store(nil) })
}

func storeLleidaFleetOwned(gen uint64, snap *lleidaFleetSnap) {
	lleidaOwner.ifOwner(gen, func() { lleidaFleetLive.Store(snap) })
}

func clearLleidaFleetOwned(gen uint64) {
	lleidaOwner.releaseIfOwner(gen, func() { lleidaFleetLive.Store(nil) })
}

func storeReusFleetOwned(gen uint64, snap *reusFleetSnap) {
	reusOwner.ifOwner(gen, func() { reusFleetLive.Store(snap) })
}

func clearReusFleetOwned(gen uint64) {
	reusOwner.releaseIfOwner(gen, func() { reusFleetLive.Store(nil) })
}

func storeMovNapFleetOwned(gen uint64, snap *movNapFleetSnap) {
	movNapOwner.ifOwner(gen, func() { movNapFleetLive.Store(snap) })
}

func clearMovNapPollerState(gen uint64, vallesOn bool) {
	movNapOwner.releaseIfOwner(gen, func() {
		movNapFleetLive.Store(nil)
		if vallesOn {
			rtCatalog.Delete(movVallesAgencyID)
			movLleidaInterurbanStatic.Store(nil)
		}
	})
}

// currentRtLivePollers returns the active GTFS-RT pollers snapshot, or nil
// when the pollers are off or stopped.
func currentRtLivePollers() []*rtPoller {
	if pp := rtLivePollers.Load(); pp != nil {
		return *pp
	}
	return nil
}
