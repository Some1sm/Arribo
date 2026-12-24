package main

// The operator of docs/ADD_AN_OPERATOR.md: a town bus that does not exist, with
// a website that says where each bus is and when the next ones come to a stop.
// The first part is what the file of a real one looks like: copy it. The test
// goes through the steps of the guide and looks at every place where the
// operator must show up.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ---- valldor.go ----

const (
	valldorAgencyID    = "valldor"
	valldorSourceName  = "valldor_unofficial"
	valldorAttribution = "Bus de Valldor · Posicions i previsions del seu web (font no oficial)"
	valldorEvery       = 20 * time.Second // its buses move no faster on its own map
	valldorBusMaxAge   = 2 * time.Minute
	srcValldor         = "valldor" // silentsource.go
)

var (
	valldorOperator = operatorInfo{
		ID: valldorAgencyID, Name: "Bus de Valldor", ShortName: "Valldor", Mode: "bus", Tier: "timetable", Method: "timetable",
		Source: "Recorreguts i horaris oficials GTFS; posició GPS i previsions del web de l'operador (font no oficial).",
	}
	valldorLive   atomic.Pointer[valldorClient]
	valldorSource = webSource{"valldor:bus.valldor.example", upstreamBackoffConfig{Base: 30 * time.Second, Min: 15 * time.Second, Max: 10 * time.Minute}, 1 << 20}
)

type valldorBus struct {
	Bus  string  `json:"bus"`
	Line string  `json:"line"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

type valldorFleet struct {
	at    time.Time
	buses []valldorBus
}

type valldorBoard struct {
	at   time.Time
	mins map[string][]int // by line
}

func (b valldorBoard) when() time.Time { return b.at }

type valldorClient struct {
	baseURL string
	http    *http.Client
	fleet   atomic.Pointer[valldorFleet]
	boards  *answers[valldorBoard]
	fails   pollFailures
	said    sameAnswers
}

func newValldorClient(baseURL string, client *http.Client) *valldorClient {
	return &valldorClient{baseURL: baseURL, http: client, boards: newAnswers[valldorBoard](20*time.Second, 256),
		said: sameAnswers{need: 2, age: samePlaceAge}}
}

func (c *valldorClient) ask(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	body, err := valldorSource.ask(c.http, req)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, into)
}

// poll asks where the buses are. What cannot be true counts as no answer.
func (c *valldorClient) poll(ctx context.Context, now time.Time) error {
	var buses []valldorBus
	if err := c.ask(ctx, "/buses", &buses); err != nil {
		return err
	}
	buses = slices.DeleteFunc(buses, func(b valldorBus) bool { return b.Bus == "" || noPosition(b.Lat, b.Lon) })
	at := make([]LatLon, len(buses))
	for i, b := range buses {
		at[i] = LatLon{b.Lat, b.Lon}
	}
	if allAtOnePoint(at, now) {
		return errOnePlace
	}
	said := ""
	if len(buses) > 0 {
		said = fmt.Sprint(buses)
	}
	if c.said.repeats("buses", said, now) {
		return errSameAnswer
	}
	c.fleet.Store(&valldorFleet{now, buses})
	return nil
}

func (c *valldorClient) step(ctx context.Context) time.Duration {
	now := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := c.poll(ctx, now)
	c.fails.note(ctx, "[Valldor]", err)
	sourcesHealth.note(ctx, srcValldor, err, now)
	if err != nil {
		return min(valldorEvery<<min(int(c.fails), 6), 10*time.Minute)
	}
	fixes := make([]busFix, 0, len(c.fleet.Load().buses))
	for _, b := range c.fleet.Load().buses {
		fixes = append(fixes, busFix{agencyID: valldorAgencyID, line: b.Line, vehicle: b.Bus, lat: b.Lat, lon: b.Lon, at: now.Unix(), dir: -1})
	}
	followBuses(ctx, fixes) // speeds, trips and delays, from its GPS
	return valldorEvery
}

func startValldorPoller() (stop func()) {
	if os.Getenv("ARRIBO_VALLDOR") != "1" {
		return func() {}
	}
	c := newValldorClient("https://bus.valldor.example", nodeRequestClient("bus.valldor.example", srcDataDir(), 12*time.Second))
	valldorLive.Store(c)
	log.Printf("[Valldor] following its buses (ARRIBO_VALLDOR=1, font no oficial)")
	return runPoller("Valldor", 15*time.Second, c.step, func() { valldorLive.CompareAndSwap(c, nil) })
}

// valldorBuses are those of a line, or of all with "".
func valldorBuses(line, direction string, now time.Time) []feedBus {
	c := valldorLive.Load()
	if c == nil {
		return nil
	}
	f := c.fleet.Load()
	if f == nil || now.Sub(f.at) > valldorBusMaxAge {
		return nil
	}
	var out []feedBus
	for _, b := range f.buses {
		if (line == "" || b.Line == line) && onDirection(-1, direction) {
			out = append(out, feedBus{
				agencyID: valldorAgencyID, agencyName: valldorOperator.Name, id: b.Bus, number: b.Bus, line: b.Line, dir: -1,
				lat: b.Lat, lon: b.Lon, at: f.at, seen: f.at, unofficial: true,
				source: valldorSourceName, attribution: valldorAttribution, color: "#7a1f5c",
			})
		}
	}
	return out
}

// valldorStop is a stop's board: when the next buses come, then the timetable.
func valldorStop(ctx context.Context, l busLine, stop rtLineStop) *Obj {
	c := valldorLive.Load()
	if c == nil {
		return nil
	}
	b, ok := c.boards.get(ctx, stop.ID, l.now, func() (valldorBoard, time.Duration, bool) {
		got := valldorBoard{at: l.now}
		err := c.ask(ctx, "/stop/"+url.PathEscape(stop.ID), &got.mins)
		sourcesHealth.note(ctx, srcValldor, err, l.now)
		return got, 15 * time.Second, err == nil
	})
	if !ok {
		return nil
	}
	var expected []time.Time
	for _, mins := range b.mins[l.code] {
		if mins >= 0 && mins <= 90 {
			expected = append(expected, b.at.Add(time.Duration(mins)*time.Minute))
		}
	}
	return forecastBoard(ctx, valldorAgencyID, l.code, l.direction, stop, expected, valldorSourceName, valldorAttribution, l.now)
}

// valldorFeed is its row in busfeeds.go.
var valldorFeed = busFeed{
	id: "valldor", name: "Bus de Valldor GPS",
	start: startValldorPoller, on: func() bool { return valldorLive.Load() != nil },
	follows: allLines(isAgency(valldorAgencyID)), whole: isAgency(valldorAgencyID), health: srcValldor,
	line: func(l busLine) ([]any, int, string, bool) {
		if l.info.ID != valldorAgencyID || valldorLive.Load() == nil {
			return nil, 0, "", false
		}
		return feedBusesJSON(valldorBuses(l.code, l.direction, l.now), l.op, nil, l.now), 0, valldorSourceName, true
	},
	board: valldorStop,
	all: func(now time.Time, box *trainBox) []any {
		return feedBusesJSON(valldorBuses("", "both", now), catalogOp(valldorAgencyID), box, now)
	},
	count: func(now time.Time) feedVehicleCounts {
		n := len(valldorBuses("", "both", now))
		return feedVehicleCounts{Total: n, LiveGps: n}
	},
}

// ---- the test ----

func TestAddAnOperator(t *testing.T) {
	// 1. Its timetable (a real one is a row of cataloniaUrbanSources).
	const line, stopID = "V1", "VAL_1"
	registerSyntheticBusTimetable(t, valldorAgencyID, []syntheticGTFSTrip{
		{line, 0, "Estació", stopID, "08:40:00"}, {line, 0, "Estació", stopID, "09:10:00"},
	})
	stop := rtLineStop{ID: stopID, Name: "Plaça Major", Lat: 41.600, Lon: 1.500}
	saveAndRestoreCatalogAgencies(t, valldorAgencyID)
	storeRTCatalog(valldorAgencyID, &rtCatalogOp{
		Lines: []rtRoute{{Code: line, Name: "Plaça Major - Estació", Color: "#7a1f5c"}},
		Profiles: map[string]*rtLineProfile{line: {Directions: []rtLineDirection{{
			DirectionID: 0, Headsign: "Estació", Stops: []*rtLineStop{&stop, {ID: "SYNTH_END", Name: "Estació", Lat: 41.610, Lon: 1.510}},
		}}}},
	})

	// 2. Its website, 3. its row.
	site := map[string]string{
		"/buses":        `[{"bus":"7","line":"V1","lat":41.604,"lon":1.504},{"bus":"8","line":"V1","lat":0,"lon":0}]`,
		"/stop/VAL_1":   `{"V1":[12]}`,
		"/stop/UNKNOWN": `<html>`,
	}
	var asked []string
	c := newValldorClient("https://bus.valldor.example", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Path)
		body, ok := site[r.URL.Path]
		if !ok {
			return nil, errors.New("connection refused")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	rows, health := busFeeds, sourcesHealth
	t.Cleanup(func() {
		busFeeds, sourcesHealth = rows, health
		valldorLive.Store(nil)
		upstreamGuard.reset(valldorSource.key)
	})
	busFeeds = append(slices.Clone(rows), valldorFeed)
	sourcesHealth = newSourceHealth()

	t.Setenv("ARRIBO_VALLDOR", "")
	if valldorFeed.start()(); valldorFeed.on() || followedWhole(valldorAgencyID) {
		t.Error("it is followed without its setting")
	}
	valldorLive.Store(c)
	if !followedWhole(valldorAgencyID) {
		t.Error("the reports do not know that it is followed")
	}

	// 4. Every place it must be seen in.
	now := time.Now()
	if wait := c.step(t.Context()); wait != valldorEvery || !slices.Equal(asked, []string{"/buses"}) {
		t.Fatalf("a poll asked %v and waits %s", asked, wait)
	}
	srv := &Server{w: newWorld("test-add-operator")}
	mapOf := func(at time.Time) (buses []*Obj) {
		for _, b := range followedVehicles(at, nil) {
			if o := b.(*Obj); o.Str("agencyId") == valldorAgencyID {
				buses = append(buses, o)
			}
		}
		return buses
	}
	seen := mapOf(now)
	if len(seen) != 1 || seen[0].Str("lineId") != "valldor:V1" || !truthy(seen[0].Get("isRealTime")) || !truthy(seen[0].Get("unofficial")) || seen[0].Str("attribution") != valldorAttribution {
		t.Fatalf("the map shows %s", toJSON(seen))
	}
	details := func(at time.Time) *Obj {
		return railLineDetails(valldorOperator, catalogOp(valldorAgencyID), line, "0", nil, at)
	}
	d := details(now)
	if rail := d.ObjAt("railData"); len(d.Arr("activeBuses")) != 0 && rail.Str("source") != valldorSourceName || truthy(rail.Get("positionsEstimated")) || rail.Has("feedDown") {
		t.Errorf("the line's page says %s", toJSON(rail))
	}
	if d := railLineDetails(valldorOperator, catalogOp(valldorAgencyID), line, "both", nil, now); len(d.Arr("activeBuses")) != 1 {
		t.Errorf("the line's page shows %s", toJSON(d.Get("activeBuses")))
	}
	l := busLine{info: valldorOperator, op: catalogOp(valldorAgencyID), code: line, direction: "0", now: now}
	board := onDemandBoard(l, stop)(t.Context())
	if deps := board.Arr("departures"); len(deps) == 0 || !truthy(deps[0].(*Obj).Get("isRealTime")) || deps[0].(*Obj).Num("minutesAway") != 12 || board.Str("attribution") != valldorAttribution {
		t.Errorf("the stop's board: %s", toJSON(board))
	}
	if onDemandBoard(l, stop)(t.Context()); len(asked) != 2 {
		t.Errorf("a second visitor within 20 s asks again: %v", asked)
	}
	if list := string(toJSON(srv.mcpBuildCataloniaFeedsStatusAt(now))); !strings.Contains(list, `{"id":"valldor","name":"Bus de Valldor GPS","enabled":true,"totalVehicles":1,"liveGps":1,"estimated":0}`) {
		t.Errorf("/mcp does not list it: %s", list)
	}

	// 5. And when its website fails: no old position, no "no buses", and the
	// timetable at the stops.
	clear(site)
	asked = nil
	for range 3 {
		sourcesHealth.note(t.Context(), srcValldor, errors.New("connection refused"), now.Add(silentAfter+time.Minute))
	}
	if wait := c.step(t.Context()); wait <= valldorEvery {
		t.Errorf("after a failure it asks again in %s", wait)
	}
	later := now.Add(silentAfter + time.Minute)
	if got := mapOf(later); len(got) != 0 {
		t.Errorf("buses of %s ago are on the map: %s", later.Sub(now), toJSON(got))
	}
	if d := details(later); !truthy(d.ObjAt("railData").Get("feedDown")) {
		t.Errorf("the line's page does not say that its source fails: %s", toJSON(d.Get("railData")))
	}
	l.now = later
	if board := onDemandBoard(l, stop)(t.Context()); board != nil {
		t.Errorf("the stop's board without an answer: %s", toJSON(board))
	}
	empty := O("departures", []any{})
	if noteSilent(empty, valldorAgencyID, line, later); !truthy(empty.Get("sourceDown")) {
		t.Error("an empty board does not say why")
	}
}
