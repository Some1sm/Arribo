package main

import (
	"testing"
)

func newSyntheticRegistry(lines []*Obj, stops []*Obj) *TrackerRegistry {
	w := newWorld("test-registry")
	w.tracker.linesData = lines
	w.tracker.allStopsMap = newJSMap()
	for _, st := range stops {
		w.tracker.allStopsMap.Set(jsString(st.Get("id")), st)
	}
	return newTrackerRegistry(w.tracker)
}

func TestTrackerRegistryGetAllLinesDeduplicationAndCache(t *testing.T) {
	lines := []*Obj{
		O("id", "", "name", "Missing ID"), // skipped because id is empty
		O("id", "1", "name", "Circular", "color", "#e11d48"),
		O("id", "1", "name", "Duplicate ID"), // deduplicated by id
		O("id", "2", "name", "Cerdanyola"),
		O("id", "5", "name", "Estació - Hospital"),
	}
	reg := newSyntheticRegistry(lines, nil)

	got := reg.getAllLines()
	if len(got) != 3 {
		t.Fatalf("expected 3 deduplicated lines, got %d (%s)", len(got), string(toJSON(got)))
	}
	wantIDs := []string{"1", "2", "5"}
	for i, wid := range wantIDs {
		if id := jsString(got[i].(*Obj).Get("id")); id != wid {
			t.Errorf("line[%d].id = %q, want %q", i, id, wid)
		}
	}

	// Mutating underlying linesData while cache is warm must return cached slice.
	reg.t.linesData = append(reg.t.linesData, O("id", "6", "name", "New Line"))
	cached := reg.getAllLines()
	if len(cached) != 3 {
		t.Fatalf("expected cached 3 lines within TTL, got %d", len(cached))
	}

	// Expiring cache must pick up the new line.
	reg.lastCacheTime = float64(nowMs()) - reg.cacheTtlMs - 1000
	refreshed := reg.getAllLines()
	if len(refreshed) != 4 {
		t.Fatalf("expected 4 lines after cache expiry, got %d", len(refreshed))
	}
}

func TestTrackerRegistrySearchStopsAndLines(t *testing.T) {
	lines := []*Obj{
		O("id", "10", "name", "Express Nord", "color", "#111111"),
		O("id", "1", "name", "Circular", "color", "#e11d48"),
		O("id", "2", "name", "Hospital - Cirera", "color", "#2563eb"),
		O("id", "3", "name", "Camí de la Serra", "color", "#16a34a"),
		O("id", "4", "name", "Cirera", "color", "#16a34a"),
		O("id", "5", "name", "Estació", "color", "#16a34a"),
		O("id", "6", "name", "Instituts", "color", "#16a34a"),
		O("id", "7", "name", "Centre", "color", "#16a34a"),
		O("id", "8", "name", "Galícia", "color", "#16a34a"),
		O("id", "9", "name", "Rocafonda", "color", "#16a34a"),
		O("id", "11", "name", "Vista Alegre", "color", "#16a34a"),
	}
	stops := []*Obj{
		O(
			"id", "101",
			"code", "101",
			"name", "Plaça de Catalunya",
			"lat", 41.5390,
			"lon", 2.4445,
			"directionText", "Direcció Hospital",
			"destinations", []any{"Hospital"},
			"lineas", []any{
				O("id", "1", "name", "Circular", "color", "#e11d48"),
				O("id", "2", "name", "Hospital", "color", "#2563eb"),
			},
		),
		O(
			"id", "202",
			"code", "202",
			"name", "Hospital de Mataró",
			"lat", 41.5525,
			"lon", 2.4310,
			"lineas", []any{
				O("id", "2", "name", "Hospital", "color", "#2563eb"),
			},
		),
		O(
			"id", "303",
			"code", "303",
			"name", "Gràcia Centre",
			"lat", 41.5410,
			"lon", 2.4420,
			// Intentionally no "lineas" to test default fallback to Circular L1.
		),
	}
	reg := newSyntheticRegistry(lines, stops)

	t.Run("empty_and_whitespace_queries", func(t *testing.T) {
		for _, q := range []any{nil, "", "   ", "\t\n"} {
			if got := reg.searchStopsAndLines(q, 10); len(got) != 0 {
				t.Errorf("query %#v: expected 0 results, got %d", q, len(got))
			}
		}
	})

	t.Run("single_char_prefix_and_8_line_cap", func(t *testing.T) {
		// All 11 lines have code "L<id>", so single-char "l" matches by prefix and hits the 8-line cap.
		got := reg.searchStopsAndLines("l", 25)
		lineResults := []*Obj{}
		for _, item := range got {
			o := item.(*Obj)
			if o.Get("type") == "line" {
				lineResults = append(lineResults, o)
			}
		}
		if len(lineResults) != 8 {
			t.Fatalf("expected 8-line cap on single-char 'l', got %d (%s)", len(lineResults), string(toJSON(lineResults)))
		}

		// Single-char "c" must NOT match L1 ("Circular") or L4 ("Cirera") by name substring.
		gotC := reg.searchStopsAndLines("c", 25)
		for _, item := range gotC {
			if item.(*Obj).Get("type") == "line" {
				t.Errorf("single-char query 'c' should not match lines by name substring: %s", string(toJSON(item)))
			}
		}
	})

	t.Run("multi_char_substring_and_exact_code_priority", func(t *testing.T) {
		// "l1" matches L10, L1, and L11; exact code "L1" must sort first ahead of L10/L11.
		got := reg.searchStopsAndLines("l1", 20)
		if len(got) < 3 {
			t.Fatalf("expected at least 3 line matches for 'l1', got %d", len(got))
		}
		if jsString(got[0].(*Obj).Get("lineCode")) != "L1" {
			t.Errorf("expected exact 'L1' first, got %q", jsString(got[0].(*Obj).Get("lineCode")))
		}
		if jsString(got[1].(*Obj).Get("lineCode")) != "L10" {
			t.Errorf("expected 'L10' second, got %q", jsString(got[1].(*Obj).Get("lineCode")))
		}

		// Multi-char substring in line name ("circular").
		byName := reg.searchStopsAndLines("circular", 10)
		if len(byName) != 1 || jsString(byName[0].(*Obj).Get("lineCode")) != "L1" {
			t.Fatalf("expected L1 by name substring, got %s", string(toJSON(byName)))
		}
	})

	t.Run("diacritic_folded_stop_matching_and_default_line_fallback", func(t *testing.T) {
		// "placa de catalunya" matches "Plaça de Catalunya" via foldStationName; stop has 2 lines -> 2 stop entries.
		got := reg.searchStopsAndLines("placa de catalunya", 10)
		if len(got) != 2 {
			t.Fatalf("expected 2 stop entries for Plaça de Catalunya (L1 & L2), got %d (%s)", len(got), string(toJSON(got)))
		}
		for _, item := range got {
			o := item.(*Obj)
			if o.Get("type") != "stop" || o.Get("stopId") != "101" {
				t.Errorf("unexpected stop result: %s", string(toJSON(o)))
			}
		}

		// "gracia" matches "Gràcia Centre" and falls back to default L1 because lineas is absent.
		gracia := reg.searchStopsAndLines("gracia", 10)
		if len(gracia) != 1 {
			t.Fatalf("expected 1 fallback stop result for 'gracia', got %d (%s)", len(gracia), string(toJSON(gracia)))
		}
		g := gracia[0].(*Obj)
		if g.Get("type") != "stop" || g.Get("lineId") != "1" || g.Get("lineCode") != "L1" || g.Get("stopId") != "303" {
			t.Errorf("unexpected fallback stop payload: %s", string(toJSON(g)))
		}
	})

	t.Run("multi_token_line_plus_city_or_agency_queries", func(t *testing.T) {
		for _, q := range []string{"1 mataro", "l1 mataro", "mataro l1", "mataro 1", "linia 1 mataro"} {
			got := reg.searchStopsAndLines(q, 10)
			var linesOut []*Obj
			for _, x := range got {
				if o, ok := x.(*Obj); ok && o.Get("type") == "line" {
					linesOut = append(linesOut, o)
				}
			}
			if len(linesOut) != 1 {
				t.Fatalf("query %q: expected exactly 1 line match (L1), got %d (%s)", q, len(linesOut), string(toJSON(got)))
			}
			if linesOut[0].Get("lineId") != "1" || linesOut[0].Get("lineCode") != "L1" {
				t.Errorf("query %q: expected L1, got %s", q, string(toJSON(linesOut[0])))
			}
		}
	})

	t.Run("multi_token_line_plus_stop_queries", func(t *testing.T) {
		for _, q := range []string{"L2 hospital", "linia2 hospital", "2 202"} {
			got := reg.searchStopsAndLines(q, 10)
			var stopsOut []*Obj
			for _, x := range got {
				if o, ok := x.(*Obj); ok && o.Get("type") == "stop" {
					stopsOut = append(stopsOut, o)
				}
			}
			if len(stopsOut) != 1 {
				t.Fatalf("query %q: expected 1 stop match, got %d (%s)", q, len(stopsOut), string(toJSON(got)))
			}
			o := stopsOut[0]
			if o.Get("stopId") != "202" || o.Get("lineId") != "2" {
				t.Errorf("query %q: unexpected match %s", q, string(toJSON(o)))
			}
		}
	})

	t.Run("result_limit_enforcement", func(t *testing.T) {
		// Limit smaller than matching line count truncates final slice.
		limitedLines := reg.searchStopsAndLines("l", 3)
		if len(limitedLines) != 3 {
			t.Fatalf("expected limit=3 to cap results to 3, got %d", len(limitedLines))
		}
		// Limit=1 on a stop served by 2 lines returns only 1 stop result.
		limitedStops := reg.searchStopsAndLines("placa de catalunya", 1)
		if len(limitedStops) != 1 {
			t.Fatalf("expected limit=1 on multi-line stop to return 1 result, got %d", len(limitedStops))
		}
	})
}
