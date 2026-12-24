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
	"net/http"
	"os"
	"path/filepath"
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
	said     sameAnswers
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
	stopPolling := runPoller("AMB-GPS", 0, p.step, func() { ambVehLive.CompareAndSwap(p, nil) })
	log.Printf("[AMB-GPS] polling %s every %s (ARRIBO_AMB_VEHICLES=1, font no oficial)", ambVehURL, ambVehGap)
	return func() {
		stopPolling()
		p.saveTracked(time.Now(), true)
	}
}

func (p *ambVehPoller) step(ctx context.Context) time.Duration {
	var err error
	if recoverRun("AMB-GPS", func() {
		err = p.poll(ctx)
	}) {
		err = errRecoveredPanic
	}
	sourcesHealth.note(ctx, srcAmbApp, err, time.Now())
	backoffKey := "amb_veh:" + upstreamHostKey(ambVehURL)
	if err == nil {
		upstreamGuard.recordSuccess(backoffKey)
		return ambVehGap
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	if !isRetryableHTTPStatus(status) && status != 0 {
		return ambVehGap
	}
	return upstreamGuard.recordFailureWithRetryAfter(backoffKey, status, ra, hasRA, upstreamBackoffConfig{
		Base: ambVehGap * 2,
		Min:  ambVehGap,
		Max:  5 * time.Minute,
	})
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
		return p.unusable(errors.New("bad JSON"))
	}
	arr, _ := v.([]any)
	now := time.Now()
	var fresh []ambVeh
	var at []LatLon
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
		at = append(at, LatLon{lat, lon})
	}
	if err := p.believed(at, now); err != nil {
		return p.unusable(err)
	}
	byLine := p.mergeAndSnapshot(fresh, now)
	p.snap.Store(&ambVehSnapshot{At: now, ByLine: byLine})
	p.saveTracked(now, false)
	recordAmbDelays(byLine, now)
	noteAmbSpeeds(ctx, p.snap.Load(), now)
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
		p.lastOK, p.lastErr = now, ""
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
