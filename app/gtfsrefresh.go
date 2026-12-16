package main

// Keeps each GTFS-RT operator's imported timetable fresh (phase 2, slice 3b
// of docs/catalonia-review/REPORT.md): download the operator's static GTFS
// zip and run the gtfs-import code on it into <gtfsDir>/<agency_id>.db, at
// start-up when the file is missing or stale and then whenever it gets
// stale again. Runs only with the pollers (ARRIBO_GTFSRT=1), one import at
// a time to keep the memory peak to one feed.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	gtfsStaleAfter         = 20 * time.Hour // re-import a timetable older than this
	gtfsCheckEvery         = time.Hour      // how often staleness is checked
	gtfsMaxZipBytes        = 128 << 20
	gtfsDownloadTime       = 5 * time.Minute
	gtfsResponseHeaderTime = 60 * time.Second
	gtfsMaxRedirects       = 10
)

var gtfsDownloadTransport = newGTFSDownloadTransport()

func newGTFSDownloadTransport() *http.Transport {
	tr := newTransport(nil)
	tr.ResponseHeaderTimeout = gtfsResponseHeaderTime
	return tr
}

func gtfsEffectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func gtfsSameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	schemeA := strings.ToLower(a.Scheme)
	schemeB := strings.ToLower(b.Scheme)
	if schemeA != schemeB {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return gtfsEffectivePort(schemeA, a.Port()) == gtfsEffectivePort(schemeB, b.Port())
}

// gtfsCheckRedirect enforces a 10-redirect cap, allows only http/https
// targets, blocks HTTPS-to-HTTP downgrades, and strips caller-supplied and
// credential headers whenever a redirect changes scheme or host/port from the
// initial request.
func gtfsCheckRedirect(headers map[string]string) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= gtfsMaxRedirects {
			return fmt.Errorf("stopped after %d redirects", gtfsMaxRedirects)
		}
		if req == nil || req.URL == nil {
			return errors.New("invalid redirect target")
		}
		scheme := strings.ToLower(req.URL.Scheme)
		if scheme != "http" && scheme != "https" {
			return errors.New("unsupported redirect scheme")
		}
		if len(via) == 0 {
			return nil
		}
		prev := via[len(via)-1]
		if prev != nil && prev.URL != nil && strings.EqualFold(prev.URL.Scheme, "https") && scheme != "https" {
			return errors.New("refused redirect downgrade from https")
		}
		initial := via[0]
		if initial == nil || !gtfsSameOrigin(req.URL, initial.URL) {
			for k := range headers {
				req.Header.Del(k)
			}
			for _, h := range []string{
				"ApiKey",
				"X-Api-Key",
				"Authorization",
				"Proxy-Authorization",
				"Cookie",
				"Cookie2",
				"Www-Authenticate",
			} {
				req.Header.Del(h)
			}
		}
		return nil
	}
}

// gtfsDir is where imported timetables live: ARRIBO_GTFS_DIR, else
// <DATA_DIR>/gtfs (DATA_DIR defaults as for the history database).
func gtfsDir() string {
	if d := os.Getenv("ARRIBO_GTFS_DIR"); d != "" {
		return d
	}
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "gtfs")
}

func gtfsTimetablePath(agencyID string) string {
	return filepath.Join(gtfsDir(), agencyID+".db")
}

// gtfsStale reports whether the timetable is missing or older than maxAge.
func gtfsStale(path string, maxAge time.Duration) bool {
	fi, err := os.Stat(path)
	return err != nil || time.Since(fi.ModTime()) > maxAge
}

// downloadFile streams url into path (via path.tmp and a rename), at most
// gtfsMaxZipBytes. Errors never include the URL or headers.
func downloadFile(ctx context.Context, url, path string) error {
	return downloadFileHeaders(ctx, url, path, nil)
}

func downloadFileHeaders(ctx context.Context, url, path string, headers map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, gtfsDownloadTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.New("bad request")
	}
	req.Header.Set("User-Agent", "arribo-gtfs/1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Transport:     gtfsDownloadTransport,
		CheckRedirect: gtfsCheckRedirect(headers),
	}
	res, err := client.Do(req)
	if err != nil {
		return errors.New(nodeErrMessage(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, gtfsMaxZipBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > gtfsMaxZipBytes {
		err = errors.New("zip too large")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// refreshTimetable downloads and imports one operator's static GTFS.
func refreshTimetable(ctx context.Context, src rtSource) error {
	return refreshTimetableWithZip(ctx, src, "")
}

func refreshTimetableWithZip(ctx context.Context, src rtSource, sharedZip string) error {
	if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
		return err
	}
	var bbox *bboxFilter
	if src.staticBBox != "" {
		b, err := parseBBox(src.staticBBox)
		if err != nil {
			return err
		}
		bbox = b
	}
	db := gtfsTimetablePath(src.AgencyID)
	zipPath := sharedZip
	if zipPath == "" {
		zipPath = db + ".zip"
		defer os.Remove(zipPath)
		if err := downloadFileHeaders(ctx, src.staticURL, zipPath, src.staticHeaders); err != nil {
			return fmt.Errorf("download: %w", err)
		}
	}
	return importGTFSContext(ctx, src.AgencyID, zipPath, db, bbox, src.staticBBox, src.staticRouteFilter)
}

// runTimetableRefresher imports stale timetables now and keeps checking
// until ctx ends. Sources sharing the same staticURL (e.g. NAP 2059 for
// tus_sabadell, rubibus, and atm_urban) download the zip once per pass.
func runTimetableRefresher(ctx context.Context, srcs []rtSource) {
	check := func() {
		var due []rtSource
		urlCounts := map[string]int{}
		for _, src := range srcs {
			if src.staticURL == "" || ctx.Err() != nil {
				continue
			}
			p := gtfsTimetablePath(src.AgencyID)
			if !gtfsStale(p, gtfsStaleAfter) && gtfsImportCurrent(p, src.staticBBox, src.staticRouteFilter) {
				continue
			}
			due = append(due, src)
			urlCounts[src.staticURL]++
		}
		sharedZips := map[string]string{}
		defer func() {
			for _, zp := range sharedZips {
				_ = os.Remove(zp)
			}
		}()
		for _, src := range due {
			if ctx.Err() != nil {
				return
			}
			start := time.Now()
			zipPath := ""
			if urlCounts[src.staticURL] > 1 {
				if existing, ok := sharedZips[src.staticURL]; ok {
					zipPath = existing
				} else {
					if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
						log.Printf("[GTFS] %s: timetable refresh failed: %v", src.AgencyID, err)
						continue
					}
					zp := gtfsTimetablePath(src.AgencyID) + ".shared.zip"
					if err := downloadFileHeaders(ctx, src.staticURL, zp, src.staticHeaders); err != nil {
						log.Printf("[GTFS] %s: timetable refresh failed: download: %v", src.AgencyID, err)
						continue
					}
					sharedZips[src.staticURL] = zp
					zipPath = zp
				}
			}
			if err := refreshTimetableWithZip(ctx, src, zipPath); err != nil {
				log.Printf("[GTFS] %s: timetable refresh failed: %v", src.AgencyID, err)
				continue
			}
			log.Printf("[GTFS] %s: timetable imported in %v", src.AgencyID, time.Since(start).Round(time.Millisecond))
		}
	}
	check()
	t := time.NewTicker(gtfsCheckEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

type gtfsFeedMetaCacheEntry struct {
	modTime         time.Time
	calendarEndDate string
}

var (
	gtfsFeedMetaMu    sync.Mutex
	gtfsFeedMetaCache = map[string]gtfsFeedMetaCacheEntry{}
)

// readCachedGTFSCalendarEndDate returns the cached YYYYMMDD calendar_end_date
// (falling back to feed_end_date for older DBs) from a static GTFS SQLite DB.
// Returns ("", false) if the file does not exist.
func readCachedGTFSCalendarEndDate(path string) (string, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	gtfsFeedMetaMu.Lock()
	if entry, ok := gtfsFeedMetaCache[path]; ok && entry.modTime.Equal(fi.ModTime()) {
		gtfsFeedMetaMu.Unlock()
		return entry.calendarEndDate, true
	}
	gtfsFeedMetaMu.Unlock()

	var calEnd string
	if db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1"); err == nil {
		var v sql.NullString
		if db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'calendar_end_date'`).Scan(&v) == nil && v.Valid && v.String != "" {
			calEnd = v.String
		} else if db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'feed_end_date'`).Scan(&v) == nil && v.Valid && v.String != "" {
			calEnd = v.String
		}
		_ = db.Close()
	}

	gtfsFeedMetaMu.Lock()
	gtfsFeedMetaCache[path] = gtfsFeedMetaCacheEntry{modTime: fi.ModTime(), calendarEndDate: calEnd}
	gtfsFeedMetaMu.Unlock()
	return calEnd, true
}

func allKnownOperatorsByID() map[string]operatorInfo {
	all := make([]operatorInfo, 0, len(reportOperators)+len(cataloniaUrbanOperators)+len(moventisNapOperators)+10)
	all = append(all, reportOperators...)
	all = append(all, movOperator, ambOperator, tramTbxOperator, tramTbsOperator, tmbOperator, sagalesOperator, gironaOperator, emtTarragonaOperator, reusOperator, gencatBusOperator)
	all = append(all, cataloniaUrbanOperators...)
	all = append(all, moventisNapOperators...)
	m := make(map[string]operatorInfo, len(all))
	for _, op := range all {
		m[op.ID] = op
	}
	return m
}

// gtfsFeedsHealth returns calendar expiration status for active static GTFS
// feeds whose imported SQLite database exists on disk. Missing databases or
// missing calendar_end_date metadata never fail the check.
func gtfsFeedsHealth(now time.Time) []any {
	today := now.In(madrid).Format("20060102")
	opByID := allKnownOperatorsByID()

	seen := map[string]bool{}
	var agencyIDs []string
	addID := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		agencyIDs = append(agencyIDs, id)
	}
	for _, src := range defaultRtSources() {
		if src.staticURL != "" {
			addID(src.AgencyID)
		}
	}
	for _, op := range lineOperators() {
		if op.ID == movAgencyID || op.ID == sagalesAgencyID {
			continue
		}
		addID(op.ID)
	}

	feeds := []any{}
	for _, id := range agencyIDs {
		calEnd, ok := readCachedGTFSCalendarEndDate(gtfsTimetablePath(id))
		if !ok {
			continue
		}
		name := id
		tier := "timetable"
		if op, found := opByID[id]; found {
			if op.Name != "" {
				name = op.Name
			}
			if op.Tier != "" {
				tier = op.Tier
			}
		}
		var endDateOut any = nil
		expired := false
		if isYYYYMMDD(calEnd) {
			endDateOut = calEnd[0:4] + "-" + calEnd[4:6] + "-" + calEnd[6:8]
			expired = calEnd < today
		}
		feeds = append(feeds, O(
			"agencyId", id,
			"name", name,
			"tier", tier,
			"calendarEndDate", endDateOut,
			"expired", expired,
		))
	}
	return feeds
}
