package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type wishItin struct {
	DepartAt, ArrivalAt string
	Linked              bool
	Legs                []struct {
		AgencyID, TripID, LineCode string
		StepFree                   *struct{ From, To, Vehicle string }
	}
}

type wishPlan struct {
	ArriveBy, Message string
	TooLate, Success  bool
	Itineraries       []wishItin
}

func (p wishPlan) trips() (out []string) {
	for _, it := range p.Itineraries {
		s := ""
		for _, l := range it.Legs {
			if l.AgencyID == mataroAgency.ID {
				l.TripID = "city"
			}
			s += " " + l.TripID
		}
		out = append(out, s[1:])
	}
	return out
}

// wishAsk answers /api/plan with trains and a bus from Mataró to Sants on a Monday, the
// trains at :00, :15, :30 and :45 from 12:00 to 15:45 and the bus at 12:25.
func wishAsk(t *testing.T, edit func(feeds map[string]map[string]string)) func(query string) (int, wishPlan) {
	t.Helper()
	prevRoot := appRoot
	t.Cleanup(func() { appRoot = prevRoot })
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	appRoot = root
	ensurePlannerTestSchedules(t)
	noon, err := requestedInstant("2026-06-15", "12:00", 0)
	if err != nil {
		t.Fatal(err)
	}
	at := func(min int64) int64 { return int64(noon)/1000 + min*60 }
	var rides []railLeg
	for i := range int64(16) {
		rides = append(rides, railLeg{Agency: "renfe_rodalies", Trip: fmt.Sprint("train", i), Line: "R1", BoardStop: "MAT", AlightStop: "SANTS",
			BoardLat: 41.5333852, BoardLon: 2.44553025, AlightLat: 41.3790, AlightLon: 2.1400, Board: at(15 * i), Alight: at(15*i + 45)})
	}
	rides = append(rides, railLeg{Agency: "gencat_bus", Trip: "bus", Line: "BUS", BoardStop: "B", AlightStop: "S", BoardLat: 41.5336, BoardLon: 2.4457,
		AlightLat: 41.3790, AlightLon: 2.1402, Board: at(25), Alight: at(90)})
	feeds := feedsOfRides(rides)
	if edit != nil {
		edit(feeds)
	}
	k, _ := setupMultiAgencyRailPlanEnv(t, feeds)
	w := newWorld("wish")
	s := &Server{w: w, router: newTransitRouter(w.tracker), registry: newTrackerRegistry(w.tracker),
		historyQueryFn: func(ctx context.Context, op string, args any, _ float64) (any, error) {
			if op != "planRail" {
				return nil, nil
			}
			return k.railPlanOp(ctx, args.(*Obj))
		}}
	return func(query string) (int, wishPlan) {
		res := runHandlerReq(t, s, "GET", "/api/plan?"+query, nil, s.hPlan)
		var got wishPlan
		if err := json.Unmarshal(res.body, &got); err != nil {
			t.Fatal(err)
		}
		return res.status, got
	}
}

const wishTrip = "from=Mataro&fromLat=41.5334&fromLon=2.4456&to=Sants&toLat=41.3790&toLon=2.1401"

func TestPlanToArriveByATime(t *testing.T) {
	ask := wishAsk(t, nil)
	status, got := ask(wishTrip + "&arrivalDate=2026-06-15&arrivalTime=14:05")
	// The one at 13:15 arrives at 14:00.
	if trips := got.trips(); status != http.StatusOK || len(trips) == 0 || trips[0] != "train5" {
		t.Fatalf("%d %v", status, trips)
	}
	if by, _ := parseDateJS(got.ArriveBy); by == 0 || got.TooLate {
		t.Fatalf("the answer says nothing of the hour asked: %+v", got)
	}
	for _, it := range got.Itineraries {
		if arrive, _ := parseDateJS(it.ArrivalAt); it.ArrivalAt == "" || arrive > jsTime(t, "2026-06-15T14:05:00+02:00") {
			t.Fatalf("arrives at %s", it.ArrivalAt)
		}
	}
	// Two stops of Mataró's buses: its own planner only knows when to leave.
	status, got = ask("from=Roca+Blanca&fromLat=41.5449&fromLon=2.42533&to=Parc+Central&toLat=41.5423&toLon=2.4390&arrivalDate=2026-06-15&arrivalTime=14:05")
	if trips := got.trips(); status != http.StatusOK || len(trips) == 0 || trips[0] != "city" {
		t.Fatalf("inside Mataró: %d %v", status, trips)
	}
	for _, query := range []string{"&arrivalDate=2026-06-15", "&arrivalDate=2026-06-15&arrivalTime=14:05&departureTime=12:00", "&arrivalTime=25:00",
		"&without=../x", "&without=" + strings.Repeat("a,", 600) + "a", "&stepFree=maybe"} {
		if status, _ := ask(wishTrip + query); status != http.StatusBadRequest {
			t.Errorf("%.40s: %d", query, status)
		}
	}
}

// What the page is told when there is no answer.
func TestPlanSaysWhyThereIsNothing(t *testing.T) {
	ask := wishAsk(t, nil)
	near := "from=A&fromLat=41.3790&fromLon=2.1401&to=B&toLat=41.3800&toLon=2.1410"
	status, got := ask(near + "&departureDate=2026-06-15&departureTime=11:50")
	if status != http.StatusOK || !got.Success || got.Message != railNearText || len(got.Itineraries) != 0 {
		t.Errorf("near: %d %+v", status, got)
	}
	w := newWorld("wish")
	s := &Server{w: w, router: newTransitRouter(w.tracker), registry: newTrackerRegistry(w.tracker),
		historyQueryFn: func(context.Context, string, any, float64) (any, error) { return nil, errors.New("late") }}
	res := runHandlerReq(t, s, "GET", "/api/plan?"+wishTrip+"&arrivalDate=2026-06-15&arrivalTime=14:05", nil, s.hPlan)
	if res.status != http.StatusServiceUnavailable || !strings.Contains(string(res.body), railFailedText) {
		t.Errorf("no answer of the search: %d %s", res.status, res.body)
	}
}

func jsTime(t *testing.T, s string) int64 {
	t.Helper()
	at, ok := parseDateJS(s)
	if !ok {
		t.Fatal(s)
	}
	return at
}

func TestPlanLeavesOutWhatOneDoesNotWant(t *testing.T) {
	ask := wishAsk(t, nil)
	const at = "&departureDate=2026-06-15&departureTime=11:50"
	for without, want := range map[string]string{"": "train0", "bus": "train0", "gencat_bus": "train0", "train": "bus", "renfe_rodalies": "bus", "train,metro": "bus", "nobody": "train0", "train,bus": ""} {
		query := wishTrip + at
		if without != "" {
			query += "&without=" + without
		}
		status, got := ask(query)
		first := ""
		if trips := got.trips(); len(trips) > 0 {
			first = trips[0]
		}
		if status != http.StatusOK || first != want {
			t.Errorf("without %q: %d, %q first, want %q", without, status, first, want)
		}
		if without == "" {
			continue
		}
		for _, trip := range got.trips() {
			if without != "nobody" && strings.HasPrefix(trip, strings.NewReplacer("gencat_", "", "renfe_rodalies", "train", ",metro", "").Replace(without)) {
				t.Errorf("without %q there is %s", without, trip)
			}
		}
	}
}

func TestPlanWithoutSteps(t *testing.T) {
	const at = "&departureDate=2026-06-15&departureTime=11:50"
	// The first two trains have steps, the third does not say.
	ask := wishAsk(t, func(feeds map[string]map[string]string) {
		f := feeds["renfe_rodalies"]
		f["trips.txt"] = strings.Replace(f["trips.txt"], "direction_id\n", "direction_id,wheelchair_accessible\n", 1)
		f["trips.txt"] = strings.ReplaceAll(f["trips.txt"], ",0\n", ",0,1\n")
		for trip, say := range map[string]string{"train0": "2", "train1": "2", "train2": ""} {
			f["trips.txt"] = strings.Replace(f["trips.txt"], ","+trip+","+trip+",0,1\n", ","+trip+","+trip+",0,"+say+"\n", 1)
		}
		f["stops.txt"] = strings.Replace(f["stops.txt"], "parent_station\n", "parent_station,wheelchair_boarding\n", 1)
		f["stops.txt"] = strings.ReplaceAll(f["stops.txt"], ",0,\n", ",0,,1\n")
	})
	_, got := ask(wishTrip + at)
	if trips := got.trips(); !slices.Contains(trips, "train0") || got.Itineraries[0].Legs[0].StepFree != nil {
		t.Fatalf("not asked for: %v, %+v", trips, got.Itineraries[0].Legs[0].StepFree)
	}
	_, got = ask(wishTrip + at + "&stepFree=1")
	if trips := got.trips(); len(trips) < 2 || slices.Contains(trips, "train0") || slices.Contains(trips, "train1") {
		t.Fatalf("got %v", trips)
	}
	for _, it := range got.Itineraries {
		want := map[string]string{"bus": "unknown unknown unknown", "train2": "yes yes unknown", "train3": "yes yes yes"}[it.Legs[0].TripID]
		s := it.Legs[0].StepFree
		if s == nil || want != "" && want != s.From+" "+s.To+" "+s.Vehicle {
			t.Errorf("%s: %+v, want %s", it.Legs[0].TripID, s, want)
		}
	}
	// A station with steps is no way in.
	ask = wishAsk(t, func(feeds map[string]map[string]string) {
		f := feeds["renfe_rodalies"]
		f["stops.txt"] = strings.Replace(f["stops.txt"], "parent_station\n", "parent_station,wheelchair_boarding\n", 1)
		f["stops.txt"] = strings.Replace(f["stops.txt"], "MAT,MAT,41.5333852,2.44553025,0,\n", "MAT,MAT,41.5333852,2.44553025,0,,2\n", 1)
	})
	if _, got = ask(wishTrip + at + "&stepFree=1"); !slices.Equal(got.trips(), []string{"bus"}) {
		t.Fatalf("from a station with steps: %v", got.trips())
	}
}

func TestStopAccessFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	if err := os.WriteFile(path, []byte(`{"about":"","source":"","stops":{"tmb":{"yes":["1"],"partly":["2"],"no":["3"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := readStopAccess(path)
	if err != nil || m["tmb"]["1"].String() != "yes" || m["tmb"]["2"].String() != "partly" || m["tmb"]["3"].String() != "no" || m["tmb"]["4"].String() != "unknown" {
		t.Fatalf("%v %v", m, err)
	}
	real, err := readStopAccess(filepath.Join("..", "src", "data", "stop_access.json"))
	if err != nil || len(real["tmb"]) < 300 || len(real["fgc"]) < 100 {
		t.Fatalf("the file of the repository: %d operators, %v", len(real), err)
	}
}

// A change with stairs is not for who cannot take them, and a platform the file says
// nothing of is as its station.
func TestChangesWithStairs(t *testing.T) {
	net := packOne(t, "tmb", changeFeed(map[string]string{
		"pathways.txt": "pathway_id,from_stop_id,to_stop_id,pathway_mode,is_bidirectional,traversal_time\n1,A,B,2,1,100\n"}))
	n := net.ops[0]
	a, b, s := n.stops.byID["A"], n.stops.byID["B"], n.stops.byID["S"]
	if !net.stairs(a, b) || !net.stairs(b, a) || net.stairs(a, s) {
		t.Errorf("stairs: %v %v %v", net.stairs(a, b), net.stairs(b, a), net.stairs(a, s))
	}
	if net.climb(a) || !net.climb(b) || net.climb(s) {
		t.Errorf("steps: %v %v %v", net.climb(a), net.climb(b), net.climb(s))
	}
}

func TestLinesOfACompany(t *testing.T) {
	for name, want := range map[string]string{"Empresa Plana": "empresa_plana", "Sagalés": "sagales", "TRAM · Trambaix": "tram_trambaix",
		"Bus municipal de Vandellòs i l'Hospitalet de l'Infant": "bus_municipal_de_vandellos_i_l_hospitalet_de_l_infant", "ALSA (Alsina Graells)": "alsa_alsina_graells"} {
		if got := companySlug(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	old, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		rtCatalog.Delete(gencatBusAgencyID)
		if had {
			rtCatalog.Store(gencatBusAgencyID, old)
		}
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{Lines: []rtRoute{{Code: "H1", SubAgency: "HIFE"}, {Code: "T1", SubAgency: "TEISA"}, {Code: "H1", SubAgency: "TEISA"}}})
	if got := linesOfCompanies(gencatBusAgencyID, []string{"teisa"}); got["H1"] || !got["T1"] {
		t.Errorf("lines of TEISA: %v", got)
	}
}

// The trip of a link is in the answer though five better ones leave no room for it.
func TestPlanOpensTheTripOfALink(t *testing.T) {
	freezeTrackerClock(t, atNoon(t, "20260615").UnixMilli())
	ask := wishAsk(t, nil)
	const at = "&departureDate=2026-06-15&departureTime=11:50"
	const link = "&trip=rail%7Cgencat_bus:BUS:renumbered:B:S&tripAt=12:25"
	if _, got := ask(wishTrip + at); slices.Contains(got.trips(), "bus") {
		t.Fatalf("the slow bus is one of the best: %v", got.trips())
	}
	_, got := ask(wishTrip + at + link)
	if i := slices.Index(got.trips(), "bus"); i < 0 || !got.Itineraries[i].Linked || len(got.trips()) != 6 {
		t.Fatalf("not in %v", got.trips())
	}
	for _, it := range got.Itineraries {
		if it.Linked != (it.Legs[0].TripID == "bus") {
			t.Fatalf("%s: linked %v", it.Legs[0].TripID, it.Linked)
		}
	}
	// To arrive by an hour too, and a train among the first is only marked.
	if _, got = ask(wishTrip + "&arrivalDate=2026-06-15&arrivalTime=16:00" + link); !slices.Contains(got.trips(), "bus") {
		t.Fatalf("to arrive by: not in %v", got.trips())
	}
	if _, got = ask(wishTrip + at + "&trip=rail%7Crenfe_rodalies:R1:x:MAT:SANTS&tripAt=12:16"); len(got.Itineraries) != 5 || got.trips()[1] != "train1" || !got.Itineraries[1].Linked {
		t.Fatalf("a train: %v", got.trips())
	}
	for _, gone := range []string{"rail%7Cgencat_bus:BUS:1:B:S&tripAt=18:25", "rail%7Cgencat_bus:BUS:1:S:B&tripAt=12:25", "rail%7Cnobody:X:1:B:S&tripAt=12:25", "nonsense&tripAt=12:25"} {
		status, got := ask(wishTrip + at + "&trip=" + gone)
		if status != http.StatusOK || len(got.Itineraries) != 5 || slices.ContainsFunc(got.trips(), func(s string) bool { return s == "bus" }) {
			t.Fatalf("%s: %d %v", gone, status, got.trips())
		}
	}
	// The day before it does not run: tomorrow's is not the one of the link.
	once := wishAsk(t, func(feeds map[string]map[string]string) {
		c := feeds["gencat_bus"]
		c["calendar.txt"] = strings.Replace(c["calendar.txt"], "19700101,20401231", "20260615,20270615", 1)
	})
	for date, linked := range map[string]bool{"2026-06-14": false, "2026-06-15": true} {
		_, got = once(wishTrip + "&departureDate=" + date + "&departureTime=12:20" + link)
		if len(got.Itineraries) == 0 || linked != slices.ContainsFunc(got.Itineraries, func(it wishItin) bool { return it.Linked }) {
			t.Fatalf("on %s: %v", date, got.trips())
		}
	}
	if status, _ := ask(wishTrip + at + "&trip=x&tripAt=noon"); status != http.StatusBadRequest {
		t.Fatalf("a clock that is none: %d", status)
	}
}

func TestRidesOfID(t *testing.T) {
	for id, want := range map[string]string{
		"rail|gencat_bus:L1:7:A:B":                               "[[gencat_bus L1 7 A B]]",
		"rail|fgc:RL2:62|1f:LE1:PS1|renfe_rodalies:R1:5:1|2:7:8": "[[fgc RL2 62|1f LE1 PS1] [renfe_rodalies R1 5 1|2 7 8]]",
		"rail|girona:L1:a:b:c:S1:S2|tmb:L4:1.4:1.425:1.419":      "[[girona L1 a b c S1 S2] [tmb L4 1.4 1.425 1.419]]",
		"rail|gencat_bus:L1:7":                                   "[]", "direct|L1:7:A:B:C": "[]", "rail|": "[]",
	} {
		if got := fmt.Sprint(ridesOfID(id)); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
}
