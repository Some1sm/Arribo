package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// The CSV files of Dades. One page holds 10 000 rows, and a week has far more:
// the download buttons ask for page=all, which is written page by page as the
// client takes it, so the whole file is never in memory.

const (
	maxWholeCsvs     = 4   // whole files being sent at a time
	maxWholeCsvHours = 168 // the longest period of the page
)

var wholeCsvs atomic.Int32

// streamBody is a response that writes its own body, outside the world lock.
type streamBody struct{ stream func(w io.Writer) error }

func (s *Server) hCsv(q *xreq, res *xres, which, prefix string) error {
	hours := clampHours(qv(q, "hours"), 48, 720)
	page := math.Max(1, math.Min(1000, parseIntOr(qv(q, "page"), 1)))
	raw := strictEq(qv(q, "raw"), "1")
	whole := strictEq(qv(q, "page"), "all")
	if whole && (raw || hours > maxWholeCsvHours) {
		res.status = 400
		res.json(O("success", false, "error", "page=all is for up to 168 hours, without raw"))
		return nil
	}
	if whole && wholeCsvs.Load() >= maxWholeCsvs {
		res.status = 503
		res.h.Set("Retry-After", "30")
		res.json(O("success", false, "error", "Too many downloads right now, try again in a moment"))
		return nil
	}
	result, err := s.singleflightCsv(reqContext(q), which, hours, page, raw)
	var second any
	if whole && err == nil {
		result, second, err = s.secondCsvPage(reqContext(q), which, hours, result)
	}
	if err != nil {
		s.sendInternalError(q, res, err, nil)
		return nil
	}
	if errMsg := field(result, "error"); truthy(errMsg) {
		s.sendInternalError(q, res, errors.New(jsString(errMsg)), nil)
		return nil
	}
	var csv any
	if str, ok := result.(string); ok {
		csv = str
	} else {
		csv = or(field(result, "csv"), "")
	}
	total := coalesce(field(result, "total"), 0.0)
	totalPages := coalesce(field(result, "totalPages"), 1.0)
	res.h.Set("Content-Type", "text/csv; charset=utf-8")
	res.h.Set("Content-Disposition", `attachment; filename="`+prefix+s.csvPeriod(reqContext(q), hours)+"_p"+numToString(page)+`.csv"`)
	res.h.Set("X-Total-Rows", jsString(total))
	res.h.Set("X-Page", numToString(page))
	res.h.Set("X-Pages", jsString(totalPages))
	if str, ok := csv.(string); ok && whole {
		res.h.Set("Content-Disposition", `attachment; filename="`+prefix+s.csvPeriod(reqContext(q), hours)+`.csv"`)
		res.h.Set("X-Page", "all")
		s.sendWholeCsv(q, res, which, hours, str, second, jsNumber(total), jsNumber(totalPages))
	} else if ok {
		res.send([]byte(str))
	} else {
		res.h.Set("Content-Type", "application/json; charset=utf-8")
		res.json(csv)
	}
	return nil
}

func (s *Server) singleflightCsv(ctx context.Context, which string, hours, page float64, raw bool) (any, error) {
	key := csvFlightKey{which: which, hours: hours, page: page, raw: raw}
	return singleflightDo(s, ctx, &s.csvFlights, key, func(flightCtx context.Context) (any, error) {
		if which == "exportCsv" {
			return s.w.fr.exportCsvCtx(flightCtx, hours, page, raw)
		}
		return s.w.fr.exportVisitsCsvCtx(flightCtx, hours, page, raw)
	})
}

// secondCsvPage reads the second page of a whole file before anything is sent.
// Asking for it is what holds the window for the pages after it; when the window
// had just been replaced, both are read again.
func (s *Server) secondCsvPage(ctx context.Context, which string, hours float64, first any) (any, any, error) {
	for try := 0; ; try++ {
		if truthy(field(first, "error")) || !(jsNumber(field(first, "totalPages")) > 1) {
			return first, nil, nil
		}
		second, err := s.singleflightCsv(ctx, which, hours, 2, false)
		if err == nil && truthy(field(second, "error")) {
			err = errors.New(jsString(field(second, "error")))
		}
		if err != nil {
			return nil, nil, err
		}
		if jsNumber(field(second, "total")) == jsNumber(field(first, "total")) {
			return first, second, nil
		}
		if try == 2 {
			return nil, nil, errors.New("the rows keep changing")
		}
		if first, err = s.singleflightCsv(ctx, which, hours, 1, false); err != nil {
			return nil, nil, err
		}
	}
}

// sendWholeCsv sends the first page and then the others, without their header.
// A page that cannot be read breaks the connection off: the browser then says
// that the download failed, instead of leaving a short file that looks whole.
func (s *Server) sendWholeCsv(q *xreq, res *xres, which string, hours float64, first string, second any, total, pages float64) {
	setNoStorePrivacyHeaders(res) // it is never whole in memory: no ETag
	res.stream = func(w io.Writer) error {
		if wholeCsvs.Add(1) > maxWholeCsvs {
			wholeCsvs.Add(-1)
			return errors.New("too many whole files at a time")
		}
		defer wholeCsvs.Add(-1)
		ctx := reqContext(q)
		rc := http.NewResponseController(res.w)
		chunk := first
		for page := 1.0; ; page++ {
			_ = rc.SetWriteDeadline(time.Now().Add(responseWriteTimeout))
			if _, err := io.WriteString(w, chunk); err != nil {
				return err
			}
			if page >= pages {
				return nil
			}
			next, err := jsString(field(second, "csv")), error(nil)
			if page > 1 {
				next, err = s.csvPage(ctx, which, hours, page+1, total)
			}
			if err != nil {
				return err
			}
			if _, rows, ok := strings.Cut(next, "\n"); ok {
				chunk = rows
			}
		}
	}
	res.end(nil)
}

// csvPage reads one more page of a file of total rows, from outside the world
// lock.
func (s *Server) csvPage(ctx context.Context, which string, hours, page, total float64) (string, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	result, err := s.singleflightCsv(ctx, which, hours, page, false)
	if err != nil {
		return "", err
	}
	if msg := field(result, "error"); truthy(msg) {
		return "", errors.New(jsString(msg))
	}
	if jsNumber(field(result, "total")) != total {
		return "", errors.New("the rows changed while the file was being sent")
	}
	return jsString(field(result, "csv")), nil
}
