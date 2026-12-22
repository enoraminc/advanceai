package workflow

import (
	"errors"
	"testing"
)

func TestExpandArgs_PlainString(t *testing.T) {
	out, err := ExpandArgs(map[string]any{"x": "hello"}, map[string]any{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["x"] != "hello" {
		t.Errorf("plain string should pass through, got %v", out["x"])
	}
}

func TestExpandArgs_SinglePlaceholderPreservesType(t *testing.T) {
	// "{item.count}" alone returns the raw typed value (int), not a string.
	out, err := ExpandArgs(
		map[string]any{"qty": "{item.count}"},
		map[string]any{"count": 42},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["qty"] != 42 {
		t.Errorf("single placeholder should preserve int type, got %T %v", out["qty"], out["qty"])
	}
}

func TestExpandArgs_EmbeddedPlaceholderStringifies(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{"msg": "hi {item.name}"},
		map[string]any{"name": "alice"},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["msg"] != "hi alice" {
		t.Errorf("got %v", out["msg"])
	}
}

func TestExpandArgs_EmbeddedNumberStringifies(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{"msg": "you have {item.count} tasks"},
		map[string]any{"count": 5},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["msg"] != "you have 5 tasks" {
		t.Errorf("got %v", out["msg"])
	}
}

func TestExpandArgs_NestedPath(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{"user_id": "{item.user.id}"},
		map[string]any{"user": map[string]any{"id": "u-42"}},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["user_id"] != "u-42" {
		t.Errorf("nested path not resolved: %v", out["user_id"])
	}
}

func TestExpandArgs_NestedMapRecurses(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{
			"filter": map[string]any{
				"key": "{item.key}",
				"raw": "literal",
			},
		},
		map[string]any{"key": "TASK-1"},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	inner, ok := out["filter"].(map[string]any)
	if !ok {
		t.Fatalf("filter not a map: %T %v", out["filter"], out["filter"])
	}
	if inner["key"] != "TASK-1" {
		t.Errorf("nested key not expanded: %v", inner["key"])
	}
	if inner["raw"] != "literal" {
		t.Errorf("nested literal changed: %v", inner["raw"])
	}
}

func TestExpandArgs_ArrayRecurses(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{
			"colors": []any{"{item.c1}", "{item.c2}", "blue"},
		},
		map[string]any{"c1": "red", "c2": "green"},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, ok := out["colors"].([]any)
	if !ok {
		t.Fatalf("colors not a slice: %T", out["colors"])
	}
	want := []any{"red", "green", "blue"}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("colors[%d] = %v, want %v", i, got[i], w)
		}
	}
}

func TestExpandArgs_NumbersAndBoolsPassThrough(t *testing.T) {
	out, err := ExpandArgs(
		map[string]any{
			"qty":    10,
			"force":  true,
			"ratio":  3.14,
			"nothin": nil,
		},
		map[string]any{},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out["qty"] != 10 || out["force"] != true || out["ratio"] != 3.14 || out["nothin"] != nil {
		t.Errorf("non-string types should pass through: %+v", out)
	}
}

func TestExpandArgs_MissingField_UserFixable(t *testing.T) {
	_, err := ExpandArgs(
		map[string]any{"body": "Hi {item.missing}"},
		map[string]any{"other": "value"},
	)
	if err == nil {
		t.Fatal("expected error on missing field")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("expected ErrKindUserFixable, got %v", err)
	}
	if !errors.Is(err, ErrArgTemplate) {
		t.Errorf("expected ErrArgTemplate in chain, got %v", err)
	}
}

func TestExpandArgs_UnsupportedRoot(t *testing.T) {
	_, err := ExpandArgs(
		map[string]any{"x": "{widget.name}"}, // not "item.*"
		map[string]any{"name": "ok"},
	)
	if err == nil {
		t.Fatal("expected error on unsupported root")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Error("expected ErrKindUserFixable")
	}
}

func TestExpandArgs_EmptyPlaceholder(t *testing.T) {
	_, err := ExpandArgs(
		map[string]any{"x": "{}"},
		map[string]any{},
	)
	if err == nil {
		t.Fatal("expected error on empty placeholder")
	}
}

func TestExpandArgs_TraverseNonObject(t *testing.T) {
	_, err := ExpandArgs(
		map[string]any{"x": "{item.key.sub}"},
		map[string]any{"key": "not an object"},
	)
	if err == nil {
		t.Fatal("expected error when traversing into non-object")
	}
}

func TestExpandArgs_DoesNotMutateOriginal(t *testing.T) {
	orig := map[string]any{"x": "{item.key}"}
	_, err := ExpandArgs(orig, map[string]any{"key": "val"})
	if err != nil {
		t.Fatal(err)
	}
	if orig["x"] != "{item.key}" {
		t.Errorf("ExpandArgs mutated input: %v", orig["x"])
	}
}

// Pathological nesting must not
// stack-blow. ExpandArgs bounds recursion at maxTemplateDepth (32).
func TestExpandArgs_ExcessiveNestingReturnsUserFixable(t *testing.T) {
	// Build a map nested 40 levels deep — beyond the 32-level cap.
	var deepest any = "{item.key}"
	for i := 0; i < 40; i++ {
		deepest = map[string]any{"level": deepest}
	}
	args := map[string]any{"root": deepest}
	_, err := ExpandArgs(args, map[string]any{"key": "v"})
	if err == nil {
		t.Fatal("expected depth-limit error, got nil")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("depth-limit error should be UserFixable, got %v", err)
	}
	if !errors.Is(err, ErrArgTemplate) {
		t.Errorf("expected ErrArgTemplate in chain, got %v", err)
	}
}
