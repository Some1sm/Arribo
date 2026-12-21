package main

import "testing"

func TestResolveMovDirection(t *testing.T) {
	t.Parallel()

	biProf := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Palafrugell",
				Stops: []rtLineStop{
					{ID: "G0", Name: "Girona Estació"},
					{ID: "SHARED", Name: "Palamós Centre"},
					{ID: "ONLY0", Name: "Mont-ras"},
					{ID: "P0", Name: "Palafrugell"},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Girona",
				Stops: []rtLineStop{
					{ID: "P0", Name: "Palafrugell"},
					{ID: "ONLY1", Name: "La Bisbal"},
					{ID: "SHARED", Name: "Palamós Centre"},
					{ID: "G0", Name: "Girona Estació"},
				},
			},
		},
	}

	singleProf := &rtLineProfile{
		Code: "C1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Circular",
				Stops: []rtLineStop{
					{ID: "S1", Name: "Plaça"},
					{ID: "S2", Name: "Mercat"},
				},
			},
		},
	}

	originDestHeadsignProf := &rtLineProfile{
		Code: "E3",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Girona - Palafrugell",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Palamós"},
					{ID: "END0", Name: "Palafrugell"},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Palafrugell - Girona",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Palamós"},
					{ID: "END1", Name: "Girona Estació"},
				},
			},
		},
	}

	terminusOnlyProf := &rtLineProfile{
		Code: "L4",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Centre"},
					{ID: "END0", Name: "Estació de França"},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Centre"},
					{ID: "END1", Name: "Hospital Trueta"},
				},
			},
		},
	}

	bcnProf := &rtLineProfile{
		Code: "e1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Barcelona",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Sabadell"},
					{ID: "END0", Name: "Fabra i Puig"},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Sabadell",
				Stops: []rtLineStop{
					{ID: "SHARED", Name: "Sabadell"},
					{ID: "END1", Name: "Sabadell Centre"},
				},
			},
		},
	}

	ambiguousProf := &rtLineProfile{
		Code: "AMB",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Centre",
				Stops:       []rtLineStop{{ID: "SHARED", Name: "Hub"}, {ID: "E0", Name: "Centre"}},
			},
			{
				DirectionID: 1,
				Headsign:    "Centre",
				Stops:       []rtLineStop{{ID: "SHARED", Name: "Hub"}, {ID: "E1", Name: "Centre"}},
			},
		},
	}

	cases := []struct {
		name     string
		prof     *rtLineProfile
		stopID   string
		headsign string
		wantDir  int
		wantOK   bool
	}{
		{"nil_profile", nil, "SHARED", "Palafrugell", -1, false},
		{"empty_directions", &rtLineProfile{Code: "X"}, "SHARED", "Palafrugell", -1, false},
		{"single_dir_profile_known_stop_empty_headsign", singleProf, "S1", "", 0, true},
		{"single_dir_profile_unknown_stop", singleProf, "OTHER", "", 0, true},
		{"single_dir_stop_on_bidirectional_line_dir0", biProf, "ONLY0", "", 0, true},
		{"single_dir_stop_on_bidirectional_line_dir1", biProf, "ONLY1", "irrelevant", 1, true},
		{"bidirectional_exact_headsign_dir0", biProf, "SHARED", "Palafrugell", 0, true},
		{"bidirectional_exact_headsign_case_accent", biProf, "SHARED", "PALAFRUGELL", 0, true},
		{"bidirectional_origin_dest_dir0", biProf, "SHARED", "GIRONA - PALAFRUGELL", 0, true},
		{"bidirectional_origin_dest_dir1", biProf, "SHARED", "PALAFRUGELL - GIRONA", 1, true},
		{"bidirectional_multi_segment_origin_dest", biProf, "SHARED", "(L1) GIRONA - PALAMÓS - PALAFRUGELL", 0, true},
		{"bidirectional_origin_dest_profile_headsigns_full", originDestHeadsignProf, "SHARED", "GIRONA - PALAFRUGELL", 0, true},
		{"bidirectional_origin_dest_profile_headsigns_short", originDestHeadsignProf, "SHARED", "Girona", 1, true},
		{"terminus_fallback_dir0_accents", terminusOnlyProf, "SHARED", "CENTRE - ESTACIO DE FRANCA", 0, true},
		{"terminus_fallback_dir1", terminusOnlyProf, "SHARED", "Hospital Trueta", 1, true},
		{"bcn_barcelona_alias", bcnProf, "SHARED", "SABADELL - BCN", 0, true},
		{"branch_stop_fallback_all_directions", biProf, "VARIANT_STOP", "GIRONA - PALAFRUGELL", 0, true},
		{"bidirectional_empty_headsign_unresolved", biProf, "SHARED", "", -1, false},
		{"bidirectional_punctuation_headsign_unresolved", biProf, "SHARED", " - / ", -1, false},
		{"bidirectional_unknown_headsign_unresolved", biProf, "SHARED", "Figueres", -1, false},
		{"ambiguous_headsign_matches_both_unresolved", ambiguousProf, "SHARED", "Centre", -1, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDir, gotOK := resolveMovDirection(tc.prof, tc.stopID, tc.headsign)
			if gotDir != tc.wantDir || gotOK != tc.wantOK {
				t.Fatalf("resolveMovDirection(%q, %q) = (%d, %v), want (%d, %v)",
					tc.stopID, tc.headsign, gotDir, gotOK, tc.wantDir, tc.wantOK)
			}
		})
	}
}

func TestRtDropOnlyDirs(t *testing.T) {
	t.Parallel()

	prof := &rtLineProfile{
		Code: "1",
		Directions: []rtLineDirection{
			{
				DirectionID: 0,
				Headsign:    "Palafrugell",
				Stops: []rtLineStop{
					{ID: "G0", Name: "Girona"},
					{ID: "MID", Name: "Palamós"},
					{ID: "ALIGHT_MID", Name: "Drop Mid", SubeBaja: movSubeBajaAlightOnly},
					{ID: "P0", Name: "Palafrugell"},
				},
			},
			{
				DirectionID: 1,
				Headsign:    "Girona",
				Stops: []rtLineStop{
					{ID: "P0", Name: "Palafrugell"},
					{ID: "ALIGHT_MID", Name: "Drop Mid"},
					{ID: "MID", Name: "Palamós"},
					{ID: "G0", Name: "Girona"},
				},
			},
		},
	}

	// Shared terminal P0: dir 0 terminates (drop-only), dir 1 originates (boardable).
	dropP0, hasBoardP0 := rtDropOnlyDirs(prof, "P0")
	if !hasBoardP0 || !dropP0[0] || dropP0[1] {
		t.Fatalf("P0: drop=%v hasBoard=%v, want drop={0:true} hasBoard=true", dropP0, hasBoardP0)
	}

	// Regular bidirectional mid-stop: both boardable, neither drop-only.
	dropMid, hasBoardMid := rtDropOnlyDirs(prof, "MID")
	if !hasBoardMid || len(dropMid) != 0 {
		t.Fatalf("MID: drop=%v hasBoard=%v, want drop={} hasBoard=true", dropMid, hasBoardMid)
	}

	// Mid-route alight-only stop in dir 0, boardable in dir 1.
	dropAlight, hasBoardAlight := rtDropOnlyDirs(prof, "ALIGHT_MID")
	if !hasBoardAlight || !dropAlight[0] || dropAlight[1] {
		t.Fatalf("ALIGHT_MID: drop=%v hasBoard=%v, want drop={0:true} hasBoard=true", dropAlight, hasBoardAlight)
	}

	// One-way terminal with no boarding direction.
	oneWay := &rtLineProfile{
		Code: "ONE",
		Directions: []rtLineDirection{{
			DirectionID: 0,
			Stops:       []rtLineStop{{ID: "A"}, {ID: "B"}},
		}},
	}
	dropB, hasBoardB := rtDropOnlyDirs(oneWay, "B")
	if hasBoardB || !dropB[0] {
		t.Fatalf("oneWay B: drop=%v hasBoard=%v, want drop={0:true} hasBoard=false", dropB, hasBoardB)
	}
}
