package main

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// archiveTestRows is a week of rows, denser than any operator's, through the
// change to winter time on 25 October 2026.
func archiveTestRows(now time.Time, n int) []liveDelaySample {
	rng := rand.New(rand.NewSource(7))
	rows := make([]liveDelaySample, n)
	step := (7*24*time.Hour + 5*time.Hour).Milliseconds() / int64(n)
	for i := range rows {
		ts := now.UnixMilli() - int64(n-1-i)*step
		day, hour := madridDayHour(ts)
		rows[i] = liveDelaySample{
			TsMs: ts, Line: []string{"B25", "H10", "V15", "M30"}[rng.Intn(4)],
			Stop:    []string{"", "Pomar", "Estació «Nord»", "Glòries"}[rng.Intn(4)],
			TripKey: fmt.Sprintf("trip-%d", rng.Intn(400)), DelayMins: float64(rng.Intn(500)-100) / 10,
			madridDay: day, madridHour: hour,
		}
	}
	return rows
}

func archiveTestStore(rows []liveDelaySample) *liveDelaysStore {
	return &liveDelaysStore{byAgency: map[string]*liveDelayBucket{
		ambAgencyID: {samples: append([]liveDelaySample(nil), rows...), lastSeen: map[string]int64{}},
	}}
}

func reportText(v any) string { return string(toJSON(v)) }

func mustArchive(t *testing.T, s *liveDelaysStore, dir string, now time.Time) {
	t.Helper()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.archive(now); err != nil {
		t.Fatal(err)
	}
}

// reportsOf is every report made from the store, as sent.
func reportsOf(s *liveDelaysStore, now time.Time) string {
	var out []string
	for _, h := range []float64{1, 24, 48, 168} {
		out = append(out, reportText(s.operatorReports(h, nil, now)), reportText(s.networkReports(h, nil, now)),
			reportText(s.lineReport(ambAgencyID, "H10", h, now)), reportText(s.lineProfile(ambAgencyID, "B25", h, now).toObj(O())))
	}
	return strings.Join(append(out, reportText(s.lineStats24h(ambAgencyID, "V15", now))), "\n")
}

func TestLiveDelayArchiveReportsTheSame(t *testing.T) {
	now := time.Date(2026, 10, 28, 17, 40, 0, 0, madrid)
	rows := archiveTestRows(now, 50000)
	want := reportsOf(archiveTestStore(rows), now)

	s, dir := archiveTestStore(rows), t.TempDir()
	mustArchive(t, s, dir, now)
	if n := len(s.byAgency[ambAgencyID].samples); n == 0 || n > 300 {
		t.Fatalf("%d rows still in memory, want those since the last hour", n)
	}
	if got := reportsOf(s, now); got != want {
		t.Fatalf("reports changed:\n%.600s\nwant\n%.600s", got, want)
	}
	// After a restart that only finds the files.
	again := archiveTestStore(s.byAgency[ambAgencyID].samples)
	if err := again.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	if got := reportsOf(again, now); got != want {
		t.Fatal("reports changed after a restart")
	}
	size := int64(0)
	for _, p := range liveDelayDayFiles(filepath.Join(dir, ambAgencyID)) {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		size += st.Size()
	}
	if perRow := float64(size) / float64(len(rows)); perRow > 15 {
		t.Fatalf("%.1f bytes a row", perRow)
	}
}

func TestLiveDelayArchiveHourByHourAndRetention(t *testing.T) {
	start := time.Date(2026, 10, 14, 6, 0, 0, 0, madrid)
	s, dir := archiveTestStore(nil), t.TempDir()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	var all []liveDelaySample
	var now time.Time
	for i := range 14 * 24 * 6 {
		now = start.Add(time.Duration(i) * 10 * time.Minute)
		s.record(ambAgencyID, "B25", "Pomar", fmt.Sprintf("t%d", i), int32(i%600), now)
		all = append(all, s.byAgency[ambAgencyID].samples[len(s.byAgency[ambAgencyID].samples)-1])
		if err := s.archive(now); err != nil {
			t.Fatal(err)
		}
		if n := len(s.byAgency[ambAgencyID].samples); n > 7 {
			t.Fatalf("%d rows in memory at %s", n, now)
		}
	}
	cutoff := now.Add(-liveDelayMaxAge).UnixMilli()
	var want, got []string
	for _, sm := range all[firstLiveDelayIndex(all, cutoff):] {
		want = append(want, fmt.Sprint(sm.TsMs, sm.Line, sm.Stop, sm.DelayMins, sm.madridDay, sm.madridHour))
	}
	s.forEachSampleSince(ambAgencyID, cutoff, "", nil, func(sm *liveDelaySample) {
		got = append(got, fmt.Sprint(sm.TsMs, sm.Line, sm.Stop, sm.DelayMins, sm.madridDay, sm.madridHour))
	})
	if len(want) != 7*24*6+1 || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%d rows back of %d", len(got), len(want))
	}
	if n := len(liveDelayDayFiles(filepath.Join(dir, ambAgencyID))); n > liveDelayKeepDays+1 {
		t.Fatalf("%d files kept", n)
	}
	if since := s.since(ambAgencyID); since > float64(cutoff) || since < float64(now.AddDate(0, 0, -liveDelayKeepDays-1).UnixMilli()) {
		t.Fatalf("a whole week starts at %v", since)
	}
}

func TestLiveDelayArchiveSurvivesACut(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 10, 0, 0, madrid)
	rows := archiveTestRows(now, 3000)
	s, dir := archiveTestStore(rows), t.TempDir()
	mustArchive(t, s, dir, now.Add(-3*time.Hour))
	inJSON := append([]liveDelaySample(nil), s.byAgency[ambAgencyID].samples...)
	if err := s.archive(now); err != nil {
		t.Fatal(err)
	}
	want := reportsOf(s, now)

	// The server stopped after writing the files and before saving the JSON:
	// the rows are in both, and count once.
	both := archiveTestStore(inJSON)
	if err := both.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	if got := reportsOf(both, now); got != want {
		t.Fatal("rows in the files and in the JSON were counted twice")
	}

	// The last block was only half written: its rows are still in the JSON.
	files := liveDelayDayFiles(filepath.Join(dir, ambAgencyID))
	last := files[len(files)-1]
	b, err := os.ReadFile(last)
	if err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{1, 100} {
		if err := os.WriteFile(last, b[:len(b)-cut], 0o644); err != nil {
			t.Fatal(err)
		}
		half := archiveTestStore(inJSON)
		mustArchive(t, half, dir, now)
		if got := reportsOf(half, now); got != want {
			t.Fatalf("reports changed after a block cut by %d bytes", cut)
		}
		if again, err := os.ReadFile(last); err != nil || len(again) != len(b) {
			t.Fatalf("the file has %d bytes after the repair, want %d (%v)", len(again), len(b), err)
		}
	}
	// A damaged row is not believed.
	b[len(b)-1] ^= 0x40
	if err := os.WriteFile(last, b, 0o644); err != nil {
		t.Fatal(err)
	}
	mustArchive(t, archiveTestStore(inJSON), dir, now)
	fixed := archiveTestStore(nil)
	if err := fixed.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	if fixed.byAgency[ambAgencyID].archivedTo == 0 {
		t.Fatal("nothing left of the files")
	}
}

func TestLiveDelayArchiveFullDiskKeepsTheRows(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 10, 0, 0, madrid)
	rows := archiveTestRows(now, 500)
	s, dir := archiveTestStore(rows), t.TempDir()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	// A file where the operator's folder should be.
	if err := os.WriteFile(filepath.Join(dir, ambAgencyID), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.archive(now); err == nil {
		t.Fatal("no error")
	}
	if n := len(s.byAgency[ambAgencyID].samples); n != len(rows) {
		t.Fatalf("%d of %d rows left", n, len(rows))
	}
}

func TestDataSince(t *testing.T) {
	live, archived := archiveTestStore(nil), 0.0
	defer func(old *liveDelaysStore) { liveDelaysLive = old }(liveDelaysLive)
	liveDelaysLive = live
	now := time.Now()
	first := now.Add(-30 * time.Hour)
	live.record(ambAgencyID, "B25", "Pomar", "a", 60, first)
	live.record(ambAgencyID, "B25", "Pomar", "b", 60, now)
	if got := live.since(ambAgencyID); got != float64(first.UnixMilli()) {
		t.Fatalf("in memory: %v", got)
	}
	mustArchive(t, live, t.TempDir(), now)
	if archived = live.since(ambAgencyID); archived != float64(first.UnixMilli()) {
		t.Fatalf("in files: %v", archived)
	}
	if got := live.since("nobody"); got != 0 {
		t.Fatalf("an operator without rows: %v", got)
	}

	h := newTestHistoryDB(t)
	seen := now.Add(-50 * time.Hour).UnixMilli()
	for i := range int64(3) {
		insertStopVisitRow(t, h, "mataro", float64(seen+i*3600000), "101", "L1", "1", "Pl. de les Tereses", 1)
	}
	insertGapRow(t, h, "101", "L1", "Rocafonda", float64(seen+7200000), "mataro")
	got, gaps, err := h.dataSince(context.Background())
	if err != nil || len(got) != 1 || got["mataro"] != float64(seen) || gaps["mataro"] != float64(seen+7200000) {
		t.Fatalf("history: %v, %v, %v", got, gaps, err)
	}
}

func TestLiveDelayExportGoesBack(t *testing.T) {
	now := time.Now()
	rows := archiveTestRows(now, 4000)
	for i := range 40 { // a trip with rows in the files and in the memory
		rows[len(rows)-1-i].TripKey = "trip-long"
	}
	data := t.TempDir()
	t.Setenv("DATA_DIR", data)
	old := archiveTestStore(rows)
	old.path, old.dirty = filepath.Join(data, "live_delays.json"), true
	old.byAgency[tramTbxAgencyID] = &liveDelayBucket{samples: rows[3000:], lastSeen: map[string]int64{}}
	old.save(true)
	oldFile, err := os.ReadFile(old.path)
	if err != nil {
		t.Fatal(err)
	}
	movDir := filepath.Join(data, "moventis")
	mov := newMovDelayTracker(movDir)
	for _, o := range movTestDelays(now, 900) {
		mov.byKey[[3]int64{int64(o.LineID), int64(o.StopID), o.SchedUnix}] = o
	}
	mov.dirty = true
	mov.save(true)
	wantMov := reportText(mov.reportWithStatic(168, now, nil))

	live := liveDelaysLive
	defer func() { liveDelaysLive = live }()
	liveDelaysLive = &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	startLiveDelayStore()()
	kept, err := os.ReadFile(filepath.Join(data, "live_delays.before-archive.json"))
	if err != nil || string(kept) != string(oldFile) {
		t.Fatalf("the old file was not kept as it was (%v)", err)
	}
	if st, err := os.Stat(old.path); err != nil || st.Size() > int64(len(oldFile))/20 {
		t.Fatalf("live_delays.json still has everything (%v)", err)
	}
	if n := len(startMovDelayTracker(movDir).byKey); n > 40 {
		t.Fatalf("%d Moventis delays in memory", n)
	}
	want := reportsOf(liveDelaysLive, now)

	out := filepath.Join(t.TempDir(), "old")
	if code := runLiveDelayExportCLI([]string{data, out}); code != 0 {
		t.Fatalf("delays-export: %d", code)
	}
	if code := runLiveDelayExportCLI([]string{data, out}); code != 1 {
		t.Fatalf("delays-export over an existing folder: %d", code)
	}
	back := &liveDelaysStore{byAgency: map[string]*liveDelayBucket{}}
	back.initPath(filepath.Join(out, "live_delays.json"))
	if got := reportsOf(back, now); got != want {
		t.Fatal("the exported file does not give the same reports")
	}
	movBack := newMovDelayTracker(filepath.Join(out, "moventis"))
	if got := reportText(movBack.reportWithStatic(168, now, nil)); got != wantMov {
		t.Fatalf("Moventis' exported file does not give the same report:\n%.400s\nwant\n%.400s", got, wantMov)
	}
}

func movTestDelays(now time.Time, n int) []movDelayObs {
	rng := rand.New(rand.NewSource(3))
	out := make([]movDelayObs, n)
	for i := range out {
		at := now.Add(-time.Duration(i) * (167 * time.Hour) / time.Duration(n)).Unix()
		delay := rng.Intn(2400) - 300
		eta := rng.Intn(300)
		line := rng.Intn(3)
		out[i] = movDelayObs{
			LineID: 53 + line, LineCode: []string{"C-10", "e11.1", "N80"}[line], StopID: 7340 + rng.Intn(5),
			SchedUnix: at + int64(eta-delay), ObservedAt: at, EtaSec: float64(eta), DelaySec: delay,
			Source: []string{"gencat_gtfs", "moventis_sched", "amb_gps_gtfs"}[rng.Intn(3)],
		}
	}
	return out
}

func TestMovDelayArchiveReportsTheSame(t *testing.T) {
	now := time.Now()
	fill := func(tr *movDelayTracker) *movDelayTracker {
		for _, o := range movTestDelays(now, 9000) {
			tr.byKey[[3]int64{int64(o.LineID), int64(o.StopID), o.SchedUnix}] = o
		}
		tr.dirty = true
		return tr
	}
	reports := func(tr *movDelayTracker) string {
		var out []string
		for _, h := range []float64{1, 24, 168} {
			out = append(out, reportText(tr.reportWithStatic(h, now, nil)), reportText(tr.lineProfile("c-10", h, now).toObj(O())))
		}
		return strings.Join(append(out, reportText(tr.lineStats24h("N80", now))), "\n")
	}
	want := reports(fill(newMovDelayTracker("")))
	dir := t.TempDir()
	tr := startMovDelayTracker(dir)
	fill(tr)
	tr.save(true)
	if n := len(tr.byKey); n == 0 || n > 120 {
		t.Fatalf("%d delays in memory, want those of the last two hours", n)
	}
	if got := reports(tr); got != want {
		t.Fatalf("reports changed:\n%.600s\nwant\n%.600s", got, want)
	}
	if got := reports(startMovDelayTracker(dir)); got != want {
		t.Fatal("reports changed after a restart")
	}
	// The files hold the source, the line and the exact second too.
	var got, exp []string
	line := func(o *movDelayObs) string {
		return fmt.Sprint(o.LineID, o.LineCode, o.StopID, o.SchedUnix, o.ObservedAt, o.DelaySec, o.Source)
	}
	tr.each(0, func(o *movDelayObs) { got = append(got, line(o)) })
	for _, o := range fill(newMovDelayTracker("")).byKey {
		exp = append(exp, line(&o))
	}
	sort.Strings(got)
	sort.Strings(exp)
	if strings.Join(got, "\n") != strings.Join(exp, "\n") {
		t.Fatalf("%d delays back of %d, or changed", len(got), len(exp))
	}
}

// A bus is recorded, moved to the files and read at the same time: no report may
// miss a row or count it twice.
func TestLiveDelayArchiveWhileReading(t *testing.T) {
	start := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	s := archiveTestStore(nil)
	if err := s.openArchive(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	const total = 3000
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			last := 0
			for {
				seen := map[int64]bool{}
				n := 0
				s.forEachSampleSince(ambAgencyID, 0, "", nil, func(sm *liveDelaySample) { seen[sm.TsMs] = true; n++ })
				if n != len(seen) || n < last {
					t.Errorf("read %d rows, %d of them different, after having read %d", n, len(seen), last)
					return
				}
				last = n
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	for i := range total {
		now := start.Add(time.Duration(i) * time.Minute)
		s.record(ambAgencyID, "B25", "Pomar", fmt.Sprintf("t%d", i), 60, now)
		if i%20 == 0 {
			if err := s.archive(now); err != nil {
				t.Fatal(err)
			}
		}
	}
	close(stop)
	wg.Wait()
	n := 0
	s.forEachSampleSince(ambAgencyID, 0, "", nil, func(*liveDelaySample) { n++ })
	if n != total {
		t.Fatalf("%d rows of %d", n, total)
	}
}

func BenchmarkLiveDelaysArchivedReports168(b *testing.B) {
	now := time.Date(2026, 11, 25, 17, 40, 0, 0, madrid)
	s := archiveTestStore(archiveTestRows(now, 185000))
	if err := s.openArchive(b.TempDir()); err != nil {
		b.Fatal(err)
	}
	if err := s.archive(now); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s.operatorReports(168, nil, now)
	}
}

func archivedRows(t *testing.T, dir string, now time.Time) int {
	t.Helper()
	s := archiveTestStore(nil)
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	return countDelayRows(s, now)
}

func countDelayRows(s *liveDelaysStore, now time.Time) (n int) {
	s.forEachSampleSince(ambAgencyID, now.Add(-liveDelayMaxAge).UnixMilli(), "", nil, func(*liveDelaySample) { n++ })
	return n
}

// A day that cannot be written must not make the days before it be written twice.
func TestLiveDelayArchiveRetriesOnlyWhatFailed(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 10, 0, 0, madrid)
	rows := archiveTestRows(now.Add(-3*time.Hour), 400)
	rows = rows[firstLiveDelayIndex(rows, now.Add(-liveDelayMaxAge).UnixMilli()):]
	s, dir := archiveTestStore(rows), t.TempDir()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	// A folder in the place of the fourth day's file.
	blocked := liveDelayArchiveFile(dir, ambAgencyID, now.AddDate(0, 0, -3).UnixMilli())
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := s.archive(now); err == nil {
			t.Fatal("no error")
		}
	}
	if len(s.byAgency[ambAgencyID].samples) == len(rows) {
		t.Fatal("the days that were written are still in memory")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if n := countDelayRows(s, now); n != len(rows) {
		t.Fatalf("%d rows after three failures, want %d", n, len(rows))
	}
	if err := s.archive(now); err != nil {
		t.Fatal(err)
	}
	if n := archivedRows(t, dir, now); n != len(rows) {
		t.Fatalf("%d rows in the files, want %d", n, len(rows))
	}
}

// The server stopped between the files of two days: the JSON still has every
// row, several of them of the same moment as the last one written.
func TestLiveDelayArchiveStoppedBetweenDays(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 10, 0, 0, madrid)
	rows := archiveTestRows(now.Add(-3*time.Hour), 400)
	rows = rows[firstLiveDelayIndex(rows, now.AddDate(0, 0, -2).UnixMilli()):]
	day := now.UnixMilli() - now.UnixMilli()%liveDelayDayMs
	n := firstLiveDelayIndex(rows, day)
	for i := n - 4; i < n; i++ {
		rows[i].TsMs = rows[n-1].TsMs
	}
	dir := t.TempDir()
	if err := writeLiveDelayRows(dir, ambAgencyID, rows[:n], now.UnixMilli(), func(int64) {}); err != nil {
		t.Fatal(err)
	}
	s := archiveTestStore(rows)
	mustArchive(t, s, dir, now)
	if got := archivedRows(t, dir, now); got != len(rows) {
		t.Fatalf("%d rows, want %d", got, len(rows))
	}
}

func TestLiveDelayBlocksEndBetweenMoments(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, madrid)
	rows := make([]liveDelaySample, 2*liveDelayBlockRows)
	for i := range rows {
		rows[i] = liveDelaySample{TsMs: now.UnixMilli() + int64(i/7), Line: "B25"}
	}
	dir := t.TempDir()
	if err := writeLiveDelayRows(dir, ambAgencyID, rows, now.UnixMilli()+1e6, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(liveDelayArchiveFile(dir, ambAgencyID, now.UnixMilli()))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	last := int64(0)
	_, _, err = new(liveDelayScanner).eachBlock(f, func(liveDelayBlockInfo) bool { return true }, func(b liveDelayBlockInfo, _ []byte) error {
		if b.first <= last || b.through <= b.last {
			t.Errorf("block %d..%d through %d after %d", b.first, b.last, b.through, last)
		}
		last = b.last
		return nil
	})
	if err != nil || last != rows[len(rows)-1].TsMs {
		t.Fatal(last, err)
	}
}

// Whatever byte is wrong, only the rows of its block are lost: also after a
// restart, and for what is written afterwards.
func TestLiveDelayArchiveDamage(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 10, 0, 0, madrid)
	s, dir := archiveTestStore(nil), t.TempDir()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	const perHour, hours = 5, 4
	for h := range hours {
		at := now.Add(time.Duration(h-hours) * time.Hour)
		for i := range perHour {
			s.record(ambAgencyID, "B25", "Pomar", fmt.Sprintf("t%d-%d", h, i), 60, at.Add(time.Duration(i)*time.Minute))
		}
		if err := s.archive(at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	path := liveDelayArchiveFile(dir, ambAgencyID, now.UnixMilli())
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := archivedRows(t, dir, now); n != perHour*hours {
		t.Fatalf("%d rows", n)
	}
	block := len(whole) / hours
	for _, at := range []int{0, 5, 7, 9, 13, 21, 30, 38, 45, block - 1, block + 7, 3*block + 6, len(whole) - 1} {
		for _, flip := range []byte{0x01, 0x80, 0xff} {
			b := append([]byte(nil), whole...)
			b[at] ^= flip
			if err := os.WriteFile(path, b, 0o644); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if n := archivedRows(t, dir, now); n != perHour*(hours-1) {
					t.Fatalf("byte %d ^ %#x: %d rows left", at, flip, n)
				}
			}
			if st, err := os.Stat(path); err != nil || st.Size() != int64(len(whole)) {
				t.Fatalf("byte %d: the file was cut (%v)", at, err)
			}
			later := archiveTestStore(nil)
			if err := later.openArchive(dir); err != nil {
				t.Fatal(err)
			}
			later.record(ambAgencyID, "B25", "Pomar", "later", 60, now)
			if err := later.archive(now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if n := archivedRows(t, dir, now); n != perHour*(hours-1)+1 {
				t.Fatalf("byte %d ^ %#x: %d rows with the one written later", at, flip, n)
			}
		}
	}
}

func TestLiveDelayArchiveClockPutBack(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 10, 0, 0, madrid)
	s, dir := archiveTestStore(nil), t.TempDir()
	if err := s.openArchive(dir); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, back := range []time.Duration{0, time.Hour, 5 * time.Hour, 4 * time.Hour} {
		at := now.Add(-back)
		for i := range 3 {
			s.record(ambAgencyID, "B25", "Pomar", fmt.Sprintf("%s-%d", back, i), 60, at.Add(time.Duration(i-10)*time.Minute))
			total++
		}
		if err := s.archive(at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if n := countDelayRows(s, now); n != total {
			t.Fatalf("%d of %d rows after %s back", n, total, back)
		}
	}
}
