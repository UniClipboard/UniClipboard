package shortcutkey

import (
	"testing"
	"time"
)

func TestSequenceDeadline(t *testing.T) {
	g, j := ParseStroke("g"), ParseStroke("j")
	commands := []Command{{First: g, Second: g, Action: "top"}, {First: j, Action: "down"}}
	var seq Sequence
	if _, taken := seq.Match(g, commands); !taken || seq.until.IsZero() {
		t.Fatal("missing prefix")
	}
	if cmd, _ := seq.Match(g, commands); cmd.Action != "top" || !seq.until.IsZero() {
		t.Fatal("sequence not consumed")
	}
	seq.Match(g, commands)
	seq.until = time.Now().Add(-time.Second)
	if cmd, _ := seq.Match(g, commands); cmd.Action != "" || seq.until.IsZero() {
		t.Fatal("expired prefix fired")
	}
	if cmd, _ := seq.Match(j, commands); cmd.Action != "down" || !seq.until.IsZero() {
		t.Fatal("unrelated key did not clear prefix")
	}
	if _, taken := seq.Match(ParseStroke("x"), commands); taken || !seq.until.IsZero() {
		t.Fatal("plain typing created a deadline")
	}
}
