package main

import "testing"

func TestRenfeReservedTrainsNeverReplaceLocalOnes(t *testing.T) {
	end := func(agency, stop string) (string, railEnd) {
		return agency + "\x00" + stop, railEnd{Agency: agency, StopID: stop}
	}
	origins, dests := map[string]railEnd{}, map[string]railEnd{}
	for _, ag := range []string{"renfe_rodalies", renfeLDAgencyID} {
		k, v := end(ag, "a")
		origins[k] = v
		k, v = end(ag, "b")
		dests[k] = v
	}
	leg := func(agency, line string, board, alight int64) railLeg {
		return railLeg{Agency: agency, Line: line, Trip: line, BoardStop: "a", AlightStop: "b", BoardKey: agency + "a", AlightKey: agency + "b", Board: board, Alight: alight}
	}
	const depart = 1000
	// The AVE leaves later and arrives earlier: it would beat the local train.
	first := []railLeg{leg("renfe_rodalies", "R11", 2000, 9000), leg(renfeLDAgencyID, "AVEF", 3000, 5000)}
	local, all := combineRailKeepingLocal(first, nil, origins, dests, depart, 80, 2000, "fastest")
	if len(local) != 1 || local[0].Legs[0].Line != "R11" {
		t.Fatalf("local = %+v", local)
	}
	if len(all) != 2 || all[0].Legs[0].Line != "AVEF" || all[1].Legs[0].Line != "R11" {
		t.Fatalf("all = %+v", all)
	}
	// A regional train of renfe_ld is an ordinary one.
	if reservedTrain(renfeLDAgencyID, "MDV") || !reservedTrain(renfeLDAgencyID, "AVL") || reservedTrain("renfe_rodalies", "R11") {
		t.Fatal("reservedTrain")
	}
}

// A rail path is stored once and draws the train of either direction.
func TestRailPathsBothWays(t *testing.T) {
	path := [][2]float64{{41.0, 1.0}, {41.1, 1.1}, {41.2, 1.3}}
	seg := roadSegment{From: path[0], To: path[2], Path: encodePolyline5(path)}
	idx := roadIndex{roadCell(seg.From): {seg}}.bothWays()
	if got := idx.between(path[0], path[2], 0.001); len(got) != 3 || got[1] != path[1] {
		t.Fatalf("there: %v", got)
	}
	if got := idx.between(path[2], path[0], 0.001); len(got) != 3 || got[0] != path[2] || got[1] != path[1] {
		t.Fatalf("back: %v", got)
	}
}
