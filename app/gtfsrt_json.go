package main

// GTFS Realtime enum names and official JSON serialization helpers.

import (
	"encoding/json"
	"strconv"
)

// Enum names matching the official GTFS-RT schema.
var (
	incrementalityNames = []string{"FULL_DATASET", "DIFFERENTIAL"}
	tripSchedRelNames   = []string{"SCHEDULED", "ADDED", "UNSCHEDULED", "CANCELED", "REPLACEMENT", "DUPLICATED", "DELETED"}
	stopSchedRelNames   = []string{"SCHEDULED", "SKIPPED", "NO_DATA", "UNSCHEDULED"}
	vehicleStatusNames  = []string{"INCOMING_AT", "STOPPED_AT", "IN_TRANSIT_TO"}
	occupancyNames      = []string{"EMPTY", "MANY_SEATS_AVAILABLE", "FEW_SEATS_AVAILABLE", "STANDING_ROOM_ONLY", "CRUSHED_STANDING_ROOM_ONLY", "FULL", "NOT_ACCEPTING_PASSENGERS", "NO_DATA_AVAILABLE", "NOT_BOARDABLE"}
	causeNames          = []string{"", "UNKNOWN_CAUSE", "OTHER_CAUSE", "TECHNICAL_PROBLEM", "STRIKE", "DEMONSTRATION", "ACCIDENT", "HOLIDAY", "WEATHER", "MAINTENANCE", "CONSTRUCTION", "POLICE_ACTIVITY", "MEDICAL_EMERGENCY", "SPECIAL_EVENT"}
	effectNames         = []string{"", "NO_SERVICE", "REDUCED_SERVICE", "SIGNIFICANT_DELAYS", "DETOUR", "ADDITIONAL_SERVICE", "MODIFIED_SERVICE", "OTHER_EFFECT", "UNKNOWN_EFFECT", "STOP_MOVED", "NO_EFFECT", "ACCESSIBILITY_ISSUE"}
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

func setPtr[T any](m map[string]any, k string, p *T) {
	if p != nil {
		m[k] = *p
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
	setPtr(m, "directionId", td.DirectionID)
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
	if vd.WheelchairAccessible != nil {
		m["wheelchairAccessible"] = enumName(*vd.WheelchairAccessible, wheelchairNames)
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
	if tu.Timestamp != nil {
		m["timestamp"] = strconv.FormatUint(*tu.Timestamp, 10)
	}
	setPtr(m, "delay", tu.Delay)
	return m
}

func jsonStopTimeUpdate(s *StopTimeUpdate) map[string]any {
	m := map[string]any{}
	setPtr(m, "stopSequence", s.StopSequence)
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
	setPtr(m, "delay", ste.Delay)
	if ste.Time != nil {
		m["time"] = strconv.FormatInt(*ste.Time, 10)
	}
	setPtr(m, "uncertainty", ste.Uncertainty)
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
		setPtr(p, "bearing", vp.Position.Bearing)
		setPtr(p, "odometer", vp.Position.Odometer)
		setPtr(p, "speed", vp.Position.Speed)
		m["position"] = p
	}
	setPtr(m, "currentStopSequence", vp.CurrentStopSequence)
	setStr(m, "stopId", vp.StopID)
	if vp.CurrentStatus != nil {
		m["currentStatus"] = enumName(*vp.CurrentStatus, vehicleStatusNames)
	}
	if vp.Timestamp != nil {
		m["timestamp"] = strconv.FormatUint(*vp.Timestamp, 10)
	}
	if vp.OccupancyStatus != nil {
		m["occupancyStatus"] = enumName(*vp.OccupancyStatus, occupancyNames)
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
			setPtr(iem, "routeType", ie.RouteType)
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

// wheelchairNames is VehicleDescriptor.WheelchairAccessible.
var wheelchairNames = []string{"NO_VALUE", "UNKNOWN", "WHEELCHAIR_ACCESSIBLE", "WHEELCHAIR_INACCESSIBLE"}
