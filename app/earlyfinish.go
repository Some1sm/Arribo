package main

// Automatic parsing of Avanza Mataró Bus early-finish holiday notices
// (e.g., "HORARIS 24 DE DESEMBRE DE 2026" / "HORARIS 31 DE DESEMBRE DE 2026").
// Follows the same register*Notice pattern as registerSeasonNotice: called from
// syncAvisos (server world) and buildAvisoNotice (worker world), guarded by a
// RWMutex. Verified static entries in src/data/mataro_events.json take priority
// over live-parsed cutoffs when both cover the same date/line/direction.

import (
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var (
	liveCutoffsM      sync.RWMutex
	liveLastDepByDate = map[string]map[string]map[string]float64{} // YYYY-MM-DD -> lineID -> pathID -> sec

	// Rejected entries already logged: a notice is read again at every sync.
	earlyFinishLogged sync.Map

	reEarlyFinishTitle = regexp.MustCompile(`(?i)\bhorari(?:os?|s)?\b[^0-9]{0,40}(\d{1,2})\s+(?:de|d')\s*([a-z]+)(?:\s+(?:de|del)\s*(20\d\d))?`)
	reEarlyFinishLine  = regexp.MustCompile(`(?im)^\s*(?:l[ií]nia|l[ií]nea)\s+([1-8])\b`)
	reLastDepEntry     = regexp.MustCompile(`(?i)ultima\s+(?:sortida|salida)\s+(?:de\s+|des\s+de\s+)?(.+?)\s+(\d{1,2})[:.](\d{2})(?:\s*(?:hores?|horas?|h)\b)?(?:[,;\s]+(?:finalitza|arriba|finaliza|llega)\s+(?:a\s+)?(?:l'|la\s+|el\s+)?[^0-9\n]{0,40}(\d{1,2})[:.](\d{2}))?`)
	reOriginDrop       = regexp.MustCompile(`\b(?:de|del|la|el|d|l)\b|\s+`)
)

// monthNameToNum maps accent-stripped Catalan/Spanish month names to 1..12.
var monthNameToNum = map[string]int{
	"gener": 1, "enero": 1,
	"febrer": 2, "febrero": 2,
	"marc": 3, "marzo": 3,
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

func normOriginToken(s string) string {
	x := jsLower(stripMarks(s))
	x = strings.ReplaceAll(x, "ctra.", "carretera")
	x = strings.ReplaceAll(x, "ctra ", "carretera ")
	x = strings.ReplaceAll(x, "pl.", "placa")
	x = strings.ReplaceAll(x, "pl ", "placa ")
	x = strings.ReplaceAll(x, "'", " ")
	x = strings.ReplaceAll(x, ".", " ")
	x = strings.ReplaceAll(x, "-", " ")
	return reOriginDrop.ReplaceAllString(x, "")
}

func parseEarlyFinishDate(title string, refMs int64) (string, bool) {
	norm := jsLower(stripMarks(title))
	m := reEarlyFinishTitle.FindStringSubmatch(norm)
	if m == nil {
		return "", false
	}
	day, err := strconv.Atoi(m[1])
	if err != nil || day < 1 || day > 31 {
		return "", false
	}
	month := monthNameToNum[m[2]]
	if month == 0 {
		return "", false
	}
	year := getDateComponents(refMs).Year
	if m[3] != "" {
		if y, err := strconv.Atoi(m[3]); err == nil {
			year = y
		}
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day), true
}

func matchOriginPathID(lineID, rawOrigin string) string {
	l := getLineSchedule(lineID, "winter")
	if l == nil {
		l = getLineSchedule(lineID, "")
	}
	if l == nil {
		return ""
	}
	want := normOriginToken(rawOrigin)
	if want == "" {
		return ""
	}
	bestPath := ""
	bestScore := 0
	for pathID, d := range l.Directions {
		if d == nil || d.Invalid != "" || d.AfternoonOnly["weekday"] || pathID == "21" {
			continue
		}
		originName := ""
		if d.OriginStop != nil {
			originName = jsString(or(d.OriginStop.Get("name"), ""))
		}
		if originName == "" && len(d.Stops) > 0 {
			originName = d.Stops[0].Name
		}
		cand := normOriginToken(originName)
		if cand == "" {
			continue
		}
		score := 0
		switch {
		case cand == want:
			score = 3
		case strings.HasPrefix(cand, want) || strings.HasPrefix(want, cand):
			score = 2
		case strings.Contains(cand, want) || strings.Contains(want, cand):
			score = 1
		}
		if score > bestScore {
			bestScore = score
			bestPath = pathID
		}
	}
	return bestPath
}

// parseEarlyFinishNotice extracts YYYY-MM-DD and lineID->pathID->sec cutoffs
// from a Mataró Bus holiday notice. Rejects entries whose stated arrival implies
// an implausible city-bus trip (>90 min), protecting against Avanza copy-paste typos.
func parseEarlyFinishNotice(title, description any, refMs int64) (string, map[string]map[string]float64, bool) {
	tStr := jsString(title)
	dStr := jsString(description)
	dateKey, ok := parseEarlyFinishDate(tStr, refMs)
	if !ok {
		return "", nil, false
	}
	normDesc := jsLower(stripMarks(dStr))
	if !strings.Contains(normDesc, "ultima sortida") && !strings.Contains(normDesc, "ultima salida") {
		return "", nil, false
	}

	out := map[string]map[string]float64{}
	curLine := ""
	for _, rawLine := range strings.Split(dStr, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if lm := reEarlyFinishLine.FindStringSubmatch(line); lm != nil {
			curLine = lm[1]
			continue
		}
		if curLine == "" {
			continue
		}
		em := reLastDepEntry.FindStringSubmatch(stripMarks(line))
		if em == nil {
			continue
		}
		h, _ := strconv.Atoi(em[2])
		min, _ := strconv.Atoi(em[3])
		if h > 23 || min > 59 {
			continue
		}
		depSec := float64(h*3600 + min*60)
		// Sanity-check stated arrival time when present (catches Avanza typos like 20:38 -> 22:28).
		if em[4] != "" && em[5] != "" {
			ah, _ := strconv.Atoi(em[4])
			am, _ := strconv.Atoi(em[5])
			if ah <= 23 && am <= 59 {
				arrSec := float64(ah*3600 + am*60)
				if arrSec < depSec {
					arrSec += 86400
				}
				if dur := arrSec - depSec; dur > 90*60 {
					msg := fmt.Sprintf("%s L%s %s (%02d:%02d -> %02d:%02d, %.0f min)",
						dateKey, curLine, strings.TrimSpace(em[1]), h, min, ah, am, dur/60)
					if _, again := earlyFinishLogged.LoadOrStore(msg, true); !again {
						log.Printf("[EarlyFinish] Skipping suspicious %s", msg)
					}
					continue
				}
			}
		}
		pathID := matchOriginPathID(curLine, em[1])
		if pathID == "" {
			continue
		}
		if out[curLine] == nil {
			out[curLine] = map[string]float64{}
		}
		out[curLine][pathID] = depSec
	}
	if len(out) == 0 {
		return "", nil, false
	}
	return dateKey, out, true
}

// registerNoticeCalendars updates both seasonal windows and early-finish
// holiday cutoffs from a single parsed Avanza notice.
func registerNoticeCalendars(title, description any, v *AvisoValidity) {
	registerSeasonNotice(title, description, v)
	registerEarlyFinishNotice(title, description)
}

// registerEarlyFinishNotice stores cutoffs parsed from a live Avanza notice.
func registerEarlyFinishNotice(title, description any) bool {
	dateKey, cutoffs, ok := parseEarlyFinishNotice(title, description, nowMs())
	if !ok {
		return false
	}
	liveCutoffsM.Lock()
	liveLastDepByDate[dateKey] = cutoffs
	liveCutoffsM.Unlock()
	return true
}

func liveLastDeparture(dateKey, lineID, pathID string) (float64, bool) {
	liveCutoffsM.RLock()
	defer liveCutoffsM.RUnlock()
	lines := liveLastDepByDate[dateKey]
	if lines == nil {
		return 0, false
	}
	dirs := lines[lineID]
	if dirs == nil {
		return 0, false
	}
	sec, ok := dirs[pathID]
	return sec, ok
}
