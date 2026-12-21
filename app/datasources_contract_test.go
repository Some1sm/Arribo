package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

type dataSourcesRow struct {
	LineNo       int
	OperatorCell string
	AgencyIDs    []string
	Code         string
	Flags        string
	StaticSource string
	LiveSource   string
	Tier         string
	Official     string
	PacingCache  string
}

var reBacktickToken = regexp.MustCompile("`([^`]+)`")

// parseDataSourcesActiveFeedsTable parses the Section 1 Markdown table in
// docs/DATA_SOURCES.md and returns each row plus a lookup map by agencyId.
func parseDataSourcesActiveFeedsTable(t *testing.T, markdown string) ([]dataSourcesRow, map[string]dataSourcesRow) {
	t.Helper()
	lines := strings.Split(markdown, "\n")
	inSection := false
	inTable := false
	headerSeen := false
	sepSeen := false

	var rows []dataSourcesRow
	byAgency := map[string]dataSourcesRow{}

	for idx, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "## 1.") {
			inSection = true
			continue
		}
		if inSection && strings.HasPrefix(line, "## ") {
			break
		}
		if !inSection {
			continue
		}
		if !strings.HasPrefix(line, "|") {
			if inTable {
				break
			}
			continue
		}
		inTable = true
		cells := splitMarkdownTableRow(line)
		if !headerSeen {
			headerSeen = true
			if len(cells) != 8 {
				t.Fatalf("docs/DATA_SOURCES.md:%d: expected 8 table columns, got %d", idx+1, len(cells))
			}
			continue
		}
		if !sepSeen {
			sepSeen = true
			continue
		}
		if len(cells) != 8 {
			t.Fatalf("docs/DATA_SOURCES.md:%d: expected 8 cells, got %d: %q", idx+1, len(cells), line)
		}

		ids := extractRowAgencyIDs(cells[0])
		if len(ids) == 0 {
			t.Fatalf("docs/DATA_SOURCES.md:%d: failed to extract any agencyId from %q", idx+1, cells[0])
		}

		row := dataSourcesRow{
			LineNo:       idx + 1,
			OperatorCell: cells[0],
			AgencyIDs:    ids,
			Code:         cells[1],
			Flags:        cells[2],
			StaticSource: cells[3],
			LiveSource:   cells[4],
			Tier:         cells[5],
			Official:     cells[6],
			PacingCache:  cells[7],
		}
		rows = append(rows, row)
		for _, id := range ids {
			if prev, exists := byAgency[id]; exists {
				t.Fatalf("docs/DATA_SOURCES.md:%d: duplicate agencyId %q (already defined on line %d)", row.LineNo, id, prev.LineNo)
			}
			byAgency[id] = row
		}
	}

	if len(rows) == 0 {
		t.Fatal("docs/DATA_SOURCES.md: parsed 0 rows from Section 1 active feeds table")
	}
	return rows, byAgency
}

func splitMarkdownTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// extractRowAgencyIDs extracts all backticked agencyId tokens from the trailing
// parenthesized ID list in column 0 (after the bold operator name "**...**").
// This supports multi-agency rows such as TRAM (`tram_tbx`, `tram_tbs`) and
// Catalonia Urban Networks while ignoring prose backticks inside the bold title.
func extractRowAgencyIDs(operatorCell string) []string {
	target := operatorCell
	if endBold := strings.LastIndex(operatorCell, "**"); endBold >= 0 {
		target = operatorCell[endBold+2:]
	}
	matches := reBacktickToken.FindAllStringSubmatch(target, -1)
	ids := make([]string, 0, len(matches))
	for _, m := range matches {
		id := strings.TrimSpace(m[1])
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func formatDurationDoc(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d m", int(d/time.Minute))
	}
	return fmt.Sprintf("%d s", int(d/time.Second))
}

func TestDataSourcesContract(t *testing.T) {
	docPath := filepath.Join("..", "docs", "DATA_SOURCES.md")
	rawBytes, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", docPath, err)
	}
	docText := string(rawBytes)
	_, byAgency := parseDataSourcesActiveFeedsTable(t, docText)

	t.Run("AgencyIDParity", func(t *testing.T) {
		expected := map[string]bool{
			mataroAgency.ID:      true,
			movOperator.ID:       true,
			sagalesOperator.ID:   true,
			movVallesOperator.ID: true,
		}
		for _, op := range allGTFSFeedOperators() {
			expected[op.ID] = true
		}

		var missingInDoc []string
		for id := range expected {
			if _, ok := byAgency[id]; !ok {
				missingInDoc = append(missingInDoc, id)
			}
		}
		var extraInDoc []string
		for id := range byAgency {
			if !expected[id] {
				extraInDoc = append(extraInDoc, id)
			}
		}
		sort.Strings(missingInDoc)
		sort.Strings(extraInDoc)
		if len(missingInDoc) > 0 || len(extraInDoc) > 0 {
			t.Fatalf("docs/DATA_SOURCES.md agencyId drift: missing in doc=%v, extra/stale in doc=%v", missingInDoc, extraInDoc)
		}
	})

	t.Run("DefaultRtSourcesFlagsAndCadences", func(t *testing.T) {
		t.Setenv("ARRIBO_RENFE_MAP", "1")
		t.Setenv("ARRIBO_AMB", "1")
		t.Setenv("ARRIBO_TRAM", "1")
		t.Setenv("TRAM_CLIENT_ID", "contract-test-id")
		t.Setenv("TRAM_CLIENT_SECRET", "contract-test-secret")
		t.Setenv("ARRIBO_TMB", "1")
		t.Setenv("TMB_APP_ID", "contract-test-app")
		t.Setenv("TMB_APP_KEY", "contract-test-key")
		t.Setenv("ARRIBO_GIRONA", "1")
		t.Setenv("ARRIBO_MOVENTIS_ALL", "1")
		t.Setenv("NAP_API_KEY", "contract-test-nap")
		t.Setenv("ARRIBO_GENCAT_BUS", "1")
		t.Setenv("ARRIBO_TARRAGONA", "1")
		t.Setenv("ARRIBO_REUS", "1")
		t.Setenv("ARRIBO_CATALONIA_URBAN", "1")

		srcs := defaultRtSources()
		if len(srcs) == 0 {
			t.Fatal("defaultRtSources returned empty slice")
		}

		bySrc := map[string]rtSource{}
		for _, src := range srcs {
			bySrc[src.AgencyID] = src
			row, ok := byAgency[src.AgencyID]
			if !ok {
				t.Errorf("defaultRtSources agency %q missing from docs/DATA_SOURCES.md", src.AgencyID)
				continue
			}
			if !strings.Contains(row.Flags, "`ARRIBO_GTFSRT=1`") {
				t.Errorf("docs/DATA_SOURCES.md:%d (%s): Flag(s) cell %q must include `ARRIBO_GTFSRT=1`", row.LineNo, src.AgencyID, row.Flags)
			}
		}

		// Rodalies polling cadence (30 s vehicles and trips).
		rodSrc := bySrc["renfe_rodalies"]
		rodRow := byAgency["renfe_rodalies"]
		if rodSrc.vehicleEvery != rodSrc.tripEvery {
			t.Fatalf("expected renfe_rodalies vehicleEvery (%v) == tripEvery (%v)", rodSrc.vehicleEvery, rodSrc.tripEvery)
		}
		wantRodPoll := fmt.Sprintf("%s poll", formatDurationDoc(rodSrc.vehicleEvery))
		if !strings.Contains(rodRow.PacingCache, wantRodPoll) {
			t.Errorf("docs/DATA_SOURCES.md:%d (renfe_rodalies): Pacing/Cache %q missing %q", rodRow.LineNo, rodRow.PacingCache, wantRodPoll)
		}

		// FGC polling cadences (30 s vehicles, 90 s trips, 3 m GeoTren) and metadata host.
		fgcSrc := bySrc["fgc"]
		fgcRow := byAgency["fgc"]
		wantFgcVeh := fmt.Sprintf("%s vehicles", formatDurationDoc(fgcSrc.vehicleEvery))
		wantFgcTrip := fmt.Sprintf("%s trips", formatDurationDoc(fgcSrc.tripEvery))
		wantFgcGeo := fmt.Sprintf("%s GeoTren", formatDurationDoc(fgcGeotrenEvery))
		for _, token := range []string{wantFgcVeh, wantFgcTrip, wantFgcGeo} {
			if !strings.Contains(fgcRow.PacingCache, token) {
				t.Errorf("docs/DATA_SOURCES.md:%d (fgc): Pacing/Cache %q missing %q", fgcRow.LineNo, fgcRow.PacingCache, token)
			}
		}
		for _, rawMetaURL := range []string{fgcRidershipBaseURL, fgcAccessBaseURL} {
			parsed, err := url.Parse(rawMetaURL)
			if err != nil || parsed.Host == "" {
				t.Fatalf("invalid FGC metadata URL %q: %v", rawMetaURL, err)
			}
			if !strings.Contains(fgcRow.StaticSource, parsed.Host) {
				t.Errorf("docs/DATA_SOURCES.md:%d (fgc): Static/Schedule Source %q missing metadata host %q", fgcRow.LineNo, fgcRow.StaticSource, parsed.Host)
			}
		}

		// AMB polling cadences (60 s GTFS-RT, 20 s GPS).
		ambSrc := bySrc[ambAgencyID]
		ambRow := byAgency[ambAgencyID]
		wantAmbRT := fmt.Sprintf("%d s GTFS-RT", int(ambSrc.tripEvery/time.Second))
		wantAmbGPS := fmt.Sprintf("%s GPS", formatDurationDoc(ambVehGap))
		for _, token := range []string{wantAmbRT, wantAmbGPS} {
			if !strings.Contains(ambRow.PacingCache, token) {
				t.Errorf("docs/DATA_SOURCES.md:%d (amb): Pacing/Cache %q missing %q", ambRow.LineNo, ambRow.PacingCache, token)
			}
		}

		// Girona background poller (12 s) and cache TTL (20 s).
		girRow := byAgency[gironaAgencyID]
		for _, token := range []string{
			fmt.Sprintf("%s background poll", formatDurationDoc(gironaPollStep)),
			fmt.Sprintf("%s cache", formatDurationDoc(gironaCacheTTL)),
		} {
			if !strings.Contains(girRow.PacingCache, token) {
				t.Errorf("docs/DATA_SOURCES.md:%d (girona): Pacing/Cache %q missing %q", girRow.LineNo, girRow.PacingCache, token)
			}
		}

		// Reus background poller (12 s) and cache TTL (25 s).
		reuRow := byAgency[reusAgencyID]
		for _, token := range []string{
			fmt.Sprintf("%s background poll", formatDurationDoc(reusPollStep)),
			fmt.Sprintf("%s cache", formatDurationDoc(reusCacheTTL)),
		} {
			if !strings.Contains(reuRow.PacingCache, token) {
				t.Errorf("docs/DATA_SOURCES.md:%d (reus_transport): Pacing/Cache %q missing %q", reuRow.LineNo, reuRow.PacingCache, token)
			}
		}
	})

	t.Run("RouteCountsAndHubBudgets", func(t *testing.T) {
		sagRow := byAgency[sagalesAgencyID]
		wantSagCount := fmt.Sprintf("%d Catalonia routes", len(sagalesDefaultLines))
		if !strings.Contains(sagRow.StaticSource, wantSagCount) {
			t.Errorf("docs/DATA_SOURCES.md:%d (sagales): Static/Schedule Source %q missing %q", sagRow.LineNo, sagRow.StaticSource, wantSagCount)
		}

		lleRow := byAgency[movLleidaAgencyID]
		if !strings.Contains(lleRow.StaticSource, "14 urban routes") {
			t.Errorf("docs/DATA_SOURCES.md:%d (moventis_lleida): Static/Schedule Source %q missing %q", lleRow.LineNo, lleRow.StaticSource, "14 urban routes")
		}
		wantHubBudget := fmt.Sprintf("≤ %d hub budget", movVallesMaxHubs)
		if !strings.Contains(lleRow.LiveSource, wantHubBudget) {
			t.Errorf("docs/DATA_SOURCES.md:%d (moventis_lleida): Live Source %q missing %q", lleRow.LineNo, lleRow.LiveSource, wantHubBudget)
		}

		valRow := byAgency[movVallesAgencyID]
		wantVallesHubBudget := fmt.Sprintf("≤ %d-hub budget", movVallesMaxHubs)
		if !strings.Contains(valRow.LiveSource, wantVallesHubBudget) {
			t.Errorf("docs/DATA_SOURCES.md:%d (moventis_valles): Live Source %q missing %q", valRow.LineNo, valRow.LiveSource, wantVallesHubBudget)
		}

		reuRow := byAgency[reusAgencyID]
		if !strings.Contains(reuRow.StaticSource, "19 routes") {
			t.Errorf("docs/DATA_SOURCES.md:%d (reus_transport): Static/Schedule Source %q missing %q", reuRow.LineNo, reuRow.StaticSource, "19 routes")
		}
	})

	t.Run("LiveDelaysPersistenceDisclosure", func(t *testing.T) {
		wantDays := fmt.Sprintf("%d-day", int(liveDelayMaxAge/(24*time.Hour)))
		wantSave := formatDurationDoc(liveDelaySaveEvery)

		for _, op := range liveDelayOperators() {
			row, ok := byAgency[op.ID]
			if !ok {
				t.Errorf("liveDelayOperators entry %q missing from docs/DATA_SOURCES.md", op.ID)
				continue
			}
			for _, token := range []string{"live_delays.json", wantDays, wantSave} {
				if !strings.Contains(row.PacingCache, token) {
					t.Errorf("docs/DATA_SOURCES.md:%d (%s): Pacing/Cache %q missing %q", row.LineNo, op.ID, row.PacingCache, token)
				}
			}
		}

		// TRAM must explicitly distinguish skipping SQLite history.db from 7-day live_delays.json.
		for _, tramID := range []string{tramTbxAgencyID, tramTbsAgencyID} {
			tramRow := byAgency[tramID]
			if !strings.Contains(tramRow.PacingCache, "history.db") || !strings.Contains(tramRow.PacingCache, "live_delays.json") {
				t.Errorf("docs/DATA_SOURCES.md:%d (%s): Pacing/Cache %q must clarify history.db vs live_delays.json", tramRow.LineNo, tramID, tramRow.PacingCache)
			}
		}
	})

	t.Run("BusGapsPersistenceDisclosure", func(t *testing.T) {
		wantDays := fmt.Sprintf("%d-day", int(busGapRetention/(24*time.Hour)))
		wantSave := formatDurationDoc(busGapSaveEvery)

		var busGapIDs []string
		for id := range byAgency {
			if isBusGapStoreAgency(id) {
				busGapIDs = append(busGapIDs, id)
			}
		}
		sort.Strings(busGapIDs)
		if len(busGapIDs) == 0 {
			t.Fatal("expected at least one isBusGapStoreAgency entry in docs/DATA_SOURCES.md")
		}

		for _, id := range busGapIDs {
			row := byAgency[id]
			for _, token := range []string{"noHistory", "bus_gaps.json", wantDays, wantSave} {
				if !strings.Contains(row.PacingCache, token) {
					t.Errorf("docs/DATA_SOURCES.md:%d (%s): Pacing/Cache %q missing %q", row.LineNo, id, row.PacingCache, token)
				}
			}
		}

		var retentionNote string
		for _, line := range strings.Split(docText, "\n") {
			if strings.Contains(line, "Retention note") {
				retentionNote = line
				break
			}
		}
		if retentionNote == "" {
			t.Fatal("docs/DATA_SOURCES.md: missing Retention note line")
		}
		for _, token := range append([]string{"bus_gaps.json", wantDays, wantSave}, busGapIDs...) {
			if !strings.Contains(retentionNote, token) {
				t.Errorf("docs/DATA_SOURCES.md: Retention note %q missing %q", retentionNote, token)
			}
		}
	})

	t.Run("SecondaryMetadataAndNoStalePrecedence", func(t *testing.T) {
		movRow := byAgency[movAgencyID]
		if !strings.Contains(movRow.PacingCache, "noHistory") {
			t.Errorf("docs/DATA_SOURCES.md:%d (moventis): Pacing/Cache %q missing %q", movRow.LineNo, movRow.PacingCache, "noHistory")
		}
		for _, mod := range []string{"`app/moventisalerts.go`", "`app/moventisgencat.go`"} {
			if !strings.Contains(movRow.Code, mod) {
				t.Errorf("docs/DATA_SOURCES.md:%d (moventis): Code %q missing %q", movRow.LineNo, movRow.Code, mod)
			}
		}

		ambRow := byAgency[ambAgencyID]
		if strings.Contains(ambRow.StaticSource, "AMB Sud") {
			t.Errorf("docs/DATA_SOURCES.md:%d (amb): Static/Schedule Source %q must not contain stale %q precedence claim", ambRow.LineNo, ambRow.StaticSource, "AMB Sud")
		}

		optionalFlags := map[string][]string{
			mataroAgency.ID:   {"ARRIBO_SPECIAL_LINES", "MATARO_SIRI_ACCOUNT_ID", "MATARO_SIRI_ACCOUNT_KEY"},
			sagalesAgencyID:   {"ARRIBO_SAGALES_LINES"},
			movAgencyID:       {"ARRIBO_MOVENTIS_LINES"},
			movLleidaAgencyID: {"optional `ARRIBO_MOVENTIS_VALLES=1`"},
			gencatBusAgencyID: {"ARRIBO_AMB_VEHICLES", "AMB_API_KEY"},
		}
		for agencyID, tokens := range optionalFlags {
			row := byAgency[agencyID]
			for _, token := range tokens {
				if !strings.Contains(row.Flags, token) {
					t.Errorf("docs/DATA_SOURCES.md:%d (%s): Flag(s) %q missing %q", row.LineNo, agencyID, row.Flags, token)
				}
			}
		}
	})
}
