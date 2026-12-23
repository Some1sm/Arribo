package main

// What a line is called on screen, where that is not what its source says. The
// Generalitat's file gives each line an internal number (L0183), the ATM's puts
// a town's prefix before the code (VAL-L1), and others cut or misspell names.
//
// Only what people see changes: rtRoute.Code stays the key of links, favourites
// and history, and sourceCode is what two sources are matched on.

import (
	_ "embed"
	"regexp"
	"strings"
)

// noPublicCode is shown for a line that has no code in public.
const noPublicCode = "Bus"

// lineLabelsRaw is the reviewed table: agency, code, code to show, name,
// company, with tabs between them. Its sections say where each line comes from.
//
//go:embed linelabels.tsv
var lineLabelsRaw string

type lineLabel struct{ shown, name, company string }

var lineLabels = parseLineLabels(lineLabelsRaw)

func parseLineLabels(raw string) map[string]lineLabel {
	out := map[string]lineLabel{}
	for line := range strings.Lines(raw) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := append(strings.Split(line, "\t"), "", "", "")
		if f[2] == "-" {
			f[2] = noPublicCode
		}
		out[f[0]+":"+f[1]] = lineLabel{shown: f[2], name: f[3], company: f[4]}
	}
	return out
}

var (
	// reGencatInternal is the Generalitat's own number of a line.
	reGencatInternal = regexp.MustCompile(`^L?\d{4}$`)
	// reTownLineCode is a code after its prefix: L1, P20, LU, E, 1, liO's 395.
	reTownLineCode = regexp.MustCompile(`^([A-Z]{0,2}\d{1,2}[A-Z]?|\d{3}|[A-Z]{1,2}|Ruta \d)$`)
)

// labelLine gives a line of the catalog its code, name and company as shown.
func labelLine(agencyID string, r *rtRoute) {
	label := lineLabels[agencyID+":"+r.Code]
	shown := label.shown
	if shown == "" {
		shown = ruledLineCode(agencyID, r)
	}
	if was := r.displayCode(); shown != "" && shown != was {
		r.SourceCode, r.DisplayCode = was, shown
	}
	if label.name != "" {
		r.Name = label.name
	}
	if label.company != "" {
		r.SubAgency = label.company
	}
}

// ruledLineCode is the code to show for a line of the two shared files that the
// table does not name, "" when the source's own is right.
func ruledLineCode(agencyID string, r *rtRoute) string {
	was := r.displayCode()
	switch agencyID {
	case gencatBusAgencyID:
		// Clic.cat is the name of the on-demand service, not of a line.
		if strings.EqualFold(was, "Clic.cat") || (was == r.Code && reGencatInternal.MatchString(was)) {
			return noPublicCode
		}
	case atmUrbanAgencyID:
		tag, rest, _ := strings.Cut(was, "-")
		if rest == "" || !atmUrbanCityTags[strings.ToUpper(tag)] {
			return ""
		}
		if rest = strings.TrimSpace(rest); reTownLineCode.MatchString(rest) {
			return rest
		}
		return noPublicCode
	}
	return ""
}

// sourceCode is the code the source gives the line, for matching it with
// another source.
func (r rtRoute) sourceCode() string {
	if r.SourceCode != "" {
		return r.SourceCode
	}
	return r.displayCode()
}

// searchCode is the code people look a line up by. One that has none in public
// is still found by its internal number.
func (r rtRoute) searchCode() string {
	if disp := r.displayCode(); disp != noPublicCode {
		return disp
	}
	return r.Code
}

// shownLine is the code and the colour (nil without one) that a leg of a trip
// shows for a line of the catalog.
func shownLine(agencyID, code string) (shown string, color any) {
	shown = code
	if v, ok := rtCatalog.Load(agencyID); ok {
		for _, r := range v.(*rtCatalogOp).Lines {
			if r.Code == code {
				if shown = r.displayCode(); r.Color != "" {
					color = r.Color
				}
			}
		}
	}
	return shown, color
}

// legLine is the key of a leg's line: what follows the operator in its lineId.
// Its lineCode is only what people see.
func legLine(leg *Obj) string {
	if _, code, ok := strings.Cut(leg.Str("lineId"), ":"); ok {
		return code
	}
	return leg.Str("lineCode")
}
