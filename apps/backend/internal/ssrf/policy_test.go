package ssrf

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

type fakeResolver struct {
	answers map[string][]string
	calls   int
}

func (f *fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	f.calls++
	ips, ok := f.answers[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host}
	}
	out := make([]net.IPAddr, 0, len(ips))
	for _, raw := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(raw)})
	}
	return out, nil
}

func testPolicy(answers map[string][]string) (*Policy, *fakeResolver) {
	r := &fakeResolver{answers: answers}
	p := &Policy{Resolver: r, DemoAllowedHosts: map[string]struct{}{"demo-targets:9100": {}}}
	return p, r
}

func TestValidateURLAllowedAndCanonical(t *testing.T) {
	p, _ := testPolicy(map[string][]string{"api.example.com": {"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"}})
	target, err := p.ValidateURL(context.Background(), "HTTPS://API.Example.com.:443/health?x=1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target.Host != "api.example.com" || target.Port != 443 || !target.IsHTTPS {
		t.Fatalf("unexpected target: %+v", target)
	}
	if got := target.URL.String(); got != "https://api.example.com/health?x=1" {
		t.Fatalf("unexpected canonical url: %s", got)
	}
	if len(target.IPs) != 2 {
		t.Fatalf("expected 2 ips, got %d", len(target.IPs))
	}
}

func TestValidateURLRejections(t *testing.T) {
	p, _ := testPolicy(map[string][]string{
		"public.example.com":  {"93.184.216.34"},
		"mixed.example.com":   {"93.184.216.34", "10.0.0.5"},
		"private.example.com": {"10.0.0.5"},
		"meta.example.com":    {"169.254.169.254"},
		"localhost.example":   {"127.0.0.1"},
	})
	cases := []string{
		"",
		"ftp://api.example.com",
		"file:///etc/passwd",
		"gopher://api.example.com",
		"http://user:pass@api.example.com",
		"http://api.example.com/path#frag",
		"http://api.example.com:22",
		"http://127.0.0.1",
		"http://127.0.0.1:443",
		"http://[::1]",
		"http://[::ffff:127.0.0.1]",
		"http://169.254.169.254/latest/meta-data",
		"http://[fd00:ec2::254]/",
		"http://100.100.100.200/",
		"http://100.64.0.1/",
		"http://192.0.2.1/",
		"http://198.18.0.1/",
		"http://224.0.0.1/",
		"http://0.0.0.0/",
		"http://2130706433/",
		"http://0x7f000001/",
		"http://0177.0.0.1/",
		"http://127.1/",
		"http://[fe80::1%25eth0]/",
		"http://bad_host.example.com/",
		"http://" + strings.Repeat("a", 260) + ".com/",
		"http://private.example.com/",
		"http://mixed.example.com/",
		"http://meta.example.com/",
		"http://localhost.example/",
		"http://api.example.com/with space",
		"http://api.example.com/back\\slash",
		"http://unknown.example.com/",
	}
	for _, raw := range cases {
		if _, err := p.ValidateURL(context.Background(), raw); err == nil {
			t.Errorf("expected rejection for %q", raw)
		}
	}
	// Public host works.
	if _, err := p.ValidateURL(context.Background(), "http://public.example.com/ok"); err != nil {
		t.Fatalf("expected public host allowed: %v", err)
	}
}

func TestDemoAllowlistBoundaries(t *testing.T) {
	p, _ := testPolicy(map[string][]string{
		"demo-targets": {"172.18.0.9"},
		"postgres":     {"172.18.0.2"},
	})
	ctx := context.Background()
	target, err := p.ValidateURL(ctx, "http://demo-targets:9100/healthy")
	if err != nil {
		t.Fatalf("expected demo target allowed: %v", err)
	}
	if !target.IsDemo {
		t.Fatal("expected IsDemo")
	}
	// Wrong port for demo host, even private, is rejected.
	if _, err := p.ValidateURL(ctx, "http://demo-targets:5432/"); err == nil {
		t.Fatal("expected non-allowlisted port rejected")
	}
	// Database hostname and normal private hosts remain blocked.
	if _, err := p.ValidateURL(ctx, "http://postgres:5432/"); err == nil {
		t.Fatal("expected database target rejected")
	}
	if _, err := p.ValidateURL(ctx, "http://redis:6379/"); err == nil {
		t.Fatal("expected redis target rejected")
	}
	// Demo host resolving to loopback or metadata is still rejected.
	p2, _ := testPolicy(map[string][]string{"demo-targets": {"127.0.0.1"}})
	if _, err := p2.ValidateURL(ctx, "http://demo-targets:9100/"); err == nil {
		t.Fatal("expected loopback rejected even in demo mode")
	}
	p3, _ := testPolicy(map[string][]string{"demo-targets": {"169.254.169.254"}})
	if _, err := p3.ValidateURL(ctx, "http://demo-targets:9100/"); err == nil {
		t.Fatal("expected metadata rejected even in demo mode")
	}
}

func TestDialContextRevalidatesAndDialsValidatedIP(t *testing.T) {
	ctx := context.Background()
	p, resolver := testPolicy(map[string][]string{"public.example.com": {"93.184.216.34"}})
	var dialed string
	p.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return nil, errors.New("stop")
	}
	if _, err := p.ValidateURL(ctx, "http://public.example.com:80/"); err != nil {
		t.Fatal(err)
	}
	if resolver.calls != 1 {
		t.Fatalf("expected one resolver call, got %d", resolver.calls)
	}
	_, _ = p.DialContext(ctx, "tcp", "public.example.com:80")
	if dialed != "93.184.216.34:80" {
		t.Fatalf("expected dial to validated IP, got %q", dialed)
	}
	if resolver.calls != 2 {
		t.Fatalf("expected revalidation on dial, got %d calls", resolver.calls)
	}

	// DNS rebinding: second answer is private and must be rejected at dial time.
	p.RebindResolver()
	if fr, ok := p.Resolver.(*fakeResolver); ok {
		fr.answers["public.example.com"] = []string{"127.0.0.1"}
	}
	dialed = ""
	if _, err := p.DialContext(ctx, "tcp", "public.example.com:80"); err == nil || !errors.Is(err, ErrRejected) {
		t.Fatalf("expected rejected on rebinding, got %v", err)
	}
	if dialed != "" {
		t.Fatalf("must not dial after rejection: %q", dialed)
	}
}

func (p *Policy) RebindResolver() {
	if fr, ok := p.Resolver.(*fakeResolver); ok {
		fr.answers = map[string][]string{}
	}
}

func TestBlockedAddrTable(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "10.1.2.3", "100.64.0.1", "127.0.0.1", "169.254.169.254", "172.16.0.1", "172.31.255.255",
		"192.168.1.1", "192.0.2.10", "198.18.0.1", "198.51.100.1", "203.0.113.9", "224.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "fc00::1", "fd00:ec2::254", "fe80::1", "ff02::1",
		"2001:db8::1", "64:ff9b::7f00:1",
	}
	for _, raw := range blocked {
		a := netip.MustParseAddr(raw)
		if !blockedAddr(a) {
			t.Errorf("expected %s blocked", raw)
		}
	}
	allowed := []string{"93.184.216.34", "1.1.1.1", "2606:4700:4700::1111", "8.8.8.8"}
	for _, raw := range allowed {
		if blockedAddr(netip.MustParseAddr(raw)) {
			t.Errorf("expected %s allowed", raw)
		}
	}
}
