package main

// The runs added up by busspeeds.go, and their file. Five weeks of them are up
// to busSpeedMaxSections rows, so a row holds numbers in place of its texts.

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type busSumKey struct{ line, from, to, week uint32 } // indexes of lines and texts

type busSum struct {
	metres, schedSec, realSec float64
	runs, held                int32
}

func (v busSum) speed() speedSum {
	return speedSum{Runs: int(v.runs), Held: int(v.held), Metres: v.metres, SchedSec: v.schedSec, RealSec: v.realSec}
}

type busSumLine struct {
	agencyID, line string
	dir            int
}

// busSums is read and written under the store's lock. texts and lines only
// grow, so a slice of them taken under the lock stays right without it.
type busSums struct {
	m       map[busSumKey]busSum
	texts   []string
	textIDs map[string]uint32
	lines   []busSumLine
	lineIDs map[busSumLine]uint32
}

func newBusSums() busSums {
	return busSums{m: map[busSumKey]busSum{}, textIDs: map[string]uint32{}, lineIDs: map[busSumLine]uint32{}}
}

// find looks a section up without keeping any of its texts.
func (b *busSums) find(k speedKey) (busSumKey, bool) {
	line, ok1 := b.lineIDs[busSumLine{k.AgencyID, k.Line, k.Dir}]
	from, ok2 := b.textIDs[k.From]
	to, ok3 := b.textIDs[k.To]
	week, ok4 := b.textIDs[k.Date]
	key := busSumKey{line, from, to, week}
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return key, false
	}
	_, ok := b.m[key]
	return key, ok
}

func (b *busSums) text(s string) uint32 {
	id, ok := b.textIDs[s]
	if !ok {
		s = strings.Clone(s) // not the whole answer or file it was cut from
		id = uint32(len(b.texts))
		b.texts, b.textIDs[s] = append(b.texts, s), id
	}
	return id
}

func (b *busSums) key(k speedKey) busSumKey {
	l := busSumLine{k.AgencyID, k.Line, k.Dir}
	id, ok := b.lineIDs[l]
	if !ok {
		l.agencyID, l.line = strings.Clone(l.agencyID), strings.Clone(l.line)
		id = uint32(len(b.lines))
		b.lines, b.lineIDs[l] = append(b.lines, l), id
	}
	return busSumKey{id, b.text(k.From), b.text(k.To), b.text(k.Date)}
}

func (b *busSums) set(k speedKey, v speedSum) {
	b.m[b.key(k)] = busSum{v.Metres, v.SchedSec, v.RealSec, int32(v.Runs), int32(v.Held)}
}

// add adds to a section, or starts it while there are fewer than limit.
func (b *busSums) add(k speedKey, v speedSum, limit int) bool {
	key, ok := b.find(k)
	if !ok {
		if len(b.m) >= limit {
			return false
		}
		key = b.key(k)
	}
	cur := b.m[key].speed()
	cur.add(v)
	b.m[key] = busSum{cur.Metres, cur.SchedSec, cur.RealSec, int32(cur.Runs), int32(cur.Held)}
	return true
}

// ---- the file ----

// busSpeedFile keeps the sections by "agency|line|direction|week"; a section
// is [from, to, runs, held, metres, scheduled s, real s].
type busSpeedFile map[string][][7]any

func (s *busSpeedStore) load() {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file busSpeedFile
	if err := json.Unmarshal(b, &file); err != nil {
		log.Printf("[Speeds] %s cannot be read, starting anew", filepath.Base(s.path))
		return
	}
	oldest := oldestSpeedWeek(time.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, rows := range file {
		part := strings.Split(id, "|")
		if len(part) != 4 || part[3] < oldest {
			continue
		}
		dir, err := strconv.Atoi(part[2])
		if err != nil {
			continue
		}
		for _, r := range rows {
			from, ok1 := r[0].(string)
			to, ok2 := r[1].(string)
			var n [5]float64
			ok := ok1 && ok2
			for i := range n {
				v, isNum := r[i+2].(float64)
				n[i], ok = v, ok && isNum
			}
			if ok {
				s.sums.set(speedKey{AgencyID: part[0], Line: part[1], Dir: dir, Date: part[3], From: from, To: to},
					speedSum{Runs: int(n[0]), Held: int(n[1]), Metres: n[2], SchedSec: n[3], RealSec: n[4]})
			}
		}
	}
}

func (s *busSpeedStore) save(force bool) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if s.path == "" || !s.dirty || (!force && time.Since(s.lastSave) < busSpeedSaveEvery) {
		s.mu.Unlock()
		return
	}
	oldest := oldestSpeedWeek(time.Now())
	file := busSpeedFile{}
	for k, v := range s.sums.m {
		week := s.sums.texts[k.week]
		if week < oldest {
			delete(s.sums.m, k)
			continue
		}
		l := s.sums.lines[k.line]
		id := l.agencyID + "|" + l.line + "|" + strconv.Itoa(l.dir) + "|" + week
		file[id] = append(file[id], [7]any{s.sums.texts[k.from], s.sums.texts[k.to], v.runs, v.held, math.Round(v.metres), math.Round(v.schedSec), math.Round(v.realSec)})
	}
	s.dirty, s.lastSave = false, time.Now()
	s.mu.Unlock()
	writeJSONAtomicWithRetry(s.path, file, "[Speeds]", &s.mu, func() {
		s.dirty, s.lastSave = true, time.Time{}
	})
}
