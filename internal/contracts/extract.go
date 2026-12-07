package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	// JSONStartMarker delimits the start of a BitRail JSON contract payload in CLI output.
	JSONStartMarker = "<<<BITRAIL_JSON_START>>>"
	// JSONEndMarker delimits the end of a BitRail JSON contract payload in CLI output.
	JSONEndMarker = "<<<BITRAIL_JSON_END>>>"
)

var (
	// ErrJSONNotFound is returned when neither markers nor a fenced JSON block can be found.
	ErrJSONNotFound = errors.New("no valid JSON block found in output")
	fencedBlockRe   = regexp.MustCompile("(?s)```(?:json)?\\s*\\n(.*?)\\n?```")
)

// ExtractJSON extracts a JSON payload delimited by <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.
// Fallback: the last fenced markdown block containing valid JSON (or the raw trimmed payload if valid JSON).
func ExtractJSON(raw string) ([]byte, error) {
	if candidate, ok := extractLastMarkerBlock(raw); ok {
		trimmed := bytes.TrimSpace([]byte(candidate))
		if !json.Valid(trimmed) {
			if matches := fencedBlockRe.FindSubmatch(trimmed); len(matches) == 2 {
				unwrapped := bytes.TrimSpace(matches[1])
				if json.Valid(unwrapped) {
					return unwrapped, nil
				}
			}
			return trimmed, fmt.Errorf("invalid JSON between BitRail markers")
		}
		return trimmed, nil
	}

	// Fallback: last fenced block containing valid JSON.
	matches := fencedBlockRe.FindAllStringSubmatch(raw, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		candidate := bytes.TrimSpace([]byte(matches[i][1]))
		if len(candidate) > 0 && json.Valid(candidate) {
			return candidate, nil
		}
	}

	// Final fallback: raw trimmed text if it is a valid JSON object.
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed) {
		return trimmed, nil
	}

	return nil, ErrJSONNotFound
}

func extractLastMarkerBlock(raw string) (string, bool) {
	endIdx := strings.LastIndex(raw, JSONEndMarker)
	if endIdx == -1 {
		return "", false
	}
	beforeEnd := raw[:endIdx]
	startIdx := strings.LastIndex(beforeEnd, JSONStartMarker)
	if startIdx == -1 {
		return "", false
	}
	return beforeEnd[startIdx+len(JSONStartMarker):], true
}

// ParseJSON extracts and unmarshals a contract JSON payload into T, running validate if provided.
// When strict extraction/parsing/validation fails, deterministic repairs (RepairJSON) are tried
// before giving up, so callers never spend an LLM repair call on mechanically fixable output.
func ParseJSON[T any](raw string, validate func(*T) error) (*T, error) {
	payload, err := ExtractJSON(raw)
	if err == nil {
		out, perr := decodeContract(payload, validate)
		if perr == nil {
			return out, nil
		}
		err = perr
	}
	for _, cand := range RepairJSON(raw) {
		if out, rerr := decodeContract(cand, validate); rerr == nil {
			return out, nil
		}
	}
	return nil, err
}

func decodeContract[T any](payload []byte, validate func(*T) error) (*T, error) {
	var out T
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil, fmt.Errorf("unmarshal contract JSON: %w", err)
	}
	if validate != nil {
		if err := validate(&out); err != nil {
			return nil, fmt.Errorf("contract validation failed: %w", err)
		}
	}
	return &out, nil
}
