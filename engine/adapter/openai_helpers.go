package adapter

import (
	"encoding/json"
	"strings"
)

// ── OpenAI conversion helpers ────────────────────────────────────────────────

// convertV1InternalToOpenAIInput converts v1internal contents to OpenAI input array.
func convertV1InternalToOpenAIInput(v1Body map[string]interface{}) []interface{} {
	var source map[string]interface{}
	if req, ok := v1Body["request"].(map[string]interface{}); ok {
		source = req
	} else {
		source = v1Body
	}

	// Add system instruction as developer message.
	var input []interface{}
	if sysInstr := extractSystemInstruction(v1Body); sysInstr != "" {
		input = append(input, map[string]interface{}{
			"role": "developer",
			"content": []interface{}{
				map[string]interface{}{
					"type": "input_text",
					"text": sysInstr,
				},
			},
		})
	}

	contents, ok := source["contents"].([]interface{})
	if !ok {
		return input
	}

	// Track skipped (empty-name) call_ids so we can drop their matching outputs.
	skippedCallIDs := map[string]bool{}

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
				blockType := "input_text"
				if role == "assistant" {
					blockType = "output_text"
				}
				contentBlocks = append(contentBlocks, map[string]interface{}{
					"type": blockType,
					"text": text,
				})
				continue
			}

			// inlineData (Base64 Image) part.
			if id, ok := pm["inlineData"].(map[string]interface{}); ok {
				mimeType, _ := id["mimeType"].(string)
				data, _ := id["data"].(string)
				if mimeType != "" && data != "" {
					// Convert to data URL format often expected by OpenAI-style wrappers
					dataURL := "data:" + mimeType + ";base64," + data
					contentBlocks = append(contentBlocks, map[string]interface{}{
						"type": "input_image", // Or image_url depending on the backend, GPTProto usually maps this
						"image": dataURL,
					})
				}
				continue
			}

			// functionCall → function_call output item.
			fc := getMapField(pm, "functionCall", "function_call")
			if fc != nil {
				name, _ := fc["name"].(string)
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
				// Skip malformed function calls with empty name (OpenAI rejects them).
				if strings.TrimSpace(name) == "" {
					skippedCallIDs[callID] = true
					continue
				}
				// Add as a separate input item.
				input = append(input, map[string]interface{}{
					"type":      "function_call",
					"call_id":   callID,
					"name":      name,
					"arguments": argsStr,
				})
				continue
			}

			// functionResponse → function_call_output.
			fr := getMapField(pm, "functionResponse", "function_response")
			if fr != nil {
				name, _ := fr["name"].(string)
				callID := "call_" + name
				if id, ok := fr["id"].(string); ok && id != "" {
					callID = id
				}
				// Drop outputs whose paired call was skipped.
				if skippedCallIDs[callID] {
					continue
				}
				respData := fr["response"]
				output := ""
				if s, ok := respData.(string); ok {
					output = s
				} else if respData != nil {
					b, _ := json.Marshal(respData)
					output = string(b)
				}
				input = append(input, map[string]interface{}{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  output,
				})
				continue
			}
		}

		if len(contentBlocks) > 0 {
			input = append(input, map[string]interface{}{
				"role":    role,
				"content": contentBlocks,
			})
		}
	}
	return input
}

// convertV1InternalToOpenAITools converts v1internal tools to OpenAI format.
func convertV1InternalToOpenAITools(v1Body map[string]interface{}) []interface{} {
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

	var oaiTools []interface{}
	hasSearch := false

	for _, t := range tools {
		tm, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		if _, ok := tm["googleSearchRetrieval"]; ok {
			hasSearch = true
			continue
		}
		if _, ok := tm["googleSearch"]; ok {
			hasSearch = true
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
						"type":       "function",
						"name":       fdm["name"],
						"parameters": params,
					}
					if desc, ok := fdm["description"].(string); ok && desc != "" {
						tool["description"] = desc
					}
					oaiTools = append(oaiTools, tool)
				}
			}
		}
	}

	if hasSearch {
		oaiTools = append(oaiTools, map[string]interface{}{
			"type": "web_search_preview",
		})
	}

	return oaiTools
}

// convertSchemaTypesToLowercase recursively converts "type" field values to lowercase
// in JSON Schema definitions, to be compatible with OpenAI.
func convertSchemaTypesToLowercase(schema interface{}) interface{} {
	switch s := schema.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{})
		for k, v := range s {
			if k == "type" {
				if str, ok := v.(string); ok {
					out[k] = strings.ToLower(str)
				} else {
					out[k] = v
				}
			} else {
				out[k] = convertSchemaTypesToLowercase(v)
			}
		}
		return out
	case []interface{}:
		var out []interface{}
		for _, v := range s {
			out = append(out, convertSchemaTypesToLowercase(v))
		}
		return out
	default:
		return s
	}
}

// convertOpenAISSEToV1Internal converts a single OpenAI SSE data payload
// to a v1internal SSE data line.
func convertOpenAISSEToV1Internal(dataStr string, stats *UsageStats) string {
	if dataStr == "[DONE]" {
		return ""
	}

	var evt map[string]interface{}
	if json.Unmarshal([]byte(dataStr), &evt) != nil {
		return ""
	}

	evtType, _ := evt["type"].(string)

	switch evtType {
	case "response.output_text.delta":
		delta, _ := evt["delta"].(string)
		if delta == "" {
			return ""
		}
		v1Resp := map[string]interface{}{
			"candidates": []interface{}{
				map[string]interface{}{
					"content": map[string]interface{}{
						"role": "model",
						"parts": []interface{}{
							map[string]interface{}{"text": delta},
						},
					},
				},
			},
		}
		b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
		return "data: " + string(b)

	case "response.function_call_arguments.delta":
		// Skip - name not available here. We emit the full call on output_item.done.
		return ""

	case "response.output_item.done":
		// Emit complete function call when item.type == "function_call".
		item, ok := evt["item"].(map[string]interface{})
		if !ok {
			return ""
		}
		itemType, _ := item["type"].(string)
		if itemType != "function_call" {
			return ""
		}
		name, _ := item["name"].(string)
		if strings.TrimSpace(name) == "" {
			return ""
		}
		argsStr, _ := item["arguments"].(string)
		var args interface{} = map[string]interface{}{}
		if argsStr != "" {
			var parsed interface{}
			if json.Unmarshal([]byte(argsStr), &parsed) == nil {
				args = parsed
			}
		}
		callID, _ := item["call_id"].(string)
		fcMap := map[string]interface{}{
			"name": name,
			"args": args,
		}
		if callID != "" {
			fcMap["id"] = callID
		}
		v1Resp := map[string]interface{}{
			"candidates": []interface{}{
				map[string]interface{}{
					"content": map[string]interface{}{
						"role": "model",
						"parts": []interface{}{
							map[string]interface{}{
								"functionCall": fcMap,
							},
						},
					},
				},
			},
		}
		b, _ := json.Marshal(map[string]interface{}{"response": v1Resp})
		return "data: " + string(b)

	case "response.completed":
		// Extract usage from completed response.
		if resp, ok := evt["response"].(map[string]interface{}); ok {
			if usage, ok := resp["usage"].(map[string]interface{}); ok {
				if v, ok := usage["prompt_tokens"].(float64); ok {
					stats.PromptTokens = int(v)
				}
				if v, ok := usage["completion_tokens"].(float64); ok {
					stats.CandidateTokens = int(v)
				}
			}
		}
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

	default:
		return ""
	}
}

// convertOpenAIResponseToV1Internal converts a non-streaming OpenAI response.
func convertOpenAIResponseToV1Internal(oaiResp map[string]interface{}) map[string]interface{} {
	var parts []interface{}

	// OpenAI output can be a string or array.
	switch output := oaiResp["output"].(type) {
	case string:
		parts = append(parts, map[string]interface{}{"text": output})
	case []interface{}:
		for _, item := range output {
			im, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			iType, _ := im["type"].(string)
			switch iType {
			case "message":
				if content, ok := im["content"].([]interface{}); ok {
					for _, cb := range content {
						if cbm, ok := cb.(map[string]interface{}); ok {
							if text, ok := cbm["text"].(string); ok {
								parts = append(parts, map[string]interface{}{"text": text})
							}
						}
					}
				}
			case "function_call":
				name, _ := im["name"].(string)
				argsStr, _ := im["arguments"].(string)
				var args interface{}
				if json.Unmarshal([]byte(argsStr), &args) != nil {
					args = argsStr
				}
				parts = append(parts, map[string]interface{}{
					"functionCall": map[string]interface{}{
						"name": name,
						"args": args,
					},
				})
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
