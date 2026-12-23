package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMoventisSarbusMetadataAndCatalogRealtime(t *testing.T) {
	if movSarbusOperator.Tier != "predicted" || movSarbusOperator.Method != "operator_prediction" {
		t.Fatalf("expected moventis_sarbus predicted tier, got tier=%q method=%q", movSarbusOperator.Tier, movSarbusOperator.Method)
	}
	if !strings.Contains(movSarbusOperator.Source, "Vallès Occidental i Sant Cugat") || !strings.Contains(movSarbusOperator.Source, "font no oficial") {
		t.Fatalf("unexpected movSarbusOperator.Source: %q", movSarbusOperator.Source)
	}
	if strings.Contains(movSarbusOperator.Source, "AMB Sud") {
		t.Fatalf("movSarbusOperator.Source should not claim AMB Sud: %q", movSarbusOperator.Source)
	}
	wantAttr := "Moventis Sarbus (Vallès Occidental i Sant Cugat) · Previsions en temps real (font no oficial)"
	if attr := trainAttribution[movSarbusAgencyID]; attr != wantAttr {
		t.Fatalf("trainAttribution[moventis_sarbus] = %q, want %q", attr, wantAttr)
	}
	if !isMovNapLiveAgency(movSarbusAgencyID) {
		t.Fatalf("expected moventis_sarbus to be registered in movNapLiveCfgs")
	}
	if cfg := movNapLiveCfgs[movSarbusAgencyID]; cfg.maxHubs != 8 {
		t.Fatalf("expected moventis_sarbus maxHubs=8, got %d", cfg.maxHubs)
	}

	prevAmb := ambVehLive.Swap(nil)
	defer ambVehLive.Store(prevAmb)

	if got := catalogRealtime(movSarbusOperator); got != "predicted" {
		t.Fatalf("expected catalogRealtime=predicted when ambVehLive is nil, got %q", got)
	}
	ambVehLive.Store(&ambVehPoller{})
	if got := catalogRealtime(movSarbusOperator); got != "predicted" {
		t.Fatalf("expected catalogRealtime=predicted even when ambVehLive is active, got %q", got)
	}
}

func TestMoventisSarbusNap1581RetiresMoventisVallesAndPreservesLleidaInterurban(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	t.Setenv("NAP_API_KEY", "test-nap-key")

	seeds := movVallesAllSeedLines()
	wantSeeds := len(movVallesOutsideNap) + len(movLleidaInterurbanSeedLines)
	if len(seeds) != wantSeeds {
		t.Fatalf("movVallesAllSeedLines() with NAP 1581 active = %d, want %d (Cerdanyola CV1-CV5 + Lleida interurban)", len(seeds), wantSeeds)
	}
	for _, s := range seeds {
		if !isLleidaInterurbanCode(s.Code) && !movVallesOutsideNap[s.ID] {
			t.Fatalf("unexpected NAP-covered seed line when NAP 1581 active: %+v", s)
		}
	}

	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevInter := movLleidaInterurbanStatic.Load()
	t.Cleanup(func() {
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
	})

	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{AgencyID: movVallesAgencyID, Mode: "bus", Lines: []rtRoute{{Code: "e1"}}})
	rtCatalog.Store(movLleidaAgencyID, &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "INTERIOR"}},
		Profiles: map[string]*rtLineProfile{"1": {Code: "1"}},
	})

	st := &movStatic{
		FetchedAt: time.Now(),
		Lines: map[int]movLine{
			297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL"},
			178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
		},
		Routes: map[int][]movRoute{
			297: {{LineID: 297, Trayecto: 1, Dest: "SABADELL", Stops: []movStop{{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183}}}},
			178: {{LineID: 178, Trayecto: 1, Dest: "L'ALBAGÉS", Stops: []movStop{{ID: 55001, Name: "Lleida Estació", Lat: 41.617, Lon: 0.620}}}},
		},
	}
	publishMovVallesAndLleidaStatic(st)

	if _, ok := rtCatalog.Load(movVallesAgencyID); ok {
		t.Fatalf("expected moventis_valles to be absent from rtCatalog when NAP 1581 is active")
	}
	v, ok := rtCatalog.Load(movLleidaAgencyID)
	if !ok {
		t.Fatalf("expected moventis_lleida to remain in rtCatalog")
	}
	lleidaOp := v.(*rtCatalogOp)
	var hasUrban1, hasInter120 bool
	for _, r := range lleidaOp.Lines {
		if r.Code == "1" {
			hasUrban1 = true
		}
		if r.Code == "120" {
			hasInter120 = true
		}
	}
	if !hasUrban1 || !hasInter120 {
		t.Fatalf("expected moventis_lleida to keep urban 1 and interurban 120, got hasUrban1=%v hasInter120=%v", hasUrban1, hasInter120)
	}

	// Cerdanyola CV1-CV5 are not in NAP 1581, so once their routes load they
	// stay under moventis_valles while NAP-covered Sarbus lines (e1) do not.
	st.Lines[719] = movLine{ID: 719, Code: "CV1", Name: "CERDANYOLA: CAP CANALETES - CAN COLL"}
	st.Routes[719] = []movRoute{{LineID: 719, Trayecto: 1, Dest: "CAN COLL", Stops: []movStop{
		{ID: 27301, Name: "CAP Canaletes", Lat: 41.486, Lon: 2.144},
		{ID: 27358, Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
	}}}
	publishMovVallesAndLleidaStatic(st)
	vv, ok := rtCatalog.Load(movVallesAgencyID)
	if !ok {
		t.Fatalf("expected moventis_valles to keep Cerdanyola CV1 while NAP 1581 is active")
	}
	var codes []string
	for _, r := range vv.(*rtCatalogOp).Lines {
		codes = append(codes, r.Code)
	}
	if len(codes) != 1 || codes[0] != "CV1" {
		t.Fatalf("moventis_valles lines with NAP 1581 active = %v, want [CV1]", codes)
	}

	// Even if a stale pre-NAP vallesOp still carries a retired route (B1 at
	// stop 9999) alongside CV1 (27358), movPickVallesLleidaHubs must ignore
	// the retired route and pick only Cerdanyola + Lleida interurban hubs.
	staleValles := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"14"}, Code: "B1", Name: "RETIRED B1"},
			{RouteIDs: []string{"719"}, Code: "CV1", Name: "CERDANYOLA CV1"},
		},
		Profiles: map[string]*rtLineProfile{
			"B1":  {Code: "B1", Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "9998"}, {ID: "9999"}}}}},
			"CV1": {Code: "CV1", Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "27301"}, {ID: "27358"}}}}},
		},
	}
	hubs := movPickVallesLleidaHubs(staleValles, lleidaOp, movVallesMaxHubs)
	var sawCV, sawLleida bool
	for _, h := range hubs {
		if h.stopID == "9999" || h.stopID == "9998" {
			t.Fatalf("movPickVallesLleidaHubs picked retired NAP-1581 stop %s: %+v", h.stopID, hubs)
		}
		if h.agencyID == movVallesAgencyID && (h.stopID == "27358" || h.stopID == "27301") {
			sawCV = true
		}
		if h.agencyID == movLleidaAgencyID {
			sawLleida = true
		}
	}
	if !sawCV || !sawLleida {
		t.Fatalf("expected both Cerdanyola CV1 and Lleida interurban hubs, got %+v", hubs)
	}
}

func TestMoventisSarbusNap1581InactiveKeepsFullValles(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "")
	t.Setenv("NAP_API_KEY", "")
	prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
	rtCatalog.Delete(movSarbusAgencyID)
	t.Cleanup(func() {
		if hadSarbus {
			rtCatalog.Store(movSarbusAgencyID, prevSarbus)
		}
	})
	if got, want := len(movVallesActiveSeedLines()), len(movVallesSeedLines); got != want {
		t.Fatalf("movVallesActiveSeedLines() without NAP 1581 = %d, want %d", got, want)
	}
}

func TestMoventisSarbusLiveDeparturesAndGTFSFallback(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
	prevCat, hadPrev := rtCatalog.Load(movSarbusAgencyID)
	rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{
		AgencyID: movSarbusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{{
			RouteIDs: []string{"678"},
			Code:     "L20",
			Name:     "SANT JOAN DESPÍ - EL PRAT DE L.",
		}},
	})
	defer func() {
		if hadPrev {
			rtCatalog.Store(movSarbusAgencyID, prevCat)
		} else {
			rtCatalog.Delete(movSarbusAgencyID)
		}
	}()

	now := time.Now()
	stop := rtLineStop{ID: "24626", Name: "Policia Local", Lat: 41.326, Lon: 2.094}

	// Case 1: real:"S" arrival -> live predicted stop board tagged unofficial + font no oficial.
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 678, Headsign: "El Prat", EtaSec: 180, RealTime: true},
		},
	}
	movNapStopCache.mu.Unlock()
	defer func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, stop.ID)
		movNapStopCache.mu.Unlock()
	}()

	out := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "L20", "0", now)
	if out == nil {
		t.Fatalf("expected live departures for moventis_sarbus:L20")
	}
	if out.Get("unofficial") != true {
		t.Fatalf("expected unofficial=true, got %v", out.Get("unofficial"))
	}
	if !strings.Contains(out.Str("attribution"), "font no oficial") {
		t.Fatalf("expected font no oficial attribution, got %q", out.Str("attribution"))
	}
	deps, _ := out.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("expected 1 departure, got %d", len(deps))
	}
	dep0 := deps[0].(*Obj)
	if dep0.Get("isRealTime") != true || dep0.Get("unofficial") != true {
		t.Fatalf("unexpected departure flags: isRealTime=%v unofficial=%v", dep0.Get("isRealTime"), dep0.Get("unofficial"))
	}

	// Case 2: only real:"N" rows -> returns nil so caller falls back to NAP 1581 GTFS.
	movNapStopCache.mu.Lock()
	movNapStopCache.entries[stop.ID] = movNapStopCacheEntry{
		at: now,
		arrivals: []movNapArrival{
			{MovLineID: 678, Headsign: "El Prat", EtaSec: 900, RealTime: false},
		},
	}
	movNapStopCache.mu.Unlock()

	if fb := movNapLiveDepartures(context.Background(), movSarbusAgencyID, stop, "L20", "0", now); fb != nil {
		t.Fatalf("expected nil fallback to NAP 1581 GTFS when no real:S rows exist, got %s", toJSON(fb))
	}
}

func TestEnrichMovProfileWithGencatGeometryReplacesStraightLine(t *testing.T) {
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	// Curved highway polyline between Terrassa (41.563, 2.008) and Barcelona (41.430, 2.183)
	curvedRoad := [][2]float64{
		{41.5630, 2.0080},
		{41.5400, 2.0450},
		{41.5150, 2.0950},
		{41.4900, 2.1350},
		{41.4600, 2.1650},
		{41.4300, 2.1830},
	}
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "0298", DisplayCode: "e2.1", Name: "Terrassa - Barcelona"}},
		Profiles: map[string]*rtLineProfile{
			"0298": {
				Code: "0298",
				Directions: []rtLineDirection{{
					DirectionID:       0,
					GeometryFromStops: false,
					Geometry:          curvedRoad,
					Stops: []*rtLineStop{
						{ID: "1", Lat: 41.5630, Lon: 2.0080},
						{ID: "2", Lat: 41.4300, Lon: 2.1830},
					},
				}},
			},
		},
	})

	prof := &rtLineProfile{
		Code: "e2.1",
		Directions: []rtLineDirection{{
			DirectionID:       0,
			GeometryFromStops: true,
			Geometry:          [][2]float64{{41.5630, 2.0080}, {41.4300, 2.1830}},
			Stops: []*rtLineStop{
				{ID: "101", Name: "Terrassa", Lat: 41.5630, Lon: 2.0080},
				{ID: "102", Name: "Barcelona", Lat: 41.4300, Lon: 2.1830},
			},
		}},
	}
	enrichMovProfileWithGencatGeometry("e2.1", prof)
	d := prof.Directions[0]
	if d.GeometryFromStops {
		t.Fatalf("expected GeometryFromStops=false after gencat_bus road shape enrichment")
	}
	if len(d.Geometry) < 4 {
		t.Fatalf("expected curved road polyline (>= 4 points), got %d points", len(d.Geometry))
	}
}

func TestEnrichMovProfileAsymmetricMidpointAndLB1Collision(t *testing.T) {
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	// 1) Asymmetric e2.1: moventis stops cluster in Terrassa (midpoint in Terrassa),
	// while gencat_bus dir0 has 2 stops in Barcelona + 1 in Terrassa (midpoint in
	// Barcelona, > 20 km away), and dir1 holds the full road shape.
	e21Shape := [][2]float64{
		{41.5630, 2.0080},
		{41.5450, 2.0450},
		{41.5150, 2.1050},
		{41.4800, 2.1500},
		{41.4300, 2.1830},
	}
	// 2) LB1 vs B1: LB1 (Barberà) sits right at B1's midpoint, so stripping 'L'
	// from "LB1" must NOT alias it onto "B1".
	b1Shape := [][2]float64{
		{41.5480, 2.1080},
		{41.5350, 2.1180},
		{41.5220, 2.1260},
		{41.5100, 2.1160},
	}
	lb1Shape := [][2]float64{
		{41.5220, 2.1260},
		{41.5210, 2.1290},
	}
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L1586", DisplayCode: "e2.1", Name: "(e2.1) Barcelona (Sagrera) - Terrassa"},
			{Code: "L1008", DisplayCode: "LB1", Name: "(LB1) Urbà de Barberà del Vallès"},
			{Code: "L0618", DisplayCode: "B1", Name: "(B1) Sabadell-Barberà-Badia del Vallès"},
		},
		Profiles: map[string]*rtLineProfile{
			"L1586": {
				Code: "L1586",
				Directions: []rtLineDirection{
					{
						DirectionID: 0,
						Stops: []*rtLineStop{
							{ID: "b1", Lat: 41.4250, Lon: 2.1860},
							{ID: "b2", Lat: 41.4300, Lon: 2.1830}, // midpoint in Barcelona (~21 km from Terrassa)
							{ID: "t1", Lat: 41.5630, Lon: 2.0080},
						},
						Geometry: [][2]float64{{41.4250, 2.1860}, {41.4300, 2.1830}, {41.5630, 2.0080}},
					},
					{
						DirectionID: 1,
						Geometry:    e21Shape,
					},
				},
			},
			"L1008": {
				Code: "L1008",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops:       []*rtLineStop{{ID: "lb1", Lat: 41.5220, Lon: 2.1260}, {ID: "lb2", Lat: 41.5210, Lon: 2.1290}},
					Geometry:    lb1Shape,
				}},
			},
			"L0618": {
				Code: "L0618",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops:       []*rtLineStop{{ID: "s1", Lat: 41.5480, Lon: 2.1080}, {ID: "s2", Lat: 41.5100, Lon: 2.1160}},
					Geometry:    b1Shape,
				}},
			},
		},
	})

	e21Prof := &rtLineProfile{
		Code: "e2.1",
		Directions: []rtLineDirection{{
			DirectionID:       0,
			GeometryFromStops: true,
			Geometry:          [][2]float64{{41.5630, 2.0080}, {41.5625, 2.0085}, {41.4300, 2.1830}},
			Stops: []*rtLineStop{
				{ID: "1", Lat: 41.5630, Lon: 2.0080},
				{ID: "2", Lat: 41.5625, Lon: 2.0085}, // midpoint in Terrassa
				{ID: "3", Lat: 41.4300, Lon: 2.1830},
			},
		}},
	}
	enrichMovProfileWithGencatGeometry("e2.1", e21Prof)
	if e21Prof.Directions[0].GeometryFromStops || len(e21Prof.Directions[0].Geometry) < 4 {
		t.Fatalf("expected asymmetric e2.1 to match L1586 road shape, got fromStops=%v pts=%d", e21Prof.Directions[0].GeometryFromStops, len(e21Prof.Directions[0].Geometry))
	}

	b1Prof := &rtLineProfile{
		Code: "B1",
		Directions: []rtLineDirection{{
			DirectionID:       0,
			GeometryFromStops: true,
			Geometry:          [][2]float64{{41.5480, 2.1080}, {41.5220, 2.1260}, {41.5100, 2.1160}},
			Stops: []*rtLineStop{
				{ID: "1", Lat: 41.5480, Lon: 2.1080},
				{ID: "2", Lat: 41.5220, Lon: 2.1260}, // right on LB1
				{ID: "3", Lat: 41.5100, Lon: 2.1160},
			},
		}},
	}
	enrichMovProfileWithGencatGeometry("B1", b1Prof)
	if b1Prof.Directions[0].GeometryFromStops || len(b1Prof.Directions[0].Geometry) < 4 {
		t.Fatalf("expected B1 to match L0618 without LB1 collision, got fromStops=%v pts=%d", b1Prof.Directions[0].GeometryFromStops, len(b1Prof.Directions[0].Geometry))
	}
}

func TestMoventisVallesAndLleidaCatalogCacheAndDedup(t *testing.T) {
	if len(movVallesSeedLines) < 26 {
		t.Fatalf("expected at least 26 Vallès Sarbus seed lines, got %d", len(movVallesSeedLines))
	}
	if len(movLleidaInterurbanSeedLines) != 4 {
		t.Fatalf("expected 4 Lleida interurban seed lines, got %d", len(movLleidaInterurbanSeedLines))
	}
	// Verify Sant Cugat live urban lines (Zone 8/3) and Cerdanyola del Vallès
	// urban lines (Zone 8/1, CV1-CV5, IDs 718-722) are included, while
	// Valldoreix (Zone 8/8, no live SAE) and Sant Cugat TAD remain excluded.
	var hasSantCugatL1, hasSantCugatL8 bool
	wantCerdanyola := map[int]struct {
		code, color, textColor string
	}{
		719: {"CV1", "#107E00", "#FFFFFF"},
		720: {"CV2", "#F7000C", "#FFFFFF"},
		722: {"CV3", "#9A008D", "#FFFFFF"},
		721: {"CV4", "#FF8D0C", "#000000"},
		718: {"CV5", "#FF5EFF", "#000000"},
	}
	seenCerdanyola := map[int]bool{}
	for _, l := range movVallesSeedLines {
		if l.ID == 24 && l.Code == "L1" {
			hasSantCugatL1 = true
		}
		if l.ID == 183 && l.Code == "L8" {
			hasSantCugatL8 = true
		}
		if want, ok := wantCerdanyola[l.ID]; ok {
			seenCerdanyola[l.ID] = true
			if l.Code != want.code || l.Color != want.color || l.TextColor != want.textColor {
				t.Fatalf("unexpected Cerdanyola seed line %d: got %+v want %+v", l.ID, l, want)
			}
			if !strings.HasPrefix(l.Name, "CERDANYOLA: ") {
				t.Fatalf("expected CERDANYOLA: prefix on %s (%d), got %q", l.Code, l.ID, l.Name)
			}
			if l.Name != strings.TrimSpace(l.Name) || strings.Contains(l.Name, "\t") {
				t.Fatalf("expected trimmed name without tabs on %s (%d), got %q", l.Code, l.ID, l.Name)
			}
		}
		if strings.HasPrefix(l.Code, "Línia V") || strings.HasPrefix(l.Code, "TAD ") {
			t.Fatalf("unexpected non-live/TAD line in movVallesSeedLines: %+v", l)
		}
	}
	if !hasSantCugatL1 || !hasSantCugatL8 {
		t.Fatalf("expected Sant Cugat urban lines L1 (24) and L8 (183) in movVallesSeedLines")
	}
	if len(seenCerdanyola) != len(wantCerdanyola) {
		t.Fatalf("expected all %d Cerdanyola urban lines (718-722) in movVallesSeedLines, got %d", len(wantCerdanyola), len(seenCerdanyola))
	}
	if !strings.Contains(movVallesAttribution, "Cerdanyola") || !strings.Contains(movVallesAttribution, "font no oficial") {
		t.Fatalf("expected movVallesAttribution to mention Cerdanyola and font no oficial, got %q", movVallesAttribution)
	}

	now := time.Now()
	st := &movStatic{
		FetchedAt: now,
		Lines: map[int]movLine{
			297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL - CASTELLAR DEL VALLÈS", Color: "#0A8BA0", TextColor: "#FFFFFF"},
			178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS", Color: "#EF0C00", TextColor: "#FFFFFF"},
		},
		Routes: map[int][]movRoute{
			297: {{
				LineID: 297, Trayecto: 1, Desc: "(e1) BARCELONA - SABADELL", Dest: "SABADELL",
				Stops: []movStop{
					{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183, Km: 0},
					{ID: 12840, Name: "Sabadell Centre", Lat: 41.546, Lon: 2.108, Km: 16},
				},
			}},
			178: {{
				LineID: 178, Trayecto: 1, Desc: "LLEIDA - L'ALBAGÉS", Dest: "L'ALBAGÉS",
				Stops: []movStop{
					{ID: 55001, Name: "Lleida Estació", Lat: 41.617, Lon: 0.620, Km: 0},
					{ID: 55002, Name: "L'Albagés", Lat: 41.450, Lon: 0.740, Km: 25},
				},
			}},
		},
	}

	// Verify 20-hour disk cache round-trip and staleness check.
	cachePath := filepath.Join(t.TempDir(), "valles_static.json")
	saveMovVallesStaticCache(cachePath, st)
	loaded := loadMovVallesStaticCache(cachePath)
	if loaded == nil || len(loaded.Routes[297]) != 1 || len(loaded.Routes[178]) != 1 {
		t.Fatalf("disk cache round-trip failed: %+v", loaded)
	}
	if !movVallesStaticNeedsRefresh(&movStatic{FetchedAt: now.Add(-21 * time.Hour), Routes: loaded.Routes}, now) {
		t.Fatalf("expected 21h-old cache to need refresh (> 20h movStaticMaxAge)")
	}

	// Seed existing NAP 1579 urban line 1 in moventis_lleida and overlapping gencat_bus lines.
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	prevInter := movLleidaInterurbanStatic.Load()
	defer func() {
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	}()

	rtCatalog.Store(movLleidaAgencyID, &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "INTERIOR"}},
		Profiles: map[string]*rtLineProfile{"1": {Code: "1"}},
	})
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "e1", Name: "Sabadell - Barcelona (gencat dup)"},
			{Code: "120", Name: "Lleida - L'Albagés (gencat dup)"},
			{Code: "e1", Name: "Tarragona - El Vendrell (unrelated)"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":  {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "g1", Lat: 41.545, Lon: 2.109}}}}},
			"120": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "g2", Lat: 41.618, Lon: 0.621}}}}},
		},
	})

	publishMovVallesAndLleidaStatic(loaded)

	lines, ops := railCatalog()
	var sawVallesOp, sawVallesE1, sawLleida1, sawLleida120, sawGencatE1, sawGencat120 bool
	for _, x := range ops {
		o := x.(*Obj)
		if o.Str("id") == movVallesAgencyID {
			sawVallesOp = true
			if o.Str("realtime") != "predicted" || o.Str("positions") != "estimated" {
				t.Fatalf("unexpected moventis_valles op metadata: realtime=%q positions=%q", o.Str("realtime"), o.Str("positions"))
			}
			if !strings.Contains(o.Str("attribution"), "font no oficial") {
				t.Fatalf("missing font no oficial attribution on moventis_valles: %q", o.Str("attribution"))
			}
		}
	}
	for _, x := range lines {
		l := x.(*Obj)
		switch l.Str("lineRef") {
		case "moventis_valles:e1":
			sawVallesE1 = true
		case "moventis_lleida:1":
			sawLleida1 = true
		case "moventis_lleida:120":
			sawLleida120 = true
		case "gencat_bus:e1":
			sawGencatE1 = true
		case "gencat_bus:120":
			sawGencat120 = true
		}
	}
	if !sawVallesOp || !sawVallesE1 || !sawLleida1 || !sawLleida120 {
		t.Fatalf("missing expected catalog entries: vallesOp=%v vallesE1=%v lleida1=%v lleida120=%v", sawVallesOp, sawVallesE1, sawLleida1, sawLleida120)
	}
	if sawGencatE1 || sawGencat120 {
		t.Fatalf("expected overlapping gencat_bus entries to be deduplicated: gencatE1=%v gencat120=%v", sawGencatE1, sawGencat120)
	}
}

func TestMoventisVallesAndLleidaInterurbanInteractiveStopBoards(t *testing.T) {
	now := time.Now()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{RouteIDs: []string{"297"}, Code: "e1", Name: "BARCELONA - SABADELL"}},
		Profiles: map[string]*rtLineProfile{
			"e1": {
				Code: "e1",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Sabadell",
					Stops: []*rtLineStop{
						{ID: "12839", Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183},
						{ID: "12840", Name: "Sabadell Centre", Lat: 41.546, Lon: 2.108},
					},
				}},
			},
		},
	})
	defer func() {
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	}()

	movNapStopCache.mu.Lock()
	movNapStopCache.entries["12839"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 297, Headsign: "SABADELL", EtaSec: 47, RealTime: true}},
	}
	movNapStopCache.entries["55001"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 178, Headsign: "L'ALBAGÉS", EtaSec: 300, RealTime: true}},
	}
	movNapStopCache.mu.Unlock()
	defer func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "12839")
		delete(movNapStopCache.entries, "55001")
		movNapStopCache.mu.Unlock()
	}()

	// Gated off when ARRIBO_MOVENTIS_VALLES != 1.
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")
	if got := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "12839", Name: "Fabra i Puig"}, "e1", "0", now); got != nil {
		t.Fatalf("expected nil when ARRIBO_MOVENTIS_VALLES=0")
	}
	if got := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "55001", Name: "Lleida Estació"}, "120", "0", now); got != nil {
		t.Fatalf("expected nil for Lleida 120 when flags disabled")
	}

	// Enabled with ARRIBO_MOVENTIS_VALLES=1.
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	vOut := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "12839", Name: "Fabra i Puig"}, "e1", "0", now)
	if vOut == nil || vOut.Get("unofficial") != true || !strings.Contains(vOut.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected moventis_valles:e1 departures: %v", vOut)
	}
	lOut := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "55001", Name: "Lleida Estació"}, "120", "0", now)
	if lOut == nil || lOut.Get("unofficial") != true || !strings.Contains(lOut.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected moventis_lleida:120 departures: %v", lOut)
	}

	// Verify estimated vehicle provenance: isEstimated=true, isRealTime=false, unofficial=true, font no oficial.
	vOpVal, _ := rtCatalog.Load(movVallesAgencyID)
	vOp := vOpVal.(*rtCatalogOp)
	obs := map[string]movNapHubObs{
		"12840": {stopID: "12840", at: now.Add(-10 * time.Second), arrivals: []movNapArrival{{MovLineID: 297, Headsign: "Sabadell", EtaSec: 420, RealTime: true}}},
	}
	buses := movNapEstimateLineBuses(movNapLiveCfgs[movVallesAgencyID], vOp.Lines[0], 297, vOp.Profiles["e1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated Vallès bus, got %d", len(buses))
	}
	b := buses[0]
	if b.Get("isEstimated") != true || b.Get("isRealTime") != false || b.Get("unofficial") != true || !strings.Contains(b.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected estimated bus provenance: %s", toJSON(b))
	}
}

func TestMovPickVallesLleidaHubsBounded(t *testing.T) {
	vallesOp := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	// Create 26 Vallès lines spread across 12 distinct mid-route hubs.
	for i := 0; i < 26; i++ {
		code := "V" + strconv.Itoa(i+1)
		movID := 1000 + i
		hubID := "VH_" + strconv.Itoa(i%12)
		vallesOp.Lines = append(vallesOp.Lines, rtRoute{RouteIDs: []string{strconv.Itoa(movID)}, Code: code})
		vallesOp.Profiles[code] = &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID: 0,
				Stops: []*rtLineStop{
					{ID: "START_" + code, Lat: 41.5, Lon: 2.1},
					{ID: hubID, Name: "Hub " + hubID, Lat: 41.54, Lon: 2.11},
					{ID: "END_" + code, Lat: 41.58, Lon: 2.12},
				},
			}},
		}
	}

	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "1", Name: "Urban 1"},
			{RouteIDs: []string{"178"}, Code: "120", Name: "Lleida-L'Albagés"},
			{RouteIDs: []string{"177"}, Code: "121", Name: "Lleida-El Cogul"},
			{RouteIDs: []string{"180"}, Code: "122", Name: "Lleida-Torres de Segre"},
			{RouteIDs: []string{"181"}, Code: "401", Name: "Alcarràs-Torres de Segre"},
		},
		Profiles: map[string]*rtLineProfile{
			"1":   {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "LU1"}, {ID: "LU2"}, {ID: "LU3"}}}}},
			"120": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L2"}}}}},
			"121": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L3"}}}}},
			"122": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L4"}}}}},
			"401": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L5"}, {ID: "LH_ALCARRAS"}, {ID: "L4"}}}}},
		},
	}

	// Urban Lleida poller must skip interurban lines (120, 121, 122, 401).
	urbanHubs := lleidaPickHubStops(lleidaOp)
	if len(urbanHubs) != 1 || urbanHubs[0].stopID != "LU2" {
		t.Fatalf("expected lleidaPickHubStops to select only urban hub LU2, got %+v", urbanHubs)
	}

	if movVallesMaxHubs != 12 {
		t.Fatalf("expected movVallesMaxHubs=12, got %d", movVallesMaxHubs)
	}
	hubs := movPickVallesLleidaHubs(vallesOp, lleidaOp, movVallesMaxHubs)
	if len(hubs) == 0 || len(hubs) > movVallesMaxHubs {
		t.Fatalf("expected 1..%d combined Vallès+Lleida hubs, got %d", movVallesMaxHubs, len(hubs))
	}
	var vCount, lCount int
	for _, h := range hubs {
		switch h.agencyID {
		case movVallesAgencyID:
			vCount++
		case movLleidaAgencyID:
			lCount++
		default:
			t.Fatalf("unexpected agencyID in hubs: %q", h.agencyID)
		}
	}
	wantValles := movVallesMaxHubs - movLleidaInterurbanMaxHub
	if lCount != movLleidaInterurbanMaxHub || vCount != wantValles {
		t.Fatalf("expected %d Lleida interurban hubs and %d Vallès hubs (total %d), got lleida=%d valles=%d",
			movLleidaInterurbanMaxHub, wantValles, movVallesMaxHubs, lCount, vCount)
	}
}

func TestMovLiveRateLimitAndBackoffHysteresis(t *testing.T) {
	if movMinGap != 11*time.Second {
		t.Fatalf("expected movMinGap=11s for Crawl-delay: 10, got %v", movMinGap)
	}
	if movBackoffMin != time.Minute || movBackoffMax != 10*time.Minute {
		t.Fatalf("unexpected backoff bounds: min=%v max=%v", movBackoffMin, movBackoffMax)
	}

	p := &movPoller{minGap: movMinGap}
	p.throttled()
	if p.backoff != movBackoffMin || p.minGap != 2*movMinGap {
		t.Fatalf("after 1st throttle: backoff=%v minGap=%v", p.backoff, p.minGap)
	}
	// Interactive requests must respect site-level throttledUntil.
	if _, err := p.getInteractive(context.Background(), "/api/json/GetTiemposParada/ca/12839/297/0"); err != errMovThrottled {
		t.Fatalf("expected errMovThrottled during active backoff, got %v", err)
	}

	// Hysteresis: 4 clean responses must not clear backoff/minGap.
	for i := 0; i < 4; i++ {
		p.ok()
	}
	if p.backoff == 0 || p.minGap == movMinGap {
		t.Fatalf("backoff/minGap cleared too early after 4 clean responses")
	}

	// 5th clean response before quiet period (10 * backoff) still must not clear.
	p.ok()
	if p.backoff == 0 || p.minGap == movMinGap {
		t.Fatalf("backoff/minGap cleared before quiet period elapsed")
	}

	// Once quiet period has elapsed AND >= 5 consecutive clean responses, restore movMinGap.
	p.mu.Lock()
	p.lastThrottle = time.Now().Add(-11 * p.backoff)
	p.mu.Unlock()
	p.ok()
	if p.backoff != 0 || p.minGap != movMinGap {
		t.Fatalf("expected backoff=0 and minGap=%v after quiet hysteresis, got backoff=%v minGap=%v", movMinGap, p.backoff, p.minGap)
	}
}

func TestMovVallesAllSeedLinesAndNeedsRefresh(t *testing.T) {
	all := movVallesAllSeedLines()
	wantLen := len(movVallesSeedLines) + len(movLleidaInterurbanSeedLines)
	if len(all) != wantLen {
		t.Fatalf("movVallesAllSeedLines() len=%d, want %d", len(all), wantLen)
	}
	seen := map[int]bool{}
	for _, l := range all {
		seen[l.ID] = true
	}
	if !seen[297] || !seen[178] || !seen[181] {
		t.Fatalf("expected both Vallès (297) and Lleida interurban (178, 181) in movVallesAllSeedLines")
	}

	now := time.Date(2026, 10, 7, 10, 0, 0, 0, madrid)
	if !movVallesStaticNeedsRefresh(nil, now) {
		t.Fatalf("nil static should need refresh")
	}
	if !movVallesStaticNeedsRefresh(&movStatic{}, now) {
		t.Fatalf("zero FetchedAt should need refresh")
	}

	// Build a full route map covering every seed line.
	fullRoutes := map[int][]movRoute{}
	for _, seed := range all {
		fullRoutes[seed.ID] = []movRoute{{LineID: seed.ID, Trayecto: 1, Desc: seed.Name}}
	}
	fresh := &movStatic{FetchedAt: now.Add(-time.Hour), Routes: fullRoutes}
	if movVallesStaticNeedsRefresh(fresh, now) {
		t.Fatalf("complete fresh cache should not need refresh")
	}

	// Removing a single seed line must trigger refresh.
	partialRoutes := map[int][]movRoute{}
	for k, v := range fullRoutes {
		partialRoutes[k] = v
	}
	delete(partialRoutes, all[len(all)-1].ID)
	if !movVallesStaticNeedsRefresh(&movStatic{FetchedAt: now.Add(-time.Hour), Routes: partialRoutes}, now) {
		t.Fatalf("fresh cache missing a seed line should need refresh")
	}
}

func TestMovVallesFetchStaticPath(t *testing.T) {
	resetMovNapStopCache(t)
	prevLive := movLive.Load()
	movLive.Store(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })
	upstreamGuard.resetAll()
	t.Cleanup(upstreamGuard.resetAll)

	t.Run("delegates_to_movLive", func(t *testing.T) {
		var p *movPoller
		calls := 0
		p = &movPoller{
			minGap: movMinGap,
			guard: &upstreamBackoff{
				entries: map[string]*upstreamBackoffEntry{},
				nowFn:   func() time.Time { return time.Now().Add(-time.Hour) },
			},
			client: &http.Client{Transport: movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				p.mu.Lock()
				p.until = time.Time{}
				p.mu.Unlock()
				return movResp(http.StatusOK, `{"ok":true}`, nil), nil
			})},
		}
		movLive.Store(p)
		t.Cleanup(func() { movLive.Store(nil) })

		b, err := movVallesFetchStaticPath(context.Background(), "/es/moventis/ca/lines")
		if err != nil || string(b) != `{"ok":true}` || calls != 1 {
			t.Fatalf("movLive delegation: body=%q err=%v calls=%d", string(b), err, calls)
		}
	})

	t.Run("standalone_pacing_and_canceled_wait", func(t *testing.T) {
		resetMovNapStopCache(t)
		movLive.Store(nil)
		calls := 0
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return movResp(http.StatusOK, `["ok"]`, nil), nil
		}))

		before := time.Now()
		b, err := movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261007")
		if err != nil || string(b) != `["ok"]` || calls != 1 {
			t.Fatalf("standalone 200: body=%q err=%v calls=%d", string(b), err, calls)
		}
		movNapStopCache.mu.Lock()
		until := movNapStopCache.until
		movNapStopCache.mu.Unlock()
		if until.Before(before.Add(movMinGap)) {
			t.Fatalf("standalone 200 did not advance movNapStopCache.until: %v", until)
		}

		// Canceled context while waiting on standalone pacing returns ctx.Err() without HTTP call.
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := movVallesFetchStaticPath(cctx, "/api/json/GetTrayectos/297/20261007"); !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("canceled wait: err=%v calls=%d", err, calls)
		}
	})

	t.Run("standalone_429_clamping_and_errors", func(t *testing.T) {
		movLive.Store(nil)
		cases := []struct {
			name        string
			retryAfter  string
			wantMinWait time.Duration
			wantMaxWait time.Duration
		}{
			{"retry_120s", "120", 119 * time.Second, 125 * time.Second},
			{"retry_clamped_max", "9999", movBackoffMax - time.Second, movBackoffMax + 5*time.Second},
			{"retry_invalid_defaults_min", "bad", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
			{"retry_missing_defaults_min", "", movBackoffMin/2 - time.Second, movBackoffMin + 5*time.Second},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				upstreamGuard.resetAll()
				t.Cleanup(upstreamGuard.resetAll)
				resetMovNapStopCache(t)
				swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					h := http.Header{}
					if tc.retryAfter != "" {
						h.Set("Retry-After", tc.retryAfter)
					}
					return movResp(http.StatusTooManyRequests, "", h), nil
				}))
				b := time.Now()
				_, err := movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261007")
				if !errors.Is(err, errMovRateLimited) {
					t.Fatalf("expected errMovRateLimited, got %v", err)
				}
				movNapStopCache.mu.Lock()
				d := movNapStopCache.until.Sub(b)
				movNapStopCache.mu.Unlock()
				if d < tc.wantMinWait || d > tc.wantMaxWait {
					t.Fatalf("429 until delta=%v not in [%v, %v]", d, tc.wantMinWait, tc.wantMaxWait)
				}
			})
		}

		// Non-200 error.
		upstreamGuard.resetAll()
		resetMovNapStopCache(t)
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return movResp(http.StatusBadGateway, "bad gateway", nil), nil
		}))
		if _, err := movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261007"); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
			t.Fatalf("expected HTTP 502 error, got %v", err)
		}

		// Transport error.
		upstreamGuard.resetAll()
		resetMovNapStopCache(t)
		swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}))
		if _, err := movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261007"); err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("expected transport error, got %v", err)
		}
	})
}

func movVallesSampleTrayectosJSON(desc string, stopID int) []byte {
	return []byte(fmt.Sprintf(`[{
		"ID_TRAYECTO": 1,
		"DESC_TRAYECTO": %q,
		"TrayectosDet": [
			{"ID_TRAYECTO":1,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":%d,"DESC_PARADA":"Fabra i Puig","MUNICIPIO":"BARCELONA","LATITUD":41.430,"LONGITUD":2.183}},
			{"ID_TRAYECTO":1,"SECUENCIA":20,"NKM_ORIGEN":14.5,"Parada":{"ID_PARADA":%d,"DESC_PARADA":"Sabadell Centre","MUNICIPIO":"SABADELL","LATITUD":41.546,"LONGITUD":2.108}}
		]
	}]`, desc, stopID, stopID+1))
}

func TestFetchMovVallesLineRoutesAndRefreshMovVallesStatic(t *testing.T) {
	prevLive := movLive.Load()
	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
	})

	t.Run("fetchMovVallesLineRoutes_3day_fallback_and_errors", func(t *testing.T) {
		p := &movPoller{minGap: movMinGap}
		movLive.Store(p)
		t.Cleanup(func() { movLive.Store(nil) })

		// Day 0 empty, day 1 returns valid route -> succeeds on 2nd attempt and calls p.ok().
		attempt := 0
		routes, err := fetchMovVallesLineRoutes(context.Background(), 297, func(ctx context.Context, path string) ([]byte, error) {
			attempt++
			if attempt == 1 {
				return []byte(`[{"numLinea":"297"}]`), nil
			}
			return movVallesSampleTrayectosJSON("(e1) BARCELONA - SABADELL", 12839), nil
		})
		if err != nil || len(routes) != 1 || attempt != 2 || p.okStreak != 1 {
			t.Fatalf("3-day fallback: routes=%d err=%v attempt=%d okStreak=%d", len(routes), err, attempt, p.okStreak)
		}

		// All 3 days empty -> errMovNoRoutes.
		emptyCalls := 0
		if _, err := fetchMovVallesLineRoutes(context.Background(), 297, func(ctx context.Context, path string) ([]byte, error) {
			emptyCalls++
			return []byte(`[{"numLinea":"297"}]`), nil
		}); !errors.Is(err, errMovNoRoutes) || emptyCalls != 3 {
			t.Fatalf("all-3-days empty: err=%v calls=%d", err, emptyCalls)
		}

		// Fetch error aborts immediately on day 0.
		errCalls := 0
		if _, err := fetchMovVallesLineRoutes(context.Background(), 297, func(ctx context.Context, path string) ([]byte, error) {
			errCalls++
			return nil, errMovRateLimited
		}); !errors.Is(err, errMovRateLimited) || errCalls != 1 {
			t.Fatalf("fetch error propagation: err=%v calls=%d", err, errCalls)
		}
	})

	t.Run("refreshMovVallesStatic_throttled_stale_reuse_progressive_save_and_cancel", func(t *testing.T) {
		p := &movPoller{minGap: movMinGap}
		movLive.Store(p)
		t.Cleanup(func() { movLive.Store(nil) })

		seeds := movVallesAllSeedLines()
		cachePath := filepath.Join(t.TempDir(), "valles_static.json")

		// 1) Canceled context on /es/moventis/ca/lines returns prev unchanged.
		prevStale := &movStatic{
			FetchedAt: time.Now().Add(-25 * time.Hour),
			Routes: map[int][]movRoute{
				seeds[0].ID: {{LineID: seeds[0].ID, Trayecto: 99, Desc: "STALE FALLBACK"}},
			},
		}
		cctx, cancelNow := context.WithCancel(context.Background())
		cancelNow()
		gotCanceled := refreshMovVallesStatic(cctx, cachePath, prevStale, func(ctx context.Context, path string) ([]byte, error) {
			return nil, ctx.Err()
		})
		if gotCanceled != prevStale {
			t.Fatalf("canceled lines fetch should return prev")
		}

		// 2) Placeholder /es/moventis/ca/lines triggers p.throttled(), stale prev route is reused on line error,
		// progressive save happens after 5 loaded lines, and context cancellation mid-loop saves partial cache.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var sawProgressiveSave bool
		loadedCount := 0
		staleLineID := seeds[0].ID

		res := refreshMovVallesStatic(ctx, cachePath, prevStale, func(ctx context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL"}]`), nil
			}
			// Fail staleLineID so it falls back to prevStale.Routes[staleLineID].
			if strings.Contains(path, fmt.Sprintf("/GetTrayectos/%d/", staleLineID)) {
				return nil, errors.New("upstream error")
			}
			// After 5 lines have loaded and progressive save ran, check cache file and cancel context.
			if loadedCount == 5 {
				if _, err := os.Stat(cachePath); err == nil {
					sawProgressiveSave = true
				}
				cancel()
				return nil, ctx.Err()
			}
			loadedCount++
			return movVallesSampleTrayectosJSON("(e1) BARCELONA - SABADELL", 12839+loadedCount*10), nil
		})
		if p.stats.Throttled != 0 {
			t.Fatalf("expected 0 throttles on valid lines response, throttled=%d", p.stats.Throttled)
		}
		if !sawProgressiveSave {
			t.Fatalf("expected progressive 5-line save to write %s", cachePath)
		}
		if len(res.Routes[staleLineID]) != 1 || res.Routes[staleLineID][0].Trayecto != 99 {
			t.Fatalf("expected stale fallback route for line %d, got %+v", staleLineID, res.Routes[staleLineID])
		}
		if len(res.Routes) != 6 { // 1 stale fallback + 5 loaded before cancel
			t.Fatalf("expected 6 routes in partial result after cancel, got %d", len(res.Routes))
		}
		if loadedDisk := loadMovVallesStaticCache(cachePath); loadedDisk == nil || len(loadedDisk.Routes) != 6 {
			t.Fatalf("expected partial cache persisted on cancel, got %+v", loadedDisk)
		}

		// 3) Valid /es/moventis/ca/lines updates line metadata and fresh prev routes are reused with 0 GetTrayectos calls.
		p.okStreak = 0
		freshPrev := &movStatic{
			FetchedAt: time.Now(),
			Routes:    map[int][]movRoute{},
		}
		for _, seed := range seeds {
			freshPrev.Routes[seed.ID] = []movRoute{{
				LineID: seed.ID, Trayecto: 1, Desc: seed.Name,
				Stops: []movStop{{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183}},
			}}
		}
		trayectosCalls := 0
		cachePath2 := filepath.Join(t.TempDir(), "valles_fresh.json")
		res2 := refreshMovVallesStatic(context.Background(), cachePath2, freshPrev, func(ctx context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(`[{"ID_LINEA":"297","COD_LINEA":"e1","DESC_LINEA":"UPDATED E1","COLOR":"#0A8BA0","TEXT_COLOR":"#FFF"}]`), nil
			}
			trayectosCalls++
			return nil, errors.New("unexpected GetTrayectos call")
		})
		if trayectosCalls != 0 {
			t.Fatalf("fresh prev should reuse all routes without GetTrayectos calls, got %d", trayectosCalls)
		}
		if res2.Lines[297].Name != "UPDATED E1" || p.okStreak != 1 {
			t.Fatalf("expected updated line metadata and p.ok(), line=%+v okStreak=%d", res2.Lines[297], p.okStreak)
		}
	})
}

func TestRunMovVallesStaticSyncBounded(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)

	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	t.Cleanup(func() {
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
	})

	// Pre-seed a fresh complete cache file at movVallesCachePath() so no HTTP fetch is triggered.
	seeds := movVallesAllSeedLines()
	s := &movStatic{
		FetchedAt: time.Now(),
		Lines:     map[int]movLine{},
		Routes:    map[int][]movRoute{},
	}
	for _, seed := range seeds {
		s.Lines[seed.ID] = seed
		s.Routes[seed.ID] = []movRoute{{
			LineID: seed.ID, Trayecto: 1, Desc: seed.Name,
			Stops: []movStop{
				{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183, Km: 0},
				{ID: 12840, Name: "Sabadell Centre", Lat: 41.546, Lon: 2.108, Km: 15},
			},
		}}
	}
	saveMovVallesStaticCache(movVallesCachePath(), s)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		runMovVallesStaticSync(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("runMovVallesStaticSync did not exit promptly on canceled context")
	}

	if v, ok := rtCatalog.Load(movVallesAgencyID); !ok || len(v.(*rtCatalogOp).Lines) != len(movVallesSeedLines) {
		t.Fatalf("expected runMovVallesStaticSync to publish Vallès catalog from fresh cache")
	}
}

func TestMovVallesFetchStaticPathFallbackUpstreamGuard(t *testing.T) {
	prevLive := movLive.Swap(nil)
	t.Cleanup(func() { movLive.Store(prevLive) })
	resetMovNapStopCache(t)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	randVal := 0.5
	guard := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return randVal },
	}
	prevGuard := upstreamGuard
	upstreamGuard = guard
	t.Cleanup(func() { upstreamGuard = prevGuard })

	backoffKey := "movnap:" + upstreamHostKey(movBase)
	var hits atomic.Int32

	// 1. HTTP 429 with HTTP-date Retry-After (+150s).
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		h := http.Header{}
		h.Set("Retry-After", now.Add(150*time.Second).Format(http.TimeFormat))
		return movResp(http.StatusTooManyRequests, "rate limited", h), nil
	}))
	before := time.Now()
	_, err := movVallesFetchStaticPath(context.Background(), "/es/moventis/ca/lines")
	if !errors.Is(err, errMovRateLimited) {
		t.Fatalf("429 HTTP-date: expected errMovRateLimited, got %v", err)
	}
	status, ra, hasRA := upstreamErrorMeta(err)
	if status != http.StatusTooManyRequests || !hasRA || ra != 150*time.Second {
		t.Fatalf("429 HTTP-date meta = (%d, %v, %v), want (429, 150s, true)", status, ra, hasRA)
	}
	if rem := guard.cooldownRemaining(backoffKey); rem != 150*time.Second {
		t.Fatalf("429 HTTP-date cooldownRemaining = %v, want 150s", rem)
	}
	movNapStopCache.mu.Lock()
	untilDelta := movNapStopCache.until.Sub(before)
	movNapStopCache.mu.Unlock()
	if untilDelta < 149*time.Second || untilDelta > 155*time.Second {
		t.Fatalf("429 HTTP-date movNapStopCache.until delta = %v, want ~150s", untilDelta)
	}

	// 2. Active cooldown short-circuits before sleeping or issuing HTTP requests.
	_, err = movVallesFetchStaticPath(context.Background(), "/es/moventis/ca/lines")
	if !errors.Is(err, errMovRateLimited) {
		t.Fatalf("cooldown short-circuit: expected errMovRateLimited, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cooldown short-circuit issued HTTP request: hits=%d, want 1", hits.Load())
	}

	// 3. HTTP 429 with delta-seconds Retry-After (120s) after cooldown expires.
	now = now.Add(151 * time.Second)
	movNapStopCache.mu.Lock()
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		h := http.Header{}
		h.Set("Retry-After", "120")
		return movResp(http.StatusTooManyRequests, "rate limited", h), nil
	}))
	_, err = movVallesFetchStaticPath(context.Background(), "/es/moventis/ca/lines")
	if !errors.Is(err, errMovRateLimited) {
		t.Fatalf("429 delta-seconds: expected errMovRateLimited, got %v", err)
	}
	status, ra, hasRA = upstreamErrorMeta(err)
	if status != http.StatusTooManyRequests || !hasRA || ra != 120*time.Second {
		t.Fatalf("429 delta-seconds meta = (%d, %v, %v), want (429, 120s, true)", status, ra, hasRA)
	}
	if rem := guard.cooldownRemaining(backoffKey); rem != 120*time.Second {
		t.Fatalf("429 delta-seconds cooldownRemaining = %v, want 120s", rem)
	}

	// 4. HTTP 503 exponential backoff across consecutive failures.
	guard.resetAll()
	movNapStopCache.mu.Lock()
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		return movResp(http.StatusServiceUnavailable, "unavailable", nil), nil
	}))
	// Attempt 1: Base=60s, Min=30s, rand=0.5 -> 45s.
	_, err = movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261216")
	if !isUpstreamRetryableError(err) || errors.Is(err, errMovRateLimited) {
		t.Fatalf("503 attempt 1: expected retryable upstreamHTTPError (not errMovRateLimited), got %v", err)
	}
	if rem := guard.cooldownRemaining(backoffKey); rem != 45*time.Second {
		t.Fatalf("503 attempt 1 cooldownRemaining = %v, want 45s", rem)
	}

	// Attempt 2 after cooldown expires: exp=120s, Min=30s, rand=0.5 -> 75s.
	now = now.Add(46 * time.Second)
	movNapStopCache.mu.Lock()
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	_, err = movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261216")
	if !isUpstreamRetryableError(err) {
		t.Fatalf("503 attempt 2: expected retryable upstreamHTTPError, got %v", err)
	}
	if rem := guard.cooldownRemaining(backoffKey); rem != 75*time.Second {
		t.Fatalf("503 attempt 2 cooldownRemaining = %v, want 75s", rem)
	}

	// 5. HTTP 200 resets upstreamGuard attempt counter.
	now = now.Add(76 * time.Second)
	movNapStopCache.mu.Lock()
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		return movResp(http.StatusOK, `[]`, nil), nil
	}))
	body, err := movVallesFetchStaticPath(context.Background(), "/es/moventis/ca/lines")
	if err != nil || string(body) != `[]` {
		t.Fatalf("200 reset: body=%q err=%v", string(body), err)
	}
	if guard.inCooldown(backoffKey) {
		t.Fatalf("200 reset: expected cooldown cleared")
	}
	// Next 503 should start back at attempt 1 (45s), not attempt 3 (135s).
	movNapStopCache.mu.Lock()
	movNapStopCache.until = time.Time{}
	movNapStopCache.mu.Unlock()
	swapMovHTTP(t, movRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return movResp(http.StatusServiceUnavailable, "unavailable", nil), nil
	}))
	_, err = movVallesFetchStaticPath(context.Background(), "/api/json/GetTrayectos/297/20261216")
	if !isUpstreamRetryableError(err) {
		t.Fatalf("post-200 503: expected retryable error, got %v", err)
	}
	if rem := guard.cooldownRemaining(backoffKey); rem != 45*time.Second {
		t.Fatalf("post-200 503 cooldownRemaining = %v, want 45s (reset to attempt 1)", rem)
	}
}

func TestRefreshMovVallesStaticAbortsOnThrottleAndRetryableErrors(t *testing.T) {
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevInter := movLleidaInterurbanStatic.Load()
	prevLive := movLive.Load()
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movLleidaInterurbanStatic.Store(prevInter)
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
	})

	makePrev := func() *movStatic {
		return &movStatic{
			FetchedAt: time.Now().Add(-25 * time.Hour), // stale so refresh attempts GetTrayectos
			Lines: map[int]movLine{
				297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL"},
				298: {ID: 298, Code: "e2.1", Name: "BARCELONA - TERRASSA"},
				178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
			},
			Routes: map[int][]movRoute{
				297: {{LineID: 297, Trayecto: 1, Desc: "OLD e1", Stops: []movStop{{ID: 1, Name: "A", Lat: 41.4, Lon: 2.1}, {ID: 2, Name: "B", Lat: 41.5, Lon: 2.1}}}},
				298: {{LineID: 298, Trayecto: 1, Desc: "OLD e2.1", Stops: []movStop{{ID: 3, Name: "C", Lat: 41.4, Lon: 2.0}, {ID: 4, Name: "D", Lat: 41.5, Lon: 2.0}}}},
				178: {{LineID: 178, Trayecto: 1, Desc: "OLD 120", Stops: []movStop{{ID: 5, Name: "E", Lat: 41.6, Lon: 0.6}, {ID: 6, Name: "F", Lat: 41.5, Lon: 0.7}}}},
			},
		}
	}

	const validLinesJSON = `[{"ID_LINEA":"297","COD_LINEA":"e1","DESC_LINEA":"BARCELONA - SABADELL","COLOR":"#0A8BA0","TEXT_COLOR":"#FFFFFF"}]`
	const throttledLinesJSON = `[{"ID_LINEA":"A","COD_LINEA":"A","DESC_LINEA":"A"}]`
	const validRouteJSON = `[{"ID_TRAYECTO":1,"DESC_TRAYECTO":"NEW e1","PRINCIPAL":"S","SENTIDO":"I","TrayectosDet":[{"ID_TRAYECTO":1,"SECUENCIA":1,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":12839,"DESC_PARADA":"Fabra i Puig","LATITUD":41.430,"LONGITUD":2.183}},{"ID_TRAYECTO":1,"SECUENCIA":2,"NKM_ORIGEN":16,"Parada":{"ID_PARADA":12840,"DESC_PARADA":"Sabadell Centre","LATITUD":41.546,"LONGITUD":2.108}}]}]`

	t.Run("lines_throttled_movLive_nil", func(t *testing.T) {
		movLive.Store(nil)
		resetMovNapStopCache(t)
		upstreamGuard.resetAll()
		t.Cleanup(upstreamGuard.resetAll)

		prev := makePrev()
		var routeCalls int
		before := time.Now()
		got := refreshMovVallesStatic(context.Background(), filepath.Join(t.TempDir(), "c.json"), prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(throttledLinesJSON), nil
			}
			routeCalls++
			return []byte(validRouteJSON), nil
		})
		if got != prev {
			t.Fatalf("expected prev returned unchanged on throttled /lines")
		}
		if routeCalls != 0 {
			t.Fatalf("expected 0 GetTrayectos calls after throttled /lines, got %d", routeCalls)
		}
		backoffKey := "movnap:" + upstreamHostKey(movBase)
		if !upstreamGuard.inCooldown(backoffKey) {
			t.Fatalf("expected upstreamGuard cooldown recorded when movLive is nil")
		}
		movNapStopCache.mu.Lock()
		untilDelta := movNapStopCache.until.Sub(before)
		movNapStopCache.mu.Unlock()
		if untilDelta < movBackoffMin/2-time.Second {
			t.Fatalf("expected movNapStopCache.until extended on throttle, got delta=%v", untilDelta)
		}
	})

	t.Run("lines_throttled_movLive_non_nil", func(t *testing.T) {
		p := &movPoller{minGap: movMinGap}
		movLive.Store(p)
		prev := makePrev()
		var routeCalls int
		got := refreshMovVallesStatic(context.Background(), filepath.Join(t.TempDir(), "c.json"), prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(throttledLinesJSON), nil
			}
			routeCalls++
			return []byte(validRouteJSON), nil
		})
		if got != prev {
			t.Fatalf("expected prev returned unchanged on throttled /lines")
		}
		if routeCalls != 0 {
			t.Fatalf("expected 0 GetTrayectos calls after throttled /lines, got %d", routeCalls)
		}
		if p.stats.Throttled != 1 || p.backoff != movBackoffMin {
			t.Fatalf("expected p.throttled() called: throttled=%d backoff=%v", p.stats.Throttled, p.backoff)
		}
	})

	t.Run("lines_fetch_429_and_503_abort", func(t *testing.T) {
		movLive.Store(nil)
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"rate_limited", fmt.Errorf("%w: %w", errMovRateLimited, &upstreamHTTPError{StatusCode: http.StatusTooManyRequests})},
			{"http_503", &upstreamHTTPError{StatusCode: http.StatusServiceUnavailable}},
			{"throttled", errMovThrottled},
		} {
			t.Run(tc.name, func(t *testing.T) {
				prev := makePrev()
				var routeCalls int
				got := refreshMovVallesStatic(context.Background(), filepath.Join(t.TempDir(), "c.json"), prev, func(_ context.Context, path string) ([]byte, error) {
					if path == "/es/moventis/ca/lines" {
						return nil, tc.err
					}
					routeCalls++
					return []byte(validRouteJSON), nil
				})
				if got != prev {
					t.Fatalf("expected prev returned unchanged on /lines error %v", tc.err)
				}
				if routeCalls != 0 {
					t.Fatalf("expected 0 GetTrayectos calls, got %d", routeCalls)
				}
			})
		}
	})

	t.Run("mid_loop_abort_zero_loaded_returns_prev", func(t *testing.T) {
		movLive.Store(nil)
		prev := makePrev()
		var routeCalls int
		cachePath := filepath.Join(t.TempDir(), "c.json")
		got := refreshMovVallesStatic(context.Background(), cachePath, prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(validLinesJSON), nil
			}
			routeCalls++
			return nil, fmt.Errorf("%w: %w", errMovRateLimited, &upstreamHTTPError{StatusCode: http.StatusTooManyRequests})
		})
		if got != prev {
			t.Fatalf("expected prev returned when 0 new routes loaded before 429 abort")
		}
		if routeCalls != 1 {
			t.Fatalf("expected loop to abort after 1 GetTrayectos call, got %d", routeCalls)
		}
		if loadMovVallesStaticCache(cachePath) != nil {
			t.Fatalf("expected cache not overwritten when 0 new routes loaded")
		}
	})

	t.Run("mid_loop_abort_partial_load_preserves_prev_routes", func(t *testing.T) {
		movLive.Store(nil)
		prev := makePrev()
		var routeCalls int
		cachePath := filepath.Join(t.TempDir(), "c.json")
		got := refreshMovVallesStatic(context.Background(), cachePath, prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(validLinesJSON), nil
			}
			routeCalls++
			if routeCalls == 1 {
				return []byte(validRouteJSON), nil
			}
			return nil, &upstreamHTTPError{StatusCode: http.StatusServiceUnavailable}
		})
		if routeCalls != 2 {
			t.Fatalf("expected loop to abort on 2nd line 503, got %d GetTrayectos calls", routeCalls)
		}
		if got == nil || got == prev {
			t.Fatalf("expected new *movStatic published when 1 route loaded before abort")
		}
		first := movVallesAllSeedLines()[0].ID // the only one read before the 503
		if len(got.Routes[first]) != 1 || got.Routes[first][0].Desc != "NEW e1" {
			t.Fatalf("expected refreshed route %d, got %+v", first, got.Routes[first])
		}
		if len(got.Routes[297]) != 1 || got.Routes[297][0].Desc != "OLD e1" {
			t.Fatalf("expected unrefreshed route 297 copied from prev, got %+v", got.Routes[297])
		}
		if len(got.Routes[298]) != 1 || got.Routes[298][0].Desc != "OLD e2.1" {
			t.Fatalf("expected unrefreshed route 298 copied from prev, got %+v", got.Routes[298])
		}
		if len(got.Routes[178]) != 1 || got.Routes[178][0].Desc != "OLD 120" {
			t.Fatalf("expected unrefreshed route 178 copied from prev, got %+v", got.Routes[178])
		}
		disk := loadMovVallesStaticCache(cachePath)
		if disk == nil || len(disk.Routes[first]) != 1 || len(disk.Routes[297]) != 1 || len(disk.Routes[298]) != 1 || len(disk.Routes[178]) != 1 {
			t.Fatalf("expected persisted cache to contain refreshed + prev routes, got %+v", disk)
		}
	})
}

func TestBuildRailLineScheduleMoventisVallesAndLleidaDelegation(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("ARRIBO_GTFS_DIR", tmpDir)
	sharedRailTT.close()
	t.Cleanup(func() { sharedRailTT.close() })

	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	gencatFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"GC,Generalitat,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_E1,GC,e1,Barcelona - Sabadell,3\n" +
			"R_120,GC,L0425,Lleida - L'Albagés,3\n" +
			"R_121,GC,L0271,Lleida - El Cogul,3\n" +
			"R_122,GC,L0756,Lleida - Torres de Segre,3\n" +
			"R_401,GC,L0755,Alcarràs - Torres de Segre,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"GE1_1,Fabra i Puig,41.430,2.183,0,\n" +
			"GE1_2,Sabadell,41.546,2.108,0,\n" +
			"GL_1,Lleida Estació,41.617,0.620,0,\n" +
			"GL_2,Destí Lleida,41.450,0.740,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R_E1,SVC_WD,T_E1_1,Sabadell,0\n" +
			"R_120,SVC_WD,T_120_1,L'Albagés,0\n" +
			"R_121,SVC_WD,T_121_1,El Cogul,0\n" +
			"R_122,SVC_WD,T_122_1,Torres de Segre,0\n" +
			"R_401,SVC_WD,T_401_1,Torres de Segre,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_E1_1,07:15:00,07:15:00,GE1_1,1\n" +
			"T_E1_1,07:45:00,07:45:00,GE1_2,2\n" +
			"T_120_1,08:05:00,08:05:00,GL_1,1\n" +
			"T_120_1,08:35:00,08:35:00,GL_2,2\n" +
			"T_121_1,09:10:00,09:10:00,GL_1,1\n" +
			"T_121_1,09:40:00,09:40:00,GL_2,2\n" +
			"T_122_1,10:15:00,10:15:00,GL_1,1\n" +
			"T_122_1,10:45:00,10:45:00,GL_2,2\n" +
			"T_401_1,11:20:00,11:20:00,GL_1,1\n" +
			"T_401_1,11:50:00,11:50:00,GL_2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WD,1,1,1,1,1,0,0,20260101,20261231\n",
	}
	importTestTimetableInDir(t, tmpDir, gencatBusAgencyID, gencatFeed)

	lleidaUrbanFeed := map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"LL,Autobusos de Lleida,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type\n" +
			"R_U1,LL,1,INTERIOR,3\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"LU1,Estació,41.620,0.630,0,\n" +
			"LU2,Ricard Vinyes,41.615,0.618,0,\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id\n" +
			"R_U1,SVC_WD,T_U1_1,Interior,0\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T_U1_1,06:30:00,06:30:00,LU1,1\n" +
			"T_U1_1,06:45:00,06:45:00,LU2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"SVC_WD,1,1,1,1,1,0,0,20260101,20261231\n",
	}
	importTestTimetableInDir(t, tmpDir, movLleidaAgencyID, lleidaUrbanFeed)

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "e1", DisplayCode: "e1", Name: "Barcelona - Sabadell"},
			{Code: "L0425", DisplayCode: "L0425", Name: "Lleida - L'Albagés"},
			{Code: "L0271", DisplayCode: "L0271", Name: "Lleida - El Cogul"},
			{Code: "L0756", DisplayCode: "L0756", Name: "Lleida - Torres de Segre"},
			{Code: "L0755", DisplayCode: "L0755", Name: "Alcarràs - Torres de Segre"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":    {Code: "e1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GE1_1", Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183}, {ID: "GE1_2", Name: "Sabadell", Lat: 41.546, Lon: 2.108}}}}},
			"L0425": {Code: "L0425", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GL_1", Name: "Lleida Estació", Lat: 41.617, Lon: 0.620}, {ID: "GL_2", Name: "L'Albagés", Lat: 41.450, Lon: 0.740}}}}},
			"L0271": {Code: "L0271", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GL_1", Name: "Lleida Estació", Lat: 41.617, Lon: 0.620}, {ID: "GL_2", Name: "El Cogul", Lat: 41.450, Lon: 0.740}}}}},
			"L0756": {Code: "L0756", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GL_1", Name: "Lleida Estació", Lat: 41.617, Lon: 0.620}, {ID: "GL_2", Name: "Torres de Segre", Lat: 41.450, Lon: 0.740}}}}},
			"L0755": {Code: "L0755", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GL_1", Name: "Alcarràs", Lat: 41.617, Lon: 0.620}, {ID: "GL_2", Name: "Torres de Segre", Lat: 41.450, Lon: 0.740}}}}},
		},
	})

	wed := time.Date(2026, 12, 16, 12, 0, 0, 0, madrid)
	vallesOp := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "e1", Name: "BARCELONA - SABADELL"},
			{Code: "L1", Name: "SANT CUGAT L1"},
			{Code: "CV1", Name: "CERDANYOLA: CAP CANALETES - CAN COLL"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":  {Code: "e1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "12839", Lat: 41.430, Lon: 2.183}, {ID: "12840", Lat: 41.546, Lon: 2.108}}}}},
			"L1":  {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "9072", Lat: 41.473, Lon: 2.086}}}}},
			"CV1": {Code: "CV1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "27358", Lat: 41.491, Lon: 2.141}}}}},
		},
	}

	firstWeekdayTime := func(out *Obj) string {
		dirs, _ := out.Get("directions").([]any)
		if len(dirs) == 0 {
			return ""
		}
		days, _ := dirs[0].(*Obj).Get("days").(*Obj)
		wk, _ := days.Get("weekday").(*Obj)
		return wk.Str("first")
	}

	e1Sched := buildRailLineSchedule(context.Background(), movVallesOperator, vallesOp, "e1", "", wed)
	if e1Sched == nil {
		t.Fatal("expected moventis_valles:e1 to delegate to gencat_bus timetable")
	}
	if got := firstWeekdayTime(e1Sched); got != "07:15" {
		t.Fatalf("moventis_valles:e1 first weekday = %q, want 07:15", got)
	}
	if e1Sched.Str("source") != "gtfs_timetable" {
		t.Fatalf("moventis_valles:e1 source = %q, want gtfs_timetable", e1Sched.Str("source"))
	}

	// Sant Cugat urban line without gencat_bus counterpart must return nil (HTTP 404).
	if l1Sched := buildRailLineSchedule(context.Background(), movVallesOperator, vallesOp, "L1", "", wed); l1Sched != nil {
		t.Fatalf("expected nil schedule for unmatched Sant Cugat L1, got %s", toJSON(l1Sched))
	}
	// Cerdanyola urban line without gencat_bus counterpart must return nil (HTTP 404).
	if cv1Sched := buildRailLineSchedule(context.Background(), movVallesOperator, vallesOp, "CV1", "", wed); cv1Sched != nil {
		t.Fatalf("expected nil schedule for unmatched Cerdanyola CV1, got %s", toJSON(cv1Sched))
	}

	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "1", Name: "INTERIOR"},
			{Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
			{Code: "121", Name: "LLEIDA - EL COGUL"},
			{Code: "122", Name: "LLEIDA - TORRES DE SEGRE"},
			{Code: "401", Name: "ALCARRÀS - TORRES DE SEGRE"},
		},
		Profiles: map[string]*rtLineProfile{
			"1":   {Code: "1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "LU1", Lat: 41.620, Lon: 0.630}, {ID: "LU2", Lat: 41.615, Lon: 0.618}}}}},
			"120": {Code: "120", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "55001", Lat: 41.617, Lon: 0.620}, {ID: "55002", Lat: 41.450, Lon: 0.740}}}}},
			"121": {Code: "121", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "55001", Lat: 41.617, Lon: 0.620}, {ID: "55003", Lat: 41.450, Lon: 0.740}}}}},
			"122": {Code: "122", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "55001", Lat: 41.617, Lon: 0.620}, {ID: "55004", Lat: 41.450, Lon: 0.740}}}}},
			"401": {Code: "401", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "55001", Lat: 41.617, Lon: 0.620}, {ID: "55005", Lat: 41.450, Lon: 0.740}}}}},
		},
	}

	var lleidaOperator operatorInfo
	for _, op := range moventisNapOperators {
		if op.ID == movLleidaAgencyID {
			lleidaOperator = op
			break
		}
	}

	// Urban Lleida line 1 stays on NAP 1579.
	u1Sched := buildRailLineSchedule(context.Background(), lleidaOperator, lleidaOp, "1", "", wed)
	if u1Sched == nil || firstWeekdayTime(u1Sched) != "06:30" {
		t.Fatalf("expected urban moventis_lleida:1 to stay on NAP 1579 (06:30), got %v", u1Sched)
	}

	// All 4 Lleida interurban codes delegate to gencat_bus via gencatBusScheduleAliases.
	for code, wantFirst := range map[string]string{
		"120": "08:05",
		"121": "09:10",
		"122": "10:15",
		"401": "11:20",
	} {
		out := buildRailLineSchedule(context.Background(), lleidaOperator, lleidaOp, code, "", wed)
		if out == nil {
			t.Fatalf("expected moventis_lleida:%s to delegate to gencat_bus", code)
		}
		if got := firstWeekdayTime(out); got != wantFirst {
			t.Fatalf("moventis_lleida:%s first weekday = %q, want %q", code, got, wantFirst)
		}
	}
}

func TestMoventisVallesAndLleidaScheduledRealNDepartures(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "1")

	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{RouteIDs: []string{"297"}, Code: "e1", Name: "BARCELONA - SABADELL"}},
	})
	t.Cleanup(func() {
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	})

	now := time.Now()
	movNapStopCache.mu.Lock()
	movNapStopCache.entries["12964"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 297, Headsign: "SABADELL", EtaSec: 720, RealTime: false}},
	}
	movNapStopCache.entries["55010"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 178, Headsign: "L'ALBAGÉS", EtaSec: 1200, RealTime: false}},
	}
	movNapStopCache.mu.Unlock()
	lleidaStopCache.mu.Lock()
	lleidaStopCache.entries["9001"] = lleidaStopCacheEntry{
		at:       now,
		arrivals: []lleidaArrival{{LineCode: "1", Headsign: "INTERIOR", EtaSec: 600, RealTime: false}},
	}
	lleidaStopCache.mu.Unlock()
	t.Cleanup(func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "12964")
		delete(movNapStopCache.entries, "55010")
		movNapStopCache.mu.Unlock()
		lleidaStopCache.mu.Lock()
		delete(lleidaStopCache.entries, "9001")
		lleidaStopCache.mu.Unlock()
	})

	assertScheduledRow := func(label string, out *Obj) {
		t.Helper()
		if out == nil {
			t.Fatalf("%s: expected non-nil scheduled departures response", label)
		}
		deps, _ := out.Get("departures").([]any)
		if len(deps) != 1 {
			t.Fatalf("%s: expected 1 departure, got %d", label, len(deps))
		}
		dep := deps[0].(*Obj)
		if dep.Get("isRealTime") != false || dep.Get("isTheoretical") != true {
			t.Fatalf("%s: expected isRealTime=false isTheoretical=true, got %s", label, toJSON(dep))
		}
		if dep.Str("delayStatus") != "scheduled" || dep.Str("delayBadgeText") != "Horari" {
			t.Fatalf("%s: expected delayStatus=scheduled delayBadgeText=Horari, got %s", label, toJSON(dep))
		}
	}

	vOut := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "12964", Name: "Sabadell"}, "e1", "0", now)
	assertScheduledRow("moventis_valles:e1 real:N", vOut)

	lInterOut := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "55010", Name: "Lleida Estació"}, "120", "0", now)
	assertScheduledRow("moventis_lleida:120 real:N", lInterOut)

	// Urban Lleida line 1 must still return nil when only real:N rows exist so it falls back to NAP 1579 GTFS.
	if lUrbanOut := lleidaLiveDepartures(context.Background(), rtLineStop{ID: "9001", Name: "Estació"}, "1", "0", now); lUrbanOut != nil {
		t.Fatalf("expected nil fallback for urban moventis_lleida:1 with only real:N rows, got %s", toJSON(lUrbanOut))
	}
}

func TestRailDeparturesMoventisVallesAndLleidaNever500(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "0")
	t.Setenv("ARRIBO_MOVENTIS_ALL", "0")

	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "e1", DisplayCode: "e1", Name: "Barcelona - Sabadell"},
			{Code: "L0425", DisplayCode: "L0425", Name: "Lleida - L'Albagés"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":    {Code: "e1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GC_E1_STOP", Name: "Sabadell", Lat: 41.5461, Lon: 2.1081}}}}},
			"L0425": {Code: "L0425", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "GC_120_STOP", Name: "Lleida Estació", Lat: 41.6171, Lon: 0.6201}}}}},
		},
	})

	vallesOp := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"297"}, Code: "e1", Name: "BARCELONA - SABADELL"},
			{RouteIDs: []string{"24"}, Code: "L1", Name: "SANT CUGAT L1"},
			{RouteIDs: []string{"719"}, Code: "CV1", Name: "CERDANYOLA: CAP CANALETES - CAN COLL"},
		},
		Profiles: map[string]*rtLineProfile{
			"e1":  {Code: "e1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "12964", Name: "Sabadell", Lat: 41.5460, Lon: 2.1080}}}}},
			"L1":  {Code: "L1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "9072", Name: "Sant Cugat", Lat: 41.4730, Lon: 2.0860}}}}},
			"CV1": {Code: "CV1", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "27358", Name: "Pl. Marconi", Lat: 41.4912, Lon: 2.1407}}}}},
		},
	}
	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"178"}, Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
		},
		Profiles: map[string]*rtLineProfile{
			"120": {Code: "120", Directions: []rtLineDirection{{DirectionID: 0, Stops: []*rtLineStop{{ID: "55001", Name: "Lleida Estació", Lat: 41.6170, Lon: 0.6200}}}}},
		},
	}

	var lleidaOperator operatorInfo
	for _, op := range moventisNapOperators {
		if op.ID == movLleidaAgencyID {
			lleidaOperator = op
			break
		}
	}

	callDepartures := func(s *Server, info operatorInfo, op *rtCatalogOp, code, stopID string) *xres {
		q := &xreq{method: "GET", params: O("stopId", stopID), query: O(), r: &http.Request{Header: http.Header{}}}
		res := &xres{h: http.Header{}, req: q, status: 200}
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		s.railDepartures(q, res, info, op, code)
		return res
	}

	t.Run("gencat_bus_fallback_serves_200_with_official_departures", func(t *testing.T) {
		s := &Server{w: newWorld("test")}
		var queriedAgency, queriedCode, queriedStop string
		futureUnix := float64(time.UnixMilli(nowMs()).Add(15 * time.Minute).Unix())
		s.historyQueryFn = func(_ context.Context, opName string, args any, _ float64) (any, error) {
			a := args.(*Obj)
			queriedAgency = a.Str("agencyId")
			queriedCode = a.Str("code")
			queriedStop = a.Str("stopId")
			return O("departures", []any{
				O("tripId", "T1", "headsign", "Sabadell", "directionId", float64(0), "departUnix", futureUnix, "stopId", queriedStop, "platform", ""),
			}), nil
		}

		res := callDepartures(s, movVallesOperator, vallesOp, "e1", "12964")
		if res.status != 0 && res.status != 200 {
			t.Fatalf("expected HTTP 200, got %d (%s)", res.status, string(res.body))
		}
		if queriedAgency != gencatBusAgencyID || queriedCode != "e1" || queriedStop != "GC_E1_STOP" {
			t.Fatalf("expected gencat_bus fallback query, got agency=%q code=%q stop=%q", queriedAgency, queriedCode, queriedStop)
		}
		if !strings.Contains(string(res.body), gencatBusAttribution) {
			t.Fatalf("expected gencatBusAttribution in body: %s", string(res.body))
		}

		res120 := callDepartures(s, lleidaOperator, lleidaOp, "120", "55001")
		if res120.status != 0 && res120.status != 200 {
			t.Fatalf("expected HTTP 200 for moventis_lleida:120, got %d (%s)", res120.status, string(res120.body))
		}
		if queriedAgency != gencatBusAgencyID || queriedCode != "L0425" || queriedStop != "GC_120_STOP" {
			t.Fatalf("expected gencat_bus L0425 fallback query, got agency=%q code=%q stop=%q", queriedAgency, queriedCode, queriedStop)
		}
	})

	t.Run("gencat_bus_error_or_unmatched_line_returns_empty_200_never_500", func(t *testing.T) {
		s := &Server{w: newWorld("test")}
		s.historyQueryFn = func(_ context.Context, _ string, _ any, _ float64) (any, error) {
			return nil, errors.New("gencat_bus.db missing")
		}

		resValles := callDepartures(s, movVallesOperator, vallesOp, "e1", "12964")
		if resValles.status != 0 && resValles.status != 200 {
			t.Fatalf("expected HTTP 200 even when gencat_bus DB errors, got %d (%s)", resValles.status, string(resValles.body))
		}
		if !strings.Contains(string(resValles.body), `"departures":[]`) || !strings.Contains(string(resValles.body), movVallesAttribution) {
			t.Fatalf("expected empty departures with movVallesAttribution, got %s", string(resValles.body))
		}

		resSantCugat := callDepartures(s, movVallesOperator, vallesOp, "L1", "9072")
		if resSantCugat.status != 0 && resSantCugat.status != 200 {
			t.Fatalf("expected HTTP 200 for unmatched Sant Cugat L1, got %d (%s)", resSantCugat.status, string(resSantCugat.body))
		}
		if !strings.Contains(string(resSantCugat.body), `"departures":[]`) {
			t.Fatalf("expected empty departures for Sant Cugat L1, got %s", string(resSantCugat.body))
		}

		resCerdanyola := callDepartures(s, movVallesOperator, vallesOp, "CV1", "27358")
		if resCerdanyola.status != 0 && resCerdanyola.status != 200 {
			t.Fatalf("expected HTTP 200 for unmatched Cerdanyola CV1, got %d (%s)", resCerdanyola.status, string(resCerdanyola.body))
		}
		if !strings.Contains(string(resCerdanyola.body), `"departures":[]`) || !strings.Contains(string(resCerdanyola.body), movVallesAttribution) {
			t.Fatalf("expected empty departures with movVallesAttribution for Cerdanyola CV1, got %s", string(resCerdanyola.body))
		}

		res120 := callDepartures(s, lleidaOperator, lleidaOp, "120", "55001")
		if res120.status != 0 && res120.status != 200 {
			t.Fatalf("expected HTTP 200 for moventis_lleida:120 on DB error, got %d (%s)", res120.status, string(res120.body))
		}
		if !strings.Contains(string(res120.body), `"departures":[]`) || !strings.Contains(string(res120.body), lleidaAttribution) {
			t.Fatalf("expected empty departures with lleidaAttribution, got %s", string(res120.body))
		}
	})
}

func TestLleidaInterurbanCatalogDedupAndGencatGeometry(t *testing.T) {
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	curvedRoad := [][2]float64{
		{41.6170, 0.6200},
		{41.5800, 0.6500},
		{41.5400, 0.6800},
		{41.5000, 0.7100},
		{41.4500, 0.7400},
	}
	mkGencatProf := func(code string) *rtLineProfile {
		return &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID:       0,
				GeometryFromStops: false,
				Geometry:          curvedRoad,
				Stops: []*rtLineStop{
					{ID: code + "_1", Lat: 41.6170, Lon: 0.6200},
					{ID: code + "_2", Lat: 41.4500, Lon: 0.7400},
				},
			}},
		}
	}
	rtCatalog.Store(gencatBusAgencyID, &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L0425", DisplayCode: "L0425", Name: "Lleida - L'Albagés"},
			{Code: "L0271", DisplayCode: "L0271", Name: "Lleida - El Cogul"},
			{Code: "L0756", DisplayCode: "L0756", Name: "Lleida - Torres de Segre"},
			{Code: "L0755", DisplayCode: "L0755", Name: "Alcarràs - Torres de Segre"},
			{Code: "L0425_FAR", DisplayCode: "L0425", Name: "Distant unrelated L0425"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0425": mkGencatProf("L0425"),
			"L0271": mkGencatProf("L0271"),
			"L0756": mkGencatProf("L0756"),
			"L0755": mkGencatProf("L0755"),
			"L0425_FAR": {
				Code: "L0425_FAR",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Stops: []*rtLineStop{
						{ID: "FAR_1", Lat: 42.1000, Lon: 2.8000},
						{ID: "FAR_2", Lat: 42.1200, Lon: 2.8200},
					},
				}},
			},
		},
	})

	mkLleidaProf := func(code string) *rtLineProfile {
		return &rtLineProfile{
			Code: code,
			Directions: []rtLineDirection{{
				DirectionID:       0,
				GeometryFromStops: true,
				Geometry:          [][2]float64{{41.6170, 0.6200}, {41.4500, 0.7400}},
				Stops: []*rtLineStop{
					{ID: code + "_S1", Lat: 41.6170, Lon: 0.6200},
					{ID: code + "_S2", Lat: 41.4500, Lon: 0.7400},
				},
			}},
		}
	}
	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
			{Code: "121", Name: "LLEIDA - EL COGUL"},
			{Code: "122", Name: "LLEIDA - TORRES DE SEGRE"},
			{Code: "401", Name: "ALCARRÀS - TORRES DE SEGRE"},
		},
		Profiles: map[string]*rtLineProfile{
			"120": mkLleidaProf("120"),
			"121": mkLleidaProf("121"),
			"122": mkLleidaProf("122"),
			"401": mkLleidaProf("401"),
		},
	}

	// Verify road-shape geometry enrichment upgrades all 4 Lleida interurban lines to gtfs_shape.
	for _, code := range []string{"120", "121", "122", "401"} {
		prof := lleidaOp.Profiles[code]
		enrichMovProfileWithGencatGeometry(code, prof)
		if prof.Directions[0].GeometryFromStops {
			t.Fatalf("expected moventis_lleida:%s GeometryFromStops=false (gtfs_shape) after enrichment", code)
		}
		if len(prof.Directions[0].Geometry) < 4 {
			t.Fatalf("expected curved road geometry (>= 4 pts) for moventis_lleida:%s, got %d", code, len(prof.Directions[0].Geometry))
		}
	}

	rtCatalog.Store(movLleidaAgencyID, lleidaOp)
	lines, _ := railCatalog()
	seen := map[string]bool{}
	for _, x := range lines {
		l := x.(*Obj)
		seen[l.Str("lineRef")] = true
	}

	for _, want := range []string{"moventis_lleida:120", "moventis_lleida:121", "moventis_lleida:122", "moventis_lleida:401"} {
		if !seen[want] {
			t.Fatalf("expected %s in railCatalog", want)
		}
	}
	for _, dup := range []string{"gencat_bus:L0425", "gencat_bus:L0271", "gencat_bus:L0756", "gencat_bus:L0755"} {
		if seen[dup] {
			t.Fatalf("expected overlapping %s to be deduplicated from railCatalog", dup)
		}
	}
	if !seen["gencat_bus:L0425_FAR"] {
		t.Fatalf("expected distant unrelated gencat_bus:L0425_FAR to remain in railCatalog (proximity guard)")
	}
}

func makeTestMovVallesGencatCatalog(e1Road, l120Road [][2]float64) *rtCatalogOp {
	return &rtCatalogOp{
		AgencyID: gencatBusAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{Code: "L0297", DisplayCode: "e1", Name: "(e1) Barcelona - Sabadell"},
			{Code: "L0120", DisplayCode: "120", Name: "(120) Lleida - L'Albagés"},
		},
		Profiles: map[string]*rtLineProfile{
			"L0297": {
				Code: "L0297",
				Directions: []rtLineDirection{{
					DirectionID:       0,
					GeometryFromStops: false,
					Geometry:          e1Road,
					Stops: []*rtLineStop{
						{ID: "g1", Lat: 41.4300, Lon: 2.1830},
						{ID: "g2", Lat: 41.5460, Lon: 2.1080},
					},
				}},
			},
			"L0120": {
				Code: "L0120",
				Directions: []rtLineDirection{{
					DirectionID:       0,
					GeometryFromStops: false,
					Geometry:          l120Road,
					Stops: []*rtLineStop{
						{ID: "l1", Lat: 41.6170, Lon: 0.6200},
						{ID: "l2", Lat: 41.4500, Lon: 0.7400},
					},
				}},
			},
		},
	}
}

func makeMovVallesSeedTrayectosJSON(seed movLine) []byte {
	lat1, lon1 := 41.4300, 2.1830
	lat2, lon2 := 41.5460, 2.1080
	if seed.ID == 178 {
		lat1, lon1 = 41.6170, 0.6200
		lat2, lon2 = 41.4500, 0.7400
	}
	return []byte(fmt.Sprintf(`[{
		"ID_TRAYECTO": 1,
		"DESC_TRAYECTO": %q,
		"TrayectosDet": [
			{"ID_TRAYECTO":1,"SECUENCIA":10,"NKM_ORIGEN":0,"Parada":{"ID_PARADA":%d,"DESC_PARADA":"Origin","MUNICIPIO":"BARCELONA","LATITUD":%.4f,"LONGITUD":%.4f}},
			{"ID_TRAYECTO":1,"SECUENCIA":20,"NKM_ORIGEN":14.5,"Parada":{"ID_PARADA":%d,"DESC_PARADA":"Dest","MUNICIPIO":"SABADELL","LATITUD":%.4f,"LONGITUD":%.4f}}
		]
	}]`, seed.Name, seed.ID*10+1, lat1, lon1, seed.ID*10+2, lat2, lon2))
}

func TestRefreshMovVallesStaticColdLoadLinearEnrichmentAndIdenticalCatalog(t *testing.T) {
	prevLive := movLive.Swap(nil)
	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	movVallesProfileCache.reset()
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movLleidaInterurbanStatic.Store(prevInter)
		movVallesProfileCache.reset()
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	e1Road := [][2]float64{
		{41.4300, 2.1830},
		{41.4600, 2.1650},
		{41.4950, 2.1400},
		{41.5250, 2.1200},
		{41.5460, 2.1080},
	}
	l120Road := [][2]float64{
		{41.6170, 0.6200},
		{41.5750, 0.6500},
		{41.5300, 0.6800},
		{41.4900, 0.7100},
		{41.4500, 0.7400},
	}
	rtCatalog.Store(gencatBusAgencyID, makeTestMovVallesGencatCatalog(e1Road, l120Road))
	rtCatalog.Delete(movVallesAgencyID)
	rtCatalog.Delete(movLleidaAgencyID)

	seeds := movVallesAllSeedLines()
	seedByID := make(map[int]movLine, len(seeds))
	for _, seed := range seeds {
		seedByID[seed.ID] = seed
	}

	enrichBefore := movVallesEnrichCalls.Load()
	publishBefore := movVallesPublishCalls.Load()
	saveBefore := movVallesSaveCalls.Load()

	var sawProgressiveCatalog bool
	fetchedLines := 0
	cachePath := filepath.Join(t.TempDir(), "valles_cold.json")
	got := refreshMovVallesStatic(context.Background(), cachePath, nil, func(_ context.Context, path string) ([]byte, error) {
		if path == "/es/moventis/ca/lines" {
			return []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL - CASTELLAR DEL VALLÈS"}]`), nil
		}
		if fetchedLines == 5 {
			if v, ok := rtCatalog.Load(movVallesAgencyID); ok {
				if op := v.(*rtCatalogOp); len(op.Lines) == 5 {
					sawProgressiveCatalog = true
				}
			}
		}
		parts := strings.Split(strings.TrimPrefix(path, "/api/json/GetTrayectos/"), "/")
		id, err := strconv.Atoi(parts[0])
		if err != nil {
			return nil, err
		}
		fetchedLines++
		return makeMovVallesSeedTrayectosJSON(seedByID[id]), nil
	})

	enrichCalls := movVallesEnrichCalls.Load() - enrichBefore
	publishCalls := movVallesPublishCalls.Load() - publishBefore
	saveCalls := movVallesSaveCalls.Load() - saveBefore

	if !sawProgressiveCatalog {
		t.Fatalf("expected progressive 5-line publish to expose first 5 lines in rtCatalog during cold load")
	}
	if enrichCalls != int64(len(seeds)) {
		t.Fatalf("expected exactly %d enrichment calls (O(N)) during cold load, got %d", len(seeds), enrichCalls)
	}
	wantFlushes := int64(len(seeds)/5 + 1)
	if publishCalls != wantFlushes {
		t.Fatalf("expected %d progressive+final publishes during cold load, got %d", wantFlushes, publishCalls)
	}
	if saveCalls != wantFlushes {
		t.Fatalf("expected %d progressive+final disk saves during cold load, got %d", wantFlushes, saveCalls)
	}

	// Verify published catalogs match a fresh uncached build identically.
	pubValles, ok := rtCatalog.Load(movVallesAgencyID)
	if !ok {
		t.Fatalf("expected moventis_valles published in rtCatalog")
	}
	pubLleida, ok := rtCatalog.Load(movLleidaAgencyID)
	if !ok {
		t.Fatalf("expected moventis_lleida published in rtCatalog")
	}
	vallesOp := pubValles.(*rtCatalogOp)
	lleidaOp := pubLleida.(*rtCatalogOp)
	if vallesOp.Profiles["e1"].Directions[0].GeometryFromStops {
		t.Fatalf("expected e1 to be enriched with gencat_bus road shape")
	}
	if lleidaOp.Profiles["120"].Directions[0].GeometryFromStops {
		t.Fatalf("expected 120 to be enriched with gencat_bus road shape")
	}

	movVallesProfileCache.reset()
	freshValles := buildMovCatalogFromStatic(movVallesAgencyID, movVallesSeedLines, got)
	freshLleida := buildMovCatalogFromStatic(movLleidaAgencyID, movLleidaInterurbanSeedLines, got)
	if !reflect.DeepEqual(vallesOp, freshValles) {
		t.Fatalf("cached progressive moventis_valles catalog differs from fresh uncached build")
	}
	if !reflect.DeepEqual(lleidaOp, freshLleida) {
		t.Fatalf("cached progressive moventis_lleida catalog differs from fresh uncached build")
	}
}

func TestRefreshMovVallesStaticWarmRefreshSinglePublishAndSave(t *testing.T) {
	prevLive := movLive.Swap(nil)
	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		movLive.Store(prevLive)
		movLleidaInterurbanStatic.Store(prevInter)
		movVallesProfileCache.reset()
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	seeds := movVallesAllSeedLines()
	seedByID := make(map[int]movLine, len(seeds))
	for _, seed := range seeds {
		seedByID[seed.ID] = seed
	}
	makeCompleteStalePrev := func() *movStatic {
		prev := &movStatic{
			FetchedAt: time.Now().Add(-25 * time.Hour),
			Lines:     map[int]movLine{},
			Routes:    map[int][]movRoute{},
		}
		for _, seed := range seeds {
			prev.Lines[seed.ID] = seed
			prev.Routes[seed.ID] = []movRoute{{
				LineID: seed.ID, Trayecto: 1, Desc: "OLD " + seed.Code,
				Stops: []movStop{
					{ID: seed.ID*10 + 1, Name: "Old A", Lat: 41.430, Lon: 2.183},
					{ID: seed.ID*10 + 2, Name: "Old B", Lat: 41.546, Lon: 2.108},
				},
			}}
		}
		return prev
	}

	t.Run("completion_publishes_and_saves_once", func(t *testing.T) {
		movVallesProfileCache.reset()
		prev := makeCompleteStalePrev()
		publishMovVallesAndLleidaStatic(prev)

		enrichBefore := movVallesEnrichCalls.Load()
		publishBefore := movVallesPublishCalls.Load()
		saveBefore := movVallesSaveCalls.Load()

		cachePath := filepath.Join(t.TempDir(), "valles_warm.json")
		got := refreshMovVallesStatic(context.Background(), cachePath, prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL - CASTELLAR DEL VALLÈS"}]`), nil
			}
			parts := strings.Split(strings.TrimPrefix(path, "/api/json/GetTrayectos/"), "/")
			id, err := strconv.Atoi(parts[0])
			if err != nil {
				return nil, err
			}
			return makeMovVallesSeedTrayectosJSON(seedByID[id]), nil
		})
		if got == nil || len(got.Routes) != len(seeds) {
			t.Fatalf("expected all %d routes refreshed, got %v", len(seeds), got)
		}
		if gotPub := movVallesPublishCalls.Load() - publishBefore; gotPub != 1 {
			t.Fatalf("expected 1 publish on warm refresh completion, got %d", gotPub)
		}
		if gotSave := movVallesSaveCalls.Load() - saveBefore; gotSave != 1 {
			t.Fatalf("expected 1 disk save on warm refresh completion, got %d", gotSave)
		}
		if gotEnrich := movVallesEnrichCalls.Load() - enrichBefore; gotEnrich != int64(len(seeds)) {
			t.Fatalf("expected %d enrichments on warm refresh completion, got %d", len(seeds), gotEnrich)
		}
	})

	t.Run("rate_limit_abort_publishes_and_saves_once", func(t *testing.T) {
		movVallesProfileCache.reset()
		prev := makeCompleteStalePrev()
		publishMovVallesAndLleidaStatic(prev)

		enrichBefore := movVallesEnrichCalls.Load()
		publishBefore := movVallesPublishCalls.Load()
		saveBefore := movVallesSaveCalls.Load()

		fetched := 0
		cachePath := filepath.Join(t.TempDir(), "valles_warm_abort.json")
		got := refreshMovVallesStatic(context.Background(), cachePath, prev, func(_ context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL - CASTELLAR DEL VALLÈS"}]`), nil
			}
			if fetched == 10 {
				return nil, errMovRateLimited
			}
			parts := strings.Split(strings.TrimPrefix(path, "/api/json/GetTrayectos/"), "/")
			id, err := strconv.Atoi(parts[0])
			if err != nil {
				return nil, err
			}
			fetched++
			return makeMovVallesSeedTrayectosJSON(seedByID[id]), nil
		})
		if got == nil || len(got.Routes) != len(seeds) {
			t.Fatalf("expected all %d routes preserved on warm abort, got %d", len(seeds), len(got.Routes))
		}
		if gotPub := movVallesPublishCalls.Load() - publishBefore; gotPub != 1 {
			t.Fatalf("expected 1 publish on warm refresh abort, got %d", gotPub)
		}
		if gotSave := movVallesSaveCalls.Load() - saveBefore; gotSave != 1 {
			t.Fatalf("expected 1 disk save on warm refresh abort, got %d", gotSave)
		}
		if gotEnrich := movVallesEnrichCalls.Load() - enrichBefore; gotEnrich != 10 {
			t.Fatalf("expected 10 enrichments for newly fetched lines (42 cached from prev), got %d", gotEnrich)
		}
	})

	t.Run("context_cancel_publishes_and_saves_once", func(t *testing.T) {
		movVallesProfileCache.reset()
		prev := makeCompleteStalePrev()
		publishMovVallesAndLleidaStatic(prev)

		enrichBefore := movVallesEnrichCalls.Load()
		publishBefore := movVallesPublishCalls.Load()
		saveBefore := movVallesSaveCalls.Load()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fetched := 0
		cachePath := filepath.Join(t.TempDir(), "valles_warm_cancel.json")
		got := refreshMovVallesStatic(ctx, cachePath, prev, func(ctx context.Context, path string) ([]byte, error) {
			if path == "/es/moventis/ca/lines" {
				return []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL - CASTELLAR DEL VALLÈS"}]`), nil
			}
			if fetched == 10 {
				cancel()
				return nil, ctx.Err()
			}
			parts := strings.Split(strings.TrimPrefix(path, "/api/json/GetTrayectos/"), "/")
			id, err := strconv.Atoi(parts[0])
			if err != nil {
				return nil, err
			}
			fetched++
			return makeMovVallesSeedTrayectosJSON(seedByID[id]), nil
		})
		if got == nil || len(got.Routes) != len(seeds) {
			t.Fatalf("expected all %d routes preserved on warm cancel, got %d", len(seeds), len(got.Routes))
		}
		if gotPub := movVallesPublishCalls.Load() - publishBefore; gotPub != 1 {
			t.Fatalf("expected 1 publish on warm refresh cancel, got %d", gotPub)
		}
		if gotSave := movVallesSaveCalls.Load() - saveBefore; gotSave != 1 {
			t.Fatalf("expected 1 disk save on warm refresh cancel, got %d", gotSave)
		}
		if gotEnrich := movVallesEnrichCalls.Load() - enrichBefore; gotEnrich != 10 {
			t.Fatalf("expected 10 enrichments for newly fetched lines (42 cached from prev), got %d", gotEnrich)
		}
	})
}

func TestMovVallesGencatReloadInvalidatesProfileCache(t *testing.T) {
	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	movVallesProfileCache.reset()
	t.Cleanup(func() {
		movLleidaInterurbanStatic.Store(prevInter)
		movVallesProfileCache.reset()
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	rtCatalog.Store(movLleidaAgencyID, &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines:    []rtRoute{{Code: "1", Name: "INTERIOR"}},
		Profiles: map[string]*rtLineProfile{"1": {Code: "1"}},
	})

	st := &movStatic{
		FetchedAt: time.Now(),
		Lines: map[int]movLine{
			297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL", Color: "#0A8BA0", TextColor: "#FFFFFF"},
			178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS", Color: "#EF0C00", TextColor: "#FFFFFF"},
		},
		Routes: map[int][]movRoute{
			297: {{
				LineID: 297, Trayecto: 1, Desc: "(e1) BARCELONA - SABADELL", Dest: "SABADELL",
				Stops: []movStop{
					{ID: 12839, Name: "Fabra i Puig", Lat: 41.4300, Lon: 2.1830},
					{ID: 12840, Name: "Sabadell Centre", Lat: 41.5460, Lon: 2.1080},
				},
			}},
			178: {{
				LineID: 178, Trayecto: 1, Desc: "LLEIDA - L'ALBAGÉS", Dest: "L'ALBAGÉS",
				Stops: []movStop{
					{ID: 55001, Name: "Lleida Estació", Lat: 41.6170, Lon: 0.6200},
					{ID: 55002, Name: "L'Albagés", Lat: 41.4500, Lon: 0.7400},
				},
			}},
		},
	}

	roadA := [][2]float64{
		{41.4300, 2.1830},
		{41.4800, 2.1500},
		{41.5460, 2.1080},
	}
	l120RoadA := [][2]float64{
		{41.6170, 0.6200},
		{41.5300, 0.6800},
		{41.4500, 0.7400},
	}
	rtCatalog.Store(gencatBusAgencyID, makeTestMovVallesGencatCatalog(roadA, l120RoadA))

	enrichBefore := movVallesEnrichCalls.Load()
	publishMovVallesAndLleidaStatic(st)
	if got := movVallesEnrichCalls.Load() - enrichBefore; got != 2 {
		t.Fatalf("expected 2 initial enrichments (e1 + 120), got %d", got)
	}

	// Re-publishing with the same gencat_bus snapshot should reuse cached profiles (0 enrichments).
	enrichBefore = movVallesEnrichCalls.Load()
	publishMovVallesAndLleidaStatic(st)
	if got := movVallesEnrichCalls.Load() - enrichBefore; got != 0 {
		t.Fatalf("expected 0 enrichments on cache hit with unchanged gencat_bus snapshot, got %d", got)
	}

	// Reload gencat_bus with a new *rtCatalogOp and finer road shapes (as gtfsrtpoll.go does).
	roadB := [][2]float64{
		{41.4300, 2.1830},
		{41.4550, 2.1680},
		{41.4850, 2.1480},
		{41.5150, 2.1280},
		{41.5460, 2.1080},
	}
	l120RoadB := [][2]float64{
		{41.6170, 0.6200},
		{41.5750, 0.6500},
		{41.5300, 0.6800},
		{41.4900, 0.7100},
		{41.4500, 0.7400},
	}
	rtCatalog.Store(gencatBusAgencyID, makeTestMovVallesGencatCatalog(roadB, l120RoadB))

	enrichBefore = movVallesEnrichCalls.Load()
	publishMovVallesAndLleidaStatic(movLleidaInterurbanStatic.Load())
	if got := movVallesEnrichCalls.Load() - enrichBefore; got != 2 {
		t.Fatalf("expected 2 enrichments (1 per loaded line) after gencat_bus reload, got %d", got)
	}

	v, _ := rtCatalog.Load(movVallesAgencyID)
	vallesOp := v.(*rtCatalogOp)
	if len(vallesOp.Profiles["e1"].Directions[0].Geometry) != len(roadB) {
		t.Fatalf("expected e1 geometry updated to roadB (%d pts), got %d pts", len(roadB), len(vallesOp.Profiles["e1"].Directions[0].Geometry))
	}
	l, _ := rtCatalog.Load(movLleidaAgencyID)
	lleidaOp := l.(*rtCatalogOp)
	if len(lleidaOp.Profiles["120"].Directions[0].Geometry) != len(l120RoadB) {
		t.Fatalf("expected 120 geometry updated to l120RoadB (%d pts), got %d pts", len(l120RoadB), len(lleidaOp.Profiles["120"].Directions[0].Geometry))
	}

	// Subsequent publish with the new gencat_bus snapshot hits cache again.
	enrichBefore = movVallesEnrichCalls.Load()
	publishMovVallesAndLleidaStatic(movLleidaInterurbanStatic.Load())
	if got := movVallesEnrichCalls.Load() - enrichBefore; got != 0 {
		t.Fatalf("expected 0 enrichments after post-reload cache warm, got %d", got)
	}
}

func BenchmarkRefreshMovVallesStaticColdLoad(b *testing.B) {
	prevLogOut := log.Writer()
	log.SetOutput(io.Discard)
	prevLive := movLive.Swap(nil)
	prevInter := movLleidaInterurbanStatic.Load()
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	b.Cleanup(func() {
		log.SetOutput(prevLogOut)
		movLive.Store(prevLive)
		movLleidaInterurbanStatic.Store(prevInter)
		movVallesProfileCache.reset()
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
		if hadLleida {
			rtCatalog.Store(movLleidaAgencyID, prevLleida)
		} else {
			rtCatalog.Delete(movLleidaAgencyID)
		}
		if hadGencat {
			rtCatalog.Store(gencatBusAgencyID, prevGencat)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})

	e1Road := make([][2]float64, 120)
	l120Road := make([][2]float64, 120)
	for i := range e1Road {
		t := float64(i) / float64(len(e1Road)-1)
		e1Road[i] = [2]float64{41.4300 + t*(41.5460-41.4300), 2.1830 + t*(2.1080-2.1830)}
		l120Road[i] = [2]float64{41.6170 + t*(41.4500-41.6170), 0.6200 + t*(0.7400-0.6200)}
	}
	rtCatalog.Store(gencatBusAgencyID, makeTestMovVallesGencatCatalog(e1Road, l120Road))

	seeds := movVallesAllSeedLines()
	payloadByID := make(map[int][]byte, len(seeds))
	for _, seed := range seeds {
		payloadByID[seed.ID] = makeMovVallesSeedTrayectosJSON(seed)
	}
	linesJSON := []byte(`[{"id_linea":297,"codigo_linea":"e1","nombre_linea":"BARCELONA - SABADELL - CASTELLAR DEL VALLÈS"}]`)
	fetch := func(_ context.Context, path string) ([]byte, error) {
		if path == "/es/moventis/ca/lines" {
			return linesJSON, nil
		}
		parts := strings.Split(strings.TrimPrefix(path, "/api/json/GetTrayectos/"), "/")
		id, err := strconv.Atoi(parts[0])
		if err != nil {
			return nil, err
		}
		return payloadByID[id], nil
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		movVallesProfileCache.reset()
		rtCatalog.Delete(movVallesAgencyID)
		rtCatalog.Delete(movLleidaAgencyID)
		refreshMovVallesStatic(context.Background(), "", nil, fetch)
	}
}

func BenchmarkGcFitWithSlack(b *testing.B) {
	shape := make([][2]float64, 300)
	for i := range shape {
		t := float64(i) / float64(len(shape)-1)
		shape[i] = [2]float64{41.4300 + t*0.12, 2.1830 - t*0.08}
	}
	stops := make([]movStop, 30)
	for i := range stops {
		t := float64(i) / float64(len(stops)-1)
		stops[i] = movStop{Lat: 41.4300 + t*0.12, Lon: 2.1830 - t*0.08}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		along, off, cum := gcFitWithSlack(shape, stops, 50.0)
		if len(along) != len(stops) || len(off) != len(stops) || len(cum) != len(shape) {
			b.Fatalf("unexpected fit lengths")
		}
	}
}

func TestMoventisVallesCerdanyolaHubsProvenanceAndRealN(t *testing.T) {
	t.Setenv("ARRIBO_MOVENTIS_VALLES", "1")
	now := time.Now()

	// Build a Vallès catalog with 8 interurban/Sant Cugat hubs (1..8) plus the
	// 5 Cerdanyola urban lines sharing 27358 (Pl. Marconi: CV1-CV4) and 27391
	// (Pl. Europa: CV1, CV5). With 10 Vallès slots (movVallesMaxHubs=12 minus
	// 2 Lleida interurban hubs), movNapPickHubStops must select both Cerdanyola
	// hubs without starving the 8 existing Vallès/Sant Cugat hubs.
	vallesOp := &rtCatalogOp{
		AgencyID: movVallesAgencyID,
		Mode:     "bus",
		Profiles: map[string]*rtLineProfile{},
	}
	addLine := func(movID int, code, name string, stops []*rtLineStop) {
		vallesOp.Lines = append(vallesOp.Lines, rtRoute{
			RouteIDs: []string{strconv.Itoa(movID)},
			Code:     code,
			Name:     name,
		})
		vallesOp.Profiles[code] = &rtLineProfile{
			Code:       code,
			Directions: []rtLineDirection{{DirectionID: 0, Headsign: name, Stops: stops}},
		}
	}
	// 8 Vallès interurban + Sant Cugat hubs (each covering 3 lines -> 24 lines).
	for h := 0; h < 8; h++ {
		hubID := fmt.Sprintf("VH_%d", h)
		for j := 0; j < 3; j++ {
			idx := h*3 + j
			code := fmt.Sprintf("V%d", idx+1)
			addLine(2000+idx, code, "Vallès "+code, []*rtLineStop{
				{ID: "S_" + code, Lat: 41.50, Lon: 2.10},
				{ID: hubID, Name: "Hub " + hubID, Lat: 41.52, Lon: 2.11},
				{ID: "E_" + code, Lat: 41.54, Lon: 2.12},
			})
		}
	}
	// 5 Cerdanyola urban lines: CV1-CV4 share 27358 (Pl. Marconi), CV1 & CV5 share 27391 (Pl. Europa).
	addLine(719, "CV1", "CERDANYOLA: CAP CANALETES - CAN COLL", []*rtLineStop{
		{ID: "27301", Name: "CAP Canaletes", Lat: 41.486, Lon: 2.144},
		{ID: "27358", Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
		{ID: "27391", Name: "Pl. Europa", Lat: 41.495, Lon: 2.135},
		{ID: "27399", Name: "Can Coll", Lat: 41.471, Lon: 2.129},
	})
	addLine(720, "CV2", "CERDANYOLA: FARIGOLA - BELLATERRA (PL. GRECO)", []*rtLineStop{
		{ID: "27302", Name: "La Farigola", Lat: 41.490, Lon: 2.149},
		{ID: "27358", Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
		{ID: "27398", Name: "Bellaterra", Lat: 41.501, Lon: 2.091},
	})
	addLine(722, "CV3", "CERDANYOLA: CAP CANALETES - RENFE CERDANYOLA UNIVERSITAT", []*rtLineStop{
		{ID: "27301", Name: "CAP Canaletes", Lat: 41.486, Lon: 2.144},
		{ID: "27358", Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
		{ID: "27397", Name: "Renfe Cerdanyola Universitat", Lat: 41.496, Lon: 2.114},
	})
	addLine(721, "CV4", "CERDANYOLA: FARIGOLA - CAN CERDÀ", []*rtLineStop{
		{ID: "27302", Name: "La Farigola", Lat: 41.490, Lon: 2.149},
		{ID: "27358", Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
		{ID: "27396", Name: "Can Cerdà", Lat: 41.479, Lon: 2.132},
	})
	addLine(718, "CV5", "CERDANYOLA: FGC BELLATERRA - PARC DE L'ALBA - PARC TECNOLÒGIC", []*rtLineStop{
		{ID: "27305", Name: "FGC Bellaterra", Lat: 41.501, Lon: 2.091},
		{ID: "27391", Name: "Pl. Europa", Lat: 41.495, Lon: 2.135},
		{ID: "27395", Name: "Parc Tecnològic", Lat: 41.489, Lon: 2.126},
	})

	lleidaOp := &rtCatalogOp{
		AgencyID: movLleidaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"178"}, Code: "120"},
			{RouteIDs: []string{"181"}, Code: "401"},
		},
		Profiles: map[string]*rtLineProfile{
			"120": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L1"}, {ID: "LH_ESTACIO"}, {ID: "L2"}}}}},
			"401": {Directions: []rtLineDirection{{Stops: []*rtLineStop{{ID: "L3"}, {ID: "LH_ALCARRAS"}, {ID: "L4"}}}}},
		},
	}

	hubs := movPickVallesLleidaHubs(vallesOp, lleidaOp, movVallesMaxHubs)
	if len(hubs) != 12 {
		t.Fatalf("expected 12 combined hubs, got %d", len(hubs))
	}
	picked := map[string]bool{}
	for _, h := range hubs {
		picked[h.stopID] = true
	}
	if !picked["27358"] || !picked["27391"] {
		t.Fatalf("expected both Cerdanyola hubs 27358 and 27391 to be selected, got %+v", hubs)
	}
	for h := 0; h < 8; h++ {
		if !picked[fmt.Sprintf("VH_%d", h)] {
			t.Fatalf("existing Vallès/Sant Cugat hub VH_%d was starved: %+v", h, hubs)
		}
	}

	// Verify estimated CV1 vehicle provenance: isEstimated=true, isRealTime=false,
	// unofficial=true, font no oficial attribution.
	var cv1Route rtRoute
	for _, r := range vallesOp.Lines {
		if r.Code == "CV1" {
			cv1Route = r
			break
		}
	}
	obs := map[string]movNapHubObs{
		"27391": {stopID: "27391", at: now.Add(-10 * time.Second), arrivals: []movNapArrival{{MovLineID: 719, Headsign: "CAN COLL", EtaSec: 180, RealTime: true}}},
	}
	buses := movNapEstimateLineBuses(movNapLiveCfgs[movVallesAgencyID], cv1Route, 719, vallesOp.Profiles["CV1"], "both", obs, now)
	if len(buses) != 1 {
		t.Fatalf("expected 1 estimated CV1 bus, got %d", len(buses))
	}
	b := buses[0]
	if b.Get("isEstimated") != true || b.Get("isRealTime") != false || b.Get("unofficial") != true || !strings.Contains(b.Str("attribution"), "font no oficial") {
		t.Fatalf("unexpected CV1 estimated bus provenance: %s", toJSON(b))
	}

	// Verify real:"N" stop board on CV1 is retained as timetable / Horari.
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	rtCatalog.Store(movVallesAgencyID, vallesOp)
	t.Cleanup(func() {
		if hadValles {
			rtCatalog.Store(movVallesAgencyID, prevValles)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	})
	movNapStopCache.mu.Lock()
	movNapStopCache.entries["27358"] = movNapStopCacheEntry{
		at:       now,
		arrivals: []movNapArrival{{MovLineID: 719, Headsign: "CAN COLL", EtaSec: 480, RealTime: false}},
	}
	movNapStopCache.mu.Unlock()
	t.Cleanup(func() {
		movNapStopCache.mu.Lock()
		delete(movNapStopCache.entries, "27358")
		movNapStopCache.mu.Unlock()
	})

	out := movNapLiveDepartures(context.Background(), movVallesAgencyID, rtLineStop{ID: "27358", Name: "Pl. Marconi"}, "CV1", "0", now)
	if out == nil {
		t.Fatalf("expected non-nil real:N timetable response for CV1")
	}
	deps, _ := out.Get("departures").([]any)
	if len(deps) != 1 {
		t.Fatalf("expected 1 CV1 real:N departure, got %d", len(deps))
	}
	dep := deps[0].(*Obj)
	if dep.Get("isRealTime") != false || dep.Get("isTheoretical") != true || dep.Str("delayBadgeText") != "Horari" {
		t.Fatalf("unexpected CV1 real:N departure: %s", toJSON(dep))
	}
}

func TestMovVallesProfileCacheEviction(t *testing.T) {
	prevValles, hadValles := rtCatalog.Load(movVallesAgencyID)
	prevLleida, hadLleida := rtCatalog.Load(movLleidaAgencyID)
	prevSarbus, hadSarbus := rtCatalog.Load(movSarbusAgencyID)
	prevGencat, hadGencat := rtCatalog.Load(gencatBusAgencyID)
	prevInter := movLleidaInterurbanStatic.Load()
	movVallesProfileCache.reset()
	t.Cleanup(func() {
		movLleidaInterurbanStatic.Store(prevInter)
		movVallesProfileCache.reset()
		restore := func(id string, v any, had bool) {
			if had {
				rtCatalog.Store(id, v)
			} else {
				rtCatalog.Delete(id)
			}
		}
		restore(movVallesAgencyID, prevValles, hadValles)
		restore(movLleidaAgencyID, prevLleida, hadLleida)
		restore(movSarbusAgencyID, prevSarbus, hadSarbus)
		restore(gencatBusAgencyID, prevGencat, hadGencat)
	})

	snapshotCache := func() map[int]movEnrichedLineEntry {
		movVallesProfileCache.mu.Lock()
		defer movVallesProfileCache.mu.Unlock()
		out := make(map[int]movEnrichedLineEntry, len(movVallesProfileCache.entries))
		for k, v := range movVallesProfileCache.entries {
			out[k] = v
		}
		return out
	}

	makeStatic := func(includeCV1 bool) *movStatic {
		st := &movStatic{
			FetchedAt: time.Now(),
			Lines: map[int]movLine{
				297: {ID: 297, Code: "e1", Name: "BARCELONA - SABADELL"},
				178: {ID: 178, Code: "120", Name: "LLEIDA - L'ALBAGÉS"},
			},
			Routes: map[int][]movRoute{
				297: {{LineID: 297, Trayecto: 1, Dest: "SABADELL", Stops: []movStop{
					{ID: 12839, Name: "Fabra i Puig", Lat: 41.430, Lon: 2.183},
					{ID: 12840, Name: "Sabadell", Lat: 41.546, Lon: 2.108},
				}}},
				178: {{LineID: 178, Trayecto: 1, Dest: "L'ALBAGÉS", Stops: []movStop{
					{ID: 55001, Name: "Lleida Estació", Lat: 41.617, Lon: 0.620},
					{ID: 55002, Name: "L'Albagés", Lat: 41.450, Lon: 0.740},
				}}},
			},
		}
		if includeCV1 {
			st.Lines[719] = movLine{ID: 719, Code: "CV1", Name: "CERDANYOLA: CAP CANALETES - CAN COLL"}
			st.Routes[719] = []movRoute{{LineID: 719, Trayecto: 1, Dest: "CAN COLL", Stops: []movStop{
				{ID: 27301, Name: "CAP Canaletes", Lat: 41.486, Lon: 2.144},
				{ID: 27358, Name: "Pl. Marconi", Lat: 41.491, Lon: 2.141},
			}}}
		}
		return st
	}

	t.Run("sarbus_seed_shrinkage_evicts_retired_valles_and_preserves_lleida", func(t *testing.T) {
		movVallesProfileCache.reset()
		t.Setenv("ARRIBO_MOVENTIS_ALL", "")
		t.Setenv("NAP_API_KEY", "")
		rtCatalog.Delete(movSarbusAgencyID)
		gencatOp := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: "bus"}
		rtCatalog.Store(gencatBusAgencyID, gencatOp)

		st := makeStatic(true)
		publishMovVallesAndLleidaStatic(st)
		snap := snapshotCache()
		if _, ok := snap[297]; !ok {
			t.Fatalf("expected Sarbus seed 297 cached before NAP activation, got %v", snap)
		}
		if _, ok := snap[719]; !ok {
			t.Fatalf("expected Cerdanyola seed 719 cached, got %v", snap)
		}
		if _, ok := snap[178]; !ok {
			t.Fatalf("expected Lleida interurban seed 178 cached, got %v", snap)
		}

		// Activate NAP 1581: moventis_valles shrinks to Cerdanyola CV1-CV5.
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("NAP_API_KEY", "test-key")
		rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{AgencyID: movSarbusAgencyID, Mode: "bus"})
		syncMovVallesOnCatalogStore(movSarbusAgencyID)

		snap = snapshotCache()
		if _, ok := snap[297]; ok {
			t.Fatalf("expected retired Sarbus seed 297 to be evicted from movVallesProfileCache")
		}
		if e, ok := snap[719]; !ok || e.agencyID != movVallesAgencyID {
			t.Fatalf("expected active Cerdanyola seed 719 to survive shrinkage, got ok=%v entry=%+v", ok, e)
		}
		if e, ok := snap[178]; !ok || e.agencyID != movLleidaAgencyID {
			t.Fatalf("expected moventis_lleida seed 178 to survive Vallès shrinkage, got ok=%v entry=%+v", ok, e)
		}
	})

	t.Run("valles_deletion_with_and_without_static_preserves_lleida", func(t *testing.T) {
		movVallesProfileCache.reset()
		t.Setenv("ARRIBO_MOVENTIS_ALL", "")
		t.Setenv("NAP_API_KEY", "")
		rtCatalog.Delete(movSarbusAgencyID)
		gencatOp := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: "bus"}
		rtCatalog.Store(gencatBusAgencyID, gencatOp)

		// Publish without CV1 so NAP 1581 deletes moventis_valles completely.
		stNoCV := makeStatic(false)
		publishMovVallesAndLleidaStatic(stNoCV)
		if _, ok := snapshotCache()[297]; !ok {
			t.Fatalf("expected seed 297 cached before deletion")
		}

		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("NAP_API_KEY", "test-key")
		rtCatalog.Store(movSarbusAgencyID, &rtCatalogOp{AgencyID: movSarbusAgencyID, Mode: "bus"})
		publishMovVallesAndLleidaStatic(stNoCV)

		if _, ok := rtCatalog.Load(movVallesAgencyID); ok {
			t.Fatalf("expected moventis_valles deleted from rtCatalog")
		}
		snap := snapshotCache()
		if _, ok := snap[297]; ok {
			t.Fatalf("expected moventis_valles seed 297 evicted when publishMovVallesAndLleidaStatic deletes agency")
		}
		if e, ok := snap[178]; !ok || e.agencyID != movLleidaAgencyID {
			t.Fatalf("expected moventis_lleida seed 178 preserved on Vallès deletion, got ok=%v entry=%+v", ok, e)
		}

		// Now verify syncMovVallesOnCatalogStore(movSarbusAgencyID) when movLleidaInterurbanStatic is nil.
		movVallesProfileCache.getOrBuild(movVallesAgencyID, 297, stNoCV.Lines[297], stNoCV.Routes[297], gencatOp)
		rtCatalog.Store(movVallesAgencyID, &rtCatalogOp{AgencyID: movVallesAgencyID, Mode: "bus"})
		movLleidaInterurbanStatic.Store(nil)
		syncMovVallesOnCatalogStore(movSarbusAgencyID)

		if _, ok := rtCatalog.Load(movVallesAgencyID); ok {
			t.Fatalf("expected moventis_valles deleted from rtCatalog without static data")
		}
		snap = snapshotCache()
		if _, ok := snap[297]; ok {
			t.Fatalf("expected moventis_valles seed 297 evicted when syncTimetable deletes agency without static data")
		}
		if e, ok := snap[178]; !ok || e.agencyID != movLleidaAgencyID {
			t.Fatalf("expected moventis_lleida seed 178 preserved when Vallès deleted without static data, got ok=%v entry=%+v", ok, e)
		}
	})

	t.Run("gencat_bus_rotation_and_nil_catalog", func(t *testing.T) {
		movVallesProfileCache.reset()
		t.Setenv("ARRIBO_MOVENTIS_ALL", "")
		t.Setenv("NAP_API_KEY", "")
		rtCatalog.Delete(movSarbusAgencyID)

		st := makeStatic(true)
		// Seed 177 built while gencat_bus is absent (gencatOp == nil).
		rtCatalog.Delete(gencatBusAgencyID)
		line121 := movLine{ID: 177, Code: "121", Name: "LLEIDA - EL COGUL"}
		routes121 := []movRoute{{LineID: 177, Trayecto: 1, Dest: "EL COGUL", Stops: []movStop{
			{ID: 55011, Name: "Lleida", Lat: 41.617, Lon: 0.620},
			{ID: 55012, Name: "El Cogul", Lat: 41.466, Lon: 0.690},
		}}}
		movVallesProfileCache.getOrBuild(movLleidaAgencyID, 177, line121, routes121, nil)

		// Seeds 719 and 178 built while gencatOp1 is live.
		gencatOp1 := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: "bus"}
		rtCatalog.Store(gencatBusAgencyID, gencatOp1)
		movVallesProfileCache.getOrBuild(movVallesAgencyID, 719, st.Lines[719], st.Routes[719], gencatOp1)
		movVallesProfileCache.getOrBuild(movLleidaAgencyID, 178, st.Lines[178], st.Routes[178], gencatOp1)

		// Rotate gencat_bus to gencatOp2 with movLleidaInterurbanStatic == nil.
		gencatOp2 := &rtCatalogOp{AgencyID: gencatBusAgencyID, Mode: "bus"}
		rtCatalog.Store(gencatBusAgencyID, gencatOp2)
		movLleidaInterurbanStatic.Store(nil)
		syncMovVallesOnCatalogStore(gencatBusAgencyID)

		snap := snapshotCache()
		if _, ok := snap[719]; ok {
			t.Fatalf("expected seed 719 pinning superseded gencatOp1 to be evicted")
		}
		if _, ok := snap[178]; ok {
			t.Fatalf("expected seed 178 pinning superseded gencatOp1 to be evicted")
		}
		if e, ok := snap[177]; !ok || e.gencatOp != nil {
			t.Fatalf("expected nil-gencatOp seed 177 to remain valid on rotation, got ok=%v entry=%+v", ok, e)
		}

		// Re-populate seed 719 with gencatOp2, then remove gencat_bus (live == nil).
		movVallesProfileCache.getOrBuild(movVallesAgencyID, 719, st.Lines[719], st.Routes[719], gencatOp2)
		rtCatalog.Delete(gencatBusAgencyID)
		syncMovVallesOnCatalogStore(gencatBusAgencyID)

		snap = snapshotCache()
		if _, ok := snap[719]; ok {
			t.Fatalf("expected seed 719 pinning removed gencatOp2 to be evicted when gencat_bus is nil")
		}
		if e, ok := snap[177]; !ok || e.gencatOp != nil {
			t.Fatalf("expected nil-gencatOp seed 177 to remain valid when gencat_bus is nil, got ok=%v entry=%+v", ok, e)
		}
	})
}
