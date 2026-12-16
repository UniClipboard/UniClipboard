package main

import (
	"bytes"
	"strings"
	"testing"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestParsePairingArgs(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		wantPos     []string
		wantBackend string
		wantNoQR    bool
		wantErr     bool
	}{
		{name: "empty", args: nil},
		{name: "code and no-qr", args: []string{"123456", "--no-qr"}, wantPos: []string{"123456"}, wantNoQR: true},
		{name: "split code and backend", args: []string{"--backend", "builtin.tailcat", "123", "456"}, wantPos: []string{"123", "456"}, wantBackend: "builtin.tailcat"},
		{name: "backend equals", args: []string{"--backend=custom.sync"}, wantBackend: "custom.sync"},
		{name: "duplicate backend", args: []string{"--backend", "a", "--backend", "b"}, wantErr: true},
		{name: "missing backend value", args: []string{"--backend"}, wantErr: true},
		{name: "unknown flag", args: []string{"--bogus"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos, backend, noQR, err := parsePairingArgs(tc.args, "usage")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got pos=%v backend=%q noQR=%v", pos, backend, noQR)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.Join(pos, "|") != strings.Join(tc.wantPos, "|") || backend != tc.wantBackend || noQR != tc.wantNoQR {
				t.Fatalf("got pos=%v backend=%q noQR=%v; want pos=%v backend=%q noQR=%v", pos, backend, noQR, tc.wantPos, tc.wantBackend, tc.wantNoQR)
			}
		})
	}
}

func TestFormatFingerprintDisplay(t *testing.T) {
	fp := "A1B2 C3D4 E5F6 7890 1234 5678 9ABC DEF0"
	got := formatFingerprintDisplay(fp, false)
	want := "  A1B2 C3D4 E5F6 7890\n  1234 5678 9ABC DEF0"
	if got != want {
		t.Fatalf("formatFingerprintDisplay:\ngot:  %q\nwant: %q", got, want)
	}
	short := "ABCD 1234"
	if gotShort := formatFingerprintDisplay(short, false); gotShort != "  ABCD 1234" {
		t.Fatalf("unexpected fallback format: %q", gotShort)
	}
}

func TestRenderTerminalQR(t *testing.T) {
	if _, ok := renderTerminalQR("482-913", 80, false); ok {
		t.Fatal("expected QR disabled when colorTTY is false")
	}
	if _, ok := renderTerminalQR("", 80, true); ok {
		t.Fatal("expected QR disabled for empty payload")
	}
	if _, ok := renderTerminalQR("482-913", 10, true); ok {
		t.Fatal("expected QR disabled when terminal is narrower than QR")
	}
	qr, ok := renderTerminalQR("482-913", 80, true)
	if !ok {
		t.Fatal("expected QR to render on wide color TTY")
	}
	if !strings.Contains(qr, "\x1b[30;47m") || !strings.Contains(qr, "\x1b[0m") {
		t.Fatalf("expected black-on-white SGR framing in QR output")
	}
	lines := strings.Split(strings.TrimSuffix(qr, "\n"), "\n")
	if len(lines) < 10 || len(lines) > 20 {
		t.Fatalf("unexpected QR height %d lines", len(lines))
	}
}

func TestPrintPairingCard(t *testing.T) {
	var buf bytes.Buffer
	printPairingCard(&buf, api.PendingPeer{
		ID:          "peer1",
		Name:        "Studio Mac",
		ByCode:      true,
		Fingerprint: "A1B2 C3D4 E5F6 7890 1234 5678 9ABC DEF0",
		Bindings:    []api.BindingApproval{{ID: "b1", Revision: 1}, {ID: "b2", Revision: 2}},
		Paths: []engineapi.DeviceBinding{
			{ID: "b1", InstanceID: "builtin.tailcat", State: engineapi.BindingPending},
			{ID: "b2", InstanceID: "custom.sync", State: engineapi.BindingPending},
		},
	})
	out := buf.String()
	for _, want := range []string{
		`Pairing request from "Studio Mac" (used pairing code)`,
		"A1B2 C3D4 E5F6 7890",
		"1234 5678 9ABC DEF0",
		"Paths to approve:",
		"builtin.tailcat",
		"custom.sync",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("card missing %q:\n%s", want, out)
		}
	}
}
