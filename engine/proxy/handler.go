package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"antigravity-proxy-engine/adapter"
	"antigravity-proxy-engine/config"
	"antigravity-proxy-engine/storage"
	"antigravity-proxy-engine/tracer"
)

// requestCounter tracks request sequence for debug logging.
var requestCounter int

// Handler is the core proxy request router.
type Handler struct {
	cfg       *config.Manager
	registry  *adapter.Registry
	db        *storage.DB
	transport http.RoundTripper
	debug     bool
	mode      string
	tracer    *tracer.Tracer
}

// NewHandler creates a proxy handler.
func NewHandler(cfg *config.Manager, reg *adapter.Registry, db *storage.DB, transport http.RoundTripper, debug bool, mode string, tr *tracer.Tracer) *Handler {
	return &Handler{cfg: cfg, registry: reg, db: db, transport: transport, debug: debug, mode: mode, tracer: tr}
}

// ServeHTTP is the main entry point for all proxy requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	lowerPath := strings.ToLower(r.URL.Path)

	// 1. Block metrics reporting.
	if strings.Contains(lowerPath, "recordcodeassistmetrics") ||
		strings.Contains(lowerPath, "recordtrajectoryanalytics") {
		log.Printf("[proxy] blocked metrics: %s", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		w.Write([]byte(`{}`))
		return
	}

	// 2. Inference requests (models/ or generatecontent).
	if h.mode != "direct" && (strings.Contains(lowerPath, "models/") || strings.Contains(lowerPath, "generatecontent")) {
		h.handleInference(w, r)
		return
	}

	// 3. Pass-through all other requests.
	h.handlePassthrough(w, r)
}

// handleInference routes inference requests through the appropriate adapter.
func (h *Handler) handleInference(w http.ResponseWriter, r *http.Request) {
	requestCounter++
	reqID := requestCounter
	log.Printf("[proxy] ========== REQUEST #%d ==========", reqID)
	log.Printf("[proxy] #%d URL: %s", reqID, r.URL.Path)

	// Capture IDE request body (needed for both routing and tracing).
	ideBodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "failed to read body", 400)
		return
	}
	r.Body.Close()

	log.Printf("[proxy] #%d Body size: %d bytes", reqID, len(ideBodyBytes))

	isStreaming := strings.Contains(strings.ToLower(r.URL.Path), "stream")

	// Parse v1internal body.
	var v1Body map[string]interface{}
	if err := json.Unmarshal(ideBodyBytes, &v1Body); err != nil {
		log.Printf("[proxy] invalid JSON body: %v", err)
		http.Error(w, "invalid JSON", 400)
		return
	}

	// Extract IDE model name.
	ideModel := ""
	if m, ok := v1Body["model"].(string); ok {
		ideModel = strings.TrimPrefix(m, "models/")
		ideModel = strings.Split(ideModel, ":")[0]
	}

	// Log contents count to detect multi-turn loop
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		if contents, ok := req["contents"].([]interface{}); ok {
			log.Printf("[proxy] #%d IDE model=%s, contents turns=%d, stream=%v", reqID, ideModel, len(contents), isStreaming)
		}
	} else if contents, ok := v1Body["contents"].([]interface{}); ok {
		log.Printf("[proxy] #%d IDE model=%s, contents turns=%d, stream=%v", reqID, ideModel, len(contents), isStreaming)
	}

	// Resolve target provider + model.
	route := h.cfg.Resolve(ideModel)
	log.Printf("[proxy] #%d route: %s → %s/%s (stream=%v)", reqID, ideModel, route.Provider, route.Model, isStreaming)

	// Get the adapter.
	adp, ok := h.registry.Get(route.Provider)
	if !ok {
		log.Printf("[proxy] unknown provider: %s, falling back to vertex", route.Provider)
		adp, ok = h.registry.Get("vertex")
		if !ok {
			http.Error(w, "no adapter available", 500)
			return
		}
	}

	// Transform request.
	upstreamReq, err := adp.TransformRequest(v1Body, route.Model, isStreaming)
	if err != nil {
		log.Printf("[proxy] transform request error: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}

	if h.debug {
		log.Printf("[proxy-debug] Route: %s -> %s (Model: %s)", ideModel, route.Provider, route.Model)
		log.Printf("[proxy-debug] Upstream URL: %s", upstreamReq.URL.String())
	}

	// ── Tracing: capture upstream request body ────────────────────────────
	// We need to peek at the body without consuming it.
	var upstreamBodyBytes []byte
	if h.tracer.Enabled() && upstreamReq.Body != nil {
		upstreamBodyBytes, upstreamReq.Body, err = tracer.DrainAndRestore(upstreamReq.Body)
		if err != nil {
			log.Printf("[proxy] tracer: drain upstream body: %v", err)
		}
	}

	// Build trace entry (populated incrementally below).
	entry := &tracer.TraceEntry{
		ReqID:           reqID,
		Timestamp:       time.Now(),
		IDEModel:        ideModel,
		IDEPath:         r.URL.Path,
		IDEHeaders:      r.Header.Clone(),
		IDEBody:         ideBodyBytes,
		Provider:        route.Provider,
		TargetModel:     route.Model,
		UpstreamURL:     upstreamReq.URL.String(),
		UpstreamMethod:  upstreamReq.Method,
		UpstreamHeaders: upstreamReq.Header.Clone(),
		UpstreamBody:    upstreamBodyBytes,
		IsStreaming:     isStreaming,
	}

	// Execute upstream request.
	// CRITICAL: Use transport.RoundTrip() directly, NOT http.Client.Do().
	upstreamResp, err := h.transport.RoundTrip(upstreamReq)
	if err != nil {
		log.Printf("[proxy] upstream request error: %v", err)
		entry.Error = err.Error()
		h.tracer.Record(entry)
		http.Error(w, "upstream request failed", 502)
		return
	}
	defer upstreamResp.Body.Close()

	entry.UpstreamStatus = upstreamResp.StatusCode

	if upstreamResp.StatusCode != 200 {
		errBody, _ := io.ReadAll(upstreamResp.Body)
		log.Printf("[proxy] upstream error: status=%d body=%s", upstreamResp.StatusCode, string(errBody[:min(len(errBody), 500)]))

		entry.UpstreamRespBody = errBody
		entry.Error = string(errBody[:min(len(errBody), 200)])
		h.tracer.Record(entry)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(upstreamResp.StatusCode)

		var errJSON map[string]interface{}
		if json.Unmarshal(errBody, &errJSON) == nil {
			wrapped, _ := json.Marshal(map[string]interface{}{"response": errJSON})
			w.Write(wrapped)
		} else {
			wrapped, _ := json.Marshal(map[string]interface{}{
				"response": map[string]interface{}{
					"error": map[string]interface{}{
						"code":    upstreamResp.StatusCode,
						"message": string(errBody),
						"status":  "UPSTREAM_ERROR",
					},
				},
			})
			w.Write(wrapped)
		}
		return
	}

	// ── Tracing: wrap response body for non-streaming ─────────────────────
	var upstreamRespBuf bytes.Buffer
	if h.tracer.Enabled() && !isStreaming {
		upstreamResp.Body = tracer.TeeReadCloser(upstreamResp.Body, &upstreamRespBuf)
	}

	// Transform response.
	var stats *adapter.UsageStats
	if isStreaming {
		// For streaming, wrap the writer to capture v1internal SSE chunks.
		tw := newTracingWriter(w, h.tracer.Enabled())
		stats, err = adp.TransformStreamResponse(upstreamResp, tw)
		if h.tracer.Enabled() {
			entry.V1RespChunks = tw.chunks
		}
	} else {
		var respBytes []byte
		respBytes, stats, err = adp.TransformResponse(upstreamResp)
		if err == nil {
			if h.tracer.Enabled() {
				entry.UpstreamRespBody = upstreamRespBuf.Bytes()
				entry.V1RespBody = respBytes
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			w.Write(respBytes)
		}
	}

	// Record trace after response is fully processed.
	h.tracer.Record(entry)

	if err != nil {
		log.Printf("[proxy] transform response error: %v", err)
		return
	}

	// Async record usage.
	if stats != nil && (stats.PromptTokens > 0 || stats.CandidateTokens > 0) {
		stats.TargetModel = route.Model
		h.db.RecordUsage(storage.UsageRecord{
			Provider:             stats.Provider,
			TargetModelName:      stats.TargetModel,
			AntigravityModelName: ideModel,
			RequestType:          "chat",
			PromptTokens:         stats.PromptTokens,
			CandidateTokens:      stats.CandidateTokens,
			Timestamp:            time.Now(),
		})
		log.Printf("[proxy] usage: provider=%s model=%s prompt=%d candidate=%d",
			stats.Provider, stats.TargetModel, stats.PromptTokens, stats.CandidateTokens)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ─── tracingWriter ────────────────────────────────────────────────────────────
// Wraps http.ResponseWriter to capture SSE data lines written by adapters.
// It passes all writes through to the underlying writer unchanged.

type tracingWriter struct {
	http.ResponseWriter
	enabled bool
	chunks  [][]byte
	buf     bytes.Buffer // accumulates partial lines
}

func newTracingWriter(w http.ResponseWriter, enabled bool) *tracingWriter {
	return &tracingWriter{ResponseWriter: w, enabled: enabled}
}

func (tw *tracingWriter) Write(p []byte) (int, error) {
	if tw.enabled {
		tw.buf.Write(p)
		// Extract complete "data: ..." lines from the buffer.
		for {
			b := tw.buf.Bytes()
			idx := bytes.IndexByte(b, '\n')
			if idx < 0 {
				break
			}
			line := string(bytes.TrimRight(b[:idx], "\r"))
			tw.buf.Next(idx + 1)
			if strings.HasPrefix(line, "data: ") {
				payload := strings.TrimPrefix(line, "data: ")
				if payload != "[DONE]" && payload != "" {
					// Store the raw JSON payload (strip the "data: " prefix).
					tw.chunks = append(tw.chunks, []byte(payload))
				}
			}
		}
	}
	return tw.ResponseWriter.Write(p)
}

// Flush delegates to the underlying Flusher (required for SSE).
func (tw *tracingWriter) Flush() {
	if f, ok := tw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
