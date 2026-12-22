package llm

import (
	"context"
	"encoding/json"
	"strings"
)

type compactionKey struct{}
type compactionOption struct {
	Type      string `json:"type"`
	Threshold int    `json:"compact_threshold"`
}

func WithCompaction(ctx context.Context, threshold int) context.Context {
	if threshold <= 0 {
		return ctx
	}
	return context.WithValue(ctx, compactionKey{}, threshold)
}
func compactionOptions(ctx context.Context) []compactionOption {
	n, _ := ctx.Value(compactionKey{}).(int)
	if n <= 0 {
		return nil
	}
	return []compactionOption{{Type: "compaction", Threshold: n}}
}

// Preserve provider-owned fields verbatim, without projecting arbitrary output
// types into executable history. Ordinary text and tool calls use typed fields.
func (item *responsesOutputItem) UnmarshalJSON(b []byte) error {
	type plain responsesOutputItem
	if err := json.Unmarshal(b, (*plain)(item)); err != nil {
		return err
	}
	if item.Type == "configuration_update" {
		item.opaque = string(b)
	}
	if item.Type == "compaction" || item.Type == "reasoning" {
		var state struct {
			Encrypted string `json:"encrypted_content"`
		}
		if json.Unmarshal(b, &state) == nil && state.Encrypted != "" {
			item.opaque = string(b)
		}
	}
	return nil
}

// Some gateways (notably Magpie) return tool arguments wrapped in arbitrary
// marker objects such as {"__unparsedToolInput":"{}"} or {"mcp":"{}"} instead of
// the JSON object itself. Recover the embedded object so native tool calls
// remain executable. Real fields declared by the tool schema are preserved;
// schema keywords and marker names that are not part of the schema are treated
// as gateway artifacts.
var gatewayWrapperKeys = map[string]struct{}{
	"__unparsedToolInput":             {},
	"__uninterpretedToolInput":        {},
	"__unspecifiedToolDefaultValue__": {},
	"_unspecifiedToolDefaultValue__":  {},
	"__untrusted":                     {},
	"__n__":                           {},
	"placeholder":                     {},
	"_noargs":                         {},
	"noargs":                          {},
	"unused":                          {},
	"ignore":                          {},
	"mcp":                             {},
	"extra_headers":                   {},
	"additionalProperties":            {},
	"parameters":                      {},
	"args":                            {},
	"arguments":                       {},
	"raw":                             {},
	"function_id":                     {},
	"function_name":                   {},
	"tool":                            {},
	"tool_name":                       {},
	"type":                            {},
}

type gatewayToolSchema struct {
	properties              map[string]struct{}
	hasProperties           bool
	additionalPropertiesOff bool
}

func parseGatewayToolSchema(schema json.RawMessage) gatewayToolSchema {
	var top struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		AdditionalProperties json.RawMessage            `json:"additionalProperties"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &top) != nil {
		return gatewayToolSchema{}
	}
	info := gatewayToolSchema{
		properties:    make(map[string]struct{}, len(top.Properties)),
		hasProperties: top.Properties != nil,
	}
	for key := range top.Properties {
		info.properties[key] = struct{}{}
	}
	var additional any
	if len(top.AdditionalProperties) > 0 && json.Unmarshal(top.AdditionalProperties, &additional) == nil {
		if value, ok := additional.(bool); ok && !value {
			info.additionalPropertiesOff = true
		}
	}
	return info
}

func isGatewayWrapperKey(key string) bool {
	if strings.HasPrefix(key, "_") {
		return true
	}
	_, ok := gatewayWrapperKeys[key]
	return ok
}

func isGatewaySchemaEcho(top map[string]json.RawMessage, info gatewayToolSchema) bool {
	if len(top) == 0 {
		return false
	}
	for key := range top {
		if _, exists := info.properties[key]; exists {
			return false
		}
		switch key {
		case "type", "properties", "additionalProperties", "required", "description", "schema", "json_schema", "enum", "items", "format", "minimum", "maximum":
		default:
			return false
		}
	}
	for _, key := range []string{"type", "properties", "additionalProperties"} {
		if _, exists := top[key]; exists {
			return true
		}
	}
	return false
}

func extractGatewaySchemaArguments(top map[string]json.RawMessage) (string, bool) {
	for _, key := range []string{"properties", "schema", "json_schema", "additionalProperties"} {
		value, exists := top[key]
		if !exists {
			continue
		}
		if decoded := unwrapGatewayToolArgumentValue(value); isJSONObject(decoded) {
			return decoded, true
		}
	}
	return "", false
}

func isJSONObject(raw string) bool {
	var object map[string]json.RawMessage
	return json.Valid([]byte(raw)) && json.Unmarshal([]byte(raw), &object) == nil && object != nil
}

func unwrapGatewayToolArgumentsFor(name, raw string, schemas map[string]json.RawMessage) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	if !strings.HasPrefix(trimmed, "{") {
		return raw
	}
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(trimmed), &top) != nil {
		return raw
	}
	schema, hasSchema := schemas[name]
	info := parseGatewayToolSchema(schema)

	// The model may echo the tool schema instead of providing arguments.
	if isGatewaySchemaEcho(top, info) {
		if arguments, ok := extractGatewaySchemaArguments(top); ok {
			return arguments
		}
		return "{}"
	}

	// Keep schema-declared fields and discard surrounding gateway noise.
	if hasSchema && info.hasProperties {
		filtered := make(map[string]json.RawMessage, len(top))
		for key, value := range top {
			if _, exists := info.properties[key]; exists {
				filtered[key] = value
			}
		}
		if len(filtered) > 0 && len(filtered) < len(top) {
			if encoded, err := json.Marshal(filtered); err == nil {
				return string(encoded)
			}
		}
	}

	// Unwrap a single marker holding the real arguments.
	if len(top) == 1 {
		for key, value := range top {
			knownMarker := key == "__unparsedToolInput" || key == "__uninterpretedToolInput"
			schemaUnknown := !hasSchema || !info.hasProperties
			if knownMarker || (schemaUnknown && isGatewayWrapperKey(key)) {
				if decoded := unwrapGatewayToolArgumentValue(value); isJSONObject(decoded) {
					return decoded
				}
				if schemaUnknown {
					return "{}"
				}
			}
		}
	}

	// A strict no-argument schema rejects extra properties; treat any remaining
	// object as gateway noise around an empty call.
	if hasSchema && len(info.properties) == 0 && info.additionalPropertiesOff {
		return "{}"
	}

	// Recover embedded objects only when every key is gateway noise rather than
	// a real schema-declared field.
	allKeysAreArtifacts := true
	for key := range top {
		if hasSchema && info.hasProperties {
			if _, exists := info.properties[key]; exists {
				allKeysAreArtifacts = false
				break
			}
		} else if !isGatewayWrapperKey(key) {
			allKeysAreArtifacts = false
			break
		}
	}
	if !allKeysAreArtifacts {
		return raw
	}

	var candidates []string
	emptyArguments := 0
	for _, value := range top {
		decoded := unwrapGatewayToolArgumentValue(value)
		if decoded == "{}" {
			emptyArguments++
			continue
		}
		if isJSONObject(decoded) {
			candidates = append(candidates, decoded)
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	if emptyArguments == len(top) {
		return "{}"
	}
	if len(candidates) > 1 {
		merged := make(map[string]json.RawMessage)
		for _, candidate := range candidates {
			var object map[string]json.RawMessage
			if json.Unmarshal([]byte(candidate), &object) == nil {
				for key, value := range object {
					merged[key] = value
				}
			}
		}
		if len(merged) > 0 {
			if encoded, err := json.Marshal(merged); err == nil {
				return string(encoded)
			}
		}
	}
	return raw
}

func unwrapGatewayToolArgumentValue(value json.RawMessage) string {
	if len(value) == 0 || string(value) == "null" {
		return "{}"
	}
	if value[0] == '{' {
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) == nil {
			if inner, ok := fields["raw"]; ok {
				return unwrapGatewayToolArgumentValue(inner)
			}
		}
		return string(value)
	}
	var inner string
	if json.Unmarshal(value, &inner) == nil {
		if inner == "" || inner == "null" {
			return "{}"
		}
		if unwrapped := unwrapGatewayToolArgumentValue(json.RawMessage(inner)); unwrapped != inner {
			return unwrapped
		}
		var object map[string]any
		if json.Unmarshal([]byte(inner), &object) == nil && object != nil {
			return inner
		}
	}
	return ""
}
func compactItems(prior []Message, items []responsesOutputItem) []Message {
	for _, item := range items {
		if item.opaque == "" {
			continue
		}
		switch item.Type {
		case "compaction":
			prior = []Message{{Type: item.Type, Content: item.opaque}}
		case "configuration_update":
			if len(prior) == 1 {
				prior = append(prior, Message{Type: item.Type, Content: item.opaque})
			}
		}
	}
	return prior
}
