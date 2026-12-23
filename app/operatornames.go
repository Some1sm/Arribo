package main

// Which company runs a line. Two sources put the lines of about 130 companies
// in one file: the Generalitat's interurban buses (gencat_bus) and the ATM's
// (atm_urban). Their operatorInfo name is the name of the file, so whatever a
// rider reads about one of their lines goes through lineCompany.

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// companyAliases are the companies whose published name is a code, has a
// mistake, or changes from one file to the other: the first text that the name
// contains, in lower case, decides.
var companyAliases = []struct{ part, label string }{
	{"hispano igualadina", "Monbus (La Hispano Igualadina)"},
	{"hispano-igualadina", "Monbus (La Hispano Igualadina)"},
	{"bus manresa", "Monbus (Bus Manresa)"},
	{"castromil", "Monbus (Castromil)"},
	{"monbus", "Monbus"},
	{".lio", "liO Occitanie"},
	{"graells at, lhife", "ALSA (Alsina Graells) i HIFE"},
	{"alsina graells", "ALSA (Alsina Graells)"},
	{"fuente en segures", "HIFE"},
	{"teisa", "TEISA"},
	{"y josé plana, empresa plana", "Empresa Plana"},
	{"nex continental", "ALSA"},
	{"cintoi bus, sl", "BusGarraf (Cintoi Bus)"},
	{"la vallesana", "Moventis (La Vallesana)"},
	{"priorat i dom", "Transports Públics del Priorat i Domènech"},
	{"montferri h", "Montferri Hermanos"},
	{"nostreserveis", "Nostreserveis"},
	{"barrera", "Autocars Barrera"},
	{"autocares izaro", "Autocares Ízaro"},
	{"miguel gamon", "Miguel Gamón i Autobusos de Lleida"},
	{"sarfa sl", "Sarfa"},
	{"puigcerdà", "TPVP (Puigcerdà)"},
	{"bus municipal vandell", "Bus municipal de Vandellòs i l'Hospitalet de l'Infant"},
}

var (
	reCompanyForm  = regexp.MustCompile(`,?\s+S\.?\s?[LA]\.?U?\.?(\s|/|,|$)`)
	reCompanyFirst = regexp.MustCompile(`^S\.?A\.? `)
	companyLabels  sync.Map // published name -> label; as many as the files have
)

// gencatSubOperatorLabel is the name of a company of a shared file as riders
// know it: without its legal form, and not in capitals unless it is initials.
func gencatSubOperatorLabel(published string) string {
	if v, ok := companyLabels.Load(published); ok {
		return v.(string)
	}
	label := companyLabel(strings.Join(strings.Fields(published), " "))
	companyLabels.Store(strings.Clone(published), label)
	return label
}

func companyLabel(name string) string {
	low := strings.ToLower(name)
	for _, a := range companyAliases {
		if strings.Contains(low, a.part) {
			return a.label
		}
	}
	if low == "martorell" {
		return "Bus urbà de Martorell"
	}
	label := reCompanyFirst.ReplaceAllString(name, "")
	label = strings.TrimSpace(reCompanyForm.ReplaceAllString(label, "$1"))
	if label == "" {
		return name
	}
	if utf8.RuneCountInString(label) > 5 && label == strings.ToUpper(label) {
		label = titleWords(label)
	}
	return label
}

func titleWords(s string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			inWord = false
			return r
		}
		if inWord {
			return unicode.ToLower(r)
		}
		inWord = true
		return r
	}, s)
}

// catalogSubOperatorLabel is the company of a gencat_bus or atm_urban line, ""
// for the other operators; Abrera's town lines (ABR-) are Monbus even when the
// feed leaves the company out.
func catalogSubOperatorLabel(info operatorInfo, published, code string) string {
	if info.ID != gencatBusAgencyID && info.ID != atmUrbanAgencyID {
		return ""
	}
	label := gencatSubOperatorLabel(published)
	if label == "" && info.ID == atmUrbanAgencyID && strings.HasPrefix(strings.ToUpper(code), "ABR-") {
		return "Monbus (La Hispano Igualadina)"
	}
	return label
}

// lineCompany is the operator to show for a line: the company that runs it, or
// the operator itself where the source is the company.
func lineCompany(info operatorInfo, r rtRoute) string { return lineCompanyOr(info, r, info.Name) }

func lineCompanyOr(info operatorInfo, r rtRoute, fallback string) string {
	if label := catalogSubOperatorLabel(info, r.SubAgency, r.Code); label != "" {
		return label
	}
	return fallback
}

// lineCompanyByCode is the company of the shared files' line with that code,
// or fallback for the lines of any other operator and for unknown ones.
func lineCompanyByCode(info operatorInfo, code, fallback string) string {
	if info.ID != gencatBusAgencyID && info.ID != atmUrbanAgencyID {
		return fallback
	}
	if v, ok := rtCatalog.Load(info.ID); ok {
		for _, r := range v.(*rtCatalogOp).Lines {
			if r.Code == code {
				return lineCompanyOr(info, r, fallback)
			}
		}
	}
	return fallback
}

// stopCompanies is the operator to show for a stop: the companies of its lines
// (two by name, then how many more), or fallback where the source is the company.
func stopCompanies(info operatorInfo, lines []catalogStopLine, fallback string) string {
	var names []string
next:
	for _, l := range lines {
		label := catalogSubOperatorLabel(info, l.SubAgency, l.Code)
		if label == "" {
			continue
		}
		for _, n := range names {
			if n == label {
				continue next
			}
		}
		names = append(names, label)
	}
	if len(names) == 0 {
		return fallback
	}
	if len(names) > 2 {
		return names[0] + ", " + names[1] + " +" + strconv.Itoa(len(names)-2)
	}
	return strings.Join(names, ", ")
}

// enrichCatalogLineMeta names the group of a catalogue line whose "agency" is
// the company of a shared file: the operator lists and filters go by group. The
// licence attribution and the realtime tier stay on the operator entry and in
// the line details.
func enrichCatalogLineMeta(lineObj *Obj, info operatorInfo, r rtRoute) *Obj {
	if label := catalogSubOperatorLabel(info, r.SubAgency, r.Code); label != "" {
		lineObj.Set("subAgency", label)
		lineObj.Set("groupName", info.Name)
	}
	return lineObj
}
