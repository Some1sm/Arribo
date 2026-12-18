package main

// JSON and KML parsers and normalization helpers for moventis.es responses.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------- parsing

// parseMovLines reads the lines list (one row per line and service day).
func parseMovLines(body []byte) (map[int]movLine, error) {
	var rows []struct {
		ID        string `json:"ID_LINEA"`
		Code      string `json:"COD_LINEA"`
		Desc      string `json:"DESC_LINEA"`
		Color     string `json:"COLOR"`
		TextColor any    `json:"TEXT_COLOR"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := map[int]movLine{}
	for _, r := range rows {
		id, err := strconv.Atoi(r.ID)
		if err != nil || id <= 0 {
			continue
		}
		if _, seen := out[id]; seen {
			continue
		}
		tc, _ := r.TextColor.(string)
		out[id] = movLine{ID: id, Code: strings.TrimSpace(r.Code), Name: strings.TrimSpace(r.Desc), Color: movHex(r.Color), TextColor: movHex(tc)}
	}
	if len(out) == 0 {
		return nil, errMovThrottled
	}
	return out, nil
}

var reMovHex = regexp.MustCompile(`^#(?:[0-9A-Fa-f]{3}|[0-9A-Fa-f]{6})$`)

func movHex(s string) string {
	s = strings.TrimSpace(s)
	if reMovHex.MatchString(s) {
		return s
	}
	return ""
}

// errMovNoRoutes: the routes answer had no route (no service that day, or
// the site holding back); the caller tries other days.
var errMovNoRoutes = errors.New("no routes in the answer")

// parseMovRoutes reads a line's routes. The site answers [{"numLinea":..}]
// with no route for a day without (remaining) service, and also while it
// holds requests back. Some lines (e.g. C-20 circular/concatenated routes)
// encode ID_TRAYECTO as a JSON array ([1, 2] or [3]) instead of a scalar,
// with each stop in TrayectosDet carrying its sub-route's ID_TRAYECTO.
func parseMovRoutes(lineID int, body []byte) ([]movRoute, error) {
	type detRow struct {
		Trayecto float64 `json:"ID_TRAYECTO"`
		Seq      float64 `json:"SECUENCIA"`
		Km       float64 `json:"NKM_ORIGEN"`
		SubeBaja int     `json:"SUBE_BAJA"`
		Parada   struct {
			ID     float64 `json:"ID_PARADA"`
			Cod    any     `json:"COD_PARADA"`
			Name   string  `json:"DESC_PARADA"`
			Town   string  `json:"MUNICIPIO"`
			Zona   any     `json:"ZONA"`
			IDZona any     `json:"ID_ZONA"`
			Lat    any     `json:"LATITUD"`
			Lon    any     `json:"LONGITUD"`
		} `json:"Parada"`
	}
	var rows []struct {
		Trayecto  any      `json:"ID_TRAYECTO"`
		Desc      string   `json:"DESC_TRAYECTO"`
		ShortDesc string   `json:"DESC_REDUCIDA"`
		Principal string   `json:"PRINCIPAL"`
		Sentido   string   `json:"SENTIDO"`
		IniMin    int      `json:"INI_TRAYECTO"`
		FinMin    int      `json:"FIN_TRAYECTO"`
		Det       []detRow `json:"TrayectosDet"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	movZoneStr := func(z, idz any) string {
		if s, ok := z.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		if n := movNum(idz); !math.IsNaN(n) && n > 0 {
			return strconv.Itoa(int(n))
		}
		return ""
	}
	movCodeStr := func(c any) string {
		switch v := c.(type) {
		case string:
			return strings.TrimSpace(v)
		case float64:
			if v > 0 {
				return strconv.Itoa(int(v))
			}
		}
		return ""
	}
	buildRoute := func(tid int, desc, shortDesc, principal, sentido string, firstMin, lastMin int, det []detRow, preferLastTown bool) (movRoute, bool) {
		if len(det) < 2 {
			return movRoute{}, false
		}
		cp := append([]detRow(nil), det...)
		sort.SliceStable(cp, func(i, j int) bool { return cp[i].Seq < cp[j].Seq })
		rt := movRoute{
			LineID:    lineID,
			Trayecto:  tid,
			Desc:      strings.TrimSpace(desc),
			ShortDesc: strings.TrimSpace(shortDesc),
			Principal: strings.EqualFold(strings.TrimSpace(principal), "S"),
			Sentido:   strings.TrimSpace(sentido),
			FirstMin:  firstMin,
			LastMin:   lastMin,
		}
		for _, d := range cp {
			lat, lon := movNum(d.Parada.Lat), movNum(d.Parada.Lon)
			if d.Parada.ID <= 0 || !isFinite(lat) || !isFinite(lon) {
				continue
			}
			rt.Stops = append(rt.Stops, movStop{
				ID:       int(d.Parada.ID),
				Name:     cleanMovStopName(d.Parada.Name),
				Town:     strings.TrimSpace(d.Parada.Town),
				Lat:      lat,
				Lon:      lon,
				Km:       d.Km,
				SubeBaja: d.SubeBaja,
				Zone:     movZoneStr(d.Parada.Zona, d.Parada.IDZona),
				StopCode: movCodeStr(d.Parada.Cod),
			})
		}
		if len(rt.Stops) < 2 {
			return movRoute{}, false
		}
		if preferLastTown && rt.Stops[len(rt.Stops)-1].Town != "" {
			rt.Dest = rt.Stops[len(rt.Stops)-1].Town
		} else {
			rt.Dest = movRouteDest(rt)
		}
		return rt, true
	}
	var out []movRoute
	for _, r := range rows {
		tids := movTrayectoIDs(r.Trayecto)
		if len(tids) == 0 || len(r.Det) < 2 {
			continue
		}
		if len(tids) == 1 {
			if rt, ok := buildRoute(tids[0], r.Desc, r.ShortDesc, r.Principal, r.Sentido, r.IniMin, r.FinMin, r.Det, false); ok {
				out = append(out, rt)
			}
			continue
		}
		byTID := map[int][]detRow{}
		for _, d := range r.Det {
			if d.Trayecto > 0 {
				byTID[int(d.Trayecto)] = append(byTID[int(d.Trayecto)], d)
			}
		}
		added := 0
		for idx, tid := range tids {
			if rt, ok := buildRoute(tid, r.Desc, r.ShortDesc, r.Principal, r.Sentido, r.IniMin, r.FinMin, byTID[tid], idx > 0); ok {
				out = append(out, rt)
				added++
			}
		}
		if added == 0 {
			if rt, ok := buildRoute(tids[0], r.Desc, r.ShortDesc, r.Principal, r.Sentido, r.IniMin, r.FinMin, r.Det, false); ok {
				out = append(out, rt)
			}
		}
	}
	if len(out) == 0 {
		return nil, errMovNoRoutes
	}
	return out, nil
}

// movMinToHHMM formats Moventis INI_TRAYECTO / FIN_TRAYECTO (minutes since
// midnight, e.g. 495 -> "08:15", 1470 -> "00:30") into "HH:MM".
func movMinToHHMM(mins int) string {
	if mins <= 0 || mins >= 48*60 {
		return ""
	}
	h := (mins / 60) % 24
	m := mins % 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

// movTrayectoIDs parses ID_TRAYECTO from either a scalar number (1) or an
// array of numbers ([1, 2] on concatenated/circular Moventis routes like C-20).
func movTrayectoIDs(v any) []int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return []int{int(x)}
		}
	case []any:
		var out []int
		for _, elem := range x {
			if f, ok := elem.(float64); ok && f > 0 {
				out = append(out, int(f))
			}
		}
		return out
	}
	return nil
}

func movNum(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return math.NaN()
		}
		return f
	}
	return math.NaN()
}

// movRouteDest is the route's destination as the predictions name it: the
// part of the description after the last " - " ("(C10) BCN - MATARÓ (PER LA
// NII)" -> "MATARÓ"), else the last stop's town.
func movRouteDest(rt movRoute) string {
	d := rt.Desc
	if i := strings.LastIndex(d, " - "); i >= 0 {
		d = d[i+3:]
	}
	if i := strings.Index(d, "("); i > 0 {
		d = d[:i]
	}
	d = strings.TrimSpace(d)
	// "865 MATARÓ-BELLATERA": the line code in front is not a place.
	if f := strings.Fields(d); len(f) > 1 && strings.IndexFunc(f[0], func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 {
		d = strings.Join(f[1:], " ")
	}
	// "MATARÓ-BELLATERRA": origin and destination joined by a bare dash.
	if i := strings.LastIndex(d, "-"); i >= 0 && strings.TrimSpace(d[i+1:]) != "" {
		d = strings.TrimSpace(d[i+1:])
	}
	if d == "" && len(rt.Stops) > 0 {
		d = rt.Stops[len(rt.Stops)-1].Town
	}
	return d
}

// movNorm folds case and accents for name matching.
func movNorm(s string) string {
	r := strings.NewReplacer("à", "a", "á", "a", "è", "e", "é", "e", "í", "i", "ï", "i", "ò", "o", "ó", "o", "ú", "u", "ü", "u", "ç", "c", "ñ", "n", "·", "", "'", "", "`", "")
	return strings.Join(strings.Fields(r.Replace(strings.ToLower(s))), " ")
}

var reMovRealtime = regexp.MustCompile(`^\s*(\d+)\s*min\s*([\d.]+)\s*s`)

// movStopETA is one line's tracked buses at a stop, by destination.
type movStopETA struct {
	LineID int
	Dest   string
	EtaSec []float64
	// Accessible is parallel to EtaSec when Moventis includes "adaptada"
	// ("S"/true -> true, "N"/false -> false, null/unknown -> nil).
	Accessible []*bool
	// Sched holds the "HH:MM" departures of the timetable-only entries
	// ("real":"N", Madrid local time) of the answer, as listed.
	Sched []string
}

func parseMovAdaptada(v any) *bool {
	switch x := v.(type) {
	case bool:
		b := x
		return &b
	case string:
		s := strings.ToUpper(strings.TrimSpace(x))
		if s == "S" || s == "SI" || s == "TRUE" || s == "1" {
			b := true
			return &b
		}
		if s == "N" || s == "NO" || s == "FALSE" || s == "0" {
			b := false
			return &b
		}
	case float64:
		b := x != 0
		return &b
	}
	return nil
}

var reMovHora = regexp.MustCompile(`^\s*(\d{1,2}):(\d{2})\s*$`)

// parseMovHora parses a "HH:MM" clock string (allowing surrounding whitespace)
// and validates 0 <= hh <= 23 and 0 <= mm <= 59.
func parseMovHora(s string) (int, int, bool) {
	m := reMovHora.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	hh, _ := strconv.Atoi(m[1])
	mm, _ := strconv.Atoi(m[2])
	if hh > 23 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

// parseMovStopTimes reads a stop's predictions: every line serving the stop,
// per destination: the tracked buses ("real":"S", "26 min 42.4 s") and the
// scheduled departure times of the timetable-only entries ("real":"N",
// "hora":"22:08"), which are not predictions of a bus.
func parseMovStopTimes(body []byte) ([]movStopETA, error) {
	var rows []struct {
		IDLinea   any                        `json:"idLinea"`
		Trayectos map[string]json.RawMessage `json:"trayectos"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	type entry struct {
		Minutos  string `json:"minutos"`
		Real     string `json:"real"`
		Adaptada any    `json:"adaptada"`
	}
	var out []movStopETA
	placeholder := len(rows) > 0
	for _, r := range rows {
		id, ok := r.IDLinea.(float64)
		if !ok {
			continue // "A": the placeholder
		}
		placeholder = false
		for dest, raw := range r.Trayectos {
			var list []entry
			var sched []string
			if err := json.Unmarshal(raw, &list); err != nil {
				// Timetable-only times come as an object keyed by minutes.
				var tt map[string]struct {
					Real string `json:"real"`
					Hora string `json:"hora"`
				}
				if json.Unmarshal(raw, &tt) == nil {
					for _, e := range tt {
						if e.Real == "N" && reMovHora.MatchString(e.Hora) {
							sched = append(sched, strings.TrimSpace(e.Hora))
						}
					}
				}
				if len(sched) > 0 {
					sort.Strings(sched)
					out = append(out, movStopETA{LineID: int(id), Dest: dest, Sched: sched})
				}
				continue
			}
			type etaPair struct {
				sec float64
				acc *bool
			}
			var pairs []etaPair
			for _, e := range list {
				if e.Real != "S" {
					continue
				}
				m := reMovRealtime.FindStringSubmatch(e.Minutos)
				if m == nil {
					continue
				}
				mins, _ := strconv.Atoi(m[1])
				secs, _ := strconv.ParseFloat(m[2], 64)
				pairs = append(pairs, etaPair{sec: float64(mins)*60 + secs, acc: parseMovAdaptada(e.Adaptada)})
			}
			if len(pairs) > 0 {
				sort.Slice(pairs, func(i, j int) bool { return pairs[i].sec < pairs[j].sec })
				etas := make([]float64, len(pairs))
				accs := make([]*bool, len(pairs))
				for i, pr := range pairs {
					etas[i], accs[i] = pr.sec, pr.acc
				}
				out = append(out, movStopETA{LineID: int(id), Dest: dest, EtaSec: etas, Accessible: accs})
			}
		}
	}
	if placeholder {
		return nil, errMovThrottled
	}
	return out, nil
}

var reMovKMLCoords = regexp.MustCompile(`(?s)<coordinates>(.*?)</coordinates>`)

// parseMovKML is the path of a route's KML (lon,lat[,alt] tuples), as
// [lat, lon], at most rtMaxShapePoints points; nil when there is none.
func parseMovKML(b []byte) [][2]float64 {
	var pts [][2]float64
	for _, m := range reMovKMLCoords.FindAllSubmatch(b, -1) {
		for _, tuple := range strings.Fields(string(m[1])) {
			parts := strings.Split(tuple, ",")
			if len(parts) < 2 {
				continue
			}
			lon, err1 := strconv.ParseFloat(parts[0], 64)
			lat, err2 := strconv.ParseFloat(parts[1], 64)
			if err1 != nil || err2 != nil || lat < 35 || lat > 45 || lon < -5 || lon > 5 {
				continue
			}
			pts = append(pts, [2]float64{lat, lon})
		}
	}
	if len(pts) < 2 {
		return nil
	}
	if len(pts) > rtMaxShapePoints {
		step := float64(len(pts)-1) / float64(rtMaxShapePoints-1)
		thin := make([][2]float64, 0, rtMaxShapePoints)
		for i := 0; i < rtMaxShapePoints-1; i++ {
			thin = append(thin, pts[int(float64(i)*step)])
		}
		pts = append(thin, pts[len(pts)-1])
	}
	return pts
}
