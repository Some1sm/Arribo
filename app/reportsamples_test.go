package main

import (
	"fmt"
	"testing"
)

// One bus that was very late once is neither the worst stop nor the worst hour.
func TestThermometerNeedsEnoughVisits(t *testing.T) {
	h := newIsolatedTestHistoryDB(t)
	stops := l1Stops(t, "0")
	busy, quiet := stops[2], stops[4]
	atTen, atFive := testDayBaseMs(1, 10), testDayBaseMs(1, 17)
	insert := func(ts float64, veh, stop string, delay float64) {
		if _, err := h.run(`INSERT INTO delay_logs (timestamp, vehicle_id, line_id, line_code, direction, agency, agency_id, stop_id, stop_name, delay_mins, is_realtime, is_delayed)
			VALUES (?, ?, '1', 'L1', '0', 'Mataró Bus', 'mataro', ?, ?, ?, 1, 0)`, ts, veh, "id "+stop, stop, delay); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.withTx(func() error {
		for i := 0; i < 30; i++ {
			insert(atTen+float64(i)*1000, fmt.Sprintf("26%02d", i), busy, 4)
		}
		insert(atFive, "2690", quiet, 9)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rep := h.getJournalismReport(48.0, nil)
	if got := len(rep.Arr("rankingWorstStops")); got != 2 {
		t.Fatalf("%d bottlenecks, want both stops in the list: %s", got, toJSON(rep.Arr("allStopDelays")))
	}
	term := rep.ObjAt("termometre")
	if got := term.ObjAt("worstBottleneck"); got == nil || got.Str("stopName") != busy {
		t.Fatalf("worst stop = %s, want %s", toJSON(got), busy)
	}
	peaks := rep.Arr("peakHours")
	if len(peaks) == 0 || peaks[0].(*Obj).Num("avgDelay") != 4 {
		t.Fatalf("peak hours = %s", toJSON(peaks))
	}
	for _, p := range peaks {
		if p.(*Obj).Num("sampleCount") < minRateSamples {
			t.Fatalf("an hour of one bus is a peak: %s", toJSON(p))
		}
	}
}

// A quiet line has no worst stop and no largest delay, in any language.
func TestQuietLineHasNoWorstStop(t *testing.T) {
	h := newIsolatedTestHistoryDB(t)
	insertDelayRow(t, h, testDayBaseMs(1, 10), "2601", "1", "L1", "0", l1Stops(t, "0")[2], 1)
	sum := h.getDelayIncidents(O("hoursBack", 48.0, "lineCode", "L1", "minDelay", 5.0)).ObjAt("summary")
	if sum.Get("worstStop") != nil || sum.Get("maxDelayMins") != nil || sum.Num("worstStopCount") != 0 {
		t.Fatalf("summary = %s", toJSON(sum))
	}
}
