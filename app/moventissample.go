package main

// The Moventis lines from files another server saved, for the preview at
// dev.arribo.cat. moventis.es allows one request every ten seconds from an
// address and production makes them: here none is made. The lines, stops,
// paths, timetables and past speeds are real but old, there is no bus and no
// prediction, and the operator's name says what it is wherever it is shown.

import (
	"errors"
	"log"
	"net/http"
	"os"
	"slices"
)

// movNoNetwork refuses every request, so that no path of the poller's code
// can reach moventis.es over saved data.
type movNoNetwork struct{}

func (movNoNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("saved sample: moventis.es is not asked")
}

var movSampleHTTP = &http.Client{Transport: movNoNetwork{}}

func (p *movPoller) isSample() bool { return p != nil && p.client == movSampleHTTP }

// startMoventis follows Moventis live, or lists what was saved of it.
func startMoventis() (stop func()) {
	if os.Getenv("ARRIBO_MOVENTIS") != "1" && os.Getenv("ARRIBO_MOVENTIS_SAMPLE") == "1" {
		return startMoventisSample()
	}
	return startMoventisPoller()
}

// movSampleOperator is the operator as listed over saved data.
func movSampleOperator() operatorInfo {
	op := movOperator
	op.Name = "Moventis (mostra desada, no en directe)"
	op.ShortName = "Moventis (mostra)"
	op.Tier, op.Method = "timetable", "timetable"
	op.Source = "Mostra desada del web de Moventis (font no oficial): línies, parades, recorreguts i horaris. No hi ha busos ni previsions en directe."
	return op
}

// startMoventisSample lists every line of the saved files.
func startMoventisSample() (stop func()) {
	dir := movCacheDir()
	p := &movPoller{dir: dir, client: movSampleHTTP, sched: newMovSchedStore(dir), preds: map[[3]int]movPrediction{}, minGap: movMinGap}
	static := p.loadCache()
	if static == nil {
		log.Printf("[Moventis] no saved sample in the data folder: its lines are missing")
		return func() {}
	}
	live := movOperator
	movOperator = movSampleOperator()
	static = gencatEnrich(static)
	for id := range static.Lines {
		p.lineIDs = append(p.lineIDs, id)
	}
	slices.Sort(p.lineIDs)
	p.static = static
	static.publishCatalog(p.lineIDs)
	p.publish(static.FetchedAt)
	movLive.Store(p)
	log.Printf("[Moventis] %d lines from a sample saved on %s, not live (ARRIBO_MOVENTIS_SAMPLE=1)", len(p.lineIDs), static.FetchedAt.In(madrid).Format("2006-01-02"))
	return func() {
		movLive.CompareAndSwap(p, nil)
		rtCatalog.Delete(movAgencyID)
		movOperator = live
	}
}
