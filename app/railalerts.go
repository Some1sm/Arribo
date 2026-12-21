package main

// Service alerts for trains (GTFS-RT Alerts): Renfe publishes one national
// feed and FGC one through its open-data API. Each poller fetches its
// operator's feed every few minutes, keeps the alerts that touch a line,
// trip or station of its imported timetable (Renfe's feed covers all of
// Spain, and a station id alone is ambiguous: "51051" is in Seville), and
// stores them behind an atomic pointer like the vehicle snapshot. The
// text is the operator's own, in its language: nothing is rewritten.

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// railAlertEvery is how often the alerts feeds are fetched. FGC allows
// 5,000 anonymous requests a day; positions and trip updates use 3,840 and
// this adds 288.
var railAlertEvery = 5 * time.Minute

type railAlertStop struct{ ID, Name string }

// railAlert is one alert as served: the operator's header and description
// (the best language available: ca, es, en, then whatever there is), its
// active periods, and the lines and stations of the timetable it names.
type railAlert struct {
	ID, AgencyID        string
	Header, Description string
	Lang, URL           string
	Cause, Effect       string
	Periods             []TimeRange
	Lines               []string
	Stops               []railAlertStop
	Featured            bool
}

// pickText returns the text in the preferred language and that language.
func pickText(ts TranslatedString) (string, string) {
	for _, want := range []string{"ca", "es", "en"} {
		for _, t := range ts {
			if t.Language == want && t.Text != "" {
				return t.Text, t.Language
			}
		}
	}
	for _, t := range ts {
		if t.Text != "" {
			return t.Text, t.Language
		}
	}
	return "", ""
}

// railAlertActive: no period means always; else now is inside one of them
// (a missing end is open).
func railAlertActive(a *railAlert, now int64) bool {
	if len(a.Periods) == 0 {
		return true
	}
	for _, p := range a.Periods {
		if (p.Start == 0 || int64(p.Start) <= now) && (p.End == 0 || now < int64(p.End)) {
			return true
		}
	}
	return false
}

// buildRailAlerts maps a decoded feed onto the timetable. An alert is kept
// when at least one informed entity resolves to a line or station of the
// timetable; without a timetable nothing can be checked and nothing is kept.
func buildRailAlerts(ctx context.Context, agencyID string, tt *rtTimetable, fm *FeedMessage) []railAlert {
	if tt == nil || fm == nil {
		return nil
	}
	var out []railAlert
	for _, e := range fm.Entities {
		a := e.Alert
		if e.IsDeleted || a == nil {
			continue
		}
		lines := map[string]bool{}
		stops := map[string]string{}
		for _, ie := range a.InformedEntities {
			if ie.RouteID != "" {
				if l := tt.routeLine(ctx, ie.RouteID); l != "" {
					lines[l] = true
				}
			}
			if ie.Trip != nil && ie.Trip.TripID != "" {
				if l := tt.tripLine(ctx, ie.Trip.TripID); l != "" {
					lines[l] = true
				}
			}
			if ie.StopID != "" {
				if n := tt.stopName(ctx, ie.StopID); n != "" {
					stops[ie.StopID] = n
				}
			}
		}
		if len(lines) == 0 && len(stops) == 0 {
			continue // nothing of this operator's Catalan timetable
		}
		header, lang := pickText(a.HeaderText)
		desc, dlang := pickText(a.DescriptionText)
		if agencyID == ambAgencyID {
			// AMB sends its alert texts as HTML (entities, some tags).
			header, desc = ambAlertText(header), ambAlertText(desc)
		}
		if lang == "" {
			lang = dlang
		}
		if header == "" && desc == "" {
			continue
		}
		url, _ := pickText(a.URL)
		r := railAlert{
			ID: e.ID, AgencyID: agencyID, Header: header, Description: desc, Lang: lang, URL: url,
			Cause: enumName(a.Cause, causeNames), Effect: enumName(a.Effect, effectNames),
			Periods: a.ActivePeriods,
		}
		for l := range lines {
			r.Lines = append(r.Lines, l)
		}
		sort.Strings(r.Lines)
		for id, n := range stops {
			r.Stops = append(r.Stops, railAlertStop{ID: id, Name: n})
		}
		sortRailAlertStops(r.Stops)
		out = append(out, r)
	}
	// Renfe sends some alerts twice under one id: tagged with the line it is
	// about (R2) and again with every line of the network. Keep one per id,
	// the most specific (fewest lines; stations merged), so an R2 works
	// notice is not listed on R1.
	byID := map[string]int{}
	merged := out[:0]
	for _, a := range out {
		i, seen := byID[a.ID]
		if !seen {
			byID[a.ID] = len(merged)
			merged = append(merged, a)
			continue
		}
		cur := &merged[i]
		if len(a.Lines) > 0 && (len(cur.Lines) == 0 || len(a.Lines) < len(cur.Lines)) {
			cur.Lines = a.Lines
		}
		addedStop := false
		for _, s := range a.Stops {
			dup := false
			for _, c := range cur.Stops {
				if c.ID == s.ID {
					dup = true
				}
			}
			if !dup {
				cur.Stops = append(cur.Stops, s)
				addedStop = true
			}
		}
		if addedStop {
			sortRailAlertStops(cur.Stops)
		}
	}
	out = merged
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortRailAlertStops(stops []railAlertStop) {
	sort.Slice(stops, func(i, j int) bool {
		if stops[i].Name != stops[j].Name {
			return stops[i].Name < stops[j].Name
		}
		return stops[i].ID < stops[j].ID
	})
}

// pollAlerts fetches and stores the operator's alerts. A failed fetch keeps
// the previous list (alerts change slowly; an empty list would read as "no
// incidents").
func (p *rtPoller) pollAlerts(ctx context.Context) error {
	if p.src.alertURL == nil {
		return nil
	}
	p.syncTimetable(ctx)
	b, err := fetchResolved(ctx, p.src.alertURL, p.src.alertReset)
	if err != nil {
		return err
	}
	fm, err := decodeGtfsRealtime(b)
	if err != nil {
		return err
	}
	list := buildRailAlerts(ctx, p.src.AgencyID, p.tt, fm)
	p.alerts.Store(&list)
	return nil
}

// railAlertsJSON is the active alerts of an operator ("" = all), optionally
// only those naming line code (or none of its stations' lines: an alert
// that names only stations is listed for every line through them, which
// the caller decides by passing the line's station ids).
func railAlertsJSON(agencyID, line string, lineStops map[string]bool, now time.Time) []any {
	out := []any{}
	if pp := rtLivePollers.Load(); pp != nil {
		for _, p := range *pp {
			if agencyID != "" && p.src.AgencyID != agencyID {
				continue
			}
			lp := p.alerts.Load()
			if lp == nil {
				continue
			}
			for i := range *lp {
				a := &(*lp)[i]
				if !railAlertActive(a, now.Unix()) {
					continue
				}
				if line != "" {
					match := false
					for _, l := range a.Lines {
						if l == line {
							match = true
						}
					}
					if !match && len(a.Lines) == 0 {
						for _, s := range a.Stops {
							if lineStops[s.ID] {
								match = true
							}
						}
					}
					if !match {
						continue
					}
				}
				lines := make([]any, len(a.Lines))
				for i, l := range a.Lines {
					lines[i] = l
				}
				stops := make([]any, len(a.Stops))
				for i, s := range a.Stops {
					stops[i] = O("id", s.ID, "name", s.Name)
				}
				periods := make([]any, 0, len(a.Periods))
				for _, pr := range a.Periods {
					var start, end any
					if pr.Start > 0 {
						start = float64(pr.Start) * 1000
					}
					if pr.End > 0 {
						end = float64(pr.End) * 1000
					}
					periods = append(periods, O("start", start, "end", end))
				}
				out = append(out, O(
					"id", a.ID, "agencyId", a.AgencyID,
					"header", strOrNil(a.Header), "description", strOrNil(a.Description),
					"lang", strOrNil(a.Lang), "url", strOrNil(a.URL),
					"cause", a.Cause, "effect", a.Effect,
					"featured", a.Featured,
					"lines", lines, "stops", stops, "activePeriods", periods,
				))
			}
		}
	}
	if mov := moventisAlertsFor(agencyID, line, now); len(mov) > 0 {
		out = append(out, mov...)
	}
	if sag := sagalesAlertsFor(agencyID, line); len(sag) > 0 {
		out = append(out, sag...)
	}
	return out
}

// disruptionSeverity normalizes a GTFS-RT effect enum (and fallback text) into
// the two-tier severity contract ("warning" | "info") shared with Mataró Bus.
func disruptionSeverity(effect, title, desc string) string {
	switch strings.ToUpper(strings.TrimSpace(effect)) {
	case "NO_SERVICE", "REDUCED_SERVICE", "SIGNIFICANT_DELAYS", "DETOUR", "MODIFIED_SERVICE", "STOP_MOVED", "ACCESSIBILITY_ISSUE":
		return "warning"
	case "NO_EFFECT", "ADDITIONAL_SERVICE":
		return "info"
	}
	if reTestI(reIsWarning, title+" "+desc) || reTestI(reRailWarnText, title+" "+desc) {
		return "warning"
	}
	return "info"
}

var reRailWarnText = regexp.MustCompile(`(?i)retard|retras|incid[eè]nci|interromp|supress|suprim|avaria|aver[ií]a|demora|restricci|servei\s+parcial|servicio\s+parcial`)

// disruptionAlerts formats active Catalonia-wide GTFS-RT, Moventis, and Sagalés
// alerts into the disruption card shape expected by /api/disruptions so the
// "Avisos de servei" modal is populated across all operators, not only Mataró.
func disruptionAlerts(now time.Time) []any {
	return disruptionAlertsFor("", "", now)
}

// disruptionAlertsFor formats active Catalonia-wide GTFS-RT, Moventis, and
// Sagalés alerts optionally scoped to an agencyID and/or line code.
func disruptionAlertsFor(agencyID, line string, now time.Time) []any {
	raw := railAlertsJSON(agencyID, line, nil, now)
	if len(raw) == 0 {
		return nil
	}
	opNames := map[string]string{}
	for _, op := range lineOperators() {
		if op.ID != "" && op.Name != "" {
			opNames[op.ID] = op.Name
		}
	}
	seen := make(map[string]bool, len(raw))
	out := make([]any, 0, len(raw))
	for _, item := range raw {
		o, ok := item.(*Obj)
		if !ok || o == nil {
			continue
		}
		cardAgencyID := strings.TrimSpace(o.Str("agencyId"))
		header := ""
		if s, ok := o.Get("header").(string); ok {
			header = strings.TrimSpace(s)
		}
		desc := ""
		if s, ok := o.Get("description").(string); ok {
			desc = strings.TrimSpace(s)
		}
		if header == "" && desc == "" {
			continue
		}
		lineStrs := make([]string, 0)
		for _, lv := range o.Arr("lines") {
			if s, ok := lv.(string); ok && strings.TrimSpace(s) != "" {
				lineStrs = append(lineStrs, strings.TrimSpace(s))
			}
		}
		affectedLines := ""
		if len(lineStrs) > 12 {
			affectedLines = strings.Join(lineStrs[:12], ", ") + "…"
		} else if len(lineStrs) > 0 {
			affectedLines = strings.Join(lineStrs, ", ")
		}
		stopNames := make([]string, 0)
		for _, sv := range o.Arr("stops") {
			if so, ok := sv.(*Obj); ok && so != nil {
				name := strings.TrimSpace(so.Str("name"))
				if name == "" {
					name = strings.TrimSpace(so.Str("id"))
				}
				if name != "" {
					stopNames = append(stopNames, name)
				}
			}
		}
		affectedStops := ""
		if len(stopNames) > 6 {
			affectedStops = strings.Join(stopNames[:6], ", ") + "…"
		} else if len(stopNames) > 0 {
			affectedStops = strings.Join(stopNames, ", ")
		}

		title := header
		body := desc
		if title == "" {
			// Use first sentence (up to 140 runes) when the feed omits a header.
			title = desc
			idx := strings.IndexAny(title, ".!?\n")
			rc := -1
			if idx >= 0 {
				rc = utf8.RuneCountInString(title[:idx])
			}
			if rc >= 20 && rc <= 140 {
				title = strings.TrimSpace(title[:idx+1])
			} else if r := []rune(title); len(r) > 140 {
				title = strings.TrimSpace(string(r[:139])) + "…"
			}
			if title == body {
				body = ""
			}
		}

		dedupKey := cardAgencyID + "|" + title + "|" + body + "|" + strings.Join(lineStrs, ",")
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true

		agencyLabel := opNames[cardAgencyID]
		if agencyLabel == "" {
			agencyLabel = cardAgencyID
		}
		severity := disruptionSeverity(o.Str("effect"), title, body)
		out = append(out, O(
			"id", o.Str("id"),
			"agencyId", cardAgencyID,
			"title", title,
			"description", body,
			"linesAffected", stringsToAny(lineStrs),
			"affectedLines", affectedLines,
			"affectedCities", agencyLabel,
			"affectedStops", affectedStops,
			"severity", severity,
			"url", o.Get("url"),
			"active", true,
		))
	}
	return out
}

// GET /api/rail/alerts[?agency=<id>][&line=<code>]: active train alerts.
func (s *Server) hRailAlerts(q *xreq, res *xres) error {
	agency, _ := qv(q, "agency").(string)
	line, _ := qv(q, "line").(string)
	alerts := railAlertsJSON(jsTrim(agency), jsTrim(line), nil, time.Now())
	res.json(O("success", true, "count", float64(len(alerts)), "alerts", alerts))
	return nil
}

func normalizeDisruptionCard(item any, defaultAgencyID string) any {
	o, ok := item.(*Obj)
	if !ok || o == nil {
		return item
	}
	needsAgency := strings.TrimSpace(o.Str("agencyId")) == "" && defaultAgencyID != ""
	needsLines := o.Get("linesAffected") == nil
	sev := strings.ToLower(strings.TrimSpace(o.Str("severity")))
	needsSev := sev != "warning" && sev != "info"
	if !needsAgency && !needsLines && !needsSev {
		return o
	}
	c := o.Clone()
	if needsAgency {
		c.Set("agencyId", defaultAgencyID)
	}
	if needsLines {
		c.Set("linesAffected", []any{})
	}
	if needsSev {
		c.Set("severity", disruptionSeverity("", c.Str("title"), c.Str("description")))
	}
	return c
}

func isMataroLineCode(raw string) bool {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "L")
	return len(s) == 1 && s[0] >= '1' && s[0] <= '8'
}

// getLineNotices returns all active Mataró notices (warning and info) that
// explicitly affect lineID, sorted with warnings before info notices.
func (t *MataroTracker) getLineNotices(lineID any) []any {
	all := t.getDisruptionsCtx(t.w.context(), nil)
	cleanID := t.normalizeLineId(lineID)
	if cleanID == "" {
		return all
	}
	warnings := []any{}
	infos := []any{}
	for _, x := range all {
		a, ok := x.(*Obj)
		if !ok || a == nil {
			continue
		}
		la, ok := a.Get("linesAffected").([]any)
		if !ok {
			continue
		}
		matched := false
		for _, l := range la {
			if s, ok := l.(string); ok && s == cleanID {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if a.Get("severity") == "warning" {
			warnings = append(warnings, a)
		} else {
			infos = append(infos, a)
		}
	}
	return append(warnings, infos...)
}

func (s *Server) queryDisruptions(q *xreq) []any {
	agency := strings.ToLower(jsTrim(qvStr(q, "agency")))
	rawLine := jsTrim(qvStr(q, "line"))
	if idx := strings.IndexByte(rawLine, ':'); idx > 0 {
		prefix := strings.ToLower(strings.TrimSpace(rawLine[:idx]))
		suffix := strings.TrimSpace(rawLine[idx+1:])
		if agency == "" {
			agency = prefix
		}
		rawLine = suffix
	}
	if agency == "rodalies" || agency == "renfe" {
		agency = "renfe_rodalies"
	}

	now := time.Now()
	d := []any{}
	includeMataro := agency == "" && (rawLine == "" || isMataroLineCode(rawLine)) || agency == "mataro"
	if includeMataro {
		var lineArg any
		cleanLine := ""
		if rawLine != "" {
			cleanLine = s.w.tracker.normalizeLineId(rawLine)
			lineArg = cleanLine
		}
		if m := s.w.tracker.getDisruptions(lineArg); len(m) > 0 {
			for _, item := range m {
				d = append(d, normalizeDisruptionCard(item, "mataro"))
			}
		}
		for _, item := range calendarNotices(cleanLine, nowMs()) {
			d = append(d, normalizeDisruptionCard(item, "mataro"))
		}
	}

	if agency == "" && rawLine == "" {
		d = append(d, disruptionAlertsFor("", "", now)...)
	} else if agency != "" && agency != "mataro" {
		d = append(d, disruptionAlertsFor(agency, rawLine, now)...)
	} else if agency == "" && rawLine != "" && !isMataroLineCode(rawLine) {
		d = append(d, disruptionAlertsFor("", rawLine, now)...)
	}
	return d
}
