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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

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
	Base, Target, Key string
	CurrentVersion    string
	Channel           func() string
	Language          func() string
	mu                sync.Mutex
	selected          Artifact
	version           string
	build             int
}

func allowedURL(value string) bool {
	u, e := url.Parse(value)
	return e == nil && u.User == nil && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))
}

var errUnsafeUpdateRedirect = errors.New("unsafe update redirect")

func checkUpdateRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 5 || !allowedURL(req.URL.String()) {
		return errUnsafeUpdateRedirect
	}
	return nil
}

func get(ctx context.Context, address string) (io.ReadCloser, error) {
	if !allowedURL(address) {
		return nil, errors.New("update URL must use HTTPS")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	c := http.Client{Timeout: 2 * time.Minute, CheckRedirect: checkUpdateRedirect}
	r, e := c.Do(req)
	if e != nil {
		return nil, e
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
	body, e := get(ctx, address)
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
	format := "update.tar.gz"
	if strings.HasPrefix(s.Target, "darwin-") {
		format = "app.tar.gz"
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
	if count != 1 || selected.Format != format || selected.Size <= 0 || selected.Size > maxArchive || e != nil || len(sha) != 32 || !allowedURL(selected.DownloadURL) {
		return nil, errors.New("update target or format is unavailable")
	}
	s.mu.Lock()
	s.selected = selected
	s.version = feed.Version
	s.build = numbers[3]
	s.mu.Unlock()
	language := "en"
	if s.Language != nil {
		language = s.Language()
	}
	m := map[string]any{"version": version, "notes": localizedNotes(feed.Notes, language), "url": selected.DownloadURL, "size": selected.Size, "signature": selected.Signature, "sha256": selected.SHA256}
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

// Open verifies the signed archive and its embedded identity before mygo handles extraction/swap.
func (s *Source) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	s.mu.Lock()
	a, version, build := s.selected, s.version, s.build
	s.mu.Unlock()
	if address != a.DownloadURL || a.Size <= 0 {
		return nil, errors.New("update archive was not selected")
	}
	origin := originFallback(address, s.Base, version, build)
	file, e := stageVerified(a, s.Key, func(stage *archiveStage) error {
		return downloadArchive(ctx, stage, address, origin)
	})
	if e != nil {
		return nil, e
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

type archiveStage struct {
	file   *temporaryFile
	digest hash.Hash
	size   int64
	limit  int64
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
