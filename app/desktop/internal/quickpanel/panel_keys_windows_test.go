package quickpanel

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestKeepFocusCommandRouting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     uint32
		flags   uint32
		tag     uintptr
		deliver bool
	}{
		{"physical enter", windows.VK_RETURN, 0, 0, true},
		{"software enter", windows.VK_RETURN, injectedHookKey, 0, true},
		{"software numpad enter", windows.VK_RETURN, injectedHookKey | 1, 0, true},
		{"software escape", windows.VK_ESCAPE, injectedHookKey, 0, true},
		{"software navigation", windows.VK_DOWN, injectedHookKey, 0, true},
		{"lower integrity", windows.VK_RETURN, injectedHookKey | 2, 0, false},
		{"own input", windows.VK_RETURN, injectedHookKey, panelPasteTag, false},
		{"own paste", 'V', injectedHookKey, panelPasteTag, false},
		{"other injected text", 'A', injectedHookKey, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			h := ctrlVHook{onKey: func(message uintptr, ev *keyboardHookEvent) bool {
				calls++
				if ev.key != tc.key || (calls == 1 && message != keyDownMessage) || (calls == 2 && message != keyUpMessage) {
					t.Fatal("panel command delivered out of order")
				}
				return true
			}}
			ev := keyboardHookEvent{key: tc.key, flags: tc.flags, extraInfo: tc.tag}
			for _, message := range []uintptr{keyDownMessage, keyUpMessage} {
				if message == keyUpMessage {
					ev.flags |= 0x80 // LLKHF_UP
				}
				if h.consume(message, &ev) != tc.deliver {
					t.Fatalf("unexpected consumption for message %x", message)
				}
			}
			if (tc.deliver && calls != 2) || (!tc.deliver && calls != 0) {
				t.Fatalf("panel received %d events", calls)
			}
		})
	}
}

func TestKeepFocusDeclinedCommandPassesThrough(t *testing.T) {
	// The listener can decline a chord or a key for another foreground window.
	h := ctrlVHook{onKey: func(uintptr, *keyboardHookEvent) bool { return false }}
	ev := keyboardHookEvent{key: windows.VK_RETURN, flags: injectedHookKey}
	if h.consume(keyDownMessage, &ev) {
		t.Fatal("consumed a command declined by the listener")
	}
}

func TestStackIgnoresInjectedVRelease(t *testing.T) {
	h := ctrlVHook{vDown: true, consumed: true}
	ev := keyboardHookEvent{key: 'V', flags: injectedHookKey}
	if h.consume(keyUpMessage, &ev) || !h.vDown || !h.consumed {
		t.Fatal("injected paste changed the physical Ctrl+V state")
	}
}
