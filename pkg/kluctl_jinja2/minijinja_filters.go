package kluctl_jinja2

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/filters"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
	"go.yaml.in/yaml/v3"
)

const maxValueDepth = 128

func registerFilters(env *mj.Environment) {
	env.AddFilter("b64encode", stringFilter(func(s string) (value.Value, error) {
		return value.FromString(base64.StdEncoding.EncodeToString([]byte(s))), nil
	}))
	env.AddFilter("b64decode", stringFilter(func(s string) (value.Value, error) {
		// Python's default base64 decoder ignores characters outside the base64 alphabet.
		s = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' || r == '=' {
				return r
			}
			return -1
		}, s)
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return value.Undefined(), err
		}
		if !utf8.Valid(b) {
			return value.Undefined(), fmt.Errorf("decoded base64 is not valid UTF-8")
		}
		return value.FromString(string(b)), nil
	}))
	env.AddFilter("from_yaml", stringFilter(fromYAML))
	env.AddFilter("to_yaml", unaryFilter(toYAML))
	env.AddFilter("to_json", unaryFilter(toJSON))
	env.AddFilter("sha256", func(_ mj.FilterState, v value.Value, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
		bound, err := bindArgs(args, kwargs, "digest_len")
		if err != nil {
			return value.Undefined(), err
		}
		if b, ok := v.Raw().([]byte); ok {
			return sha256Value(string(b), bound[0])
		}
		s, err := stringArg(v, "input")
		if err != nil {
			return value.Undefined(), err
		}
		return sha256Value(s, bound[0])
	})
	env.AddFilter("render", func(state mj.FilterState, v value.Value, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
		if _, err := bindArgs(args, kwargs); err != nil {
			return value.Undefined(), err
		}
		return renderTemplateString(state.(*mj.State), []value.Value{v})
	})
	env.AddFilter("slugify", slugify)
}

func callPythonStringMethod(state *mj.State, receiver value.Value, method string, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	if method != "replace" || receiver.Kind() != value.KindString {
		return value.Undefined(), value.ErrUnknownMethod
	}
	if len(args) < 2 {
		return value.Undefined(), fmt.Errorf("str.replace requires two positional string arguments: old and new")
	}
	bound, err := bindArgs(args, kwargs, "old", "new", "count")
	if err != nil {
		return value.Undefined(), err
	}
	if _, err := stringArg(bound[0], "old"); err != nil {
		return value.Undefined(), err
	}
	if _, err := stringArg(bound[1], "new"); err != nil {
		return value.Undefined(), err
	}
	count := int64(-1)
	if len(args) == 3 || len(kwargs) != 0 {
		if n, ok := bound[2].AsInt(); ok && !bound[2].IsActualFloat() {
			count = max(-1, min(n, math.MaxInt))
		} else if b, ok := bound[2].AsBool(); ok {
			count = 0
			if b {
				count = 1
			}
		} else {
			return value.Undefined(), fmt.Errorf("str.replace count must be an integer")
		}
	}
	bound[2] = value.FromInt(count)
	return filters.FilterReplace(state, receiver, bound, nil)
}

func unaryFilter(fn func(value.Value) (value.Value, error)) mj.FilterFunc {
	return func(_ mj.FilterState, v value.Value, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
		if _, err := bindArgs(args, kwargs); err != nil {
			return value.Undefined(), err
		}
		return fn(v)
	}
}

func stringFilter(fn func(string) (value.Value, error)) mj.FilterFunc {
	return unaryFilter(func(v value.Value) (value.Value, error) {
		s, err := stringArg(v, "input")
		if err != nil {
			return value.Undefined(), err
		}
		return fn(s)
	})
}

func nativeValue(v value.Value, depth int) (any, error) {
	if depth > maxValueDepth {
		return nil, fmt.Errorf("value is nested too deeply")
	}
	if m, ok := v.AsMap(); ok {
		result := make(map[string]any, len(m))
		for k, child := range m {
			x, err := nativeValue(child, depth+1)
			if err != nil {
				return nil, err
			}
			result[k] = x
		}
		return result, nil
	}
	if s, ok := v.AsSlice(); ok {
		result := make([]any, len(s))
		for i, child := range s {
			x, err := nativeValue(child, depth+1)
			if err != nil {
				return nil, err
			}
			result[i] = x
		}
		return result, nil
	}
	switch v.Kind() {
	case value.KindNone, value.KindUndefined:
		return nil, nil
	case value.KindBool, value.KindNumber, value.KindBytes:
		return v.Raw(), nil
	default:
		return v.String(), nil
	}
}

func marshalJSON(v any) (string, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return "", err
	}
	// Match the separators and ASCII escaping used by json.dumps so
	// migrating does not rewrite string-valued JSON in manifests.
	var result strings.Builder
	quoted, escaped := false, false
	for _, r := range strings.TrimSuffix(b.String(), "\n") {
		if escaped {
			escaped = false
		} else if r == '"' {
			quoted = !quoted
		} else if quoted && r == '\\' {
			escaped = true
		}
		if r >= 0x7f {
			if r <= 0xffff {
				fmt.Fprintf(&result, `\u%04x`, r)
			} else {
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(&result, `\u%04x\u%04x`, hi, lo)
			}
		} else {
			result.WriteRune(r)
			if !quoted && (r == ':' || r == ',') {
				result.WriteByte(' ')
			}
		}
	}
	return result.String(), nil
}

func toJSON(v value.Value) (value.Value, error) {
	x, err := nativeValue(v, 0)
	if err != nil {
		return value.Undefined(), err
	}
	s, err := marshalJSON(x)
	return value.FromString(s), err
}

func toYAML(v value.Value) (value.Value, error) {
	x, err := nativeValue(v, 0)
	if err != nil {
		return value.Undefined(), err
	}
	var b bytes.Buffer
	encoder := yaml.NewEncoder(&b)
	encoder.SetIndent(2)
	encoder.CompactSeqIndent()
	if err := encoder.Encode(x); err != nil {
		return value.Undefined(), err
	}
	if err := encoder.Close(); err != nil {
		return value.Undefined(), err
	}
	return value.FromString(b.String()), nil
}

func fromYAML(s string) (value.Value, error) {
	decoder := yaml.NewDecoder(strings.NewReader(s))
	var x any
	if err := decoder.Decode(&x); err != nil && err != io.EOF {
		return value.Undefined(), err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("from_yaml expects a single YAML document")
		}
		return value.Undefined(), err
	}
	return value.FromAny(x), nil
}
