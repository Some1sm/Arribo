package main

// Catalonia-bounded address & place geocoder for /api/geocode?q=...
// Combines instant catalog station/stop matches with OpenStreetMap Nominatim
// (bounded to Catalonia's bounding box, 1 req/s rate limit, 15 min cache)
// and falls back to the Catalonia-wide Photon street geocoder when offline or rate-limited.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	catGeocodeCacheTTL       = 15 * time.Minute
	catGeocodeCacheMax       = 512
	catGeocodeKeep           = 6                       // The most any caller asks for
	catGeocodeMinGap         = 1050 * time.Millisecond // Nominatim usage policy: max 1 req/sec
	catGeocodeMaxWait        = 2 * time.Second         // Fail fast to local fallbacks when queue wait exceeds cap
	catGeocodeMaxWaiters     = 2                       // Max queued waiters behind the active Nominatim slot
	catGeocodeHandlerTimeout = 4 * time.Second         // Server-side timeout for /api/geocode
	maxGeocodeQueryBytes     = 160                     // Max UTF-8 byte length forwarded to external geocoders
)

// truncateGeocodeQuery caps free-text geocoder queries at maxGeocodeQueryBytes
// bytes without splitting a multi-byte UTF-8 rune.
func truncateGeocodeQuery(q string) string {
	if len(q) <= maxGeocodeQueryBytes {
		return q
	}
	cut := maxGeocodeQueryBytes
	for cut > 0 && !utf8.RuneStart(q[cut]) {
		cut--
	}
	return q[:cut]
}

// Catalonia bounding box coordinates shared between Nominatim and Photon.
const (
	cataloniaMinLon = 0.15
	cataloniaMaxLon = 3.35
	cataloniaMinLat = 40.52
	cataloniaMaxLat = 42.87

	// Catalonia bounding box: west,north,east,south for Nominatim viewbox.
	cataloniaViewbox = "0.15,42.87,3.35,40.52"
	// Catalonia bounding box: minLon,minLat,maxLon,maxLat for Photon bbox.
	cataloniaPhotonBBox = "0.15,40.52,3.35,42.87"
)

func inCataloniaBBox(lat, lon float64) bool {
	return isFinite(lat) && isFinite(lon) &&
		lat >= cataloniaMinLat && lat <= cataloniaMaxLat &&
		lon >= cataloniaMinLon && lon <= cataloniaMaxLon
}

type geocodeHit struct {
	Name     string  `json:"name"`
	Subtitle string  `json:"subtitle"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Type     string  `json:"type"`
}

type geocodeCacheEntry struct {
	at   time.Time
	hits []geocodeHit
}

var (
	geocodeMu           sync.Mutex
	geocodeCache        = map[string]geocodeCacheEntry{}
	geocodeNext         time.Time
	geocodeWaiters      = make(chan struct{}, catGeocodeMaxWaiters+1)
	geocodeSlot         = make(chan struct{}, 1)
	geocodeHTTP         = &http.Client{Timeout: 6 * time.Second, Transport: newTransport(nil), CheckRedirect: safeCheckRedirect}
	geocodeBase         = "https://nominatim.openstreetmap.org/search"
	errGeocodeQueueBusy = errors.New("nominatim queue busy")
)

func (s *Server) hGeocode(q *xreq, res *xres) error {
	setNoStorePrivacyHeaders(res)
	raw := strings.TrimSpace(qvStr(q, "q"))
	if len(raw) < 2 {
		res.json(O("success", true, "query", raw, "results", []any{}))
		return nil
	}
	raw = truncateGeocodeQuery(raw)
	var awaitFn func(func())
	if s.w != nil {
		awaitFn = s.w.await
	}
	ctx, cancel := context.WithTimeout(q.r.Context(), catGeocodeHandlerTimeout)
	defer cancel()
	hits := s.geocodeCataloniaWithAwait(ctx, raw, 6, awaitFn)
	out := make([]any, 0, len(hits))
	for _, h := range hits {
		out = append(out, O(
			"name", h.Name,
			"subtitle", h.Subtitle,
			"lat", h.Lat,
			"lon", h.Lon,
			"type", h.Type,
		))
	}
	res.json(O("success", true, "query", raw, "results", out))
	return nil
}

// geocodeCataloniaWithAwait searches an address. All that was found is kept, and
// limit cuts only the answer: a trip asks for one, the search box for six.
func (s *Server) geocodeCataloniaWithAwait(ctx context.Context, query string, limit int, awaitFn func(func())) []geocodeHit {
	query = truncateGeocodeQuery(strings.TrimSpace(query))
	key := foldStationName(query)
	if key == "" {
		return nil
	}
	now := time.Now()
	geocodeMu.Lock()
	if ent, ok := geocodeCache[key]; ok && now.Sub(ent.at) < catGeocodeCacheTTL {
		geocodeMu.Unlock()
		if len(ent.hits) > limit {
			return ent.hits[:limit]
		}
		return ent.hits
	}
	geocodeMu.Unlock()
	if !mayAskAddress(ctx) {
		return nil
	}

	var hits []geocodeHit
	// 1. Try Catalonia-bounded Nominatim for real street addresses & places.
	var nomHits []geocodeHit
	var err error
	if awaitFn != nil {
		awaitFn(func() { nomHits, err = fetchNominatimCatalonia(ctx, query, catGeocodeKeep) })
	} else {
		nomHits, err = fetchNominatimCatalonia(ctx, query, catGeocodeKeep)
	}
	if err == nil && len(nomHits) > 0 {
		hits = append(hits, nomHits...)
	}

	// 2. Fallback / supplement with Catalonia-wide Photon street search if Nominatim returned few/no hits.
	if len(hits) < 3 && s != nil {
		if streets, serr := s.searchStreets(ctx, query, 4); serr == nil {
			for _, st := range streets {
				lat, lon := st.Num("lat"), st.Num("lon")
				if lat == 0 && lon == 0 {
					continue
				}
				name := strings.TrimSpace(jsString(st.Get("name")))
				city := strings.TrimSpace(jsString(st.Get("cityName")))
				if name == "" {
					continue
				}
				if !hasNearbyGeocodeHit(hits, lat, lon, 120) {
					hits = append(hits, geocodeHit{
						Name:     name,
						Subtitle: city,
						Lat:      lat,
						Lon:      lon,
						Type:     "address",
					})
				}
			}
		}
	}

	// 3. Also include top matching catalog stations/stops (e.g. "Sants", "Pl. Catalunya").
	if len(hits) < catGeocodeKeep {
		for _, raw := range searchCatalogStops(query, 3) {
			o, _ := raw.(*Obj)
			if o == nil {
				continue
			}
			lat, lon := o.Num("lat"), o.Num("lon")
			if lat == 0 && lon == 0 {
				continue
			}
			if !hasNearbyGeocodeHit(hits, lat, lon, 120) {
				hits = append(hits, geocodeHit{
					Name:     strings.TrimSpace(jsString(o.Get("stopName"))),
					Subtitle: strings.TrimSpace(jsString(o.Get("zone"))),
					Lat:      lat,
					Lon:      lon,
					Type:     "stop",
				})
			}
		}
	}

	if len(hits) > catGeocodeKeep {
		hits = hits[:catGeocodeKeep]
	}

	// An answer without Nominatim's part is not kept for those who ask later.
	if ctx.Err() == nil && err == nil {
		geocodeMu.Lock()
		if len(geocodeCache) >= catGeocodeCacheMax {
			for k, v := range geocodeCache {
				if now.Sub(v.at) >= catGeocodeCacheTTL {
					delete(geocodeCache, k)
				}
			}
			if len(geocodeCache) >= catGeocodeCacheMax {
				geocodeCache = map[string]geocodeCacheEntry{}
			}
		}
		geocodeCache[key] = geocodeCacheEntry{at: now, hits: hits}
		geocodeMu.Unlock()
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func hasNearbyGeocodeHit(hits []geocodeHit, lat, lon, radiusM float64) bool {
	for _, h := range hits {
		if distM(h.Lat, h.Lon, lat, lon) <= radiusM {
			return true
		}
	}
	return false
}

func hasNearbyStreetObj(streets []any, lat, lon, radiusM float64) bool {
	for _, raw := range streets {
		st, _ := raw.(*Obj)
		if st == nil {
			continue
		}
		sLat, sLon := st.Num("lat"), st.Num("lon")
		if sLat == 0 && sLon == 0 {
			continue
		}
		if distM(sLat, sLon, lat, lon) <= radiusM {
			return true
		}
	}
	return false
}

func (s *Server) appendCataloniaStreetHits(baseCtx context.Context, geoQ string, streets []any, maxStreets int) []any {
	var awaitFn func(func())
	if s.w != nil {
		awaitFn = s.w.await
	}
	ctx, cancel := context.WithTimeout(baseCtx, 3*time.Second)
	catHits := s.geocodeCataloniaWithAwait(ctx, geoQ, maxStreets, awaitFn)
	cancel()
	for _, h := range catHits {
		if h.Type == "stop" {
			continue
		}
		if hasNearbyStreetObj(streets, h.Lat, h.Lon, 120) {
			continue
		}
		streets = append(streets, O(
			"name", h.Name,
			"subtitle", h.Subtitle,
			"cityName", h.Subtitle,
			"lat", h.Lat,
			"lon", h.Lon,
		))
		if len(streets) >= maxStreets {
			break
		}
	}
	return streets
}

func acquireNominatimSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	now := time.Now()
	waitDeadline := now.Add(catGeocodeMaxWait)
	if dl, ok := ctx.Deadline(); ok && dl.Before(waitDeadline) {
		waitDeadline = dl
	}

	// Fast pre-check before entering the bounded waiter queue.
	geocodeMu.Lock()
	nextAt := geocodeNext
	geocodeMu.Unlock()
	if nextAt.After(waitDeadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errGeocodeQueueBusy
	}

	select {
	case geocodeWaiters <- struct{}{}:
		defer func() { <-geocodeWaiters }()
	default:
		return errGeocodeQueueBusy
	}

	rem := time.Until(waitDeadline)
	if rem <= 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errGeocodeQueueBusy
	}
	slotTimer := time.NewTimer(rem)
	defer slotTimer.Stop()

	select {
	case geocodeSlot <- struct{}{}:
		defer func() { <-geocodeSlot }()
	case <-ctx.Done():
		return ctx.Err()
	case <-slotTimer.C:
		if err := ctx.Err(); err != nil {
			return err
		}
		return errGeocodeQueueBusy
	}

	geocodeMu.Lock()
	nextAt = geocodeNext
	geocodeMu.Unlock()

	if wait := time.Until(nextAt); wait > 0 {
		if nextAt.After(waitDeadline) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return errGeocodeQueueBusy
		}
		waitTimer := time.NewTimer(wait)
		defer waitTimer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-waitTimer.C:
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	geocodeMu.Lock()
	geocodeNext = time.Now().Add(catGeocodeMinGap)
	geocodeMu.Unlock()
	return nil
}

func fetchNominatimCatalonia(ctx context.Context, query string, limit int) ([]geocodeHit, error) {
	query = truncateGeocodeQuery(strings.TrimSpace(query))
	backoffKey := "nominatim:" + upstreamHostKey(geocodeBase)
	if upstreamGuard.inCooldown(backoffKey) {
		return nil, &httpStatusError{http.StatusTooManyRequests}
	}
	if err := acquireNominatimSlot(ctx); err != nil {
		return nil, err
	}

	u, err := url.Parse(geocodeBase)
	if err != nil {
		return nil, err
	}
	params := u.Query()
	params.Set("format", "jsonv2")
	params.Set("addressdetails", "1")
	params.Set("limit", strconv.Itoa(limit))
	params.Set("countrycodes", "es")
	params.Set("viewbox", cataloniaViewbox)
	params.Set("bounded", "1")
	params.Set("q", query)
	u.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", movUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "ca,es,en")

	resp, err := geocodeHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamGuard.recordResponse(backoffKey, resp, upstreamBackoffConfig{
			Base: 10 * time.Second,
			Min:  5 * time.Second,
			Max:  5 * time.Minute,
		})
		return nil, &httpStatusError{resp.StatusCode}
	}
	upstreamGuard.recordSuccess(backoffKey)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, err
	}
	return parseNominatimHits(body)
}

func parseNominatimHits(body []byte) ([]geocodeHit, error) {
	var rows []struct {
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Address     struct {
			Road          string `json:"road"`
			HouseNumber   string `json:"house_number"`
			Neighbourhood string `json:"neighbourhood"`
			Suburb        string `json:"suburb"`
			City          string `json:"city"`
			Town          string `json:"town"`
			Village       string `json:"village"`
			Municipality  string `json:"municipality"`
		} `json:"address"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make([]geocodeHit, 0, len(rows))
	for _, r := range rows {
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(r.Lat), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(r.Lon), 64)
		if err1 != nil || err2 != nil || (lat == 0 && lon == 0) {
			continue
		}
		city := firstNonEmpty(r.Address.City, r.Address.Town, r.Address.Village, r.Address.Municipality)
		area := firstNonEmpty(r.Address.Suburb, r.Address.Neighbourhood)
		primary := strings.TrimSpace(r.Name)
		if r.Address.Road != "" {
			if r.Address.HouseNumber != "" {
				primary = r.Address.Road + ", " + r.Address.HouseNumber
			} else if primary == "" {
				primary = r.Address.Road
			}
		}
		if primary == "" {
			parts := strings.Split(r.DisplayName, ",")
			primary = strings.TrimSpace(parts[0])
		}
		var subParts []string
		if area != "" && !strings.EqualFold(area, primary) && !strings.EqualFold(area, city) {
			subParts = append(subParts, area)
		}
		if city != "" && !strings.EqualFold(city, primary) {
			subParts = append(subParts, city)
		}
		sub := strings.Join(subParts, ", ")
		if sub == "" && r.DisplayName != "" {
			parts := strings.Split(r.DisplayName, ",")
			if len(parts) > 1 {
				sub = strings.TrimSpace(strings.Join(parts[1:min(len(parts), 3)], ", "))
			}
		}
		out = append(out, geocodeHit{
			Name:     primary,
			Subtitle: sub,
			Lat:      lat,
			Lon:      lon,
			Type:     "address",
		})
	}
	return out, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// searchStreets is `await streetGeocoder.searchStreets(q, limit)`; a thrown
// error comes back as err.
func (s *Server) searchStreets(ctx context.Context, query string, limit int) (out []*Obj, err error) {
	s.searchAside(ctx, query, limit, func(found []*Obj, e error) { out, err = found, e }, nil)
	return out, err
}

// searchAside looks up streets (query != "") without holding the World, after
// first, which must not read anything the World guards.
func (s *Server) searchAside(ctx context.Context, query string, limit int, done func([]*Obj, error), first func()) {
	var catalog func() []*Obj
	if query != "" && !streetGeocoder.hasCatalog() {
		stops := s.allStops()
		catalog = func() []*Obj { return stops }
	}
	s.w.await(func() {
		if first != nil {
			first()
		}
		if query == "" {
			return
		}
		var out []*Obj
		err := tryJS(func() { out = streetGeocoder.searchFor(ctx, query, limit, catalog) })
		done(out, err)
	})
}
