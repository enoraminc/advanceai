package tools

import "errors"

// Middleware wraps a Tool to add behavior around Execute.
type Middleware func(Tool) Tool

// ErrRefused marks a call that policy or a person refused. Retrying the same
// call does not help.
var ErrRefused = errors.New("tool call refused")
