package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

// CommitSharedItem consumes a host-owned share staging directory. The native
// host resolves the directory from its private inbox, never from a JS path.
func (m *Engine) CommitSharedItem(dir, deviceIDsJSON string) (string, error) {
	ctx := context.Background()
	var devices []engineapi.DeviceID
	if deviceIDsJSON != "" {
		if err := json.Unmarshal([]byte(deviceIDsJSON), &devices); err != nil || len(devices) == 0 {
			return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "select at least one device"})
		}
	}

	requestID := engineapi.RequestID("mobile-share-" + filepath.Base(dir))
	if existing, err := m.e.GetSubmission(ctx, requestID); err == nil && existing.Phase == engineapi.SubmissionCommitted {
		return marshalJSON(existing)
	}

	ctx, endTrace := m.diagnostics.controller.StartSubmission(ctx)
	var traceErr error
	defer func() { endTrace(traceOutcome(traceErr)) }()

	manifest, err := os.Open(filepath.Join(dir, "entry.json"))
	if err != nil {
		traceErr = err
		return "", wrapErr(err)
	}
	var item struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
		Name string `json:"name"`
		MIME string `json:"mime"`
	}
	err = json.NewDecoder(io.LimitReader(manifest, 2<<20)).Decode(&item)
	_ = manifest.Close()
	if err != nil {
		traceErr = err
		return "", wrapErr(err)
	}

	in := engineapi.ContentInput{}
	switch item.Kind {
	case "text":
		in.Representations = []engineapi.RepresentationInput{{
			MIME: engine.MimeText, Size: int64(len(item.Text)), Reader: strings.NewReader(item.Text),
		}}
	case "file", "representation":
		file, err := os.Open(filepath.Join(dir, "payload"))
		if err != nil {
			traceErr = err
			return "", wrapErr(err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			traceErr = err
			return "", wrapErr(err)
		}
		if !info.Mode().IsRegular() {
			traceErr = errors.New("invalid share payload")
			return "", wrapErr(traceErr)
		}
		// Android stages shared streams as files. Use the same image formats as iOS.
		if item.Kind == "representation" || item.MIME == engine.MimePNG || clip.IsOriginalImage(item.MIME) {
			in.Representations = []engineapi.RepresentationInput{{
				MIME: item.MIME, Size: info.Size(), Reader: file,
			}}
		} else {
			in.Files = []engineapi.FileInput{{
				Name: item.Name, MIME: item.MIME, Size: info.Size(), Reader: file,
			}}
		}
	default:
		traceErr = errors.New("invalid share item type")
		return "", wrapErr(traceErr)
	}

	handle, err := m.e.ImportContent(ctx, in)
	if err != nil {
		traceErr = err
		return "", wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(ctx, handle.LeaseID) }()
	if devices != nil {
		ctx = clip.WithSystemShare(ctx)
	}
	result, err := m.e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: requestID,
		LeaseID:   handle.LeaseID,
		DeviceIDs: devices,
		LocalOnly: devices == nil,
	})
	if err != nil {
		traceErr = err
		return "", wrapErr(err)
	}
	return marshalJSON(result)
}
