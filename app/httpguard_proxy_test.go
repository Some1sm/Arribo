package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseTrustedProxies(t *testing.T) {
	t.Run("empty_and_whitespace", func(t *testing.T) {
		got, err := parseTrustedProxies(" ,  , ")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d prefixes, want 0", len(got))
		}
	})

	t.Run("valid_ipv4_ipv6_and_cidrs", func(t *testing.T) {
		got, err := parseTrustedProxies("127.0.0.1, 10.0.0.0/8, ::1, 2001:db8::/32")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"127.0.0.1/32", "10.0.0.0/8", "::1/128", "2001:db8::/32"}
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i, w := range want {
			if got[i].String() != w {
				t.Fatalf("prefix[%d] = %q, want %q", i, got[i].String(), w)
			}
		}
	})

	t.Run("invalid_inputs_rejected", func(t *testing.T) {
		bad := []string{
			"not-an-ip",
			"fe80::1%eth0",
			"fe80::1%eth0/64",
			"10.0.0.0/8/16",
			"10.0.0.0/abc",
			"10.0.0.0/-1",
			"10.0.0.0/33",
			"2001:db8::/129",
			"127.0.0.1, bad-entry",
		}
		for _, in := range bad {
			if _, err := parseTrustedProxies(in); err == nil {
				t.Fatalf("parseTrustedProxies(%q) succeeded, want error", in)
			}
		}
	})
}

func TestTrustedAddrAndIPv4MappedIPv6(t *testing.T) {
	trust, err := parseTrustedProxies("10.0.0.0/8, 2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		addr string
		want bool
	}{
		{"10.42.0.1", true},
		{"192.168.1.1", false},
		{"2001:db8::cafe", true},
		{"2001:db9::1", false},
		{"::ffff:10.1.2.3", true},
		{"::ffff:192.0.2.1", false},
	}
	for _, tc := range cases {
		a := netip.MustParseAddr(tc.addr)
		if got := trustedAddr(trust, a); got != tc.want {
			t.Fatalf("trustedAddr(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestRequestIPTrustedProxyAndSpoofingGuards(t *testing.T) {
	trust, err := parseTrustedProxies("10.0.0.0/8, 172.16.0.0/12, 2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}

	mkReq := func(remoteAddr string, xff ...string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://example.test/api/lines", nil)
		req.RemoteAddr = remoteAddr
		for _, v := range xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		return req
	}

	cases := []struct {
		name  string
		trust []netip.Prefix
		req   *http.Request
		want  string
	}{
		{
			name:  "no_trust_ignores_spoofed_xff",
			trust: nil,
			req:   mkReq("203.0.113.10:54321", "198.51.100.99"),
			want:  "203.0.113.10",
		},
		{
			name:  "no_trust_bare_ip_remote_addr",
			trust: nil,
			req:   mkReq("203.0.113.11"),
			want:  "203.0.113.11",
		},
		{
			name:  "no_trust_malformed_remote_addr_returns_unknown",
			trust: nil,
			req:   mkReq("not-a-host-or-port"),
			want:  "unknown",
		},
		{
			name:  "untrusted_peer_ignores_spoofed_xff",
			trust: trust,
			req:   mkReq("198.51.100.7:1234", "1.2.3.4"),
			want:  "198.51.100.7",
		},
		{
			name:  "trusted_proxy_ignores_spoofed_leftmost_xff",
			trust: trust,
			req:   mkReq("10.0.0.5:443", "198.51.100.99, 203.0.113.5"),
			want:  "203.0.113.5",
		},
		{
			name:  "multi_hop_trusted_proxies_across_multiple_xff_headers",
			trust: trust,
			req:   mkReq("10.0.0.5:443", "198.51.100.99, 203.0.113.42", "172.16.1.2, 2001:db8::1"),
			want:  "203.0.113.42",
		},
		{
			name:  "ipv4_mapped_ipv6_proxy_trusted_by_ipv4_cidr",
			trust: trust,
			req:   mkReq("[::ffff:10.0.0.9]:443", "198.51.100.55, 203.0.113.8"),
			want:  "203.0.113.8",
		},
		{
			name:  "all_hops_trusted_returns_leftmost",
			trust: trust,
			req:   mkReq("10.0.0.1:443", "10.0.0.2, 172.16.0.3"),
			want:  "10.0.0.2",
		},
		{
			name:  "malformed_xff_hop_stops_traversal",
			trust: trust,
			req:   mkReq("10.0.0.1:443", "203.0.113.9, garbage-ip, 172.16.0.3"),
			want:  "garbage-ip",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := requestIP(tc.req, tc.trust); got != tc.want {
				t.Fatalf("requestIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

type proxyTimeoutNetErr struct{}

func (proxyTimeoutNetErr) Error() string   { return "i/o timeout" }
func (proxyTimeoutNetErr) Timeout() bool   { return true }
func (proxyTimeoutNetErr) Temporary() bool { return true }

func TestDescribeChainFailure(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name     string
		err      error
		wantHost string
		wantCode string
		wantHint string
	}{
		{
			name:     "dns_not_found_with_host",
			err:      &net.DNSError{Name: "portal.example", IsNotFound: true},
			wantHost: "portal.example",
			wantCode: "ENOTFOUND",
		},
		{
			name:     "dns_temp_failure_without_host",
			err:      &net.DNSError{IsNotFound: false},
			wantHost: "the portal",
			wantCode: "EAI_AGAIN",
		},
		{
			name:     "hostname_mismatch",
			err:      x509.HostnameError{Host: "wrong.example", Certificate: &x509.Certificate{}},
			wantHost: "wrong.example",
			wantCode: "ERR_TLS_CERT_ALTNAME_INVALID",
		},
		{
			name:     "unknown_authority",
			err:      x509.UnknownAuthorityError{Cert: &x509.Certificate{}},
			wantHost: "the portal",
			wantCode: "UNABLE_TO_GET_ISSUER_CERT_LOCALLY",
			wantHint: "re-vendor the chain",
		},
		{
			name:     "cert_expired",
			err:      x509.CertificateInvalidError{Reason: x509.Expired, Cert: &x509.Certificate{NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}},
			wantHost: "the portal",
			wantCode: "CERT_HAS_EXPIRED",
			wantHint: "outside its validity window",
		},
		{
			name:     "cert_not_yet_valid",
			err:      x509.CertificateInvalidError{Reason: x509.Expired, Cert: &x509.Certificate{NotBefore: now.Add(24 * time.Hour), NotAfter: now.Add(48 * time.Hour)}},
			wantHost: "the portal",
			wantCode: "CERT_NOT_YET_VALID",
			wantHint: "outside its validity window",
		},
		{
			name:     "net_timeout",
			err:      proxyTimeoutNetErr{},
			wantHost: "the portal",
			wantCode: "ECONNRESET",
		},
		{
			name:     "context_deadline_exceeded",
			err:      context.DeadlineExceeded,
			wantHost: "the portal",
			wantCode: "ECONNRESET",
		},
		{
			name:     "syscall_econnreset",
			err:      syscall.ECONNRESET,
			wantHost: "the portal",
			wantCode: "ECONNRESET",
		},
		{
			name:     "syscall_econnrefused",
			err:      syscall.ECONNREFUSED,
			wantHost: "the portal",
			wantCode: "ECONNREFUSED",
		},
		{
			name:     "syscall_enetunreach",
			err:      syscall.ENETUNREACH,
			wantHost: "the portal",
			wantCode: "ENETUNREACH",
		},
		{
			name:     "syscall_ehostunreach",
			err:      syscall.EHOSTUNREACH,
			wantHost: "the portal",
			wantCode: "EHOSTUNREACH",
		},
		{
			name:     "syscall_etimedout",
			err:      syscall.ETIMEDOUT,
			wantHost: "the portal",
			wantCode: "ETIMEDOUT",
		},
		{
			name:     "syscall_epipe",
			err:      syscall.EPIPE,
			wantHost: "the portal",
			wantCode: "EPIPE",
		},
		{
			name:     "unknown_error",
			err:      errors.New("unexpected failure"),
			wantHost: "the portal",
			wantCode: "UNKNOWN",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := describeChainFailure(tc.err)
			if !strings.HasPrefix(got, tc.wantHost+": ") {
				t.Fatalf("describeChainFailure() = %q, want host prefix %q", got, tc.wantHost)
			}
			if !strings.Contains(got, "("+tc.wantCode+")") {
				t.Fatalf("describeChainFailure() = %q, want code %q", got, tc.wantCode)
			}
			if tc.wantHint != "" && !strings.Contains(got, tc.wantHint) {
				t.Fatalf("describeChainFailure() = %q, want hint %q", got, tc.wantHint)
			}
		})
	}
}

func TestUpstreamBackoffPruneLockedAboveThreshold(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	b := &upstreamBackoff{
		entries: map[string]*upstreamBackoffEntry{},
		nowFn:   func() time.Time { return now },
		randFn:  func() float64 { return 0.5 },
	}

	// Below/at threshold (256): expired entries are not evicted.
	for i := 0; i < 256; i++ {
		b.entries[fmt.Sprintf("expired-%d", i)] = &upstreamBackoffEntry{
			attempts: 1,
			until:    now.Add(-time.Second),
		}
	}
	b.mu.Lock()
	b.pruneLocked(now)
	countAt256 := len(b.entries)
	b.mu.Unlock()
	if countAt256 != 256 {
		t.Fatalf("at threshold 256 expected no eviction, got len=%d", countAt256)
	}

	// Add an exact-boundary expired entry (until == now) and 10 active entries -> 267 > 256.
	b.entries["boundary-expired"] = &upstreamBackoffEntry{attempts: 1, until: now}
	for i := 0; i < 10; i++ {
		b.entries[fmt.Sprintf("active-%d", i)] = &upstreamBackoffEntry{
			attempts: 2,
			until:    now.Add(30 * time.Second),
		}
	}

	// Recording a new failure invokes pruneLocked(now) under lock.
	cfg := upstreamBackoffConfig{Base: 10 * time.Second, Min: 5 * time.Second, Max: 60 * time.Second}
	b.recordFailure("trigger-key", http.StatusTooManyRequests, "", cfg)

	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.entries) != 11 {
		t.Fatalf("after prune expected 11 entries (10 active + 1 trigger), got %d", len(b.entries))
	}
	if _, ok := b.entries["expired-0"]; ok {
		t.Fatal("expired entry was not evicted")
	}
	if _, ok := b.entries["boundary-expired"]; ok {
		t.Fatal("boundary-expired entry (until == now) was not evicted")
	}
	for i := 0; i < 10; i++ {
		k := fmt.Sprintf("active-%d", i)
		if _, ok := b.entries[k]; !ok {
			t.Fatalf("active entry %q was unexpectedly evicted", k)
		}
	}
	if _, ok := b.entries["trigger-key"]; !ok {
		t.Fatal("trigger-key missing after recordFailure")
	}
}

func TestEnvNumberOr(t *testing.T) {
	const key = "ARRIBO_TEST_ENV_NUMBER_OR"
	cases := []struct {
		name  string
		set   bool
		value string
		def   float64
		want  float64
	}{
		{"unset", false, "", 42, 42},
		{"empty", true, "", 42, 42},
		{"non_numeric", true, "abc", 42, 42},
		{"nan", true, "NaN", 42, 42},
		{"zero", true, "0", 42, 42},
		{"negative", true, "-15", 42, 42},
		{"positive_int", true, "120", 42, 120},
		{"positive_float", true, "12.5", 42, 12.5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(key, tc.value)
			} else {
				_ = os.Unsetenv(key)
			}
			if got := envNumberOr(key, tc.def); got != tc.want {
				t.Fatalf("envNumberOr(%q, %v) = %v, want %v", tc.value, tc.def, got, tc.want)
			}
		})
	}
}

func generateTestCAPEM(t *testing.T) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Arribo Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestClientForVendoredCAFallbacksAndCaching(t *testing.T) {
	repairMu.Lock()
	origClient := repairClient
	origPool := repairPool
	repairClient = nil
	repairPool = nil
	repairMu.Unlock()

	t.Cleanup(func() {
		repairMu.Lock()
		repairClient = origClient
		repairPool = origPool
		repairMu.Unlock()
	})

	// Non-repair host always gets defaultHTTPClient.
	if got := clientFor("example.com", t.TempDir()); got != defaultHTTPClient {
		t.Fatal("non-repair host did not return defaultHTTPClient")
	}

	// Missing vendored CA files fall back to defaultHTTPClient without poisoning repairClient.
	emptyDir := t.TempDir()
	if got := clientFor("mataro.avanzagrupo.com", emptyDir); got != defaultHTTPClient {
		t.Fatal("missing CA dir should fall back to defaultHTTPClient")
	}
	repairMu.Lock()
	if repairClient != nil || repairPool != nil {
		repairMu.Unlock()
		t.Fatal("missing CA dir must leave repairClient and repairPool nil for retry")
	}
	repairMu.Unlock()

	// Corrupt PEM file falls back to defaultHTTPClient without poisoning repairClient.
	corruptDir := t.TempDir()
	certsDir := filepath.Join(corruptDir, "certs")
	if err := os.MkdirAll(certsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(certsDir, "sectigo-root-r46.pem"), []byte("not-a-pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(certsDir, "sectigo-ov-r36-intermediate.pem"), []byte("not-a-pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := clientFor("MATARO.AVANZAGRUPO.COM", corruptDir); got != defaultHTTPClient {
		t.Fatal("corrupt PEM should fall back to defaultHTTPClient")
	}
	repairMu.Lock()
	if repairClient != nil || repairPool != nil {
		repairMu.Unlock()
		t.Fatal("corrupt PEM must leave repairClient and repairPool nil for retry")
	}
	repairMu.Unlock()

	// Valid PEM files succeed, populate repairPool, and cache repairClient.
	validDir := t.TempDir()
	validCertsDir := filepath.Join(validDir, "certs")
	if err := os.MkdirAll(validCertsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pemBytes := generateTestCAPEM(t)
	for _, name := range []string{"sectigo-root-r46.pem", "sectigo-ov-r36-intermediate.pem"} {
		if err := os.WriteFile(filepath.Join(validCertsDir, name), pemBytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cli := clientFor("mataro.avanzagrupo.com", validDir)
	if cli == nil || cli == defaultHTTPClient {
		t.Fatal("expected dedicated repair client when valid PEM certs exist")
	}
	// Cached hit returns the same client even with an empty dataDir.
	if cli2 := clientFor("mataro.avanzagrupo.com", emptyDir); cli2 != cli {
		t.Fatal("expected cached repairClient on subsequent call")
	}
	if pool := repairCertPool("mataro.avanzagrupo.com", validDir); pool == nil {
		t.Fatal("repairCertPool returned nil after successful load")
	}
}
