package main

// JavaScript value semantics for the parts of Arribo that build their
// responses dynamically. The Node implementation spreads, extends and
// serializes plain objects; reproducing its JSON exactly needs:
//
//   - insertion-ordered keys, with integer-like keys first in ascending order
//     (ECMAScript OrdinaryOwnPropertyKeys),
//   - a distinction between a missing key / undefined (omitted by
//     JSON.stringify) and null (kept),
//   - JSON.stringify's number formatting and string escaping.
//
// Values held in an Obj are: nil (null), Undefined, bool, float64, int, int64,
// string, *Obj, []any, or any type with a MarshalJS method or one handled by
// writeJSON. Numbers are float64 unless an integer type is clearer.

import (
	"sort"
	"strconv"
)

type undefinedT struct{}

// Undefined is JavaScript's undefined: a key holding it is skipped by
// JSON.stringify, and inside an array it serializes as null.
var Undefined = undefinedT{}

// Obj is an insertion-ordered JavaScript object. Entries live in one slice:
// most objects have a handful of keys, where a scan beats a map and costs a
// fraction of the memory. Objects past objIndexMin keys also get a map index.
type Obj struct {
	kvs           []objKV
	index         map[string]int32
	nIdx          int32 // keys that are array indices (they enumerate first)
	fleetSnapshot bool  // true for read-only IPC vehicle snapshots shared across goroutines
}

type objKV struct {
	k string
	v any
}

const objIndexMin = 16

func (o *Obj) find(k string) int {
	if o.index != nil {
		if i, ok := o.index[k]; ok {
			return int(i)
		}
		return -1
	}
	for i := range o.kvs {
		if o.kvs[i].k == k {
			return i
		}
	}
	return -1
}

func (o *Obj) buildIndex() {
	if len(o.kvs) <= objIndexMin {
		o.index = nil
		return
	}
	o.index = make(map[string]int32, len(o.kvs))
	for i := range o.kvs {
		o.index[o.kvs[i].k] = int32(i)
	}
}

// each visits own entries in ECMAScript order (as Keys), without allocating
// when no key is an array index.
func (o *Obj) each(f func(k string, v any)) {
	if o == nil {
		return
	}
	if o.nIdx == 0 {
		for i := range o.kvs {
			f(o.kvs[i].k, o.kvs[i].v)
		}
		return
	}
	for _, k := range o.Keys() {
		f(k, o.kvs[o.find(k)].v)
	}
}

// O builds an object from key/value pairs: O("a", 1, "b", "x").
func O(kv ...any) *Obj {
	o := &Obj{}
	if len(kv) > 1 {
		o.kvs = make([]objKV, 0, len(kv)/2)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *Obj) Set(k string, v any) *Obj {
	v = canonNumber(v)
	if i := o.find(k); i >= 0 {
		o.kvs[i].v = v
		return o
	}
	o.kvs = append(o.kvs, objKV{k, v})
	if isArrayIndex(k) {
		o.nIdx++
	}
	if o.index != nil {
		o.index[k] = int32(len(o.kvs) - 1)
	} else if len(o.kvs) > objIndexMin {
		o.buildIndex()
	}
	return o
}

// Get returns Undefined for a missing key, like a JavaScript property read.
func (o *Obj) Get(k string) any {
	if o == nil {
		return Undefined
	}
	if i := o.find(k); i >= 0 {
		return o.kvs[i].v
	}
	return Undefined
}

func (o *Obj) Has(k string) bool {
	if o == nil {
		return false
	}
	return o.find(k) >= 0
}

func (o *Obj) Delete(k string) {
	if o == nil {
		return
	}
	i := o.find(k)
	if i < 0 {
		return
	}
	copy(o.kvs[i:], o.kvs[i+1:])
	o.kvs[len(o.kvs)-1] = objKV{}
	o.kvs = o.kvs[:len(o.kvs)-1]
	if isArrayIndex(k) {
		o.nIdx--
	}
	if o.index != nil {
		if len(o.kvs) <= objIndexMin {
			o.index = nil
		} else {
			delete(o.index, k)
			for j := i; j < len(o.kvs); j++ {
				o.index[o.kvs[j].k] = int32(j)
			}
		}
	}
}

// Keys returns own keys in ECMAScript order (Object.keys), including keys
// whose value is Undefined.
func (o *Obj) Keys() []string {
	if o == nil {
		return nil
	}
	if o.nIdx == 0 {
		ks := make([]string, len(o.kvs))
		for i := range o.kvs {
			ks[i] = o.kvs[i].k
		}
		return ks
	}
	var ints []string
	var strs []string
	for i := range o.kvs {
		if k := o.kvs[i].k; isArrayIndex(k) {
			ints = append(ints, k)
		} else {
			strs = append(strs, k)
		}
	}
	sort.Slice(ints, func(i, j int) bool {
		a, _ := strconv.ParseUint(ints[i], 10, 64)
		b, _ := strconv.ParseUint(ints[j], 10, 64)
		return a < b
	})
	return append(ints, strs...)
}

func (o *Obj) Len() int {
	if o == nil {
		return 0
	}
	return len(o.kvs)
}

// Clone is a shallow copy: { ...o } (its insertion order is o's key order).
func (o *Obj) Clone() *Obj {
	c := &Obj{}
	if o == nil {
		return c
	}
	c.kvs = make([]objKV, 0, len(o.kvs))
	o.each(func(k string, v any) { c.kvs = append(c.kvs, objKV{k, v}) })
	c.nIdx = o.nIdx
	c.buildIndex()
	return c
}

// Spread copies every own key of src into o, in src's key order: { ...o, ...src }.
func (o *Obj) Spread(src *Obj) *Obj {
	if src == nil {
		return o
	}
	src.each(func(k string, v any) { o.Set(k, v) })
	return o
}

func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 {
		return false
	}
	if k == "0" {
		return true
	}
	if k[0] < '1' || k[0] > '9' {
		return false
	}
	for i := 1; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 4294967295
}

// ---------------------------------------------------------------------------
// Typed reads with JavaScript coercion.

func (o *Obj) Str(k string) string     { return jsString(o.Get(k)) }
func (o *Obj) Num(k string) float64    { return jsNumber(o.Get(k)) }
func (o *Obj) Bool(k string) bool      { return truthy(o.Get(k)) }
func (o *Obj) ObjAt(k string) *Obj     { v, _ := o.Get(k).(*Obj); return v }
func (o *Obj) Arr(k string) []any      { v, _ := o.Get(k).([]any); return v }
func (o *Obj) IsNullish(k string) bool { return isNullish(o.Get(k)) }
func (o *Obj) IsUndef(k string) bool   { _, u := o.Get(k).(undefinedT); return u }
