package main

// Keeping the resident size close to what is in use. Every 30 s:
//
//   - what is only useful for a while and was not used again is dropped
//     (addIdleSweep: expired answers, idle compressors);
//   - when more than 8 MiB of heap is free but still resident, or is garbage
//     waiting for the next collection, debug.FreeOSMemory returns it to the
//     kernel: one full collection of a heap of a few tens of MB, some
//     milliseconds of CPU. On its own the runtime collects a quiet heap only
//     every two minutes and hands pages back slowly, so the resident size
//     would stay near the peak of the last burst (a month of incident
//     history, a full planner cache rebuild).

import (
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"
)

const (
	memTrimInterval  = 30 * time.Second
	memTrimThreshold = 8 << 20
)

var idleSweeps struct {
	mu  sync.Mutex
	fns []func(now time.Time)
}

// addIdleSweep registers a function that frees what has not been used lately.
// It runs every memTrimInterval on the trimmer's goroutine and takes its own
// locks.
func addIdleSweep(fn func(now time.Time)) {
	idleSweeps.mu.Lock()
	defer idleSweeps.mu.Unlock()
	idleSweeps.fns = append(idleSweeps.fns, fn)
}

func runIdleSweeps(now time.Time) {
	idleSweeps.mu.Lock()
	fns := idleSweeps.fns
	idleSweeps.mu.Unlock()
	for _, fn := range fns {
		fn(now)
	}
}

func memTrimSamples() []metrics.Sample {
	return []metrics.Sample{
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
	}
}

// memTrimDue says whether a collection would give back enough memory:
// samples are those of memTrimSamples.
func memTrimDue(samples []metrics.Sample) bool {
	var v [3]uint64
	for i, s := range samples {
		if s.Value.Kind() != metrics.KindUint64 {
			return false
		}
		v[i] = s.Value.Uint64()
	}
	free, objects, live := v[0], v[1], v[2]
	return free > memTrimThreshold || objects > live+memTrimThreshold
}

func startMemTrimmer() func() {
	samples := memTrimSamples()
	stop := make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(done)
		tk := time.NewTicker(memTrimInterval)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-tk.C:
				runIdleSweeps(now)
				metrics.Read(samples)
				if memTrimDue(samples) {
					debug.FreeOSMemory()
				}
			}
		}
	}()
	return func() {
		once.Do(func() {
			close(stop)
			<-done
		})
	}
}
