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

// OpenAIAdapter implements ProviderAdapter for OpenAI Responses API via GPTProto.
type OpenAIAdapter struct {
	APIKey  string
	BaseURL string // e.g. "https://gptproto.com"
}

func NewOpenAIAdapter(apiKey, baseURL string) *OpenAIAdapter {
	if baseURL == "" {
		baseURL = "https://gptproto.com"
	}
	return &OpenAIAdapter{APIKey: apiKey, BaseURL: baseURL}
}

func (o *OpenAIAdapter) Name() string { return "openai" }

// TransformRequest converts v1internal → OpenAI Responses API format.
func (o *OpenAIAdapter) TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error) {
	oaiBody := make(map[string]interface{})
	oaiBody["model"] = targetModel
	if isStreaming {
		oaiBody["stream"] = true
	}

	input := convertV1InternalToOpenAIInput(v1Body)
	oaiBody["input"] = input

	// Convert tools.
	tools := convertV1InternalToOpenAITools(v1Body)
	if len(tools) > 0 {
		oaiBody["tools"] = tools
	}

	bodyBytes, err := json.Marshal(oaiBody)
	if err != nil {
		return nil, fmt.Errorf("openai: marshal request: %w", err)
	}

	targetURL := fmt.Sprintf("%s/v1/responses", o.BaseURL)
	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.APIKey)
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(bodyBytes))
	return req, nil
}

// TransformStreamResponse reads OpenAI SSE and converts to v1internal SSE.
func (o *OpenAIAdapter) TransformStreamResponse(resp *http.Response, w http.ResponseWriter) (*UsageStats, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("openai: streaming not supported")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	stats := &UsageStats{Provider: "openai"}
	scanner := bufio.NewScanner(resp.Body)

	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r")

		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "data: ") {
			dataStr := strings.TrimPrefix(line, "data: ")
			v1Line := convertOpenAISSEToV1Internal(dataStr, stats)
			if v1Line != "" {
				w.Write([]byte(v1Line + "\n\n"))
				flusher.Flush()
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		log.Printf("[openai-sse] stream read error: %v", err)
	}

	return stats, nil
}

// TransformResponse handles a non-streaming OpenAI response.
func (o *OpenAIAdapter) TransformResponse(resp *http.Response) ([]byte, *UsageStats, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	stats := &UsageStats{Provider: "openai"}
	var oaiResp map[string]interface{}
	if err := json.Unmarshal(body, &oaiResp); err != nil {
		return body, stats, nil
	}

	// Extract usage.
	if usage, ok := oaiResp["usage"].(map[string]interface{}); ok {
		if v, ok := usage["prompt_tokens"].(float64); ok {
			stats.PromptTokens = int(v)
		}
		if v, ok := usage["completion_tokens"].(float64); ok {
			stats.CandidateTokens = int(v)
		}
	}

	v1Resp := convertOpenAIResponseToV1Internal(oaiResp)
	wrapped, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
	return wrapped, stats, nil
}
