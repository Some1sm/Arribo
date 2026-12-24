package main

import (
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
)

var untrustedProxyOnce sync.Once

func (s *Server) clientIP(r *http.Request) string {
	warnUntrustedProxy(r, s.trust)
	return requestIP(r, s.trust)
}

// warnUntrustedProxy says once in the log that a proxy is not believed: every
// visitor who comes through it then counts as one, and shares one request
// limit. The address is not written: it could be a visitor's.
func warnUntrustedProxy(r *http.Request, trust []netip.Prefix) {
	if len(r.Header["X-Forwarded-For"]) == 0 {
		return
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if a, err := netip.ParseAddr(host); err == nil && trustedAddr(trust, a) {
			return
		}
	}
	untrustedProxyOnce.Do(func() {
		log.Print("[server] X-Forwarded-For from an address that is not in TRUSTED_PROXIES was ignored: visitors who come through that proxy share one request limit")
	})
}
