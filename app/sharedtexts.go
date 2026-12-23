package main

// The catalogs repeat the same stops on many lines, and a decoder gives every
// repetition its own copy. What stays in memory is kept once.

import (
	"database/sql"
	"slices"
	"strings"
)

// textsOnce gives the first copy seen of each text.
type textsOnce map[string]string

func (t textsOnce) of(s string) string {
	if first, ok := t[s]; ok {
		return first
	}
	t[s] = s
	return s
}

// stopsOnce collects the stops of trips, which share them: a stop is never
// changed once it is in a profile.
type stopsOnce struct {
	byTrip map[string][]*rtLineStop
	known  map[string]*rtLineStop
	row    rtLineStop
}

// add reads a row of trip id, stop id, name, lat, lon and code.
func (c *stopsOnce) add(rows *sql.Rows) error {
	var tripID string
	s := &c.row
	var lat, lon sql.NullFloat64
	if err := rows.Scan(&tripID, &s.ID, &s.Name, &lat, &lon, &s.StopCode); err != nil {
		return err
	}
	if !lat.Valid || !lon.Valid { // a station without coordinates cannot be drawn
		return nil
	}
	first, ok := c.known[s.ID]
	if !ok {
		s.Name = spaceName(s.Name)
		s.StopCode = strings.TrimSpace(s.StopCode)
		s.Lat, s.Lon = lat.Float64, lon.Float64
		kept := *s
		first = &kept
		c.known[s.ID] = first
	}
	c.byTrip[tripID] = append(c.byTrip[tripID], first)
	return nil
}

// trips returns the stops without the room their lists had left for more.
func (c *stopsOnce) trips() map[string][]*rtLineStop {
	for id, stops := range c.byTrip {
		c.byTrip[id] = slices.Clone(stops)
	}
	return c.byTrip
}

func (dm *sagalesDirMeta) compact(texts textsOnce) {
	dm.Stops, dm.Coords = slices.Clone(dm.Stops), slices.Clone(dm.Coords)
	for i := range dm.Stops {
		s := &dm.Stops[i]
		s.ID, s.Code, s.Name = texts.of(s.ID), texts.of(s.Code), texts.of(s.Name)
	}
}
