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
)

// VertexAdapter implements ProviderAdapter for GCP Vertex AI (Gemini).
type VertexAdapter struct {
	APIKey  string
	BaseURL string // e.g. "https://aiplatform.googleapis.com/v1/publishers/google/models"
}

func NewVertexAdapter(apiKey, baseURL string) *VertexAdapter {
	if baseURL == "" {
		baseURL = "https://aiplatform.googleapis.com/v1/publishers/google/models"
	}
	return &VertexAdapter{APIKey: apiKey, BaseURL: baseURL}
}

func (v *VertexAdapter) Name() string { return "vertex" }

// TransformRequest converts a v1internal body to a Vertex AI REST request.
func (v *VertexAdapter) TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error) {
	geminiBody := unwrapV1Internal(v1Body)

	// Inject Google Search grounding for non-streaming (tool execution) requests.
	if !isStreaming {
		injectGoogleSearchGrounding(geminiBody)
	}

	bodyBytes, err := json.Marshal(geminiBody)
	if err != nil {
		return nil, fmt.Errorf("vertex: marshal request: %w", err)
	}

	var targetURL string
	if isStreaming {
		targetURL = fmt.Sprintf("%s/%s:streamGenerateContent?alt=sse&key=%s", v.BaseURL, targetModel, v.APIKey)
	} else {
		targetURL = fmt.Sprintf("%s/%s:generateContent?key=%s", v.BaseURL, targetModel, v.APIKey)
	}

	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	// Explicitly disable gzip to prevent SSE buffering issues.
	// Go's default http.Client adds Accept-Encoding: gzip automatically,
	// which causes the upstream to return gzip-compressed SSE streams.
	// Gzip decompression buffers data in blocks, breaking the real-time
	// flush semantics required by SSE. This matches main.go's behavior
	// where cleanProxyHeaders deletes Accept-Encoding.
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(bodyBytes))
	return req, nil
}

// TransformStreamResponse reads Vertex SSE and wraps each line in v1internal envelope.
func (v *VertexAdapter) TransformStreamResponse(resp *http.Response, w http.ResponseWriter) (*UsageStats, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("vertex: streaming not supported")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	stats := &UsageStats{Provider: "vertex"}
	scanner := bufio.NewScanner(resp.Body)

	dataLineCount := 0
	sentLineCount := 0
	dedupCount := 0
	var lastCandidateJSON string // Track last candidate JSON for dedup

	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r")

		if line == "" {
			w.Write([]byte("\n"))
			flusher.Flush()
			continue
		}

		// Deduplicate consecutive identical data lines.
		if strings.HasPrefix(line, "data: ") {
			extractVertexUsage(line, stats)

			dataLineCount++
			candidateJSON := extractCandidatesJSON(line)
			if candidateJSON != "" && candidateJSON == lastCandidateJSON {
				dedupCount++
				log.Printf("[vertex-sse] dedup: skipped duplicate data line #%d", dataLineCount)
				continue
			}
			if candidateJSON != "" {
				lastCandidateJSON = candidateJSON
			}
		}

		wrapped := wrapSSELine(line)
		sentLineCount++
		w.Write([]byte(wrapped + "\n"))
		flusher.Flush()
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		log.Printf("[vertex-sse] stream read error: %v", err)
	}

	log.Printf("[vertex-sse] stream done: %d data lines received, %d sent, %d deduped", dataLineCount, sentLineCount, dedupCount)
	return stats, nil
}

func truncate(s string, maxLen int) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

// TransformResponse wraps a non-streaming Vertex response in v1internal envelope.
func (v *VertexAdapter) TransformResponse(resp *http.Response) ([]byte, *UsageStats, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	stats := &UsageStats{Provider: "vertex"}

	var respJSON map[string]interface{}
	if json.Unmarshal(body, &respJSON) == nil {
		extractVertexUsageFromJSON(respJSON, stats)
		if _, has := respJSON["response"]; !has {
			wrapped, _ := json.Marshal(map[string]interface{}{"response": respJSON})
			return wrapped, stats, nil
		}
	}
	return body, stats, nil
}

// ── helpers ──────────────────────────────────────────────────────────────────

// unwrapV1Internal extracts the standard Gemini request from v1internal envelope.
func unwrapV1Internal(body map[string]interface{}) map[string]interface{} {
	var gemini map[string]interface{}
	if req, ok := body["request"].(map[string]interface{}); ok {
		gemini = req
	} else {
		gemini = body
	}

	// Merge outer-level fields into inner request.
	for _, key := range []string{"tools", "toolConfig", "generationConfig", "systemInstruction"} {
		if val, exists := body[key]; exists {
			if _, already := gemini[key]; !already {
				gemini[key] = val
			}
		}
	}

	// Remove v1internal-only fields.
	for _, key := range []string{"project", "requestId", "model", "userAgent", "requestType", "enabledCreditTypes", "sessionId"} {
		delete(gemini, key)
	}

	cleanContentsForVertexAI(gemini)
	return gemini
}

// cleanContentsForVertexAI strips unsupported id fields from function_call/function_response parts.
func cleanContentsForVertexAI(body map[string]interface{}) {
	contents, ok := body["contents"].([]interface{})
	if !ok {
		return
	}
	for _, content := range contents {
		cm, ok := content.(map[string]interface{})
		if !ok {
			continue
		}
		parts, ok := cm["parts"].([]interface{})
		if !ok {
			continue
		}
		for _, part := range parts {
			pm, ok := part.(map[string]interface{})
			if !ok {
				continue
			}
			for _, k := range []string{"functionCall", "function_call"} {
				if fc, ok := pm[k].(map[string]interface{}); ok {
					delete(fc, "id")
				}
			}
			for _, k := range []string{"functionResponse", "function_response"} {
				if fr, ok := pm[k].(map[string]interface{}); ok {
					delete(fr, "id")
				}
			}
		}
	}
}

// injectGoogleSearchGrounding adds Google Search tool for non-streaming requests.
func injectGoogleSearchGrounding(body map[string]interface{}) {
	tools, _ := body["tools"].([]interface{})
	for _, tool := range tools {
		if tm, ok := tool.(map[string]interface{}); ok {
			for _, k := range []string{"google_search", "googleSearch", "googleSearchRetrieval"} {
				if _, has := tm[k]; has {
					return
				}
			}
		}
	}
	tools = append(tools, map[string]interface{}{
		"googleSearchRetrieval": map[string]interface{}{},
	})

	var cleaned []interface{}
	for _, tool := range tools {
		if tm, ok := tool.(map[string]interface{}); ok {
			if _, has := tm["functionDeclarations"]; has {
				continue
			}
			if _, has := tm["function_declarations"]; has {
				continue
			}
		}
		cleaned = append(cleaned, tool)
	}
	body["tools"] = cleaned
}

// wrapSSELine wraps a raw Gemini SSE data line in v1internal {response: ...} envelope.
func wrapSSELine(line string) string {
	if !strings.HasPrefix(line, "data: ") {
		return line
	}
	jsonPart := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
	if jsonPart == "[DONE]" {
		return line
	}
	if strings.HasPrefix(jsonPart, `{"response":`) || strings.HasPrefix(jsonPart, "{\"response\":") {
		return line
	}
	return "data: {\"response\":" + jsonPart + "}"
}

func extractVertexUsage(line string, stats *UsageStats) {
	jsonPart := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
	if jsonPart == "[DONE]" || jsonPart == "" {
		return
	}
	var obj map[string]interface{}
	if json.Unmarshal([]byte(jsonPart), &obj) != nil {
		return
	}
	extractVertexUsageFromJSON(obj, stats)
}

func extractVertexUsageFromJSON(obj map[string]interface{}, stats *UsageStats) {
	um, ok := obj["usageMetadata"].(map[string]interface{})
	if !ok {
		return
	}
	if v, ok := um["promptTokenCount"].(float64); ok {
		stats.PromptTokens = int(v)
	}
	if v, ok := um["candidatesTokenCount"].(float64); ok {
		stats.CandidateTokens = int(v)
	}
}

// extractCandidatesJSON extracts the "candidates" array as a JSON string from a Vertex SSE data line.
// This is used to deduplicate chunks that have identical content but different usageMetadata.
func extractCandidatesJSON(line string) string {
	jsonPart := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
	if jsonPart == "[DONE]" || jsonPart == "" {
		return ""
	}
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(jsonPart), &obj); err != nil {
		return jsonPart
	}
	if c, ok := obj["candidates"]; ok {
		b, err := json.Marshal(c)
		if err == nil {
			return string(b)
		}
	}
	return jsonPart
}
