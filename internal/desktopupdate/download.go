package desktopupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const (
	archiveDownloadTimeout = 10 * time.Minute
	archiveIdleTimeout     = 30 * time.Second
	archiveAttempts        = 3
)

var errArchiveInterrupted = errors.New("update archive transfer interrupted")

// originFallback applies only to the selected numbered Desktop archive on
// FlareRelease. Local fixtures use the same route on their loopback feed.
func originFallback(address, base, version string, build int) string {
	u, err := url.Parse(address)
	if err != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	origin := u.Scheme + "://" + u.Host
	loopback := u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	fixture := loopback && origin == strings.TrimRight(base, "/")
	if origin != FeedBase && !fixture {
		return ""
	}
	prefix := fmt.Sprintf("/artifacts/desktop/%s/build.%d/", version, build)
	name, ok := strings.CutPrefix(u.Path, prefix)
	if !ok || strings.ContainsAny(name, "/\\") || !strings.HasSuffix(name, ".tar.gz") {
		return ""
	}
	u.RawQuery = "source=origin"
	return u.String()
}

func downloadArchive(ctx context.Context, stage *archiveStage, address, origin string) error {
	if !allowedURL(address) {
		return errors.New("update URL must use HTTPS")
	}
	ctx, cancel := context.WithTimeout(ctx, archiveDownloadTimeout)
	defer cancel()
	for attempt := 0; ; attempt++ {
		result := fetchArchive(ctx, stage, address)
		if err := ctx.Err(); err != nil {
			return err
		}
		if result.err == nil || attempt == archiveAttempts-1 {
			return result.err
		}
		if result.mirror && origin != "" && origin != address {
			if err := stage.reset(); err != nil {
				return err
			}
			address = origin
			continue
		}
		if !result.retry {
			return result.err
		}
		if stage.size == stage.limit {
			// A broken response can deliver every byte without a valid ending.
			// Restart instead of asking for a range past the last byte.
			if err := stage.reset(); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second << attempt):
		}
	}
}

type archiveResult struct {
	err   error
	retry bool
	// mirror is set for a transport failure on a route selected by FlareRelease.
	mirror bool
}

func fetchArchive(ctx context.Context, stage *archiveStage, address string) archiveResult {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(archiveIdleTimeout, cancel)
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return archiveResult{err: errors.New("invalid update archive URL")}
	}
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	req.Header.Set("Accept-Encoding", "identity")
	if stage.size > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", stage.size))
	}
	mirror := false
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if err := checkUpdateRedirect(next, via); err != nil {
			return err
		}
		if len(via) == 1 && next.Response.Header.Get("X-Flare-Release-Source") == "mirror" {
			mirror = true
		}
		return nil
	}}
	res, err := client.Do(req)
	if errors.Is(err, errUnsafeUpdateRedirect) {
		return archiveResult{err: errUnsafeUpdateRedirect}
	}
	if err != nil {
		return archiveResult{err: errArchiveInterrupted, retry: true, mirror: mirror}
	}
	defer func() { _ = res.Body.Close() }()
	timer.Reset(archiveIdleTimeout)
	return receiveArchive(res, stage, timer, mirror)
}

func receiveArchive(res *http.Response, stage *archiveStage, timer *time.Timer, mirror bool) archiveResult {
	encoding := res.Header.Get("Content-Encoding")
	if (res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent) && encoding != "" && !strings.EqualFold(encoding, "identity") {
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
		return archiveResult{err: fmt.Errorf("update HTTP status %d", status), retry: retry, mirror: mirror}
	}
	remaining := stage.limit - stage.size
	if res.ContentLength > remaining {
		return archiveResult{err: errArchiveVerification}
	}
	body := archiveBody{reader: res.Body, timer: timer}
	_, err := io.Copy(stage, io.LimitReader(body, remaining+1))
	if errors.Is(err, errArchiveInterrupted) || err == nil && stage.size < stage.limit {
		return archiveResult{err: errArchiveInterrupted, retry: true, mirror: mirror}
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
