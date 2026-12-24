package main

// Single values of a timetable, kept once read.

import (
	"context"
	"database/sql"
)

// lookupInt64 runs a one-value integer query with a bounded cache keyed by key.
// Negative values (specifically -1) represent cached misses.
func (t *rtTimetable) lookupInt64(ctx context.Context, key, query string, args ...any) (int64, bool) {
	t.mu.Lock()
	if v, hit := t.cache[key]; hit {
		t.mu.Unlock()
		return v, v >= 0
	}
	t.mu.Unlock()
	var val sql.NullInt64
	v := int64(-1)
	if t.db.QueryRowContext(ctx, query, args...).Scan(&val) == nil && val.Valid {
		v = val.Int64
	}
	if ctx.Err() != nil {
		return v, v >= 0 // not looked up: no answer to keep
	}
	t.mu.Lock()
	if t.cache == nil || len(t.cache) > 10000 { // bounded: a day's trips are far fewer
		t.cache = map[string]int64{}
	}
	t.cache[key] = v
	t.mu.Unlock()
	return v, v >= 0
}

// lookupString runs a one-value query with a bounded cache keyed by key.
func (t *rtTimetable) lookupString(ctx context.Context, key, q, arg string) string {
	t.mu.Lock()
	if t.names == nil {
		t.names = map[string]string{}
	}
	if v, hit := t.names[key]; hit {
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()
	var s sql.NullString
	_ = t.db.QueryRowContext(ctx, q, arg).Scan(&s)
	if ctx.Err() != nil {
		return s.String
	}
	t.mu.Lock()
	if len(t.names) > 50000 {
		t.names = map[string]string{}
	}
	t.names[key] = s.String
	t.mu.Unlock()
	return s.String
}
