package adapter

import (
	"encoding/json"
	"strings"
)

// toolCallBuffer accumulates streaming tool-call argument deltas.
type toolCallBuffer struct {
	id       string
	name     string
	argsBuf  strings.Builder
}

// applyGenerationConfig copies generation parameters from v1internal generationConfig
// into the OpenAI-compatible request body.
//
// Only well-known OpenAI fields are mapped; Gemini-specific fields
// (thinkingConfig, responseMimeType, responseSchema, etc.) are silently dropped.
//
// For thinking models (kimi-k2-thinking, qwen3-coder) the IDE's maxOutputTokens
// only covers the answer tokens, but the model also consumes tokens for its
// internal reasoning. We apply a multiplier so the model has enough budget to
// both think and answer. The multiplier is conservative (3×) and capped at 32768.
func applyGenerationConfig(oaiBody map[string]interface{}, v1Body map[string]interface{}, targetModel string) {
	// Prefer inner request wrapper if present.
	source := v1Body
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	}

	gc, _ := source["generationConfig"].(map[string]interface{})
	if gc == nil {
		gc, _ = v1Body["generationConfig"].(map[string]interface{})
	}

	isThinkingModel := strings.Contains(targetModel, "thinking") || strings.Contains(targetModel, "qwen3")

	if gc != nil {
		if t, ok := gc["temperature"].(float64); ok {
			oaiBody["temperature"] = t
		}
		if p, ok := gc["topP"].(float64); ok {
			oaiBody["top_p"] = p
		}
		if mt, ok := gc["maxOutputTokens"].(float64); ok {
			maxTok := int(mt)
			if isThinkingModel {
				// Thinking models consume tokens for internal reasoning before
				// producing the answer. Multiply the IDE's budget so the model
				// has room to think AND answer. Cap at 32768 to avoid runaway costs.
				maxTok = maxTok * 3
				if maxTok > 32768 {
					maxTok = 32768
				}
			}
			oaiBody["max_tokens"] = maxTok
		}
	}

	// Always request usage in the final chunk so we can record token counts.
	oaiBody["stream_options"] = map[string]interface{}{"include_usage": true}
}

// convertV1InternalToOpenAIChatMessages converts v1internal Gemini-style contents
// to the OpenAI chat/completions messages array format.
//
// v1internal uses:
//
//	{ "role": "user"|"model", "parts": [ {"text": "..."}, {"functionCall": {...}}, ... ] }
//
// OpenAI chat uses:
//
//	{ "role": "user"|"assistant", "content": "..." | [...] }
//	{ "role": "assistant", "tool_calls": [...] }
//	{ "role": "tool", "tool_call_id": "...", "content": "..." }
func convertV1InternalToOpenAIChatMessages(v1Body map[string]interface{}) []interface{} {
	source := v1Body
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	}

	var messages []interface{}

	// System instruction → system message.
	if sysText := extractSystemInstruction(v1Body); sysText != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": sysText,
		})
	}

	contents, ok := source["contents"].([]interface{})
	if !ok {
		return messages
	}

	for _, c := range contents {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}

		role := "user"
		if r, ok := cm["role"].(string); ok {
			if r == "model" {
				role = "assistant"
			} else {
				role = r
			}
		}

		parts, ok := cm["parts"].([]interface{})
		if !ok {
			continue
		}

		// Separate text/image parts from function calls and function responses.
		var textParts []interface{}
		var toolCalls []interface{}
		var toolResults []interface{}

		for _, p := range parts {
			pm, ok := p.(map[string]interface{})
			if !ok {
				continue
			}

			// Plain text.
			if text, ok := pm["text"].(string); ok && text != "" {
				textParts = append(textParts, map[string]interface{}{
					"type": "text",
					"text": text,
				})
				continue
			}

			// Inline image (base64).
			if id, ok := pm["inlineData"].(map[string]interface{}); ok {
				mimeType, _ := id["mimeType"].(string)
				data, _ := id["data"].(string)
				if mimeType != "" && data != "" {
					textParts = append(textParts, map[string]interface{}{
						"type": "image_url",
						"image_url": map[string]interface{}{
							"url": "data:" + mimeType + ";base64," + data,
						},
					})
				}
				continue
			}

			// functionCall → tool_calls entry (assistant role).
			fc := getMapField(pm, "functionCall", "function_call")
			if fc != nil {
				name, _ := fc["name"].(string)
				args := fc["args"]
				argsStr := "{}"
				if s, ok := args.(string); ok {
					argsStr = s
				} else if args != nil {
					b, _ := json.Marshal(args)
					argsStr = string(b)
				}
				callID := "call_" + name
				if id, ok := fc["id"].(string); ok && id != "" {
					callID = id
				}
				toolCalls = append(toolCalls, map[string]interface{}{
					"id":   callID,
					"type": "function",
					"function": map[string]interface{}{
						"name":      name,
						"arguments": argsStr,
					},
				})
				continue
			}

			// functionResponse → tool message.
			fr := getMapField(pm, "functionResponse", "function_response")
			if fr != nil {
				name, _ := fr["name"].(string)
				callID := "call_" + name
				if id, ok := fr["id"].(string); ok && id != "" {
					callID = id
				}
				respData := fr["response"]
				content := ""
				if s, ok := respData.(string); ok {
					content = s
				} else if respData != nil {
					b, _ := json.Marshal(respData)
					content = string(b)
				}
				toolResults = append(toolResults, map[string]interface{}{
					"role":         "tool",
					"tool_call_id": callID,
					"content":      content,
				})
				continue
			}
		}

		// Emit assistant message with tool_calls if present.
		if len(toolCalls) > 0 {
			msg := map[string]interface{}{
				"role":       "assistant",
				"tool_calls": toolCalls,
			}
			// Include any text alongside the tool calls.
			if len(textParts) == 1 {
				if tp, ok := textParts[0].(map[string]interface{}); ok {
					msg["content"] = tp["text"]
				}
			} else if len(textParts) > 1 {
				msg["content"] = textParts
			}
			messages = append(messages, msg)
			// Tool results must immediately follow the assistant tool_calls message.
			for _, tr := range toolResults {
				messages = append(messages, tr)
			}
		} else {
			// Tool results first (they are replies to a previous assistant turn).
			for _, tr := range toolResults {
				messages = append(messages, tr)
			}
			// Then any text/image content.
			if len(textParts) > 0 {
				var content interface{}
				if len(textParts) == 1 {
					if tp, ok := textParts[0].(map[string]interface{}); ok {
						if tp["type"] == "text" {
							content = tp["text"]
						} else {
							content = textParts
						}
					}
				} else {
					content = textParts
				}
				messages = append(messages, map[string]interface{}{
					"role":    role,
					"content": content,
				})
			}
		}
	}

	return messages
}

// convertV1InternalToOpenAIChatTools converts v1internal tools to OpenAI chat tools format.
func convertV1InternalToOpenAIChatTools(v1Body map[string]interface{}) []interface{} {
	source := v1Body
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	}

	tools, ok := source["tools"].([]interface{})
	if !ok {
		if outerTools, ok := v1Body["tools"].([]interface{}); ok {
			tools = outerTools
		}
	}

	var oaiTools []interface{}

	for _, t := range tools {
		tm, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		// Skip Google Search grounding — not supported by these models.
		if _, ok := tm["googleSearchRetrieval"]; ok {
			continue
		}
		if _, ok := tm["googleSearch"]; ok {
			continue
		}

		if fds, ok := tm["functionDeclarations"].([]interface{}); ok {
			for _, fd := range fds {
				fdm, ok := fd.(map[string]interface{})
				if !ok {
					continue
				}
				params := convertSchemaTypesToLowercase(fdm["parameters"])
				if params == nil {
					params = map[string]interface{}{
						"type":       "object",
						"properties": map[string]interface{}{},
					}
				}
				tool := map[string]interface{}{
					"type": "function",
					"function": map[string]interface{}{
						"name":        fdm["name"],
						"description": fdm["description"],
						"parameters":  params,
					},
				}
				oaiTools = append(oaiTools, tool)
			}
		}
	}

	return oaiTools
}

// convertOpenAIChatChunkToV1Internal converts a single OpenAI chat/completions
// SSE chunk (delta format) to one or more v1internal SSE data lines.
//
// Kimi-k2-thinking specifics:
//   - Thinking phase: delta.content == null, delta.reasoning_content == "..."
//     → skip silently (IDE doesn't understand reasoning tokens)
//   - Answer phase:   delta.content == "...", delta.reasoning_content == null
//     → emit as normal text chunk
//   - First chunk:    delta.content == "" (empty string), role == "assistant"
//     → skip (no text yet)
//   - finish_reason can be "stop", "tool_calls", or "length"
//     → all should emit STOP
func convertOpenAIChatChunkToV1Internal(dataStr string, stats *UsageStats, buffers map[int]*toolCallBuffer) []string {
	var chunk map[string]interface{}
	if json.Unmarshal([]byte(dataStr), &chunk) != nil {
		return nil
	}

	// Extract usage if present (sent in a trailing chunk with empty choices).
	if usage, ok := chunk["usage"].(map[string]interface{}); ok {
		if pt, ok := usage["prompt_tokens"].(float64); ok {
			stats.PromptTokens = int(pt)
		}
		if ct, ok := usage["completion_tokens"].(float64); ok {
			stats.CandidateTokens = int(ct)
		}
	}

	choices, ok := chunk["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		// Trailing usage-only chunk — nothing to emit.
		return nil
	}

	choice, ok := choices[0].(map[string]interface{})
	if !ok {
		return nil
	}

	finishReason, _ := choice["finish_reason"].(string)
	delta, _ := choice["delta"].(map[string]interface{})

	var results []string

	if delta != nil {
		// ── Text content delta ────────────────────────────────────────────
		// Only emit when content is a non-empty string.
		// Ignore null (thinking phase) and "" (role-announcement chunk).
		if contentRaw, exists := delta["content"]; exists && contentRaw != nil {
			if text, ok := contentRaw.(string); ok && text != "" {
				v1Resp := map[string]interface{}{
					"candidates": []interface{}{
						map[string]interface{}{
							"content": map[string]interface{}{
								"role": "model",
								"parts": []interface{}{
									map[string]interface{}{"text": text},
								},
							},
						},
					},
				}
				b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
				results = append(results, "data: "+string(b))
			}
			// reasoning_content chunks (content==null) are silently dropped —
			// the IDE has no concept of thinking tokens.
		}

		// ── Tool call argument deltas ─────────────────────────────────────
		if tcs, ok := delta["tool_calls"].([]interface{}); ok {
			for _, tc := range tcs {
				tcm, ok := tc.(map[string]interface{})
				if !ok {
					continue
				}
				idx := 0
				if idxF, ok := tcm["index"].(float64); ok {
					idx = int(idxF)
				}

				buf, exists := buffers[idx]
				if !exists {
					buf = &toolCallBuffer{}
					buffers[idx] = buf
				}

				if id, ok := tcm["id"].(string); ok && id != "" {
					buf.id = id
				}
				if fn, ok := tcm["function"].(map[string]interface{}); ok {
					if name, ok := fn["name"].(string); ok && name != "" {
						buf.name = name
					}
					if args, ok := fn["arguments"].(string); ok {
						buf.argsBuf.WriteString(args)
					}
				}
			}
		}
	}

	// ── Finish: emit completed tool calls then STOP ───────────────────────
	// Accept "stop", "tool_calls", and "length" as terminal signals.
	isFinish := finishReason == "stop" || finishReason == "tool_calls" || finishReason == "length"

	if isFinish {
		// Flush any accumulated tool calls.
		for idx, buf := range buffers {
			if buf.name == "" {
				continue
			}
			var args interface{} = map[string]interface{}{}
			argsStr := buf.argsBuf.String()
			if argsStr != "" {
				var parsed interface{}
				if json.Unmarshal([]byte(argsStr), &parsed) == nil {
					args = parsed
				}
			}
			fcMap := map[string]interface{}{
				"name": buf.name,
				"args": args,
			}
			if buf.id != "" {
				fcMap["id"] = buf.id
			}
			v1Resp := map[string]interface{}{
				"candidates": []interface{}{
					map[string]interface{}{
						"content": map[string]interface{}{
							"role": "model",
							"parts": []interface{}{
								map[string]interface{}{"functionCall": fcMap},
							},
						},
					},
				},
			}
			b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
			results = append(results, "data: "+string(b))
			delete(buffers, idx)
		}

		// Always emit a STOP chunk so the IDE knows the stream is done.
		v1Stop := map[string]interface{}{
			"candidates": []interface{}{
				map[string]interface{}{
					"finishReason": "STOP",
					"content": map[string]interface{}{
						"role":  "model",
						"parts": []interface{}{},
					},
				},
			},
		}
		b, _ := json.Marshal(map[string]interface{}{"response": v1Stop})
		results = append(results, "data: "+string(b))
	}

	return results
}

// convertOpenAIChatResponseToV1Internal converts a non-streaming OpenAI chat
// response to v1internal Gemini-like format.
func convertOpenAIChatResponseToV1Internal(oaiResp map[string]interface{}) map[string]interface{} {
	var parts []interface{}

	choices, ok := oaiResp["choices"].([]interface{})
	if ok && len(choices) > 0 {
		choice, ok := choices[0].(map[string]interface{})
		if ok {
			msg, _ := choice["message"].(map[string]interface{})
			if msg != nil {
				// Text content.
				if content, ok := msg["content"].(string); ok && content != "" {
					parts = append(parts, map[string]interface{}{"text": content})
				}

				// Tool calls.
				if tcs, ok := msg["tool_calls"].([]interface{}); ok {
					for _, tc := range tcs {
						tcm, ok := tc.(map[string]interface{})
						if !ok {
							continue
						}
						fn, _ := tcm["function"].(map[string]interface{})
						if fn == nil {
							continue
						}
						name, _ := fn["name"].(string)
						argsStr, _ := fn["arguments"].(string)
						var args interface{} = map[string]interface{}{}
						if argsStr != "" {
							var parsed interface{}
							if json.Unmarshal([]byte(argsStr), &parsed) == nil {
								args = parsed
							}
						}
						fcMap := map[string]interface{}{
							"name": name,
							"args": args,
						}
						if id, ok := tcm["id"].(string); ok && id != "" {
							fcMap["id"] = id
						}
						parts = append(parts, map[string]interface{}{
							"functionCall": fcMap,
						})
					}
				}
			}
		}
	}

	return map[string]interface{}{
		"candidates": []interface{}{
			map[string]interface{}{
				"content": map[string]interface{}{
					"role":  "model",
					"parts": parts,
				},
				"finishReason": "STOP",
			},
		},
	}
}
