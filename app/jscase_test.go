package main

import "testing"

func TestJsUpper(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "ascii_fast_path", in: "hello, Arribo 123!", want: "HELLO, ARRIBO 123!"},
		{name: "ascii_already_upper", in: "MATARO L1", want: "MATARO L1"},
		{name: "non_ascii_standard_unicode", in: "mataró plaça d'època αβγ", want: "MATARÓ PLAÇA D'ÈPOCA ΑΒΓ"},
		{name: "sharp_s_multi_rune", in: "straße", want: "STRASSE"},
		{name: "ligatures_multi_rune", in: "\ufb00 \ufb01 \ufb02 \ufb03 \ufb04", want: "FF FI FL FFI FFL"},
		{name: "greek_and_latin_table_entries", in: "\u0149 \u0390 \u1e96", want: "\u02bcN \u0399\u0308\u0301 H\u0331"},
		{
			name: "invalid_utf8_preserved_verbatim",
			in:   string([]byte{'a', 0xff, 'b', 0xc3, 0x9f, 0x80, 'z'}),
			want: string([]byte{'A', 0xff, 'B', 'S', 'S', 0x80, 'Z'}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsUpper(tc.in); got != tc.want {
				t.Fatalf("jsUpper(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestJsLower(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "ascii_fast_path", in: "HELLO, Arribo 123!", want: "hello, arribo 123!"},
		{name: "non_ascii_standard_unicode", in: "MATARÓ PLAÇA D'ÈPOCA", want: "mataró plaça d'època"},
		{name: "dotted_I_table_entry", in: "\u0130STANBUL", want: "i\u0307stanbul"},
		{name: "other_table_entries", in: "\u1c89\ua7cb\ua7dc", want: "\u1c8a\u0264\u019b"},
		{
			name: "invalid_utf8_preserved_verbatim",
			in:   string([]byte{'A', 0xff, 0xc4, 0xb0, 0x80, 'Z'}),
			want: string([]byte{'a', 0xff, 'i', 0xcc, 0x87, 0x80, 'z'}),
		},
		{name: "greek_standalone_sigma", in: "Σ", want: "σ"},
		{name: "greek_initial_and_final_sigma", in: "ΣΟΦΟΣ", want: "σοφος"},
		{name: "greek_sigma_after_digits", in: "123Σ", want: "123σ"},
		{name: "greek_final_sigma_before_space", in: "ΟΔΟΣ 12", want: "οδος 12"},
		{name: "greek_final_sigma_with_case_ignorables", in: "Α'Σ.", want: "α'ς."},
		{name: "greek_final_sigma_with_combining_marks", in: "Α\u0301Σ\u0301", want: "α\u0301ς\u0301"},
		{name: "greek_medial_sigma_with_case_ignorables", in: "Α'Σ'Β", want: "α'σ'β"},
		{name: "greek_medial_sigma_with_combining_marks", in: "Α\u0301Σ\u0301Β", want: "α\u0301σ\u0301β"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsLower(tc.in); got != tc.want {
				t.Fatalf("jsLower(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFinalSigmaHelpers(t *testing.T) {
	t.Run("finalSigma_contexts", func(t *testing.T) {
		sigmaLen := len("Σ")
		cases := []struct {
			name string
			s    string
			idx  int
			want bool
		}{
			{name: "at_start", s: "ΣΑ", idx: 0, want: false},
			{name: "after_cased_at_end", s: "ΑΣ", idx: len("Α"), want: true},
			{name: "between_cased", s: "ΑΣΒ", idx: len("Α"), want: false},
			{name: "after_cased_and_ignorable_before_space", s: "Α:Σ· ", idx: len("Α:"), want: true},
			{name: "after_ignorable_only", s: "'Σ", idx: len("'"), want: false},
			{name: "after_cased_before_ignorable_and_cased", s: "ΑΣ'Β", idx: len("Α"), want: false},
			{name: "after_cased_before_ignorable_at_end", s: "ΑΣ\u2019", idx: len("Α"), want: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := finalSigma(tc.s, tc.idx, sigmaLen); got != tc.want {
					t.Fatalf("finalSigma(%q, %d, %d) = %v, want %v", tc.s, tc.idx, sigmaLen, got, tc.want)
				}
			})
		}
	})

	t.Run("isCased", func(t *testing.T) {
		cases := []struct {
			r    rune
			want bool
		}{
			{'A', true},       // Upper
			{'a', true},       // Lower
			{'\u01c5', true},  // Title (ǅ)
			{'\u00aa', true},  // Other_Lowercase (ª)
			{'\u2160', true},  // Other_Uppercase (Ⅰ)
			{'0', false},      // Digit
			{' ', false},      // Space
			{'.', false},      // Punctuation
			{'\u0301', false}, // Combining acute accent
		}
		for _, tc := range cases {
			if got := isCased(tc.r); got != tc.want {
				t.Fatalf("isCased(%U) = %v, want %v", tc.r, got, tc.want)
			}
		}
	})

	t.Run("caseIgnorable", func(t *testing.T) {
		cases := []struct {
			r    rune
			want bool
		}{
			{'\'', true},     // Explicit switch punctuation
			{'.', true},      // Explicit switch punctuation
			{':', true},      // Explicit switch punctuation
			{0x00B7, true},   // Middle dot
			{0x2019, true},   // Right single quotation mark
			{0xFF1A, true},   // Fullwidth colon
			{'\u0301', true}, // Mn (combining mark)
			{'\u20dd', true}, // Me (enclosing mark)
			{'\u200d', true}, // Cf (zero-width joiner)
			{'\u02b0', true}, // Lm (modifier letter)
			{'\u00a8', true}, // Sk (modifier symbol)
			{'A', false},     // Letter
			{' ', false},     // Space
			{'0', false},     // Digit
			{'-', false},     // Hyphen
		}
		for _, tc := range cases {
			if got := caseIgnorable(tc.r); got != tc.want {
				t.Fatalf("caseIgnorable(%U) = %v, want %v", tc.r, got, tc.want)
			}
		}
	})
}
