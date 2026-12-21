package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// compactLiveDelaySample is a pointer-free 32-byte representation of a single
// live delay observation stored inside liveDelayBucket. Using integer dictionary
// IDs for Line and Stop, a deterministic 64-bit hash for TripKey, and scaled
// int16 tenths-of-a-minute for DelayMins eliminates all GC pointers from the
// 660,000-sample backing slices.
type compactLiveDelaySample struct {
	tsMs        int64
	tripHash    uint64
	lineID      uint32
	stopID      uint32
	madridDay   int32
	delayTenths int16
	madridHour  uint8
	hasTrip     uint8
}

// liveDelayStringDict interns repeated per-agency strings (lines or stops) into
// dense uint32 IDs where 0 always represents the empty string "".
type liveDelayStringDict struct {
	idByStr map[string]uint32
	strByID []string
}

func (d *liveDelayStringDict) intern(s string) uint32 {
	if s == "" {
		return 0
	}
	if id, ok := d.idByStr[s]; ok {
		return id
	}
	if len(d.strByID) == 0 {
		d.strByID = []string{""}
	}
	if d.idByStr == nil {
		d.idByStr = make(map[string]uint32, 16)
	}
	cloned := strings.Clone(s)
	id := uint32(len(d.strByID))
	d.strByID = append(d.strByID, cloned)
	d.idByStr[cloned] = id
	return id
}

func (d *liveDelayStringDict) lookup(s string) (uint32, bool) {
	if s == "" {
		return 0, true
	}
	if d.idByStr == nil {
		return 0, false
	}
	id, ok := d.idByStr[s]
	return id, ok
}

func (d *liveDelayStringDict) get(id uint32) string {
	if int(id) < len(d.strByID) {
		return d.strByID[id]
	}
	return ""
}

func (d *liveDelayStringDict) len() int {
	if len(d.strByID) <= 1 {
		return 0
	}
	return len(d.strByID) - 1
}

// hashLiveDelayTripKey computes a deterministic, zero-allocation 64-bit FNV-1a
// hash of a trip key for distinct (day, trip) counting and persistence.
func hashLiveDelayTripKey(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

func formatLiveDelayTripHash(h uint64) string {
	var buf [16]byte
	const hex = "0123456789abcdef"
	for i := 15; i >= 0; i-- {
		buf[i] = hex[h&0xf]
		h >>= 4
	}
	return string(buf[:])
}

func appendLiveDelayTripHashHex(dst []byte, h uint64) []byte {
	const hex = "0123456789abcdef"
	var buf [16]byte
	for i := 15; i >= 0; i-- {
		buf[i] = hex[h&0xf]
		h >>= 4
	}
	return append(dst, buf[:]...)
}

func parseLiveDelayTripHash(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	h, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, false
	}
	return h, true
}

func delaySecToTenths(delaySec int32) int16 {
	return int16(math.Round(float64(delaySec) / 60.0 * 10))
}

func delayMinsToTenths(delayMins float64) int16 {
	return int16(math.Round(delayMins * 10))
}

func delayTenthsToMins(tenths int16) float64 {
	return float64(tenths) / 10.0
}

// firstLiveDelayIndex returns the smallest index i in samples where
// samples[i].tsMs >= cutoff, assuming samples is sorted in ascending tsMs order.
func firstLiveDelayIndex(samples []compactLiveDelaySample, cutoff int64) int {
	return sort.Search(len(samples), func(i int) bool {
		return samples[i].tsMs >= cutoff
	})
}

// pruneLiveDelaySamples keeps samples with tsMs >= cutoffMs, capped at the
// most recent max samples, assuming samples is sorted in ascending tsMs order.
// Returns the original slice when no pruning is needed; otherwise a single
// freshly allocated exact-fit slice.
func pruneLiveDelaySamples(samples []compactLiveDelaySample, cutoffMs int64, max int) []compactLiveDelaySample {
	if max < 0 {
		max = 0
	}
	start := firstLiveDelayIndex(samples, cutoffMs)
	if len(samples)-start > max {
		start = len(samples) - max
	}
	if start == 0 {
		return samples
	}
	kept := make([]compactLiveDelaySample, len(samples)-start)
	copy(kept, samples[start:])
	return kept
}

// shrinkCompactSamples trims excess slice capacity (e.g., from append growth
// during JSON reload) so the steady-state backing array holds no wasted slots.
func shrinkCompactSamples(samples []compactLiveDelaySample) []compactLiveDelaySample {
	if cap(samples) == len(samples) {
		return samples
	}
	if len(samples) == 0 {
		return nil
	}
	exact := make([]compactLiveDelaySample, len(samples))
	copy(exact, samples)
	return exact
}

func (b *liveDelayBucket) compactSampleFromWire(sm liveDelaySample) compactLiveDelaySample {
	line := strings.ToUpper(strings.TrimSpace(sm.Line))
	stop := strings.TrimSpace(sm.Stop)
	var tripHash uint64
	var hasTrip uint8
	if h, ok := parseLiveDelayTripHash(sm.TripHash); ok {
		tripHash = h
		hasTrip = 1
	} else if sm.TripKey != "" {
		tripHash = hashLiveDelayTripKey(sm.TripKey)
		hasTrip = 1
	} else if sm.TripHash != "" {
		tripHash = hashLiveDelayTripKey(sm.TripHash)
		hasTrip = 1
	}
	return compactLiveDelaySample{
		tsMs:        sm.TsMs,
		tripHash:    tripHash,
		lineID:      b.lines.intern(line),
		stopID:      b.stops.intern(stop),
		madridDay:   sm.madridDay,
		delayTenths: delayMinsToTenths(sm.DelayMins),
		madridHour:  sm.madridHour,
		hasTrip:     hasTrip,
	}
}

func (b *liveDelayBucket) materializeSample(sm compactLiveDelaySample) liveDelaySample {
	out := liveDelaySample{
		TsMs:       sm.tsMs,
		Line:       b.lines.get(sm.lineID),
		Stop:       b.stops.get(sm.stopID),
		DelayMins:  delayTenthsToMins(sm.delayTenths),
		madridDay:  sm.madridDay,
		madridHour: sm.madridHour,
	}
	if sm.hasTrip != 0 {
		out.TripHash = formatLiveDelayTripHash(sm.tripHash)
	}
	return out
}

// compactDicts reclaims unreferenced line and stop dictionary entries after
// samples age out and remaps sample IDs in-place.
func (b *liveDelayBucket) compactDicts() {
	if b == nil {
		return
	}
	if len(b.samples) == 0 {
		b.lines = liveDelayStringDict{}
		b.stops = liveDelayStringDict{}
		return
	}
	lineCount := len(b.lines.strByID)
	stopCount := len(b.stops.strByID)
	if lineCount <= 1 && stopCount <= 1 {
		return
	}

	var lineUsed, stopUsed []bool
	if lineCount > 1 {
		lineUsed = make([]bool, lineCount)
	}
	if stopCount > 1 {
		stopUsed = make([]bool, stopCount)
	}
	for i := range b.samples {
		sm := b.samples[i]
		if int(sm.lineID) < len(lineUsed) && sm.lineID != 0 {
			lineUsed[sm.lineID] = true
		}
		if int(sm.stopID) < len(stopUsed) && sm.stopID != 0 {
			stopUsed[sm.stopID] = true
		}
	}

	lineRemap, lineChanged := compactStringDict(&b.lines, lineUsed)
	stopRemap, stopChanged := compactStringDict(&b.stops, stopUsed)
	if !lineChanged && !stopChanged {
		return
	}
	for i := range b.samples {
		if lineChanged {
			if id := b.samples[i].lineID; int(id) < len(lineRemap) {
				b.samples[i].lineID = lineRemap[id]
			} else {
				b.samples[i].lineID = 0
			}
		}
		if stopChanged {
			if id := b.samples[i].stopID; int(id) < len(stopRemap) {
				b.samples[i].stopID = stopRemap[id]
			} else {
				b.samples[i].stopID = 0
			}
		}
	}
}

func compactStringDict(d *liveDelayStringDict, used []bool) ([]uint32, bool) {
	if len(used) <= 1 {
		return nil, false
	}
	kept := 0
	for id := 1; id < len(used); id++ {
		if used[id] {
			kept++
		}
	}
	if kept == len(used)-1 {
		return nil, false
	}
	remap := make([]uint32, len(used))
	if kept == 0 {
		*d = liveDelayStringDict{}
		return remap, true
	}
	newStrs := make([]string, 1, kept+1)
	newStrs[0] = ""
	newMap := make(map[string]uint32, kept)
	for id := 1; id < len(used); id++ {
		if !used[id] {
			continue
		}
		s := d.strByID[id]
		newID := uint32(len(newStrs))
		newStrs = append(newStrs, s)
		newMap[s] = newID
		remap[id] = newID
	}
	d.strByID = newStrs
	d.idByStr = newMap
	return remap, true
}

type liveDelayDiskFile struct {
	Samples map[string][]liveDelaySample `json:"samples"`
	Dropped map[string]int               `json:"dropped,omitempty"`
}

func skipJSONTokenValue(dec *json.Decoder, firstTok json.Token) error {
	delim, ok := firstTok.(json.Delim)
	if !ok {
		return nil
	}
	var closeDelim json.Delim
	switch delim {
	case '{':
		closeDelim = '}'
	case '[':
		closeDelim = ']'
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
	for dec.More() {
		if delim == '{' {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			if _, ok := keyTok.(string); !ok {
				return fmt.Errorf("expected object key, got %T", keyTok)
			}
		}
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if err := skipJSONTokenValue(dec, tok); err != nil {
			return err
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if endTok != closeDelim {
		return fmt.Errorf("expected closing %q, got %v", closeDelim, endTok)
	}
	return nil
}

func decodeLiveDelaySampleArray(dec *json.Decoder, agency string, cutoff int64) (*liveDelayBucket, error) {
	maxMins := float64(liveDelayMaxSecFor(agency)) / 60.0
	minMins := float64(railMinDelaySec) / 60.0
	bkt := &liveDelayBucket{lastSeen: map[string]int64{}}
	for dec.More() {
		var sm liveDelaySample
		if err := dec.Decode(&sm); err != nil {
			return nil, err
		}
		if sm.TsMs < cutoff || sm.DelayMins < minMins || sm.DelayMins > maxMins {
			continue
		}
		line := strings.ToUpper(strings.TrimSpace(sm.Line))
		if line == "" {
			continue
		}
		sm.Line = line
		sm.madridDay, sm.madridHour = madridDayHour(sm.TsMs)
		bkt.samples = append(bkt.samples, bkt.compactSampleFromWire(sm))
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endTok != json.Delim(']') {
		return nil, fmt.Errorf("expected closing ']' for agency %q", agency)
	}
	if !sort.SliceIsSorted(bkt.samples, func(i, j int) bool {
		return bkt.samples[i].tsMs < bkt.samples[j].tsMs
	}) {
		sort.SliceStable(bkt.samples, func(i, j int) bool {
			return bkt.samples[i].tsMs < bkt.samples[j].tsMs
		})
	}
	beforeLen := len(bkt.samples)
	bkt.samples = pruneLiveDelaySamples(bkt.samples, cutoff, liveDelayMaxPerAgency)
	if len(bkt.samples) != beforeLen {
		bkt.compactDicts()
	}
	bkt.samples = shrinkCompactSamples(bkt.samples)
	return bkt, nil
}

func decodeLiveDelayDiskStream(r io.Reader, cutoff int64) (map[string]*liveDelayBucket, map[string]int, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, atomicWriteBufSize))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if tok != json.Delim('{') {
		return nil, nil, fmt.Errorf("expected top-level JSON object")
	}

	var envSamples map[string]*liveDelayBucket
	var legacySamples map[string]*liveDelayBucket
	var droppedMap map[string]int
	hasEnvSamples := false

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, nil, fmt.Errorf("expected string key, got %T", keyTok)
		}
		switch key {
		case "samples":
			valTok, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			if valTok == nil {
				continue
			}
			if valTok == json.Delim('[') {
				bkt, err := decodeLiveDelaySampleArray(dec, key, cutoff)
				if err != nil {
					return nil, nil, err
				}
				if legacySamples == nil {
					legacySamples = map[string]*liveDelayBucket{}
				}
				legacySamples[key] = bkt
				continue
			}
			if valTok != json.Delim('{') {
				return nil, nil, fmt.Errorf("expected object for samples")
			}
			hasEnvSamples = true
			if envSamples == nil {
				envSamples = map[string]*liveDelayBucket{}
			}
			for dec.More() {
				agTok, err := dec.Token()
				if err != nil {
					return nil, nil, err
				}
				agency, ok := agTok.(string)
				if !ok {
					return nil, nil, fmt.Errorf("expected agency key, got %T", agTok)
				}
				arrTok, err := dec.Token()
				if err != nil {
					return nil, nil, err
				}
				if arrTok == nil {
					envSamples[agency] = nil
					continue
				}
				if arrTok != json.Delim('[') {
					return nil, nil, fmt.Errorf("expected array for agency %q", agency)
				}
				bkt, err := decodeLiveDelaySampleArray(dec, agency, cutoff)
				if err != nil {
					return nil, nil, err
				}
				envSamples[agency] = bkt
			}
			endTok, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			if endTok != json.Delim('}') {
				return nil, nil, fmt.Errorf("expected closing '}' for samples")
			}
		case "dropped":
			if err := dec.Decode(&droppedMap); err != nil {
				return nil, nil, err
			}
		default:
			valTok, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			if valTok == nil {
				continue
			}
			if valTok == json.Delim('[') {
				bkt, err := decodeLiveDelaySampleArray(dec, key, cutoff)
				if err != nil {
					return nil, nil, err
				}
				if legacySamples == nil {
					legacySamples = map[string]*liveDelayBucket{}
				}
				legacySamples[key] = bkt
			} else if err := skipJSONTokenValue(dec, valTok); err != nil {
				return nil, nil, err
			}
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if endTok != json.Delim('}') {
		return nil, nil, fmt.Errorf("expected closing '}'")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, fmt.Errorf("unexpected trailing JSON token")
	}

	if hasEnvSamples {
		return envSamples, droppedMap, nil
	}
	return legacySamples, nil, nil
}

type liveDelaySaveItem struct {
	tsMs        int64
	tripHash    uint64
	line        string
	stop        string
	delayTenths int16
	hasTrip     uint8
}

func formatLiveDelaySaveItemJSON(buf *bytes.Buffer, numBuf []byte, sm *liveDelaySaveItem) error {
	buf.WriteString(`{"t":`)
	buf.Write(strconv.AppendInt(numBuf[:0], sm.tsMs, 10))
	buf.WriteString(`,"l":`)
	writeJSONString(buf, sm.line)
	if sm.stop != "" {
		buf.WriteString(`,"s":`)
		writeJSONString(buf, sm.stop)
	}
	if sm.hasTrip != 0 {
		buf.WriteString(`,"kh":"`)
		buf.Write(appendLiveDelayTripHashHex(numBuf[:0], sm.tripHash))
		buf.WriteByte('"')
	}
	buf.WriteString(`,"d":`)
	buf.Write(strconv.AppendFloat(numBuf[:0], delayTenthsToMins(sm.delayTenths), 'g', -1, 64))
	buf.WriteByte('}')
	return nil
}
