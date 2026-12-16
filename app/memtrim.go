package main

// Returning freed heap to the kernel. After a burst (a month of incident
// history, a full planner cache rebuild) the Go runtime keeps the freed pages
// and its background scavenger hands them back only slowly, so the resident
// size stays near the burst's peak. Every 30 s, when more than 8 MiB of heap
// is free but still resident, debug.FreeOSMemory returns it: one full
// collection of a heap of a few tens of MB, a few milliseconds of CPU.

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

func startMemTrimmer() func() {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/free:bytes"}}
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
			case <-tk.C:
				metrics.Read(sample)
				if sample[0].Value.Kind() == metrics.KindUint64 && sample[0].Value.Uint64() > memTrimThreshold {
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
