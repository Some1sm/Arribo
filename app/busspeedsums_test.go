package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

// The file is read by the version before and the one after: written row by row,
// it is what encoding/json writes, and what that wrote still loads.
func TestBusSpeedFileFormat(t *testing.T) {
	week := speedWeek(time.Now())
	old := busSpeedFile{
		"gencat_bus|e1|0|" + week: {
			{`Av. "Catalunya" <1> & 2`, "Plaça de l'Estació", 2.0, 0.0, 5400.0, 900.0, 1100.0},
			{"B", "C\u2028\\", 1.0, 1.0, 0.0, -1.0, 0.0},
		},
		"amb_bus|M<1>|1|" + week: {{"A", "B", 3.0, 0.0, 123456789.0, -3.0, 61.0}},
		"amb_bus|M<1>|0|" + week: {{"A", "B", 4.0, 0.0, 10.0, 20.0, 30.0}},
	}
	want, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	dir := t.TempDir()
	from, to := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json")
	if err := os.WriteFile(from, want, 0o644); err != nil {
		t.Fatal(err)
	}
	s := newBusSpeedStore(from)
	s.path, s.dirty = to, true
	s.save(true)
	got, err := os.ReadFile(to)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("wrote\n%s\nwant\n%s", got, want)
	}
	var back busSpeedFile
	if err := json.Unmarshal(got, &back); err != nil || !reflect.DeepEqual(back, old) {
		t.Errorf("read back %v, %v", back, err)
	}
	sums, _ := newBusSpeedStore(to).sections("gencat_bus", "e1", time.Now())
	keys := []string{}
	for k, v := range sums {
		keys = append(keys, k.From+">"+k.To)
		if k.From == "B" && *v != (speedSum{Runs: 1, Held: 1, SchedSec: -1}) {
			t.Errorf("%+v", *v)
		}
	}
	slices.Sort(keys)
	if len(keys) != 2 || keys[1] != "B>C\u2028\\" {
		t.Errorf("sections %q", keys)
	}
}

func TestBusSumsLimit(t *testing.T) {
	b := newBusSums()
	one := speedKey{AgencyID: "a", Line: "1", From: "A", To: "B", Date: "2026-12-21"}
	two := one
	two.To = "C"
	if !b.add(one, speedSum{Runs: 1}, 1) || b.add(two, speedSum{Runs: 1}, 1) || !b.add(one, speedSum{Runs: 2}, 1) {
		t.Fatal("a full store takes more of what it has and nothing new")
	}
	if k, ok := b.find(one); !ok || b.m[k].runs != 3 || len(b.m) != 1 || len(b.texts) != 3 {
		t.Errorf("%+v, texts %q", b.m, b.texts)
	}
}

// A bus gone is forgotten at the next poll, however few are followed.
func TestBusSpeedsForgetsGoneBuses(t *testing.T) {
	s := newBusSpeedStore("")
	s.buses["a|1|gone|0"] = &speedTrip{t: 1000}
	s.buses["a|1|here|0"] = &speedTrip{t: 1000 + speedForgetSec}
	s.observe(context.Background(), []busFix{{agencyID: "a", line: "2", vehicle: "x", at: 1001 + speedForgetSec}})
	if len(s.buses) != 1 || s.buses["a|1|here|0"] == nil {
		t.Errorf("%v", s.buses)
	}
}
