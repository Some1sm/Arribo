package main

// Scheduled GTFS network cutover registry loaded from src/data/gtfs_cutovers.json.
// When an operator announces a network cutover on effectiveDate (Europe/Madrid)
// while its static GTFS calendar end_date is still in the future, Arribo checks
// the imported SQLite routes table for expectedRoutes and retiredRoutes. If
// pre-cutover routes remain (or expected post-cutover routes are missing) on or
// after effectiveDate, the feed is flagged "cutover_stale" in /api/data-health
// and schedule endpoints return cutoverWarning alongside calendarExpired: true.
// The warning self-clears automatically as soon as a post-cutover feed is imported.

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type gtfsCutover struct {
	ID             string            `json:"id"`
	AgencyID       string            `json:"agencyId"`
	EffectiveDate  string            `json:"effectiveDate"` // YYYY-MM-DD (Europe/Madrid)
	ExpectedRoutes []string          `json:"expectedRoutes"`
	RetiredRoutes  []string          `json:"retiredRoutes"`
	ReferenceURL   string            `json:"referenceUrl"`
	FeedLabel      string            `json:"feedLabel"`
	NoticeKey      string            `json:"noticeKey"`
	Notices        map[string]string `json:"notices"`
}

type gtfsCutoverMatch struct {
	Cutover         gtfsCutover
	MissingExpected []string
	PresentRetired  []string
}

var (
	gtfsCutoversOnce     sync.Once
	gtfsCutoverList      []gtfsCutover
	gtfsCutoversMu       sync.RWMutex
	gtfsCutoversOverride *[]gtfsCutover
)

func isValidISODate(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func normalizeRouteCodes(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, r := range in {
		code := strings.ToUpper(strings.TrimSpace(r))
		if code == "" {
			continue
		}
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	return out
}

func readGtfsCutovers(path string) ([]gtfsCutover, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Cutovers []gtfsCutover `json:"cutovers"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	out := make([]gtfsCutover, 0, len(f.Cutovers))
	for _, c := range f.Cutovers {
		c.ID = strings.TrimSpace(c.ID)
		c.AgencyID = strings.TrimSpace(c.AgencyID)
		c.EffectiveDate = strings.TrimSpace(c.EffectiveDate)
		c.ReferenceURL = strings.TrimSpace(c.ReferenceURL)
		c.FeedLabel = strings.TrimSpace(c.FeedLabel)
		c.NoticeKey = strings.TrimSpace(c.NoticeKey)
		c.ExpectedRoutes = normalizeRouteCodes(c.ExpectedRoutes)
		c.RetiredRoutes = normalizeRouteCodes(c.RetiredRoutes)
		if c.AgencyID == "" || !isValidISODate(c.EffectiveDate) || (len(c.ExpectedRoutes) == 0 && len(c.RetiredRoutes) == 0) {
			log.Printf("[GTFS] Skipping invalid cutover %q (agency=%q effectiveDate=%q)", c.ID, c.AgencyID, c.EffectiveDate)
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func gtfsCutovers() []gtfsCutover {
	gtfsCutoversMu.RLock()
	if gtfsCutoversOverride != nil {
		list := *gtfsCutoversOverride
		gtfsCutoversMu.RUnlock()
		return list
	}
	gtfsCutoversMu.RUnlock()

	gtfsCutoversOnce.Do(func() {
		list, err := readGtfsCutovers(filepath.Join(srcDataDir(), "gtfs_cutovers.json"))
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[GTFS] Could not load gtfs_cutovers.json: %v", err)
			}
			return
		}
		gtfsCutoverList = list
	})
	return gtfsCutoverList
}

// evaluateGtfsCutover checks whether agencyID's imported timetable is lagging
// behind an active cutover on or after effectiveDate (in Europe/Madrid).
// Returns nil when no cutover applies or the imported routes already satisfy
// the post-cutover fingerprint (self-clearing).
func evaluateGtfsCutover(ctx context.Context, agencyID string, tt *rtTimetable, now time.Time) *gtfsCutoverMatch {
	if tt == nil || agencyID == "" {
		return nil
	}
	cutovers := gtfsCutovers()
	if len(cutovers) == 0 {
		return nil
	}
	todayISO := now.In(madrid).Format("2006-01-02")
	var routes map[string]struct{}
	routesLoaded := false
	for _, c := range cutovers {
		if c.AgencyID != agencyID || todayISO < c.EffectiveDate {
			continue
		}
		if !routesLoaded {
			routes = tt.routeShortNames(ctx)
			routesLoaded = true
			if ctx != nil && ctx.Err() != nil {
				return nil
			}
		}
		var missingExpected []string
		for _, r := range c.ExpectedRoutes {
			if _, ok := routes[r]; !ok {
				missingExpected = append(missingExpected, r)
			}
		}
		var presentRetired []string
		for _, r := range c.RetiredRoutes {
			if _, ok := routes[r]; ok {
				presentRetired = append(presentRetired, r)
			}
		}
		if len(missingExpected) > 0 || len(presentRetired) > 0 {
			return &gtfsCutoverMatch{
				Cutover:         c,
				MissingExpected: missingExpected,
				PresentRetired:  presentRetired,
			}
		}
	}
	return nil
}

func stringSliceToAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func (m *gtfsCutoverMatch) toWarningObj() *Obj {
	if m == nil {
		return nil
	}
	c := m.Cutover
	var notices any = nil
	if len(c.Notices) > 0 {
		no := O()
		for _, lang := range []string{"ca", "es", "en"} {
			if txt := strings.TrimSpace(c.Notices[lang]); txt != "" {
				no.Set(lang, txt)
			}
		}
		if len(no.Keys()) > 0 {
			notices = no
		}
	}
	var refURL any
	if c.ReferenceURL != "" {
		refURL = c.ReferenceURL
	}
	var feedLabel any
	if c.FeedLabel != "" {
		feedLabel = c.FeedLabel
	}
	noticeKey := c.NoticeKey
	if noticeKey == "" {
		noticeKey = "schedule.cutoverNote"
	}
	return O(
		"id", c.ID,
		"agencyId", c.AgencyID,
		"effectiveDate", c.EffectiveDate,
		"feedLabel", feedLabel,
		"referenceUrl", refURL,
		"noticeKey", noticeKey,
		"notices", notices,
		"expectedRoutes", stringSliceToAny(c.ExpectedRoutes),
		"retiredRoutes", stringSliceToAny(c.RetiredRoutes),
		"missingExpectedRoutes", stringSliceToAny(m.MissingExpected),
		"presentRetiredRoutes", stringSliceToAny(m.PresentRetired),
	)
}
