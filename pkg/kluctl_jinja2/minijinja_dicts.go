package kluctl_jinja2

import (
	"fmt"
	"maps"
	"slices"

	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
)

func callPythonDictMethod(receiver value.Value, method string, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	switch method {
	case "get", "keys", "values", "items":
	default:
		return value.Undefined(), value.ErrUnknownMethod
	}

	dict, ok := receiver.AsMap()
	if !ok {
		return value.Undefined(), value.ErrUnknownMethod
	}
	if len(kwargs) != 0 {
		return value.Undefined(), fmt.Errorf("dict.%s takes no keyword arguments", method)
	}
	if method == "get" {
		if len(args) < 1 || len(args) > 2 {
			return value.Undefined(), fmt.Errorf("dict.get requires one or two positional arguments")
		}
		if key, ok := args[0].AsString(); ok {
			if v, found := dict[key]; found {
				return v, nil
			}
		}
		if len(args) == 2 {
			return args[1], nil
		}
		return value.None(), nil
	}

	if len(args) != 0 {
		return value.Undefined(), fmt.Errorf("dict.%s takes no arguments", method)
	}
	// Use the same key order as MiniJinja's map iteration and items filter.
	result := make([]value.Value, 0, len(dict))
	for _, key := range slices.Sorted(maps.Keys(dict)) {
		switch method {
		case "keys":
			result = append(result, value.FromString(key))
		case "values":
			result = append(result, dict[key])
		case "items":
			result = append(result, value.FromSlice([]value.Value{value.FromString(key), dict[key]}))
		}
	}
	return value.FromSlice(result), nil
}
