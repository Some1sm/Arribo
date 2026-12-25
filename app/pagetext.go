package main

// The texts of the pages the server writes (lines, stops, towns), in the order
// Catalan, Spanish, English. {x} is filled in.

import (
	"strconv"
	"strings"
	"time"
)

type pageLang int

const (
	pageCa pageLang = iota
	pageEs
	pageEn
)

var pageLangs = [...]pageLang{pageCa, pageEs, pageEn}

func (l pageLang) String() string { return [...]string{"ca", "es", "en"}[l] }

// pageWords begin the address of each kind of page. An address is kept for
// good: never change one.
var pageWords = map[string][3]string{
	"line":  {"/linia/", "/es/linea/", "/en/line/"},
	"stop":  {"/parada/", "/es/parada/", "/en/stop/"},
	"town":  {"/poble/", "/es/pueblo/", "/en/town/"},
	"towns": {"/pobles", "/es/pueblos", "/en/towns"},
}

func (l pageLang) path(kind, slug string) string { return pageWords[kind][l] + slug }

var pageTexts = map[string][3]string{
	"home":              {"Inici", "Inicio", "Home"},
	"towns":             {"Pobles i ciutats", "Pueblos y ciudades", "Towns"},
	"crumbs":            {"On ets", "Dónde estás", "Where you are"},
	"and":               {"i", "y", "and"},
	"weekday":           {"Feiners", "Laborables", "Weekdays"},
	"saturday":          {"Dissabtes", "Sábados", "Saturdays"},
	"sunday":            {"Diumenges i festius", "Domingos y festivos", "Sundays and holidays"},
	"today":             {"avui", "hoy", "today"},
	"toward":            {"Cap a {to}", "Hacia {to}", "To {to}"},
	"circular":          {"Circular", "Circular", "Circular"},
	"deps1":             {"1 sortida, a les {first}", "1 salida, a las {first}", "1 departure, at {first}"},
	"deps":              {"{n} sortides, de les {first} a les {last}", "{n} salidas, de las {first} a las {last}", "{n} departures, from {first} to {last}"},
	"noDeps":            {"Sense servei", "Sin servicio", "No service"},
	"unknownDay":        {"L’horari publicat no té dades d’aquest dia: no sabem què hi passa.", "El horario publicado no tiene datos de este día: no sabemos qué pasa.", "The published timetable has no data for this day: we do not know what runs."},
	"from":              {"Hores de sortida de {stop}", "Horas de salida de {stop}", "Departure times from {stop}"},
	"stopsOf":           {"Parades", "Paradas", "Stops"},
	"stationsOf":        {"Estacions", "Estaciones", "Stations"},
	"lineTimes":         {"Horari i parades", "Horario y paradas", "Timetable and stops"},
	"lineTowns":         {"Pobles per on passa", "Pueblos por donde pasa", "Towns on the way"},
	"notices":           {"Avisos de l’operador", "Avisos del operador", "Notices from the operator"},
	"moreNotices":       {"I {n} avisos més.", "Y {n} avisos más.", "And {n} more notices."},
	"noTimetable":       {"No tenim l’horari publicat d’aquesta línia.", "No tenemos el horario publicado de esta línea.", "We do not have the published timetable of this line."},
	"lineSource":        {"Horari publicat per l’operador ({company}). Pot canviar per obres, vagues o festius.", "Horario publicado por el operador ({company}). Puede cambiar por obras, huelgas o festivos.", "Timetable published by the operator ({company}). It can change because of works, strikes or holidays."},
	"lineTitle":         {"{line}: horari i {stops} | {company}", "{line}: horario y {stops} | {company}", "{line}: timetable and {stops} | {company}"},
	"stops":             {"parades", "paradas", "stops"},
	"stations":          {"estacions", "estaciones", "stations"},
	"lineAbout":         {"Horari de {line}, de {company}.", "Horario de {line}, de {company}.", "Timetable of {line}, by {company}."},
	"aboutDay":          {" {day}: {deps}.", " {day}: {deps}.", " {day}: {deps}."},
	"aboutTowns":        {" Passa per {towns}.", " Pasa por {towns}.", " It serves {towns}."},
	"theLine":           {"la línia {code}, {name}", "la línea {code}, {name}", "line {code}, {name}"},
	"theBus":            {"el bus {name}", "el bus {name}", "the bus {name}"},
	"theTrain":          {"la línia {code}, {name}", "la línea {code}, {name}", "line {code}, {name}"},
	"nTowns":            {"{n} pobles més", "{n} pueblos más", "{n} more towns"},
	"stopTitle":         {"{stop}, {town}: pròximes sortides i horari | Arribo!", "{stop}, {town}: próximas salidas y horario | Arribo!", "{stop}, {town}: next departures and timetable | Arribo!"},
	"stopTitleOut":      {"{stop}: pròximes sortides i horari | Arribo!", "{stop}: próximas salidas y horario | Arribo!", "{stop}: next departures and timetable | Arribo!"},
	"stopAbout":         {"{kind} {stop}, a {town}. Hi passen {lines}. Pròximes sortides i horari d’avui.", "{kind} {stop}, en {town}. Pasan {lines}. Próximas salidas y horario de hoy.", "{kind} {stop}, in {town}. Served by {lines}. Next departures and today’s timetable."},
	"stopAbout1":        {"{kind} {stop}, a {town}. Hi passa {lines}. Pròximes sortides i horari d’avui.", "{kind} {stop}, en {town}. Pasa {lines}. Próximas salidas y horario de hoy.", "{kind} {stop}, in {town}. Served by {lines}. Next departures and today’s timetable."},
	"kind.bus":          {"Parada de bus", "Parada de bus", "Bus stop"},
	"kind.rail":         {"Estació de tren", "Estación de tren", "Train station"},
	"kind.metro":        {"Estació de metro", "Estación de metro", "Metro station"},
	"kind.tram":         {"Parada de tramvia", "Parada de tranvía", "Tram stop"},
	"kind.station":      {"Estació d’autobusos", "Estación de autobuses", "Bus station"},
	"outside":           {"fora de Catalunya", "fuera de Cataluña", "outside Catalonia"},
	"next":              {"Pròximes sortides", "Próximas salidas", "Next departures"},
	"nextSub":           {"Segons l’horari publicat.", "Según el horario publicado.", "From the published timetable."},
	"byTimetable":       {"horari", "horario", "timetable"},
	"noneLeft":          {"Avui ja no hi ha més sortides segons l’horari.", "Hoy ya no hay más salidas según el horario.", "No more departures today in the timetable."},
	"nextAfter":         {"Les següents, segons l’horari:", "Las siguientes, según el horario:", "The next ones, by the timetable:"},
	"noneToday":         {"Avui no hi ha sortides segons l’horari.", "Hoy no hay salidas según el horario.", "No departures today in the timetable."},
	"noneKnown":         {"No tenim l’horari publicat d’aquesta parada.", "No tenemos el horario publicado de esta parada.", "We do not have the published timetable of this stop."},
	"dayTimes":          {"Horari d’avui, {date}", "Horario de hoy, {date}", "Today’s timetable, {date}"},
	"endsHere":          {"Final de línia: aquí només s’hi baixa.", "Final de línea: aquí solo se baja.", "End of the line: only for getting off."},
	"approxTimes":       {"≈ Hores aproximades: l’operador només publica les d’algunes parades.", "≈ Horas aproximadas: el operador solo publica las de algunas paradas.", "≈ Approximate times: the operator only publishes those of some stops."},
	"standIn":           {"L’horari publicat no té dades d’aquest dia: mostrem el d’un altre dia.", "El horario publicado no tiene datos de este día: mostramos el de otro día.", "The published timetable has no data for this day: we show another day’s."},
	"endsBefore":        {"Avui acaben abans, a {to}: {times}", "Hoy terminan antes, en {to}: {times}", "Today these end earlier, at {to}: {times}"},
	"nearStops":         {"Altres parades a prop", "Otras paradas cerca", "Other stops nearby"},
	"metres":            {"{n} m", "{n} m", "{n} m"},
	"stopSource":        {"Horaris publicats per cada operador ({company}). Les sortides en directe surten quan l’operador en dona dades.", "Horarios publicados por cada operador ({company}). Las salidas en directo salen cuando el operador da datos.", "Timetables published by each operator ({company}). Live departures appear when the operator gives data."},
	"plan":              {"Com anar-hi", "Cómo ir", "Get there"},
	"planFrom":          {"Surt d’aquí", "Salir de aquí", "Start here"},
	"onMap":             {"Al mapa", "En el mapa", "On a map"},
	"townTitle":         {"Transport públic a {town}: línies, parades i horaris | Arribo!", "Transporte público en {town}: líneas, paradas y horarios | Arribo!", "Public transport in {town}: lines, stops and timetables | Arribo!"},
	"townHeading":       {"Transport públic a {town}", "Transporte público en {town}", "Public transport in {town}"},
	"townAbout":         {"{n} línies de bus i tren a {town} ({comarca}): {companies}. Parades, pròximes sortides i com anar a {places}.", "{n} líneas de bus y tren en {town} ({comarca}): {companies}. Paradas, próximas salidas y cómo ir a {places}.", "{n} bus and train lines in {town} ({comarca}): {companies}. Stops, next departures and how to get to {places}."},
	"townAbout1":        {"1 línia de transport públic a {town} ({comarca}): {companies}. Parades, pròximes sortides i com anar a {places}.", "1 línea de transporte público en {town} ({comarca}): {companies}. Paradas, próximas salidas y cómo ir a {places}.", "1 public transport line in {town} ({comarca}): {companies}. Stops, next departures and how to get to {places}."},
	"townAboutHere":     {"{n} línies de bus i tren a {town} ({comarca}): {companies}. Parades i pròximes sortides.", "{n} líneas de bus y tren en {town} ({comarca}): {companies}. Paradas y próximas salidas.", "{n} bus and train lines in {town} ({comarca}): {companies}. Stops and next departures."},
	"townSub":           {"{comarca} · {lines} · {stops}", "{comarca} · {lines} · {stops}", "{comarca} · {lines} · {stops}"},
	"nLines":            {"{n} línies", "{n} líneas", "{n} lines"},
	"nLines1":           {"1 línia", "1 línea", "1 line"},
	"nStops":            {"{n} parades", "{n} paradas", "{n} stops"},
	"nStops1":           {"1 parada", "1 parada", "1 stop"},
	"mainStops":         {"Parades principals", "Paradas principales", "Main stops"},
	"allStops":          {"Totes les parades", "Todas las paradas", "All the stops"},
	"moreStops":         {"I {n} parades més: busca-les pel nom a l’inici.", "Y {n} paradas más: búscalas por su nombre en el inicio.", "And {n} more stops: search for them by name on the home page."},
	"townLines":         {"Línies per empresa", "Líneas por empresa", "Lines by company"},
	"goTo":              {"Com anar a {to}", "Cómo ir a {to}", "How to get to {to}"},
	"direct":            {"Línies directes, sense transbord:", "Líneas directas, sin transbordo:", "Direct lines, without a change:"},
	"noDirect":          {"No hi ha cap línia directa.", "No hay ninguna línea directa.", "There is no direct line."},
	"planTrip":          {"Calcula el viatge a {to}", "Calcular el viaje a {to}", "Plan the trip to {to}"},
	"fromTo":            {"de {from} a {to}", "de {from} a {to}", "from {from} to {to}"},
	"mapOf":             {"Mapa de {town} amb les seves parades principals", "Mapa de {town} con sus paradas principales", "Map of {town} with its main stops"},
	"borders":           {"Límits municipals: Institut Cartogràfic i Geològic de Catalunya (CC BY 4.0).", "Límites municipales: Institut Cartogràfic i Geològic de Catalunya (CC BY 4.0).", "Municipal borders: Institut Cartogràfic i Geològic de Catalunya (CC BY 4.0)."},
	"townsTitle":        {"Transport públic per pobles i ciutats de Catalunya | Arribo!", "Transporte público por pueblos y ciudades de Cataluña | Arribo!", "Public transport by town in Catalonia | Arribo!"},
	"townsHeading":      {"Quins busos i trens hi ha al teu poble?", "¿Qué buses y trenes hay en tu pueblo?", "Which buses and trains serve your town?"},
	"townsAbout":        {"Els {n} pobles i ciutats de Catalunya amb bus, tren, metro o tramvia, per comarques: línies, parades i horaris.", "Los {n} pueblos y ciudades de Cataluña con bus, tren, metro o tranvía, por comarcas: líneas, paradas y horarios.", "The {n} towns of Catalonia with a bus, train, metro or tram, by county: lines, stops and timetables."},
	"d.0":               {"diumenge", "domingo", "Sunday"},
	"d.1":               {"dilluns", "lunes", "Monday"},
	"d.2":               {"dimarts", "martes", "Tuesday"},
	"d.3":               {"dimecres", "miércoles", "Wednesday"},
	"d.4":               {"dijous", "jueves", "Thursday"},
	"d.5":               {"divendres", "viernes", "Friday"},
	"d.6":               {"dissabte", "sábado", "Saturday"},
	"service.deduced":   {"Festiu: l’horari publicat no el té en compte. Mostrem el d’altres festius; confirma’l amb l’operador.", "Festivo: el horario publicado no lo tiene en cuenta. Mostramos el de otros festivos; confírmalo con el operador.", "Public holiday: the published timetable does not include it. We show the one of other holidays; check with the operator."},
	"service.unsure":    {"Festiu: l’horari publicat és el d’un dia normal i pot ser que no passi. Confirma’l amb l’operador.", "Festivo: el horario publicado es el de un día normal y puede que no pase. Confírmalo con el operador.", "Public holiday: the published timetable is the one of a normal day and it may not run. Check with the operator."},
	"service.reduced":   {"L’operador anuncia menys servei aquest dia: pot ser que no passi.", "El operador anuncia menos servicio este día: puede que no pase.", "The operator announces less service that day: it may not run."},
	"service.season":    {"L’operador encara no ha publicat les dates de l’horari d’estiu: mostrem el d’hivern.", "El operador aún no ha publicado las fechas del horario de verano: mostramos el de invierno.", "The operator has not published the dates of the summer timetable yet: we show the winter one."},
	"service.early":     {"Avui els últims busos surten abans i no en tenim l’hora: confirma’ls amb l’operador.", "Hoy los últimos buses salen antes y no tenemos la hora: confírmalos con el operador.", "Today the last buses leave earlier and we do not have the time: check with the operator."},
	"service.endsEarly": {"Avui els últims busos surten abans del que diu aquest horari.", "Hoy los últimos buses salen antes de lo que dice este horario.", "Today the last buses leave earlier than this timetable says."},
	"service.expired":   {"L’horari publicat ha caducat: pren-lo només com a orientació.", "El horario publicado ha caducado: tómalo solo como orientación.", "The published timetable has expired: take it only as a guide."},
	"service.ended":     {"L’horari publicat d’aquesta línia va acabar {date}.", "El horario publicado de esta línea terminó {date}.", "The published timetable of this line ended on {date}."},
	"service.noneUntil": {"Avui aquesta línia no circula. Hi torna {date}.", "Hoy esta línea no circula. Vuelve {date}.", "This line does not run today. It runs again on {date}."},
	"service.none":      {"Avui aquesta línia no circula.", "Hoy esta línea no circula.", "This line does not run today."},
	"notFound":          {"Aquesta pàgina no existeix. La línia o la parada pot haver canviat: busca-la a l’inici.", "Esta página no existe. La línea o la parada puede haber cambiado: búscala en el inicio.", "This page does not exist. The line or the stop may have changed: search for it on the home page."},
	"busy":              {"Un moment", "Un momento", "One moment"},
	"busyText":          {"Estem carregant els horaris. Torna-hi d’aquí a un parell de minuts.", "Estamos cargando los horarios. Vuelve en un par de minutos.", "We are loading the timetables. Try again in a couple of minutes."},
	"qr":                {"Codi QR d’aquesta parada", "Código QR de esta parada", "QR code of this stop"},
	"qrHint":            {"Imprimeix-lo o ensenya’l: obre aquesta pàgina.", "Imprímelo o enséñalo: abre esta página.", "Print it or show it: it opens this page."},
}

func (l pageLang) t(key string, fill ...string) string {
	v, ok := pageTexts[key]
	if !ok {
		return key
	}
	s := v[l]
	for i := 0; i+1 < len(fill); i += 2 {
		s = strings.ReplaceAll(s, "{"+fill[i]+"}", fill[i+1])
	}
	return s
}

// n picks the text for one or for several.
func (l pageLang) n(key string, n int) string {
	if n == 1 {
		return l.t(key + "1")
	}
	return l.t(key, "n", l.number(n))
}

func (l pageLang) number(n int) string {
	s := strconv.Itoa(n)
	if len(s) < 4 || l == pageEs && len(s) < 5 {
		return s
	}
	sep := "."
	if l == pageEn {
		sep = ","
	}
	return s[:len(s)-3] + sep + s[len(s)-3:]
}

// list is "a, b i c".
func (l pageLang) list(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := items[len(items)-1]
	and := l.t("and")
	if low := foldAccents(last); l == pageEs && (strings.HasPrefix(low, "i") || strings.HasPrefix(low, "hi")) {
		and = "e"
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + and + " " + last
}

var pageMonths = [3][12]string{
	{"de gener", "de febrer", "de març", "d’abril", "de maig", "de juny", "de juliol", "d’agost", "de setembre", "d’octubre", "de novembre", "de desembre"},
	{"de enero", "de febrero", "de marzo", "de abril", "de mayo", "de junio", "de julio", "de agosto", "de septiembre", "de octubre", "de noviembre", "de diciembre"},
	{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
}

// day is "dijous 24 de desembre".
func (l pageLang) day(d time.Time) string {
	name := l.t("d."+strconv.Itoa(int(d.Weekday()))) + " "
	return name + strconv.Itoa(d.Day()) + " " + pageMonths[l][d.Month()-1]
}

// dayISO is day for a YYYY-MM-DD date, with the year when it is not this one.
func (l pageLang) dayISO(iso string, now time.Time) string {
	d, err := time.ParseInLocation("2006-01-02", iso, madrid)
	if err != nil {
		return iso
	}
	s := l.day(d)
	if d.Year() != now.In(madrid).Year() {
		s += map[pageLang]string{pageCa: " de ", pageEs: " de ", pageEn: " "}[l] + strconv.Itoa(d.Year())
	}
	return s
}
