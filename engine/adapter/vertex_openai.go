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
	"sync"
)

// VertexOpenAIAdapter implements ProviderAdapter for Vertex AI models that use
// the OpenAI-compatible chat completions endpoint, e.g.:
//
//	POST https://{endpoint}/v1beta1/projects/{project}/locations/{region}/endpoints/openapi/chat/completions
//
// This covers third-party models hosted on Vertex AI Model Garden such as:
//   - qwen/qwen3-coder-480b-a35b-instruct-maas  (us-south1)
//   - moonshotai/kimi-k2-thinking-maas           (global)
type VertexOpenAIAdapter struct {
	mu sync.RWMutex

	// accessToken is a GCP OAuth2 bearer token. Updated via SetCredentials.
	accessToken string

	// projectID is the GCP project, e.g. "linknext-490508".
	projectID string

	// Models maps a model name to its routing config.
	Models map[string]VertexOpenAIModelConfig
}

// VertexOpenAIModelConfig holds per-model routing information.
type VertexOpenAIModelConfig struct {
	// Endpoint is the regional API host, e.g. "us-south1-aiplatform.googleapis.com"
	// or "aiplatform.googleapis.com" for global.
	Endpoint string

	// Region is the GCP region, e.g. "us-south1" or "global".
	Region string
}

// NewVertexOpenAIAdapter creates a VertexOpenAIAdapter with the two known models
// pre-configured.
//
// accessToken  – GCP OAuth2 bearer token (can be empty initially; update via SetCredentials).
// projectID    – GCP project ID, e.g. "linknext-490508" (stored in config base_url field).
func NewVertexOpenAIAdapter(accessToken, projectID string) *VertexOpenAIAdapter {
	return &VertexOpenAIAdapter{
		accessToken: accessToken,
		projectID:   projectID,
		Models: map[string]VertexOpenAIModelConfig{
			"qwen/qwen3-coder-480b-a35b-instruct-maas": {
				Endpoint: "us-south1-aiplatform.googleapis.com",
				Region:   "us-south1",
			},
			"moonshotai/kimi-k2-thinking-maas": {
				Endpoint: "aiplatform.googleapis.com",
				Region:   "global",
			},
		},
	}
}

// SetCredentials hot-updates the access token and project ID without restarting.
// Call this after refreshing the GCP token (e.g. via `gcloud auth print-access-token`).
func (v *VertexOpenAIAdapter) SetCredentials(accessToken, projectID string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if accessToken != "" {
		v.accessToken = accessToken
	}
	if projectID != "" {
		v.projectID = projectID
	}
}

func (v *VertexOpenAIAdapter) Name() string { return "vertex-openai" }

// TransformRequest converts a v1internal body → OpenAI chat/completions request
// targeting the correct Vertex AI regional endpoint for the given model.
func (v *VertexOpenAIAdapter) TransformRequest(v1Body map[string]interface{}, targetModel string, isStreaming bool) (*http.Request, error) {
	v.mu.RLock()
	accessToken := v.accessToken
	projectID := v.projectID
	v.mu.RUnlock()

	modelCfg, ok := v.Models[targetModel]
	if !ok {
		// Fall back to global endpoint if model is unknown.
		modelCfg = VertexOpenAIModelConfig{
			Endpoint: "aiplatform.googleapis.com",
			Region:   "global",
		}
		log.Printf("[vertex-openai] unknown model %q, using global endpoint", targetModel)
	}

	// Build OpenAI-compatible request body.
	oaiBody := make(map[string]interface{})
	oaiBody["model"] = targetModel
	oaiBody["stream"] = isStreaming

	// Extract generation config overrides (temperature, top_p, max_tokens).
	applyGenerationConfig(oaiBody, v1Body, targetModel)

	// Convert v1internal contents → OpenAI messages.
	messages := convertV1InternalToOpenAIChatMessages(v1Body)
	oaiBody["messages"] = messages

	// Convert tools.
	tools := convertV1InternalToOpenAIChatTools(v1Body)
	if len(tools) > 0 {
		oaiBody["tools"] = tools
	}

	bodyBytes, err := json.Marshal(oaiBody)
	if err != nil {
		return nil, fmt.Errorf("vertex-openai: marshal request: %w", err)
	}

	targetURL := fmt.Sprintf(
		"https://%s/v1beta1/projects/%s/locations/%s/endpoints/openapi/chat/completions",
		modelCfg.Endpoint, projectID, modelCfg.Region,
	)

	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept-Encoding", "identity")
	req.ContentLength = int64(len(bodyBytes))

	log.Printf("[vertex-openai] → %s  model=%s  stream=%v  body=%d bytes",
		targetURL, targetModel, isStreaming, len(bodyBytes))
	return req, nil
}

// TransformStreamResponse reads an OpenAI-compatible SSE stream from Vertex AI
// and converts each chunk to v1internal SSE format.
func (v *VertexOpenAIAdapter) TransformStreamResponse(resp *http.Response, w http.ResponseWriter) (*UsageStats, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("vertex-openai: streaming not supported")
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	stats := &UsageStats{Provider: "vertex-openai"}
	scanner := bufio.NewScanner(resp.Body)

	// Buffer for accumulating tool-call argument deltas.
	// key = index (int), value = accumulated JSON string
	toolCallBuffers := map[int]*toolCallBuffer{}

	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r")

		if line == "" {
			// Skip blank separator lines — the IDE doesn't need them and
			// extra blank lines can confuse some SSE parsers.
			continue
		}

		if !strings.HasPrefix(line, "data: ") {
			// Skip SSE comment/keep-alive lines (e.g. ": keep-alive").
			// The IDE only understands "data: ..." lines.
			continue
		}

		dataStr := strings.TrimPrefix(line, "data: ")
		if dataStr == "[DONE]" {
			w.Write([]byte("data: [DONE]\n\n"))
			flusher.Flush()
			continue
		}

		v1Lines := convertOpenAIChatChunkToV1Internal(dataStr, stats, toolCallBuffers)
		for _, v1Line := range v1Lines {
			if v1Line != "" {
				w.Write([]byte(v1Line + "\n\n"))
				flusher.Flush()
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		log.Printf("[vertex-openai-sse] stream read error: %v", err)
	}

	log.Printf("[vertex-openai-sse] stream done: prompt=%d candidate=%d",
		stats.PromptTokens, stats.CandidateTokens)
	return stats, nil
}

// TransformResponse handles a non-streaming Vertex AI OpenAI-compatible response.
func (v *VertexOpenAIAdapter) TransformResponse(resp *http.Response) ([]byte, *UsageStats, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}

	stats := &UsageStats{Provider: "vertex-openai"}

	var oaiResp map[string]interface{}
	if err := json.Unmarshal(body, &oaiResp); err != nil {
		return body, stats, nil
	}

	// Extract usage.
	if usage, ok := oaiResp["usage"].(map[string]interface{}); ok {
		if pt, ok := usage["prompt_tokens"].(float64); ok {
			stats.PromptTokens = int(pt)
		}
		if ct, ok := usage["completion_tokens"].(float64); ok {
			stats.CandidateTokens = int(ct)
		}
	}

	v1Resp := convertOpenAIChatResponseToV1Internal(oaiResp)
	wrapped, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
	return wrapped, stats, nil
}
