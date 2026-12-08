package app

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lunguini/penne/internal/semdiff"
)

const (
	configValueMax = 48
	configLinesMax = 10_000
	configBytesMax = 1 << 20
)

type configChange struct {
	path, oldValue, newValue string
	symbol                   semdiff.Symbol
}

type configValue struct {
	text string
	line int
}

func configSymbolItems(changes []configChange) []diffSymbolItem {
	items := make([]diffSymbolItem, len(changes))
	for i, change := range changes {
		sign := "Δ"
		switch change.symbol.What {
		case semdiff.Added:
			sign = "+"
		case semdiff.Removed:
			sign = "−"
		}
		items[i] = diffSymbolItem{symbol: change.symbol, label: sign + " property " + configChangeText(change), range_: symbolRange(change.symbol)}
	}
	return items
}

func configChangeText(change configChange) string {
	switch change.symbol.What {
	case semdiff.Added:
		return change.path + " " + change.newValue
	case semdiff.Removed:
		return change.path + " " + change.oldValue
	default:
		return change.path + " " + change.oldValue + " → " + change.newValue
	}
}

// configDiffFormat returns the parser used for a supported path, or empty.
func configDiffFormat(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	default:
		return ""
	}
}

func isConfigPath(path string) bool { return configDiffFormat(path) != "" }

// configDiff returns changed leaf paths when both versions fit the scanner.
func configDiff(path string, before, after []string) ([]configChange, bool) {
	if !isConfigPath(path) || len(before) > configLinesMax || len(after) > configLinesMax || configSize(before) > configBytesMax || configSize(after) > configBytesMax {
		return nil, false
	}
	old, ok := parseConfig(path, before)
	if !ok {
		return nil, false
	}
	newer, ok := parseConfig(path, after)
	if !ok {
		return nil, false
	}
	keys := make([]string, 0, len(old)+len(newer))
	seen := map[string]bool{}
	for key := range old {
		keys, seen[key] = append(keys, key), true
	}
	for key := range newer {
		if !seen[key] {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		line := func(key string) int {
			if value, ok := newer[key]; ok {
				return value.line
			}
			return old[key].line
		}
		if a, b := line(keys[i]), line(keys[j]); a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
	changes := make([]configChange, 0, len(keys))
	for _, key := range keys {
		a, hasA := old[key]
		b, hasB := newer[key]
		if hasA && hasB && a.text == b.text {
			continue
		}
		what := semdiff.Modified
		if !hasA {
			what = semdiff.Added
		} else if !hasB {
			what = semdiff.Removed
		}
		al, bl := a.line, b.line
		if !hasA {
			al = min(bl, len(before))
		}
		if !hasB {
			bl = min(al, len(after))
		}
		sym := semdiff.Symbol{Kind: "property", Name: key, What: what, A0: al, A1: al, B0: bl, B1: bl}
		if hasA {
			sym.A1++
		}
		if hasB {
			sym.B1++
		}
		changes = append(changes, configChange{key, capConfigValue(a.text), capConfigValue(b.text), sym})
	}
	return changes, true
}

func configSize(lines []string) int {
	n := max(len(lines)-1, 0)
	for _, line := range lines {
		n += len(line)
	}
	return n
}

func capConfigValue(value string) string {
	runes := []rune(value)
	if len(runes) <= configValueMax {
		return value
	}
	var decoded string
	if json.Unmarshal([]byte(value), &decoded) == nil {
		runes = []rune(decoded)
		for n := len(runes); n >= 0; n-- {
			encoded, _ := json.Marshal(string(runes[:n]) + "…")
			if len([]rune(string(encoded))) <= configValueMax {
				return string(encoded)
			}
		}
	}
	return string(runes[:configValueMax-1]) + "…"
}

func parseConfig(path string, lines []string) (map[string]configValue, bool) {
	switch configDiffFormat(path) {
	case "json":
		return parseJSONConfig(lines)
	case "yaml":
		return parseYAMLConfig(lines)
	case "toml":
		return parseTOMLConfig(lines)
	default:
		return nil, false
	}
}

func parseJSONConfig(lines []string) (map[string]configValue, bool) {
	source := []byte(strings.Join(lines, "\n"))
	dec := json.NewDecoder(bytes.NewReader(source))
	dec.UseNumber()
	values := map[string]configValue{}
	if !jsonValue(dec, source, "", values) {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return values, true
}

func jsonValue(dec *json.Decoder, source []byte, path string, out map[string]configValue) bool {
	token, err := dec.Token()
	if err != nil {
		return false
	}
	line := bytes.Count(source[:min(int(dec.InputOffset()), len(source))], []byte{'\n'})
	put := func(text string) bool { return putConfig(out, configLeafPath(path), configValue{text, line}) }
	switch v := token.(type) {
	case json.Delim:
		switch v {
		case '{':
			n := 0
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok || !jsonValue(dec, source, configKeyPath(path, key), out) {
					return false
				}
				n++
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return false
			}
			return n > 0 || put("{}")
		case '[':
			n := 0
			for dec.More() {
				if !jsonValue(dec, source, configIndex(path, n), out) {
					return false
				}
				n++
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return false
			}
			return n > 0 || put("[]")
		default:
			return false
		}
	case string:
		encoded, _ := json.Marshal(v)
		return put(string(encoded))
	case json.Number:
		return put(v.String())
	case bool:
		return put(strconv.FormatBool(v))
	case nil:
		return put("null")
	default:
		return false
	}
}

func parseYAMLConfig(lines []string) (map[string]configValue, bool) {
	values, indices := map[string]configValue{}, map[string]int{}
	levels := []yamlLevel{{indent: -1}}
	for i, raw := range lines {
		if strings.ContainsRune(raw, '\t') {
			return nil, false
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		text, ok := stripConfigComment(strings.TrimSpace(raw), true)
		if !ok {
			return nil, false
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if text == "---" || text == "..." || strings.HasPrefix(text, "%") {
			return nil, false
		}
		for len(levels) > 1 && indent <= levels[len(levels)-1].indent {
			level := levels[len(levels)-1]
			if !level.child && !putConfig(values, level.path, configValue{"null", level.line}) {
				return nil, false
			}
			levels = levels[:len(levels)-1]
		}
		parent := &levels[len(levels)-1]
		parent.child = parent.child || parent.path != ""
		if strings.HasPrefix(text, "-") && (len(text) == 1 || text[1] == ' ') {
			n := indices[parent.path]
			indices[parent.path] = n + 1
			item := configIndex(parent.path, n)
			rest := strings.TrimSpace(strings.TrimPrefix(text, "-"))
			if rest == "" {
				levels = append(levels, yamlLevel{indent: indent, line: i, path: item})
				continue
			}
			if key, value, pair := splitConfigPair(rest, ':'); pair {
				if !yamlValuePut(values, configKeyPath(item, key), value, i) {
					return nil, false
				}
				levels = append(levels, yamlLevel{indent: indent, line: i, path: item, child: true})
				continue
			}
			if !yamlValuePut(values, item, rest, i) {
				return nil, false
			}
			continue
		}
		key, value, pair := splitConfigPair(text, ':')
		if !pair {
			return nil, false
		}
		path := configKeyPath(parent.path, key)
		if value == "" {
			levels = append(levels, yamlLevel{indent: indent, line: i, path: path})
		} else if !yamlValuePut(values, path, value, i) {
			return nil, false
		}
	}
	for i := len(levels) - 1; i > 0; i-- {
		level := levels[i]
		if !level.child && !putConfig(values, level.path, configValue{"null", level.line}) {
			return nil, false
		}
	}
	return values, true
}

type yamlLevel struct {
	indent, line int
	path         string
	child        bool
}

func yamlValuePut(out map[string]configValue, path, value string, line int) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "&*!|>") {
		return false
	}
	switch {
	case value[0] == '"' || value[0] == '\'':
		q, ok := quotedConfig(value, true)
		if !ok {
			return false
		}
		value = q
	case strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{"):
		if !balanced(value) {
			return false
		}
	case strings.EqualFold(value, "null") || value == "~":
		value = "null"
	case strings.EqualFold(value, "true") || strings.EqualFold(value, "false"):
		value = strings.ToLower(value)
	}
	return putConfig(out, path, configValue{value, line})
}

func parseTOMLConfig(lines []string) (map[string]configValue, bool) {
	values, arrays := map[string]configValue{}, map[string]int{}
	section := ""
	var pending strings.Builder
	line0 := 0
	for i, raw := range lines {
		text, ok := stripConfigComment(raw, false)
		if !ok {
			return nil, false
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if pending.Len() == 0 {
			line0 = i
		} else {
			pending.WriteByte(' ')
		}
		pending.WriteString(text)
		text = pending.String()
		if !balanced(text) {
			continue
		}
		pending.Reset()
		if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
			array := strings.HasPrefix(text, "[[") && strings.HasSuffix(text, "]]")
			start, end := 1, len(text)-1
			if array {
				start, end = 2, len(text)-2
			}
			parts, ok := configSegments(text[start:end])
			if !ok {
				return nil, false
			}
			section = joinConfigPath(parts)
			if array {
				n := arrays[section]
				arrays[section] = n + 1
				section = configIndex(section, n)
			}
			continue
		}
		key, value, ok := splitConfigPair(text, '=')
		if !ok {
			return nil, false
		}
		parts, ok := configSegments(key)
		if !ok {
			return nil, false
		}
		path := joinConfigPath(parts)
		if section != "" {
			path = section + "." + path
		}
		if !tomlValuePut(values, path, value, line0) {
			return nil, false
		}
	}
	return values, pending.Len() == 0
}

func tomlValuePut(out map[string]configValue, path, value string, line int) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "\"\"\"") || strings.HasPrefix(value, "'''") {
		return false
	}
	switch {
	case value[0] == '"' || value[0] == '\'':
		q, ok := quotedConfig(value, false)
		if !ok {
			return false
		}
		value = q
	case strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{"):
		if !balanced(value) {
			return false
		}
	case value != "true" && value != "false" && value != "inf" && value != "+inf" && value != "-inf" && value != "nan" && value != "+nan" && value != "-nan":
		n := strings.ReplaceAll(value, "_", "")
		_, integer := strconv.ParseInt(n, 0, 64)
		_, floating := strconv.ParseFloat(n, 64)
		_, date := time.Parse("2006-01-02", value)
		_, datetime := time.Parse(time.RFC3339, value)
		if integer != nil && floating != nil && date != nil && datetime != nil {
			return false
		}
	}
	return putConfig(out, path, configValue{value, line})
}

// quotedConfig is a quoted YAML or TOML string as JSON, so equal strings
// compare equal however they were quoted. A single-quoted YAML string
// doubles its quotes ('it”s'); a TOML literal string has no escapes.
func quotedConfig(value string, yaml bool) (string, bool) {
	if value[0] == '"' {
		var decoded string
		if json.Unmarshal([]byte(value), &decoded) != nil {
			return "", false
		}
		encoded, _ := json.Marshal(decoded)
		return string(encoded), true
	}
	if len(value) < 2 || value[len(value)-1] != '\'' {
		return "", false
	}
	inner := value[1 : len(value)-1]
	if yaml {
		inner = strings.ReplaceAll(inner, "''", "'")
	}
	encoded, _ := json.Marshal(inner)
	return string(encoded), true
}

func splitConfigPair(text string, separator rune) (key, value string, ok bool) {
	quote, escape, depth := rune(0), false, 0
	for i, r := range text {
		if quote == '"' && escape {
			escape = false
			continue
		}
		if quote == '"' && r == '\\' {
			escape = true
			continue
		}
		if quote != 0 {
			if quote == r {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case separator:
			if depth == 0 && (separator != ':' || i+1 == len(text) || unicode.IsSpace(rune(text[i+1]))) {
				key, value = strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+1:])
				key, ok = configKey(key)
				return key, value, ok
			}
		}
	}
	return "", "", false
}

func configSegments(text string) ([]string, bool) {
	parts := strings.Split(strings.TrimSpace(text), ".")
	for i, part := range parts {
		key, ok := configKey(part)
		if !ok {
			return nil, false
		}
		parts[i] = key
	}
	return parts, len(parts) > 0
}

func joinConfigPath(parts []string) string { return strings.Join(parts, ".") }

func configKey(key string) (string, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	if key[0] == '"' {
		var decoded string
		if json.Unmarshal([]byte(key), &decoded) == nil {
			return decoded, true
		}
		return "", false
	}
	if key[0] == '\'' && len(key) > 1 && key[len(key)-1] == '\'' {
		return strings.ReplaceAll(key[1:len(key)-1], "''", "'"), true
	}
	if strings.ContainsAny(key, "[]{}:,#&*!|>") {
		return "", false
	}
	return key, true
}

func stripConfigComment(text string, yaml bool) (string, bool) {
	quote, escape := rune(0), false
	for i, r := range text {
		if quote == '"' && escape {
			escape = false
			continue
		}
		if quote == '"' && r == '\\' {
			escape = true
			continue
		}
		if quote != 0 {
			if quote == r {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
		} else if r == '#' && (!yaml || i == 0 || unicode.IsSpace(rune(text[i-1]))) {
			return text[:i], true
		}
	}
	return text, quote == 0 && !escape
}

func balanced(text string) bool {
	var stack []rune
	quote, escape := rune(0), false
	for _, r := range text {
		if quote == '"' && escape {
			escape = false
			continue
		}
		if quote == '"' && r == '\\' {
			escape = true
			continue
		}
		if quote != 0 {
			if quote == r {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		switch r {
		case '[', '{':
			stack = append(stack, r)
		case ']', '}':
			if len(stack) == 0 || stack[len(stack)-1] == '[' && r != ']' || stack[len(stack)-1] == '{' && r != '}' {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	return quote == 0 && !escape && len(stack) == 0
}

func putConfig(out map[string]configValue, path string, value configValue) bool {
	if _, ok := out[path]; ok {
		return false
	}
	out[path] = value
	return true
}

func configLeafPath(path string) string {
	if path == "" {
		return "$"
	}
	return path
}

func configKeyPath(parent, key string) string {
	if !simpleConfigKey(key) {
		encoded, _ := json.Marshal(key)
		if parent == "" {
			return "$[" + string(encoded) + "]"
		}
		return parent + "[" + string(encoded) + "]"
	}
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func simpleConfigKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		if r != '_' && r != '-' && !unicode.IsLetter(r) && (i <= 0 || !unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func configIndex(parent string, i int) string {
	if parent == "" {
		parent = "$"
	}
	return parent + "[" + strconv.Itoa(i) + "]"
}
