// Package wire is the framing used between two unic daemons over a tailcat
// tunnel. A control message is a length-prefixed JSON document; a clipboard
// message is followed by the raw bytes of each part, whose sizes the
// control message announces.
package wire

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/sourceapp"
)

const (
	DefaultCrossNetworkFileMaxBytes = 100 << 20
	HardCrossNetworkFileMaxBytes    = 100 << 20
	DefaultRelayMaxBytes            = 25 << 20
	HardRelayMaxBytes               = 100 << 20

	Version              = 1
	MaxControl           = 1 << 20  // largest JSON control message
	MaxPartBytes         = 64 << 20 // in-memory format (text, HTML, PNG), same cap as mygo
	MaxTotal             = 4 << 30  // whole clipboard message
	MaxFileBytes         = MaxTotal
	LegacyMaxFileBytes   = 2 << 30
	MaxParts             = 4096
	MaxRelayChunkBytes   = (4 << 20) + 64 // max chunk size (4 MiB) + AEAD tag headroom
	MaxDeviceInfoControl = 128

	CapClipAck            = "clip_ack"
	CapRelayProfile       = "relay_profile"
	RelayProfileWithdraw  = "relay_profile_withdraw" // capability and control frame type
	CapRelayMultiOrigin   = "relay_multi_origin"
	CapRelayShared        = "relay_shared_v1"
	CapRelayHandoff       = "relay_handoff"
	CapRelayChunkAck      = "relay_chunk_ack"
	CapRelayChunkProgress = "relay_chunk_progress"
	CapDeviceInfo         = "device_info"
	CapClipboardCatchup   = "clipboard_catchup_v1"
	CapOriginalImages     = "original_images"
	CapOriginalImagesV2   = "original_images_v2"
	CapLargeFiles         = "large_files"
	CapLanDirect          = "lan_direct_v1"
	CapLANEndpoint        = "lan_endpoint_v1"

	ClipAckReceived  = "received"
	ClipAckDiscarded = "discarded"
	ClipAckFailed    = "failed"

	RelayChunkAckRecorded  = "recorded"
	RelayChunkAckDuplicate = "duplicate"
	RelayChunkAckCompleted = "completed"
	RelayChunkAckDiscarded = "discarded"
	RelayChunkAckRejected  = "rejected"
	RelayChunkAckProgress  = "progress"
)

// Hello opens every connection, in both directions. H is the identity
// protocol's Hello (internal/identity); Name and Addr are what the sender
// reports about itself and are never evidence of identity.
type Hello struct {
	T       string   `json:"t"` // "hello"
	Version int      `json:"v"`
	H       []byte   `json:"h"`
	Name    string   `json:"name,omitempty"`
	Addr    string   `json:"addr,omitempty"` // the sender's own address, so the peer can dial back (a secret)
	Caps    []string `json:"caps,omitempty"` // optional negotiated wire v1 capabilities (e.g. "clip_ack")
}

// Proof follows the hellos: the sender's signature over the handshake
// transcript. Pair, when present, proves that the dialer holds the one-time
// token of a pairing ticket; it grants no trust by itself.
type Proof struct {
	T    string `json:"t"` // "proof"
	Sig  []byte `json:"sig"`
	Pair []byte `json:"pair,omitempty"`
}

// Verdict follows the proofs: whether the sender accepts the other device. A
// session exists only when both devices accept.
type Verdict struct {
	T  string `json:"t"` // "verdict"
	OK bool   `json:"ok"`
}

// Ping is an application-level liveness and RTT probe on an authenticated session.
type Ping struct {
	T  string `json:"t"` // "ping"
	ID string `json:"id"`
}

// Pong answers a Ping with the same ID.
type Pong struct {
	T  string `json:"t"` // "pong"
	ID string `json:"id"`
}

// ClipAck reports the receiver's Engine receive outcome for one Clip ID on a
// session where both peers negotiated CapClipAck. Reason is a finite code;
// filenames and error text are never included.
type ClipAck struct {
	T      string `json:"t"`      // "clip_ack"
	ID     string `json:"id"`     // wire.Clip.ID
	Status string `json:"status"` // "received", "discarded", or "failed"
	Reason string `json:"reason,omitempty"`
}

// DeviceInfo reports the sender's device category, OS, and optional baseline
// sync compatibility on an authenticated session where both peers negotiated
// CapDeviceInfo.
type DeviceInfo struct {
	T                 string `json:"t"` // "device_info"
	Kind              string `json:"kind"`
	OS                string `json:"os"`
	SyncCompatVersion uint32 `json:"sync_compat_version,omitempty"`
}

// RelayProfile advertises this device's E2EE HTTP relay mailbox and a
// peer-specific revocable delivery token on an authenticated session where
// both peers negotiated CapRelayProfile (0036). MailboxID and DeliveryToken
// are secrets and must never be logged.
type RelayProfile struct {
	T             string `json:"t"` // "relay_profile"
	V             int    `json:"v"` // 1
	RelayOrigin   string `json:"relay_origin"`
	MailboxID     string `json:"mailbox_id"`
	DeliveryToken string `json:"delivery_token"`
	MaxBytes      int64  `json:"max_bytes,omitempty"`
	Epoch         uint64 `json:"epoch"`
	Signature     string `json:"signature,omitempty"`
}

// RelayWithdrawal clears the authenticated sender's previously advertised route.
type RelayWithdrawal struct {
	T string `json:"t"`
	V int    `json:"v"`
}

// RelayHandoffOffer proposes settling an in-flight multi-chunk relay transfer
// onto an authenticated P2P session where both peers negotiated CapRelayHandoff (0036).
type RelayHandoffOffer struct {
	T                   string          `json:"t"` // "relay_handoff_offer"
	V                   int             `json:"v"` // 1
	TransferID          string          `json:"transfer_id"`
	Envelope            json.RawMessage `json:"envelope"`
	RelayUploadedBitmap string          `json:"relay_uploaded_bitmap"`
}

// RelayHandoffAck answers a RelayHandoffOffer with the chunks the receiver
// already verified/stored and the chunks it wants pushed over P2P.
type RelayHandoffAck struct {
	T             string `json:"t"` // "relay_handoff_ack"
	V             int    `json:"v"` // 1
	TransferID    string `json:"transfer_id"`
	Accept        bool   `json:"accept"`
	Reason        string `json:"reason,omitempty"`
	HaveBitmap    string `json:"have_bitmap,omitempty"`
	WantP2PBitmap string `json:"want_p2p_bitmap,omitempty"`
}

// RelayChunkData announces one encrypted relay chunk pushed over P2P; it is
// immediately followed on the stream by exactly Size ciphertext bytes.
type RelayChunkData struct {
	T          string `json:"t"` // "relay_chunk_data"
	V          int    `json:"v"` // 1
	TransferID string `json:"transfer_id"`
	Index      int    `json:"index"`
	Size       int64  `json:"size"`
}

// RelayChunkAck reports processing results on sessions with CapRelayHandoff
// and CapRelayChunkAck. CapRelayChunkProgress also permits partial body reads.
type RelayChunkAck struct {
	T             string `json:"t"` // "relay_chunk_ack"
	V             int    `json:"v"` // 1
	TransferID    string `json:"transfer_id"`
	Index         int    `json:"index"`
	Status        string `json:"status"`
	HaveBitmap    string `json:"have_bitmap,omitempty"`
	BytesReceived int64  `json:"bytes_received,omitempty"` // partial ciphertext offset for "progress"
}

// PartMeta announces one blob that follows a Clip message.
type PartMeta struct {
	Kind       string `json:"kind"` // "fmt", "file", or "image"
	Name       string `json:"name"` // format (MIME) or file name
	Size       int64  `json:"size"` // bytes after transport decoding
	PackedSize int64  `json:"zstd_bytes,omitempty"`
}

func (p PartMeta) BodySize() int64 {
	if p.PackedSize > 0 {
		return p.PackedSize
	}
	return p.Size
}

// Clip announces a clipboard change made on Origin.
type Clip struct {
	SendSeq            uint64                 `json:"send_seq,omitempty"`
	SendIntent         string                 `json:"send_intent,omitempty"`
	ReconnectCandidate string                 `json:"reconnect_candidate,omitempty"`
	Hedged             bool                   `json:"hedged,omitempty"`
	Framed             bool                   `json:"framed,omitempty"`
	SourceApplication  *sourceapp.Application `json:"source_application,omitempty"`
	TraceParent        string                 `json:"traceparent,omitempty"`
	T                  string                 `json:"t"` // "clip"
	ID                 string                 `json:"id"`
	Origin             string                 `json:"origin"`
	TS                 int64                  `json:"ts"` // unix milliseconds on the origin
	Hash               string                 `json:"hash"`
	Parts              []PartMeta             `json:"parts"`
}

const (
	SendIntentAutomatic = "automatic"
	SendIntentExplicit  = "explicit"
)

// SanitizeTraceParent returns s if it is a valid W3C Trace Context v00
// traceparent with non-zero trace and span IDs, or empty otherwise.
// Malformed values from peers are silently dropped so sync never breaks.
func SanitizeTraceParent(s string) string {
	if len(s) != 55 || s[0] != '0' || s[1] != '0' || s[2] != '-' || s[35] != '-' || s[52] != '-' {
		return ""
	}
	isLowerHex := func(part string) (nonZero bool, ok bool) {
		for i := 0; i < len(part); i++ {
			c := part[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false, false
			}
			if c != '0' {
				nonZero = true
			}
		}
		return nonZero, true
	}
	traceNonZero, ok := isLowerHex(s[3:35])
	if !ok || !traceNonZero {
		return ""
	}
	spanNonZero, ok := isLowerHex(s[36:52])
	if !ok || !spanNonZero {
		return ""
	}
	if _, ok := isLowerHex(s[53:55]); !ok {
		return ""
	}
	return s
}

// Conn wraps a stream with message framing. Reads and writes may happen
// concurrently with each other, but not two writes or two reads.
type Conn struct {
	r *bufio.Reader
	w io.Writer
}

func NewConn(rw io.ReadWriter) *Conn { return &Conn{r: bufio.NewReader(rw), w: rw} }

func (c *Conn) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > MaxControl {
		return errors.New("wire: control message too large")
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	_, err = c.w.Write(append(hdr[:], b...))
	return err
}

// ReadRaw returns the next control message and its type. If only the type
// cannot be decoded, it returns the fully read payload with the decoding error.
func (c *Conn) ReadRaw() (typ string, raw []byte, err error) {
	return c.readRaw(MaxControl)
}

// ReadLANControl applies the smaller file control bound before allocating.
func (c *Conn) ReadLANControl() (typ string, raw []byte, err error) {
	return c.readRaw(MaxLANControl)
}

func (c *Conn) readRaw(limit uint32) (typ string, raw []byte, err error) {
	var hdr [4]byte
	if _, err = io.ReadFull(c.r, hdr[:]); err != nil {
		return "", nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > limit {
		return "", nil, fmt.Errorf("wire: control message of %d bytes", n)
	}
	raw = make([]byte, n)
	if _, err = io.ReadFull(c.r, raw); err != nil {
		return "", nil, err
	}
	var t struct {
		T string `json:"t"`
	}
	if err = json.Unmarshal(raw, &t); err != nil {
		return "", raw, err
	}
	return t.T, raw, nil
}

// NewID returns a random hex id.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// OutPart is one blob of a clip sent from a stream.
type OutPart struct {
	Kind       string
	Name       string
	Size       int64
	PackedSize int64
	R          io.Reader // yields exactly the encoded body size
}

// SendStream writes a Clip message followed by the bytes of parts. hash must
// be what the receiver computes from the received content (see clip.Snapshot
// .Hash). A short reader is an error; the stream is then out of step and the
// connection must be dropped.
func (c *Conn) SendStream(id, origin string, ts int64, hash string, parts []OutPart) error {
	return c.SendStreamObserved(id, origin, ts, hash, parts, nil)
}

// SendStreamObserved uses the same framing and records body writes, including
// partial writes on failure. Observation never changes stream behavior.
func (c *Conn) SendStreamObserved(id, origin string, ts int64, hash string, parts []OutPart, obs *BodyObservation) error {
	return c.SendApplicationStream(id, origin, ts, hash, parts, nil, obs)
}

// SendApplicationStream preserves provenance without changing body framing or hashes.
func (c *Conn) SendApplicationStream(id, origin string, ts int64, hash string, parts []OutPart, app *sourceapp.Application, obs *BodyObservation) error {
	return c.SendClipStream(id, origin, ts, hash, parts, app, "", obs)
}

// SendClipStream preserves provenance and optional W3C traceparent without
// changing body framing, hashes or wire version.
func (c *Conn) SendClipStream(id, origin string, ts int64, hash string, parts []OutPart, app *sourceapp.Application, traceParent string, obs *BodyObservation) error {
	m := Clip{SourceApplication: app.Clone(), TraceParent: SanitizeTraceParent(traceParent), T: "clip", ID: id, Origin: origin, TS: ts, Hash: hash}
	return c.SendClip(m, parts, obs)
}

func (c *Conn) SendClip(m Clip, parts []OutPart, obs *BodyObservation) error {
	for _, p := range parts {
		m.Parts = append(m.Parts, PartMeta{Kind: p.Kind, Name: p.Name, Size: p.Size, PackedSize: p.PackedSize})
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if err := c.WriteJSON(m); err != nil {
		return err
	}
	var dst = c.w
	if obs != nil {
		dst = payloadWriter{w: c.w, o: obs}
	}
	for i, p := range parts {
		if obs != nil {
			obs.PartIndex = i
		}
		if _, err := io.CopyN(dst, p.R, m.Parts[i].BodySize()); err != nil {
			return err
		}
	}
	return nil
}

// SendRelayChunk writes a RelayChunkData control frame immediately followed by
// the raw ciphertext bytes of chunk index.
func (c *Conn) SendRelayChunk(transferID string, index int, ct []byte) error {
	if transferID == "" || index < 0 || index >= MaxParts || len(ct) == 0 || len(ct) > MaxRelayChunkBytes {
		return errors.New("wire: invalid relay chunk frame")
	}
	if err := c.WriteJSON(RelayChunkData{
		T:          "relay_chunk_data",
		V:          1,
		TransferID: transferID,
		Index:      index,
		Size:       int64(len(ct)),
	}); err != nil {
		return err
	}
	_, err := c.w.Write(ct)
	return err
}

// Validate checks a Clip message against the size limits before any blob is read.
func (m *Clip) Validate() error {
	if m.SendIntent != "" && m.SendIntent != SendIntentAutomatic && m.SendIntent != SendIntentExplicit {
		return errors.New("wire: invalid send intent")
	}
	if m.ReconnectCandidate != "" && (m.SendSeq == 0 || m.SendIntent != SendIntentAutomatic || !validCatchupCandidateID(m.ReconnectCandidate)) {
		return errors.New("wire: invalid reconnect catch-up header")
	}
	if m.SourceApplication.Validate() != nil {
		return errors.New("wire: invalid source application metadata")
	}
	if len(m.Parts) > MaxParts {
		return errors.New("wire: too many parts")
	}
	var total int64
	for _, p := range m.Parts {
		if p.Size < 0 {
			return errors.New("wire: negative part size")
		}
		if p.PackedSize != 0 && (p.Kind != "image" || p.Name != clip.TIFF || p.PackedSize < 0 || p.PackedSize > p.Size+maxPackedImageOverhead) {
			return errors.New("wire: invalid packed image size")
		}
		switch p.Kind {
		case "fmt":
			if clip.IsOriginalImage(p.Name) {
				return errors.New("wire: original image requires the image part kind")
			}
			if p.Size > MaxPartBytes {
				return fmt.Errorf("wire: %s is %d bytes, over the limit", p.Name, p.Size)
			}
		case "file":
			if p.Size > MaxFileBytes {
				return fmt.Errorf("wire: file %s is %d bytes, over the limit", p.Name, p.Size)
			}
		case "image":
			if !clip.IsOriginalImage(p.Name) || p.Size <= 0 || p.Size > clip.MaxOriginalImageBytes {
				return errors.New("wire: invalid original image")
			}
		default:
			return fmt.Errorf("wire: unknown part kind %q", p.Kind)
		}
		total += p.Size
	}
	if total > MaxTotal {
		return errors.New("wire: clipboard message too large")
	}
	return nil
}

// Limits are the size limits a device applies to the clips it sends and
// receives. They may be tighter than the protocol's hard caps above.
type Limits struct {
	File  int64 // one file
	Total int64 // whole clipboard message
}

// HardLimits are the protocol's caps.
var HardLimits = Limits{File: MaxFileBytes, Total: MaxTotal}

// Fits reports whether m is within l. m must have passed Validate.
func (m *Clip) Fits(l Limits) error {
	var total int64
	for _, p := range m.Parts {
		if p.Kind == "file" && p.Size > l.File {
			return fmt.Errorf("file %s is %d bytes, over the configured limit", p.Name, p.Size)
		}
		total += p.Size
	}
	if total > l.Total {
		return errors.New("clipboard is over the configured size limit")
	}
	return nil
}

// Body returns a reader for the next n bytes of the stream, the body of one
// part announced by a Clip. The caller must consume all n bytes (or drop the
// connection) before reading the next control message.
func (c *Conn) Body(n int64) io.Reader { return io.LimitReader(c.r, n) }

// Discard reads and drops the blobs announced by m, keeping the stream in
// sync when the clip is not wanted. m must have passed Validate.
func (c *Conn) Discard(m *Clip) error {
	if m.Framed {
		return NewFramedClipReader(c, len(m.Parts)).DiscardRemaining()
	}
	var total int64
	for _, p := range m.Parts {
		total += p.BodySize()
	}
	_, err := io.CopyN(io.Discard, c.r, total)
	return err
}

// ReceiveClip reads the blobs announced by m. Files are written into a new
// directory below inbox, which the caller owns and removes when done.
// On error the stream is no longer usable.
func (c *Conn) ReceiveClip(m *Clip, inbox string) (clip.Snapshot, string, error) {
	return ReadClipBody(c.r, m, inbox)
}

// ReadClipBody stages an admitted clip body from a stream or a decrypted Relay
// payload. The caller owns the returned directory.
func ReadClipBody(r io.Reader, m *Clip, inbox string) (s clip.Snapshot, dir string, err error) {
	s.SourceApplication = m.SourceApplication.Clone()
	if err = m.Validate(); err != nil {
		return
	}
	defer func() {
		if err != nil && dir != "" {
			_ = os.RemoveAll(dir)
			dir = ""
		}
	}()
	for _, p := range m.Parts {
		if p.Kind == "fmt" {
			buf := make([]byte, p.Size)
			if _, err = io.ReadFull(r, buf); err != nil {
				return
			}
			s.Parts = append(s.Parts, clip.Part{Format: p.Name, Data: buf})
			continue
		}
		if dir == "" {
			if err = os.MkdirAll(inbox, 0o700); err != nil {
				return
			}
			if dir, err = os.MkdirTemp(inbox, "clip-"); err != nil {
				return
			}
		}
		switch p.Kind {
		case "image":
			var part clip.Part
			part, err = ReadOriginalImage(dir, p, r)
			if err != nil {
				return
			}
			s.Parts = append(s.Parts, part)
		case "file":
			name := SafeName(p.Name)
			// Each file gets its own directory so equal names cannot collide
			// and the original name is kept for the receiving application.
			sub, merr := os.MkdirTemp(dir, "f-")
			if merr != nil {
				err = merr
				return
			}
			path := filepath.Join(sub, name)
			if err = writeN(path, r, p.Size); err != nil {
				return
			}
			s.Files = append(s.Files, clip.File{Name: name, Path: path, Size: p.Size})
		}
	}
	return
}

func writeN(path string, r io.Reader, n int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.CopyN(f, r, n); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// SafeName reduces a peer-supplied file name to a plain base name, so a
// hostile peer cannot write outside the inbox.
func SafeName(name string) string {
	name = strings.NewReplacer("\\", "/", "\x00", "").Replace(name)
	name = filepath.Base(filepath.FromSlash(name))
	if name == "." || name == ".." || name == string(filepath.Separator) || name == "" {
		return "file"
	}
	return name
}
