package main

// The walks to the first stop and from the last one along the streets. The search over
// all timetables takes them to be a quarter longer than the straight line; those of the
// trips it finds are then asked of the walking service (walkgeo.go), and when one is
// longer or shorter the search is done again with it. Without the service, or when it
// takes too long, they stay as estimated, and say so.

import (
	"context"
	"math"
	"sync"
	"time"
)

const (
	planWalkRounds    = 2                      // searches with walks measured
	planWalkMost      = 6                      // walks asked for one answer
	planWalkLeastM    = 150.0                  // of straight line: shorter ones are not worth asking
	planWalkWait      = 700 * time.Millisecond // for all of them
	railFurthestWalkM = 5000.0                 // the most the page lets one ask for
	planWalkOffSec    = 60.0                   // a walk this much longer or shorter is another trip
)

// measuredWalks are walks between a point and a stop, by the coordinates of both, in
// metres of the straight line that takes as long.
type measuredWalks map[[4]int32]float64

func walkEnds(aLat, aLon, bLat, bLon float64) [4]int32 {
	r := func(v float64) int32 { return int32(math.Round(v * 1e5)) }
	return [4]int32{r(aLat), r(aLon), r(bLat), r(bLon)}
}

func measuredWalksOf(args *Obj) measuredWalks {
	list := args.Arr("walks")
	out := make(measuredWalks, len(list))
	for _, v := range list {
		if l, ok := v.([]any); ok && len(l) == 5 {
			out[walkEnds(jsNumber(l[0]), jsNumber(l[1]), jsNumber(l[2]), jsNumber(l[3]))] = jsNumber(l[4])
		}
	}
	return out
}

func (w measuredWalks) of(lat, lon float64, stop *railStop, metres float64) float64 {
	if m, ok := w[walkEnds(lat, lon, stop.lat, stop.lon)]; ok {
		return m
	}
	return metres
}

// planWalk is one to measure: from the point to the stop, whichever way it is walked.
type planWalk struct {
	from, to []float64
	res      *walkResult
}

// endWalk is the walk at one end of an itinerary, with the point first.
func endWalk(it *Obj, key string) (w *Obj, point, stop []float64) {
	w = it.ObjAt(key)
	if w == nil {
		return nil, nil, nil
	}
	at := func(key string) []float64 {
		l := w.Arr(key)
		if len(l) != 2 {
			return nil
		}
		return []float64{jsNumber(l[0]), jsNumber(l[1])}
	}
	if key == "walkToFirstStop" {
		return w, at("from"), at("to")
	}
	return w, at("to"), at("from")
}

var endWalkKeys = []string{"walkToFirstStop", "walkFromLastStop"}

// planOnStreets asks for the journeys of args, and again when the walks along the
// streets are not as long as the straight line said.
func (s *Server) planOnStreets(ctx context.Context, args *Obj) ([]any, *Obj) {
	speed := orF(jsNumber(args.Get("walkingSpeed")), 80)
	ask := func() ([]any, *Obj) {
		data, err := s.historyQuery(ctx, "planRail", args, 12000)
		if err != nil {
			return nil, nil
		}
		o, _ := data.(*Obj)
		if o == nil {
			return nil, nil
		}
		return o.Arr("itineraries"), o
	}
	list, o := ask()
	if walkRouter.url == "" || o == nil {
		return list, o
	}
	known := map[[4]int32]*planWalk{}
	by := time.Now().Add(planWalkWait)
	var walks []any
	for range planWalkRounds {
		fresh := s.measureEnds(list, known, speed, by)
		again := false
		for _, w := range fresh {
			as := w.res.durationSeconds * speed / 60 / streetWalkDetour
			straight := distM(w.from[0], w.from[1], w.to[0], w.to[1])
			walks = append(walks, []any{w.from[0], w.from[1], w.to[0], w.to[1], as})
			again = again || math.Abs(walkSecsFor(as, speed)-walkSecsFor(straight, speed)) > planWalkOffSec
		}
		if !again {
			break
		}
		args.Set("walks", walks)
		better, found := ask()
		if found == nil {
			break
		}
		if len(better) == 0 && len(list) > 0 {
			// All of it is further than one wants to walk: with the long walk, saying so. Never
			// the trip found before, whose walk is not what it said.
			args.Set("maxWalkingDistance", railFurthestWalkM)
			if better, found = ask(); found == nil {
				return nil, o
			}
		}
		list, o = better, found
	}
	for _, v := range list {
		it, _ := v.(*Obj)
		for _, key := range endWalkKeys {
			if w, point, stop := endWalk(it, key); w != nil && len(point) == 2 && len(stop) == 2 {
				if m := known[walkEnds(point[0], point[1], stop[0], stop[1])]; m != nil && m.res != nil {
					drawWalk(it, w, m.res, key == "walkToFirstStop")
				}
			}
		}
	}
	return list, o
}

// measureEnds asks for the walks of these itineraries that are not known yet, and
// returns the ones answered in time. The others go on, for the next one who asks.
func (s *Server) measureEnds(list []any, known map[[4]int32]*planWalk, speed float64, by time.Time) []*planWalk {
	var todo []*planWalk
	for _, v := range list {
		it, _ := v.(*Obj)
		for _, key := range endWalkKeys {
			_, point, stop := endWalk(it, key)
			if len(point) != 2 || len(stop) != 2 || distM(point[0], point[1], stop[0], stop[1]) < planWalkLeastM {
				continue
			}
			id := walkEnds(point[0], point[1], stop[0], stop[1])
			if known[id] == nil && len(known) < planWalkMost {
				known[id] = &planWalk{from: point, to: stop}
				todo = append(todo, known[id])
			}
		}
	}
	if len(todo) == 0 {
		return nil
	}
	var mu sync.Mutex
	router := walkRouter
	answers := make([]*walkResult, len(todo))
	jobs := make(chan int, len(todo))
	for i := range todo {
		jobs <- i
	}
	close(jobs)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range min(len(todo), plannerWalkConcurrency) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				recoverRun("Planner:streets", func() {
					// Not the visitor's context: it is kept for an hour.
					res, err := router.route(context.Background(), todo[i].from, todo[i].to, speed, &walkBudget{remaining: 1})
					if err == nil && !res.approximate {
						mu.Lock()
						answers[i] = res
						mu.Unlock()
					}
				})
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	s.w.await(func() {
		select {
		case <-done:
		case <-time.After(time.Until(by)):
		}
	})
	mu.Lock()
	defer mu.Unlock()
	var out []*planWalk
	for i, w := range todo {
		if w.res = answers[i]; w.res != nil {
			out = append(out, w)
		}
	}
	return out
}

// drawWalk puts the way along the streets in an itinerary's walk.
func drawWalk(it, w *Obj, res *walkResult, there bool) {
	line := res.polyline
	if !there {
		line = make([]any, len(res.polyline))
		for i, p := range res.polyline {
			line[len(line)-1-i] = p
		}
	}
	was := jsNumber(w.Get("distanceMeters"))
	w.Set("distanceMeters", res.distanceMeters)
	w.Set("walkingMinutes", math.Max(1, math.Round(res.durationSeconds/60)))
	w.Set("durationSeconds", res.durationSeconds)
	w.Set("polyline", line)
	w.Set("source", res.source)
	w.Set("approximate", false)
	it.Set("walkingDistanceMeters", math.Max(0, jsNumber(it.Get("walkingDistanceMeters"))+res.distanceMeters-was))
}
