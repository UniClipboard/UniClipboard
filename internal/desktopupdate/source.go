// Package desktopupdate checks numbered release feeds and verifies update archives.
package desktopupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/downloadproxy"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const FeedBase = "https://release.uniclipboard.app"

const maxArchive = 512 << 20

type Artifact struct {
	Platform    string `json:"platform"`
	Format      string `json:"format"`
	DownloadURL string `json:"downloadUrl"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Signature   string `json:"signature"`
	Updater     bool   `json:"updater"`
}

// ParseNumberedVersion parses the Desktop artifact identity in update manifests.
func ParseNumberedVersion(raw string) (numbers [4]int, ok bool) {
	version, build, ok := strings.Cut(raw, "-build.")
	parts := strings.Split(version, ".")
	if !ok || len(parts) != 3 {
		return numbers, false
	}
	for i, part := range append(parts, build) {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 || strconv.Itoa(number) != part {
			return numbers, false
		}
		numbers[i] = number
	}
	return numbers, numbers[3] > 0 && numbers[3] <= 999999999
}

type Source struct {
	// DownloadProxy reads the local preference at check and download boundaries.
	DownloadProxy func() (string, error)

	Base, Target, Key string
	CurrentVersion    string
	Channel           func() string
	Language          func() string
	mu                sync.Mutex
	selected          Artifact
	sources           downloadSources
	version           string
	build             int
}

func allowedURL(value string) bool {
	u, e := url.Parse(value)
	if e != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if u.Scheme == "http" {
		return host == "127.0.0.1" || host == "::1"
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return u.Scheme == "https" && ip.Unmap().IsGlobalUnicast() && !ip.Unmap().IsPrivate()
	}
	return u.Scheme == "https" && host != "localhost" && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local")
}

var errUnsafeUpdateRedirect = errors.New("unsafe update redirect")

func checkUpdateRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || (len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https") || !allowedURL(req.URL.String()) {
		return errUnsafeUpdateRedirect
	}
	return nil
}

// Each operation owns one route through redirects, parallel probes and retries.
func (s *Source) client() (*http.Client, func(), error) {
	var value string
	if s.DownloadProxy != nil {
		var err error
		value, err = s.DownloadProxy()
		if err != nil {
			return nil, nil, errors.New("cannot read download settings")
		}
	}
	tr, closeIdle, err := downloadproxy.OpenUpdate(value)
	if err != nil {
		return nil, nil, err
	}
	return &http.Client{Transport: tr, CheckRedirect: checkUpdateRedirect}, closeIdle, nil
}

func get(ctx context.Context, client *http.Client, address string) (io.ReadCloser, error) {
	if !allowedURL(address) {
		return nil, errors.New("update URL must use HTTPS")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	c := *client
	c.Timeout = 2 * time.Minute
	r, e := c.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(e, errUnsafeUpdateRedirect) {
			return nil, errUnsafeUpdateRedirect
		}
		return nil, errors.New("update metadata request failed")
	}
	if r.StatusCode != http.StatusOK {
		_ = r.Body.Close()
		return nil, fmt.Errorf("update HTTP status %d", r.StatusCode)
	}
	return r.Body, nil
}

func (s *Source) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	channel := "stable"
	if s.Channel != nil {
		channel = s.Channel()
	}
	if channel != "stable" && channel != "alpha" {
		return nil, errors.New("invalid update channel")
	}
	address := strings.TrimRight(s.Base, "/") + "/v1/desktop/" + channel + ".json"
	if s.CurrentVersion != "" {
		address += "?from=" + url.QueryEscape(s.CurrentVersion)
	}
	client, closeIdle, err := s.client()
	if err != nil {
		return nil, err
	}
	defer closeIdle()
	body, e := get(ctx, client, address)
	if e != nil {
		return nil, e
	}
	defer func() { _ = body.Close() }()
	data, e := io.ReadAll(io.LimitReader(body, (1<<20)+1))
	if e != nil || len(data) > 1<<20 {
		return nil, errors.New("update response exceeds limit")
	}
	var feed struct {
		Product, Version, BuildNumber, Notes string
		Artifacts                            []Artifact
	}
	if e = json.Unmarshal(data, &feed); e != nil {
		return nil, e
	}
	version := feed.Version + "-build." + feed.BuildNumber
	numbers, valid := ParseNumberedVersion(version)
	if !valid || feed.Product != "desktop" {
		return nil, errors.New("invalid update identity")
	}
	var selected Artifact
	count := 0
	for _, a := range feed.Artifacts {
		if a.Platform == s.Target && a.Updater {
			selected = a
			count++
		}
	}
	sha, e := hex.DecodeString(selected.SHA256)
	if count != 1 || selected.Format != archiveFormat(s.Target) || selected.Size <= 0 || selected.Size > maxArchive || e != nil || len(sha) != 32 || !allowedURL(selected.DownloadURL) {
		return nil, errors.New("update target or format is unavailable")
	}
	path := fmt.Sprintf("%s/artifacts/desktop/%s/build.%d/desktop-update-v1.json?source=origin", strings.TrimRight(s.Base, "/"), feed.Version, numbers[3])
	signed, err := readSigned(ctx, client, path, 96<<10)
	if err != nil {
		return nil, err
	}
	sources, err := signed.sources(s.Key, version, s.CurrentVersion, selected)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.sources = sources
	s.selected = selected
	s.version = feed.Version
	s.build = numbers[3]
	s.mu.Unlock()
	language := "en"
	if s.Language != nil {
		language = s.Language()
	}
	m := selectionManifest{Deltas: sources.offers(), Signed: signed, Version: version, Notes: localizedNotes(feed.Notes, language),
		URL: selected.DownloadURL, Size: selected.Size, Signature: selected.Signature, Signature2: sources.signature2, SHA256: selected.SHA256}
	encoded, e := json.Marshal(m)
	if e != nil {
		return nil, e
	}
	return io.NopCloser(strings.NewReader(string(encoded))), nil
}

func localizedNotes(notes, language string) string {
	english, chinese, _ := strings.Cut(notes, "<!-- zh -->")
	primary, _, _ := strings.Cut(language, "-")
	if strings.EqualFold(primary, "zh") && strings.TrimSpace(chinese) != "" {
		return strings.TrimSpace(chinese)
	}
	return strings.TrimSpace(english)
}

type temporaryFile struct {
	*os.File
	dir string
}

func (f *temporaryFile) Close() error {
	e := f.File.Close()
	if remove := os.RemoveAll(f.dir); e == nil {
		e = remove
	}
	return e
}

// OpenDelta returns only the verified transport object. It cannot be installed
// as an archive. The installer must validate the reconstructed tree separately.
func (s *Source) OpenDelta(ctx context.Context) (io.ReadCloser, error) {
	return s.download(ctx, "", true)
}

// Open verifies the archive and its embedded identity before installation.
func (s *Source) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	s.mu.Lock()
	d, version, build := s.sources.delta, s.version, s.build
	s.mu.Unlock()
	if d != nil && address == d.DownloadURL {
		body, err := s.OpenDelta(ctx)
		return verifiedDelta(body, err, d, fmt.Sprintf("%s-build.%d", version, build))
	}
	return s.download(ctx, address, false)
}

func (s *Source) download(ctx context.Context, address string, delta bool) (io.ReadCloser, error) {
	s.mu.Lock()
	a, version, build, sources := s.selected, s.version, s.build, s.sources
	s.mu.Unlock()
	if delta {
		if sources.delta == nil || sources.delta.From != s.CurrentVersion {
			return nil, ErrNoDelta
		}
		a = sources.delta.Artifact
		sources.fallbacks = sources.delta.Fallbacks
	} else if address != a.DownloadURL || a.Size <= 0 {
		return nil, errors.New("update archive was not selected")
	}
	current, installed := ParseNumberedVersion(s.CurrentVersion)
	candidate, valid := ParseNumberedVersion(fmt.Sprintf("%s-build.%d", version, build))
	if !installed || !valid || slices.Compare(current[:], candidate[:]) >= 0 {
		return nil, errors.New("update must be newer than installed version")
	}
	client, closeIdle, err := s.client()
	if err != nil {
		return nil, err
	}
	defer closeIdle()
	file, e := stageVerified(a, s.Key, func(stage *archiveStage) error {
		stage.report = progressObserver(ctx)
		stage.progress()
		urls := sources.resolve(ctx, client, s.Base, version, build, a)
		return downloadArchive(ctx, client, stage, urls, a.SHA256)
	})
	if e != nil {
		return nil, e
	}
	if delta {
		return file, nil
	}
	ok := false
	defer func() {
		if !ok {
			_ = file.Close()
		}
	}()
	gz, e := gzip.NewReader(file)
	if e != nil {
		return nil, e
	}
	tarReader := tar.NewReader(io.LimitReader(gz, 2<<30))
	found := false
	for {
		header, readErr := tarReader.Next()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = gz.Close()
			return nil, readErr
		}
		if filepath.Base(header.Name) != "release-identity.json" {
			continue
		}
		if found || header.Typeflag != tar.TypeReg || header.Size > 16384 {
			_ = gz.Close()
			return nil, errors.New("invalid signed update identity")
		}
		var identity struct {
			Product, Version, Target string
			BuildNumber              int `json:"build_number"`
		}
		data, err := io.ReadAll(io.LimitReader(tarReader, 16385))
		if err != nil || json.Unmarshal(data, &identity) != nil || identity.Product != "desktop" || identity.Version != version || identity.BuildNumber != build || identity.Target != s.Target {
			_ = gz.Close()
			return nil, errors.New("signed update identity mismatch")
		}
		found = true
	}
	_ = gz.Close()
	if !found {
		return nil, errors.New("signed update lacks identity")
	}
	if _, e = file.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	ok = true
	return file, nil
}

var errArchiveVerification = errors.New("update archive verification failed")

// copyVerified stages the stream and verifies its size, digest and signature.
func copyVerified(body io.Reader, a Artifact, publicKey string) (*temporaryFile, error) {
	return stageVerified(a, publicKey, func(stage *archiveStage) error {
		if _, err := io.Copy(stage, io.LimitReader(body, a.Size+1)); err != nil {
			return errArchiveVerification
		}
		return nil
	})
}

type updateProgressKey struct{}

// WithProgress scopes an observer to one installation, including any
// replacement of a patch by the full archive. Counts exclude source probes.
func WithProgress(ctx context.Context, report func(received, total int64)) context.Context {
	return context.WithValue(ctx, updateProgressKey{}, report)
}

func progressObserver(ctx context.Context) func(int64, int64) {
	report, _ := ctx.Value(updateProgressKey{}).(func(int64, int64))
	return report
}

type archiveStage struct {
	report func(int64, int64)
	last   time.Time
	file   *temporaryFile
	digest hash.Hash
	size   int64
	limit  int64
}

// Report retained bytes, including a resumed prefix. Always publish a reset
// or completion, but avoid a UI dispatch for each network read.
func (s *archiveStage) progress() {
	if s.report == nil || (s.size != 0 && s.size != s.limit && time.Since(s.last) < 100*time.Millisecond) {
		return
	}
	if s.size == 0 {
		s.last = time.Time{}
	} else {
		s.last = time.Now()
	}
	s.report(s.size, s.limit)
}

func (s *archiveStage) Write(data []byte) (int, error) {
	if int64(len(data)) > s.limit-s.size {
		return 0, errArchiveVerification
	}
	n, err := s.file.Write(data)
	_, _ = s.digest.Write(data[:n])
	s.size += int64(n)
	if err != nil {
		return n, errors.New("could not stage update archive")
	}
	s.progress()
	return n, nil
}

func (s *archiveStage) reset() error {
	if s.size == 0 {
		return nil
	}
	if err := s.file.Truncate(0); err != nil {
		return errors.New("could not reset staged update archive")
	}
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return errors.New("could not reset staged update archive")
	}
	s.digest.Reset()
	s.size = 0
	s.progress()
	return nil
}

// stageVerified keeps unverified bytes private until the entire archive is verified.
func stageVerified(a Artifact, publicKey string, fill func(*archiveStage) error) (*temporaryFile, error) {
	if a.Size <= 0 || a.Size > maxArchive {
		return nil, errors.New("invalid update archive size")
	}
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid update key")
	}
	signature, err := base64.StdEncoding.DecodeString(a.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return nil, errors.New("invalid update signature")
	}
	dir, err := os.MkdirTemp("", "unic-signed-update-")
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "update.tar.gz"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	staged := &temporaryFile{File: file, dir: dir}
	verified := false
	defer func() {
		if !verified {
			_ = staged.Close()
		}
	}()
	stage := &archiveStage{file: staged, digest: sha256.New(), limit: a.Size}
	if err := fill(stage); err != nil {
		return nil, err
	}
	sum := stage.digest.Sum(nil)
	if stage.size != a.Size || hex.EncodeToString(sum) != a.SHA256 || !ed25519.Verify(key, sum, signature) {
		return nil, errArchiveVerification
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	verified = true
	return staged, nil
}
