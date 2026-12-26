package main

// Lines whose operator runs the Sunday timetable on a public holiday that falls
// on a Saturday, while the Generalitat's file has their Saturday one. The file
// cannot tell: there are few such days in it, and a line such as the N-81 does
// run its Saturday timetable then. So these are written down, each checked
// against the times its operator published for that day.

import (
	"context"
	"encoding/json"
	"strings"
)

// saturdayHolidayLine is one line, as each of our two copies of the file has it.
type saturdayHolidayLine struct {
	moventis  string // code in the bundled gencat_casas.json
	shortName string // routes.short_name in the whole file
	longName  string // how routes.long_name begins
}

var saturdayHolidayLines = []saturdayHolidayLine{
	// moventis.es on Saturday 26 December 2026: Hospital 08:15, 11:15, 14:15,
	// 17:15 and 20:15, where the file has a bus every 90 minutes from 06:45.
	{moventis: "C-10", shortName: "L0498", longName: "(C10)"},
}

// ownServiceMark ends the name of a service that only one line has. In the file
// a service is a calendar that lines of several companies share: changing a day
// of it would change them all.
const ownServiceMark = "@"

func (l saturdayHolidayLine) service(id string) string {
	if strings.HasSuffix(id, ownServiceMark+l.moventis) {
		return id
	}
	return id + ownServiceMark + l.moventis
}

func ownSaturdayService(id string) bool { return strings.Contains(id, ownServiceMark) }

// ownServices gives those lines services of their own in the bundled file.
func (g *gcData) ownServices() {
	for _, s := range saturdayHolidayLines {
		for i := range g.Lines {
			if g.Lines[i].Code != s.moventis {
				continue
			}
			for _, d := range g.Lines[i].Directions {
				for t := range d.Trips {
					id := d.Trips[t].Service.String()
					if svc, ok := g.Services[id]; ok {
						g.Services[s.service(id)] = svc
						d.Trips[t].Service = json.Number(s.service(id))
					}
				}
			}
		}
	}
}

// ownServices does it in an imported timetable. Done again, it changes nothing.
func ownServices(ctx context.Context, db dbRunner) error {
	for _, s := range saturdayHolidayLines {
		mark := ownServiceMark + s.moventis
		const trips = ` FROM trips WHERE route_id IN (SELECT route_id FROM routes WHERE short_name = ?2 AND long_name LIKE ?3 || '%')
		  AND service_id NOT LIKE '%' || ?1`
		for _, q := range []string{
			`INSERT INTO calendar SELECT agency_id, service_id || ?1, monday, tuesday, wednesday, thursday, friday, saturday, sunday, start_date, end_date
			  FROM calendar WHERE service_id IN (SELECT service_id` + trips + `)`,
			`INSERT INTO calendar_dates SELECT agency_id, service_id || ?1, date, exception_type
			  FROM calendar_dates WHERE service_id IN (SELECT service_id` + trips + `)`,
			`UPDATE trips SET service_id = service_id || ?1 WHERE rowid IN (SELECT rowid` + trips + `)`,
		} {
			if _, err := db.ExecContext(ctx, q, mark, s.shortName, s.longName); err != nil {
				return err
			}
		}
	}
	return nil
}
