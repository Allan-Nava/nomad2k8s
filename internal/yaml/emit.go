// Package yaml writes the small subset of YAML that Kubernetes manifests need: ordered
// mappings, sequences, and scalars, with block style throughout. It exists so the tool has no
// dependencies; it does not read YAML.
//
// Keys keep the order they were added in, so a manifest reads the way a person would write it
// (apiVersion, kind, metadata, spec) and two runs give byte-identical output.
package yaml

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Map is a mapping with ordered keys.
type Map struct {
	keys []string
	vals map[string]any
}

// List is a sequence.
type List []any

// M builds a Map from alternating keys and values. A nil value is skipped, so optional fields
// can be passed inline.
func M(kv ...any) *Map {
	if len(kv)%2 != 0 {
		panic("yaml.M: odd number of arguments")
	}
	m := &Map{vals: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		m.Set(kv[i].(string), kv[i+1])
	}
	return m
}

// L builds a List.
func L(items ...any) List {
	if items == nil {
		return List{}
	}
	return List(items)
}

// Set adds or replaces a key; a nil value (or a nil *Map) is ignored.
func (m *Map) Set(k string, v any) {
	if isNil(v) {
		return
	}
	if _, ok := m.vals[k]; !ok {
		m.keys = append(m.keys, k)
	}
	m.vals[k] = v
}

// Get returns the value of a key.
func (m *Map) Get(k string) (any, bool) {
	v, ok := m.vals[k]
	return v, ok
}

// Keys returns the keys in order.
func (m *Map) Keys() []string { return append([]string(nil), m.keys...) }

// Len is the number of keys.
func (m *Map) Len() int { return len(m.keys) }

func isNil(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case *Map:
		return x == nil
	}
	return false
}

// Emit renders one document.
func Emit(m *Map) string {
	var b strings.Builder
	writeMap(&b, m, 0)
	return b.String()
}

// EmitAll renders several documents separated by ---.
func EmitAll(docs []*Map) string {
	parts := make([]string, len(docs))
	for i, d := range docs {
		parts[i] = Emit(d)
	}
	return strings.Join(parts, "---\n")
}

func pad(n int) string { return strings.Repeat("  ", n) }

func writeMap(b *strings.Builder, m *Map, depth int) {
	for _, k := range m.keys {
		b.WriteString(pad(depth) + scalar(k) + ":")
		writeValue(b, m.vals[k], depth)
	}
}

// writeValue writes what follows "key:" or "- ".
func writeValue(b *strings.Builder, v any, depth int) {
	switch x := v.(type) {
	case *Map:
		if x.Len() == 0 {
			b.WriteString(" {}\n")
			return
		}
		b.WriteString("\n")
		writeMap(b, x, depth+1)
	case List:
		if len(x) == 0 {
			b.WriteString(" []\n")
			return
		}
		b.WriteString("\n")
		writeList(b, x, depth+1)
	case string:
		if strings.Contains(x, "\n") && !strings.ContainsAny(x, "\r\t") {
			writeLiteral(b, x, depth+1)
			return
		}
		b.WriteString(" " + scalar(x) + "\n")
	default:
		b.WriteString(" " + scalarOf(x) + "\n")
	}
}

func writeList(b *strings.Builder, l List, depth int) {
	for _, item := range l {
		switch x := item.(type) {
		case *Map:
			if x.Len() == 0 {
				b.WriteString(pad(depth) + "- {}\n")
				continue
			}
			// The first key goes on the dash line, the rest line up under it.
			for i, k := range x.keys {
				if i == 0 {
					b.WriteString(pad(depth) + "- " + scalar(k) + ":")
				} else {
					b.WriteString(pad(depth+1) + scalar(k) + ":")
				}
				writeValue(b, x.vals[k], depth+1)
			}
		case List:
			b.WriteString(pad(depth) + "-")
			writeValue(b, x, depth)
		case string:
			if strings.Contains(x, "\n") && !strings.ContainsAny(x, "\r\t") {
				b.WriteString(pad(depth) + "-")
				writeLiteral(b, x, depth+1)
				continue
			}
			b.WriteString(pad(depth) + "- " + scalar(x) + "\n")
		default:
			b.WriteString(pad(depth) + "- " + scalarOf(x) + "\n")
		}
	}
}

// writeLiteral writes a multi-line string as a literal block, keeping its newlines.
func writeLiteral(b *strings.Builder, s string, depth int) {
	chomp := ""
	switch {
	case !strings.HasSuffix(s, "\n"):
		chomp = "-"
	case strings.HasSuffix(s, "\n\n"):
		chomp = "+"
	}
	b.WriteString(" |" + chomp + "\n")
	for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		if line == "" {
			b.WriteString("\n")
			continue
		}
		b.WriteString(pad(depth) + line + "\n")
	}
}

func scalarOf(v any) string {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return scalar(x)
	}
	panic(fmt.Sprintf("yaml: unsupported value %T", v))
}

// Words YAML 1.1 parsers (and so many Kubernetes tools) read as something other than a string.
var special = map[string]bool{
	"true": true, "false": true, "yes": true, "no": true, "on": true, "off": true, "y": true, "n": true,
	"null": true, "~": true,
}

var numberLike = regexp.MustCompile(`^[-+]?(\.?[0-9]|0x|0o)[0-9a-fA-F_.:eExXoO+-]*$`)

// scalar renders a string plainly when that reads back as the same string, and double-quoted
// otherwise.
func scalar(s string) string {
	if needsQuotes(s) {
		return strconv.Quote(s)
	}
	return s
}

func needsQuotes(s string) bool {
	switch {
	case s == "":
		return true
	case special[strings.ToLower(s)]:
		return true
	case numberLike.MatchString(s):
		return true
	case strings.ContainsAny(s, "\t\r\n\"\\"):
		return true
	case strings.ContainsAny(s[:1], ",[]{}#&*!|>'%@` "):
		return true
	// A leading "-" starts a sequence only when alone or followed by a space: "-listen" is a
	// plain string, "- x" is not. A leading "?" or ":" is quoted always: YAML 1.1 parsers
	// disagree on it, and ":8080" is exactly the kind of value an argument list holds.
	case s[0] == '-' && (len(s) == 1 || s[1] == ' '):
		return true
	case s[0] == '?' || s[0] == ':':
		return true
	case strings.HasSuffix(s, " ") || strings.HasSuffix(s, ":"):
		return true
	case strings.Contains(s, ": ") || strings.Contains(s, " #"):
		return true
	}
	return false
}
