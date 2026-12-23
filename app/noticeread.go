package main

// Reading an operator's notice. Only what it says beyond doubt is used: that it
// is over, that one train is late, which stops are closed or moved, and between
// which stations there are no trains. Whatever is limited to some days or hours,
// or names something we do not know, is left as text for the visitor to read.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a notice is about.
const (
	noticeTrain    = "train"    // one train that is late or does not run
	noticeSection  = "section"  // no trains between two stations
	noticeClosed   = "closed"   // stops that are not served
	noticeMoved    = "moved"    // stops that are somewhere near
	noticeDetour   = "detour"   // another way
	noticeReduced  = "reduced"  // less service some days
	noticeTransfer = "transfer" // a connection with another line
)

type noticeRead struct {
	kind     string
	lang     string      // of its text: the feed sometimes names another
	over     bool        // it only says that all is well again
	until    int64       // the last moment it is about, unix; 0 when it does not say
	since    int64       // when it began by its own words, 0 when it does not say
	sure     bool        // it is about all the time between them
	sections [][2]string // stations with no trains between them, by name
	open     [][2]string // and those with trains, where a bus runs too
	closed   []string    // ids of stops, or names when the feed gives no id
	moved    []string
	days     []string // that it names one by one, YYYYMMDD
}

func noticeNorm(s string) string {
	return strings.Join(strings.Fields(jsLower(stripMarks(strings.ReplaceAll(strings.ReplaceAll(s, "’", "'"), "´", "'")))), " ")
}

var (
	reNoticeOver = regexp.MustCompile(`^(?:la |el )?(?:circulacio|circulacion|servei|servicio|transit|trafico)(?: ferroviari| ferroviaria| ferroviario)?(?: (?:de|a|en) (?:la|les|las|el) (?:linia|linea|linies|lineas) [a-z0-9, ]{1,20})? ?(?:ja |ya )?(?:es |esta |queda |ha quedat |ha quedado )?(?:completament |totalment |totalmente )?(?:normalitza(?:da|t)|normaliza(?:da|do)|restabler(?:ta|t)|restableci(?:da|do)|restaura(?:da|t|do))\b`)
	// What still goes wrong in the same text.
	reNoticeStill = regexp.MustCompile(`\b(?:demor\w*|retard\w*|retras\w*|afectac\w*|alternati\w*|sense servei|sin servicio|excepte|excepto|salvo|tret de|parcial\w*|gradual\w*|encara|aun|todavia|no|continu\w*|segu?ei\w*|segui\w*|sigue\w*|interr\w*|talla\w*|corta\w*|suspe\w*|anul·?la\w*)\b`)

	reNoticeTrain = regexp.MustCompile(`^(?:el )?tre[nm] (\d{4,5}) .{2,60}?(\d{1,2}):(\d{2}) ?h?.{0,6}?[ -].{2,60}?(\d{1,2}):(\d{2})\b`)
	reNoticeLate  = regexp.MustCompile(`(?:demora|retard|retras|retraso)[^.\d]{0,20}(\d{1,3}) min`)

	reNoticeUntil = regexp.MustCompile(`\b(?:fins|hasta)(?: (?:al|a|el|les|las))*(?: (?:proper|proximo|dia))?(?: (?:dilluns|dimarts|dimecres|dijous|divendres|dissabte|diumenge|lunes|martes|miercoles|jueves|viernes|sabado|domingo))?(?: dia)?,? (\d{1,2}) (?:de |d')([a-z]+) (?:de|del) (20\d\d)\b(?: (?:inclos|incluido))?(?: a les| a las)?(?: (\d{1,2})[:.](\d{2})(?: ?h\b| hor[ae]s)?)?`)
	// Something in it has no end, or another one.
	reNoticeForever = regexp.MustCompile(`\b(?:fins|hasta)(?: a)? (?:nou|nuevo) avi|\b(?:fins|hasta) que\b|\bcontinu|\bsegu?ei|\bsegui|\bsigue`)

	// Trains replaced by a bus, or none, between two stations.
	reNoticeSection = regexp.MustCompile(`\b(?:(?:servei|servicio) alternati(?:u|vo) (?:per|por) carretera|(?:servei|servicio) (?:ferroviari |ferroviario )?(?:interromput|interrumpido|tallat|cortado|suspes|suspendido)|(?:circulacio|circulacion) (?:ferroviaria )?(?:interrompuda|interrumpida|tallada|cortada|suspesa|suspendida)|(?:sense|sin) (?:servei|servicio|circulacio|circulacion)(?: ferroviari| ferroviario| ferroviaria)?|(?:interrupcio|interrupcion) (?:del servei|del servicio|de la circulacio|de la circulacion)(?: ferroviari| ferroviario| ferroviaria)?) (entre .+)$`)

	reNoticeOpen  = regexp.MustCompile(`^(?:(?:servei|servicio) ferroviari(?:o)?|(?:circulacio|circulacion) ferroviaria) (entre .+)$`)
	reNoticeSince = regexp.MustCompile(`(\bpartir )?(?:del |de |d'|el |\b)(?:dia )?(?:dilluns|dimarts|dimecres|dijous|divendres|dissabte|diumenge|lunes|martes|miercoles|jueves|viernes|sabado|domingo)?,? ?(?:dia )?\b(\d{1,2}) (?:de |d')([a-z]+) (?:de|del) (20\d\d)\b(?:,? (?:des de |desde |a partir de )?(?:a )?(?:les|las) (\d{1,2})[:.](\d{2})(?: ?h\b| hor[ae]s)?| (?:des del|desde el) primer servei)?,?( (?:i )?f(?:i?n)s\b| y hasta\b)?`)

	// Only on some days or at some hours, or from a day we cannot place: said, but
	// not worked with. A street can have a date for a name.
	reNoticeSometimes = regexp.MustCompile(`\b(?:tots els|totes les|todos los|todas las|cada|caps? de setmana|fin(?:es)? de semana|festius|festivos|laborables|lectius|entre setmana|nits?|noches?|nocturn\w*|(?:algun|alguna|alguns|algunes|algunos|algunas|certs|determina\w*)|(?:dilluns|dimarts|dimecres|dijous|divendres|dissabtes?|diumenges?|lunes|martes|miercoles|jueves|viernes|sabados?|domingos?)|avui|hoy|dema|manana|matinada|madrugada|dies|dias?|setmana|semana|previst\w*|prevision|previsio)\b`)
	reNoticeHours     = regexp.MustCompile(`\d ?h\b|\d[:.]\d\d|\bhor(?:a|es|as)\b|\b\d{1,2}/\d{1,2}\b|\b\d{1,2} (?:de |d')?(?:gener|febrer|marc|abril|maig|juny|juliol|agost|setembre|octubre|novembre|desembre|enero|febrero|marzo|mayo|junio|julio|agosto|septiembre|noviembre|diciembre)\b`)
	reNoticeStreet    = regexp.MustCompile(`\b(?:ronda|carrer|calle|placa|plaza|avinguda|avenida|rambla|parc|pl|av|c/?)\.? (?:de |de l'|del |l')?\d{1,2} (?:de |d')[a-z]+\b`)

	reNoticeClosed = regexp.MustCompile(`\banul·?la|\bsuprimi(?:da|des|das)\b|\bfora de servei\b|\bfuera de servicio\b`)
	// It must be stops that are closed: not a lift in one, nor a trip, nor one that
	// is back.
	reNoticeStop    = regexp.MustCompile(`\bparad(?:a|es|as)\b`)
	reNoticeNotStop = regexp.MustCompile(`\b(?:ascensor\w*|escal(?:a|es|era|eras)|maquin\w*|validador\w*|marquesin\w*|panell?\w*|expedici\w*|viatges?|viajes?|serveis|servicios|cap parada|ninguna parada|no s'anul|no se anul)`)
	// What the text says has ended or is to end.
	reNoticeEnded    = regexp.MustCompile(`\b(?:finalitza\w*|finaliza\w*|acaba\w*|ja no|ya no|no hi ha|no hay|no caldra|no sera|deixa\w*|deja\w*|fi del|fin del|restabl\w*|reobr\w*|reabr\w*|reobert\w*|recuper\w*|torna\w*|vuelve\w*|entra(?:da)? en servei|entra(?:da)? en servicio)\b`)
	reNoticeMoved    = regexp.MustCompile(`\btras(?:l|ll)a(?:t|ts|da|des|d|den|do|dos|das|dada|dades|dara|daran)\b|\btrasllad|\btraslad`)
	reNoticeOther    = regexp.MustCompile(`\bpara(?:da|des|das) alter\w*`)
	reNoticeStopID   = regexp.MustCompile(`\b\d{4,6}\b`)
	reNoticeDetour   = regexp.MustCompile(`\bdesvi|\btall (?:de|del|al|carrer|parcial)|\bcorte\b|\brecorregut habitual`)
	reNoticeTransfer = regexp.MustCompile(`^enlla[cç] amb|^enlace con`)
	// "Trasllat (de) parada X, sentit Y. ...": a stop named in the text only.
	reNoticeStopName = regexp.MustCompile(`(?:^|[.:] )(trasllat|traslado|anul·?lacio|anulacion)(?: provisional)?(?: de)?(?: la)? parada ((?:\b(?:av|avda|c|cra|ctra|dr|pg|pl|st|sta)\. ?|[^,.:])+)`)
)

func readNotice(a *railAlert) noticeRead {
	header, body := noticeNorm(a.Header), noticeNorm(a.Description)
	text := strings.TrimSpace(header + ". " + body)
	first := header
	if first == "" {
		first = body
	}
	r := noticeRead{lang: noticeLang(text, a.Lang), until: noticeUntil(text), days: noticeDays(text, time.UnixMilli(nowMs()))}
	r.since, r.sure = noticeSince(text)
	if reNoticeOver.MatchString(first) && !reNoticeStill.MatchString(text) {
		r.over = true
		return r
	}
	if m := reNoticeTrain.FindStringSubmatch(first); m != nil {
		r.kind, r.until = noticeTrain, trainNoticeEnd(a, m, text)
		return r
	}
	if reNoticeTransfer.MatchString(first) {
		r.kind = noticeTransfer
		return r
	}
	for _, sentence := range strings.Split(strings.ReplaceAll(text, "st. ", "sant "), ". ") {
		sentence = strings.TrimSuffix(sentence, ".")
		if m := reNoticeOpen.FindStringSubmatch(sentence); m != nil {
			r.open = append(r.open, noticeSections(m[1])...)
			continue
		}
		m := reNoticeSection.FindStringSubmatch(sentence)
		if m == nil || reNoticeEnded.MatchString(sentence) {
			continue
		}
		r.kind = noticeSection
		if !r.sure || strings.ContainsAny(m[1], "0123456789") {
			continue
		}
		for _, s := range noticeSections(m[1]) {
			if !slices.Contains(r.sections, s) {
				r.sections = append(r.sections, s)
			}
		}
	}
	if r.kind != "" {
		return r
	}
	closed := reNoticeClosed.MatchString(text) && reNoticeStop.MatchString(text) && !reNoticeNotStop.MatchString(text) && !reNoticeEnded.MatchString(text)
	moved := reNoticeMoved.MatchString(text)
	if closed || moved {
		r.kind = noticeClosed
		if !closed || reNoticeMoved.MatchString(header) && !reNoticeClosed.MatchString(header) {
			r.kind = noticeMoved
		}
		// Without ids they are names, which only say that there is a notice.
		if r.sure || len(a.Stops) == 0 {
			r.closed, r.moved = noticeStops(a, text, closed, moved)
		}
		if len(a.Stops) > 0 || len(r.closed)+len(r.moved) > 0 || !reNoticeDetour.MatchString(text) {
			return r
		}
	}
	switch {
	case reReduced.MatchString(text):
		r.kind = noticeReduced
	case reNoticeDetour.MatchString(text):
		r.kind = noticeDetour
	}
	return r
}

var (
	reWordCa = regexp.MustCompile(`\b(?:amb|els|dels|i|per|fins|aquest|aquesta|carrer|des|sentit|dilluns|dimarts|dimecres|dijous|divendres|dissabte|diumenge)\b|\b[ld]'|l·l`)
	reWordEs = regexp.MustCompile(`\b(?:con|los|las|y|por|hasta|circula|desde|calle|hacia|mediante|lunes|martes|miercoles|jueves|viernes|sabado|domingo)\b`)
)

// noticeLang is the language of a text: Renfe sends some in Catalan as Spanish.
func noticeLang(text, said string) string {
	if said != "ca" && said != "es" {
		return said
	}
	ca, es := len(reWordCa.FindAllString(text, -1)), len(reWordEs.FindAllString(text, -1))
	switch {
	case ca >= es+2:
		return "ca"
	case es >= ca+2:
		return "es"
	}
	return said
}

// noticeUntil is the end of the last day (or the hour) that a text gives, year
// and all, as its end. "Until further notice" has none.
func noticeUntil(text string) int64 {
	if reNoticeForever.MatchString(text) {
		return 0
	}
	last := int64(0)
	for _, m := range reNoticeUntil.FindAllStringSubmatch(text, -1) {
		day, _ := strconv.Atoi(m[1])
		month, year := monthNameToNum[m[2]], 0
		year, _ = strconv.Atoi(m[3])
		if month == 0 || day < 1 || day > 31 {
			return 0
		}
		end := time.Date(year, time.Month(month), day+1, 0, 0, 0, 0, madrid)
		if m[4] != "" {
			h, _ := strconv.Atoi(m[4])
			min, _ := strconv.Atoi(m[5])
			end = time.Date(year, time.Month(month), day, h, min, 0, 0, madrid)
		}
		last = max(last, end.Unix())
	}
	return last
}

// noticeSince is the first day that a text gives as its beginning, and whether it
// has no other days or hours than that one and its end. The feed's own date can be
// that of the last correction.
func noticeSince(text string) (since int64, sure bool) {
	sure = true
	rest := reNoticeSince.ReplaceAllStringFunc(reNoticeUntil.ReplaceAllString(text, " "), func(s string) string {
		m := reNoticeSince.FindStringSubmatch(s)
		month := monthNameToNum[m[3]]
		if m[1] == "" && m[7] == "" || month == 0 {
			return s // one day, not the first of many
		}
		day, _ := strconv.Atoi(m[2])
		year, _ := strconv.Atoi(m[4])
		h, _ := strconv.Atoi(m[5])
		min, _ := strconv.Atoi(m[6])
		at := time.Date(year, time.Month(month), day, h, min, 0, 0, madrid).Unix()
		if since != 0 && since != at {
			sure = false
		}
		if since == 0 || at < since {
			since = at
		}
		return " "
	})
	rest = reNoticeStreet.ReplaceAllString(rest, " ")
	return since, sure && !reNoticeSometimes.MatchString(rest) && !reNoticeHours.MatchString(rest)
}

var (
	reNoticeTomorrow = regexp.MustCompile(`\b(?:dema|manana)\b`)
	reNoticeNamedDay = regexp.MustCompile(`\b(?:dilluns|dimarts|dimecres|dijous|divendres|dissabtes?|diumenges?|lunes|martes|miercoles|jueves|viernes|sabados?|domingos?|dia \d+|dies|dias)\b`)
)

// trainNoticeEnd is half an hour after the train of a notice got to its last
// station, with the delay the notice gives.
func trainNoticeEnd(a *railAlert, m []string, text string) int64 {
	if len(a.Periods) == 0 || a.Periods[0].Start == 0 {
		return 0
	}
	from := time.Unix(int64(a.Periods[0].Start), 0).In(madrid)
	if reNoticeTomorrow.MatchString(text) {
		from = from.AddDate(0, 0, 1)
	} else if reNoticeNamedDay.MatchString(text) {
		return 0
	}
	hour, _ := strconv.Atoi(m[4])
	min, _ := strconv.Atoi(m[5])
	end := time.Date(from.Year(), from.Month(), from.Day(), hour, min, 0, 0, madrid)
	if start, _ := strconv.Atoi(m[2]); hour < start {
		end = end.AddDate(0, 0, 1) // past midnight
	}
	late := 0
	if d := reNoticeLate.FindStringSubmatch(text); d != nil {
		late, _ = strconv.Atoi(d[1])
	}
	end = end.Add(time.Duration(late+30) * time.Minute)
	if end.Before(time.Unix(int64(a.Periods[0].Start), 0)) {
		end = end.AddDate(0, 0, 1) // published the evening before
	}
	return end.Unix()
}

// noticeSections are the pairs of "entre a i b (i entre c - d)".
func noticeSections(text string) (out [][2]string) {
	for _, part := range strings.Split(strings.NewReplacer(" i entre ", "\x00entre ", " y entre ", "\x00entre ", ", entre ", "\x00entre ").Replace(text), "\x00") {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "entre "))
		var cut []string
		for _, sep := range []string{" - ", " y ", " i ", " e "} {
			if cut = strings.Split(part, sep); len(cut) == 2 {
				break
			}
		}
		if len(cut) != 2 {
			continue // "Fabra i Puig i la Garriga": which is which is not ours to guess
		}
		var pair [2]string
		for i, name := range cut {
			name, _, _ = strings.Cut(name, "/") // two ends: the nearer one
			pair[i] = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(name), "l'"), "la estacion de "))
		}
		if pair[0] != "" && pair[1] != "" {
			out = append(out, pair)
		}
	}
	return out
}

// noticeStops sorts the stops a notice names into closed and moved. One that it
// also gives as an alternative is neither.
func noticeStops(a *railAlert, text string, closed, moved bool) (shut, away []string) {
	main, others := text, ""
	if at := reNoticeOther.FindStringIndex(text); at != nil {
		main, others = text[:at[0]], text[at[0]:]
	}
	alternative := reNoticeStopID.FindAllString(others, -1)
	if closed && moved && !reNoticeClosed.MatchString(main) {
		closed = false
	}
	if closed && moved && !reNoticeMoved.MatchString(main) {
		moved = false
	}
	for _, s := range a.Stops {
		if slices.Contains(alternative, s.ID) || slices.Contains(alternative, strings.TrimLeft(s.ID, "0")) {
			continue
		}
		switch {
		case closed && moved:
			// The part of the sentence that has its name says which.
			name := noticeNorm(s.Name)
			for _, clause := range regexpSplitClauses.Split(main, -1) {
				if name == "" || !strings.Contains(clause, name) {
					continue
				}
				if c, m := reNoticeClosed.MatchString(clause), reNoticeMoved.MatchString(clause); c != m {
					if c {
						shut = append(shut, s.ID)
					} else {
						away = append(away, s.ID)
					}
					break
				}
			}
		case closed:
			shut = append(shut, s.ID)
		case moved:
			away = append(away, s.ID)
		}
	}
	if len(a.Stops) == 0 {
		if m := reNoticeStopName.FindStringSubmatch(text); m != nil {
			if strings.HasPrefix(m[1], "tras") {
				away = append(away, m[2])
			} else {
				shut = append(shut, m[2])
			}
		}
	}
	return shut, away
}

var regexpSplitClauses = regexp.MustCompile(`[.;] | i (?:es|la|les) | y (?:se|la|las) `)

// noticeIsOver is whether nothing of a notice is left: it says that all is well,
// its train has arrived, or the last day it gives has passed.
func noticeIsOver(r noticeRead, now int64) bool {
	return r.over || r.until != 0 && now >= r.until
}

// stopNameWords is a stop's name for comparing: without marks, with the usual
// short forms written out.
func stopNameWords(name string) string {
	f := strings.FieldsFunc(noticeNorm(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	for i, w := range f {
		if long := stopNameShort[w]; long != "" {
			f[i] = long
		}
	}
	return strings.Join(f, " ")
}

var stopNameShort = map[string]string{
	"av": "avinguda", "avda": "avinguda", "avenida": "avinguda", "pl": "placa", "plaza": "placa", "c": "carrer", "calle": "carrer",
	"pg": "passeig", "paseo": "passeig", "ctra": "carretera", "cra": "carretera", "rbla": "rambla", "st": "sant", "sta": "santa", "est": "estacio", "estacion": "estacio",
}
