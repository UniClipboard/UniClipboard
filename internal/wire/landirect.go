package wire

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/netip"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api/directory"
)

// LANProtocol identifies the framing agreed during the pinned TLS handshake.
type LANProtocol string

const (
	LANControlProtocol LANProtocol = "unic-lan-control/1"
	LANClipProtocol    LANProtocol = "unic-lan-clip-experimental/1"

	LANOffer                = "lan_offer"
	LANAccept               = "lan_accept"
	LANDialFallback         = "lan_dial_fallback"
	LANComplete             = "lan_complete"
	LANCancel               = "lan_cancel"
	LANResultQuery          = "lan_result_query"
	LANEndpointAnnouncement = "lan_endpoint"
	LANClipResultQueryType  = "lan_clip_result_query"

	LANChunkSize    = 4 << 20
	MaxLANControl   = 4 << 10
	MaxLANAddresses = 16
)

// LANEndpoint advertises a runtime-local LAN control listener and its TLS pin
// on a session with CapLANEndpoint. These fields are transport secrets.
type LANEndpoint struct {
	T           string   `json:"t"`
	V           int      `json:"v"`
	Addrs       []string `json:"addrs"`
	CertFP      string   `json:"cert_fp"`
	ExpiresAtMS int64    `json:"expires_at_ms"`
}

func (m LANEndpoint) Valid() bool {
	return m.T == LANEndpointAnnouncement && m.V == Version && m.ExpiresAtMS > 0 &&
		validLANAddresses(m.Addrs) && validLANSecret(m.CertFP)
}

// LANClipResultQuery requests a retained result for one exact clipboard view.
// A matching authenticated connection can answer with ClipAck.
type LANClipResultQuery struct {
	T    string `json:"t"`
	V    int    `json:"v"`
	ID   string `json:"id"`
	Hash string `json:"hash"`
}

func (m LANClipResultQuery) Valid() bool {
	return m.T == LANClipResultQueryType && m.V == Version && hexLength(m.ID, 32) && m.ID == strings.ToLower(m.ID) &&
		hexLength(m.Hash, sha256.Size*2) && m.Hash == strings.ToLower(m.Hash)
}

// LANControl carries an offer or answer on a negotiated authenticated session.
// The address list, certificate fingerprint and token must remain on that session.
type LANControl struct {
	T                  string   `json:"t"`
	V                  int      `json:"v"`
	TransferID         string   `json:"transfer_id"`
	RootName           string   `json:"root_name,omitempty"`
	IsDir              bool     `json:"is_dir,omitempty"`
	FileCount          int      `json:"file_count,omitempty"`
	EntryCount         int      `json:"entry_count,omitempty"` // regular files and directories
	TotalBytes         int64    `json:"total_bytes,omitempty"`
	ChunkSize          int      `json:"chunk_size,omitempty"`
	SmallFileThreshold int      `json:"small_file_threshold,omitempty"`
	SenderAddrs        []string `json:"sender_addrs,omitempty"`
	SenderCertFP       string   `json:"sender_cert_fp,omitempty"`
	SessionToken       string   `json:"session_token,omitempty"`
	ExpiresAtMS        int64    `json:"expires_at_ms,omitempty"`
	Accept             bool     `json:"accept,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	ReceiverAddrs      []string `json:"receiver_addrs,omitempty"`
	ReceiverCertFP     string   `json:"receiver_cert_fp,omitempty"`
	Status             string   `json:"status,omitempty"`
}

// MarshalJSON emits zero-valued fields required by each applicable frame.
func (m LANControl) MarshalJSON() ([]byte, error) {
	type control LANControl
	fields := struct {
		control
		IsDir      *bool  `json:"is_dir,omitempty"`
		FileCount  *int   `json:"file_count,omitempty"`
		TotalBytes *int64 `json:"total_bytes,omitempty"`
		Accept     *bool  `json:"accept,omitempty"`
	}{control: control(m)}
	if m.T == LANOffer {
		fields.IsDir, fields.FileCount, fields.TotalBytes = &m.IsDir, &m.FileCount, &m.TotalBytes
	}
	if m.T == LANAccept {
		fields.Accept = &m.Accept
	}
	return json.Marshal(fields)
}

func IsLANControlType(t string) bool {
	switch t {
	case LANOffer, LANAccept, LANDialFallback, LANComplete, LANCancel, LANResultQuery:
		return true
	default:
		return false
	}
}

// ValidLANAddress admits literal, unscoped LAN addresses and no other targets.
func ValidLANAddress(a netip.AddrPort) bool {
	ip := a.Addr()
	return a.Port() != 0 && ip.IsPrivate() && !ip.Is4In6() && ip.Zone() == ""
}

func validLANAddresses(addrs []string) bool {
	if len(addrs) == 0 || len(addrs) > MaxLANAddresses {
		return false
	}
	seen := make(map[netip.AddrPort]bool, len(addrs))
	for _, addr := range addrs {
		endpoint, err := netip.ParseAddrPort(addr)
		if err != nil || !ValidLANAddress(endpoint) || seen[endpoint] {
			return false
		}
		seen[endpoint] = true
	}
	return true
}

func validLANSecret(value string) bool {
	if len(value) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return false
	}
	var decoded [sha256.Size]byte
	n, err := base64.RawURLEncoding.Strict().Decode(decoded[:], []byte(value))
	return err == nil && n == len(decoded)
}

func (m LANControl) Valid() bool {
	if m.V != Version || !hexLength(m.TransferID, 32) || strings.ToLower(m.TransferID) != m.TransferID {
		return false
	}
	offer := m.RootName != "" || m.IsDir || m.FileCount != 0 || m.EntryCount != 0 || m.TotalBytes != 0 || m.ChunkSize != 0 || m.SmallFileThreshold != 0 || len(m.SenderAddrs) > 0 || m.SenderCertFP != "" || m.SessionToken != "" || m.ExpiresAtMS != 0
	answer := m.Accept || len(m.ReceiverAddrs) > 0 || m.ReceiverCertFP != ""
	switch m.T {
	case LANOffer:
		return !answer && m.Reason == "" && m.Status == "" && m.validOffer()
	case LANAccept:
		return !offer && m.Status == "" && m.validAnswer()
	case LANDialFallback, LANResultQuery:
		return !offer && !answer && m.Reason == "" && m.Status == ""
	case LANComplete:
		return !offer && !answer && m.Reason == "" && m.Status == "received"
	case LANCancel:
		return !offer && !answer && m.Status == "" && slices.Contains(lanCancellationReasons, m.Reason)
	default:
		return false
	}
}

func (m LANControl) validOffer() bool {
	return directory.ValidName(m.RootName) && m.FileCount >= 0 && m.EntryCount > 0 && m.EntryCount >= m.FileCount && uint64(m.EntryCount) <= math.MaxUint32 &&
		(m.IsDir || m.FileCount > 0) && (m.FileCount > 0 || m.TotalBytes == 0) && m.TotalBytes >= 0 &&
		m.ChunkSize == LANChunkSize && m.SmallFileThreshold == LANChunkSize && m.ExpiresAtMS > 0 &&
		validLANAddresses(m.SenderAddrs) && validLANSecret(m.SenderCertFP) && validLANSecret(m.SessionToken)
}

func (m LANControl) validAnswer() bool {
	if m.Accept {
		return m.Reason == "" && validLANAddresses(m.ReceiverAddrs) && validLANSecret(m.ReceiverCertFP)
	}
	return len(m.ReceiverAddrs) == 0 && m.ReceiverCertFP == "" && slices.Contains(lanRejectionReasons, m.Reason)
}

var (
	lanRejectionReasons    = []string{"sync_disabled", "files_disabled", "disk_full", "busy", "rejected", "unsupported"}
	lanCancellationReasons = []string{"user_cancelled", "source_changed", "lan_unreachable", "disk_full"}
)
