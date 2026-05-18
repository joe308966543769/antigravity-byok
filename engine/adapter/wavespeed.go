package adapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"antigravity-proxy-engine/config"
)

// WavespeedAdapter implements ProviderAdapter for Wavespeed LLM Service.
// Wavespeed exposes an OpenAI-compatible Chat Completions API at
// https://llm.wavespeed.ai/v1/chat/completions
type WavespeedAdapter struct {
	cfg     *config.Manager // live config for dynamic token lookup
	BaseURL string          // e.g. "https://llm.wavespeed.ai"
}

// NewWavespeedAdapter creates an adapter that reads the API key dynamically.
func NewWavespeedAdapter(cfg *config.Manager) *WavespeedAdapter {
	base := ""
	if p, ok := cfg.ProviderCfg("wavespeed"); ok && p.BaseURL != "" {
		base = p.BaseURL
	}
	if base == "" {
		base = "https://llm.wavespeed.ai"
	}
	return &WavespeedAdapter{cfg: cfg, BaseURL: base}
}

// Legacy wrapper if needed
func NewWavespeedAdapterLegacy(apiKey, baseURL string) *WavespeedAdapter {
	tmpMgr, _ := config.NewManager("")
	tmpMgr.UpdateProviders(map[string]config.ProviderConfig{"wavespeed": {APIKey: apiKey, BaseURL: baseURL}})
	return NewWavespeedAdapter(tmpMgr)
}

func (w *WavespeedAdapter) Name() string { return "wavespeed" }

// getAPIKey fetches the current key from the live config.
func (w *WavespeedAdapter) getAPIKey() string {
	if p, ok := w.cfg.ProviderCfg("wavespeed"); ok {
		return p.APIKey
	}
	return ""
}

// hasGoogleSearchTool returns true if the v1internal request contains any
// Google Search grounding tool (googleSearchRetrieval / googleSearch).
// When present, Wavespeed must use a synchronous upstream call – exactly as
// Vertex does – because the IDE cannot parse a streamed tool-call response.
func hasGoogleSearchTool(v1Body map[string]interface{}) bool {
	var source map[string]interface{}
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	} else {
		source = v1Body
	}
	for _, key := range []string{"tools"} {
		var tools []interface{}
		if t, ok := source[key].([]interface{}); ok {
			tools = t
		} else if t, ok := v1Body[key].([]interface{}); ok {
			tools = t
		}
		for _, tool := range tools {
			tm, ok := tool.(map[string]interface{})
			if !ok {
				continue
			}
			for _, k := range []string{"googleSearchRetrieval", "googleSearch", "google_search"} {
				if _, has := tm[k]; has {
					return true
				}
			}
		}
	}
	return false
}

// TransformRequest converts v1internal → Wavespeed Chat Completions format.
func (w *WavespeedAdapter) TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error) {
	chatBody := make(map[string]interface{})
	chatBody["model"] = targetModel

	// Mirror Vertex behaviour: when the request contains Google Search grounding
	// tools, force a synchronous (non-streaming) upstream call so the IDE can
	// parse the response. Streaming tool-call responses cannot be parsed by the IDE.
	forceSync := hasGoogleSearchTool(v1Body)
	if isStreaming && !forceSync {
		chatBody["stream"] = true
	}

	// Build messages array from v1internal contents.
	messages := convertV1InternalToChatMessages(v1Body)
	chatBody["messages"] = messages

	// Convert tools.
	tools := convertV1InternalToChatTools(v1Body)
	if len(tools) > 0 {
		chatBody["tools"] = tools
	}

	// Pass through generation config fields if present.
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		if genCfg, ok := req["generationConfig"].(map[string]interface{}); ok {
			if temp, ok := genCfg["temperature"].(float64); ok {
				chatBody["temperature"] = temp
			}
			if maxTokens, ok := genCfg["maxOutputTokens"].(float64); ok {
				chatBody["max_tokens"] = int(maxTokens)
			}
			if topP, ok := genCfg["topP"].(float64); ok {
				chatBody["top_p"] = topP
			}
		}
	}

	bodyBytes, err := json.Marshal(chatBody)
	if err != nil {
		return nil, fmt.Errorf("wavespeed: marshal request: %w", err)
	}



	// Mirror Vertex behaviour: when the request contains Google Search grounding
	// tools, force a synchronous (non-streaming) upstream call so the IDE can
	// parse the response. Streaming tool-call responses cannot be parsed by the IDE.

	// Build messages array from v1internal contents.

	targetURL := fmt.Sprintf("%s/v1/chat/completions", w.BaseURL)
	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+w.getAPIKey())
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(bodyBytes))
	return req, nil
}

// TransformStreamResponse reads Wavespeed Chat Completions SSE and converts to v1internal SSE.
// When the upstream returned a plain JSON body (because TransformRequest forced a
// synchronous call for web_search / google-search grounding), it falls back to
// the synchronous conversion path and emits a single SSE data line so the IDE
// receives a well-formed response either way.
func (w *WavespeedAdapter) TransformStreamResponse(resp *http.Response, writer http.ResponseWriter) (*UsageStats, error) {
	stats := &UsageStats{Provider: "wavespeed"}

	// ── Sync-response fallback (web_search / google-search grounding) ────────
	// When the upstream was called synchronously (no stream:true), it returns
	// Content-Type: application/json.
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("wavespeed: read sync body: %w", err)
		}

		var chatResp map[string]interface{}
		if jsonErr := json.Unmarshal(body, &chatResp); jsonErr != nil {
			// Can't parse – wrap as an error response
			wrapped, _ := json.Marshal(map[string]interface{}{
				"response": map[string]interface{}{
					"error": map[string]interface{}{
						"code":    resp.StatusCode,
						"message": string(body),
					},
				},
			})
			writer.Header().Set("Content-Type", "text/event-stream")
			writer.Write([]byte("data: " + string(wrapped) + "\n\n"))
			return stats, nil
		}

		// Convert OpenAI-style JSON response to v1internal.
		v1Resp := convertChatResponseToV1Internal(chatResp)
		wrapped, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
		
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.Write([]byte("data: " + string(wrapped) + "\n\n"))
		return stats, nil
	}

	// ── Normal SSE streaming path ─────────────────────────────────────────────
	flusher, ok := writer.(http.Flusher)
	if !ok {
		return stats, fmt.Errorf("wavespeed: streaming not supported")
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.WriteHeader(200)

	scanner := bufio.NewScanner(resp.Body)
	// Accumulates streaming tool call deltas across SSE events.
	pendingToolCalls := make(map[string]*pendingToolCall)

	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r")

		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "data: ") {
			dataStr := strings.TrimPrefix(line, "data: ")
			v1Lines := convertChatSSEToV1Internal(dataStr, stats, pendingToolCalls)
			if v1Lines != "" {
				writer.Write([]byte(v1Lines + "\n\n"))
				flusher.Flush()
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		log.Printf("[wavespeed-sse] stream read error: %v", err)
	}

	return stats, nil
}

// TransformResponse handles a non-streaming Wavespeed response.
func (w *WavespeedAdapter) TransformResponse(resp *http.Response) ([]byte, *UsageStats, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	stats := &UsageStats{Provider: "wavespeed"}
	var chatResp map[string]interface{}
	if err := json.Unmarshal(body, &chatResp); err != nil {
		return body, stats, nil
	}

	// Extract usage.
	if usage, ok := chatResp["usage"].(map[string]interface{}); ok {
		if v, ok := usage["prompt_tokens"].(float64); ok {
			stats.PromptTokens = int(v)
		}
		if v, ok := usage["completion_tokens"].(float64); ok {
			stats.CandidateTokens = int(v)
		}
	}

	v1Resp := convertChatResponseToV1Internal(chatResp)
	wrapped, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
	return wrapped, stats, nil
}

