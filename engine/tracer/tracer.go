// Package tracer provides request/response tracing for the proxy engine.
//
// Design goals:
//   - Zero impact on adapters: all tracing happens in proxy/handler.go
//   - Atomic on/off switch: toggled via admin API, takes effect immediately
//   - Human-readable log format: each request is a self-contained block
//   - One log file, appended to, rotated by date prefix in filename
package tracer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Tracer writes structured request/response traces to a log file.
// All public methods are safe for concurrent use.
type Tracer struct {
	enabled  atomic.Bool
	mu       sync.Mutex // protects file handle
	file     *os.File
	filePath string
}

// New creates a Tracer that writes to logPath.
// The file is opened (or created) immediately so path errors surface early.
func New(logPath string) (*Tracer, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return nil, fmt.Errorf("tracer: mkdir: %w", err)
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("tracer: open log: %w", err)
	}
	return &Tracer{file: f, filePath: logPath}, nil
}

// Enabled reports whether tracing is currently active.
func (t *Tracer) Enabled() bool { return t.enabled.Load() }

// SetEnabled turns tracing on or off. Takes effect immediately.
func (t *Tracer) SetEnabled(on bool) { t.enabled.Store(on) }

// TraceEntry holds all the data captured for one inference request.
type TraceEntry struct {
	ReqID     int
	Timestamp time.Time

	// Antigravity → proxy
	IDEModel    string
	IDEPath     string
	IDEHeaders  http.Header
	IDEBody     []byte // raw JSON from IDE

	// proxy → provider (after adapter.TransformRequest)
	Provider       string
	TargetModel    string
	UpstreamURL    string
	UpstreamMethod string
	UpstreamHeaders http.Header
	UpstreamBody   []byte // body sent to provider

	// provider → proxy (raw upstream response)
	UpstreamStatus  int
	UpstreamRespBody []byte // raw bytes from provider (non-streaming only)

	// proxy → Antigravity (after adapter.Transform*Response)
	IsStreaming  bool
	V1RespChunks [][]byte // each SSE data payload (streaming)
	V1RespBody   []byte   // final JSON body (non-streaming)

	Error string
}

// Record writes a TraceEntry to the log file if tracing is enabled.
// It is a no-op when disabled.
func (t *Tracer) Record(e *TraceEntry) {
	if !t.enabled.Load() {
		return
	}
	buf := formatEntry(e)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.file.Write(buf)
}

// ─── Formatting ──────────────────────────────────────────────────────────────

func formatEntry(e *TraceEntry) []byte {
	var b strings.Builder
	ts := e.Timestamp.Format("2006-01-02 15:04:05.000")
	sep := strings.Repeat("─", 80)

	b.WriteString("\n" + sep + "\n")
	fmt.Fprintf(&b, "REQUEST #%d  %s\n", e.ReqID, ts)
	fmt.Fprintf(&b, "Route: %s  →  %s / %s  (stream=%v)\n", e.IDEModel, e.Provider, e.TargetModel, e.IsStreaming)
	b.WriteString(sep + "\n")

	// ── 1. IDE → Proxy ──────────────────────────────────────────────────────
	b.WriteString("\n▶ [1] IDE → PROXY\n")
	fmt.Fprintf(&b, "   Path: %s\n", e.IDEPath)
	writeHeaders(&b, "   ", e.IDEHeaders, sensitiveIDEHeaders)
	b.WriteString("   Body:\n")
	writeJSON(&b, "      ", e.IDEBody)

	// ── 2. Proxy → Provider ─────────────────────────────────────────────────
	b.WriteString("\n▶ [2] PROXY → PROVIDER\n")
	fmt.Fprintf(&b, "   %s %s\n", e.UpstreamMethod, e.UpstreamURL)
	writeHeaders(&b, "   ", e.UpstreamHeaders, sensitiveUpstreamHeaders)
	if len(e.UpstreamBody) > 0 {
		b.WriteString("   Body:\n")
		writeJSON(&b, "      ", e.UpstreamBody)
	}

	// ── 3. Provider → Proxy ─────────────────────────────────────────────────
	b.WriteString("\n▶ [3] PROVIDER → PROXY\n")
	fmt.Fprintf(&b, "   Status: %d\n", e.UpstreamStatus)
	if len(e.UpstreamRespBody) > 0 {
		b.WriteString("   Body:\n")
		writeJSON(&b, "      ", e.UpstreamRespBody)
	} else if e.IsStreaming {
		b.WriteString("   (streaming — see chunks below)\n")
	}

	// ── 4. Proxy → IDE ──────────────────────────────────────────────────────
	b.WriteString("\n▶ [4] PROXY → IDE\n")
	if e.IsStreaming {
		fmt.Fprintf(&b, "   SSE chunks: %d\n", len(e.V1RespChunks))
		// Show first 3 and last chunk to keep logs manageable.
		shown := e.V1RespChunks
		truncated := false
		if len(shown) > 7 {
			shown = append(e.V1RespChunks[:3], e.V1RespChunks[len(e.V1RespChunks)-2:]...)
			truncated = true
		}
		for i, chunk := range shown {
			if truncated && i == 3 {
				fmt.Fprintf(&b, "   ... (%d chunks omitted) ...\n", len(e.V1RespChunks)-5)
			}
			b.WriteString("   data: ")
			writeJSON(&b, "         ", chunk)
		}
	} else {
		b.WriteString("   Body:\n")
		writeJSON(&b, "      ", e.V1RespBody)
	}

	if e.Error != "" {
		fmt.Fprintf(&b, "\n⚠ ERROR: %s\n", e.Error)
	}

	b.WriteString("\n" + sep + "\n")
	return []byte(b.String())
}

// writeHeaders writes HTTP headers, redacting sensitive values.
func writeHeaders(b *strings.Builder, indent string, h http.Header, redact map[string]bool) {
	if len(h) == 0 {
		return
	}
	b.WriteString(indent + "Headers:\n")
	for k, vs := range h {
		val := strings.Join(vs, ", ")
		if redact[strings.ToLower(k)] {
			if len(val) > 12 {
				val = val[:8] + "…[redacted]"
			} else {
				val = "[redacted]"
			}
		}
		fmt.Fprintf(b, "%s   %s: %s\n", indent, k, val)
	}
}

// writeJSON pretty-prints JSON bytes; falls back to raw string on parse error.
func writeJSON(b *strings.Builder, indent string, data []byte) {
	if len(data) == 0 {
		b.WriteString(indent + "(empty)\n")
		return
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, data, indent, "  "); err == nil {
		b.WriteString(indent)
		b.WriteString(pretty.String())
		b.WriteString("\n")
	} else {
		// Not JSON (e.g. SSE line) — write as-is, truncated.
		s := string(data)
		if len(s) > 2000 {
			s = s[:2000] + "…[truncated]"
		}
		b.WriteString(indent + s + "\n")
	}
}

// sensitiveIDEHeaders are redacted in IDE→proxy logs.
var sensitiveIDEHeaders = map[string]bool{
	"authorization": true,
	"x-goog-api-key": true,
	"cookie":        true,
}

// sensitiveUpstreamHeaders are redacted in proxy→provider logs.
var sensitiveUpstreamHeaders = map[string]bool{
	"authorization": true,
	"x-goog-api-key": true,
}

// ─── Helpers used by proxy/handler.go ────────────────────────────────────────

// DrainAndRestore reads all bytes from rc, returns them, and replaces rc with
// a new ReadCloser containing the same bytes. Used to peek at request bodies
// without consuming them.
func DrainAndRestore(rc io.ReadCloser) ([]byte, io.ReadCloser, error) {
	if rc == nil {
		return nil, http.NoBody, nil
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	return data, io.NopCloser(bytes.NewReader(data)), err
}

// TeeReadCloser wraps rc so that all bytes read from it are also written to buf.
func TeeReadCloser(rc io.ReadCloser, buf *bytes.Buffer) io.ReadCloser {
	return &teeRC{Reader: io.TeeReader(rc, buf), closer: rc}
}

type teeRC struct {
	io.Reader
	closer io.Closer
}

func (t *teeRC) Close() error { return t.closer.Close() }
