package main

// ECMAScript value coercions, coordinate parsers, float formatting, and string helpers.

import (
	"bytes"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

func isNullish(v any) bool {
	if v == nil {
		return true
	}
	_, u := v.(undefinedT)
	return u
}

func isUndef(v any) bool {
	_, u := v.(undefinedT)
	return u
}

// truthy is JavaScript ToBoolean.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil, undefinedT:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		return x != ""
	default:
		return true
	}
}

// or is JavaScript a || b.
func or(a, b any) any {
	if truthy(a) {
		return a
	}
	return b
}

// coalesce is JavaScript a ?? b.
func coalesce(a, b any) any {
	if isNullish(a) {
		return b
	}
	return a
}

func toF(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

// jsNumber is JavaScript Number(v).
func jsNumber(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case undefinedT:
		return math.NaN()
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		return stringToNumber(x)
	case []any:
		if len(x) == 0 {
			return 0
		}
		if len(x) == 1 {
			return jsNumber(jsString(x[0]))
		}
		return math.NaN()
	default:
		return math.NaN()
	}
}

func isJSWhite(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func jsTrim(s string) string { return strings.TrimFunc(s, isJSWhite) }

// stringToNumber is ECMAScript StringToNumber.
func stringToNumber(s string) float64 {
	t := jsTrim(s)
	if t == "" {
		return 0
	}
	if len(t) > 2 && t[0] == '0' {
		base := 0
		switch t[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			n := new(big.Int)
			if _, ok := n.SetString(t[2:], base); !ok {
				return math.NaN()
			}
			f, _ := new(big.Float).SetInt(n).Float64()
			return f
		}
	}
	switch t {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	// StrDecimalLiteral: digits, optional fraction, optional exponent. Go's
	// ParseFloat also accepts "inf", "nan", hex floats and underscores; refuse those.
	for _, c := range t {
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

// parseFloatJS is JavaScript parseFloat(String(v)).
func parseFloatJS(v any) float64 {
	if f, ok := toF(v); ok {
		// parseFloat(String(n)) round-trips every finite number.
		return f
	}
	s := strings.TrimLeftFunc(jsString(v), isJSWhite)
	// Longest prefix that is a StrDecimalLiteral.
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	if strings.HasPrefix(s[i:], "Infinity") {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	start := i
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return math.NaN()
	}
	end := i
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			end = k
		}
	}
	_ = start
	f, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

// parseIntJS is JavaScript parseInt(String(v), 10). NaN when no digits.
func parseIntJS(v any) float64 {
	var s string
	if f, ok := toF(v); ok {
		s = numToString(f)
	} else {
		s = jsString(v)
	}
	s = strings.TrimLeftFunc(s, isJSWhite)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:i], 64)
	if neg {
		f = -f
	}
	return f
}

// parseIntOr is `parseInt(x, 10) || def`.
func parseIntOr(v any, def float64) float64 {
	n := parseIntJS(v)
	if math.IsNaN(n) || n == 0 {
		return def
	}
	return n
}

func isFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// parseCoord parses a single coordinate value (number or non-empty numeric string)
// and returns (f, true) iff it is finite. Unlike truthy/jsNumber, it preserves 0.0
// and rejects nil, Undefined, bool, empty/whitespace strings, NaN, and Inf.
func parseCoord(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if isFinite(x) {
			if x == 0 {
				return 0, true
			}
			return x, true
		}
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err == nil && isFinite(f) {
			if f == 0 {
				return 0, true
			}
			return f, true
		}
	}
	return 0, false
}

// pickCoord returns the first candidate value that parses as a finite coordinate.
// Returns (math.NaN(), false) when no candidate is a valid finite coordinate.
func pickCoord(vals ...any) (float64, bool) {
	for _, v := range vals {
		if f, ok := parseCoord(v); ok {
			return f, true
		}
	}
	return math.NaN(), false
}

// pickCoordAny returns the first valid finite coordinate as a float64,
// or Undefined if none of the candidates is valid.
func pickCoordAny(vals ...any) any {
	if f, ok := pickCoord(vals...); ok {
		return f
	}
	return Undefined
}

// validCoordPair validates a (lat, lon) coordinate pair, preserving 0.0 and
// rejecting missing, nullish, empty, non-numeric, NaN, or infinite values.
func validCoordPair(lat, lon any) (float64, float64, bool) {
	la, okLa := parseCoord(lat)
	lo, okLo := parseCoord(lon)
	if !okLa || !okLo {
		return math.NaN(), math.NaN(), false
	}
	return la, lo, true
}

// numberIsFinite is Number.isFinite(v): true only for finite numbers.
func numberIsFinite(v any) bool {
	f, ok := toF(v)
	return ok && isFinite(f)
}

// jsRound is Math.round: halves round toward +Infinity.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	if r == 0 {
		return 0 // never -0: JSON would differ only in Go
	}
	return r
}

func jsRoundTo(x float64, factor float64) float64 { return jsRound(x*factor) / factor }

// toFixed is Number.prototype.toFixed(digits): exact decimal value of the
// double, ties rounded away from zero ("pick the larger n").
func toFixed(x float64, digits int) string {
	if math.IsNaN(x) {
		return "NaN"
	}
	if math.Abs(x) >= 1e21 {
		return numToString(x)
	}
	neg := x < 0
	if neg {
		x = -x
	}
	r := new(big.Rat).SetFloat64(x)
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil))
	r.Mul(r, scale)
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Quo(r.Num(), r.Denom()) // floor for non-negative
	s := n.String()
	if digits > 0 {
		for len(s) <= digits {
			s = "0" + s
		}
		s = s[:len(s)-digits] + "." + s[len(s)-digits:]
	}
	if neg { // the spec keeps the sign even when the digits round to zero
		s = "-" + s
	}
	return s
}

// appendJSFloat appends JavaScript Number::toString formatting for f to dst
// without heap allocations when dst has sufficient capacity (32 bytes suffices
// for every float64).
func appendJSFloat(dst []byte, f float64) []byte {
	if math.IsNaN(f) {
		return append(dst, "NaN"...)
	}
	if math.IsInf(f, 1) {
		return append(dst, "Infinity"...)
	}
	if math.IsInf(f, -1) {
		return append(dst, "-Infinity"...)
	}
	if f == 0 {
		return append(dst, '0')
	}
	if f < 0 {
		dst = append(dst, '-')
		f = -f
	}
	var scratch [32]byte
	e := strconv.AppendFloat(scratch[:0], f, 'e', -1, 64) // d.ddde±xx
	ei := bytes.IndexByte(e, 'e')
	mant := e[:ei]
	expBytes := e[ei+1:]
	expSign := 1
	expIdx := 0
	if expBytes[0] == '-' {
		expSign = -1
		expIdx = 1
	} else if expBytes[0] == '+' {
		expIdx = 1
	}
	exp := 0
	for ; expIdx < len(expBytes); expIdx++ {
		exp = exp*10 + int(expBytes[expIdx]-'0')
	}
	exp *= expSign

	digits := mant
	if len(mant) > 1 && mant[1] == '.' {
		copy(mant[1:], mant[2:])
		digits = mant[:len(mant)-1]
	}
	k := len(digits)
	n := exp + 1 // decimal point position
	switch {
	case k <= n && n <= 21:
		dst = append(dst, digits...)
		for i := 0; i < n-k; i++ {
			dst = append(dst, '0')
		}
		return dst
	case 0 < n && n <= 21:
		dst = append(dst, digits[:n]...)
		dst = append(dst, '.')
		return append(dst, digits[n:]...)
	case -6 < n && n <= 0:
		dst = append(dst, '0', '.')
		for i := 0; i < -n; i++ {
			dst = append(dst, '0')
		}
		return append(dst, digits...)
	}
	dst = append(dst, digits[0])
	if k > 1 {
		dst = append(dst, '.')
		dst = append(dst, digits[1:]...)
	}
	dst = append(dst, 'e')
	ex := n - 1
	if ex < 0 {
		dst = append(dst, '-')
		ex = -ex
	} else {
		dst = append(dst, '+')
	}
	return strconv.AppendInt(dst, int64(ex), 10)
}

// numToString is JavaScript Number::toString (also JSON number output).
func numToString(f float64) string {
	var scratch [32]byte
	return string(appendJSFloat(scratch[:0], f))
}

// jsString is JavaScript String(v).
func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case undefinedT:
		return "undefined"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case float64:
		return numToString(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if isNullish(e) {
				parts[i] = ""
			} else {
				parts[i] = jsString(e)
			}
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(x, ",")
	case *Obj:
		return "[object Object]"
	}
	return "[object Object]"
}

// strOr is `String(v || def)`.
func strOr(v any, def string) string {
	if truthy(v) {
		return jsString(v)
	}
	return def
}

func padStart(s string, n int, pad string) string {
	for utf8.RuneCountInString(s) < n {
		s = pad + s
	}
	return s
}

func pad2(n int) string {
	if n < 0 {
		return "-" + padStart(strconv.Itoa(-n), 1, "0")
	}
	return padStart(strconv.Itoa(n), 2, "0")
}
