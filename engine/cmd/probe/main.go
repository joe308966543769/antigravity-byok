// probe: prints raw SSE lines from kimi-k2-thinking-maas to stdout.
// Usage: go run ./cmd/probe
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"antigravity-proxy-engine/adapter"
)

func main() {
	saData, err := os.ReadFile("/Users/yeqing/code/vertex-proxy/vertex-sa.json")
	if err != nil {
		fmt.Fprintln(os.Stderr, "read SA:", err)
		os.Exit(1)
	}
	sa, err := adapter.ParseServiceAccountKey(saData)
	if err != nil {
		fmt.Fprintln(os.Stderr, "parse SA:", err)
		os.Exit(1)
	}
	token, err := sa.FetchAccessToken()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fetch token:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "token ok (len=%d)\n", len(token))

	// Test 1: kimi-k2-thinking plain text
	fmt.Fprintln(os.Stderr, "\n=== TEST 1: kimi-k2-thinking plain text ===")
	probe(token, "https://aiplatform.googleapis.com/v1beta1/projects/linknext-490508/locations/global/endpoints/openapi/chat/completions",
		map[string]interface{}{
			"model":      "moonshotai/kimi-k2-thinking-maas",
			"stream":     true,
			"max_tokens": 200,
			"messages":   []interface{}{map[string]interface{}{"role": "user", "content": "say hello in 5 words"}},
		})

	// Test 2: kimi-k2-thinking tool call
	fmt.Fprintln(os.Stderr, "\n=== TEST 2: kimi-k2-thinking tool call ===")
	probe(token, "https://aiplatform.googleapis.com/v1beta1/projects/linknext-490508/locations/global/endpoints/openapi/chat/completions",
		map[string]interface{}{
			"model":      "moonshotai/kimi-k2-thinking-maas",
			"stream":     true,
			"max_tokens": 500,
			"messages":   []interface{}{map[string]interface{}{"role": "user", "content": "What is the weather in Beijing? Use the get_weather tool."}},
			"tools": []interface{}{
				map[string]interface{}{
					"type": "function",
					"function": map[string]interface{}{
						"name":        "get_weather",
						"description": "Get current weather for a city",
						"parameters": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"city": map[string]interface{}{"type": "string"},
							},
							"required": []string{"city"},
						},
					},
				},
			},
		})

	// Test 3: qwen3-coder plain text
	fmt.Fprintln(os.Stderr, "\n=== TEST 3: qwen3-coder plain text ===")
	probe(token, "https://us-south1-aiplatform.googleapis.com/v1beta1/projects/linknext-490508/locations/us-south1/endpoints/openapi/chat/completions",
		map[string]interface{}{
			"model":      "qwen/qwen3-coder-480b-a35b-instruct-maas",
			"stream":     true,
			"max_tokens": 200,
			"messages":   []interface{}{map[string]interface{}{"role": "user", "content": "say hello in 5 words"}},
		})
}

func probe(token, url string, body map[string]interface{}) {
	bodyBytes, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "request:", err)
		return
	}
	defer resp.Body.Close()
	fmt.Fprintf(os.Stderr, "HTTP %d\n", resp.StatusCode)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	var (
		reasoningChunks, nullContent, emptyContent, textChunks int
		finishReasons                                           []string
		toolCallsSeen                                           []string
	)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			fmt.Fprintln(os.Stderr, "  → [DONE]")
			continue
		}
		var chunk map[string]interface{}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			fmt.Fprintln(os.Stderr, "  PARSE ERROR:", payload[:min2(80, len(payload))])
			continue
		}
		if usage, ok := chunk["usage"].(map[string]interface{}); ok {
			fmt.Fprintf(os.Stderr, "  → usage: prompt=%v completion=%v\n",
				usage["prompt_tokens"], usage["completion_tokens"])
		}
		choices, _ := chunk["choices"].([]interface{})
		if len(choices) == 0 {
			continue
		}
		c, _ := choices[0].(map[string]interface{})
		if c == nil {
			continue
		}
		if fr, _ := c["finish_reason"].(string); fr != "" {
			finishReasons = append(finishReasons, fr)
			fmt.Fprintf(os.Stderr, "  → finish_reason=%s\n", fr)
		}
		delta, _ := c["delta"].(map[string]interface{})
		if delta == nil {
			continue
		}
		if _, hasReasoning := delta["reasoning_content"]; hasReasoning {
			reasoningChunks++
		}
		contentRaw, hasContent := delta["content"]
		if hasContent {
			if contentRaw == nil {
				nullContent++
			} else if s, ok := contentRaw.(string); ok {
				if s == "" {
					emptyContent++
				} else {
					textChunks++
				}
			}
		}
		if tcs, ok := delta["tool_calls"].([]interface{}); ok {
			for _, tc := range tcs {
				if tcm, ok := tc.(map[string]interface{}); ok {
					if fn, ok := tcm["function"].(map[string]interface{}); ok {
						if name, _ := fn["name"].(string); name != "" {
							toolCallsSeen = append(toolCallsSeen, name)
						}
					}
				}
			}
		}
	}
	fmt.Fprintf(os.Stderr, "  reasoning chunks=%d  null_content=%d  empty_content=%d  text_chunks=%d\n",
		reasoningChunks, nullContent, emptyContent, textChunks)
	fmt.Fprintf(os.Stderr, "  finish_reasons=%v  tool_calls=%v\n", finishReasons, toolCallsSeen)
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}
