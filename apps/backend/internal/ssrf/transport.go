package ssrf

import (
	"crypto/tls"
	"net/http"
	"time"
)

type httpTransport = http.Transport

func newHTTPTransport(p *Policy) *http.Transport {
	return &http.Transport{
		Proxy:                  nil, // never honor environment proxies or CONNECT tunneling
		DialContext:            p.DialContext,
		ForceAttemptHTTP2:      false,
		MaxIdleConns:           1,
		MaxIdleConnsPerHost:    1,
		IdleConnTimeout:        5 * time.Second,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  0, // per-request context enforces the configured timeout
		ExpectContinueTimeout:  0,
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32 << 10,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.RootCAs},
	}
}
