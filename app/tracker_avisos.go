package main

// Port of mataroTracker.js lines 79-805: Avanza notices (fetching, validity
// windows, affected lines, season windows) and stop cancellations.

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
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
			registerNoticeCalendars(ao.Get("title"), ao.Get("description"), v)
		}
	}
	t.invalidateLineDetailsCache()
}

// detectAffectedLines returns the lines ('1'..'8') a notice names explicitly.
// It reproduces
//
//	/\b(?:linies|linias|lineas|linia|linea|l)\s*-?\s*([1-8](?:\s*(?:,|\bi\b|\by\b)\s*[1-8])*)(?![0-9])/g
//
// by hand, because Go's regexp has no lookahead.
func detectAffectedLines(text any) []string {
	s := jsLower(stripMarks(strOr(jsStringOrEmpty(text), "")))
	s = reParenGroup.ReplaceAllLiteralString(s, " ")
	found := map[string]bool{}
	pos := 0
	for pos < len(s) {
		start, end, group := matchAffectedAt(s, pos)
		if start < 0 {
			break
		}
		for i := 0; i < len(group); i++ {
			if group[i] >= '1' && group[i] <= '8' {
				found[string(group[i])] = true
			}
		}
		pos = end
		_ = start
	}
	out := make([]string, 0, len(found))
	for d := range found {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

var reParenGroup = regexp.MustCompile(`\([^)]*\)`)

func jsStringOrEmpty(v any) any {
	// String(text || '')
	if !truthy(v) {
		return ""
	}
	return jsString(v)
}

var affectedPrefixes = []string{"linies", "linias", "lineas", "linia", "linea", "l"}

func skipJSWhite(s string, i int) int {
	for i < len(s) {
		r, n := decodeRuneAt(s, i)
		if n == 0 || !isJSWhite(r) {
			break
		}
		i += n
	}
	return i
}

// matchAffectedAt finds the first match starting at or after from.
func matchAffectedAt(s string, from int) (int, int, string) {
	for p := from; p < len(s); p++ {
		if !jsWordBoundary(s, p) {
			continue
		}
		for _, pre := range affectedPrefixes {
			if !strings.HasPrefix(s[p:], pre) {
				continue
			}
			q := skipJSWhite(s, p+len(pre))
			if q < len(s) && s[q] == '-' {
				q = skipJSWhite(s, q+1)
			}
			if q >= len(s) || s[q] < '1' || s[q] > '8' {
				continue
			}
			d := q
			ends := []int{q + 1}
			e := q + 1
			for {
				x := skipJSWhite(s, e)
				ok := false
				if x < len(s) {
					switch {
					case s[x] == ',':
						ok = true
					case (s[x] == 'i' || s[x] == 'y') && jsWordBoundary(s, x) && jsWordBoundary(s, x+1):
						ok = true
					}
				}
				if !ok {
					break
				}
				y := skipJSWhite(s, x+1)
				if y >= len(s) || s[y] < '1' || s[y] > '8' {
					break
				}
				e = y + 1
				ends = append(ends, e)
			}
			for j := len(ends) - 1; j >= 0; j-- {
				end := ends[j]
				if end < len(s) && s[end] >= '0' && s[end] <= '9' {
					continue
				}
				return p, end, s[d:end]
			}
		}
	}
	return -1, -1, ""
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
	return t.fetchAvisosCtx(t.w.context())
}

func (t *MataroTracker) fetchAvisosCtx(ctx context.Context) []any {
	if ctx == nil {
		ctx = t.w.context()
	}
	if t.hasAvisos && float64(nowMs())-t.avisosCacheTime < t.avisosCacheTtlMs {
		return t.avisosCache
	}
	if inf := t.avisosInflight; inf != nil {
		t.w.await(func() {
			select {
			case <-inf.done:
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			return t.avisosList()
		}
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
		result = t.fetchAvisosDirectCtx(ctx)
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

const avisosDetailCacheMaxEntries = 64

type avisoDetailCacheEntry struct {
	title     string
	plain     string
	fetchedAt int64
}

var (
	avisosDetailCacheMu sync.Mutex
	avisosDetailCache   = map[string]avisoDetailCacheEntry{}
)

func resetAvisosDetailCache() {
	avisosDetailCacheMu.Lock()
	avisosDetailCache = map[string]avisoDetailCacheEntry{}
	avisosDetailCacheMu.Unlock()
}

func getCachedAvisoDetail(detailURL string, now int64) (avisoDetailCacheEntry, bool) {
	avisosDetailCacheMu.Lock()
	defer avisosDetailCacheMu.Unlock()
	entry, ok := avisosDetailCache[detailURL]
	if !ok {
		return avisoDetailCacheEntry{}, false
	}
	if now-entry.fetchedAt >= avisosDetailCacheTTL.Milliseconds() {
		delete(avisosDetailCache, detailURL)
		return avisoDetailCacheEntry{}, false
	}
	return entry, true
}

func setCachedAvisoDetail(detailURL, title, plain string, now int64) {
	avisosDetailCacheMu.Lock()
	defer avisosDetailCacheMu.Unlock()
	ttlMs := avisosDetailCacheTTL.Milliseconds()
	for k, v := range avisosDetailCache {
		if now-v.fetchedAt >= ttlMs {
			delete(avisosDetailCache, k)
		}
	}
	if len(avisosDetailCache) >= avisosDetailCacheMaxEntries {
		var oldestKey string
		var oldestTs int64
		first := true
		for k, v := range avisosDetailCache {
			if first || v.fetchedAt < oldestTs {
				oldestKey = k
				oldestTs = v.fetchedAt
				first = false
			}
		}
		if oldestKey != "" {
			delete(avisosDetailCache, oldestKey)
		}
	}
	avisosDetailCache[detailURL] = avisoDetailCacheEntry{
		title:     title,
		plain:     plain,
		fetchedAt: now,
	}
}

var (
	reTabPane      = regexp.MustCompile(`(?i)<div class="tab-pane`)
	reWarningTitle = jsRe(`(?i)<h2 class="warning-title">([\s\S]*?)</h2>`)
	reAnyTag       = regexp.MustCompile(`<[^>]+>`)
	reWarnDetail   = jsRe(`(?i)class="warning-detail"[^>]*>([\s\S]*?)(?:</div>\s*</div>|</div>\s*<button|$)`)
	reH2Block      = jsRe(`(?i)<h2[\s\S]*?</h2>`)
	reBrTag        = jsRe(`(?i)<br\s*/?>`)
	rePClose       = regexp.MustCompile(`(?i)</p>`)
	reIsWarning    = regexp.MustCompile(`(?i)tall|corte|anul|desvi|obres|obras|afectaci`)
	reAttrClass    = regexp.MustCompile(`(?i)\bclass\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reAttrHref     = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reLfrElemHTML  = regexp.MustCompile(`(?i)\bdata-lfr-editable-id\s*=\s*(?:"element-html"|'element-html')`)
	reAnchorTag    = regexp.MustCompile(`(?i)<a\b[^>]*>`)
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

// registerSeasonNotice feeds a seasonal-timetable notice to the season calendar.
func registerSeasonNotice(title, description any, v *AvisoValidity) bool {
	text := jsLower(stripMarks(jsString(title) + " " + jsString(description)))
	isSummer := reSummerWord.MatchString(text)
	isWinter := reWinterWord.MatchString(text)
	if isSummer == isWinter {
		return false
	}
	if v == nil || !v.HasStart || !v.HasExpiry {
		return false
	}
	from := madridDateKey(v.StartsAt)
	to := madridDateKey(v.Expiry)
	if years := reYear20xx.FindAllString(text, -1); years != nil {
		hit := false
		for _, y := range years {
			if y == from[:4] {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	season := "winter"
	if isSummer {
		season = "summer"
	}
	return registerSeasonWindow(from, to, season, jsTrim(jsString(or(title, ""))))
}

var (
	reSummerWord = regexp.MustCompile(`\b(estiu|verano)\b`)
	reWinterWord = regexp.MustCompile(`\b(hivern|invierno)\b`)
	reYear20xx   = regexp.MustCompile(`\b20\d\d\b`)
)

// getDisruptions returns the active notices, or a line's active warnings.
// It marks expired cached notices inactive, as the source does.
func (t *MataroTracker) getDisruptions(lineID any) []any {
	return t.getDisruptionsCtx(t.w.context(), lineID)
}

func (t *MataroTracker) getDisruptionsCtx(ctx context.Context, lineID any) []any {
	return t.avisosFor(t.fetchAvisosCtx(ctx), lineID)
}

var (
	reNormPlaca   = regexp.MustCompile(`\b(?:placa|plaza)\b`)
	reNormAv      = regexp.MustCompile(`\b(?:avinguda|avenida)\b`)
	reNormCarrer  = regexp.MustCompile(`\b(?:carrer|calle)\b`)
	reNormPasseig = regexp.MustCompile(`\b(?:passeig|paseo)\b`)
	reNormPtge    = regexp.MustCompile(`\b(?:passatge|pasaje)\b`)
	reNonAlnum    = regexp.MustCompile(`[^a-z0-9]`)
	reJSWhiteRun  = jsRe(`\s+`)

	reLineBlock  = regexp.MustCompile(`(?i)(?:l[íi]nia|l[ií]nea)` + jsWS + `*([1-8])`)
	reAdrMatch   = regexp.MustCompile(`(?i)(?:adre[cçs]a|direcci[oó]n?)` + jsWS + `*([^\n\r,]+)`)
	reProvStop   = regexp.MustCompile(`(?i)parad(?:a|es)` + jsWS + `+provisional(?:s)?` + jsWS + `*:` + jsWS + `*([^\n\r]+)`)
	reParenNote  = regexp.MustCompile(`\(([^)]+)\)`)
	reParenFirst = regexp.MustCompile(`\([^)]+\)`)
	reCancStops  = regexp.MustCompile(`(?i)parad[ae]s?(?:\(es\))?` + jsWS + `*anul[^:\n\r]*:` + jsWS + `*([^\n\r]+)`)
	reCancSplit  = regexp.MustCompile(`(?i)(?:,` + jsWS + `*|` + jsWS + `+i` + jsWS + `+|` + jsWS + `+y` + jsWS + `+|` + jsWS + `+e` + jsWS + `+|;` + jsWS + `*)`)
)

func cancNormName(v any) string {
	s := ""
	if truthy(v) {
		s = jsString(v)
	}
	s = jsLower(stripMarks(s))
	s = reNormPlaca.ReplaceAllLiteralString(s, "pl")
	s = reNormAv.ReplaceAllLiteralString(s, "av")
	s = reNormCarrer.ReplaceAllLiteralString(s, "c")
	s = reNormPasseig.ReplaceAllLiteralString(s, "pg")
	s = reNormPtge.ReplaceAllLiteralString(s, "ptge")
	s = reNonAlnum.ReplaceAllLiteralString(s, " ")
	s = reJSWhiteRun.ReplaceAllLiteralString(s, " ")
	return jsTrim(s)
}

var cancStopwords = map[string]bool{"de": true, "d": true, "la": true, "les": true, "el": true, "els": true, "i": true, "y": true, "en": true, "a": true, "del": true, "dels": true}

func tokenOverlapRatio(a, b string) float64 {
	set := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, t := range strings.Split(s, " ") {
			if t != "" && !cancStopwords[t] {
				m[t] = true
			}
		}
		return m
	}
	setA, setB := set(a), set(b)
	if len(setA) == 0 || len(setB) == 0 {
		return 0
	}
	common := 0
	for t := range setA {
		if setB[t] {
			common++
		}
	}
	return float64(common) / float64(max(len(setA), len(setB)))
}

// getStopCancellations reads cancelled and provisional stops for a line out of
// the active warnings.
func (t *MataroTracker) getStopCancellations(lineID any, avisos []any, nowAt float64) *Obj {
	lID := reLeadingLInsens.ReplaceAllLiteralString(jsString(lineID), "")
	lineSched := getLineSchedule(lID, "")
	cancellations := []any{}
	provisional := []any{}
	unmatched := []any{}
	result := O("cancellations", cancellations, "provisional", provisional, "unmatchedStops", unmatched)
	if lineSched == nil || lineSched.Directions == nil {
		return result
	}
	if nowAt != nowAt {
		// A date that does not parse makes the calendar lookups throw in the
		// source; no caller passes one.
		return result
	}
	now := int64(nowAt)

	for _, x := range avisos {
		aviso, _ := x.(*Obj)
		if aviso == nil {
			continue
		}
		if aviso.Get("severity") != "warning" || aviso.Get("active") == false {
			continue
		}
		if truthy(aviso.Get("expiresAt")) && newDate(aviso.Get("expiresAt")).Ms < float64(now) {
			continue
		}
		validity := parseAvisoValidity(aviso.Get("title"), aviso.Get("description"), now)
		if validity.IsExpired {
			continue
		}
		if validity.IsFuture || !validity.IsEffectiveNow {
			continue
		}
		desc := jsString(or(aviso.Get("description"), or(aviso.Get("descriptionHtml"), "")))
		blocks := jsSplitRe(reLineBlock, desc, true)
		for i := 1; i < len(blocks); i += 2 {
			if jsTrim(jsString(blocks[i])) != lID {
				continue
			}
			block := ""
			if i+1 < len(blocks) {
				block = jsString(or(blocks[i+1], ""))
			}

			var matchedDirKeys []string
			if adr := reFind(reAdrMatch, block, true); adr != nil && adr.g(1) != "" {
				targetDest := cancNormName(adr.g(1))
				for _, dk := range lineSched.DirKeys {
					dir := lineSched.Directions[dk]
					termName := ""
					if len(dir.Stops) > 0 {
						termName = cancNormName(dir.Stops[len(dir.Stops)-1].Name)
					}
					dirName := cancNormName(dir.DirectionName)
					if strings.Contains(termName, targetDest) || strings.Contains(targetDest, termName) ||
						strings.HasSuffix(dirName, targetDest) || strings.Contains(dirName, targetDest) ||
						tokenOverlapRatio(termName, targetDest) >= 0.5 {
						matchedDirKeys = append(matchedDirKeys, dk)
					}
				}
				if len(matchedDirKeys) == 0 {
					matchedDirKeys = append([]string(nil), lineSched.DirKeys...)
					unmatched = append(unmatched, O(
						"noticeId", aviso.Get("id"),
						"address", adr.g(1),
						"reason", `Direction address "`+adr.g(1)+`" did not match any direction of Line `+lID+`; scoped to all directions.`,
					))
				}
			} else {
				matchedDirKeys = append([]string(nil), lineSched.DirKeys...)
			}

			for _, pm := range reFindAll(reProvStop, block, true) {
				fullProv := jsTrim(pm.g(1))
				note := ""
				if nm := reParenNote.FindStringSubmatch(fullProv); nm != nil {
					note = jsTrim(nm[1])
				}
				name := jsTrim(reReplaceFirst(reParenFirst, fullProv, "", false))
				provisional = append(provisional, O(
					"provisional", true,
					"name", name,
					"note", note,
					"lineId", lID,
					"noticeId", aviso.Get("id"),
					"title", aviso.Get("title"),
				))
			}

			if cm := reFind(reCancStops, block, true); cm != nil && cm.g(1) != "" {
				var rawNames []string
				for _, s := range jsSplitStrings(reCancSplit, cm.g(1), true) {
					if s = jsTrim(s); s != "" {
						rawNames = append(rawNames, s)
					}
				}
				for _, rawName := range rawNames {
					normTarget := cancNormName(rawName)
					matchedAny := false
					for _, dk := range matchedDirKeys {
						stops := lineSched.Directions[dk].Stops
						var found *SchedStop
						for _, s := range stops {
							if cancNormName(s.Name) == normTarget {
								found = s
								break
							}
						}
						if found == nil {
							for _, s := range stops {
								sn := cancNormName(s.Name)
								if strings.Contains(sn, normTarget) || strings.Contains(normTarget, sn) {
									found = s
									break
								}
							}
						}
						if found == nil {
							for _, s := range stops {
								if tokenOverlapRatio(cancNormName(s.Name), normTarget) >= 0.6 {
									found = s
									break
								}
							}
						}
						if found != nil {
							matchedAny = true
							cancellations = append(cancellations, O(
								"stopId", found.ID,
								"dirKey", dk,
								"noticeId", aviso.Get("id"),
								"title", aviso.Get("title"),
								"from", validity.startISO(),
								"to", validity.expiryISO(),
							))
						}
					}
					if !matchedAny {
						unmatched = append(unmatched, O(
							"noticeId", aviso.Get("id"),
							"name", rawName,
							"lineId", lID,
							"reason", `Stop "`+rawName+`" not found on Line `+lID,
						))
					}
				}
			}
		}
	}
	result.Set("cancellations", cancellations)
	result.Set("provisional", provisional)
	result.Set("unmatchedStops", unmatched)
	return result
}

var reLeadingLInsens = regexp.MustCompile(`^[lL]`)

// getCancelledStopsForLine maps cancelled stop id -> notice title.
func (t *MataroTracker) getCancelledStopsForLine(lineID any, avisos []any, nowAt float64, direction any) *JSMap {
	data := t.getStopCancellations(lineID, avisos, nowAt)
	cancelled := newJSMap()
	lID := reLeadingLInsens.ReplaceAllLiteralString(jsString(lineID), "")
	lineSched := getLineSchedule(lID, "")
	targetDirKey := ""
	if !isNullish(direction) {
		targetDirKey = resolveDirectionKey(lineSched, jsString(direction))
	}
	for _, x := range data.Arr("cancellations") {
		c := x.(*Obj)
		if targetDirKey != "" && c.Str("dirKey") != targetDirKey {
			continue
		}
		cancelled.Set(c.Str("stopId"), c.Get("title"))
	}
	return cancelled
}
