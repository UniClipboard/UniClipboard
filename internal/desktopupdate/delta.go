package desktopupdate

import (
	"bufio"
	"compress/flate"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"io"
	"path"
	"strings"
)

type deltaIdentity struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Only project the verified match into mygo. Never relay a deltas array
// supplied by the channel or by local IPC.
type deltaOffer struct {
	From       string `json:"from"`
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	Signature  string `json:"signature"`
	Signature2 string `json:"signature2"`
}

func (s downloadSources) offers() []deltaOffer {
	d := s.delta
	if d == nil || d.Identity.Path == "" {
		return nil
	}
	return []deltaOffer{{From: d.From, URL: d.DownloadURL, Size: d.Size, Signature: d.Signature, Signature2: d.Signature2}}
}

// Match the bounded, case-sensitive index read by mygo delta 1. mygo checks
// each reconstructed file against this index before replacing the application.
func (d signedDelta) verifyIndex(file io.Reader, version string) bool {
	const magic = "mygo delta 1\n"
	const limit = 16 << 20
	r := bufio.NewReader(file)
	header, err := r.Peek(len(magic))
	if err != nil || string(header) != magic {
		return false
	}
	if _, err = r.Discard(len(magic)); err != nil {
		return false
	}
	size, err := binary.ReadUvarint(r)
	if err != nil || size == 0 || size > limit {
		return false
	}
	z := flate.NewReader(io.LimitReader(r, int64(size)))
	defer func() { _ = z.Close() }()
	data, err := io.ReadAll(io.LimitReader(z, limit+1))
	if err != nil || len(data) > limit {
		return false
	}
	var index struct {
		From    string `json:"from"`
		Version string `json:"version"`
		Entries []struct {
			deltaIdentity `json:",inline"`
			Dir           bool   `json:"dir"`
			Link          string `json:"link"`
		} `json:"entries"`
	}
	if json.Unmarshal(data, &index) != nil || index.From != d.From || index.Version != version {
		return false
	}
	expected := "release-identity.json"
	if strings.HasPrefix(d.Platform, "darwin-") {
		expected = "Contents/Resources/" + expected
	}
	found := false
	for _, entry := range index.Entries {
		if !strings.EqualFold(path.Base(entry.Path), "release-identity.json") {
			continue
		}
		if found || entry.Dir || entry.Link != "" || entry.Path != expected || entry.Size <= 0 || entry.Size > 16384 || entry.deltaIdentity != d.Identity {
			return false
		}
		found = true
	}
	return found
}

// ErrDeltaIndex identifies a verified payload rejected before reconstruction.
var ErrDeltaIndex = fmt.Errorf("invalid delta index: %w", errArchiveVerification)

func verifiedDelta(body io.ReadCloser, err error, d *signedDelta, version string) (io.ReadCloser, error) {
	if err != nil {
		return nil, err
	}
	f, ok := body.(io.ReadSeeker)
	if ok && d.verifyIndex(f, version) {
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			return body, nil
		}
	}
	_ = body.Close()
	return nil, ErrDeltaIndex
}

// TransferSizes reports signed payload sizes for the installer's request.
// A zero patch size identifies the full archive. Never log the address.
func (s *Source) TransferSizes(address string) (patch, full int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.sources.delta; d != nil && d.DownloadURL == address {
		return d.Size, s.selected.Size
	}
	return 0, s.selected.Size
}

// TransferSizes uses the same authenticated selection for both download owners.
func (s *DaemonSource) TransferSizes(address string) (patch, full int64) {
	s.mu.Lock()
	direct := s.direct
	s.mu.Unlock()
	if direct == nil {
		return 0, 0
	}
	return direct.TransferSizes(address)
}
