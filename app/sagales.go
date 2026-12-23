package main

// Sagalés (plan step 6.2 — Granollers, Mataró–Granollers/Argentona/Canyamars,
// Pineda–Calella, LloretBus, Girona Airport, Vallès):
//
// Polls the public website JSON at
//   https://www.sagales.com/es/real-time-bus/{routeId}/{dir}[?bus=true]
//
// Quirks handled (docs/research/catalonia-2026/03 & 05):
//   - Position key is misspelt `postion` (lat/lon/bearing/speed).
//   - Timestamps (vehicle.timestamp, arrival.time, departure.time) are unix ms.
//   - One physical bus (`vehicle.vehicle.id`) is repeated for each upcoming trip:
//     deduplicated to keep the active/earliest real-time trip per bus.
//   - Route geometry in `ruta.shapes` is a Google encoded polyline (precision 1e5).
//   - Unofficial public source: gated behind ARRIBO_SAGALES=1, labelled
//     "font no oficial", no SQLite history writes.

import (
	"context"
	"encoding/json"
	"fmt"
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
	sagalesAgencyID     = "sagales"
	sagalesBaseURL      = "https://www.sagales.com/es/real-time-bus"
	sagalesUserAgent    = "Mozilla/5.0 (compatible; Arribo transit observatory)"
	sagalesAttribution  = "Sagalés (font no oficial)"
	sagalesMaxBackoff   = 60 * time.Second
	sagalesStaticMaxAge = 20 * time.Hour
	sagalesStaleSec     = 540 // 9 min GPS freshness (active dirs refresh every ~1.5-2 min)
	sagalesActiveTTL    = 12 * time.Minute
	sagalesIdleEvery    = 4 // idle dirs probed every 4th cycle to catch buses starting service
)

var (
	sagalesMinGap   = 900 * time.Millisecond
	sagalesJitterMs = 250
)

// sagalesDefaultLines: Catalonia Sagalés catalog across all 4 sagales.com
// categories (expres, nocturnas, urbanas, interurbanas — excluding Mallorca
// 14xx/15xx, Dénia 991-995, expired Osona 971-978, and empty 302/416/805),
// ordered with high-traffic corridors first so cold start populates them quickly.
// Adaptive active-first polling keeps live buses fresh every ~1.5-2 min while
// skipping empty/one-way directions and staggering idle lines.
var sagalesDefaultLines = []int{
	// Priority: Mataró / Maresme, all exprés.cat, all night lines (N70-N73, N82, N83)
	550, 551, 553, 554, 555, 559, 680, 683, 691,
	211, 212, 213, 218, 221, 321, 324, 326, 446, 617, 640, 642,
	280, 380, 381, 480, 580, 581,
	// Girona / Costa Brava / LloretBus / Airport & Eix-Bus
	400, 405, 601, 602, 603, 604, 605, 607, 613, 650, 663, 671, 672, 673, 674, 675, 677, 800,
	// Vallès Oriental / Occidental, Transgran, BusManresa, Vic, Caldes, Alella, Sant Celoni
	201, 291, 293, 295, 296, 298, 299, 320, 329, 330, 340, 348,
	364, 377, 382, 383, 390, 396,
	406, 408, 424, 427, 455, 468, 512, 582, 588, 589, 590, 591, 596, 598, 646, 690,
	901, 903, 907, 914, 920, 921, 922,
	770, 791, 792, 793, 794, 795, 796, 797, 798, 801, 802, 804,
	980, 981, 982, 983, 984, 985, 986, 987, 988, 989,
	// Remaining Catalonia urban lines (sagales.com/es/lineas/1/lineas-urbanas)
	282, 283, 343, 344, 346, 347, 349, 354, 358, 359, 368, 369, 371, 372, 374,
	378, 379, 384, 385, 389, 391, 393, 395, 397, 583, 597,
	// Remaining Catalonia interurban lines (sagales.com/es/lineas/2/lineas-interurbanas)
	202, 203, 220, 230, 231, 232, 233, 234, 236, 240, 245, 248, 250, 251, 252, 253, 254, 260,
	332, 335, 345, 355, 356, 360, 365, 366, 370, 375, 376,
	407, 410, 412, 418, 420, 422, 425, 426, 428, 429, 430, 431, 432, 433, 434, 436, 437, 438,
	441, 449, 460, 462, 463, 464, 465, 466, 467, 469, 470, 471, 472, 476, 479,
	482, 483, 484, 485, 486, 487, 488, 494, 495, 496, 498, 500, 501, 502, 522, 523,
	557, 558, 560, 561, 565, 566, 567, 568, 570, 571, 572, 573, 576,
	612, 618, 619, 621, 622, 625, 627, 628, 629, 641, 644, 648, 649, 651, 656, 662,
	703, 705, 707, 708, 709, 710, 712, 714, 715, 716, 720, 722, 725, 726, 730, 740,
	750, 752, 753, 758, 760, 761, 777, 779, 781, 782, 784, 785, 786, 787, 788, 789,
}

var sagalesOperator = operatorInfo{
	ID: sagalesAgencyID, Name: "Sagalés", ShortName: "Sagalés",
	Mode: "bus", Tier: "measured", Method: "operator_gps",
	Source: "Posició GPS i previsions de pas publicades per sagales.com (font no oficial).",
}

type sagalesStop struct {
	ID       string
	Code     string
	Name     string
	Lat, Lon float64
	Seq      int
	OnDemand bool
}

type sagalesDirMeta struct {
	DirID    int
	Headsign string
	Stops    []sagalesStop
	Coords   packedPath
	ClicCat  bool
	Alerts   []railAlert
}

type sagalesLineMeta struct {
	RouteID   int
	Code      string // shortName (e.g. "550", "e4", "L011")
	Name      string // longName
	Color     string
	TextColor string
	ClicCat   bool
	Dirs      [2]*sagalesDirMeta
	FetchedAt time.Time
}

type sagalesBus struct {
	VehicleID  string
	LineCode   string
	RouteID    int
	DirID      int
	TripID     string
	Headsign   string
	StopID     string
	StopName   string
	Status     string
	Lat, Lon   float64
	Bearing    *float64 // nil when the feed sends none; 0 is a real north
	Speed      float64
	ObservedMs int64
	DelaySec   *int32
}

type sagalesStopPred struct {
	LineCode  string
	DirID     int
	Headsign  string
	VehicleID string
	TripID    string
	StopID    string
	ArriveMs  int64
	DelaySec  *int32
	RealTime  bool
}

type sagalesPoller struct {
	lineIDs  []int
	baseURL  string
	cacheDir string
	client   *http.Client
	guard    *upstreamBackoff

	mu          sync.RWMutex
	catalogVer  uint64
	lines       map[int]*sagalesLineMeta
	byCode      map[string][]int                     // uppercase code -> routeIDs (primary + variants)
	buses       map[string][]sagalesBus              // "routeID:dir" -> deduplicated active buses
	preds       map[int]map[string][]sagalesStopPred // routeID -> stopID -> upcoming stop predictions
	stopName    map[string]string                    // stopID -> name
	lastActive  map[string]time.Time                 // "routeID:dir" -> last time a live bus/pred was seen
	staticTried map[string]bool                      // "routeID:dir" -> static fetch already attempted
	lastPoll    time.Time
	lastErr     string
	cycles      int
}

var sagalesLive atomic.Pointer[sagalesPoller]

// decodeSagalesPolyline decodes a Google encoded polyline (precision 1e5) into
// [lat, lon] pairs (internal Arribo order).
func decodeSagalesPolyline(enc string) [][2]float64 {
	raw := decodePolyline(enc)
	if len(raw) == 0 {
		return nil
	}
	pts := make([][2]float64, len(raw))
	for i, p := range raw {
		pts[i] = [2]float64{p.Lat, p.Lon}
	}
	return pts
}

type sagalesRawPayload struct {
	Linia *struct {
		ID        string `json:"id"`
		ShortName string `json:"shortName"`
		LongName  string `json:"longName"`
		Color     string `json:"color"`
		TextColor string `json:"textColor"`
	} `json:"linia"`
	Ruta *struct {
		Shapes string `json:"shapes"`
		Stops  []struct {
			ID           json.Number `json:"id"`
			StopCode     string      `json:"stopCode"`
			StopName     string      `json:"stopName"`
			StopLat      json.Number `json:"stopLat"`
			StopLon      json.Number `json:"stopLon"`
			StopSequence int         `json:"stopsequence"`
			OnDemand     int         `json:"onDemand"`
		} `json:"stops"`
	} `json:"ruta"`
	Bus *struct {
		Entities []struct {
			ID         string `json:"id"`
			TripUpdate *struct {
				StopTimeUpdate []struct {
					StopID   string `json:"stopId"`
					RealTime bool   `json:"realTime"`
					Arrival  *struct {
						Delay *int32 `json:"delay"`
						Time  int64  `json:"time"`
					} `json:"arrival"`
					Departure *struct {
						Delay *int32 `json:"delay"`
						Time  int64  `json:"time"`
					} `json:"departure"`
				} `json:"stopTimeUpdate"`
			} `json:"tripUpdate"`
			Vehicle *struct {
				CurrentStatus string `json:"currentStatus"`
				StopID        string `json:"stopId"`
				Timestamp     int64  `json:"timestamp"`
				Postion       *struct {
					Latitude  float64  `json:"latitude"`
					Longitude float64  `json:"longitude"`
					Bearing   *float64 `json:"bearing"`
					Speed     float64  `json:"speed"`
				} `json:"postion"`
				Trip *struct {
					TripID         string `json:"tripId"`
					DirectionID    string `json:"directionId"`
					HeadSign       string `json:"headSign"`
					RouteShortName string `json:"routeShortName"`
				} `json:"trip"`
				Vehicle *struct {
					ID    string `json:"id"`
					Label string `json:"label"`
				} `json:"vehicle"`
			} `json:"vehicle"`
		} `json:"entities"`
	} `json:"bus"`
	Schedule *struct {
		Anada                 bool            `json:"anada"`
		Tornada               bool            `json:"tornada"`
		ClicCat               bool            `json:"clicCat"`
		Incidencies           json.RawMessage `json:"incidencies"`
		RouteDirectionAnada   string          `json:"routeDirectionAnada"`
		RouteDirectionTornada string          `json:"routeDirectionTornada"`
	} `json:"schedule"`
}

func parseSagalesIncidencies(lineCode string, raw json.RawMessage) []railAlert {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		var single map[string]any
		if err2 := json.Unmarshal(raw, &single); err2 == nil && len(single) > 0 {
			items = []map[string]any{single}
		} else {
			var strs []string
			if err3 := json.Unmarshal(raw, &strs); err3 == nil {
				for i, s := range strs {
					if t := cleanMovAlertText(s); t != "" {
						items = append(items, map[string]any{"id": strconv.Itoa(i + 1), "title": t})
					}
				}
			}
		}
	}
	var out []railAlert
	for i, it := range items {
		strField := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := it[k]; ok && v != nil {
					if s := cleanMovAlertText(fmt.Sprint(v)); s != "" {
						return s
					}
				}
			}
			return ""
		}
		hdr := strField("title", "titol", "header", "name", "nom", "asunto")
		desc := strField("description", "descripcio", "text", "body", "missatge", "resum")
		if hdr == "" && desc == "" {
			continue
		}
		if hdr == "" {
			hdr, desc = desc, ""
		} else if desc == hdr {
			desc = ""
		}
		id := strField("id", "nid", "code")
		if id == "" {
			id = fmt.Sprintf("%s:%d", lineCode, i+1)
		}
		out = append(out, railAlert{
			ID:          "sagales:" + id,
			AgencyID:    sagalesAgencyID,
			Header:      hdr,
			Description: desc,
			Lang:        "ca",
			Cause:       "OTHER_CAUSE",
			Effect:      "OTHER_EFFECT",
			Lines:       []string{lineCode},
		})
	}
	return out
}

func parseSagalesColor(hex string) string {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) == 6 {
		return "#" + strings.ToUpper(h)
	}
	return ""
}

// parseSagalesResponse decodes one /es/real-time-bus/{routeId}/{dir} JSON body,
// extracting optional static route metadata, deduplicated live GPS vehicles,
// and upcoming stop predictions.
func parseSagalesResponse(routeID, dirID int, lineCodeFallback string, stopNames map[string]string, body []byte, now time.Time) (
	meta *sagalesDirMeta,
	code, name, color, textColor string,
	buses []sagalesBus,
	preds []sagalesStopPred,
	err error,
) {
	var raw sagalesRawPayload
	if err = json.Unmarshal(body, &raw); err != nil {
		return
	}
	code = lineCodeFallback
	if raw.Linia != nil {
		if s := strings.TrimSpace(raw.Linia.ShortName); s != "" {
			code = s
		}
		name = strings.TrimSpace(raw.Linia.LongName)
		color = parseSagalesColor(raw.Linia.Color)
		textColor = parseSagalesColor(raw.Linia.TextColor)
	}
	if code == "" {
		code = strconv.Itoa(routeID)
	}

	if raw.Ruta != nil && len(raw.Ruta.Stops) > 0 {
		stops := make([]sagalesStop, 0, len(raw.Ruta.Stops))
		for _, s := range raw.Ruta.Stops {
			lat, e1 := s.StopLat.Float64()
			lon, e2 := s.StopLon.Float64()
			if e1 != nil || e2 != nil || (lat == 0 && lon == 0) {
				continue
			}
			id := strings.TrimSpace(s.ID.String())
			if id == "" {
				id = strings.TrimSpace(s.StopCode)
			}
			stops = append(stops, sagalesStop{
				ID:       id,
				Code:     strings.TrimSpace(s.StopCode),
				Name:     strings.TrimSpace(s.StopName),
				Lat:      lat,
				Lon:      lon,
				Seq:      s.StopSequence,
				OnDemand: s.OnDemand != 0,
			})
		}
		sort.SliceStable(stops, func(i, j int) bool { return stops[i].Seq < stops[j].Seq })
		hs := ""
		if raw.Schedule != nil {
			if dirID == 0 && strings.TrimSpace(raw.Schedule.RouteDirectionAnada) != "" {
				hs = strings.TrimSpace(raw.Schedule.RouteDirectionAnada)
			} else if dirID == 1 && strings.TrimSpace(raw.Schedule.RouteDirectionTornada) != "" {
				hs = strings.TrimSpace(raw.Schedule.RouteDirectionTornada)
			}
		}
		if hs == "" && len(stops) > 0 {
			hs = stops[len(stops)-1].Name
		}
		var clic bool
		var alerts []railAlert
		if raw.Schedule != nil {
			clic = raw.Schedule.ClicCat
			alerts = parseSagalesIncidencies(code, raw.Schedule.Incidencies)
		}
		meta = &sagalesDirMeta{
			DirID:    dirID,
			Headsign: hs,
			Stops:    stops,
			Coords:   packPath(decodeSagalesPolyline(raw.Ruta.Shapes)),
			ClicCat:  clic,
			Alerts:   alerts,
		}
	}

	if raw.Bus == nil || len(raw.Bus.Entities) == 0 {
		return
	}

	// Deduplicate by physical bus vehicle.id (Sagalés repeats one bus per
	// upcoming trip). Keep the entity with the earliest upcoming real-time stop
	// (or freshest observation timestamp on a tie).
	type bestCand struct {
		bus       sagalesBus
		nextArrMs int64
	}
	byVeh := map[string]bestCand{}
	nowMs := now.UnixMilli()

	for _, e := range raw.Bus.Entities {
		var delay *int32
		var earliestMs int64
		vehID, tripID, hs, ownDir := "", "", "", dirID
		if e.Vehicle != nil {
			if e.Vehicle.Vehicle != nil {
				vehID = strings.TrimSpace(e.Vehicle.Vehicle.ID)
				if vehID == "" {
					vehID = strings.TrimSpace(e.Vehicle.Vehicle.Label)
				}
			}
			if e.Vehicle.Trip != nil {
				tripID = strings.TrimSpace(e.Vehicle.Trip.TripID)
				hs = strings.TrimSpace(e.Vehicle.Trip.HeadSign)
				ownDir = sagalesTripDir(e.Vehicle.Trip.DirectionID, dirID)
			}
		}
		if e.TripUpdate != nil {
			var fallbackDelay *int32
			for _, stu := range e.TripUpdate.StopTimeUpdate {
				var tMs int64
				var d *int32
				if stu.Arrival != nil && stu.Arrival.Time > 0 {
					tMs = stu.Arrival.Time
					d = stu.Arrival.Delay
				} else if stu.Departure != nil && stu.Departure.Time > 0 {
					tMs = stu.Departure.Time
					d = stu.Departure.Delay
				}
				if tMs <= 0 {
					continue
				}
				if d != nil && fallbackDelay == nil {
					v := *d
					fallbackDelay = &v
				}
				if tMs >= nowMs-60_000 {
					if earliestMs == 0 || tMs < earliestMs {
						earliestMs = tMs
						if d != nil {
							v := *d
							delay = &v
						}
					} else if delay == nil && d != nil {
						v := *d
						delay = &v
					}
					if stu.StopID != "" {
						preds = append(preds, sagalesStopPred{
							LineCode:  code,
							DirID:     ownDir,
							Headsign:  hs,
							VehicleID: vehID,
							TripID:    tripID,
							StopID:    stu.StopID,
							ArriveMs:  tMs,
							DelaySec:  d,
							RealTime:  stu.RealTime,
						})
					}
				}
			}
			if delay == nil {
				delay = fallbackDelay
			}
		}
		if e.Vehicle == nil || e.Vehicle.Postion == nil {
			continue
		}
		pos := e.Vehicle.Postion
		if pos.Latitude == 0 && pos.Longitude == 0 {
			continue
		}
		if vehID == "" {
			vehID = strings.TrimSpace(e.ID)
		}
		if vehID == "" {
			continue
		}
		stName := ""
		if stopNames != nil {
			stName = stopNames[e.Vehicle.StopID]
		}
		// Preserve missing timestamps as 0 (unknown/stale) instead of faking nowMs.
		obs := e.Vehicle.Timestamp
		b := sagalesBus{
			VehicleID:  vehID,
			LineCode:   code,
			RouteID:    routeID,
			DirID:      ownDir,
			TripID:     tripID,
			Headsign:   hs,
			StopID:     e.Vehicle.StopID,
			StopName:   stName,
			Status:     e.Vehicle.CurrentStatus,
			Lat:        pos.Latitude,
			Lon:        pos.Longitude,
			Bearing:    pos.Bearing,
			Speed:      pos.Speed,
			ObservedMs: obs,
			DelaySec:   delay,
		}
		if prev, exists := byVeh[vehID]; !exists ||
			(earliestMs > 0 && (prev.nextArrMs == 0 || earliestMs < prev.nextArrMs)) ||
			(earliestMs == prev.nextArrMs && obs > prev.bus.ObservedMs) {
			byVeh[vehID] = bestCand{bus: b, nextArrMs: earliestMs}
		}
	}
	buses = make([]sagalesBus, 0, len(byVeh))
	for _, c := range byVeh {
		buses = append(buses, c.bus)
	}
	sort.Slice(buses, func(i, j int) bool { return buses[i].VehicleID < buses[j].VehicleID })
	sort.Slice(preds, func(i, j int) bool { return preds[i].ArriveMs < preds[j].ArriveMs })
	return
}

func (p *sagalesPoller) backoffGuard() *upstreamBackoff {
	if p != nil && p.guard != nil {
		return p.guard
	}
	return upstreamGuard
}

func (p *sagalesPoller) fetch(ctx context.Context, routeID, dirID int, busOnly bool) ([]byte, error) {
	u := fmt.Sprintf("%s/%d/%d", p.baseURL, routeID, dirID)
	if busOnly {
		u += "?bus=true"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", sagalesUserAgent)
	req.Header.Set("Accept", "application/json")
	cli := p.client
	if cli == nil {
		cli = rtHTTP
	}
	res, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		ra, hasRA := parseRetryAfter(res.Header.Get("Retry-After"), p.backoffGuard().now(), sagalesMaxBackoff)
		return nil, &upstreamHTTPError{StatusCode: res.StatusCode, RetryAfter: ra, HasRetry: hasRA}
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}

func (p *sagalesPoller) pollOne(ctx context.Context, routeID, dirID int, wantStatic bool) error {
	if dirID < 0 || dirID >= len(sagalesLineMeta{}.Dirs) {
		return nil
	}
	body, err := p.fetch(ctx, routeID, dirID, !wantStatic)
	if err != nil {
		msg := err.Error()
		p.mu.Lock()
		p.lastErr = msg
		p.mu.Unlock()
		return err
	}
	now := time.Now()
	var fallbackCode string
	var snames map[string]string
	p.mu.RLock()
	if lm := p.lines[routeID]; lm != nil {
		fallbackCode = lm.Code
	}
	snames = p.stopName
	p.mu.RUnlock()
	meta, code, name, color, textColor, buses, preds, err := parseSagalesResponse(routeID, dirID, fallbackCode, snames, body, now)
	if err != nil {
		msg := err.Error()
		p.mu.Lock()
		p.lastErr = msg
		p.mu.Unlock()
		return err
	}
	dirKey := sagalesDirKey(routeID, dirID)
	nowMs := now.UnixMilli()
	hasLive := len(buses) > 0
	for _, pr := range preds {
		hasLive = hasLive || pr.RealTime
	}
	p.mu.RLock()
	buses, preds = p.keepOwnDirectionLocked(routeID, dirID, buses, preds)
	p.mu.RUnlock()
	var byStop map[string][]sagalesStopPred
	if len(preds) > 0 {
		byStop = make(map[string][]sagalesStopPred)
		for _, pr := range preds {
			byStop[pr.StopID] = append(byStop[pr.StopID], pr)
		}
	}
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.lastPoll = now
		p.lastErr = ""
		if wantStatic {
			if p.staticTried == nil {
				p.staticTried = map[string]bool{}
			}
			p.staticTried[dirKey] = true
			lm := p.lines[routeID]
			if lm == nil {
				lm = &sagalesLineMeta{RouteID: routeID, Code: code}
				p.lines[routeID] = lm
			}
			if code != "" {
				lm.Code = code
			}
			if name != "" {
				lm.Name = name
			}
			if color != "" {
				lm.Color = color
			}
			if textColor != "" {
				lm.TextColor = textColor
			}
			if meta != nil {
				lm.Dirs[dirID] = meta
				if meta.ClicCat {
					lm.ClicCat = true
				}
				for _, s := range meta.Stops {
					p.stopName[s.ID] = s.Name
				}
			}
			lm.FetchedAt = now
			if lm.Code != "" {
				up := strings.ToUpper(lm.Code)
				exists := false
				for _, existingID := range p.byCode[up] {
					if existingID == routeID {
						exists = true
						break
					}
				}
				if !exists {
					p.byCode[up] = append(p.byCode[up], routeID)
				}
			}
			p.catalogVer++
		}
		if buses != nil {
			p.buses[dirKey] = buses
		}
		if hasLive {
			if p.lastActive == nil {
				p.lastActive = map[string]time.Time{}
			}
			p.lastActive[dirKey] = now
		}
		p.mergePredsLocked(routeID, dirID, nowMs, byStop)
	}()

	bg := busGapsLive.Load()
	dirStr := strconv.Itoa(dirID)
	for _, b := range buses {
		if b.DelaySec != nil && b.LineCode != "" {
			tk := b.TripID
			if tk == "" {
				tk = b.VehicleID
			}
			liveDelaysLive.record(sagalesAgencyID, b.LineCode, b.StopName, tk, *b.DelaySec, now)
		}
		if bg != nil && b.VehicleID != "" && (b.Lat != 0 || b.Lon != 0) {
			obsMs := float64(b.ObservedMs)
			if obsMs <= 0 {
				obsMs = float64(nowMs)
			}
			bg.observeGPS(sagalesAgencyID, b.VehicleID, b.LineCode, dirStr, b.StopName, b.Lat, b.Lon, obsMs)
		}
	}
	noteSagalesSpeeds(ctx, buses)
	return nil
}

// mergePredsLocked replaces predictions for (routeID, dirID), drops stale entries,
// and removes the route map when it becomes empty. Caller must hold p.mu.Lock().
func (p *sagalesPoller) mergePredsLocked(routeID, dirID int, nowMs int64, byStop map[string][]sagalesStopPred) {
	routePreds := p.preds[routeID]
	for stopID, existing := range routePreds {
		var kept []sagalesStopPred
		for _, e := range existing {
			if e.DirID != dirID && e.ArriveMs >= nowMs-60_000 {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(routePreds, stopID)
		} else {
			routePreds[stopID] = kept
		}
	}
	if len(byStop) > 0 {
		if p.preds == nil {
			p.preds = map[int]map[string][]sagalesStopPred{}
		}
		if routePreds == nil {
			routePreds = make(map[string][]sagalesStopPred, len(byStop))
			p.preds[routeID] = routePreds
		}
		for stopID, list := range byStop {
			merged := append(routePreds[stopID], list...)
			sort.Slice(merged, func(i, j int) bool { return merged[i].ArriveMs < merged[j].ArriveMs })
			routePreds[stopID] = merged
		}
	} else if len(routePreds) == 0 {
		delete(p.preds, routeID)
	}
}

func sagalesLineStopCount(lm *sagalesLineMeta) int {
	if lm == nil {
		return 0
	}
	n := 0
	for d := 0; d < 2; d++ {
		if lm.Dirs[d] != nil {
			n += len(lm.Dirs[d].Stops)
		}
	}
	return n
}

// sagalesLinesNear returns true when at least one stop of a lies within maxKm
// of a stop of b, preventing cross-region variants sharing a short code from
// merging buses, predictions, or alerts.
func sagalesLinesNear(a, b *sagalesLineMeta, maxKm float64) bool {
	if a == nil || b == nil {
		return false
	}
	if a.RouteID == b.RouteID {
		return true
	}
	var ptsA, ptsB [][2]float64
	for d := 0; d < 2; d++ {
		if a.Dirs[d] != nil {
			for _, s := range a.Dirs[d].Stops {
				if s.Lat != 0 || s.Lon != 0 {
					ptsA = append(ptsA, [2]float64{s.Lat, s.Lon})
				}
			}
		}
		if b.Dirs[d] != nil {
			for _, s := range b.Dirs[d].Stops {
				if s.Lat != 0 || s.Lon != 0 {
					ptsB = append(ptsB, [2]float64{s.Lat, s.Lon})
				}
			}
		}
	}
	if len(ptsA) == 0 || len(ptsB) == 0 {
		return false
	}
	for _, pa := range ptsA {
		for _, pb := range ptsB {
			if haversineKm(pa[0], pa[1], pb[0], pb[1]) <= maxKm {
				return true
			}
		}
	}
	return false
}

// primaryRouteForCodeLocked picks the single best non-empty route for code
// (highest stop count, breaking ties by byCode / lineIDs order) so catalog
// name, color, and stop profile always come from the same route.
func (p *sagalesPoller) primaryRouteForCodeLocked(code string) *sagalesLineMeta {
	ids := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
	var best *sagalesLineMeta
	bestStops := 0
	for _, id := range ids {
		lm := p.lines[id]
		if lm == nil {
			continue
		}
		n := sagalesLineStopCount(lm)
		if n > bestStops {
			best = lm
			bestStops = n
		}
	}
	return best
}

// routesForCodeLocked returns the primary route for code plus any same-code
// variants within 15 km (e.g. e9/e19/N71/N73 branches), excluding empty or
// geographically unrelated routes.
func (p *sagalesPoller) routesForCodeLocked(code string) []int {
	primary := p.primaryRouteForCodeLocked(code)
	if primary == nil {
		return nil
	}
	ids := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		lm := p.lines[id]
		if lm == nil || sagalesLineStopCount(lm) == 0 {
			continue
		}
		if id == primary.RouteID || sagalesLinesNear(primary, lm, 15.0) {
			out = append(out, id)
		}
	}
	return out
}

func (p *sagalesPoller) publishCatalog() {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.lines) == 0 {
		return
	}
	op := &rtCatalogOp{
		AgencyID: sagalesAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	seenCode := map[string]bool{}
	for _, id := range p.lineIDs {
		lm := p.lines[id]
		if lm == nil || lm.Code == "" || sagalesLineStopCount(lm) == 0 {
			continue
		}
		upCode := strings.ToUpper(lm.Code)
		if seenCode[upCode] {
			continue
		}
		seenCode[upCode] = true
		win := p.primaryRouteForCodeLocked(lm.Code)
		if win == nil {
			win = lm
		}
		prof := &rtLineProfile{Code: win.Code, IsOnDemandService: win.ClicCat}
		for d := 0; d < 2; d++ {
			dm := win.Dirs[d]
			if dm == nil || len(dm.Stops) == 0 {
				continue
			}
			rd := rtLineDirection{
				DirectionID:       d,
				Headsign:          dm.Headsign,
				packed:            dm.Coords,
				GeometryFromStops: len(dm.Coords) == 0,
			}
			for _, s := range dm.Stops {
				rd.Stops = append(rd.Stops, &rtLineStop{ID: s.ID, Name: s.Name, Lat: s.Lat, Lon: s.Lon})
			}
			prof.Directions = append(prof.Directions, rd)
		}
		if len(prof.Directions) == 0 {
			continue
		}
		color := win.Color
		if color == "" {
			color = "#002F6C"
		}
		op.Lines = append(op.Lines, rtRoute{
			Code:      win.Code,
			Name:      win.Name,
			Color:     color,
			TextColor: win.TextColor,
		})
		op.Profiles[win.Code] = followRoads(prof)
	}
	if len(op.Lines) > 0 {
		storeRTCatalog(sagalesAgencyID, completeOperator(op).packPaths())
	}
}

func profileStopCount(p *rtLineProfile) int {
	if p == nil {
		return 0
	}
	n := 0
	for _, d := range p.Directions {
		n += len(d.Stops)
	}
	return n
}

// shouldPollDir implements adaptive active-first polling for Sagalés:
//   - Static metadata is fetched once on startup and refreshed every 20h.
//   - If a direction had no stops after static fetch (one-way/circular), skip live polls.
//   - Active directions (live bus/pred within sagalesActiveTTL) poll every cycle.
//   - Idle directions poll every sagalesIdleEvery cycles (staggered by routeID) to
//     discover buses starting service without slowing down active lines.
func (p *sagalesPoller) shouldPollDir(routeID, dirID, cycle int, now time.Time) (poll, wantStatic bool) {
	if dirID < 0 || dirID >= len(sagalesLineMeta{}.Dirs) {
		return false, false
	}
	dirKey := fmt.Sprintf("%d:%d", routeID, dirID)
	lm := p.lines[routeID]
	if lm == nil || !p.staticTried[dirKey] || now.Sub(lm.FetchedAt) > sagalesStaticMaxAge {
		return true, true
	}
	dm := lm.Dirs[dirID]
	if dm == nil || len(dm.Stops) == 0 {
		return false, false
	}
	if last, ok := p.lastActive[dirKey]; ok && now.Sub(last) <= sagalesActiveTTL {
		return true, false
	}
	if routeID%sagalesIdleEvery == cycle%sagalesIdleEvery {
		return true, false
	}
	return false, false
}

type sagalesStaticCache struct {
	SavedAt     time.Time                `json:"savedAt"`
	Lines       map[int]*sagalesLineMeta `json:"lines"`
	StaticTried map[string]bool          `json:"staticTried"`
}

func sagalesCacheDir() string {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "sagales")
}

func (p *sagalesPoller) cachePath() string {
	if p.cacheDir == "" {
		return ""
	}
	return filepath.Join(p.cacheDir, "static.json")
}

func (p *sagalesPoller) loadCache() int {
	path := p.cachePath()
	if path == "" {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var sc sagalesStaticCache
	if json.Unmarshal(b, &sc) != nil || len(sc.Lines) == 0 {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lines == nil {
		p.lines = map[int]*sagalesLineMeta{}
	}
	if p.byCode == nil {
		p.byCode = map[string][]int{}
	}
	if p.stopName == nil {
		p.stopName = map[string]string{}
	}
	if p.staticTried == nil {
		p.staticTried = map[string]bool{}
	}
	for k, v := range sc.StaticTried {
		if v {
			p.staticTried[k] = true
		}
	}
	loaded, texts := 0, textsOnce{}
	seen := map[int]bool{}
	addLine := func(id int, lm *sagalesLineMeta) {
		if lm == nil || lm.Code == "" || seen[id] {
			return
		}
		seen[id] = true
		lm.RouteID = id
		for d := 0; d < 2; d++ {
			if dm := lm.Dirs[d]; dm != nil {
				dm.Alerts = nil // never resurrect stale alerts from disk
				dm.compact(texts)
				for _, s := range dm.Stops {
					p.stopName[s.ID] = s.Name
				}
			}
		}
		p.lines[id] = lm
		up := strings.ToUpper(lm.Code)
		exists := false
		for _, eid := range p.byCode[up] {
			if eid == id {
				exists = true
				break
			}
		}
		if !exists {
			p.byCode[up] = append(p.byCode[up], id)
		}
		loaded++
	}
	// Preserve configured lineIDs order first so primary variants lead byCode[code].
	for _, id := range p.lineIDs {
		if lm := sc.Lines[id]; lm != nil {
			addLine(id, lm)
		}
	}
	if loaded > 0 {
		p.catalogVer++
	}
	return loaded
}

func (p *sagalesPoller) saveCache() {
	path := p.cachePath()
	if path == "" {
		return
	}
	var sc sagalesStaticCache
	hasLines := false
	func() {
		p.mu.RLock()
		defer p.mu.RUnlock()
		if len(p.lines) == 0 {
			return
		}
		hasLines = true
		sc = sagalesStaticCache{
			SavedAt:     time.Now(),
			Lines:       make(map[int]*sagalesLineMeta, len(p.lines)),
			StaticTried: make(map[string]bool, len(p.staticTried)),
		}
		for id, lm := range p.lines {
			if lm == nil {
				continue
			}
			cp := *lm
			for d := 0; d < 2; d++ {
				if lm.Dirs[d] != nil {
					dm := *lm.Dirs[d]
					dm.Alerts = nil
					cp.Dirs[d] = &dm
				}
			}
			sc.Lines[id] = &cp
		}
		for k, v := range p.staticTried {
			if v {
				sc.StaticTried[k] = true
			}
		}
	}()
	if !hasLines {
		return
	}

	_, _ = writeJSONAtomic(path, &sc)
}

// sagalesNextGap computes the next inter-request delay for Sagalés, retaining
// jitter during exponential error backoff and honoring Retry-After headers.
func sagalesNextGap(guard *upstreamBackoff, key string, err error) time.Duration {
	if guard == nil {
		guard = upstreamGuard
	}
	if err == nil {
		guard.recordSuccess(key)
		return sagalesMinGap + time.Duration(guard.randFloat()*float64(sagalesJitterMs))*time.Millisecond
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	return guard.recordFailureWithRetryAfter(key, status, ra, hasRA, upstreamBackoffConfig{
		Base: sagalesMinGap * 2,
		Min:  sagalesMinGap,
		Max:  sagalesMaxBackoff,
	})
}

func (p *sagalesPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	guard := p.backoffGuard()
	backoffKey := "sagales:" + upstreamHostKey(p.baseURL)
	dirtyCache := false
	defer func() {
		if dirtyCache {
			recoverRun("Sagalés:saveCache", p.saveCache)
		}
	}()
	for {
		staticChanged := false
		pendingStatic := 0
		lastPublish := time.Time{}
		var cycle int
		func() {
			p.mu.RLock()
			defer p.mu.RUnlock()
			cycle = p.cycles
		}()
		for _, id := range p.lineIDs {
			for d := 0; d < 2; d++ {
				if ctx.Err() != nil {
					return
				}
				var poll, wantStatic bool
				func() {
					p.mu.RLock()
					defer p.mu.RUnlock()
					poll, wantStatic = p.shouldPollDir(id, d, cycle, time.Now())
				}()
				if !poll {
					continue
				}
				var pollErr error
				if recoverRun("Sagalés", func() {
					pollErr = p.pollOne(ctx, id, d, wantStatic)
					if wantStatic {
						staticChanged = true
						dirtyCache = true
						pendingStatic++
						// Debounce catalog publication during cold start so railRoutesCache
						// and linesCache are not invalidated on every single line.
						if lastPublish.IsZero() || pendingStatic >= 15 || time.Since(lastPublish) >= 30*time.Second {
							p.publishCatalog()
							p.saveCache()
							dirtyCache = false
							pendingStatic = 0
							lastPublish = time.Now()
						}
					}
				}) {
					pollErr = errRecoveredPanic
				}
				gap := sagalesNextGap(guard, backoffKey, pollErr)
				if !sleepWithContext(ctx, gap) {
					return
				}
			}
		}
		if staticChanged && pendingStatic > 0 {
			recoverRun("Sagalés:publish", func() {
				p.publishCatalog()
				p.saveCache()
				dirtyCache = false
			})
		}
		func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.cycles++
		}()
	}
}

func startSagalesPoller() (stop func()) {
	if os.Getenv("ARRIBO_SAGALES") != "1" {
		return func() {}
	}
	ids := sagalesDefaultLines
	if s := strings.TrimSpace(os.Getenv("ARRIBO_SAGALES_LINES")); s != "" {
		ids = nil
		for _, part := range strings.Split(s, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
				ids = append(ids, n)
			}
		}
		if len(ids) == 0 {
			return func() {}
		}
	}
	p := &sagalesPoller{
		lineIDs:     ids,
		baseURL:     sagalesBaseURL,
		cacheDir:    sagalesCacheDir(),
		lines:       map[int]*sagalesLineMeta{},
		byCode:      map[string][]int{},
		buses:       map[string][]sagalesBus{},
		preds:       map[int]map[string][]sagalesStopPred{},
		stopName:    map[string]string{},
		lastActive:  map[string]time.Time{},
		staticTried: map[string]bool{},
	}
	if n := p.loadCache(); n > 0 {
		p.publishCatalog()
		log.Printf("[Sagalés] loaded %d cached lines from %s", n, p.cachePath())
	}
	sagalesLive.Store(p)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go p.run(ctx, &wg)
	log.Printf("[Sagalés] polling %d lines (ARRIBO_SAGALES=1, font no oficial)", len(ids))
	return func() {
		sagalesLive.CompareAndSwap(p, nil)
		cancel()
		wg.Wait()
	}
}

// sagalesLineBuses builds the live GPS vehicle objects for /api/line/sagales:<code>.
func sagalesLineBuses(code, direction string, now time.Time) (buses []any, stale int) {
	buses = []any{}
	p := sagalesLive.Load()
	if p == nil {
		return buses, 0
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	routeIDs := p.routesForCodeLocked(code)
	if len(routeIDs) == 0 {
		return buses, 0
	}
	nowMs := now.UnixMilli()
	ref := sagalesAgencyID + ":" + code
	seenVeh := map[string]bool{}
	for _, routeID := range routeIDs {
		for d := 0; d < 2; d++ {
			dirStr := strconv.Itoa(d)
			if direction != "both" && direction != "" && direction != dirStr {
				continue
			}
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.VehicleID != "" && seenVeh[b.VehicleID] {
					continue
				}
				if b.ObservedMs <= 0 {
					stale++
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					stale++
					continue
				}
				if b.VehicleID != "" {
					seenVeh[b.VehicleID] = true
				}
				var delayMins any = nil
				var delaySec any = nil
				if b.DelaySec != nil {
					delaySec = float64(*b.DelaySec)
					delayMins = math.Round(float64(*b.DelaySec) / 60)
				}
				status, badge := busDelayLabelAny(delayMins)
				buses = append(buses, b.tellAhead(O(
					"id", sagalesAgencyID+":"+b.VehicleID,
					"agencyId", sagalesAgencyID,
					"agency", sagalesOperator.Name,
					"mode", "bus",
					"vehicleId", b.VehicleID,
					"label", b.LineCode+"-"+b.VehicleID,
					"lineId", ref,
					"lineCode", b.LineCode,
					"direction", dirStr,
					"destination", strOrNil(b.Headsign),
					"tripId", strOrNil(b.TripID),
					"lat", b.Lat,
					"lon", b.Lon,
					"latitude", b.Lat,
					"longitude", b.Lon,
					"bearing", sagalesBearing(b.Bearing, false),
					"speed", b.Speed,
					"stopId", strOrNil(b.StopID),
					"stopName", strOrNil(b.StopName),
					"toStop", strOrNil(b.StopName),
					"currentStatus", strOrNil(b.Status),
					"observedAt", float64(b.ObservedMs),
					"ageSec", math.Round(ageSec),
					"stale", false,
					"isRealTime", true,
					"isEstimated", false,
					"isTheoretical", false,
					"isGhostVehicle", false,
					"positionSource", "sagales_gps_unofficial",
					"unofficial", true,
					"delaySec", delaySec,
					"delayMins", delayMins,
					"delayMinutes", delayMins,
					"delayStatus", status,
					"delayBadgeText", badge,
					"delayFormatted", badge,
					"delaySource", "sagales_unofficial",
					"delayDiscarded", false,
					"attribution", sagalesAttribution,
				), now))
			}
		}
	}
	return buses, stale
}

// sagalesAllVehicles returns all live GPS Sagalés buses across all followed
// lines for the homepage network map, optionally filtered to box.
func sagalesAllVehicles(now time.Time, box *trainBox) []any {
	p := sagalesLive.Load()
	if p == nil {
		return nil
	}
	prec := cachedBusCatalogPrecedence()
	p.mu.RLock()
	defer p.mu.RUnlock()
	nowMs := now.UnixMilli()
	var out []any
	for _, routeID := range p.lineIDs {
		lm := p.lines[routeID]
		if lm != nil && prec.isSuppressed(sagalesAgencyID, lm.Code) {
			continue
		}
		color := "#007a5a"
		textColor := "#ffffff"
		lineName := ""
		if lm != nil {
			if lm.Color != "" {
				color = lm.Color
			}
			if lm.TextColor != "" {
				textColor = lm.TextColor
			}
			lineName = lm.Name
		}
		for d := 0; d < 2; d++ {
			dirStr := strconv.Itoa(d)
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.LineCode != "" && prec.isSuppressed(sagalesAgencyID, b.LineCode) {
					continue
				}
				if !box.has(b.Lat, b.Lon) {
					continue
				}
				if b.ObservedMs <= 0 {
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					continue
				}
				ref := sagalesAgencyID + ":" + b.LineCode
				out = append(out, b.tellAhead(O(
					"id", sagalesAgencyID+":"+b.VehicleID,
					"agencyId", sagalesAgencyID,
					"agency", sagalesOperator.Name,
					"mode", "bus",
					"vehicleId", b.VehicleID,
					"vehicleRef", b.VehicleID,
					"label", b.LineCode+"-"+b.VehicleID,
					"lineId", ref,
					"lineCode", b.LineCode,
					"lineRef", ref,
					"lineName", strOrNil(lineName),
					"color", color,
					"textColor", textColor,
					"direction", dirStr,
					"directionId", dirStr,
					"destination", strOrNil(b.Headsign),
					"lat", jsRound(b.Lat*1e6)/1e6, "lon", jsRound(b.Lon*1e6)/1e6,
					"latitude", jsRound(b.Lat*1e6)/1e6, "longitude", jsRound(b.Lon*1e6)/1e6,
					"bearing", sagalesBearing(b.Bearing, true),
					"stopName", strOrNil(b.StopName),
					"currentStatus", strOrNil(b.Status),
					"isEstimated", false,
					"isRealTime", true,
					"isTheoretical", false,
					"isGhostVehicle", false,
					"positionSource", "sagales_gps_unofficial",
					"predictionAgeSec", math.Round(ageSec),
					"ageSec", math.Round(ageSec),
					"delayMins", nil,
					"stale", false,
					"attribution", sagalesAttribution,
				), now))
			}
		}
	}
	return out
}

// sagalesVehicleCounts counts live GPS Sagalés buses across all followed lines
// without allocating per-vehicle *Obj maps.
func sagalesVehicleCounts(now time.Time, box *trainBox) feedVehicleCounts {
	p := sagalesLive.Load()
	if p == nil {
		return feedVehicleCounts{}
	}
	prec := cachedBusCatalogPrecedence()
	p.mu.RLock()
	defer p.mu.RUnlock()
	nowMs := now.UnixMilli()
	var c feedVehicleCounts
	for _, routeID := range p.lineIDs {
		if lm := p.lines[routeID]; lm != nil && prec.isSuppressed(sagalesAgencyID, lm.Code) {
			continue
		}
		for d := 0; d < 2; d++ {
			for _, b := range p.dirBusesLocked(routeID, d) {
				if b.LineCode != "" && prec.isSuppressed(sagalesAgencyID, b.LineCode) {
					continue
				}
				if !box.has(b.Lat, b.Lon) {
					continue
				}
				if b.ObservedMs <= 0 {
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					continue
				}
				c.Total++
				c.LiveGps++
			}
		}
	}
	return c
}

// sagalesStopDepartures builds the stop departure board for a Sagalés stop.
func sagalesStopDepartures(stop rtLineStop, code, direction string, now time.Time) *Obj {
	deps := []any{}
	p := sagalesLive.Load()
	if p != nil {
		p.mu.RLock()
		routeIDs := p.routesForCodeLocked(code)
		var list []sagalesStopPred
		for _, routeID := range routeIDs {
			list = append(list, p.preds[routeID][stop.ID]...)
		}
		p.mu.RUnlock()
		if len(routeIDs) > 1 && len(list) > 1 {
			sort.Slice(list, func(i, j int) bool { return list[i].ArriveMs < list[j].ArriveMs })
		}

		nowMs := now.UnixMilli()
		for _, pr := range list {
			dirStr := strconv.Itoa(pr.DirID)
			if direction != "" && dirStr != direction {
				continue
			}
			mins := math.Floor(float64(pr.ArriveMs-nowMs) / 60000)
			if mins < 0 {
				continue
			}
			var delayMins any = nil
			if pr.DelaySec != nil {
				delayMins = math.Round(float64(*pr.DelaySec) / 60)
			}
			status, badge := busDelayLabelAny(delayMins)
			if !pr.RealTime {
				status, badge = "scheduled", "Horari"
			}
			hhmm := time.UnixMilli(pr.ArriveMs).In(madrid).Format("15:04")
			deps = append(deps, O(
				"tripId", strOrNil(pr.TripID),
				"vehicleId", strOrNil(pr.VehicleID),
				"destination", strOrNil(pr.Headsign),
				"direction", dirStr,
				"departureTime", hhmm,
				"scheduledTime", hhmm,
				"aimedIso", isoString(pr.ArriveMs),
				"expectedIso", isoString(pr.ArriveMs),
				"minutesAway", mins,
				"delayMins", delayMins,
				"delayMinutes", delayMins,
				"delayStatus", status,
				"delayBadgeText", badge,
				"delaySource", "sagales_unofficial",
				"delayDiscarded", false,
				"isRealTime", pr.RealTime,
				"isEstimated", false,
				"isTheoretical", !pr.RealTime,
				"isCancelled", false,
				"unofficial", true,
				"platform", nil,
				"platformSource", nil,
				"platformChanged", false,
				"scheduledPlatform", nil,
			))
			if len(deps) >= railDepShown {
				break
			}
		}
	}
	return O(
		"stop", O("id", stop.ID, "name", stop.Name, "lat", stop.Lat, "lon", stop.Lon, "agencyId", sagalesAgencyID),
		"departures", deps,
		"windowMinutes", float64(railDepWindowSec/60),
		"source", "sagales_unofficial",
		"unofficial", true,
		"attribution", sagalesAttribution,
	)
}

// sagalesAlertsFor returns active inline alerts parsed from Sagalés
// real-time-bus schedule.incidencies, formatted identically to railAlertsJSON.
func sagalesAlertsFor(agencyID, line string) []any {
	if agencyID != "" && agencyID != sagalesAgencyID {
		return nil
	}
	p := sagalesLive.Load()
	if p == nil {
		return nil
	}
	want := strings.ToUpper(strings.TrimSpace(line))
	p.mu.RLock()
	defer p.mu.RUnlock()
	seen := map[string]bool{}
	var out []any
	var targets []*sagalesLineMeta
	if want != "" {
		for _, id := range p.routesForCodeLocked(want) {
			if lm := p.lines[id]; lm != nil {
				targets = append(targets, lm)
			}
		}
	} else {
		for _, id := range p.lineIDs {
			if lm := p.lines[id]; lm != nil && sagalesLineStopCount(lm) > 0 {
				targets = append(targets, lm)
			}
		}
	}
	for _, lm := range targets {
		for d := 0; d < 2; d++ {
			dm := lm.Dirs[d]
			if dm == nil {
				continue
			}
			for _, a := range dm.Alerts {
				if seen[a.ID] {
					continue
				}
				seen[a.ID] = true
				lines := make([]any, len(a.Lines))
				for i, l := range a.Lines {
					lines[i] = l
				}
				out = append(out, O(
					"id", a.ID, "agencyId", sagalesAgencyID,
					"header", strOrNil(a.Header), "description", strOrNil(a.Description),
					"lang", strOrNil(a.Lang), "url", nil,
					"cause", a.Cause, "effect", a.Effect,
					"featured", false,
					"lines", lines, "stops", []any{}, "activePeriods", []any{},
				))
			}
		}
	}
	return out
}
