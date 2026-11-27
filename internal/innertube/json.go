package innertube

import (
	"encoding/json"
	"strconv"
	"strings"
)

// YouTube's InnerTube responses are deeply nested and change shape often, so we
// navigate them as untyped JSON with small accessors instead of brittle structs.

// dig walks a chain of keys and returns the value, or nil if any step is
// missing. A numeric key indexes into an array, so both objects and arrays can
// be crossed in one path (e.g. "0", "2", "0", "0", "13").
func dig(v any, keys ...string) any {
	cur := v
	for _, k := range keys {
		switch t := cur.(type) {
		case map[string]any:
			cur = t[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			cur = t[i]
		default:
			return nil
		}
	}
	return cur
}

func digMap(v any, keys ...string) map[string]any {
	m, _ := dig(v, keys...).(map[string]any)
	return m
}

func digArr(v any, keys ...string) []any {
	a, _ := dig(v, keys...).([]any)
	return a
}

func digStr(v any, keys ...string) string {
	s, _ := dig(v, keys...).(string)
	return s
}

// digInt64 accepts JSON numbers and the string-encoded numbers InnerTube uses
// for fields such as lengthSeconds and contentLength.
func digInt64(v any, keys ...string) int64 {
	switch n := dig(v, keys...).(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return int64(f)
		}
	case float64:
		return int64(n)
	case string:
		if i, err := strconv.ParseInt(n, 10, 64); err == nil {
			return i
		}
	}
	return 0
}

func digInt(v any, keys ...string) int {
	return int(digInt64(v, keys...))
}

// findAll collects every value stored under key, anywhere in the tree. Handy
// because renderer type names appear at many nesting depths.
func findAll(v any, key string, out *[]any) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == key {
				*out = append(*out, val)
			}
			findAll(val, key, out)
		}
	case []any:
		for _, val := range t {
			findAll(val, key, out)
		}
	}
}

// runsText concatenates a list of {text: "..."} runs into one string.
func runsText(runs []any) string {
	var sb strings.Builder
	for _, r := range runs {
		sb.WriteString(digStr(r, "text"))
	}
	return sb.String()
}
