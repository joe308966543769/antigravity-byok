package proxy

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// Antigravity official endpoints for pass-through.
const officialEndpoint = "https://cloudcode-pa.googleapis.com"

// handlePassthrough transparently proxies non-inference requests
// to the Antigravity official endpoint.
func (h *Handler) handlePassthrough(w http.ResponseWriter, r *http.Request) {
	target, _ := url.Parse(officialEndpoint)

	proxy := &httputil.ReverseProxy{
		Transport: h.transport,
		Director: func(req *http.Request) {
			targetURL := officialEndpoint + req.URL.Path
			if req.URL.RawQuery != "" {
				targetURL += "?" + req.URL.RawQuery
			}
			parsed, _ := url.Parse(targetURL)

			req.URL = parsed
			req.Host = target.Host

			// Clean proxy-revealing headers.
			req.Header.Del("X-Forwarded-For")
			req.Header.Del("X-Real-IP")
			req.Header.Del("Via")
			req.Header.Del("Forwarded")
			req.Header.Set("Accept-Encoding", "identity") // Disable gzip to avoid SSE buffering

			if h.debug {
				log.Printf("[passthrough] %s %s", req.Method, req.URL.Path)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if h.debug && resp.StatusCode >= 400 {
				body, _ := io.ReadAll(resp.Body)
				resp.Body = io.NopCloser(bytes.NewReader(body))
				log.Printf("[passthrough] response: status=%d body=%s",
					resp.StatusCode, string(body[:min(len(body), 300)]))
			}
			return nil
		},
	}

	log.Printf("[passthrough] %s %s", r.Method, r.URL.Path)
	proxy.ServeHTTP(w, r)
}
