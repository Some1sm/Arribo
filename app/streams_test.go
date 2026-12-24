package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// pipeListener takes connections made in memory, each from the address given.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
}

type addrConn struct {
	net.Conn
	from net.Addr
}

func (c addrConn) RemoteAddr() net.Addr { return c.from }

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) Close() error   { close(l.done); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// open asks for the live stream from an address and returns the connection.
func (l *pipeListener) open(t *testing.T, ip string) net.Conn {
	ours, theirs := net.Pipe()
	l.conns <- addrConn{theirs, &net.TCPAddr{IP: net.ParseIP(ip), Port: 4000}}
	if _, err := io.WriteString(ours, "GET /api/fleet/events HTTP/1.1\r\nHost: arribo.test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	return ours
}

// Two hundred visitors with the live stream open, of which fifty no longer
// read (a phone in a tunnel): the others get every position, one more is told
// to ask the usual way, and nothing is left when they go.
func TestTwoHundredStreams(t *testing.T) {
	onVirtualClock(t, func(t *testing.T) {
		s := newSSETestServer()
		s.fleet.start()
		l := &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
		srv := newHTTPServer("", s)
		go func() { _ = srv.Serve(l) }()
		before := runtime.NumGoroutine()

		var frames atomic.Int64
		conns := make([]net.Conn, sseMaxClients)
		for i := range conns {
			conns[i] = l.open(t, fmt.Sprintf("10.0.%d.7", i/sseMaxPerClient))
			r := bufio.NewReader(conns[i])
			res, err := http.ReadResponse(r, nil)
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("visitor %d: %v %v", i+1, res, err)
			}
			if i%4 == 0 {
				continue // reads no more
			}
			go func() {
				lines := bufio.NewScanner(res.Body)
				lines.Buffer(nil, 1<<20)
				for lines.Scan() {
					if strings.HasPrefix(lines.Text(), "event: fleet") {
						frames.Add(1)
					}
				}
			}()
		}
		status := func(ip string) int {
			c := l.open(t, ip)
			defer c.Close()
			res, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				t.Fatal(err)
			}
			return res.StatusCode
		}
		if got := status("10.1.0.1"); got != http.StatusServiceUnavailable {
			t.Errorf("visitor 201 gets %d", got)
		}
		bus := strings.Repeat("x", 200)
		say := func(n int) {
			for i := range n {
				list := make([]any, 40)
				for k := range list {
					list[k] = O("vehicleId", fmt.Sprint(k), "lat", 41.5, "lon", 2.4, "latitude", 41.5, "longitude", 2.4, "note", bus)
				}
				s.w.mu.Lock()
				began := time.Now()
				s.fleet.broadcast(O("timestamp", float64(i), "vehicles", list))
				if d := time.Since(began); d > 0 {
					t.Errorf("telling the visitors held the server for %s", d)
				}
				s.w.mu.Unlock()
				time.Sleep(20 * time.Second)
			}
		}
		say(9) // three minutes
		s.w.mu.Lock()
		left := len(s.fleet.clients)
		s.w.mu.Unlock()
		if left != 150 {
			t.Errorf("%d streams, not the 150 that read", left)
		}
		if got := frames.Load(); got != 9*150 {
			t.Errorf("%d positions arrived of %d", got, 9*150)
		}
		if got := status("10.0.1.7"); got != http.StatusOK && got != http.StatusTooManyRequests {
			t.Errorf("with room again a visitor gets %d", got)
		}

		// A restart in the middle of the day: all of them open, some not reading.
		stuck := make([]net.Conn, 0, 20)
		for i := range 20 {
			c := l.open(t, fmt.Sprintf("10.2.%d.7", i))
			if _, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil {
				t.Fatal(err)
			}
			stuck = append(stuck, c)
		}
		say(1)
		began := time.Now()
		s.w.mu.Lock()
		s.fleet.shutdown()
		s.w.mu.Unlock()
		ctx, cancel := context.WithTimeout(t.Context(), httpShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("the server did not stop with the streams open: %v after %s", err, time.Since(began))
		}
		for _, c := range append(conns, stuck...) {
			c.Close()
		}
		synctest.Wait()
		if n := runtime.NumGoroutine(); n > before+3 {
			t.Errorf("%d goroutines after they left, %d before", n, before)
		}
	})
}
