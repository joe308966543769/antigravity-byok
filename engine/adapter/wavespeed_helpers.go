package adapter

import (
	"encoding/json"
	"strings"
)

// ── Wavespeed / Chat Completions conversion helpers ───────────────────────────

// convertV1InternalToChatMessages converts v1internal contents → Chat Completions
// messages array (standard OpenAI Chat format).
func convertV1InternalToChatMessages(v1Body map[string]interface{}) []interface{} {
	var source map[string]interface{}
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	} else {
		source = v1Body
	}

	var messages []interface{}

	// Prepend system message if present.
	if sysInstr := extractSystemInstruction(v1Body); sysInstr != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": sysInstr,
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

		var contentBlocks []interface{}
		var toolCalls []interface{}   // for assistant role
		var toolResults []interface{} // for tool role

		for _, p := range parts {
			pm, ok := p.(map[string]interface{})
			if !ok {
				continue
			}

			// Text part.
			if text, ok := pm["text"].(string); ok && text != "" {
				contentBlocks = append(contentBlocks, map[string]interface{}{
					"type": "text",
					"text": text,
				})
				continue
			}

			// inlineData (Base64 Image) part.
			if id, ok := pm["inlineData"].(map[string]interface{}); ok {
				mimeType, _ := id["mimeType"].(string)
				data, _ := id["data"].(string)
				if mimeType != "" && data != "" {
					contentBlocks = append(contentBlocks, map[string]interface{}{
						"type": "image_url",
						"image_url": map[string]interface{}{
							"url": "data:" + mimeType + ";base64," + data,
						},
					})
				}
				continue
			}

			// functionCall → tool_calls (assistant message).
			fc := getMapField(pm, "functionCall", "function_call")
			if fc != nil {
				name, _ := fc["name"].(string)
				if strings.TrimSpace(name) == "" {
					continue
				}
				args := fc["args"]
				argsStr := ""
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
				output := ""
				if s, ok := respData.(string); ok {
					output = s
				} else if respData != nil {
					b, _ := json.Marshal(respData)
					output = string(b)
				}
				toolResults = append(toolResults, map[string]interface{}{
					"role":         "tool",
					"tool_call_id": callID,
					"content":      output,
				})
				continue
			}
		}

		// Emit assistant message with optional tool_calls.
		if role == "assistant" {
			msg := map[string]interface{}{
				"role": "assistant",
			}
			// Assistant content can be blocks or string. For compatibility,
			// if it's only text, use a string.
			if len(contentBlocks) == 1 {
				if t, ok := contentBlocks[0].(map[string]interface{})["text"].(string); ok {
					msg["content"] = t
				}
			} else if len(contentBlocks) > 1 {
				msg["content"] = contentBlocks
			}
			
			if len(toolCalls) > 0 {
				msg["tool_calls"] = toolCalls
			}
			// Only append if there is actual content or tool calls.
			if msg["content"] != nil || len(toolCalls) > 0 {
				messages = append(messages, msg)
			}
			continue
		}

		// Emit tool result messages (one per result).
		if len(toolResults) > 0 {
			messages = append(messages, toolResults...)
		}

		// Emit user message.
		if len(contentBlocks) > 0 {
			msg := map[string]interface{}{
				"role": role,
			}
			if len(contentBlocks) == 1 {
				if t, ok := contentBlocks[0].(map[string]interface{})["text"].(string); ok {
					msg["content"] = t
				} else {
					msg["content"] = contentBlocks
				}
			} else {
				msg["content"] = contentBlocks
			}
			messages = append(messages, msg)
		}
	}

	return messages
}

// convertV1InternalToChatTools converts v1internal tools → Chat Completions tools array.
func convertV1InternalToChatTools(v1Body map[string]interface{}) []interface{} {
	var source map[string]interface{}
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	} else {
		source = v1Body
	}

	tools, ok := source["tools"].([]interface{})
	if !ok {
		if outerTools, ok := v1Body["tools"].([]interface{}); ok {
			tools = outerTools
		}
	}

	var chatTools []interface{}

	for _, t := range tools {
		tm, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		// Skip Google Search grounding tools.
		if _, ok := tm["googleSearchRetrieval"]; ok {
			continue
		}
		if _, ok := tm["googleSearch"]; ok {
			continue
		}
		if fds, ok := tm["functionDeclarations"].([]interface{}); ok {
			for _, fd := range fds {
				if fdm, ok := fd.(map[string]interface{}); ok {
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
							"name":       fdm["name"],
							"parameters": params,
						},
					}
					if desc, ok := fdm["description"].(string); ok && desc != "" {
						tool["function"].(map[string]interface{})["description"] = desc
					}
					chatTools = append(chatTools, tool)
				}
			}
		}
	}

	return chatTools
}

// convertChatSSEToV1Internal converts a single Chat Completions SSE data payload
// to a v1internal SSE data line.
func convertChatSSEToV1Internal(dataStr string, stats *UsageStats, pendingToolCalls map[string]*pendingToolCall) string {
	if dataStr == "[DONE]" {
		return ""
	}

	var evt map[string]interface{}
	if json.Unmarshal([]byte(dataStr), &evt) != nil {
		return ""
	}

	// Extract usage if present (some providers send it inline).
	if usage, ok := evt["usage"].(map[string]interface{}); ok {
		if v, ok := usage["prompt_tokens"].(float64); ok {
			stats.PromptTokens = int(v)
		}
		if v, ok := usage["completion_tokens"].(float64); ok {
			stats.CandidateTokens = int(v)
		}
	}

	choices, ok := evt["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return ""
	}

	choice, ok := choices[0].(map[string]interface{})
	if !ok {
		return ""
	}

	// Check finish_reason.
	finishReason, _ := choice["finish_reason"].(string)

	emitFinish := func() string {
		var lines []string
		var parts []interface{}

		// Emit any completed tool calls.
		for _, ptc := range pendingToolCalls {
			if ptc.name == "" {
				continue
			}
			var args interface{} = map[string]interface{}{}
			if ptc.argsBuilder.Len() > 0 {
				if json.Unmarshal([]byte(ptc.argsBuilder.String()), &args) != nil {
					args = map[string]interface{}{}
				}
			}
			fc := map[string]interface{}{
				"name": ptc.name,
				"args": args,
			}
			if ptc.id != "" {
				fc["id"] = ptc.id
			}
			parts = append(parts, map[string]interface{}{"functionCall": fc})
		}

		// Clear pending.
		for k := range pendingToolCalls {
			delete(pendingToolCalls, k)
		}

		if len(parts) > 0 {
			v1Resp := map[string]interface{}{
				"candidates": []interface{}{
					map[string]interface{}{
						"finishReason": "STOP",
						"content": map[string]interface{}{
							"role":  "model",
							"parts": parts,
						},
					},
				},
			}
			b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
			lines = append(lines, "data: "+string(b))
		} else {
			// Emit stop for text completion.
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
			lines = append(lines, "data: "+string(b))
		}
		
		return strings.Join(lines, "\n\n")
	}

	delta, ok := choice["delta"].(map[string]interface{})
	if !ok {
		// On finish, emit the pending tool calls if any, then the stop signal.
		if finishReason == "tool_calls" || finishReason == "stop" {
			return emitFinish()
		}
		return ""
	}

	// Handle text content delta.
	if content, ok := delta["content"].(string); ok && content != "" {
		v1Resp := map[string]interface{}{
			"candidates": []interface{}{
				map[string]interface{}{
					"content": map[string]interface{}{
						"role": "model",
						"parts": []interface{}{
							map[string]interface{}{"text": content},
						},
					},
				},
			},
		}
		b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
		return "data: " + string(b)
	}

	// Handle tool_calls delta (streamed incrementally).
	if toolCallsRaw, ok := delta["tool_calls"].([]interface{}); ok {
		for _, tcRaw := range toolCallsRaw {
			tc, ok := tcRaw.(map[string]interface{})
			if !ok {
				continue
			}
			// Index identifies which tool call this delta belongs to.
			index := 0
			if idx, ok := tc["index"].(float64); ok {
				index = int(idx)
			}
			key := string(rune('0' + index))
			ptc, exists := pendingToolCalls[key]
			if !exists {
				ptc = &pendingToolCall{}
				pendingToolCalls[key] = ptc
			}
			if id, ok := tc["id"].(string); ok && id != "" {
				ptc.id = id
			}
			if fn, ok := tc["function"].(map[string]interface{}); ok {
				if name, ok := fn["name"].(string); ok && name != "" {
					ptc.name = name
				}
				if argsDelta, ok := fn["arguments"].(string); ok {
					ptc.argsBuilder.WriteString(argsDelta)
				}
			}
		}
		return ""
	}

	// Handle finish_reason in delta.
	if finishReason == "stop" || finishReason == "tool_calls" {
		return emitFinish()
	}

	return ""
}

// pendingToolCall accumulates streaming tool call deltas.
type pendingToolCall struct {
	id          string
	name        string
	argsBuilder strings.Builder
}

// convertChatResponseToV1Internal converts a non-streaming Chat Completions response.
func convertChatResponseToV1Internal(chatResp map[string]interface{}) map[string]interface{} {
	var parts []interface{}

	choices, ok := chatResp["choices"].([]interface{})
	if ok && len(choices) > 0 {
		choice, _ := choices[0].(map[string]interface{})
		if choice != nil {
			msg, _ := choice["message"].(map[string]interface{})
			if msg != nil {
				// Text content.
				if content, ok := msg["content"].(string); ok && content != "" {
					parts = append(parts, map[string]interface{}{"text": content})
				}
				// Tool calls.
				if toolCalls, ok := msg["tool_calls"].([]interface{}); ok {
					for _, tcRaw := range toolCalls {
						tc, ok := tcRaw.(map[string]interface{})
						if !ok {
							continue
						}
						fn, _ := tc["function"].(map[string]interface{})
						if fn == nil {
							continue
						}
						name, _ := fn["name"].(string)
						argsStr, _ := fn["arguments"].(string)
						var args interface{}
						if json.Unmarshal([]byte(argsStr), &args) != nil {
							args = argsStr
						}
						fcMap := map[string]interface{}{
							"name": name,
							"args": args,
						}
						if id, ok := tc["id"].(string); ok && id != "" {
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
