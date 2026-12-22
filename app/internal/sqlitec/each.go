package sqlitec

// #include "shim.h"
import "C"

import (
	"context"
	"database/sql/driver"
	"encoding/binary"
	"math"
)

// Row is one result row as Each delivers it. It and every byte slice taken
// from it are only valid until the callback returns.
type Row struct {
	r     *Rows
	cells []cell
}

type cell struct {
	tag  byte
	bits uint64
	text []byte
}

// Null reports whether column i is NULL.
func (w *Row) Null(i int) bool { return w.cells[i].tag == C.AX_NULL }

// Int returns column i as an integer; 0 for NULL and text.
func (w *Row) Int(i int) int64 {
	c := &w.cells[i]
	switch c.tag {
	case C.AX_INT:
		return int64(c.bits)
	case C.AX_FLOAT:
		return int64(math.Float64frombits(c.bits))
	}
	return 0
}

// Float returns column i as a float64; 0 for NULL and text.
func (w *Row) Float(i int) float64 {
	c := &w.cells[i]
	switch c.tag {
	case C.AX_INT:
		return float64(int64(c.bits))
	case C.AX_FLOAT:
		return math.Float64frombits(c.bits)
	}
	return 0
}

// IsText reports whether column i holds text.
func (w *Row) IsText(i int) bool { return w.cells[i].tag == C.AX_TEXT }

// Bytes returns the text of column i without copying it.
func (w *Row) Bytes(i int) []byte { return w.cells[i].text }

// Text returns the text of column i. Values that repeat share one string.
func (w *Row) Text(i int) string {
	s, _ := w.r.text(w.cells[i].text).(string)
	return s
}

// Each runs query and calls fn for every row until it returns false. It
// reads rows without building a value per column, for scans over many rows.
// fn must not use the connection.
func (c *Conn) Each(ctx context.Context, query string, args []driver.NamedValue, fn func(*Row) bool) error {
	res, err := c.QueryContext(ctx, query, args)
	if err != nil {
		return err
	}
	r := res.(*Rows)
	defer func() { _ = r.Close() }()
	w := &Row{r: r, cells: make([]cell, len(r.columns))}
	for {
		more, err := r.more()
		if err != nil || !more {
			return err
		}
		b, p := r.buf[:r.end], r.pos
		for ; r.left > 0; r.left-- {
			for i := range w.cells {
				tag := b[p]
				p++
				switch tag {
				case C.AX_NULL:
					w.cells[i] = cell{}
				case C.AX_INT, C.AX_FLOAT:
					w.cells[i] = cell{tag: tag, bits: binary.NativeEndian.Uint64(b[p:])}
					p += 8
				default:
					n := int(binary.NativeEndian.Uint32(b[p:]))
					p += 4
					w.cells[i] = cell{tag: tag, text: b[p : p+n : p+n]}
					p += n
				}
			}
			if !fn(w) {
				return nil
			}
		}
		r.pos = p
	}
}

// ExecInts runs a statement with one parameter once for every value.
func (c *Conn) ExecInts(ctx context.Context, query string, values []int64) error {
	if len(values) == 0 {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	defer c.watch(ctx)()
	s, _, err := c.acquire(query)
	if err != nil {
		return ctxErr(ctx, err)
	}
	if s == nil || s.params != 1 {
		if s != nil {
			c.release(query, s, false)
		}
		return errOneParam
	}
	rc := C.ax_run_ints(s.st, (*C.int64_t)(&values[0]), C.int(len(values)))
	if rc != 0 {
		err = ctxErr(ctx, c.error(int(rc)))
	}
	c.release(query, s, err == nil)
	return err
}
