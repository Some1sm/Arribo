package main

import (
	"strconv"
	"strings"
)

// arrivalDirection says which way a predicted bus goes, by the destination the
// operator gives it. The feed names the line and not the direction, and a bus
// station in mid-route serves both: such a bus was drawn once on each of them.
//
// "" means it cannot be told, at a stop that several directions share.
func arrivalDirection(prof *rtLineProfile, stopID, headsign string) string {
	if prof == nil {
		return ""
	}
	type choice struct {
		id     string
		first  bool // every pattern of this direction starts at the stop
		points int
	}
	want := foldStationName(headsignDestination(headsign))
	var found []choice
	for i := range prof.Directions {
		d := &prof.Directions[i]
		at := -1
		for j, st := range d.Stops {
			if st.ID == stopID {
				at = j
				break
			}
		}
		if at < 0 {
			continue
		}
		points := max(sameDestination(want, d.Headsign), sameDestination(want, d.Stops[len(d.Stops)-1].Name))
		id := strconv.Itoa(d.DirectionID)
		known := false
		for k := range found {
			if found[k].id == id {
				found[k].first = found[k].first && at == 0
				found[k].points = max(found[k].points, points)
				known = true
			}
		}
		if !known {
			found = append(found, choice{id: id, first: at == 0, points: points})
		}
	}
	if len(found) == 1 {
		return found[0].id
	}
	best, tie := -1, false
	for i, c := range found {
		switch {
		case c.points == 0:
		case best < 0 || c.points > found[best].points:
			best, tie = i, false
		case c.points == found[best].points:
			tie = true
		}
	}
	if best >= 0 && !tie {
		return found[best].id
	}
	// Nothing in the name helps. A bus on its way to a terminus can only be on
	// the direction that does not start there.
	arriving := ""
	for _, c := range found {
		if c.first {
			continue
		}
		if arriving != "" {
			return ""
		}
		arriving = c.id
	}
	return arriving
}

// headsignDestination is the part of "(C10) BCN - MATARÓ" the bus goes to.
func headsignDestination(s string) string {
	if i := strings.LastIndex(s, " - "); i >= 0 && strings.TrimSpace(s[i+3:]) != "" {
		return s[i+3:]
	}
	return s
}

// sameDestination scores how well a direction's name fits a folded destination:
// 100 the same, 50 one inside the other, else the words of four letters or more
// they share.
func sameDestination(want, name string) int {
	name = foldStationName(name)
	if want == "" || name == "" {
		return 0
	}
	if want == name {
		return 100
	}
	if strings.Contains(" "+name+" ", " "+want+" ") || strings.Contains(" "+want+" ", " "+name+" ") {
		return 50
	}
	n := 0
	for _, w := range strings.Fields(want) {
		if len(w) >= 4 && strings.Contains(" "+name+" ", " "+w+" ") {
			n++
		}
	}
	return n
}

// boardDirection is arrivalDirection for a stop's board: which direction a row
// belongs to, whether it belongs on the board asked for, and whether it can be
// compared with that direction's timetable.
func boardDirection(prof *rtLineProfile, stopID, headsign, asked string) (dir string, listed, compare bool) {
	dir = arrivalDirection(prof, stopID, headsign)
	one := asked == "0" || asked == "1"
	if dir == "" {
		return asked, true, prof == nil || !one
	}
	return dir, !one || dir == asked, true
}
