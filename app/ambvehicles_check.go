package main

import (
	"log"
	"strings"
	"time"
)

// unusable notes an answer that says nothing, once for each reason.
func (p *ambVehPoller) unusable(err error) error {
	p.mu.Lock()
	changed := p.lastErr != err.Error()
	p.lastErr = err.Error()
	p.mu.Unlock()
	if changed {
		log.Printf("[AMB-GPS] poll failed: %v", err)
	}
	return err
}

// believed is what is wrong with the positions of an answer, if anything.
func (p *ambVehPoller) believed(at []LatLon, now time.Time) error {
	var said strings.Builder
	if len(at) > parkedMax(now) {
		for _, b := range at {
			said.WriteString(fmtCoordKey(b.Lat, b.Lon))
		}
	}
	switch {
	case allAtOnePoint(at, now):
		return errOnePlace
	case p.said.repeats("", said.String(), now):
		return errSameAnswer
	}
	return nil
}
