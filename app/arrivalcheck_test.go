package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

var arrivalTestNow = time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC) // 9 in Madrid

func TestArrivalBins(t *testing.T) {
	if arrivalEdges[0] != -45 || arrivalEdges[arrivalBins-1] != 40 || arrivalEdges[arrivalBins] != 45 {
		t.Fatalf("edges %v", arrivalEdges)
	}
	for _, m := range []float64{-45, -44.9, -15, -5, -0.01, 0, 0.24, 4.99, 5, 14.99, 15, 44.9} {
		i, ok := arrivalBin(m)
		if !ok || arrivalEdges[i] > m || arrivalEdges[i+1] <= m {
			t.Errorf("%v in bin %d, %v", m, i, ok)
		}
	}
	for _, m := range []float64{-45.1, 45, math.NaN(), math.Inf(1)} {
		if _, ok := arrivalBin(m); ok {
			t.Errorf("%v counted", m)
		}
	}
}

func TestArrivalsAreComparedWithThePass(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	c := newArrivalCheck(path)
	for i := range int64(arrivalMinShown) {
		start := arrivalTestNow.Add(time.Duration(i) * time.Hour / 60)
		due := start.Unix() + 10*60
		// Said 10 minutes ahead by the board and the timetable, then again at 5.
		c.note("x", "bus", "stop", arrivalTimes{shown: due, timetable: due - 180}, start)
		c.note("x", "bus", "stop", arrivalTimes{ours: due + 60}, start)
		c.note("x", "bus", "stop", arrivalTimes{shown: due + 30}, start.Add(time.Minute))
		c.note("x", "bus", "stop", arrivalTimes{shown: due + 60}, start.Add(6*time.Minute))
		c.passed("x", "bus", "stop", float64(due+90))
		c.passed("x", "bus", "stop", float64(due+900)) // seen again: nothing to compare
	}
	check := func(c *arrivalCheck) {
		t.Helper()
		ops := c.report("").Arr("operators")
		if len(ops) != 1 {
			t.Fatalf("operators %v", ops)
		}
		o := ops[0].(*Obj)
		if o.Str("measuredWith") != "gps" || o.Arr("typicalByHour")[9] != 1.6 {
			t.Errorf("%s", toJSON(o))
		}
		rows := o.Arr("ahead")
		ten, five := rows[2].(*Obj), rows[1].(*Obj)
		if f := ten.ObjAt("shown"); f.Num("samples") != arrivalMinShown || f.Num("typicalMins") != 1.6 || f.Num("biasMins") != 1.6 {
			t.Errorf("10 ahead: %s", toJSON(ten))
		}
		if f := ten.ObjAt("timetable"); f.Num("typicalMins") != 4.6 {
			t.Errorf("timetable: %s", toJSON(ten))
		}
		if f := ten.ObjAt("ours"); f.Num("typicalMins") != 0.6 || ten.Get("operator") != nil {
			t.Errorf("ours: %s", toJSON(ten))
		}
		if f := five.ObjAt("shown"); f.Num("typicalMins") != 0.6 {
			t.Errorf("5 ahead: %s", toJSON(five))
		}
	}
	check(c)
	c.save(true)
	check(newArrivalCheck(path))
	if got := c.report("other").Arr("operators"); len(got) != 0 {
		t.Errorf("another operator: %v", got)
	}
}

func TestArrivalsWithoutPositionsAreKeptApart(t *testing.T) {
	c := newArrivalCheck("")
	for i := range int64(arrivalMinShown) {
		at := arrivalTestNow.Add(time.Duration(i) * time.Hour)
		due := at.Unix() + 5*60
		c.noteHinted("tram", "a", "stop", arrivalTimes{operator: due}, at)
		c.noteHinted("tram", "a", "stop", arrivalTimes{operator: due + 60}, at.Add(5*time.Minute))
		// Gone from the feed long before it was due: nobody knows.
		c.noteHinted("tram", "b", "stop", arrivalTimes{operator: due + 1200}, at.Add(15*time.Minute))
		c.closeHinted("tram", at.Add(6*time.Minute))
		if n := len(c.waits); n != 2 {
			t.Fatalf("closed too soon: %d waits", n)
		}
		c.closeHinted("tram", at.Add(19*time.Minute))
		if n := len(c.waits); n != 0 {
			t.Fatalf("%d left", n)
		}
	}
	ops := c.report("tram").Arr("operators")
	if len(ops) != 1 || ops[0].(*Obj).Str("agencyId") != "tram" || ops[0].(*Obj).Str("measuredWith") != "last_prediction" {
		t.Fatalf("%s", toJSON(c.report("tram")))
	}
	five := ops[0].(*Obj).Arr("ahead")[1].(*Obj)
	if f := five.ObjAt("operator"); f.Num("samples") != arrivalMinShown || f.Num("typicalMins") != 1.1 {
		t.Errorf("%s", toJSON(five))
	}
	if ten := ops[0].(*Obj).Arr("ahead")[2].(*Obj); ten.Get("operator") != nil {
		t.Errorf("a tram that vanished was compared: %s", toJSON(ten))
	}
}

func TestArrivalCountsAgeAndStayBounded(t *testing.T) {
	c := newArrivalCheck("")
	at := arrivalTestNow
	for i := range arrivalMaxWaits + 50 {
		c.note("x", "bus", numToString(float64(i)), arrivalTimes{shown: at.Unix() + 300}, at)
	}
	if len(c.waits) != arrivalMaxWaits {
		t.Fatalf("%d waits", len(c.waits))
	}
	for i := range 100 {
		c.passed("x", "bus", numToString(float64(i)), float64(at.Unix()+300))
	}
	n := func() (sum int) {
		for _, h := range c.by["x"].hours {
			if h != nil {
				h.each(func(_, _ int, e *arrivalErrs) {
					for _, v := range e {
						sum += int(v)
					}
				})
			}
		}
		return sum
	}
	if n() != 100 {
		t.Fatalf("%d counted", n())
	}
	c.passed("x", "bus", "100", float64(at.Add(8*24*time.Hour).Unix()))
	if n() != 50 {
		t.Errorf("a week later %d count", n())
	}
	var none *arrivalCheck
	none.note("x", "a", "b", arrivalTimes{shown: 1}, at)
	none.passed("x", "a", "b", 1)
	none.save(true)
	if len(none.report("").Arr("operators")) != 0 {
		t.Error("figures out of nothing")
	}
}
