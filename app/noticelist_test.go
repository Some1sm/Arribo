package main

import "time"

// listedAlerts are the notices that one operator adds to a list; nil when none.
func listedAlerts(add func(*noticeList, string, string), agency, line string, now time.Time) []any {
	l := newNoticeList(now)
	add(l, agency, line)
	if len(l.rows) == 0 {
		return nil
	}
	return l.json()
}
