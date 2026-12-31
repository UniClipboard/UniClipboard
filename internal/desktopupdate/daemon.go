package desktopupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"

	api "github.com/uniclipboard/unic/internal/localapi"
)

var ErrNoDelta = errors.New("no matching signed Desktop delta")
var ErrNoCandidate = errors.New("no pending Desktop update")

// DaemonSource retrieves verified release artifacts from the profile's unicd.
type DaemonSource struct {
	DownloadProxy  func() (string, error)
	Client         *api.Client
	CurrentVersion string
	Key            string
	Cached         bool
	// DirectTarget keeps archive retrieval in Desktop on Windows and Linux.
	DirectTarget string

	mu       sync.Mutex
	token    string
	artifact Artifact
	delta    *signedDelta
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
	var data selectionManifest
	if selection.Token == "" || json.Unmarshal(selection.Manifest, &data) != nil || data.URL == "" {
		return nil, errors.New("invalid daemon update selection")
	}
	artifact := Artifact{DownloadURL: data.URL, Size: data.Size, SHA256: data.SHA256, Signature: data.Signature}
	target := s.DirectTarget
	if target == "" {
		target = runtime.GOOS + "-" + runtime.GOARCH
	}
	artifact.Platform, artifact.Format, artifact.Updater = target, archiveFormat(target), true
	sources, err := data.Signed.sources(s.Key, data.Version, s.CurrentVersion, artifact)
	if err != nil {
		return nil, err
	}

	version, _, _ := strings.Cut(data.Version, "-build.")
	numbers, ok := ParseNumberedVersion(data.Version)
	if !ok || artifact.Size < 1 || artifact.Size > maxArchive || !allowedURL(artifact.DownloadURL) {
		return nil, errors.New("invalid direct update selection")
	}
	direct := &Source{DownloadProxy: s.DownloadProxy, CurrentVersion: s.CurrentVersion, Base: FeedBase, sources: sources, Target: target, Key: s.Key, selected: artifact, version: version, build: numbers[3]}
	// Reconstruct both file signatures from the authenticated selection.
	data.Signature2 = sources.signature2
	data.Deltas = sources.offers()
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.token = selection.Token
	s.artifact = artifact
	s.direct = direct
	s.delta = sources.delta
	s.mu.Unlock()
	return io.NopCloser(bytes.NewReader(encoded)), nil
}

// OpenDelta retrieves the same verified selection through either download owner.
func (s *DaemonSource) OpenDelta(ctx context.Context) (io.ReadCloser, error) {
	s.mu.Lock()
	token, d, direct := s.token, s.delta, s.direct
	s.mu.Unlock()
	if d == nil || token == "" || d.From != s.CurrentVersion {
		return nil, ErrNoDelta
	}
	if s.DirectTarget != "" {
		return direct.OpenDelta(ctx)
	}
	body, err := s.Client.OpenDesktopDelta(ctx, token, daemonProgress(ctx, d.Size))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return copyVerified(body, d.Artifact, s.Key)
}

func (s *DaemonSource) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	s.mu.Lock()
	token, artifact, direct, d := s.token, s.artifact, s.direct, s.delta
	s.mu.Unlock()
	if d != nil && address == d.DownloadURL {
		body, err := s.OpenDelta(ctx)
		return verifiedDelta(body, err, d, fmt.Sprintf("%s-build.%d", direct.version, direct.build))
	}
	if token == "" || artifact.DownloadURL != address {
		return nil, errors.New("update archive was not selected")
	}
	if s.DirectTarget != "" {
		return direct.Open(ctx, address)
	}
	body, err := s.Client.OpenDesktopUpdate(ctx, token, daemonProgress(ctx, artifact.Size))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	// Complete and verify the handoff before the installer retires unicd.
	return copyVerified(body, artifact, s.Key)
}

// OpenFallback is used only after a verified patch has been handed to mygo
// and preparation may have retired the tray-owned daemon. Keep the original
// signed selection and resolve fresh sources for the full object.
func (s *DaemonSource) OpenFallback(ctx context.Context, address string) (io.ReadCloser, error) {
	s.mu.Lock()
	direct := s.direct
	s.mu.Unlock()
	if direct == nil || address != direct.selected.DownloadURL {
		return nil, errManifest
	}
	return direct.Open(ctx, address)
}

func daemonProgress(ctx context.Context, total int64) func(int64) {
	report := progressObserver(ctx)
	if report == nil {
		return nil
	}
	return func(n int64) {
		if n <= total && ctx.Err() == nil {
			report(n, total)
		}
	}
}
