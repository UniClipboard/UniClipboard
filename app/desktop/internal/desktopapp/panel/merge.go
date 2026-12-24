package panel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

var (
	errMergeTooLarge    = errors.New("merged content exceeds limit")
	errMergeNoPlainText = errors.New("history item has no plain-text representation")
	errMergeUnavailable = errors.New("history item content unavailable")
)

func isPlainTextMIME(raw string) bool {
	if raw == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return strings.EqualFold(strings.TrimSpace(raw), engine.MimeText)
	}
	return strings.EqualFold(media, engine.MimeText)
}

func findPlainTextPart(it api.HistoryItem) (int, bool) {
	for i, part := range it.Parts {
		if isPlainTextMIME(part.MIME) {
			return i, true
		}
	}
	return -1, false
}

func mergeRequestID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return "qp-merge-" + hex.EncodeToString(raw[:])
}

func resolvePlainTextPart(ctx context.Context, client *api.Client, id string, cached map[string]api.HistoryItem) (int, error) {
	it, ok := cached[id]
	if !ok || len(it.Parts) == 0 {
		fetched, err := client.GetHistory(ctx, id)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return -1, err
			}
			return -1, fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		it = fetched
	}
	idx, ok := findPlainTextPart(it)
	if !ok {
		return -1, errMergeNoPlainText
	}
	return idx, nil
}

func resolveUnconfirmedMerge(ctx context.Context, client *api.Client, reqID string) (historyID, nextReqID string, stillUnconfirmed bool, err error) {
	// A processing response is still the same attempt. Wait for its receipt
	// within the existing deadline instead of sending another POST.
	sub, err := client.WaitSubmission(ctx, reqID, nil)
	if sub.Phase == engineapi.SubmissionFailed {
		return "", mergeRequestID(), false, nil
	}
	if err != nil {
		var apiErr *api.Error
		if api.ReasonOf(err) == string(engineapi.CodeNotFound) || (errors.As(err, &apiErr) && apiErr.Status == 404) {
			return "", reqID, false, nil
		}
		return "", reqID, true, err
	}
	if sub.HistoryID == "" {
		return "", reqID, true, errors.New("merged commit returned empty history id")
	}
	return string(sub.HistoryID), reqID, false, nil
}

func isUnconfirmedSubmitError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if api.ReasonOf(err) == string(engineapi.CodeTimeout) {
		return true
	}
	var apiErr *api.Error
	return !errors.As(err, &apiErr)
}

const maxMergedBytes = 16 << 20

// Only byte counts survive a failed handoff. Sources may disappear from a
// filtered result or expire before the next opening.
type mergeInput struct {
	ids    []string
	cached map[string]api.HistoryItem
	sep    string
	sizes  []int
}

func (in mergeInput) read(ctx context.Context, client *api.Client) (string, error) {
	ids, cached, sep := in.ids, in.cached, in.sep
	sepBytes := max(0, len(ids)-1) * len(sep)
	if sepBytes > maxMergedBytes {
		return "", errMergeTooLarge
	}
	budget := maxMergedBytes - sepBytes

	parts := make([]string, 0, len(ids))
	totalBytes := 0
	for i, id := range ids {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		partIdx, err := resolvePlainTextPart(ctx, client, id, cached)
		if err != nil {
			return "", err
		}
		rc, err := client.HistoryContent(ctx, id, partIdx)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return "", err
			}
			return "", fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		if rc.MIME != "" && !isPlainTextMIME(rc.MIME) {
			_ = rc.Close()
			return "", errMergeNoPlainText
		}
		raw, err := io.ReadAll(io.LimitReader(rc, int64(budget-totalBytes)+1))
		_ = rc.Close()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return "", err
			}
			return "", fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		totalBytes += len(raw)
		if totalBytes > budget {
			return "", errMergeTooLarge
		}
		in.sizes[i] = len(raw)
		parts = append(parts, string(raw))
	}
	return strings.Join(parts, sep), nil
}

func (in mergeInput) submit(ctx context.Context, client *api.Client, reqID string, unconfirmed bool) (historyID, nextReqID string, nextUnconfirmed bool, err error) {
	if unconfirmed && reqID != "" {
		historyID, reqID, nextUnconfirmed, err = resolveUnconfirmedMerge(ctx, client, reqID)
		if err != nil || historyID != "" {
			return historyID, reqID, nextUnconfirmed, err
		}
	}
	if reqID == "" {
		reqID = mergeRequestID()
	}

	merged, err := in.read(ctx, client)
	if err != nil {
		return "", reqID, false, err
	}
	if err := ctx.Err(); err != nil {
		return "", reqID, false, err
	}
	res, err := client.Submit(ctx, api.SubmitInput{
		RequestID:   reqID,
		LocalOnly:   true,
		SuppressCue: true,
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte(merged)}},
		},
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", reqID, false, err
		}
		if isUnconfirmedSubmitError(err) {
			return "", reqID, true, err
		}
		return "", "", false, err
	}
	if res.Error != nil {
		return "", "", false, res.Error
	}
	if res.Phase == engineapi.SubmissionFailed {
		return "", "", false, errors.New("merged commit failed")
	}
	if res.HistoryID == "" {
		return "", reqID, true, errors.New("merged commit returned empty history id")
	}
	return string(res.HistoryID), reqID, false, nil
}

// ReadResume reads the single committed plain-text record once, in the new
// opening. A separator can be empty or occur inside any input. Never split on it.
func ReadResume(ctx context.Context, client *api.Client, r model.Resume) []string {
	if len(r.Sizes) == 0 || len(r.Sizes) != len(r.IDs) {
		return nil
	}
	sep, ok := model.Separator(r.Separator)
	if !ok {
		return nil
	}
	size := (len(r.Sizes) - 1) * len(sep)
	for _, n := range r.Sizes {
		if n < 0 || n > maxMergedBytes-size {
			return nil
		}
		size += n
	}
	rc, err := client.HistoryContent(ctx, r.CommittedID, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = rc.Close() }()
	if rc.MIME != "" && !isPlainTextMIME(rc.MIME) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(rc, int64(size)+1))
	if err != nil || len(data) != size {
		return nil
	}
	var parts []string
	for i, n := range r.Sizes {
		if i > 0 {
			if string(data[:len(sep)]) != sep {
				return nil
			}
			data = data[len(sep):]
		}
		parts = append(parts, string(data[:n]))
		data = data[n:]
	}
	return parts
}
