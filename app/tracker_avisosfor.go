package main

// avisosFor is the notices of all that are in force, of a line or of them all.
func (t *MataroTracker) avisosFor(all []any, lineID any) []any {
	now := nowMs()
	active := []any{}
	for _, x := range all {
		a, _ := x.(*Obj)
		if a == nil {
			continue
		}
		if a.Get("active") == false {
			continue
		}
		if truthy(a.Get("expiresAt")) && newDate(a.Get("expiresAt")).Ms < float64(now) {
			a.Set("active", false)
			continue
		}
		if parseAvisoValidity(a.Get("title"), a.Get("description"), now).IsExpired {
			a.Set("active", false)
			continue
		}
		active = append(active, a)
	}
	if !truthy(lineID) {
		return active
	}
	cleanID := t.normalizeLineId(lineID)
	out := []any{}
	for _, x := range active {
		a := x.(*Obj)
		if a.Get("severity") != "warning" {
			continue
		}
		la, ok := a.Get("linesAffected").([]any)
		if !ok {
			continue
		}
		for _, l := range la {
			if s, ok := l.(string); ok && s == cleanID {
				out = append(out, a)
				break
			}
		}
	}
	return out
}
