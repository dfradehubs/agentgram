package models

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strings"
)

// A caller can wrap a value a rule looks for in a list, an object or a string
// holding JSON, and some upstreams unwrap it (FastMCP decodes JSON strings
// before running a tool). nestedValues is what such an upstream could read.
type nestedValues struct {
	// texts are the scalars nested in the value; empty for a plain scalar.
	texts []string
	// jsonTexts are the keys and the normalized text of JSON found inside
	// strings, where escapes (\u0070rod) can hide them from a text match.
	jsonTexts []string
	// keys are the object keys at any level.
	keys []string
	// opaque is set when the value could not be inspected in full. Callers
	// must then assume it hides what they look for.
	opaque bool
}

const (
	// maxNestedValues and maxNestedJSONBytes bound one walk: the lists,
	// objects and scalars visited, and the total length of the JSON strings
	// decoded. A policy does many walks per call, on arguments the caller
	// chooses. Anything larger is opaque.
	maxNestedValues    = 5000
	maxNestedJSONBytes = 64 << 10
	// maxNestedJSONDecodes bounds how many levels of JSON-in-a-string are decoded.
	maxNestedJSONDecodes = 3
	// maxNestedDepth is below encoding/json's own limit, which it reports as
	// a plain syntax error.
	maxNestedDepth = 5000
)

// nestedIn collects the values an upstream could read at a path below v.
func nestedIn(v interface{}, path []string) nestedValues {
	var w nestedWalker
	w.walk(v, path, false, maxNestedJSONDecodes)
	return w.out
}

type nestedWalker struct {
	out     nestedValues
	visited int
	decoded int
}

func (w *nestedWalker) walk(v interface{}, path []string, nested bool, decodes int) {
	w.visited++
	if w.visited > maxNestedValues {
		w.out.opaque = true
	}
	if w.out.opaque {
		return
	}
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			w.walk(e, path, true, decodes)
		}
	case map[string]interface{}:
		if len(path) > 0 {
			if e, ok := x[path[0]]; ok {
				w.walk(e, path[1:], nested, decodes)
			}
			return
		}
		for k, e := range x {
			w.out.keys = append(w.out.keys, k)
			if decodes < maxNestedJSONDecodes {
				w.out.jsonTexts = append(w.out.jsonTexts, k)
			}
			w.walk(e, nil, true, decodes)
		}
	default:
		if len(path) == 0 && nested {
			w.out.texts = append(w.out.texts, argText(v))
		}
		if s, ok := v.(string); ok {
			w.walkJSON(s, path, decodes)
		}
	}
}

func (w *nestedWalker) walkJSON(s string, path []string, decodes int) {
	if !looksLikeJSONContainer(s) {
		return
	}
	w.decoded += len(s)
	if w.decoded > maxNestedJSONBytes {
		w.out.opaque = true
		return
	}
	v, ok, tooDeep := decodeJSONContainer(s)
	if tooDeep || (ok && decodes == 0) {
		w.out.opaque = true
		return
	}
	if !ok {
		return
	}
	if len(path) == 0 {
		w.out.jsonTexts = append(w.out.jsonTexts, plainJSON(v))
	}
	w.walk(v, path, true, decodes-1)
}

func looksLikeJSONContainer(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && (s[0] == '[' || s[0] == '{')
}

// decodeJSONContainer parses s when it is a JSON list or object, accepting
// what other parsers do and encoding/json does not: numbers that overflow a
// float64, and the NaN and Infinity literals of Python's json module.
func decodeJSONContainer(s string) (v interface{}, ok, tooDeep bool) {
	if !looksLikeJSONContainer(s) {
		return nil, false, false
	}
	clean, depth := scanJSON([]byte(s))
	if depth > maxNestedDepth {
		return nil, false, true
	}
	dec := json.NewDecoder(bytes.NewReader(clean))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, false, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false, false
	}
	return v, true, false
}

// scanJSON replaces NaN, Infinity and -Infinity outside strings with null and
// returns the maximum nesting depth.
func scanJSON(b []byte) ([]byte, int) {
	out := make([]byte, 0, len(b))
	depth, maxDepth := 0, 0
	inString := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[', '{':
			depth++
			maxDepth = max(maxDepth, depth)
		case ']', '}':
			depth--
		case 'N', 'I', '-':
			replaced := false
			for _, lit := range []string{"NaN", "Infinity", "-Infinity"} {
				if bytes.HasPrefix(b[i:], []byte(lit)) {
					out = append(out, "null"...)
					i += len(lit) - 1
					replaced = true
					break
				}
			}
			if replaced {
				continue
			}
		}
		out = append(out, c)
	}
	return out, maxDepth
}

// numberValue turns a decoded number into the float64 a plain decode gives, or
// keeps its literal when it does not fit.
func numberValue(n json.Number) interface{} {
	if f, err := n.Float64(); err == nil && !math.IsInf(f, 0) {
		return f
	}
	return n.String()
}

func plainJSON(v interface{}) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
