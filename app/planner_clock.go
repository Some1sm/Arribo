package main

// withClock returns a copy of opt carrying a pre-captured request timestamp
// and validated departure instant from hPlan so evaluateJourneys does not
// re-read nowMs() across midnight or DST transitions.
func (opt planOptions) withClock(requestNowMs, departMs float64) planOptions {
	opt.requestNowMs = requestNowMs
	opt.hasRequestNowMs = true
	opt.departMs = departMs
	opt.hasDepartMs = true
	return opt
}

// resolveClock returns the request reference timestamp and departure instant.
// Callers that omit the pre-captured clock fields fall back to a single
// nowMs() read and requestedInstant evaluation.
func (opt planOptions) resolveClock() (now, start float64, err error) {
	if opt.hasRequestNowMs {
		now = opt.requestNowMs
	} else {
		now = float64(nowMs())
	}
	if opt.hasDepartMs {
		return now, opt.departMs, nil
	}
	start, err = requestedInstant(opt.departureDate, opt.departureTime, now)
	if err != nil {
		return 0, 0, err
	}
	return now, start, nil
}
