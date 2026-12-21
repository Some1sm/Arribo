package main

// JSON.stringify serialization with pooled buffers and V8-compatible escaping.

import (
	"bytes"
	"math"
	"strconv"
	"sync"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// JSON.stringify

// JSMarshaler lets a typed value write its own JSON (as JSON.stringify would
// produce it for the equivalent plain object).
type JSMarshaler interface {
	WriteJSON(b *bytes.Buffer)
}

const (
	jsonBufInitCap = 4 << 10
	jsonBufMaxCap  = 256 << 10
)

var jsonBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(jsonBufInitCap)
		return b
	},
}

func toJSON(v any) []byte {
	b := jsonBufPool.Get().(*bytes.Buffer)
	b.Reset()
	defer func() {
		if b.Cap() <= jsonBufMaxCap {
			b.Reset()
			jsonBufPool.Put(b)
		}
	}()
	writeJSON(b, v)
	out := make([]byte, b.Len())
	copy(out, b.Bytes())
	return out
}

func writeJSONFloat(b *bytes.Buffer, x float64) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		b.WriteString("null")
		return
	}
	var scratch [32]byte
	b.Write(appendJSFloat(scratch[:0], x))
}

func writeJSON(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil, undefinedT:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case float64:
		writeJSONFloat(b, x)
	case int:
		var scratch [24]byte
		b.Write(strconv.AppendInt(scratch[:0], int64(x), 10))
	case int64:
		var scratch [24]byte
		b.Write(strconv.AppendInt(scratch[:0], x, 10))
	case string:
		writeJSONString(b, x)
	case *Obj:
		if x == nil {
			b.WriteString("null")
			return
		}
		b.WriteByte('{')
		first := true
		x.each(func(k string, val any) {
			if isUndef(val) {
				return
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			writeJSONString(b, k)
			b.WriteByte(':')
			writeJSON(b, val)
		})
		b.WriteByte('}')
	case []any:
		if x == nil {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case []string:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONString(b, e)
		}
		b.WriteByte(']')
	case []float64:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONFloat(b, e)
		}
		b.WriteByte(']')
	case []int:
		b.WriteByte('[')
		var scratch [24]byte
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(strconv.AppendInt(scratch[:0], int64(e), 10))
		}
		b.WriteByte(']')
	case [][]float64:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case [][2]float64:
		b.WriteByte('[')
		for i, p := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('[')
			writeJSONFloat(b, p[0])
			b.WriteByte(',')
			writeJSONFloat(b, p[1])
			b.WriteByte(']')
		}
		b.WriteByte(']')
	case []*Obj:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case JSMarshaler:
		x.WriteJSON(b)
	case rawJSON:
		b.Write(x)
	default:
		panic("writeJSON: unsupported type")
	}
}

// rawJSON is already-serialized JSON, inserted verbatim.
type rawJSON []byte

const hexDigits = "0123456789abcdef"

// writeJSONString escapes like JSON.stringify (QuoteJSONString): only the
// quote, backslash, control characters and lone surrogates.
func writeJSONString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch c {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				if c < 0x20 {
					b.WriteString(`\u00`)
					b.WriteByte(hexDigits[c>>4])
					b.WriteByte(hexDigits[c&0xf])
				} else {
					b.WriteByte(c)
				}
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			// Invalid UTF-8 cannot come from a JavaScript string; emit U+FFFD
			// as Node's decoder would have.
			b.WriteString("�")
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
}
