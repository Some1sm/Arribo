package main

// Lines whose code changed. A saved favourite or a shared link with the old
// one still opens the line. web/src/shared/lineCodes.ts holds the same table
// for the pages (web/test/line_codes.test.ts compares them): add to both.

import "strings"

var renamedLineRefs = map[string]string{
	// Tordera's and Torredembarra's codes were the other way round.
	"atm_urban:TDB-U1":               "atm_urban:TRD-U1",
	"atm_urban:TDB-U2":               "atm_urban:TRD-U2",
	"atm_urban:TDB-U3":               "atm_urban:TRD-U3",
	"atm_urban:TDB-Citybus":          "atm_urban:TRD-Citybus",
	"atm_urban:TDB-Línia 3 Temporal": "atm_urban:TRD-Línia 3 Temporal",
	"atm_urban:TRD-L1":               "atm_urban:TDB-L1",
	"atm_urban:TRD-L2":               "atm_urban:TDB-L2",
}

// currentLineRef is ref, or the reference its line has now.
func currentLineRef(ref string) string {
	for old, now := range renamedLineRefs {
		if strings.EqualFold(old, ref) {
			return now
		}
	}
	return ref
}

// renamedLine gives a /api/line/:lineId handler the line's present reference.
func renamedLine(next func(*xreq, *xres) error) func(*xreq, *xres) error {
	return func(q *xreq, res *xres) error {
		if ref, ok := q.params.Get("lineId").(string); ok {
			q.params.Set("lineId", currentLineRef(ref))
		}
		return next(q, res)
	}
}
