package main

func (l railLeg) displayLine() string {
	if l.DisplayLine != "" {
		return l.DisplayLine
	}
	return l.Line
}

type plannerRouteMeta struct {
	code        string
	displayCode string
}

// plannerRouteMetaByID builds a per-query GTFS route_id -> canonical catalog
// route metadata map for agency so railLegsQueryWithPlatforms can resolve
// colliding route short names (such as gencat_bus) without scanning rtCatalog
// per SQL row.
func plannerRouteMetaByID(agency string) map[string]plannerRouteMeta {
	v, ok := rtCatalog.Load(agency)
	if !ok {
		return nil
	}
	op, _ := v.(*rtCatalogOp)
	if op == nil || len(op.Lines) == 0 {
		return nil
	}
	var out map[string]plannerRouteMeta
	for _, r := range op.Lines {
		if r.Code == "" || len(r.RouteIDs) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]plannerRouteMeta, len(op.Lines))
		}
		meta := plannerRouteMeta{
			code:        r.Code,
			displayCode: r.DisplayCode,
		}
		for _, rid := range r.RouteIDs {
			if rid == "" {
				continue
			}
			if _, exists := out[rid]; !exists {
				out[rid] = meta
			}
		}
	}
	return out
}

// resolvePlannerLegRoute resolves a queried leg's GTFS route_id and projected
// short_name to its canonical catalog code and optional distinct display label.
// DisplayLine is left empty when it matches the canonical code.
func resolvePlannerLegRoute(routeMetaByID map[string]plannerRouteMeta, routeID, shortName string) (line, displayLine string) {
	line = shortName
	if meta, ok := routeMetaByID[routeID]; ok {
		line = meta.code
		disp := meta.code
		if meta.displayCode != "" && meta.displayCode != meta.code {
			disp = meta.displayCode
		} else if shortName != "" {
			disp = shortName
		}
		if disp != line {
			displayLine = disp
		}
	}
	return line, displayLine
}

// plannerLegCatalogInfo resolves a leg's catalog color and rider-facing display
// code from rtCatalog using its canonical line code.
func plannerLegCatalogInfo(agency, canonicalCode, displayLine string) (color any, lineCode string) {
	lineCode = displayLine
	if v, ok := rtCatalog.Load(agency); ok {
		if op, _ := v.(*rtCatalogOp); op != nil {
			for _, r := range op.Lines {
				if r.Code == canonicalCode {
					if r.Color != "" {
						color = r.Color
					}
					if lineCode == "" && r.DisplayCode != "" && r.DisplayCode != r.Code {
						lineCode = r.DisplayCode
					}
				}
			}
		}
	}
	if lineCode == "" {
		lineCode = canonicalCode
	}
	return color, lineCode
}
