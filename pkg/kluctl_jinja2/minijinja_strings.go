package kluctl_jinja2

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/filters"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

func callPythonStringMethod(state *mj.State, receiver value.Value, method string, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	s, ok := receiver.AsString()
	if !ok {
		return value.Undefined(), value.ErrUnknownMethod
	}

	// With the exception of replace and split/rsplit, these Python methods
	// take only positional arguments.
	var names []string
	switch method {
	case "replace":
		return pythonStringReplace(state, receiver, args, kwargs)
	case "split", "rsplit":
		return pythonStringSplit(s, method == "rsplit", args, kwargs)
	case "lower", "upper", "capitalize":
	case "strip", "lstrip", "rstrip":
		names = []string{"chars"}
	case "startswith", "endswith":
		names = []string{"affix", "start", "end"}
	case "removeprefix", "removesuffix":
		names = []string{"affix"}
	case "join":
		names = []string{"iterable"}
	default:
		return value.Undefined(), value.ErrUnknownMethod
	}
	if len(kwargs) != 0 {
		return value.Undefined(), fmt.Errorf("str.%s takes no keyword arguments", method)
	}
	bound, err := bindArgs(args, nil, names...)
	if err != nil {
		return value.Undefined(), err
	}

	switch method {
	case "lower":
		s = cases.Lower(language.Und).String(s)
	case "upper":
		s = cases.Upper(language.Und).String(s)
	case "capitalize":
		if s != "" {
			_, n := utf8.DecodeRuneInString(s)
			lower := cases.Lower(language.Und)
			// Lowercase the whole string first so context-sensitive mappings
			// (such as the final Greek sigma) see the first character too.
			first := s[:n]
			s = cases.Title(language.Und).String(first) + lower.String(s)[len(lower.String(first)):]
		}
	case "strip", "lstrip", "rstrip":
		isTrim := pythonSpace
		if len(args) > 0 && !bound[0].IsNone() {
			chars, err := stringArg(bound[0], "chars")
			if err != nil {
				return value.Undefined(), err
			}
			isTrim = func(r rune) bool { return strings.ContainsRune(chars, r) }
		}
		if method != "rstrip" {
			s = strings.TrimLeftFunc(s, isTrim)
		}
		if method != "lstrip" {
			s = strings.TrimRightFunc(s, isTrim)
		}
	case "startswith", "endswith":
		return pythonStringHasAffix(s, method == "endswith", bound)
	case "removeprefix", "removesuffix":
		affix, err := stringArg(bound[0], "affix")
		if err != nil {
			return value.Undefined(), err
		}
		if method == "removeprefix" {
			s = strings.TrimPrefix(s, affix)
		} else {
			s = strings.TrimSuffix(s, affix)
		}
	case "join":
		items := bound[0].Iter()
		if items == nil {
			return value.Undefined(), fmt.Errorf("str.join requires an iterable")
		}
		parts := make([]string, len(items))
		for i, item := range items {
			part, err := stringArg(item, "join item")
			if err != nil {
				return value.Undefined(), err
			}
			parts[i] = part
		}
		s = strings.Join(parts, s)
	}
	return value.FromString(s), nil
}

func pythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func pythonStringInt(v value.Value, name string) (int64, error) {
	if n, ok := v.AsInt(); ok && !v.IsActualFloat() {
		return n, nil
	}
	if b, ok := v.AsBool(); ok {
		if b {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("%s must be an integer", name)
}

func pythonStringReplace(state *mj.State, receiver value.Value, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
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
		count, err = pythonStringInt(bound[2], "str.replace count")
		if err != nil {
			return value.Undefined(), err
		}
	}
	bound[2] = value.FromInt(max(-1, min(count, math.MaxInt)))
	return filters.FilterReplace(state, receiver, bound, nil)
}

func pythonStringHasAffix(s string, suffix bool, args []value.Value) (value.Value, error) {
	validRange := true
	if !args[1].IsUndefined() && !args[1].IsNone() || !args[2].IsUndefined() && !args[2].IsNone() {
		runes := []rune(s)
		n := int64(len(runes))
		start, end := int64(0), n
		for i, index := range []*int64{&start, &end} {
			if args[i+1].IsUndefined() || args[i+1].IsNone() {
				continue
			}
			v, err := pythonStringInt(args[i+1], "string index")
			if err != nil {
				return value.Undefined(), err
			}
			if v < 0 {
				v = max(0, v+n)
			}
			*index = v
		}
		end = min(n, end)
		validRange = start <= end
		if validRange {
			s = string(runes[start:end])
		}
	}

	affixes, ok := args[0].AsSlice() // MiniJinja represents tuple literals as sequences.
	if !ok {
		affixes = args[:1]
	}
	match := strings.HasPrefix
	if suffix {
		match = strings.HasSuffix
	}
	for _, v := range affixes {
		affix, err := stringArg(v, "affix")
		if err != nil {
			return value.Undefined(), err
		}
		if validRange && match(s, affix) {
			return value.FromBool(true), nil
		}
	}
	return value.FromBool(false), nil
}

func pythonStringSplit(s string, reverse bool, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	bound, err := bindArgs(args, kwargs, "sep", "maxsplit")
	if err != nil {
		return value.Undefined(), err
	}
	limit := int64(-1)
	if _, ok := kwargs["maxsplit"]; len(args) == 2 || ok {
		limit, err = pythonStringInt(bound[1], "maxsplit")
		if err != nil {
			return value.Undefined(), err
		}
	}

	// Cut one piece at a time so rsplit preserves the unsplit prefix and
	// split with no separator preserves the unsplit whitespace at the end.
	_, hasSep := kwargs["sep"]
	whitespace := (len(args) == 0 && !hasSep) || bound[0].IsNone()
	var sep string
	if !whitespace {
		sep, err = stringArg(bound[0], "sep")
		if err != nil {
			return value.Undefined(), err
		}
		if sep == "" {
			return value.Undefined(), fmt.Errorf("empty separator")
		}
	}
	trim, spaceIndex, sepIndex := strings.TrimLeftFunc, strings.IndexFunc, strings.Index
	if reverse {
		trim, spaceIndex, sepIndex = strings.TrimRightFunc, strings.LastIndexFunc, strings.LastIndex
	}

	var parts []value.Value
	for {
		if whitespace {
			s = trim(s, pythonSpace)
			if s == "" {
				break
			}
		}
		if limit == 0 {
			parts = append(parts, value.FromString(s))
			break
		}
		var i, width int
		if whitespace {
			i = spaceIndex(s, pythonSpace)
			if i >= 0 {
				_, width = utf8.DecodeRuneInString(s[i:])
			}
		} else {
			i, width = sepIndex(s, sep), len(sep)
		}
		if i < 0 {
			parts = append(parts, value.FromString(s))
			break
		}
		if reverse {
			parts = append(parts, value.FromString(s[i+width:]))
			s = s[:i]
		} else {
			parts = append(parts, value.FromString(s[:i]))
			s = s[i+width:]
		}
		if limit > 0 {
			limit--
		}
	}
	if reverse {
		slices.Reverse(parts)
	}
	return value.FromSlice(parts), nil
}
