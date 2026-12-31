package clipboardintegration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

type partReaderEngine struct {
	Engine
	reader io.Reader
}

func (e partReaderEngine) ReadContent(context.Context, engineapi.LeaseID, engineapi.PartID) (io.ReadCloser, error) {
	return io.NopCloser(e.reader), nil
}

func TestReadPNGPartSizeHint(t *testing.T) {
	data := strings.Repeat("png", 8192)
	for _, size := range []int64{0, 8192, int64(len(data)), 32768, 1 << 40} {
		part := engineapi.PartDescriptor{MIME: clip.PNG, Size: size}
		e := partReaderEngine{reader: strings.NewReader(data)}
		got, err := readPart(t.Context(), e, "lease", part)
		if err != nil || string(got) != data {
			t.Fatalf("size hint %d: read %d bytes, err %v", size, len(got), err)
		}
	}
	e := partReaderEngine{reader: io.MultiReader(strings.NewReader(data), iotest.ErrReader(io.ErrUnexpectedEOF))}
	part := engineapi.PartDescriptor{MIME: clip.PNG, Size: int64(len(data))}
	if _, err := readPart(t.Context(), e, "lease", part); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost trailing error: %v", err)
	}
}

// BenchmarkReadPNGPart measures encoded bytes only. The native automatic
// clipboard workload covers decoding, publication and readback.
func BenchmarkReadPNGPart(b *testing.B) {
	data := bytes.Repeat([]byte{0x5c}, 7_082_626)
	for _, tc := range []struct {
		name string
		size int64
	}{{"unknown", 0}, {"exact", int64(len(data))}} {
		b.Run(tc.name, func(b *testing.B) {
			p := engineapi.PartDescriptor{MIME: clip.PNG, Size: tc.size}
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				e := partReaderEngine{reader: bytes.NewReader(data)}
				got, err := readPart(b.Context(), e, "lease", p)
				if err != nil || !bytes.Equal(got, data) {
					b.Fatalf("PNG read failed or bytes differed: %v", err)
				}
			}
		})
	}
}
