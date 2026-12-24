package main

// "Usually 6 min late": how late a line normally runs at this hour of this
// kind of day (weekday, Saturday, Sunday or holiday), for the departure
// boards. It is the median over the days on record of each day's average, so
// one bad day does not make a line look late.
//
// Mataró, Rodalies and FGC have it per stop, worked out from the stop visits
// in SQLite every usualRefresh. The other operators keep only hours or days
// of delays, so theirs is per line, added up as the delays come in and kept in
// DATA_DIR/usual_delays.json (never in SQLite: noHistory).

import (
	"context"
	"encoding/json"
	"errors"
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
	usualMinMins    = 3 // less than this is not worth saying
	usualKeepDays   = 20
	usualForgetDays = 60 // a line and hour not seen for this long goes
	usualMaxKeys    = 60000
	usualSaveEvery  = 30 * time.Minute
	usualRefresh    = 6 * time.Hour
	usualFirstRun   = 2 * time.Minute
	usualDayStartH  = 4 // the night's last buses belong to the day before
)

var usualDayTypes = [3]string{"weekday", "saturday", "sunday"}

// usualMinDays is how many days it takes to say "usually".
var usualMinDays = [3]int{5, 3, 3}

// usualKey is a line's hour of a kind of day.
type usualKey struct {
	agencyID, line string
	dayType, hour  uint8
}

// usualTable is the delays per stop. A place has many hours, so its four texts
// are kept once and the hours hold its number.
type usualTable struct {
	places map[usualPlace]uint32
	mins   map[usualSpot]int8
}

type usualPlace struct{ agencyID, line, stop, dir string }

type usualSpot struct {
	place         uint32
	dayType, hour uint8
}

func newUsualTable() *usualTable {
	return &usualTable{map[usualPlace]uint32{}, map[usualSpot]int8{}}
}

func (t *usualTable) set(p usualPlace, dayType, hour uint8, mins int8) {
	id, ok := t.places[p]
	if !ok {
		id = uint32(len(t.places))
		t.places[p] = id
	}
	t.mins[usualSpot{id, dayType, hour}] = mins
}

func (t *usualTable) of(p usualPlace, dayType, hour uint8) (int, bool) {
	id, ok := t.places[p]
	if !ok {
		return 0, false
	}
	m, found := t.mins[usualSpot{id, dayType, hour}]
	return int(m), found
}

// usualSlot is the day (YYYYMMDD) a moment belongs to, its kind and its hour.
func usualSlot(at time.Time) (day int32, dayType, hour uint8) {
	at = at.In(madrid)
	y, m, d := at.Date()
	noon := time.Date(y, m, d, 12, 0, 0, 0, madrid)
	if at.Hour() < usualDayStartH {
		noon = noon.AddDate(0, 0, -1)
		y, m, d = noon.Date()
	}
	switch {
	case noon.Weekday() == time.Sunday || isHoliday(noon.UnixMilli()):
		dayType = 2
	case noon.Weekday() == time.Saturday:
		dayType = 1
	}
	return int32(y*10000 + int(m)*100 + d), dayType, uint8(at.Hour())
}

func usualStop(name string) string {
	return strings.ToLower(strings.TrimSpace(reStopSuffix.ReplaceAllLiteralString(name, "")))
}

func usualRound(mins float64) int8 {
	return int8(math.Round(max(-120, min(120, mins))))
}

func usualMedian(days []int8, dayType uint8) (int, bool) {
	if len(days) < usualMinDays[dayType] {
		return 0, false
	}
	s := append([]int8(nil), days...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return int(s[(len(s)-1)/2]), true
}

// usualDays adds up the current day's delays and keeps the averages of the
// days before.
type usualDays struct {
	day  int32
	n    int32
	sum  float64
	days []int8 // oldest first
}

func (u *usualDays) add(day int32, mins float64) {
	if day != u.day {
		u.close()
		u.day = day
	}
	u.n++
	u.sum += mins
}

func (u *usualDays) close() {
	if u.n == 0 {
		return
	}
	if len(u.days) >= usualKeepDays {
		u.days = append(u.days[:0], u.days[len(u.days)-usualKeepDays+1:]...)
	}
	u.days = append(u.days, usualRound(u.sum/float64(u.n)))
	u.n, u.sum = 0, 0
}

type usualDelayStore struct {
	perStop atomic.Pointer[usualTable] // the operators in SQLite

	mu       sync.Mutex // guards what follows
	path     string
	lines    map[usualKey]*usualDays
	dirty    bool
	lastSave time.Time
	saveMu   sync.Mutex
}

var usualDelays = &usualDelayStore{lines: map[usualKey]*usualDays{}}

// note adds one delay of an operator that is not in SQLite.
func (s *usualDelayStore) note(agencyID, line string, mins float64, at time.Time) {
	if s == nil || agencyID == "" || line == "" || !(math.Abs(mins) <= 120) {
		return
	}
	day, dayType, hour := usualSlot(at)
	key := usualKey{agencyID: agencyID, line: strings.ToUpper(line), dayType: dayType, hour: hour}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.lines[key]
	if u == nil {
		if len(s.lines) >= usualMaxKeys {
			return
		}
		u = &usualDays{}
		s.lines[key] = u
	}
	u.add(day, mins)
	s.dirty = true
}

// of is how many minutes late a departure usually is; ok only when that is
// known and worth saying.
func (s *usualDelayStore) of(agencyID, line, stop, dir string, at time.Time) (mins int, ok bool) {
	_, dayType, hour := usualSlot(at)
	if usualPerStop(agencyID) {
		table := s.perStop.Load()
		if table == nil {
			return 0, false
		}
		return table.of(usualPlace{agencyID, line, usualStop(stop), dir}, dayType, hour)
	}
	if delayMatches().isUnknown(agencyID, line) {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.lines[usualKey{agencyID: agencyID, line: strings.ToUpper(line), dayType: dayType, hour: hour}]
	if u == nil {
		return 0, false
	}
	m, ok := usualMedian(u.days, dayType)
	return m, ok && m >= usualMinMins
}

func usualPerStop(agencyID string) bool {
	return agencyID == "mataro" || agencyID == "renfe_rodalies" || agencyID == "fgc"
}

// ---- the operators in SQLite ----

// usualDelayTable works out the delays per stop from an operator's visits.
// They do not come in order of time, so each stop's hour of each day is added
// up apart.
func (r *dbReader) usualDelayTable(agencyID string, since float64, into *usualTable) error {
	type slot struct {
		place, day    int32
		dayType, hour uint8
	}
	type total struct {
		n   int32
		sum float32
	}
	var places []usualPlace
	placeOf, kindPlace := map[usualPlace]int32{}, map[int]int32{}
	totals := map[slot]total{}
	at, atHour := slot{}, int64(-1)
	err := r.eachVisit(visitScan{rowScope: rowScope{since: since, until: endOfTime, where: " AND agency_id = ?", args: []any{agencyID}}}, func(v *visitRow) error {
		if v.kind.depot || v.kind.isRealtime.f != 1 {
			return nil
		}
		if h := int64(v.lastTs) / 3600000; h != atHour { // Madrid's hours start with UTC's
			atHour = h
			at.day, at.dayType, at.hour = usualSlot(time.UnixMilli(int64(v.lastTs)))
		}
		id, seen := kindPlace[v.kind.id]
		if !seen {
			p := usualPlace{agencyID, v.kind.lineCode.String, usualStop(v.kind.stopName.String), v.kind.direction.String}
			if id, seen = placeOf[p]; !seen {
				id = int32(len(places))
				placeOf[p] = id
				places = append(places, p)
			}
			kindPlace[v.kind.id] = id
		}
		at.place = id
		t := totals[at]
		totals[at] = total{t.n + 1, t.sum + float32(v.delay)}
		return nil
	})
	if err != nil {
		return err
	}
	days := map[slot][]int8{}
	for k, t := range totals {
		k.day = 0
		days[k] = append(days[k], usualRound(float64(t.sum)/float64(t.n)))
	}
	for k, d := range days {
		if m, ok := usualMedian(d, k.dayType); ok && m >= usualMinMins {
			into.set(places[k.place], k.dayType, k.hour, int8(m))
		}
	}
	return nil
}

func (s *usualDelayStore) refreshPerStop(ctx context.Context, h *HistoryDB) error {
	if !h.ensureOpen() {
		return errors.New("database unavailable")
	}
	started := time.Now()
	table := newUsualTable()
	since := float64(time.UnixMilli(nowMs()).AddDate(0, 0, -30).UnixMilli())
	for _, agencyID := range []string{"mataro", "renfe_rodalies", "fgc"} {
		err := func() error {
			r, err := h.acquireReaderCtx(ctx)
			if err != nil {
				return err
			}
			defer r.close()
			return r.usualDelayTable(agencyID, since, table)
		}()
		if err != nil {
			return err
		}
	}
	s.perStop.Store(table)
	log.Printf("[UsualDelays] %d stops and hours usually late (%d ms)", len(table.mins), time.Since(started).Milliseconds())
	return nil
}

// ---- the file of the others ----

// usualFile keeps "agency|line|day type|hour" as [day, observations, sum,
// average of each day before...].
type usualFile map[string][]float64

func (s *usualDelayStore) load(path string) {
	b, err := os.ReadFile(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.lines, s.dirty, s.lastSave = path, map[usualKey]*usualDays{}, false, time.Now()
	if err != nil {
		return
	}
	var file usualFile
	if err := json.Unmarshal(b, &file); err != nil {
		log.Printf("[UsualDelays] %s cannot be read, starting anew", filepath.Base(path))
		return
	}
	for id, v := range file {
		part := strings.Split(id, "|")
		if len(part) != 4 || len(v) < 3 || len(v) > 3+usualKeepDays {
			continue
		}
		hour, err := strconv.Atoi(part[3])
		dayType := -1
		for i, name := range usualDayTypes {
			if part[2] == name {
				dayType = i
			}
		}
		if err != nil || hour < 0 || hour > 23 || dayType < 0 {
			continue
		}
		u := &usualDays{day: int32(v[0]), n: int32(v[1]), sum: v[2]}
		for _, m := range v[3:] {
			u.days = append(u.days, usualRound(m))
		}
		s.lines[usualKey{agencyID: part[0], line: part[1], dayType: uint8(dayType), hour: uint8(hour)}] = u
	}
}

func (s *usualDelayStore) save() {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if s.path == "" || !s.dirty {
		s.mu.Unlock()
		return
	}
	oldest, _, _ := usualSlot(time.Now().AddDate(0, 0, -usualForgetDays))
	file := make(usualFile, len(s.lines))
	for k, u := range s.lines {
		if u.day < oldest {
			delete(s.lines, k)
			continue
		}
		v := []float64{float64(u.day), float64(u.n), math.Round(u.sum*10) / 10}
		for _, m := range u.days {
			v = append(v, float64(m))
		}
		file[k.agencyID+"|"+k.line+"|"+usualDayTypes[k.dayType]+"|"+strconv.Itoa(int(k.hour))] = v
	}
	s.dirty, s.lastSave = false, time.Now()
	s.mu.Unlock()
	writeJSONAtomicWithRetry(s.path, file, "[UsualDelays]", &s.mu, func() {
		s.dirty, s.lastSave = true, time.Time{}
	})
}

// startUsualDelays reads the file and keeps both parts up to date until stop.
func startUsualDelays(h *HistoryDB) (stop func()) {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = filepath.Join(appRoot, "data")
	}
	usualDelays.load(filepath.Join(dir, "usual_delays.json"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		refresh, save := time.NewTimer(usualFirstRun), time.NewTicker(usualSaveEvery)
		defer refresh.Stop()
		defer save.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-save.C:
				recoverRun("UsualDelays:save", usualDelays.save)
			case <-refresh.C:
				recoverRun("UsualDelays:refresh", func() {
					if err := usualDelays.refreshPerStop(ctx, h); err != nil && ctx.Err() == nil {
						log.Printf("[UsualDelays] %v", err)
					}
				})
				refresh.Reset(usualRefresh)
			}
		}
	}()
	return func() {
		cancel()
		<-done
		usualDelays.save()
	}
}

// ---- the boards ----

// addUsualDelays marks the departures of a board that usually run late.
func addUsualDelays(board *Obj, agencyID, line string, now time.Time) {
	if board == nil {
		return
	}
	stop := jsString(or(field(or(board.Get("stop"), board.Get("targetStop")), "name"), ""))
	for _, list := range []string{"departures", "upcomingDepartures"} {
		deps, _ := board.Get(list).([]any)
		for _, v := range deps {
			d, _ := v.(*Obj)
			if d == nil {
				continue
			}
			away, ok := d.Get("minutesAway").(float64)
			if !ok || !isFinite(away) {
				continue
			}
			code, dir := line, ""
			if agencyID == "mataro" {
				id := reLeadingL.ReplaceAllString(jsString(or(d.Get("lineId"), line)), "")
				code, dir = "L"+id, usualMataroDirection(id, jsString(d.Get("directionId")))
			}
			if m, ok := usualDelays.of(agencyID, code, stop, dir, now.Add(time.Duration(away*float64(time.Minute)))); ok {
				d.Set("usualDelayMins", float64(m))
			}
		}
	}
}

// usualMataroDirection is "0" or "1", as in SQLite: a live arrival may name
// its direction by the operator's path ("11", "12").
func usualMataroDirection(lineID, dir string) string {
	if dir == "0" || dir == "1" {
		return dir
	}
	line := getLineSchedule(lineID, "")
	if key := resolveDirectionKey(line, dir); key != "" {
		for _, index := range []string{"0", "1"} {
			if resolveDirectionKey(line, index) == key {
				return index
			}
		}
	}
	return dir
}

// withUsualDelays is a Mataró board with addUsualDelays done, and the note of a day
// its timetable is not sure of.
func withUsualDelays(board *Obj, line any) *Obj {
	addUsualDelays(board, "mataro", jsString(or(line, "")), time.UnixMilli(nowMs()))
	addMataroDay(board)
	return board
}

// withUsualDelaysEach is withUsualDelays for the boards of several stops.
func withUsualDelaysEach(boards *Obj, line any) *Obj {
	for _, id := range boards.Keys() {
		board, _ := boards.Get(id).(*Obj)
		withUsualDelays(board, line)
	}
	return boards
}
