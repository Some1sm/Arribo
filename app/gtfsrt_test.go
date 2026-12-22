package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Minimal protobuf wire-format encoder helper for tests.

func encVarint(v uint64) []byte {
	var buf []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			buf = append(buf, b)
			return buf
		}
		buf = append(buf, b|0x80)
	}
}

func encTag(fieldNum uint32, wireType int) []byte {
	return encVarint(uint64(fieldNum<<3) | uint64(wireType))
}

func encVarintField(fieldNum uint32, val uint64) []byte {
	return append(encTag(fieldNum, 0), encVarint(val)...)
}

func encFixed32Field(fieldNum uint32, val uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, val)
	return append(encTag(fieldNum, 5), b...)
}

func encFloatField(fieldNum uint32, val float32) []byte {
	return encFixed32Field(fieldNum, math.Float32bits(val))
}

func encFixed64Field(fieldNum uint32, val uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, val)
	return append(encTag(fieldNum, 1), b...)
}

func encDoubleField(fieldNum uint32, val float64) []byte {
	return encFixed64Field(fieldNum, math.Float64bits(val))
}

func encInt32Field(fieldNum uint32, val int32) []byte {
	return encVarintField(fieldNum, uint64(int64(val)))
}

func encInt64Field(fieldNum uint32, val int64) []byte {
	return encVarintField(fieldNum, uint64(val))
}

func encBytesField(fieldNum uint32, data []byte) []byte {
	res := encTag(fieldNum, 2)
	res = append(res, encVarint(uint64(len(data)))...)
	res = append(res, data...)
	return res
}

func encStringField(fieldNum uint32, s string) []byte {
	return encBytesField(fieldNum, []byte(s))
}

func encMsgField(fieldNum uint32, msgBytes []byte) []byte {
	return encBytesField(fieldNum, msgBytes)
}

func TestGtfsRtEmptyInput(t *testing.T) {
	msg, err := decodeGtfsRealtime([]byte{})
	if err != nil {
		t.Fatalf("unexpected error for empty byte slice: %v", err)
	}
	if msg == nil {
		t.Fatal("expected non-nil FeedMessage")
	}
	if len(msg.Entities) != 0 {
		t.Fatalf("expected 0 entities, got %d", len(msg.Entities))
	}

	msgNil, err := decodeGtfsRealtime(nil)
	if err != nil {
		t.Fatalf("unexpected error for nil byte slice: %v", err)
	}
	if msgNil == nil {
		t.Fatal("expected non-nil FeedMessage for nil input")
	}
}

func TestGtfsRtVehiclePosition(t *testing.T) {
	// Header: version="2.0", incrementality=0 (FULL_DATASET), timestamp=1700000000
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(2, 0)...)
	header = append(header, encVarintField(3, 1700000000)...)

	// TripDescriptor
	var tripDesc []byte
	tripDesc = append(tripDesc, encStringField(1, "trip-123")...)
	tripDesc = append(tripDesc, encStringField(2, "08:30:00")...)
	tripDesc = append(tripDesc, encStringField(3, "20261119")...)
	tripDesc = append(tripDesc, encVarintField(4, 0)...) // SCHEDULED
	tripDesc = append(tripDesc, encStringField(5, "L1")...)
	tripDesc = append(tripDesc, encVarintField(6, 1)...) // direction 1

	// VehicleDescriptor
	var vehDesc []byte
	vehDesc = append(vehDesc, encStringField(1, "veh-456")...)
	vehDesc = append(vehDesc, encStringField(2, "Bus 456")...)
	vehDesc = append(vehDesc, encStringField(3, "1234-ABC")...)

	// Position
	var pos []byte
	pos = append(pos, encFloatField(1, 41.5381)...)
	pos = append(pos, encFloatField(2, 2.4445)...)
	pos = append(pos, encFloatField(3, 90.5)...)
	pos = append(pos, encDoubleField(4, 12345.67)...)
	pos = append(pos, encFloatField(5, 11.2)...)

	// VehiclePosition
	var vp []byte
	vp = append(vp, encMsgField(1, tripDesc)...)
	vp = append(vp, encMsgField(2, pos)...)
	vp = append(vp, encVarintField(3, 4)...)          // current_stop_sequence = 4
	vp = append(vp, encVarintField(4, 1)...)          // current_status = STOPPED_AT (1)
	vp = append(vp, encVarintField(5, 1700000050)...) // timestamp
	vp = append(vp, encStringField(7, "stop-789")...)
	vp = append(vp, encMsgField(8, vehDesc)...)
	vp = append(vp, encVarintField(9, 2)...) // occupancy = FEW_SEATS_AVAILABLE (2)

	// Entity
	var entity []byte
	entity = append(entity, encStringField(1, "VP_01")...)
	entity = append(entity, encMsgField(4, vp)...)

	// FeedMessage
	var feed []byte
	feed = append(feed, encMsgField(1, header)...)
	feed = append(feed, encMsgField(2, entity)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	if msg.Header.GtfsRealtimeVersion != "2.0" {
		t.Errorf("expected version 2.0, got %q", msg.Header.GtfsRealtimeVersion)
	}
	if msg.Header.Timestamp != 1700000000 {
		t.Errorf("expected header timestamp 1700000000, got %d", msg.Header.Timestamp)
	}
	if len(msg.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(msg.Entities))
	}

	e := msg.Entities[0]
	if e.ID != "VP_01" {
		t.Errorf("expected entity ID VP_01, got %q", e.ID)
	}
	if e.Vehicle == nil {
		t.Fatal("expected non-nil VehiclePosition")
	}
	if e.Vehicle.Trip == nil || e.Vehicle.Trip.TripID != "trip-123" || e.Vehicle.Trip.RouteID != "L1" {
		t.Errorf("unexpected trip: %+v", e.Vehicle.Trip)
	}
	if !e.Vehicle.Trip.hasDirectionID || e.Vehicle.Trip.DirectionID != 1 {
		t.Errorf("expected directionId 1, got %v (has=%v)", e.Vehicle.Trip.DirectionID, e.Vehicle.Trip.hasDirectionID)
	}
	if e.Vehicle.Vehicle == nil || e.Vehicle.Vehicle.ID != "veh-456" || e.Vehicle.Vehicle.LicensePlate != "1234-ABC" {
		t.Errorf("unexpected vehicle descriptor: %+v", e.Vehicle.Vehicle)
	}
	if e.Vehicle.Position == nil {
		t.Fatal("expected non-nil Position")
	}
	if math.Abs(float64(e.Vehicle.Position.Latitude-41.5381)) > 0.0001 {
		t.Errorf("unexpected latitude: %f", e.Vehicle.Position.Latitude)
	}
	if math.Abs(float64(e.Vehicle.Position.Longitude-2.4445)) > 0.0001 {
		t.Errorf("unexpected longitude: %f", e.Vehicle.Position.Longitude)
	}
	if !e.Vehicle.Position.hasBearing || math.Abs(float64(e.Vehicle.Position.Bearing-90.5)) > 0.001 {
		t.Errorf("unexpected bearing: %v (has=%v)", e.Vehicle.Position.Bearing, e.Vehicle.Position.hasBearing)
	}
	if !e.Vehicle.Position.hasOdometer || math.Abs(e.Vehicle.Position.Odometer-12345.67) > 0.001 {
		t.Errorf("unexpected odometer: %v (has=%v)", e.Vehicle.Position.Odometer, e.Vehicle.Position.hasOdometer)
	}
	if !e.Vehicle.Position.hasSpeed || math.Abs(float64(e.Vehicle.Position.Speed-11.2)) > 0.001 {
		t.Errorf("unexpected speed: %v (has=%v)", e.Vehicle.Position.Speed, e.Vehicle.Position.hasSpeed)
	}
	if !e.Vehicle.hasCurrentStatus || e.Vehicle.CurrentStatus != 1 {
		t.Errorf("expected currentStatus 1, got %v (has=%v)", e.Vehicle.CurrentStatus, e.Vehicle.hasCurrentStatus)
	}
	if !e.Vehicle.hasCurrentStopSequence || e.Vehicle.CurrentStopSequence != 4 {
		t.Errorf("expected currentStopSequence 4, got %v (has=%v)", e.Vehicle.CurrentStopSequence, e.Vehicle.hasCurrentStopSequence)
	}
	if e.Vehicle.StopID != "stop-789" {
		t.Errorf("expected stopId stop-789, got %q", e.Vehicle.StopID)
	}
	if !e.Vehicle.hasOccupancyStatus || e.Vehicle.OccupancyStatus != 2 {
		t.Errorf("expected occupancyStatus 2, got %v (has=%v)", e.Vehicle.OccupancyStatus, e.Vehicle.hasOccupancyStatus)
	}
}

func TestGtfsRtTripUpdateNegativeDelay(t *testing.T) {
	// StopTimeEvent with negative delay (-120)
	var ste []byte
	ste = append(ste, encInt32Field(1, -120)...)
	ste = append(ste, encInt64Field(2, 1700000300)...)

	// StopTimeUpdate
	var stu []byte
	stu = append(stu, encVarintField(1, 3)...) // stop_sequence 3
	stu = append(stu, encMsgField(2, ste)...)  // arrival
	stu = append(stu, encStringField(4, "stop-50")...)
	stu = append(stu, encVarintField(5, 1)...) // schedule_relationship = SKIPPED

	// TripDescriptor
	var tripDesc []byte
	tripDesc = append(tripDesc, encStringField(1, "trip-neg")...)
	tripDesc = append(tripDesc, encStringField(5, "L2")...)

	// TripUpdate with negative delay (-120)
	var tu []byte
	tu = append(tu, encMsgField(1, tripDesc)...)
	tu = append(tu, encMsgField(2, stu)...)
	tu = append(tu, encVarintField(4, 1700000200)...) // timestamp
	tu = append(tu, encInt32Field(5, -120)...)        // delay -120

	// Entity
	var entity []byte
	entity = append(entity, encStringField(1, "TU_01")...)
	entity = append(entity, encMsgField(3, tu)...)

	// FeedMessage
	var feed []byte
	feed = append(feed, encMsgField(2, entity)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(msg.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(msg.Entities))
	}

	tuDec := msg.Entities[0].TripUpdate
	if tuDec == nil {
		t.Fatal("expected non-nil TripUpdate")
	}
	if !tuDec.hasDelay || tuDec.Delay != -120 {
		t.Errorf("expected trip delay -120, got %v (has=%v)", tuDec.Delay, tuDec.hasDelay)
	}
	if len(tuDec.StopTimeUpdates) != 1 {
		t.Fatalf("expected 1 stop time update, got %d", len(tuDec.StopTimeUpdates))
	}
	stuDec := tuDec.StopTimeUpdates[0]
	if !stuDec.hasStopSequence || stuDec.StopSequence != 3 {
		t.Errorf("expected stopSequence 3, got %v (has=%v)", stuDec.StopSequence, stuDec.hasStopSequence)
	}
	if stuDec.Arrival == nil || !stuDec.Arrival.hasDelay || stuDec.Arrival.Delay != -120 {
		t.Errorf("expected arrival delay -120, got %+v", stuDec.Arrival)
	}
	if !stuDec.Arrival.hasTime || stuDec.Arrival.Time != 1700000300 {
		t.Errorf("expected arrival time 1700000300, got %v (has=%v)", stuDec.Arrival.Time, stuDec.Arrival.hasTime)
	}
	if stuDec.ScheduleRelationship != 1 {
		t.Errorf("expected scheduleRelationship 1 (SKIPPED), got %d", stuDec.ScheduleRelationship)
	}
}

func TestGtfsRtDeletedEntity(t *testing.T) {
	var entity []byte
	entity = append(entity, encStringField(1, "DEL_01")...)
	entity = append(entity, encVarintField(2, 1)...) // is_deleted = true

	var feed []byte
	feed = append(feed, encMsgField(2, entity)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(msg.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(msg.Entities))
	}
	if !msg.Entities[0].IsDeleted {
		t.Errorf("expected is_deleted true, got false")
	}
	if msg.Entities[0].ID != "DEL_01" {
		t.Errorf("expected ID DEL_01, got %q", msg.Entities[0].ID)
	}
}

func TestGtfsRtAlertWithTranslatedHeader(t *testing.T) {
	// Translation
	var trans []byte
	trans = append(trans, encStringField(1, "Avaria tecnica")...)
	trans = append(trans, encStringField(2, "ca")...)

	// TranslatedString
	var ts []byte
	ts = append(ts, encMsgField(1, trans)...)

	// TimeRange
	var tr []byte
	tr = append(tr, encVarintField(1, 1700000000)...)
	tr = append(tr, encVarintField(2, 1700003600)...)

	// EntitySelector
	var sel []byte
	sel = append(sel, encStringField(2, "L1")...)
	sel = append(sel, encStringField(5, "stop-10")...)

	// Alert
	var alert []byte
	alert = append(alert, encMsgField(1, tr)...)
	alert = append(alert, encMsgField(5, sel)...)
	alert = append(alert, encVarintField(6, 3)...) // TECHNICAL_PROBLEM = 3
	alert = append(alert, encVarintField(7, 1)...) // NO_SERVICE = 1
	alert = append(alert, encMsgField(10, ts)...)  // header_text

	// Entity
	var entity []byte
	entity = append(entity, encStringField(1, "ALERT_01")...)
	entity = append(entity, encMsgField(5, alert)...)

	var feed []byte
	feed = append(feed, encMsgField(2, entity)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(msg.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(msg.Entities))
	}

	a := msg.Entities[0].Alert
	if a == nil {
		t.Fatal("expected non-nil Alert")
	}
	if a.Cause != 3 {
		t.Errorf("expected cause 3, got %d", a.Cause)
	}
	if a.Effect != 1 {
		t.Errorf("expected effect 1, got %d", a.Effect)
	}
	if len(a.ActivePeriods) != 1 || a.ActivePeriods[0].Start != 1700000000 || a.ActivePeriods[0].End != 1700003600 {
		t.Errorf("unexpected active period: %+v", a.ActivePeriods)
	}
	if len(a.InformedEntities) != 1 || a.InformedEntities[0].RouteID != "L1" || a.InformedEntities[0].StopID != "stop-10" {
		t.Errorf("unexpected informed entity: %+v", a.InformedEntities)
	}
	if len(a.HeaderText) != 1 || a.HeaderText[0].Text != "Avaria tecnica" || a.HeaderText[0].Language != "ca" {
		t.Errorf("unexpected header text: %+v", a.HeaderText)
	}
}

func TestGtfsRtUnknownFieldsSkipped(t *testing.T) {
	// Build message with unknown fields of wire types 0, 1, 2, 5 at multiple levels.

	// Unknown fields to inject
	injectUnknowns := func(base []byte) []byte {
		b := append(base, encVarintField(990, 12345)...)           // wt 0
		b = append(b, encFixed64Field(991, 0x1122334455667788)...) // wt 1
		b = append(b, encStringField(992, "unknown payload")...)   // wt 2
		b = append(b, encFixed32Field(993, 0x12345678)...)         // wt 5
		return b
	}

	var pos []byte
	pos = append(pos, encFloatField(1, 41.5)...)
	pos = append(pos, encFloatField(2, 2.4)...)
	pos = injectUnknowns(pos)

	var vp []byte
	vp = append(vp, encMsgField(2, pos)...)
	vp = append(vp, encStringField(7, "stop-X")...)
	vp = injectUnknowns(vp)

	var entity []byte
	entity = append(entity, encStringField(1, "E_UNK")...)
	entity = append(entity, encMsgField(4, vp)...)
	entity = injectUnknowns(entity)

	var feed []byte
	feed = append(feed, encMsgField(2, entity)...)
	feed = injectUnknowns(feed)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("failed to decode message with unknown fields: %v", err)
	}
	if len(msg.Entities) != 1 {
		t.Fatalf("expected 1 entity, got %d", len(msg.Entities))
	}
	e := msg.Entities[0]
	if e.ID != "E_UNK" {
		t.Errorf("expected ID E_UNK, got %q", e.ID)
	}
	if e.Vehicle == nil || e.Vehicle.StopID != "stop-X" {
		t.Errorf("unexpected vehicle: %+v", e.Vehicle)
	}
	if e.Vehicle.Position == nil || math.Abs(float64(e.Vehicle.Position.Latitude-41.5)) > 0.001 {
		t.Errorf("unexpected position: %+v", e.Vehicle.Position)
	}
}

func TestGtfsRtTruncatedInput(t *testing.T) {
	// Build a valid message with header and entity
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(3, 1700000000)...)

	var pos []byte
	pos = append(pos, encFloatField(1, 41.5)...)
	pos = append(pos, encFloatField(2, 2.4)...)

	var vp []byte
	vp = append(vp, encMsgField(2, pos)...)

	var entity []byte
	entity = append(entity, encStringField(1, "E1")...)
	entity = append(entity, encMsgField(4, vp)...)

	var valid []byte
	valid = append(valid, encMsgField(1, header)...)
	valid = append(valid, encMsgField(2, entity)...)

	// Decode of full message must succeed
	if _, err := decodeGtfsRealtime(valid); err != nil {
		t.Fatalf("valid message failed to decode: %v", err)
	}

	// Every prefix length must fail with error and NEVER panic
	for i := 1; i < len(valid); i++ {
		prefix := valid[:i]
		_, err := decodeGtfsRealtime(prefix)
		if err == nil {
			// A prefix could theoretically form a complete shorter protobuf message only if
			// it cut right after a complete top-level message. But our message has header + entity,
			// check if header alone is valid
			if i != len(encMsgField(1, header)) {
				t.Fatalf("expected error for truncated prefix len %d of %d, got nil", i, len(valid))
			}
		}
	}
}

func TestGtfsRtOverLongVarint(t *testing.T) {
	// A varint whose 10th byte has value > 1 overflows uint64.
	overLong := []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}
	_, err := decodeGtfsRealtime(overLong)
	if err == nil {
		t.Fatal("expected error for over-long varint, got nil")
	}
	if err.Error() != "varint overflow" {
		t.Errorf("err = %q, want %q", err.Error(), "varint overflow")
	}
}

func TestGtfsRtJSONOutput(t *testing.T) {
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(3, 1795113820)...)

	var pos []byte
	pos = append(pos, encFloatField(1, 37.18)...)
	pos = append(pos, encFloatField(2, -5.79)...)

	var tripDesc []byte
	tripDesc = append(tripDesc, encStringField(1, "T1")...)

	var vehDesc []byte
	vehDesc = append(vehDesc, encStringField(1, "23573")...)
	vehDesc = append(vehDesc, encStringField(2, "C1-23573")...)

	var vp []byte
	vp = append(vp, encMsgField(1, tripDesc)...)
	vp = append(vp, encMsgField(2, pos)...)
	vp = append(vp, encVarintField(4, 0)...)          // INCOMING_AT = 0
	vp = append(vp, encVarintField(5, 1795113817)...) // timestamp
	vp = append(vp, encStringField(7, "51200")...)
	vp = append(vp, encMsgField(8, vehDesc)...)

	var entity []byte
	entity = append(entity, encStringField(1, "VP_C1-23573")...)
	entity = append(entity, encMsgField(4, vp)...)

	var feed []byte
	feed = append(feed, encMsgField(1, header)...)
	feed = append(feed, encMsgField(2, entity)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}

	rawJSON, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}

	var m map[string]interface{}
	if err := json.Unmarshal(rawJSON, &m); err != nil {
		t.Fatalf("unmarshal json failed: %v", err)
	}

	// Verify header
	h, ok := m["header"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected header object, got: %v", m["header"])
	}
	if h["gtfsRealtimeVersion"] != "2.0" {
		t.Errorf("expected gtfsRealtimeVersion '2.0', got %v", h["gtfsRealtimeVersion"])
	}
	if h["timestamp"] != "1795113820" {
		t.Errorf("expected string timestamp '1795113820', got %v", h["timestamp"])
	}

	// Verify entity
	ents, ok := m["entity"].([]interface{})
	if !ok || len(ents) != 1 {
		t.Fatalf("expected 1 entity array, got %v", m["entity"])
	}
	ent := ents[0].(map[string]interface{})
	if ent["id"] != "VP_C1-23573" {
		t.Errorf("expected id 'VP_C1-23573', got %v", ent["id"])
	}
	veh := ent["vehicle"].(map[string]interface{})
	if veh["currentStatus"] != "INCOMING_AT" {
		t.Errorf("expected currentStatus 'INCOMING_AT', got %v", veh["currentStatus"])
	}
	if veh["timestamp"] != "1795113817" {
		t.Errorf("expected timestamp '1795113817', got %v", veh["timestamp"])
	}
	if veh["stopId"] != "51200" {
		t.Errorf("expected stopId '51200', got %v", veh["stopId"])
	}
}

func TestGtfsRtCLIDump(t *testing.T) {
	// Build valid pb file
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(3, 1700000000)...)

	var pos []byte
	pos = append(pos, encFloatField(1, 41.5)...)
	pos = append(pos, encFloatField(2, 2.4)...)

	var vp []byte
	vp = append(vp, encMsgField(2, pos)...)

	var entity []byte
	entity = append(entity, encStringField(1, "E1")...)
	entity = append(entity, encMsgField(4, vp)...)

	var feed []byte
	feed = append(feed, encMsgField(1, header)...)
	feed = append(feed, encMsgField(2, entity)...)

	tmpDir := t.TempDir()
	validPath := filepath.Join(tmpDir, "feed.pb")
	if err := os.WriteFile(validPath, feed, 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// Test usage error (exit 1)
	if code := runGtfsRtDump([]string{}); code != 1 {
		t.Errorf("expected exit 1 for no args, got %d", code)
	}
	if code := runGtfsRtDump([]string{"--badflag"}); code != 1 {
		t.Errorf("expected exit 1 for bad flag, got %d", code)
	}

	// Test non-existent file (exit 2)
	if code := runGtfsRtDump([]string{"/nonexistent/feed.pb"}); code != 2 {
		t.Errorf("expected exit 2 for missing file, got %d", code)
	}

	// Test valid file dump summary (exit 0)
	if code := runGtfsRtDump([]string{validPath}); code != 0 {
		t.Errorf("expected exit 0 for valid file, got %d", code)
	}

	// Test valid file with --json (exit 0)
	if code := runGtfsRtDump([]string{validPath, "--json"}); code != 0 {
		t.Errorf("expected exit 0 for valid file --json, got %d", code)
	}

	// Test HTTP GET via httptest
	var userAgentReceived string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgentReceived = r.Header.Get("User-Agent")
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/oversized" {
			// Write 33 MiB
			chunk := bytes.Repeat([]byte("A"), 1024*1024)
			for i := 0; i < 33; i++ {
				w.Write(chunk)
			}
			return
		}
		w.Write(feed)
	}))
	defer ts.Close()

	if code := runGtfsRtDump([]string{ts.URL + "/feed.pb"}); code != 0 {
		t.Errorf("expected exit 0 for HTTP fetch, got %d", code)
	}
	if userAgentReceived != "arribo-gtfsrt/1" {
		t.Errorf("expected User-Agent 'arribo-gtfsrt/1', got %q", userAgentReceived)
	}

	// HTTP 404
	if code := runGtfsRtDump([]string{ts.URL + "/404"}); code != 2 {
		t.Errorf("expected exit 2 for HTTP 404, got %d", code)
	}

	// HTTP oversized
	if code := runGtfsRtDump([]string{ts.URL + "/oversized"}); code != 2 {
		t.Errorf("expected exit 2 for oversized HTTP response, got %d", code)
	}

	// Oversized local file
	hugePath := filepath.Join(tmpDir, "huge.pb")
	hugeFile, err := os.Create(hugePath)
	if err != nil {
		t.Fatal(err)
	}
	zeroes := make([]byte, 1024*1024)
	for i := 0; i < 33; i++ {
		hugeFile.Write(zeroes)
	}
	hugeFile.Close()

	if code := runGtfsRtDump([]string{hugePath}); code != 2 {
		t.Errorf("expected exit 2 for oversized file, got %d", code)
	}
}

func TestGtfsRtWireCorruption(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
		wantErr string
	}{
		{
			name:    "field number 0 in readTag",
			payload: []byte{0x00, 0x01},
			wantErr: "invalid field number 0",
		},
		{
			name: "truncated fixed32 in readFloat32",
			payload: encMsgField(2,
				encMsgField(4,
					encMsgField(2, append(encTag(1, 5), 0x01, 0x02)),
				),
			),
			wantErr: "truncated fixed32",
		},
		{
			name: "truncated fixed64 in readFloat64",
			payload: encMsgField(2,
				encMsgField(4,
					encMsgField(2, append(encTag(4, 1), 0x01, 0x02, 0x03, 0x04)),
				),
			),
			wantErr: "truncated fixed64",
		},
		{
			name:    "truncated fixed64 in skip",
			payload: append(encTag(99, 1), 0x01, 0x02, 0x03),
			wantErr: "truncated fixed64",
		},
		{
			name:    "truncated fixed32 in skip",
			payload: append(encTag(99, 5), 0x01, 0x02),
			wantErr: "truncated fixed32",
		},
		{
			name:    "unsupported wire type 3 in skip",
			payload: encTag(99, 3),
			wantErr: "unsupported wire type 3",
		},
		{
			name:    "unsupported wire type 4 in skip",
			payload: encTag(99, 4),
			wantErr: "unsupported wire type 4",
		},
		{
			name:    "unsupported wire type 6 in skip",
			payload: encTag(99, 6),
			wantErr: "unsupported wire type 6",
		},
		{
			name:    "unsupported wire type 7 in skip",
			payload: encTag(99, 7),
			wantErr: "unsupported wire type 7",
		},
		{
			name: "nested sub-message error in readMsgPtr (VehiclePosition.Position)",
			payload: encMsgField(2,
				encMsgField(4,
					encMsgField(2, []byte{0x00}), // field 0 inside Position
				),
			),
			wantErr: "invalid field number 0",
		},
		{
			name:    "an error page instead of the feed",
			payload: []byte("<!DOCTYPE html><html>502</html>"),
			wantErr: "a web page instead of the feed",
		},
		{
			name: "nested sub-message error in readMsgPtr (Entity.TripUpdate)",
			payload: encMsgField(2,
				encMsgField(3, encTag(99, 6)), // unsupported wire type inside TripUpdate
			),
			wantErr: "unsupported wire type 6",
		},
		{
			name: "nested sub-message error in readMsgPtr (Entity.Alert)",
			payload: encMsgField(2,
				encMsgField(5, []byte{0x00}), // field 0 inside Alert
			),
			wantErr: "invalid field number 0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeGtfsRealtime(tc.payload)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestGtfsRtJSONSerializers(t *testing.T) {
	// Build a full FeedMessage exercising Header incrementality, deleted entity,
	// TripUpdate (with TripDescriptor, VehicleDescriptor + WheelchairAccessible,
	// StopTimeUpdates with Arrival & Departure StopTimeEvents), and Alert
	// (ActivePeriods, InformedEntities with Trip, Cause, Effect, URL, HeaderText, DescriptionText).
	var header []byte
	header = append(header, encStringField(1, "2.0")...)
	header = append(header, encVarintField(2, 1)...) // DIFFERENTIAL
	header = append(header, encVarintField(3, 1795500000)...)

	// Entity 1: Deleted entity
	var delEnt []byte
	delEnt = append(delEnt, encStringField(1, "DEL_1")...)
	delEnt = append(delEnt, encVarintField(2, 1)...)

	// Entity 2: Rich TripUpdate
	var td []byte
	td = append(td, encStringField(1, "TRIP_1")...)
	td = append(td, encStringField(2, "08:15:00")...)
	td = append(td, encStringField(3, "20261123")...)
	td = append(td, encVarintField(4, 0)...) // SCHEDULED
	td = append(td, encStringField(5, "R2S")...)
	td = append(td, encVarintField(6, 1)...) // direction_id = 1

	var vd []byte
	vd = append(vd, encStringField(1, "VEH_1")...)
	vd = append(vd, encStringField(2, "R2S-1001")...)
	vd = append(vd, encStringField(3, "447-001")...)
	vd = append(vd, encVarintField(4, 2)...) // WHEELCHAIR_ACCESSIBLE

	var arrEv []byte
	arrEv = append(arrEv, encInt32Field(1, 120)...)
	arrEv = append(arrEv, encInt64Field(2, 1795500120)...)
	arrEv = append(arrEv, encInt32Field(3, 15)...)

	var depEv []byte
	depEv = append(depEv, encInt32Field(1, 150)...)
	depEv = append(depEv, encInt64Field(2, 1795500180)...)
	depEv = append(depEv, encInt32Field(3, 20)...)

	var stu []byte
	stu = append(stu, encVarintField(1, 5)...)
	stu = append(stu, encMsgField(2, arrEv)...)
	stu = append(stu, encMsgField(3, depEv)...)
	stu = append(stu, encStringField(4, "71801")...)
	stu = append(stu, encVarintField(5, 1)...) // SKIPPED

	var tu []byte
	tu = append(tu, encMsgField(1, td)...)
	tu = append(tu, encMsgField(2, stu)...)
	tu = append(tu, encMsgField(3, vd)...)
	tu = append(tu, encVarintField(4, 1795500050)...)
	tu = append(tu, encInt32Field(5, 120)...)

	var tuEnt []byte
	tuEnt = append(tuEnt, encStringField(1, "TU_1")...)
	tuEnt = append(tuEnt, encMsgField(3, tu)...)

	// Entity 3: Rich Alert
	var tr []byte
	tr = append(tr, encVarintField(1, 1795500000)...)
	tr = append(tr, encVarintField(2, 1795503600)...)

	var ie []byte
	ie = append(ie, encStringField(1, "renfe_rodalies")...)
	ie = append(ie, encStringField(2, "R2S")...)
	ie = append(ie, encInt32Field(3, 2)...)
	ie = append(ie, encMsgField(4, td)...)
	ie = append(ie, encStringField(5, "71801")...)

	mkTS := func(text, lang string) []byte {
		var tbuf []byte
		tbuf = append(tbuf, encStringField(1, text)...)
		if lang != "" {
			tbuf = append(tbuf, encStringField(2, lang)...)
		}
		return encMsgField(1, tbuf)
	}

	var al []byte
	al = append(al, encMsgField(1, tr)...)
	al = append(al, encMsgField(5, ie)...)
	al = append(al, encVarintField(6, 3)...) // TECHNICAL_PROBLEM
	al = append(al, encVarintField(7, 3)...) // SIGNIFICANT_DELAYS
	al = append(al, encMsgField(8, mkTS("https://rodalies.gencat.cat", ""))...)
	al = append(al, encMsgField(10, mkTS("Retards a R2S", "ca"))...)
	al = append(al, encMsgField(11, mkTS("Incidencia a la infraestructura", "ca"))...)

	var alEnt []byte
	alEnt = append(alEnt, encStringField(1, "AL_1")...)
	alEnt = append(alEnt, encMsgField(5, al)...)

	var feed []byte
	feed = append(feed, encMsgField(1, header)...)
	feed = append(feed, encMsgField(2, delEnt)...)
	feed = append(feed, encMsgField(2, tuEnt)...)
	feed = append(feed, encMsgField(2, alEnt)...)

	msg, err := decodeGtfsRealtime(feed)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if len(msg.Entities) != 3 {
		t.Fatalf("expected 3 entities, got %d", len(msg.Entities))
	}

	// Verify FeedMessage.MarshalJSON
	feedJSON, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("FeedMessage MarshalJSON failed: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(feedJSON, &root); err != nil {
		t.Fatalf("unmarshal FeedMessage JSON: %v", err)
	}
	hdr := root["header"].(map[string]any)
	if hdr["incrementality"] != "DIFFERENTIAL" || hdr["timestamp"] != "1795500000" {
		t.Errorf("unexpected header JSON: %v", hdr)
	}

	// Verify Entity.MarshalJSON directly for each entity type.
	marshalEnt := func(e Entity) map[string]any {
		t.Helper()
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("Entity.MarshalJSON(%s) failed: %v", e.ID, err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("unmarshal entity %s: %v", e.ID, err)
		}
		return m
	}

	// 1. Deleted entity
	delMap := marshalEnt(msg.Entities[0])
	if delMap["id"] != "DEL_1" || delMap["isDeleted"] != true {
		t.Errorf("unexpected deleted entity JSON: %v", delMap)
	}

	// 2. TripUpdate entity
	tuMap := marshalEnt(msg.Entities[1])
	tuObj := tuMap["tripUpdate"].(map[string]any)
	if tuObj["timestamp"] != "1795500050" || tuObj["delay"] != float64(120) {
		t.Errorf("unexpected tripUpdate top fields: %v", tuObj)
	}
	tripObj := tuObj["trip"].(map[string]any)
	if tripObj["tripId"] != "TRIP_1" || tripObj["routeId"] != "R2S" || tripObj["directionId"] != float64(1) ||
		tripObj["startTime"] != "08:15:00" || tripObj["startDate"] != "20261123" || tripObj["scheduleRelationship"] != "SCHEDULED" {
		t.Errorf("unexpected trip descriptor JSON: %v", tripObj)
	}
	vehObj := tuObj["vehicle"].(map[string]any)
	if vehObj["id"] != "VEH_1" || vehObj["label"] != "R2S-1001" || vehObj["licensePlate"] != "447-001" || vehObj["wheelchairAccessible"] != "WHEELCHAIR_ACCESSIBLE" {
		t.Errorf("unexpected vehicle descriptor JSON: %v", vehObj)
	}
	stus := tuObj["stopTimeUpdate"].([]any)
	if len(stus) != 1 {
		t.Fatalf("expected 1 stopTimeUpdate, got %d", len(stus))
	}
	stuObj := stus[0].(map[string]any)
	if stuObj["stopSequence"] != float64(5) || stuObj["stopId"] != "71801" || stuObj["scheduleRelationship"] != "SKIPPED" {
		t.Errorf("unexpected stopTimeUpdate JSON: %v", stuObj)
	}
	arrObj := stuObj["arrival"].(map[string]any)
	if arrObj["delay"] != float64(120) || arrObj["time"] != "1795500120" || arrObj["uncertainty"] != float64(15) {
		t.Errorf("unexpected arrival JSON: %v", arrObj)
	}
	depObj := stuObj["departure"].(map[string]any)
	if depObj["delay"] != float64(150) || depObj["time"] != "1795500180" || depObj["uncertainty"] != float64(20) {
		t.Errorf("unexpected departure JSON: %v", depObj)
	}

	// 3. Alert entity
	alMap := marshalEnt(msg.Entities[2])
	alObj := alMap["alert"].(map[string]any)
	if alObj["cause"] != "TECHNICAL_PROBLEM" || alObj["effect"] != "SIGNIFICANT_DELAYS" {
		t.Errorf("unexpected alert cause/effect: %v", alObj)
	}
	aps := alObj["activePeriod"].([]any)
	ap0 := aps[0].(map[string]any)
	if ap0["start"] != "1795500000" || ap0["end"] != "1795503600" {
		t.Errorf("unexpected activePeriod: %v", ap0)
	}
	ies := alObj["informedEntity"].([]any)
	ie0 := ies[0].(map[string]any)
	if ie0["agencyId"] != "renfe_rodalies" || ie0["routeId"] != "R2S" || ie0["routeType"] != float64(2) || ie0["stopId"] != "71801" {
		t.Errorf("unexpected informedEntity: %v", ie0)
	}
	if ieTrip := ie0["trip"].(map[string]any); ieTrip["tripId"] != "TRIP_1" {
		t.Errorf("unexpected informedEntity.trip: %v", ieTrip)
	}
	hdrTS := alObj["headerText"].(map[string]any)["translation"].([]any)[0].(map[string]any)
	if hdrTS["text"] != "Retards a R2S" || hdrTS["language"] != "ca" {
		t.Errorf("unexpected headerText: %v", hdrTS)
	}
	descTS := alObj["descriptionText"].(map[string]any)["translation"].([]any)[0].(map[string]any)
	if descTS["text"] != "Incidencia a la infraestructura" || descTS["language"] != "ca" {
		t.Errorf("unexpected descriptionText: %v", descTS)
	}
	urlTS := alObj["url"].(map[string]any)["translation"].([]any)[0].(map[string]any)
	if urlTS["text"] != "https://rodalies.gencat.cat" || urlTS["language"] != nil {
		t.Errorf("unexpected url translation: %v", urlTS)
	}

	// Exercise printSummary with TripUpdate and Alert entities as well.
	printSummary(msg)
}

// Silence unused io import warning if any
var _ = io.EOF

func TestGtfsRtWireTypeValidation(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "FeedMessage.header as varint",
			data: encVarintField(1, 42),
		},
		{
			name: "FeedMessage.entity as fixed32",
			data: encFixed32Field(2, 1),
		},
		{
			name: "FeedHeader.version as varint",
			data: encMsgField(1, encVarintField(1, 2)),
		},
		{
			name: "FeedHeader.timestamp as bytes",
			data: encMsgField(1, encStringField(3, "1700000000")),
		},
		{
			name: "Entity.is_deleted as bytes",
			data: encMsgField(2, encStringField(2, "true")),
		},
		{
			name: "Position.latitude as varint",
			data: encMsgField(2, encMsgField(4, encMsgField(2, encVarintField(1, 41)))),
		},
		{
			name: "Position.odometer as fixed32",
			data: encMsgField(2, encMsgField(4, encMsgField(2, encFloatField(4, 12.5)))),
		},
		{
			name: "TripDescriptor.direction_id as string",
			data: encMsgField(2, encMsgField(4, encMsgField(1, encStringField(6, "1")))),
		},
		{
			name: "VehicleDescriptor.wheelchair_accessible as string",
			data: encMsgField(2, encMsgField(4, encMsgField(8, encStringField(4, "1")))),
		},
		{
			name: "StopTimeEvent.delay as bytes",
			data: encMsgField(2, encMsgField(3, encMsgField(2, encMsgField(2, encStringField(1, "60"))))),
		},
		{
			name: "StopTimeUpdate.stop_sequence as bytes",
			data: encMsgField(2, encMsgField(3, encMsgField(2, encStringField(1, "3")))),
		},
		{
			name: "TripUpdate.delay as fixed32",
			data: encMsgField(2, encMsgField(3, encFixed32Field(5, 120))),
		},
		{
			name: "TimeRange.start as string",
			data: encMsgField(2, encMsgField(5, encMsgField(1, encStringField(1, "100")))),
		},
		{
			name: "EntitySelector.route_type as string",
			data: encMsgField(2, encMsgField(5, encMsgField(5, encStringField(3, "3")))),
		},
		{
			name: "Translation.text as varint",
			data: encMsgField(2, encMsgField(5, encMsgField(10, encMsgField(1, encVarintField(1, 99))))),
		},
		{
			name: "TranslatedString.translation as varint",
			data: encMsgField(2, encMsgField(5, encMsgField(10, encVarintField(1, 99)))),
		},
		{
			name: "Alert.cause as string",
			data: encMsgField(2, encMsgField(5, encStringField(6, "1"))),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeGtfsRealtime(tc.data); err == nil {
				t.Fatalf("expected wire-type mismatch error for %s, got nil", tc.name)
			} else if !strings.Contains(err.Error(), "unexpected wire type") {
				t.Fatalf("expected unexpected wire type error for %s, got: %v", tc.name, err)
			}
		})
	}

	// Unknown fields with valid wire types must still skip cleanly.
	var withUnknown []byte
	withUnknown = append(withUnknown, encVarintField(99, 12345)...)
	withUnknown = append(withUnknown, encFixed64Field(100, 0xdeadbeef)...)
	withUnknown = append(withUnknown, encStringField(101, "ignored")...)
	withUnknown = append(withUnknown, encFixed32Field(102, 0x12345678)...)
	withUnknown = append(withUnknown, encMsgField(1, encStringField(1, "2.0"))...)
	msg, err := decodeGtfsRealtime(withUnknown)
	if err != nil {
		t.Fatalf("unknown fields should skip cleanly, got error: %v", err)
	}
	if msg.Header.GtfsRealtimeVersion != "2.0" {
		t.Fatalf("expected header version 2.0 after skipping unknown fields, got %q", msg.Header.GtfsRealtimeVersion)
	}
}

func FuzzDecodeGtfsRealtime(f *testing.F) {
	f.Add([]byte{})
	f.Add(encMsgField(1, encStringField(1, "2.0")))
	f.Add(encVarintField(1, 42))
	f.Add(encMsgField(2, encMsgField(4, encMsgField(2, encFloatField(1, 41.5)))))
	f.Add([]byte{0x0a, 0x05, 0x01})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		msg, err := decodeGtfsRealtime(data)
		if len(data) == 0 {
			if err != nil || msg == nil {
				t.Fatalf("empty input should return empty FeedMessage without error: msg=%v err=%v", msg, err)
			}
		}
	})
}

func TestGtfsRtAllDecodersWireTypesAndUnknownFields(t *testing.T) {
	type decoderSpec struct {
		name      string
		decode    func([]byte) error
		badFields []struct {
			field   uint32
			badData []byte
		}
		extraSkip [][]byte // optional valid-skip payloads (e.g. field 6 in VehiclePosition)
	}

	wrongBytes := func(f uint32) []byte { return encVarintField(f, 1) }
	wrongVarint := func(f uint32) []byte { return encStringField(f, "x") }
	wrongFixed32 := func(f uint32) []byte { return encVarintField(f, 1) }
	wrongFixed64 := func(f uint32) []byte { return encVarintField(f, 1) }

	specs := []decoderSpec{
		{
			name:   "decodeFeedHeader",
			decode: func(b []byte) error { _, err := decodeFeedHeader(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongVarint(2)},
				{3, wrongVarint(3)},
			},
		},
		{
			name:   "decodeTripDescriptor",
			decode: func(b []byte) error { _, err := decodeTripDescriptor(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
				{3, wrongBytes(3)},
				{4, wrongVarint(4)},
				{5, wrongBytes(5)},
				{6, wrongVarint(6)},
			},
		},
		{
			name:   "decodeVehicleDescriptor",
			decode: func(b []byte) error { _, err := decodeVehicleDescriptor(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
				{3, wrongBytes(3)},
				{4, wrongVarint(4)},
			},
		},
		{
			name:   "decodePosition",
			decode: func(b []byte) error { _, err := decodePosition(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongFixed32(1)},
				{2, wrongFixed32(2)},
				{3, wrongFixed32(3)},
				{4, wrongFixed64(4)},
				{5, wrongFixed32(5)},
			},
		},
		{
			name:   "decodeVehiclePosition",
			decode: func(b []byte) error { _, err := decodeVehiclePosition(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
				{3, wrongVarint(3)},
				{4, wrongVarint(4)},
				{5, wrongVarint(5)},
				{7, wrongBytes(7)},
				{8, wrongBytes(8)},
				{9, wrongVarint(9)},
			},
			extraSkip: [][]byte{encVarintField(6, 2)},
		},
		{
			name:   "decodeStopTimeEvent",
			decode: func(b []byte) error { _, err := decodeStopTimeEvent(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongVarint(1)},
				{2, wrongVarint(2)},
				{3, wrongVarint(3)},
			},
		},
		{
			name:   "decodeStopTimeUpdate",
			decode: func(b []byte) error { _, err := decodeStopTimeUpdate(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongVarint(1)},
				{2, wrongBytes(2)},
				{3, wrongBytes(3)},
				{4, wrongBytes(4)},
				{5, wrongVarint(5)},
			},
		},
		{
			name:   "decodeTripUpdate",
			decode: func(b []byte) error { _, err := decodeTripUpdate(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
				{3, wrongBytes(3)},
				{4, wrongVarint(4)},
				{5, wrongVarint(5)},
			},
		},
		{
			name:   "decodeTimeRange",
			decode: func(b []byte) error { _, err := decodeTimeRange(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongVarint(1)},
				{2, wrongVarint(2)},
			},
		},
		{
			name:   "decodeEntitySelector",
			decode: func(b []byte) error { _, err := decodeEntitySelector(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
				{3, wrongVarint(3)},
				{4, wrongBytes(4)},
				{5, wrongBytes(5)},
			},
		},
		{
			name:   "decodeTranslation",
			decode: func(b []byte) error { _, err := decodeTranslation(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongBytes(2)},
			},
		},
		{
			name:   "decodeTranslatedString",
			decode: func(b []byte) error { _, err := decodeTranslatedString(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
			},
		},
		{
			name:   "decodeAlert",
			decode: func(b []byte) error { _, err := decodeAlert(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{5, wrongBytes(5)},
				{6, wrongVarint(6)},
				{7, wrongVarint(7)},
				{8, wrongBytes(8)},
				{10, wrongBytes(10)},
				{11, wrongBytes(11)},
			},
		},
		{
			name:   "decodeEntity",
			decode: func(b []byte) error { _, err := decodeEntity(b); return err },
			badFields: []struct {
				field   uint32
				badData []byte
			}{
				{1, wrongBytes(1)},
				{2, wrongVarint(2)},
				{3, wrongBytes(3)},
				{4, wrongBytes(4)},
				{5, wrongBytes(5)},
			},
		},
	}

	unknownPayload := append(encVarintField(99, 7), encStringField(100, "skip")...)

	for _, sp := range specs {
		t.Run(sp.name, func(t *testing.T) {
			for _, bf := range sp.badFields {
				err := sp.decode(bf.badData)
				if err == nil {
					t.Errorf("%s field %d: expected wire-type error, got nil", sp.name, bf.field)
				} else if !strings.Contains(err.Error(), "unexpected wire type") {
					t.Errorf("%s field %d: got %v, want unexpected wire type", sp.name, bf.field, err)
				}
			}
			if err := sp.decode(unknownPayload); err != nil {
				t.Errorf("%s unknown fields should skip cleanly, got %v", sp.name, err)
			}
			for _, ex := range sp.extraSkip {
				if err := sp.decode(ex); err != nil {
					t.Errorf("%s extra skip field failed: %v", sp.name, err)
				}
			}
		})
	}
}

type gtfsRtRoundTripFunc func(*http.Request) (*http.Response, error)

func (f gtfsRtRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadInputBytesAndRunGtfsRtDumpOfflineErrors(t *testing.T) {
	origCfg := gtfsRtCLIBackoffCfg
	gtfsRtCLIBackoffCfg = upstreamBackoffConfig{
		Base: time.Millisecond,
		Min:  time.Millisecond,
		Max:  5 * time.Millisecond,
	}
	t.Cleanup(func() { gtfsRtCLIBackoffCfg = origCfg })

	t.Run("retryable HTTP 503 recovers on second attempt", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				http.Error(w, "try again", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("recovered-pb"))
		}))
		defer srv.Close()
		backoffKey := "gtfsrt_cli:" + upstreamHostKey(srv.URL)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		b, err := readInputBytes(srv.URL + "/feed.pb")
		if err != nil {
			t.Fatalf("expected recovery after 503, got error: %v", err)
		}
		if string(b) != "recovered-pb" || attempts.Load() != 2 {
			t.Fatalf("got body=%q attempts=%d, want recovered-pb / 2", string(b), attempts.Load())
		}
	})

	t.Run("retryable HTTP 503 exhausted returns status error", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			http.Error(w, "still down", http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		backoffKey := "gtfsrt_cli:" + upstreamHostKey(srv.URL)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		_, err := readInputBytes(srv.URL + "/down.pb")
		if err == nil || !strings.Contains(err.Error(), "HTTP status 503") {
			t.Fatalf("err = %v, want HTTP status 503", err)
		}
		if attempts.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", attempts.Load())
		}
	})

	t.Run("invalid URL, transport error, and body read error", func(t *testing.T) {
		if _, err := readInputBytes("http://[::1]:badport/feed.pb"); err == nil {
			t.Fatal("expected error for invalid URL")
		}

		origTr := defaultHTTPClient.Transport
		t.Cleanup(func() { defaultHTTPClient.Transport = origTr })

		defaultHTTPClient.Transport = gtfsRtRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("synthetic dial failure")
		})
		if _, err := readInputBytes("http://offline.test/feed.pb"); err == nil || !strings.Contains(err.Error(), "synthetic dial failure") {
			t.Fatalf("expected dial error, got %v", err)
		}

		defaultHTTPClient.Transport = gtfsRtRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(errReader{}),
				Header:     make(http.Header),
			}, nil
		})
		if _, err := readInputBytes("http://offline.test/feed.pb"); err == nil || !strings.Contains(err.Error(), "read failed") {
			t.Fatalf("expected body read error, got %v", err)
		}
	})

	t.Run("runGtfsRtDump returns exit code 2 on decode error", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "corrupt.pb")
		// Wire type 0 (varint) on FeedMessage field 1 (header expects bytes).
		if err := os.WriteFile(badPath, encVarintField(1, 42), 0o600); err != nil {
			t.Fatal(err)
		}
		if code := runGtfsRtDump([]string{badPath}); code != 2 {
			t.Fatalf("runGtfsRtDump(corrupt file) = %d, want 2", code)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(encVarintField(1, 42))
		}))
		defer srv.Close()
		backoffKey := "gtfsrt_cli:" + upstreamHostKey(srv.URL)
		t.Cleanup(func() { upstreamGuard.reset(backoffKey) })

		if code := runGtfsRtDump([]string{srv.URL + "/corrupt.pb"}); code != 2 {
			t.Fatalf("runGtfsRtDump(corrupt HTTP) = %d, want 2", code)
		}
	})
}

func TestGtfsRtZeroVsAbsentScalarParity(t *testing.T) {
	// 1. Encode every optional scalar field explicitly as 0.
	var tdZero []byte
	tdZero = append(tdZero, encStringField(1, "T0")...)
	tdZero = append(tdZero, encVarintField(6, 0)...) // direction_id = 0

	var vdZero []byte
	vdZero = append(vdZero, encStringField(1, "V0")...)
	vdZero = append(vdZero, encVarintField(4, 0)...) // wheelchair_accessible = 0 (NO_VALUE)

	var steZero []byte
	steZero = append(steZero, encInt32Field(1, 0)...) // delay = 0
	steZero = append(steZero, encInt64Field(2, 0)...) // time = 0
	steZero = append(steZero, encInt32Field(3, 0)...) // uncertainty = 0

	var stuZero []byte
	stuZero = append(stuZero, encVarintField(1, 0)...) // stop_sequence = 0
	stuZero = append(stuZero, encMsgField(2, steZero)...)
	stuZero = append(stuZero, encStringField(4, "S0")...)

	var tuZero []byte
	tuZero = append(tuZero, encMsgField(1, tdZero)...)
	tuZero = append(tuZero, encMsgField(2, stuZero)...)
	tuZero = append(tuZero, encMsgField(3, vdZero)...)
	tuZero = append(tuZero, encVarintField(4, 0)...) // timestamp = 0
	tuZero = append(tuZero, encInt32Field(5, 0)...)  // delay = 0

	var posZero []byte
	posZero = append(posZero, encFloatField(1, 41.4)...)
	posZero = append(posZero, encFloatField(2, 2.2)...)
	posZero = append(posZero, encFloatField(3, 0)...)  // bearing = 0
	posZero = append(posZero, encDoubleField(4, 0)...) // odometer = 0
	posZero = append(posZero, encFloatField(5, 0)...)  // speed = 0

	var vpZero []byte
	vpZero = append(vpZero, encMsgField(1, tdZero)...)
	vpZero = append(vpZero, encMsgField(2, posZero)...)
	vpZero = append(vpZero, encVarintField(3, 0)...) // current_stop_sequence = 0
	vpZero = append(vpZero, encVarintField(4, 0)...) // current_status = 0 (INCOMING_AT)
	vpZero = append(vpZero, encVarintField(5, 0)...) // timestamp = 0
	vpZero = append(vpZero, encMsgField(8, vdZero)...)
	vpZero = append(vpZero, encVarintField(9, 0)...) // occupancy_status = 0 (EMPTY)

	var ieZero []byte
	ieZero = append(ieZero, encStringField(2, "R0")...)
	ieZero = append(ieZero, encInt32Field(3, 0)...) // route_type = 0

	var alZero []byte
	alZero = append(alZero, encMsgField(5, ieZero)...)

	var feedZero []byte
	feedZero = append(feedZero, encMsgField(2, append(encStringField(1, "TU0"), encMsgField(3, tuZero)...))...)
	feedZero = append(feedZero, encMsgField(2, append(encStringField(1, "VP0"), encMsgField(4, vpZero)...))...)
	feedZero = append(feedZero, encMsgField(2, append(encStringField(1, "AL0"), encMsgField(5, alZero)...))...)

	msgZero, err := decodeGtfsRealtime(feedZero)
	if err != nil {
		t.Fatalf("decode all-zero feed: %v", err)
	}

	// Verify decoded presence flags & tripUpdateDelay(0) != nil.
	tu := msgZero.Entities[0].TripUpdate
	if !tu.Trip.hasDirectionID || tu.Trip.DirectionID != 0 {
		t.Errorf("Trip.DirectionID: got %d (has=%v), want 0 (has=true)", tu.Trip.DirectionID, tu.Trip.hasDirectionID)
	}
	if !tu.Vehicle.hasWheelchairAccessible || tu.Vehicle.WheelchairAccessible != 0 {
		t.Errorf("Vehicle.WheelchairAccessible: got %d (has=%v), want 0 (has=true)", tu.Vehicle.WheelchairAccessible, tu.Vehicle.hasWheelchairAccessible)
	}
	if !tu.hasTimestamp || tu.Timestamp != 0 || !tu.hasDelay || tu.Delay != 0 {
		t.Errorf("TripUpdate timestamp/delay: got ts=%d(%v) delay=%d(%v)", tu.Timestamp, tu.hasTimestamp, tu.Delay, tu.hasDelay)
	}
	if d := tripUpdateDelay(tu); d == nil || *d != 0 {
		t.Errorf("tripUpdateDelay(explicit 0) = %v, want *0", d)
	}
	stu := tu.StopTimeUpdates[0]
	if !stu.hasStopSequence || stu.StopSequence != 0 {
		t.Errorf("StopTimeUpdate.StopSequence: got %d (has=%v), want 0 (has=true)", stu.StopSequence, stu.hasStopSequence)
	}
	if !stu.Arrival.hasDelay || stu.Arrival.Delay != 0 || !stu.Arrival.hasTime || stu.Arrival.Time != 0 || !stu.Arrival.hasUncertainty || stu.Arrival.Uncertainty != 0 {
		t.Errorf("StopTimeEvent zero fields: %+v", stu.Arrival)
	}
	vp := msgZero.Entities[1].Vehicle
	if !vp.Position.hasBearing || !vp.Position.hasOdometer || !vp.Position.hasSpeed {
		t.Errorf("Position zero flags: %+v", vp.Position)
	}
	if !vp.hasCurrentStopSequence || !vp.hasCurrentStatus || !vp.hasTimestamp || !vp.hasOccupancyStatus {
		t.Errorf("VehiclePosition zero flags: %+v", vp)
	}
	ie := msgZero.Entities[2].Alert.InformedEntities[0]
	if !ie.hasRouteType || ie.RouteType != 0 {
		t.Errorf("EntitySelector.RouteType: got %d (has=%v), want 0 (has=true)", ie.RouteType, ie.hasRouteType)
	}

	// Verify JSON emits every explicit zero scalar.
	jbZero, err := json.Marshal(msgZero)
	if err != nil {
		t.Fatalf("marshal all-zero: %v", err)
	}
	var rootZero map[string]any
	if err := json.Unmarshal(jbZero, &rootZero); err != nil {
		t.Fatalf("unmarshal all-zero: %v", err)
	}
	entsZero := rootZero["entity"].([]any)
	tuJSON := entsZero[0].(map[string]any)["tripUpdate"].(map[string]any)
	if tuJSON["timestamp"] != "0" || tuJSON["delay"] != float64(0) {
		t.Errorf("zero tripUpdate JSON missing explicit zeros: %v", tuJSON)
	}
	if tuJSON["trip"].(map[string]any)["directionId"] != float64(0) {
		t.Errorf("zero trip.directionId missing: %v", tuJSON["trip"])
	}
	if tuJSON["vehicle"].(map[string]any)["wheelchairAccessible"] != "NO_VALUE" {
		t.Errorf("zero vehicle.wheelchairAccessible missing: %v", tuJSON["vehicle"])
	}
	stuJSON := tuJSON["stopTimeUpdate"].([]any)[0].(map[string]any)
	if stuJSON["stopSequence"] != float64(0) {
		t.Errorf("zero stopSequence missing: %v", stuJSON)
	}
	arrJSON := stuJSON["arrival"].(map[string]any)
	if arrJSON["delay"] != float64(0) || arrJSON["time"] != "0" || arrJSON["uncertainty"] != float64(0) {
		t.Errorf("zero arrival fields missing: %v", arrJSON)
	}
	vpJSON := entsZero[1].(map[string]any)["vehicle"].(map[string]any)
	posJSON := vpJSON["position"].(map[string]any)
	if posJSON["bearing"] != float64(0) || posJSON["odometer"] != float64(0) || posJSON["speed"] != float64(0) {
		t.Errorf("zero position fields missing: %v", posJSON)
	}
	if vpJSON["currentStopSequence"] != float64(0) || vpJSON["currentStatus"] != "INCOMING_AT" ||
		vpJSON["timestamp"] != "0" || vpJSON["occupancyStatus"] != "EMPTY" {
		t.Errorf("zero vehiclePosition fields missing: %v", vpJSON)
	}
	ieJSON := entsZero[2].(map[string]any)["alert"].(map[string]any)["informedEntity"].([]any)[0].(map[string]any)
	if ieJSON["routeType"] != float64(0) {
		t.Errorf("zero routeType missing: %v", ieJSON)
	}

	// 2. Encode the same structure with every optional scalar omitted.
	tdAbs := encStringField(1, "T0")
	vdAbs := encStringField(1, "V0")
	stuAbs := append(encMsgField(2, nil), encStringField(4, "S0")...)
	var tuAbs []byte
	tuAbs = append(tuAbs, encMsgField(1, tdAbs)...)
	tuAbs = append(tuAbs, encMsgField(2, stuAbs)...)
	tuAbs = append(tuAbs, encMsgField(3, vdAbs)...)

	var posAbs []byte
	posAbs = append(posAbs, encFloatField(1, 41.4)...)
	posAbs = append(posAbs, encFloatField(2, 2.2)...)

	var vpAbs []byte
	vpAbs = append(vpAbs, encMsgField(1, tdAbs)...)
	vpAbs = append(vpAbs, encMsgField(2, posAbs)...)
	vpAbs = append(vpAbs, encMsgField(8, vdAbs)...)

	ieAbs := encStringField(2, "R0")
	alAbs := encMsgField(5, ieAbs)

	var feedAbs []byte
	feedAbs = append(feedAbs, encMsgField(2, append(encStringField(1, "TU0"), encMsgField(3, tuAbs)...))...)
	feedAbs = append(feedAbs, encMsgField(2, append(encStringField(1, "VP0"), encMsgField(4, vpAbs)...))...)
	feedAbs = append(feedAbs, encMsgField(2, append(encStringField(1, "AL0"), encMsgField(5, alAbs)...))...)

	msgAbs, err := decodeGtfsRealtime(feedAbs)
	if err != nil {
		t.Fatalf("decode absent feed: %v", err)
	}
	if d := tripUpdateDelay(msgAbs.Entities[0].TripUpdate); d != nil {
		t.Errorf("tripUpdateDelay(absent) = %d, want nil", *d)
	}

	jbAbs, err := json.Marshal(msgAbs)
	if err != nil {
		t.Fatalf("marshal absent: %v", err)
	}
	var rootAbs map[string]any
	if err := json.Unmarshal(jbAbs, &rootAbs); err != nil {
		t.Fatalf("unmarshal absent: %v", err)
	}
	entsAbs := rootAbs["entity"].([]any)
	tuAbsJSON := entsAbs[0].(map[string]any)["tripUpdate"].(map[string]any)
	for _, k := range []string{"timestamp", "delay"} {
		if _, ok := tuAbsJSON[k]; ok {
			t.Errorf("absent tripUpdate.%s should be omitted: %v", k, tuAbsJSON)
		}
	}
	if _, ok := tuAbsJSON["trip"].(map[string]any)["directionId"]; ok {
		t.Errorf("absent directionId should be omitted: %v", tuAbsJSON["trip"])
	}
	if _, ok := tuAbsJSON["vehicle"].(map[string]any)["wheelchairAccessible"]; ok {
		t.Errorf("absent wheelchairAccessible should be omitted: %v", tuAbsJSON["vehicle"])
	}
	stuAbsJSON := tuAbsJSON["stopTimeUpdate"].([]any)[0].(map[string]any)
	if _, ok := stuAbsJSON["stopSequence"]; ok {
		t.Errorf("absent stopSequence should be omitted: %v", stuAbsJSON)
	}
	arrAbsJSON := stuAbsJSON["arrival"].(map[string]any)
	for _, k := range []string{"delay", "time", "uncertainty"} {
		if _, ok := arrAbsJSON[k]; ok {
			t.Errorf("absent arrival.%s should be omitted: %v", k, arrAbsJSON)
		}
	}
	vpAbsJSON := entsAbs[1].(map[string]any)["vehicle"].(map[string]any)
	posAbsJSON := vpAbsJSON["position"].(map[string]any)
	for _, k := range []string{"bearing", "odometer", "speed"} {
		if _, ok := posAbsJSON[k]; ok {
			t.Errorf("absent position.%s should be omitted: %v", k, posAbsJSON)
		}
	}
	for _, k := range []string{"currentStopSequence", "currentStatus", "timestamp", "occupancyStatus"} {
		if _, ok := vpAbsJSON[k]; ok {
			t.Errorf("absent vehicle.%s should be omitted: %v", k, vpAbsJSON)
		}
	}
	ieAbsJSON := entsAbs[2].(map[string]any)["alert"].(map[string]any)["informedEntity"].([]any)[0].(map[string]any)
	if _, ok := ieAbsJSON["routeType"]; ok {
		t.Errorf("absent routeType should be omitted: %v", ieAbsJSON)
	}
}

// Silence unused io import warning if any
var _ = io.EOF
