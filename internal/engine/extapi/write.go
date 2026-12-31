package extapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clip"
)

const (
	textLimit      = 4 << 20
	imageLimit     = 16 << 20
	multipartLimit = 64 << 20
	fileLimit      = 20
	idempotencyTTL = 30 * time.Minute
	maxWrites      = 1024
)

var (
	invalidInput   = failure{http.StatusBadRequest, "invalid_argument"}
	invalidType    = failure{http.StatusUnsupportedMediaType, "unsupported"}
	inputTooLarge  = failure{http.StatusRequestEntityTooLarge, "limit_exceeded"}
	stagingFailure = failure{http.StatusInternalServerError, "internal"}
)

type upload struct {
	input                engineapi.ContentInput
	files                []*os.File
	fileHashes           [][32]byte
	representationHashes [][32]byte
	dir                  string
	mode                 string
	sync                 string
}

func (u *upload) close() {
	for _, file := range u.files {
		_ = file.Close()
	}
	if u.dir != "" {
		_ = os.RemoveAll(u.dir)
	}
}

type writeResult struct {
	OK              bool                      `json:"ok"`
	Mode            string                    `json:"mode"`
	Seq             uint64                    `json:"seq"`
	ClientWriteID   string                    `json:"client_write_id"`
	SyncDisposition engineapi.SyncDisposition `json:"sync_disposition"`
}

type writeOutcome struct {
	value writeResult
	err   failure
}

type writeRecord struct {
	digest  [32]byte
	done    chan struct{}
	expires time.Time
	outcome writeOutcome
}

func (h *Handler) writeClipboard(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(r.Header.Values("Idempotency-Key"))
	if !ok {
		invalidInput.reply(w)
		return
	}
	var incoming upload
	defer incoming.close()
	if parseErr := h.readUpload(w, r, &incoming); parseErr.status != 0 {
		parseErr.reply(w)
		return
	}

	query := r.URL.Query()
	mode, valid := writeMode(query.Get("mode"), incoming.mode)
	syncEnabled, syntaxOK := writeSync(query.Get("sync"), incoming.sync)
	if !valid || !syntaxOK {
		invalidInput.reply(w)
		return
	}
	outcome := h.idempotentWrite(r.Context(), key, &incoming, mode, syncEnabled)
	if outcome.err.status != 0 {
		outcome.err.reply(w)
		return
	}
	writeJSON(w, http.StatusOK, outcome.value)
}

func idempotencyKey(values []string) (string, bool) {
	switch len(values) {
	case 0:
		return "", true
	case 1:
		key := values[0]
		if key != "" && len(key) <= 128 && strings.IndexFunc(key, unicode.IsControl) == -1 {
			return key, true
		}
	}
	return "", false
}

func writeMode(query, field string) (string, bool) {
	if query != "" && field != "" {
		return "", false
	}
	switch value := query + field; value {
	case "", "auto":
		return "auto", true
	case "system", "sync":
		return value, true
	default:
		return "", false
	}
}

func writeSync(query, field string) (bool, bool) {
	if query != "" && field != "" {
		return false, false
	}
	switch query + field {
	case "", "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func (h *Handler) readUpload(w http.ResponseWriter, r *http.Request, u *upload) failure {
	format, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || len(r.Header.Values("Content-Type")) != 1 {
		return invalidType
	}
	limit := int64(textLimit)
	switch format {
	case clip.Text, "application/json":
	case clip.PNG:
		limit = imageLimit
	case "multipart/form-data":
		limit = multipartLimit
	default:
		return invalidType
	}
	if r.ContentLength > limit {
		return inputTooLarge
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	defer func() { _ = body.Close() }()
	if format == "multipart/form-data" {
		return h.readMultipart(body, params["boundary"], u)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return parseFailure(err)
	}
	if format == "application/json" {
		return u.readJSON(data)
	}
	if !validRepresentation(format, data) {
		return invalidInput
	}
	u.addRepresentation(format, data)
	return failure{}
}

func (u *upload) addRepresentation(format string, data []byte) {
	u.input.Representations = append(u.input.Representations, engineapi.RepresentationInput{MIME: format, Size: int64(len(data)), Reader: bytes.NewReader(data)})
	u.representationHashes = append(u.representationHashes, sha256.Sum256(data))
}

type jsonUpload struct {
	Text string `json:"text"`
	HTML string `json:"html"`
	PNG  []byte `json:"png"`
}

func (u *upload) readJSON(data []byte) failure {
	if !utf8.Valid(data) {
		return invalidInput
	}
	var input jsonUpload
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return invalidInput
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return invalidInput
	}
	for _, rep := range []struct {
		format string
		data   []byte
	}{{clip.Text, []byte(input.Text)}, {clip.HTML, []byte(input.HTML)}, {clip.PNG, input.PNG}} {
		if len(rep.data) != 0 {
			u.addRepresentation(rep.format, rep.data)
		}
	}
	if len(u.input.Representations) == 0 {
		return invalidInput
	}
	return failure{}
}

func validRepresentation(format string, data []byte) bool {
	return len(data) != 0 && (format == clip.PNG || utf8.Valid(data))
}

func (h *Handler) readMultipart(body io.Reader, boundary string, u *upload) failure {
	if boundary == "" || len(boundary) > 70 {
		return invalidInput
	}
	dir, err := os.MkdirTemp(h.stagingDir, "upload-")
	if err != nil {
		return stagingFailure
	}
	u.dir = dir
	reader := multipart.NewReader(body, boundary)
	seen := map[string]bool{}
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return parseFailure(err)
		}
		if parseErr := u.readFormPart(part, seen); parseErr.status != 0 {
			return parseErr
		}
	}
	// Include any bytes after the final delimiter in the request size limit.
	if _, err := io.Copy(io.Discard, body); err != nil {
		return parseFailure(err)
	}
	if len(u.input.Files) == 0 {
		return invalidInput
	}
	return failure{}
}

func (u *upload) readFormPart(part *multipart.Part, seen map[string]bool) failure {
	kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || kind != "form-data" || len(part.Header.Values("Content-Disposition")) != 1 || part.Header.Get("Content-Transfer-Encoding") != "" {
		return invalidInput
	}
	field, name := params["name"], params["filename"]
	switch field {
	case "file":
		return u.stageFile(part, name)
	case "mode", "sync":
		if name != "" || seen[field] {
			return invalidInput
		}
		seen[field] = true
		value, err := io.ReadAll(io.LimitReader(part, 16))
		if err != nil {
			return parseFailure(err)
		}
		if len(value) == 0 || len(value) == 16 {
			return invalidInput
		}
		if field == "mode" {
			u.mode = string(value)
		} else {
			u.sync = string(value)
		}
		return failure{}
	default:
		return invalidInput
	}
}

func (u *upload) stageFile(part *multipart.Part, name string) failure {
	if len(u.input.Files) >= fileLimit {
		return inputTooLarge
	}
	// Use the raw filename parameter. multipart.Part.FileName strips path
	// components, which would turn a prohibited name into an accepted one.
	if !validFilename(name) || len(name) > 255 {
		return invalidInput
	}
	file, err := os.CreateTemp(u.dir, "part-")
	if err != nil {
		return stagingFailure
	}
	u.files = append(u.files, file)
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), part)
	if err != nil {
		return parseFailure(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return stagingFailure
	}
	format := safeFileMIME(part.Header.Get("Content-Type"))
	u.input.Files = append(u.input.Files, engineapi.FileInput{Reader: file, Size: size, Name: name, MIME: format})
	u.fileHashes = append(u.fileHashes, [32]byte(digest.Sum(nil)))
	return failure{}
}

func safeFileMIME(raw string) string {
	format, _, err := mime.ParseMediaType(raw)
	if err != nil || len(format) > 128 || !strings.Contains(format, "/") || format == directory.MIME || format == directory.ReferenceMIME {
		return binaryMIME
	}
	return format
}

func parseFailure(err error) failure {
	var tooLarge *http.MaxBytesError
	var pathErr *os.PathError
	switch {
	case errors.As(err, &tooLarge), errors.Is(err, multipart.ErrMessageTooLarge):
		return inputTooLarge
	case errors.Is(err, os.ErrDeadlineExceeded):
		return failure{http.StatusRequestTimeout, "timeout"}
	case errors.As(err, &pathErr):
		return stagingFailure
	default:
		return invalidInput
	}
}

func (u *upload) digest(mode string, syncEnabled bool) [32]byte {
	digest := sha256.New()
	hashString(digest, mode)
	hashString(digest, strconv.FormatBool(syncEnabled))
	for i, rep := range u.input.Representations {
		hashString(digest, "representation")
		hashString(digest, rep.MIME)
		_, _ = fmt.Fprintf(digest, "%d:", rep.Size)
		_, _ = digest.Write(u.representationHashes[i][:])
	}
	for i, file := range u.input.Files {
		hashString(digest, "file")
		hashString(digest, file.Name)
		hashString(digest, file.MIME)
		_, _ = fmt.Fprintf(digest, "%d:", file.Size)
		_, _ = digest.Write(u.fileHashes[i][:])
	}
	return [32]byte(digest.Sum(nil))
}

func (h *Handler) idempotentWrite(ctx context.Context, key string, u *upload, mode string, syncEnabled bool) (outcome writeOutcome) {
	if key == "" {
		return h.performWrite(ctx, u.input, mode, syncEnabled)
	}
	record, owner, failed := h.claimWrite(key, u.digest(mode, syncEnabled))
	if failed.status != 0 {
		return writeOutcome{err: failed}
	}
	if !owner {
		select {
		case <-record.done:
			return record.outcome
		case <-ctx.Done():
			return writeOutcome{err: backendFailure(ctx.Err())}
		}
	}
	outcome.err = stagingFailure
	defer func() {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		record.outcome = outcome
		record.expires = time.Now().Add(idempotencyTTL)
		close(record.done)
	}()
	return h.performWrite(ctx, u.input, mode, syncEnabled)
}

func (h *Handler) claimWrite(key string, digest [32]byte) (*writeRecord, bool, failure) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	now := time.Now()
	for key, record := range h.writes {
		if !record.expires.IsZero() && !now.Before(record.expires) {
			delete(h.writes, key)
		}
	}
	if record := h.writes[key]; record != nil {
		if record.digest != digest {
			return nil, false, failure{http.StatusConflict, "conflict"}
		}
		return record, false, failure{}
	}
	if len(h.writes) >= maxWrites {
		return nil, false, failure{http.StatusTooManyRequests, "resource_exhausted"}
	}
	record := &writeRecord{digest: digest, done: make(chan struct{})}
	if h.writes == nil {
		h.writes = make(map[string]*writeRecord)
	}
	h.writes[key] = record
	return record, true, failure{}
}

func (h *Handler) performWrite(ctx context.Context, input engineapi.ContentInput, mode string, syncEnabled bool) writeOutcome {
	available := h.adapter.ExternalSystemAvailable()
	if mode == "auto" {
		mode = "sync"
		if available {
			mode = "system"
		}
	}
	if mode == "system" && !available {
		return writeOutcome{err: failure{http.StatusServiceUnavailable, "clipboard_unavailable"}}
	}

	id := "ext-" + rand.Text()
	disposition, seq, err := h.commitWrite(ctx, input, mode, syncEnabled, engineapi.RequestID(id))
	if err != nil {
		failed := backendFailure(err)
		if mode == "system" && failed.status == http.StatusServiceUnavailable {
			failed.reason = "clipboard_unavailable"
		}
		return writeOutcome{err: failed}
	}
	if seq == 0 {
		seq = h.events.current()
	}
	return writeOutcome{value: writeResult{OK: true, Mode: mode, Seq: seq, ClientWriteID: id, SyncDisposition: disposition}}
}

// A verified platform write establishes the observation baseline. Only the
// explicit commit applies the requested synchronization policy.
func (h *Handler) commitWrite(ctx context.Context, input engineapi.ContentInput, mode string, syncEnabled bool, id engineapi.RequestID) (engineapi.SyncDisposition, uint64, error) {
	held, err := h.engine.ImportContent(ctx, input)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = h.engine.ReleaseContent(context.Background(), held.LeaseID) }()
	var seq uint64
	if mode == "system" {
		seq, err = h.adapter.ExternalSystemCopy(ctx, held.Content.ID, id)
		if err != nil {
			return "", 0, err
		}
	}
	out, err := h.engine.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: id, LeaseID: held.LeaseID, LocalOnly: !syncEnabled,
	})
	if mode == "system" && (err != nil || out.Phase != engineapi.SubmissionCommitted) {
		return engineapi.SyncFailed, seq, nil
	}
	if err == nil && out.Error != nil {
		err = out.Error
	}
	return out.SyncDisposition, seq, err
}
