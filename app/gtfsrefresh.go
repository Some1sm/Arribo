package main

// Keeps each GTFS-RT operator's imported timetable fresh (phase 2, slice 3b
// of docs/catalonia-review/REPORT.md): download the operator's static GTFS
// zip and run the gtfs-import code on it into <gtfsDir>/<agency_id>.db, at
// start-up when the file is missing or stale and then whenever it gets
// stale again. Runs only with the pollers (ARRIBO_GTFSRT=1), one import at
// a time to keep the memory peak to one feed.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	gtfsStaleAfter         = 20 * time.Hour // re-import a timetable older than this
	gtfsStaleTempMaxAge    = 30 * time.Minute
	gtfsMaxZipBytes        = 128 << 20
	gtfsDownloadTime       = 5 * time.Minute
	gtfsResponseHeaderTime = 60 * time.Second
	gtfsMaxRedirects       = maxSafeRedirects
)

var (
	gtfsCheckEvery = time.Hour // how often staleness is checked
	gtfsRefreshNow = time.Now  // clock hook for deterministic tests
	// gtfsInitialPassHook, when set (tests only), runs after the refresher's first
	// pass so callers can cancel without racing an in-flight import.
	gtfsInitialPassHook func()
)

var gtfsDownloadTransport http.RoundTripper = newGTFSDownloadTransport()

func newGTFSDownloadTransport() *http.Transport {
	tr := newTransport(nil)
	tr.ResponseHeaderTimeout = gtfsResponseHeaderTime
	return tr
}

func gtfsSameOrigin(a, b *url.URL) bool {
	return sameOrigin(a, b)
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

// isGTFSTempFile reports whether name matches a temporary file produced by
// GTFS downloads or SQLite imports (both unique CreateTemp patterns and legacy
// fixed suffixes). Valid timetable files (<agency>.db) never match.
func isGTFSTempFile(name string) bool {
	return strings.HasSuffix(name, ".tmp") ||
		strings.Contains(name, ".tmp-") ||
		strings.HasSuffix(name, ".db.zip") ||
		strings.Contains(name, ".db.zip-") ||
		strings.HasSuffix(name, ".db.shared.zip") ||
		strings.Contains(name, ".db.shared.zip-")
}

// cleanupStaleGTFSTempFiles removes temporary files in dir older than maxAge.
// Fresh temporary files (within maxAge) and valid .db files are preserved so a
// replacement worker never deletes an unwinding worker's active temp file.
func cleanupStaleGTFSTempFiles(dir string, maxAge time.Duration, now time.Time) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || !isGTFSTempFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) <= maxAge {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err == nil {
			removed++
		}
	}
	return removed
}

// downloadFileHeaders streams url into path (via a unique temp file and a rename), at most
// gtfsMaxZipBytes. Errors never include the URL or headers.
type gtfsDownloadResult struct {
	NotModified  bool
	ETag         string
	LastModified string
}

func downloadFileHeaders(ctx context.Context, url, path string, headers map[string]string) error {
	_, err := downloadFileConditional(ctx, url, path, headers, gtfsHTTPValidators{})
	return err
}

func downloadFileConditional(ctx context.Context, url, path string, headers map[string]string, validators gtfsHTTPValidators) (gtfsDownloadResult, error) {
	ctx, cancel := context.WithTimeout(ctx, gtfsDownloadTime)
	defer cancel()
	backoffKey := "gtfsrefresh:" + upstreamHostKey(url)
	const maxAttempts = 3
	cfg := upstreamBackoffConfig{
		Base: 2 * time.Second,
		Min:  1 * time.Second,
		Max:  30 * time.Second,
	}
	client := &http.Client{
		Transport:     gtfsDownloadTransport,
		CheckRedirect: safeCheckRedirectWithHeaders(headers),
	}
	var res *http.Response
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := upstreamGuard.waitCooldown(ctx, backoffKey); err != nil {
			return gtfsDownloadResult{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return gtfsDownloadResult{}, errors.New("bad request")
		}
		req.Header.Set("User-Agent", "arribo-gtfs/1")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if etag := strings.TrimSpace(validators.ETag); etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastMod := strings.TrimSpace(validators.LastModified); lastMod != "" {
			req.Header.Set("If-Modified-Since", lastMod)
		}
		r, err := client.Do(req)
		if err != nil {
			return gtfsDownloadResult{}, errors.New(nodeErrMessage(err))
		}
		if r.StatusCode == http.StatusNotModified {
			upstreamGuard.recordSuccess(backoffKey)
			out := gtfsDownloadResult{
				NotModified:  true,
				ETag:         strings.TrimSpace(r.Header.Get("ETag")),
				LastModified: strings.TrimSpace(r.Header.Get("Last-Modified")),
			}
			r.Body.Close()
			return out, nil
		}
		if r.StatusCode == http.StatusOK {
			upstreamGuard.recordSuccess(backoffKey)
			res = r
			break
		}
		ra, hasRA := parseRetryAfter(r.Header.Get("Retry-After"), upstreamGuard.now(), cfg.Max)
		status := r.StatusCode
		r.Body.Close()
		if isRetryableHTTPStatus(status) {
			delay := upstreamGuard.recordFailureWithRetryAfter(backoffKey, status, ra, hasRA, cfg)
			if attempt < maxAttempts && sleepWithContext(ctx, delay) {
				continue
			}
		}
		return gtfsDownloadResult{}, &upstreamHTTPError{StatusCode: status, RetryAfter: ra, HasRetry: hasRA}
	}
	defer res.Body.Close()
	out := gtfsDownloadResult{
		ETag:         strings.TrimSpace(res.Header.Get("ETag")),
		LastModified: strings.TrimSpace(res.Header.Get("Last-Modified")),
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return gtfsDownloadResult{}, err
	}
	tmp := f.Name()
	n, err := io.Copy(f, io.LimitReader(res.Body, gtfsMaxZipBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > gtfsMaxZipBytes {
		err = errors.New("zip too large")
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = os.Remove(tmp)
		return gtfsDownloadResult{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return gtfsDownloadResult{}, err
	}
	return out, nil
}

// gtfsConditionalValidators reports whether a non-stale local timetable is
// eligible for an hourly conditional HTTP check (expiring_soon, expired,
// unknown, or active cutover window) and has at least one stored HTTP validator
// (ETag or Last-Modified). Feeds without validators fall back to gtfsStaleAfter
// (20h).
func gtfsConditionalValidators(ctx context.Context, agencyID, dbPath string, now time.Time) (gtfsHTTPValidators, bool) {
	if readKept(dbPath) != nil {
		// The file there was read and not used: its validators are not the ones
		// we have, so every hour would bring it whole.
		return gtfsHTTPValidators{}, false
	}
	tt, err := openRtTimetable(dbPath)
	if err != nil || tt == nil {
		return gtfsHTTPValidators{}, false
	}
	defer func() { _ = tt.db.Close() }()
	v := tt.httpValidators(ctx)
	if v.ETag == "" && v.LastModified == "" {
		return gtfsHTTPValidators{}, false
	}
	h := tt.feedHorizon(ctx)
	_, status := classifyGtfsFeedHorizon(h.EffectiveEndDate, now, gtfsExpiringSoonThreshold(h))
	if status == "expiring_soon" || status == "expired" || status == "unknown" {
		return v, true
	}
	if evaluateGtfsCutover(ctx, agencyID, tt, now) != nil {
		return v, true
	}
	return gtfsHTTPValidators{}, false
}

func hasNonEmptyRtCatalog(agencyID string) bool {
	prev, ok := rtCatalog.Load(agencyID)
	if !ok {
		return false
	}
	op, ok := prev.(*rtCatalogOp)
	return ok && len(op.Lines) > 0
}

func syncSecondaryRtCatalogs(agencyID string) {
	if agencyID == movSarbusAgencyID {
		// The timetable now owns its lines: shrink moventis_valles to the ones
		// it does not have, or drop it if none loaded.
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		} else {
			rtCatalog.Delete(movVallesAgencyID)
		}
	}
	if agencyID == gencatBusAgencyID {
		if st := movLleidaInterurbanStatic.Load(); st != nil {
			publishMovVallesAndLleidaStatic(st)
		}
	}
}

// refreshTimetableWithZip downloads and imports one operator's static GTFS.
func refreshTimetableWithZip(ctx context.Context, src rtSource, sharedZip string) error {
	_, err := refreshTimetableConditional(ctx, src, sharedZip, gtfsHTTPValidators{}, false)
	return err
}

func refreshTimetableConditional(ctx context.Context, src rtSource, sharedZip string, validators gtfsHTTPValidators, conditional bool) (bool, error) {
	if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
		return false, err
	}
	var bbox *bboxFilter
	if src.staticBBox != "" {
		b, err := parseBBox(src.staticBBox)
		if err != nil {
			return false, err
		}
		bbox = b
	}
	db := gtfsTimetablePath(src.AgencyID)
	zipPath := sharedZip
	importValidators := validators
	if zipPath == "" {
		zf, err := os.CreateTemp(gtfsDir(), filepath.Base(db)+".zip-*")
		if err != nil {
			return false, fmt.Errorf("create temp zip: %w", err)
		}
		zipPath = zf.Name()
		if err := zf.Close(); err != nil {
			_ = os.Remove(zipPath)
			return false, fmt.Errorf("close temp zip: %w", err)
		}
		defer os.Remove(zipPath)
		var reqValidators gtfsHTTPValidators
		if conditional {
			reqValidators = validators
		}
		dlRes, err := downloadFileConditional(ctx, src.staticURL, zipPath, src.staticHeaders, reqValidators)
		if err != nil {
			return false, fmt.Errorf("download: %w", err)
		}
		if dlRes.NotModified {
			return true, nil
		}
		importValidators = gtfsHTTPValidators{
			ETag:         dlRes.ETag,
			LastModified: dlRes.LastModified,
		}
	}
	if src.prepare != nil {
		prepared, err := src.prepare(ctx, zipPath)
		if err != nil {
			return false, fmt.Errorf("prepare: %w", err)
		}
		if prepared != zipPath {
			defer func() { _ = os.Remove(prepared) }()
			zipPath = prepared
		}
	}
	nf, err := os.CreateTemp(gtfsDir(), filepath.Base(db)+".tmp-next-*")
	if err != nil {
		return false, err
	}
	next := nf.Name()
	_ = nf.Close()
	defer os.Remove(next)
	nothing := importGTFSContextWithMeta(ctx, src.AgencyID, zipPath, next, bbox, src.staticBBox, src.staticRouteFilter, defaultGTFSZipLimits, importValidators)
	if nothing != nil && !errors.Is(nothing, errEmptyImport) {
		return false, nothing
	}
	bundled, err := useBundle(ctx, src, next, importValidators, nothing != nil)
	if err != nil {
		log.Printf("[GTFS] %s: the bundled timetable: %v", src.AgencyID, err)
	}
	if nothing != nil && bundled == nil {
		return false, nothing
	}
	if err := replaceTimetable(ctx, src, next, db); err != nil || bundled == nil {
		return false, err
	}
	return false, writeKept(db, *bundled)
}

// runTimetableRefresher imports stale timetables now and keeps checking
// until ctx ends. Sources sharing the same staticURL (e.g. NAP 2059 for
// tus_sabadell, rubibus, and atm_urban) download the zip once per pass.
func runTimetableRefresher(ctx context.Context, srcs []rtSource) {
	if removed := cleanupStaleGTFSTempFiles(gtfsDir(), gtfsStaleTempMaxAge, gtfsRefreshNow()); removed > 0 {
		log.Printf("[GTFS] cleaned up %d stale temporary file(s)", removed)
	}
	type dueSource struct {
		src         rtSource
		conditional bool
		validators  gtfsHTTPValidators
	}
	type sharedDownload struct {
		zipPath     string
		validators  gtfsHTTPValidators
		notModified bool
	}
	check := func() {
		now := gtfsRefreshNow()
		var due []dueSource
		urlCounts := map[string]int{}
		urlUnconditional := map[string]bool{}
		urlValidators := map[string]gtfsHTTPValidators{}
		for _, src := range srcs {
			if src.staticURL == "" || ctx.Err() != nil {
				continue
			}
			p := gtfsTimetablePath(src.AgencyID)
			if !gtfsStale(p, gtfsStaleAfter) && gtfsImportCurrent(p, src.staticBBox, src.staticRouteFilter) && gtfsPreparedAs(p, src) {
				v, ok := gtfsConditionalValidators(ctx, src.AgencyID, p, now)
				if !ok {
					continue
				}
				due = append(due, dueSource{src: src, conditional: true, validators: v})
				urlCounts[src.staticURL]++
				if existing, seen := urlValidators[src.staticURL]; !seen {
					urlValidators[src.staticURL] = v
				} else if existing != v {
					urlUnconditional[src.staticURL] = true
				}
				continue
			}
			due = append(due, dueSource{src: src, conditional: false})
			urlCounts[src.staticURL]++
			urlUnconditional[src.staticURL] = true
		}
		sharedZips := map[string]*sharedDownload{}
		defer func() {
			for _, sd := range sharedZips {
				if sd != nil && sd.zipPath != "" {
					_ = os.Remove(sd.zipPath)
				}
			}
		}()
		for _, item := range due {
			if ctx.Err() != nil {
				return
			}
			src := item.src
			start := time.Now()
			zipPath := ""
			passValidators := item.validators
			passConditional := item.conditional
			if urlCounts[src.staticURL] > 1 {
				if existing, ok := sharedZips[src.staticURL]; ok {
					if existing.notModified {
						continue
					}
					zipPath = existing.zipPath
					passValidators = existing.validators
					passConditional = false
				} else {
					if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
						log.Printf("[GTFS] %s: timetable refresh failed: %v", src.AgencyID, err)
						continue
					}
					zf, err := os.CreateTemp(gtfsDir(), filepath.Base(gtfsTimetablePath(src.AgencyID))+".shared.zip-*")
					if err != nil {
						log.Printf("[GTFS] %s: timetable refresh failed: create temp zip: %v", src.AgencyID, err)
						continue
					}
					zp := zf.Name()
					if err := zf.Close(); err != nil {
						_ = os.Remove(zp)
						log.Printf("[GTFS] %s: timetable refresh failed: close temp zip: %v", src.AgencyID, err)
						continue
					}
					var reqValidators gtfsHTTPValidators
					if !urlUnconditional[src.staticURL] {
						reqValidators = urlValidators[src.staticURL]
					}
					dlRes, err := downloadFileConditional(ctx, src.staticURL, zp, src.staticHeaders, reqValidators)
					if err != nil {
						_ = os.Remove(zp)
						log.Printf("[GTFS] %s: timetable refresh failed: download: %v", src.AgencyID, err)
						continue
					}
					if dlRes.NotModified {
						_ = os.Remove(zp)
						sharedZips[src.staticURL] = &sharedDownload{notModified: true}
						continue
					}
					sd := &sharedDownload{
						zipPath: zp,
						validators: gtfsHTTPValidators{
							ETag:         dlRes.ETag,
							LastModified: dlRes.LastModified,
						},
					}
					sharedZips[src.staticURL] = sd
					zipPath = zp
					passValidators = sd.validators
					passConditional = false
				}
			}
			notMod, err := refreshTimetableConditional(ctx, src, zipPath, passValidators, passConditional)
			if err != nil {
				log.Printf("[GTFS] %s: timetable refresh failed: %v", src.AgencyID, err)
				continue
			}
			if notMod {
				continue
			}
			log.Printf("[GTFS] %s: timetable imported in %v", src.AgencyID, time.Since(start).Round(time.Millisecond))
		}
	}
	safeCheck := func() {
		recoverRun("GTFS:holidays", func() { refixHolidaysOf(ctx, srcs) })
		recoverRun("GTFS:refresher", check)
		recoverRun("GTFS:watch", func() { warnTimetables(ctx, &sharedRailTT, gtfsRefreshNow()) })
	}
	safeCheck()
	if gtfsInitialPassHook != nil {
		gtfsInitialPassHook()
	}
	t := time.NewTicker(gtfsCheckEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			safeCheck()
		}
	}
}

func parseGTFSTime(s string) (int, error) {
	t := strings.TrimSpace(s)
	hStr, rest, ok1 := strings.Cut(t, ":")
	mStr, secStr, ok2 := strings.Cut(rest, ":")
	if !ok1 || !ok2 || strings.IndexByte(secStr, ':') >= 0 {
		return 0, fmt.Errorf("invalid time: %q", s)
	}
	h, err1 := strconv.Atoi(hStr)
	m, err2 := strconv.Atoi(mStr)
	sec, err3 := strconv.Atoi(secStr)
	if err1 != nil || err2 != nil || err3 != nil || h < 0 || m < 0 || m >= 60 || sec < 0 || sec >= 60 {
		return 0, fmt.Errorf("invalid time: %q", s)
	}
	return h*3600 + m*60 + sec, nil
}
