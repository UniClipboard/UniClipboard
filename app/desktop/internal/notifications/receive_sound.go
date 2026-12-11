package notifications

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/audio"
)

//go:embed receive-chime.wav
var receiveChimeWAV []byte

var receiveChime = sync.OnceValues(func() (*audio.Sound, error) {
	return audio.DecodeSound(receiveChimeWAV)
})

// PlayReceiveChime starts the bundled chime without blocking the event stream.
func PlayReceiveChime() {
	if sound, err := receiveChime(); err == nil {
		sound.Play()
	}
}
