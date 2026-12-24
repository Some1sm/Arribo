package main

import (
	"context"
	"database/sql"
	"database/sql/driver"

	"arribo/internal/sqlitec"
)

// eachRow runs a query and calls fn for every row until it returns false,
// without building a value per column.
func eachRow(ctx context.Context, db *sql.DB, q string, args []any, fn func(*sqlitec.Row) bool) error {
	named := make([]driver.NamedValue, len(args))
	for i, a := range args {
		v, err := driver.DefaultParameterConverter.ConvertValue(a)
		if err != nil {
			return err
		}
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return withDriverConn(conn, func(c *sqlitec.Conn) error { return c.Each(ctx, q, named, fn) })
}
