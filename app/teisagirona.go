package main

// Which stop of Girona's website (web2.girona.cat/appbus) each stop of TEISA's
// lines in Girona and Salt is. The two name them in their own way ("c. de la
// Sèquia Monar", "C. Sta. Eugènia - C. Monar") but list them in the same order:
// those with the same name are matched first, and those between two of them by
// their place when both lists have as many there.

import "sync"

const teisaSameName = 0.5 // of gironaNameSimilarity

// teisaGironaStops is one direction matched, kept until either list changes.
type teisaGironaStops struct {
	stops []*rtLineStop
	site  []gironaAppBusStop
	codis []string // "" for a stop the website does not have for sure
}

var teisaGironaMatched sync.Map // line and direction -> *teisaGironaStops

// teisaGironaCodi is the website's number of the stop at that place of the line, "" when
// it is not known.
func teisaGironaCodi(lineNum, dirWord string, stop rtLineStop, at, total int, site []gironaAppBusStop) string {
	op := catalogOp(teisaAgencyID)
	if op == nil || at < 0 || len(site) == 0 {
		return ""
	}
	for code, num := range gironaTeisaOwn {
		prof := op.Profiles[code]
		if num != lineNum || prof == nil {
			continue
		}
		for i := range prof.Directions {
			stops := prof.Directions[i].Stops
			if len(stops) != total || at >= total || stops[at].ID != stop.ID {
				continue
			}
			key := lineNum + dirWord
			if v, ok := teisaGironaMatched.Load(key); ok {
				if m := v.(*teisaGironaStops); &m.stops[0] == &stops[0] && len(m.stops) == total && &m.site[0] == &site[0] && len(m.site) == len(site) {
					return m.codis[at]
				}
			}
			m := &teisaGironaStops{stops, site, matchGironaStops(stops, site)}
			teisaGironaMatched.Store(key, m)
			return m.codis[at]
		}
	}
	return ""
}

func matchGironaStops(stops []*rtLineStop, site []gironaAppBusStop) []string {
	n, k := len(stops), len(site)
	// best[i][j]: the most likeness of the stops from i on with the website's from j on.
	best, alike := make([][]float64, n+1), make([][]float64, n)
	best[n] = make([]float64, k+1)
	for i := n - 1; i >= 0; i-- {
		best[i], alike[i] = make([]float64, k+1), make([]float64, k)
		for j := k - 1; j >= 0; j-- {
			best[i][j] = max(best[i+1][j], best[i][j+1])
			if s := gironaNameSimilarity(stops[i].Name, site[j].Name); s >= teisaSameName {
				alike[i][j] = s
				best[i][j] = max(best[i][j], s+best[i+1][j+1])
			}
		}
	}
	codis := make([]string, n)
	fromI, fromJ := 0, 0 // after the last pair
	between := func(i, j int) {
		if i-fromI == j-fromJ {
			for d := range i - fromI {
				codis[fromI+d] = site[fromJ+d].Codi
			}
		}
		fromI, fromJ = i+1, j+1
	}
	for i, j := 0, 0; i < n && j < k; {
		switch {
		case alike[i][j] > 0 && best[i][j] == alike[i][j]+best[i+1][j+1]:
			// Two stops of one street are as alike: their place says which.
			if s := alike[i][j]; (j == 0 || alike[i][j-1] != s) && (j == k-1 || alike[i][j+1] != s) {
				between(i, j)
				codis[i] = site[j].Codi
			}
			i, j = i+1, j+1
		case best[i][j] == best[i+1][j]:
			i++
		default:
			j++
		}
	}
	between(n, k)
	return codis
}
