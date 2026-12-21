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
	movAlertsLive atomic.Pointer[[]railAlert]
	reMovHTMLTag  = regexp.MustCompile(`<[^>]+>`)
)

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
		nid      string
		header   string
		desc     string
		endUnix  int64
		featured bool
		lines    map[string]bool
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
			a = &acc{nid: nid, header: hdr, desc: desc, endUnix: endUnix, featured: strings.TrimSpace(r.Destacada) == "1", lines: map[string]bool{}}
			byNID[nid] = a
			order = append(order, nid)
		} else if strings.TrimSpace(r.Destacada) == "1" {
			a.featured = true
		}
		if code := strings.TrimSpace(r.CodeLinea); code != "" {
			a.lines[code] = true
		}
	}

	out := make([]railAlert, 0, len(order))
	for _, nid := range order {
		a := byNID[nid]
		lines := make([]string, 0, len(a.lines))
		for code := range a.lines {
			lines = append(lines, code)
		}
		sort.Strings(lines)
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
			AgencyID:    movAgencyID,
			Header:      a.header,
			Description: a.desc,
			Featured:    a.featured,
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
	return pollMovAlertsDirectOwned(ctx, guard, client, baseURL, lastErr, 0)
}

func pollMovAlertsDirectOwned(ctx context.Context, guard *upstreamBackoff, client *http.Client, baseURL string, lastErr *string, gen uint64) time.Duration {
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
		movAlertsBodyOwned(body, lastErr, gen)
	}
	return movAlertsGap
}

func startMovAlertsPoller(ctx context.Context, wg *sync.WaitGroup) {
	startMovAlertsPollerOwned(ctx, wg, 0)
}

func startMovAlertsPollerOwned(ctx context.Context, wg *sync.WaitGroup, gen uint64) {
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
			if gen != 0 && !movOwner.isOwner(gen) {
				return movAlertsGap
			}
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
				movAlertsBodyOwned(body, &lastErr, gen)
				return movAlertsGap
			}
			return pollMovAlertsDirectOwned(ctx, upstreamGuard, movHTTP, movBase, &lastErr, gen)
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
	movAlertsBodyOwned(body, lastErr, 0)
}

func movAlertsBodyOwned(body []byte, lastErr *string, gen uint64) {
	alerts, err := parseMovAlerts(body, time.Now())
	if err != nil {
		return
	}
	if gen != 0 {
		if !movOwner.ifOwner(gen, func() { movAlertsLive.Store(&alerts) }) {
			return
		}
	} else {
		movAlertsLive.Store(&alerts)
	}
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
	lp := movAlertsLive.Load()
	if lp == nil {
		return nil
	}
	wantLine := ambNormLine(line)
	var out []any
	for i := range *lp {
		a := &(*lp)[i]
		if !railAlertActive(a, now.Unix()) {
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
		ag := a.AgencyID
		if agencyID != "" {
			ag = agencyID
		}
		out = append(out, O(
			"id", a.ID, "agencyId", ag,
			"header", strOrNil(a.Header), "description", strOrNil(a.Description),
			"lang", strOrNil(a.Lang), "url", strOrNil(a.URL),
			"cause", a.Cause, "effect", a.Effect,
			"featured", a.Featured,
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
