package ssrf

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrRejected = errors.New("target rejected by SSRF policy")

type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type netResolver struct{}

func (netResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// Target is a validated monitor destination. IPs are the resolved, checked addresses.
type Target struct {
	URL     *url.URL
	Host    string
	Port    int
	IPs     []netip.Addr
	IsDemo  bool
	IsHTTPS bool
}

type Policy struct {
	// Resolver is injectable for tests. Defaults to the system resolver.
	Resolver Resolver
	// DemoAllowedHosts contains exact "host:port" entries for local synthetic demo targets.
	DemoAllowedHosts map[string]struct{}
	// Dial connects to an already validated IP address. Tests may replace it to redirect
	// the connection while still exercising full URL/DNS/IP validation.
	Dial func(ctx context.Context, network, validatedAddr string) (net.Conn, error)
	// RootCAs optionally extends trusted TLS roots (never disables verification).
	RootCAs *x509.CertPool
}

func NewPolicy(demoAllowed map[string]struct{}) *Policy {
	copied := make(map[string]struct{}, len(demoAllowed))
	for k, v := range demoAllowed {
		copied[strings.ToLower(k)] = v
	}
	return &Policy{Resolver: netResolver{}, DemoAllowedHosts: copied}
}

var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"168.63.129.16/32",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.88.99.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"255.255.255.255/32",
	"::/128",
	"::1/128",
	"64:ff9b::/96",
	"64:ff9b:1::/48",
	"100::/64",
	"2001::/32",
	"2001:2::/48",
	"2001:10::/28",
	"2001:db8::/32",
	"2002::/16",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
)

func mustPrefixes(raw ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(raw))
	for _, r := range raw {
		out = append(out, netip.MustParsePrefix(r))
	}
	return out
}

func blockedAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() || !addr.IsGlobalUnicast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// demoAddrAllowed allows private container-network addresses for explicitly allowlisted demo hosts,
// but still blocks loopback, link-local/metadata, multicast, unspecified and documentation ranges.
func demoAddrAllowed(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() ||
		addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4() {
		for _, p := range []netip.Prefix{
			netip.MustParsePrefix("10.0.0.0/8"),
			netip.MustParsePrefix("172.16.0.0/12"),
			netip.MustParsePrefix("192.168.0.0/16"),
		} {
			if p.Contains(addr) {
				return true
			}
		}
		return false
	}
	return netip.MustParsePrefix("fc00::/7").Contains(addr) || netip.MustParsePrefix("fd00::/8").Contains(addr)
}

func rejected(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRejected, fmt.Sprintf(format, args...))
}

// ValidateURL canonicalizes and validates a monitor URL and resolves/checks every returned IP.
func (p *Policy) ValidateURL(ctx context.Context, raw string) (*Target, error) {
	if raw == "" || len(raw) > 2048 {
		return nil, rejected("URL must be between 1 and 2048 characters")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '\\' || r == ' ' {
			return nil, rejected("URL contains disallowed characters")
		}
	}
	if strings.Contains(raw, "#") {
		return nil, rejected("URL fragments are not allowed")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, rejected("malformed URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, rejected("only http and https schemes are allowed")
	}
	if u.User != nil {
		return nil, rejected("embedded credentials are not allowed")
	}
	if u.Opaque != "" || u.Host == "" {
		return nil, rejected("URL must include a host")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, rejected("URL must include a host")
	}
	if strings.Contains(host, "%") {
		return nil, rejected("IPv6 zone identifiers are not allowed")
	}
	host = strings.TrimSuffix(host, ".")
	port := defaultPort(u.Scheme)
	if portStr := u.Port(); portStr != "" {
		n, err := strconv.Atoi(portStr)
		if err != nil || n < 1 || n > 65535 {
			return nil, rejected("invalid port")
		}
		port = n
	}

	var addr netip.Addr
	isLiteral := false
	if a, err := netip.ParseAddr(host); err == nil {
		addr = a.Unmap()
		host = addr.String()
		isLiteral = true
	} else {
		if looksNumeric(host) {
			return nil, rejected("ambiguous numeric hostname")
		}
		if !validHostname(host) {
			return nil, rejected("invalid hostname")
		}
	}

	key := net.JoinHostPort(host, strconv.Itoa(port))
	_, isDemo := p.DemoAllowedHosts[strings.ToLower(key)]
	if port != 80 && port != 443 && !isDemo {
		return nil, rejected("port %d is not allowlisted", port)
	}

	t := &Target{
		URL:     canonicalURL(u, host, port),
		Host:    host,
		Port:    port,
		IsDemo:  isDemo,
		IsHTTPS: u.Scheme == "https",
	}
	if isLiteral {
		if !addrAllowedForTarget(addr, isDemo) {
			return nil, rejected("destination address is not public")
		}
		t.IPs = []netip.Addr{addr}
		return t, nil
	}
	ips, err := p.resolve(ctx, host, port, isDemo)
	if err != nil {
		return nil, err
	}
	t.IPs = ips
	return t, nil
}

// ValidateHostPort validates a host:port pair (used by the transport dialer on every new connection).
func (p *Policy) ValidateHostPort(ctx context.Context, host, portStr string) (netip.Addr, bool, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return netip.Addr{}, false, rejected("invalid port")
	}
	key := net.JoinHostPort(host, strconv.Itoa(port))
	_, isDemo := p.DemoAllowedHosts[key]
	if port != 80 && port != 443 && !isDemo {
		return netip.Addr{}, false, rejected("port %d is not allowlisted", port)
	}
	if a, err := netip.ParseAddr(host); err == nil {
		a = a.Unmap()
		if !addrAllowedForTarget(a, isDemo) {
			return netip.Addr{}, false, rejected("destination address is not public")
		}
		return a, isDemo, nil
	}
	if looksNumeric(host) || !validHostname(host) {
		return netip.Addr{}, false, rejected("invalid hostname")
	}
	ips, err := p.resolve(ctx, host, port, isDemo)
	if err != nil {
		return netip.Addr{}, false, err
	}
	return ips[0], isDemo, nil
}

func addrAllowedForTarget(addr netip.Addr, isDemo bool) bool {
	if !blockedAddr(addr) {
		return true
	}
	if isDemo {
		return demoAddrAllowed(addr)
	}
	return false
}

func (p *Policy) resolve(ctx context.Context, host string, port int, isDemo bool) ([]netip.Addr, error) {
	resolver := p.Resolver
	if resolver == nil {
		resolver = netResolver{}
	}
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, rejected("hostname resolved to no addresses")
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			return nil, rejected("resolver returned an invalid address")
		}
		ip = ip.Unmap()
		if !addrAllowedForTarget(ip, isDemo) {
			return nil, rejected("hostname %s resolves to a non-public or special-use address", host)
		}
		out = append(out, ip)
	}
	return out, nil
}

// DialContext validates the destination and dials the validated IP, never a second DNS lookup.
func (p *Policy) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, rejected("invalid dial address")
	}
	ip, _, err := p.ValidateHostPort(ctx, host, port)
	if err != nil {
		return nil, err
	}
	dial := p.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: -1}
		dial = d.DialContext
	}
	return dial(ctx, network, net.JoinHostPort(ip.String(), port))
}

// NewTransport builds a strict HTTP transport for one probe. Proxies and insecure TLS are disabled.
func (p *Policy) NewTransport() *httpTransport {
	return newHTTPTransport(p)
}

func canonicalURL(u *url.URL, host string, port int) *url.URL {
	out := *u
	out.Host = host
	if strings.Contains(host, ":") {
		out.Host = "[" + host + "]"
	}
	// Omit default ports for cleaner canonical form.
	if !((u.Scheme == "http" && port == 80) || (u.Scheme == "https" && port == 443)) {
		out.Host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return &out
}

func defaultPort(scheme string) int {
	if scheme == "https" {
		return 443
	}
	return 80
}

func looksNumeric(host string) bool {
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" {
			continue
		}
		isNum := true
		for i, c := range label {
			if c >= '0' && c <= '9' {
				continue
			}
			if i > 0 && (c == 'x' || c == 'X') && label[0] == '0' {
				continue
			}
			if i > 1 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') && strings.HasPrefix(strings.ToLower(label), "0x") {
				continue
			}
			isNum = false
			break
		}
		if !isNum {
			return false
		}
	}
	return true
}

func validHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}
