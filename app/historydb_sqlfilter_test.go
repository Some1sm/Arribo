package main

// The service filter as it was before format 10: the ids to leave out, in a
// temporary table that SQL joins against. The tests use it to check the
// readers of historydb_rows.go against plain SQL over the views.

import "database/sql"

type serviceSQL struct{ visits, logs string }

func (r *dbReader) serviceFilter(o serviceFilterOpts) (serviceSQL, error) {
	lineCodes, lineIDs, buildDelayLogsScope := resolveServiceFilterScope(o)

	if o.tables == nil {
		o.tables = []string{"visits", "logs"}
	}
	idx, err := r.prepareRelinkIndex(o)
	if err != nil {
		return serviceSQL{}, err
	}
	exclude := func(name, table, tsCol, scopeSQL string, isVisits bool) (string, error) {
		filter := scopeSQL
		args := []any{o.since, o.until}
		if isVisits {
			if len(lineCodes) > 0 {
				filter = mataroAgencySQL + " AND line_code IN (" + sqlPlaceholders(len(lineCodes)) + ")"
				args = append(args, stringsToAny(lineCodes)...)
			}
		} else if len(lineCodes) > 0 || len(lineIDs) > 0 {
			var extraParams []any
			filter, extraParams = buildDelayLogsScope()
			args = append(args, extraParams...)
		}
		if o.hasMaxID {
			filter += " AND id <= ?"
			args = append(args, o.maxID)
		}
		if err := r.populateExcludedTable(name, table, tsCol, filter, args, isVisits, idx); err != nil {
			return "", err
		}
		return " AND id NOT IN (SELECT id FROM temp." + name + ")", nil
	}
	var out serviceSQL
	for _, t := range o.tables {
		if t == "visits" {
			if out.visits, err = exclude("excluded_visits", "stop_visits", "last_ts", mataroVisitsScopeSQL, true); err != nil {
				return out, err
			}
		}
	}
	for _, t := range o.tables {
		if t == "logs" {
			if out.logs, err = exclude("excluded_logs", "delay_logs", "timestamp", mataroScopeSQL, false); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// populateExcludedTable fills temp.<name> with the ids of the rows the
// statistics leave out.
func (r *dbReader) populateExcludedTable(tempName, table, tsCol, filterSQL string, args []any, isVisits bool, idx *anomalyIndex) error {
	firstTs := tsCol
	if isVisits {
		firstTs = "first_ts"
	}
	q := `SELECT id, vehicle_id, line_code, ` + firstTs + `, ` + tsCol + `, delay_mins, stop_name FROM ` + table +
		` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	return r.withDeferredTx(func() error {
		if err := r.exec("CREATE TEMP TABLE IF NOT EXISTS " + tempName + " (id INTEGER PRIMARY KEY)"); err != nil {
			return err
		}
		if err := r.exec("DELETE FROM temp." + tempName); err != nil {
			return err
		}
		rows, cancel, err := r.queryRows(q, args...)
		if err != nil {
			return err
		}
		defer cancel()
		defer rows.Close()
		var (
			ids                  []int64
			id                   int64
			vehicle, line, stop  sql.NullString
			first, last, delayed numScan
		)
		for rows.Next() {
			if err := rows.Scan(&id, &vehicle, &line, &first, &last, &delayed, &stop); err != nil {
				return err
			}
			excluded := false
			if vehicle.Valid && line.Valid {
				switch {
				case !isVisits:
					excluded = idx.hasCovering(vehicle.String, line.String, last.f)
				case first.valid:
					excluded = idx.hasOverlapping(vehicle.String, line.String, first.f, last.f)
				}
			}
			if excluded || isTelemetryAnomalyValues(last.valid && truthyNum(last.f), last.f, delayed.f, stop.String, nullStrToAny(line)) {
				ids = append(ids, id)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return r.execInts("INSERT INTO temp."+tempName+" (id) VALUES (?)", ids)
	})
}
