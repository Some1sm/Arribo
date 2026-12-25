package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

var teisaTestFeed = map[string]string{
	"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n98,Transports Elèctrics Interurbans SA,https://www.teisa-bus.com,Europe/Madrid\n",
	"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
		"L001,98,L001,Girona - Olot per Banyoles,3,ffffff,000000\nL3,98,L3,Girona - Salt (per carrer Major),3,009661,ffffff\n" +
		"L008,98,L008,Lladó - Figueres,3,ffffff,000000\nRP1,98,RP1,Camprodon - Setcases,3,ffffff,000000\n",
	"stops.txt":          "stop_id,stop_code,stop_name,stop_lat,stop_lon\nA,A,Girona - Plaça Joan Brossa,41.981,2.823\nB,B,Salt - Espai Gironès,41.967,2.780\n",
	"calendar_dates.txt": "service_id,date,exception_type\nD,20261228,1\n",
	"trips.txt":          "route_id,service_id,trip_id,direction_id\nL001,D,T1,0\nL3,D,T2,0\nL008,D,T3,0\nRP1,D,T4,0\n",
	"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nT1,08:00:00,08:00:00,A,1\nT1,08:20:00,08:20:00,B,2\nT2,08:00:00,08:00:00,A,1\nT2,08:20:00,08:20:00,B,2\n" +
		"T3,08:00:00,08:00:00,A,1\nT3,08:20:00,08:20:00,B,2\nT4,08:00:00,08:00:00,A,1\nT4,08:20:00,08:20:00,B,2\n",
}

func TestTeisaSource(t *testing.T) {
	t.Setenv("ARRIBO_TEISA", "0")
	if _, ok := teisaSource(); ok {
		t.Error("on with ARRIBO_TEISA=0")
	}
	t.Setenv("ARRIBO_TEISA", "1")
	t.Setenv("NAP_API_KEY", "") // the company's own file needs no key
	src, ok := teisaSource()
	if !ok || !src.noHistory || src.vehicleURL != nil || src.tripURL != nil || src.alertURL == nil {
		t.Errorf("source = %+v, %v", src, ok)
	}
	if src.alertEvery < time.Hour {
		t.Errorf("its notices, written twice a day, are asked for every %v", src.alertEvery)
	}
}

func TestTeisaLinesAsShown(t *testing.T) {
	zip := t.TempDir() + "/t.zip"
	writeTestZip(t, zip, teisaTestFeed)
	out := t.TempDir() + "/teisa.db"
	if err := importGTFS(teisaAgencyID, zip, out, nil, ""); err != nil {
		t.Fatal(err)
	}
	tt, err := openRtTimetable(out)
	if err != nil {
		t.Fatal(err)
	}
	defer tt.db.Close()
	lines, err := tt.catalogRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]string{}
	for _, l := range lines {
		labelLine(teisaAgencyID, &l)
		shown[l.Code] = l.displayCode() + " " + l.Color
	}
	for code, want := range map[string]string{"L001": "e1 #7CBA07", "L3": "L3 #009661", "L008": "L008 " + teisaRed, "RP1": "R1 " + teisaRed} {
		if shown[code] != want {
			t.Errorf("%s is shown as %q, want %q", code, shown[code], want)
		}
	}
	op := &rtCatalogOp{Profiles: map[string]*rtLineProfile{"RP1": {}, "L3": {}, "L026": {}, "LA": {}}}
	markTeisaOnDemand(op)
	for code, want := range map[string]bool{"RP1": true, "L026": true, "L3": false, "LA": false} {
		if op.Profiles[code].IsOnDemandService != want {
			t.Errorf("%s on demand = %v", code, !want)
		}
	}
}

// Lines that several files have are listed from TEISA's, while it is there.
func TestTeisaCopiesAreListedOnce(t *testing.T) {
	road := [][2]float64{{42.10, 2.70}, {42.12, 2.72}, {42.14, 2.74}, {42.16, 2.76}, {42.18, 2.78}}
	other := lineThrough("L0326", road...)
	hidden := func(listed *dedicatedBusIndex, agency, code string) string {
		w, _ := busCatalogDuplicateSuperseder(agency, code, code, "TEISA", other, listed)
		return w
	}
	listed := newDedicatedBusIndex()
	if w := hidden(listed, gencatBusAgencyID, "L0326"); w != "" {
		t.Errorf("without TEISA's file its line is hidden by %q", w)
	}
	recordDedicatedBus(listed, teisaAgencyID, "L001", lineThrough("L001", road...))
	if w := hidden(listed, gencatBusAgencyID, "L0326"); w != teisaAgencyID {
		t.Errorf("the Generalitat's copy of L001 is hidden by %q", w)
	}
	if w := hidden(listed, gencatBusAgencyID, "L1696"); w != "" {
		t.Errorf("a line that TEISA's file has lost is hidden by %q", w)
	}
	// Its own lines give way only to Sagalés' Girona - Lleida: "L3" is a line in many towns.
	recordDedicatedBus(listed, sagalesAgencyID, "L-28", lineThrough("L-28", road...))
	recordDedicatedBus(listed, gironaAgencyID, "L3", lineThrough("L3", road...))
	for code, want := range map[string]string{"L028": sagalesAgencyID, "L3": ""} {
		if w, _ := busCatalogDuplicateSuperseder(teisaAgencyID, code, code, "", lineThrough(code, road...), listed); w != want {
			t.Errorf("teisa:%s is hidden by %q, want %q", code, w, want)
		}
	}
}

func TestTeisaNoticesNameItsLines(t *testing.T) {
	tt := openRailTestTimetableWith(t, teisaTestFeed)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(encodeTestAlertFeed("1354", "L3", "ca", "L3: parada anul·lada"))
	}))
	defer srv.Close()
	p := &rtPoller{src: rtSource{AgencyID: teisaAgencyID, alertURL: fixedURL(srv.URL)}, tt: tt}
	withTestRTTransport(t, srv.Client().Transport)
	if err := p.pollAlerts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := p.alerts.Load(); got == nil || len(*got) != 1 || !slices.Equal((*got)[0].Lines, []string{"L3"}) {
		t.Errorf("notices = %+v", got)
	}
}

// The names are those of both on 25 December 2026.
func TestTeisaStopsOnGironasWebsite(t *testing.T) {
	line := func(names ...string) (out []*rtLineStop) {
		for i, n := range names {
			out = append(out, &rtLineStop{ID: "P" + string(rune('a'+i)), Name: n})
		}
		return out
	}
	site := func(names ...string) (out []gironaAppBusStop) {
		for i, n := range names {
			out = append(out, gironaAppBusStop{Codi: string(rune('1' + i)), Name: n})
		}
		return out
	}
	for _, c := range []struct {
		what  string
		stops []*rtLineStop
		site  []gironaAppBusStop
		want  []string
	}{
		{"other names in the same order",
			line("Salt - Ajuntament (direcció Girona)", "Girona - Plaça del Barco (direcció Girona)", "Girona - Carrer Sant Sebastià (direcció Girona)", "Girona - Plaça Rodona (direcció Girona)"),
			site("C. Major - Ajuntament (Salt)", "C. Sta. Eugènia - C. Agudes", "C. Sta. Eugènia - C. Monar", "Pl. La Rodona"),
			[]string{"1", "2", "3", "4"}},
		{"stops that TEISA's list does not have",
			line("Salt - Espai Gironès", "Salt - Pavelló (direcció Girona)", "Girona - Plaça Joan Brossa"),
			site("Espai Gironès (Salt)", "Torremirona 1 - Bar (Salt)", "Pavelló de Salt (Salt)", "Pl. de Joan Brossa"),
			[]string{"1", "3", "4"}},
		{"another way between two known stops, and two stops of one street",
			line("Girona - c. Carme / c. Vista Alegre (direcció centre)", "Girona - Gran Via de Jaume I (direcció Sarrià)", "Girona - Sant Ponç (direcció Sarrià)", "Sarrià de Ter - Ajuntament (direcció Sant Julià)"),
			site("C. Carme - Vista Alegre", "Gran Via Jaume I - Generalitat", "Gran Via Jaume I - C. Nou", "C. Palamós, 1", "Ajuntament (Sarrià de Ter)"),
			[]string{"1", "", "", "5"}},
	} {
		if got := matchGironaStops(c.stops, c.site); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

// The pages its lines had with the Generalitat's codes lead to the new ones.
func TestTeisaPagesKeepTheirOldAddresses(t *testing.T) {
	road := [][2]float64{{42.10, 2.70}, {42.12, 2.72}, {42.14, 2.74}, {42.16, 2.76}, {42.18, 2.78}}
	away := [][2]float64{{41.10, 1.20}, {41.12, 1.22}, {41.14, 1.24}, {41.16, 1.26}}
	op := func(lines map[string]*rtLineProfile, routes ...rtRoute) *rtCatalogOp {
		return &rtCatalogOp{Lines: routes, Profiles: lines}
	}
	ops := []operatorInfo{teisaOperator, gencatBusOperator}
	x := buildPageIndex(ops, []*rtCatalogOp{
		op(map[string]*rtLineProfile{"L001": lineThrough("L001", road...)}, rtRoute{Code: "L001", DisplayCode: "e1", Name: "Girona - Olot per Banyoles"}),
		op(map[string]*rtLineProfile{"L0326": lineThrough("L0326", road...), "0102": lineThrough("0102", away...)},
			rtRoute{Code: "L0326", DisplayCode: "e1", Name: "Olot - Girona"}, rtRoute{Code: "0102", DisplayCode: "e1", Name: "Tarragona - El Vendrell"}),
	}, nil, newTownMap(nil))
	if got := x.lineMoved("interurba/e1-olot-girona"); got != "teisa/e1" {
		t.Errorf("the old address leads to %q", got)
	}
	if l := x.byRef["gencat_bus:l0326"]; l == nil || l.Slug != "teisa/e1" {
		t.Errorf("the old reference is of %+v", l)
	}
	if l := x.bySlug["interurba/e1-tarragona-el-vendrell"]; l == nil || len(x.lines) != 2 {
		t.Errorf("the other e1 has another address: %d lines", len(x.lines))
	}
}
