package wire

import (
	"strings"
	"testing"
)

func TestInviteFrames(t *testing.T) {
	const retry = `{"t":"lan_invite","v":1,"op":"retry","id":"AAAAAAAAAAAAAAAAAAAAAA==","next_id":"AQAAAAAAAAAAAAAAAAAAAA=="}`
	const hint = `{"t":"lan_invite","v":1,"op":"hint"}`
	const endpoint = `{"t":"lan_invite","v":1,"op":"endpoint","id":"AAAAAAAAAAAAAAAAAAAAAA==","purpose":"add","ttl_ms":30000,"addrs":["192.168.1.2:2345"]}`
	for _, op := range []string{"scan", "retained", "quiet"} {
		raw := strings.Replace(hint, "hint", op, 1)
		if m, ok := ParseInvite([]byte(raw)); !ok || m.Op != op {
			t.Fatal("restore status dropped")
		}
		if _, ok := ParseInvite([]byte(raw[:len(raw)-1] + `,"id":"AAAAAAAAAAAAAAAAAAAAAA=="}`)); ok {
			t.Fatal("unexpected restore fields")
		}
	}
	for _, m := range []string{hint, endpoint, retry, strings.Replace(endpoint, "add\"", "restore\"", 1), strings.Replace(endpoint, "add\"", "recover\"", 1)} {
		if _, ok := ParseInvite([]byte(m)); !ok {
			t.Fatal("valid invite dropped")
		}
	}
	for _, m := range []string{strings.Replace(retry, "AQ", "AA", 1), strings.Replace(retry, "AQ", "x", 1), strings.Replace(retry, "retry", "close", 1), strings.Replace(endpoint, "add\"", "replace\"", 1), hint + hint, strings.Repeat(" ", MaxLANControl) + hint, hint[:len(hint)-1] + `,"v":1}`, hint[:len(hint)-1] + `,"peer":"other"}`, strings.Replace(endpoint, "30000", "30001", 1), strings.Replace(endpoint, "AAAA", "x", 1), strings.Replace(endpoint, "192.168.1.2", "127.0.0.1", 1), strings.Replace(endpoint, "192.168.1.2", "example.org", 1), strings.Replace(endpoint, "2345\"", "2345\",\"192.168.1.2:2345\"", 1)} {
		if _, ok := ParseInvite([]byte(m)); ok {
			t.Fatal("invalid invite accepted")
		}
	}
}
