package main

// What happens when something of ours fails: the disk, the files, the database,
// the process or the clock. A first run of the whole server, on a virtual
// clock and against the stand-in of outage_test.go, leaves a folder of data as a
// working morning does. Each case takes a copy of it, breaks something, starts
// the server again and holds it to three things:
//
//   - it starts, and shows the buses;
//   - nothing that was saved is lost;
//   - what comes after the failure is saved again.
//
// INSIDE=full tries them all (about four minutes on 16 cores, most of it the
// locked database); without it a deploy tries the ones in insideShort.

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const insideEnv = "ARRIBO_INSIDE_RUN"

// insideRunSpec is one process: a server on a data folder, from a time of the
// day, for some minutes.
type insideRunSpec struct {
	Findings string
	Dir      string
	Start    string // "2026-12-21 08:30"
	Minutes  int
	Kill     bool   // it ends as a container that is killed, not as one that is stopped
	Fault    string // what goes wrong while it runs, after ten minutes and for twenty
	Few      int    // how many operators show vehicles at the end, at least
	NoDB     bool   // the history cannot be there: its questions get an error
	// Cut ends the process from outside after so long of real time, whatever
	// it is doing: an hour of the server's clock takes a few seconds.
	Cut time.Duration
}

func (s insideRunSpec) run(t *testing.T) {
	debug.SetGCPercent(50)
	standEnv(s.Dir)
	in := newStandIn(t)
	in.trust(t, filepath.Dir(s.Findings))
	file, err := os.Create(s.Findings)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewWriter(file)
	start, err := time.ParseInLocation("2006-01-02 15:04", s.Start, madrid)
	if err != nil {
		t.Fatal(err)
	}
	onVirtualClock(t, func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(out, "FOUND panic: %v\n%s", r, debug.Stack())
			}
			out.Flush()
			syscall.Exit(0)
		}()
		time.Sleep(time.Until(start))
		in.conns = make(chan net.Conn)
		if err := sortFilesIn(serverDataDir()); err != nil {
			fmt.Fprintf(out, "NOTE sorting files: %v\n", err)
		}
		if !historyFileUsable() {
			fmt.Fprintln(out, "FOUND the server refuses to start")
			return
		}
		sv := startStandServer(t, in)
		shown, status := 0, ""
		look := func() {
			n := map[string]int{}
			for _, b := range sv.shown(t) {
				n[b.agency]++
			}
			ready := sv.getObj(t, "/api/ready")
			shown, status = len(n), ready.Str("status")
			fmt.Fprintf(out, "NOTE %s: ready %q, %d operators with vehicles, heap %d MB; %.300s\n", time.Now().In(madrid).Format("15:04"), ready.Str("status"), len(n), heapMB(), toJSON(ready))
			for _, path := range []string{"/api/line/3", "/api/line/3/stop/1001/departures", "/api/line/renfe_rodalies:R1", "/api/analytics/operators", "/api/plan?from=41.5553,2.42927&to=41.5386,2.4447"} {
				if w := sv.get(path); w.Code != 200 {
					kind := "FOUND"
					if s.NoDB && strings.HasPrefix(path, "/api/analytics/") {
						kind = "NOTE"
					}
					fmt.Fprintf(out, "%s %s: %s answers %d: %.200s\n", kind, time.Now().In(madrid).Format("15:04"), path, w.Code, w.Body.String())
				}
			}
		}
		undo := func() {}
		for m := 0; m < s.Minutes; m += 5 {
			if m == 10 && s.Fault != "" {
				undo = insideFaults[s.Fault](t, s.Dir)
			}
			if m == 30 {
				undo()
			}
			time.Sleep(5 * time.Minute)
			look()
		}
		if shown < s.Few || status != "ready" {
			fmt.Fprintf(out, "FOUND at the end it is %q and shows %d operators\n", status, shown)
		}
		if !s.Kill {
			began := time.Now()
			sv.shutdown(nil, time.Now().Add(shutdownDeadline))
			fmt.Fprintf(out, "NOTE stopped in %s\n", time.Since(began))
		}
	})
}

func heapMB() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc >> 20
}

// insideFaults go wrong while the server runs; what they return ends them.
var insideFaults = map[string]func(testing.TB, string) func(){
	"the database locked by another program": func(t testing.TB, dir string) func() {
		db, err := sql.Open("sqlite", filepath.Join(dir, "transit_history.db"))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.Conn(context.Background())
		if err == nil {
			_, err = conn.ExecContext(context.Background(), "PRAGMA busy_timeout = 2000; BEGIN IMMEDIATE")
		}
		if err != nil {
			t.Fatal(err)
		}
		return func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK"); conn.Close(); db.Close() }
	},
	"the disk full": func(t testing.TB, dir string) func() {
		full := filepath.Join(dir, "full.bin")
		f, err := os.Create(full)
		if err != nil {
			t.Fatal(err)
		}
		block := make([]byte, 1<<20)
		for len(block) > 0 {
			if _, err := f.Write(block); err != nil {
				block = block[:len(block)/2]
			}
		}
		f.Close()
		return func() { _ = os.Remove(full) }
	},
}

func TestInsideRun(t *testing.T) {
	raw := os.Getenv(insideEnv)
	if raw == "" {
		return
	}
	var spec insideRunSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	spec.run(t)
}

// start runs it as a process of its own and returns what it noted.
func (s insideRunSpec) start(t testing.TB) string {
	t.Helper()
	s.Findings = filepath.Join(t.TempDir(), "findings")
	raw, _ := json.Marshal(s)
	cmd := exec.Command(os.Args[0], "-test.run=^TestInsideRun$", "-test.timeout=10m")
	cmd.Env = append(os.Environ(), insideEnv+"="+string(raw), "ARRIBO_ROOT="+repoRoot())
	var both bytes.Buffer
	cmd.Stdout, cmd.Stderr = &both, &both
	err := cmd.Start()
	if err == nil {
		if s.Cut > 0 {
			defer time.AfterFunc(s.Cut, func() { _ = cmd.Process.Kill() }).Stop()
		}
		err = cmd.Wait()
	}
	b := both.Bytes()
	if s.Cut > 0 && err != nil && err.Error() == "signal: killed" {
		err = nil
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, bothEnds(b))
	}
	found, _ := os.ReadFile(s.Findings)
	if d := os.Getenv("INSIDE_LOG"); d != "" {
		name := filepath.Join(d, strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())+"_"+strings.ReplaceAll(s.Start[11:], ":", ""))
		_ = os.WriteFile(name+".log", b, 0o600)
		_ = os.WriteFile(name+".txt", found, 0o600)
	}
	return string(found)
}

// bothEnds is a long output without its middle: a crash says what it is at the
// start, and which goroutine at the end.
func bothEnds(b []byte) []byte {
	const each = 3000
	if i := bytes.Index(b, []byte("\n\ngoroutine ")); i > each {
		b = b[i-each/2:]
	}
	if len(b) <= 2*each {
		return b
	}
	return slices.Concat(b[:each], []byte("\n[...]\n"), b[len(b)-each:])
}

// saved counts what a data folder holds: the rows of each table and the size of
// each file.
func saved(t testing.TB, dir string) map[string]int {
	t.Helper()
	n := map[string]int{}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, err := d.Info(); err == nil {
				rel, _ := filepath.Rel(dir, path)
				n[rel] = int(i.Size())
			}
		}
		return nil
	})
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "transit_history.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&ok); err != nil || ok != "ok" {
		n["not whole"] = 1
		t.Logf("the database is not whole: %v %.60s", err, ok)
		return n
	}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		_ = rows.Scan(&name)
		tables = append(tables, name)
	}
	rows.Close()
	for _, name := range tables {
		c := 0
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + name + `"`).Scan(&c); err != nil {
			t.Errorf("table %s: %v", name, err)
		}
		n["table "+name] = c
	}
	return n
}

// insideCase is a way to break something, and what must be true after it.
type insideCase struct {
	name string
	// The database itself was broken: it is kept aside, or cannot be read for now.
	damaged, broken bool
	hurt            func(testing.TB, string) // between the first run and the next
	runs            []insideRunSpec          // Dir is filled in
}

func halve(t testing.TB, files ...string) {
	t.Helper()
	if len(files) == 0 {
		t.Fatal("nothing to break")
	}
	for _, f := range files {
		i, err := os.Stat(f)
		if err == nil {
			err = os.Truncate(f, i.Size()/2)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func under(dir, pattern string) []string {
	out, _ := filepath.Glob(filepath.Join(dir, pattern))
	return out
}

// scribble writes nonsense over a piece of a file, given as a share of its size.
func scribble(t testing.TB, file string, at float64, n int) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	i, _ := f.Stat()
	if _, err := f.WriteAt([]byte(strings.Repeat("Arribo!\n", n/8)), int64(at*float64(i.Size()))&^4095); err != nil {
		t.Fatal(err)
	}
}

var later = []insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 25, Few: 10}}

// cuts are runs that are killed after so many milliseconds, one after another on
// the same data, and then one that is left alone.
func cuts(ms ...int) (runs []insideRunSpec) {
	at := time.Date(2026, 12, 21, 10, 35, 0, 0, time.UTC)
	for _, m := range ms {
		runs = append(runs, insideRunSpec{Start: at.Format("2006-01-02 15:04"), Minutes: 600, Cut: time.Duration(m) * time.Millisecond})
		at = at.Add(20 * time.Minute)
	}
	return append(runs, insideRunSpec{Start: at.Add(time.Hour).Format("2006-01-02 15:04"), Minutes: 15, Few: 10})
}

var insideCases = []insideCase{
	{"nothing", false, false, nil, later},
	{"killed and started again", false, false, nil, []insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 30, Kill: true}, {Start: "2026-12-21 11:06", Minutes: 25, Few: 10}}},
	{"json files cut in half", false, false, func(t testing.TB, dir string) {
		halve(t, append(append(under(dir, "*.json"), under(dir, "*/*.json")...), under(dir, "live_delays/*/*.rows")...)...)
	}, later},
	{"empty files", false, false, func(t testing.TB, dir string) {
		for _, f := range append(append(under(dir, "*.json"), under(dir, "*/*.json")...), append(under(dir, "live_delays/*/*.rows"), under(dir, "gtfs/*.db")...)...) {
			_ = os.Truncate(f, 0)
		}
	}, later},
	{"timetables cut in half", false, false, func(t testing.TB, dir string) { halve(t, under(dir, "gtfs/*.db")...) }, later},
	{"the database cut in half", true, false, func(t testing.TB, dir string) { halve(t, filepath.Join(dir, "transit_history.db")) }, later},
	{"the database empty", true, false, func(t testing.TB, dir string) { _ = os.Truncate(filepath.Join(dir, "transit_history.db"), 0) }, later},
	{"the start of the database overwritten", true, false, func(t testing.TB, dir string) { scribble(t, filepath.Join(dir, "transit_history.db"), 0, 4096) }, later},
	{"the middle of the database overwritten", false, true, func(t testing.TB, dir string) { scribble(t, filepath.Join(dir, "transit_history.db"), 0.5, 64<<10) },
		[]insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 25, Few: 10, NoDB: true}}},
	{"the database locked by another program", false, false, nil, []insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 50, Fault: "the database locked by another program", Few: 10}}},
	{"the disk full", false, false, nil, []insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 50, Fault: "the disk full", Few: 10}, {Start: "2026-12-21 11:30", Minutes: 10, Few: 10}}},
	{"the disk full and killed", false, false, nil, []insideRunSpec{{Start: "2026-12-21 10:35", Minutes: 25, Fault: "the disk full", Kill: true, Few: 10},
		{Start: "2026-12-21 11:30", Minutes: 10, Few: 10, NoDB: true}, {Start: "2026-12-21 11:45", Minutes: 10, Few: 10}}}, // and then there is room
	{"killed while importing the timetables", false, false, func(t testing.TB, dir string) { halve(t, under(dir, "gtfs/*.db")...) }, cuts(300, 600, 900, 1200, 1500, 2000)},
	{"killed at any moment", false, false, nil, cuts(1500, 1900, 2300, 2700, 3100, 3500, 4300, 5100)},
	{"nonsense in the write-ahead log", false, false, func(t testing.TB, dir string) {
		if err := os.WriteFile(filepath.Join(dir, "transit_history.db-wal"), bytes.Repeat([]byte("Arribo!\n"), 8<<10), 0o600); err != nil {
			t.Fatal(err)
		}
	}, later},
	{"the clock goes back an hour", false, false, nil, []insideRunSpec{{Start: "2026-12-21 09:30", Minutes: 25, Few: 10}, {Start: "2026-12-21 11:00", Minutes: 25, Few: 10}}},
	{"the clock goes ahead a year and back", false, false, nil, []insideRunSpec{{Start: "2027-12-21 09:30", Minutes: 25, Few: 10}, {Start: "2026-12-21 11:00", Minutes: 25, Few: 10}}},
}

// insideShort is what a deploy tries.
var insideShort = []string{"json files cut in half", "the start of the database overwritten", "killed at any moment"}

func TestInsideFails(t *testing.T) {
	full := os.Getenv("INSIDE") == "full"
	base := os.Getenv("INSIDE_BASE")
	minutes := 120
	if !full {
		t.Parallel()
		base, minutes = filepath.Join(t.TempDir(), "base"), 35
	}
	if _, err := os.Stat(base); err != nil {
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		insideFound(t, insideRunSpec{Dir: base, Start: "2026-12-21 08:30", Minutes: minutes, Few: 10}.start(t))
	}
	turns := make(chan struct{}, 5)
	for _, c := range insideCases {
		if !full && !slices.Contains(insideShort, c.name) {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			turns <- struct{}{}
			defer func() { <-turns }()
			c.try(t, base, full)
		})
	}
}

func insideFound(t *testing.T, said string) {
	t.Helper()
	for line := range strings.Lines(said) {
		if what, found := strings.CutPrefix(line, "FOUND "); found {
			t.Error(strings.TrimSpace(what))
		}
	}
}

func (c insideCase) try(t *testing.T, base string, full bool) {
	dir := t.TempDir()
	filler := filepath.Join(dir, "full.bin")
	if strings.Contains(c.name, "disk full") {
		if err := syscall.Mount("tmpfs", dir, "tmpfs", 0, "size=60m"); err != nil {
			t.Skip(err) // it takes a user namespace: work with unshare -rm
		}
		defer syscall.Unmount(dir, 0)
	}
	if err := os.CopyFS(dir, os.DirFS(base)); err != nil {
		t.Fatal(err)
	}
	had := saved(t, dir)
	if c.hurt != nil {
		c.hurt(t, dir)
	}
	runs := c.runs
	if !full && len(runs) > 3 {
		runs = append(slices.Clone(runs[:2]), runs[len(runs)-1])
	}
	for i, run := range runs {
		run.Dir = dir
		if i == 2 {
			_ = os.Remove(filler)
		}
		insideFound(t, run.start(t))
		if _, err := os.Stat(filler); err == nil {
			continue // SQLite needs some room to read, too
		}
		has := saved(t, dir)
		if has["not whole"] > 0 != c.broken {
			t.Errorf("after the run from %s the database is whole: %v", run.Start, !c.broken)
		}
		kept := under(dir, "transit_history.damaged-*.db")
		if c.damaged && c.name != "the database empty" && len(kept) != 1 {
			t.Errorf("the damaged database was not kept: %v", kept)
		}
		grew := false
		for _, k := range sortedKeys(had) {
			table := strings.HasPrefix(k, "table ") && k != "table sqlite_stat1"
			if k == "table vehicle_snapshots" && strings.Contains(c.name, "a year") {
				continue // kept for six hours only, and the files here are newer than what they hold
			}
			if table && has[k] < had[k] && !c.damaged && !c.broken {
				t.Errorf("%s has %d rows; it had %d", k, has[k], had[k])
			}
			grew = grew || table && has[k] > had[k]
			if strings.HasSuffix(k, ".rows") && has[k] == 0 && c.hurt == nil {
				t.Errorf("%s is gone", k)
			}
		}
		if run.Cut > 0 {
			continue // it may have been killed before it had anything to save
		}
		if !grew && !c.damaged && !c.broken {
			t.Errorf("nothing was saved in the run from %s", run.Start)
		}
		had = has
	}
}
