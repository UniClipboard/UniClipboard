// Package submission owns request identity, result retention and operation
// indexing. Request fingerprints never retain the original input.
package submission

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

// ValidExternalID rejects empty IDs and engine-reserved obs:/recv: prefixes.
func ValidExternalID(id string) bool {
	return id != "" && !strings.HasPrefix(id, "obs:") && !strings.HasPrefix(id, "recv:")
}

// Selection returns an owned canonical order. An omitted list and an empty
// selection have different meanings at the SDK boundary.
func Selection[T ~string](name string, ids []T) ([]T, *fault.Error) {
	if ids != nil && len(ids) == 0 {
		return nil, fault.New(api.CodeInvalidArgument, name+" must be omitted or non-empty")
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	for i := 1; i < len(sorted); i++ {
		if sorted[i-1] == sorted[i] {
			return nil, fault.New(api.CodeInvalidArgument, name+" has a repeated ID")
		}
	}
	return sorted, nil
}

// Frame variable-length fields so opaque IDs cannot be mistaken for flags,
// another selection or a delimiter inside a lease or history ID.
func field(buf []byte, value string) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(value)))
	return append(buf, value...)
}

func selection[T ~string](buf []byte, ids []T) []byte {
	if ids == nil {
		return append(buf, 0)
	}
	buf = binary.AppendUvarint(buf, uint64(len(ids))+1)
	for _, id := range ids {
		buf = field(buf, string(id))
	}
	return buf
}

func AutomaticText(text string) [sha256.Size]byte {
	return sha256.Sum256([]byte("automatic\x00" + text))
}

func Action(key, history string) [sha256.Size]byte {
	return sha256.Sum256(field(field([]byte("action"), key), history))
}

// Send fingerprints the original source and its normalized targets. Work
// cancellation and the caller's trace do not change request identity.
func Send[B, D ~string](source, origin string, backends []B, devices []D, localOnly, userInitiated, suppressCue bool) [sha256.Size]byte {
	key := field(field([]byte("send"), origin), source)
	key = selection(key, backends)
	key = selection(key, devices)
	for _, flag := range [...]bool{localOnly, userInitiated, suppressCue} {
		if flag {
			key = append(key, 1)
		} else {
			key = append(key, 0)
		}
	}
	return sha256.Sum256(key)
}
