package wire

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
)

const RestoreCap = "lan_restore_v2"
const ReapprovalCap = "lan_reapproval_v1"
const InviteCap = "lan_invite_v1"

type Invite struct {
	T       string   `json:"t"`
	V       int      `json:"v"`
	Op      string   `json:"op"`
	ID      string   `json:"id,omitempty"`
	NextID  string   `json:"next_id,omitempty"`
	Purpose string   `json:"purpose,omitempty"`
	Addrs   []string `json:"addrs,omitempty"`
	TTL     int      `json:"ttl_ms,omitempty"`
}

type InviteLink struct {
	Peer, Conn, Token string
	Restore           bool
	Reapproval        <-chan Invite
	Current           func(binding string, authRev int64, trust uint64) bool
	Done              <-chan struct{}
	In                <-chan Invite
	Send              func(Invite) bool
}

func ParseInvite(raw []byte) (Invite, bool) {
	var m Invite
	if len(raw) > MaxLANControl {
		return m, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return m, false
	}
	fields := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return m, false
		}
		key, ok := k.(string)
		if !ok || fields[key] {
			return m, false
		}
		switch key {
		case "t", "v", "op", "id", "next_id", "purpose", "addrs", "ttl_ms":
		default:
			return m, false
		}
		fields[key] = true
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return m, false
		}
	}
	if _, e := d.Token(); e != nil {
		return m, false
	}
	if _, e := d.Token(); e != io.EOF || json.Unmarshal(raw, &m) != nil || m.T != "lan_invite" || m.V != 1 {
		return m, false
	}
	if m.Op == "hint" || m.Op == "scan" || m.Op == "retained" || m.Op == "quiet" {
		return m, len(fields) == 3
	}
	b, e := base64.StdEncoding.Strict().DecodeString(m.ID)
	if e != nil || len(b) != 16 || base64.StdEncoding.EncodeToString(b) != m.ID {
		return m, false
	}
	if m.Op == "retry" && fields["next_id"] {
		next, err := base64.StdEncoding.Strict().DecodeString(m.NextID)
		return m, len(fields) == 5 && err == nil && len(next) == 16 && base64.StdEncoding.EncodeToString(next) == m.NextID && m.NextID != m.ID
	}
	if m.Op == "close" || m.Op == "retry" || m.Op == "withdraw" {
		return m, len(fields) == 4
	}
	if m.Purpose != "add" && m.Purpose != "recover" && m.Purpose != "restore" {
		return m, false
	}
	if m.Op == "probe" {
		return m, len(fields) == 5
	}
	if m.Op != "endpoint" || m.TTL <= 0 || m.TTL > 30000 || len(m.Addrs) < 1 || len(m.Addrs) > 4 {
		return m, false
	}
	return m, validLANAddresses(m.Addrs)
}
