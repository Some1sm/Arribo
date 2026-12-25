package main

// The MCP tools for getting around: an assistant that knows where its user is
// asks for a trip, a place, the stops nearby or a stop's departures, and gets
// short answers with a link that opens the same thing in Arribo.
//
// They ask the same handlers as the website, so the answers are the same. A
// position travels in the request's body and in the link's fragment (after the
// #), which browsers do not send to any server; nothing here is logged.

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const mcpTripTimeout = 25 * time.Second

const mcpInstructions = "Public transport in Catalonia: trips, stops and live departures for buses, trains, trams and metro, plus Arribo!'s own service health and punctuality data. " +
	"To help somebody get somewhere, call plan_trip. If you can know the user's current position, pass it as fromLat and fromLon; if not, ask where they are leaving from. " +
	"Say when to leave, what to take and where to get off, and give the option's link: it opens that route in Arribo with the map and the times. " +
	"live=false means timetable only: do not present it as real time."

func mcpProp(kind, description string, more ...any) *Obj {
	return O(append([]any{"type", kind, "description", description}, more...)...)
}

func mcpTripTool(name, description string, properties *Obj, required ...string) *Obj {
	schema := O("type", "object", "properties", properties)
	if len(required) > 0 {
		schema.Set("required", mcpStringSliceAny(required))
	}
	schema.Set("additionalProperties", false)
	return O("name", name, "description", description, "inputSchema", schema, "annotations", mcpReadOnlyAnnotations())
}

func mcpTripToolDefinitions() []any {
	lat := func(what string) *Obj {
		return mcpProp("number", "Latitude of "+what, "minimum", -90.0, "maximum", 90.0)
	}
	lon := func(what string) *Obj {
		return mcpProp("number", "Longitude of "+what, "minimum", -180.0, "maximum", 180.0)
	}
	return []any{
		mcpTripTool("plan_trip",
			"Plans a trip by public transport in Catalonia (bus, Rodalies, FGC, tram, metro) and returns up to 3 options: when to leave, each walk and ride with its times, whether they are live, the price, and a link that opens the route in Arribo. Trips in checkFirst need a look before going; a note says why. tooLate=true means nobody gets there by the hour asked: the options are the first ones after it. Use it for \"I want to go to...\". Pass the user's position as fromLat and fromLon when you have it.",
			O(
				"from", mcpProp("string", "Start: a stop, station, address or place, with its town. May be left out when fromLat and fromLon are given.", "maxLength", 200.0),
				"fromLat", lat("the start, for example the user's position"),
				"fromLon", lon("the start"),
				"to", mcpProp("string", "Destination: a stop, station, address or place, with its town, for example \"Rodalies de Mataró\". May be left out when toLat and toLon are given.", "maxLength", 200.0),
				"toLat", lat("the destination"),
				"toLon", lon("the destination"),
				"departureDate", mcpProp("string", "YYYY-MM-DD in Catalonia. Leave out for today."),
				"departureTime", mcpProp("string", "HH:MM in Catalonia, to leave later. Leave out to leave now."),
				"arrivalDate", mcpProp("string", "YYYY-MM-DD in Catalonia, with arrivalTime. Leave out for today."),
				"arrivalTime", mcpProp("string", "HH:MM in Catalonia, to be there by then. Instead of departureTime."),
				"preference", mcpProp("string", "What matters most", "enum", []any{"fastest", "least_walking", "direct_only"}, "default", "fastest"),
				"maxWalkingMeters", mcpProp("integer", "The most to walk in all", "minimum", 50.0, "maximum", 5000.0, "default", 2000.0),
				"without", mcpProp("array", "What not to take: train, metro, tram, bus, or an operator's name or id, for example [\"metro\", \"Renfe Rodalies\"]", "items", O("type", "string", "maxLength", 80.0), "maxItems", 20.0),
				"stepFree", mcpProp("boolean", "Without stairs: leaves out the stops and vehicles known to have steps. Each ride then says yes, no, partly or unknown for its stops and its vehicle; most buses are unknown, so say it.", "default", false),
			)),
		mcpTripTool("search_places",
			"Finds stops, stations and lines of every operator in Catalonia by name or number, with the ids the other tools take.",
			O("query", mcpProp("string", "Name or number, for example \"Mataró\" or \"R1\"", "maxLength", 100.0)), "query"),
		mcpTripTool("get_nearby_stops",
			"Lists the stops and stations around a point, nearest first, with the lines that call there.",
			O(
				"lat", lat("the point"),
				"lon", lon("the point"),
				"radiusMeters", mcpProp("integer", "How far to look", "minimum", 100.0, "maximum", 5000.0, "default", 800.0),
			), "lat", "lon"),
		mcpTripTool("get_departures",
			"Returns the next departures of one line from one stop, live where the operator gives it, and how late the line usually is at that hour.",
			O(
				"line", mcpProp("string", "Line id from search_places or get_nearby_stops, for example \"renfe_rodalies:R1\", or \"1\" for Mataró Bus L1", "maxLength", 80.0),
				"stopId", mcpProp("string", "Stop id from the same answer", "maxLength", 80.0),
			), "line", "stopId"),
	}
}

// mcpDiscard receives nothing: the handlers' answers are read from xres.
type mcpDiscard struct{ h http.Header }

func (d mcpDiscard) Header() http.Header         { return d.h }
func (d mcpDiscard) Write(b []byte) (int, error) { return len(b), nil }
func (d mcpDiscard) WriteHeader(int)             {}

// mcpAsk calls one of the site's own handlers and returns its answer.
func (s *Server) mcpAsk(ctx context.Context, path string, query url.Values, params *Obj, handler func(*xreq, *xres) error) (*Obj, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, errors.New("invalid request")
	}
	q := &xreq{r: r, method: "GET", url: path, pathname: path, query: parseQuery(query.Encode()), params: params, routePath: "/mcp", start: time.Now()}
	res := newXres(mcpDiscard{http.Header{}}, q)
	func() {
		s.w.mu.Lock()
		defer s.w.mu.Unlock()
		err = handler(q, res)
	}()
	if err != nil {
		return nil, errors.New("internal error")
	}
	v, err := parseJSON(res.body)
	o, _ := v.(*Obj)
	if err != nil || o == nil {
		return nil, errors.New("no answer")
	}
	if msg, _ := o.Get("error").(string); msg != "" && (res.status >= 400 || !truthy(o.Get("success"))) {
		return nil, errors.New(msg)
	}
	return o, nil
}

// mcpTripCall answers the tools of mcpTripToolDefinitions; nil for any other.
func (s *Server) mcpTripCall(q *xreq, id any, name string, args *Obj) *Obj {
	var allowed []string
	for _, t := range mcpTripToolDefinitions() {
		if o := t.(*Obj); o.Get("name") == name {
			allowed = o.ObjAt("inputSchema").ObjAt("properties").Keys()
		}
	}
	if allowed == nil {
		return nil
	}
	if args == nil {
		args = O()
	}
	if msg := mcpRejectUnknownKeys(args, allowed...); msg != "" {
		return mcpErrObj(id, -32602, msg)
	}
	ctx, cancel := context.WithTimeout(s.withAddressShare(q), mcpTripTimeout)
	defer cancel()
	a := &mcpArgs{args: args}
	var (
		out *Obj
		err error
	)
	switch name {
	case "plan_trip":
		out, err = s.mcpPlanTrip(ctx, a, mcpSiteURL(q.r))
	case "search_places":
		out, err = s.mcpSearchPlaces(ctx, a)
	case "get_nearby_stops":
		out, err = s.mcpNearbyStops(ctx, a)
	case "get_departures":
		out, err = s.mcpDepartures(ctx, a, mcpSiteURL(q.r))
	}
	if a.bad != "" {
		return mcpErrObj(id, -32602, "Invalid params: "+a.bad)
	}
	if err != nil {
		return mcpToolTextResult(id, O("error", err.Error()), true)
	}
	return mcpToolTextResult(id, out, false)
}

// mcpArgs reads the arguments; bad keeps the first thing wrong with them.
type mcpArgs struct {
	args *Obj
	bad  string
}

func (a *mcpArgs) fail(msg string) {
	if a.bad == "" {
		a.bad = msg
	}
}

func (a *mcpArgs) text(key string, maxLen int) string {
	if !a.args.Has(key) {
		return ""
	}
	v, ok := a.args.Get(key).(string)
	v = strings.TrimSpace(v)
	if !ok || v == "" || len([]rune(v)) > maxLen {
		a.fail(key + " must be a text of 1 to " + strconv.Itoa(maxLen) + " characters")
	}
	return v
}

func (a *mcpArgs) number(key string, limit float64) (float64, bool) {
	if !a.args.Has(key) {
		return 0, false
	}
	v, ok := a.args.Get(key).(float64)
	if !ok || !(math.Abs(v) <= limit) {
		a.fail(key + " is not valid")
	}
	return v, true
}

func (a *mcpArgs) whole(key string, def, minV, maxV int) int {
	v, msg := mcpStrictInt(a.args, key, def, minV, maxV)
	if msg != "" {
		a.fail(strings.TrimPrefix(msg, "Invalid params: "))
	}
	return v
}

func (a *mcpArgs) flag(key string) bool {
	v, ok := a.args.Get(key).(bool)
	if a.args.Has(key) && !ok {
		a.fail(key + " must be true or false")
	}
	return v
}

// operators reads a list of kinds of transport, operators and companies, by id or name.
func (a *mcpArgs) operators(key string) (names []string) {
	if !a.args.Has(key) {
		return nil
	}
	list, ok := a.args.Get(key).([]any)
	if !ok || len(list) > 20 {
		a.fail(key + " must be a list of up to 20 names")
	}
	known := map[string]string{companySlug(mataroAgency.Name): mataroAgency.ID, mataroAgency.ID: mataroAgency.ID}
	for kind := range planKinds {
		known[kind] = kind
	}
	for _, info := range lineOperators() {
		if v, ok := rtCatalog.Load(info.ID); ok && (info.ID == gencatBusAgencyID || info.ID == atmUrbanAgencyID) {
			for _, r := range v.(*rtCatalogOp).Lines {
				if slug := companySlug(lineCompanyOr(info, r, "")); slug != "" {
					known[slug] = slug
				}
			}
		}
	}
	for _, info := range lineOperators() {
		known[companySlug(info.Name)], known[info.ID] = info.ID, info.ID
	}
	for _, v := range list {
		name, _ := v.(string)
		id := known[strings.TrimSpace(name)]
		if id == "" {
			id = known[companySlug(name)]
		}
		if id == "" {
			a.fail(key + ": unknown name; use train, metro, tram, bus or an operator's name as search_places gives it")
			return nil
		}
		names = append(names, id)
	}
	return names
}

// point reads a pair of coordinates, to about a metre.
func (a *mcpArgs) point(latKey, lonKey string) (lat, lon string, ok bool) {
	la, hasLat := a.number(latKey, 90)
	lo, hasLon := a.number(lonKey, 180)
	if hasLat != hasLon {
		a.fail(latKey + " and " + lonKey + " go together")
	}
	if !hasLat || !hasLon {
		return "", "", false
	}
	return strconv.FormatFloat(la, 'f', 5, 64), strconv.FormatFloat(lo, 'f', 5, 64), true
}

var reMcpHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d{1,5})?$`)

// mcpSiteURL is the site the assistant asked, for the links.
func mcpSiteURL(r *http.Request) string {
	host := r.Host
	if !reMcpHost.MatchString(host) {
		return "https://arribo.cat"
	}
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") {
		return "http://" + host
	}
	return "https://" + host
}

func mcpClock(iso any) (time.Time, bool) {
	str, _ := iso.(string)
	at, err := time.Parse(time.RFC3339, str)
	return at.In(madrid), err == nil
}

// mcpHolidayNotes are for a ride on a holiday its timetable did not have.
var mcpHolidayNotes = map[string]string{
	holidayDeduced: "Public holiday missing from the operator's open timetable: these are the times of its other holidays, check first",
	holidayReduced: "The operator announces reduced service that day: this may not run, check first",
	rideEnded:      "The operator's open timetable has ended: take these times only as a guide, check first",
	rideGap:        "The open timetable has no data for that day: these are another day's times, check first",
	holidayUnsure:  "Public holiday, but the open timetable has a normal day: this may not run, check first",
	rideSection:    "The operator says part of the line has no trains: this may not run, check first",
	rideNoStop:     "The operator says a stop of this ride is closed: check first",
	doubtSeason:    "The operator has not published this summer's dates: these are the winter times, check first",
	doubtEarly:     "The last buses leave earlier that day, and the times are not known: check first",
}

func mcpOperatorName(agencyID, line string) string {
	if agencyID == mataroAgency.ID {
		return mataroAgency.Name
	}
	for _, info := range lineOperators() {
		if info.ID == agencyID {
			return lineCompanyByCode(info, line, info.Name)
		}
	}
	return agencyID
}

const mcpPlanOptions = 3

func (s *Server) mcpPlanTrip(ctx context.Context, a *mcpArgs, site string) (*Obj, error) {
	query, link := url.Values{}, url.Values{}
	for _, end := range []string{"from", "to"} {
		text := a.text(end, 200)
		lat, lon, hasPoint := a.point(end+"Lat", end+"Lon")
		if text == "" && !hasPoint {
			a.fail("say " + end + ", or " + end + "Lat and " + end + "Lon")
		}
		if text != "" {
			link.Set(end, text)
		} else {
			text = lat + ", " + lon
		}
		query.Set(end, text)
		if hasPoint {
			for _, v := range []url.Values{query, link} {
				v.Set(end+"Lat", lat)
				v.Set(end+"Lon", lon)
			}
		}
	}
	for _, key := range []string{"departureDate", "departureTime", "arrivalDate", "arrivalTime"} {
		if v := a.text(key, 10); v != "" {
			query.Set(key, v)
			link.Set(key, v)
		}
	}
	if arrives := query.Has("arrivalTime"); arrives && (query.Has("departureDate") || query.Has("departureTime")) || !arrives && query.Has("arrivalDate") {
		a.fail("say arrivalTime, or departureTime, not both")
	}
	if names := a.operators("without"); len(names) > 0 {
		query.Set("without", strings.Join(names, ","))
		link.Set("without", strings.Join(names, ","))
	}
	if a.flag("stepFree") {
		query.Set("stepFree", "1")
		link.Set("stepFree", "1")
	}
	preference, msg := mcpStrictStringEnum(a.args, "preference", []string{"fastest", "least_walking", "direct_only"})
	if msg != "" {
		a.fail("invalid preference")
	}
	if preference != "" {
		query.Set("preference", preference)
		link.Set("preference", preference)
	}
	if walk := a.whole("maxWalkingMeters", 2000, 50, 5000); walk != 2000 {
		query.Set("maxWalkingDistance", strconv.Itoa(walk))
		link.Set("maxWalkingDistance", strconv.Itoa(walk))
	}
	if a.bad != "" {
		return nil, nil
	}
	plan, err := s.mcpAsk(ctx, "/api/plan", query, O(), s.hPlan)
	if err != nil {
		return nil, err
	}
	out := O("now", time.UnixMilli(nowMs()).In(madrid).Format("2006-01-02 15:04"), "timezone", "Europe/Madrid")
	if truthy(plan.Get("tooLate")) {
		out.Set("tooLate", true)
		link.Del("arrivalDate") // the trip itself says when it leaves
		link.Del("arrivalTime")
	} else if query.Has("arrivalTime") {
		if by, ok := mcpClock(plan.Get("arriveBy")); ok {
			link.Set("arrivalDate", by.Format("2006-01-02"))
		}
	}
	options := []any{}
	for _, v := range plan.Arr("itineraries") {
		it, _ := v.(*Obj)
		if it == nil {
			continue
		}
		if o := mcpTripOption(it, link, site); o != nil {
			options = append(options, o)
		}
		if len(options) == mcpPlanOptions {
			break
		}
	}
	out.Set("options", options)
	toCheck := []any{}
	for _, v := range plan.Arr("toCheck") {
		if it, _ := v.(*Obj); it != nil {
			if o := mcpTripOption(it, link, site); o != nil {
				toCheck = append(toCheck, o)
			}
		}
	}
	if len(toCheck) > 0 {
		out.Set("checkFirst", toCheck)
	}
	if len(options) == 0 {
		out.Set("message", or(plan.Get("message"), "No trip found. Try another time, a more exact place or a longer walk."))
		out.Set("link", site+"/plan#"+link.Encode())
	}
	return out, nil
}

// mcpTripOption is an itinerary in few words; nil when it has no rides.
func mcpTripOption(it *Obj, link url.Values, site string) *Obj {
	legs := it.Arr("legs")
	if len(legs) == 0 {
		return nil
	}
	steps := []any{}
	walk := func(v any, from, to string) float64 {
		w, _ := v.(*Obj)
		if w == nil {
			return 0
		}
		secs := w.Num("durationSeconds")
		if m := w.Num("distanceMeters"); isFinite(m) && m >= 30 && isFinite(secs) {
			steps = append(steps, O("type", "walk", "from", from, "to", to, "minutes", math.Max(1, math.Round(secs/60)), "meters", m, "approximate", truthy(w.Get("approximate"))))
			return secs
		}
		return 0
	}
	stopName := func(leg *Obj, key string) string { return jsString(field(leg.Get(key), "name")) }

	first, _ := legs[0].(*Obj)
	boards, ok := mcpClock(first.Get("boardAt"))
	if !ok {
		return nil
	}
	access := walk(it.Get("walkToFirstStop"), "start", stopName(first, "fromStop"))
	leave := boards
	if access > 0 {
		leave = boards.Add(-time.Duration(access)*time.Second - time.Minute)
	}
	live := true
	last := first
	changes, staysOn := it.Arr("connections"), 0
	for i, v := range legs {
		leg, _ := v.(*Obj)
		if leg == nil {
			return nil
		}
		if i > 0 {
			on := it.Get("transferWalk")
			if len(changes) == len(legs)-1 {
				on = field(changes[i-1], "walk")
			}
			walk(on, stopName(last, "toStop"), stopName(leg, "fromStop"))
		}
		board, okBoard := mcpClock(leg.Get("boardAt"))
		alight, okAlight := mcpClock(leg.Get("alightAt"))
		if !okBoard || !okAlight {
			return nil
		}
		agencyID := jsString(or(leg.Get("agencyId"), mataroAgency.ID))
		legLive := truthy(leg.Get("isRealTime"))
		live = live && legLive
		ride := O("type", "ride", "mode", or(leg.Get("mode"), "bus"), "line", leg.Get("lineCode"), "operator", mcpOperatorName(agencyID, legLine(leg)),
			"towards", leg.Get("destination"), "board", stopName(leg, "fromStop"), "boardAt", board.Format("15:04"),
			"alight", stopName(leg, "toStop"), "alightAt", alight.Format("15:04"), "live", legLive)
		if truthy(leg.Get("staysOn")) {
			staysOn++
			ride.Set("note", "Stay on: the bus of the ride before nearly always goes on as this one")
		}
		if truthy(leg.Get("replacementBus")) {
			ride.Set("mode", "bus")
			ride.Set("replacementBus", true)
		}
		if reservedTrain(agencyID, legLine(leg)) {
			ride.Set("note", "Seat reservation needed; price not known")
		} else if truthy(leg.Get("unconfirmed")) {
			ride.Set("note", "Only in the Generalitat's timetable, not in the operator's: check it first")
		} else if note := mcpHolidayNotes[jsString(leg.Get("holiday"))]; note != "" {
			ride.Set("note", note)
		}
		if steps := leg.ObjAt("stepFree"); steps != nil {
			ride.Set("stepFree", O("boardStop", steps.Get("from"), "alightStop", steps.Get("to"), "vehicle", steps.Get("vehicle")))
		}
		if n := leg.Num("stopsCount"); isFinite(n) && n > 0 {
			ride.Set("stops", n)
		}
		if d := leg.Num("delayMinutes"); legLive && isFinite(d) && d != 0 {
			ride.Set("delayMinutes", d)
		}
		if !legLive {
			dir := ""
			if agencyID == mataroAgency.ID {
				dir = usualMataroDirection(reLeadingL.ReplaceAllString(jsString(leg.Get("lineId")), ""), jsString(leg.Get("direction")))
			}
			if m, ok := usualDelays.of(agencyID, legLine(leg), stopName(leg, "fromStop"), dir, board); ok {
				ride.Set("usuallyLateMinutes", float64(m))
			}
		}
		steps = append(steps, ride)
		last = leg
	}
	walk(it.Get("walkFromLastStop"), stopName(last, "toStop"), "destination")
	arrive, ok := mcpClock(it.Get("arrivalAt"))
	if !ok {
		return nil
	}
	asked, ok := mcpClock(it.Get("requestedDepartureAt"))
	if !ok {
		asked = leave
	}
	out := O("leaveAt", leave.Format("15:04"), "arriveAt", arrive.Format("15:04"))
	if today := time.UnixMilli(nowMs()).In(madrid).Format("2006-01-02"); leave.Format("2006-01-02") != today {
		out.Set("date", leave.Format("2006-01-02"))
	}
	out.Set("minutes", math.Round(arrive.Sub(leave).Minutes()))
	out.Set("changes", float64(len(legs)-1-staysOn))
	out.Set("live", live)
	if price, ok := field(field(it.Get("fare"), "cheapestSingle"), "price").(float64); ok {
		out.Set("singleTicketEur", price)
	}
	notices := []any{}
	for _, n := range it.Arr("notices") {
		if title, _ := field(n, "title").(string); title != "" && len(notices) < 3 {
			notices = append(notices, title)
		}
	}
	if len(notices) > 0 {
		out.Set("notices", notices)
	}
	out.Set("steps", steps)
	pick := url.Values{}
	for k, v := range link {
		pick[k] = v
	}
	// By the timetable: how late it is today is of no use when the link is opened.
	if late := first.Num("delaySeconds"); isFinite(late) {
		boards = boards.Add(-time.Duration(late) * time.Second)
		leave = leave.Add(-time.Duration(max(0, late)) * time.Second)
	}
	if !pick.Has("departureTime") && !pick.Has("arrivalTime") {
		// The day it is for, which will not be today when the link is opened tomorrow.
		from := leave.Add(-2 * time.Minute)
		pick.Set("departureDate", from.Format("2006-01-02"))
		pick.Set("departureTime", from.Format("15:04"))
	} else if pick.Has("departureTime") && !pick.Has("departureDate") {
		pick.Set("departureDate", asked.Format("2006-01-02"))
	}
	pick.Set("trip", jsString(it.Get("id")))
	pick.Set("at", boards.Format("15:04"))
	out.Set("link", site+"/plan#"+pick.Encode())
	return out
}

func (s *Server) mcpSearchPlaces(ctx context.Context, a *mcpArgs) (*Obj, error) {
	text := a.text("query", 100)
	if text == "" {
		a.fail("query is required")
	}
	if a.bad != "" {
		return nil, nil
	}
	found, err := s.mcpAsk(ctx, "/api/search/stops", url.Values{"q": {text}}, O(), s.hSearchStops)
	if err != nil {
		return nil, err
	}
	lines, stops := []any{}, []any{}
	seen := map[string]*Obj{}
	for _, v := range found.Arr("results") {
		r, _ := v.(*Obj)
		if r == nil {
			continue
		}
		operator := or(r.Get("agency"), mataroAgency.Name)
		if r.Get("type") == "line" && len(lines) < 10 {
			lines = append(lines, O("line", r.Get("lineId"), "code", r.Get("lineCode"), "name", r.Get("lineName"), "operator", operator))
		} else if r.Get("type") == "stop" {
			// The search answers with a stop once for each of its lines.
			key := jsString(operator) + "|" + jsString(r.Get("stopId"))
			if seen[key] == nil && len(seen) < 15 {
				seen[key] = O("stopId", r.Get("stopId"), "name", r.Get("stopName"), "operator", operator, "lat", r.Get("lat"), "lon", r.Get("lon"), "lines", []any{})
				stops = append(stops, seen[key])
			}
			if st := seen[key]; st != nil {
				st.Set("lines", append(st.Arr("lines"), r.Get("lineId")))
			}
		}
	}
	return O("lines", lines, "stops", stops), nil
}

func (s *Server) mcpNearbyStops(ctx context.Context, a *mcpArgs) (*Obj, error) {
	lat, lon, ok := a.point("lat", "lon")
	if !ok {
		a.fail("lat and lon are required")
	}
	radius := a.whole("radiusMeters", 800, 100, 5000)
	if a.bad != "" {
		return nil, nil
	}
	found, err := s.mcpAsk(ctx, "/api/stops/nearby", url.Values{"lat": {lat}, "lon": {lon}, "radius": {strconv.Itoa(radius)}, "limit": {"15"}, "departures": {"false"}}, O(), s.hNearby)
	if err != nil {
		return nil, err
	}
	stops := []any{}
	for _, v := range found.Arr("stops") {
		st, _ := v.(*Obj)
		if st == nil {
			continue
		}
		lines := []any{}
		for _, l := range st.Arr("lines") {
			lines = append(lines, O("line", field(l, "id"), "code", field(l, "code")))
		}
		stops = append(stops, O("stopId", st.Get("id"), "name", st.Get("name"), "operator", st.Get("agency"), "meters", st.Get("distanceMeters"), "walkingMinutes", st.Get("walkingMinutes"), "lines", lines))
	}
	return O("stops", stops), nil
}

func (s *Server) mcpDepartures(ctx context.Context, a *mcpArgs, site string) (*Obj, error) {
	line, stop := a.text("line", 80), a.text("stopId", 80)
	if line == "" || stop == "" {
		a.fail("line and stopId are required")
	}
	if a.bad != "" {
		return nil, nil
	}
	board, err := s.mcpAsk(ctx, "/api/line/departures", url.Values{}, O("lineId", line, "stopId", stop), s.hLineStopDepartures)
	if err != nil {
		return nil, err
	}
	data := board.ObjAt("data")
	if data == nil {
		return nil, errors.New("Unknown line or stop")
	}
	list := []any{}
	for _, v := range data.Arr("departures") {
		d, _ := v.(*Obj)
		if d == nil || len(list) == 8 {
			continue
		}
		live := truthy(d.Get("isRealTime"))
		o := O("time", d.Get("departureTime"), "minutesAway", d.Get("minutesAway"), "towards", d.Get("destination"), "live", live)
		if truthy(d.Get("isEstimated")) {
			o.Set("estimated", true)
		}
		if truthy(d.Get("isCancelled")) {
			o.Set("cancelled", true)
		}
		if delay, ok := d.Get("delayMins").(float64); ok && live && delay != 0 {
			o.Set("delayMinutes", delay)
		}
		if usual, ok := d.Get("usualDelayMins").(float64); ok && !live {
			o.Set("usuallyLateMinutes", usual)
		}
		if p := d.Get("platform"); truthy(p) {
			o.Set("platform", p)
		}
		list = append(list, o)
	}
	out := O("stop", field(data.Get("stop"), "name"), "departures", list,
		"link", site+"/#"+url.PathEscape(line)+"?stop="+url.QueryEscape(stop))
	if note := mcpBoardNote(data); note != "" {
		out.Set("note", note)
	}
	if later := data.Arr("laterDepartures"); len(later) > 0 {
		next := make([]any, 0, len(later))
		for _, v := range later {
			o := O("date", field(v, "date"), "time", field(v, "departureTime"), "towards", field(v, "destination"))
			if truthy(field(v, "isApproximate")) {
				o.Set("approximate", true) // the operator does not publish this stop's times
			}
			next = append(next, o)
		}
		out.Set("laterByTimetable", next)
	}
	return out, nil
}

// mcpBoardNote is what a board's page says beside its times, or instead of them.
func mcpBoardNote(board *Obj) string {
	none, _ := board.Get("noServiceToday").(*Obj)
	switch {
	case truthy(board.Get("stopClosed")):
		return "This stop is closed for now: the line does not call at it"
	case truthy(board.Get("sourceDown")) && len(board.Arr("laterDepartures")) > 0:
		return "The operator's live times do not answer now: only the published timetable is known"
	case truthy(board.Get("sourceDown")):
		return "The operator's live times do not answer now and there is no timetable to show: this does not mean that no bus runs"
	case none != nil && truthy(none.Get("ended")):
		return "The published timetable of this line ended on " + none.Str("ended")
	case none != nil && truthy(none.Get("next")):
		return "This line does not call at this stop today: it does again on " + none.Str("next")
	case none != nil:
		return "This line does not call at this stop today"
	case truthy(board.Get("timetableMissing")):
		return "The published timetable has no data for this day: it is not known what runs"
	case truthy(board.Get("calendarExpired")):
		return mcpHolidayNotes[rideEnded]
	case truthy(board.Get("timetableGap")):
		return mcpHolidayNotes[rideGap]
	}
	return mcpHolidayNotes[jsString(or(field(board.Get("holiday"), "kind"), ""))]
}
