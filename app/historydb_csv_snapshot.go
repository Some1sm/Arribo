package main

// Paging through the filtered CSV exports. All pages of one export must agree
// on what is left out, so the phantom stretches found for a period, and how
// many rows each hour of it has, are kept for a minute. A page then reads
// only the hours it covers.

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

const (
	csvFilterCacheTTL        = 60 * time.Second
	csvFilterCacheMaxEntries = 8
	csvSnapMaxAge            = 15 * time.Minute // however slowly its pages are read
)

// csvRowCounts is what paging needs to know about one table: the rows to
// export per hour (epoch hours), and the newest row that existed when they
// were counted.
type csvRowCounts struct {
	total  float64
	maxID  int64
	byHour map[int64]int
}

type csvPhantomSnapshot struct {
	hoursBack  float64
	cutoff     float64
	until      float64
	createdAt  time.Time
	heldUntil  time.Time // a file is being read page by page; protected by HistoryDB.csvSnapMu
	idx        *anomalyIndex
	evictTimer *time.Timer // protected by HistoryDB.csvSnapMu

	mu     sync.Mutex
	tables map[string]*csvRowCounts
	calls  map[string]*sharedCall[*csvRowCounts]
}

// sharedCall is one computation several callers wait for. It is cancelled
// when the last of them has gone.
type sharedCall[T any] struct {
	done    chan struct{}
	val     T
	err     error
	waiters int
	cancel  context.CancelFunc
}

// errSharedCallPanic is what waiters get when a shared computation panics.
var errSharedCallPanic = errors.New("csv snapshot computation panicked")

// shareCall runs fn for key, or joins the call already running for it. mu
// guards calls and is held by the caller; shareCall releases it.
func shareCall[K comparable, T any](ctx context.Context, mu *sync.Mutex, calls map[K]*sharedCall[T], key K, fn func(context.Context) (T, error)) (T, error) {
	c := calls[key]
	if c != nil {
		c.waiters++
		mu.Unlock()
	} else {
		callCtx, cancel := context.WithCancel(context.Background())
		c = &sharedCall[T]{done: make(chan struct{}), waiters: 1, cancel: cancel}
		calls[key] = c
		mu.Unlock()
		go func() {
			var val T
			err := errSharedCallPanic
			// Detached from the worker op, so its recover does not cover this
			// goroutine: an unrecovered panic here would end the process.
			recoverRun("HistoryDB CSV snapshot", func() { val, err = fn(callCtx) })
			mu.Lock()
			c.val, c.err = val, err
			if calls[key] == c {
				delete(calls, key)
			}
			mu.Unlock()
			cancel()
			close(c.done)
		}()
	}
	waitErr := waitFlightCtx(ctx, c.done)
	mu.Lock()
	defer mu.Unlock()
	c.waiters--
	if waitErr != nil {
		if c.waiters == 0 {
			c.cancel()
			if calls[key] == c {
				delete(calls, key)
			}
		}
		var none T
		return none, waitErr
	}
	return c.val, c.err
}

func (h *HistoryDB) csvFilterTTL() time.Duration {
	if h.csvSnapTTL > 0 {
		return h.csvSnapTTL
	}
	return csvFilterCacheTTL
}

func (h *HistoryDB) deleteCsvSnapLocked(key float64) {
	if prev := h.csvSnaps[key]; prev != nil && prev.evictTimer != nil {
		prev.evictTimer.Stop()
		prev.evictTimer = nil
	}
	delete(h.csvSnaps, key)
}

func (h *HistoryDB) pruneExpiredCsvSnapsLocked(now time.Time) {
	for k, v := range h.csvSnaps {
		if v == nil || (now.Sub(v.createdAt) >= h.csvFilterTTL() && !now.Before(v.heldUntil)) {
			h.deleteCsvSnapLocked(k)
		}
	}
}

func (h *HistoryDB) clearCsvSnaps() {
	h.csvSnapMu.Lock()
	defer h.csvSnapMu.Unlock()
	for k := range h.csvSnaps {
		h.deleteCsvSnapLocked(k)
	}
	h.csvSnaps = nil
	h.csvSnapCalls = nil
}

func (h *HistoryDB) computeCsvPhantomSnapshot(ctx context.Context, hoursBack float64) (*csvPhantomSnapshot, error) {
	r, err := h.acquireReaderCtx(ctx)
	if err != nil {
		return nil, err
	}
	defer r.close()
	now := float64(nowMs())
	cutoff := now - hoursBack*3600*1000
	idx, err := r.prepareRelinkIndex(serviceFilterOpts{since: cutoff, until: now})
	if err != nil {
		return nil, err
	}
	return &csvPhantomSnapshot{
		hoursBack: hoursBack,
		cutoff:    cutoff,
		until:     now,
		createdAt: time.Now(),
		idx:       idx,
		tables:    map[string]*csvRowCounts{},
		calls:     map[string]*sharedCall[*csvRowCounts]{},
	}, nil
}

func (h *HistoryDB) keepCsvPhantomSnapshot(snap *csvPhantomSnapshot) {
	h.csvSnapMu.Lock()
	defer h.csvSnapMu.Unlock()
	if h.closed.Load() {
		return
	}
	if h.csvSnaps == nil {
		h.csvSnaps = map[float64]*csvPhantomSnapshot{}
	}
	h.pruneExpiredCsvSnapsLocked(snap.createdAt)
	h.deleteCsvSnapLocked(snap.hoursBack)
	h.csvSnaps[snap.hoursBack] = snap
	h.evictCsvSnapAfterLocked(snap, h.csvFilterTTL())
	for len(h.csvSnaps) > csvFilterCacheMaxEntries {
		oldest := snap
		for _, v := range h.csvSnaps {
			if v != snap && (oldest == snap || v.createdAt.Before(oldest.createdAt)) {
				oldest = v
			}
		}
		h.deleteCsvSnapLocked(oldest.hoursBack)
	}
}

func (h *HistoryDB) evictCsvSnapAfterLocked(snap *csvPhantomSnapshot, wait time.Duration) {
	snap.evictTimer = time.AfterFunc(wait, func() {
		h.csvSnapMu.Lock()
		defer h.csvSnapMu.Unlock()
		if h.csvSnaps[snap.hoursBack] != snap {
			return
		}
		if left := time.Until(snap.heldUntil); left > 0 {
			h.evictCsvSnapAfterLocked(snap, left)
			return
		}
		h.deleteCsvSnapLocked(snap.hoursBack)
	})
}

// holdCsvSnap keeps the window of a file whose pages are being read for another
// while, so that they all come from the same rows however slow the reader is.
func (h *HistoryDB) holdCsvSnap(snap *csvPhantomSnapshot) {
	h.csvSnapMu.Lock()
	defer h.csvSnapMu.Unlock()
	until := time.Now().Add(h.csvFilterTTL())
	if last := snap.createdAt.Add(csvSnapMaxAge); until.After(last) {
		until = last
	}
	snap.heldUntil = until
}

func (h *HistoryDB) getOrComputeCsvPhantomSnapshotCtx(ctx context.Context, hoursBack float64) (*csvPhantomSnapshot, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !isFinite(hoursBack) {
		return h.computeCsvPhantomSnapshot(ctx, hoursBack)
	}
	h.csvSnapMu.Lock()
	h.pruneExpiredCsvSnapsLocked(time.Now())
	if snap := h.csvSnaps[hoursBack]; snap != nil {
		h.csvSnapMu.Unlock()
		return snap, nil
	}
	if h.csvSnapCalls == nil {
		h.csvSnapCalls = map[float64]*sharedCall[*csvPhantomSnapshot]{}
	}
	return shareCall(ctx, &h.csvSnapMu, h.csvSnapCalls, hoursBack, func(callCtx context.Context) (*csvPhantomSnapshot, error) {
		snap, err := h.computeCsvPhantomSnapshot(callCtx, hoursBack)
		if err == nil {
			h.keepCsvPhantomSnapshot(snap)
		}
		return snap, err
	})
}

// getCsvFilterSnapshotCtx returns the snapshot for a period and the counts of
// one table in it.
func (h *HistoryDB) getCsvFilterSnapshotCtx(ctx context.Context, hoursBack float64, src csvSource) (*csvPhantomSnapshot, *csvRowCounts, error) {
	snap, err := h.getOrComputeCsvPhantomSnapshotCtx(ctx, hoursBack)
	if err != nil {
		return nil, nil, err
	}
	snap.mu.Lock()
	if t := snap.tables[src.table]; t != nil {
		snap.mu.Unlock()
		return snap, t, nil
	}
	t, err := shareCall(ctx, &snap.mu, snap.calls, src.table, func(callCtx context.Context) (*csvRowCounts, error) {
		r, err := h.acquireReaderCtx(callCtx)
		if err != nil {
			return nil, err
		}
		defer r.close()
		t, err := r.countCsvRows(src, snap)
		if err == nil {
			snap.mu.Lock()
			snap.tables[src.table] = t
			snap.mu.Unlock()
		}
		return t, err
	})
	return snap, t, err
}

// csvSource reads the exportable rows of one table: valid ones, in scope and,
// with an excluder, not left out of the statistics.
type csvSource struct {
	table string // the compact table
	// newer orders rows of the same moment.
	newer func(a, b *csvLine) bool
	each  func(r *dbReader, sc rowScope, x *rowExcluder, details bool, fn func(row *csvLine)) error
}

// csvLine is a row to export. The values are only read for a page.
type csvLine struct {
	id                int64
	ts                float64
	vehicleID         string
	visit             visitRow
	delay             delayRow
	scheduled, actual clockValue
}

const csvHourMs = 3600 * 1000

// countCsvRows counts the rows of a table per hour. snap is nil for a raw
// export, which has no upper bound and leaves nothing out.
func (r *dbReader) countCsvRows(src csvSource, snap *csvPhantomSnapshot) (*csvRowCounts, error) {
	t := &csvRowCounts{byHour: map[int64]int{}}
	err := r.withDeferredTx(func() error {
		newest, err := r.queryInt64s("SELECT COALESCE(MAX(id), 0) FROM " + src.table)
		if err != nil {
			return err
		}
		t.maxID = newest[0]
		x, err := r.newRowExcluder(snap.idx)
		if err != nil {
			return err
		}
		return r.countCsvRowsIn(src, rowScope{since: snap.cutoff, until: snap.until}, x, t)
	})
	return t, err
}

func (r *dbReader) countCsvRowsIn(src csvSource, sc rowScope, x *rowExcluder, t *csvRowCounts) error {
	var (
		lastHour int64
		n        int
	)
	err := src.each(r, sc, x, false, func(row *csvLine) {
		t.total++
		if hour := floorDiv(int64(row.ts), csvHourMs); hour != lastHour {
			if n > 0 {
				t.byHour[lastHour] += n
			}
			lastHour, n = hour, 0
		}
		n++
	})
	if n > 0 {
		t.byHour[lastHour] += n
	}
	return err
}

// readCsvPage returns the rows of a page, newest first.
func (r *dbReader) readCsvPage(src csvSource, sc rowScope, x *rowExcluder, t *csvRowCounts, limit, offset float64) ([]csvLine, error) {
	if offset >= t.total {
		return nil, nil
	}
	hours := make([]int64, 0, len(t.byHour))
	for h := range t.byHour {
		hours = append(hours, h)
	}
	sort.Slice(hours, func(i, j int) bool { return hours[i] > hours[j] })
	first, count := 0, 0
	skip := int(offset)
	for skip >= t.byHour[hours[first]] {
		skip -= t.byHour[hours[first]]
		first++
	}
	last := first
	for i := first; i < len(hours); i++ {
		last = i
		count += t.byHour[hours[i]]
		if float64(count) >= float64(skip)+limit {
			break
		}
	}
	sc.since = max(sc.since, float64(hours[last]*csvHourMs))
	sc.until = min(sc.until, float64((hours[first]+1)*csvHourMs-1))
	rows := make([]csvLine, 0, count)
	if err := src.each(r, sc, x, true, func(row *csvLine) { rows = append(rows, *row) }); err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].ts != rows[j].ts {
			return rows[i].ts > rows[j].ts
		}
		return src.newer(&rows[i], &rows[j])
	})
	rows = rows[min(skip, len(rows)):]
	if float64(len(rows)) > limit {
		rows = rows[:int(limit)]
	}
	return rows, nil
}
