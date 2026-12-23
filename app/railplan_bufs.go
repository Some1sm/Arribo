package main

// The rides of one search are tens of thousands of large records, gone as soon
// as it is answered. Making them anew each time kept the garbage collector busy
// for a third of the planner's work, so their room is used again.

import (
	"context"
	"math/bits"
	"sync"
)

const (
	railBufMinBits = 8  // 256 rides
	railBufMaxBits = 16 // 65536; larger ones are not kept
)

var railBufPools [railBufMaxBits + 1]sync.Pool

// railBufs is the room lent to one search. It goes back at the end, when no
// goroutine of the search is left; nothing read may be used after that.
type railBufs struct {
	mu   sync.Mutex
	lent []*[]railLeg
}

type railBufsKey struct{}

func withRailBufs(ctx context.Context) (context.Context, *railBufs) {
	b := &railBufs{}
	return context.WithValue(ctx, railBufsKey{}, b), b
}

func railBufsOf(ctx context.Context) *railBufs {
	b, _ := ctx.Value(railBufsKey{}).(*railBufs)
	return b
}

// room is an empty slice for n rides; without a search to give it back to
// (nil), a new one.
func (b *railBufs) room(n int) []railLeg {
	class := max(bits.Len(uint(max(n, 1)-1)), railBufMinBits)
	if b == nil || class > railBufMaxBits {
		return make([]railLeg, 0, n)
	}
	buf, _ := railBufPools[class].Get().(*[]railLeg)
	if buf == nil {
		s := make([]railLeg, 0, 1<<class)
		buf = &s
	}
	b.mu.Lock()
	b.lent = append(b.lent, buf)
	b.mu.Unlock()
	return (*buf)[:0]
}

// roomIn is room of the search given, if any.
func roomIn(bufs []*railBufs, n int) []railLeg {
	if len(bufs) == 0 {
		return make([]railLeg, 0, n)
	}
	return bufs[0].room(n)
}

// add is appendRailLeg growing into lent room.
func (b *railBufs) add(dst []railLeg, l railLeg) []railLeg {
	if b != nil && len(dst) == cap(dst) && len(dst) < 1<<railBufMaxBits {
		more := 2 * len(dst)
		if len(dst) < 4096 {
			more = max(4*len(dst), 1<<railBufMinBits)
		}
		grown := append(b.room(more), dst...)
		b.drop(dst)
		dst = grown
	}
	return appendRailLeg(dst, l)
}

// drop gives one room back early, when its rides have moved to another.
func (b *railBufs) drop(old []railLeg) {
	if cap(old) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, buf := range b.lent {
		if &(*buf)[:1][0] == &old[:1][0] {
			railBufPools[bits.Len(uint(cap(*buf)-1))].Put(buf)
			b.lent = append(b.lent[:i], b.lent[i+1:]...)
			return
		}
	}
}

func (b *railBufs) giveBack() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, buf := range b.lent {
		railBufPools[bits.Len(uint(cap(*buf)-1))].Put(buf)
	}
	b.lent = nil
}
