package main

// Sagalés static metadata disk cache persistence.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type sagalesStaticCache struct {
	SavedAt     time.Time                `json:"savedAt"`
	Lines       map[int]*sagalesLineMeta `json:"lines"`
	StaticTried map[string]bool          `json:"staticTried"`
}

func sagalesCacheDir() string {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(appRoot, "data")
	}
	return filepath.Join(dataDir, "sagales")
}

func (p *sagalesPoller) cachePath() string {
	if p.cacheDir == "" {
		return ""
	}
	return filepath.Join(p.cacheDir, "static.json")
}

func (p *sagalesPoller) loadCache() int {
	path := p.cachePath()
	if path == "" {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var sc sagalesStaticCache
	if json.Unmarshal(b, &sc) != nil || len(sc.Lines) == 0 {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lines == nil {
		p.lines = map[int]*sagalesLineMeta{}
	}
	if p.byCode == nil {
		p.byCode = map[string][]int{}
	}
	if p.stopName == nil {
		p.stopName = map[string]string{}
	}
	if p.staticTried == nil {
		p.staticTried = map[string]bool{}
	}
	for k, v := range sc.StaticTried {
		if v {
			p.staticTried[k] = true
		}
	}
	loaded := 0
	seen := map[int]bool{}
	addLine := func(id int, lm *sagalesLineMeta) {
		if lm == nil || lm.Code == "" || seen[id] {
			return
		}
		seen[id] = true
		lm.RouteID = id
		for d := 0; d < 2; d++ {
			if dm := lm.Dirs[d]; dm != nil {
				dm.Alerts = nil // never resurrect stale alerts from disk
				for _, s := range dm.Stops {
					p.stopName[s.ID] = s.Name
				}
			}
		}
		p.lines[id] = lm
		up := strings.ToUpper(lm.Code)
		exists := false
		for _, eid := range p.byCode[up] {
			if eid == id {
				exists = true
				break
			}
		}
		if !exists {
			p.byCode[up] = append(p.byCode[up], id)
		}
		loaded++
	}
	// Preserve configured lineIDs order first so primary variants lead byCode[code].
	for _, id := range p.lineIDs {
		if lm := sc.Lines[id]; lm != nil {
			addLine(id, lm)
		}
	}
	if loaded > 0 {
		p.catalogVer++
	}
	return loaded
}

func (p *sagalesPoller) saveCache() {
	path := p.cachePath()
	if path == "" {
		return
	}
	var sc sagalesStaticCache
	hasLines := false
	func() {
		p.mu.RLock()
		defer p.mu.RUnlock()
		if len(p.lines) == 0 {
			return
		}
		hasLines = true
		sc = sagalesStaticCache{
			SavedAt:     time.Now(),
			Lines:       make(map[int]*sagalesLineMeta, len(p.lines)),
			StaticTried: make(map[string]bool, len(p.staticTried)),
		}
		for id, lm := range p.lines {
			if lm == nil {
				continue
			}
			cp := *lm
			for d := 0; d < 2; d++ {
				if lm.Dirs[d] != nil {
					dm := *lm.Dirs[d]
					dm.Alerts = nil
					cp.Dirs[d] = &dm
				}
			}
			sc.Lines[id] = &cp
		}
		for k, v := range p.staticTried {
			if v {
				sc.StaticTried[k] = true
			}
		}
	}()
	if !hasLines {
		return
	}

	_, _ = writeJSONAtomic(path, &sc)
}
