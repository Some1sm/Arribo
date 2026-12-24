package main

// The notices on the website of Mataró Bus, read.

import (
	"html"
	"net/url"
	"strconv"
	"strings"
)

type avisoCard struct {
	title   string
	summary string
	url     string
}

func hasHTMLClass(openTag, className string) bool {
	m := reAttrClass.FindStringSubmatch(openTag)
	if m == nil {
		return false
	}
	val := m[1]
	if val == "" {
		val = m[2]
	}
	for _, tok := range strings.Fields(val) {
		if tok == className {
			return true
		}
	}
	return false
}

func extractHref(openTag string) string {
	m := reAttrHref.FindStringSubmatch(openTag)
	if m == nil {
		return ""
	}
	href := m[1]
	if href == "" {
		href = m[2]
	}
	return jsTrim(html.UnescapeString(href))
}

func avisoHTMLToPlain(s string) string {
	plain := reReplaceAll(reBrTag, s, "\n", true)
	plain = reReplaceAll(rePClose, plain, "\n\n", true)
	for _, e := range avisoEntities {
		plain = reReplaceAll(e.re, plain, e.repl, true)
	}
	plain = reAnyTag.ReplaceAllLiteralString(plain, "")
	plain = html.UnescapeString(plain)
	plain = strings.ReplaceAll(plain, "\u00a0", " ")
	return jsTrim(plain)
}

// extractBalancedTagInner returns the inner HTML of every <tagName> element
// matching pred, tracking nested <tagName> / </tagName> depth.
func extractBalancedTagInner(doc, tagName string, pred func(openTag string) bool) []string {
	lower := strings.ToLower(doc)
	openNeedle := "<" + tagName
	closeNeedle := "</" + tagName
	var out []string
	pos := 0
	for pos < len(lower) {
		idx := strings.Index(lower[pos:], openNeedle)
		if idx < 0 {
			break
		}
		start := pos + idx
		afterName := start + len(openNeedle)
		if afterName < len(lower) {
			ch := lower[afterName]
			if ch != '>' && ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' && ch != '/' {
				pos = afterName
				continue
			}
		}
		gt := strings.IndexByte(doc[start:], '>')
		if gt < 0 {
			break
		}
		openEnd := start + gt + 1
		openTag := doc[start:openEnd]
		if pred != nil && !pred(openTag) {
			pos = openEnd
			continue
		}
		depth := 1
		scan := openEnd
		for scan < len(lower) && depth > 0 {
			nextOpen := strings.Index(lower[scan:], openNeedle)
			nextClose := strings.Index(lower[scan:], closeNeedle)
			if nextClose < 0 {
				break
			}
			if nextOpen >= 0 && nextOpen < nextClose {
				cand := scan + nextOpen
				ac := cand + len(openNeedle)
				if ac < len(lower) && (lower[ac] == '>' || lower[ac] == ' ' || lower[ac] == '\t' || lower[ac] == '\n' || lower[ac] == '\r' || lower[ac] == '/') {
					if g2 := strings.IndexByte(doc[cand:], '>'); g2 >= 0 {
						depth++
						scan = cand + g2 + 1
						continue
					}
				}
				scan = ac
				continue
			}
			closeStart := scan + nextClose
			ac := closeStart + len(closeNeedle)
			if ac < len(lower) && (lower[ac] == '>' || lower[ac] == ' ' || lower[ac] == '\t' || lower[ac] == '\n' || lower[ac] == '\r') {
				depth--
				if depth == 0 {
					out = append(out, doc[openEnd:closeStart])
					if g2 := strings.IndexByte(doc[closeStart:], '>'); g2 >= 0 {
						pos = closeStart + g2 + 1
					} else {
						pos = ac
					}
					break
				}
				if g2 := strings.IndexByte(doc[closeStart:], '>'); g2 >= 0 {
					scan = closeStart + g2 + 1
					continue
				}
			}
			scan = ac
		}
		if depth > 0 {
			pos = openEnd
		}
	}
	return out
}

func extractFirstInnerByClass(block, className string) string {
	for _, tag := range []string{"h3", "h2", "h4", "p", "span", "div"} {
		matches := extractBalancedTagInner(block, tag, func(openTag string) bool {
			return hasHTMLClass(openTag, className)
		})
		if len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

func extractLinkHrefByClass(block, className string) string {
	for _, tag := range reAnchorTag.FindAllString(block, -1) {
		if hasHTMLClass(tag, className) {
			if href := extractHref(tag); href != "" {
				return href
			}
		}
	}
	return ""
}

func normalizeAvisoDetailURL(rawHref, baseURL string) string {
	rawHref = jsTrim(rawHref)
	if rawHref == "" {
		return ""
	}
	if baseURL == "" {
		baseURL = avisosURL
	}
	base, err := url.Parse(baseURL)
	if err != nil || base.Hostname() == "" {
		return ""
	}
	ref, err := url.Parse(rawHref)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(ref)
	scheme := strings.ToLower(resolved.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if strings.EqualFold(base.Scheme, "https") && scheme != "https" {
		return ""
	}
	if !strings.EqualFold(resolved.Hostname(), base.Hostname()) {
		return ""
	}
	if strings.HasPrefix(resolved.Path, "/w/") {
		resolved.Path = "/ca" + resolved.Path
		if resolved.RawPath != "" && strings.HasPrefix(resolved.RawPath, "/w/") {
			resolved.RawPath = "/ca" + resolved.RawPath
		}
	}
	return resolved.String()
}

// parseLiferayAvisosList extracts .aviso-card and .aviso-item entries from the
// Liferay portal listing page, rewriting same-host /w/... links to /ca/w/...
// and deduplicating by normalized URL.
func parseLiferayAvisosList(data, baseURL string) []avisoCard {
	var raw []avisoCard

	for _, block := range extractBalancedTagInner(data, "div", func(openTag string) bool {
		return hasHTMLClass(openTag, "aviso-card")
	}) {
		titleHTML := extractFirstInnerByClass(block, "aviso-card__titulo")
		summaryHTML := extractFirstInnerByClass(block, "aviso-card__resumen")
		href := extractLinkHrefByClass(block, "aviso-card__link")
		if href == "" && titleHTML != "" {
			if aTag := reAnchorTag.FindString(titleHTML); aTag != "" {
				href = extractHref(aTag)
			}
		}
		title := avisoHTMLToPlain(titleHTML)
		summary := avisoHTMLToPlain(summaryHTML)
		normURL := normalizeAvisoDetailURL(href, baseURL)
		if title == "" && summary == "" && normURL == "" {
			continue
		}
		raw = append(raw, avisoCard{title: title, summary: summary, url: normURL})
	}

	for _, block := range extractBalancedTagInner(data, "div", func(openTag string) bool {
		return hasHTMLClass(openTag, "aviso-item")
	}) {
		titleHTML := extractFirstInnerByClass(block, "aviso-item__titulo")
		href := extractLinkHrefByClass(block, "aviso-item__link")
		if href == "" {
			if aTag := reAnchorTag.FindString(block); aTag != "" {
				href = extractHref(aTag)
			}
		}
		title := avisoHTMLToPlain(titleHTML)
		normURL := normalizeAvisoDetailURL(href, baseURL)
		if title == "" && normURL == "" {
			continue
		}
		raw = append(raw, avisoCard{title: title, url: normURL})
	}

	if len(raw) == 0 {
		return nil
	}

	seen := map[string]int{}
	out := make([]avisoCard, 0, len(raw))
	for _, c := range raw {
		if c.url != "" {
			if idx, ok := seen[c.url]; ok {
				if out[idx].title == "" && c.title != "" {
					out[idx].title = c.title
				}
				if out[idx].summary == "" && c.summary != "" {
					out[idx].summary = c.summary
				}
				continue
			}
			seen[c.url] = len(out)
		}
		out = append(out, c)
	}
	return out
}

// parseLiferayDetailHTML extracts the notice heading (h2.component-heading) and
// full body (div.component-html) from a Liferay /ca/w/... detail page.
func parseLiferayDetailHTML(data string) (string, string, bool) {
	var title string
	if headings := extractBalancedTagInner(data, "h2", func(openTag string) bool {
		return hasHTMLClass(openTag, "component-heading")
	}); len(headings) > 0 {
		title = avisoHTMLToPlain(headings[0])
	}

	var bodyHTML string
	if editable := extractBalancedTagInner(data, "div", func(openTag string) bool {
		return hasHTMLClass(openTag, "component-html") && reLfrElemHTML.MatchString(openTag)
	}); len(editable) > 0 {
		bodyHTML = editable[0]
	} else if bodies := extractBalancedTagInner(data, "div", func(openTag string) bool {
		return hasHTMLClass(openTag, "component-html")
	}); len(bodies) > 0 {
		bodyHTML = bodies[0]
	}

	plain := avisoHTMLToPlain(bodyHTML)
	if title == "" && plain == "" {
		return "", "", false
	}
	return title, plain, true
}

func buildAvisoNotice(idx int, title, plain, noticeURL string) *Obj {
	if noticeURL == "" {
		noticeURL = avisosURL
	}
	lines := detectAffectedLines(title + "\n" + plain)
	isWarning := reTestI(reIsWarning, title+" "+plain)
	hasExplicit := len(lines) > 0
	validity := parseAvisoValidity(title, plain, nowMs())
	registerNoticeCalendars(title, plain, validity)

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
	return O(
		"id", "aviso_"+strconv.Itoa(idx+1),
		"title", title,
		"description", desc,
		"linesAffected", stringsToAny(lines),
		"affectedLines", affected,
		"agency", "Mataró Bus (Avanza)",
		"severity", severity,
		"isSpecific", hasExplicit,
		"url", noticeURL,
		"expiresAt", validity.expiryISO(),
		"active", !validity.IsExpired,
	)
}

func parseLegacyAvisosHTML(data string) []any {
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

		plain := avisoHTMLToPlain(descHTML)
		avisos = append(avisos, buildAvisoNotice(idx, title, plain, avisosURL))
	}
	return avisos
}

// parseAvisosHTML turns the portal page into notices, preferring Liferay
// .aviso-card/.aviso-item markup and falling back to legacy .tab-pane markup.
func parseAvisosHTML(data string) []any {
	if cards := parseLiferayAvisosList(data, avisosURL); len(cards) > 0 {
		avisos := make([]any, 0, len(cards))
		for idx, c := range cards {
			avisos = append(avisos, buildAvisoNotice(idx, c.title, c.summary, c.url))
		}
		return avisos
	}
	return parseLegacyAvisosHTML(data)
}
