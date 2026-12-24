package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sampleNotices are notices as the operators published them on 23 December 2026.
func sampleNotices(t *testing.T) []railAlert {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "notices_20261223.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		ID, AgencyID, Header, Description, URL string
		Lines                                  []string
		Stops                                  []railAlertStop
		ActivePeriods                          []struct{ Start, End int64 }
	}
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatal(err)
	}
	var out []railAlert
	for _, x := range list {
		a := railAlert{ID: x.ID, AgencyID: x.AgencyID, Header: x.Header, Description: x.Description, URL: x.URL, Lines: x.Lines, Stops: x.Stops}
		for _, p := range x.ActivePeriods {
			a.Periods = append(a.Periods, TimeRange{Start: uint64(p.Start / 1000), End: uint64(p.End / 1000)})
		}
		out = append(out, a)
	}
	return out
}

// useNotices puts them in the pollers of their operators.
func useNotices(t *testing.T, list ...railAlert) {
	t.Helper()
	oldPollers, oldMov := rtLivePollers.Load(), movAlertsLive.Load()
	t.Cleanup(func() {
		rtLivePollers.Store(oldPollers)
		movAlertsLive.Store(oldMov)
	})
	by := map[string][]railAlert{}
	for _, a := range list {
		by[a.AgencyID] = append(by[a.AgencyID], a)
	}
	movAlertsLive.Store(nil)
	var ps []*rtPoller
	for agency, l := range by {
		if agency == movAgencyID {
			movAlertsLive.Store(&l)
			continue
		}
		p := &rtPoller{src: rtSource{AgencyID: agency}}
		p.alerts.Store(&l)
		ps = append(ps, p)
	}
	rtLivePollers.Store(&ps)
}

func TestNoticesOfTheseDaysAreRead(t *testing.T) {
	kinds, over, ids := map[string]int{}, 0, map[string]noticeRead{}
	evening := time.Date(2026, 12, 23, 19, 0, 0, 0, madrid).Unix()
	finished := 0
	for _, a := range sampleNotices(t) {
		r := readNotice(&a)
		kinds[a.AgencyID+" "+r.kind]++
		ids[a.ID] = r
		if r.over {
			over++
		}
		if noticeIsOver(r, evening) {
			finished++
		}
		for _, id := range append(slices.Clone(r.closed), r.moved...) {
			if len(a.Stops) > 0 && !slices.ContainsFunc(a.Stops, func(s railAlertStop) bool { return s.ID == id }) {
				t.Errorf("%s: stop %q is not one of the notice's", a.ID, id)
			}
		}
	}
	// Three say that all is well; the trains of three have arrived by 19:00.
	if over != 3 || finished != 6 {
		t.Errorf("%d say it is over and %d are, want 3 and 6", over, finished)
	}
	for kind, want := range map[string]int{
		"renfe_rodalies " + noticeTrain: 3, "renfe_rodalies " + noticeSection: 3, "fgc " + noticeTransfer: 10,
		"moventis " + noticeReduced: 6, "moventis " + noticeMoved: 2, "moventis " + noticeClosed: 0,
	} {
		if kinds[kind] != want {
			t.Errorf("%s: %d, want %d", kind, kinds[kind], want)
		}
	}
	r13 := ""
	for _, a := range sampleNotices(t) {
		if slices.Contains(a.Lines, "R13") && len(ids[a.ID].sections) > 0 {
			r13 = fmt.Sprint(ids[a.ID].sections, ids[a.ID].open)
		}
	}
	if want := "[[sant vicenc de calders el prat] [lleida pirineus la plana picamoixons]] [[lleida pirineus les borges blanques] [la plana picamoixons sant vicenc de calders]]"; r13 != want {
		t.Errorf("R13 = %s, want %s", r13, want)
	}
}

func TestWhatANoticeSaysForCertain(t *testing.T) {
	a, b := railAlertStop{"0001", "Pl Major"}, railAlertStop{"0002", "Av del Nord"}
	for _, c := range []struct {
		name, header, text string
		stops              []railAlertStop
		want               string
	}{
		{"service is back", "", "Circulació normalitzada a la línia R1.", nil, "over"},
		{"back, but with delays", "", "Circulación restablecida entre Ripoll y Puigcerdà. Se mantienen demoras de 20 minutos.", nil, ""},
		{"it will be back", "", "La circulació quedarà restablerta dilluns.", nil, ""},
		{"it comes back bit by bit", "", "Circulació restablerta gradualment.", nil, ""},
		{"it is not back yet", "", "Encara no s'ha restablert la circulació entre Gavà i Sitges.", nil, ""},

		{"a bus instead", "", "Servei alternatiu per carretera entre Gavà i Sitges.", nil, "section [[gava sitges]]"},
		{"no trains", "", "Circulación interrumpida entre Ripoll y Ribes de Freser.", nil, "section [[ripoll ribes de freser]]"},
		{"back here, closed there", "", "Circulació restablerta entre Gavà i Sitges. Continua interrompuda la circulació entre Sitges i Cubelles.", nil, ""},
		{"back, and still cut", "", "Circulación restablecida en la línea R2. Sigue cortada la vía entre Sitges y Cubelles.", nil, ""},
		{"back, but not all stops", "", "Servicio restablecido entre Gavà y Sitges. Los trenes de la R2 no efectúan parada en Cubelles.", nil, ""},
		{"the bus is over", "", "Finalizado el servicio alternativo por carretera entre Gavà y Sitges.", nil, ""},
		{"no bus any more", "", "Ja no hi ha servei alternatiu per carretera entre Gavà i Sitges.", nil, ""},
		{"from a day of next year", "", "A partir del 11 de gener de 2027, servei alternatiu per carretera entre Gavà i Sitges.", nil, "section [[gava sitges]] since 2027-01-11"},
		{"from a day without its year", "", "A partir del 11 de gener, servei alternatiu per carretera entre Gavà i Sitges.", nil, "section []"},
		{"two days", "", "Del 9 al 10 de gener. Servei alternatiu per carretera entre Gavà i Sitges.", nil, "section []"},
		{"one day", "", "El dia 26 de desembre, sense servei entre Gavà i Sitges.", nil, "section []"},
		{"this weekend", "", "Este sábado y domingo, servicio alternativo por carretera entre Gavà y Sitges.", nil, "section []"},
		{"only at weekends", "", "Els caps de setmana, servei alternatiu per carretera entre Gavà i Sitges.", nil, "section []"},
		{"only at night", "", "Servei alternatiu per carretera entre Gavà i Sitges a partir de les 22:00 h.", nil, "section []"},
		{"only some trains", "", "Alguns trens: servei alternatiu per carretera entre Gavà i Sitges.", nil, "section []"},
		{"which names is not clear", "", "Servei alternatiu per carretera entre Fabra i Puig i Gavà i Sitges.", nil, "section []"},
		{"a bus as well as the trains", "", "Servicio complementario por carretera entre La Garriga - Puigcerdà.", nil, ""},
		{"trains that run", "", "Circulación ferroviaria entre Lleida Pirineus y Manresa.", nil, ""},

		{"a closed stop", "Parada anul·lada provisionalment al carrer Major", "A partir de dilluns 21 de desembre de 2026 a les 7:00 i fins a nou avís, s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed 0001"},
		{"a street with a date for a name", "Parada anul·lada a la ronda 8 de març", "S'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed 0001"},
		{"closed from a day it does not say", "", "A partir de dilluns s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed "},
		{"closed one day", "", "El dissabte 26 de desembre s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed "},
		{"closed one day, with its year", "", "El dissabte 26 de desembre de 2026 s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed "},
		{"closed for two days", "", "A partir de dimarts 22 de desembre de 2026 des de les 07:00 hores i fins dimecres 23 de desembre de 2026 a les 21:00 hores, s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed 0001"},
		{"closed for some hours", "", "De 10 a 14 h s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed "},
		{"closed in two goes", "", "A partir del 7 de gener de 2027 s'anul·la la parada 0001 i a partir del 9 de gener de 2027 la 0002.", []railAlertStop{a, b}, "closed "},
		{"a lift", "", "Ascensor fuera de servicio en la parada Pl Major.", []railAlertStop{a}, ""},
		{"a lift of a station", "", "L'ascensor de l'estació està fora de servei.", []railAlertStop{a}, ""},
		{"a trip", "", "S'anul·la l'expedició de les 7:15 h de la parada Pl Major.", []railAlertStop{a}, ""},
		{"a stop that is back", "", "Es restableix la parada 0001 Pl Major que estava anul·lada.", []railAlertStop{a}, ""},
		{"a moved stop near a closed one", "Trasllat provisional de parada", "Es trasllada la parada Nord uns metres. La parada 0009 continua anul·lada.", []railAlertStop{a}, "moved "},
		{"and the one to use instead", "Parada anul·lada al carrer Major", "S'anul·la la parada 0001 Pl Major. Parada alternativa: 0002 Av del Nord.", []railAlertStop{a, b}, "closed 0001"},
		{"a moved stop", "Trasllat provisional de parada al carrer Major", "Es trasllada la parada 0001 Pl Major uns metres.", []railAlertStop{a}, "moved 0001"},
		{"closed on Saturdays", "Parades anul·lades al centre", "Tots els dissabtes s'anul·la la parada 0001 Pl Major.", []railAlertStop{a}, "closed "},
		{"a new stop", "Nova parada", "Entra en servei la parada 0001 Pl Major.", []railAlertStop{a}, ""},
		{"a diversion with its stops", "Desviament al carrer Major", "La línia no canvia de parades: 0001 Pl Major.", []railAlertStop{a}, "detour"},
		{"a stop named in the text", "SANT CUGAT. Trasllat de parada Av. Via Augusta (centre). De divendres a dijous.", "", nil, "moved av. via augusta (centre)"},
		{"a longer journey", "Millores horàries al servei", "La línia millora el seu interval.", nil, ""},
	} {
		r := readNotice(&railAlert{Header: c.header, Description: c.text, Stops: c.stops})
		got := r.kind
		switch r.kind {
		case noticeSection:
			got += " " + fmt.Sprint(r.sections)
			if r.since != 0 {
				got += " since " + time.Unix(r.since, 0).In(madrid).Format(time.DateOnly)
				for day, want := range map[int]bool{10: false, 11: true} {
					if in := r.inForce(&railAlert{}, time.Date(2027, 1, day, 12, 0, 0, 0, madrid).Unix()); in != want {
						t.Errorf("%s: in force on 1/%d is %v", c.name, day, in)
					}
				}
			}
		case noticeClosed:
			got += " " + strings.Join(r.closed, ",")
		case noticeMoved:
			got += " " + strings.Join(r.moved, ",")
		}
		if r.over {
			got = "over"
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLanguageOfANotice(t *testing.T) {
	for _, c := range [][3]string{
		{"es", "ca", "Circulació amb demores, a causa d'una incidència a la infraestructura entre Gavà i Castelldefels."},
		{"es", "es", "Circulación normalizada."},
		{"ca", "es", "Los trenes circulan con demoras por una incidencia."},
		{"ca", "ca", "Parada anul·lada"},
		{"en", "en", "Trains amb els dels"},
	} {
		if r := readNotice(&railAlert{Description: c[2], Lang: c[0]}); r.lang != c[1] {
			t.Errorf("%q said %s, read %s, want %s", c[2], c[0], r.lang, c[1])
		}
	}
}

func TestWhenANoticeIsOver(t *testing.T) {
	at := func(day, hour, min int) int64 { return time.Date(2026, 12, day, hour, min, 0, 0, madrid).Unix() }
	start := []TimeRange{{Start: uint64(at(23, 14, 50))}}
	for _, c := range []struct {
		name, text string
		until      int64
	}{
		{"a day", "Fins dimecres 23 de desembre de 2026 inclòs, la línia es desvia.", at(24, 0, 0)},
		{"an hour", "Fins dimecres 23 de desembre de 2026 a les 21:00 hores.", at(23, 21, 0)},
		{"a day of no year", "Fins al 23 de desembre.", 0},
		{"until further notice", "A partir del 20 de juny de 2020 i fins a nou avís.", 0},
		{"a train, its delay and half an hour", "Tren 18129 Barcelona-Est. de França 14:45 h- Tortosa 17:37 h, circula con una demora de 20 minutos.", at(23, 18, 27)},
		{"a train of tomorrow", "El tren 15010 Reus 12:36 h- Barcelona 14:24 h no circularà demà.", at(24, 14, 54)},
		{"a train of a day", "El tren 15010 Reus 12:36 h- Barcelona 14:24 h no circulará el día 29.", 0},
		{"a train of early tomorrow", "Tren 15010 Reus 05:36 h- Barcelona 07:24 h no circula.", at(24, 7, 54)},
		{"one end of two", "Tall fins al 20 de desembre de 2026. La parada 0001 Pl Major continuarà anul·lada fins que acabin les obres.", 0},
		{"a train past midnight", "Tren 18129 Barcelona 23:45 h- Tortosa 01:37 h, circula con una demora de 20 minutos.", at(24, 2, 27)},
	} {
		if r := readNotice(&railAlert{Description: c.text, Periods: start}); r.until != c.until {
			t.Errorf("%s: until %v, want %v", c.name, time.Unix(r.until, 0).In(madrid), time.Unix(c.until, 0).In(madrid))
		}
	}
}

func TestNoticeListHasEachTextOnceAndTodayFirst(t *testing.T) {
	useNotices(t, sampleNotices(t)...)
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, madrid)
	list := railAlertsJSON("", "", nil, now)
	seen, others := map[string]bool{}, false
	for _, x := range list {
		a := x.(*Obj)
		text := a.Str("header") + a.Str("description")
		if strings.Contains(text, "normalizada") || strings.HasPrefix(text, "nullTren ") {
			t.Errorf("a finished notice is listed: %s", text)
		}
		if key := a.Str("agencyId") + strings.TrimSuffix(a.Str("header"), ".") + a.Str("description"); seen[key] {
			t.Errorf("listed twice: %s", key)
		} else {
			seen[key] = true
		}
		if today := a.Get("today") == true; today && others {
			t.Errorf("%s is about today and is not first", text)
		} else {
			others = !today
		}
	}
	// 10 are FGC's connections, two of each of its texts.
	connections := listedKinds(list)[noticeTransfer]
	if connections != 4 || len(list) != 120 {
		t.Errorf("%d notices, %d of them connections", len(list), connections)
	}
}

func listedKinds(list []any) map[string]int {
	n := map[string]int{}
	for _, x := range list {
		n[jsString(x.(*Obj).Get("kind"))]++
	}
	return n
}

// closedLineEnv is a line of trains A-B-C-D, with a bus between B and C, and
// another line that goes the same way by road with its own stops.
func closedLineEnv(t *testing.T) *Worker {
	t.Helper()
	trips, times := []string{"route_id,service_id,trip_id,trip_headsign,direction_id,shape_id"}, []string{"trip_id,arrival_time,departure_time,stop_id,stop_sequence"}
	add := func(route, trip, shape string, hour int, stops string) {
		trips = append(trips, route+",S,"+trip+",End,0,"+shape)
		for i, s := range stops {
			at := fmt.Sprintf("%02d:%02d:00", hour, i*10)
			times = append(times, fmt.Sprintf("%s,%s,%s,%c,%d", trip, at, at, s, i+1))
		}
	}
	for h := 7; h < 11; h++ {
		add("T", fmt.Sprintf("train%d", h), "track", h, "ABCD")
		add("B", fmt.Sprintf("bus%d", h), "", h, "BC")
	}
	return setupRailPlanTestEnv(t, "renfe_rodalies", map[string]string{
		"agency.txt":     "agency_id,agency_name,agency_url,agency_timezone\nR,Renfe,https://x.example,Europe/Madrid\n",
		"routes.txt":     "route_id,agency_id,route_short_name,route_type\nT,R,R9,2\nB,R,R9,3\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nA,Alfa Nord,41.50,2.00\nB,Beta,41.60,2.00\nC,Gamma de Dalt,41.70,2.00\nD,Delta,41.80,2.00\n",
		"shapes.txt":     "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\ntrack,41.50,2.00,1\ntrack,41.60,2.00,2\ntrack,41.70,2.00,3\ntrack,41.80,2.00,4\n",
		"trips.txt":      strings.Join(trips, "\n") + "\n",
		"stop_times.txt": strings.Join(times, "\n") + "\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1,20261201,20270630\n",
	})
}

func TestPlannerMindsAClosedSectionAndStop(t *testing.T) {
	freezeTrackerClock(t, atNoon(t, "20261222").UnixMilli())
	loadHolidays("../src/data/holidays.json")
	k := closedLineEnv(t)
	section := railAlert{ID: "1", AgencyID: "renfe_rodalies", Lines: []string{"R9"}, URL: "https://x.example/n",
		Description: "Servicio alternativo por carretera entre Beta y Gamma."}
	stop := railAlert{ID: "2", AgencyID: "renfe_rodalies", Lines: []string{"R9"}, Header: "Parada anul·lada", Description: "S'anul·la la parada Delta.", Stops: []railAlertStop{{"D", "Delta"}}}
	moved := railAlert{ID: "3", AgencyID: "renfe_rodalies", Lines: []string{"R9"}, Header: "Trasllat de parada", Description: "Es trasllada la parada Delta.", Stops: []railAlertStop{{"D", "Delta"}}}
	with := func(a railAlert, change func(*railAlert)) railAlert { change(&a); return a }
	lats := map[string]float64{"A": 41.50, "B": 41.60, "C": 41.70, "D": 41.80}
	for _, c := range []struct {
		name, from, to string
		notices        []railAlert
		want           string // of each journey, in order: sure ones | to check
	}{
		{"no notice", "B", "C", nil, "bus rail"},
		{"the train goes through it, the bus does not", "B", "C", []railAlert{section}, "bus | section"},
		{"a longer ride through it", "A", "D", []railAlert{section}, "rail-bus-rail | section"},
		{"before it", "A", "B", []railAlert{section}, "rail"},
		{"after it", "C", "D", []railAlert{section}, "rail"},
		{"of another line", "A", "D", []railAlert{with(section, func(a *railAlert) { a.Lines = []string{"R8"} })}, "rail"},
		{"a station we do not know", "A", "D", []railAlert{with(section, func(a *railAlert) { a.Description = "Sin servicio entre Beta y Omega." })}, "rail"},
		{"trains run on part of it", "B", "C", []railAlert{with(section, func(a *railAlert) {
			a.Description = "Circulación ferroviaria entre Beta y Gamma. " + a.Description
		})}, "bus rail"},
		{"it is over that day", "A", "D", []railAlert{with(section, func(a *railAlert) { a.Description += " Hasta el 15 de diciembre de 2026." })}, "rail"},
		{"it has not begun", "A", "D", []railAlert{with(section, func(a *railAlert) { a.Periods = []TimeRange{{Start: uint64(atNoon(t, "20270110").Unix())}} })}, "rail"},
		{"a closed stop", "C", "D", []railAlert{stop}, "stopClosed"},
		{"a moved stop", "C", "D", []railAlert{moved}, "rail +moved"},
	} {
		useNotices(t, c.notices...)
		res, err := k.railPlanOp(t.Context(), O(
			"from", O("name", "from", "lat", lats[c.from], "lon", 2.0, "hasPoint", true, "explicitPoint", true),
			"to", O("name", "to", "lat", lats[c.to], "lon", 2.0, "hasPoint", true, "explicitPoint", true),
			"departUnix", float64(atNoon(t, "20261222").Add(-6*time.Hour).Unix()),
			"walkingSpeed", 80.0, "maxWalkingDistance", 500.0, "preference", "fastest"))
		if err != nil {
			t.Fatal(err)
		}
		plan := res.(*Obj)
		setAside(plan)
		marks := func(list []any) string {
			var out []string
			for _, x := range list {
				var rides []string
				for _, l := range x.(*Obj).Arr("legs") {
					leg, ride := l.(*Obj), "rail"
					if leg.Has("holiday") {
						ride = leg.Str("holiday")
						if n, _ := leg.Get("notice").(*Obj); n == nil || n.Str("kind") != ride {
							t.Errorf("%s: a ride without its notice: %s", c.name, toJSON(leg))
						}
					} else if leg.Get("replacementBus") == true {
						ride = "bus"
					}
					rides = append(rides, ride)
				}
				mark := strings.Join(rides, "-")
				for _, n := range x.(*Obj).Arr("notices") {
					mark += " +" + n.(*Obj).Str("kind")
				}
				if !slices.Contains(out, mark) {
					out = append(out, mark)
				}
			}
			slices.Sort(out)
			return strings.Join(out, " ")
		}
		got := marks(plan.Arr("itineraries"))
		if aside := marks(plan.Arr("toCheck")); aside != "" {
			got += " | " + aside
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestStopBoardSaysWhatTheNoticesSayOfTheStop(t *testing.T) {
	loadHolidays("../src/data/holidays.json")
	closedLineEnv(t)
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, madrid)
	notice := func(a railAlert) railAlert {
		a.ID, a.Lines = "1", []string{"R9"}
		a.AgencyID = firstNonEmpty(a.AgencyID, "renfe_rodalies")
		return a
	}
	board := func(agency, line, id, name string) string {
		b := O("departures", []any{O("tripId", "train9", "isRealTime", false), O("tripId", "bus9", "isRealTime", false)})
		addStopNotices(t.Context(), b, agency, line, id, name, now)
		out := ""
		for _, n := range b.Arr("stopNotices") {
			out += n.(*Obj).Str("kind") + " "
		}
		if h, _ := b.Get("holiday").(*Obj); h != nil {
			out += "trains:" + h.Str("kind") + " "
		}
		for _, d := range b.Arr("departures") {
			if d.(*Obj).Has("replacementBus") {
				out += d.(*Obj).Str("tripId")
			}
			if d.(*Obj).Has("mayNotRun") {
				out += "not:" + d.(*Obj).Str("tripId") + " "
			}
		}
		return out
	}
	stop := []railAlertStop{{"B", "Beta"}}
	for _, c := range []struct {
		name, stop string
		notice     railAlert
		want       string
	}{
		{"closed", "B", railAlert{Header: "Parada anul·lada", Stops: stop}, "closed bus9"},
		{"the next stop is", "C", railAlert{Header: "Parada anul·lada", Stops: stop}, "bus9"},
		{"closed on Sundays", "B", railAlert{Header: "Parada anul·lada els diumenges", Stops: stop}, "affected bus9"},
		{"moved", "B", railAlert{Header: "Trasllat de parada", Stops: stop}, "moved bus9"},
		{"a connection", "B", railAlert{Header: "Enllaç amb autobús", Stops: stop}, "bus9"},
		{"trains to a closed section", "B", railAlert{Description: "Sin servicio entre Beta y Gamma."}, "trains:section not:train9 bus9"},
		{"trains past a closed section", "C", railAlert{Description: "Sin servicio entre Beta y Gamma."}, "bus9"},
	} {
		useNotices(t, notice(c.notice))
		name := map[string]string{"B": "Beta", "C": "Gamma de Dalt"}[c.stop]
		if got := strings.TrimSpace(board("renfe_rodalies", "R9", c.stop, name)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Without another way at the stop, the note is of all of them.
	useNotices(t, notice(railAlert{Description: "Sin servicio entre Beta y Gamma."}))
	b := O("departures", []any{O("tripId", "train9", "isRealTime", false), O("tripId", "train10", "isRealTime", false)})
	addStopNotices(t.Context(), b, "renfe_rodalies", "R9", "B", "Beta", now)
	if h, _ := b.Get("holiday").(*Obj); h == nil || h.Has("some") || strings.Contains(string(toJSON(b)), "mayNotRun") {
		t.Errorf("all trains stop here: %s", toJSON(b))
	}
	// Moventis gives names: it can be the stop across the street.
	useNotices(t, railAlert{ID: "1", AgencyID: movAgencyID, Lines: []string{"C-30"}, Header: "CABRERA. Trasllat parada Av. del Mar, sentit Mataró."})
	for name, want := range map[string]string{"Avinguda del Mar": "affected", "Av. del Mar 2": ""} {
		if got := strings.TrimSpace(board("moventis_maresme", "C30", "9", name)); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
