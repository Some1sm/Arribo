package main

import "testing"

func TestCompaniesOfTheSharedFilesHaveTheNamesRidersKnow(t *testing.T) {
	for published, want := range map[string]string{
		".liO 31": "liO Occitanie", ".liO 66": "liO Occitanie",
		"ALSINA GRAELLS": "ALSA (Alsina Graells)", "SA Alsina Graells de Auto Transportes": "ALSA (Alsina Graells)",
		"Grup d'empreses: SA Alsina Graells AT, LHIFE": "ALSA (Alsina Graells) i HIFE",
		"HIFE": "HIFE", "La Hispano de Fuente en Segures, SA (HIFE)": "HIFE",
		"HIFE - Hispano de Fuente en Segures, SA":       "HIFE",
		"Transports Elèctrics Interurbans, SA -TEISA-":  "TEISA",
		"Teisa Interurbans":                             "TEISA",
		"Teresa y José Plana, Empresa Plana, SL":        "Empresa Plana",
		"Empresa Plana":                                 "Empresa Plana",
		"Cintoi Bus - Empresa Plana":                    "Cintoi Bus - Empresa Plana",
		"La Hispano Igualadina, SL":                     "Monbus (La Hispano Igualadina)",
		"ALSA - Nex Continental":                        "ALSA",
		"E. MONTFERRI HNOS., S.L.":                      "Montferri Hermanos",
		"Montferri Hermanos, SL":                        "Montferri Hermanos",
		"Autocars Barrera, SL":                          "Autocars Barrera",
		"Autocares Barrera, SL":                         "Autocars Barrera",
		"Autocares Izaro":                               "Autocares Ízaro",
		"Balliu SL":                                     "Balliu",
		"17 Bages Bus, SAU":                             "17 Bages Bus",
		"Autocares R. Font, SAU i Marfina Bus, SA":      "Autocares R. Font i Marfina Bus",
		"Miguel Gamon, SL/Autobusos de Lleida, SA":      "Miguel Gamón i Autobusos de Lleida",
		"Autocars Martí Pi, SA (AMPSA)":                 "Autocars Martí Pi (AMPSA)",
		"SA Masats Transports Generals":                 "Masats Transports Generals",
		"AUTOCARS FRANCH SL":                            "Autocars Franch",
		"SARFA SL":                                      "Sarfa",
		"Soler i Sauret, SA":                            "Soler i Sauret",
		"Companyia del Ferrocarril d'Olot a Girona, SA": "Companyia del Ferrocarril d'Olot a Girona",
		"TPO": "TPO", "Martorell": "Bus urbà de Martorell", "": "",
	} {
		for range 2 { // the second answer is the remembered one
			if got := gencatSubOperatorLabel(published); got != want {
				t.Errorf("%q = %q, want %q", published, got, want)
			}
		}
	}
}

func TestALineShowsItsCompanyAndNotTheFileItComesFrom(t *testing.T) {
	lio := rtRoute{Code: "LIO-395", SubAgency: ".liO 31"}
	if got := lineCompany(atmUrbanOperator, lio); got != "liO Occitanie" {
		t.Errorf("LIO-395 = %q", got)
	}
	if got := lineCompany(gencatBusOperator, rtRoute{Code: "x"}); got != gencatBusOperator.Name {
		t.Errorf("without a company = %q, want the group", got)
	}
	// An operator with a file of its own is the company, whatever the file says.
	if got := lineCompany(rubibusOperator, rtRoute{Code: "L1", SubAgency: "Rubíbus, SA"}); got != rubibusOperator.Name {
		t.Errorf("Rubí = %q", got)
	}
	obj := enrichCatalogLineMeta(O("agency", lineCompany(atmUrbanOperator, lio)), atmUrbanOperator, lio)
	if obj.Str("groupName") != atmUrbanOperator.Name || obj.Str("agency") != "liO Occitanie" {
		t.Errorf("catalogue line = %v", toJSON(obj))
	}

	stop := func(companies ...string) string {
		var lines []catalogStopLine
		for _, c := range companies {
			lines = append(lines, catalogStopLine{&rtRoute{Code: c, SubAgency: c}, "s"})
		}
		return stopCompanies(gencatBusOperator, lines, "Interurbà")
	}
	for want, got := range map[string]string{
		"Interurbà":      stop(""),
		"HIFE":           stop("HIFE", "HIFE"),
		"HIFE, TEISA":    stop("HIFE", "TEISA", "HIFE"),
		"HIFE, TEISA +1": stop("HIFE", "TEISA", "Balliu SL"),
		"Soler i Sauret": stop("Soler i Sauret, SA", ""),
	} {
		if got != want {
			t.Errorf("stop = %q, want %q", got, want)
		}
	}
}

// The ATM has used TRD_ and TOR_ for either town.
func TestTorderaAndTorredembarraAreToldApartByTheirCompany(t *testing.T) {
	for _, tc := range []struct{ id, company, short, code string }{
		{"TOR_1", "HIFE", "L1", "TDB-L1"},
		{"TRD_1", "HIFE", "L1", "TDB-L1"},
		{"TRD_1", "La Hispano de Fuente en Segures, SA", "9", "TDB-9"},
		{"TRD_", "Autocares Barrera, SL", "U1", "TRD-U1"},
		{"TOR_", "Autocares Barrera, SL", "U1", "TRD-U1"},
		{"TOR_", "Autocares Barrera, SL", "L1", "TRD-L1"},
		{"TOR_", "", "Citybus", "TRD-Citybus"},
		{"TRD_1", "", "L2", "TDB-L2"},
	} {
		if code, _ := formatAtmUrbanRoute(tc.id, tc.company, tc.id+"x", tc.short, "Ruta"); code != tc.code {
			t.Errorf("%s of %q, %s = %s, want %s", tc.id, tc.company, tc.short, code, tc.code)
		}
	}
	for _, code := range []string{"TDB-L1", "TRD-U1"} {
		if atmUrbanUnprefixedCode(code) == "" {
			t.Errorf("%s is not read as a town's line", code)
		}
	}
}
