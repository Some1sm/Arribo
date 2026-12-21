package main

// In-memory rolling delay observatory for live operators whose terms or
// volume keep them out of SQLite history.db (noHistory: true):
//   - AMB Bus Metropolità (GTFS-RT trip_updates)
//   - TRAM Barcelona: Trambaix (T1-T3) & Trambesòs (T4-T6) (GTFS-RT trip_updates)
//   - Sagalés (sagales.com live GPS + stop delays, unofficial)
//
// Each operator is emitted in the exact same JSON schema as Rodalies & FGC
// inside /api/analytics/operators and /api/analytics/operators/line so /dades
// automatically renders scope pills, KPI cards, line drill-downs, worst stops,
// and the Comparison by Operator table without touching SQLite.

import (
	"bytes"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	liveDelayMaxPerAgency  = 60000
	liveDelayMaxAge        = 7 * 24 * time.Hour
	liveDelayDedupGapMs    = 3 * 60 * 1000 // score each trip/bus at most once per 3 min
	liveDelayOnTimeMax     = 3.0           // urban/metropolitan bus & tram standard (<= 3 min)
	liveDelaySevereMins    = 5.0           // urban bus/tram severe delay threshold (>= 5 min)
	liveDelayBottleneckAvg = 3.0           // urban bus/tram stop bottleneck avg threshold
	liveDelaySaveEvery     = 5 * time.Minute
	liveDelaySaveChunkSize = 2048
	liveDelaySevereTenths  = 50 // 5.0 min in tenths
)

type liveDelaySample struct {
	TsMs       int64   `json:"t"`
	Line       string  `json:"l"`
	Stop       string  `json:"s,omitempty"`
	TripKey    string  `json:"k,omitempty"`
	TripHash   string  `json:"kh,omitempty"`
	DelayMins  float64 `json:"d"`
	madridDay  int32   `json:"-"`
	madridHour uint8   `json:"-"`
}

func madridDayHour(tsMs int64) (int32, uint8) {
	mt := time.UnixMilli(tsMs).In(madrid)
	y, m, d := mt.Date()
	return int32(y*10000 + int(m)*100 + d), uint8(mt.Hour())
}

type liveDelayBucket struct {
	samples  []compactLiveDelaySample
	lines    liveDelayStringDict
	stops    liveDelayStringDict
	lastSeen map[string]int64
	dropped  int
}

type liveDelaysStore struct {
	mu       sync.RWMutex
	saveMu   sync.Mutex
	saving   atomic.Bool
	path     string
	dirty    bool
	writeSeq uint64
	lastSave time.Time
	byAgency map[string]*liveDelayBucket
}

var liveDelaysLive = &liveDelaysStore{
	byAgency: map[string]*liveDelayBucket{},
}

func liveDelaysFilePath() string {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dir, "live_delays.json")
}

// startLiveDelayStore loads persisted non-SQLite operator delay samples so
// deploys/restarts don't wipe /dades for AMB, TRAM, Sagalés, Girona, Lleida, Reus.
func startLiveDelayStore() func() {
	liveDelaysLive.initPath(liveDelaysFilePath())
	return func() {
		liveDelaysLive.save(true)
	}
}

func (s *liveDelaysStore) initPath(p string) {
	if s == nil || p == "" {
		return
	}
	s.mu.Lock()
	s.path = p
	s.mu.Unlock()
	f, err := os.Open(p)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-liveDelayMaxAge).UnixMilli()
	loaded, droppedMap, err := decodeLiveDelayDiskStream(f, cutoff)
	_ = f.Close()
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for agency, loadedBkt := range loaded {
		bkt := s.byAgency[agency]
		if bkt == nil {
			if loadedBkt != nil {
				bkt = loadedBkt
			} else {
				bkt = &liveDelayBucket{lastSeen: map[string]int64{}}
			}
			s.byAgency[agency] = bkt
		} else if loadedBkt != nil && len(loadedBkt.samples) > 0 {
			if len(bkt.samples) == 0 {
				bkt.samples = loadedBkt.samples
				bkt.lines = loadedBkt.lines
				bkt.stops = loadedBkt.stops
			} else {
				for _, sm := range loadedBkt.samples {
					sm.lineID = bkt.lines.intern(loadedBkt.lines.get(sm.lineID))
					sm.stopID = bkt.stops.intern(loadedBkt.stops.get(sm.stopID))
					bkt.samples = append(bkt.samples, sm)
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
			}
		}
		if d := droppedMap[agency]; d > 0 {
			bkt.dropped = d
		}
	}
	s.writeSeq++
}

func (s *liveDelaysStore) copySampleChunk(agency string, scratch []liveDelaySaveItem, minTs int64, skipAtMinTs int) (n int, nextMinTs int64, nextSkip int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bkt := s.byAgency[agency]
	if bkt == nil || len(bkt.samples) == 0 {
		return 0, minTs, skipAtMinTs
	}
	start := firstLiveDelayIndex(bkt.samples, minTs) + skipAtMinTs
	if start >= len(bkt.samples) {
		return 0, minTs, skipAtMinTs
	}
	end := start + len(scratch)
	if end > len(bkt.samples) {
		end = len(bkt.samples)
	}
	n = end - start
	if n == 0 {
		return 0, minTs, skipAtMinTs
	}
	for i := 0; i < n; i++ {
		sm := bkt.samples[start+i]
		scratch[i] = liveDelaySaveItem{
			tsMs:        sm.tsMs,
			tripHash:    sm.tripHash,
			line:        bkt.lines.get(sm.lineID),
			stop:        bkt.stops.get(sm.stopID),
			delayTenths: sm.delayTenths,
			hasTrip:     sm.hasTrip,
		}
	}
	lastTs := scratch[n-1].tsMs
	if lastTs == minTs {
		return n, minTs, skipAtMinTs + n
	}
	trailingSame := 1
	for i := n - 2; i >= 0 && scratch[i].tsMs == lastTs; i-- {
		trailingSame++
	}
	return n, lastTs, trailingSame
}

func (s *liveDelaysStore) save(force bool) {
	if s == nil {
		return
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	var p string
	var seq uint64
	var cutoff int64
	var agencies []string
	var dropped map[string]int
	shouldWrite := false
	func() {
		s.mu.RLock()
		defer s.mu.RUnlock()
		if s.path == "" || !s.dirty || (!force && time.Since(s.lastSave) < liveDelaySaveEvery) {
			return
		}
		p = s.path
		seq = s.writeSeq
		cutoff = time.Now().Add(-liveDelayMaxAge).UnixMilli()
		agencies = make([]string, 0, len(s.byAgency))
		for agency, bkt := range s.byAgency {
			agencies = append(agencies, agency)
			if bkt.dropped > 0 {
				if dropped == nil {
					dropped = make(map[string]int, len(s.byAgency))
				}
				dropped[agency] = bkt.dropped
			}
		}
		shouldWrite = true
	}()
	if !shouldWrite {
		return
	}
	sort.Strings(agencies)

	s.mu.Lock()
	if s.writeSeq == seq {
		s.dirty = false
	}
	s.lastSave = time.Now()
	s.mu.Unlock()

	writeStreamAtomicWithRetry(p, func(w io.Writer) error {
		scratch := make([]liveDelaySaveItem, liveDelaySaveChunkSize)
		var buf bytes.Buffer
		buf.Grow(256)
		var numBuf [32]byte

		if _, err := io.WriteString(w, `{"samples":{`); err != nil {
			return err
		}

		firstAgency := true
		const maxEmitPerAgency = liveDelayMaxPerAgency + 1000
		for _, agency := range agencies {
			minTs := cutoff
			skipAtMinTs := 0
			emitted := 0
			openedAgency := false

			for emitted < maxEmitPerAgency {
				n, nextMinTs, nextSkip := s.copySampleChunk(agency, scratch, minTs, skipAtMinTs)
				if n == 0 {
					break
				}
				minTs = nextMinTs
				skipAtMinTs = nextSkip
				if remaining := maxEmitPerAgency - emitted; n > remaining {
					n = remaining
				}

				if !openedAgency {
					buf.Reset()
					if !firstAgency {
						buf.WriteByte(',')
					}
					writeJSONString(&buf, agency)
					buf.WriteString(`:[`)
					if _, err := w.Write(buf.Bytes()); err != nil {
						return err
					}
					firstAgency = false
					openedAgency = true
				}

				for i := 0; i < n; i++ {
					buf.Reset()
					if emitted > 0 {
						buf.WriteByte(',')
					}
					if err := formatLiveDelaySaveItemJSON(&buf, numBuf[:0], &scratch[i]); err != nil {
						return err
					}
					if _, err := w.Write(buf.Bytes()); err != nil {
						return err
					}
					emitted++
				}
			}

			if openedAgency {
				if _, err := io.WriteString(w, `]`); err != nil {
					return err
				}
			}
		}

		if _, err := io.WriteString(w, `}`); err != nil {
			return err
		}

		if len(dropped) > 0 {
			droppedKeys := make([]string, 0, len(dropped))
			for agency := range dropped {
				droppedKeys = append(droppedKeys, agency)
			}
			sort.Strings(droppedKeys)
			if _, err := io.WriteString(w, `,"dropped":{`); err != nil {
				return err
			}
			for i, agency := range droppedKeys {
				buf.Reset()
				if i > 0 {
					buf.WriteByte(',')
				}
				writeJSONString(&buf, agency)
				buf.WriteByte(':')
				buf.Write(strconv.AppendInt(numBuf[:0], int64(dropped[agency]), 10))
				if _, err := w.Write(buf.Bytes()); err != nil {
					return err
				}
			}
			if _, err := io.WriteString(w, `}`); err != nil {
				return err
			}
		}

		_, err := io.WriteString(w, "}\n")
		return err
	}, "[LiveDelays]", &s.mu, func() {
		s.dirty = true
		s.lastSave = time.Time{}
	})
}

func liveDelayOperators() []operatorInfo {
	amb := ambOperator
	amb.OnTimeMaxMins = liveDelayOnTimeMax
	tbx := tramTbxOperator
	tbx.OnTimeMaxMins = liveDelayOnTimeMax
	tbs := tramTbsOperator
	tbs.OnTimeMaxMins = liveDelayOnTimeMax
	sag := sagalesOperator
	sag.OnTimeMaxMins = liveDelayOnTimeMax
	gir := gironaOperator
	gir.OnTimeMaxMins = liveDelayOnTimeMax
	lle := movLleidaOperator
	lle.OnTimeMaxMins = liveDelayOnTimeMax
	sar := movSarfaOperator
	sar.OnTimeMaxMins = liveDelayOnTimeMax
	cos := movCostaOperator
	cos.OnTimeMaxMins = liveDelayOnTimeMax
	tcc := movTccOperator
	tcc.OnTimeMaxMins = liveDelayOnTimeMax
	srb := movSarbusOperator
	srb.OnTimeMaxMins = liveDelayOnTimeMax
	reu := reusOperator
	reu.OnTimeMaxMins = liveDelayOnTimeMax
	return []operatorInfo{amb, tbx, tbs, sag, gir, lle, sar, cos, tcc, srb, reu}
}

func isLiveDelayOperator(agencyID string) (operatorInfo, bool) {
	for _, op := range liveDelayOperators() {
		if op.ID == agencyID {
			return op, true
		}
	}
	return operatorInfo{}, false
}

// liveDelayMaxSecFor caps implausible delays per operator class. Urban/metro
// bus & tram feeds (AMB, TRAM, Girona, Lleida, Reus) occasionally emit stuck
// trips or 1-hour clock/service-day offsets (+60..+75 min); capping urban
// predicted feeds at 45 min prevents feed glitches from hijacking rankings.
func liveDelayMaxSecFor(agencyID string) int {
	if agencyID == sagalesAgencyID {
		return 90 * 60
	}
	return 45 * 60
}

// record adds one live delay observation for agencyID, deduplicating by
// tripKey within liveDelayDedupGapMs and discarding implausible values.
func (s *liveDelaysStore) record(agencyID, lineCode, stopName, tripKey string, delaySec int32, now time.Time) {
	if s == nil || agencyID == "" || lineCode == "" {
		return
	}
	nowMs := now.UnixMilli()
	s.mu.Lock()
	b := s.byAgency[agencyID]
	if b == nil {
		b = &liveDelayBucket{lastSeen: map[string]int64{}}
		s.byAgency[agencyID] = b
	}
	if int(delaySec) < railMinDelaySec || int(delaySec) > liveDelayMaxSecFor(agencyID) {
		b.dropped++
		s.mu.Unlock()
		return
	}
	lineCode = strings.ToUpper(strings.TrimSpace(lineCode))
	if tripKey == "" {
		tripKey = lineCode + "\x00" + stopName
	}
	if prev, ok := b.lastSeen[tripKey]; ok && nowMs-prev < liveDelayDedupGapMs {
		s.mu.Unlock()
		return
	}
	b.lastSeen[tripKey] = nowMs
	day, hour := madridDayHour(nowMs)
	sm := compactLiveDelaySample{
		tsMs:        nowMs,
		tripHash:    hashLiveDelayTripKey(tripKey),
		lineID:      b.lines.intern(lineCode),
		stopID:      b.stops.intern(strings.TrimSpace(stopName)),
		madridDay:   day,
		delayTenths: delaySecToTenths(delaySec),
		madridHour:  hour,
		hasTrip:     1,
	}
	if len(b.samples) == 0 || nowMs >= b.samples[len(b.samples)-1].tsMs {
		b.samples = append(b.samples, sm)
	} else {
		idx := sort.Search(len(b.samples), func(i int) bool {
			return b.samples[i].tsMs > nowMs
		})
		b.samples = append(b.samples, compactLiveDelaySample{})
		copy(b.samples[idx+1:], b.samples[idx:])
		b.samples[idx] = sm
	}
	s.dirty = true
	s.writeSeq++
	// Prune expired or overflow samples occasionally and reclaim unused dict entries.
	if len(b.samples) > liveDelayMaxPerAgency+500 {
		cutoff := nowMs - liveDelayMaxAge.Milliseconds()
		beforeLen := len(b.samples)
		b.samples = pruneLiveDelaySamples(b.samples, cutoff, liveDelayMaxPerAgency)
		if len(b.samples) != beforeLen {
			b.compactDicts()
		}
	}
	if len(b.lastSeen) > 8000 {
		staleCut := nowMs - 2*liveDelayDedupGapMs
		for k, ts := range b.lastSeen {
			if ts < staleCut {
				delete(b.lastSeen, k)
			}
		}
	}
	needSave := s.path != "" && time.Since(s.lastSave) >= liveDelaySaveEvery
	s.mu.Unlock()
	if needSave && s.saving.CompareAndSwap(false, true) {
		go func() {
			defer s.saving.Store(false)
			recoverRun("LiveDelays:save", func() {
				s.save(false)
			})
		}()
	}
}

func (s *liveDelaysStore) operatorActive(agencyID string, feeds map[string]*Obj) bool {
	if feeds != nil && feeds[agencyID] != nil {
		return true
	}
	if agencyID == sagalesAgencyID && sagalesLive.Load() != nil {
		return true
	}
	if agencyID == gironaAgencyID && gironaFleetLive.Load() != nil {
		return true
	}
	if agencyID == movLleidaAgencyID && lleidaFleetLive.Load() != nil {
		return true
	}
	if isMovNapLiveAgency(agencyID) && movNapFleetLive.Load() != nil {
		return true
	}
	if agencyID == reusAgencyID && reusFleetLive.Load() != nil {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if b := s.byAgency[agencyID]; b != nil && len(b.samples) > 0 {
		return true
	}
	return false
}

type liveDelayAgg struct {
	n         int
	early     int
	onTime    int
	late      int
	severe    int
	sumTenths int64
	maxTenths int16
}

type liveDelayAggItem[K comparable] struct {
	key K
	a   liveDelayAgg
}

func (s *liveDelaysStore) samplesSince(agencyID string, cutoff int64, line string) ([]liveDelaySample, int) {
	if s == nil {
		return nil, 0
	}
	normLine := strings.ToUpper(strings.TrimSpace(line))
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.byAgency[agencyID]
	if b == nil {
		return nil, 0
	}
	if line != "" && normLine == "" {
		return nil, b.dropped
	}
	start := firstLiveDelayIndex(b.samples, cutoff)
	window := b.samples[start:]
	if len(window) == 0 {
		return nil, b.dropped
	}
	if line == "" {
		list := make([]liveDelaySample, len(window))
		for i, sm := range window {
			list[i] = b.materializeSample(sm)
		}
		return list, b.dropped
	}
	lineID, ok := b.lines.lookup(normLine)
	if !ok {
		return nil, b.dropped
	}
	list := make([]liveDelaySample, 0, min(len(window), 256))
	for _, sm := range window {
		if sm.lineID == lineID {
			list = append(list, b.materializeSample(sm))
		}
	}
	return list, b.dropped
}

func addLiveDelayAggTenths(a *liveDelayAgg, delayTenths, onTimeMaxTenths int16) {
	a.n++
	a.sumTenths += int64(delayTenths)
	if a.n == 1 || delayTenths > a.maxTenths {
		a.maxTenths = delayTenths
	}
	switch {
	case delayTenths < -10:
		a.early++
	case delayTenths <= onTimeMaxTenths:
		a.onTime++
	default:
		a.late++
	}
	if delayTenths >= liveDelaySevereTenths {
		a.severe++
	}
}

func liveDelayPct(part, total float64) any {
	if total <= 0 {
		return nil
	}
	return math.Round(part*1000/total) / 10
}

func sortLiveDelayAggItems[K comparable](items []liveDelayAggItem[K], keyLess func(a, b K) bool) {
	sort.Slice(items, func(i, j int) bool {
		ai := float64(items[i].a.sumTenths) / float64(items[i].a.n)
		aj := float64(items[j].a.sumTenths) / float64(items[j].a.n)
		if ai != aj {
			return ai > aj
		}
		if keyLess != nil {
			return keyLess(items[i].key, items[j].key)
		}
		return false
	})
}

func ensureAggSlice(buf []liveDelayAgg, size int) []liveDelayAgg {
	if cap(buf) < size {
		return make([]liveDelayAgg, size)
	}
	buf = buf[:size]
	clear(buf)
	return buf
}

// operatorReports builds /api/analytics/operators entries for every active
// in-memory live-delay operator (AMB, TRAM Trambaix/Trambesòs, Sagalés).
func (s *liveDelaysStore) operatorReports(hours float64, feeds map[string]*Obj, now time.Time) []any {
	if s == nil {
		return nil
	}
	cutoff := now.UnixMilli() - int64(hours*3600000)
	strLess := func(a, b string) bool { return a < b }
	type tripDayKey struct {
		day      int32
		tripHash uint64
	}
	tripsSet := make(map[tripDayKey]struct{}, 1024)
	var byLineBuf []liveDelayAgg
	var byStopBuf []liveDelayAgg
	var out []any

	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}

		on := op.OnTimeMaxMins
		onTenths := delayMinsToTenths(on)
		clear(tripsSet)

		var visitsCount, dropped int
		var sumTenths int64
		var maxTenths int16
		var early, onTime, late15, late30, late60, lateOver60 float64
		var firstTs, lastTs int64
		var lItems []liveDelayAggItem[string]
		var sItems []liveDelayAggItem[string]

		s.mu.RLock()
		if b := s.byAgency[op.ID]; b != nil {
			dropped = b.dropped
			start := firstLiveDelayIndex(b.samples, cutoff)
			window := b.samples[start:]
			visitsCount = len(window)
			if visitsCount > 0 {
				byLineBuf = ensureAggSlice(byLineBuf, len(b.lines.strByID))
				byStopBuf = ensureAggSlice(byStopBuf, len(b.stops.strByID))
				for i, sm := range window {
					day := sm.madridDay
					if day == 0 {
						day, _ = madridDayHour(sm.tsMs)
					}
					tripsSet[tripDayKey{day: day, tripHash: sm.tripHash}] = struct{}{}
					dt := sm.delayTenths
					sumTenths += int64(dt)
					if i == 0 || dt > maxTenths {
						maxTenths = dt
					}
					if firstTs == 0 || sm.tsMs < firstTs {
						firstTs = sm.tsMs
					}
					if sm.tsMs > lastTs {
						lastTs = sm.tsMs
					}
					switch {
					case dt < -10:
						early++
					case dt <= onTenths:
						onTime++
					case dt <= 150:
						late15++
					case dt <= 300:
						late30++
					case dt <= 600:
						late60++
					default:
						lateOver60++
					}
					if int(sm.lineID) < len(byLineBuf) {
						addLiveDelayAggTenths(&byLineBuf[sm.lineID], dt, onTenths)
					}
					if sm.stopID != 0 && int(sm.stopID) < len(byStopBuf) {
						addLiveDelayAggTenths(&byStopBuf[sm.stopID], dt, onTenths)
					}
				}
				for id := 0; id < len(byLineBuf); id++ {
					if byLineBuf[id].n >= 1 {
						lItems = append(lItems, liveDelayAggItem[string]{key: b.lines.get(uint32(id)), a: byLineBuf[id]})
					}
				}
				for id := 1; id < len(byStopBuf); id++ {
					if byStopBuf[id].n >= 2 {
						sItems = append(sItems, liveDelayAggItem[string]{key: b.stops.get(uint32(id)), a: byStopBuf[id]})
					}
				}
			}
		}
		s.mu.RUnlock()

		visits := float64(visitsCount)
		var avgDelayVal, maxDelayVal, firstTsVal, lastTsVal any
		if visits > 0 {
			avgDelayVal = round1(float64(sumTenths) / (10.0 * visits))
			maxDelayVal = round1(delayTenthsToMins(maxTenths))
			firstTsVal = float64(firstTs)
			lastTsVal = float64(lastTs)
		}

		sortLiveDelayAggItems(lItems, strLess)
		lineRows := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lineRows = append(lineRows, O(
				"line", it.key, "visits", n,
				"avgDelay", round1(float64(it.a.sumTenths)/(10.0*n)), "maxDelay", round1(delayTenthsToMins(it.a.maxTenths)),
				"onTimePct", liveDelayPct(float64(it.a.onTime), n),
				"cancelled", 0.0,
			))
		}

		sortLiveDelayAggItems(sItems, strLess)
		if len(sItems) > 10 {
			sItems = sItems[:10]
		}
		stationRows := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			stationRows = append(stationRows, O(
				"station", it.key, "visits", n,
				"avgDelay", round1(float64(it.a.sumTenths)/(10.0*n)), "maxDelay", round1(delayTenthsToMins(it.a.maxTenths)),
			))
		}

		var feed any
		if feeds != nil && feeds[op.ID] != nil {
			feed = feeds[op.ID]
		} else if op.ID == sagalesAgencyID {
			if sp := sagalesLive.Load(); sp != nil {
				sp.mu.RLock()
				nVeh := 0
				for _, list := range sp.buses {
					nVeh += len(list)
				}
				age := 0.0
				if !sp.lastPoll.IsZero() {
					age = math.Round(now.Sub(sp.lastPoll).Seconds())
				}
				lerr := sp.lastErr
				sp.mu.RUnlock()
				feed = O(
					"live", true,
					"implausibleDropped", float64(dropped),
					"visitsClosed", visits,
					"vehiclesNow", float64(nVeh),
					"fetchAgeSec", age,
					"vehiclesError", strOrNil(lerr),
					"tripUpdatesError", nil,
				)
			}
		}

		out = append(out, O(
			"id", op.ID, "name", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"onTimeMaxMins", on,
			"source", op.Source,
			"tier", op.Tier, "method", op.Method,
			"hasHistory", false,
			"visits", visits, "trips", float64(len(tripsSet)),
			"cancelled", 0.0,
			"avgDelay", avgDelayVal, "maxDelay", maxDelayVal,
			"onTimePct", liveDelayPct(onTime, visits), "earlyPct", liveDelayPct(early, visits),
			"buckets", O(
				"early", early, "onTime", onTime,
				"late15", late15, "late30", late30,
				"late60", late60, "lateOver60", lateOver60,
			),
			"firstTs", firstTsVal, "lastTs", lastTsVal,
			"lines", lineRows, "worstStations", stationRows,
			"feed", feed,
		))
	}
	return out
}

// lineReport builds /api/analytics/operators/line for an in-memory live-delay
// operator (AMB, TRAM Trambaix/Trambesòs, Sagalés).
func (s *liveDelaysStore) lineReport(agencyID, line string, hours float64, now time.Time) *Obj {
	op, ok := isLiveDelayOperator(agencyID)
	on := liveDelayOnTimeMax
	if ok {
		on = op.OnTimeMaxMins
	}
	onTenths := delayMinsToTenths(on)
	cutoff := now.UnixMilli() - int64(hours*3600000)
	normLine := strings.ToUpper(strings.TrimSpace(line))

	var visits int
	var byHour [24]liveDelayAgg
	var stopItems []liveDelayAggItem[string]

	if s != nil && line != "" && normLine != "" {
		s.mu.RLock()
		if b := s.byAgency[agencyID]; b != nil {
			if lineID, found := b.lines.lookup(normLine); found {
				start := firstLiveDelayIndex(b.samples, cutoff)
				window := b.samples[start:]
				if len(window) > 0 {
					byStop := make([]liveDelayAgg, len(b.stops.strByID))
					for _, sm := range window {
						if sm.lineID != lineID {
							continue
						}
						visits++
						if sm.stopID != 0 && int(sm.stopID) < len(byStop) {
							addLiveDelayAggTenths(&byStop[sm.stopID], sm.delayTenths, onTenths)
						}
						h := sm.madridHour
						if sm.madridDay == 0 {
							_, h = madridDayHour(sm.tsMs)
						}
						addLiveDelayAggTenths(&byHour[h], sm.delayTenths, onTenths)
					}
					for id := 1; id < len(byStop); id++ {
						if byStop[id].n > 0 {
							stopItems = append(stopItems, liveDelayAggItem[string]{key: b.stops.get(uint32(id)), a: byStop[id]})
						}
					}
				}
			}
		}
		s.mu.RUnlock()
	}

	stationRows := make([]any, 0, len(stopItems))
	for _, it := range stopItems {
		n := float64(it.a.n)
		stationRows = append(stationRows, O(
			"station", it.key, "visits", n,
			"avgDelay", round1(float64(it.a.sumTenths)/(10.0*n)), "maxDelay", round1(delayTenthsToMins(it.a.maxTenths)),
			"onTimePct", liveDelayPct(float64(it.a.onTime), n),
		))
	}
	sort.Slice(stationRows, func(i, j int) bool {
		return stationRows[i].(*Obj).Str("station") < stationRows[j].(*Obj).Str("station")
	})
	hourRows := make([]any, 0, 24)
	for h := 0; h < 24; h++ {
		a := &byHour[h]
		if a.n == 0 {
			continue
		}
		n := float64(a.n)
		hourRows = append(hourRows, O(
			"hour", pad2(h), "visits", n,
			"avgDelay", round1(float64(a.sumTenths)/(10.0*n)),
			"onTimePct", liveDelayPct(float64(a.onTime), n),
		))
	}

	return O(
		"agencyId", agencyID,
		"line", line,
		"hours", hours,
		"visits", float64(visits),
		"onTimeMaxMins", on,
		"stations", stationRows,
		"byHour", hourRows,
	)
}

// networkReports builds /api/analytics/network operator blocks for AMB, TRAM
// (Trambaix + Trambesòs), and Sagalés so they appear in the /dades Comparison
// by Operator table, combined tables, and individual operator views.
func (s *liveDelaysStore) networkReports(hours float64, feeds map[string]*Obj, now time.Time) []any {
	if s == nil {
		return nil
	}
	cutoff := now.UnixMilli() - int64(hours*3600000)

	type stopLineIDKey struct{ lineID, stopID uint32 }
	type stopKey struct{ line, stop string }
	type stopLineAgg struct {
		key stopLineIDKey
		a   liveDelayAgg
	}
	var byLineBuf []liveDelayAgg
	stopIdx := make(map[stopLineIDKey]int, 256)
	var stopAggs []stopLineAgg
	var out []any

	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}

		on := op.OnTimeMaxMins
		onTenths := delayMinsToTenths(on)
		clear(stopIdx)
		stopAggs = stopAggs[:0]

		var visitsCount int
		var sumTenths int64
		var maxTenths int16
		var early, onTime, late, severe float64
		var byHour [24]liveDelayAgg
		var lItems []liveDelayAggItem[string]
		var sItems []liveDelayAggItem[stopKey]

		s.mu.RLock()
		if b := s.byAgency[op.ID]; b != nil {
			start := firstLiveDelayIndex(b.samples, cutoff)
			window := b.samples[start:]
			visitsCount = len(window)
			if visitsCount > 0 {
				byLineBuf = ensureAggSlice(byLineBuf, len(b.lines.strByID))
				for i, sm := range window {
					dt := sm.delayTenths
					sumTenths += int64(dt)
					if i == 0 || dt > maxTenths {
						maxTenths = dt
					}
					switch {
					case dt < -10:
						early++
					case dt <= onTenths:
						onTime++
					default:
						late++
					}
					if dt >= liveDelaySevereTenths {
						severe++
					}
					if int(sm.lineID) < len(byLineBuf) {
						addLiveDelayAggTenths(&byLineBuf[sm.lineID], dt, onTenths)
					}
					if sm.stopID != 0 {
						k := stopLineIDKey{sm.lineID, sm.stopID}
						idx, ok := stopIdx[k]
						if !ok {
							idx = len(stopAggs)
							stopIdx[k] = idx
							stopAggs = append(stopAggs, stopLineAgg{key: k})
						}
						addLiveDelayAggTenths(&stopAggs[idx].a, dt, onTenths)
					}
					hr := sm.madridHour
					if sm.madridDay == 0 {
						_, hr = madridDayHour(sm.tsMs)
					}
					addLiveDelayAggTenths(&byHour[hr], dt, onTenths)
				}
				for id := 0; id < len(byLineBuf); id++ {
					if byLineBuf[id].n >= 1 {
						lItems = append(lItems, liveDelayAggItem[string]{key: b.lines.get(uint32(id)), a: byLineBuf[id]})
					}
				}
				for i := range stopAggs {
					if stopAggs[i].a.n >= 2 {
						k := stopAggs[i].key
						sItems = append(sItems, liveDelayAggItem[stopKey]{
							key: stopKey{line: b.lines.get(k.lineID), stop: b.stops.get(k.stopID)},
							a:   stopAggs[i].a,
						})
					}
				}
			}
		}
		s.mu.RUnlock()

		visits := float64(visitsCount)
		var avgVal, maxVal any
		if visits > 0 {
			avgVal = round1(float64(sumTenths) / (10.0 * visits))
			maxVal = round1(delayTenthsToMins(maxTenths))
		}
		stats := O(
			"agency", op.Name, "agencyId", op.ID, "mode", op.Mode,
			"tier", op.Tier, "onTimeMaxMins", on,
			"totalVisits", visits, "totalSamples", visits,
			"linesCount", float64(len(lItems)),
			"avgDelay", avgVal, "maxDelay", maxVal,
			"onTimePct", liveDelayPct(onTime, visits),
			"earlyPct", liveDelayPct(early, visits),
			"latePct", liveDelayPct(late, visits),
			"severeLatePct", liveDelayPct(severe, visits),
			"cancelled", 0.0,
		)

		sortLiveDelayAggItems(lItems, nil)
		lines := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lines = append(lines, O(
				"cancelled", 0.0,
				"lineCode", it.key, "agency", op.ShortName, "agencyId", op.ID,
				"visitCount", n, "sampleCount", n,
				"avgDelay", round1(float64(it.a.sumTenths)/(10.0*n)), "maxDelay", round1(delayTenthsToMins(it.a.maxTenths)),
				"onTimePercentage", liveDelayPct(float64(it.a.onTime), n),
				"earlyPercentage", liveDelayPct(float64(it.a.early), n),
				"latePercentage", liveDelayPct(float64(it.a.late), n),
			))
		}

		sortLiveDelayAggItems(sItems, nil)
		if len(sItems) > railNetworkStops {
			sItems = sItems[:railNetworkStops]
		}
		stops := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			avg := round1(float64(it.a.sumTenths) / (10.0 * n))
			sev := liveDelayPct(float64(it.a.severe), n)
			stops = append(stops, O(
				"stopId", it.key.stop, "stopName", it.key.stop, "lineCode", it.key.line,
				"agency", op.ShortName, "agencyId", op.ID,
				"arrivalCount", n, "visitCount", n, "sampleCount", n,
				"avgDelay", avg, "maxDelay", round1(delayTenthsToMins(it.a.maxTenths)), "severeLatePct", sev,
				"isBottleneck", avg >= liveDelayBottleneckAvg || jsNumber(sev) >= railBottleneckSevere,
			))
		}

		hours24 := make([]any, 0, 24)
		for hr := 0; hr < 24; hr++ {
			hh := padStart(numToString(float64(hr)), 2, "0")
			next := padStart(numToString(float64((hr+1)%24)), 2, "0")
			o := O("hour", hh, "timeWindow", hh+":00 - "+next+":00", "visitCount", 0.0, "sampleCount", 0.0,
				"avgDelay", nil, "maxDelay", nil, "onTimePercentage", nil, "earlyPercentage", nil,
				"latePercentage", nil, "severeLatePercentage", nil)
			if a := &byHour[hr]; a.n > 0 {
				n := float64(a.n)
				o.Set("visitCount", n)
				o.Set("sampleCount", n)
				o.Set("avgDelay", round1(float64(a.sumTenths)/(10.0*n)))
				o.Set("maxDelay", round1(delayTenthsToMins(a.maxTenths)))
				o.Set("onTimePercentage", liveDelayPct(float64(a.onTime), n))
				o.Set("earlyPercentage", liveDelayPct(float64(a.early), n))
				o.Set("latePercentage", liveDelayPct(float64(a.late), n))
				o.Set("severeLatePercentage", liveDelayPct(float64(a.severe), n))
			}
			hours24 = append(hours24, o)
		}

		out = append(out, O(
			"agencyId", op.ID, "agency", op.Name, "shortName", op.ShortName, "mode", op.Mode,
			"tier", op.Tier, "method", op.Method,
			"onTimeMaxMins", on, "severeLateMins", float64(liveDelaySevereMins),
			"bottleneckRule", O("avgDelayMins", float64(liveDelayBottleneckAvg), "severeLatePct", float64(railBottleneckSevere)),
			"agencyStats", stats,
			"rankingMostDelayed", lines,
			"allStopDelays", stops,
			"hourlyDelays", hours24,
			"delayMeasurementComparison", nil,
			"gpsGaps", nil,
			"feed", feedOrNil(feeds, op.ID),
			"staleAfterSec", trainStaleAfter(op.ID),
			"scheduledHours", nil,
		))
	}
	return out
}

// lineStats24h returns the 24h reliability header summary for a single line
// tracked in liveDelaysStore (matching /api/line/:id/stats schema).
func (s *liveDelaysStore) lineStats24h(agencyID, lineCode string, now time.Time) *Obj {
	if s == nil || agencyID == "" || lineCode == "" {
		return nil
	}
	normLine := strings.ToUpper(strings.TrimSpace(lineCode))
	if normLine == "" {
		return nil
	}
	cutoff := now.Add(-24 * time.Hour).UnixMilli()
	onMax := liveDelayOnTimeMax
	if opInfo, ok := isLiveDelayOperator(agencyID); ok && opInfo.OnTimeMaxMins > 0 {
		onMax = opInfo.OnTimeMaxMins
	}
	onTenths := delayMinsToTenths(onMax)
	s.mu.RLock()
	b := s.byAgency[agencyID]
	if b == nil {
		s.mu.RUnlock()
		return nil
	}
	lineID, found := b.lines.lookup(normLine)
	if !found {
		s.mu.RUnlock()
		return nil
	}
	start := firstLiveDelayIndex(b.samples, cutoff)
	var n, late, onTime, early float64
	var sumTenths int64
	for _, sm := range b.samples[start:] {
		if sm.lineID != lineID {
			continue
		}
		n++
		dt := sm.delayTenths
		sumTenths += int64(dt)
		switch {
		case dt > onTenths:
			late++
		case dt < -10:
			early++
		default:
			onTime++
		}
	}
	s.mu.RUnlock()
	if n == 0 {
		return nil
	}
	return O(
		"totalVisits", n,
		"totalSamples", n,
		"avgDelayMins", round1(float64(sumTenths)/(10.0*n)),
		"latePct", math.Round(late/n*1000)/10,
		"onTimePct", math.Round(onTime/n*1000)/10,
		"earlyPct", math.Round(early/n*1000)/10,
	)
}
