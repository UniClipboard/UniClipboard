package content

import (
	"io"
	"sync"
)

// DirectoryReaders lends staged files to a host for one storage call.
// Closing the scope revokes the opener and reclaims only outstanding readers.
type DirectoryReaders struct {
	mu   sync.Mutex
	open func(int) (io.ReadCloser, error)
	live map[*directoryReader]struct{}
}

func LendDirectory(open func(int) (io.ReadCloser, error)) *DirectoryReaders {
	return &DirectoryReaders{open: open, live: make(map[*directoryReader]struct{})}
}

func (s *DirectoryReaders) Open(i int) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		return nil, io.ErrClosedPipe
	}
	file, err := s.open(i)
	if err != nil {
		return nil, err
	}
	r := &directoryReader{ReadCloser: file, scope: s}
	s.live[r] = struct{}{}
	return r, nil
}

func (s *DirectoryReaders) Close() {
	s.mu.Lock()
	s.open = nil
	live := s.live
	s.live = nil
	s.mu.Unlock()
	for r := range live {
		_ = r.ReadCloser.Close()
	}
}

type directoryReader struct {
	io.ReadCloser
	scope *DirectoryReaders
}

func (r *directoryReader) Close() error {
	s := r.scope
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.live[r]; !ok {
		return nil
	}
	delete(s.live, r)
	return r.ReadCloser.Close()
}
