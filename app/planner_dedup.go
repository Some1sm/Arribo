package main

import (
	"context"
	"strings"
	"sync"
	"time"
)

// isWebPolledBusOperator reports whether agencyID is a web-polled bus operator
// without a local GTFS SQLite timetable. These operators participate in
// rider-facing catalog deduplication (/api/lines, /api/search/stops,
// /api/nearby) but are excluded from /api/plan deduplication so their
// gencat_bus equivalents remain available to the journey planner.
func isWebPolledBusOperator(agencyID string) bool {
	return agencyID == movAgencyID || agencyID == sagalesAgencyID || agencyID == movVallesAgencyID
}

// plannerTTRoutes holds the set of GTFS route_ids and short_names present in
// an operator's local GTFS SQLite timetable.
type plannerTTRoutes struct {
	routeIDs   map[string]bool
	shortNames map[string]bool
}

func (tr *plannerTTRoutes) hasRoute(agencyID string, r rtRoute) bool {
	if tr == nil {
		return false
	}
	if agencyID == movLleidaAgencyID && isLleidaInterurbanCode(r.Code) {
		return tr.shortNames[r.Code]
	}
	if len(r.RouteIDs) > 0 {
		for _, rid := range r.RouteIDs {
			if tr.routeIDs[rid] {
				return true
			}
		}
		return false
	}
	if tr.shortNames[r.Code] || tr.routeIDs[r.Code] {
		return true
	}
	if disp := r.displayCode(); disp != "" && disp != r.Code && tr.shortNames[disp] {
		return true
	}
	return false
}

func loadPlannerTimetableRoutes(agencyID string) *plannerTTRoutes {
	tt, err := sharedRailTT.get(agencyID)
	if err != nil || tt == nil || tt.db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := tt.db.QueryContext(ctx, `SELECT route_id, COALESCE(NULLIF(short_name, ''), route_id) FROM routes`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	tr := &plannerTTRoutes{
		routeIDs:   map[string]bool{},
		shortNames: map[string]bool{},
	}
	for rows.Next() {
		var rid, shortName string
		if err := rows.Scan(&rid, &shortName); err != nil {
			return nil
		}
		rid = strings.TrimSpace(rid)
		shortName = strings.TrimSpace(shortName)
		if rid != "" {
			tr.routeIDs[rid] = true
		}
		if shortName != "" {
			tr.shortNames[shortName] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return tr
}

// plannerBusDedupSnapshot caches planner-scoped bus deduplication built only
// from dedicated bus routes backed by a loaded local GTFS SQLite timetable.
// Suppressions are keyed by exact GTFS route_id (from rtRoute.RouteIDs) so
// colliding gencat_bus short_name values never suppress unrelated town routes.
type plannerBusDedupSnapshot struct {
	key                string
	suppressedByCode   map[busDedupRouteKey]string    // (agencyID, routeCode) -> superseding operator ID
	suppressedRouteIDs map[string]map[string]struct{} // agencyID -> GTFS route_id -> {}
	suppressedFallback map[string]map[string]struct{} // agencyID -> routeCode -> {} (only when RouteIDs is empty)
}

func (s *plannerBusDedupSnapshot) isRouteSuppressed(agencyID string, r rtRoute) bool {
	if s == nil {
		return false
	}
	if len(r.RouteIDs) > 0 {
		if byID := s.suppressedRouteIDs[agencyID]; len(byID) > 0 {
			for _, rid := range r.RouteIDs {
				if _, ok := byID[rid]; ok {
					return true
				}
			}
			return false
		}
	}
	_, ok := s.suppressedByCode[busDedupRouteKey{agencyID: agencyID, routeCode: r.Code}]
	return ok
}

func (s *plannerBusDedupSnapshot) suppressedRouteSets(agencyID string) (map[string]struct{}, map[string]struct{}) {
	if s == nil {
		return nil, nil
	}
	return s.suppressedRouteIDs[agencyID], s.suppressedFallback[agencyID]
}

func (s *plannerBusDedupSnapshot) suppressedForAgency(agencyID string) map[string]struct{} {
	if s == nil {
		return nil
	}
	byID := s.suppressedRouteIDs[agencyID]
	byCode := s.suppressedFallback[agencyID]
	if len(byID) == 0 && len(byCode) == 0 {
		return nil
	}
	if len(byCode) == 0 {
		return byID
	}
	if len(byID) == 0 {
		return byCode
	}
	out := make(map[string]struct{}, len(byID)+len(byCode))
	for k := range byID {
		out[k] = struct{}{}
	}
	for k := range byCode {
		out[k] = struct{}{}
	}
	return out
}

var (
	plannerBusDedupMu    sync.RWMutex
	plannerBusDedupCache *plannerBusDedupSnapshot
)

func buildPlannerBusDedupSnapshot(key string, ops []operatorInfo, loaded []*rtCatalogOp) *plannerBusDedupSnapshot {
	snap := &plannerBusDedupSnapshot{
		key:                key,
		suppressedByCode:   map[busDedupRouteKey]string{},
		suppressedRouteIDs: map[string]map[string]struct{}{},
		suppressedFallback: map[string]map[string]struct{}{},
	}
	dedicatedBus := newDedicatedBusIndex()
	for i, info := range ops {
		if i >= len(loaded) || loaded[i] == nil {
			continue
		}
		if isWebPolledBusOperator(info.ID) {
			continue
		}
		op := loaded[i]
		var ttRoutes *plannerTTRoutes
		ttLoaded := false
		for _, r := range op.Lines {
			prof := op.Profiles[r.Code]
			if info.ID == movSarbusAgencyID && op.Profiles != nil && profileTotalStops(prof) == 0 {
				continue
			}
			disp := r.displayCode()
			mode := routeModeFor(info, disp)
			if mode != "bus" {
				continue
			}
			if winner, dup := busCatalogDuplicateSuperseder(info.ID, r.Code, disp, r.SubAgency, prof, dedicatedBus); dup {
				snap.suppressedByCode[busDedupRouteKey{agencyID: info.ID, routeCode: r.Code}] = winner
				if len(r.RouteIDs) > 0 {
					byID := snap.suppressedRouteIDs[info.ID]
					if byID == nil {
						byID = map[string]struct{}{}
						snap.suppressedRouteIDs[info.ID] = byID
					}
					for _, rid := range r.RouteIDs {
						if rid != "" {
							byID[rid] = struct{}{}
						}
					}
				} else {
					byCode := snap.suppressedFallback[info.ID]
					if byCode == nil {
						byCode = map[string]struct{}{}
						snap.suppressedFallback[info.ID] = byCode
					}
					byCode[r.Code] = struct{}{}
				}
				continue
			}
			if info.ID != gencatBusAgencyID {
				if !ttLoaded {
					ttRoutes = loadPlannerTimetableRoutes(info.ID)
					ttLoaded = true
				}
				if ttRoutes != nil && ttRoutes.hasRoute(info.ID, r) {
					recordDedicatedBus(dedicatedBus, info.ID, disp, prof)
				}
			}
		}
	}
	return snap
}

func getPlannerBusDedupSnapshotWithKey(key string, ops []operatorInfo, loaded []*rtCatalogOp) *plannerBusDedupSnapshot {
	plannerBusDedupMu.RLock()
	if plannerBusDedupCache != nil && plannerBusDedupCache.key == key {
		snap := plannerBusDedupCache
		plannerBusDedupMu.RUnlock()
		return snap
	}
	plannerBusDedupMu.RUnlock()

	snap := buildPlannerBusDedupSnapshot(key, ops, loaded)
	plannerBusDedupMu.Lock()
	plannerBusDedupCache = snap
	plannerBusDedupMu.Unlock()
	return snap
}

func getPlannerBusDedupSnapshotFor(ops []operatorInfo, loaded []*rtCatalogOp) *plannerBusDedupSnapshot {
	return getPlannerBusDedupSnapshotWithKey(busDedupCatalogKey(ops, loaded), ops, loaded)
}

func getPlannerBusDedupSnapshot() *plannerBusDedupSnapshot {
	ops := lineOperators()
	key, loaded := railRoutesCatalogKey(ops)
	return getPlannerBusDedupSnapshotWithKey(key, ops, loaded)
}
