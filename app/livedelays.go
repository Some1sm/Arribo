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
	"log"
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
	trip       uint32  // liveDelayTripHash of a row read from the files, which do not keep TripKey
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
	samples  []liveDelaySample // those not in the files yet (livedelayarchive.go)
	lastSeen map[string]int64
	dropped  int
	// The files have every row before archivedTo; firstMs is the oldest one.
	archivedTo, firstMs int64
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

	archiveDir string       // "" until openArchive
	moveMu     sync.RWMutex // held while rows leave the memory for the files
}

var liveDelaysLive = &liveDelaysStore{
	byAgency: map[string]*liveDelayBucket{},
}

// serverDataDir is DATA_DIR, or data/ next to the binary when it is not set (as
// in compose.yaml, which passes it empty).
func serverDataDir() string {
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(appRoot, "data")
}

func liveDelaysFilePath() string { return filepath.Join(serverDataDir(), "live_delays.json") }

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
	for key, list := range loaded {
		agency := strings.TrimSuffix(key, "/2")
		if liveDelayDiskKey(agency) != key {
			continue
		}
		bkt := s.byAgency[agency]
		if bkt == nil {
			bkt = &liveDelayBucket{lastSeen: map[string]int64{}}
			s.byAgency[agency] = bkt
		}
		if d := droppedMap[key]; d > 0 {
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
					writeJSONString(&buf, liveDelayDiskKey(agency))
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
				writeJSONString(&buf, liveDelayDiskKey(agency))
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
	out := []operatorInfo{amb, tbx, tbs, sag, gir, lle, sar, cos, tcc, srb, reu}
	if rubibusEnabled() {
		rub := rubibusOperator
		rub.OnTimeMaxMins = liveDelayOnTimeMax
		out = append(out, rub)
	}
	if monbusEnabled() {
		mon := monbusDelayOperator()
		mon.OnTimeMaxMins = liveDelayOnTimeMax
		out = append(out, mon)
	}
	if tmobEnabled() {
		tmb := tmobDelayOperator()
		tmb.OnTimeMaxMins = liveDelayOnTimeMax
		out = append(out, tmb)
	}
	return out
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

// liveDelayGapMsFor is how often one trip is scored. AMB and TMB each have some 900 trips on
// the road: every 20 minutes keeps a day within liveDelayMaxPerAgency (every 3
// minutes filled it in under four hours, and "24 h" was really those four).
func liveDelayGapMsFor(agencyID string) int64 {
	if agencyID == ambAgencyID || agencyID == tmbAgencyID {
		return 20 * 60 * 1000
	}
	return liveDelayDedupGapMs
}

// due reports whether a trip's next observation would be recorded now.
func (s *liveDelaysStore) due(agencyID, tripKey string, now time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.byAgency[agencyID]
	if b == nil {
		return true
	}
	prev, ok := b.lastSeen[tripKey]
	return !ok || now.UnixMilli()-prev >= liveDelayGapMsFor(agencyID)
}

// discard counts a trip's observation as unusable; the trip is asked again
// only after the usual gap.
func (s *liveDelaysStore) discard(agencyID, tripKey string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.byAgency[agencyID]
	if b == nil {
		b = &liveDelayBucket{lastSeen: map[string]int64{}}
		s.byAgency[agencyID] = b
	}
	b.lastSeen[tripKey] = now.UnixMilli()
	b.dropped++
	s.dirty = true
	s.writeSeq++
}

// liveDelayDiskKey is an operator's name in live_delays.json. AMB's changed
// with the rule of ambDelayCounts: the samples taken before it are no longer
// read, since most of its "late" ones were not delays.
func liveDelayDiskKey(agencyID string) string {
	if agencyID == ambAgencyID {
		return ambAgencyID + "/2"
	}
	return agencyID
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
	if prev, ok := b.lastSeen[tripKey]; ok && nowMs-prev < liveDelayGapMsFor(agencyID) {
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
		staleCut := nowMs - 2*liveDelayGapMsFor(agencyID)
		for k, ts := range b.lastSeen {
			if ts < staleCut {
				delete(b.lastSeen, k)
			}
		}
	}
	needSave := s.path != "" && time.Since(s.lastSave) >= liveDelaySaveEvery
	s.mu.Unlock()
	usualDelays.note(agencyID, lineCode, delayMins, now)
	if needSave && s.saving.CompareAndSwap(false, true) {
		go func() {
			defer s.saving.Store(false)
			recoverRun("LiveDelays:save", func() {
				if err := s.archive(time.Now()); err != nil {
					log.Printf("[LiveDelays] archive: %s", nodeErrMessage(err))
				}
				s.save(false)
				arrivalsLive.Load().save(false)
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
	if agencyID == rubibusAgencyID && rubibusLive.Load() != nil {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.byAgency[agencyID]
	return b != nil && (len(b.samples) > 0 || b.firstMs > 0)
}

func (s *liveDelaysStore) forEachSampleSince(agencyID string, cutoff int64, line string, scratch []liveDelaySample, fn func(*liveDelaySample)) int {
	if s == nil {
		return 0
	}
	normLine := strings.ToUpper(strings.TrimSpace(line))
	s.moveMu.RLock()
	defer s.moveMu.RUnlock()
	s.mu.RLock()
	b := s.byAgency[agencyID]
	if b == nil {
		s.mu.RUnlock()
		return 0
	}
	dropped, archivedTo, dir := b.dropped, b.archivedTo, s.archiveDir
	hasSamples := len(b.samples) > 0
	s.mu.RUnlock()

	if (line != "" && normLine == "") || fn == nil {
		return dropped
	}
	fn = onlyKnowable(agencyID, fn)
	if dir != "" && cutoff < archivedTo {
		eachLiveDelayRow(dir, agencyID, cutoff, archivedTo, normLine, fn)
	}
	if !hasSamples {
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
