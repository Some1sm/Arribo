package main

// Notices that a line ends early or runs less on some days ("Reducció horaris.
// Dijous 24 i dijous 31 de desembre"). The files seldom have it, and the notice
// seldom says which buses are left, so the line's times of that day are shown
// with the notice and not as certain. Mataró's city buses, whose notices do give
// the last departures, are in earlyfinish.go.

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const holidayReduced = "reduced" // the operator says it runs less that day

var (
	reReduced = regexp.MustCompile(`\b(?:reduccio|reduccion|reduit|reduits|reducido|reducidos)\b[^.]{0,40}\b(?:horari|horaris|horario|horarios|servei|serveis|servicio|servicios)\b|` +
		`\b(?:horari|horaris|horario|horarios|servei|serveis|servicio|servicios)\b[^.]{0,20}\b(?:reduit|reduits|reducido|reducidos)\b`)
	// Days of one month: "24 i dijous 31 de desembre de 2026".
	reNoticeDays = regexp.MustCompile(`((?:\d{1,2}|dies?|dias?|els|el|la|los|dilluns|dimarts|dimecres|dijous|divendres|dissabte|diumenge|lunes|martes|miercoles|jueves|viernes|sabado|domingo|de|i|y|,|\s)*\d{1,2})\s*(?:de\s+|d')([a-z]+)(?:\s+(?:de|del)\s+(20\d\d))?`)
	reNoticeDay  = regexp.MustCompile(`\d{1,2}`)
	reNoticeWord = regexp.MustCompile(`.*\b(?:dies?|dias?)\b`)
	// Around a day that opens or closes a span, or a number that is a line's.
	reBeforeSpan = regexp.MustCompile(`(?:\bal|\b(?:fins|hasta|partir|desde|des|entre|linies|linia|lineas|linea)\b[^.\d]{0,12}|\d (?:a|i|y|-))\s*$`)
	reAfterSpan  = regexp.MustCompile(`^\s*(?:-|(?:al|a|fins|hasta|i fins|y hasta)\b)`)
)

// noticeDays are the days a text names one by one, as YYYYMMDD. A span of days
// ("del 24 al 31") gives none: what happens between is not read.
func noticeDays(text string, now time.Time) []string {
	norm := jsLower(stripMarks(strings.ReplaceAll(text, "’", "'")))
	var out []string
	for _, at := range reNoticeDays.FindAllStringSubmatchIndex(norm, -1) {
		days, month, year := norm[at[2]:at[3]], monthNameToNum[norm[at[4]:at[5]]], ""
		if at[6] >= 0 {
			year = norm[at[6]:at[7]]
		}
		listed := reNoticeWord.ReplaceAllString(days, "")
		if month == 0 || listed == days && reBeforeSpan.MatchString(norm[:at[2]]) || reAfterSpan.MatchString(norm[at[1]:]) {
			continue
		}
		for _, n := range reNoticeDay.FindAllString(listed, -1) {
			day, _ := strconv.Atoi(n)
			year, err := strconv.Atoi(year)
			if err != nil {
				// The nearest one: in December "5 de gener" is next year's.
				year = now.In(madrid).Year()
				for _, y := range []int{year - 1, year + 1} {
					if d := time.Date(y, time.Month(month), day, 12, 0, 0, 0, madrid); d.Sub(now).Abs() < time.Date(year, time.Month(month), day, 12, 0, 0, 0, madrid).Sub(now).Abs() {
						year = y
					}
				}
			}
			if d := time.Date(year, time.Month(month), day, 12, 0, 0, 0, madrid); d.Day() == day {
				out = append(out, gtfsDay(d))
			}
		}
	}
	return out
}

func reducedDays(a *railAlert, now time.Time) []string {
	text := a.Header + ". " + a.Description
	if !reReduced.MatchString(jsLower(stripMarks(text))) {
		return nil
	}
	return noticeDays(text, now)
}

// movFamily is the key of the lines of Moventis' companies, whose notices do
// not say which of them each is of.
const movFamily = "moventis*"

func noticeAgency(agency string) string {
	if agency == movAgencyID || strings.HasPrefix(agency, "moventis_") {
		return movFamily
	}
	return agency
}

var reducedCache struct {
	sync.Mutex
	from map[string]*[]railAlert // the lists it was made of
	days map[string]map[string]*railAlert
}

// reducedLines are the notices of each day: YYYYMMDD -> agency and line.
func reducedLines(now time.Time) map[string]map[string]*railAlert {
	lists := map[string]*[]railAlert{}
	if l := movAlertsLive.Load(); l != nil {
		lists[movFamily] = l
	}
	if pp := rtLivePollers.Load(); pp != nil {
		for _, p := range *pp {
			if l := p.alerts.Load(); l != nil {
				lists[p.src.AgencyID] = l
			}
		}
	}
	c := &reducedCache
	c.Lock()
	defer c.Unlock()
	same := len(lists) == len(c.from)
	for k, l := range lists {
		same = same && c.from[k] == l
	}
	if same {
		return c.days
	}
	days := map[string]map[string]*railAlert{}
	for agency, l := range lists {
		for i := range *l {
			a := &(*l)[i]
			for _, day := range reducedDays(a, now) {
				if days[day] == nil {
					days[day] = map[string]*railAlert{}
				}
				for _, line := range a.Lines {
					days[day][agency+"\x00"+ambNormLine(line)] = a
				}
			}
		}
	}
	c.from, c.days = lists, days
	return days
}

// reducedDay are the notices of one operator's lines on one day; the zero value
// has none.
type reducedDay struct {
	lines  map[string]*railAlert
	agency string
	of     map[string]string // the Generalitat's lines -> the company that publishes them too
}

func reducedOn(agency string, day time.Time) reducedDay {
	lines := reducedLines(time.UnixMilli(nowMs()))[gtfsDay(day)]
	if len(lines) == 0 {
		return reducedDay{}
	}
	d := reducedDay{lines: lines, agency: agency}
	if agency == gencatBusAgencyID {
		dedup := getBusDedupSnapshot()
		if dedup == nil {
			return reducedDay{}
		}
		d.of = dedup.byAgency[agency]
	}
	return d
}

func (d reducedDay) notice(line string) *railAlert {
	if d.lines == nil {
		return nil
	}
	agency := d.agency
	if agency == gencatBusAgencyID {
		if agency = d.of[line]; agency == "" {
			return nil
		}
	}
	return d.lines[noticeAgency(agency)+"\x00"+ambNormLine(line)]
}

// reducedNotice is the notice that a line runs less that day, or nil.
func reducedNotice(agency, line string, day time.Time) *railAlert {
	return reducedOn(agency, day).notice(line)
}

func (a *railAlert) note(day time.Time) *Obj {
	return O("date", day.Format("2006-01-02"), "name", nil, "kind", holidayReduced, "title", strOrNil(firstNonEmpty(a.Header, a.Description)), "url", strOrNil(a.URL))
}
