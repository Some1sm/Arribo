package main

import (
	"strings"
	"testing"
)

func TestTidyName(t *testing.T) {
	for in, want := range map[string]string{
		// names in capitals
		"MONELLS - MADREMANYA - JUIÀ - GIRONA":              "Monells - Madremanya - Juià - Girona",
		"EL PINAR - CAN SERRAFOSSÀ":                         "El Pinar - Can Serrafossà",
		"e11.1 MATARO (CENTRE) - BARCELONA (PER AUTOPISTA)": "e11.1 Mataró (Centre) - Barcelona (per Autopista)",
		"L'HOSPITALET DE L. - BARCELONA":                    "L'Hospitalet de L. - Barcelona",
		"LA VALL D'EN BAS":                                  "La Vall d'en Bas",
		"BARCELONA, ESTACIÓ DEL NORD":                       "Barcelona, Estació del Nord",
		"CAN PERE - LA FOSCA":                               "Can Pere - La Fosca",
		"AEROPORT BCN - RENFE UAB":                          "Aeroport BCN - RENFE UAB",
		"C-31 KM 362 SANT PERE":                             "C-31 km 362 Sant Pere",
		"JOAN XXIII - JAUME I":                              "Joan XXIII - Jaume I",
		"ESTACIÓ RUBÍ+D - CAN ROSÉS":                        "Estació Rubí+D - Can Rosés",
		"T-BUS (SC)":                                        "T-Bus (SC)",
		"PL CENTRE-CTRA VALLVIDRERA":                        "Pl Centre-Ctra. Vallvidrera",
		"L''ESCALA, POBLA SEC":                              "L'Escala, Pobla Sec",
		"SANT SADURNÍ D`ANOIA":                              "Sant Sadurní d'Anoia",
		"TOSSA-LLAGOSTERA-GIRONA-ROSES-CADAQUES":            "Tossa-Llagostera-Girona-Roses-Cadaqués",
		"BOURG MADAME - MONT LOUIS":                         "Bourg Madame - Mont Louis",
		"VILA-SECA":                                         "Vila-seca",
		// other faults
		"C/ Major":                         "C. Major",
		"c/Sant Joan, 2":                   "c. Sant Joan, 2",
		"Palamos, C/. Pedro":               "Palamos, C. Pedro",
		"Av . de Montevideo":               "Av. de Montevideo",
		"Avda.Carles III":                  "Av. Carles III",
		"Av Madrid - Arizala":              "Av. Madrid - Arizala",
		"Crta. Palamós":                    "Ctra. Palamós",
		"c.Dr. Trueta (pl.Mercè Rodoreda)": "c. Dr. Trueta (pl. Mercè Rodoreda)",
		"C.C.Splau":                        "C.C.Splau",
		"Av. Catalunya ,19":                "Av. Catalunya, 19",
		"Molins de Rei        -Maçanet":    "Molins de Rei - Maçanet",
		"Pont de la Vela (A)- Concordia":   "Pont de la Vela (A) - Concordia",
		"Pl. Països Catalans (":            "Pl. Països Catalans",
		"Campus (marquesina))":             "Campus (marquesina)",
		"L´Havana":                         "L'Havana",
		"e11.1 Barcelona - Mataró":         "e11.1 Barcelona - Mataró",
		"Vilafranca-Sant Pere, km 1,5":     "Vilafranca-Sant Pere, km 1,5",
		"av. Celdoni 24 - c- Guixa":        "av. Celdoni 24 - c- Guixa",
		"Hospital":                         "Hospital",
		"CAP":                              "CAP",
		"":                                 "",
	} {
		got := tidyName(in)
		if got != want {
			t.Errorf("tidyName(%q) = %q, want %q", in, got, want)
		}
		if again := tidyName(got); again != got {
			t.Errorf("tidyName is not stable: %q -> %q -> %q", in, got, again)
		}
	}
}

// What a person typed with the source's spelling still finds the shown name.
func TestFoldQueryFindsOldSpellings(t *testing.T) {
	for typed, shown := range map[string]string{
		"avda madrid": "Avda. Madrid", "C/Sant Joan": "C/Sant Joan", "crta. palamos": "Crta. Palamós",
		"c.major": "c.Major", "MATARO": "MATARO (CENTRE)", "l´havana": "L´Havana",
	} {
		if have, want := foldStationName(tidyName(shown)), foldQuery(typed); !strings.Contains(have, want) {
			t.Errorf("%q (shown %q) does not find %q: %q lacks %q", typed, tidyName(shown), shown, have, want)
		}
	}
}

func TestStoreRTCatalogTidiesACopy(t *testing.T) {
	op := &rtCatalogOp{
		AgencyID: "names_test",
		Lines:    []rtRoute{{Code: "L1", Name: "EL PINAR - CAN ROSÉS"}},
		Profiles: map[string]*rtLineProfile{"L1": {Code: "L1", Directions: []rtLineDirection{
			{Headsign: "CAN ROSÉS", Stops: []*rtLineStop{{ID: "A1", Name: "EL PINAR"}}},
		}}},
	}
	storeRTCatalog(op.AgencyID, op)
	defer rtCatalog.Delete(op.AgencyID)
	v, _ := rtCatalog.Load(op.AgencyID)
	got := v.(*rtCatalogOp)
	d := got.Profiles["L1"].Directions[0]
	if got.Lines[0].Name != "El Pinar - Can Rosés" || d.Headsign != "Can Rosés" || d.Stops[0].Name != "El Pinar" {
		t.Errorf("published names: %q %q %q", got.Lines[0].Name, d.Headsign, d.Stops[0].Name)
	}
	if got.Lines[0].Code != "L1" || d.Stops[0].ID != "A1" {
		t.Error("codes and ids must not change")
	}
	if op.Lines[0].Name != "EL PINAR - CAN ROSÉS" || op.Profiles["L1"].Directions[0].Stops[0].Name != "EL PINAR" {
		t.Error("the poller's own catalog must keep the source's spelling")
	}
}
