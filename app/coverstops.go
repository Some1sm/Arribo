package main

// Which stops to ask about when a source answers one stop at a time.
//
// An answer lists the buses still to reach that stop, so the later a stop is on
// its route the more of the route it shows, and a stop several lines share
// shows all of them at once.

type coverStop struct {
	stopID, stopName, code string
	lines                  map[string]bool // the lines that pass there
}

type coverRoute struct {
	code string
	dir  int
}

// pickCoverStops takes, one by one, the stop that adds the most route not seen
// yet, summed over every line and direction (1 is one whole route), until maxN
// or until the best one adds less than minGain. Terminals are left out: many
// sources give no arrival at the last stop.
func pickCoverStops(op *rtCatalogOp, include func(code string) bool, maxN int, minGain float64) []coverStop {
	if op == nil || op.Profiles == nil {
		return nil
	}
	type seat struct {
		route coverRoute
		share float64
	}
	seats := map[string][]seat{}
	info := map[string]*coverStop{}
	for _, r := range op.Lines {
		prof := op.Profiles[r.Code]
		if prof == nil || !include(r.Code) {
			continue
		}
		for _, d := range prof.Directions {
			start, end := 1, len(d.Stops)-1
			if end <= start {
				start, end = 0, len(d.Stops)
			}
			for i := start; i < end; i++ {
				st := d.Stops[i]
				if st.ID == "" {
					continue
				}
				share := float64(i+1) / float64(len(d.Stops))
				seats[st.ID] = append(seats[st.ID], seat{coverRoute{r.Code, d.DirectionID}, share})
				if info[st.ID] == nil {
					info[st.ID] = &coverStop{stopID: st.ID, stopName: st.Name, code: r.Code, lines: map[string]bool{}}
				}
				info[st.ID].lines[r.Code] = true
			}
		}
	}
	seen := map[coverRoute]float64{}
	var out []coverStop
	for len(out) < maxN {
		best, bestGain := "", 0.0
		for id, list := range seats {
			gain := 0.0
			for _, s := range list {
				gain += max(0, s.share-seen[s.route])
			}
			if gain > bestGain+1e-9 || (gain > bestGain-1e-9 && best != "" && id < best) {
				best, bestGain = id, gain
			}
		}
		if best == "" || bestGain < minGain {
			break
		}
		for _, s := range seats[best] {
			seen[s.route] = max(seen[s.route], s.share)
		}
		out = append(out, *info[best])
	}
	return out
}
