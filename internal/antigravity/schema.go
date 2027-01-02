package antigravity

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// schema keeps the part of JSON Schema that Google accepts. References are
// inlined, and of several alternatives the first one stays.
func schema(root map[string]any) map[string]any {
	return reduce(root, root, 0)
}

const maxDepth = 24

func reduce(root, in map[string]any, depth int) map[string]any {
	if depth > maxDepth {
		return map[string]any{"type": "object"} // recursive type
	}
	in = maps.Clone(in)
	merge := func(from map[string]any) {
		for k, v := range from {
			if _, ok := in[k]; !ok {
				in[k] = v
			}
		}
	}
	if ref, ok := in["$ref"].(string); ok {
		delete(in, "$ref")
		if target := lookup(root, ref); target != nil {
			return reduce(root, mergeInto(in, target), depth+1)
		}
	}
	if all, ok := in["allOf"].([]any); ok {
		props, required := map[string]any{}, []any{}
		for _, item := range append([]any{map[string]any{"properties": in["properties"], "required": in["required"]}}, all...) {
			if m, ok := item.(map[string]any); ok {
				if ref, ok := m["$ref"].(string); ok {
					m = lookup(root, ref)
				}
				p, _ := m["properties"].(map[string]any)
				maps.Copy(props, p)
				r, _ := m["required"].([]any)
				required = append(required, r...)
				merge(m)
			}
		}
		if len(props) > 0 {
			in["properties"], in["required"] = props, required
		}
	}
	nullable, _ := in["nullable"].(bool)
	for _, key := range []string{"anyOf", "oneOf"} {
		options, _ := in[key].([]any)
		for _, o := range options {
			m, ok := o.(map[string]any)
			if !ok {
				continue
			}
			if m["type"] == "null" {
				nullable = true
			} else if _, chosen := in["\x00"]; !chosen {
				in["\x00"] = true
				merge(reduce(root, m, depth+1))
			}
		}
	}
	kind, _ := in["type"].(string)
	if many, ok := in["type"].([]any); ok {
		for _, k := range many {
			if k == "null" {
				nullable = true
			} else if s, ok := k.(string); ok && kind == "" {
				kind = s
			}
		}
	}
	values, _ := in["enum"].([]any)
	if v, ok := in["const"]; ok && values == nil {
		values = []any{v}
	}
	props, _ := in["properties"].(map[string]any)
	if kind == "" {
		switch {
		case props != nil:
			kind = "object"
		case in["items"] != nil:
			kind = "array"
		default:
			kind = "string"
		}
	}
	out := map[string]any{"type": kind}
	text, _ := in["description"].(string)
	if len(values) > 0 {
		if kind == "string" {
			list := []any{}
			for _, v := range values {
				if s, ok := v.(string); ok && s != "" {
					list = append(list, s)
				}
			}
			if len(list) > 0 {
				out["enum"] = list
			}
		} else {
			// Google takes only strings in enum, so the hint moves to the text.
			text = strings.TrimSpace(text + fmt.Sprintf(" Allowed: %v.", values))
		}
	}
	if text != "" {
		out["description"] = text
	}
	if nullable {
		out["nullable"] = true
	}
	switch kind {
	case "object":
		clean := map[string]any{}
		for name, p := range props {
			if m, ok := p.(map[string]any); ok {
				clean[name] = reduce(root, m, depth+1)
			} else {
				clean[name] = map[string]any{"type": "string"}
			}
		}
		out["properties"] = clean
		required := []any{}
		list, _ := in["required"].([]any)
		for _, r := range list {
			if s, ok := r.(string); ok && clean[s] != nil && !slices.Contains(required, any(s)) {
				required = append(required, s)
			}
		}
		if len(required) > 0 {
			out["required"] = required
		}
	case "array":
		items, ok := in["items"].(map[string]any)
		if !ok {
			items = map[string]any{"type": "string"}
		}
		out["items"] = reduce(root, items, depth+1)
	}
	return out
}

func mergeInto(in, target map[string]any) map[string]any {
	out := maps.Clone(target)
	maps.Copy(out, in)
	return out
}

func lookup(root map[string]any, ref string) map[string]any {
	path, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return nil
	}
	node := root
	for _, key := range strings.Split(path, "/") {
		key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
		node, ok = node[key].(map[string]any)
		if !ok {
			return nil
		}
	}
	return node
}
