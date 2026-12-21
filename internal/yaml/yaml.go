// Package yaml parses multi-document Kubernetes YAML and JSON manifests using only the Go standard library.
package yaml

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ParseManifests parses YAML (single or multi-document separated by ---) or JSON
// (single object, array of objects, or Kubernetes List) into manifest maps.
func ParseManifests(data []byte) ([]map[string]any, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, nil
	}

	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return parseJSONManifests([]byte(trimmed))
	}

	docs := splitYAMLDocuments(trimmed)
	var out []map[string]any
	for idx, doc := range docs {
		val, err := parseYAMLDocument(doc)
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", idx+1, err)
		}
		if val == nil {
			continue
		}
		m, ok := val.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("document %d: expected mapping, got %T", idx+1, val)
		}
		out = append(out, unwrapList(m)...)
	}
	return out, nil
}

func parseJSONManifests(data []byte) ([]map[string]any, error) {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "[") {
		var arr []map[string]any
		if err := json.Unmarshal(data, &arr); err != nil {
			return nil, fmt.Errorf("parse json array: %w", err)
		}
		var out []map[string]any
		for _, item := range arr {
			if item != nil {
				out = append(out, unwrapList(item)...)
			}
		}
		return out, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse json object: %w", err)
	}
	if obj == nil {
		return nil, nil
	}
	return unwrapList(obj), nil
}

func unwrapList(obj map[string]any) []map[string]any {
	kind, _ := obj["kind"].(string)
	if kind == "List" {
		if items, ok := obj["items"].([]any); ok {
			var out []map[string]any
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					out = append(out, unwrapList(m)...)
				}
			}
			return out
		}
	}
	return []map[string]any{obj}
}

func splitYAMLDocuments(input string) []string {
	lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
	var docs []string
	var cur []string

	flush := func() {
		joined := strings.Join(cur, "\n")
		if strings.TrimSpace(joined) != "" {
			docs = append(docs, joined)
		}
		cur = nil
	}

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if isDocMarker(line, "---") {
			flush()
			continue
		}
		if isDocMarker(line, "...") && trim == "..." {
			flush()
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return docs
}

func isDocMarker(line, marker string) bool {
	if !strings.HasPrefix(line, marker) {
		return false
	}
	rest := line[len(marker):]
	return rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '#'
}

type line struct {
	indent int
	text   string
	raw    string
}

func parseYAMLDocument(doc string) (any, error) {
	rawLines := strings.Split(doc, "\n")
	var lines []line
	for _, r := range rawLines {
		stripped := stripComment(r)
		if strings.TrimSpace(stripped) == "" {
			continue
		}
		indent := countLeadingSpaces(r)
		if strings.ContainsRune(r[:indent], '\t') {
			return nil, fmt.Errorf("tab indentation is not supported: %q", r)
		}
		lines = append(lines, line{
			indent: indent,
			text:   strings.TrimSpace(stripped),
			raw:    r,
		})
	}
	if len(lines) == 0 {
		return nil, nil
	}
	p := &parser{lines: lines}
	return p.parseNode(lines[0].indent)
}

type parser struct {
	lines []line
	pos   int
}

func (p *parser) hasNext() bool {
	return p.pos < len(p.lines)
}

func (p *parser) peek() line {
	return p.lines[p.pos]
}

func (p *parser) parseNode(minIndent int) (any, error) {
	if !p.hasNext() {
		return nil, nil
	}
	cur := p.peek()
	if cur.indent < minIndent {
		return nil, nil
	}
	if isSeqItem(cur.text) {
		return p.parseSequence(cur.indent)
	}
	if strings.HasPrefix(cur.text, "{") || strings.HasPrefix(cur.text, "[") {
		p.pos++
		return parseFlowValue(cur.text)
	}
	if _, _, ok := splitKeyVal(cur.text); ok {
		return p.parseMapping(cur.indent)
	}
	p.pos++
	return parseScalar(cur.text)
}

func (p *parser) parseSequence(seqIndent int) ([]any, error) {
	var items []any
	for p.hasNext() {
		cur := p.peek()
		if cur.indent < seqIndent || !isSeqItem(cur.text) {
			break
		}
		if cur.indent > seqIndent {
			break
		}
		rest := strings.TrimSpace(strings.TrimPrefix(cur.text, "-"))
		p.pos++

		if rest == "" {
			if !p.hasNext() || p.peek().indent <= seqIndent {
				items = append(items, nil)
				continue
			}
			val, err := p.parseNode(p.peek().indent)
			if err != nil {
				return nil, err
			}
			items = append(items, val)
			continue
		}

		if isBlockScalarHeader(rest) {
			val := p.consumeBlockScalar(seqIndent, rest)
			items = append(items, val)
			continue
		}

		if k, v, ok := splitKeyVal(rest); ok {
			itemIndent := cur.indent + 2
			m := make(map[string]any)
			key, err := unquoteKey(k)
			if err != nil {
				return nil, err
			}
			if v == "" {
				if p.hasNext() && p.peek().indent > itemIndent {
					nested, err := p.parseNode(p.peek().indent)
					if err != nil {
						return nil, err
					}
					m[key] = nested
				} else if p.hasNext() && p.peek().indent == itemIndent && isSeqItem(p.peek().text) {
					nested, err := p.parseSequence(itemIndent)
					if err != nil {
						return nil, err
					}
					m[key] = nested
				} else {
					m[key] = nil
				}
			} else if isBlockScalarHeader(v) {
				m[key] = p.consumeBlockScalar(itemIndent, v)
			} else {
				parsed, err := parseInlineValue(v)
				if err != nil {
					return nil, err
				}
				m[key] = parsed
			}

			if p.hasNext() && p.peek().indent >= itemIndent && !isSeqItem(p.peek().text) {
				more, err := p.parseMapping(p.peek().indent)
				if err != nil {
					return nil, err
				}
				for mk, mv := range more {
					m[mk] = mv
				}
			}
			items = append(items, m)
			continue
		}

		val, err := parseInlineValue(rest)
		if err != nil {
			return nil, err
		}
		items = append(items, val)
	}
	return items, nil
}

func (p *parser) parseMapping(mapIndent int) (map[string]any, error) {
	m := make(map[string]any)
	for p.hasNext() {
		cur := p.peek()
		if cur.indent < mapIndent || cur.indent > mapIndent {
			break
		}
		if isSeqItem(cur.text) {
			break
		}
		k, v, ok := splitKeyVal(cur.text)
		if !ok {
			return nil, fmt.Errorf("expected key: value at %q", cur.text)
		}
		key, err := unquoteKey(k)
		if err != nil {
			return nil, err
		}
		p.pos++

		if v == "" {
			if p.hasNext() && p.peek().indent > mapIndent {
				nested, err := p.parseNode(p.peek().indent)
				if err != nil {
					return nil, err
				}
				m[key] = nested
			} else if p.hasNext() && p.peek().indent == mapIndent && isSeqItem(p.peek().text) {
				nested, err := p.parseSequence(mapIndent)
				if err != nil {
					return nil, err
				}
				m[key] = nested
			} else {
				m[key] = nil
			}
			continue
		}

		if isBlockScalarHeader(v) {
			m[key] = p.consumeBlockScalar(mapIndent, v)
			continue
		}

		val, err := parseInlineValue(v)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", key, err)
		}
		m[key] = val
	}
	return m, nil
}

func (p *parser) consumeBlockScalar(parentIndent int, header string) string {
	folded := strings.HasPrefix(header, ">")
	chomp := ""
	if strings.Contains(header, "-") {
		chomp = "-"
	} else if strings.Contains(header, "+") {
		chomp = "+"
	}

	var blockLines []string
	blockIndent := -1
	for p.hasNext() {
		cur := p.peek()
		if cur.indent <= parentIndent {
			break
		}
		if blockIndent == -1 {
			blockIndent = cur.indent
		}
		if cur.indent < blockIndent {
			break
		}
		rawTrimmed := ""
		if len(cur.raw) >= blockIndent {
			rawTrimmed = cur.raw[blockIndent:]
		}
		blockLines = append(blockLines, rawTrimmed)
		p.pos++
	}

	var out string
	if folded {
		out = strings.Join(blockLines, " ")
	} else {
		out = strings.Join(blockLines, "\n")
	}
	switch chomp {
	case "-":
		return out
	case "+":
		return out + "\n"
	default:
		if out == "" {
			return ""
		}
		return out + "\n"
	}
}

func isSeqItem(text string) bool {
	return text == "-" || strings.HasPrefix(text, "- ")
}

func isBlockScalarHeader(s string) bool {
	switch s {
	case "|", "|-", "|+", ">", ">-", ">+":
		return true
	default:
		return false
	}
}

func splitKeyVal(text string) (string, string, bool) {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if c == ':' && (i+1 == len(text) || text[i+1] == ' ' || text[i+1] == '\t') {
			key := strings.TrimSpace(text[:i])
			val := strings.TrimSpace(text[i+1:])
			if key == "" {
				return "", "", false
			}
			return key, val, true
		}
	}
	return "", "", false
}

func unquoteKey(k string) (string, error) {
	if len(k) >= 2 && k[0] == '"' && k[len(k)-1] == '"' {
		return strconv.Unquote(k)
	}
	if len(k) >= 2 && k[0] == '\'' && k[len(k)-1] == '\'' {
		return strings.ReplaceAll(k[1:len(k)-1], "''", "'"), nil
	}
	return k, nil
}

func parseInlineValue(s string) (any, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return parseFlowValue(s)
	}
	return parseScalar(s)
}

func parseFlowValue(s string) (any, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return []any{}, nil
		}
		parts, err := splitFlowItems(inner)
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, len(parts))
		for _, part := range parts {
			v, err := parseInlineValue(part)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return map[string]any{}, nil
		}
		parts, err := splitFlowItems(inner)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(parts))
		for _, part := range parts {
			k, v, ok := splitKeyVal(part)
			if !ok {
				return nil, fmt.Errorf("invalid flow mapping entry %q", part)
			}
			key, err := unquoteKey(k)
			if err != nil {
				return nil, err
			}
			val, err := parseInlineValue(v)
			if err != nil {
				return nil, err
			}
			out[key] = val
		}
		return out, nil
	}
	return nil, fmt.Errorf("unterminated flow collection %q", s)
}

func splitFlowItems(s string) ([]string, error) {
	var parts []string
	depth := 0
	inSingle := false
	inDouble := false
	escaped := false
	start := 0

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		switch c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("unexpected %q in flow collection", c)
			}
		case ',':
			if depth == 0 {
				part := strings.TrimSpace(s[start:i])
				if part != "" {
					parts = append(parts, part)
				}
				start = i + 1
			}
		}
	}
	if depth != 0 || inSingle || inDouble {
		return nil, fmt.Errorf("unterminated flow collection %q", s)
	}
	tail := strings.TrimSpace(s[start:])
	if tail != "" {
		parts = append(parts, tail)
	}
	return parts, nil
}

func parseScalar(s string) (any, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		u, err := strconv.Unquote(s)
		if err != nil {
			return nil, fmt.Errorf("invalid double-quoted string %s: %w", s, err)
		}
		return u, nil
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}

	switch strings.ToLower(s) {
	case "null", "~":
		return nil, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}

	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !strings.ContainsAny(s, "nNaAiIfF") {
		return f, nil
	}
	return s, nil
}

func stripComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && (s[n] == ' ' || s[n] == '\t') {
		n++
	}
	return n
}
