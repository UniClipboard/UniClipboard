package landirect

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/zeebo/blake3"
)

type payloadHandler struct {
	prefix     string
	token      string
	source     Source
	entries    []Entry
	files      map[uint32]Entry
	totalBytes int64
}

// NewHandler exposes the transfer listing and verified file reads.
func NewHandler(transferID, token string, source Source) (http.Handler, error) {
	if !validTransferID(transferID) || token == "" || source.Open == nil || source.Verify == nil {
		return nil, ErrInvalidPayload
	}
	entries, index, err := indexedEntries(source.Entries)
	if err != nil {
		return nil, err
	}
	return payloadHandler{
		prefix: endpointPrefix(transferID), token: token, source: source,
		entries: entries, files: index.entries, totalBytes: index.bytes,
	}, nil
}

func (h payloadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, h.prefix)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch {
	case path == "/manifest" && r.Method == http.MethodGet:
		h.serveManifest(w, r)
	case path == "/batch" && r.Method == http.MethodPost:
		h.serveBatch(w, r)
	case strings.HasPrefix(path, "/files/") && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		h.serveChunk(w, r, strings.TrimPrefix(path, "/files/"))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (h payloadHandler) serveManifest(w http.ResponseWriter, r *http.Request) {
	cursor, err := strconv.Atoi(r.URL.Query().Get("cursor"))
	if err != nil || cursor < 0 || cursor > len(h.entries) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > manifestPageSize {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	end := cursor + min(limit, len(h.entries)-cursor)
	page := manifestPage{Entries: h.entries[cursor:end]}
	if end < len(h.entries) {
		page.NextCursor = end
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(page)
}

func (h payloadHandler) checkedSource(ctx context.Context, id uint32) (ReadAtCloser, error) {
	if err := h.source.Verify(ctx, id); err != nil {
		return nil, ErrSourceChanged
	}
	source, err := h.source.Open(ctx, id)
	if err != nil {
		return nil, ErrSourceChanged
	}
	if source == nil {
		return nil, ErrUnavailable
	}
	return source, nil
}

func (h payloadHandler) serveChunk(w http.ResponseWriter, r *http.Request, path string) {
	idStr, seq, ok := strings.Cut(path, "/chunks/")
	id, idErr := strconv.ParseUint(idStr, 10, 32)
	chunk, chunkErr := strconv.ParseInt(seq, 10, 64)
	file, exists := h.files[uint32(id)]
	if !ok || idErr != nil || chunkErr != nil || !exists || file.Directory || chunk < 0 || chunk >= chunkCount(file.Size) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet {
		if file.Size <= SmallFileThreshold {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !h.reportVerifiedProgress(w, r) {
			return
		}
	}
	source, err := h.checkedSource(r.Context(), file.ID)
	if err != nil {
		w.Header().Set(streamErrHeader, sourceChanged)
		w.WriteHeader(http.StatusConflict)
		return
	}
	defer func() { _ = source.Close() }()
	offset, length := chunkBounds(file.Size, chunk)
	data := io.NewSectionReader(source, offset, length)
	hash := blake3.New()
	dst := io.Writer(hash)
	w.Header().Set("Content-Type", "application/octet-stream")
	if r.Method == http.MethodGet {
		w.Header().Add("Trailer", chunkHashHeader)
		w.Header().Add("Trailer", streamErrHeader)
		dst = io.MultiWriter(w, hash)
	}
	n, readErr := io.CopyBuffer(dst, data, make([]byte, BufferSize))
	changed := h.source.Verify(r.Context(), file.ID) != nil
	if readErr != nil || n != length || changed {
		w.Header().Set(streamErrHeader, sourceChanged)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusConflict)
		}
		return
	}
	w.Header().Set(chunkHashHeader, hex.EncodeToString(hash.Sum(nil)))
	if r.Method == http.MethodGet && h.source.Activity != nil {
		h.source.Activity()
	}
}

type batchRequest struct {
	FileIDs []uint32 `json:"file_ids"`
}

func (h payloadHandler) batchFiles(w http.ResponseWriter, r *http.Request) ([]Entry, error) {
	var batch batchRequest
	reader := http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(reader)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&batch); err != nil || len(batch.FileIDs) == 0 || len(batch.FileIDs) > maxBatchFiles {
		return nil, ErrInvalidPayload
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, ErrInvalidPayload
	}
	seen := make(map[uint32]bool, len(batch.FileIDs))
	var total int64
	files := make([]Entry, 0, len(batch.FileIDs))
	for _, id := range batch.FileIDs {
		file, ok := h.files[id]
		if !ok || seen[id] || file.Directory || file.Size > SmallFileThreshold || file.Size > maxBatchBytes-total {
			return nil, ErrInvalidPayload
		}
		total += file.Size
		seen[id] = true
		files = append(files, file)
	}
	return files, nil
}

func (h payloadHandler) reportVerifiedProgress(w http.ResponseWriter, r *http.Request) bool {
	values := r.Header.Values(verifiedBytesHeader)
	if len(values) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	verified, err := strconv.ParseUint(values[0], 10, 63)
	if err != nil || verified > uint64(h.totalBytes) {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	if h.source.VerifiedProgress != nil {
		h.source.VerifiedProgress(int64(verified))
	}
	return true
}

func (h payloadHandler) serveBatch(w http.ResponseWriter, r *http.Request) {
	files, err := h.batchFiles(w, r)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !h.reportVerifiedProgress(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Add("Trailer", streamErrHeader)
	buf := make([]byte, BufferSize)
	for _, f := range files {
		err := h.writeBatchFile(r.Context(), w, f, buf)
		if err != nil {
			w.Header().Set(streamErrHeader, sourceChanged)
			return
		}
	}
}

func (h payloadHandler) writeBatchFile(ctx context.Context, w io.Writer, f Entry, buf []byte) error {
	var header [13]byte
	binary.BigEndian.PutUint32(header[0:4], f.ID)
	src, err := h.checkedSource(ctx, f.ID)
	if err != nil {
		header[4] = 1
		if _, err = w.Write(header[:]); err == nil {
			var missing [32]byte
			_, _ = w.Write(missing[:])
		}
		return ErrSourceChanged
	}
	defer func() { _ = src.Close() }()
	binary.BigEndian.PutUint64(header[5:], uint64(f.Size))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	data := io.NewSectionReader(src, 0, f.Size)
	hash := blake3.New()
	n, err := io.CopyBuffer(io.MultiWriter(w, hash), data, buf)
	if err != nil || n != f.Size || h.source.Verify(ctx, f.ID) != nil {
		return ErrSourceChanged
	}
	_, err = w.Write(hash.Sum(nil))
	if err == nil && h.source.Activity != nil {
		h.source.Activity()
	}
	return err
}
