package designspec

import (
	"fmt"
	"strings"
)

// EvalContext identifies the exact matrix cell under evaluation.
type EvalContext struct {
	Scene    string
	Theme    string
	Locale   string
	Viewport Viewport
	Scale    float32
}

// Violation is a structured, compiler-style diagnostic intended to be directly
// actionable by both humans and pure-text coding models.
type Violation struct {
	SpecID  string
	Context EvalContext
	Summary string
	Details []string
	Hint    string
}

// FormatViolations renders violations as concise compiler diagnostics.
func FormatViolations(vs []Violation) string {
	var b strings.Builder
	for i, v := range vs {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "FAIL [%s] scene=%s theme=%s locale=%s viewport=%s(%dx%d) scale=%.0fx\n",
			v.SpecID, v.Context.Scene, v.Context.Theme, v.Context.Locale,
			v.Context.Viewport.Name, v.Context.Viewport.Width, v.Context.Viewport.Height, v.Context.Scale)
		fmt.Fprintf(&b, "  %s\n", v.Summary)
		for _, d := range v.Details {
			fmt.Fprintf(&b, "    %s\n", d)
		}
		if v.Hint != "" {
			fmt.Fprintf(&b, "  Hint: %s\n", v.Hint)
		}
	}
	return b.String()
}
