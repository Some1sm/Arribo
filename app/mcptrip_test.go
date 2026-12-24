package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func callMCPTool(t *testing.T, s *Server, name, args string) (payload *Obj, isError bool, rpcError string) {
	t.Helper()
	rec := doMCPReq(t, s, "POST", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`, nil)
	v, err := parseJSON(rec.Body.Bytes())
	if err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %v", name, rec.Code, err)
	}
	if e := field(v, "error"); truthy(e) {
		return nil, true, jsString(field(e, "message"))
	}
	result := field(v, "result").(*Obj)
	text := jsString(field(result.Arr("content")[0], "text"))
	inner, err := parseJSON([]byte(text))
	if err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return inner.(*Obj), truthy(result.Get("isError")), ""
}

// newTripMCPServer has Mataró's own lines and stops, and no train timetables.
func newTripMCPServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("ARRIBO_MCP", "1")
	t.Setenv("ARRIBO_MCP_TOKEN", "")
	old := appRoot
	appRoot = ".."
	t.Cleanup(func() { appRoot = old })
	s := newTestMCPServer(t, func(string, any, float64) (any, error) { return nil, errors.New("no worker") })
	s.router = newTransitRouter(s.w.tracker)
	return s
}

func TestMCPPlanTrip(t *testing.T) {
	s := newTripMCPServer(t)
	out, isErr, msg := callMCPTool(t, s, "plan_trip", `{"from":"Parc Central","to":"Rodalies","departureDate":"2026-12-22","departureTime":"10:00"}`)
	if isErr {
		t.Fatalf("%s %s", msg, toJSON(out))
	}
	options := out.Arr("options")
	if len(options) == 0 || len(options) > mcpPlanOptions {
		t.Fatalf("options: %s", toJSON(out))
	}
	first := options[0].(*Obj)
	var ride *Obj
	for _, v := range first.Arr("steps") {
		if o := v.(*Obj); o.Get("type") == "ride" {
			ride = o
		}
	}
	if ride == nil || ride.Get("operator") != "Mataró Bus" || ride.Get("board") != "Parc Central" || ride.Get("live") != false || !strings.HasPrefix(jsString(ride.Get("line")), "L") {
		t.Errorf("ride: %s", toJSON(first))
	}
	link, err := url.Parse(jsString(first.Get("link")))
	if err != nil || link.Host != "example.com" || link.Path != "/plan" || link.RawQuery != "" {
		t.Fatalf("link %v %v", link, err)
	}
	about, _ := url.ParseQuery(link.EscapedFragment())
	if about.Get("from") != "Parc Central" || about.Get("to") != "Rodalies" || about.Get("departureTime") != "10:00" || about.Get("trip") == "" || about.Get("at") != ride.Get("boardAt") {
		t.Errorf("link: %v", about)
	}
}

func TestMCPPlanTripWishes(t *testing.T) {
	s := newTripMCPServer(t)
	var asked *Obj
	s.historyQueryFn = func(_ context.Context, op string, args any, _ float64) (any, error) {
		if op != "planRail" {
			return nil, errors.New("no worker")
		}
		asked = args.(*Obj)
		return nil, errors.New("no timetables")
	}
	catalog := &rtCatalogOp{AgencyID: gencatBusAgencyID, Lines: []rtRoute{{Code: "L0001", SubAgency: "Empresa Plana"}}}
	old, had := rtCatalog.Swap(gencatBusAgencyID, catalog)
	t.Cleanup(func() {
		if rtCatalog.Delete(gencatBusAgencyID); had {
			rtCatalog.Store(gencatBusAgencyID, old)
		}
	})
	_, isErr, msg := callMCPTool(t, s, "plan_trip", `{"from":"Parc Central","to":"Rodalies","arrivalDate":"2026-12-22","arrivalTime":"10:00","without":["Metro","Empresa Plana","Mataró Bus"],"stepFree":true}`)
	if msg != "" || asked == nil {
		t.Fatalf("%v %s, asked %v", isErr, msg, asked)
	}
	if asked.Get("arriveBy") != true || asked.Get("stepFree") != true || asked.Get("without") != "metro,empresa_plana,mataro" {
		t.Errorf("asked %s", toJSON(asked))
	}
}

// Each change has its own walk, and a link opens the trip on its day.
func TestMCPTripOptionChanges(t *testing.T) {
	stop := func(name string) *Obj { return O("name", name) }
	ride := func(line, from, boards, to, alights string) any {
		return O("agencyId", "renfe_rodalies", "lineCode", line, "lineId", "renfe_rodalies:"+line, "fromStop", stop(from), "toStop", stop(to),
			"boardAt", boards, "alightAt", alights, "stepFree", O("from", "yes", "to", "unknown", "vehicle", "partly"))
	}
	on := func(m, secs float64) any { return O("walk", O("distanceMeters", m, "durationSeconds", secs)) }
	it := O("id", "rail|x", "arrivalAt", "2026-12-23T10:00:00.000Z", "transferWalk", O("distanceMeters", 100.0, "durationSeconds", 90.0),
		"connections", []any{on(100, 90), on(400, 300)},
		"legs", []any{ride("R1", "A", "2026-12-23T08:00:00.000Z", "B", "2026-12-23T08:20:00.000Z"), ride("R2", "B2", "2026-12-23T08:30:00.000Z", "C", "2026-12-23T08:50:00.000Z"),
			ride("R3", "C2", "2026-12-23T09:00:00.000Z", "D", "2026-12-23T10:00:00.000Z")})
	o := mcpTripOption(it, url.Values{"from": {"A"}, "to": {"D"}}, "https://example.com")
	if o == nil {
		t.Fatal("no option")
	}
	var walks []float64
	for _, v := range o.Arr("steps") {
		if s := v.(*Obj); s.Get("type") == "walk" {
			walks = append(walks, s.Num("meters"))
		} else if s.ObjAt("stepFree").Get("boardStop") != "yes" || s.ObjAt("stepFree").Get("vehicle") != "partly" {
			t.Errorf("steps: %s", toJSON(s))
		}
	}
	it.Arr("legs")[1].(*Obj).Set("replacementBus", true)
	if o := toJSON(mcpTripOption(it, url.Values{}, "")); strings.Count(string(o), `"mode":"bus","line":"R2"`) != 1 || strings.Count(string(o), `"replacementBus":true`) != 1 {
		t.Errorf("replacement bus: %s", o)
	}
	if len(walks) != 2 || walks[0] != 100 || walks[1] != 400 {
		t.Errorf("walks %v", walks)
	}
	it.Arr("legs")[0].(*Obj).Set("delaySeconds", 1200.0) // nine by the timetable was twenty to
	late, _ := url.Parse(jsString(mcpTripOption(it, url.Values{}, "https://example.com").Get("link")))
	if on, _ := url.ParseQuery(late.EscapedFragment()); on.Get("departureTime") != "08:38" || on.Get("at") != "08:40" {
		t.Errorf("link of a late train %v", on)
	}
	link, _ := url.Parse(jsString(o.Get("link")))
	about, _ := url.ParseQuery(link.EscapedFragment())
	if about.Get("departureDate") != "2026-12-23" || about.Get("departureTime") != "08:58" || about.Get("at") != "09:00" {
		t.Errorf("link %v", about)
	}
}

func TestMCPTripArguments(t *testing.T) {
	s := newTripMCPServer(t)
	for _, c := range [][3]string{
		{"plan_trip", `{"to":"Rodalies"}`, "say from"},
		{"plan_trip", `{"from":"A"}`, "say to"},
		{"plan_trip", `{"from":"A","to":"B","toLat":41}`, "go together"},
		{"plan_trip", `{"fromLat":141,"fromLon":2,"to":"B"}`, "fromLat"},
		{"plan_trip", `{"from":"A","to":"B","preference":"cheap"}`, "preference"},
		{"plan_trip", `{"from":"A","to":"B","maxWalkingMeters":9}`, "maxWalkingMeters"},
		{"plan_trip", `{"from":"A","to":"B","home":1}`, "home"},
		{"plan_trip", `{"from":"A","to":"B","arrivalTime":"10:00","departureTime":"09:00"}`, "not both"},
		{"plan_trip", `{"from":"A","to":"B","arrivalDate":"2026-12-22"}`, "not both"},
		{"plan_trip", `{"from":"A","to":"B","without":"metro"}`, "list"},
		{"plan_trip", `{"from":"A","to":"B","without":["zeppelin"]}`, "unknown name"},
		{"plan_trip", `{"from":"A","to":"B","stepFree":"yes"}`, "true or false"},
		{"search_places", `{}`, "query"},
		{"get_nearby_stops", `{"lat":41.5}`, "together"},
		{"get_nearby_stops", `{}`, "required"},
		{"get_departures", `{"line":"1"}`, "required"},
		{"get_departures", `{"line":1,"stopId":"1011"}`, "line"},
	} {
		if _, _, msg := callMCPTool(t, s, c[0], c[1]); !strings.Contains(msg, c[2]) {
			t.Errorf("%s %s: %q, want %q in it", c[0], c[1], msg, c[2])
		}
	}
	if out, isErr, _ := callMCPTool(t, s, "plan_trip", `{"from":"A","to":"B","departureTime":"99:99"}`); !isErr {
		t.Errorf("a time that does not exist: %s", toJSON(out))
	}
	if out, isErr, _ := callMCPTool(t, s, "get_departures", `{"line":"999","stopId":"1"}`); !isErr {
		t.Errorf("a line that does not exist: %s", toJSON(out))
	}
}

func TestMCPStopsAndDepartures(t *testing.T) {
	s := newTripMCPServer(t)
	near, isErr, msg := callMCPTool(t, s, "get_nearby_stops", `{"lat":41.5447,"lon":2.44163,"radiusMeters":300}`)
	if isErr || len(near.Arr("stops")) == 0 {
		t.Fatalf("%s %s", msg, toJSON(near))
	}
	stop := near.Arr("stops")[0].(*Obj)
	if stop.Get("name") != "Parc Central" || len(stop.Arr("lines")) == 0 {
		t.Fatalf("nearest: %s", toJSON(stop))
	}
	found, isErr, _ := callMCPTool(t, s, "search_places", `{"query":"Parc Central"}`)
	if isErr || len(found.Arr("stops")) == 0 {
		t.Errorf("search: %s", toJSON(found))
	}
	board, isErr, _ := callMCPTool(t, s, "get_departures", `{"line":"`+jsString(field(stop.Arr("lines")[0], "line"))+`","stopId":"`+jsString(stop.Get("stopId"))+`"}`)
	if isErr || board.Get("stop") != "Parc Central" || !strings.Contains(jsString(board.Get("link")), "?stop=") {
		t.Errorf("departures: %s", toJSON(board))
	}
}

func TestStationNamed(t *testing.T) {
	old, had := rtCatalog.Load("renfe_rodalies")
	t.Cleanup(func() {
		rtCatalog.Delete("renfe_rodalies")
		if had {
			rtCatalog.Store("renfe_rodalies", old)
		}
	})
	rtCatalog.Store("renfe_rodalies", &rtCatalogOp{Profiles: map[string]*rtLineProfile{"R1": {Directions: []rtLineDirection{{Stops: []*rtLineStop{
		{ID: "79500", Name: "Mataró", Lat: 41.5333, Lon: 2.4455}, {ID: "71801", Name: "Barcelona-Sants", Lat: 41.3798, Lon: 2.141},
	}}}}}})
	for phrase, want := range map[string]string{
		"Rodalies de Mataró": "Mataró", "estació de Mataró": "Mataró", "Estación de tren de Mataró": "Mataró", "l'estació de Rodalies de Mataró": "Mataró",
		"Mataró station": "Mataró", "Mataro train station": "Mataró", "Renfe Barcelona Sants": "Barcelona-Sants", "Cercanías Mataró": "Mataró",
		"Mataró": "", "Rodalies": "", "Carrer de l'Estació 3, Mataró": "", "estació de Vic": "",
	} {
		got := ""
		if st := stationNamed(phrase); st != nil {
			got = st.Str("name")
		}
		if got != want {
			t.Errorf("%s: %q, want %q", phrase, got, want)
		}
	}
}
