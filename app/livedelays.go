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
	"math"
	"os"
	"path/filepath"
	"sort"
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
