package main

import "regexp"

// The ways people name a railway station: "Rodalies de Mataró", "estació de
// Mataró", "estación de tren de Mataró", "Mataró train station". Without this
// an address search answers with whatever is near those words.
var (
	reStationBefore = regexp.MustCompile(`^(?:l |la |the )?(?:(?:estacio|estacion|station)(?: (?:de|d|del|of))?(?: (?:la|l|les|los))?(?: (?:tren|trens|trenes|rodalies|cercanias|renfe|fgc|ferrocarrils|ferrocarriles))?|rodalies|cercanias|renfe|fgc|tren|trens)(?: (?:de|d|del|a|en|of|in))? (.+)$`)
	reStationAfter  = regexp.MustCompile(`^(.+?) (?:(?:train |railway )?station|rodalies|cercanias|renfe|fgc)$`)
)

// stationNamed is the point of the station a phrase names; nil when it is not
// such a phrase or no station has exactly that name.
func stationNamed(phrase string) *Obj {
	folded := foldStationName(phrase)
	m := reStationBefore.FindStringSubmatch(folded)
	if m == nil {
		m = reStationAfter.FindStringSubmatch(folded)
	}
	if m == nil {
		return nil
	}
	for _, agencyID := range []string{"renfe_rodalies", "fgc"} {
		v, _ := rtCatalog.Load(agencyID)
		op, _ := v.(*rtCatalogOp)
		if op == nil {
			continue
		}
		for _, line := range op.Profiles {
			for _, dir := range line.Directions {
				for _, st := range dir.Stops {
					if foldStationName(st.Name) == m[1] && (st.Lat != 0 || st.Lon != 0) {
						return O("lat", st.Lat, "lon", st.Lon, "name", st.Name)
					}
				}
			}
		}
	}
	return nil
}
