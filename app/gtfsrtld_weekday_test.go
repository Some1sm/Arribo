package main

import "testing"

// The letter in Renfe's commuter trip ids is the weekday, not a fixed "M".
func TestRenfeTripNumberAnyWeekday(t *testing.T) {
	for _, day := range "LMXJVSD" {
		id := "5156" + string(day) + "15916R11"
		if m := reStaticNumber.FindStringSubmatch(id); m == nil || m[1] != "15916" {
			t.Errorf("%s: no train number", id)
		}
	}
}
