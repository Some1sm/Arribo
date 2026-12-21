package main

import "context"

// lifecycleContext returns the daemon's lifecycle context, which cancels
// immediately when cancelTimers/beginStop runs.
func (d *IngestionDaemon) lifecycleContext() context.Context {
	d.timersMu.Lock()
	ctx := d.lifecycleCtx
	stopping := d.stopping.Load()
	d.timersMu.Unlock()
	if ctx != nil {
		return ctx
	}
	if stopping {
		c, cancel := context.WithCancel(context.Background())
		cancel()
		return c
	}
	return context.Background()
}

func (d *IngestionDaemon) driftContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	timeout := d.driftTimeout
	if timeout <= 0 {
		timeout = driftCheckTotalTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)

	d.timersMu.Lock()
	stopping := d.stopping.Load()
	stop := d.stopCh
	d.timersMu.Unlock()

	if stopping {
		cancel()
		return ctx, cancel
	}
	if stop == nil {
		return ctx, cancel
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		cancel()
		<-done
	}
}
