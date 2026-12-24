package main

// Sources that do not answer. A line whose buses and times come from one place
// alone looks empty when that place is down, and "no buses" would be false: the
// answers say so (feedDown on a line, sourceDown on a board) and the pages too.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// silentAfter is how long a source fails before the pages say so: one lost
// request is nothing.
const silentAfter = 3 * time.Minute

const (
	srcMoventis = "moventis"
	srcAmbApp   = "amb_app"
	srcSagales  = "sagales"
	srcGirona   = "girona"
	srcReus     = "reus"
	srcRubibus  = "rubibus"
	srcFigueres = "figueres"
	srcHife     = "HIFE"
	srcMonbus   = "Monbus"
)

var errNoAnswer = errors.New("no good answer")

type sourceHealth struct {
	mu      sync.Mutex
	failing map[string]time.Time // since when, without a good answer
	good    map[string]time.Time // the last good answer
}

var sourcesHealth = &sourceHealth{failing: map[string]time.Time{}, good: map[string]time.Time{}}

// note takes in how a request to a source ended. One that was given up says nothing.
func (h *sourceHealth) note(ctx context.Context, source string, err error, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil {
		delete(h.failing, source)
		h.good[source] = now
	} else if _, known := h.failing[source]; !known && !errors.Is(ctx.Err(), context.Canceled) {
		h.failing[source] = now
	}
}

// silent is whether a source fails now and its last good answer is too old to go
// by. Some are asked every few minutes only, so the first failure can be enough.
func (h *sourceHealth) silent(source string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, failing := h.failing[source]
	return failing && now.Sub(h.good[source]) >= silentAfter
}

// lineSources are the only sources of a bus line's positions. AMB's app knows
// where the buses of Moventis are, but not when they come: that is Moventis' alone.
func lineSources(agencyID, code string) []string {
	switch {
	case agencyID == movAgencyID || agencyID == movVallesAgencyID:
		return []string{srcMoventis, srcAmbApp}
	case isMovNapLiveAgency(agencyID) || agencyID == movLleidaAgencyID:
		return []string{srcMoventis}
	case agencyID == sagalesAgencyID:
		return []string{srcSagales}
	case isGironaAppBusLine(agencyID, code):
		return []string{srcGirona}
	case agencyID == reusAgencyID:
		return []string{srcReus}
	case agencyID == rubibusAgencyID:
		return []string{srcRubibus}
	case figueresBoard(agencyID, code):
		return []string{srcFigueres}
	case agencyID == atmUrbanAgencyID && strings.HasPrefix(code, "CAL-"):
		return []string{srcHife}
	case agencyID == atmUrbanAgencyID && strings.HasPrefix(code, "ABR-"):
		return []string{srcMonbus}
	}
	return nil
}

// lineSilent is whether nobody can tell now where the buses of a line are or,
// with times, when they come. Sagalés answers line by line (see noteSagalesAge).
func lineSilent(agencyID, code string, times bool, now time.Time) bool {
	from := lineSources(agencyID, code)
	for _, s := range from {
		// Only where AMB's app is asked at all does it answer for Moventis.
		if s == srcAmbApp && (times || ambVehLive.Load() == nil) {
			continue
		}
		if !sourcesHealth.silent(s, now) && !sourcesHealth.silent(s+"/"+code, now) {
			return false
		}
	}
	return len(from) > 0
}

// noteSilent marks a board that is empty because nobody answers, not because
// nothing is due.
func noteSilent(board *Obj, agencyID, code string, now time.Time) {
	if len(board.Arr("departures")) == 0 && lineSilent(agencyID, code, true, now) {
		board.Set("sourceDown", true)
	}
}
