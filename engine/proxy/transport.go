package proxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
)

// ChromeTransport handles both HTTP/1.1 and HTTP/2 using utls fingerprinting.
type ChromeTransport struct {
	h1 *http.Transport
	h2 *http2.Transport
}

func NewChromeTransport() http.RoundTripper {
	t := &ChromeTransport{
		h1: &http.Transport{
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		h2: &http2.Transport{
			IdleConnTimeout: 90 * time.Second,
		},
	}

	// Configure H2 transport dialer.
	t.h2.DialTLSContext = func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
		return t.dial(ctx, network, addr, true)
	}

	return t
}

func (t *ChromeTransport) dial(ctx context.Context, network, addr string, useH2 bool) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}

	dialer := net.Dialer{Timeout: 20 * time.Second}
	rawConn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	protos := []string{"http/1.1"}
	if useH2 {
		protos = []string{"h2", "http/1.1"}
	}

	tlsConn := utls.UClient(rawConn, &utls.Config{
		ServerName: host,
		NextProtos: protos,
	}, utls.HelloChrome_120)

	if err := tlsConn.HandshakeContext(ctx); err != nil {
		rawConn.Close()
		return nil, err
	}

	return tlsConn, nil
}

func (t *ChromeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// For HTTPS requests, we try to use H2 if possible.
	if req.URL.Scheme == "https" {
		// We use a simplified approach: assume Google/major providers support H2.
		// If they don't, http2.Transport will handle the error or we can add a fallback.
		return t.h2.RoundTrip(req)
	}
	return t.h1.RoundTrip(req)
}
