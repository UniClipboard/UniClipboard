package notifications

import _ "embed"

// ReceiveChime is the existing mono 48 kHz 16-bit PCM notification asset.
//
//go:embed receive-chime.wav
var ReceiveChime []byte
