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
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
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
)

type liveDelaySample struct {
	TsMs       int64   `json:"t"`
	Line       string  `json:"l"`
	Stop       string  `json:"s,omitempty"`
	TripKey    string  `json:"k,omitempty"`
	DelayMins  float64 `json:"d"`
	madridDay  int32   `json:"-"`
	madridHour uint8   `json:"-"`
}

func madridDayHour(tsMs int64) (int32, uint8) {
	mt := time.UnixMilli(tsMs).In(madrid)
	y, m, d := mt.Date()
	return int32(y*10000 + int(m)*100 + d), uint8(mt.Hour())
}

// firstLiveDelayIndex returns the smallest index i in samples where
// samples[i].TsMs >= cutoff, assuming samples is sorted in ascending TsMs order.
func firstLiveDelayIndex(samples []liveDelaySample, cutoff int64) int {
	return sort.Search(len(samples), func(i int) bool {
		return samples[i].TsMs >= cutoff
	})
}

type liveDelayBucket struct {
	samples  []liveDelaySample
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

// pruneLiveDelaySamples keeps samples with TsMs >= cutoffMs, capped at the
// most recent max samples, assuming samples is sorted in ascending TsMs order.
// Returns the original slice when no pruning is needed; otherwise a single
// freshly allocated slice.
func pruneLiveDelaySamples(samples []liveDelaySample, cutoffMs int64, max int) []liveDelaySample {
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
	kept := make([]liveDelaySample, len(samples)-start)
	copy(kept, samples[start:])
	return kept
}

// startLiveDelayStore loads persisted non-SQLite operator delay samples so
// deploys/restarts don't wipe /dades for AMB, TRAM, Sagalés, Girona, Lleida, Reus.
func startLiveDelayStore() func() {
	liveDelaysLive.initPath(liveDelaysFilePath())
	return func() {
		liveDelaysLive.save(true)
	}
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

func decodeLiveDelaySampleArray(dec *json.Decoder, agency string, cutoff int64) ([]liveDelaySample, error) {
	maxMins := float64(liveDelayMaxSecFor(agency)) / 60.0
	minMins := float64(railMinDelaySec) / 60.0
	var out []liveDelaySample
	for dec.More() {
		var sm liveDelaySample
		if err := dec.Decode(&sm); err != nil {
			return nil, err
		}
		if sm.TsMs >= cutoff && sm.Line != "" && sm.DelayMins >= minMins && sm.DelayMins <= maxMins {
			sm.Line = strings.ToUpper(strings.TrimSpace(sm.Line))
			sm.madridDay, sm.madridHour = madridDayHour(sm.TsMs)
			out = append(out, sm)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endTok != json.Delim(']') {
		return nil, fmt.Errorf("expected closing ']' for agency %q", agency)
	}
	return out, nil
}

func decodeLiveDelayDiskStream(r io.Reader, cutoff int64) (map[string][]liveDelaySample, map[string]int, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, atomicWriteBufSize))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if tok != json.Delim('{') {
		return nil, nil, fmt.Errorf("expected top-level JSON object")
	}

	var envSamples map[string][]liveDelaySample
	var legacySamples map[string][]liveDelaySample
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
				list, err := decodeLiveDelaySampleArray(dec, key, cutoff)
				if err != nil {
					return nil, nil, err
				}
				if legacySamples == nil {
					legacySamples = map[string][]liveDelaySample{}
				}
				legacySamples[key] = list
				continue
			}
			if valTok != json.Delim('{') {
				return nil, nil, fmt.Errorf("expected object for samples")
			}
			hasEnvSamples = true
			if envSamples == nil {
				envSamples = map[string][]liveDelaySample{}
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
				list, err := decodeLiveDelaySampleArray(dec, agency, cutoff)
				if err != nil {
					return nil, nil, err
				}
				envSamples[agency] = list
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
				list, err := decodeLiveDelaySampleArray(dec, key, cutoff)
				if err != nil {
					return nil, nil, err
				}
				if legacySamples == nil {
					legacySamples = map[string][]liveDelaySample{}
				}
				legacySamples[key] = list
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
	for agency, list := range loaded {
		bkt := s.byAgency[agency]
		if bkt == nil {
			bkt = &liveDelayBucket{lastSeen: map[string]int64{}}
			s.byAgency[agency] = bkt
		}
		if d := droppedMap[agency]; d > 0 {
			bkt.dropped = d
		}
		if len(bkt.samples) == 0 {
			bkt.samples = list
		} else {
			bkt.samples = append(bkt.samples, list...)
		}
		if !sort.SliceIsSorted(bkt.samples, func(i, j int) bool {
			return bkt.samples[i].TsMs < bkt.samples[j].TsMs
		}) {
			sort.SliceStable(bkt.samples, func(i, j int) bool {
				return bkt.samples[i].TsMs < bkt.samples[j].TsMs
			})
		}
		bkt.samples = pruneLiveDelaySamples(bkt.samples, cutoff, liveDelayMaxPerAgency)
	}
	s.writeSeq++
}

func formatLiveDelaySampleJSON(buf *bytes.Buffer, numBuf []byte, sm *liveDelaySample) error {
	if math.IsNaN(sm.DelayMins) || math.IsInf(sm.DelayMins, 0) {
		return fmt.Errorf("invalid delay value: %v", sm.DelayMins)
	}
	buf.WriteString(`{"t":`)
	buf.Write(strconv.AppendInt(numBuf[:0], sm.TsMs, 10))
	buf.WriteString(`,"l":`)
	writeJSONString(buf, sm.Line)
	if sm.Stop != "" {
		buf.WriteString(`,"s":`)
		writeJSONString(buf, sm.Stop)
	}
	if sm.TripKey != "" {
		buf.WriteString(`,"k":`)
		writeJSONString(buf, sm.TripKey)
	}
	buf.WriteString(`,"d":`)
	buf.Write(strconv.AppendFloat(numBuf[:0], sm.DelayMins, 'g', -1, 64))
	buf.WriteByte('}')
	return nil
}

func (s *liveDelaysStore) copySampleChunk(agency string, scratch []liveDelaySample, minTs int64, skipAtMinTs int) (n int, nextMinTs int64, nextSkip int) {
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
	n = copy(scratch, bkt.samples[start:end])
	if n == 0 {
		return 0, minTs, skipAtMinTs
	}
	lastTs := scratch[n-1].TsMs
	if lastTs == minTs {
		return n, minTs, skipAtMinTs + n
	}
	trailingSame := 1
	for i := n - 2; i >= 0 && scratch[i].TsMs == lastTs; i-- {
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
		scratch := make([]liveDelaySample, liveDelaySaveChunkSize)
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
					if err := formatLiveDelaySampleJSON(&buf, numBuf[:0], &scratch[i]); err != nil {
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
	delayMins := math.Round(float64(delaySec)/60.0*10) / 10
	day, hour := madridDayHour(nowMs)
	sm := liveDelaySample{
		TsMs:       nowMs,
		Line:       lineCode,
		Stop:       strings.TrimSpace(stopName),
		TripKey:    tripKey,
		DelayMins:  delayMins,
		madridDay:  day,
		madridHour: hour,
	}
	if len(b.samples) == 0 || nowMs >= b.samples[len(b.samples)-1].TsMs {
		b.samples = append(b.samples, sm)
	} else {
		idx := sort.Search(len(b.samples), func(i int) bool {
			return b.samples[i].TsMs > nowMs
		})
		b.samples = append(b.samples, liveDelaySample{})
		copy(b.samples[idx+1:], b.samples[idx:])
		b.samples[idx] = sm
	}
	s.dirty = true
	s.writeSeq++
	// Prune expired or overflow samples occasionally.
	if len(b.samples) > liveDelayMaxPerAgency+500 {
		cutoff := nowMs - liveDelayMaxAge.Milliseconds()
		b.samples = pruneLiveDelaySamples(b.samples, cutoff, liveDelayMaxPerAgency)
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
	n      int
	early  int
	onTime int
	late   int
	severe int
	sum    float64
	max    float64
}

type liveDelayAggItem[K comparable] struct {
	key K
	a   *liveDelayAgg
}

func (s *liveDelaysStore) forEachSampleSince(agencyID string, cutoff int64, line string, scratch []liveDelaySample, fn func(*liveDelaySample)) int {
	if s == nil {
		return 0
	}
	normLine := strings.ToUpper(strings.TrimSpace(line))
	s.mu.RLock()
	b := s.byAgency[agencyID]
	if b == nil {
		s.mu.RUnlock()
		return 0
	}
	dropped := b.dropped
	hasSamples := len(b.samples) > 0
	s.mu.RUnlock()

	if (line != "" && normLine == "") || !hasSamples || fn == nil {
		return dropped
	}
	if len(scratch) == 0 {
		scratch = make([]liveDelaySample, liveDelaySaveChunkSize)
	}

	const maxSamplesPerAgency = liveDelayMaxPerAgency + 1000
	minTs := cutoff
	skipAtMinTs := 0
	seen := 0
	for seen < maxSamplesPerAgency {
		n, nextMinTs, nextSkip := s.copySampleChunk(agencyID, scratch, minTs, skipAtMinTs)
		if n == 0 {
			break
		}
		minTs = nextMinTs
		skipAtMinTs = nextSkip
		if remaining := maxSamplesPerAgency - seen; n > remaining {
			n = remaining
		}
		for i := 0; i < n; i++ {
			sm := &scratch[i]
			if normLine != "" && sm.Line != normLine {
				continue
			}
			fn(sm)
		}
		seen += n
	}
	return dropped
}

func addLiveDelayAggValue(a *liveDelayAgg, delayMins, onTimeMax float64) {
	a.n++
	a.sum += delayMins
	if a.n == 1 || delayMins > a.max {
		a.max = delayMins
	}
	switch {
	case delayMins < -1:
		a.early++
	case delayMins <= onTimeMax:
		a.onTime++
	default:
		a.late++
	}
	if delayMins >= liveDelaySevereMins {
		a.severe++
	}
}

func addLiveDelayAgg[K comparable](m map[K]*liveDelayAgg, key K, delayMins, onTimeMax float64) {
	a := m[key]
	if a == nil {
		a = &liveDelayAgg{}
		m[key] = a
	}
	addLiveDelayAggValue(a, delayMins, onTimeMax)
}

func liveDelayPct(part, total float64) any {
	if total <= 0 {
		return nil
	}
	return math.Round(part*1000/total) / 10
}

func sortedLiveDelayAggs[K comparable](m map[K]*liveDelayAgg, minCount int, keyLess func(a, b K) bool) []liveDelayAggItem[K] {
	items := make([]liveDelayAggItem[K], 0, len(m))
	for k, a := range m {
		if a.n >= minCount {
			items = append(items, liveDelayAggItem[K]{key: k, a: a})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		ai := items[i].a.sum / float64(items[i].a.n)
		aj := items[j].a.sum / float64(items[j].a.n)
		if ai != aj {
			return ai > aj
		}
		if keyLess != nil {
			return keyLess(items[i].key, items[j].key)
		}
		return false
	})
	return items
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
		day  int32
		trip string
	}
	var scratch []liveDelaySample
	var tripsSet map[tripDayKey]struct{}
	var out []any

	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}
		if scratch == nil {
			scratch = make([]liveDelaySample, liveDelaySaveChunkSize)
		}
		if tripsSet == nil {
			tripsSet = map[tripDayKey]struct{}{}
		} else {
			clear(tripsSet)
		}

		on := op.OnTimeMaxMins
		var visitCount int
		var sumDelay, maxDelay float64
		var early, onTime, late15, late30, late60, lateOver60 float64
		var firstTs, lastTs int64

		byLine := map[string]*liveDelayAgg{}
		byStop := map[string]*liveDelayAgg{}

		dropped := s.forEachSampleSince(op.ID, cutoff, "", scratch, func(sm *liveDelaySample) {
			day := sm.madridDay
			if day == 0 {
				day, _ = madridDayHour(sm.TsMs)
			}
			tripsSet[tripDayKey{day: day, trip: sm.TripKey}] = struct{}{}
			sumDelay += sm.DelayMins
			if visitCount == 0 || sm.DelayMins > maxDelay {
				maxDelay = sm.DelayMins
			}
			if firstTs == 0 || sm.TsMs < firstTs {
				firstTs = sm.TsMs
			}
			if sm.TsMs > lastTs {
				lastTs = sm.TsMs
			}
			visitCount++
			switch {
			case sm.DelayMins < -1:
				early++
			case sm.DelayMins <= on:
				onTime++
			case sm.DelayMins <= 15:
				late15++
			case sm.DelayMins <= 30:
				late30++
			case sm.DelayMins <= 60:
				late60++
			default:
				lateOver60++
			}
			addLiveDelayAgg(byLine, sm.Line, sm.DelayMins, on)
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, sm.Stop, sm.DelayMins, on)
			}
		})
		visits := float64(visitCount)

		var avgDelayVal, maxDelayVal, firstTsVal, lastTsVal any
		if visits > 0 {
			avgDelayVal = round1(sumDelay / visits)
			maxDelayVal = round1(maxDelay)
			firstTsVal = float64(firstTs)
			lastTsVal = float64(lastTs)
		}

		lItems := sortedLiveDelayAggs(byLine, 1, strLess)
		lineRows := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lineRows = append(lineRows, O(
				"line", it.key, "visits", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
				"onTimePct", liveDelayPct(float64(it.a.onTime), n),
				"cancelled", 0.0,
			))
		}

		sItems := sortedLiveDelayAggs(byStop, 2, strLess)
		if len(sItems) > 10 {
			sItems = sItems[:10]
		}
		stationRows := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			stationRows = append(stationRows, O(
				"station", it.key, "visits", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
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
	cutoff := now.UnixMilli() - int64(hours*3600000)
	var visitCount int
	byStop := map[string]*liveDelayAgg{}
	var byHour [24]liveDelayAgg
	if s != nil && strings.TrimSpace(line) != "" {
		scratch := make([]liveDelaySample, liveDelaySaveChunkSize)
		s.forEachSampleSince(agencyID, cutoff, line, scratch, func(sm *liveDelaySample) {
			visitCount++
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, sm.Stop, sm.DelayMins, on)
			}
			h := sm.madridHour
			if sm.madridDay == 0 {
				_, h = madridDayHour(sm.TsMs)
			}
			addLiveDelayAggValue(&byHour[h], sm.DelayMins, on)
		})
	}

	stationRows := make([]any, 0, len(byStop))
	for nm, a := range byStop {
		n := float64(a.n)
		stationRows = append(stationRows, O(
			"station", nm, "visits", n,
			"avgDelay", round1(a.sum/n), "maxDelay", round1(a.max),
			"onTimePct", liveDelayPct(float64(a.onTime), n),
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
			"avgDelay", round1(a.sum/n),
			"onTimePct", liveDelayPct(float64(a.onTime), n),
		))
	}

	return O(
		"agencyId", agencyID,
		"line", line,
		"hours", hours,
		"visits", float64(visitCount),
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

	var scratch []liveDelaySample
	var out []any
	for _, op := range liveDelayOperators() {
		if !s.operatorActive(op.ID, feeds) {
			continue
		}
		if scratch == nil {
			scratch = make([]liveDelaySample, liveDelaySaveChunkSize)
		}

		on := op.OnTimeMaxMins
		var visitCount int
		var sumDelay, maxDelay, early, onTime, late, severe float64

		byLine := map[string]*liveDelayAgg{}
		type stopKey struct{ line, stop string }
		byStop := map[stopKey]*liveDelayAgg{}
		var byHour [24]liveDelayAgg

		s.forEachSampleSince(op.ID, cutoff, "", scratch, func(sm *liveDelaySample) {
			sumDelay += sm.DelayMins
			if visitCount == 0 || sm.DelayMins > maxDelay {
				maxDelay = sm.DelayMins
			}
			visitCount++
			switch {
			case sm.DelayMins < -1:
				early++
			case sm.DelayMins <= on:
				onTime++
			default:
				late++
			}
			if sm.DelayMins >= liveDelaySevereMins {
				severe++
			}
			addLiveDelayAgg(byLine, sm.Line, sm.DelayMins, on)
			if sm.Stop != "" {
				addLiveDelayAgg(byStop, stopKey{sm.Line, sm.Stop}, sm.DelayMins, on)
			}
			hr := sm.madridHour
			if sm.madridDay == 0 {
				_, hr = madridDayHour(sm.TsMs)
			}
			addLiveDelayAggValue(&byHour[hr], sm.DelayMins, on)
		})
		visits := float64(visitCount)

		var avgVal, maxVal any
		if visits > 0 {
			avgVal = round1(sumDelay / visits)
			maxVal = round1(maxDelay)
		}
		stats := O(
			"agency", op.Name, "agencyId", op.ID, "mode", op.Mode,
			"tier", op.Tier, "onTimeMaxMins", on,
			"totalVisits", visits, "totalSamples", visits,
			"linesCount", float64(len(byLine)),
			"avgDelay", avgVal, "maxDelay", maxVal,
			"onTimePct", liveDelayPct(onTime, visits),
			"earlyPct", liveDelayPct(early, visits),
			"latePct", liveDelayPct(late, visits),
			"severeLatePct", liveDelayPct(severe, visits),
			"cancelled", 0.0,
		)

		lItems := sortedLiveDelayAggs(byLine, 1, nil)
		lines := make([]any, 0, len(lItems))
		for _, it := range lItems {
			n := float64(it.a.n)
			lines = append(lines, O(
				"cancelled", 0.0,
				"lineCode", it.key, "agency", op.ShortName, "agencyId", op.ID,
				"visitCount", n, "sampleCount", n,
				"avgDelay", round1(it.a.sum/n), "maxDelay", round1(it.a.max),
				"onTimePercentage", liveDelayPct(float64(it.a.onTime), n),
				"earlyPercentage", liveDelayPct(float64(it.a.early), n),
				"latePercentage", liveDelayPct(float64(it.a.late), n),
			))
		}

		sItems := sortedLiveDelayAggs(byStop, 2, nil)
		if len(sItems) > railNetworkStops {
			sItems = sItems[:railNetworkStops]
		}
		stops := make([]any, 0, len(sItems))
		for _, it := range sItems {
			n := float64(it.a.n)
			avg := round1(it.a.sum / n)
			sev := liveDelayPct(float64(it.a.severe), n)
			stops = append(stops, O(
				"stopId", it.key.stop, "stopName", it.key.stop, "lineCode", it.key.line,
				"agency", op.ShortName, "agencyId", op.ID,
				"arrivalCount", n, "visitCount", n, "sampleCount", n,
				"avgDelay", avg, "maxDelay", round1(it.a.max), "severeLatePct", sev,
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
				o.Set("avgDelay", round1(a.sum/n))
				o.Set("maxDelay", round1(a.max))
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
	s.mu.RLock()
	b := s.byAgency[agencyID]
	if b == nil {
		s.mu.RUnlock()
		return nil
	}
	start := firstLiveDelayIndex(b.samples, cutoff)
	var n, late, onTime, early float64
	var sum float64
	for _, sm := range b.samples[start:] {
		if sm.Line != normLine {
			continue
		}
		n++
		sum += sm.DelayMins
		switch {
		case sm.DelayMins > onMax:
			late++
		case sm.DelayMins < -1:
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
		"avgDelayMins", round1(sum/n),
		"latePct", math.Round(late/n*1000)/10,
		"onTimePct", math.Round(onTime/n*1000)/10,
		"earlyPct", math.Round(early/n*1000)/10,
	)
}
