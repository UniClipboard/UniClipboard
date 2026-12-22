//go:build windows

package quickpanel_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

// TestWindowsPanelInputFocus uses a real accessibility provider. A blurred web
// input can leave both an invisible MSAA caret and a document text selection.
// A button, a read-only field and ordinary selected text must not anchor the panel.
// No global shortcuts, synthetic keystrokes or system clipboard are involved.
func TestWindowsPanelInputFocus(t *testing.T) {
	if os.Getenv("UNIC_WINDOWS_PANEL_E2E") != "1" {
		t.Skip("requires a dedicated interactive Windows desktop with Edge")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	steps := make(chan string)
	next := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, panelFocusPage)
	})
	mux.HandleFunc("GET /ready/{state}", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case steps <- r.PathValue("state"):
		case <-ctx.Done():
			return
		}
		select {
		case <-next:
		case <-ctx.Done():
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	defer cancel()

	edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe")
	cmd := exec.Command(edge, "--user-data-dir="+t.TempDir(), "--no-first-run", "--no-default-browser-check",
		"--disable-sync", "--disable-background-networking", "--disable-background-mode",
		"--disable-features=msEdgeFirstRunExperience", "--force-renderer-accessibility", "--app="+server.URL)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		// This dedicated browser process owns the temporary profile and its renderer tree.
		stop, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		kill := exec.CommandContext(stop, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		if err := kill.Run(); err != nil {
			t.Errorf("close test browser: %v", err)
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	platform := quickpanel.NewNative()
	defer platform.(interface{ Close() }).Close()
	resolver := platform.(quickpanel.PositionResolver)
	for _, state := range []string{"empty", "input", "blur", "refocus", "button", "readonly", "selection", "editable"} {
		select {
		case got := <-steps:
			if got != state {
				t.Fatalf("expected DOM focus state %s, got %s", state, got)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", state, ctx.Err())
		}
		target, err := platform.Capture()
		if err != nil || target.PID != cmd.Process.Pid {
			t.Fatal("test browser is not in the foreground")
		}
		a, ok := resolver.CapturePlacement(quickpanel.PositionCaret, target)
		if now, err := platform.Capture(); err != nil || now != target || !ok || !a.HasWindow || !a.HasCursor {
			t.Fatalf("%s: invalid capture or focus change", state)
		}
		wantInput := state == "input" || state == "refocus" || state == "editable"
		t.Logf("%s: anchor=%d", state, a.Kind)
		if (a.Kind != quickpanel.AnchorNone) != wantInput {
			t.Errorf("%s: expected input anchor=%t", state, wantInput)
		}
		select {
		case next <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

const panelFocusPage = `<!doctype html>
<input id="field" value="Editable"><button id="action">Action</button>
<input id="locked" readonly value="Read-only"><p id="plain">Selectable text</p>
<div id="editor" contenteditable="true">Editable text</div>
<script>
async function ready(state, expected) {
    await new Promise(resolve => setTimeout(resolve, 400))
    const ok = document.hasFocus() && document.activeElement === expected
    await fetch('/ready/' + (ok ? state : 'unexpected-focus'))
}
onload = async () => {
    await ready('empty', document.body)
    field.focus()
    field.setSelectionRange(2, 2)
    await ready('input', field)
    field.blur()
    await ready('blur', document.body)
    field.focus()
    await ready('refocus', field)
    action.focus()
    await ready('button', action)
    locked.focus()
    await ready('readonly', locked)
    locked.blur()
    getSelection().selectAllChildren(plain)
    await ready('selection', document.body)
    editor.focus()
    await ready('editable', editor)
}
</script>`
