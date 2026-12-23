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
	reNoticeSpan = regexp.MustCompile(`\b(?:fins|hasta|al|a partir|des del?|desde|entre)\b`)
)

// noticeDays are the days a text names one by one, as YYYYMMDD. A text with a
// span of days ("del 24 al 31") gives none: what happens between is not read.
func noticeDays(text string, now time.Time) []string {
	norm := jsLower(stripMarks(strings.ReplaceAll(text, "’", "'")))
	if reNoticeSpan.MatchString(norm) {
		return nil
	}
	var out []string
	for _, m := range reNoticeDays.FindAllStringSubmatch(norm, -1) {
		month := monthNameToNum[m[2]]
		if month == 0 {
			continue
		}
		for _, n := range reNoticeDay.FindAllString(m[1], -1) {
			day, _ := strconv.Atoi(n)
			year, err := strconv.Atoi(m[3])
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

// reducedNotice is the notice that a line runs less that day, or nil. The
// Generalitat's lines have those of the company that publishes them too.
func reducedNotice(agency, line string, day time.Time) *railAlert {
	lines := reducedLines(day)[gtfsDay(day)]
	if len(lines) == 0 {
		return nil
	}
	if agency == gencatBusAgencyID {
		dedup := getBusDedupSnapshot()
		if dedup == nil {
			return nil
		}
		agency = dedup.byAgency[agency][line]
		if agency == "" {
			return nil
		}
	}
	return lines[noticeAgency(agency)+"\x00"+ambNormLine(line)]
}

func (a *railAlert) note(day time.Time) *Obj {
	return O("date", day.Format("2006-01-02"), "name", nil, "kind", holidayReduced, "title", strOrNil(firstNonEmpty(a.Header, a.Description)), "url", strOrNil(a.URL))
}
