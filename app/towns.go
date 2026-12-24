package main

// In which town a stop is, by the open borders of the Institut Cartogràfic i
// Geològic de Catalunya (src/data/towns.json, written by scripts/build_towns.js).

import (
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

type town struct {
	ID, Name, Comarca, SeatID string
	Slug                      string
	At                        LatLon // its centre, not the middle of its area
	Area                      float64
	rings                     [][]int32 // lat, lon, lat, lon… in 1e-5 degrees
	minLat, minLon            int32
	maxLat, maxLon            int32
}

type townMap struct {
	list   []*town
	byID   map[string]*town
	bySlug map[string]*town
	cells  map[[2]int32][]*town // 0.1° cells the town's box touches
}

const (
	townUnit = 100000 // units per degree
	townCell = 10000  // 0.1°
	// townNearM is how far outside every border a stop still belongs to the
	// nearest town: piers, and the slivers between two simplified borders.
	townNearM = 400
)

// catalanTowns is nil-safe to use when the file is missing: no towns.
var catalanTowns = sync.OnceValue(func() *townMap {
	raw, err := os.ReadFile(filepath.Join(srcDataDir(), "towns.json"))
	if err != nil {
		log.Printf("[Towns] no borders: %s", nodeErrMessage(err))
		return newTownMap(nil)
	}
	v, err := parseJSON(raw)
	if err != nil {
		log.Printf("[Towns] borders not read: %v", err)
		return newTownMap(nil)
	}
	arr, _ := v.([]any)
	return newTownMap(arr)
})

func newTownMap(rows []any) *townMap {
	m := &townMap{byID: map[string]*town{}, bySlug: map[string]*town{}, cells: map[[2]int32][]*town{}}
	for _, x := range rows {
		o, _ := x.(*Obj)
		if o == nil {
			continue
		}
		str := func(key string) string { return strings.Clone(jsString(o.Get(key))) }
		at := o.Arr("at")
		if len(at) != 2 {
			continue
		}
		t := &town{ID: str("id"), Name: str("name"), Comarca: str("comarca"), SeatID: str("seat"),
			At: LatLon{jsNumber(at[0]), jsNumber(at[1])}, Area: o.Num("area"),
			minLat: math.MaxInt32, minLon: math.MaxInt32, maxLat: math.MinInt32, maxLon: math.MinInt32}
		for _, b := range o.Arr("border") {
			ring := decodeBorder(jsString(b))
			for i := 0; i+1 < len(ring); i += 2 {
				t.minLat, t.maxLat = min(t.minLat, ring[i]), max(t.maxLat, ring[i])
				t.minLon, t.maxLon = min(t.minLon, ring[i+1]), max(t.maxLon, ring[i+1])
			}
			t.rings = append(t.rings, ring)
		}
		t.Slug = slugOf(t.Name)
		if m.bySlug[t.Slug] != nil {
			t.Slug += "-" + slugOf(t.Comarca)
		}
		m.list = append(m.list, t)
		m.byID[t.ID] = t
		m.bySlug[t.Slug] = t
		for la := townCellOf(t.minLat); la <= townCellOf(t.maxLat); la++ {
			for lo := townCellOf(t.minLon); lo <= townCellOf(t.maxLon); lo++ {
				m.cells[[2]int32{la, lo}] = append(m.cells[[2]int32{la, lo}], t)
			}
		}
	}
	return m
}

func townCellOf(a int32) int32 {
	q := a / townCell
	if a%townCell < 0 {
		q--
	}
	return q
}

// decodeBorder reads an encoded polyline of 5 decimals.
func decodeBorder(s string) []int32 {
	out := make([]int32, 0, len(s)/3)
	var at [2]int32
	axis, shift, value := 0, uint(0), int32(0)
	for i := 0; i < len(s); i++ {
		c := int32(s[i]) - 63
		value |= (c & 0x1f) << shift
		if c >= 0x20 {
			shift += 5
			continue
		}
		at[axis] += value>>1 ^ -(value & 1)
		out = append(out, at[axis])
		axis, shift, value = 1-axis, 0, 0
	}
	return out
}

func (t *town) holds(lat, lon int32) bool {
	if lat < t.minLat || lat > t.maxLat || lon < t.minLon || lon > t.maxLon {
		return false
	}
	in := false
	for _, r := range t.rings {
		for i, j := 0, len(r)-2; i+1 < len(r); j, i = i, i+2 {
			if (r[i] > lat) != (r[j] > lat) &&
				float64(lon) < float64(r[j+1]-r[i+1])*float64(lat-r[i])/float64(r[j]-r[i])+float64(r[i+1]) {
				in = !in
			}
		}
	}
	return in
}

// borderM is how far a point is from the town's border.
func (t *town) borderM(lat, lon int32) float64 {
	const mLat = 111195.0 / townUnit
	mLon := mLat * math.Cos(float64(lat)/townUnit*math.Pi/180)
	best := math.Inf(1)
	for _, r := range t.rings {
		for i := 2; i+1 < len(r); i += 2 {
			ax, ay := float64(r[i-1]-lon)*mLon, float64(r[i-2]-lat)*mLat
			dx, dy := float64(r[i+1]-r[i-1])*mLon, float64(r[i]-r[i-2])*mLat
			f := 0.0
			if l := dx*dx + dy*dy; l > 0 {
				f = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/l))
			}
			best = math.Min(best, math.Hypot(ax+f*dx, ay+f*dy))
		}
	}
	return best
}

// at is the town a point is in; nil outside Catalonia.
func (m *townMap) at(lat, lon float64) *town {
	if lat == 0 && lon == 0 || math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil
	}
	la, lo := int32(math.Round(lat*townUnit)), int32(math.Round(lon*townUnit))
	near := m.cells[[2]int32{townCellOf(la), townCellOf(lo)}]
	for _, t := range near {
		if t.holds(la, lo) {
			return t
		}
	}
	var best *town
	nearest := float64(townNearM)
	for _, t := range near {
		if d := t.borderM(la, lo); d < nearest {
			best, nearest = t, d
		}
	}
	return best
}

func (m *townMap) seat(t *town) *town { return m.byID[t.SeatID] }

// slugOf is a name as it goes in an address: "L'Hospitalet - Rbla. Just Oliveras"
// is "l-hospitalet-rbla-just-oliveras".
func slugOf(name string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.NewReplacer("l·l", "ll", "L·L", "ll").Replace(foldAccents(name)) {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r)) {
			gap = b.Len() > 0
			continue
		}
		if gap {
			b.WriteByte('-')
			gap = false
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
