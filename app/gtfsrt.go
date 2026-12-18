package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// GTFS Realtime data model (absent != zero via pointers or has flags).

type FeedMessage struct {
	Header   FeedHeader
	Entities []Entity
}

type FeedHeader struct {
	GtfsRealtimeVersion string
	Incrementality      int
	Timestamp           uint64
	hasIncrementality   bool
}

type Entity struct {
	ID         string
	IsDeleted  bool
	TripUpdate *TripUpdate
	Vehicle    *VehiclePosition
	Alert      *Alert
}

type TripDescriptor struct {
	TripID                  string
	RouteID                 string
	DirectionID             *uint32
	StartTime               string
	StartDate               string
	ScheduleRelationship    int
	hasScheduleRelationship bool
}

type VehicleDescriptor struct {
	ID, Label, LicensePlate string
	// WheelchairAccessible is field 4 (a newer GTFS-RT addition; Renfe sends it).
	WheelchairAccessible *int
}

type TripUpdate struct {
	Trip            TripDescriptor
	Vehicle         *VehicleDescriptor
	StopTimeUpdates []StopTimeUpdate
	Timestamp       *uint64
	Delay           *int32
}

type StopTimeUpdate struct {
	StopSequence            *uint32
	StopID                  string
	Arrival                 *StopTimeEvent
	Departure               *StopTimeEvent
	ScheduleRelationship    int
	hasScheduleRelationship bool
}

type StopTimeEvent struct {
	Delay       *int32
	Time        *int64
	Uncertainty *int32
}

type VehiclePosition struct {
	Trip                *TripDescriptor
	Vehicle             *VehicleDescriptor
	Position            *Position
	CurrentStopSequence *uint32
	StopID              string
	CurrentStatus       *int
	Timestamp           *uint64
	OccupancyStatus     *int
}

type Position struct {
	Latitude, Longitude float32
	Bearing             *float32
	Odometer            *float64
	Speed               *float32
}

type TimeRange struct {
	Start, End uint64
}

type EntitySelector struct {
	AgencyID, RouteID, StopID string
	RouteType                 *int32
	Trip                      *TripDescriptor
}

type Translation struct {
	Text, Language string
}

type TranslatedString []Translation

type Alert struct {
	ActivePeriods    []TimeRange
	InformedEntities []EntitySelector
	Cause, Effect    int
	URL              TranslatedString
	HeaderText       TranslatedString
	DescriptionText  TranslatedString
	hasCause         bool
	hasEffect        bool
}

// Minimal protobuf wire-format reader. Rejects truncated input and over-long varints.
type pbReader struct {
	b []byte
	i int
}

func (r *pbReader) hasMore() bool { return r.i < len(r.b) }

func (r *pbReader) readVarint() (uint64, error) {
	var val uint64
	var shift uint
	for i := 0; i < 10; i++ {
		if r.i >= len(r.b) {
			return 0, errors.New("truncated varint")
		}
		b := r.b[r.i]
		r.i++
		if i == 9 && b > 1 {
			return 0, errors.New("varint overflow")
		}
		val |= uint64(b&0x7f) << shift
		if (b & 0x80) == 0 {
			return val, nil
		}
		shift += 7
	}
	return 0, errors.New("over-long varint")
}

func (r *pbReader) readTag() (uint32, int, error) {
	v, err := r.readVarint()
	if err != nil {
		return 0, 0, err
	}
	fn, wt := uint32(v>>3), int(v&0x7)
	if fn == 0 {
		return 0, 0, errors.New("invalid field number 0")
	}
	return fn, wt, nil
}

func (r *pbReader) readBytes() ([]byte, error) {
	n, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(r.b)-r.i) {
		return nil, errors.New("truncated length-delimited field")
	}
	res := r.b[r.i : r.i+int(n)]
	r.i += int(n)
	return res, nil
}

func (r *pbReader) readString() (string, error) {
	b, err := r.readBytes()
	return string(b), err
}

func (r *pbReader) readFloat32() (float32, error) {
	if len(r.b)-r.i < 4 {
		return 0, errors.New("truncated fixed32")
	}
	v := math.Float32frombits(binary.LittleEndian.Uint32(r.b[r.i : r.i+4]))
	r.i += 4
	return v, nil
}

func (r *pbReader) readFloat64() (float64, error) {
	if len(r.b)-r.i < 8 {
		return 0, errors.New("truncated fixed64")
	}
	v := math.Float64frombits(binary.LittleEndian.Uint64(r.b[r.i : r.i+8]))
	r.i += 8
	return v, nil
}

func (r *pbReader) int() (int, error)     { v, err := r.readVarint(); return int(v), err }
func (r *pbReader) u32() (*uint32, error) { v, err := r.readVarint(); u := uint32(v); return &u, err }
func (r *pbReader) u64() (*uint64, error) { v, err := r.readVarint(); return &v, err }
func (r *pbReader) i32() (*int32, error) {
	v, err := r.readVarint()
	i := int32(int64(v))
	return &i, err
}
func (r *pbReader) i64() (*int64, error)   { v, err := r.readVarint(); i := int64(v); return &i, err }
func (r *pbReader) intPtr() (*int, error)  { v, err := r.readVarint(); i := int(v); return &i, err }
func (r *pbReader) f32() (*float32, error) { f, err := r.readFloat32(); return &f, err }
func (r *pbReader) f64() (*float64, error) { d, err := r.readFloat64(); return &d, err }

func (r *pbReader) skip(wt int) error {
	switch wt {
	case 0:
		_, err := r.readVarint()
		return err
	case 1:
		if len(r.b)-r.i < 8 {
			return errors.New("truncated fixed64")
		}
		r.i += 8
		return nil
	case 2:
		_, err := r.readBytes()
		return err
	case 5:
		if len(r.b)-r.i < 4 {
			return errors.New("truncated fixed32")
		}
		r.i += 4
		return nil
	default:
		return fmt.Errorf("unsupported wire type %d", wt)
	}
}

func (r *pbReader) scan(fn func(tag uint32, wt int) error) error {
	for r.hasMore() {
		t, wt, err := r.readTag()
		if err != nil {
			return err
		}
		if err = fn(t, wt); err != nil {
			return err
		}
	}
	return nil
}

const (
	pbWireVarint  = 0
	pbWireFixed64 = 1
	pbWireBytes   = 2
	pbWireFixed32 = 5
)

func (r *pbReader) expectWireType(t uint32, wt, want int) error {
	if wt != want {
		return fmt.Errorf("field %d: unexpected wire type %d (want %d)", t, wt, want)
	}
	return nil
}

func readMsg[T any](r *pbReader, dec func([]byte) (T, error)) (T, error) {
	sub, err := r.readBytes()
	if err != nil {
		var zero T
		return zero, err
	}
	return dec(sub)
}

func readMsgPtr[T any](r *pbReader, dec func([]byte) (T, error)) (*T, error) {
	v, err := readMsg(r, dec)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// Protobuf message decoders.

func decodeFeedHeader(b []byte) (h FeedHeader, err error) {
	r := &pbReader{b: b}
	return h, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			h.GtfsRealtimeVersion, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v int
			v, err = r.int()
			h.Incrementality, h.hasIncrementality = v, true
		case 3:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			h.Timestamp, err = r.readVarint()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeTripDescriptor(b []byte) (td TripDescriptor, err error) {
	r := &pbReader{b: b}
	return td, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			td.TripID, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			td.StartTime, err = r.readString()
		case 3:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			td.StartDate, err = r.readString()
		case 4:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v int
			v, err = r.int()
			td.ScheduleRelationship, td.hasScheduleRelationship = v, true
		case 5:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			td.RouteID, err = r.readString()
		case 6:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			td.DirectionID, err = r.u32()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeVehicleDescriptor(b []byte) (vd VehicleDescriptor, err error) {
	r := &pbReader{b: b}
	return vd, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vd.ID, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vd.Label, err = r.readString()
		case 3:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vd.LicensePlate, err = r.readString()
		case 4:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			vd.WheelchairAccessible, err = r.intPtr()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodePosition(b []byte) (p Position, err error) {
	r := &pbReader{b: b}
	return p, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireFixed32); err != nil {
				return
			}
			p.Latitude, err = r.readFloat32()
		case 2:
			if err = r.expectWireType(t, wt, pbWireFixed32); err != nil {
				return
			}
			p.Longitude, err = r.readFloat32()
		case 3:
			if err = r.expectWireType(t, wt, pbWireFixed32); err != nil {
				return
			}
			p.Bearing, err = r.f32()
		case 4:
			if err = r.expectWireType(t, wt, pbWireFixed64); err != nil {
				return
			}
			p.Odometer, err = r.f64()
		case 5:
			if err = r.expectWireType(t, wt, pbWireFixed32); err != nil {
				return
			}
			p.Speed, err = r.f32()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeVehiclePosition(b []byte) (vp VehiclePosition, err error) {
	r := &pbReader{b: b}
	return vp, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vp.Trip, err = readMsgPtr(r, decodeTripDescriptor)
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vp.Position, err = readMsgPtr(r, decodePosition)
		case 3:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			vp.CurrentStopSequence, err = r.u32()
		case 4:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			vp.CurrentStatus, err = r.intPtr()
		case 5:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			vp.Timestamp, err = r.u64()
		case 6:
			err = r.skip(wt)
		case 7:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vp.StopID, err = r.readString()
		case 8:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			vp.Vehicle, err = readMsgPtr(r, decodeVehicleDescriptor)
		case 9:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			vp.OccupancyStatus, err = r.intPtr()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeStopTimeEvent(b []byte) (ste StopTimeEvent, err error) {
	r := &pbReader{b: b}
	return ste, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			ste.Delay, err = r.i32()
		case 2:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			ste.Time, err = r.i64()
		case 3:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			ste.Uncertainty, err = r.i32()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeStopTimeUpdate(b []byte) (stu StopTimeUpdate, err error) {
	r := &pbReader{b: b}
	return stu, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			stu.StopSequence, err = r.u32()
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			stu.Arrival, err = readMsgPtr(r, decodeStopTimeEvent)
		case 3:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			stu.Departure, err = readMsgPtr(r, decodeStopTimeEvent)
		case 4:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			stu.StopID, err = r.readString()
		case 5:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v int
			v, err = r.int()
			stu.ScheduleRelationship, stu.hasScheduleRelationship = v, true
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeTripUpdate(b []byte) (tu TripUpdate, err error) {
	r := &pbReader{b: b}
	return tu, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			tu.Trip, err = readMsg(r, decodeTripDescriptor)
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			var s StopTimeUpdate
			s, err = readMsg(r, decodeStopTimeUpdate)
			tu.StopTimeUpdates = append(tu.StopTimeUpdates, s)
		case 3:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			tu.Vehicle, err = readMsgPtr(r, decodeVehicleDescriptor)
		case 4:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			tu.Timestamp, err = r.u64()
		case 5:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			tu.Delay, err = r.i32()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeTimeRange(b []byte) (tr TimeRange, err error) {
	r := &pbReader{b: b}
	return tr, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			tr.Start, err = r.readVarint()
		case 2:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			tr.End, err = r.readVarint()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeEntitySelector(b []byte) (es EntitySelector, err error) {
	r := &pbReader{b: b}
	return es, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			es.AgencyID, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			es.RouteID, err = r.readString()
		case 3:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			es.RouteType, err = r.i32()
		case 4:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			es.Trip, err = readMsgPtr(r, decodeTripDescriptor)
		case 5:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			es.StopID, err = r.readString()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeTranslation(b []byte) (tr Translation, err error) {
	r := &pbReader{b: b}
	return tr, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			tr.Text, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			tr.Language, err = r.readString()
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeTranslatedString(b []byte) (ts TranslatedString, err error) {
	r := &pbReader{b: b}
	return ts, r.scan(func(t uint32, wt int) (err error) {
		if t == 1 {
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			var tr Translation
			tr, err = readMsg(r, decodeTranslation)
			ts = append(ts, tr)
		} else {
			err = r.skip(wt)
		}
		return
	})
}

func decodeAlert(b []byte) (a Alert, err error) {
	r := &pbReader{b: b}
	return a, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			var tr TimeRange
			tr, err = readMsg(r, decodeTimeRange)
			a.ActivePeriods = append(a.ActivePeriods, tr)
		case 5:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			var sel EntitySelector
			sel, err = readMsg(r, decodeEntitySelector)
			a.InformedEntities = append(a.InformedEntities, sel)
		case 6:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v int
			v, err = r.int()
			a.Cause, a.hasCause = v, true
		case 7:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v int
			v, err = r.int()
			a.Effect, a.hasEffect = v, true
		case 8:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			a.URL, err = readMsg(r, decodeTranslatedString)
		case 10:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			a.HeaderText, err = readMsg(r, decodeTranslatedString)
		case 11:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			a.DescriptionText, err = readMsg(r, decodeTranslatedString)
		default:
			err = r.skip(wt)
		}
		return
	})
}

func decodeEntity(b []byte) (e Entity, err error) {
	r := &pbReader{b: b}
	return e, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			e.ID, err = r.readString()
		case 2:
			if err = r.expectWireType(t, wt, pbWireVarint); err != nil {
				return
			}
			var v uint64
			v, err = r.readVarint()
			e.IsDeleted = (v != 0)
		case 3:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			e.TripUpdate, err = readMsgPtr(r, decodeTripUpdate)
		case 4:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			e.Vehicle, err = readMsgPtr(r, decodeVehiclePosition)
		case 5:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			e.Alert, err = readMsgPtr(r, decodeAlert)
		default:
			err = r.skip(wt)
		}
		return
	})
}

// decodeGtfsRealtime decodes a FeedMessage protobuf byte slice into Go structs.
func decodeGtfsRealtime(b []byte) (*FeedMessage, error) {
	if len(b) == 0 {
		return &FeedMessage{}, nil
	}
	msg, r := &FeedMessage{}, &pbReader{b: b}
	return msg, r.scan(func(t uint32, wt int) (err error) {
		switch t {
		case 1:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			msg.Header, err = readMsg(r, decodeFeedHeader)
		case 2:
			if err = r.expectWireType(t, wt, pbWireBytes); err != nil {
				return
			}
			var ent Entity
			ent, err = readMsg(r, decodeEntity)
			msg.Entities = append(msg.Entities, ent)
		default:
			err = r.skip(wt)
		}
		return
	})
}

// gtfsTripCanceled is TripDescriptor.ScheduleRelationship CANCELED.
const gtfsTripCanceled = 3
