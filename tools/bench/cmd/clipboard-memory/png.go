//go:build unic_e2e && (linux || darwin)

package main

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/draw"
	"image/png"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/nativeboard"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
)

func prepare() (captureFixture, error) {
	const w, h = 3840, 2160
	board, cleanup, err := privateBoard()
	if err != nil {
		return captureFixture{}, err
	}
	data, err := screenshot(w, h)
	if err == nil {
		err = board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}})
	}
	if err != nil {
		cleanup()
	}
	return captureFixture{board, w, h, sha256.Sum256(data), cleanup}, err
}

// Represent a screenshot with a photo on a plain background. Keep the
// compressed payload comparable to one image in the paired transfer.
func screenshot(w, h int) ([]byte, error) {
	data, _, err := fixture.DeterministicImagePNG(0, fixture.UnicdImageWidth, fixture.UnicdImageHeight)
	if err != nil {
		return nil, err
	}
	photo, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(img, photo.Bounds(), photo, image.Point{}, draw.Src)
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func copyPNG(board *nativeboard.Board, data []byte) error {
	return board.Write(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}})
}
