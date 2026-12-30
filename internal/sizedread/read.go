// Package sizedread reads bounded, length-delimited bodies that must end at EOF.
package sizedread

import (
	"errors"
	"io"
	"math"
)

var ErrLength = errors.New("body length differs from declared size")

// Read checks the agreed limit before allocating. For large bodies, wait for
// a prefix before reserving the final buffer. Keep one byte for detecting
// excess input without growing the buffer or consuming the next frame.
func Read(r io.Reader, size, limit int64) ([]byte, error) {
	if size < 0 || size > limit || size >= math.MaxInt {
		return nil, ErrLength
	}
	want := int(size) + 1
	buf := make([]byte, min(want, 64<<10))
	n := 0
	for empty := 0; empty < 100; {
		count, err := r.Read(buf[n:])
		n += count
		if err != nil && err != io.EOF {
			return nil, err
		}
		if n == want {
			return nil, ErrLength
		}
		if err == io.EOF {
			if n != want-1 {
				return nil, ErrLength
			}
			return buf[:n:n], nil
		}
		if count == 0 {
			empty++
			continue
		}
		empty = 0
		if n == len(buf) {
			full := make([]byte, want)
			copy(full, buf)
			buf = full
		}
	}
	return nil, io.ErrNoProgress
}
