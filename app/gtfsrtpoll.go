package main

// Live GTFS-RT polling for operators beyond Mataró (phase 2 of
// docs/catalonia-review/REPORT.md). Opt-in with ARRIBO_GTFSRT=1: nothing
// reads the snapshots yet, so by default no request is made.
//
// Each feed has its own goroutine and keeps its latest decoded snapshot
// behind an atomic pointer. Pollers never take a World lock and never touch
// SQLite, the tracker or the flight recorder; future readers load the
// snapshot pointer.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// rtVehicle is one live vehicle as the history and fleet code will want it.
type rtVehicle struct {
	AgencyID, Mode         string
	VehicleID, Label       string
	TripID, RouteID        string
	StopID, CurrentStatus  string
	Lat, Lon               float64
	ObservedAt             int64 // unix seconds; 0 when the feed omits it
	DelaySec               *int32
	HasDelayFromTripUpdate bool
	DelayComputed          bool   // the delay was derived from predicted times and the timetable
	LineCode, StopName     string // from the imported timetable (line: else the label's prefix); "" if unknown
	DirectionID            int    // the trip's GTFS direction_id from the timetable; -1 if unknown
	Feed                   string // "ld" for a train read from Renfe's long-distance feed, feedLDVisor from its web map, feedTramPredicted; "" for the main feed
	FeedTS                 uint64 // that feed's header time, the only time an LD train has
}

// rtSnapshot is a feed's latest state.
type rtSnapshot struct {
	AgencyID          string
	FetchedAt         time.Time
	FeedTimestamp     uint64
	TripsFetchedAt    time.Time
	TripFeedTimestamp uint64
	Vehicles          []rtVehicle
	TripDelays        map[string]int32    // trip_id -> trip-level delay in seconds
	TripUpdates       int                 // trip updates in the last feed, with or without a delay
	Computed          int                 // of TripDelays, how many came from predicted times vs the timetable
	ComputedTrips     map[string]bool     // trip ids whose delay was computed (immutable once stored)
	Canceled          map[string]bool     // trip ids the operator marks cancelled (schedule_relationship CANCELED)
	TripStops         map[string][]string // stops (FGC: platforms) each trip update names, in feed order
	// TripVehicles: for a source with no positions feed (AMB), the trips
	// whose update names a vehicle (trip -> its label, else id): the trips
	// with a bus on the road. nil for the others.
	TripVehicles map[string]string
	// Units: FGC series and occupancy by vehicle id (fgcgeotren.go); nil for others.
	Units            map[string]fgcUnit
	TripRunning      map[string]bool // AMB: of the trips a bus is named on, the one it runs now
	UnofficialDelays string          // who gives TripDelays, when it is not the timetable's own operator feed
	// RenfeMap: unofficial Renfe visor data (platforms, LD units, wheelchair; renfemap.go).
	RenfeMap    *renfeMapSnapshot
	VehiclesErr string
	TripsErr    string
	// Renfe long-distance feed (gtfsrtld.go): trains added from it, trains
	// dropped for lack of a matching Rodalies trip, and its errors.
	LDVehicles, LDDropped int
	VisorVehicles         int   // regional trains added from Renfe's web map instead (appendVisorVehicles)
	LDLagSec              int64 // >0: the LD feed lagged the commuter feed by this much and was left out
	LDErr, LDTripsErr     string
	LDTripsFetchedAt      time.Time
	LDTripFeedTimestamp   uint64
}

// rtSource describes one operator's feeds.
type rtSource struct {
	AgencyID, Mode string
	// vehicleURL / tripURL return the protobuf URL to fetch (FGC's file URL
	// is looked up from its dataset record and cached). Reset callbacks clear
	// a cached URL when a subsequent fetch fails (e.g. rotated file URL).
	vehicleURL, tripURL func(context.Context) (string, error)
	vehicleReset        func()
	tripReset           func()
	// alertURL returns the service-alerts feed (nil: none); fetched every railAlertEvery.
	alertURL   func(context.Context) (string, error)
	alertReset func()
	// ldVehicleURL / ldTripURL: optional second feed with the trains the first lacks (Renfe long distance).
	ldVehicleURL, ldTripURL string
	vehicleEvery, tripEvery time.Duration
	bounds                  *GeoBounds // keep only vehicles inside (Renfe covers all of Spain)
	// staticURL is the operator's static GTFS zip, imported daily into the
	// timetable the poller uses; staticBBox cuts it down like --bbox.
	staticURL, staticBBox string
	staticRouteFilter     string
	staticHeaders         map[string]string
	bundle                string // zip of src/data/gtfs used while the operator's is much worse
	// noHistory: keep no station visits or cancellations for the history
	// database (AMB buses: about 750 000 stop visits a day, too many to store
	// as rows); the live line view and departures still use the feed.
	noHistory bool
	// geotrenURL: FGC's train series and occupancy dataset, every fgcGeotrenEvery.
	geotrenURL string
	// renfeMapURL / renfeMapLDURL: Renfe's unofficial public visor feeds (ARRIBO_RENFE_MAP=1).
	renfeMapURL, renfeMapLDURL string
	// authHeader supplies an optional Authorization header (e.g. TRAM OAuth2 Bearer).
	authHeader func(context.Context) (string, error)
	// tmbMetroURL: TMB iTransit Metro JSON endpoint, polled every tmbMetroEvery.
	tmbMetroURL string
	rtHooks
}

// rtPoller polls one rtSource.
type rtPoller struct {
	src                                      rtSource
	snap                                     atomic.Pointer[rtSnapshot]
	alerts                                   atomic.Pointer[[]railAlert]        // latest service alerts (railalerts.go)
	geotren                                  atomic.Pointer[map[string]fgcUnit] // FGC units by vehicle id (fgcgeotren.go)
	renfeMap                                 atomic.Pointer[renfeMapSnapshot]   // Renfe visor platforms/units/accessibility (renfemap.go)
	mu                                       sync.Mutex                         // guards trips between the two loops
	trip                                     map[string]int32
	trips                                    int
	terr                                     string
	synthVehicles                            []rtVehicle // predicted positions synthesized from trip_updates (TRAM)
	tripsFetchedAt                           time.Time
	tripFeedTS                               uint64
	tt                                       *rtTimetable           // imported timetable, for feeds without delays (nil if absent)
	ttMod                                    time.Time              // modification time of the open timetable file
	logNext                                  bool                   // log the next snapshot (after a timetable opens)
	visits                                   *railVisitTracker      // station visits from trip updates (run goroutine only)
	pending                                  []railVisit            // closed visits waiting for the worker (guarded by mu)
	pendingCancels                           []railCancel           // cancelled trips waiting for the worker (guarded by mu)
	pendingPlatforms                         []railPlatformSighting // platform announcements waiting for the worker (guarded by mu)
	pendingGaps                              []*Obj                 // position losses waiting for the worker (guarded by mu; railgaps.go)
	speeds                                   *speedTracker          // runs between stations (poller goroutine only; speeds.go)
	pendingSpeeds                            map[speedKey]*speedSum // finished runs waiting for the worker (guarded by mu)
	gapDet                                   *GpsGapDetector        // this operator's position-loss detector (poller goroutine only)
	platSeen                                 map[string]int64       // trip+station already counted (poll goroutine only)
	closedVisits, droppedVisits, implausible int                    // counters (guarded by mu)
	computed                                 int                    // delays derived from predicted times in the last trip feed
	computedTrips                            map[string]bool        // which trips those were (guarded by mu; replaced, never mutated)
	canceled                                 map[string]bool        // trips marked CANCELED in the last trip feed (guarded by mu; replaced, never mutated)
	tripVehicles                             map[string]string      // see rtSnapshot.TripVehicles (guarded by mu; replaced, never mutated)
	tripRunning                              map[string]bool        // see rtSnapshot.TripRunning (as above)
	ambHeadways                              map[string]int64       // until the line's next trip, by trip; the poll's own
	ldDelays                                 map[string]int32       // LD trip updates: train number -> delay seconds (guarded by mu)
	ldTripsErr                               string                 // guarded by mu
	ldTripsFetchedAt                         time.Time              // guarded by mu
	ldTripFeedTS                             uint64                 // guarded by mu
	tripStops                                map[string][]string    // stops each trip update named in the last trip feed (guarded by mu; replaced, never mutated)
	guard                                    *upstreamBackoff       // injectable backoff tracker (defaults to upstreamGuard)
}

func (p *rtPoller) backoffGuard() *upstreamBackoff {
	if p != nil && p.guard != nil {
		return p.guard
	}
	return upstreamGuard
}

var cataloniaBounds = GeoBounds{MinLat: 40.5, MaxLat: 42.9, MinLon: 0.15, MaxLon: 3.4}

const (
	rtMaxBody       = 32 << 20
	rtBufPoolMaxCap = 4 << 20 // drop pooled fetch buffers larger than 4 MiB
	rtMaxBackoff    = 5 * time.Minute
	rtMaxRedirects  = 10
)

var rtBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

func getRTBuf(contentLength int64) *bytes.Buffer {
	buf := rtBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if contentLength > 0 && contentLength <= rtMaxBody {
		// Pre-grow with MinRead headroom so ReadFrom hits EOF without reallocating.
		want := int(contentLength) + bytes.MinRead
		if buf.Cap() < want {
			buf.Grow(want)
		}
	}
	return buf
}

func putRTBuf(buf *bytes.Buffer) {
	if buf == nil {
		return
	}
	if buf.Cap() > rtBufPoolMaxCap {
		return
	}
	buf.Reset()
	rtBufPool.Put(buf)
}

var (
	errBlockedOutboundAddress = errors.New("refused connection to non-public address")
	cgnatPrefix               = netip.MustParsePrefix("100.64.0.0/10")
	thisNetPrefix             = netip.MustParsePrefix("0.0.0.0/8")
)

// isBlockedOutboundIP reports whether ip is non-public (loopback, private,
// link-local, multicast, unspecified, CGNAT, or scoped) and must not be dialed
// by outbound real-time HTTP clients.
func isBlockedOutboundIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
		return true
	}
	return cgnatPrefix.Contains(ip) || thisNetPrefix.Contains(ip)
}

// newSafeDialContext wraps dialer so every outbound TCP dial resolves the host
// once, refuses any non-public IP, and dials the validated IP directly (which
// also prevents DNS rebinding between resolution and connect).
func newSafeDialContext(dialer *net.Dialer, lookup func(context.Context, string, string) ([]netip.Addr, error)) func(context.Context, string, string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	}
	return newSafeDialContextWithDial(dialer.DialContext, lookup)
}

func newSafeDialContextWithDial(dialFn func(context.Context, string, string) (net.Conn, error), lookup func(context.Context, string, string) ([]netip.Addr, error)) func(context.Context, string, string) (net.Conn, error) {
	if dialFn == nil {
		dialFn = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if isBlockedOutboundIP(ip) {
				return nil, errBlockedOutboundAddress
			}
			return dialFn(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		lookupNet := "ip"
		switch network {
		case "tcp4", "udp4":
			lookupNet = "ip4"
		case "tcp6", "udp6":
			lookupNet = "ip6"
		}
		ips, err := lookup(ctx, lookupNet, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("no addresses resolved")
		}
		for _, ip := range ips {
			if isBlockedOutboundIP(ip) {
				return nil, errBlockedOutboundAddress
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := dialFn(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

// newRTTransport builds a bounded outbound HTTP transport for rtHTTP with
// TLS 1.2 minimum and private/loopback IP dial blocking on every hop.
func newRTTransport() *http.Transport {
	tr := newTransport(nil)
	tr.DialContext = newSafeDialContext(&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}, nil)
	return tr
}

// rtCheckRedirect enforces a redirect cap, allows only https redirect targets
// (blocking HTTPS-to-HTTP downgrades and userinfo), and strips credential
// headers whenever a redirect crosses origin boundaries.
func rtCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= rtMaxRedirects {
		return fmt.Errorf("stopped after %d redirects", rtMaxRedirects)
	}
	if req == nil || req.URL == nil || req.URL.User != nil {
		return errors.New("invalid redirect target")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" {
		if len(via) > 0 {
			prev := via[len(via)-1]
			if prev != nil && prev.URL != nil && strings.EqualFold(prev.URL.Scheme, "https") {
				return errors.New("refused redirect downgrade from https")
			}
		}
		return errors.New("unsupported redirect scheme")
	}
	if len(via) == 0 {
		return nil
	}
	initial := via[0]
	if initial == nil || !gtfsSameOrigin(req.URL, initial.URL) {
		for _, h := range []string{
			"ApiKey",
			"X-Api-Key",
			"Authorization",
			"Proxy-Authorization",
			"Cookie",
			"Cookie2",
			"Referer",
			"Www-Authenticate",
		} {
			req.Header.Del(h)
		}
	}
	return nil
}

var rtHTTP = &http.Client{
	Transport:     newRTTransport(),
	CheckRedirect: rtCheckRedirect,
	Timeout:       20 * time.Second,
}

// rtFetch GETs url and returns the body. Errors never include the URL.
func rtFetch(ctx context.Context, url string) ([]byte, error) {
	return rtFetchAuth(ctx, url, "")
}

// rtFetchAuth GETs url with an optional Authorization header. Errors never
// include the URL or credentials.
func rtFetchAuth(ctx context.Context, url, auth string) ([]byte, error) {
	return rtFetchAuthWithNow(ctx, url, auth, upstreamGuard.now)
}

func rtFetchDirect(ctx context.Context, url, auth string, nowFn func() time.Time) ([]byte, error) {
	now := time.Now()
	if nowFn != nil {
		now = nowFn()
	}
	if err := fgcRequests.take(url, now); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("bad request")
	}
	req.Header.Set("User-Agent", "arribo-gtfsrt/1")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	res, err := rtHTTP.Do(req)
	if err != nil {
		return nil, errors.New(nodeErrMessage(err))
	}
	defer res.Body.Close()
	fgcRequests.answered(url, res.StatusCode, res.Header, now)
	if res.StatusCode != http.StatusOK {
		ra, hasRA := parseRetryAfter(res.Header.Get("Retry-After"), now, rtMaxBackoff)
		return nil, &upstreamHTTPError{StatusCode: res.StatusCode, RetryAfter: ra, HasRetry: hasRA}
	}
	if res.ContentLength > rtMaxBody {
		return nil, errors.New("body too large")
	}
	buf := getRTBuf(res.ContentLength)
	defer putRTBuf(buf)
	if _, err := buf.ReadFrom(io.LimitReader(res.Body, rtMaxBody+1)); err != nil {
		return nil, errors.New(nodeErrMessage(err))
	}
	if buf.Len() > rtMaxBody {
		return nil, errors.New("body too large")
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out, nil
}

var errRTSubfeedCooldown = errors.New("upstream in cooldown")

// rtFetchGuarded fetches rawURL with per-subfeed upstreamGuard backoff keyed by
// key. When key is in cooldown it skips outbound HTTP requests and returns
// errRTSubfeedCooldown without extending the failure counter. Caller
// context.Canceled errors never activate or extend cooldowns. Errors never
// include the URL or credentials.
func (p *rtPoller) rtFetchGuarded(ctx context.Context, key, rawURL string, normalEvery time.Duration) ([]byte, error) {
	guard := p.backoffGuard()
	if guard.inCooldown(key) {
		return nil, errRTSubfeedCooldown
	}
	b, err := rtFetchAuthWithNow(ctx, rawURL, "", guard.now)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			status, ra, hasRA := upstreamErrorMeta(err)
			if isRetryableHTTPStatus(status) || status == 0 {
				if normalEvery <= 0 {
					normalEvery = 30 * time.Second
				}
				maxBackoff := rtMaxBackoff
				if normalEvery*8 > maxBackoff {
					maxBackoff = normalEvery * 8
				}
				guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
					Base: normalEvery * 2,
					Min:  normalEvery,
					Max:  maxBackoff,
				})
			}
		}
		return nil, err
	}
	guard.recordSuccess(key)
	return b, nil
}

func fixedURL(u string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return u, nil }
}

func isTrustedFGCHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	return h == "fgc.cat" || strings.HasSuffix(h, ".fgc.cat")
}

// validateFGCFileURL ensures an FGC catalog file URL uses https, has no
// userinfo, and points at a trusted FGC host.
func validateFGCFileURL(raw string) error {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return errors.New("untrusted fgc file url")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return errors.New("untrusted fgc file url")
	}
	if !isTrustedFGCHost(u.Hostname()) {
		return errors.New("untrusted fgc file url")
	}
	return nil
}

// fgcFileURL resolves an FGC Opendatasoft GTFS-RT dataset to its .pb file
// URL (the dataset holds one record whose "file" field points at it). The
// URL is cached; a failed fetch clears it so it is looked up again.
func fgcFileURL(dataset string) (resolve func(context.Context) (string, error), invalidate func()) {
	var mu sync.Mutex
	cached := ""
	resolve = func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != "" {
			return cached, nil
		}
		b, err := rtFetch(ctx, "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/"+dataset+"/records?limit=1")
		if err != nil {
			return "", err
		}
		var rec struct {
			Results []struct {
				File struct {
					URL string `json:"url"`
				} `json:"file"`
			} `json:"results"`
		}
		if json.Unmarshal(b, &rec) != nil || len(rec.Results) == 0 || rec.Results[0].File.URL == "" {
			return "", errors.New("dataset record has no file url")
		}
		if err := validateFGCFileURL(rec.Results[0].File.URL); err != nil {
			return "", err
		}
		cached = rec.Results[0].File.URL
		return cached, nil
	}
	invalidate = func() { mu.Lock(); cached = ""; mu.Unlock() }
	return resolve, invalidate
}

// fetchResolved resolves a source URL and fetches it, invalidating the cached
// URL (or OAuth token) when either step fails.
func fetchResolved(ctx context.Context, resolve func(context.Context) (string, error), reset func()) ([]byte, error) {
	return fetchResolvedAuth(ctx, resolve, reset, nil)
}

// fetchResolvedAuth resolves a source URL and fetches it. It invokes reset
// only on HTTP 401/403 auth failures (or explicit 404/410 URL-not-found
// resolution errors when authFn is nil), never on HTTP 429 or 5xx responses.
func fetchResolvedAuth(ctx context.Context, resolve func(context.Context) (string, error), reset func(), authFn func(context.Context) (string, error)) ([]byte, error) {
	u, err := resolve(ctx)
	if err != nil {
		if reset != nil && !isUpstreamRetryableError(err) {
			reset()
		}
		return nil, err
	}
	auth := ""
	if authFn != nil {
		auth, err = authFn(ctx)
		if err != nil {
			if reset != nil && isUpstreamAuthError(err) {
				reset()
			}
			return nil, err
		}
	}
	b, err := rtFetchAuth(ctx, u, auth)
	if err != nil {
		if reset != nil && (isUpstreamAuthError(err) || (authFn == nil && isUpstreamNotFoundError(err))) {
			reset()
		}
		return nil, err
	}
	return b, nil
}

func defaultRtSources() []rtSource {
	fgcVP, fgcVPReset := fgcFileURL("vehicle-positions-gtfs_realtime")
	fgcTU, fgcTUReset := fgcFileURL("trip-updates-gtfs_realtime")
	fgcAL, fgcALReset := fgcFileURL("alerts-gtfs_realtime")
	renfeFlota, renfeFlotaLD := "", ""
	if renfeMapEnabled() {
		renfeFlota, renfeFlotaLD = renfeFlotaURL, renfeFlotaLDURL
	}
	srcs := []rtSource{
		{
			AgencyID: "renfe_rodalies", Mode: "rail",
			vehicleURL:   fixedURL("https://gtfsrt.renfe.com/vehicle_positions.pb"),
			tripURL:      fixedURL("https://gtfsrt.renfe.com/trip_updates.pb"),
			alertURL:     fixedURL("https://gtfsrt.renfe.com/alerts.pb"),
			ldVehicleURL: renfeLDVehicleURL, ldTripURL: renfeLDTripURL,
			renfeMapURL: renfeFlota, renfeMapLDURL: renfeFlotaLD,
			vehicleEvery: 30 * time.Second, tripEvery: 30 * time.Second,
			bounds:     &cataloniaBounds,
			staticURL:  "https://ssl.renfe.com/ftransit/Fichero_CER_FOMENTO/fomento_transit.zip",
			staticBBox: "40.5,42.9,0.15,3.4",
		},
		{
			// FGC allows 5,000 requests a day: positions every 30 s (2,880) and
			// trip updates every 90 s (960) at most; fgcbudget.go keeps the count.
			AgencyID: "fgc", Mode: "rail",
			vehicleURL:   fgcVP,
			vehicleReset: fgcVPReset,
			tripURL:      fgcTU,
			tripReset:    fgcTUReset,
			alertURL:     fgcAL,
			alertReset:   fgcALReset,
			vehicleEvery: 30 * time.Second, tripEvery: 90 * time.Second,
			staticURL:  "https://www.fgc.cat/google/google_transit.zip",
			geotrenURL: fgcGeotrenURL,
		},
	}
	srcs[1] = fgcQuota(srcs[1])
	if amb, ok := ambSource(); ok {
		srcs = append(srcs, amb)
	}
	srcs = append(srcs, tramSources()...)
	if tmb, ok := tmbSource(); ok {
		srcs = append(srcs, tmb)
	}
	if gir, ok := gironaSource(); ok {
		srcs = append(srcs, gir)
	}
	srcs = append(srcs, moventisNapSources()...)
	if gb, ok := gencatBusSource(); ok {
		srcs = append(srcs, gb)
	}
	if tgn, ok := emtTarragonaSource(); ok {
		srcs = append(srcs, tgn)
	}
	if reu, ok := reusSource(); ok {
		srcs = append(srcs, reu)
	}
	srcs = renfeSources(append(srcs, cataloniaUrbanSources()...))
	return srcs
}

// pollTrips refreshes trip-level delays.
// syncTimetable acquires the imported timetable from the shared process-wide
// pool when the file appears or is replaced by a refresh; sharedRailTT owns
// handle closure (with a grace period on refresh) so a refresh never breaks a
// lookup in progress.
func (p *rtPoller) syncTimetable(ctx context.Context) {
	path := gtfsTimetablePath(p.src.AgencyID)
	fi, err := os.Stat(path)
	if err != nil {
		return
	}
	if p.tt != nil && fi.ModTime().Equal(p.ttMod) {
		return
	}
	tt, err := sharedRailTT.get(p.src.AgencyID)
	if err != nil || tt == nil {
		log.Printf("[GTFS-RT] %s: timetable not opened: %v", p.src.AgencyID, err)
		return
	}
	p.tt, p.ttMod = tt, fi.ModTime()
	if routes, err := tt.catalogRoutes(ctx); err == nil {
		if len(routes) == 0 && hasNonEmptyRtCatalog(p.src.AgencyID) {
			log.Printf("[GTFS-RT] %s: timetable has 0 routes; preserving existing catalog", p.src.AgencyID)
		} else {
			op := &rtCatalogOp{AgencyID: p.src.AgencyID, Mode: p.src.Mode, Lines: routes}
			if profiles, err := tt.lineProfiles(ctx); err == nil {
				op.Profiles = profilesByCode(profiles, operatorInfo{ID: p.src.AgencyID, Mode: p.src.Mode})
			} else {
				log.Printf("[GTFS-RT] %s: line profiles not read: %v", p.src.AgencyID, err)
			}
			if p.src.AgencyID == movLleidaAgencyID {
				op = mergeLleidaInterurbanCatalog(op)
			}
			if p.src.AgencyID == movSarbusAgencyID {
				op = normalizeMovSarbusCatalog(op)
			}
			storeRTCatalog(p.src.AgencyID, op.packPaths())
			syncSecondaryRtCatalogs(p.src.AgencyID)
		}
	} else {
		log.Printf("[GTFS-RT] %s: timetable lines not read: %v", p.src.AgencyID, err)
	}
	p.logNext = true
	log.Printf("[GTFS-RT] %s: timetable opened (%s)", p.src.AgencyID, fi.ModTime().UTC().Format(time.RFC3339))
}

func (p *rtPoller) pollTrips(ctx context.Context) error {
	p.syncTimetable(ctx)
	if p.src.tripURL == nil {
		return nil
	}
	p.pollLDTrips(ctx)
	total, computed := 0, 0
	computedTrips := map[string]bool{}
	var tripVehicles map[string]string
	if p.src.vehicleURL == nil {
		tripVehicles = map[string]string{}
	}
	canceled := map[string]bool{}
	var tripStops map[string][]string // stops (platforms, for FGC) each trip update names
	keepAllTripStops := p.src.AgencyID == "fgc"
	if keepAllTripStops {
		tripStops = map[string][]string{}
	}
	var cancels []railCancel // announced cancellations for the history database
	var synthVeh []rtVehicle
	var tripFeedTS uint64
	var ambRunning map[string]bool
	delays, err := func() (map[string]int32, error) {
		b, err := fetchResolvedAuth(ctx, p.src.tripURL, p.src.tripReset, p.src.authHeader)
		if err != nil {
			return nil, err
		}
		fm, err := p.decodeFeed(ctx, b)
		if err != nil {
			return nil, err
		}
		tripFeedTS = fm.Header.Timestamp
		if !p.src.noHistory {
			p.trackVisits(ctx, fm)
		}
		out := map[string]int32{}
		if p.src.AgencyID == ambAgencyID {
			ambRunning = ambRunningTrips(fm)
			p.keepHeadways(fm)
		}
		for _, e := range fm.Entities {
			if e.IsDeleted || e.TripUpdate == nil || e.TripUpdate.Trip.TripID == "" {
				continue
			}
			total++
			// A cancelled trip (schedule_relationship CANCELED) has no delay:
			// departure boards and the planner must not offer it as running.
			if e.TripUpdate.Trip.ScheduleRelationship == gtfsTripCanceled {
				canceled[e.TripUpdate.Trip.TripID] = true
				if c, ok := cancelFor(ctx, p.tt, p.src.AgencyID, e.TripUpdate.Trip, time.Now()); ok {
					cancels = append(cancels, c)
				}
				continue
			}
			if tripVehicles != nil && e.TripUpdate.Vehicle != nil && tripUpdateSoon(e.TripUpdate, fm.Header.Timestamp) {
				id := e.TripUpdate.Vehicle.Label
				if id == "" {
					id = e.TripUpdate.Vehicle.ID
				}
				if id != "" {
					tripVehicles[e.TripUpdate.Trip.TripID] = id
				}
			}
			if keepAllTripStops {
				for _, s := range e.TripUpdate.StopTimeUpdates {
					if s.StopID != "" {
						tripStops[e.TripUpdate.Trip.TripID] = append(tripStops[e.TripUpdate.Trip.TripID], s.StopID)
					}
				}
			}
			// Some feeds (FGC) send predicted times only, no delay: those
			// delays need the static timetable (slice 3).
			var tripDelay *int32
			if d := tripUpdateDelay(e.TripUpdate); d != nil {
				out[e.TripUpdate.Trip.TripID] = *d
				tripDelay = d
			} else if d := tripUpdateComputedDelay(ctx, p.tt, e.TripUpdate); d != nil {
				out[e.TripUpdate.Trip.TripID] = *d
				computedTrips[e.TripUpdate.Trip.TripID] = true
				computed++
				tripDelay = d
			}
			if tripDelay != nil && p.src.AgencyID == ambAgencyID && ambRunning[e.TripUpdate.Trip.TripID] && p.lostTrip(ctx, e.TripUpdate, *tripDelay, time.Now()) {
				// The next bus under this trip's name: nobody knows where its own is.
				delete(out, e.TripUpdate.Trip.TripID)
				delete(tripVehicles, e.TripUpdate.Trip.TripID)
				liveDelaysLive.discard(ambAgencyID, e.TripUpdate.Trip.TripID, time.Now())
				continue
			}
			if tripDelay != nil && p.src.noHistory && (p.src.AgencyID == ambAgencyID || isTramAgency(p.src.AgencyID)) {
				if p.src.AgencyID == ambAgencyID && !p.ambDelayCounts(ctx, e.TripUpdate, *tripDelay, ambRunning, time.Now()) {
					continue
				}
				p.recordTripDelay(ctx, e.TripUpdate, *tripDelay)
			}
		}
		if isTramAgency(p.src.AgencyID) {
			synthVeh = tramVehiclesFromFeed(ctx, p.src.AgencyID, p.tt, fm, out, computedTrips, time.Now())
			busSpeedsLive.Load().observeTram(ctx, p.src.AgencyID, p.tt, fm, time.Now().Unix())
		}
		gpsTripsLive.Load().nameTrips(p.src.AgencyID, tripVehicles, time.Now())
		p.noteFeedArrivals(ctx, fm, out, tripVehicles, ambRunning, time.Now())
		return out, nil
	}()
	if err == nil && !p.src.noHistory {
		p.queueCancels(cancels)
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.terr = err.Error()
		if !rtTripFeedFresh(p.src.AgencyID, p.tripsFetchedAt, p.tripFeedTS, now) {
			p.trip = nil
			p.trips = 0
			p.computed = 0
			p.computedTrips = nil
			p.canceled = nil
			p.tripVehicles, p.tripRunning = nil, nil
			p.tripStops = nil
			p.synthVehicles = nil
		}
		return err
	}
	p.trip, p.trips, p.computed, p.computedTrips, p.canceled, p.terr = delays, total, computed, computedTrips, canceled, ""
	p.tripVehicles, p.tripRunning = tripVehicles, ambRunning
	p.tripStops = tripStops
	p.tripsFetchedAt = now
	p.tripFeedTS = tripFeedTS
	if isTramAgency(p.src.AgencyID) {
		p.synthVehicles = synthVeh
	}
	return nil
}

// tripUpdateDelay is the trip-level delay, else the first stop event's.
func tripUpdateDelay(tu *TripUpdate) *int32 {
	if tu.hasDelay {
		return &tu.Delay
	}
	for _, s := range tu.StopTimeUpdates {
		if s.Arrival != nil && s.Arrival.hasDelay {
			return &s.Arrival.Delay
		}
		if s.Departure != nil && s.Departure.hasDelay {
			return &s.Departure.Delay
		}
	}
	return nil
}

// pollVehicles refreshes positions and publishes a new snapshot.
func (p *rtPoller) pollVehicles(ctx context.Context) error {
	snap := &rtSnapshot{AgencyID: p.src.AgencyID, FetchedAt: time.Now()}
	var synth []rtVehicle
	var tripTS uint64
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		snap.TripDelays, snap.TripUpdates, snap.Computed, snap.ComputedTrips, snap.TripsErr = p.trip, p.trips, p.computed, p.computedTrips, p.terr
		snap.TripsFetchedAt = p.tripsFetchedAt
		snap.TripFeedTimestamp = p.tripFeedTS
		snap.LDTripsFetchedAt = p.ldTripsFetchedAt
		snap.LDTripFeedTimestamp = p.ldTripFeedTS
		snap.TripVehicles, snap.TripRunning = p.tripVehicles, p.tripRunning
		if u := p.geotren.Load(); u != nil {
			snap.Units = *u
		}
		if rm := p.renfeMap.Load(); rm != nil {
			snap.RenfeMap = rm
		}
		snap.Canceled = p.canceled
		snap.TripStops = p.tripStops
		synth = p.synthVehicles
		tripTS = p.tripFeedTS
	}()
	if p.src.vehicleURL == nil {
		// No vehicle-positions feed (AMB): carry the trip updates.
		if len(synth) > 0 {
			snap.Vehicles = synth
			snap.FeedTimestamp = tripTS
		}
		snap.addOutsideDelays(time.Now())
		snap.addGpsTrips(ctx, p.tt, time.Now())
		p.snap.Store(snap)
		return nil
	}
	fm, err := func() (*FeedMessage, error) {
		b, err := fetchResolvedAuth(ctx, p.src.vehicleURL, p.src.vehicleReset, p.src.authHeader)
		if err != nil {
			return nil, err
		}
		return p.decodeFeed(ctx, b)
	}()
	if err != nil {
		// Keep the last good vehicles, marked with the error; their
		// ObservedAt says how old they are.
		if prev := p.snap.Load(); prev != nil {
			snap.Vehicles, snap.FeedTimestamp = prev.Vehicles, prev.FeedTimestamp
		}
		snap.VehiclesErr = err.Error()
		snap.fillTramPredictions(synth, tripTS, time.Now())
		p.snap.Store(snap)
		return err
	}
	snap.FeedTimestamp = fm.Header.Timestamp
	for _, e := range fm.Entities {
		vp := e.Vehicle
		if e.IsDeleted || vp == nil || vp.Position == nil {
			continue
		}
		lat, lon := float64(vp.Position.Latitude), float64(vp.Position.Longitude)
		if p.src.bounds != nil && !p.src.bounds.contains(lat, lon) {
			continue
		}
		v := rtVehicle{AgencyID: p.src.AgencyID, Mode: p.src.Mode, Lat: lat, Lon: lon, StopID: vp.StopID}
		if vp.Vehicle != nil {
			v.VehicleID, v.Label = vp.Vehicle.ID, vp.Vehicle.Label
		}
		if vp.Trip != nil {
			v.TripID, v.RouteID = vp.Trip.TripID, vp.Trip.RouteID
		}
		if vp.hasCurrentStatus {
			v.CurrentStatus = enumName(vp.CurrentStatus, vehicleStatusNames)
		}
		if vp.hasTimestamp {
			v.ObservedAt = int64(vp.Timestamp)
		}
		if d, ok := snap.TripDelays[v.TripID]; ok && v.TripID != "" {
			d := d
			v.DelaySec, v.HasDelayFromTripUpdate = &d, true
			v.DelayComputed = snap.ComputedTrips[v.TripID]
		}
		p.describeVehicle(ctx, &v)
		snap.Vehicles = append(snap.Vehicles, v)
	}
	snap.fillTramPredictions(synth, tripTS, time.Now())
	p.appendLDVehicles(ctx, snap)
	p.notePlatforms(snap.Vehicles, time.Now())
	p.noteGaps(snap)
	p.noteSpeeds(ctx, snap)
	p.appendVisorVehicles(ctx, snap, time.Now())
	p.snap.Store(snap)
	return nil
}

// describeVehicle adds the line code and the station name from the
// imported timetable. Without a timetable line for the trip, the label's
// prefix ("R2S-28385" -> "R2S") is used only when it is one of the
// operator's catalog lines, so a label is never taken for a line it isn't.
// Runs on the poller's goroutine, which owns the timetable handle; the
// server only ever reads the finished snapshot.
func (p *rtPoller) describeVehicle(ctx context.Context, v *rtVehicle) {
	v.DirectionID = -1
	if p.tt != nil {
		if v.TripID != "" {
			v.LineCode = p.tt.tripLine(ctx, v.TripID)
			v.DirectionID = p.tt.tripDirection(ctx, v.TripID)
		}
		if v.StopID != "" {
			v.StopName = p.tt.stopName(ctx, v.StopID)
		}
	}
	if v.LineCode == "" {
		v.LineCode = catalogLineFromLabel(p.src.AgencyID, v.Label)
	}
}

// catalogLineFromLabel is the label's prefix before '-' when the operator's
// catalog has a line with that code, else "".
func catalogLineFromLabel(agencyID, label string) string {
	i := strings.IndexByte(label, '-')
	if i <= 0 {
		return ""
	}
	prefix := label[:i]
	c, ok := rtCatalog.Load(agencyID)
	if !ok {
		return ""
	}
	for _, r := range c.(*rtCatalogOp).Lines {
		if r.Code == prefix {
			return prefix
		}
	}
	return ""
}

// rtNextInterval computes the next poll delay for a GTFS-RT feed. On success
// it clears backoff state and returns normalEvery; on error it applies capped
// exponential backoff with full jitter and honors Retry-After metadata.
func rtNextInterval(guard *upstreamBackoff, key string, normalEvery time.Duration, err error) time.Duration {
	if guard == nil {
		guard = upstreamGuard
	}
	if normalEvery <= 0 {
		normalEvery = 30 * time.Second
	}
	if err == nil {
		guard.recordSuccess(key)
		return normalEvery
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	maxBackoff := rtMaxBackoff
	if normalEvery*8 > maxBackoff {
		maxBackoff = normalEvery * 8
	}
	return guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
		Base: normalEvery * 2,
		Min:  normalEvery,
		Max:  maxBackoff,
	})
}

// run polls until ctx ends. The first poll of each kind starts at once
// (trip updates first, so the first snapshot can carry delays).
func (p *rtPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	guard := p.backoffGuard()
	tripKey := "rt:" + p.src.AgencyID + ":trips"
	vehKey := "rt:" + p.src.AgencyID + ":vehicles"
	alertKey := "rt:" + p.src.AgencyID + ":alerts"
	geoKey := "rt:" + p.src.AgencyID + ":geotren"
	rmKey := "rt:" + p.src.AgencyID + ":renfemap"
	tmbKey := "rt:" + p.src.AgencyID + ":tmbmetro"

	safePoll := func(name string, fn func() error) (err error) {
		if recoverRun("GTFS-RT:"+p.src.AgencyID+":"+name, func() {
			err = fn()
		}) {
			err = errRecoveredPanic
		}
		return err
	}

	tripErr := safePoll("trips", func() error { return p.pollTrips(ctx) })
	var rmErr error
	if p.src.renfeMapURL != "" || p.src.renfeMapLDURL != "" {
		rmErr = safePoll("renfemap", func() error { return p.pollRenfeMap(ctx) })
	}
	vehErr := safePoll("vehicles", func() error { return p.pollVehicles(ctx) })
	var geoErr error
	if p.src.geotrenURL != "" {
		geoErr = safePoll("geotren", func() error { return p.pollGeotren(ctx) })
	}
	var tmbErr error
	if p.src.tmbMetroURL != "" {
		tmbErr = safePoll("tmbmetro", func() error { return p.pollTmbMetro(ctx) })
	}
	alertErr := safePoll("alerts", func() error { return p.pollAlerts(ctx) })
	recoverRun("GTFS-RT:"+p.src.AgencyID+":logSnapshot", p.logSnapshot)

	vt := time.NewTimer(rtNextInterval(guard, vehKey, p.every(p.src.vehicleEvery), vehErr))
	tt := time.NewTimer(rtNextInterval(guard, tripKey, p.every(p.src.tripEvery), tripErr))
	at := time.NewTimer(rtNextInterval(guard, alertKey, p.every(railAlertEvery), alertErr))
	defer vt.Stop()
	defer tt.Stop()
	defer at.Stop()

	var gt *time.Timer
	var geoC <-chan time.Time
	if p.src.geotrenURL != "" {
		gt = time.NewTimer(rtNextInterval(guard, geoKey, p.every(fgcGeotrenEvery), geoErr))
		defer gt.Stop()
		geoC = gt.C
	}
	var rt *time.Timer
	var rmC <-chan time.Time
	if p.src.renfeMapURL != "" || p.src.renfeMapLDURL != "" {
		rt = time.NewTimer(rtNextInterval(guard, rmKey, renfeMapEvery, rmErr))
		defer rt.Stop()
		rmC = rt.C
	}
	var mt *time.Timer
	var tmbC <-chan time.Time
	if p.src.tmbMetroURL != "" {
		mt = time.NewTimer(rtNextInterval(guard, tmbKey, tmbMetroEvery, tmbErr))
		defer mt.Stop()
		tmbC = mt.C
	}
	polls := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tt.C:
			err := safePoll("trips", func() error { return p.pollTrips(ctx) })
			tt.Reset(rtNextInterval(guard, tripKey, p.every(p.src.tripEvery), err))
		case <-at.C:
			err := safePoll("alerts", func() error { return p.pollAlerts(ctx) })
			at.Reset(rtNextInterval(guard, alertKey, p.every(railAlertEvery), err))
		case <-geoC:
			err := safePoll("geotren", func() error { return p.pollGeotren(ctx) })
			gt.Reset(rtNextInterval(guard, geoKey, p.every(fgcGeotrenEvery), err))
		case <-rmC:
			err := safePoll("renfemap", func() error { return p.pollRenfeMap(ctx) })
			rt.Reset(rtNextInterval(guard, rmKey, renfeMapEvery, err))
		case <-tmbC:
			err := safePoll("tmbmetro", func() error { return p.pollTmbMetro(ctx) })
			mt.Reset(rtNextInterval(guard, tmbKey, tmbMetroEvery, err))
		case <-vt.C:
			err := safePoll("vehicles", func() error { return p.pollVehicles(ctx) })
			vt.Reset(rtNextInterval(guard, vehKey, p.every(p.src.vehicleEvery), err))
			polls++
			// About every 10 minutes, and right after a timetable opens.
			if polls%20 == 0 || p.logNext {
				p.logNext = false
				recoverRun("GTFS-RT:"+p.src.AgencyID+":logSnapshot", p.logSnapshot)
			}
		}
	}
}

func (p *rtPoller) logSnapshot() {
	s := p.snap.Load()
	if s == nil {
		return
	}
	withDelay := 0
	for _, v := range s.Vehicles {
		if v.HasDelayFromTripUpdate {
			withDelay++
		}
	}
	msg := fmt.Sprintf("[GTFS-RT] %s: %d vehicles (%d with a trip delay), %d trip updates (%d with a delay, %d computed from the timetable)", s.AgencyID, len(s.Vehicles), withDelay, s.TripUpdates, len(s.TripDelays), s.Computed)
	if len(s.TripDelays) > 0 {
		ds := make([]int, 0, len(s.TripDelays))
		for _, d := range s.TripDelays {
			ds = append(ds, int(d))
		}
		sort.Ints(ds)
		msg += fmt.Sprintf("; trip delay s min/median/max %d/%d/%d", ds[0], ds[len(ds)/2], ds[len(ds)-1])
	}
	if s.LDLagSec > 0 {
		msg += fmt.Sprintf("; long-distance feed %d s behind the commuter feed: not shown", s.LDLagSec)
	} else if s.LDVehicles > 0 || s.LDDropped > 0 || s.LDErr != "" {
		msg += fmt.Sprintf("; long-distance feed: %d trains added, %d without a Rodalies trip", s.LDVehicles, s.LDDropped)
		if s.LDErr != "" {
			msg += ", error: " + s.LDErr
		}
	}
	if s.VisorVehicles > 0 {
		msg += fmt.Sprintf("; %d regional trains from Renfe's web map", s.VisorVehicles)
	}
	if s.VehiclesErr != "" {
		msg += "; vehicles error: " + s.VehiclesErr
	}
	if s.TripsErr != "" {
		msg += "; trip updates error: " + s.TripsErr
	}
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		msg += fmt.Sprintf("; station visits closed %d (queued %d, implausible %d, dropped %d)", p.closedVisits, len(p.pending), p.implausible, p.droppedVisits)
	}()
	log.Print(msg)
}

// gtfsRtPollers holds the running pollers (nil unless ARRIBO_GTFSRT=1).
// Worker-side: read under the worker lock.
var gtfsRtPollers []*rtPoller

// rtLivePollers publishes the running pollers to the server world, which
// reads their snapshots (/api/trains) without any lock or database access.
// nil while the pollers are off or stopped.
var rtLivePollers atomic.Pointer[[]*rtPoller]

// startGtfsRtPollers starts one poller per source when ARRIBO_GTFSRT=1 and
// returns a function that stops them and waits for them to finish.
func startGtfsRtPollers() (stop func()) {
	if os.Getenv("ARRIBO_GTFSRT") != "1" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	// A restarted worker starts a fresh set; the stopped pollers of the
	// previous one must not be counted or drained again.
	gtfsRtPollers = nil
	srcs := defaultRtSources()
	for _, src := range srcs {
		p := &rtPoller{src: src}
		gtfsRtPollers = append(gtfsRtPollers, p)
		wg.Add(1)
		go p.run(ctx, &wg)
	}
	wg.Add(1)
	go func(srcs []rtSource) {
		defer wg.Done()
		runTimetableRefresher(ctx, srcs)
	}(srcs)
	wg.Go(func() { keepPlannerReady(ctx) })
	live := append([]*rtPoller(nil), gtfsRtPollers...)
	rtLivePollers.Store(&live)
	log.Printf("[GTFS-RT] polling %d operators (ARRIBO_GTFSRT=1)", len(gtfsRtPollers))
	return func() {
		rtLivePollers.CompareAndSwap(&live, nil)
		cancel()
		wg.Wait()
	}
}

// rtMaxPending bounds the closed visits waiting for the worker; the oldest
// are dropped (and counted) beyond it.
const rtMaxPending = 5000

// trackVisits folds a trip-update feed into the station-visit tracker and
// queues the visits that closed. With bounds set (Renfe's feed covers all
// of Spain) only trips in the area count: trips in the imported timetable,
// else trips of vehicles last seen inside the bounds.
func (p *rtPoller) trackVisits(ctx context.Context, fm *FeedMessage) {
	if p.visits == nil {
		p.visits = newRailVisitTracker(p.src.AgencyID, p.src.Mode)
	}
	if p.src.bounds != nil {
		var inArea map[string]bool
		if p.tt == nil {
			inArea = map[string]bool{}
			if s := p.snap.Load(); s != nil {
				for _, v := range s.Vehicles {
					inArea[v.TripID] = true
				}
			}
		}
		kept := make([]Entity, 0, len(fm.Entities))
		for _, e := range fm.Entities {
			if e.TripUpdate == nil {
				continue
			}
			id := e.TripUpdate.Trip.TripID
			if (p.tt != nil && p.tt.hasTrip(ctx, id)) || (p.tt == nil && inArea[id]) {
				kept = append(kept, e)
			}
		}
		fm = &FeedMessage{Header: fm.Header, Entities: kept}
	}
	closed := p.visits.observe(ctx, time.Now(), p.tt, fm)
	if p.tt != nil {
		for i := range closed {
			closed[i].LineCode = p.tt.tripLine(ctx, closed[i].TripID)
			closed[i].StopName = p.tt.stopName(ctx, closed[i].StopID)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending = append(p.pending, closed...)
	if over := len(p.pending) - rtMaxPending; over > 0 {
		p.pending = append([]railVisit(nil), p.pending[over:]...)
		p.droppedVisits += over
	}
	p.closedVisits += len(closed)
	p.implausible = p.visits.Implausible
}

// takeRailVisits hands over the queued closed visits (for the worker).
func (p *rtPoller) takeRailVisits() []railVisit {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.pending
	p.pending = nil
	return out
}

// rtCatalogOp is one GTFS-RT operator's lines, read from its imported
// timetable and published for the line catalog. Immutable once stored.
type rtCatalogOp struct {
	AgencyID, Mode string
	Lines          []rtRoute
	Profiles       map[string]*rtLineProfile // line code -> profile (nil if not built)
}

// rtCatalog maps agency id -> *rtCatalogOp. Written by the pollers when a
// timetable (re)opens, read by the server's /api/lines without any lock or
// database access.
var rtCatalog sync.Map
