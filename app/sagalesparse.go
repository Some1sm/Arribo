package main

// What Sagalés' website answers, read.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
							SeenMs:    nowMs,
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
