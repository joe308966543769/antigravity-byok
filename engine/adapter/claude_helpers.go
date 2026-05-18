package adapter

import (
	"encoding/json"
	"strings"
)

// ── Claude message conversion helpers ────────────────────────────────────────

// extractSystemInstruction pulls system instruction text from v1internal body.
func extractSystemInstruction(v1Body map[string]interface{}) string {
	// Try outer-level systemInstruction.
	si, ok := v1Body["systemInstruction"].(map[string]interface{})
	if !ok {
		if req, ok := v1Body["request"].(map[string]interface{}); ok {
			si, _ = req["systemInstruction"].(map[string]interface{})
		}
	}
	if si == nil {
		return ""
	}
	parts, ok := si["parts"].([]interface{})
	if !ok {
		return ""
	}
	var sb strings.Builder
	for _, p := range parts {
		if pm, ok := p.(map[string]interface{}); ok {
			if t, ok := pm["text"].(string); ok {
				sb.WriteString(t)
			}
		}
	}
	return sb.String()
}

// convertV1InternalToClaudeMessages converts v1internal contents → Claude messages array.
func convertV1InternalToClaudeMessages(v1Body map[string]interface{}) []interface{} {
	var source map[string]interface{}
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	} else {
		source = v1Body
	}

	contents, ok := source["contents"].([]interface{})
	if !ok {
		return []interface{}{}
	}

	var messages []interface{}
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
						"type": "image",
						"source": map[string]interface{}{
							"type":       "base64",
							"media_type": mimeType,
							"data":       data,
						},
					})
				}
				continue
			}

			// functionCall → tool_use.
			fc := getMapField(pm, "functionCall", "function_call")
			if fc != nil {
				name, _ := fc["name"].(string)
				args := fc["args"]
				id := "toolu_" + name // Generate a stable ID from name.
				if idVal, ok := fc["id"].(string); ok && idVal != "" {
					id = idVal
				}
				contentBlocks = append(contentBlocks, map[string]interface{}{
					"type":  "tool_use",
					"id":    id,
					"name":  name,
					"input": args,
				})
				continue
			}

			// functionResponse → tool_result.
			fr := getMapField(pm, "functionResponse", "function_response")
			if fr != nil {
				name, _ := fr["name"].(string)
				toolUseID := "toolu_" + name
				if idVal, ok := fr["id"].(string); ok && idVal != "" {
					toolUseID = idVal
				}
				respData := fr["response"]
				respStr := ""
				if s, ok := respData.(string); ok {
					respStr = s
				} else if respData != nil {
					b, _ := json.Marshal(respData)
					respStr = string(b)
				}
				contentBlocks = append(contentBlocks, map[string]interface{}{
					"type":         "tool_result",
					"tool_use_id": toolUseID,
					"content":     respStr,
				})
				continue
			}
		}

		if len(contentBlocks) > 0 {
			// Claude strictly requires alternating roles: user, assistant, user...
			// If this message has the same role as the last one, merge their contents.
			if len(messages) > 0 {
				lastMsg := messages[len(messages)-1].(map[string]interface{})
				if lastMsg["role"] == role {
					lastContent := lastMsg["content"].([]interface{})
					lastMsg["content"] = append(lastContent, contentBlocks...)
					continue
				}
			}

			messages = append(messages, map[string]interface{}{
				"role":    role,
				"content": contentBlocks,
			})
		}
	}

	// Claude strictly requires the first message to be 'user'.
	if len(messages) > 0 {
		first := messages[0].(map[string]interface{})
		if first["role"] != "user" {
			// Prepend a dummy user message if the first is assistant.
			dummy := map[string]interface{}{
				"role": "user",
				"content": []interface{}{
					map[string]interface{}{"type": "text", "text": "..."},
				},
			}
			messages = append([]interface{}{dummy}, messages...)
		}
	}

	return messages
}

// getMapField extracts a map field trying multiple key names.
func getMapField(m map[string]interface{}, keys ...string) map[string]interface{} {
	for _, k := range keys {
		if v, ok := m[k].(map[string]interface{}); ok {
			return v
		}
	}
	return nil
}

// convertV1InternalToClaudeTools converts v1internal tools to Claude format.
func convertV1InternalToClaudeTools(v1Body map[string]interface{}) []interface{} {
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

	var claudeTools []interface{}
	hasSearch := false

	for _, t := range tools {
		tm, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		// Check for Google Search grounding → convert to Claude web_search.
		if _, ok := tm["googleSearchRetrieval"]; ok {
			hasSearch = true
			continue
		}
		if _, ok := tm["googleSearch"]; ok {
			hasSearch = true
			continue
		}
		// Pass through functionDeclarations as native Claude tools.
		if fds, ok := tm["functionDeclarations"].([]interface{}); ok {
			for _, fd := range fds {
				if fdm, ok := fd.(map[string]interface{}); ok {
					inputSchema, _ := fdm["parameters"].(map[string]interface{})
					if inputSchema == nil {
						inputSchema = map[string]interface{}{"type": "object"}
					} else {
						inputSchema = fixSchemaTypes(inputSchema)
					}
					claudeTools = append(claudeTools, map[string]interface{}{
						"name":         fdm["name"],
						"description":  fdm["description"],
						"input_schema": inputSchema,
					})
				}
			}
		}
	}

	if hasSearch {
		claudeTools = append(claudeTools, map[string]interface{}{
			"type":     "web_search_20250305",
			"name":     "web_search",
			"max_uses": 5,
		})
	}

	return claudeTools
}

// fixSchemaTypes recursively lowercases the "type" field in JSON schemas
// because Gemini often uses UPPERCASE types (e.g., "OBJECT", "STRING")
// whereas Claude strictly expects lowercase (e.g., "object", "string").
func fixSchemaTypes(schema map[string]interface{}) map[string]interface{} {
	fixed := make(map[string]interface{})
	for k, v := range schema {
		if k == "type" {
			if s, ok := v.(string); ok {
				fixed[k] = strings.ToLower(s)
			} else {
				fixed[k] = v
			}
		} else if m, ok := v.(map[string]interface{}); ok {
			fixed[k] = fixSchemaTypes(m)
		} else if arr, ok := v.([]interface{}); ok {
			var newArr []interface{}
			for _, item := range arr {
				if m, ok := item.(map[string]interface{}); ok {
					newArr = append(newArr, fixSchemaTypes(m))
				} else {
					newArr = append(newArr, item)
				}
			}
			fixed[k] = newArr
		} else {
			fixed[k] = v
		}
	}
	return fixed
}

// convertClaudeSSEToV1Internal converts a single Claude SSE data payload
// to a v1internal SSE data line.
func (c *ClaudeAdapter) convertClaudeSSEToV1Internal(
	dataStr string, stats *UsageStats,
	currentToolUseID *string, currentToolName *string,
	currentToolInput *strings.Builder,
) string {
	var evt map[string]interface{}
	if json.Unmarshal([]byte(dataStr), &evt) != nil {
		return ""
	}

	evtType, _ := evt["type"].(string)

	switch evtType {
	case "content_block_start":
		cb, _ := evt["content_block"].(map[string]interface{})
		if cb == nil {
			return ""
		}
		cbType, _ := cb["type"].(string)
		if cbType == "tool_use" {
			*currentToolUseID, _ = cb["id"].(string)
			*currentToolName, _ = cb["name"].(string)
			currentToolInput.Reset()
			return ""
		}
		return ""

	case "content_block_delta":
		delta, _ := evt["delta"].(map[string]interface{})
		if delta == nil {
			return ""
		}
		deltaType, _ := delta["type"].(string)
		if deltaType == "text_delta" {
			text, _ := delta["text"].(string)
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
			return "data: " + string(b)
		} else if deltaType == "input_json_delta" {
			partial, _ := delta["partial_json"].(string)
			currentToolInput.WriteString(partial)
			return ""
		}
		return ""

	case "content_block_stop":
		if *currentToolName != "" {
			var args map[string]interface{}
			if err := json.Unmarshal([]byte(currentToolInput.String()), &args); err != nil {
				args = make(map[string]interface{})
			}
			
			v1Resp := map[string]interface{}{
				"candidates": []interface{}{
					map[string]interface{}{
						"content": map[string]interface{}{
							"role": "model",
							"parts": []interface{}{
								map[string]interface{}{
									"functionCall": map[string]interface{}{
										"name": *currentToolName,
										"args": args,
										"id":   *currentToolUseID,
									},
								},
							},
						},
					},
				},
			}
			
			*currentToolName = ""
			*currentToolUseID = ""
			currentToolInput.Reset()
			
			b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
			return "data: " + string(b)
		}
		return ""

	case "message_delta":
		// Extract usage from final delta.
		if usage, ok := evt["usage"].(map[string]interface{}); ok {
			if v, ok := usage["output_tokens"].(float64); ok {
				stats.CandidateTokens = int(v)
			}
		}
		// Emit finishReason.
		v1Resp := map[string]interface{}{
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
		b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
		return "data: " + string(b)

	case "message_start":
		if msg, ok := evt["message"].(map[string]interface{}); ok {
			if usage, ok := msg["usage"].(map[string]interface{}); ok {
				if v, ok := usage["input_tokens"].(float64); ok {
					stats.PromptTokens = int(v)
				}
			}
		}
		return ""

	default:
		return ""
	}
}

// convertClaudeResponseToV1Internal converts a non-streaming Claude response
// to v1internal Gemini-like format.
func convertClaudeResponseToV1Internal(claudeResp map[string]interface{}) map[string]interface{} {
	content, _ := claudeResp["content"].([]interface{})

	var parts []interface{}
	for _, c := range content {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		cType, _ := cm["type"].(string)
		switch cType {
		case "text":
			parts = append(parts, map[string]interface{}{
				"text": cm["text"],
			})
		case "tool_use":
			parts = append(parts, map[string]interface{}{
				"functionCall": map[string]interface{}{
					"name": cm["name"],
					"args": cm["input"],
				},
			})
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
