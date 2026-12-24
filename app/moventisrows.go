package main

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// movTripETA reads the rows of one destination at a stop: the tracked buses
// ("real":"S") in order of time, and the hours of the timetable rows. Both can
// come together, as a list or as an object (movTripRows).
func movTripETA(lineID int, dest string, raw any) (movStopETA, bool) {
	type bus struct {
		sec float64
		acc *bool
	}
	var buses []bus
	out := movStopETA{LineID: lineID, Dest: dest}
	_, object := raw.(map[string]any)
	for _, item := range movTripRows(raw) {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		switch kind, _ := row["real"].(string); kind {
		case "S":
			text, _ := row["minutos"].(string)
			m := reMovRealtime.FindStringSubmatch(text)
			if m == nil {
				continue
			}
			mins, _ := strconv.Atoi(m[1])
			secs, _ := strconv.ParseFloat(m[2], 64)
			buses = append(buses, bus{sec: float64(mins)*60 + secs, acc: parseMovAdaptada(row["adaptada"])})
		case "N":
			if hora, _ := row["hora"].(string); object && reMovHora.MatchString(hora) {
				out.Sched = append(out.Sched, strings.TrimSpace(hora))
			}
		}
	}
	sort.SliceStable(buses, func(i, j int) bool { return buses[i].sec < buses[j].sec })
	for _, b := range buses {
		out.EtaSec = append(out.EtaSec, b.sec)
		out.Accessible = append(out.Accessible, b.acc)
	}
	sort.Strings(out.Sched)
	return out, len(out.EtaSec) > 0 || len(out.Sched) > 0
}

// movBusSpeedKmh is the speed a bus's arrival is counted with: its own, within
// what a line manages over a stretch. A stopped or crawling bus says little, so
// it gets its line's usual one.
func movBusSpeedKmh(lineID int, kmh float64) float64 {
	if !(kmh >= 12) {
		kmh = movSpeedKmh[lineID]
		if kmh <= 0 {
			kmh = movDefaultSpeedKmh
		}
	}
	return math.Max(18, math.Min(50, kmh))
}

// movAskMissing is how often the site's list is asked again for a followed line
// that is not in it.
const movAskMissing = 4 * time.Hour

// askForMissing says whether to read the list again now because it lacks a
// followed line. Only the poller calls it.
func (p *movPoller) askForMissing(s *movStatic) bool {
	if !movStaticMissingLines(s, p.lineIDs) || time.Since(p.lastAsked) < movAskMissing {
		return false
	}
	p.lastAsked = time.Now()
	return true
}

// parseMovDuration parses Moventis Spanish/Catalan ETA strings like
// "19 min 54 s", "01 h 00 min 54 s", "54 s", "Imminent" -> seconds.
func parseMovDuration(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	if strings.Contains(s, "imminent") || strings.Contains(s, "inminent") || s == "ara" || s == "< 1 min" {
		return 0, true
	}
	fields := strings.Fields(s)
	var total float64
	matched := false
	for i := 0; i < len(fields); i++ {
		n, err := strconv.ParseFloat(fields[i], 64) // the seconds can have decimals
		if err != nil {
			continue
		}
		if i+1 < len(fields) {
			unit := fields[i+1]
			switch {
			case strings.HasPrefix(unit, "h"):
				total += n * 3600
				matched = true
				i++
			case strings.HasPrefix(unit, "min"):
				total += n * 60
				matched = true
				i++
			case unit == "s" || strings.HasPrefix(unit, "seg"):
				total += n
				matched = true
				i++
			}
		}
	}
	return total, matched
}
