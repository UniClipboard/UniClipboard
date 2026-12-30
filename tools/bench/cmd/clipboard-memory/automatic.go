//go:build unic_e2e && (darwin || windows || linux)

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
)

// Only fixture indices and acknowledgments cross the driver pipes. Neither
// clipboard driver has access to a service socket.
func automatic() error {
	board, env, cleanup, err := driverBoard()
	if err != nil {
		return err
	}
	defer cleanup()
	out := json.NewEncoder(os.Stdout)
	if err := out.Encode(env); err != nil {
		return err
	}
	in := json.NewDecoder(os.Stdin)
	last := board.ClipboardGeneration()
	for {
		var index int
		if err := in.Decode(&index); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		data, sum, err := fixture.DeterministicImagePNG(absIndex(index), fixture.UnicdImageWidth, fixture.UnicdImageHeight)
		if err != nil {
			return err
		}
		if index > 0 {
			err = copyPNG(board, data)
		} else {
			last, err = awaitImage(board, last, sum)
		}
		if err != nil {
			return err
		}
		if err := out.Encode(index); err != nil {
			return err
		}
	}
}

func absIndex(n int) int {
	if n < 0 {
		return -n - 1
	}
	return n - 1
}

func awaitImage(board *nativeboard.Board, last string, want [32]byte) (string, error) {
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if id := board.ClipboardGeneration(); id == "" || id != last {
			snap, err := board.Read()
			if err == nil {
				for _, part := range snap.Parts {
					if part.Format == clip.PNG && sha256.Sum256(part.Data) == want {
						return board.ClipboardGeneration(), nil
					}
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "", errors.New("peer clipboard did not receive expected image")
}
