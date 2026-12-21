package main

// Streaming JSON load and chunked disk persistence for liveDelaysStore.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
