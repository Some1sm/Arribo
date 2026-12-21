package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	avisosURL              = "https://mataro.avanzagrupo.com/ca/avisos"
	avisosHTTPClient       *http.Client
	avisosMaxDetailFetches = 15
	avisosDetailCacheTTL   = 5 * time.Minute
	avisosTotalTimeout     = 25 * time.Second
	avisosDetailTimeout    = 6 * time.Second
)

// fetchAvisosDirect is _fetchAvisos: the portal, then the bundled fallback.
func (t *MataroTracker) fetchAvisosDirect() []any {
	return t.fetchAvisosDirectCtx(t.w.context())
}

func (t *MataroTracker) fetchAvisosDirectCtx(ctx context.Context) []any {
	if ctx == nil {
		ctx = t.w.context()
	}
	now := float64(nowMs())
	if t.hasAvisos && now-t.avisosCacheTime < t.avisosCacheTtlMs {
		return t.avisosCache
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return t.avisosList()
	}

	var online []any
	t.w.await(func() { online = fetchAvisosOnlineCtx(ctx) })
	if errors.Is(ctx.Err(), context.Canceled) {
		return t.avisosList()
	}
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
					registerNoticeCalendars(title, desc, validity)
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

func newAvisosRequest(rawURL string) (*http.Request, error) {
	return newAvisosRequestCtx(context.Background(), rawURL)
}

func newAvisosRequestCtx(ctx context.Context, rawURL string) (*http.Request, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Cookie", "GUEST_LANGUAGE_ID=ca_ES")
	return req, nil
}

// fetchAvisoDetailPage fetches a single Liferay detail page, following at most
// one same-host 301/302 redirect while rejecting cross-host redirects.
func fetchAvisoDetailPage(client *http.Client, detailURL string) (string, string, bool, error) {
	return fetchAvisoDetailPageCtx(context.Background(), client, detailURL)
}

func fetchAvisoDetailPageCtx(parent context.Context, client *http.Client, detailURL string) (string, string, bool, error) {
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return "", "", false, err
	}
	ctx := parent
	var cancel context.CancelFunc
	if avisosDetailTimeout > 0 {
		ctx, cancel = context.WithTimeout(parent, avisosDetailTimeout)
		defer cancel()
	}
	curURL, err := url.Parse(detailURL)
	if err != nil {
		return "", "", false, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", "", false, err
		}
		req, err := newAvisosRequestCtx(ctx, curURL.String())
		if err != nil {
			return "", "", false, err
		}
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
				return "", "", false, context.Canceled
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", "", false, context.DeadlineExceeded
			}
			return "", "", false, errors.New(describeChainFailure(err))
		}
		if (resp.StatusCode == http.StatusMovedPermanently || resp.StatusCode == http.StatusFound) && attempt == 0 {
			loc := resp.Header.Get("Location")
			_ = resp.Body.Close()
			if loc == "" {
				return "", "", false, fmt.Errorf("HTTP %d without Location", resp.StatusCode)
			}
			ref, err := url.Parse(loc)
			if err != nil {
				return "", "", false, err
			}
			nextURL := curURL.ResolveReference(ref)
			scheme := strings.ToLower(nextURL.Scheme)
			if (scheme != "http" && scheme != "https") ||
				(strings.EqualFold(curURL.Scheme, "https") && scheme != "https") ||
				!strings.EqualFold(nextURL.Hostname(), curURL.Hostname()) {
				return "", "", false, errors.New("refused cross-host or invalid redirect")
			}
			curURL = nextURL
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return "", "", false, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		body, err := readBoundedBody(resp.Body, defaultMaxBodyBytes)
		_ = resp.Body.Close()
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
				return "", "", false, context.Canceled
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", "", false, context.DeadlineExceeded
			}
			return "", "", false, err
		}
		title, plain, ok := parseLiferayDetailHTML(body)
		return title, plain, ok, nil
	}
	return "", "", false, errors.New("too many redirects")
}

// fetchAvisosOnline downloads and parses the portal page; nil on any failure.
func fetchAvisosOnline() []any {
	return fetchAvisosOnlineCtx(context.Background())
}

// fetchAvisosOnlineCtx downloads and parses the portal page and its detail
// pages under an explicit total wall-clock budget derived from parent.
func fetchAvisosOnlineCtx(parent context.Context) []any {
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return nil
	}
	const backoffKey = "avisos:mataro.avanzagrupo.com"
	if upstreamGuard.inCooldown(backoffKey) {
		return nil
	}
	ctx := parent
	var cancel context.CancelFunc
	if avisosTotalTimeout > 0 {
		ctx, cancel = context.WithTimeout(parent, avisosTotalTimeout)
		defer cancel()
	}
	client := avisosHTTPClient
	if client == nil {
		client = nodeRequestClient("mataro.avanzagrupo.com", srcDataDir(), 6000*time.Millisecond)
	}
	req, err := newAvisosRequestCtx(ctx, avisosURL)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
			return nil
		}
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
		if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
			return nil
		}
		msg := err.Error()
		var ne interface{ Timeout() bool }
		if errors.As(err, &ne) && ne.Timeout() {
			msg = "aborted" // the response stream after req.destroy()
		}
		log.Printf("[MataroTracker] Avisos fetch failed — %s", msg)
		return nil
	}

	if cards := parseLiferayAvisosList(data, avisosURL); len(cards) > 0 {
		now := nowMs()
		fetches := 0
		avisos := make([]any, 0, len(cards))
		for idx, c := range cards {
			if err := ctx.Err(); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
					return nil
				}
				break
			}
			title := c.title
			plain := c.summary
			noticeURL := c.url
			if noticeURL == "" {
				noticeURL = avisosURL
			}
			if c.url != "" {
				if cached, ok := getCachedAvisoDetail(c.url, now); ok {
					if cached.title != "" {
						title = cached.title
					}
					if cached.plain != "" {
						plain = cached.plain
					}
				} else if fetches < avisosMaxDetailFetches {
					if err := ctx.Err(); err != nil {
						if errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
							return nil
						}
						break
					}
					fetches++
					dTitle, dPlain, ok, dErr := fetchAvisoDetailPageCtx(ctx, client, c.url)
					if dErr != nil {
						if errors.Is(dErr, context.Canceled) || errors.Is(parent.Err(), context.Canceled) {
							return nil
						}
						log.Printf("[MataroTracker] Avisos detail fetch failed (url=%s) — %s", c.url, dErr.Error())
						if ctx.Err() != nil {
							avisos = append(avisos, buildAvisoNotice(idx, title, plain, noticeURL))
							break
						}
					} else if ok {
						setCachedAvisoDetail(c.url, dTitle, dPlain, now)
						if dTitle != "" {
							title = dTitle
						}
						if dPlain != "" {
							plain = dPlain
						}
					}
				}
			}
			avisos = append(avisos, buildAvisoNotice(idx, title, plain, noticeURL))
		}
		return avisos
	}

	parsed := parseLegacyAvisosHTML(data)
	if len(parsed) == 0 && len(strings.TrimSpace(data)) > 0 {
		log.Printf("[MataroTracker] Avisos parse-zero warning: HTTP 200 (%d bytes) yielded 0 notices (url=%s)", len(data), avisosURL)
	}
	return parsed
}
