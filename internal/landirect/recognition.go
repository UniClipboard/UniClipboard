package landirect

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net"
)

const MaxRelationships = 64

// Relationship is a local, purpose-specific recognition snapshot. The secret
// never appears on the wire and is not an authorization to transfer content.
type Relationship struct {
	Public []byte
	Secret [32]byte
}

func RecognitionSecret(grant []byte) [32]byte {
	h := hmac.New(sha256.New, grant)
	h.Write([]byte("unic/lan/recognition/key/v2\x00"))
	return [32]byte(h.Sum(nil))
}

func (r Relationship) tag(role byte, i, b peerHello, exporter []byte) []byte {
	h := hmac.New(sha256.New, r.Secret[:])
	h.Write([]byte("unic/lan/recognition/v2\x00"))
	h.Write([]byte{role})
	h.Write(i[:])
	h.Write(b[:])
	h.Write(exporter)
	return h.Sum(nil)
}

// One fixed-size offer hides the number of grants. Random insertion prevents
// a known responder learning its position in the initiator's device list.
func recognize(c net.Conn, server bool, peers []Relationship, own, other peerHello, exporter []byte) (Relationship, error) {
	var offer [MaxRelationships * sha256.Size]byte
	if server {
		if _, err := io.ReadFull(c, offer[:]); err != nil {
			return Relationship{}, ErrUnreachable
		}
		match, err := matchTags(peers, 'I', other, own, exporter, offer[:])
		if err != nil {
			return Relationship{}, err
		}
		if _, err = c.Write(match.tag('R', other, own, exporter)); err != nil {
			return Relationship{}, ErrUnreachable
		}
		return match, nil
	}
	rand.Read(offer[:])
	var used [MaxRelationships]bool
	for _, peer := range peers {
		var pick [1]byte
		rand.Read(pick[:])
		index := int(pick[0]) % MaxRelationships
		for used[index] {
			index = (index + 1) % MaxRelationships
		}
		used[index] = true
		copy(offer[index*sha256.Size:], peer.tag('I', own, other, exporter))
	}
	if _, err := c.Write(offer[:]); err != nil {
		return Relationship{}, ErrUnreachable
	}
	var answer [sha256.Size]byte
	if _, err := io.ReadFull(c, answer[:]); err != nil {
		return Relationship{}, ErrUnreachable
	}
	return matchTags(peers, 'R', own, other, exporter, answer[:])
}

func matchTags(peers []Relationship, role byte, i, r peerHello, exporter, tags []byte) (Relationship, error) {
	var match Relationship
	count := 0
	for _, peer := range peers {
		expected := peer.tag(role, i, r, exporter)
		for off := 0; off < len(tags); off += sha256.Size {
			if hmac.Equal(expected, tags[off:off+sha256.Size]) {
				match = peer
				count++
			}
		}
	}
	if count != 1 {
		return Relationship{}, ErrUnreachable
	}
	return match, nil
}

// MatchesGrant prevents a replaced grant from inheriting recognition.
func (c *PeerConn) MatchesGrant(grant []byte) bool {
	if c.recognized == nil {
		return true
	}
	current := RecognitionSecret(grant)
	return hmac.Equal(current[:], c.recognized[:])
}
