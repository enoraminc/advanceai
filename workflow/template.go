package workflow

import (
	"fmt"
	"strings"
)

// ExpandArgs walks an arg map and substitutes `{item.field}` placeholders
// using values from the invocation's Item context. Used by DirectRunner to
// turn templated Action.Args into a concrete tool input payload.
//
// Syntax:
//
//	"{item.key}"     → inv.Item["key"]
//	"{item.user.id}" → inv.Item["user"].(map[string]any)["id"]
//	"plain string"   → returned unchanged
//	"prefix {item.key} suffix" → "prefix <value> suffix"
//
// Only string values in the map are interpolated; nested maps are walked
// recursively. Non-string values (numbers, bools, maps used as data rather
// than templates) pass through unchanged.
//
// Returns a new map — original args are NOT mutated.
//
// On unknown placeholder: returns a *Error with ErrKindUserFixable wrapping
// ErrArgTemplate.
func ExpandArgs(args map[string]any, item map[string]any) (map[string]any, error) {
	return expandArgsDepth(args, item, 0)
}

// maxTemplateDepth guards against pathological or malicious nesting that
// would otherwise blow the Go stack. 32 levels is well beyond any realistic
// preset-args shape (typical depth 1-3) and safely below Go's default
// goroutine stack ceiling.
const maxTemplateDepth = 32

func expandArgsDepth(args map[string]any, item map[string]any, depth int) (map[string]any, error) {
	if depth > maxTemplateDepth {
		return nil, NewError(ErrKindUserFixable,
			fmt.Sprintf("template nesting exceeds max depth %d — check preset args shape", maxTemplateDepth),
			ErrArgTemplate)
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		expanded, err := expandValue(v, item, k, depth)
		if err != nil {
			return nil, err
		}
		out[k] = expanded
	}
	return out, nil
}

// expandValue recurses over the value tree, substituting strings.
// depth is the current nesting level (depth==0 for top-level arg map);
// incremented whenever we recurse into a map or slice.
func expandValue(v any, item map[string]any, path string, depth int) (any, error) {
	if depth > maxTemplateDepth {
		return nil, NewError(ErrKindUserFixable,
			fmt.Sprintf("template nesting exceeds max depth %d at %s", maxTemplateDepth, path),
			ErrArgTemplate)
	}
	switch val := v.(type) {
	case string:
		return expandString(val, item, path)
	case map[string]any:
		return expandArgsDepth(val, item, depth+1)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			expanded, err := expandValue(elem, item, fmt.Sprintf("%s[%d]", path, i), depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = expanded
		}
		return out, nil
	default:
		// Numbers, bools, nil — pass through.
		return v, nil
	}
}

// expandString finds `{...}` placeholders in s and replaces them with values
// from item. If the entire string is a single placeholder (e.g., "{item.key}"
// alone), returns the raw value (may be non-string — e.g., a nested map or
// number). If the placeholder is embedded (e.g., "hi {item.name}"), stringifies.
func expandString(s string, item map[string]any, path string) (any, error) {
	if !strings.Contains(s, "{") {
		return s, nil
	}

	// Single-placeholder shortcut: "{item.key}" returns the raw typed value.
	// This preserves non-string types (numbers, arrays, objects) for tools
	// that declare typed args.
	if isSinglePlaceholder(s) {
		expr := s[1 : len(s)-1]
		val, err := resolveExpr(expr, item)
		if err != nil {
			return nil, newTemplateError(path, s, err)
		}
		return val, nil
	}

	// Embedded placeholders — always stringify.
	var b strings.Builder
	i := 0
	for i < len(s) {
		open := strings.IndexByte(s[i:], '{')
		if open < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i : i+open])
		// Find matching close brace.
		closeIdx := strings.IndexByte(s[i+open:], '}')
		if closeIdx < 0 {
			return nil, newTemplateError(path, s, fmt.Errorf("unclosed placeholder"))
		}
		expr := s[i+open+1 : i+open+closeIdx]
		val, err := resolveExpr(expr, item)
		if err != nil {
			return nil, newTemplateError(path, s, err)
		}
		b.WriteString(stringify(val))
		i += open + closeIdx + 1
	}
	return b.String(), nil
}

// isSinglePlaceholder returns true if s is exactly "{...}" with no other chars.
func isSinglePlaceholder(s string) bool {
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return false
	}
	// Ensure there's no embedded } that would end the placeholder early.
	inner := s[1 : len(s)-1]
	if strings.ContainsAny(inner, "{}") {
		return false
	}
	return true
}

// resolveExpr evaluates a dotted expression like "item.key" or "item.user.id"
// against the item context map. Only the "item" root is recognized.
func resolveExpr(expr string, item map[string]any) (any, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("empty placeholder")
	}
	parts := strings.Split(expr, ".")
	if parts[0] != "item" {
		return nil, fmt.Errorf("unsupported root %q (expected \"item\")", parts[0])
	}
	if len(parts) == 1 {
		return nil, fmt.Errorf("placeholder %q must include a field (e.g., item.key)", expr)
	}

	var current any = item
	for i, field := range parts[1:] {
		m, ok := current.(map[string]any)
		if !ok {
			traversed := strings.Join(parts[:i+1], ".")
			return nil, fmt.Errorf("cannot traverse %q: %q is not an object", expr, traversed)
		}
		v, exists := m[field]
		if !exists {
			return nil, fmt.Errorf("field %q not found in item context (full path: %q)", field, expr)
		}
		current = v
	}
	return current, nil
}

// stringify converts a value to its string form for embedded-placeholder substitution.
func stringify(v any) string {
	if v == nil {
		return ""
	}
	switch s := v.(type) {
	case string:
		return s
	default:
		return fmt.Sprintf("%v", v)
	}
}

func newTemplateError(path, raw string, cause error) *Error {
	return &Error{
		Kind:   ErrKindUserFixable,
		Reason: fmt.Sprintf("template expansion failed in arg %q: %q: %v", path, raw, cause),
		Cause:  ErrArgTemplate,
	}
}
