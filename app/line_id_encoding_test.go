package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestEncodedSlashLineIDRoutes(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("DATA_DIR", tmpDir)

	if err := os.MkdirAll(gtfsDir(), 0o755); err != nil {
		t.Fatalf("mkdir gtfs dir: %v", err)
	}

	zipPath := filepath.Join(tmpDir, "moventis_costa.zip")
	writeTestZip(t, zipPath, map[string]string{
		"agency.txt": "agency_id,agency_name,agency_url,agency_timezone\n" +
			"MC,Moventis Costa,http://example.com,Europe/Madrid\n",
		"routes.txt": "route_id,agency_id,route_short_name,route_long_name,route_type,route_color,route_text_color\n" +
			"431,MC,L1 LLO/BLA,Lloret - Blanes,3,0072CE,FFFFFF\n" +
			"432,MC,L2 BL/URBÀ,Blanes Urbà,3,E53935,FFFFFF\n",
		"trips.txt": "route_id,service_id,trip_id,trip_headsign,direction_id,shape_id\n" +
			"431,S1,T1,Blanes Renfe,0,SH1\n" +
			"432,S1,T2,Blanes Centre,0,SH2\n",
		"stops.txt": "stop_id,stop_name,stop_lat,stop_lon,location_type,parent_station\n" +
			"ST1,Estació Lloret,41.7000,2.8450,0,\n" +
			"ST2,Blanes Renfe,41.6740,2.7890,0,\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n" +
			"T1,08:00:00,08:00:00,ST1,1\n" +
			"T1,08:25:00,08:25:00,ST2,2\n" +
			"T2,09:00:00,09:00:00,ST1,1\n" +
			"T2,09:20:00,09:20:00,ST2,2\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\n" +
			"S1,1,1,1,1,1,1,1,20260101,20271231\n",
	})
	if code := runGtfsImport([]string{movCostaAgencyID, zipPath, gtfsTimetablePath(movCostaAgencyID)}); code != 0 {
		t.Fatalf("runGtfsImport(%s) = %d, want 0", movCostaAgencyID, code)
	}

	prevCatalog, hadPrev := rtCatalog.Load(movCostaAgencyID)
	rtCatalog.Store(movCostaAgencyID, &rtCatalogOp{
		AgencyID: movCostaAgencyID,
		Mode:     "bus",
		Lines: []rtRoute{
			{RouteIDs: []string{"431"}, Code: "L1 LLO/BLA", Name: "Lloret - Blanes", Color: "#0072CE", TextColor: "#FFFFFF", RouteType: 3},
			{RouteIDs: []string{"432"}, Code: "L2 BL/URBÀ", Name: "Blanes Urbà", Color: "#E53935", TextColor: "#FFFFFF", RouteType: 3},
		},
		Profiles: map[string]*rtLineProfile{
			"L1 LLO/BLA": {
				Code: "L1 LLO/BLA",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Blanes Renfe",
					Stops: []*rtLineStop{
						{ID: "ST1", Name: "Estació Lloret", Lat: 41.7000, Lon: 2.8450},
						{ID: "ST2", Name: "Blanes Renfe", Lat: 41.6740, Lon: 2.7890},
					},
				}},
			},
			"L2 BL/URBÀ": {
				Code: "L2 BL/URBÀ",
				Directions: []rtLineDirection{{
					DirectionID: 0,
					Headsign:    "Blanes Centre",
					Stops: []*rtLineStop{
						{ID: "ST1", Name: "Estació Lloret", Lat: 41.7000, Lon: 2.8450},
						{ID: "ST2", Name: "Blanes Renfe", Lat: 41.6740, Lon: 2.7890},
					},
				}},
			},
		},
	})
	t.Cleanup(func() {
		if hadPrev {
			rtCatalog.Store(movCostaAgencyID, prevCatalog)
		} else {
			rtCatalog.Delete(movCostaAgencyID)
		}
		sharedRailTT.close()
		lineScheduleCache.mu.Lock()
		lineScheduleCache.entries = map[string]lineScheduleCacheEntry{}
		lineScheduleCache.mu.Unlock()
	})

	s := newNetworkVehiclesTestServer(t, nil)

	// 1. Encoded slash route detail returns HTTP 200 with decoded line ID.
	rec := serveReq(s, http.MethodGet, "/api/line/moventis_costa%3AL1%20LLO%2FBLA?direction=0", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET encoded detail status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var detailResp struct {
		Success bool `json:"success"`
		Data    struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detailResp); err != nil {
		t.Fatalf("decode detail JSON: %v", err)
	}
	if !detailResp.Success || detailResp.Data.ID != "moventis_costa:L1 LLO/BLA" || detailResp.Data.Code != "L1 LLO/BLA" {
		t.Fatalf("unexpected detail payload: %+v", detailResp)
	}

	// 2. Encoded slash route schedule returns HTTP 200 with decoded line ID.
	schedRec := serveReq(s, http.MethodGet, "/api/line/moventis_costa%3AL1%20LLO%2FBLA/schedule", nil)
	if schedRec.Code != http.StatusOK {
		t.Fatalf("GET encoded schedule status = %d, want 200; body=%s", schedRec.Code, schedRec.Body.String())
	}
	var schedResp struct {
		Success bool `json:"success"`
		Data    struct {
			LineID string `json:"lineId"`
			Code   string `json:"code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(schedRec.Body.Bytes(), &schedResp); err != nil {
		t.Fatalf("decode schedule JSON: %v", err)
	}
	if !schedResp.Success || schedResp.Data.LineID != "moventis_costa:L1 LLO/BLA" || schedResp.Data.Code != "L1 LLO/BLA" {
		t.Fatalf("unexpected schedule payload: %+v", schedResp)
	}

	// 3. Encoded slash + non-ASCII UTF-8 route detail returns HTTP 200.
	utf8Rec := serveReq(s, http.MethodGet, "/api/line/moventis_costa%3AL2%20BL%2FURB%C3%80?direction=0", nil)
	if utf8Rec.Code != http.StatusOK {
		t.Fatalf("GET encoded UTF-8 detail status = %d, want 200; body=%s", utf8Rec.Code, utf8Rec.Body.String())
	}
	var utf8Resp struct {
		Success bool `json:"success"`
		Data    struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(utf8Rec.Body.Bytes(), &utf8Resp); err != nil {
		t.Fatalf("decode UTF-8 detail JSON: %v", err)
	}
	if !utf8Resp.Success || utf8Resp.Data.ID != "moventis_costa:L2 BL/URBÀ" || utf8Resp.Data.Code != "L2 BL/URBÀ" {
		t.Fatalf("unexpected UTF-8 detail payload: %+v", utf8Resp)
	}

	// 4. Unencoded slash splits the path segment and returns HTTP 404.
	unencodedRec := serveReq(s, http.MethodGet, "/api/line/moventis_costa:L1%20LLO/BLA", nil)
	if unencodedRec.Code != http.StatusNotFound {
		t.Fatalf("GET unencoded slash status = %d, want 404; body=%s", unencodedRec.Code, unencodedRec.Body.String())
	}
}
