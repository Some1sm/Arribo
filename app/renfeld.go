package main

// Renfe's long-distance trains (AVE, Avant, Euromed, Intercity) as the
// operator renfe_ld, and the regional trains its file adds to renfe_rodalies.
// Opt-in with ARRIBO_RENFE_LD=1 (on in compose), with ARRIBO_GTFSRT=1.
// Timetables: the long-distance GTFS (CC BY 4.0), prepared by renfeldprep.go
// before the general importer reads it. Positions and delays: the
// long-distance GTFS-RT feeds renfe_rodalies already downloads; one request
// serves both (rtFetchAuthWithNow).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

const (
	renfeLDAgencyID    = "renfe_ld"
	renfeLDStaticURL   = "https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip"
	renfeLDAttribution = "Origen de los datos: Renfe Operadora"
	renfePrepTag       = ".renfe-ld" // ends the source_file of a timetable imported from a prepared zip
	ldShareFor         = 25 * time.Second
)

var renfeLDOperator = operatorInfo{
	ID: renfeLDAgencyID, Name: "Renfe AVE · Avant · Intercity", ShortName: "AVE / Avant", Mode: "rail",
	OnTimeMaxMins: 5, Tier: "measured", Method: "operator_delay",
	Source: "Retard que Renfe publica en temps real (GTFS-RT) per als trens d'alta velocitat i llarga distància.",
}

func renfeLDEnabled() bool { return os.Getenv("ARRIBO_RENFE_LD") == "1" }

// rtHooks are the parts of a source that work on its files before the general
// code reads them.
type rtHooks struct {
	// prepare turns the downloaded static zip into the one to import; the
	// result is at zipPath+renfePrepTag.
	prepare func(ctx context.Context, zipPath string) (string, error)
	// remap rewrites a decoded live feed, given the source's timetable.
	remap func(context.Context, *rtTimetable, *FeedMessage)
}

// renfeSources adds what Renfe's long-distance file brings: renfe_ld, and the
// preparation step of renfe_rodalies (which must be before it in srcs, so that
// its timetable is refreshed first).
func renfeSources(srcs []rtSource) []rtSource {
	if !renfeLDEnabled() {
		return srcs
	}
	for i := range srcs {
		if srcs[i].AgencyID == "renfe_rodalies" {
			srcs[i].prepare = prepareRenfeRodalies(renfeLDStaticURL)
		}
	}
	return append(srcs, rtSource{
		AgencyID: renfeLDAgencyID, Mode: "rail",
		vehicleURL: fixedURL(renfeLDVehicleURL), tripURL: fixedURL(renfeLDTripURL),
		vehicleEvery: 30 * time.Second, tripEvery: 30 * time.Second,
		bounds: &cataloniaBounds, noHistory: true,
		staticURL: renfeLDStaticURL,
		rtHooks:   rtHooks{prepare: prepareRenfeLD, remap: remapRenfeLD},
	})
}

// gtfsPreparedAs reports whether the imported timetable at path was built the
// way src builds it now (prepared or not), so turning the long-distance trains
// on or off re-imports it at once.
func gtfsPreparedAs(path string, src rtSource) bool {
	if src.AgencyID != "renfe_rodalies" && src.prepare == nil {
		return true
	}
	return renfePrepared(path) == (src.prepare != nil)
}

func renfePrepared(path string) bool {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	var file string
	err = db.QueryRow(`SELECT value FROM gtfs_meta WHERE key = 'source_file'`).Scan(&file)
	return err == nil && strings.HasSuffix(file, renfePrepTag)
}

// renfeKeepFor is how long a prepared Rodalies timetable is kept while the
// long-distance file cannot be had.
const renfeKeepFor = 4 * 24 * time.Hour

// renfeStillGood reports whether the timetable at path has the regional trains,
// is only some days old and still covers today.
func renfeStillGood(ctx context.Context, path string) bool {
	if !renfePrepared(path) {
		return false
	}
	t, err := openRtTimetable(path)
	if err != nil {
		return false
	}
	defer func() { _ = t.db.Close() }()
	h, now := t.feedHorizon(ctx), gtfsRefreshNow()
	at, err := time.Parse(time.RFC3339, h.ImportedAt)
	return err == nil && now.Sub(at) < renfeKeepFor && h.scheduleEndDate() >= now.In(madrid).Format("20060102")
}

// writePrepared writes a prepared zip next to zipPath and returns its path.
func writePrepared(zipPath string, build func(f *os.File) (int, error)) (string, int, error) {
	out := zipPath + renfePrepTag
	f, err := os.Create(out)
	if err != nil {
		return "", 0, err
	}
	n, err := build(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(out)
		return "", 0, err
	}
	return out, n, nil
}

// prepareRenfeRodalies adds the missing regional trains to the commuter zip.
// Without the long-distance file a timetable that has those trains stays for some
// days more; then the commuter one is imported as it is: Rodalies must not wait.
func prepareRenfeRodalies(ldURL string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, cerZip string) (string, error) {
		ldZip := cerZip + ".ld"
		defer func() { _ = os.Remove(ldZip) }()
		err := downloadFileHeaders(ctx, ldURL, ldZip, nil)
		if err == nil {
			out, n, berr := writePrepared(cerZip, func(f *os.File) (int, error) { return renfeRodaliesZip(ctx, cerZip, ldZip, f) })
			if berr == nil {
				log.Printf("[GTFS] renfe_rodalies: %d regional trips added from the long-distance file", n)
				return out, nil
			}
			err = berr
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if renfeStillGood(ctx, gtfsTimetablePath("renfe_rodalies")) {
			return "", fmt.Errorf("the timetable with the regional trains stays: %w", err)
		}
		log.Printf("[GTFS] renfe_rodalies: imported without the long-distance file's regional trains: %v", err)
		return cerZip, nil
	}
}

// prepareRenfeLD builds the zip of renfe_ld. It needs the renfe_rodalies
// timetable with the regional trains already in, so no train is listed twice.
func prepareRenfeLD(ctx context.Context, ldZip string) (string, error) {
	rod := gtfsTimetablePath("renfe_rodalies")
	if !renfePrepared(rod) {
		return "", errors.New("waiting for the renfe_rodalies timetable with the regional trains")
	}
	taken, until, err := importedRuns(ctx, rod)
	if err != nil {
		return "", err
	}
	out, n, err := writePrepared(ldZip, func(f *os.File) (int, error) { return renfeLDZip(ctx, ldZip, taken, until, f) })
	if err == nil {
		log.Printf("[GTFS] renfe_ld: %d trips", n)
	}
	return out, err
}

// importedRuns reads the trips of an imported Rodalies timetable with their
// days, and the last day any of them runs.
func importedRuns(ctx context.Context, path string) ([]*ldRun, string, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = db.Close() }()
	each := func(q string, scan func(*sql.Rows) error) error {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	services := map[string]map[string]bool{}
	day := func(id, date string, on bool) {
		if services[id] == nil {
			services[id] = map[string]bool{}
		}
		if on {
			services[id][date] = true
		} else {
			delete(services[id], date)
		}
	}
	err = each(`SELECT service_id, start_date, end_date, sunday, monday, tuesday, wednesday, thursday, friday, saturday FROM calendar`, func(r *sql.Rows) error {
		var id, start, end string
		var days [7]int
		if err := r.Scan(&id, &start, &end, &days[0], &days[1], &days[2], &days[3], &days[4], &days[5], &days[6]); err != nil {
			return err
		}
		t, err := time.ParseInLocation("20060102", start, madrid)
		if err != nil {
			return nil
		}
		for d := start; d <= end; d = t.Format("20060102") {
			if days[t.Weekday()] == 1 {
				day(id, d, true)
			}
			t = t.AddDate(0, 0, 1)
		}
		return nil
	})
	if err == nil {
		err = each(`SELECT service_id, date, exception_type FROM calendar_dates`, func(r *sql.Rows) error {
			var id, date string
			var kind int
			if err := r.Scan(&id, &date, &kind); err != nil {
				return err
			}
			day(id, date, kind == 1)
			return nil
		})
	}
	trips := map[string]*ldRun{}
	var runs []*ldRun
	until := ""
	if err == nil {
		err = each(`SELECT trip_id, service_id FROM trips`, func(r *sql.Rows) error {
			var id, service string
			if err := r.Scan(&id, &service); err != nil {
				return err
			}
			m := reRodTrip.FindStringSubmatch(strings.TrimSpace(id))
			if m == nil || len(services[service]) == 0 {
				return nil
			}
			t := &ldRun{id: id, number: m[1], line: m[2], dates: services[service]}
			for d := range t.dates {
				until = max(until, d)
			}
			trips[id] = t
			runs = append(runs, t)
			return nil
		})
	}
	if err == nil {
		err = each(`SELECT trip_id, stop_id, departure_sec FROM stop_times ORDER BY trip_id, stop_sequence`, func(r *sql.Rows) error {
			var id, stop string
			var dep sql.NullInt64
			if err := r.Scan(&id, &stop, &dep); err != nil {
				return err
			}
			if t := trips[id]; t != nil && dep.Valid {
				t.calls = append(t.calls, ldCall{stop: stop, dep: int(dep.Int64)})
			}
			return nil
		})
	}
	return runs, until, err
}

// remapRenfeLD gives the live long-distance entities the trip ids of the
// imported timetable, found by train number (the live ids carry a date that
// was seen a day behind), and drops the trains it does not have: the feed
// covers all of Spain.
func remapRenfeLD(ctx context.Context, tt *rtTimetable, fm *FeedMessage) {
	kept := fm.Entities[:0]
	find := func(tripID, label string) (string, string) {
		num := ldTrainNumber(tripID, label)
		if num == "" || tt == nil {
			return "", ""
		}
		return tt.ldTrip(ctx, num, tripID, fm.Header.Timestamp), num
	}
	seen := map[string]bool{}
	for _, e := range fm.Entities {
		switch {
		case e.TripUpdate != nil:
			trip, _ := find(e.TripUpdate.Trip.TripID, "")
			if trip == "" || seen["t"+trip] {
				continue // a second segment of a train already kept
			}
			seen["t"+trip] = true
			e.TripUpdate.Trip.TripID = trip
		case e.Vehicle != nil && e.Vehicle.Trip != nil:
			label := ""
			if v := e.Vehicle.Vehicle; v != nil {
				label = v.Label
			}
			trip, num := find(e.Vehicle.Trip.TripID, label)
			if trip == "" || seen["v"+trip] {
				continue
			}
			seen["v"+trip] = true
			e.Vehicle.Trip.TripID = trip
			if v := e.Vehicle.Vehicle; v != nil {
				v.Label = num
			}
		default:
			continue
		}
		kept = append(kept, e)
	}
	fm.Entities = kept
}

// decodeFeed decodes one of the poller's live feeds.
func (p *rtPoller) decodeFeed(ctx context.Context, b []byte) (*FeedMessage, error) {
	fm, err := decodeLive(b, time.Now())
	if err == nil && p.src.remap != nil {
		p.src.remap(ctx, p.tt, fm)
	}
	return fm, err
}

// ldShared keeps the last answer of each long-distance feed: two sources read
// them, and Renfe gets one request.
var ldShared = map[string]*struct {
	turn oneAtATime
	at   time.Time
	body []byte
	err  error
}{renfeLDVehicleURL: {turn: make(oneAtATime, 1)}, renfeLDTripURL: {turn: make(oneAtATime, 1)}}

func rtFetchAuthWithNow(ctx context.Context, url, auth string, nowFn func() time.Time) ([]byte, error) {
	c := ldShared[url]
	if c == nil {
		return rtFetchDirect(ctx, url, auth, nowFn)
	}
	if err := c.turn.lock(ctx); err != nil {
		return nil, err
	}
	defer c.turn.unlock()
	if age := time.Since(c.at); age >= 0 && age < ldShareFor {
		return c.body, c.err
	}
	body, err := rtFetchDirect(ctx, url, auth, nowFn)
	if ctx.Err() == nil {
		c.at, c.body, c.err = time.Now(), body, err
	}
	return body, err
}

// ldNumberOfTripID matches a timetable trip id that names its train number:
// Rodalies' own form, or the long-distance file's (as the live feed writes it).
// A trimmed portion (ldPartSuffix) matches neither.
func ldNumberOfTripID(id string) []string {
	id = strings.TrimSpace(id)
	if m := reStaticNumber.FindStringSubmatch(id); m != nil {
		return m
	}
	return reLDTripID.FindStringSubmatch(id)
}
