package main

// The nightly comparison of Mataró's timetable with the one that is published.

import (
	"context"
	"log"
)

func (d *IngestionDaemon) checkScheduleDriftSchedule(now float64) {
	if d.stopping.Load() {
		return
	}
	net := getNetworkTime(int64(now))
	if net.Hour != 4 || net.Minute < 10 || net.Minute > 20 {
		return
	}
	key := itoa(net.Year) + "-" + itoa(net.Month) + "-" + itoa(net.Day)
	if d.lastDriftDate == key || d.driftInFlight {
		return
	}
	if d.driftAttemptDate != key {
		d.driftAttemptDate = key
		d.driftFailedCount = 0
		d.driftLastAttemptMs = 0
	}
	if d.driftFailedCount >= driftMaxNightlyAttempts {
		return
	}
	if d.driftFailedCount > 0 && now-d.driftLastAttemptMs < driftRetryCooldownMs {
		return
	}

	d.timersMu.Lock()
	if d.stopping.Load() {
		d.timersMu.Unlock()
		return
	}
	stop := d.stopCh
	if stop == nil {
		stop = make(chan struct{})
		d.stopCh = stop
	}
	d.wg.Add(1)
	d.timersMu.Unlock()

	d.driftInFlight = true
	d.driftLastAttemptMs = now
	go func() {
		defer d.wg.Done()
		ran := false
		d.task(stop, func() {
			ran = true
			defer func() { d.driftInFlight = false }()
			res := d.checkScheduleDrift()
			if d.stopping.Load() {
				return
			}
			if res != nil {
				d.lastDriftDate = key
				d.driftFailedCount = 0
			} else {
				d.driftFailedCount++
			}
		})
		if !ran {
			d.w.mu.Lock()
			d.driftInFlight = false
			d.w.mu.Unlock()
		}
	}()
}

// checkScheduleDrift compares the published grids on maresme.net with the
// shipped seasons file. Returns nil when the check could not run.
func (d *IngestionDaemon) checkScheduleDrift() any {
	return d.checkScheduleDriftCtx(context.Background())
}

// checkScheduleDriftCtx compares the published grids on maresme.net with the
// shipped seasons file under a shared total deadline and daemon shutdown
// cancellation. Returns nil when the check could not run or was canceled.
func (d *IngestionDaemon) checkScheduleDriftCtx(parent context.Context) any {
	if d.stopping.Load() {
		return nil
	}
	shippedPath := scraperOutputPath()
	shippedRaw, err := readFileIfExists(shippedPath)
	if err != nil || shippedRaw == nil {
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		}
		return nil
	}
	shipped, err := parseJSON(shippedRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	curRaw, err := readFileIfExists(scraperCurrentPath())
	if err != nil || curRaw == nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: ENOENT")
		return nil
	}
	current, err := parseJSON(curRaw)
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	ctx, cancel := d.driftContext(parent)
	defer cancel()
	var fresh *Obj
	fetch := d.fetchPageCtx
	if fetch == nil {
		if legacyFetch := d.fetchPage; legacyFetch != nil {
			fetch = func(ctx context.Context, u string) (string, error) {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				return legacyFetch(u)
			}
		} else {
			fetch = fetchTimetablePageCtx
		}
	}
	// The download is real I/O: the event loop keeps running meanwhile.
	d.w.await(func() { fresh, err = scrapeSeasonsCtx(ctx, current, fetch) })
	if d.stopping.Load() {
		return nil
	}
	if err != nil {
		log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
		return nil
	}
	var differences []any
	layoutErr := fresh.Get("error")
	if !truthy(layoutErr) {
		so, _ := shipped.(*Obj)
		var shippedSeasons any = Undefined
		if so != nil {
			shippedSeasons = so.Get("seasons")
		}
		differences, err = diffAgainstShipped(shippedSeasons, fresh.Get("seasons"))
		if err != nil {
			log.Printf("[IngestionDaemon] Schedule drift check failed: %v", err)
			return nil
		}
	}
	if d.stopping.Load() {
		return nil
	}
	res := O(
		"drift", truthy(layoutErr) || len(differences) > 0,
		"checkedAt", isoString(nowMs()),
		"differencesCount", float64(len(differences)),
	)
	if truthy(layoutErr) {
		res.Set("layoutError", layoutErr)
	}
	d.scheduleDrift = res
	d.emitIpc("SCHEDULE_DRIFT_UPDATE", res)
	return res
}
