package main

// Real-time files as JSON, for `arribo gtfsrt-dump`.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func enumName(val int, names []string) string {
	if val >= 0 && val < len(names) && names[val] != "" {
		return names[val]
	}
	return strconv.Itoa(val)
}

// Official GTFS-RT JSON serialization (lowerCamelCase, 64-bit ints as strings, enums as names, absent omitted).

func (m *FeedMessage) MarshalJSON() ([]byte, error) {
	h := map[string]any{}
	setStr(h, "gtfsRealtimeVersion", m.Header.GtfsRealtimeVersion)
	if m.Header.hasIncrementality || m.Header.Incrementality != 0 {
		h["incrementality"] = enumName(m.Header.Incrementality, incrementalityNames)
	}
	if m.Header.Timestamp != 0 {
		h["timestamp"] = strconv.FormatUint(m.Header.Timestamp, 10)
	}
	res := map[string]any{"header": h}
	if len(m.Entities) > 0 {
		ents := make([]any, len(m.Entities))
		for i, e := range m.Entities {
			ents[i] = jsonEntity(e)
		}
		res["entity"] = ents
	}
	return json.Marshal(res)
}

func (e Entity) MarshalJSON() ([]byte, error) { return json.Marshal(jsonEntity(e)) }

func setStr(m map[string]any, k, v string) {
	if v != "" {
		m[k] = v
	}
}

func setOpt[T any](m map[string]any, k string, v T, ok bool) {
	if ok {
		m[k] = v
	}
}

func jsonEntity(e Entity) map[string]any {
	m := map[string]any{"id": e.ID}
	if e.IsDeleted {
		m["isDeleted"] = true
	}
	if e.TripUpdate != nil {
		m["tripUpdate"] = jsonTripUpdate(e.TripUpdate)
	}
	if e.Vehicle != nil {
		m["vehicle"] = jsonVehicle(e.Vehicle)
	}
	if e.Alert != nil {
		m["alert"] = jsonAlert(e.Alert)
	}
	return m
}

func jsonTripDesc(td *TripDescriptor) map[string]any {
	m := map[string]any{}
	setStr(m, "tripId", td.TripID)
	setStr(m, "routeId", td.RouteID)
	setOpt(m, "directionId", td.DirectionID, td.hasDirectionID)
	setStr(m, "startTime", td.StartTime)
	setStr(m, "startDate", td.StartDate)
	if td.hasScheduleRelationship || td.ScheduleRelationship != 0 {
		m["scheduleRelationship"] = enumName(td.ScheduleRelationship, tripSchedRelNames)
	}
	return m
}

func jsonVehDesc(vd *VehicleDescriptor) map[string]any {
	m := map[string]any{}
	setStr(m, "id", vd.ID)
	setStr(m, "label", vd.Label)
	setStr(m, "licensePlate", vd.LicensePlate)
	if vd.hasWheelchairAccessible {
		m["wheelchairAccessible"] = enumName(vd.WheelchairAccessible, wheelchairNames)
	}
	return m
}

func jsonTripUpdate(tu *TripUpdate) map[string]any {
	m := map[string]any{"trip": jsonTripDesc(&tu.Trip)}
	if tu.Vehicle != nil {
		m["vehicle"] = jsonVehDesc(tu.Vehicle)
	}
	if len(tu.StopTimeUpdates) > 0 {
		stus := make([]any, len(tu.StopTimeUpdates))
		for i, s := range tu.StopTimeUpdates {
			stus[i] = jsonStopTimeUpdate(&s)
		}
		m["stopTimeUpdate"] = stus
	}
	if tu.hasTimestamp {
		m["timestamp"] = strconv.FormatUint(tu.Timestamp, 10)
	}
	setOpt(m, "delay", tu.Delay, tu.hasDelay)
	return m
}

func jsonStopTimeUpdate(s *StopTimeUpdate) map[string]any {
	m := map[string]any{}
	setOpt(m, "stopSequence", s.StopSequence, s.hasStopSequence)
	setStr(m, "stopId", s.StopID)
	if s.Arrival != nil {
		m["arrival"] = jsonStopTimeEvent(s.Arrival)
	}
	if s.Departure != nil {
		m["departure"] = jsonStopTimeEvent(s.Departure)
	}
	if s.hasScheduleRelationship || s.ScheduleRelationship != 0 {
		m["scheduleRelationship"] = enumName(s.ScheduleRelationship, stopSchedRelNames)
	}
	return m
}

func jsonStopTimeEvent(ste *StopTimeEvent) map[string]any {
	m := map[string]any{}
	setOpt(m, "delay", ste.Delay, ste.hasDelay)
	if ste.hasTime {
		m["time"] = strconv.FormatInt(ste.Time, 10)
	}
	setOpt(m, "uncertainty", ste.Uncertainty, ste.hasUncertainty)
	return m
}

func jsonVehicle(vp *VehiclePosition) map[string]any {
	m := map[string]any{}
	if vp.Trip != nil {
		m["trip"] = jsonTripDesc(vp.Trip)
	}
	if vp.Vehicle != nil {
		m["vehicle"] = jsonVehDesc(vp.Vehicle)
	}
	if vp.Position != nil {
		p := map[string]any{"latitude": vp.Position.Latitude, "longitude": vp.Position.Longitude}
		setOpt(p, "bearing", vp.Position.Bearing, vp.Position.hasBearing)
		setOpt(p, "odometer", vp.Position.Odometer, vp.Position.hasOdometer)
		setOpt(p, "speed", vp.Position.Speed, vp.Position.hasSpeed)
		m["position"] = p
	}
	setOpt(m, "currentStopSequence", vp.CurrentStopSequence, vp.hasCurrentStopSequence)
	setStr(m, "stopId", vp.StopID)
	if vp.hasCurrentStatus {
		m["currentStatus"] = enumName(vp.CurrentStatus, vehicleStatusNames)
	}
	if vp.hasTimestamp {
		m["timestamp"] = strconv.FormatUint(vp.Timestamp, 10)
	}
	if vp.hasOccupancyStatus {
		m["occupancyStatus"] = enumName(vp.OccupancyStatus, occupancyNames)
	}
	return m
}

func jsonAlert(a *Alert) map[string]any {
	m := map[string]any{}
	if len(a.ActivePeriods) > 0 {
		aps := make([]any, len(a.ActivePeriods))
		for i, p := range a.ActivePeriods {
			pm := map[string]any{}
			if p.Start != 0 {
				pm["start"] = strconv.FormatUint(p.Start, 10)
			}
			if p.End != 0 {
				pm["end"] = strconv.FormatUint(p.End, 10)
			}
			aps[i] = pm
		}
		m["activePeriod"] = aps
	}
	if len(a.InformedEntities) > 0 {
		ies := make([]any, len(a.InformedEntities))
		for i, ie := range a.InformedEntities {
			iem := map[string]any{}
			setStr(iem, "agencyId", ie.AgencyID)
			setStr(iem, "routeId", ie.RouteID)
			setOpt(iem, "routeType", ie.RouteType, ie.hasRouteType)
			if ie.Trip != nil {
				iem["trip"] = jsonTripDesc(ie.Trip)
			}
			setStr(iem, "stopId", ie.StopID)
			ies[i] = iem
		}
		m["informedEntity"] = ies
	}
	if a.hasCause || a.Cause != 0 {
		m["cause"] = enumName(a.Cause, causeNames)
	}
	if a.hasEffect || a.Effect != 0 {
		m["effect"] = enumName(a.Effect, effectNames)
	}
	for _, pair := range []struct {
		k  string
		ts TranslatedString
	}{{"url", a.URL}, {"headerText", a.HeaderText}, {"descriptionText", a.DescriptionText}} {
		if len(pair.ts) > 0 {
			trList := make([]any, len(pair.ts))
			for i, tr := range pair.ts {
				tm := map[string]any{"text": tr.Text}
				setStr(tm, "language", tr.Language)
				trList[i] = tm
			}
			m[pair.k] = map[string]any{"translation": trList}
		}
	}
	return m
}

var gtfsRtCLIBackoffCfg = upstreamBackoffConfig{
	Base: 1 * time.Second,
	Min:  500 * time.Millisecond,
	Max:  15 * time.Second,
}

func readInputBytes(target string) ([]byte, error) {
	const maxBody = 32 * 1024 * 1024
	var rc io.ReadCloser
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		backoffKey := "gtfsrt_cli:" + upstreamHostKey(target)
		cfg := gtfsRtCLIBackoffCfg
		const maxAttempts = 3
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if err := upstreamGuard.waitCooldown(context.Background(), backoffKey); err != nil {
				return nil, err
			}
			req, err := http.NewRequest(http.MethodGet, target, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", "arribo-gtfsrt/1")
			resp, err := defaultHTTPClient.Do(req)
			if err != nil {
				return nil, err
			}
			if resp.StatusCode == http.StatusOK {
				upstreamGuard.recordSuccess(backoffKey)
				rc = resp.Body
				break
			}
			status := resp.StatusCode
			delay, retryable := upstreamGuard.recordResponse(backoffKey, resp, cfg)
			resp.Body.Close()
			if retryable && attempt < maxAttempts && sleepWithContext(context.Background(), delay) {
				continue
			}
			return nil, fmt.Errorf("HTTP status %d", status)
		}
	} else {
		f, err := os.Open(target)
		if err != nil {
			return nil, err
		}
		rc = f
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, errors.New("input exceeds 32 MiB limit")
	}
	return b, nil
}

// CLI handler: arribo gtfsrt-dump <file.pb | http(s)://url> [--json]
func runGtfsRtDump(args []string) int {
	usage := func() { fmt.Fprintln(os.Stderr, "Usage: arribo gtfsrt-dump <file.pb | http(s)://url> [--json]") }
	var target string
	var jsonOutput bool
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
		} else if strings.HasPrefix(arg, "-") || target != "" {
			usage()
			return 1
		} else {
			target = arg
		}
	}
	if target == "" {
		usage()
		return 1
	}

	b, err := readInputBytes(target)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fetch/read error:", err)
		return 2
	}
	msg, err := decodeGtfsRealtime(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, "decode error:", err)
		return 2
	}
	if jsonOutput {
		out, err := json.Marshal(msg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "json error:", err)
			return 2
		}
		fmt.Println(string(out))
		return 0
	}

	printSummary(msg)
	return 0
}

func printSummary(msg *FeedMessage) {
	fmt.Printf("GTFS-RT Version: %s\nTimestamp:       %d\nTotal Entities:  %d\n",
		msg.Header.GtfsRealtimeVersion, msg.Header.Timestamp, len(msg.Entities))
	var tu, vp, al []Entity
	for _, e := range msg.Entities {
		if e.TripUpdate != nil {
			tu = append(tu, e)
		}
		if e.Vehicle != nil {
			vp = append(vp, e)
		}
		if e.Alert != nil {
			al = append(al, e)
		}
	}
	fmt.Printf("Trip Updates:    %d\nVehicles:        %d\nAlerts:          %d\n", len(tu), len(vp), len(al))
	if len(tu) > 0 {
		fmt.Println("\nTrip Updates (first 3):")
		for _, e := range tu[:min(3, len(tu))] {
			del := "none"
			if e.TripUpdate.hasDelay {
				del = fmt.Sprintf("%ds", e.TripUpdate.Delay)
			}
			fmt.Printf("  [%s] TripID=%s RouteID=%s Delay=%s StopTimes=%d\n",
				e.ID, e.TripUpdate.Trip.TripID, e.TripUpdate.Trip.RouteID, del, len(e.TripUpdate.StopTimeUpdates))
		}
	}
	if len(vp) > 0 {
		fmt.Println("\nVehicles (first 3):")
		for _, e := range vp[:min(3, len(vp))] {
			var lat, lon float32
			if e.Vehicle.Position != nil {
				lat, lon = e.Vehicle.Position.Latitude, e.Vehicle.Position.Longitude
			}
			id, st := "", "unknown"
			if e.Vehicle.Vehicle != nil {
				id = e.Vehicle.Vehicle.ID
			}
			if e.Vehicle.hasCurrentStatus {
				st = enumName(e.Vehicle.CurrentStatus, vehicleStatusNames)
			}
			fmt.Printf("  [%s] VehicleID=%s Pos=(%.5f, %.5f) Status=%s StopID=%s\n",
				e.ID, id, lat, lon, st, e.Vehicle.StopID)
		}
	}
	if len(al) > 0 {
		fmt.Println("\nAlerts (first 3):")
		for _, e := range al[:min(3, len(al))] {
			hdr := ""
			if len(e.Alert.HeaderText) > 0 {
				hdr = e.Alert.HeaderText[0].Text
			}
			fmt.Printf("  [%s] Cause=%s Effect=%s Header=%q Entities=%d\n",
				e.ID, enumName(e.Alert.Cause, causeNames), enumName(e.Alert.Effect, effectNames), hdr, len(e.Alert.InformedEntities))
		}
	}
}

// wheelchairNames is VehicleDescriptor.WheelchairAccessible.
var wheelchairNames = []string{"NO_VALUE", "UNKNOWN", "WHEELCHAIR_ACCESSIBLE", "WHEELCHAIR_INACCESSIBLE"}
