package main

// From when until when a notice counts, from its words.

import (
	"regexp"
	"sort"
	"strconv"
)

type avisoWindow struct{ start, end int64 }

// AvisoValidity is parseAvisoValidity's result.
type AvisoValidity struct {
	IsOngoing      bool
	StartsAt       int64
	HasStart       bool
	Expiry         int64
	HasExpiry      bool
	IsExpired      bool
	IsFuture       bool
	IsEffectiveNow bool
	Windows        []avisoWindow
}

func (v *AvisoValidity) expiryISO() any {
	if !v.HasExpiry {
		return nil
	}
	return isoString(v.Expiry)
}

func (v *AvisoValidity) startISO() any {
	if !v.HasStart {
		return nil
	}
	return isoString(v.StartsAt)
}

var avisoMonths = map[string]int{
	"gener": 1, "enero": 1,
	"febrer": 2, "febrero": 2,
	"marc": 3, "març": 3, "marzo": 3,
	"abril": 4,
	"maig":  5, "mayo": 5,
	"juny": 6, "junio": 6,
	"juliol": 7, "julio": 7,
	"agost": 8, "agosto": 8,
	"setembre": 9, "septiembre": 9,
	"octubre":  10,
	"novembre": 11, "noviembre": 11,
	"desembre": 12, "diciembre": 12,
}

// Object.keys(MONTHS).join('|'), in the source's insertion order.
const avisoMonthAlt = "gener|enero|febrer|febrero|marc|març|marzo|abril|maig|mayo|juny|junio|juliol|julio|agost|agosto|setembre|septiembre|octubre|novembre|noviembre|desembre|diciembre"

const avisoOF = `(?:de\s+|d')`

const avisoWeekday = `(?:dilluns|dimarts|dimecres|dijous|divendres|dissabte|diumenge|lunes|martes|mi[eé]rcoles|jueves|viernes|s[aá]bado|domingo)`

const avisoWeekdayOpt = `(?:` + avisoWeekday + `,?\s+)?`

// The text is lowercased before matching, so the source's i flag changes
// nothing and is left off (it would also let Go fold U+017F into "s").
var (
	reAvisoOngoing  = jsRe(`fins(?:\s+a)?\s+nou\s+av[ií]s|fins\s+nova\s+ordre|hasta\s+nuevo\s+aviso`)
	reApostrophes   = regexp.MustCompile("[’‘´ʼ`]")
	reMultiDayHours = jsRe(`(\d{1,2})\s*(?:i|y|,)\s*(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2,4}))?[^0-9\n\r]*?de\s+(\d{1,2})(?:[.:](\d{2}))?\s+a\s+(\d{1,2})(?:[.:](\d{2}))?`)
	reDateTime      = jsRe(`(?:(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2,4}))?|(\d{1,2})\s+(?:de\s+|d')([a-zç]+)(?:\s+de\s+(\d{4}))?)[^0-9\n\r]*?de\s+(\d{1,2})(?:[.:](\d{2}))?\s+a\s+(\d{1,2})(?:[.:](\d{2}))?(?:[^\n\r]*?i\s+de\s+(\d{1,2})(?:[.:](\d{2}))?\s+a\s+(\d{1,2})(?:[.:](\d{2}))?)?`)
	reRangeNumeric  = jsRe(`(?:(?:del|des de|des del)\s+` + avisoWeekdayOpt + `|de\s+` + avisoWeekday + `,?\s+)(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2,4}))?,?\s+(?:al|fins al|fins el|fins a|fins les|fins|a|hasta el|hasta)\s+` + avisoWeekdayOpt + `(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2,4}))?`)
	reNamedRange    = jsRe(`(?:del|des de|des del)\s+` + avisoWeekdayOpt + `(\d{1,2})(?:\s+` + avisoOF + `(` + avisoMonthAlt + `))?\s+(?:al|fins al|fins el|fins a|hasta el)\s+` + avisoWeekdayOpt + `(\d{1,2})\s+` + avisoOF + `(` + avisoMonthAlt + `)(?:\s+de\s+(\d{4}))?`)
	reUntilNumeric  = jsRe(`(?:fins al|fins el|fins a|fins les|fins|hasta el)\s+` + avisoWeekdayOpt + `(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2,4}))?`)
	reUntilNamed    = jsRe(`(?:fins al|fins el|fins a|fins|hasta el)\s+` + avisoWeekdayOpt + `(\d{1,2})\s+` + avisoOF + `(` + avisoMonthAlt + `)(?:\s+de\s+(\d{4}))?`)
	reStandaloneDMY = regexp.MustCompile(`\b(\d{1,2})[/.\-](\d{1,2})[/.\-](\d{4})\b`)
	reAvisoTime     = jsRe(`(?:a|fins a les|fins a|fins les|fins)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?`)
)

func atoiJS(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func ongoingValidity() *AvisoValidity {
	return &AvisoValidity{IsOngoing: true, IsEffectiveNow: true, Windows: []avisoWindow{}}
}

// parseAvisoValidity reads the service windows a notice states. title and
// description default to ” when undefined, like the source's parameters.
func parseAvisoValidity(title, description any, refMs int64) *AvisoValidity {
	if isUndef(title) {
		title = ""
	}
	if isUndef(description) {
		description = ""
	}
	text := jsLower(jsString(title) + " " + jsString(description))
	text = reApostrophes.ReplaceAllLiteralString(text, "'")
	currentYear := getDateComponents(refMs).Year

	if reAvisoOngoing.MatchString(text) {
		return ongoingValidity()
	}

	var windows []avisoWindow
	hasSpecificHourOnDate := func(y, m, d int) bool {
		for _, w := range windows {
			sc := getDateComponents(w.start)
			ec := getDateComponents(w.end)
			if sc.Year == y && sc.Month == m && sc.Day == d && !(sc.Hour == 0 && ec.Hour == 23 && ec.Minute == 59) {
				return true
			}
		}
		return false
	}
	optInt := func(m *reMatch, i, def int) int {
		if m.has(i) && m.g(i) != "" {
			return atoiJS(m.g(i))
		}
		return def
	}
	year2 := func(m *reMatch, i, cur int) int {
		y := cur
		if m.has(i) && m.g(i) != "" {
			y = atoiJS(m.g(i))
		}
		if y < 100 {
			y += 2000
		}
		return y
	}

	// 1. Two dates sharing hours: '14 i 15/09/2026 de 14.00 a 18.00'
	for _, mm := range reFindAll(reMultiDayHours, text, false) {
		d1, d2, m := atoiJS(mm.g(1)), atoiJS(mm.g(2)), atoiJS(mm.g(3))
		y := year2(mm, 4, currentYear)
		hS, minS := atoiJS(mm.g(5)), optInt(mm, 6, 0)
		hE, minE := atoiJS(mm.g(7)), optInt(mm, 8, 0)
		for _, d := range []int{d1, d2} {
			if m >= 1 && m <= 12 && d >= 1 && d <= 31 {
				windows = append(windows, avisoWindow{
					localTimeToUtcDate(y, m-1, d, hS, minS, 0),
					localTimeToUtcDate(y, m-1, d, hE, minE, 0),
				})
			}
		}
	}

	// 2. A date with hour interval(s).
	for _, mm := range reFindAll(reDateTime, text, false) {
		var day, month, year int
		if mm.has(1) && mm.g(1) != "" {
			day = atoiJS(mm.g(1))
			month = atoiJS(mm.g(2))
			year = year2(mm, 3, currentYear)
		} else {
			day = atoiJS(mm.g(4))
			month = avisoMonths[jsLower(mm.g(5))]
			year = optInt(mm, 6, currentYear)
		}
		if month == 0 || day < 1 || day > 31 {
			continue
		}
		sH1, sM1 := atoiJS(mm.g(7)), optInt(mm, 8, 0)
		eH1, eM1 := atoiJS(mm.g(9)), optInt(mm, 10, 0)
		windows = append(windows, avisoWindow{
			localTimeToUtcDate(year, month-1, day, sH1, sM1, 0),
			localTimeToUtcDate(year, month-1, day, eH1, eM1, 0),
		})
		if mm.has(11) && mm.g(11) != "" && mm.has(13) && mm.g(13) != "" {
			sH2, sM2 := atoiJS(mm.g(11)), optInt(mm, 12, 0)
			eH2, eM2 := atoiJS(mm.g(13)), optInt(mm, 14, 0)
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(year, month-1, day, sH2, sM2, 0),
				localTimeToUtcDate(year, month-1, day, eH2, eM2, 0),
			})
		}
	}

	// 3. Numeric date ranges: 'del 01/09 al 02/09', 'de dimecres 16/12 a divendres 18/12'
	for _, mm := range reFindAll(reRangeNumeric, text, false) {
		sDay, sMonth := atoiJS(mm.g(1)), atoiJS(mm.g(2))
		hasSYear := mm.has(3) && mm.g(3) != ""
		sYear := year2(mm, 3, currentYear)
		eDay, eMonth := atoiJS(mm.g(4)), atoiJS(mm.g(5))
		hasEYear := mm.has(6) && mm.g(6) != ""
		eYear := year2(mm, 6, currentYear)
		if !hasSYear && hasEYear {
			sYear = eYear
			if sMonth > eMonth {
				sYear--
			}
		} else if hasSYear && !hasEYear {
			eYear = sYear
			if eMonth < sMonth {
				eYear++
			}
		}
		if sMonth >= 1 && sMonth <= 12 && sDay >= 1 && sDay <= 31 && eMonth >= 1 && eMonth <= 12 && eDay >= 1 && eDay <= 31 {
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(sYear, sMonth-1, sDay, 0, 0, 0),
				localTimeToUtcDate(eYear, eMonth-1, eDay, 23, 59, 59),
			})
		}
	}

	// 4. Named month ranges: 'del 1 al 2 de setembre'
	for _, mm := range reFindAll(reNamedRange, text, false) {
		sDay := atoiJS(mm.g(1))
		eDay := atoiJS(mm.g(3))
		eMonth := avisoMonths[jsLower(mm.g(4))]
		sMonth := eMonth
		if mm.has(2) && mm.g(2) != "" {
			sMonth = avisoMonths[jsLower(mm.g(2))]
		}
		eYear := optInt(mm, 5, currentYear)
		sYear := eYear
		if sMonth != 0 && eMonth != 0 && sDay >= 1 && sDay <= 31 && eDay >= 1 && eDay <= 31 {
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(sYear, sMonth-1, sDay, 0, 0, 0),
				localTimeToUtcDate(eYear, eMonth-1, eDay, 23, 59, 59),
			})
		}
	}

	// 5. 'fins al 02/09'
	for _, mm := range reFindAll(reUntilNumeric, text, false) {
		day, month := atoiJS(mm.g(1)), atoiJS(mm.g(2))
		year := year2(mm, 3, currentYear)
		if month >= 1 && month <= 12 && day >= 1 && day <= 31 && !hasSpecificHourOnDate(year, month, day) {
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(year, month-1, day, 0, 0, 0),
				localTimeToUtcDate(year, month-1, day, 23, 59, 59),
			})
		}
	}

	// 6. 'fins al 2 de setembre de 2026'
	for _, mm := range reFindAll(reUntilNamed, text, false) {
		day := atoiJS(mm.g(1))
		month := avisoMonths[jsLower(mm.g(2))]
		year := optInt(mm, 3, currentYear)
		if month != 0 && day >= 1 && day <= 31 && !hasSpecificHourOnDate(year, month, day) {
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(year, month-1, day, 0, 0, 0),
				localTimeToUtcDate(year, month-1, day, 23, 59, 59),
			})
		}
	}

	// 7. Standalone full dates: '05/09/2026'
	for _, mm := range reFindAll(reStandaloneDMY, text, false) {
		day, month, year := atoiJS(mm.g(1)), atoiJS(mm.g(2)), atoiJS(mm.g(3))
		if month >= 1 && month <= 12 && day >= 1 && day <= 31 && !hasSpecificHourOnDate(year, month, day) {
			windows = append(windows, avisoWindow{
				localTimeToUtcDate(year, month-1, day, 0, 0, 0),
				localTimeToUtcDate(year, month-1, day, 23, 59, 59),
			})
		}
	}

	var lastTime *reMatch
	if all := reFindAll(reAvisoTime, text, false); len(all) > 0 {
		lastTime = all[len(all)-1]
	}

	if len(windows) == 0 {
		return ongoingValidity()
	}

	sort.SliceStable(windows, func(i, j int) bool { return windows[i].start < windows[j].start })
	byEnd := append([]avisoWindow(nil), windows...)
	sort.SliceStable(byEnd, func(i, j int) bool { return byEnd[i].end > byEnd[j].end })
	expiry := byEnd[0].end

	if lastTime != nil {
		allDay := true
		for _, w := range windows {
			if getDateComponents(w.start).Hour != 0 || getDateComponents(w.end).Hour != 23 {
				allDay = false
				break
			}
		}
		if allDay {
			endH, endM := atoiJS(lastTime.g(1)), atoiJS(lastTime.g(2))
			if endH >= 0 && endH <= 23 && endM >= 0 && endM <= 59 {
				e := getDateComponents(expiry)
				expiry = localTimeToUtcDate(e.Year, e.Month-1, e.Day, endH, endM, 0)
			}
		}
	}

	startsAt := windows[0].start
	isExpired := expiry < refMs
	isFuture := startsAt > refMs
	isEffectiveNow := false
	if !isExpired && !isFuture {
		for _, w := range windows {
			if refMs >= w.start && refMs <= w.end {
				isEffectiveNow = true
				break
			}
		}
	}
	return &AvisoValidity{
		StartsAt: startsAt, HasStart: true,
		Expiry: expiry, HasExpiry: true,
		IsExpired: isExpired, IsFuture: isFuture, IsEffectiveNow: isEffectiveNow,
		Windows: windows,
	}
}
