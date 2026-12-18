package lan

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/wire"
)

// Older clipboard peers close an unknown stream without closing the mux.
// Never put a transfer identifier, file metadata or credentials in the probe.
const (
	fileHello     = "lan_file_hello"
	fileChallenge = "lan_file_challenge"
	fileProof     = "lan_file_proof"
	fileVersion   = 1
	fileResume    = "lan_file_resume"
)

// A positive reply permits one new offer on this authenticated stream only.
type resumeReply struct {
	T  string `json:"t"`
	V  int    `json:"v"`
	ID string `json:"transfer_id"`
}

type capability struct {
	T     string `json:"t"`
	V     int    `json:"v"`
	Nonce []byte `json:"nonce,omitempty"`
	Proof []byte `json:"proof,omitempty"`
}

func (m *capability) decode(raw []byte, kind string, nonce, proof int) bool {
	return len(raw) <= wire.MaxLANControl && json.Unmarshal(raw, m) == nil &&
		m.T == kind && m.V == fileVersion && len(m.Nonce) == nonce && len(m.Proof) == proof
}

// The ordered nonces make this proof single-use, including on the same
// connection. Identity.Prove also binds the direction of this stream.
func (d *duplex) fileTranscript(initiator, responder []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("unic/lan/file-control/1\x00"))
	h.Write(d.proof.Transcript[:])
	h.Write(initiator)
	h.Write(responder)
	return [32]byte(h.Sum(nil))
}

func (c *Conn) beginFileProof(ctx context.Context) func() {
	c.owner.mu.Lock()
	c.clipFiles = true
	c.owner.mu.Unlock()
	deadline, _ := ctx.Deadline()
	_ = c.stream.SetReadDeadline(deadline)
	stop := context.AfterFunc(ctx, c.close)
	return func() {
		stop()
		_ = c.stream.SetReadDeadline(time.Time{})
	}
}

func (t *Transport) negotiate(ctx context.Context, d *duplex, c *Conn) Failure {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	defer c.beginFileProof(ctx)()
	var nonce [32]byte
	_, _ = rand.Read(nonce[:])
	if c.writeFrame(ctx, capability{T: fileHello, V: fileVersion, Nonce: nonce[:]}) != nil {
		return Unreachable
	}
	_, raw, err := c.stream.Wire.ReadLANControl()
	if err != nil {
		if ctx.Err() != nil || !c.Authorized() || d.mux.IsClosed() {
			return Unreachable
		}
		return Unsupported
	}
	var reply capability
	if !reply.decode(raw, fileChallenge, 32, ed25519.SignatureSize) {
		return Rejected
	}
	transcript := d.fileTranscript(nonce[:], reply.Nonce)
	if identity.VerifyProof(d.proof.Key, identity.RoleResponder, transcript, reply.Proof) != nil || !c.Authorized() {
		return Rejected
	}
	msg := capability{T: fileProof, V: fileVersion, Proof: t.local.Prove(identity.RoleInitiator, transcript)}
	if c.writeFrame(ctx, msg) != nil {
		return Unreachable
	}
	return ""
}

func (t *Transport) verifyFile(d *duplex, c *Conn, raw []byte) bool {
	var hello capability
	if !hello.decode(raw, fileHello, 32, 0) {
		return false
	}
	ctx, cancel := context.WithTimeout(c.ctx, controlTimeout)
	defer cancel()
	defer c.beginFileProof(ctx)()
	var nonce [32]byte
	_, _ = rand.Read(nonce[:])
	transcript := d.fileTranscript(hello.Nonce, nonce[:])
	msg := capability{T: fileChallenge, V: fileVersion, Nonce: nonce[:], Proof: t.local.Prove(identity.RoleResponder, transcript)}
	if c.writeFrame(ctx, msg) != nil {
		return false
	}
	_, raw, err := c.stream.Wire.ReadLANControl()
	var proof capability
	return err == nil && proof.decode(raw, fileProof, 0, ed25519.SignatureSize) &&
		identity.VerifyProof(d.proof.Key, identity.RoleInitiator, transcript, proof.Proof) == nil && c.Authorized()
}

// The owner of the new stream must release it and its session worker together.
func (t *Transport) openFile(ctx context.Context, peer string, grant Binding) (*Conn, func(), Failure) {
	primary := t.sessions.Current(peer, grant)
	if primary == nil {
		return nil, nil, Unreachable
	}
	c := primary.open(ctx)
	if c == nil {
		return nil, nil, Unreachable
	}
	release := func() {
		c.release()
		primary.rt.running.Done()
	}
	if failure := t.negotiate(ctx, primary.duplex, c); failure != "" {
		release()
		return nil, nil, failure
	}
	return c, release, ""
}
