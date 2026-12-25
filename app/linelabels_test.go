package main

import (
	"strings"
	"testing"
)

func labelled(agencyID string, r rtRoute) rtRoute {
	op := tidyCatalog(agencyID, &rtCatalogOp{AgencyID: agencyID, Lines: []rtRoute{r}})
	return op.Lines[0]
}

func TestLinesAreShownByTheCodePeopleKnow(t *testing.T) {
	for _, tc := range []struct{ agency, code, display, want string }{
		{gencatBusAgencyID, "L0889", "", "113"},                // in the reviewed table
		{gencatBusAgencyID, "L1781", "e15.2", "e15.2"},         // the file already says it
		{gencatBusAgencyID, "L0062", "", noPublicCode},         // only the Generalitat's own number
		{gencatBusAgencyID, "L9998", "Clic.cat", noPublicCode}, // a service, not a line
		{gencatBusAgencyID, "L9999", "603", "603"},
		{atmUrbanAgencyID, "LIO-395", "", "395"},
		{atmUrbanAgencyID, "TRD-U1", "", "U1"},
		{"moventis", "C-10", "", "C-10"},
		{"fgc", "L6", "", "L6"},
	} {
		r := labelled(tc.agency, rtRoute{Code: tc.code, DisplayCode: tc.display, Name: "A - B"})
		if got := r.displayCode(); got != tc.want {
			t.Errorf("%s:%s is shown as %q, want %q", tc.agency, tc.code, got, tc.want)
		}
		if r.Code != tc.code {
			t.Errorf("%s:%s: the key of the links became %q", tc.agency, tc.code, r.Code)
		}
		source := tc.display
		if source == "" {
			source = tc.code
		}
		if got := r.sourceCode(); got != source {
			t.Errorf("%s:%s is matched on %q, want the source's %q", tc.agency, tc.code, got, source)
		}
	}
	if got := labelled(gencatBusAgencyID, rtRoute{Code: "L0062"}).searchCode(); got != "L0062" {
		t.Errorf("a line without a public code is looked up by %q", got)
	}
	if got := labelled(tmbAgencyID, rtRoute{Code: "62", Name: "<M> Clot / Ciutat Meridiana"}).Name; got != "Metro Clot / Ciutat Meridiana" {
		t.Errorf("TMB's metro sign = %q", got)
	}
}

// A slip in the table would silently leave a line as it was, or name it twice.
func TestTheTableOfLineLabelsIsWellFormed(t *testing.T) {
	seen, agencies := map[string]bool{}, map[string]bool{}
	for _, id := range strings.Fields(`amb atm_urban gencat_bus moventis_costa moventis_lleida moventis_sarfa moventis_tcc renfe_rodalies sagales teisa tmesa_terrassa tram_tbs tram_tbx`) {
		agencies[id] = true
	}
	for i, line := range strings.Split(strings.TrimRight(lineLabelsRaw, "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 3 || len(f) > 5 || !agencies[f[0]] || f[1] == "" {
			t.Errorf("line %d: %q", i+1, line)
			continue
		}
		if key := f[0] + ":" + f[1]; seen[key] {
			t.Errorf("line %d: %s is there twice", i+1, key)
		} else {
			seen[key] = true
		}
		empty := true
		for _, v := range f[2:] {
			if v != strings.TrimSpace(v) {
				t.Errorf("line %d: spaces around %q", i+1, v)
			}
			empty = empty && v == ""
		}
		if empty {
			t.Errorf("line %d changes nothing", i+1)
		}
	}
	if len(seen) < 300 {
		t.Errorf("only %d lines in the table", len(seen))
	}
}

func TestALegShowsThePublicCodeAndKeepsTheKey(t *testing.T) {
	old, had := rtCatalog.Load(gencatBusAgencyID)
	t.Cleanup(func() {
		if had {
			rtCatalog.Store(gencatBusAgencyID, old)
		} else {
			rtCatalog.Delete(gencatBusAgencyID)
		}
	})
	storeRTCatalog(gencatBusAgencyID, &rtCatalogOp{AgencyID: gencatBusAgencyID, Lines: []rtRoute{{Code: "L0889", Color: "#123456"}}})
	if shown, color := shownLine(gencatBusAgencyID, "L0889"); shown != "113" || color != "#123456" {
		t.Errorf("L0889 is shown as %q, %v", shown, color)
	}
	if shown, color := shownLine(gencatBusAgencyID, "L4444"); shown != "L4444" || color != nil {
		t.Errorf("a line the catalog lacks = %q, %v", shown, color)
	}
	if got := legLine(O("lineId", gencatBusAgencyID+":L0109", "lineCode", "N80")); got != "L0109" {
		t.Errorf("the key of the leg = %q", got)
	}
	if got := legLine(O("lineId", "3", "lineCode", "L3")); got != "L3" {
		t.Errorf("the key of a town leg = %q", got)
	}
}
