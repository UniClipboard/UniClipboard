package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func testSendPrompt(keys string) *sendPrompt {
	return &sendPrompt{in: bufio.NewReader(strings.NewReader(keys)), out: io.Discard, width: 80, pageSize: 9}
}

func TestInteractiveDestinations(t *testing.T) {
	choices := sendDestinations([]api.PeerStatus{
		{ID: "a", Name: "Laptop", Connected: true},
		{ID: "b", Name: "Phone"},
		{ID: "c", Name: "Channel", Kind: "external"},
	}, []api.HistoryItem{{SyncTargets: []api.HistoryTargetSync{
		{TargetKind: "device", PeerID: "b", State: "sent", UpdatedAt: 9},
		{TargetKind: "device", PeerID: "a", State: "failed", UpdatedAt: 12},
	}}}, true)
	if len(choices) != 4 || choices[0].value != "b" || !strings.Contains(choices[0].label, "Offline") {
		t.Fatal(choices)
	}
	for _, tc := range []struct {
		keys string
		want []string
	}{
		{"12\r", []string{"b", "a"}},
		{"121\r", []string{"a"}},
		{"1 2\r", []string{"a"}},
		{"123\r", []string{"all"}},
		{"341\r", []string{"b"}},
		{"24\r", []string{""}},
		{"Ltp1\r", []string{"a"}},
		{"\x1b[B\r", []string{"a"}},
		{"\x1b", nil}, {"\x03", nil}, {"11\r", nil}, {"1", nil},
	} {
		got, err := testSendPrompt(tc.keys).choose("Send to", choices, true)
		var cancelled *incompleteError
		if !slices.Equal(got, tc.want) || (tc.want == nil && !errors.As(err, &cancelled)) || (tc.want != nil && err != nil) {
			t.Errorf("%q: %v %v", tc.keys, got, err)
		}
	}
	if len(sendDestinations(nil, nil, false)) != 0 {
		t.Fatal("history and directories require a device")
	}
}

func TestInteractiveSendInput(t *testing.T) {
	p := testSendPrompt("2")
	got, err := p.choose("Input", []sendChoice{{value: "text"}, {value: "file"}}, false)
	if err != nil || got[0] != "file" {
		t.Fatal(got, err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "sample file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	gotPath, err := testSendPrompt(filepath.Join(dir, "sam")+"\t\r").line("Path", true)
	if err != nil || gotPath != path {
		t.Fatal(gotPath, err)
	}
	text, err := testSendPrompt("你好x\x7f\r").line("Text", false)
	if err != nil || text != "你好" {
		t.Fatal(text, err)
	}
	var out bytes.Buffer
	p = testSendPrompt("")
	p.out = &out
	p.draw("bad\x1b[2J\nname")
	if strings.Contains(out.String(), "\x1b[2J") || strings.Contains(out.String(), "\n") {
		t.Fatal("terminal control characters in menu")
	}
}

func TestInteractiveSendRejectsJSON(t *testing.T) {
	for _, flag := range []string{"-i", "--interactive"} {
		err := runSubmit(t.Context(), nil, []string{flag, "--json", "hello"})
		if err == nil || !strings.Contains(err.Error(), "interactive send requires") {
			t.Fatalf("%s: %v", flag, err)
		}
	}
}

func TestSendSplitArrow(t *testing.T) {
	for seq, want := range map[string]rune{"\x1b[B": downKey, "\x1bOA": upKey} {
		p := testSendPrompt("")
		p.in = bufio.NewReader(iotest.OneByteReader(strings.NewReader(seq)))
		p.ready = func() bool { return true }
		if got, err := p.key(); err != nil || got != want {
			t.Fatalf("arrow: %v %v", got, err)
		}
	}
	p := testSendPrompt("\x1b")
	p.ready = func() bool { return false }
	var cancel *incompleteError
	if _, err := p.key(); !errors.As(err, &cancel) {
		t.Fatal("expected Esc cancellation")
	}
}
