package sizedread

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"
	"testing/iotest"
)

func TestRead(t *testing.T) {
	for _, n := range []int{0, 1, 65535, 65536, 65537, 131072} {
		data := bytes.Repeat([]byte{0xab}, n)
		got, err := Read(iotest.DataErrReader(iotest.HalfReader(bytes.NewReader(data))), int64(n), int64(n))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("size %d, got %d bytes, error %v", n, len(got), err)
		}
	}
}

func TestReadRejectsInvalidLength(t *testing.T) {
	for _, n := range []int64{-1, 5, math.MaxInt64} {
		if _, err := Read(nil, n, 4); !errors.Is(err, ErrLength) {
			t.Fatalf("size %d, error %v", n, err)
		}
	}
	r := bytes.NewReader([]byte("12345"))
	if _, err := Read(r, 2, 5); !errors.Is(err, ErrLength) || r.Len() != 2 {
		t.Fatal("excess data must stop after one extra byte")
	}
	if _, err := Read(r, 3, 5); !errors.Is(err, ErrLength) {
		t.Fatal("accepted truncated body")
	}
}

func TestReadPreservesTerminalError(t *testing.T) {
	r := io.MultiReader(bytes.NewReader([]byte("12")), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := Read(r, 2, 2); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost terminal error: %v", err)
	}
}
