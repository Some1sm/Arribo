package main

// Real GPS for the Maresme / Empresa Casas lines (C-10, C-20, C-30, e11.1,
// e11.2, 865, C-12..C-22) from the AMB app's private API
// (api.ambmobilitat.cat/v2/bus/vehicles), the source behind AMB Mobilitat.
// Unlike AMB's open GTFS-RT, which carries no Casas line, this feed has the
// whole route of each line, well past the AMB fare zone into Mataró.
//
// GOVERNANCE: this uses the AMB app's reverse-engineered API key, which plan
// step 0.1 ruled out for production; the owner chose to enable it (2026-11-25).
// The key is read from AMB_API_KEY only (never committed) and the poller is
// off unless ARRIBO_AMB_VEHICLES=1 and the key is set. It is a revocable,
// ToS-grey stopgap until AMB grants an official key (data request, plan 0.5).
// See docs/research/catalonia-2026/13-amb-app-api-c10-gps.md.
//
// These positions are measured GPS: a bus carries isRealTime, not isEstimated.
// They replace the estimated (stop-prediction) positions from moventis.go for
// a line while AMB has it live; moventis.go still provides the per-stop boards.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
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
	ambVehURL           = "https://api.ambmobilitat.cat/v2/bus/vehicles"
	ambVehMaxAge        = 90 * time.Second // live GPS cutoff: older than this switches to dead-reckoning estimate
	ambVehCarryMax      = 10 * time.Minute // keep extrapolating from last live GPS up to this long between pings
	ambVehSaveGap       = 40 * time.Second // throttle disk snapshots of tracked buses
	ambDedupKm          = 6.0              // suppress Moventis stop-prediction estimate within this haversine radius of an AMB bus
	ambDedupAheadKm     = 8.5              // suppress Moventis stop-prediction estimate up to this far ahead along-route of an AMB bus
	ambCatalogMaxDistKm = 3.0              // maximum haversine distance from a route profile to attribute an AMB GPS bus
)

var ambVehGap = 20 * time.Second

// ambVeh is one bus of a followed line, from /bus/vehicles.
type ambVeh struct {
	Line       string    `json:"line"`
	Dir        int       `json:"dir"` // routeId's last digit (1/2); the moventis trayecto
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	VehID      string    `json:"vehId"`
	ObservedAt time.Time `json:"observedAt"`       // when AMB last returned this vehicle (zero falls back to snap.At)
	MoveAt     time.Time `json:"moveAt,omitempty"` // last time the vehicle moved > 10 m
	SpeedKmh   float64   `json:"speedKmh,omitempty"`
	Bearing    float64   `json:"bearing,omitempty"`
	HasBearing bool      `json:"hasBearing,omitempty"`
}

type ambTrackedVeh struct {
	Veh      ambVeh    `json:"veh"`
	MoveAt   time.Time `json:"moveAt"`
	MoveLat  float64   `json:"moveLat"`
	MoveLon  float64   `json:"moveLon"`
	SpeedKmh float64   `json:"speedKmh,omitempty"`
}

type ambTrackedFile struct {
	SavedAt time.Time                 `json:"savedAt"`
	Tracked map[string]*ambTrackedVeh `json:"tracked"`
}

type ambVehSnapshot struct {
	At     time.Time
	ByLine map[string][]ambVeh // keyed by ambNormLine(line)
}

type ambVehPoller struct {
	key       string
	cachePath string

	mu       sync.Mutex
	lastErr  string
	lastOK   time.Time
	lastSave time.Time
	dirty    bool // tracked map changed since last save
	count    int
	tracked  map[string]*ambTrackedVeh // keyed by ambNormLine(line)+"\x00"+vehID

	snap atomic.Pointer[ambVehSnapshot]
}

var ambVehLive atomic.Pointer[ambVehPoller]

var ambVehHTTP = &http.Client{
	Timeout:       20 * time.Second,
	Transport:     newTransport(nil),
	CheckRedirect: safeCheckRedirect,
}

// ambNormLine makes line codes from the two feeds comparable ("C-10"/"c10").
func ambNormLine(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", ""))
}

// startAmbVehiclesPoller follows AMB's live vehicle GPS when
// ARRIBO_AMB_VEHICLES=1 and AMB_API_KEY is set.
func startAmbVehiclesPoller() (stop func()) {
	if os.Getenv("ARRIBO_AMB_VEHICLES") != "1" {
		return func() {}
	}
	key := strings.TrimSpace(os.Getenv("AMB_API_KEY"))
	if key == "" {
		log.Printf("[AMB-GPS] ARRIBO_AMB_VEHICLES=1 but AMB_API_KEY is empty — off")
		return func() {}
	}
	cachePath := ""
	if dir := movCacheDir(); dir != "" {
		cachePath = filepath.Join(dir, "amb_tracked.json")
	}
	p := &ambVehPoller{key: key, cachePath: cachePath}
	if loaded := p.loadTracked(time.Now()); loaded > 0 {
		log.Printf("[AMB-GPS] restored %d tracked vehicles from %s", loaded, cachePath)
	}
	ambVehLive.Store(p)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)
	log.Printf("[AMB-GPS] polling %s every %s (ARRIBO_AMB_VEHICLES=1, font no oficial)", ambVehURL, ambVehGap)
	return func() {
		ambVehLive.CompareAndSwap(p, nil)
		cancel()
		wg.Wait()
		p.saveTracked(time.Now(), true)
	}
}

func (p *ambVehPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	const ambMaxBackoff = 5 * time.Minute
	backoffKey := "amb_veh:" + upstreamHostKey(ambVehURL)
	for {
		var err error
		if recoverRun("AMB-GPS", func() {
			err = p.poll(ctx)
		}) {
			err = errRecoveredPanic
		}
		delay := ambVehGap
		if err == nil {
			upstreamGuard.recordSuccess(backoffKey)
		} else {
			status, ra, hasRA := upstreamErrorMeta(err)
			if isRetryableHTTPStatus(status) || status == 0 {
				delay = upstreamGuard.recordFailureWithRetryAfter(backoffKey, status, ra, hasRA, upstreamBackoffConfig{
					Base: ambVehGap * 2,
					Min:  ambVehGap,
					Max:  ambMaxBackoff,
				})
			}
		}
		if !sleepWithContext(ctx, delay) {
			return
		}
	}
}

func (p *ambVehPoller) poll(ctx context.Context) error {
	body, err := p.fetch(ctx)
	if err != nil {
		msg := movErrText(err)
		var changed bool
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			changed = p.lastErr != msg
			p.lastErr = msg
		}()
		if changed && ctx.Err() == nil {
			log.Printf("[AMB-GPS] poll failed: %s", msg)
		}
		return err
	}
	v, err := parseJSON(body)
	if err != nil {
		var changed bool
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			changed = p.lastErr != "bad JSON"
			p.lastErr = "bad JSON"
		}()
		if changed {
			log.Printf("[AMB-GPS] poll failed: bad JSON")
		}
		return err
	}
	arr, _ := v.([]any)
	now := time.Now()
	var fresh []ambVeh
	for _, raw := range arr {
		o, _ := raw.(*Obj)
		if o == nil {
			continue
		}
		line := jsString(o.Get("line"))
		if line == "" {
			continue
		}
		lat, err1 := strconv.ParseFloat(jsString(o.Get("latitude")), 64)
		lon, err2 := strconv.ParseFloat(jsString(o.Get("longitude")), 64)
		if err1 != nil || err2 != nil || (lat == 0 && lon == 0) {
			continue
		}
		fresh = append(fresh, ambVeh{
			Line:       line,
			Dir:        ambDirFromRoute(jsString(o.Get("routeId"))),
			Lat:        lat,
			Lon:        lon,
			VehID:      jsString(o.Get("id")),
			ObservedAt: now,
		})
	}
	byLine := p.mergeAndSnapshot(fresh, now)
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: byLine})
	p.saveTracked(now, false)
	recordAmbDelays(byLine, now)
	if bg := busGapsLive.Load(); bg != nil {
		obsMs := float64(now.UnixMilli())
		for _, v := range fresh {
			if v.VehID == "" {
				continue
			}
			ag, code := classifyAmbVehicleAgency(v.Line)
			stopName := nearestStopNameForBus(ag, code, v.Lat, v.Lon)
			dirStr := ""
			if v.Dir > 0 {
				dirStr = strconv.Itoa(v.Dir)
			}
			bg.observeGPS(ag, v.VehID, code, dirStr, stopName, v.Lat, v.Lon, obsMs)
		}
	}
	var recovered bool
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		recovered = p.lastErr != ""
		p.lastOK = now
		p.lastErr = ""
		p.count = len(fresh)
	}()
	if recovered {
		log.Printf("[AMB-GPS] recovered (%d vehicles)", len(fresh))
	}
	return nil
}

// mergeAndSnapshot updates tracked vehicles with a fresh poll and keeps
// previously seen buses alive for up to ambVehCarryMax so intermittent drops
// in AMB's /bus/vehicles cache (e.g. Casas buses pinging every 1–5 min) can
// continue smoothly via route-snapped dead-reckoning instead of vanishing.
func (p *ambVehPoller) mergeAndSnapshot(fresh []ambVeh, now time.Time) map[string][]ambVeh {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tracked == nil {
		p.tracked = map[string]*ambTrackedVeh{}
	}
	latestLineByVehID := map[string]string{}
	for _, v := range fresh {
		k := ambNormLine(v.Line)
		id := v.VehID
		if id == "" {
			id = fmtCoordKey(v.Lat, v.Lon)
		}
		tk := k + "\x00" + id
		if v.VehID != "" {
			latestLineByVehID[v.VehID] = tk
		}
		obsAt := v.ObservedAt
		if obsAt.IsZero() {
			obsAt = now
		}
		v.ObservedAt = obsAt
		if prev, ok := p.tracked[tk]; ok {
			dKm := haversineKm(prev.MoveLat, prev.MoveLon, v.Lat, v.Lon)
			dt := obsAt.Sub(prev.MoveAt).Seconds()
			if dKm > 0.025 && dt >= 5 && dt <= 600 {
				inst := dKm / (dt / 3600)
				if inst >= 8 && inst <= 80 {
					if prev.SpeedKmh > 0 {
						prev.SpeedKmh = 0.5*prev.SpeedKmh + 0.5*inst
					} else {
						prev.SpeedKmh = inst
					}
				}
				v.Bearing = bearing(prev.MoveLat, prev.MoveLon, v.Lat, v.Lon)
				v.HasBearing = true
				prev.MoveAt = obsAt
				prev.MoveLat = v.Lat
				prev.MoveLon = v.Lon
			} else if dKm > 0.010 {
				v.Bearing = prev.Veh.Bearing
				v.HasBearing = prev.Veh.HasBearing
				prev.MoveAt = obsAt
				prev.MoveLat = v.Lat
				prev.MoveLon = v.Lon
			} else {
				v.Bearing = prev.Veh.Bearing
				v.HasBearing = prev.Veh.HasBearing
			}
			v.MoveAt = prev.MoveAt
			v.SpeedKmh = prev.SpeedKmh
			prev.Veh = v
		} else {
			v.MoveAt = obsAt
			p.tracked[tk] = &ambTrackedVeh{
				Veh:     v,
				MoveAt:  obsAt,
				MoveLat: v.Lat,
				MoveLon: v.Lon,
			}
			p.dirty = true
		}
	}
	byLine := map[string][]ambVeh{}
	for tk, tv := range p.tracked {
		if tv.Veh.VehID != "" {
			if curTK, ok := latestLineByVehID[tv.Veh.VehID]; ok && curTK != tk {
				// Bus switched to a different line: evict old line immediately so it
				// never becomes a gps_extrapolated ghost on the previous route.
				delete(p.tracked, tk)
				p.dirty = true
				continue
			}
		}
		if tv.Veh.VehID == "" && now.Sub(tv.Veh.ObservedAt) > 2*ambVehGap {
			// Coordinate-keyed anonymous vehicle missed a poll: expire quickly so it
			// doesn't linger at a stale coordinate for ambVehCarryMax.
			delete(p.tracked, tk)
			p.dirty = true
			continue
		}
		if now.Sub(tv.Veh.ObservedAt) > ambVehHoldMax(tv.Veh) {
			delete(p.tracked, tk)
			p.dirty = true
			continue
		}
		k := ambNormLine(tv.Veh.Line)
		byLine[k] = append(byLine[k], tv.Veh)
	}
	return byLine
}

// loadTracked restores unexpired AMB-tracked vehicles from disk so container
// restarts/deploys do not lose in-flight buses during GPS dropouts.
func (p *ambVehPoller) loadTracked(now time.Time) int {
	if p == nil || p.cachePath == "" {
		return 0
	}
	b, err := os.ReadFile(p.cachePath)
	if err != nil {
		return 0
	}
	var f ambTrackedFile
	if err := json.Unmarshal(b, &f); err != nil || len(f.Tracked) == 0 {
		return 0
	}
	byLine := map[string][]ambVeh{}
	restored := 0
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.tracked == nil {
			p.tracked = map[string]*ambTrackedVeh{}
		}
		for tk, tv := range f.Tracked {
			if tv == nil || tv.Veh.Line == "" || tv.Veh.ObservedAt.IsZero() {
				continue
			}
			age := now.Sub(tv.Veh.ObservedAt)
			if age < 0 || age > ambVehHoldMax(tv.Veh) {
				continue
			}
			p.tracked[tk] = tv
			k := ambNormLine(tv.Veh.Line)
			byLine[k] = append(byLine[k], tv.Veh)
			restored++
		}
	}()
	if restored > 0 {
		p.snap.Store(&ambVehSnapshot{At: now, ByLine: byLine})
	}
	return restored
}

// saveTracked atomically persists unexpired AMB-tracked vehicles to disk.
func (p *ambVehPoller) saveTracked(now time.Time, force bool) {
	if p == nil || p.cachePath == "" {
		return
	}
	var cp map[string]*ambTrackedVeh
	var prevSave time.Time
	shouldSave := false
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !force && now.Sub(p.lastSave) < ambVehSaveGap {
			return
		}
		if !force && !p.dirty {
			return
		}
		cp = make(map[string]*ambTrackedVeh, len(p.tracked))
		for tk, tv := range p.tracked {
			if tv == nil || now.Sub(tv.Veh.ObservedAt) > ambVehHoldMax(tv.Veh) {
				continue
			}
			dup := *tv
			cp[tk] = &dup
		}
		prevSave = p.lastSave
		p.lastSave = now
		p.dirty = false
		shouldSave = true
	}()
	if !shouldSave {
		return
	}

	writeJSONAtomicWithRetry(p.cachePath, ambTrackedFile{SavedAt: now, Tracked: cp}, "[AMB] saveTracked", &p.mu, func() {
		p.dirty = true
		p.lastSave = prevSave
	})
}

func fmtCoordKey(lat, lon float64) string {
	return strconv.FormatFloat(lat, 'f', 4, 64) + "," + strconv.FormatFloat(lon, 'f', 4, 64)
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	return distM(lat1, lon1, lat2, lon2) / 1000.0
}

func (p *ambVehPoller) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ambVehURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", p.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", movUserAgent)
	res, err := ambVehHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		ra, hasRA := parseRetryAfter(res.Header.Get("Retry-After"), upstreamGuard.now(), 5*time.Minute)
		return nil, &upstreamHTTPError{StatusCode: res.StatusCode, RetryAfter: ra, HasRetry: hasRA}
	}
	const maxAmbBody = 8 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAmbBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxAmbBody {
		return nil, errors.New("AMB vehicle response exceeds 8 MiB limit")
	}
	return b, nil
}

type httpStatusError struct{ code int }

func (e *httpStatusError) Error() string { return "HTTP " + strconv.Itoa(e.code) }

// ambDirFromRoute reads a trayecto (1/2) from a routeId's last digit
// (e.g. "11950002" -> 2). Unverified against the moventis trayecto numbering.
func ambDirFromRoute(routeID string) int {
	if routeID == "" {
		return 0
	}
	if d := routeID[len(routeID)-1]; d >= '0' && d <= '9' {
		return int(d - '0')
	}
	return 0
}

type movLineDirKey struct {
	code  string
	dirID int
}

type ambDedupPt struct {
	lat, lon float64
	km       float64
	hasKm    bool
}

func movIsDupOfAMB(elat, elon float64, rt *movRoute, pts []ambDedupPt) bool {
	if len(pts) == 0 {
		return false
	}
	estKm, hasEstKm := 0.0, false
	if rt != nil {
		estKm, hasEstKm = movKmNear(*rt, elat, elon)
	}
	for _, pt := range pts {
		if haversineKm(elat, elon, pt.lat, pt.lon) <= ambDedupKm {
			return true
		}
		// Stop-prediction estimates use a conservative cruise speed and
		// age between poll cycles, which can place them several km ahead
		// of the real GPS bus on interurban corridors like C-10.
		if hasEstKm && pt.hasKm && estKm >= pt.km && estKm-pt.km <= ambDedupAheadKm {
			return true
		}
	}
	return false
}

// movVehiclesWithAMBSummary counts followed-line Moventis + AMB buses using
// the same staleness, route-matching, bounding-box, and AMB deduplication
// rules as movVehiclesWithAMB without allocating per-vehicle *Obj maps or
// running delay estimation.
func movVehiclesWithAMBSummary(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time, box *trainBox, countsByLine map[string]int) feedVehicleCounts {
	var counts feedVehicleCounts
	if s == nil {
		return counts
	}

	var ambCoords map[movLineDirKey][]ambDedupPt
	var routeByLineDir map[movLineDirKey]*movRoute
	if p := ambVehLive.Load(); p != nil {
		if snap := p.snap.Load(); snap != nil && now.Sub(snap.At) <= ambVehMaxAge {
			for _, id := range lineIDs {
				line := s.Lines[id]
				if line.Code == "" {
					continue
				}
				vs := snap.ByLine[ambNormLine(line.Code)]
				if len(vs) == 0 {
					continue
				}
				if routeByLineDir == nil {
					routeByLineDir = make(map[movLineDirKey]*movRoute, len(lineIDs)*2)
					ambCoords = make(map[movLineDirKey][]ambDedupPt, len(lineIDs)*2)
					for _, rid := range lineIDs {
						rcode := s.Lines[rid].Code
						if rcode == "" {
							continue
						}
						routes := s.Routes[rid]
						for i := range routes {
							rt := &routes[i]
							dirKey := movLineDirKey{code: rcode, dirID: movDirectionOf(routes, rt.Trayecto)}
							if _, exists := routeByLineDir[dirKey]; !exists {
								routeByLineDir[dirKey] = rt
							}
						}
					}
				}
				for _, v := range vs {
					res, ok := ambResolveVeh(s, id, line, v, preds, snap.At, now)
					if !ok {
						continue
					}
					key := movLineDirKey{code: line.Code, dirID: res.dirID}
					pt := ambDedupPt{lat: res.lat, lon: res.lon}
					if rt := routeByLineDir[key]; rt != nil {
						if km, hasKm := movKmNear(*rt, pt.lat, pt.lon); hasKm {
							pt.km = km
							pt.hasKm = true
						}
					}
					ambCoords[key] = append(ambCoords[key], pt)
					if box != nil && !box.has(res.lat, res.lon) {
						continue
					}
					counts.Total++
					if res.isLive {
						counts.LiveGps++
					} else {
						counts.Estimated++
					}
					if countsByLine != nil && res.code != "" {
						countsByLine[res.code]++
					}
				}
			}
		}
	}

	movEstimateWalk(s, lineIDs, preds, now, func(c *movEstCandidate) {
		if len(ambCoords) > 0 {
			key := movLineDirKey{code: c.lineCode, dirID: c.dirID}
			if pts := ambCoords[key]; len(pts) > 0 && movIsDupOfAMB(c.lat, c.lon, routeByLineDir[key], pts) {
				return
			}
		}
		if box != nil && !box.has(c.lat, c.lon) {
			return
		}
		counts.Total++
		counts.Estimated++
		if countsByLine != nil && c.lineCode != "" {
			countsByLine[c.lineCode]++
		}
	})

	return counts
}

// movVehiclesWithAMB returns the followed lines' buses: AMB's real GPS (or
// route-snapped dead-reckoning continuation from its last GPS) per
// (line, direction), falling back to moventis.es estimated buses for any
// line or direction AMB does not cover.
func movVehiclesWithAMB(s *movStatic, lineIDs []int, preds map[[3]int]movPrediction, now time.Time) []any {
	est := movEstimate(s, lineIDs, preds, now)
	if s == nil {
		return est
	}
	p := ambVehLive.Load()
	if p == nil {
		return est
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return est
	}
	ambCoords := map[[2]string][]ambDedupPt{}
	routeByLineDir := map[[2]string]*movRoute{}
	for _, id := range lineIDs {
		code := s.Lines[id].Code
		if code == "" {
			continue
		}
		for i := range s.Routes[id] {
			rt := &s.Routes[id][i]
			dirKey := [2]string{code, numToString(float64(movDirectionOf(s.Routes[id], rt.Trayecto)))}
			if _, exists := routeByLineDir[dirKey]; !exists {
				routeByLineDir[dirKey] = rt
			}
		}
	}
	var ambOut []any
	for _, id := range lineIDs {
		line := s.Lines[id]
		if line.Code == "" {
			continue
		}
		vs := snap.ByLine[ambNormLine(line.Code)]
		if len(vs) == 0 {
			continue
		}
		for _, v := range vs {
			obj := ambVehicleJSONWithPreds(s, id, line, v, preds, snap.At, now)
			if obj == nil {
				continue
			}
			key := [2]string{line.Code, jsString(obj.Get("directionId"))}
			pt := ambDedupPt{lat: obj.Num("lat"), lon: obj.Num("lon")}
			if rt := routeByLineDir[key]; rt != nil {
				if km, ok := movKmNear(*rt, pt.lat, pt.lon); ok {
					pt.km = km
					pt.hasKm = true
				}
			}
			ambCoords[key] = append(ambCoords[key], pt)
			ambOut = append(ambOut, obj)
		}
	}
	if len(ambOut) == 0 {
		return est
	}
	out := make([]any, 0, len(est)+len(ambOut))
	for _, e := range est {
		o, _ := e.(*Obj)
		if o == nil {
			out = append(out, e)
			continue
		}
		key := [2]string{jsString(o.Get("lineCode")), jsString(o.Get("directionId"))}
		pts := ambCoords[key]
		if !movIsDupOfAMB(o.Num("lat"), o.Num("lon"), routeByLineDir[key], pts) {
			out = append(out, e)
		}
	}
	return append(out, ambOut...)
}

type ambResolvedVeh struct {
	code              string
	rt                *movRoute
	dirID             int
	rawLat            float64
	rawLon            float64
	lat               float64 // rounded to 1e-6 to match JSON lat
	lon               float64 // rounded to 1e-6 to match JSON lon
	bearing           float64
	hasBearing        bool
	age               time.Duration
	isLive            bool
	isTerminalLayover bool
	posSource         string
}

// ambResolveVeh resolves staleness, route matching, direction, stationary drop
// rules, and carry-over projection for one AMB bus on a Moventis-followed line
// without constructing *Obj maps or running delay estimation.
func ambResolveVeh(s *movStatic, id int, line movLine, v ambVeh, preds map[[3]int]movPrediction, snapAt, now time.Time) (ambResolvedVeh, bool) {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	age := now.Sub(obsAt)
	if age > ambVehTerminalHoldMax {
		return ambResolvedVeh{}, false
	}
	code := line.Code
	if code == "" {
		code = numToString(float64(id))
	}
	rt := movSelectRouteForAmb(s.Routes[id], v)
	lat, lon := v.Lat, v.Lon
	bearingVal := 0.0
	hasBearing := false
	dirID := v.Dir
	if dirID > 0 {
		// Normalize 1-based AMB route suffix to 0-based movDirectionOf when rt == nil.
		dirID = v.Dir - 1
	}
	isTerminalLayover := false
	stationaryDur := time.Duration(0)
	if !v.MoveAt.IsZero() && now.After(v.MoveAt) {
		stationaryDur = now.Sub(v.MoveAt)
	}
	stationaryBeforeDrop := time.Duration(0)
	if !v.MoveAt.IsZero() && obsAt.After(v.MoveAt) {
		stationaryBeforeDrop = obsAt.Sub(v.MoveAt)
	}
	if rt != nil {
		dirID = movDirectionOf(s.Routes[id], rt.Trayecto)
	}

	isLive := age <= ambVehMaxAge
	posSource := "operator_gps"
	if !isLive {
		// Extrapolate forward for moving buses; hold identified stationary buses at terminus.
		if rt == nil || len(rt.Stops) < 2 {
			return ambResolvedVeh{}, false
		}
		if ambShouldHoldTerminalLayover(s, id, v, rt, lat, lon, preds, obsAt, now, stationaryBeforeDrop) {
			isTerminalLayover, posSource = true, "gps_extrapolated"
		} else {
			if age > ambVehCarryMax || stationaryBeforeDrop > 2*time.Minute {
				return ambResolvedVeh{}, false
			}
			startKm, _, _, ok := movKmNearDir(*rt, v.Lat, v.Lon, v.Bearing, v.HasBearing)
			if !ok || startKm <= rt.Stops[0].Km+0.15 || startKm >= rt.Stops[len(rt.Stops)-1].Km-0.15 {
				return ambResolvedVeh{}, false
			}
			speedKmh := v.SpeedKmh
			if speedKmh <= 0 {
				speedKmh = movDefaultSpeedKmh
			}
			speedKmh = math.Max(12, math.Min(55, speedKmh))
			advanceSec := math.Max(0, age.Seconds()-20)
			projKm := startKm + speedKmh*(advanceSec/3600)
			endKm := rt.Stops[len(rt.Stops)-1].Km
			if projKm > endKm+0.25 {
				return ambResolvedVeh{}, false
			}
			if projKm > endKm {
				projKm = endKm
			}
			lat, lon, bearingVal = movAt(*rt, projKm)
			hasBearing, posSource = true, "gps_extrapolated"
		}
	} else if rt != nil && len(rt.Stops) >= 2 && stationaryDur > 2*time.Minute {
		if ambAtTerminus(rt, lat, lon) {
			isTerminalLayover = true
		} else if stationaryDur > 12*time.Minute {
			return ambResolvedVeh{}, false
		}
	}

	return ambResolvedVeh{
		code:              code,
		rt:                rt,
		dirID:             dirID,
		rawLat:            lat,
		rawLon:            lon,
		lat:               jsRound(lat*1e6) / 1e6,
		lon:               jsRound(lon*1e6) / 1e6,
		bearing:           bearingVal,
		hasBearing:        hasBearing,
		age:               age,
		isLive:            isLive,
		isTerminalLayover: isTerminalLayover,
		posSource:         posSource,
	}, true
}

// ambVehicleJSONWithPreds builds one AMB bus, optionally matching live Moventis
// predictions and timetable schedules to report delayMins / delayStatus /
// delayBadgeText alongside measured speed. When AMB reported the bus within
// ambVehMaxAge it is emitted as measured GPS (isRealTime: true, positionSource:
// "operator_gps"). If AMB temporarily dropped it between pings (up to
// ambVehCarryMax), it is projected forward along the matched route from its
// last GPS position and marked honestly as estimated (isEstimated: true,
// positionSource: "gps_extrapolated"). Returns nil if the bus expired or its
// projection passed the terminus.
func ambVehicleJSONWithPreds(s *movStatic, id int, line movLine, v ambVeh, preds map[[3]int]movPrediction, snapAt, now time.Time) *Obj {
	res, ok := ambResolveVeh(s, id, line, v, preds, snapAt, now)
	if !ok {
		return nil
	}
	code := res.code
	rt := res.rt
	dest := ""
	lat, lon := res.rawLat, res.rawLon
	bearingVal := res.bearing
	dirID := res.dirID
	var totalProgress any = nil
	var fromSeq any = nil
	var fromStop any = nil
	var toStop any = nil
	isTerminalLayover := res.isTerminalLayover
	if rt != nil {
		dest = rt.Dest
		if !res.hasBearing {
			bearingVal = movBearingNear(*rt, lat, lon)
		}
	}
	age := res.age
	isLive := res.isLive
	isStale := false
	posSource := res.posSource
	busKm := 0.0
	busIdx := -1
	if rt != nil && len(rt.Stops) >= 2 {
		if km, _, _, ok := movKmNearDir(*rt, lat, lon, v.Bearing, v.HasBearing); ok {
			busKm = km
			endKm := rt.Stops[len(rt.Stops)-1].Km
			if endKm > rt.Stops[0].Km {
				pct := math.Round((km - rt.Stops[0].Km) / (endKm - rt.Stops[0].Km) * 100)
				pct = math.Max(0, math.Min(100, pct))
				totalProgress = pct
			}
			idx := 0
			for i := 1; i < len(rt.Stops); i++ {
				if km < rt.Stops[i].Km {
					break
				}
				idx = i
			}
			busIdx = idx
			fromSeq = float64(idx + 1)
			fromStop = strOrNil(rt.Stops[idx].Name)
			if idx+1 < len(rt.Stops) {
				toStop = strOrNil(rt.Stops[idx+1].Name)
			} else {
				toStop = strOrNil(rt.Stops[idx].Name)
			}
		}
	}

	var speedVal any = nil
	hasSpeed := false
	if isLive && !isTerminalLayover && v.SpeedKmh > 0 {
		speedVal = jsRound(v.SpeedKmh)
		hasSpeed = true
	}

	etaAge := math.Max(0, age.Seconds())
	if !isLive {
		etaAge = 0 // projKm already extrapolated forward to now
	}
	var delayMins any = nil
	delayStatus := "unknown"
	delayBadge := "Sense dada de retard"
	delayFormatted := "Sense dada de retard"
	var delaySource any = nil
	if isTerminalLayover {
		delayStatus = "regulating"
		delayBadge = "Regulant"
		delayFormatted = "Regulant"
	} else if busIdx >= 0 {
		dMins, dStatus, dBadge, dFmt, dSrc := ambEstimateBusDelay(s, id, rt, busKm, busIdx, v, etaAge, preds, now)
		if dMins != nil {
			delayMins = dMins
			delayStatus = dStatus
			delayBadge = dBadge
			delayFormatted = dFmt
			delaySource = strOrNil(dSrc)
		}
	}

	ageSec := math.Max(0, age.Seconds())
	o := O(
		"id", "AMB_MOV_"+code+"_"+v.VehID,
		"agencyId", movAgencyID,
		"mode", "bus",
		"lineId", float64(id),
		"lineCode", code,
		"lineRef", movAgencyID+":"+code,
		"lineName", strOrNil(line.Name),
		"color", strOrNil(line.Color),
		"textColor", strOrNil(line.TextColor),
		"direction", numToString(float64(dirID)),
		"directionId", numToString(float64(dirID)),
		"destination", strOrNil(dest),
		"lat", jsRound(lat*1e6)/1e6, "lon", jsRound(lon*1e6)/1e6,
		"latitude", jsRound(lat*1e6)/1e6, "longitude", jsRound(lon*1e6)/1e6,
		"bearing", jsRound(bearingVal),
		"compass", getCompassDirection(bearingVal),
		"totalProgress", totalProgress,
		"fromSeq", fromSeq,
		"currentStopSeq", fromSeq,
		"fromStop", fromStop,
		"toStop", toStop,
		"vehicleRef", strOrNil(v.VehID),
		"stopName", toStop,
		"currentStatus", "IN_TRANSIT_TO",
		"isTerminalLayover", isTerminalLayover,
		"isEstimated", !isLive,
		"isRealTime", isLive,
		"isTheoretical", false,
		"positionSource", posSource,
		"predictionAgeSec", jsRound(ageSec),
		"hasSpeed", hasSpeed,
		"delayMins", delayMins,
		"delayMinutes", delayMins,
		"delayStatus", delayStatus,
		"delayBadgeText", delayBadge,
		"delayFormatted", delayFormatted,
		"delaySource", delaySource,
		"stale", isStale,
	)
	if speedVal != nil {
		o.Set("speedKmh", speedVal)
	}
	return o
}

// movFormatDelayText formats a bus delay status and minute offset for popups.
func movFormatDelayText(status string, dMins any) string {
	if status == "regulating" {
		return "Regulant"
	}
	if dMins == nil || status == "" || status == "unknown" {
		return "Sense dada de retard"
	}
	m := jsNumber(dMins)
	switch {
	case m > 3:
		return "+" + numToString(m) + " min retard"
	case m < -1:
		return numToString(m) + " min avançat"
	case m == 0:
		return "Puntual"
	case m > 0:
		return "+" + numToString(m) + " min"
	default:
		return numToString(m) + " min"
	}
}

// ambEstimateBusDelay computes live delay for an AMB bus by projecting its ETA
// across the next upcoming stops (matching Moventis stop predictions within
// +/- 4 min when available) and comparing against the stop timetable.
func ambEstimateBusDelay(s *movStatic, id int, rt *movRoute, busKm float64, idx int, v ambVeh, ageSec float64, preds map[[3]int]movPrediction, now time.Time) (delayMins any, delayStatus, delayBadge, delayFormatted, delaySource string) {
	if s == nil || rt == nil || idx < 0 || idx+1 >= len(rt.Stops) {
		return nil, "unknown", "Sense dada de retard", "Sense dada de retard", ""
	}
	p := movLive.Load()
	dirStr := numToString(float64(movDirectionOf(s.Routes[id], rt.Trayecto)))
	speedKmh := v.SpeedKmh
	if speedKmh < 12 || speedKmh > 65 {
		speedKmh = movDefaultSpeedKmh
	}
	speedKmh = math.Max(18, math.Min(50, speedKmh))

	var fallbackDMins any
	var fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc string

	limit := idx + 10
	if limit >= len(rt.Stops) {
		limit = len(rt.Stops) - 1
	}
	for i := idx + 1; i <= limit; i++ {
		st := rt.Stops[i]
		remKm := math.Max(0, st.Km-busKm)
		stopsBetween := i - idx - 1
		if stopsBetween < 0 {
			stopsBetween = 0
		}
		gpsEtaSec := (remKm/speedKmh)*3600 + float64(stopsBetween)*15 - ageSec
		if gpsEtaSec < 0 {
			gpsEtaSec = 0
		}
		if gpsEtaSec > 90*60 {
			break
		}
		expected := now.Add(time.Duration(gpsEtaSec) * time.Second)
		matchedPred := false
		if pr, ok := preds[[3]int{id, rt.Trayecto, st.ID}]; ok && len(pr.EtaSec) > 0 {
			prAge := now.Sub(pr.At).Seconds()
			if prAge >= -5 && prAge <= movObsMaxAge.Seconds() {
				bestDiff := 240.0
				for _, sec := range pr.EtaSec {
					left := sec - prAge
					if left < -movPassedTolSec {
						continue
					}
					left = math.Max(0, left)
					if diff := math.Abs(left - gpsEtaSec); diff <= bestDiff {
						bestDiff = diff
						expected = now.Add(time.Duration(left) * time.Second)
						matchedPred = true
					}
				}
			}
		}
		_, hasMatch, _, _, dMins, dStatus, dBadge, dSrc := movEstimateDelay(p, id, st.ID, dirStr, s.Routes[id], expected, now, nil)
		if !hasMatch || dMins == nil {
			continue
		}
		dFmt := movFormatDelayText(dStatus, dMins)
		if matchedPred {
			return dMins, dStatus, dBadge, dFmt, dSrc
		}
		if fallbackDMins == nil {
			fallbackDMins, fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc = dMins, dStatus, dBadge, dFmt, dSrc
		}
	}
	if fallbackDMins != nil {
		return fallbackDMins, fallbackStatus, fallbackBadge, fallbackFmt, fallbackSrc
	}
	return nil, "unknown", "Sense dada de retard", "Sense dada de retard", ""
}

// movAngleDiff returns the smallest angular difference in degrees [0, 180].
func movAngleDiff(a, b float64) float64 {
	d := math.Abs(math.Mod(a-b, 360))
	if d > 180 {
		d = 360 - d
	}
	return d
}

// movSelectRouteForAmb chooses the best Moventis route for an AMB vehicle,
// disambiguating Trayecto variants or missing/mismatched routeId digits using
// polyline proximity and travel bearing when known.
func movSelectRouteForAmb(routes []movRoute, v ambVeh) *movRoute {
	if len(routes) == 0 {
		return nil
	}
	scoreRoute := func(cand *movRoute) (scoreKm, distKm, segBrg float64, ok bool) {
		if _, dKm, sb, onRoute := movKmNearDir(*cand, v.Lat, v.Lon, v.Bearing, v.HasBearing); onRoute {
			pen := 0.0
			if v.HasBearing {
				if ad := movAngleDiff(v.Bearing, sb); ad > 105 {
					pen = 2.0
				} else if ad > 65 {
					pen = 0.3
				}
			}
			return dKm + pen, dKm, sb, true
		}
		bestKm := math.Inf(1)
		for _, st := range cand.Stops {
			if d := haversineKm(v.Lat, v.Lon, st.Lat, st.Lon); d < bestKm {
				bestKm = d
			}
		}
		return bestKm + 5.0, bestKm, 0, false
	}
	var dirBest *movRoute
	dirScore, dirDist, dirBrg := math.Inf(1), math.Inf(1), 0.0
	dirOnRoute := false
	var anyBest *movRoute
	anyScore, anyDist, anyBrg := math.Inf(1), math.Inf(1), 0.0
	anyOnRoute := false
	for i := range routes {
		cand := &routes[i]
		sc, dKm, sb, onRt := scoreRoute(cand)
		if sc < anyScore {
			anyBest, anyScore, anyDist, anyBrg, anyOnRoute = cand, sc, dKm, sb, onRt
		}
		if cand.Trayecto == v.Dir && sc < dirScore {
			dirBest, dirScore, dirDist, dirBrg, dirOnRoute = cand, sc, dKm, sb, onRt
		}
	}
	if dirBest != nil {
		// Override Trayecto tag if the bus is clearly moving the opposite way along
		// another route of the same line (e.g. swapped AMB/Moventis dir numbering).
		if v.HasBearing && dirOnRoute && movAngleDiff(v.Bearing, dirBrg) > 115 &&
			anyBest != nil && anyBest != dirBest && anyOnRoute && anyDist <= 0.4 && movAngleDiff(v.Bearing, anyBrg) <= 65 {
			return anyBest
		}
		_ = dirDist
		return dirBest
	}
	return anyBest
}

// movKmNear projects (lat, lon) onto the route's stop polyline and returns
// the cumulative km along the route. Returns ok=false if the bus is > 2 km
// off the route.
func movKmNear(rt movRoute, lat, lon float64) (float64, bool) {
	km, _, _, ok := movKmNearDir(rt, lat, lon, 0, false)
	return km, ok
}

// movKmNearDir projects (lat, lon) onto the route's stop polyline, preferring
// segments whose bearing matches brg when hasBrg is true (important on loops
// and shared bidirectional corridors).
func movKmNearDir(rt movRoute, lat, lon, brg float64, hasBrg bool) (float64, float64, float64, bool) {
	if len(rt.Stops) < 2 {
		return 0, 0, 0, false
	}
	cosLat := math.Cos(lat * math.Pi / 180)
	bestScore := 1e18
	bestRawDist2 := 1e18
	bestSegDist2 := 1e18
	bestKm := rt.Stops[0].Km
	bestSegBrg := 0.0
	for i := 1; i < len(rt.Stops); i++ {
		a, b := rt.Stops[i-1], rt.Stops[i]
		ax, ay := (a.Lon-lon)*cosLat*111.32, (a.Lat-lat)*110.57
		bx, by := (b.Lon-lon)*cosLat*111.32, (b.Lat-lat)*110.57
		dx, dy := bx-ax, by-ay
		l2 := dx*dx + dy*dy
		t := 0.0
		if l2 > 0 {
			t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/l2))
		}
		px, py := ax+t*dx, ay+t*dy
		d2 := px*px + py*py
		if d2 < bestRawDist2 {
			bestRawDist2 = d2
		}
		dKm := math.Sqrt(d2)
		segBrg := bearing(a.Lat, a.Lon, b.Lat, b.Lon)
		score := dKm
		if hasBrg {
			if ad := movAngleDiff(brg, segBrg); ad > 100 {
				score += 0.60
			} else if ad > 60 {
				score += 0.15
			}
		}
		if score < bestScore {
			bestScore = score
			bestSegDist2 = d2
			bestKm = a.Km + t*(b.Km-a.Km)
			bestSegBrg = segBrg
		}
	}
	if bestRawDist2 > 4.0 { // > 2 km away from route
		return 0, 0, 0, false
	}
	return bestKm, math.Sqrt(bestSegDist2), bestSegBrg, true
}

// movBearingNear is the route heading at the stop nearest (lat, lon).
func movBearingNear(rt movRoute, lat, lon float64) float64 {
	if len(rt.Stops) < 2 {
		return 0
	}
	best, bd := 0, 1e18
	for i, st := range rt.Stops {
		d := (st.Lat-lat)*(st.Lat-lat) + (st.Lon-lon)*(st.Lon-lon)
		if d < bd {
			bd, best = d, i
		}
	}
	a := rt.Stops[best]
	b := rt.Stops[best]
	if best+1 < len(rt.Stops) {
		b = rt.Stops[best+1]
	} else if best > 0 {
		a = rt.Stops[best-1]
	}
	return bearing(a.Lat, a.Lon, b.Lat, b.Lon)
}

// anyMeasured reports whether any vehicle in the list carries measured GPS
// (isRealTime), used to mark a mixed Moventis/AMB line honestly.
func anyMeasured(vs []any) bool {
	for _, v := range vs {
		if o, _ := v.(*Obj); o != nil && truthy(o.Get("isRealTime")) {
			return true
		}
	}
	return false
}

// ambIndexRouteIDsForAgency reports whether op.Lines[].RouteIDs are GTFS route
// IDs aligned with the AMB vehicle feed. Non-GTFS catalogs such as Moventis
// Vallès store operator-internal numeric line IDs (e.g. A6 -> "20") in RouteIDs
// for moventis.es predictions, which must never be indexed as AMB feed keys.
func ambIndexRouteIDsForAgency(agencyID string) bool {
	return agencyID == ambAgencyID || agencyID == gencatBusAgencyID
}

// ambCatalogRouteIndex maps normalized AMB line codes (plus rider display
// codes and, for GTFS-aligned catalogs, underlying GTFS numeric route_ids with
// leading zeros stripped, e.g. "0221" -> "221", and "L0256" -> "256") to all
// matching catalog candidate routes for O(1) lookup and spatial disambiguation
// when emitting hundreds of live AMB/Generalitat buses.
func ambCatalogRouteIndex(agencyID string, op *rtCatalogOp) map[string][]rtRoute {
	if op == nil || len(op.Lines) == 0 {
		return nil
	}
	if agencyID == "" {
		agencyID = op.AgencyID
	}
	indexRouteIDs := ambIndexRouteIDsForAgency(agencyID)
	idx := make(map[string][]rtRoute, len(op.Lines)*2)
	addCandidate := func(alias string, r rtRoute) {
		k := ambNormLine(alias)
		if k == "" {
			return
		}
		for _, existing := range idx[k] {
			if existing.Code == r.Code {
				return
			}
		}
		idx[k] = append(idx[k], r)
	}
	for _, r := range op.Lines {
		if r.Code == "" {
			continue
		}
		disp := r.displayCode()
		addCandidate(disp, r)
		addCandidate(r.Code, r)
		if trimmed := strings.TrimLeft(strings.TrimSpace(r.Code), "0"); trimmed != "" {
			addCandidate(trimmed, r)
		}
		// Also alias "L0256" / "L221" -> "256" / "221" as fallback (numeric suffixes
		// only so "LB1" does not collide with "B1").
		for _, c := range []string{disp, r.Code} {
			if len(c) > 1 && (c[0] == 'L' || c[0] == 'l') && c[1] >= '0' && c[1] <= '9' {
				trimmed := strings.TrimLeft(c[1:], "0")
				if trimmed != "" {
					addCandidate(trimmed, r)
				}
			}
		}
		if indexRouteIDs {
			for _, rid := range r.RouteIDs {
				addCandidate(rid, r)
				if trimmed := strings.TrimLeft(strings.TrimSpace(rid), "0"); trimmed != "" {
					addCandidate(trimmed, r)
				}
			}
		}
	}
	return idx
}

// ambDirToGTFS maps AMB's routeId last digit (1/2) to GTFS direction_id (0/1).
// Returns "" when unknown.
func ambDirToGTFS(dir int) string {
	switch dir {
	case 1:
		return "0"
	case 2:
		return "1"
	default:
		return ""
	}
}

var (
	ambResolveMatchCalls atomic.Int64
	ambProfileDistCalls  atomic.Int64
	ambBearingScanCalls  atomic.Int64
)

// ambBearingNearProfile estimates the road heading near (lat, lon) using the
// AMB GTFS line profile's geometry (or stop sequence).
func ambBearingNearProfile(d *rtLineDirection, lat, lon float64) float64 {
	ambBearingScanCalls.Add(1)
	if d == nil {
		return 0
	}
	if len(d.Geometry) >= 2 {
		best, bd := 0, 1e18
		for i, pt := range d.Geometry {
			dist := (pt[0]-lat)*(pt[0]-lat) + (pt[1]-lon)*(pt[1]-lon)
			if dist < bd {
				bd, best = dist, i
			}
		}
		a, b := d.Geometry[best], d.Geometry[best]
		if best+1 < len(d.Geometry) {
			b = d.Geometry[best+1]
		} else if best > 0 {
			a = d.Geometry[best-1]
		}
		return bearing(a[0], a[1], b[0], b[1])
	}
	if len(d.Stops) >= 2 {
		best, bd := 0, 1e18
		for i, st := range d.Stops {
			dist := (st.Lat-lat)*(st.Lat-lat) + (st.Lon-lon)*(st.Lon-lon)
			if dist < bd {
				bd, best = dist, i
			}
		}
		a, b := d.Stops[best], d.Stops[best]
		if best+1 < len(d.Stops) {
			b = d.Stops[best+1]
		} else if best > 0 {
			a = d.Stops[best-1]
		}
		return bearing(a.Lat, a.Lon, b.Lat, b.Lon)
	}
	return 0
}

type ambCatalogEntry struct {
	info     operatorInfo
	op       *rtCatalogOp
	routeIdx map[string][]rtRoute
}

type ambRouteIdxCacheKey struct {
	agencyID string
	op       *rtCatalogOp
}

var (
	ambRouteIdxMu    sync.RWMutex
	ambRouteIdxCache = map[ambRouteIdxCacheKey]map[string][]rtRoute{}
)

func cachedAmbRouteIndex(agencyID string, op *rtCatalogOp) map[string][]rtRoute {
	if op == nil {
		return nil
	}
	if agencyID == "" {
		agencyID = op.AgencyID
	}
	key := ambRouteIdxCacheKey{agencyID: agencyID, op: op}
	ambRouteIdxMu.RLock()
	idx := ambRouteIdxCache[key]
	ambRouteIdxMu.RUnlock()
	if idx != nil {
		return idx
	}
	idx = ambCatalogRouteIndex(agencyID, op)
	ambRouteIdxMu.Lock()
	if existing := ambRouteIdxCache[key]; existing != nil {
		ambRouteIdxMu.Unlock()
		return existing
	}
	if len(ambRouteIdxCache) > 0 {
		liveOps := map[*rtCatalogOp]struct{}{}
		rtCatalog.Range(func(_, v any) bool {
			if c, ok := v.(*rtCatalogOp); ok && c != nil {
				liveOps[c] = struct{}{}
			}
			return true
		})
		for k := range ambRouteIdxCache {
			if _, live := liveOps[k.op]; !live {
				delete(ambRouteIdxCache, k)
			}
		}
	}
	ambRouteIdxCache[key] = idx
	ambRouteIdxMu.Unlock()
	return idx
}

func ambBusCatalogCandidates() []operatorInfo {
	candidates := make([]operatorInfo, 0, 3+len(moventisNapOperators))
	candidates = append(candidates, ambOperator)
	candidates = append(candidates, moventisNapOperators...)
	candidates = append(candidates, movVallesOperator)
	candidates = append(candidates, gencatBusOperator)
	return candidates
}

// ambProfileMinDistKm returns the minimum distance in km from (lat, lon) to
// any stop (or geometry vertex) of prof, or +Inf if prof has no coordinates.
func ambProfileMinDistKm(prof *rtLineProfile, lat, lon float64) float64 {
	ambProfileDistCalls.Add(1)
	if prof == nil {
		return math.Inf(1)
	}
	best := math.Inf(1)
	for i := range prof.Directions {
		d := &prof.Directions[i]
		for _, st := range d.Stops {
			if dist := haversineKm(lat, lon, st.Lat, st.Lon); dist < best {
				best = dist
			}
		}
		if math.IsInf(best, 1) {
			for _, pt := range d.Geometry {
				if dist := haversineKm(lat, lon, pt[0], pt[1]); dist < best {
					best = dist
				}
			}
		}
	}
	return best
}

// ambResolveCatalogMatch finds the best catalog entry for an AMB GPS vehicle.
// When multiple operators or routes share a rider code (e.g. amb:A1 Aerobús vs
// moventis_sarbus:A1 Sabadell, or multiple gencat_bus e1 corridors), the route
// closest to (lat, lon) within ambCatalogMaxDistKm wins. Non-AMB routes without
// profile coordinates (+Inf distance) are rejected so missing geometry cannot
// hijack AMB vehicles.
func ambResolveCatalogMatch(v ambVeh, catalogs []ambCatalogEntry, prec *busCatalogPrecedence) (entry *ambCatalogEntry, route rtRoute, matched bool) {
	ambResolveMatchCalls.Add(1)
	norm := ambNormLine(v.Line)
	bestDist := math.Inf(1)
	for i := range catalogs {
		c := &catalogs[i]
		routes, ok := c.routeIdx[norm]
		if !ok {
			continue
		}
		for _, r := range routes {
			if prec.isSuppressed(c.info.ID, r.Code) {
				continue
			}
			var prof *rtLineProfile
			if c.op != nil && c.op.Profiles != nil {
				prof = c.op.Profiles[r.Code]
			}
			dist := ambProfileMinDistKm(prof, v.Lat, v.Lon)
			if math.IsInf(dist, 1) {
				if c.info.ID != ambAgencyID {
					continue
				}
			} else if dist > ambCatalogMaxDistKm {
				continue
			}
			margin := 0.25
			if matched && entry == c {
				margin = 0
			}
			if !matched || dist < bestDist-margin {
				entry, route, matched, bestDist = c, r, true, dist
			}
		}
	}
	return entry, route, matched
}

const (
	ambKVCount            = 37
	ambKVStopName         = 21
	ambKVToStop           = 22
	ambKVPredictionAgeSec = 29
	ambKVAgeSec           = 30
	ambKVDelayMins        = 31
	ambKVDelayMinutes     = 32
	ambKVDelayStatus      = 33
	ambKVDelayBadgeText   = 34
)

// ambPrecomputedVeh holds snapshot-invariant catalog metadata and bearing for
// one non-skipped live AMB vehicle so repeated /api/moventis calls on the same
// snapshot only apply bbox filtering, freshness cutoff, ageSec, and live GTFS-RT
// delay/stop enrichment.
type ambPrecomputedVeh struct {
	lat        float64
	lon        float64
	obsAt      time.Time
	rawVehID   string
	agencyID   string
	code       string
	dirStr     string
	dest       string
	bearingVal float64
	inCatalog  bool
	attr       string
	op         *rtCatalogOp
	baseKVs    [ambKVCount]objKV
}

func precomputeAmbCatalogVeh(v ambVeh, snapAt time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool) ambPrecomputedVeh {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}

	agencyID := info.ID
	agencyName := info.Name
	if agencyID == "" {
		agencyID = ambAgencyID
		agencyName = ambOperator.Name
	}
	routeKey := strings.TrimSpace(v.Line)
	dispCode := routeKey
	lineName := ""
	color := "#007a5a"
	textColor := "#ffffff"
	if inCatalog {
		if route.Code != "" {
			routeKey = route.Code
			dispCode = route.displayCode()
		}
		lineName = route.Name
		if route.Color != "" {
			color = route.Color
		}
		if route.TextColor != "" {
			textColor = route.TextColor
		}
	}

	dirStr := ambDirToGTFS(v.Dir)
	dest := ""
	bearingVal := 0.0
	if op != nil && op.Profiles != nil {
		if prof := op.Profiles[routeKey]; prof != nil {
			var sel *rtLineDirection
			for i := range prof.Directions {
				d := &prof.Directions[i]
				if dirStr != "" && strconv.Itoa(d.DirectionID) == dirStr {
					sel = d
					break
				}
			}
			if sel == nil && len(prof.Directions) > 0 {
				sel = &prof.Directions[0]
			}
			if sel != nil {
				dest = sel.Headsign
				bearingVal = ambBearingNearProfile(sel, v.Lat, v.Lon)
			}
		}
	}

	vehID := v.VehID
	if vehID == "" {
		vehID = fmtCoordKey(v.Lat, v.Lon)
	}
	var lineRef any
	if inCatalog {
		lineRef = agencyID + ":" + routeKey
	}
	attr := trainAttribution[agencyID]
	if attr == "" {
		attr = ambAttribution
	}

	roundLat := jsRound(v.Lat*1e6) / 1e6
	roundLon := jsRound(v.Lon*1e6) / 1e6
	dirVal := strOrNil(dirStr)
	rec := ambPrecomputedVeh{
		lat:        v.Lat,
		lon:        v.Lon,
		obsAt:      obsAt,
		rawVehID:   v.VehID,
		agencyID:   agencyID,
		code:       routeKey,
		dirStr:     dirStr,
		dest:       dest,
		bearingVal: bearingVal,
		inCatalog:  inCatalog,
		attr:       attr,
		op:         op,
		baseKVs: [ambKVCount]objKV{
			{k: "id", v: "AMB_BUS_" + agencyID + "_" + routeKey + "_" + vehID},
			{k: "agencyId", v: agencyID},
			{k: "agency", v: agencyName},
			{k: "mode", v: "bus"},
			{k: "vehicleId", v: vehID},
			{k: "vehicleRef", v: vehID},
			{k: "label", v: dispCode + "-" + vehID},
			{k: "lineId", v: agencyID + ":" + routeKey},
			{k: "lineCode", v: dispCode},
			{k: "lineRef", v: lineRef},
			{k: "lineName", v: strOrNil(lineName)},
			{k: "color", v: color},
			{k: "textColor", v: textColor},
			{k: "direction", v: dirVal},
			{k: "directionId", v: dirVal},
			{k: "destination", v: strOrNil(dest)},
			{k: "lat", v: roundLat},
			{k: "lon", v: roundLon},
			{k: "latitude", v: roundLat},
			{k: "longitude", v: roundLon},
			{k: "bearing", v: jsRound(bearingVal)},
			{k: "stopName", v: nil},
			{k: "toStop", v: nil},
			{k: "currentStatus", v: "IN_TRANSIT_TO"},
			{k: "isEstimated", v: false},
			{k: "isRealTime", v: true},
			{k: "isTheoretical", v: false},
			{k: "isGhostVehicle", v: false},
			{k: "positionSource", v: "operator_gps"},
			{k: "predictionAgeSec", v: 0.0},
			{k: "ageSec", v: 0.0},
			{k: "delayMins", v: nil},
			{k: "delayMinutes", v: nil},
			{k: "delayStatus", v: "unknown"},
			{k: "delayBadgeText", v: nil},
			{k: "stale", v: false},
			{k: "attribution", v: attr},
		},
	}
	return rec
}

func (rec *ambPrecomputedVeh) toJSON(now time.Time, liveTrips map[string]ambVehTripLive) *Obj {
	age := now.Sub(rec.obsAt)
	if age < 0 {
		age = 0
	}
	if age > ambVehMaxAge {
		return nil
	}
	ageSec := jsRound(age.Seconds())
	kvs := make([]objKV, ambKVCount)
	copy(kvs, rec.baseKVs[:])
	kvs[ambKVPredictionAgeSec].v = ageSec
	kvs[ambKVAgeSec].v = ageSec
	if rec.agencyID == ambAgencyID && rec.rawVehID != "" && len(liveTrips) > 0 {
		if live, ok := liveTrips[rec.rawVehID]; ok {
			if live.hasDelay {
				kvs[ambKVDelayMins].v = live.delayMins
				kvs[ambKVDelayMinutes].v = live.delayMins
				st, bd := busDelayLabel(live.delayMins)
				kvs[ambKVDelayStatus].v = st
				kvs[ambKVDelayBadgeText].v = bd
			}
			if live.stopID != "" {
				if sn := ambStopNameFromProfile(rec.op, rec.code, live.stopID); sn != "" {
					kvs[ambKVStopName].v = sn
					kvs[ambKVToStop].v = sn
				}
			}
		}
	}
	return &Obj{kvs: kvs}
}

func ambCatalogVehicleJSONWithTrips(v ambVeh, snapAt, now time.Time, info operatorInfo, op *rtCatalogOp, route rtRoute, inCatalog bool, liveTrips map[string]ambVehTripLive) *Obj {
	obsAt := v.ObservedAt
	if obsAt.IsZero() {
		obsAt = snapAt
	}
	if now.Sub(obsAt) > ambVehMaxAge {
		return nil
	}
	rec := precomputeAmbCatalogVeh(v, snapAt, info, op, route, inCatalog)
	return rec.toJSON(now, liveTrips)
}

type ambVehTripLive struct {
	delayMins float64
	hasDelay  bool
	stopID    string
}

var (
	ambVehLiveJoinMu   sync.RWMutex
	ambVehLiveJoinSnap *rtSnapshot
	ambVehLiveJoinMap  map[string]ambVehTripLive
)

// ambLiveTripMap resolves the active AMB GTFS-RT trip-to-vehicle map once per
// request so callers do not scan liveLineFeeds() inside per-vehicle loops.
func ambLiveTripMap() map[string]ambVehTripLive {
	var snap *rtSnapshot
	for _, f := range liveLineFeeds() {
		if f.info.ID == ambAgencyID {
			snap = f.snap
			break
		}
	}
	if snap == nil || len(snap.TripVehicles) == 0 {
		return nil
	}
	ambVehLiveJoinMu.RLock()
	if ambVehLiveJoinSnap == snap && ambVehLiveJoinMap != nil {
		m := ambVehLiveJoinMap
		ambVehLiveJoinMu.RUnlock()
		return m
	}
	ambVehLiveJoinMu.RUnlock()

	m := make(map[string]ambVehTripLive, len(snap.TripVehicles))
	for tripID, vLabel := range snap.TripVehicles {
		if vLabel == "" {
			continue
		}
		var info ambVehTripLive
		if dSec, ok := snap.TripDelays[tripID]; ok && int(dSec) >= railMinDelaySec && int(dSec) <= railMaxDelaySec {
			info.delayMins = math.Round(float64(dSec) / 60.0)
			info.hasDelay = true
		}
		if stops := snap.TripStops[tripID]; len(stops) > 0 {
			info.stopID = stops[0]
		}
		if info.hasDelay || info.stopID != "" {
			m[vLabel] = info
		}
	}
	ambVehLiveJoinMu.Lock()
	ambVehLiveJoinSnap = snap
	ambVehLiveJoinMap = m
	ambVehLiveJoinMu.Unlock()
	return m
}

func ambStopNameFromProfile(op *rtCatalogOp, code, stopID string) string {
	if op == nil || op.Profiles == nil || stopID == "" {
		return ""
	}
	if prof := op.Profiles[code]; prof != nil {
		for _, d := range prof.Directions {
			for _, st := range d.Stops {
				if st.ID == stopID {
					return st.Name
				}
			}
		}
	}
	return ""
}

type ambCatalogCacheKey struct {
	snap             *ambVehSnapshot
	movSnap          *movSnapshot
	sagalesPtr       *sagalesPoller
	sagalesVer       uint64
	sagalesByCodeLen int
	sagalesLinesLen  int
	prec             *busCatalogPrecedence
}

type ambCatalogCacheEntry struct {
	key               ambCatalogCacheKey
	catalogOps        []*rtCatalogOp
	vehicles          []ambPrecomputedVeh
	vehiclesByRoute   map[busRouteKey][]int
	unlistedAmbByNorm map[string][]int
	latestObsByRoute  map[busRouteKey]time.Time
}

func (e *ambCatalogCacheEntry) hasFreshRoute(agencyID, code string, now time.Time) bool {
	if e == nil || len(e.latestObsByRoute) == 0 || agencyID == "" || code == "" {
		return false
	}
	obsAt, ok := e.latestObsByRoute[busRouteKey{agencyID: agencyID, code: code}]
	return ok && now.Sub(obsAt) <= ambVehMaxAge
}

func ambFreshCatalogEntry(now time.Time) *ambCatalogCacheEntry {
	p := ambVehLive.Load()
	if p == nil {
		return nil
	}
	snap := p.snap.Load()
	if snap == nil || now.Sub(snap.At) > ambVehMaxAge {
		return nil
	}
	return ambPrecomputedEntry(snap)
}

var (
	ambCatalogCacheMu sync.RWMutex
	ambCatalogCache   *ambCatalogCacheEntry
)

func catalogOpsEqual(a, b []*rtCatalogOp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ambPrecomputedVehicles(snap *ambVehSnapshot) []ambPrecomputedVeh {
	if entry := ambPrecomputedEntry(snap); entry != nil {
		return entry.vehicles
	}
	return nil
}

func ambRecordDedupIdx[K comparable](dst map[K][]int, seen map[K]map[string]int, k K, vehKey string, idx int, precomputed []ambPrecomputedVeh) {
	s := seen[k]
	if s == nil {
		s = map[string]int{}
		seen[k] = s
	}
	if slot, dup := s[vehKey]; dup {
		if precomputed[idx].obsAt.After(precomputed[dst[k][slot]].obsAt) {
			dst[k][slot] = idx
		}
		return
	}
	s[vehKey] = len(dst[k])
	dst[k] = append(dst[k], idx)
}

func ambPrecomputedEntry(snap *ambVehSnapshot) *ambCatalogCacheEntry {
	var movSnap *movSnapshot
	if mp := movLive.Load(); mp != nil {
		movSnap = mp.snap.Load()
	}

	sp := sagalesLive.Load()
	var sagVer uint64
	var sagByCodeLen, sagLinesLen int
	if sp != nil {
		sp.mu.RLock()
		sagVer = sp.catalogVer
		sagByCodeLen = len(sp.byCode)
		sagLinesLen = len(sp.lines)
		sp.mu.RUnlock()
	}

	prec := cachedBusCatalogPrecedence()
	key := ambCatalogCacheKey{
		snap:             snap,
		movSnap:          movSnap,
		sagalesPtr:       sp,
		sagalesVer:       sagVer,
		sagalesByCodeLen: sagByCodeLen,
		sagalesLinesLen:  sagLinesLen,
		prec:             prec,
	}

	// Collect current loaded *rtCatalogOp pointers in candidate priority order
	// using a stack buffer so cache hits perform zero heap allocations.
	var opsBuf [16]*rtCatalogOp
	nCand := 3 + len(moventisNapOperators)
	var ops []*rtCatalogOp
	if nCand <= len(opsBuf) {
		ops = opsBuf[:nCand]
	} else {
		ops = make([]*rtCatalogOp, nCand)
	}
	loadOp := func(id string) *rtCatalogOp {
		v, ok := rtCatalog.Load(id)
		if !ok {
			return nil
		}
		op, _ := v.(*rtCatalogOp)
		if op == nil || len(op.Lines) == 0 {
			return nil
		}
		return op
	}
	ops[0] = loadOp(ambOperator.ID)
	for i, info := range moventisNapOperators {
		ops[1+i] = loadOp(info.ID)
	}
	ops[1+len(moventisNapOperators)] = loadOp(movVallesOperator.ID)
	ops[2+len(moventisNapOperators)] = loadOp(gencatBusOperator.ID)

	ambCatalogCacheMu.RLock()
	cached := ambCatalogCache
	ambCatalogCacheMu.RUnlock()
	if cached != nil && cached.key == key && catalogOpsEqual(cached.catalogOps, ops) {
		return cached
	}

	// Cache miss: compute without holding ambCatalogCacheMu so unrelated
	// pollers or concurrent readers are never blocked across spatial scans.
	skipLine := map[string]bool{}
	skipPts := map[string][][2]float64{}
	addSkipPts := func(norm string, pts [][2]float64) {
		if norm == "" {
			return
		}
		skipLine[norm] = true
		if len(pts) > 0 {
			skipPts[norm] = append(skipPts[norm], pts...)
		}
	}
	if movSnap != nil && movSnap.Static != nil {
		for _, id := range movSnap.Lines {
			l, ok := movSnap.Static.Lines[id]
			if !ok || l.Code == "" {
				continue
			}
			var pts [][2]float64
			for _, rt := range movSnap.Static.Routes[id] {
				if n := len(rt.Stops); n > 0 {
					pts = append(pts, [2]float64{rt.Stops[0].Lat, rt.Stops[0].Lon},
						[2]float64{rt.Stops[n/2].Lat, rt.Stops[n/2].Lon},
						[2]float64{rt.Stops[n-1].Lat, rt.Stops[n-1].Lon})
				}
			}
			addSkipPts(ambNormLine(l.Code), pts)
		}
	}
	if sp != nil {
		sp.mu.RLock()
		key.sagalesVer = sp.catalogVer
		key.sagalesByCodeLen = len(sp.byCode)
		key.sagalesLinesLen = len(sp.lines)
		for code, rids := range sp.byCode {
			if prec.isSuppressed(sagalesAgencyID, code) {
				continue
			}
			var pts [][2]float64
			for _, rid := range rids {
				if lm := sp.lines[rid]; lm != nil {
					for d := 0; d < 2; d++ {
						if dm := lm.Dirs[d]; dm != nil && len(dm.Stops) > 0 {
							n := len(dm.Stops)
							pts = append(pts, [2]float64{dm.Stops[0].Lat, dm.Stops[0].Lon},
								[2]float64{dm.Stops[n/2].Lat, dm.Stops[n/2].Lon},
								[2]float64{dm.Stops[n-1].Lat, dm.Stops[n-1].Lon})
						}
					}
				}
			}
			addSkipPts(ambNormLine(code), pts)
			for _, rid := range rids {
				if rid > 0 {
					addSkipPts(strconv.Itoa(rid), pts)
				}
			}
		}
		sp.mu.RUnlock()
	}

	candidates := ambBusCatalogCandidates()
	catalogs := make([]ambCatalogEntry, 0, len(candidates))
	for i, info := range candidates {
		if op := ops[i]; op != nil {
			catalogs = append(catalogs, ambCatalogEntry{
				info:     info,
				op:       op,
				routeIdx: cachedAmbRouteIndex(info.ID, op),
			})
		}
	}

	keys := make([]string, 0, len(snap.ByLine))
	for k := range snap.ByLine {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	nearAny := func(lat, lon float64, pts [][2]float64) bool {
		for _, pt := range pts {
			if haversineKm(lat, lon, pt[0], pt[1]) <= 15.0 {
				return true
			}
		}
		return false
	}

	var precomputed []ambPrecomputedVeh
	vehiclesByRoute := map[busRouteKey][]int{}
	unlistedAmbByNorm := map[string][]int{}
	seenRouteVeh := map[busRouteKey]map[string]int{}
	seenUnlistedVeh := map[string]map[string]int{}
	latestObsByRoute := map[busRouteKey]time.Time{}
	for _, k := range keys {
		pts := skipPts[k]
		for _, v := range snap.ByLine[k] {
			if skipLine[k] && (len(pts) == 0 || nearAny(v.Lat, v.Lon, pts)) {
				continue
			}
			entry, route, matched := ambResolveCatalogMatch(v, catalogs, prec)
			info := ambOperator
			var op *rtCatalogOp
			if matched && entry != nil {
				info = entry.info
				op = entry.op
			}
			rec := precomputeAmbCatalogVeh(v, snap.At, info, op, route, matched)
			idx := len(precomputed)
			precomputed = append(precomputed, rec)
			vehKey := rec.rawVehID
			if vehKey == "" {
				vehKey = fmtCoordKey(rec.lat, rec.lon)
			}
			if rec.inCatalog && rec.agencyID != "" && rec.code != "" {
				rk := busRouteKey{agencyID: rec.agencyID, code: rec.code}
				if prev, ok := latestObsByRoute[rk]; !ok || rec.obsAt.After(prev) {
					latestObsByRoute[rk] = rec.obsAt
				}
				ambRecordDedupIdx(vehiclesByRoute, seenRouteVeh, rk, vehKey, idx, precomputed)
			} else if !rec.inCatalog && rec.agencyID == ambAgencyID {
				if norm := ambNormLine(rec.code); norm != "" {
					ambRecordDedupIdx(unlistedAmbByNorm, seenUnlistedVeh, norm, vehKey, idx, precomputed)
				}
			}
		}
	}

	storedOps := make([]*rtCatalogOp, len(ops))
	copy(storedOps, ops)
	newEntry := &ambCatalogCacheEntry{
		key:               key,
		catalogOps:        storedOps,
		vehicles:          precomputed,
		vehiclesByRoute:   vehiclesByRoute,
		unlistedAmbByNorm: unlistedAmbByNorm,
		latestObsByRoute:  latestObsByRoute,
	}
	ambCatalogCacheMu.Lock()
	ambCatalogCache = newEntry
	ambCatalogCacheMu.Unlock()
	return newEntry
}

// ambCatalogVehicles returns all live GPS buses from AMB's feed (excluding
// Moventis-followed lines already emitted by movVehiclesWithAMB and Sagalés
// lines already emitted by sagalesAllVehicles), matched against every loaded
// bus catalog (AMB, Moventis Sarbus/Costa/Sarfa/TCC/Lleida, Generalitat
// interurban) and optionally filtered to box.
func ambCatalogVehicles(now time.Time, box *trainBox) []any {
	entry := ambFreshCatalogEntry(now)
	if entry == nil || len(entry.vehicles) == 0 {
		return nil
	}
	liveTrips := ambLiveTripMap()
	var out []any
	for i := range entry.vehicles {
		rec := &entry.vehicles[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if obj := rec.toJSON(now, liveTrips); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

// ambCatalogVehicleCounts counts fresh live GPS buses from AMB's catalog feed
// without resolving ambLiveTripMap() or allocating per-vehicle *Obj maps.
func ambCatalogVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	entry := ambFreshCatalogEntry(now)
	if entry == nil || len(entry.vehicles) == 0 {
		return feedVehicleCounts{}
	}
	var c feedVehicleCounts
	for i := range entry.vehicles {
		rec := &entry.vehicles[i]
		if !box.has(rec.lat, rec.lon) {
			continue
		}
		if now.Sub(rec.obsAt) > ambVehMaxAge {
			continue
		}
		c.Total++
		c.LiveGps++
	}
	return c
}

// ambNormMapLookup resolves a normalized AMB line map entry by code, trying
// exact, dot-stripped, L-stripped, leading-zero-stripped, and L-padded aliases.
func ambNormMapLookup[T any](byLine map[string][]T, code string) []T {
	if len(byLine) == 0 {
		return nil
	}
	norm := ambNormLine(code)
	if norm == "" {
		return nil
	}
	if vs := byLine[norm]; len(vs) > 0 {
		return vs
	}
	if nodot := strings.ReplaceAll(norm, ".", ""); nodot != norm {
		if vs := byLine[nodot]; len(vs) > 0 {
			return vs
		}
	}
	digits := strings.TrimPrefix(norm, "l")
	trimmed := strings.TrimLeft(digits, "0")
	if trimmed != "" && trimmed != norm {
		if vs := byLine[trimmed]; len(vs) > 0 {
			return vs
		}
	}
	if trimmed != "" && trimmed == norm {
		if vs := byLine["l"+trimmed]; len(vs) > 0 {
			return vs
		}
		if len(trimmed) < 4 {
			if vs := byLine["l"+strings.Repeat("0", 4-len(trimmed))+trimmed]; len(vs) > 0 {
				return vs
			}
		}
	}
	return nil
}

// ambByLineLookup resolves live AMB feed vehicles for a line code.
func ambByLineLookup(byLine map[string][]ambVeh, code string) []ambVeh {
	return ambNormMapLookup(byLine, code)
}

// ambLineBuses returns the live GPS buses for one AMB / Moventis NAP /
// Generalitat interurban line in the single-line view (/api/line/<agency>:<code>).
// Ownership, suppression, skipLine exclusion, and missing-geometry rejection
// are shared with the network map overlay via ambPrecomputedEntry.
func ambLineBuses(agencyID, code, direction string, now time.Time) (buses []any, stale int) {
	buses = []any{}
	entry := ambFreshCatalogEntry(now)
	if entry == nil || len(entry.vehicles) == 0 {
		return buses, 0
	}
	routeCode, inCatalog := "", false
	if v, ok := rtCatalog.Load(agencyID); ok {
		if op, _ := v.(*rtCatalogOp); op != nil {
			for _, r := range op.Lines {
				if strings.EqualFold(r.Code, code) {
					routeCode, inCatalog = r.Code, true
					break
				}
			}
			if !inCatalog {
				if cands := cachedAmbRouteIndex(agencyID, op)[ambNormLine(code)]; len(cands) > 0 {
					routeCode, inCatalog = cands[0].Code, true
				}
			}
		}
	}
	var idxs []int
	if inCatalog {
		idxs = entry.vehiclesByRoute[busRouteKey{agencyID: agencyID, code: routeCode}]
	} else if agencyID == ambAgencyID {
		idxs = ambNormMapLookup(entry.unlistedAmbByNorm, code)
	}
	if len(idxs) == 0 {
		return buses, 0
	}
	liveTrips := ambLiveTripMap()
	for _, idx := range idxs {
		rec := &entry.vehicles[idx]
		if direction != "both" && direction != "" && rec.dirStr != "" && rec.dirStr != direction {
			continue
		}
		if now.Sub(rec.obsAt) > ambVehMaxAge {
			stale++
			continue
		}
		if obj := rec.toJSON(now, liveTrips); obj != nil {
			buses = append(buses, obj)
		}
	}
	return buses, stale
}
