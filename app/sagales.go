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
	sagalesMinGap       = 1500 * time.Millisecond
	sagalesStaticMaxAge = 20 * time.Hour
	sagalesStaleSec     = 540 // 9 min GPS freshness across full Catalonia cycle (~6 min)
)

// sagalesDefaultLines: comprehensive Catalonia Sagalés networks with live GPS
// and stop delays:
//   - Mataró / Maresme: 550, 551, 553, 554, 555, 559, 691 (Pineda-Calella)
//   - Vallès Oriental / Occidental & BCN corridors: 201, 211, 212, 213, 221,
//     295, 296, 302, 320, 329 (Mollet L2), 330, 340, 348, 390, 396 (Mollet L1),
//     400, 405, 406, 408, 416, 427, 455, 582, 590, 591 (Cardedeu), 596, 598
//   - Transgran Granollers: 512, 901, 903, 907, 914, 920, 921, 922
//   - BusManresa: 770, 791..798, 801, 802, 804, 805
//   - Urbà de Vic (old 971..978 + new 10-line network 980..989) & Osona/Ripoll (468)
//   - Caldes de Montbui (291, 293, 298, 299), Alella (646, 690), Sant Celoni (588, 589),
//     Bigues i Riells (364, 377, 382, 383), L'Ametlla (424)
//   - Girona / Costa Brava / LloretBus / Airport & Eix-Bus (Girona-Lleida):
//     601..605, 607 (GRO), 613, 617 (e4), 650, 663, 671..675, 677, 800 (L-28 Eix-Bus)
//   - Night lines (Línies Nocturnes):
//     280 (N70), 380 (N71), 480 (N72), 580 (N73), 680 (N82), 683 (N83)
var sagalesDefaultLines = []int{
	550, 551, 553, 554, 680, 683, 400, 405, 691, 601, 604, 617, 671, 672, 673,
	555, 559, 602, 603, 605, 607, 613, 650, 663, 674, 675, 677, 800,
	280, 380, 480, 580,
	201, 211, 212, 213, 221, 291, 293, 295, 296, 298, 299, 302, 320, 329, 330, 340, 348,
	364, 377, 382, 383, 390, 396,
	406, 408, 416, 424, 427, 455, 468, 512, 582, 588, 589, 590, 591, 596, 598, 646, 690,
	901, 903, 907, 914, 920, 921, 922,
	770, 791, 792, 793, 794, 795, 796, 797, 798, 801, 802, 804, 805,
	971, 972, 973, 974, 976, 977, 978,
	980, 981, 982, 983, 984, 985, 986, 987, 988, 989,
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
	Coords   [][2]float64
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
	Bearing    float64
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
	lineIDs []int
	baseURL string
	client  *http.Client

	mu       sync.RWMutex
	lines    map[int]*sagalesLineMeta
	byCode   map[string]int               // uppercase code -> routeID
	buses    map[string][]sagalesBus      // "routeID:dir" -> deduplicated active buses
	preds    map[string][]sagalesStopPred // "routeID:stopID" -> upcoming stop predictions
	stopName map[string]string            // stopID -> name
	lastPoll time.Time
	lastErr  string
	cycles   int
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
					Latitude  float64 `json:"latitude"`
					Longitude float64 `json:"longitude"`
					Bearing   float64 `json:"bearing"`
					Speed     float64 `json:"speed"`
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
			Coords:   decodeSagalesPolyline(raw.Ruta.Shapes),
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
		vehID, tripID, hs := "", "", ""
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
			}
		}
		if e.TripUpdate != nil {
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
				if d != nil && delay == nil {
					v := *d
					delay = &v
				}
				if tMs >= nowMs-60_000 {
					if earliestMs == 0 || tMs < earliestMs {
						earliestMs = tMs
					}
					if stu.StopID != "" {
						preds = append(preds, sagalesStopPred{
							LineCode:  code,
							DirID:     dirID,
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
		obs := e.Vehicle.Timestamp
		if obs <= 0 {
			obs = nowMs
		}
		b := sagalesBus{
			VehicleID:  vehID,
			LineCode:   code,
			RouteID:    routeID,
			DirID:      dirID,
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
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}

func (p *sagalesPoller) pollOne(ctx context.Context, routeID, dirID int, wantStatic bool) {
	body, err := p.fetch(ctx, routeID, dirID, !wantStatic)
	if err != nil {
		p.mu.Lock()
		p.lastErr = err.Error()
		p.mu.Unlock()
		return
	}
	now := time.Now()
	p.mu.RLock()
	fallbackCode := ""
	if lm := p.lines[routeID]; lm != nil {
		fallbackCode = lm.Code
	}
	snames := p.stopName
	p.mu.RUnlock()

	meta, code, name, color, textColor, buses, preds, err := parseSagalesResponse(routeID, dirID, fallbackCode, snames, body, now)
	if err != nil {
		p.mu.Lock()
		p.lastErr = err.Error()
		p.mu.Unlock()
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastPoll = now
	p.lastErr = ""

	if wantStatic {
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
		p.byCode[strings.ToUpper(lm.Code)] = routeID
	}

	if buses != nil {
		p.buses[fmt.Sprintf("%d:%d", routeID, dirID)] = buses
	}
	for _, b := range buses {
		if b.DelaySec != nil && b.LineCode != "" {
			tk := b.TripID
			if tk == "" {
				tk = b.VehicleID
			}
			liveDelaysLive.record(sagalesAgencyID, b.LineCode, b.StopName, tk, *b.DelaySec, now)
		}
	}
	if bg := busGapsLive.Load(); bg != nil {
		dirStr := strconv.Itoa(dirID)
		for _, b := range buses {
			if b.VehicleID == "" || (b.Lat == 0 && b.Lon == 0) {
				continue
			}
			obsMs := float64(b.ObservedMs)
			if obsMs <= 0 {
				obsMs = float64(now.UnixMilli())
			}
			bg.observeGPS(sagalesAgencyID, b.VehicleID, b.LineCode, dirStr, b.StopName, b.Lat, b.Lon, obsMs)
		}
	}

	// Rebuild predictions for this (routeID, dirID) across stops.
	byStop := map[string][]sagalesStopPred{}
	for _, pr := range preds {
		key := fmt.Sprintf("%d:%s", routeID, pr.StopID)
		byStop[key] = append(byStop[key], pr)
	}
	// Replace only entries belonging to this direction, and drop stale predictions.
	nowMs := now.UnixMilli()
	prefix := strconv.Itoa(routeID) + ":"
	for k, existing := range p.preds {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		var kept []sagalesStopPred
		for _, e := range existing {
			if e.DirID != dirID && e.ArriveMs >= nowMs-60_000 {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(p.preds, k)
		} else {
			p.preds[k] = kept
		}
	}
	for k, list := range byStop {
		merged := append(p.preds[k], list...)
		sort.Slice(merged, func(i, j int) bool { return merged[i].ArriveMs < merged[j].ArriveMs })
		p.preds[k] = merged
	}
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
	for _, id := range p.lineIDs {
		lm := p.lines[id]
		if lm == nil || lm.Code == "" {
			continue
		}
		op.Lines = append(op.Lines, rtRoute{
			Code:      lm.Code,
			Name:      lm.Name,
			Color:     lm.Color,
			TextColor: lm.TextColor,
		})
		prof := &rtLineProfile{Code: lm.Code, IsOnDemandService: lm.ClicCat}
		for d := 0; d < 2; d++ {
			dm := lm.Dirs[d]
			if dm == nil || len(dm.Stops) == 0 {
				continue
			}
			rd := rtLineDirection{
				DirectionID:       d,
				Headsign:          dm.Headsign,
				Geometry:          dm.Coords,
				GeometryFromStops: len(dm.Coords) == 0,
			}
			for _, s := range dm.Stops {
				rd.Stops = append(rd.Stops, rtLineStop{ID: s.ID, Name: s.Name, Lat: s.Lat, Lon: s.Lon})
			}
			prof.Directions = append(prof.Directions, rd)
		}
		if len(prof.Directions) > 0 {
			op.Profiles[lm.Code] = prof
		}
	}
	if len(op.Lines) > 0 {
		rtCatalog.Store(sagalesAgencyID, op)
	}
}

func (p *sagalesPoller) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		staticChanged := false
		pendingStatic := 0
		lastPublish := time.Time{}
		for _, id := range p.lineIDs {
			for d := 0; d < 2; d++ {
				if ctx.Err() != nil {
					return
				}
				p.mu.RLock()
				lm := p.lines[id]
				wantStatic := lm == nil || lm.Dirs[d] == nil || time.Since(lm.FetchedAt) > sagalesStaticMaxAge
				p.mu.RUnlock()
				p.pollOne(ctx, id, d, wantStatic)
				p.mu.RLock()
				hasErr := p.lastErr != ""
				p.mu.RUnlock()
				if wantStatic {
					staticChanged = true
					pendingStatic++
					// Debounce catalog publication during cold start so railRoutesCache
					// and linesCache are not invalidated on every single line.
					if lastPublish.IsZero() || pendingStatic >= 10 || time.Since(lastPublish) >= 30*time.Second {
						p.publishCatalog()
						pendingStatic = 0
						lastPublish = time.Now()
					}
				}
				gap := sagalesMinGap
				if hasErr {
					gap = sagalesMinGap * 3
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(gap):
				}
			}
		}
		if staticChanged && pendingStatic > 0 {
			p.publishCatalog()
		}
		p.mu.Lock()
		p.cycles++
		p.mu.Unlock()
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
		lineIDs:  ids,
		baseURL:  sagalesBaseURL,
		lines:    map[int]*sagalesLineMeta{},
		byCode:   map[string]int{},
		buses:    map[string][]sagalesBus{},
		preds:    map[string][]sagalesStopPred{},
		stopName: map[string]string{},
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
	routeID, ok := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		return buses, 0
	}
	nowMs := now.UnixMilli()
	ref := sagalesAgencyID + ":" + code
	for d := 0; d < 2; d++ {
		dirStr := strconv.Itoa(d)
		if direction != "both" && direction != "" && direction != dirStr {
			continue
		}
		for _, b := range p.buses[fmt.Sprintf("%d:%d", routeID, d)] {
			ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
			if ageSec > sagalesStaleSec {
				stale++
				continue
			}
			var delayMins any = nil
			var delaySec any = nil
			if b.DelaySec != nil {
				delaySec = float64(*b.DelaySec)
				delayMins = math.Round(float64(*b.DelaySec) / 60)
			}
			status, badge := busDelayLabelAny(delayMins)
			buses = append(buses, O(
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
				"bearing", b.Bearing,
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
			))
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
	p.mu.RLock()
	defer p.mu.RUnlock()
	nowMs := now.UnixMilli()
	var out []any
	for _, routeID := range p.lineIDs {
		lm := p.lines[routeID]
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
			for _, b := range p.buses[fmt.Sprintf("%d:%d", routeID, d)] {
				if !box.has(b.Lat, b.Lon) {
					continue
				}
				ageSec := math.Max(0, float64(nowMs-b.ObservedMs)/1000)
				if ageSec > sagalesStaleSec {
					continue
				}
				ref := sagalesAgencyID + ":" + b.LineCode
				out = append(out, O(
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
					"bearing", jsRound(b.Bearing),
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
				))
			}
		}
	}
	return out
}

// sagalesStopDepartures builds the stop departure board for a Sagalés stop.
func sagalesStopDepartures(stop rtLineStop, code, direction string, now time.Time) *Obj {
	deps := []any{}
	p := sagalesLive.Load()
	if p != nil {
		p.mu.RLock()
		routeID, ok := p.byCode[strings.ToUpper(strings.TrimSpace(code))]
		var list []sagalesStopPred
		if ok {
			list = append(list, p.preds[fmt.Sprintf("%d:%s", routeID, stop.ID)]...)
		}
		p.mu.RUnlock()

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
	for _, lm := range p.lines {
		if lm == nil {
			continue
		}
		if want != "" && strings.ToUpper(lm.Code) != want {
			continue
		}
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
