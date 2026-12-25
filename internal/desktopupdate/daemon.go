package desktopupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"

	api "github.com/uniclipboard/unic/internal/localapi"
)

var ErrNoCandidate = errors.New("no pending Desktop update")

// DaemonSource retrieves verified release artifacts from the profile's unicd.
type DaemonSource struct {
	Client         *api.Client
	CurrentVersion string
	Key            string
	Cached         bool
	// DirectTarget keeps archive retrieval in Desktop on Windows and Linux.
	DirectTarget string

	mu       sync.Mutex
	token    string
	artifact Artifact
	direct   *Source
}

func (s *DaemonSource) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	req := api.DesktopUpdateRequest{
		CurrentVersion: s.CurrentVersion, PublicKey: s.Key,
	}
	check := s.Client.CheckDesktopUpdate
	if s.Cached {
		check = s.Client.DesktopUpdateCandidate
	}
	selection, err := check(ctx, req)
	if err != nil {
		return nil, err
	}
	if s.Cached && selection.Token == "" {
		return nil, ErrNoCandidate
	}
	var data struct {
		Signed    signedManifest `json:"signedManifest"`
		Version   string         `json:"version"`
		URL       string         `json:"url"`
		Size      int64          `json:"size"`
		SHA256    string         `json:"sha256"`
		Signature string         `json:"signature"`
	}
	if selection.Token == "" || json.Unmarshal(selection.Manifest, &data) != nil || data.URL == "" {
		return nil, errors.New("invalid daemon update selection")
	}
	artifact := Artifact{DownloadURL: data.URL, Size: data.Size, SHA256: data.SHA256, Signature: data.Signature}
	target := s.DirectTarget
	if target == "" {
		target = runtime.GOOS + "-" + runtime.GOARCH
	}
	artifact.Platform, artifact.Format, artifact.Updater = target, archiveFormat(target), true
	sources, err := data.Signed.sources(s.Key, data.Version, artifact)
	if err != nil {
		return nil, err
	}
	var direct *Source
	if s.DirectTarget != "" {
		version, _, _ := strings.Cut(data.Version, "-build.")
		numbers, ok := ParseNumberedVersion(data.Version)
		if !ok || artifact.Size < 1 || artifact.Size > maxArchive || !allowedURL(artifact.DownloadURL) {
			return nil, errors.New("invalid direct update selection")
		}
		direct = &Source{CurrentVersion: s.CurrentVersion, Base: FeedBase, sources: sources, Target: s.DirectTarget, Key: s.Key, selected: artifact, version: version, build: numbers[3]}
	}
	s.mu.Lock()
	s.token = selection.Token
	s.artifact = artifact
	s.direct = direct
	s.mu.Unlock()
	return io.NopCloser(bytes.NewReader(selection.Manifest)), nil
}

func (s *DaemonSource) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	s.mu.Lock()
	token, artifact, direct := s.token, s.artifact, s.direct
	s.mu.Unlock()
	if token == "" || artifact.DownloadURL != address {
		return nil, errors.New("update archive was not selected")
	}
	if direct != nil {
		return direct.Open(ctx, address)
	}
	body, err := s.Client.OpenDesktopUpdate(ctx, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	// Complete and verify the handoff before the installer retires unicd.
	return copyVerified(body, artifact, s.Key)
}
