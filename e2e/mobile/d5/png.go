package d5

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"time"
)

func PNG(sequence int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	rng := rand.NewPCG(123, uint64(sequence))
	for offset := 0; offset < len(img.Pix); offset += 4 {
		value := rng.Uint64()
		img.Pix[offset], img.Pix[offset+1], img.Pix[offset+2], img.Pix[offset+3] = byte(value), byte(value>>8), byte(value>>16), 255
	}
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	err := encoder.Encode(&buf, img)
	return buf.Bytes(), err
}

func Digest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type Pair struct {
	Sender   string
	Receiver string
}

type Delivery struct {
	CommitToReceipt time.Duration
	RelayBytes      *int64
	Target          string
	Status          string
	Receipt         string
	Route           string
	Path            string
}

type Entry struct {
	Origin string
	SHA256 string
}
