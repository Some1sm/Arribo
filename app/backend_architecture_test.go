package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	backendBaselineFile         = "backend_guardrail_baseline.json"
	backendBaselineRel          = "app/backend_guardrail_baseline.json"
	backendDefaultMaxLines      = 950
	backendDefaultRatchetMargin = 20
)

type backendGuardrailBaseline struct {
	MaxLines      int            `json:"maxLines"`
	RatchetMargin int            `json:"ratchetMargin"`
	GoMaxLines    map[string]int `json:"goMaxLines"`
}

// countFileLines counts lines deterministically across LF and CRLF endings,
// matching test/frontend_architecture_test.js.
func countFileLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	return strings.Count(text, "\n") + 1
}

// walkNonTestGoFiles returns sorted repo-relative paths ("app/...") for all
// non-test Go source files under appDir (excluding *_test.go).
func walkNonTestGoFiles(appDir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != appDir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(appDir, path)
		if err != nil {
			return err
		}
		files = append(files, "app/"+filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	return files, nil
}

// auditBackendArchitecture checks every non-test Go file under appDir against
// the ratcheting line-count baseline and returns actionable violation messages.
func auditBackendArchitecture(appDir string, baseline backendGuardrailBaseline) ([]string, error) {
	maxLines := baseline.MaxLines
	if maxLines <= 0 {
		maxLines = backendDefaultMaxLines
	}
	ratchetMargin := baseline.RatchetMargin
	if ratchetMargin < 0 {
		ratchetMargin = backendDefaultRatchetMargin
	}

	files, err := walkNonTestGoFiles(appDir)
	if err != nil {
		return nil, err
	}

	var errs []string
	seen := make(map[string]struct{}, len(files))

	for _, rel := range files {
		seen[rel] = struct{}{}
		abs := filepath.Join(appDir, filepath.FromSlash(strings.TrimPrefix(rel, "app/")))
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		actual := countFileLines(data)

		if capLines, ok := baseline.GoMaxLines[rel]; ok {
			if actual > capLines {
				errs = append(errs, fmt.Sprintf(
					"Go baseline file grew: %s has %d lines (baseline ceiling: %d). "+
						"Split or trim this file instead of raising the baseline.",
					rel, actual, capLines,
				))
			} else if capLines-actual > ratchetMargin {
				var hint string
				if actual <= maxLines {
					hint = fmt.Sprintf("remove %q from %s (now <= %d lines)", rel, backendBaselineRel, maxLines)
				} else {
					hint = fmt.Sprintf("lower %q in %s from %d to %d", rel, backendBaselineRel, capLines, actual)
				}
				errs = append(errs, fmt.Sprintf(
					"Go baseline ratchet required: %s dropped to %d lines "+
						"(more than %d lines below ceiling %d); %s.",
					rel, actual, ratchetMargin, capLines, hint,
				))
			}
		} else if actual > maxLines {
			errs = append(errs, fmt.Sprintf(
				"New oversized Go file: %s has %d lines (limit: %d). "+
					"Split into smaller modules <= %d lines.",
				rel, actual, maxLines, maxLines,
			))
		}
	}

	capKeys := make([]string, 0, len(baseline.GoMaxLines))
	for rel := range baseline.GoMaxLines {
		capKeys = append(capKeys, rel)
	}
	slices.Sort(capKeys)

	for _, rel := range capKeys {
		if _, ok := seen[rel]; !ok {
			errs = append(errs, fmt.Sprintf(
				"Stale Go baseline entry: %s no longer exists; remove it from %s.",
				rel, backendBaselineRel,
			))
		}
	}

	return errs, nil
}

func TestBackendArchitectureGuardrails(t *testing.T) {
	raw, err := os.ReadFile(backendBaselineFile)
	if err != nil {
		t.Fatalf("missing baseline file %s: %v", backendBaselineRel, err)
	}

	var baseline backendGuardrailBaseline
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatalf("invalid JSON in %s: %v", backendBaselineRel, err)
	}
	if baseline.MaxLines != backendDefaultMaxLines {
		t.Fatalf("%s maxLines must be %d, got %d", backendBaselineRel, backendDefaultMaxLines, baseline.MaxLines)
	}
	if baseline.RatchetMargin != backendDefaultRatchetMargin {
		t.Fatalf("%s ratchetMargin must be %d, got %d", backendBaselineRel, backendDefaultRatchetMargin, baseline.RatchetMargin)
	}

	errs, err := auditBackendArchitecture(".", baseline)
	if err != nil {
		t.Fatalf("auditBackendArchitecture failed: %v", err)
	}
	if len(errs) > 0 {
		t.Fatalf("Backend architecture guardrail violations:\n- %s", strings.Join(errs, "\n- "))
	}

	t.Logf("Repository passes Go file-size guardrails (%d baseline caps, maxLines=%d, ratchetMargin=%d)",
		len(baseline.GoMaxLines), baseline.MaxLines, baseline.RatchetMargin)
}

func writeGoFixture(t *testing.T, dir, rel, content string) {
	t.Helper()
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func makeGoLines(n int, sep string) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(n * 8)
	b.WriteString("package main")
	b.WriteString(sep)
	for i := 1; i < n; i++ {
		b.WriteString("// ok")
		b.WriteString(sep)
	}
	return b.String()
}

func hasViolation(errs []string, substrings ...string) bool {
	for _, msg := range errs {
		matched := true
		for _, sub := range substrings {
			if !strings.Contains(msg, sub) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func TestBackendArchitectureGuardrailModes(t *testing.T) {
	t.Run("clean fixture passes and ignores test files", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines: map[string]int{
				"app/big.go":       1100,
				"app/margin_ok.go": 1050,
			},
		}
		writeGoFixture(t, tmpDir, "big.go", makeGoLines(1100, "\n"))
		writeGoFixture(t, tmpDir, "margin_ok.go", makeGoLines(1030, "\n")) // exactly 20 lines below cap
		writeGoFixture(t, tmpDir, "at_limit.go", makeGoLines(950, "\n"))
		writeGoFixture(t, tmpDir, "huge_test.go", makeGoLines(1500, "\n")) // *_test.go excluded

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(errs) != 0 {
			t.Fatalf("expected clean fixture to pass, got: %v", errs)
		}
	})

	t.Run("adding 1 line to a baselined file fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines: map[string]int{
				"app/big.go": 1100,
			},
		}
		writeGoFixture(t, tmpDir, "big.go", makeGoLines(1101, "\n"))

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasViolation(errs, "Go baseline file grew", "app/big.go", "1101", "1100") {
			t.Fatalf("expected +1 line baseline growth error, got: %v", errs)
		}
	})

	t.Run("creating a 951-line unbaselined file fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines:    map[string]int{},
		}
		writeGoFixture(t, tmpDir, "too_big.go", makeGoLines(951, "\n"))

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasViolation(errs, "New oversized Go file", "app/too_big.go", "951", "950") {
			t.Fatalf("expected 951-line oversized file error, got: %v", errs)
		}
	})

	t.Run("shrinking a baselined file by 21 lines requires lowering cap", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines: map[string]int{
				"app/big.go": 1100,
			},
		}
		writeGoFixture(t, tmpDir, "big.go", makeGoLines(1079, "\n"))

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasViolation(errs,
			"Go baseline ratchet required",
			"app/big.go",
			"1079",
			`lower "app/big.go" in app/backend_guardrail_baseline.json from 1100 to 1079`,
		) {
			t.Fatalf("expected lower-cap ratchet error, got: %v", errs)
		}
	})

	t.Run("shrinking a baselined file to <= 950 requires removing entry", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines: map[string]int{
				"app/big.go": 1000,
			},
		}
		writeGoFixture(t, tmpDir, "big.go", makeGoLines(940, "\n"))

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasViolation(errs,
			"Go baseline ratchet required",
			"app/big.go",
			"940",
			`remove "app/big.go" from app/backend_guardrail_baseline.json (now <= 950 lines)`,
		) {
			t.Fatalf("expected remove-entry ratchet error, got: %v", errs)
		}
	})

	t.Run("deleted baselined file reports stale entry", func(t *testing.T) {
		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines: map[string]int{
				"app/deleted.go": 1100,
			},
		}

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasViolation(errs, "Stale Go baseline entry", "app/deleted.go", "app/backend_guardrail_baseline.json") {
			t.Fatalf("expected stale baseline entry error, got: %v", errs)
		}
	})

	t.Run("LF and CRLF line counting are identical", func(t *testing.T) {
		cases := []struct {
			name string
			lf   string
			crlf string
			want int
		}{
			{name: "empty", lf: "", crlf: "", want: 0},
			{name: "single newline", lf: "\n", crlf: "\r\n", want: 1},
			{name: "no trailing newline", lf: "a\nb", crlf: "a\r\nb", want: 2},
			{name: "trailing newline", lf: "a\nb\n", crlf: "a\r\nb\r\n", want: 2},
			{name: "trailing blank line", lf: "a\n\n", crlf: "a\r\n\r\n", want: 2},
		}
		for _, tc := range cases {
			if got := countFileLines([]byte(tc.lf)); got != tc.want {
				t.Errorf("%s (LF): got %d, want %d", tc.name, got, tc.want)
			}
			if got := countFileLines([]byte(tc.crlf)); got != tc.want {
				t.Errorf("%s (CRLF): got %d, want %d", tc.name, got, tc.want)
			}
		}

		tmpDir := t.TempDir()
		baseline := backendGuardrailBaseline{
			MaxLines:      950,
			RatchetMargin: 20,
			GoMaxLines:    map[string]int{},
		}
		writeGoFixture(t, tmpDir, "crlf_ok.go", makeGoLines(950, "\r\n"))
		writeGoFixture(t, tmpDir, "crlf_over.go", makeGoLines(951, "\r\n"))

		errs, err := auditBackendArchitecture(tmpDir, baseline)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(errs) != 1 || !hasViolation(errs, "app/crlf_over.go", "951", "950") {
			t.Fatalf("expected only crlf_over.go to fail with 951 lines, got: %v", errs)
		}
	})
}
