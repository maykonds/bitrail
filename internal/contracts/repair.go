package contracts

import (
	"bytes"
	"encoding/json"
	"strings"
)

// RepairJSON applies conservative, deterministic (0-token) repairs to a CLI output that
// failed strict extraction/parsing, returning syntactically valid JSON candidates in
// priority order. Repairs:
//   - START marker without END (truncated output or omitted marker): last START to EOF;
//   - ```json fences inside the payload;
//   - trailing commas before '}' or ']' (outside strings);
//   - typographic double quotes used as JSON delimiters (outside strings).
//
// Every candidate is re-checked with json.Valid; callers must still run contract validation.
func RepairJSON(raw string) [][]byte {
	var segments []string
	if idx := strings.LastIndex(raw, JSONStartMarker); idx != -1 {
		seg := raw[idx+len(JSONStartMarker):]
		if end := strings.Index(seg, JSONEndMarker); end != -1 {
			seg = seg[:end]
		}
		segments = append(segments, seg)
	} else {
		matches := fencedBlockRe.FindAllStringSubmatchIndex(raw, -1)
		for i := len(matches) - 1; i >= 0; i-- {
			segments = append(segments, raw[matches[i][2]:matches[i][3]])
		}
		// Unterminated trailing fence (output cut mid-block).
		if idx := strings.LastIndex(raw, "```json"); idx != -1 && (len(matches) == 0 || idx >= matches[len(matches)-1][1]) {
			segments = append(segments, raw[idx:])
		}
		segments = append(segments, raw)
	}

	var out [][]byte
	seen := map[string]bool{}
	for _, seg := range segments {
		cand := repairSegment(seg)
		if cand == nil || seen[string(cand)] {
			continue
		}
		seen[string(cand)] = true
		out = append(out, cand)
	}
	return out
}

func repairSegment(seg string) []byte {
	s := strings.TrimSpace(stripJSONFences(seg))
	if s == "" {
		return nil
	}
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") {
		return nil
	}
	s = normalizeTypographicQuotes(s)
	s = removeTrailingCommas(s)
	return firstJSONValue([]byte(s))
}

// stripJSONFences removes a leading ``` / ```json fence line and a trailing ``` fence.
func stripJSONFences(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "```") {
		if nl := strings.IndexByte(t, '\n'); nl != -1 {
			t = t[nl+1:]
		} else {
			t = ""
		}
	}
	t = strings.TrimSpace(t)
	if strings.HasSuffix(t, "```") {
		t = t[:len(t)-3]
	}
	return t
}

// firstJSONValue decodes the first complete JSON value, ignoring trailing prose.
func firstJSONValue(b []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(b))
	var v json.RawMessage
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	v = bytes.TrimSpace(v)
	if !json.Valid(v) {
		return nil
	}
	return v
}

// removeTrailingCommas drops ',' that is followed (ignoring whitespace) by '}' or ']',
// only outside JSON strings.
func removeTrailingCommas(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inStr, esc := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
				j++
			}
			if j < len(s) && (s[j] == '}' || s[j] == ']') {
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// normalizeTypographicQuotes replaces “ ” with '"' only when they act as string
// delimiters, i.e. outside ASCII-quoted strings. Typographic quotes inside a regular
// JSON string are content and are left untouched.
func normalizeTypographicQuotes(s string) string {
	if !strings.ContainsAny(s, "“”") {
		return s
	}
	const (
		outside = iota
		asciiStr
		typoStr
	)
	var b strings.Builder
	b.Grow(len(s))
	state, esc := outside, false
	for _, r := range s {
		switch state {
		case outside:
			switch r {
			case '"':
				state = asciiStr
			case '“', '”':
				state = typoStr
				r = '"'
			}
		case asciiStr:
			switch {
			case esc:
				esc = false
			case r == '\\':
				esc = true
			case r == '"':
				state = outside
			}
		case typoStr:
			switch {
			case esc:
				esc = false
			case r == '\\':
				esc = true
			case r == '”' || r == '“':
				state = outside
				r = '"'
			case r == '"':
				// An ASCII quote inside a typographic string would break JSON: escape it.
				b.WriteString(`\"`)
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
