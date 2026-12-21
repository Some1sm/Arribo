package main

import (
	"testing"
	"time"
)

func TestMovSchedStoreRollingExpiryAndDayType(t *testing.T) {
	dir := t.TempDir()
	st := newMovSchedStore(dir)
	// First non-holiday weekday >= today at 15:00 Madrid (ExpiresAt stays > time.Now() on reload)
	tNow := time.Now().In(madrid)
	wed := time.Date(tNow.Year(), tNow.Month(), tNow.Day(), 15, 0, 0, 0, madrid)
	for movDayType(wed) != "wkd" {
		wed = wed.AddDate(0, 0, 1)
	}
	st.record(7018, []movStopETA{
		{LineID: 53, Dest: "Barcelona", Sched: []string{"15:59", "16:44"}},
	}, wed)
	// Second observation merges new times without losing earlier ones.
	st.record(7018, []movStopETA{
		{LineID: 53, Dest: "Barcelona", Sched: []string{"16:44", "17:29"}},
	}, wed.Add(30*time.Minute))

	got := st.lookup(53, 7018, wed.Add(2*time.Hour))
	if got == nil || len(got["Barcelona"]) != 3 {
		t.Fatalf("expected 3 merged times, got %v", got)
	}

	// Next Saturday after wed does not read Wednesday's weekday schedule.
	daysToSat := (int(time.Saturday) - int(wed.Weekday()) + 7) % 7
	if daysToSat == 0 {
		daysToSat = 7
	}
	sat := wed.AddDate(0, 0, daysToSat)
	if gotSat := st.lookup(53, 7018, sat); gotSat != nil {
		t.Fatalf("weekday schedule leaked into Saturday: %v", gotSat)
	}

	// Persists across restart.
	st.save(true)
	st2 := newMovSchedStore(dir)
	if got2 := st2.lookup(53, 7018, wed.Add(2*time.Hour)); got2 == nil || len(got2["Barcelona"]) != 3 {
		t.Fatalf("persisted reload lost schedule: %v", got2)
	}

	// Staggered TTL sits in [20h, 24h) and expires cleanly afterwards.
	ttl := movSchedTTL(7018)
	if ttl < 20*time.Hour || ttl >= 24*time.Hour {
		t.Fatalf("unexpected TTL %s", ttl)
	}
	if exp := st.lookup(53, 7018, wed.Add(25*time.Hour)); exp != nil {
		t.Fatalf("expected entry to expire after 25h, got %v", exp)
	}
}

func TestMovSchedStoreLookupForDayMidnightRolloverAndExpiry(t *testing.T) {
	st := newMovSchedStore("")
	// Friday 2026-11-27 (wkd) -> Saturday 2026-11-28 (sat).
	fri := time.Date(2026, 11, 27, 23, 0, 0, 0, madrid)
	sat := time.Date(2026, 11, 28, 0, 5, 0, 0, madrid)

	st.record(7018, []movStopETA{
		{LineID: 53, Dest: "Mataró", Sched: []string{"23:55"}},
	}, fri)
	st.record(7018, []movStopETA{
		{LineID: 53, Dest: "Mataró", Sched: []string{"23:40"}},
	}, sat)

	// After midnight on Saturday, lookupForDay(fri, sat) returns Friday's wkd
	// schedule while lookup(sat) returns Saturday's sat schedule.
	gotFri := st.lookupForDay(53, 7018, fri, sat)
	if len(gotFri["Mataró"]) != 1 || gotFri["Mataró"][0] != "23:55" {
		t.Fatalf("lookupForDay(fri, sat) = %v, want [23:55]", gotFri)
	}
	gotSat := st.lookup(53, 7018, sat)
	if len(gotSat["Mataró"]) != 1 || gotSat["Mataró"][0] != "23:40" {
		t.Fatalf("lookup(sat) = %v, want [23:40]", gotSat)
	}

	// Once Friday's entry expires, lookupForDay(fri, afterExpiry) returns nil
	// instead of substituting Saturday's schedule.
	if gotExp := st.lookupForDay(53, 7018, fri, fri.Add(25*time.Hour)); gotExp != nil {
		t.Fatalf("expired Friday lookupForDay returned %v, want nil", gotExp)
	}
}
