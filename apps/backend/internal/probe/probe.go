package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
)

const (
	ErrorDNS              = "dns"
	ErrorTimeout          = "timeout"
	ErrorNetwork          = "network"
	ErrorTLS              = "tls"
	ErrorUnexpectedStatus = "unexpected_status"
	ErrorRejectedTarget   = "rejected_target"
	ErrorInternal         = "internal"
)

type Config struct {
	URL               string
	Method            string
	Timeout           time.Duration
	ExpectedStatusMin int
	ExpectedStatusMax int
	FollowRedirects   bool
}

type Result struct {
	Success     bool
	LatencyMs   int
	HTTPStatus  *int
	ErrorCode   string
	TLSNotAfter *time.Time
	DNSms       *int
	ConnectMs   *int
	TLSMs       *int
	TTFBMs      *int
	StartedAt   time.Time
	FinishedAt  time.Time
}

type Prober struct {
	Policy *ssrf.Policy
	Now    func() time.Time
}

func New(policy *ssrf.Policy) *Prober {
	return &Prober{Policy: policy, Now: time.Now}
}

type redirectPolicyError struct{ err error }

func (e *redirectPolicyError) Error() string { return e.err.Error() }
func (e *redirectPolicyError) Unwrap() error { return e.err }

func (p *Prober) Probe(ctx context.Context, cfg Config) Result {
	now := p.Now
	if now == nil {
		now = time.Now
	}
	startWall := now().UTC()
	monoStart := time.Now()

	res := Result{StartedAt: startWall}
	finish := func() Result {
		res.LatencyMs = int(time.Since(monoStart).Milliseconds())
		if res.LatencyMs < 0 {
			res.LatencyMs = 0
		}
		res.FinishedAt = startWall.Add(time.Duration(res.LatencyMs) * time.Millisecond)
		return res
	}

	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	method := cfg.Method
	if method == "" {
		method = http.MethodGet
	}
	if cfg.ExpectedStatusMin == 0 {
		cfg.ExpectedStatusMin = 200
	}
	if cfg.ExpectedStatusMax == 0 {
		cfg.ExpectedStatusMax = 299
	}

	probeCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	target, err := p.Policy.ValidateURL(probeCtx, cfg.URL)
	if err != nil {
		res.ErrorCode = classifyError(err)
		return finish()
	}
	cfg.URL = target.URL.String()

	var mu sync.Mutex
	var dnsStart, connectStart, tlsStart, firstByte time.Time
	trace := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { mu.Lock(); dnsStart = time.Now(); mu.Unlock() },
		DNSDone: func(httptrace.DNSDoneInfo) {
			mu.Lock()
			if !dnsStart.IsZero() {
				v := int(time.Since(dnsStart).Milliseconds())
				res.DNSms = &v
			}
			mu.Unlock()
		},
		ConnectStart: func(_, _ string) {
			mu.Lock()
			if connectStart.IsZero() {
				connectStart = time.Now()
			}
			mu.Unlock()
		},
		ConnectDone: func(_, _ string, err error) {
			mu.Lock()
			if err == nil && !connectStart.IsZero() {
				v := int(time.Since(connectStart).Milliseconds())
				res.ConnectMs = &v
			}
			mu.Unlock()
		},
		TLSHandshakeStart: func() { mu.Lock(); tlsStart = time.Now(); mu.Unlock() },
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			mu.Lock()
			if !tlsStart.IsZero() {
				v := int(time.Since(tlsStart).Milliseconds())
				res.TLSMs = &v
			}
			mu.Unlock()
		},
		GotFirstResponseByte: func() { mu.Lock(); firstByte = time.Now(); mu.Unlock() },
	}

	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(probeCtx, trace), method, cfg.URL, nil)
	if err != nil {
		res.ErrorCode = ErrorRejectedTarget
		return finish()
	}
	req.Header.Set("User-Agent", "PulseAPI/1.0")
	req.Header.Set("Accept", "*/*")

	transport := p.Policy.NewTransport()
	defer transport.CloseIdleConnections()

	maxHops := 3
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if !cfg.FollowRedirects {
				return http.ErrUseLastResponse
			}
			if len(via) > maxHops {
				return fmt.Errorf("too many redirects")
			}
			if _, err := p.Policy.ValidateURL(next.Context(), next.URL.String()); err != nil {
				return &redirectPolicyError{err: err}
			}
			// Never forward credentials cross-origin.
			if len(via) > 0 && !sameOrigin(via[0].URL, next.URL) {
				for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Www-Authenticate"} {
					next.Header.Del(h)
				}
			}
			return nil
		},
	}

	resp, err := client.Do(req)
	if first := func() time.Time { mu.Lock(); defer mu.Unlock(); return firstByte }(); !first.IsZero() {
		v := int(first.Sub(monoStart).Milliseconds())
		if v >= 0 {
			res.TTFBMs = &v
		}
	}
	if err != nil {
		if resp != nil && resp.Body != nil {
			_, _ = io.CopyN(io.Discard, resp.Body, 512)
			_ = resp.Body.Close()
		}
		res.ErrorCode = classifyError(err)
		res.Success = false
		return finish()
	}
	defer func() {
		_, _ = io.CopyN(io.Discard, resp.Body, 512)
		_ = resp.Body.Close()
	}()

	status := resp.StatusCode
	res.HTTPStatus = &status
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		notAfter := resp.TLS.PeerCertificates[0].NotAfter.UTC()
		res.TLSNotAfter = &notAfter
	}
	if status >= cfg.ExpectedStatusMin && status <= cfg.ExpectedStatusMax {
		res.Success = true
	} else {
		res.Success = false
		res.ErrorCode = ErrorUnexpectedStatus
	}
	return finish()
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func classifyError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrorTimeout
	}
	if errors.Is(err, ssrf.ErrRejected) {
		return ErrorRejectedTarget
	}
	var redirectErr *redirectPolicyError
	if errors.As(err, &redirectErr) {
		if errors.Is(redirectErr.err, ssrf.ErrRejected) {
			return ErrorRejectedTarget
		}
		return ErrorNetwork
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ErrorDNS
	}
	var unknownAuthority x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostnameErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	var alertErr tls.AlertError
	if errors.As(err, &unknownAuthority) || errors.As(err, &certInvalid) || errors.As(err, &hostnameErr) || errors.As(err, &recordErr) || errors.As(err, &alertErr) {
		return ErrorTLS
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "tls:") || strings.Contains(msg, "x509:") || strings.Contains(msg, "certificate") {
		return ErrorTLS
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(msg, "connection refused") || strings.Contains(msg, "too many redirects") || strings.Contains(msg, "dial ") {
		return ErrorNetwork
	}
	return ErrorInternal
}
