package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

type captureRequest struct {
	Offers          []imagecapture.Offer `json:"offers"`
	Supported       []string             `json:"supported"`
	OwnerOrdered    bool                 `json:"owner_ordered"`
	BitmapAvailable bool                 `json:"bitmap_available"`
	HostMaxBytes    int64                `json:"host_max_bytes"`
}

type captureDecision struct {
	Action   imagecapture.Action `json:"action"`
	MIME     string              `json:"mime,omitempty"`
	Token    string              `json:"token,omitempty"`
	Rank     int                 `json:"rank"`
	MaxBytes int64               `json:"max_bytes,omitempty"`
	Code     imagecapture.Code   `json:"code,omitempty"`
}

// DecideImageCapture selects one advertised encoded image without reading it.
// A rejected decision is returned as JSON so hosts can report its stable code.
func DecideImageCapture(requestJSON string) (string, error) {
	var request captureRequest
	if err := json.Unmarshal([]byte(requestJSON), &request); err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "invalid image capture request"})
	}
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: request.Offers, Supported: request.Supported,
		OwnerOrdered: request.OwnerOrdered, BitmapAvailable: request.BitmapAvailable,
		HostMaxBytes: request.HostMaxBytes,
	})
	return marshalJSON(captureDecision{
		Action: decision.Action, MIME: decision.MIME, Token: decision.Token,
		Rank: decision.Rank, MaxBytes: decision.MaxBytes, Code: decision.Code,
	})
}

// ImportRepresentationSource imports a bounded encoded image as a
// representation. The host may report an unknown length as Size() == -1.
// Neither a failed import nor an unsupported MIME can become a file part.
func (m *Engine) ImportRepresentationSource(mime, obsKey string, maxBytes int64, opener FileOpener) (string, error) {
	canonical := imagecapture.CanonicalMIME(mime)
	if canonical != engine.MimePNG && !clip.IsOriginalImage(canonical) {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "unsupported image representation"})
	}
	if opener == nil || maxBytes < 0 {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "invalid image source"})
	}
	length := opener.Size()
	if length < -1 {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "invalid image source"})
	}
	decision := imagecapture.Choose(imagecapture.Request{
		Offers: []imagecapture.Offer{{Token: canonical}}, Supported: []string{canonical}, HostMaxBytes: maxBytes,
	})
	limit := decision.MaxBytes
	if length > limit {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeLimitExceeded, Message: "clipboard image is over the size limit"})
	}
	stream, err := opener.Open()
	if err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot open clipboard image"})
	}
	if stream == nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "clipboard image stream is unavailable"})
	}
	defer func() { _ = stream.Close() }()

	if err := os.MkdirAll(m.cacheDir, 0o700); err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot stage clipboard image"})
	}
	file, err := os.CreateTemp(m.cacheDir, "unic-image-import-*")
	if err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot stage clipboard image"})
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	copied, copyErr := copyImageSource(file, stream, limit, length)
	if copyErr != nil {
		return "", wrapErr(copyErr)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot validate clipboard image"})
	}
	if code := imagecapture.Validate(canonical, file, copied); code != "" {
		return "", wrapErr(&engine.Error{Code: engineapi.Code(code), Message: "invalid clipboard image representation"})
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot import clipboard image"})
	}
	handle, err := m.e.ImportContent(context.Background(), engineapi.ContentInput{
		ObservationKey: obsKey,
		Representations: []engineapi.RepresentationInput{{
			MIME: canonical, Size: copied, Reader: file,
		}},
	})
	if err != nil {
		return "", wrapErr(err)
	}
	m.trackExternal(handle)
	return marshalJSON(handle)
}

func copyImageSource(file *os.File, stream FileStream, limit, length int64) (int64, *engine.Error) {
	const chunkLimit = 64 << 10
	var copied int64
	for {
		chunk, readErr := stream.ReadChunk(chunkLimit)
		if len(chunk) > chunkLimit {
			return 0, &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "clipboard image stream returned an oversized chunk"}
		}
		if len(chunk) > 0 {
			copied += int64(len(chunk))
			if copied > limit {
				return 0, &engine.Error{Code: engineapi.CodeLimitExceeded, Message: "clipboard image is over the size limit"}
			}
			if length >= 0 && copied > length {
				return 0, &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "clipboard image length changed"}
			}
			if _, err := file.Write(chunk); err != nil {
				return 0, &engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot stage clipboard image"}
			}
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 0, &engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot read clipboard image"}
		}
		// FileStream defines an empty chunk with nil error as EOF.
		// AndroidContentFileOpener rejects a zero-byte read before this boundary.
		if len(chunk) == 0 || errors.Is(readErr, io.EOF) {
			break
		}
	}
	if copied == 0 || (length >= 0 && copied != length) {
		return 0, &engine.Error{Code: engineapi.CodeInvalidArgument, Message: "clipboard image length changed"}
	}
	return copied, nil
}
