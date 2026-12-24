package main

// Which way a bus of Girona goes at a stop.

// gironaStopDirections lists the directions whose own stops include this one's
// code: in the others its name would be that of the stop across the street.
func gironaStopDirections(cat *gironaAppBusLineCatalog, dirMap map[string]string, agencyID string, stop rtLineStop) (own []string) {
	code := gironaStopCodi(agencyID, stop)
	if cat == nil || code == "" {
		return nil
	}
	for _, d := range []string{"0", "1"} {
		if dirMap[d] == "" {
			continue
		}
		for _, s := range cat.stopsForDir(dirMap[d]) {
			if s.Codi == code {
				own = append(own, d)
				break
			}
		}
	}
	return own
}
