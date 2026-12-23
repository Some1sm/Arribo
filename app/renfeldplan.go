package main

import "strings"

// reservedTrain reports whether a line's seats are booked in advance: every
// renfe_ld line but the regional ones (MD, MDV, MDZ). Their price is not known
// either, so the planner lists them apart (railplan_aside.go).
func reservedTrain(agency, line string) bool {
	return agency == renfeLDAgencyID && !strings.HasPrefix(line, "MD")
}
