package plugins

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
)

// Keep the rendered controls alive across draft changes to exercise events
// delivered before the next frame replaces their callbacks.
func renderSecurityRule(t *testing.T, idx int) (*Page, *ui.Tester, *int) {
	t.Helper()
	published := 0
	d := &Page{host: Host{
		Busy:      func() bool { return false },
		Publish:   func() { published++ },
		Translate: func(s string) string { return s },
	}}
	ss := &d.state.security
	ss.customKeywords = []string{"first", "second", "second"}
	footer := ui.NewSignal(uint64(0))
	view := ui.NewTesterWith(func() {
		d.securityRulesListItem(desktopkit.Kit{}, "keyword", "", &ss.customKeywords, idx, true, false, footer)
	}, 500, 100, ui.TesterOptions{})
	t.Cleanup(view.Close)
	return d, view, &published
}

func TestSecurityRuleRepeatedDeleteAndSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		idx  int
		want []string
	}{
		{"first", 0, []string{"second", "second"}},
		{"shifted duplicate", 1, []string{"first", "second"}},
		{"last", 2, []string{"first", "second"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, view, published := renderSecurityRule(t, tc.idx)
			ss := &d.state.security
			ss.rulesError = "old error"
			for range 2 {
				if err := view.Click("删除"); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(ss.customKeywords, tc.want) || !ss.rulesDirty || ss.rulesError != "" || *published != 1 {
					t.Fatal("expected exactly one deletion and one publish")
				}
			}
			saved := false
			d.saveSecurityRules(builtinsecurity.Settings{}, func(s builtinsecurity.Settings) {
				saved = slices.Equal(s.CustomKeywords, tc.want)
			})
			if !saved || ss.rulesDirty || ss.rulesError != "" {
				t.Fatal("saving the remaining rules failed")
			}
		})
	}
}

func TestSecurityRuleStaleActionsAfterRefresh(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules []string
	}{
		{"shorter", []string{"one"}},
		{"same length", []string{"one", "two", "three"}},
		{"reset", []string{"first", "second", "second"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, view, published := renderSecurityRule(t, 2)
			ss := &d.state.security
			if err := view.Click("keyword"); err != nil {
				t.Fatal(err)
			}
			view.Type("x")
			if !ss.rulesDirty || ss.customKeywords[2] == "second" {
				t.Fatal("current edit ignored")
			}
			ss.syncFrom("refresh", builtinsecurity.Settings{CustomKeywords: tc.rules})
			ss.rulesError = "keep"
			view.Type("y")
			if err := view.Click("删除"); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ss.customKeywords, tc.rules) || ss.rulesDirty || ss.rulesError != "keep" || *published != 0 {
				t.Fatal("stale action changed the refreshed draft or published a view")
			}
		})
	}
}
