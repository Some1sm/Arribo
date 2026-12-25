package main

// The outside world on this computer: a stand-in for every source the server
// asks (standin_sources_test.go), reached by connections in memory, with each
// way it can fail. The whole server runs against it inside testing/synctest,
// where the clock is virtual: an hour of a source being down takes a moment, and
// the server's real clients, time limits and pauses are the ones that act.
//
// A server cannot be started twice in one process, so each run is a process of
// its own: outage_test.go starts them.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// standSource is one outside source: what fails together.
type standSource struct {
	name   string
	hosts  []string
	path   string // only addresses with this in them; "" for all of the host
	answer func(*standView, *http.Request, string) *standAnswer
	// everyone is the fewest seconds between two requests we allow ourselves
	// on average, over ten minutes.
	pace float64
}

const (
	standFiles = "timetable files"
	standAll   = "everything" // all of them at once
)

// The first that matches answers: the files share hosts with the live data.
var standSources = []standSource{
	{standFiles, []string{"ssl.renfe.com", "www.fgc.cat", "nap.transportes.gob.es", "territori.gencat.cat", "github.com"}, "", (*standView).files, 10},
	{standFiles, []string{"www.ambmobilitat.cat", "api.tmb.cat", "opendata.tram.cat"}, ".zip", (*standView).files, 10},
	{"mataro", []string{"sirimataro.avanzagrupo.com"}, "", (*standView).siri, 1},
	{"mataro notices", []string{"mataro.avanzagrupo.com"}, "", (*standView).avisos, 30},
	{"renfe long distance", []string{"gtfsrt.renfe.com"}, "_LD", (*standView).renfeLD, 5},
	{"renfe", []string{"gtfsrt.renfe.com"}, "", (*standView).renfe, 5},
	{"renfe map", []string{"tiempo-real.renfe.com", "tiempo-real.largorecorrido.renfe.com"}, "", (*standView).renfeMap, 10},
	{"fgc", []string{"dadesobertes.fgc.cat"}, "", (*standView).fgc, 17},
	{"amb", []string{"www.ambmobilitat.cat"}, "", (*standView).ambTrips, 10},
	{"amb app", []string{"api.ambmobilitat.cat"}, "", (*standView).ambApp, 10},
	{"tram", []string{"opendata.tram.cat"}, "", (*standView).tram, 4},
	{"tmb", []string{"api.tmb.cat"}, "", (*standView).tmb, 5},
	{"t-mobilitat", []string{"t-mobilitat.cat"}, "", (*standView).tmobilitat, 30},
	{"moventis", []string{"www.moventis.es"}, "", (*standView).moventis, 10},
	{"sagales", []string{"www.sagales.com"}, "", (*standView).sagales, 0.8},
	{"girona", []string{"web2.girona.cat"}, "", (*standView).girona, 1},
	{"teisa", []string{"teisa-bus.github.io"}, "", (*standView).teisa, 1},
	{"reus", []string{"rtp.amersam.net"}, "", (*standView).reus, 1},
	{"emt tarragona", []string{tarragonaLiveHost}, "", (*standView).tarragona, 4},
	{"rubibus", []string{rubibusHost}, "", (*standView).rubibus, 4},
	{"hife", []string{hifeHost}, "", (*standView).hife, 8},
	{"lio", []string{lioHost}, "", (*standView).lio, 25},
	{"tmesa", []string{tmesaHost}, "", (*standView).tmesa, 15},
	{"tus", []string{tusHost}, "/getdeparturetimes/", (*standView).tus, 4},
	{"monbus gps", []string{monbusGPSHost}, "/busPosition", (*standView).monbusGPS, 15},
	{"teisa live", []string{teisaLiveHost}, "/buses/", (*standView).teisaLive, 15},
	{"monbus", []string{monbusHost}, "", (*standView).monbus, 5},
	{"tgo", []string{tgoHost}, "", (*standView).actioSae, 2},
	{"masats", []string{masatsHost}, "", (*standView).actioSae, 2},
	{"autocorb", []string{autocorbHost}, "", (*standView).locactio, 2},
	{"montferri", []string{montferriHost}, "", (*standView).locactio, 2},
	{"soler", []string{solerHost}, "", (*standView).soler, 20},
	{"valdaran", []string{valdaranHost}, "/gdws/api/rti/", (*standView).valdaran, 2},
	{"alsa", []string{alsaHost}, "/rest/api/rti/", (*standView).alsa, 2},
	{"figueres", []string{figueresHost}, "", (*standView).figueres, 1},
	{"nominatim", []string{"nominatim.openstreetmap.org"}, "", (*standView).nominatim, 1},
	{"photon", []string{"photon.komoot.io"}, "", (*standView).photon, 1},
	{"walks", []string{"walks.example.invalid"}, "", (*standView).walks, 0.1},
	{"maresme", []string{"maresme.net"}, "", func(*standView, *http.Request, string) *standAnswer { return nil }, 1},
}

func standSourceOf(host, path string) *standSource {
	for i := range standSources {
		s := &standSources[i]
		for _, h := range s.hosts {
			if h == host && strings.Contains(path, s.path) {
				return s
			}
		}
	}
	return nil
}

// standFault is a way to fail. Those that need no code in serve are what the
// source says, not how it answers.
type standFault string

const (
	faultRefused  standFault = "refuses the connection"
	faultMute     standFault = "does not answer"
	faultSlow     standFault = "answers after 30 seconds"
	faultCut      standFault = "closes in the middle"
	fault403      standFault = "403"
	fault429      standFault = "429"
	fault500      standFault = "500"
	faultWebPage  standFault = "a web page instead of data"
	faultNothing  standFault = "an answer of zero bytes"
	faultEmpty    standFault = "an empty list"
	faultHalf     standFault = "half a file"
	faultHuge     standFault = "200 MB"
	faultAhead    standFault = "its clock is an hour ahead"
	faultBehind   standFault = "its clock is an hour behind"
	faultFrozen   standFault = "the same data again and again"
	faultZero     standFault = "every bus at 0,0"
	faultSame     standFault = "every bus at one place"
	faultOther    standFault = "every bus with another line's code"
	faultCold     standFault = "nobody answers from the start"
	standHugeSize            = 200 << 20
)

var standFaults = []standFault{faultRefused, faultMute, faultSlow, faultCut, fault403, fault429, fault500, faultWebPage, faultNothing, faultEmpty,
	faultHalf, faultHuge, faultAhead, faultBehind, faultFrozen, faultZero, faultSame, faultOther}

// standIn is the stand-in for the internet.
type standIn struct {
	mataro map[string][]standMataroRoute
	zips   map[string][]byte
	cert   tls.Certificate
	conns  chan net.Conn
	open   atomic.Int32 // connections

	mu     sync.Mutex
	faults map[string]standFault // by source
	since  map[string]time.Time
	asked  map[string]int
	sent   map[string]int64 // bytes of the 200 MB answers that were taken
	lost   map[string]bool  // addresses nobody answers for
}

func newStandIn(t testing.TB) *standIn {
	in := &standIn{mataro: loadStandMataro(t), zips: map[string][]byte{"renfe_ld": standLongDistance(t)}, conns: make(chan net.Conn),
		faults: map[string]standFault{}, since: map[string]time.Time{}, asked: map[string]int{}, sent: map[string]int64{}, lost: map[string]bool{}}
	for _, l := range standLines {
		if in.zips[l.file] == nil && l.file != "moventis" && l.file != "sagales" {
			in.zips[l.file] = standTimetable(t, l.file)
		}
	}
	return in
}

// trust makes a certificate for all the hosts and has the server trust it.
func (in *standIn) trust(t testing.TB, dir string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stand-in"}, NotBefore: time.Unix(0, 0), NotAfter: time.Date(2060, 1, 1, 0, 0, 0, 0, time.UTC),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	for _, s := range standSources {
		tpl.DNSNames = append(tpl.DNSNames, s.hosts...)
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "stand-in.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Setenv("SSL_CERT_FILE", file)
	in.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func (in *standIn) set(source string, f standFault) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.faults[source], in.since[source] = f, time.Now()
	if f == "" {
		delete(in.faults, source)
	}
}

func (in *standIn) fault(source string) (standFault, time.Time) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if f, all := in.faults[standAll]; all {
		return f, in.since[standAll]
	}
	return in.faults[source], in.since[source]
}

// requests are those made to each source since the last call.
func (in *standIn) requests() map[string]int {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := in.asked
	in.asked = map[string]int{}
	return out
}

// ---- the connections ----

type standConn struct {
	net.Conn
	once sync.Once
	in   *standIn
}

func (c *standConn) Close() error {
	c.once.Do(func() { c.in.open.Add(-1) })
	return c.Conn.Close()
}

func (in *standIn) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if s := standSourceOf(host, ""); s != nil {
		if f, _ := in.fault(s.name); f == faultRefused {
			in.mu.Lock()
			in.asked[s.name]++
			in.mu.Unlock()
			return nil, errors.New("connection refused")
		}
	}
	ours, theirs := net.Pipe()
	select {
	case in.conns <- theirs:
		in.open.Add(1)
		return &standConn{Conn: ours, in: in}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (in *standIn) Accept() (net.Conn, error) { return <-in.conns, nil }
func (in *standIn) Close() error              { return nil }
func (in *standIn) Addr() net.Addr            { return &net.TCPAddr{} }

// open takes the place of the network for every client of the server.
func (in *standIn) connect() {
	dialContextGuard = func(func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
		return in.dial
	}
	for _, c := range outsideClients() {
		c.Transport.(*http.Transport).DialContext = in.dial
	}
	srv := &http.Server{Handler: in}
	go func() { _ = srv.Serve(tls.NewListener(in, &tls.Config{Certificates: []tls.Certificate{in.cert}})) }()
}

func (in *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := readAllString(r.Body)
	src := standSourceOf(r.Host, r.URL.Path)
	if src == nil {
		in.mu.Lock()
		in.lost[r.Host+r.URL.Path] = true
		in.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	in.mu.Lock()
	in.asked[src.name]++
	in.mu.Unlock()
	f, since := in.fault(src.name)
	if f == faultRefused { // a connection from before it began
		panic(http.ErrAbortHandler)
	}
	v := &standView{in: in, now: time.Now(), busy: true}
	switch f {
	case faultMute:
		<-r.Context().Done()
		return
	case faultSlow:
		select {
		case <-time.After(30 * time.Second):
		case <-r.Context().Done():
			return
		}
	case fault403, fault429, fault500:
		code := map[standFault]int{fault403: 403, fault429: 429, fault500: 500}[f]
		if code == 429 {
			w.Header().Set("Retry-After", "120")
		}
		http.Error(w, http.StatusText(code), code)
		return
	case faultWebPage:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><head><title>Manteniment</title></head><body><h1>Estem de manteniment</h1><p>Torneu més tard.</p></body></html>")
		return
	case faultNothing:
		w.WriteHeader(http.StatusOK)
		return
	case faultEmpty:
		v.busy = false
	case faultAhead:
		v.skew = time.Hour
	case faultBehind:
		v.skew = -time.Hour
	case faultFrozen:
		v.now = since
	case faultZero:
		v.place = "zero"
	case faultSame:
		v.place = "same"
	case faultOther:
		v.place = "other"
	}
	a := src.answer(v, r, body)
	if a == nil {
		in.mu.Lock()
		in.lost[r.Host+r.URL.Path] = true
		in.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.kind)
	switch f {
	case faultHalf:
		_, _ = w.Write(a.body[:len(a.body)/2])
	case faultCut:
		w.Header().Set("Content-Length", fmt.Sprint(len(a.body)))
		_, _ = w.Write(a.body[:len(a.body)/2])
		panic(http.ErrAbortHandler)
	case faultHuge:
		in.huge(w, src.name, a.body)
	default:
		_, _ = w.Write(a.body)
	}
}

// huge sends the answer, and after it blanks up to 200 MB.
func (in *standIn) huge(w http.ResponseWriter, source string, body []byte) {
	n, err := w.Write(body)
	total := int64(n)
	blank := make([]byte, 256<<10)
	for i := range blank {
		blank[i] = ' '
	}
	for err == nil && total < standHugeSize {
		n, err = w.Write(blank)
		total += int64(n)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	in.sent[source] = max(in.sent[source], total)
}

// ---- the server ----

type standServer struct {
	*Server
	in      *standIn
	visitor int
}

// standEnv turns every source on, with made-up keys.
func standEnv(dir string) {
	for k, v := range map[string]string{"DATA_DIR": dir, "REPORTS_DIR": filepath.Join(dir, "reports"), "DB_PATH": filepath.Join(dir, "transit_history.db"), "ARRIBO_GTFS_DIR": filepath.Join(dir, "gtfs"),
		"NAP_API_KEY": "x", "TMB_APP_ID": "x", "TMB_APP_KEY": "x", "TRAM_CLIENT_ID": "x", "TRAM_CLIENT_SECRET": "x", "AMB_API_KEY": "x",
		"ORS_BASE_URL": "https://walks.example.invalid", "ORS_API_KEY": "x", "TRUSTED_PROXIES": "", "ARRIBO_FAKE_EPOCH_MS": ""} {
		os.Setenv(k, v)
	}
	for _, k := range []string{"GTFSRT", "RENFE_LD", "RENFE_MAP", "MOVENTIS", "MOVENTIS_MARESME", "MOVENTIS_ALL", "MOVENTIS_VALLES", "AMB", "AMB_VEHICLES", "GENCAT_BUS", "TARRAGONA", "REUS", "CATALONIA_URBAN", "TEISA",
		"RUBIBUS", "HIFE", "FIGUERES", "MONBUS", "TMOBILITAT", "TRAM", "TMB", "SAGALES", "GIRONA", "MCP"} {
		os.Setenv("ARRIBO_"+k, "1")
	}
}

// startStandServer starts the server as runServer does, without a port.
func startStandServer(t testing.TB, in *standIn) *standServer {
	in.connect()
	// Made before the virtual clock, waiting for them would stop it.
	figueresLive.ask1 = make(oneAtATime, 1)
	for _, feed := range ldShared {
		feed.turn = make(oneAtATime, 1)
	}
	loadHolidays(filepath.Join(srcDataDir(), "holidays.json"))
	loadFares(filepath.Join(srcDataDir(), "fares.json"))
	if err := loadSchedules(filepath.Join(srcDataDir(), "mataro_schedules.seasons.json"), filepath.Join(srcDataDir(), "mataro_schedules.json")); err != nil {
		t.Fatal(err)
	}
	s, err := newServer()
	if err != nil {
		t.Fatal(err)
	}
	addIdleSweep(func(time.Time) { s.sweepResponseCaches(float64(nowMs())) })
	addIdleSweep(sweepCompression)
	go keepPagesReady()
	s.publicDir = writePageFrames(t, filepath.Join(os.Getenv("DATA_DIR"), "public"))
	return &standServer{Server: s, in: in}
}

// get asks the server for an address, each time as another visitor.
func (s *standServer) get(path string) *httptest.ResponseRecorder {
	s.visitor++
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1000", s.visitor>>16&255, s.visitor>>8&255, s.visitor&255)
	s.ServeHTTP(w, r)
	return w
}

func (s *standServer) getObj(t testing.TB, path string) *Obj {
	w := s.get(path)
	v, err := parseJSON(w.Body.Bytes())
	o, ok := v.(*Obj)
	if err != nil || !ok {
		t.Fatalf("%s: %d, not JSON: %.200s", path, w.Code, w.Body.String())
	}
	return o
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// repoRoot is the repository: tests run in app/.
func repoRoot() string {
	root, err := filepath.Abs("..")
	if err != nil {
		panic(err)
	}
	return root
}
