package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAFailedMonbusRequestDoesNotRenewWhatWasSaid(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 6, 0, 0, madrid)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }))
	defer srv.Close()
	c := newMonbusClient(srv.URL, srv.Client(), make([]monbusStop, 2))
	said := now.Add(-5 * time.Minute)
	c.asked[0].at, c.asked[0].liveAt = said, said
	c.asked[1].at = now.Add(-time.Minute)
	c.step(context.Background(), now)
	if !c.asked[0].at.Equal(said) {
		t.Errorf("the answer of %v is said to be of %v", said, c.asked[0].at)
	}
	if i, wait := c.due(now); i == 0 && wait <= 0 {
		t.Error("the same stop is asked again at once")
	}
}

func TestReusNowIsAWord(t *testing.T) {
	for said, live := range map[string]bool{"PARADA FORA DE SERVEI": false, "Parada anul·lada": false, "Encara no disponible": false, "ara": true, "Arriba ara": true, "imminent": true} {
		if _, ok := parseReusETA([]byte(`{"timetoarrival":"` + said + `"}`)); ok != live {
			t.Errorf("%q: live %v, want %v", said, ok, live)
		}
	}
}

func TestFgcCountOfYesterdayIsNotTodays(t *testing.T) {
	h := http.Header{}
	h.Set("X-RateLimit-Limit", fmt.Sprint(fgcDayLimit))
	h.Set("X-RateLimit-Remaining", "10")
	midnight := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	b := &fgcBudget{}
	b.answered(fgcAccessBaseURL, 200, h, midnight.Add(time.Minute))
	if b.used != 0 {
		t.Errorf("one minute into the day: %d used", b.used)
	}
	b.answered(fgcAccessBaseURL, 200, h, midnight.Add(time.Hour))
	if b.used != fgcDayLimit-10 {
		t.Errorf("an hour into the day: %d used", b.used)
	}
}

func TestRubibusTriesAgainAfterAFailedPage(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	c := newRubibusClient(srv.URL, srv.Client())
	now := time.Now()
	c.refreshPortlet(context.Background(), "1", c.portlet, now)
	c.refreshPortlet(context.Background(), "1", c.portlet, now.Add(time.Minute))
	if calls != 1 {
		t.Fatalf("%d requests in a minute, want 1", calls)
	}
	upstreamGuard.recordSuccess("rubibus:" + rubibusHost)
	c.refreshPortlet(context.Background(), "1", c.portlet, now.Add(rubibusPortletRetry+time.Second))
	if calls != 2 {
		t.Errorf("no new try after %v", rubibusPortletRetry)
	}
}

// One bus, towards l'Avellaneda: it is announced only with that way's word.
func gironaOneBus(t *testing.T) *rtLineProfile {
	t.Setenv("ARRIBO_GIRONA", "1")
	t.Setenv("DATA_DIR", t.TempDir())
	resetGironaCachesForTest()
	t.Cleanup(resetGironaCachesForTest)
	anada := []gironaAppBusStop{{Codi: "15014", Name: "L'Avellaneda"}, {Codi: "15059", Name: "Tennis Palau"}, {Codi: "15099", Name: "Montjuïc"}}
	tornada := []gironaAppBusStop{{Codi: "15099", Name: "Montjuïc"}, {Codi: "15060", Name: "Tennis Palau"}, {Codi: "15014", Name: "L'Avellaneda"}}
	gironaCatalog.mu.Lock()
	gironaCatalog.loaded = true
	gironaCatalog.lines["1"] = &gironaAppBusLineCatalog{LineNum: "1", AnadaLabel: "Destinació Montjuïc", TornadaLabel: "Destinació Avellaneda", AnadaStops: anada, TornadaStops: tornada}
	gironaCatalog.mu.Unlock()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mins := map[string]string{"15099": "3", "15060": "6", "15014": "12"}[q.Get("codi")]
		if q.Get("dir") == "tornada" && mins != "" {
			fmt.Fprintf(w, `{"contingut":"<div>%s minuts</div>"}`, mins)
			return
		}
		fmt.Fprint(w, `{"contingut":"<span>(sense informació)</span>"}`)
	}))
	t.Cleanup(srv.Close)
	withTestRTTransport(t, srv.Client().Transport)
	orig := gironaAppBusURL
	gironaAppBusURL = srv.URL
	t.Cleanup(func() { gironaAppBusURL = orig })
	s := func(id, n string, la, lo float64) *rtLineStop {
		return &rtLineStop{ID: id, StopCode: id, Name: n, Lat: la, Lon: lo}
	}
	prof := &rtLineProfile{Code: "L1", Directions: []rtLineDirection{
		{DirectionID: 0, Headsign: "Montjuïc", Stops: []*rtLineStop{s("15014", "L'Avellaneda", 41.972, 2.808), s("15059", "Tennis Palau", 41.981, 2.820), s("15099", "Montjuïc", 41.990, 2.835)}},
		{DirectionID: 1, Headsign: "Avellaneda", Stops: []*rtLineStop{s("15099", "Montjuïc", 41.990, 2.835), s("15060", "Tennis Palau", 41.981, 2.821), s("15014", "L'Avellaneda", 41.972, 2.808)}},
	}}
	op := &rtCatalogOp{AgencyID: gironaAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "L1", Name: "x"}}, Profiles: map[string]*rtLineProfile{"L1": prof}}
	prev, had := rtCatalog.Load(gironaAgencyID)
	rtCatalog.Store(gironaAgencyID, op)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gironaAgencyID, prev)
		} else {
			rtCatalog.Delete(gironaAgencyID)
		}
	})
	return prof
}

func TestGironaBusIsShownOneWay(t *testing.T) {
	prof := gironaOneBus(t)
	now := time.Date(2026, 12, 17, 10, 30, 0, 0, madrid)
	op, _ := rtCatalog.Load(gironaAgencyID)
	if buses := gironaBusLineBuses(context.Background(), gironaAgencyID, op.(*rtCatalogOp), "L1", "both", now); len(buses) != 1 {
		t.Errorf("one bus, drawn %d times", len(buses))
	}
	ends := *prof.Directions[0].Stops[0]
	if d := gironaLiveDepartures(context.Background(), gironaAgencyID, ends, "L1", "0", now); d != nil {
		t.Errorf("the board towards Montjuïc has the bus that comes back: %s", toJSON(d))
	}
	if d := gironaLiveDepartures(context.Background(), gironaAgencyID, *prof.Directions[0].Stops[1], "L1", "both", now); d != nil {
		t.Errorf("a bus at the stop across the street: %s", toJSON(d))
	}
	if d := gironaLiveDepartures(context.Background(), gironaAgencyID, *prof.Directions[1].Stops[1], "L1", "both", now); d == nil {
		t.Error("the stop where it does call has nothing")
	}
}
