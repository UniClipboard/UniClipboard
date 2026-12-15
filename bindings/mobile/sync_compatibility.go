package mobile

import (
	"encoding/binary"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// The candidate verifier reads this record in the packaged native library.
// Keep the marker and the four big-endian version bytes together.
var syncCompatibilityRecord = [...]byte{
	'U', 'N', 'I', 'C', 'S', 'C', 'V', '1',
	byte(engineapi.SyncCompatibilityVersion >> 24),
	byte((engineapi.SyncCompatibilityVersion >> 16) & 0xff),
	byte((engineapi.SyncCompatibilityVersion >> 8) & 0xff),
	byte(engineapi.SyncCompatibilityVersion & 0xff),
}

// SyncCompatibilityVersion returns the compatibility version built into this binding.
func SyncCompatibilityVersion() int64 {
	return int64(binary.BigEndian.Uint32(syncCompatibilityRecord[8:]))
}
