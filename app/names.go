package main

// How the names of lines, stops and destinations are shown. The sources
// write many of them in capitals, or with stray spaces and several
// abbreviations of a word. tidyName is applied where a name goes into the
// catalog or out to a client, never to the timetable databases, ids, codes or
// anything two sources are matched on: those keep the source's spelling.

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// namesTownsRaw is the official name of every municipality of Catalonia
// (Generalitat open data, analisi.transparenciacatalunya.cat, dataset
// 9aju-tpwc "Municipis Catalunya Geo"), one per line, the article last.
//
//go:embed names_towns.txt
var namesTownsRaw string

type nameRule struct {
	re   *regexp.Regexp
	with string
}

// abbrevRules leave one form of each street word: "c.", "av.", "ctra.",
// "rbla.", with the capital the source wrote.
var abbrevRules = []nameRule{
	{regexp.MustCompile(`<M>\s*`), "Metro "}, // TMB's sign for an interchange with the metro
	{regexp.MustCompile(`(^|[\s(/,\-])([Cc])/\.?\s*`), "${1}${2}. "},
	{regexp.MustCompile(`(^|[\s(/,\-])([Aa])(?i:vda|vgda|vd|v)(?:\s*\.\s*|/\s*|\s+)`), "${1}${2}v. "},
	{regexp.MustCompile(`(^|[\s(/,\-])([Cc])(?i:rta|ta|tra)(?:\s*\.\s*|\s+)`), "${1}${2}tra. "},
	{regexp.MustCompile(`(^|[\s(/,\-])([Rr])(?i:bla)(\s+)`), "${1}${2}bla.${3}"},
	// "c.Major" lacks its space; "C.C." (a shopping centre) does not.
	{regexp.MustCompile(`(^|[\s(/,\-])((?i:c|av|pl|pg|ctra|rda|rbla)\.)(\pL{2,}(?:$|[^\pL]))`), "${1}${2} ${3}"},
}

var punctRules = []nameRule{
	{regexp.MustCompile("''"), "'"},
	{regexp.MustCompile(`(\pL)[´\x60¿](\pL)`), "${1}'${2}"},
	// "de L-" is "de Llobregat" cut short.
	{regexp.MustCompile(`\b((?i:de) [Ll])-(\s|$)`), "${1}.${2}"},
	{regexp.MustCompile(` +([,;:)])`), "${1}"},
	{regexp.MustCompile(`\( +`), "("},
	{regexp.MustCompile(`(\pL),(\pL|\d)`), "${1}, ${2}"},
	{regexp.MustCompile(`([^\s\-]{2}|\))- +`), "${1} - "},
	{regexp.MustCompile(` +-([^\s\-])`), " - ${1}"},
	// A name cut at the start of what followed.
	{regexp.MustCompile(`[\s(,\-/]+$`), ""},
}

func applyNameRules(s string, rules []nameRule) string {
	for _, r := range rules {
		// Again while it changes: two matches can share a character.
		for range 4 {
			next := r.re.ReplaceAllString(s, r.with)
			if next == s {
				break
			}
			s = next
		}
	}
	return s
}

// dropUnopened removes the closing brackets nothing opened.
func dropUnopened(s string) string {
	if !strings.ContainsRune(s, ')') {
		return s
	}
	open := 0
	return strings.Map(func(r rune) rune {
		switch r {
		case '(':
			open++
		case ')':
			if open == 0 {
				return -1
			}
			open--
		}
		return r
	}, s)
}

func spaceName(s string) string { return strings.Join(strings.Fields(s), " ") }

var (
	tidyMu    sync.RWMutex
	tidyCache = map[string]string{} // source name -> shown name
)

const tidyCacheMax = 60000

// tidyName is the name as it is shown. It is remembered, so a name costs a map
// lookup after the first time.
func tidyName(s string) string {
	tidyMu.RLock()
	out, ok := tidyCache[s]
	tidyMu.RUnlock()
	if ok {
		return out
	}
	out = spaceName(s)
	// Judged on the source: the rules below write "ctra." in small letters.
	caps := allCapsName(out)
	out = applyNameRules(out, abbrevRules)
	out = applyNameRules(out, punctRules)
	out = spaceName(dropUnopened(out))
	if caps {
		out = accentTowns(recaseName(out))
	}
	if out == "" || out == s {
		out = s // the same text, not a copy of it
	}
	tidyMu.Lock()
	defer tidyMu.Unlock()
	if known, ok := tidyCache[s]; ok {
		return known
	}
	if len(tidyCache) < tidyCacheMax {
		tidyCache[s] = out
	}
	return out
}

// foldQuery folds what a person typed as foldStationName does, after writing
// its street words as the names are shown, so an old spelling still finds them.
func foldQuery(q string) string {
	// The trailing space lets "avda" alone be read as the abbreviation.
	return foldStationName(applyNameRules(q+" ", abbrevRules))
}

// upperWords stay in capitals in a name written in capitals.
var upperWords = nameSet("AEI AMB AP ATM AVE BDNIT BRT CAP CC CCCB CEIP CIFO CPAC CRAM ESADE ETSE EUSS FGC HIFE ICS IES IKEA INEF INS IQS ITV MACBA MNAC ONCE PK RENFE SEAT TAD TMB UAB UB UIC UPC URV ZAL")

// lowerWords are articles, prepositions and conjunctions (ca, es, fr).
var lowerWords = nameSet("a al als amb aux d de del dels des du el els en i l la les per sobre sota sur y")

var articleWords = nameSet("el els l la les")

// shortWords are abbreviations without a vowel that are not initials.
var shortWords = nameSet("BQ CR CTRA DR GRL MN NTRA PG PL PTGE SR SRA ST STA STS")

func nameSet(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

var reRoman = regexp.MustCompile(`^(?:II|III|IV|VI|VII|VIII|IX|XI|XII|XIII|XIV|XV|XVI|XVII|XVIII|XIX|XX|XXI|XXII|XXIII)$`)

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '·' || r == '\'' || r == '’'
}

type nameWord struct{ from, to int }

func nameWords(s string) []nameWord {
	var out []nameWord
	from := -1
	for i, r := range s {
		switch {
		case isWordRune(r):
			if from < 0 {
				from = i
			}
		case from >= 0:
			out = append(out, nameWord{from, i})
			from = -1
		}
	}
	if from >= 0 {
		out = append(out, nameWord{from, len(s)})
	}
	return out
}

func hasDigit(s string) bool { return strings.ContainsFunc(s, unicode.IsDigit) }

// allCapsName reports whether s is written wholly in capitals. Words with a
// digit (e11.1, N-340) and "d'", "l'", "km" do not count either way.
func allCapsName(s string) bool {
	long := false
	for _, w := range nameWords(s) {
		word := s[w.from:w.to]
		if hasDigit(word) || word == "km" {
			continue
		}
		if len(word) > 2 && (strings.HasPrefix(word, "d'") || strings.HasPrefix(word, "l'")) {
			word = word[2:]
		}
		if strings.ContainsFunc(word, unicode.IsLower) {
			return false
		}
		if utf8.RuneCountInString(word) >= 3 && !upperWords[word] {
			long = true
		}
	}
	return long
}

func titleWord(w string) string {
	r, n := utf8.DecodeRuneInString(w)
	return string(unicode.ToUpper(r)) + strings.ToLower(w[n:])
}

// startsPart reports whether sep, the text before a word, begins another
// place in the name, where an article takes a capital.
func startsPart(sep string) bool { return strings.ContainsAny(sep, "-–(/,:|+➔") }

// recaseName writes a name in capitals as people do.
func recaseName(s string) string {
	words := nameWords(s)
	var b strings.Builder
	end, prev := 0, ""
	for i, w := range words {
		sep := s[end:w.from]
		b.WriteString(sep)
		end = w.to
		word, next := s[w.from:w.to], ""
		if i+1 < len(words) {
			next = s[words[i+1].from:words[i+1].to]
		}
		first := i == 0
		part := first || startsPart(sep)
		last := next == "" || startsPart(s[w.to:words[i+1].from])
		// "(DIR. ...)": no capital is needed after an abbreviation's dot.
		lower := strings.ToLower(word)
		switch {
		case hasDigit(word):
		case lower == "km":
			word = lower
		case strings.ContainsAny(word, "'’"):
			word = recaseElided(word, part)
		case lowerWords[lower] && !first && !(part && articleWords[lower]) && !(last && len(word) == 1) && !(len(word) == 1 && strings.HasPrefix(s[w.to:], ".")):
			word = lower
		case word == "CAP" && (next == "DE" || next == "DEL" || strings.HasPrefix(next, "D'")):
			word = "Cap"
		case upperWords[word]:
		case reRoman.MatchString(word) && !(word == "VI" && (prev == "DE" || prev == "DEL")):
		case shortWords[word]:
			word = titleWord(word)
		case utf8.RuneCountInString(word) == 1:
		case !strings.ContainsAny(foldAccents(word), "aeiou"):
		default:
			word = titleWord(word)
		}
		prev = s[w.from:w.to]
		b.WriteString(word)
	}
	b.WriteString(s[end:])
	return b.String()
}

// recaseElided writes "D'ARO" as "d'Aro" and, at the start of a part of the
// name, "L'ESCALA" as "L'Escala".
func recaseElided(word string, part bool) string {
	i := strings.IndexAny(word, "'’")
	_, n := utf8.DecodeRuneInString(word[i:])
	head, mark, tail := word[:i], word[i:i+n], word[i+n:]
	switch {
	case head == "":
		return mark + titleWord(tail)
	case tail == "":
		return titleWord(head) + mark
	case head == "D" || head == "L":
		if !part {
			head = strings.ToLower(head)
		}
		if head == "d" && (tail == "EN" || tail == "ES") || head == "D" && (tail == "EN" || tail == "ES") {
			return head + mark + strings.ToLower(tail)
		}
		return head + mark + titleWord(tail)
	}
	return titleWord(head) + mark + titleWord(tail)
}

type townName struct {
	fold     string // lower case, no accents, punctuation kept
	official string
}

// accentedTowns are the municipalities whose spelling a name in capitals can
// lose (an accent, or the small letter after a hyphen as in "Vila-seca"),
// longest first. A spelling two towns would share is left out.
var accentedTowns = sync.OnceValue(func() []townName {
	seen := map[string]string{}
	for _, line := range strings.Split(namesTownsRaw, "\n") {
		name := strings.TrimSpace(line)
		if i := strings.LastIndex(name, ", "); i >= 0 {
			switch art := name[i+2:]; art {
			case "l'":
				name = art + name[:i]
			case "el", "la", "els", "les", "es":
				name = art + " " + name[:i]
			}
		}
		if name == "" || isASCII(name) && !strings.Contains(name, "-") {
			continue
		}
		fold := foldAccents(name)
		if was, dup := seen[fold]; dup && was != name {
			name = ""
		}
		seen[fold] = name
	}
	var out []townName
	for fold, official := range seen {
		if official != "" {
			out = append(out, townName{fold, official})
		}
	}
	slices.SortFunc(out, func(a, b townName) int {
		if d := len(b.fold) - len(a.fold); d != 0 {
			return d
		}
		return strings.Compare(a.fold, b.fold)
	})
	return out
})

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// accentTowns gives the town names inside s their official spelling.
func accentTowns(s string) string {
	words := nameWords(s)
	runes := []rune(s)
	folded := []rune(foldAccents(s))
	if len(folded) != len(runes) {
		return s
	}
	at := func(byteAt int) int { return utf8.RuneCountInString(s[:byteAt]) }
	ends := map[int]bool{}
	for _, w := range words {
		ends[at(w.to)] = true
	}
	for i := 0; i < len(words); i++ {
		from := at(words[i].from)
		rest := string(folded[from:])
		for _, t := range accentedTowns() {
			if !strings.HasPrefix(rest, t.fold) {
				continue
			}
			to := from + utf8.RuneCountInString(t.fold)
			official := []rune(t.official)
			if !ends[to] || len(official) != to-from {
				continue
			}
			// The article keeps the capital it was given here.
			if unicode.IsUpper(runes[from]) {
				official[0] = unicode.ToUpper(official[0])
			}
			copy(runes[from:to], official)
			for i+1 < len(words) && at(words[i+1].from) < to {
				i++
			}
			break
		}
	}
	return string(runes)
}

// ---- the catalog ----

// storeRTCatalog publishes an operator's catalog with its names and codes as shown. The
// poller's own profiles, and the timetable, keep the source's spelling.
func storeRTCatalog(agencyID string, op *rtCatalogOp) {
	rtCatalog.Store(agencyID, tidyCatalog(agencyID, op))
}

func tidyCatalog(agencyID string, op *rtCatalogOp) *rtCatalogOp {
	if op == nil {
		return nil
	}
	out := *op
	if op.Lines != nil {
		out.Lines = slices.Clone(op.Lines)
		for i := range out.Lines {
			out.Lines[i].Name = tidyName(out.Lines[i].Name)
			labelLine(agencyID, &out.Lines[i])
		}
	}
	if op.Profiles != nil {
		stops := map[*rtLineStop]*rtLineStop{}
		out.Profiles = make(map[string]*rtLineProfile, len(op.Profiles))
		for code, p := range op.Profiles {
			out.Profiles[code] = tidyProfile(p, stops)
		}
	}
	return &out
}

// tidyProfile returns p itself when all its names are already as shown. Lines
// that share a stop share its tidied copy, kept in stops.
func tidyProfile(p *rtLineProfile, stops map[*rtLineStop]*rtLineStop) *rtLineProfile {
	if p == nil {
		return nil
	}
	changed := false
	for _, d := range p.Directions {
		changed = changed || tidyName(d.Headsign) != d.Headsign
		for _, s := range d.Stops {
			changed = changed || tidyName(s.Name) != s.Name
		}
	}
	if !changed {
		return p
	}
	out := *p
	out.Directions = slices.Clone(p.Directions)
	for i := range out.Directions {
		d := &out.Directions[i]
		d.Headsign = tidyName(d.Headsign)
		d.Stops = slices.Clone(d.Stops)
		for j, s := range d.Stops {
			name := tidyName(s.Name)
			if name == s.Name {
				continue
			}
			t := stops[s]
			if t == nil {
				c := *s
				t = &c
				t.Name = name
				stops[s] = t
			}
			d.Stops[j] = t
		}
	}
	return &out
}
