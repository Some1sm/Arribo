package main

// Avanza service notice cache sync, RPC/HTTP fetching, HTML parsing,
// and service calendar reporting.

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var gridLabel = map[string]string{
	"saturday": "horari de dissabtes",
	"sunday":   "horari de diumenges i festius",
}

func (t *MataroTracker) setAvisosRpcBackend(backend func() (*Obj, error)) {
	t.avisosRpcBackend = backend
}

func (t *MataroTracker) setAvisosCache(avisos []any, ts float64) {
	t.avisosCache = avisos
	t.hasAvisos = true
	t.avisosGen++
	t.avisosCacheTime = ts
}

// syncAvisos installs the list the worker world published.
func (t *MataroTracker) syncAvisos(avisos any, timestamp float64) {
	cloned := deepClone(avisos)
	if list, ok := cloned.([]any); ok {
		t.setAvisosCache(list, timestamp)
	} else if isNullish(cloned) {
		// A missing list leaves the cache falsy, so the next read refreshes.
		t.setAvisosCache(nil, timestamp)
		t.hasAvisos = false
	} else {
		// Only arrays are ever sent; anything else reads as an empty list.
		t.setAvisosCache([]any{}, timestamp)
	}
	if list, ok := avisos.([]any); ok {
		for _, a := range list {
			ao, _ := a.(*Obj)
			if ao == nil {
				continue
			}
			v := parseAvisoValidity(ao.Get("title"), ao.Get("description"), nowMs())
			registerSeasonNotice(ao.Get("title"), ao.Get("description"), v)
		}
	}
	t.invalidateLineDetailsCache()
}

// getServiceCalendarInfo states which timetable the boards are using.
func (t *MataroTracker) getServiceCalendarInfo(ms int64) *Obj {
	c := getDateComponents(ms)
	dayType := resolveDayType(ms).DayType
	holiday := holidayInfo(ms)
	season := resolveSeason(ms)

	var name string
	if getServiceOverride(ms) != "" {
		name = "Horari especial"
	} else if holiday != nil {
		if truthy(holiday.Get("name")) {
			name = "Festiu (" + jsString(holiday.Get("name")) + ")"
		} else {
			name = "Festiu"
		}
	} else if c.IsSunday {
		name = "Diumenge"
	} else if c.IsSaturday {
		name = "Dissabte"
	} else {
		name = "Feiner"
	}

	var grid string
	if dayType == "weekday" {
		if season.Season == "summer" {
			grid = "horari d'estiu"
		} else {
			grid = "horari d'hivern"
		}
	} else if g, ok := gridLabel[dayType]; ok {
		grid = g
	} else {
		grid = "undefined"
	}
	known := ""
	if !season.Known {
		known = " (no verificat)"
	}
	return O(
		"serviceId", dayType,
		"dayType", dayType,
		"season", season.Season,
		"seasonKnown", season.Known,
		"name", name,
		"isWeekend", c.IsWeekend,
		"isHoliday", holiday != nil,
		"calendarTag", name+" · "+grid+known,
		"dateFormatted", pad2(c.Day)+"/"+pad2(c.Month)+"/"+strconv.Itoa(c.Year),
	)
}

// avisosList returns this.avisosCache || [].
func (t *MataroTracker) avisosList() []any {
	if t.hasAvisos {
		return t.avisosCache
	}
	return []any{}
}

// fetchAvisos returns the cached notices, refreshing them when stale. The
// caller holds the world lock; it is released while the network or the RPC
// is in flight.
func (t *MataroTracker) fetchAvisos() []any {
	if t.hasAvisos && float64(nowMs())-t.avisosCacheTime < t.avisosCacheTtlMs {
		return t.avisosCache
	}
	if inf := t.avisosInflight; inf != nil {
		t.w.await(func() { <-inf.done })
		v, _ := inf.val.([]any)
		return v
	}
	inf := &inflight{done: make(chan struct{})}
	t.avisosInflight = inf
	defer func() {
		if t.avisosInflight == inf {
			t.avisosInflight = nil
		}
		close(inf.done)
	}()
	var result []any
	if t.avisosRpcBackend == nil {
		result = t.fetchAvisosDirect()
	} else {
		previousGen := t.avisosGen
		var res *Obj
		var err error
		backend := t.avisosRpcBackend
		t.w.await(func() { res, err = backend() })
		if err == nil && res != nil && t.avisosGen == previousGen {
			t.syncAvisos(res.Get("avisos"), res.Num("timestamp"))
		}
		result = t.avisosList()
	}
	inf.val = result
	return result
}

var (
	avisosURL        = "https://mataro.avanzagrupo.com/ca/avisos"
	avisosHTTPClient *http.Client
)

var (
	reTabPane      = regexp.MustCompile(`(?i)<div class="tab-pane`)
	reWarningTitle = jsRe(`(?i)<h2 class="warning-title">([\s\S]*?)</h2>`)
	reAnyTag       = regexp.MustCompile(`<[^>]+>`)
	reWarnDetail   = jsRe(`(?i)class="warning-detail"[^>]*>([\s\S]*?)(?:</div>\s*</div>|</div>\s*<button|$)`)
	reH2Block      = jsRe(`(?i)<h2[\s\S]*?</h2>`)
	reBrTag        = jsRe(`(?i)<br\s*/?>`)
	rePClose       = regexp.MustCompile(`(?i)</p>`)
	reIsWarning    = regexp.MustCompile(`(?i)tall|corte|anul|desvi|obres|obras|afectaci`)
	avisoEntities  = []struct {
		re   *regexp.Regexp
		repl string
	}{
		{regexp.MustCompile(`(?i)&nbsp;`), " "},
		{regexp.MustCompile(`(?i)&ccedil;`), "ç"},
		{regexp.MustCompile(`(?i)&eacute;`), "é"},
		{regexp.MustCompile(`(?i)&egrave;`), "è"},
		{regexp.MustCompile(`(?i)&agrave;`), "à"},
		{regexp.MustCompile(`(?i)&iacute;`), "í"},
		{regexp.MustCompile(`(?i)&oacute;`), "ó"},
		{regexp.MustCompile(`(?i)&ograve;`), "ò"},
		{regexp.MustCompile(`(?i)&uacute;`), "ú"},
		{regexp.MustCompile(`(?i)&middot;`), "·"},
	}
)

// parseAvisosHTML turns the portal page into notices.
func parseAvisosHTML(data string) []any {
	avisos := []any{}
	panes := jsSplitStrings(reTabPane, data, true)
	if len(panes) > 0 {
		panes = panes[1:]
	}
	for idx, pane := range panes {
		tm := reFind(reWarningTitle, pane, true)
		if tm == nil {
			continue
		}
		title := jsTrim(reAnyTag.ReplaceAllLiteralString(tm.g(1), ""))

		var descHTML string
		if dm := reFind(reWarnDetail, pane, true); dm != nil {
			descHTML = jsTrim(dm.g(1))
		} else {
			descHTML = jsTrim(reReplaceFirst(reH2Block, pane, "", true))
		}

		plain := reReplaceAll(reBrTag, descHTML, "\n", true)
		plain = reReplaceAll(rePClose, plain, "\n\n", true)
		for _, e := range avisoEntities {
			plain = reReplaceAll(e.re, plain, e.repl, true)
		}
		plain = jsTrim(reAnyTag.ReplaceAllLiteralString(plain, ""))

		lines := detectAffectedLines(title + "\n" + plain)
		isWarning := reTestI(reIsWarning, title+" "+plain)
		hasExplicit := len(lines) > 0
		validity := parseAvisoValidity(title, plain, nowMs())
		registerSeasonNotice(title, plain, validity)

		affected := any("Informació General")
		if hasExplicit {
			parts := make([]string, len(lines))
			for i, l := range lines {
				parts[i] = "L" + l
			}
			affected = strings.Join(parts, ", ")
		}
		desc := plain
		if desc == "" {
			desc = title
		}
		severity := "info"
		if isWarning {
			severity = "warning"
		}
		avisos = append(avisos, O(
			"id", "aviso_"+strconv.Itoa(idx+1),
			"title", title,
			"description", desc,
			"linesAffected", stringsToAny(lines),
			"affectedLines", affected,
			"agency", "Mataró Bus (Avanza)",
			"severity", severity,
			"isSpecific", hasExplicit,
			"url", avisosURL,
			"expiresAt", validity.expiryISO(),
			"active", !validity.IsExpired,
		))
	}
	return avisos
}

// fetchAvisosDirect is _fetchAvisos: the portal, then the bundled fallback.
func (t *MataroTracker) fetchAvisosDirect() []any {
	now := float64(nowMs())
	if t.hasAvisos && now-t.avisosCacheTime < t.avisosCacheTtlMs {
		return t.avisosCache
	}

	var online []any
	t.w.await(func() { online = fetchAvisosOnline() })
	if len(online) > 0 {
		t.setAvisosCache(online, now)
		return online
	}

	p := filepath.Join(appRoot, "data", "cities", "mataro", "mataro_avisos.json")
	if b, err := os.ReadFile(p); err == nil {
		raw, err := parseJSON(b)
		if err == nil {
			ro, _ := raw.(*Obj)
			if msgs, ok := ro.Get("message").([]any); ok {
				fallback := make([]any, 0, len(msgs))
				for _, m := range msgs {
					a, _ := m.(*Obj)
					title := or(a.Get("title_ca"), or(a.Get("title_es"), "Avís Mataró Bus"))
					desc := or(a.Get("text_ca"), or(a.Get("text_es"), ""))
					validity := parseAvisoValidity(title, desc, nowMs())
					registerSeasonNotice(title, desc, validity)
					fallback = append(fallback, O(
						"id", jsString(a.Get("id")),
						"title", title,
						"description", desc,
						"agency", "Mataró Bus (Avanza)",
						"linesAffected", mataroAgency.lineIDsAny(),
						"affectedLines", "Totes les línies",
						"severity", "info",
						"url", avisosURL,
						"expiresAt", validity.expiryISO(),
						"active", !validity.IsExpired,
					))
				}
				t.setAvisosCache(fallback, now)
				return fallback
			}
		}
	}
	return t.avisosList()
}

// fetchAvisosOnline downloads and parses the portal page; nil on any failure.
func fetchAvisosOnline() []any {
	const backoffKey = "avisos:mataro.avanzagrupo.com"
	if upstreamGuard.inCooldown(backoffKey) {
		return nil
	}
	client := avisosHTTPClient
	if client == nil {
		client = nodeRequestClient("mataro.avanzagrupo.com", srcDataDir(), 6000*time.Millisecond)
	}
	req, err := http.NewRequest("GET", avisosURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Cookie", "GUEST_LANGUAGE_ID=ca_ES")
	resp, err := client.Do(req)
	if err != nil {
		// A timeout is req.destroy() in Node, which still emits "socket hang up".
		log.Printf("[MataroTracker] Avisos fetch failed — %s", describeChainFailure(err))
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 30 * time.Second,
			Min:  15 * time.Second,
			Max:  10 * time.Minute,
		})
		log.Printf("[MataroTracker] Avisos fetch HTTP %d", resp.StatusCode)
		return nil
	}
	upstreamGuard.recordSuccess(backoffKey)
	data, err := readBoundedBody(resp.Body, defaultMaxBodyBytes)
	if err != nil {
		msg := err.Error()
		var ne interface{ Timeout() bool }
		if errors.As(err, &ne) && ne.Timeout() {
			msg = "aborted" // the response stream after req.destroy()
		}
		log.Printf("[MataroTracker] Avisos fetch failed — %s", msg)
		return nil
	}
	return parseAvisosHTML(data)
}
