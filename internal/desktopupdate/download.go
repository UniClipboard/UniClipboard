package desktopupdate

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const (
	archiveDownloadTimeout = 10 * time.Minute
	archiveIdleTimeout     = 30 * time.Second
	archiveAttempts        = 3
)

var errArchiveInterrupted = errors.New("update archive transfer interrupted")

type probeResult struct {
	address string
	score   time.Duration
}

// All successful probes read the same byte count. Total duration measures
// effective throughput. Add time to first byte to favor responsive routes.
func probe(ctx context.Context, client *http.Client, address string, size int64) time.Duration {
	const unavailable = time.Hour
	req, err := archiveRequest(ctx, address)
	if err != nil {
		return unavailable
	}
	req.Header.Set("Range", "bytes=0-65535")
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer func() { _ = res.Body.Close() }()
	n := min(size, 65536)
	want := fmt.Sprintf("bytes 0-%d/%d", n-1, size)
	if res.StatusCode != http.StatusPartialContent || !strings.EqualFold(res.Header.Get("Content-Range"), want) ||
		(res.ContentLength >= 0 && res.ContentLength != n) || !identityEncoding(res) {
		return unavailable
	}
	var first [1]byte
	if _, err = io.ReadFull(res.Body, first[:]); err != nil {
		return unavailable
	}
	latency := time.Since(start)
	if copied, err := io.Copy(io.Discard, io.LimitReader(res.Body, n)); err != nil || copied != n-1 {
		return unavailable
	}
	return latency + time.Since(start)
}

func rankSources(ctx context.Context, client *http.Client, urls []string, size int64) []string {
	if len(urls) < 2 {
		return urls
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	results := make([]probeResult, len(urls))
	var group sync.WaitGroup
	for i, address := range urls {
		group.Go(func() { results[i] = probeResult{address, probe(ctx, client, address, size)} })
	}
	group.Wait()
	slices.SortStableFunc(results, func(a, b probeResult) int { return cmp.Compare(a.score, b.score) })
	ordered := make([]string, len(results))
	for i, r := range results {
		ordered[i] = r.address
	}
	return ordered
}

func downloadArchive(ctx context.Context, client *http.Client, stage *archiveStage, urls []string, digest string) error {
	if len(urls) == 0 {
		return errManifest
	}
	ctx, cancel := context.WithTimeout(ctx, archiveDownloadTimeout)
	defer cancel()
	ordered := rankSources(ctx, client, urls, stage.limit)
	attempts := max(archiveAttempts, len(ordered))
	for attempt := 0; ; attempt++ {
		address := ordered[attempt%len(ordered)]
		resumed := stage.size > 0
		result := fetchArchive(ctx, client, stage, address)
		if err := ctx.Err(); err != nil {
			return err
		}
		if result.err == nil && hex.EncodeToString(stage.digest.Sum(nil)) == digest {
			return nil
		}
		// A bad prefix may have come from a different source. Give
		// the last remaining source one clean, bounded download.
		if result.err == nil && resumed && attempt == len(ordered)-1 && len(ordered) > 1 {
			if err := stage.reset(); err != nil {
				return err
			}
			return fetchArchive(ctx, client, stage, address).err
		}
		if result.err == nil {
			result.err = errArchiveVerification
		}
		if attempt+1 >= attempts || (!result.retry && attempt+1 >= len(ordered)) {
			return result.err
		}
		if stage.size == stage.limit || !result.retry {
			if err := stage.reset(); err != nil {
				return err
			}
		}
		if attempt+1 >= len(ordered) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second << (attempt + 1 - len(ordered))):
			}
		}
	}
}

type archiveResult struct {
	err   error
	retry bool
}

func archiveRequest(ctx context.Context, address string) (*http.Request, error) {
	if !allowedURL(address) {
		return nil, errors.New("invalid update archive URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return nil, errors.New("invalid update archive URL")
	}
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	req.Header.Set("Accept-Encoding", "identity")
	return req, nil
}

func identityEncoding(res *http.Response) bool {
	encoding := res.Header.Get("Content-Encoding")
	return encoding == "" || strings.EqualFold(encoding, "identity")
}

func fetchArchive(ctx context.Context, client *http.Client, stage *archiveStage, address string) archiveResult {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(archiveIdleTimeout, cancel)
	defer timer.Stop()
	req, err := archiveRequest(ctx, address)
	if err != nil {
		return archiveResult{err: err}
	}
	if stage.size > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", stage.size))
	}
	res, err := client.Do(req)
	if errors.Is(err, errUnsafeUpdateRedirect) {
		return archiveResult{err: errUnsafeUpdateRedirect}
	}
	if err != nil {
		return archiveResult{err: errArchiveInterrupted, retry: true}
	}
	defer func() { _ = res.Body.Close() }()
	timer.Reset(archiveIdleTimeout)
	return receiveArchive(res, stage, timer)
}

func receiveArchive(res *http.Response, stage *archiveStage, timer *time.Timer) archiveResult {
	if (res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent) && !identityEncoding(res) {
		return archiveResult{err: errors.New("invalid update archive encoding")}
	}
	switch res.StatusCode {
	case http.StatusOK:
		if stage.size > 0 {
			if err := stage.reset(); err != nil {
				return archiveResult{err: err}
			}
		}
	case http.StatusPartialContent:
		want := fmt.Sprintf("bytes %d-%d/%d", stage.size, stage.limit-1, stage.limit)
		if stage.size == 0 || !strings.EqualFold(res.Header.Get("Content-Range"), want) ||
			res.ContentLength >= 0 && res.ContentLength != stage.limit-stage.size {
			return archiveResult{err: errors.New("invalid update archive range")}
		}
	default:
		status := res.StatusCode
		retry := status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
		return archiveResult{err: fmt.Errorf("update HTTP status %d", status), retry: retry}
	}
	remaining := stage.limit - stage.size
	if res.ContentLength > remaining {
		return archiveResult{err: errArchiveVerification}
	}
	body := archiveBody{reader: res.Body, timer: timer}
	_, err := io.Copy(stage, io.LimitReader(body, remaining+1))
	if errors.Is(err, errArchiveInterrupted) || err == nil && stage.size < stage.limit {
		return archiveResult{err: errArchiveInterrupted, retry: true}
	}
	return archiveResult{err: err}
}

type archiveBody struct {
	reader io.Reader
	timer  *time.Timer
}

func (b archiveBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	if n > 0 {
		b.timer.Reset(archiveIdleTimeout)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return n, errArchiveInterrupted
	}
	return n, err
}
