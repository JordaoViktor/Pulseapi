package probe

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
)

type staticResolver map[string][]net.IPAddr

func (s staticResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if ips, ok := s[host]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host}
}

func probePolicy(t *testing.T, server *httptest.Server, host string, extra map[string][]net.IPAddr) *ssrf.Policy {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string][]net.IPAddr{host: {{IP: net.ParseIP("93.184.216.34")}}}
	for k, v := range extra {
		answers[k] = v
	}
	p := &ssrf.Policy{
		Resolver:         staticResolver(answers),
		DemoAllowedHosts: map[string]struct{}{strings.ToLower(host + ":" + u.Port()): {}},
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, u.Host)
		},
	}
	if server.TLS != nil {
		pool := x509.NewCertPool()
		pool.AddCert(server.Certificate())
		p.RootCAs = pool
	}
	return p
}

func TestProbeSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "PulseAPI/1.0" {
			t.Errorf("unexpected user agent %q", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	pr := New(probePolicy(t, srv, "example.com", nil))
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pr.Now = func() time.Time { return fixed }

	res := pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/health", Method: "GET", Timeout: 2 * time.Second, ExpectedStatusMin: 200, ExpectedStatusMax: 299})
	if !res.Success || res.ErrorCode != "" {
		t.Fatalf("expected success, got %+v", res)
	}
	if res.HTTPStatus == nil || *res.HTTPStatus != 200 {
		t.Fatalf("unexpected status: %+v", res.HTTPStatus)
	}
	if res.LatencyMs < 0 || res.StartedAt != fixed || !res.FinishedAt.Equal(fixed.Add(time.Duration(res.LatencyMs)*time.Millisecond)) {
		t.Fatalf("unexpected timing: %+v", res)
	}
}

func TestProbeTLSInspection(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	pr := New(probePolicy(t, srv, "example.com", nil))
	// example.com is in the httptest certificate SANs, so verification succeeds with the test root.
	res := pr.Probe(context.Background(), Config{URL: "https://example.com:" + u.Port() + "/", Method: "HEAD", Timeout: 2 * time.Second})
	if !res.Success {
		t.Fatalf("expected TLS success, got %+v", res)
	}
	if res.TLSNotAfter == nil || !res.TLSNotAfter.Equal(srv.Certificate().NotAfter.UTC()) {
		t.Fatalf("expected TLS notAfter recorded, got %v", res.TLSNotAfter)
	}
	if res.TLSMs == nil {
		t.Fatal("expected TLS timing")
	}
}

func TestProbeTLSErrorsAreClassified(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	p := probePolicy(t, srv, "example.com", nil)
	p.RootCAs = nil // untrusted self-signed certificate
	pr := New(p)
	res := pr.Probe(context.Background(), Config{URL: "https://example.com:" + u.Port() + "/", Method: "GET", Timeout: 2 * time.Second})
	if res.Success || res.ErrorCode != ErrorTLS {
		t.Fatalf("expected tls failure, got %+v", res)
	}
}

func TestProbeUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	pr := New(probePolicy(t, srv, "example.com", nil))
	res := pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/", Timeout: 2 * time.Second, ExpectedStatusMin: 200, ExpectedStatusMax: 299})
	if res.Success || res.ErrorCode != ErrorUnexpectedStatus || res.HTTPStatus == nil || *res.HTTPStatus != 503 {
		t.Fatalf("expected unexpected_status, got %+v", res)
	}
}

func TestProbeTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() { close(release); srv.Close() }()
	u, _ := url.Parse(srv.URL)
	pr := New(probePolicy(t, srv, "example.com", nil))
	start := time.Now()
	res := pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/slow", Timeout: 120 * time.Millisecond})
	if res.Success || res.ErrorCode != ErrorTimeout {
		t.Fatalf("expected timeout, got %+v", res)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout not enforced promptly: %v", time.Since(start))
	}
}

func TestProbeRedirectPolicy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ok", http.StatusFound)
			return
		}
		if r.URL.Path == "/evil" {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	pr := New(probePolicy(t, srv, "example.com", nil))

	// Default: do not follow redirects -> 302 is outside expected range.
	res := pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/redirect", Timeout: 2 * time.Second})
	if res.Success || res.ErrorCode != ErrorUnexpectedStatus || res.HTTPStatus == nil || *res.HTTPStatus != 302 {
		t.Fatalf("expected 302 failure without redirects, got %+v", res)
	}

	// Follow redirects: same-origin hop allowed.
	res = pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/redirect", Timeout: 2 * time.Second, FollowRedirects: true})
	if !res.Success || res.HTTPStatus == nil || *res.HTTPStatus != 200 {
		t.Fatalf("expected followed redirect success, got %+v", res)
	}

	// Redirect to metadata address must be rejected even when following is enabled.
	res = pr.Probe(context.Background(), Config{URL: "http://example.com:" + u.Port() + "/evil", Timeout: 2 * time.Second, FollowRedirects: true})
	if res.Success || res.ErrorCode != ErrorRejectedTarget {
		t.Fatalf("expected rejected redirect, got %+v", res)
	}
}

func TestProbeRejectsDisallowedTargetBeforeNetwork(t *testing.T) {
	p := &ssrf.Policy{Resolver: staticResolver{"private.example.com": {{IP: net.ParseIP("10.2.3.4")}}}}
	pr := New(p)
	res := pr.Probe(context.Background(), Config{URL: "http://private.example.com/", Timeout: time.Second})
	if res.Success || res.ErrorCode != ErrorRejectedTarget {
		t.Fatalf("expected rejected_target, got %+v", res)
	}
	if res.LatencyMs != 0 {
		t.Fatalf("expected no network timing, got %d", res.LatencyMs)
	}
}

func TestClassifyError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"timeout", context.DeadlineExceeded, ErrorTimeout},
		{"dns", &net.DNSError{Err: "no such host"}, ErrorDNS},
		{"rejected", ssrf.ErrRejected, ErrorRejectedTarget},
		{"op", &net.OpError{Op: "dial", Err: &net.AddrError{Err: "refused"}}, ErrorNetwork},
		{"internal", errString("boom"), ErrorInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyError(tc.err); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

type errString string

func (e errString) Error() string { return string(e) }
