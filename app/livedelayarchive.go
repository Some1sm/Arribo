package main

// The week of delays of the live-only operators (livedelays.go), on disk.
//
// live_delays.json holds the rows since the last full hour. Each hour they are
// appended to one small file per operator and UTC day,
// live_delays/<operator>/<yyyymmdd>.rows, and leave the memory: nothing is ever
// rewritten, and a report reads only the days it is about. Files older than
// liveDelayKeepDays are deleted. The rows stay out of transit_history.db, as the
// terms of the TRAM ask.
//
// A file is a sequence of blocks:
//
//	magic, payload length, CRC-32C of the payload   3 x uint32
//	through, first, last                            3 x int64 (unix ms)
//	CRC-32C of the 36 bytes before                  uint32
//	payload: names (uvarint count, then uvarint length + text each)
//	         rows  (14 bytes each: ms of the day uint32, line uint16, stop
//	                uint16, trip uint32, delay in tenths of a minute int16)
//
// "through" says that every row before it is in the files: rows of the JSON
// file that are older were already moved when the server stopped halfway.
//
// A damaged block costs its own rows: reading goes on at the next one.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	liveDelayDayMs      = 24 * 3600 * 1000
	liveDelayHourMs     = 3600 * 1000
	liveDelayBlockMagic = 0x31444c41 // "ALD1"
	liveDelayBlockHead  = 40
	liveDelayRowSize    = 14
	liveDelayBlockRows  = 16000
	// The day before the longest period stays too, so that "since when" can
	// tell a week that is complete from one that began in the middle.
	liveDelayKeepDays = 8
	// Rows wait this long after the hour, for the ones being recorded.
	liveDelayArchiveLag = 2 * time.Minute

	liveDelayArchiveSuffix = ".rows"
	liveDelayBeforeArchive = ".before-archive.json"
)

var liveDelayCRC = crc32.MakeTable(crc32.Castagnoli)

// liveDelayTripHash stands for a trip in the files: only how many different
// trips there were is ever asked. Never 0.
func liveDelayTripHash(key string) uint32 {
	h := uint32(2166136261) // FNV-1a; hash/fnv would allocate for every row
	for i := range len(key) {
		h = (h ^ uint32(key[i])) * 16777619
	}
	return max(h, 1)
}

func (sm *liveDelaySample) tripID() uint32 {
	if sm.trip != 0 {
		return sm.trip
	}
	return liveDelayTripHash(sm.TripKey)
}

type liveDelayBlockInfo struct {
	size                 int // of the payload
	crc                  uint32
	through, first, last int64
}

func liveDelayArchiveFile(dir, agency string, tsMs int64) string {
	return filepath.Join(dir, agency, time.UnixMilli(tsMs).UTC().Format("20060102")+liveDelayArchiveSuffix)
}

// appendLiveDelayBlock encodes up to liveDelayBlockRows rows of one UTC day, in
// time order.
func appendLiveDelayBlock(dst []byte, rows []liveDelaySample, through int64) []byte {
	names := []string{""}
	index := map[string]uint16{"": 0}
	id := func(s string) uint16 {
		n, ok := index[s]
		if !ok {
			n = uint16(len(names))
			index[s] = n
			names = append(names, s)
		}
		return n
	}
	body := make([]byte, 0, len(rows)*liveDelayRowSize)
	for i := range rows {
		sm := &rows[i]
		body = binary.LittleEndian.AppendUint32(body, uint32(sm.TsMs%liveDelayDayMs))
		body = binary.LittleEndian.AppendUint16(body, id(sm.Line))
		body = binary.LittleEndian.AppendUint16(body, id(sm.Stop))
		body = binary.LittleEndian.AppendUint32(body, sm.tripID())
		body = binary.LittleEndian.AppendUint16(body, uint16(int16(math.Round(sm.DelayMins*10))))
	}
	payload := binary.AppendUvarint(nil, uint64(len(names)))
	for _, s := range names {
		payload = binary.AppendUvarint(payload, uint64(len(s)))
		payload = append(payload, s...)
	}
	payload = append(payload, body...)
	dst = binary.LittleEndian.AppendUint32(dst, liveDelayBlockMagic)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(payload)))
	dst = binary.LittleEndian.AppendUint32(dst, crc32.Checksum(payload, liveDelayCRC))
	for _, v := range []int64{through, rows[0].TsMs, rows[len(rows)-1].TsMs} {
		dst = binary.LittleEndian.AppendUint64(dst, uint64(v))
	}
	dst = binary.LittleEndian.AppendUint32(dst, crc32.Checksum(dst[len(dst)-liveDelayBlockHead+4:], liveDelayCRC))
	return append(dst, payload...)
}

func readLiveDelayBlockHead(b []byte) (liveDelayBlockInfo, bool) {
	const sum = liveDelayBlockHead - 4
	if len(b) < liveDelayBlockHead || binary.LittleEndian.Uint32(b) != liveDelayBlockMagic ||
		binary.LittleEndian.Uint32(b[sum:]) != crc32.Checksum(b[:sum], liveDelayCRC) {
		return liveDelayBlockInfo{}, false
	}
	at := func(i int) int64 { return int64(binary.LittleEndian.Uint64(b[i:])) }
	return liveDelayBlockInfo{
		size: int(binary.LittleEndian.Uint32(b[4:])), crc: binary.LittleEndian.Uint32(b[8:]),
		through: at(12), first: at(20), last: at(28),
	}, true
}

var liveDelayScanners = sync.Pool{New: func() any { return &liveDelayScanner{} }}

// liveDelayScanner reads rows back; one scan at a time.
type liveDelayScanner struct {
	head  [liveDelayBlockHead]byte
	buf   []byte
	texts map[string]string // each name once, however many blocks repeat it
	names []string
	sm    liveDelaySample
}

// eachBlock calls fn for the whole blocks of a file, with the payload only when
// want says so. It returns where a block cut by a crash begins at the end of the
// file (its size if there is none) and how many damaged bytes it stepped over.
func (sc *liveDelayScanner) eachBlock(f *os.File, want func(liveDelayBlockInfo) bool, fn func(liveDelayBlockInfo, []byte) error) (end, damaged int64, err error) {
	st, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	size := st.Size()
	for at := int64(0); at < size; {
		if size-at < liveDelayBlockHead {
			return at, damaged, nil
		}
		if _, err := f.ReadAt(sc.head[:], at); err != nil {
			return at, damaged, err
		}
		b, ok := readLiveDelayBlockHead(sc.head[:])
		next := at + liveDelayBlockHead + int64(b.size)
		if ok && next > size {
			return at, damaged, nil
		}
		if ok && want(b) {
			if cap(sc.buf) < b.size {
				sc.buf = make([]byte, b.size+b.size/4)
			}
			p := sc.buf[:b.size]
			if _, err := f.ReadAt(p, at+liveDelayBlockHead); err != nil {
				return at, damaged, err
			}
			if ok = crc32.Checksum(p, liveDelayCRC) == b.crc; ok {
				if err := fn(b, p); err != nil {
					return at, damaged, err
				}
			}
		}
		if !ok {
			if next, err = nextLiveDelayBlock(f, at+1, size); err != nil {
				return at, damaged, err
			}
			damaged += next - at
		}
		at = next
	}
	return size, damaged, nil
}

// nextLiveDelayBlock finds the first block head from a place on, or the end.
func nextLiveDelayBlock(f io.ReaderAt, from, size int64) (int64, error) {
	magic := binary.LittleEndian.AppendUint32(nil, liveDelayBlockMagic)
	buf := make([]byte, 64<<10)
	for from < size {
		n, err := f.ReadAt(buf, from)
		if err != nil && !errors.Is(err, io.EOF) {
			return from, err
		}
		b := buf[:n]
		for {
			i := bytes.Index(b, magic)
			if i < 0 || len(b)-i < liveDelayBlockHead {
				break
			}
			if _, ok := readLiveDelayBlockHead(b[i:]); ok {
				return from + int64(n-len(b)+i), nil
			}
			b = b[i+1:]
		}
		if from+int64(n) >= size || n < liveDelayBlockHead {
			break
		}
		from += int64(n - liveDelayBlockHead + 1) // a head may lie across two reads
	}
	return size, nil
}

var errLiveDelayBlock = errors.New("damaged block")

// rows calls fn for the rows of a payload between from and until, of one line
// if line is not "".
func (sc *liveDelayScanner) rows(b liveDelayBlockInfo, p []byte, from, until int64, line string, fn func(*liveDelaySample)) error {
	n, k := binary.Uvarint(p)
	if k <= 0 || n > 1<<16 {
		return errLiveDelayBlock
	}
	p = p[k:]
	sc.names = sc.names[:0]
	wanted := -1
	for i := range int(n) {
		l, k := binary.Uvarint(p)
		if k <= 0 || uint64(len(p)-k) < l {
			return errLiveDelayBlock
		}
		raw := p[k : k+int(l)]
		p = p[k+int(l):]
		s, ok := sc.texts[string(raw)]
		if !ok {
			s = string(raw)
			sc.texts[s] = s
		}
		sc.names = append(sc.names, s)
		if line != "" && s == line {
			wanted = i
		}
	}
	if line != "" && wanted < 0 {
		return nil
	}
	day := b.first - b.first%liveDelayDayMs
	hourEnd := int64(0)
	for ; len(p) >= liveDelayRowSize; p = p[liveDelayRowSize:] {
		ts := day + int64(binary.LittleEndian.Uint32(p))
		if ts < from {
			continue
		}
		if ts >= until {
			return nil
		}
		l, s := int(binary.LittleEndian.Uint16(p[4:])), int(binary.LittleEndian.Uint16(p[6:]))
		if wanted >= 0 && l != wanted {
			continue
		}
		if l >= len(sc.names) || s >= len(sc.names) {
			return errLiveDelayBlock
		}
		sm := &sc.sm
		sm.TsMs, sm.Line, sm.Stop = ts, sc.names[l], sc.names[s]
		sm.trip = binary.LittleEndian.Uint32(p[8:])
		sm.DelayMins = float64(int16(binary.LittleEndian.Uint16(p[12:]))) / 10
		if ts >= hourEnd || ts < hourEnd-liveDelayHourMs {
			sm.madridDay, sm.madridHour = madridDayHour(ts)
			hourEnd = ts - ts%liveDelayHourMs + liveDelayHourMs
		}
		fn(sm)
	}
	return nil
}

var liveDelayDamageSaid sync.Map // once for each file

// eachLiveDelayRow calls fn for an operator's rows in the files, from <= t < until.
func eachLiveDelayRow(dir, agency string, from, until int64, line string, fn func(*liveDelaySample)) {
	sc := liveDelayScanners.Get().(*liveDelayScanner)
	sc.eachArchived(dir, agency, from, until, line, fn)
	clear(sc.texts) // the names of one operator are of no use to the next
	liveDelayScanners.Put(sc)
}

func (sc *liveDelayScanner) eachArchived(dir, agency string, from, until int64, line string, fn func(*liveDelaySample)) {
	if sc.texts == nil {
		sc.texts = map[string]string{}
	}
	for day := from - from%liveDelayDayMs; day < until; day += liveDelayDayMs {
		f, err := os.Open(liveDelayArchiveFile(dir, agency, day))
		if err != nil {
			continue // no service that day, or before the first one
		}
		_, damaged, err := sc.eachBlock(f,
			func(b liveDelayBlockInfo) bool { return b.last >= from && b.first < until },
			func(b liveDelayBlockInfo, p []byte) error { return sc.rows(b, p, from, until, line, fn) })
		_ = f.Close()
		if name := agency + time.UnixMilli(day).UTC().Format(" 2006-01-02"); err != nil {
			log.Printf("[LiveDelays] %s not read whole: %s", name, nodeErrMessage(err))
		} else if damaged > 0 {
			if _, said := liveDelayDamageSaid.LoadOrStore(name, true); !said {
				log.Printf("[LiveDelays] %s: %d damaged bytes left out", name, damaged)
			}
		}
	}
}

// openArchive starts keeping the rows in files: it reads how far each operator's
// go, and drops from the memory what they already have.
func (s *liveDelaysStore) openArchive(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.archiveDir = dir
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		first, through, err := checkLiveDelayFiles(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		if first == 0 {
			continue
		}
		b := s.byAgency[e.Name()]
		if b == nil {
			b = &liveDelayBucket{lastSeen: map[string]int64{}}
			s.byAgency[e.Name()] = b
		}
		b.firstMs, b.archivedTo = first, through
		b.samples = b.samples[firstLiveDelayIndex(b.samples, through):]
	}
	return nil
}

// checkLiveDelayFiles returns the oldest row of an operator's files and how far
// they go; 0, 0 without files.
func checkLiveDelayFiles(dir string) (first, through int64, err error) {
	var sc liveDelayScanner
	files := liveDelayDayFiles(dir)
	for i, p := range files {
		f, t, err := sc.checkFile(p, i == len(files)-1)
		if err != nil {
			return 0, 0, err
		}
		if first == 0 {
			first = f
		}
		through = max(through, t)
	}
	return first, through, nil
}

func liveDelayDayFiles(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*"+liveDelayArchiveSuffix))
	slices.Sort(files)
	return files
}

// checkFile returns the first row and "through" of a file. A block cut by a
// crash at the end of the newest file is taken off, so that the next one can be
// read.
func (sc *liveDelayScanner) checkFile(path string, newest bool) (first, through int64, err error) {
	flag := os.O_RDONLY
	if newest {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	end, _, err := sc.eachBlock(f, func(b liveDelayBlockInfo) bool { return newest || first == 0 }, func(b liveDelayBlockInfo, _ []byte) error {
		if first == 0 {
			first = b.first
		}
		through = max(through, b.through)
		return nil
	})
	if err != nil || !newest {
		return first, through, err
	}
	if st, err := f.Stat(); err == nil && st.Size() > end {
		log.Printf("[LiveDelays] %s: %d bytes of a block cut at the end taken off", filepath.Base(path), st.Size()-end)
		if err := f.Truncate(end); err != nil {
			return 0, 0, err
		}
	}
	return first, through, nil
}

// archive moves the rows of the finished hours to the files and deletes the
// files that are too old. Without openArchive it does nothing.
func (s *liveDelaysStore) archive(now time.Time) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	nowMs := now.Add(-liveDelayArchiveLag).UnixMilli()
	through := nowMs - nowMs%liveDelayHourMs
	dir, due := s.archiveDue(through)
	if dir == "" {
		return nil
	}
	for _, agency := range due {
		s.mu.RLock()
		b := s.byAgency[agency]
		rows := slices.Clone(b.samples[:firstLiveDelayIndex(b.samples, through)])
		s.mu.RUnlock()
		if err := writeLiveDelayRows(dir, agency, rows, through, func(done int64) { s.moved(b, rows[0].TsMs, done) }); err != nil {
			return err
		}
	}
	s.dropOldArchives(dir, now)
	return nil
}

// moved takes the rows before done, which the files have now, out of the memory.
func (s *liveDelaysStore) moved(b *liveDelayBucket, first, done int64) {
	// Whoever is reading sees the rows in one of the two places.
	s.moveMu.Lock()
	defer s.moveMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	b.samples = slices.Clone(b.samples[firstLiveDelayIndex(b.samples, done):])
	b.archivedTo = max(b.archivedTo, done) // the clock may have been put back
	if b.firstMs == 0 {
		b.firstMs = first
	}
	s.dirty = true
	s.writeSeq++
}

func (s *liveDelaysStore) archiveDue(through int64) (dir string, due []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.archiveDir == "" {
		return "", nil
	}
	for agency, b := range s.byAgency {
		if len(b.samples) > 0 && b.samples[0].TsMs < through {
			due = append(due, agency)
		}
	}
	slices.Sort(due)
	return s.archiveDir, due
}

// writeLiveDelayRows appends rows, all older than through, to the files of their
// days. It calls moved after each day, with the time before which the files have
// every row: if the next day fails, the first is not written again.
func writeLiveDelayRows(dir, agency string, rows []liveDelaySample, through int64, moved func(done int64)) error {
	if err := os.MkdirAll(filepath.Join(dir, agency), 0o755); err != nil {
		return err
	}
	for len(rows) > 0 {
		day := rows[0].TsMs - rows[0].TsMs%liveDelayDayMs
		n := firstLiveDelayIndex(rows, day+liveDelayDayMs)
		done := min(day+liveDelayDayMs, through)
		var out []byte
		for left := rows[:n]; len(left) > 0; {
			// Rows of the same moment go together, so that each block can say
			// up to where nothing is missing.
			k := min(liveDelayBlockRows, len(left))
			for k < len(left) && left[k].TsMs == left[k-1].TsMs {
				k++
			}
			upTo := done
			if k < len(left) {
				upTo = left[k].TsMs
			}
			out = appendLiveDelayBlock(out, left[:k], upTo)
			left = left[k:]
		}
		if err := appendLiveDelayFile(liveDelayArchiveFile(dir, agency, day), out); err != nil {
			return err
		}
		moved(done)
		rows = rows[n:]
	}
	return nil
}

func appendLiveDelayFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		if _, err = f.Write(b); err == nil {
			err = f.Sync()
		}
		if err != nil {
			_ = f.Truncate(size) // a full disk must not leave half a block
		}
	}
	return errors.Join(err, f.Close())
}

func (s *liveDelaysStore) dropOldArchives(dir string, now time.Time) {
	dirs, _ := os.ReadDir(dir)
	for _, d := range dirs {
		first, dropped := dropOldLiveDelayFiles(filepath.Join(dir, d.Name()), now)
		if !dropped {
			continue
		}
		s.mu.Lock()
		if b := s.byAgency[d.Name()]; b != nil {
			b.firstMs = first
		}
		s.mu.Unlock()
	}
}

// dropOldLiveDelayFiles deletes an operator's files older than
// liveDelayKeepDays. If there were any it returns the oldest row left.
func dropOldLiveDelayFiles(dir string, now time.Time) (first int64, dropped bool) {
	oldest := retentionTime(now).UTC().AddDate(0, 0, -liveDelayKeepDays).Format("20060102")
	files := liveDelayDayFiles(dir)
	for len(files) > 0 && strings.TrimSuffix(filepath.Base(files[0]), liveDelayArchiveSuffix) < oldest {
		if os.Remove(files[0]) != nil {
			break
		}
		files, dropped = files[1:], true
	}
	if dropped && len(files) > 0 {
		first, _, _ = new(liveDelayScanner).checkFile(files[0], false)
	}
	return first, dropped
}

// keepOldDelayFile gives the file of the last version without archives a second
// name, for the way back. It costs nothing: saving replaces the first one.
func keepOldDelayFile(p, archiveDir string) {
	if _, err := os.Stat(archiveDir); !errors.Is(err, os.ErrNotExist) {
		return
	}
	err := os.Link(p, strings.TrimSuffix(p, ".json")+liveDelayBeforeArchive)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[LiveDelays] no copy of the old file: %s", nodeErrMessage(err))
	}
}

// startLiveDelayStore loads the persisted rows of the operators that are not in
// SQLite, so that a deploy does not wipe their part of /dades.
func startLiveDelayStore() func() {
	s, p := liveDelaysLive, liveDelaysFilePath()
	s.initPath(p)
	dir := strings.TrimSuffix(p, ".json")
	keepOldDelayFile(p, dir)
	now := time.Now()
	err := s.openArchive(dir)
	if err == nil {
		err = s.archive(now)
	}
	if err != nil {
		log.Printf("[LiveDelays] archive: %s", nodeErrMessage(err))
	}
	return func() { s.save(true) }
}

// runLiveDelayExportCLI writes the rows of a stopped server as the two files of
// the format before the archives, live_delays.json and moventis/delays.json:
//
//	arribo delays-export <data dir> <new dir>
func runLiveDelayExportCLI(args []string) int {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: arribo delays-export <data dir> <new dir>")
		return 2
	}
	err := os.Mkdir(args[1], 0o755)
	if err == nil {
		err = exportLiveDelays(args[0], filepath.Join(args[1], "live_delays.json"))
	}
	if err == nil {
		err = exportMovDelays(filepath.Join(args[0], "moventis"), filepath.Join(args[1], "moventis", "delays.json"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "delays-export:", err)
		return 1
	}
	return 0
}

func exportLiveDelays(dataDir, to string) error {
	s := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	s.initPath(filepath.Join(dataDir, "live_delays.json"))
	if err := s.openArchive(filepath.Join(dataDir, "live_delays")); err != nil {
		return err
	}
	agencies := make([]string, 0, len(s.byAgency))
	for a := range s.byAgency {
		agencies = append(agencies, a)
	}
	slices.Sort(agencies)
	var out bytes.Buffer
	out.WriteString(`{"samples":{`)
	cutoff := retentionTime(time.Now()).Add(-liveDelayMaxAge).UnixMilli()
	var num [32]byte
	for i, a := range agencies {
		if i > 0 {
			out.WriteByte(',')
		}
		writeJSONString(&out, liveDelayDiskKey(a))
		out.WriteString(`:[`)
		n := 0
		var failed error
		s.forEachSampleSince(a, cutoff, "", nil, func(sm *liveDelaySample) {
			if n > 0 {
				out.WriteByte(',')
			}
			row := *sm // one name for a trip with rows in the files and in the memory
			row.TripKey = strconv.FormatUint(uint64(sm.tripID()), 36)
			if err := formatLiveDelaySampleJSON(&out, num[:0], &row); err != nil {
				failed = err
			}
			n++
		})
		if failed != nil {
			return failed
		}
		out.WriteByte(']')
		fmt.Printf("%s: %d\n", a, n)
	}
	out.WriteString("}}\n")
	return os.WriteFile(to, out.Bytes(), 0o644)
}
