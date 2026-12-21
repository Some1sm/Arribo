package main

// Live service alerts for Moventis lines from the public JSON endpoint behind
// https://www.moventis.es/ca/informacio-practica/incidencies:
//   GET https://www.moventis.es/es/moventis/ca/incidencias
//
// Polled every 10 minutes while ARRIBO_MOVENTIS=1 and merged into
// railAlertsJSON (/api/rail/alerts and each Moventis line's railAlerts banner).

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	movAlertsPath = "/es/moventis/ca/incidencias"
)

var movAlertsGap = 10 * time.Minute

var (
	movAlertsLive atomic.Pointer[alertSnapshot]
	reMovHTMLTag  = regexp.MustCompile(`<[^>]+>`)
)

// movAllAgencyIDs lists all seven Moventis agencies whose route catalogs are
// inspected when scoping /es/moventis/ca/incidencias alerts by CODE_LINEA and
// TITLE_LINEA.
var movAllAgencyIDs = []string{
	movAgencyID,
	movSarfaAgencyID,
	movCostaAgencyID,
	movLleidaAgencyID,
	movTccAgencyID,
	movSarbusAgencyID,
	movVallesAgencyID,
}

var movTitleStopwords = map[string]bool{
	"de": true, "del": true, "dels": true, "la": true, "les": true,
	"el": true, "els": true, "en": true, "per": true, "por": true,
	"linia": true, "linea": true, "bus": true, "urba": true, "urbana": true,
	"circular": true,
}

func movFoldRune(r rune) rune {
	switch r {
	case 'à', 'á', 'â', 'ä', 'À', 'Á', 'Â', 'Ä':
		return 'a'
	case 'è', 'é', 'ê', 'ë', 'È', 'É', 'Ê', 'Ë':
		return 'e'
	case 'ì', 'í', 'î', 'ï', 'Ì', 'Í', 'Î', 'Ï':
		return 'i'
	case 'ò', 'ó', 'ô', 'ö', 'Ò', 'Ó', 'Ô', 'Ö':
		return 'o'
	case 'ù', 'ú', 'û', 'ü', 'Ù', 'Ú', 'Û', 'Ü':
		return 'u'
	case 'ç', 'Ç':
		return 'c'
	case 'ñ', 'Ñ':
		return 'n'
	}
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

func movNormTitle(s string) string {
	s = strings.ReplaceAll(s, "l·l", "ll")
	s = strings.ReplaceAll(s, "L·L", "ll")
	s = strings.ReplaceAll(s, "L·l", "ll")
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		f := movFoldRune(r)
		if (f >= 'a' && f <= 'z') || (f >= '0' && f <= '9') {
			b.WriteRune(f)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func movTitleTokens(normTitle, normCode string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.Fields(normTitle) {
		if len(tok) < 2 || movTitleStopwords[tok] || (normCode != "" && tok == normCode) {
			continue
		}
		out[tok] = true
	}
	return out
}

func movScoreRouteTitle(alertNorm string, alertToks map[string]bool, normCode, routeName string) int {
	rNorm := movNormTitle(routeName)
	if rNorm == "" {
		return 0
	}
	aTrim := strings.TrimSpace(strings.TrimPrefix(alertNorm, normCode))
	rTrim := strings.TrimSpace(strings.TrimPrefix(rNorm, normCode))
	if aTrim != "" && rTrim != "" {
		if aTrim == rTrim {
			return 1000
		}
		if len(aTrim) >= 4 && len(rTrim) >= 4 && (strings.Contains(aTrim, rTrim) || strings.Contains(rTrim, aTrim)) {
			minLen := len(aTrim)
			if len(rTrim) < minLen {
				minLen = len(rTrim)
			}
			return 500 + minLen
		}
	}
	if len(alertToks) == 0 {
		return 0
	}
	rToks := movTitleTokens(rNorm, normCode)
	if len(rToks) == 0 {
		return 0
	}
	shared := 0
	for tok := range alertToks {
		if rToks[tok] {
			shared++
		}
	}
	if shared == 0 {
		return 0
	}
	denom := len(alertToks)
	if len(rToks) > denom {
		denom = len(rToks)
	}
	return shared*100 + (shared*100)/denom
}

// resolveMovAlertLineAgency resolves a (CODE_LINEA, TITLE_LINEA) pair against
// the registered route catalogs of all seven Moventis agencies. When multiple
// agencies share the normalized line code, TITLE_LINEA is scored against each
// agency's route names; ties or empty titles return ("", true) so the alert
// stays under the parent moventis agency without leaking to city line banners.
func resolveMovAlertLineAgency(code, title string) (string, bool) {
	normCode := ambNormLine(code)
	if normCode == "" {
		return "", false
	}
	type cand struct {
		agencyID string
		names    []string
	}
	var cands []cand
	for _, agID := range movAllAgencyIDs {
		v, ok := rtCatalog.Load(agID)
		if !ok {
			continue
		}
		op, ok := v.(*rtCatalogOp)
		if !ok || op == nil {
			continue
		}
		var names []string
		matched := false
		for _, r := range op.Lines {
			if ambNormLine(r.Code) == normCode || (r.DisplayCode != "" && ambNormLine(r.DisplayCode) == normCode) {
				matched = true
				if n := strings.TrimSpace(r.Name); n != "" {
					names = append(names, n)
				}
			}
		}
		if matched {
			cands = append(cands, cand{agencyID: agID, names: names})
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	if len(cands) == 1 {
		return cands[0].agencyID, false
	}
	alertNorm := movNormTitle(cleanMovAlertText(title))
	if alertNorm == "" {
		return "", true
	}
	alertToks := movTitleTokens(alertNorm, normCode)
	bestAg := ""
	bestScore := 0
	tie := false
	for _, c := range cands {
		score := 0
		for _, name := range c.names {
			if s := movScoreRouteTitle(alertNorm, alertToks, normCode, name); s > score {
				score = s
			}
		}
		if score > bestScore {
			bestScore = score
			bestAg = c.agencyID
			tie = false
		} else if score > 0 && score == bestScore {
			tie = true
		}
	}
	if bestScore == 0 || tie {
		return "", true
	}
	return bestAg, false
}

func cleanMovAlertText(s string) string {
	s = reMovHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func parseMovAlerts(body []byte, now time.Time) ([]railAlert, error) {
	var rows []struct {
		NID        string `json:"nid"`
		Destacada  string `json:"destacada"`
		Title      string `json:"TITLE_INCIDENCIA"`
		Summary    string `json:"RESUMEN_INCIDENCIA"`
		CodeLinea  string `json:"CODE_LINEA"`
		TitleLinea string `json:"TITLE_LINEA"`
		EndDate    string `json:"ENDATE"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	type acc struct {
		nid        string
		header     string
		desc       string
		endUnix    int64
		featured   bool
		lines      map[string]bool
		lineTitles map[string]string
	}
	byNID := map[string]*acc{}
	var order []string
	for _, r := range rows {
		nid := strings.TrimSpace(r.NID)
		if nid == "" {
			continue
		}
		a := byNID[nid]
		if a == nil {
			hdr := cleanMovAlertText(r.Title)
			desc := cleanMovAlertText(r.Summary)
			if hdr == "" && desc == "" {
				continue
			}
			if desc == hdr {
				desc = ""
			}
			var endUnix int64
			if ed := strings.TrimSpace(r.EndDate); ed != "" {
				if t, err := time.ParseInLocation("2006-01-02 15:04:05", ed, madrid); err == nil {
					endUnix = t.Unix()
				}
			}
			a = &acc{
				nid: nid, header: hdr, desc: desc, endUnix: endUnix,
				featured:   strings.TrimSpace(r.Destacada) == "1",
				lines:      map[string]bool{},
				lineTitles: map[string]string{},
			}
			byNID[nid] = a
			order = append(order, nid)
		} else if strings.TrimSpace(r.Destacada) == "1" {
			a.featured = true
		}
		if code := strings.TrimSpace(r.CodeLinea); code != "" {
			a.lines[code] = true
			if tl := cleanMovAlertText(r.TitleLinea); tl != "" && a.lineTitles[code] == "" {
				a.lineTitles[code] = tl
			}
		}
	}

	out := make([]railAlert, 0, len(order))
	for _, nid := range order {
		a := byNID[nid]
		lines := make([]string, 0, len(a.lines))
		resolvedAgencies := map[string]bool{}
		ambiguous := false
		for code := range a.lines {
			lines = append(lines, code)
			ag, amb := resolveMovAlertLineAgency(code, a.lineTitles[code])
			if amb {
				ambiguous = true
			} else if ag != "" {
				resolvedAgencies[ag] = true
			}
		}
		sort.Strings(lines)
		agencyID := movAgencyID
		if !ambiguous && len(resolvedAgencies) == 1 {
			for ag := range resolvedAgencies {
				agencyID = ag
			}
		} else if len(resolvedAgencies) > 1 {
			ambiguous = true
		}
		var periods []TimeRange
		if a.endUnix > 0 {
			periods = []TimeRange{{End: uint64(a.endUnix)}}
		}
		lower := strings.ToLower(a.header + " " + a.desc)
		cause := "OTHER_CAUSE"
		effect := "OTHER_EFFECT"
		if strings.Contains(lower, "obra") || strings.Contains(lower, "tall") || strings.Contains(lower, "corte") {
			cause = "CONSTRUCTION"
			effect = "DETOUR"
		} else if strings.Contains(lower, "desvi") || strings.Contains(lower, "parada") {
			effect = "DETOUR"
		} else if strings.Contains(lower, "vaga") || strings.Contains(lower, "huelga") {
			cause = "STRIKE"
			effect = "REDUCED_SERVICE"
		}
		ra := railAlert{
			ID:          "moventis:" + nid,
			AgencyID:    agencyID,
			Header:      a.header,
			Description: a.desc,
			Featured:    a.featured,
			Ambiguous:   ambiguous,
			Lang:        "ca",
			URL:         movBase + "/ca/node/" + nid,
			Cause:       cause,
			Effect:      effect,
			Lines:       lines,
			Periods:     periods,
		}
		if railAlertActive(&ra, now.Unix()) {
			out = append(out, ra)
		}
	}
	return out, nil
}

// pollMovAlertsDirect performs a direct alerts fetch when movLive is nil,
// applying local exponential backoff with jitter and Retry-After parsing on
// HTTP 429 and 5xx responses and returning the next sleep duration.
func pollMovAlertsDirect(ctx context.Context, guard *upstreamBackoff, client *http.Client, baseURL string, lastErr *string) time.Duration {
	if guard == nil {
		guard = upstreamGuard
	}
	if client == nil {
		client = movHTTP
	}
	if baseURL == "" {
		baseURL = movBase
	}
	backoffKey := "moventis_alerts:" + upstreamHostKey(baseURL)
	if rem := guard.cooldownRemaining(backoffKey); rem > 0 {
		return rem
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+movAlertsPath, nil)
	if err != nil {
		return movAlertsGap
	}
	req.Header.Set("User-Agent", movUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		msg := movErrText(err)
		if lastErr != nil && msg != *lastErr && ctx.Err() == nil {
			log.Printf("[Moventis-Alerts] fetch failed: %s", msg)
			*lastErr = msg
		}
		return movAlertsGap
	}
	defer resp.Body.Close()
	if isRetryableHTTPStatus(resp.StatusCode) {
		wait := guard.recordFailure(backoffKey, resp.StatusCode, resp.Header.Get("Retry-After"), upstreamBackoffConfig{
			Base: movBackoffMin,
			Min:  movBackoffMin / 2,
			Max:  movBackoffMax,
		})
		movLiveBackoff(wait)
		return wait
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return movAlertsGap
	}
	guard.recordSuccess(backoffKey)
	if lastErr != nil {
		movAlertsBody(body, lastErr)
	}
	return movAlertsGap
}

func startMovAlertsPoller(ctx context.Context, wg *sync.WaitGroup) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		var lastErr string
		// poll fetches the alerts endpoint. Once the crawler is up it goes
		// through p.get so the request shares the same polite pacing and
		// backoff as every other Moventis hit (the site rate-limits per IP
		// across endpoints). Before the poller exists (first poll at startup)
		// it falls back to a direct request with local exponential backoff.
		poll := func() time.Duration {
			p := movLive.Load()
			if p != nil {
				var throttled bool
				func() {
					p.mu.Lock()
					defer p.mu.Unlock()
					throttled = time.Now().Before(p.throttledUntil)
				}()
				if throttled {
					return movAlertsGap
				}
				// Long budget on purpose: p.get may wait for the next
				// (adaptive) gap slot before issuing the request.
				reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				defer cancel()
				body, err := p.get(reqCtx, movAlertsPath)
				if err != nil {
					msg := movErrText(err)
					if msg != lastErr && ctx.Err() == nil {
						log.Printf("[Moventis-Alerts] fetch failed: %s", msg)
						lastErr = msg
					}
					return movAlertsGap
				}
				movAlertsBody(body, &lastErr)
				return movAlertsGap
			}
			return pollMovAlertsDirect(ctx, upstreamGuard, movHTTP, movBase, &lastErr)
		}
		safePoll := func() time.Duration {
			wait := movAlertsGap
			recoverRun("Moventis-Alerts", func() {
				wait = poll()
			})
			return wait
		}
		nextWait := safePoll()
		for sleepWithContext(ctx, nextWait) {
			nextWait = safePoll()
		}
	}()
}

// movAlertsBody parses a raw alerts JSON body and publishes it, logging the
// recovery once the previous fetch had failed.
func movAlertsBody(body []byte, lastErr *string) {
	now := time.Now().UTC()
	alerts, err := parseMovAlerts(body, now)
	if err != nil {
		return
	}
	movAlertsLive.Store(newAlertSnapshot(alerts, now, 0, movAlertsMaxAge))
	if *lastErr != "" {
		log.Printf("[Moventis-Alerts] recovered (%d active alerts)", len(alerts))
		*lastErr = ""
	}
}

// movLiveBackoff pushes the live Moventis poller's pacing forward by d, used
// when a raw (pre-poller) request gets a 429.
func movLiveBackoff(d time.Duration) {
	p := movLive.Load()
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	until := time.Now().Add(d)
	if until.After(p.until) {
		p.until = until
	}
	if until.After(p.throttledUntil) {
		p.throttledUntil = until
	}
}

// moventisAlertsFor returns active Moventis alerts formatted identically to
// railAlertsJSON for agencyID ("" = all, or "moventis" / "moventis_*") and
// optional line code.
func moventisAlertsFor(agencyID, line string, now time.Time) []any {
	if agencyID != "" && agencyID != movAgencyID && !strings.HasPrefix(agencyID, "moventis_") {
		return nil
	}
	snap := movAlertsLive.Load()
	if snap == nil || !snap.fresh(now, movAlertsMaxAge) {
		return nil
	}
	fetchedAt := alertFetchedAtISO(snap.FetchedAt)
	wantLine := ambNormLine(line)
	var out []any
	for i := range snap.Alerts {
		a := &snap.Alerts[i]
		if !railAlertActive(a, now.Unix()) {
			continue
		}
		if agencyID != "" && a.AgencyID != agencyID {
			continue
		}
		if a.Ambiguous && (wantLine != "" || (agencyID != "" && agencyID != movAgencyID)) {
			continue
		}
		if wantLine != "" {
			match := false
			for _, l := range a.Lines {
				if ambNormLine(l) == wantLine {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		lines := make([]any, len(a.Lines))
		for j, l := range a.Lines {
			lines[j] = l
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
			"fetchedAt", fetchedAt,
			"lines", lines, "stops", []any{}, "activePeriods", periods,
		))
	}
	sort.SliceStable(out, func(i, j int) bool {
		fi := truthy(out[i].(*Obj).Get("featured"))
		fj := truthy(out[j].(*Obj).Get("featured"))
		return fi && !fj
	})
	return out
}
