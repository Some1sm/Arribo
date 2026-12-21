package main

// railStringInterner deduplicates repeated stop, route, headsign, trip, and
// agency-prefixed station key strings within a single railLegsQueryWithPlatforms
// call. It is strictly query-scoped and never shared across goroutines or requests.
type railStringInterner struct {
	prefix  string
	strings map[string]string
	keys    map[string]string
}

func newRailStringInterner(agency string) railStringInterner {
	return railStringInterner{
		prefix:  agency + ":",
		strings: make(map[string]string, 128),
		keys:    make(map[string]string, 64),
	}
}

func (in *railStringInterner) intern(s string) string {
	if s == "" {
		return ""
	}
	if v, ok := in.strings[s]; ok {
		return v
	}
	in.strings[s] = s
	return s
}

func (in *railStringInterner) internKey(raw string) string {
	if v, ok := in.keys[raw]; ok {
		return v
	}
	v := in.prefix + raw
	in.keys[in.intern(raw)] = v
	return v
}

// appendRailLeg appends l to dst with a growth strategy tuned for 240-byte
// railLeg structs (starting at 64 on first row, doubling up to 16384, and
// hitting the per-day LIMIT 20000 cleanly without Go's 1.25x growslice churn).
func appendRailLeg(dst []railLeg, l railLeg) []railLeg {
	if len(dst) == cap(dst) {
		var newCap int
		switch c := cap(dst); {
		case c == 0:
			newCap = 64
		case c < 16384:
			newCap = c * 2
		case c == 16384:
			newCap = 20000
		default:
			newCap = c + c/2
		}
		grown := make([]railLeg, len(dst), newCap)
		copy(grown, dst)
		dst = grown
	}
	return append(dst, l)
}

// mergeRailLegSlices combines per-agency leg slices into one pre-sized slice
// and clears each byIdx slot after copying so GC can reclaim per-agency slices
// immediately. When only one agency produced legs, ownership is transferred
// directly with zero copies.
func mergeRailLegSlices(byIdx [][]railLeg) []railLeg {
	total := 0
	nonEmpty := 0
	lastIdx := -1
	for i, ls := range byIdx {
		if len(ls) > 0 {
			total += len(ls)
			nonEmpty++
			lastIdx = i
		}
	}
	if total == 0 {
		clear(byIdx)
		return nil
	}
	if nonEmpty == 1 {
		out := byIdx[lastIdx]
		clear(byIdx)
		return out
	}
	out := make([]railLeg, 0, total)
	for i, ls := range byIdx {
		if len(ls) > 0 {
			out = append(out, ls...)
		}
		byIdx[i] = nil
	}
	return out
}
