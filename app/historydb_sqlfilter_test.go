package main

// The service filter as it was before format 10: the ids to leave out, in a
// temporary table that SQL joins against. The tests use it to check the
// readers of historydb_rows.go against plain SQL over the views.

import (
	"database/sql"
	"strings"
)

const csvFilterInsertBatchSize = 500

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
		if _, _, err := r.populateExcludedTable(name, table, tsCol, filter, args, isVisits, idx, 0); err != nil {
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

func (r *dbReader) insertExcludedBatch(tempName string, chunk []int64) error {
	var qb strings.Builder
	qb.WriteString("INSERT INTO temp.")
	qb.WriteString(tempName)
	qb.WriteString(" (id) VALUES ")
	args := make([]any, len(chunk))
	for i, id := range chunk {
		if i > 0 {
			qb.WriteByte(',')
		}
		qb.WriteString("(?)")
		args[i] = id
	}
	return r.exec(qb.String(), args...)
}

func (r *dbReader) populateExcludedTable(tempName, table, tsCol, filterSQL string, args []any, isVisits bool, idx *anomalyIndex, maxRetainIDs int) ([]int64, bool, error) {
	var q string
	if isVisits {
		q = `SELECT id, vehicle_id, line_code, first_ts, last_ts, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	} else {
		q = `SELECT id, vehicle_id, line_code, timestamp, delay_mins, stop_name FROM ` + table +
			` WHERE ` + tsCol + ` >= ? AND ` + tsCol + ` <= ?` + filterSQL
	}
	var (
		retained  []int64
		overLimit bool
	)
	err := r.withDeferredTx(func() error {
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
			batch                                  = make([]int64, 0, csvFilterInsertBatchSize)
			retain                                 = maxRetainIDs > 0
			excludedCount                          int
			idVal                                  int64
			vehNS, lineNS, stopNS, lastLineNS      sql.NullString
			firstTsVal, lastTsVal, tsVal, delayVal numScan
			lastLineAny                            any
			lineCacheInit                          bool
		)
		for rows.Next() {
			if isVisits {
				err = rows.Scan(&idVal, &vehNS, &lineNS, &firstTsVal, &lastTsVal, &delayVal, &stopNS)
			} else {
				err = rows.Scan(&idVal, &vehNS, &lineNS, &tsVal, &delayVal, &stopNS)
			}
			if err != nil {
				return err
			}
			if !lineCacheInit || lineNS != lastLineNS {
				lastLineNS, lastLineAny, lineCacheInit = lineNS, nullStrToAny(lineNS), true
			}
			excluded := false
			if isVisits {
				if vehNS.Valid && lineNS.Valid && firstTsVal.valid {
					excluded = idx.hasOverlapping(vehNS.String, lineNS.String, firstTsVal.f, lastTsVal.f)
				}
				if !excluded {
					excluded = isTelemetryAnomalyValues(lastTsVal.valid && truthyNum(lastTsVal.f), lastTsVal.f, delayVal.f, stopNS.String, lastLineAny)
				}
			} else {
				if vehNS.Valid && lineNS.Valid {
					excluded = idx.hasCovering(vehNS.String, lineNS.String, tsVal.f)
				}
				if !excluded {
					excluded = isTelemetryAnomalyValues(tsVal.valid && truthyNum(tsVal.f), tsVal.f, delayVal.f, stopNS.String, lastLineAny)
				}
			}
			if !excluded {
				continue
			}
			excludedCount++
			if retain {
				if excludedCount <= maxRetainIDs {
					retained = append(retained, idVal)
				} else {
					retained = nil
					retain = false
					overLimit = true
				}
			}
			batch = append(batch, idVal)
			if len(batch) >= csvFilterInsertBatchSize {
				if err := r.insertExcludedBatch(tempName, batch); err != nil {
					return err
				}
				batch = batch[:0]
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) > 0 {
			if err := r.insertExcludedBatch(tempName, batch); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return retained, overLimit, nil
}
