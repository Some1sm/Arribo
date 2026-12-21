package main

import "context"

func (w *World) setContextProvider(fn func() context.Context) {
	if w == nil {
		return
	}
	w.ctxMu.Lock()
	w.ctxProvider = fn
	w.ctxMu.Unlock()
}

func (w *World) context() context.Context {
	if w == nil {
		return context.Background()
	}
	w.ctxMu.RLock()
	fn := w.ctxProvider
	w.ctxMu.RUnlock()
	if fn != nil {
		if ctx := fn(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (t *MataroTracker) getFleetSummaryCtx(ctx context.Context, lineID any, direction any, opts *Obj) *fleetSummaryResult {
	if ctx == nil {
		ctx = t.w.context()
	}
	v := t.getBucketedLineCache(
		&t.fleetSummaryCache,
		&t.fleetSummaryInflight,
		lineID,
		direction,
		opts,
		func(lineID any, direction any, opts *Obj) any {
			if r := t.computeFleetSummaryCtx(ctx, lineID, direction, opts); r != nil {
				return r
			}
			return nil
		},
		func(lID string, dirKey string) any {
			if r := t.computeFleetSummaryCtx(ctx, lID, dirKey, nil); r != nil {
				return r
			}
			return nil
		},
	)
	s, _ := v.(*fleetSummaryResult)
	return s
}

func (t *MataroTracker) computeFleetSummary(lineID any, direction any, opts *Obj) *fleetSummaryResult {
	return t.computeFleetSummaryCtx(t.w.context(), lineID, direction, opts)
}
