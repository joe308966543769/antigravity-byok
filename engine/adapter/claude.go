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

// ClaudeAdapter implements ProviderAdapter for Claude via GPTProto.
type ClaudeAdapter struct {
	APIKey  string
	BaseURL string // e.g. "https://gptproto.com"
}

func NewClaudeAdapter(apiKey, baseURL string) *ClaudeAdapter {
	if baseURL == "" {
		baseURL = "https://gptproto.com"
	}
	return &ClaudeAdapter{APIKey: apiKey, BaseURL: baseURL}
}

func (c *ClaudeAdapter) Name() string { return "claude" }

// TransformRequest converts v1internal → Claude Messages API format.
func (c *ClaudeAdapter) TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error) {
	claudeBody := make(map[string]interface{})
	claudeBody["model"] = targetModel
	claudeBody["max_tokens"] = 16384
	if isStreaming {
		claudeBody["stream"] = true
	}

	// Extract and convert messages from v1internal contents.
	messages := convertV1InternalToClaudeMessages(v1Body)
	claudeBody["messages"] = messages

	// Extract system instruction if present.
	if sysInstr := extractSystemInstruction(v1Body); sysInstr != "" {
		claudeBody["system"] = sysInstr
	}

	// Convert tools: inject web_search tool if v1internal has google search.
	tools := convertV1InternalToClaudeTools(v1Body)
	if len(tools) > 0 {
		claudeBody["tools"] = tools
	}

	bodyBytes, err := json.Marshal(claudeBody)
	if err != nil {
		return nil, fmt.Errorf("claude: marshal request: %w", err)
	}

	targetURL := fmt.Sprintf("%s/v1/messages", c.BaseURL)
	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(bodyBytes))
	return req, nil
}

// TransformStreamResponse reads Claude SSE and converts to v1internal SSE.
func (c *ClaudeAdapter) TransformStreamResponse(resp *http.Response, w http.ResponseWriter) (*UsageStats, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("claude: streaming not supported")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	stats := &UsageStats{Provider: "claude"}
	scanner := bufio.NewScanner(resp.Body)

	var currentToolUseID string
	var currentToolName string
	var currentToolInput strings.Builder

	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r")

		if line == "" {
			continue
		}

		// Parse Claude SSE event lines.
		if strings.HasPrefix(line, "data: ") {
			dataStr := strings.TrimPrefix(line, "data: ")
			v1Line := c.convertClaudeSSEToV1Internal(dataStr, stats, &currentToolUseID, &currentToolName, &currentToolInput)
			if v1Line != "" {
				w.Write([]byte(v1Line + "\n\n"))
				flusher.Flush()
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		log.Printf("[claude-sse] stream read error: %v", err)
	}

	return stats, nil
}

// TransformResponse handles a non-streaming Claude response.
func (c *ClaudeAdapter) TransformResponse(resp *http.Response) ([]byte, *UsageStats, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	stats := &UsageStats{Provider: "claude"}
	var claudeResp map[string]interface{}
	if err := json.Unmarshal(body, &claudeResp); err != nil {
		return body, stats, nil
	}

	// Extract usage.
	if usage, ok := claudeResp["usage"].(map[string]interface{}); ok {
		if v, ok := usage["input_tokens"].(float64); ok {
			stats.PromptTokens = int(v)
		}
		if v, ok := usage["output_tokens"].(float64); ok {
			stats.CandidateTokens = int(v)
		}
	}

	// Convert Claude response to v1internal format.
	v1Resp := convertClaudeResponseToV1Internal(claudeResp)
	wrapped, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
	return wrapped, stats, nil
}
