package extapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/localcontent"
)

const binaryMIME = "application/octet-stream"

type partView struct {
	Index int                `json:"index"`
	Kind  engineapi.PartKind `json:"kind"`
	Name  string             `json:"name,omitempty"`
	MIME  string             `json:"mime"`
	Size  int64              `json:"size"`
}

type clipboardView struct {
	Source string     `json:"source"`
	Ref    string     `json:"ref,omitempty"`
	Seq    uint64     `json:"seq"`
	Parts  []partView `json:"parts"`
	files  map[int]systemFile
	data   map[int][]byte
}

type systemFile struct {
	path string
	info os.FileInfo
}

func viewPart(i int, p engineapi.PartDescriptor) partView {
	name := ""
	format := p.MIME
	if p.Kind == engineapi.PartFile {
		name = p.Name
		if !validFilename(name) {
			name = "file-" + strconv.Itoa(i+1)
		}
		format = safeFileMIME(p.MIME)
	}
	return partView{i, p.Kind, name, format, p.Size}
}

func validFilename(name string) bool {
	return name != "" && name != "." && !strings.Contains(name, "..") &&
		!strings.ContainsAny(name, "/\\:") && utf8.ValidString(name) &&
		strings.IndexFunc(name, unicode.IsControl) == -1 && !filepath.IsAbs(name)
}

func (h *Handler) clipboard(ctx context.Context, source, ref string) (clipboardView, failure) {
	switch source {
	case "", "system":
		source = "system"
	case "auto":
		source = "received"
		if h.adapter.ExternalSystemAvailable() {
			source = "system"
		}
	case "received":
	default:
		return clipboardView{}, failure{http.StatusBadRequest, "invalid_argument"}
	}
	if ref != "" && (source != "received" || !validID(ref)) {
		return clipboardView{}, failure{http.StatusBadRequest, "invalid_argument"}
	}
	if source == "system" {
		return h.systemView(ctx)
	}
	return h.receivedView(ctx, ref)
}

func (h *Handler) systemView(ctx context.Context) (clipboardView, failure) {
	select {
	case h.systemReads <- struct{}{}:
		defer func() { <-h.systemReads }()
	case <-ctx.Done():
		return clipboardView{}, backendFailure(ctx.Err())
	}
	if !h.adapter.ExternalSystemAvailable() {
		return clipboardView{}, failure{http.StatusServiceUnavailable, "clipboard_unavailable"}
	}
	snap, err := h.adapter.ExternalSystemSnapshot(ctx)
	if err != nil {
		f := backendFailure(err)
		if f.status == http.StatusServiceUnavailable || !h.adapter.ExternalSystemAvailable() {
			f = failure{http.StatusServiceUnavailable, "clipboard_unavailable"}
		}
		return clipboardView{}, f
	}
	view, digest := describeSnapshot(ctx, snap)
	if err := ctx.Err(); err != nil {
		return clipboardView{}, backendFailure(err)
	}
	files := make([]os.FileInfo, 0, len(view.files))
	for _, part := range view.Parts {
		if file, ok := view.files[part.Index]; ok {
			files = append(files, file.info)
		}
	}
	view.Seq = h.events.systemVersion(digest, files)
	return view, failure{}
}

func describeSnapshot(ctx context.Context, snap clip.Snapshot) (clipboardView, [32]byte) {
	view := clipboardView{Source: "system", Parts: []partView{}, files: map[int]systemFile{}, data: map[int][]byte{}}
	digest := sha256.New()
	hashString(digest, snap.CopyID)
	for _, rep := range snap.Parts {
		switch rep.Format {
		case clip.Text, clip.HTML, clip.PNG:
			index := len(view.Parts)
			view.Parts = append(view.Parts, partView{Index: index, Kind: engineapi.PartRepresentation, MIME: rep.Format, Size: int64(len(rep.Data))})
			view.data[index] = rep.Data
			hashString(digest, "representation")
			hashString(digest, rep.Format)
			_, _ = fmt.Fprintf(digest, "%d:", len(rep.Data))
			_, _ = digest.Write(rep.Data)
		}
	}
	for _, file := range snap.Files {
		if ctx.Err() != nil {
			break
		}
		if file.Directory || !filepath.IsAbs(file.Path) {
			continue
		}
		info, err := os.Lstat(file.Path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		index := len(view.Parts)
		view.Parts = append(view.Parts, viewPart(index, engineapi.PartDescriptor{Kind: engineapi.PartFile, Name: file.Name, Size: info.Size()}))
		view.files[index] = systemFile{file.Path, info}
		hashString(digest, "file")
		hashString(digest, file.Path)
		hashString(digest, file.Name)
		_, _ = fmt.Fprintf(digest, "%d:%d:", info.Size(), info.ModTime().UnixNano())
	}
	hashValue := [32]byte(digest.Sum(nil))
	return view, hashValue
}

func hashString(digest hash.Hash, s string) {
	_, _ = fmt.Fprintf(digest, "%d:", len(s))
	_, _ = io.WriteString(digest, s)
}

func (bus *eventState) systemVersion(digest [32]byte, files []os.FileInfo) uint64 {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	// A read can see a change before the observer publishes it. Keep the
	// version of that same snapshot when its notification arrives later.
	if bus.systemSeq != 0 && bus.systemDigest == digest && bus.lastSystemWrite <= bus.systemSeq && sameSystemFiles(bus.systemFiles, files) {
		return bus.systemSeq
	}
	if bus.lastSystemEvent > bus.systemSeq {
		bus.systemSeq = bus.lastSystemEvent
	} else {
		bus.seq++
		bus.systemSeq = bus.seq
	}
	bus.systemDigest = digest
	bus.systemFiles = files
	return bus.systemSeq
}

func sameSystemFiles(previous, current []os.FileInfo) bool {
	if len(previous) != len(current) {
		return false
	}
	for i, info := range previous {
		if !os.SameFile(info, current[i]) {
			return false
		}
	}
	return true
}

func (h *Handler) receivedView(ctx context.Context, ref string) (clipboardView, failure) {
	receipts, err := h.engine.ListReceived(ctx)
	if err != nil {
		return clipboardView{}, backendFailure(err)
	}
	view := clipboardView{Source: "received", Parts: []partView{}}
	for _, receipt := range receipts {
		id := string(receipt.ReceiptID)
		if (ref != "" && id != ref) || !validID(id) {
			continue
		}
		view.Ref = id
		view.Seq = h.events.receiptSeq(id)
		for i, part := range receipt.Content.Parts {
			if part.MIME != directory.MIME && part.MIME != directory.ReferenceMIME {
				view.Parts = append(view.Parts, viewPart(i, part))
			}
		}
		break
	}
	return view, failure{}
}

func (h *Handler) requestClipboard(r *http.Request) (clipboardView, failure) {
	query := r.URL.Query()
	return h.clipboard(r.Context(), query.Get("source"), query.Get("ref"))
}

func (h *Handler) readClipboard(w http.ResponseWriter, r *http.Request) {
	view, failed := h.requestClipboard(r)
	if failed.status != 0 {
		failed.reply(w)
		return
	}
	if view.Source == "system" {
		w.Header().Set("ETag", sequenceTag(view.Seq))
	}
	if len(view.Parts) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	format := negotiate(strings.Join(r.Header.Values("Accept"), ","), view.Parts)
	switch format {
	case "":
		fail(w, http.StatusNotAcceptable, "not_acceptable")
	case "application/json":
		writeJSON(w, http.StatusOK, view)
	default:
		for _, part := range view.Parts {
			if part.Kind == engineapi.PartRepresentation && part.MIME == format {
				h.sendPart(w, r, view, part, false)
				return
			}
		}
	}
}

func (h *Handler) readPart(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 || strconv.Itoa(index) != r.PathValue("index") {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	view, failed := h.requestClipboard(r)
	if failed.status != 0 {
		failed.reply(w)
		return
	}
	if view.Source == "system" {
		etag := sequenceTag(view.Seq)
		if match := strings.Join(r.Header.Values("If-Match"), ","); match != "" && !matchesTag(match, etag, len(view.Parts) != 0) {
			fail(w, http.StatusConflict, "clipboard_changed")
			return
		}
		w.Header().Set("ETag", etag)
	}
	if len(view.Parts) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, part := range view.Parts {
		if part.Index == index {
			h.sendPart(w, r, view, part, true)
			return
		}
	}
	fail(w, http.StatusNotFound, "not_found")
}

func sequenceTag(seq uint64) string {
	return strconv.Quote(strconv.FormatUint(seq, 10))
}

func matchesTag(match, etag string, exists bool) bool {
	for tag := range strings.SplitSeq(match, ",") {
		tag = strings.TrimSpace(tag)
		if tag == etag || (tag == "*" && exists) {
			return true
		}
	}
	return false
}

func (h *Handler) sendPart(w http.ResponseWriter, r *http.Request, view clipboardView, part partView, attachment bool) {
	stream, failed := h.openPart(r.Context(), view, part)
	if failed.status != 0 {
		failed.reply(w)
		return
	}
	defer func() { _ = stream.Close() }()
	w.Header().Set("Content-Type", part.MIME)
	w.Header().Set("Content-Length", strconv.FormatInt(part.Size, 10))
	if attachment {
		disposition := "attachment"
		if part.Name != "" {
			disposition = mime.FormatMediaType(disposition, map[string]string{"filename": part.Name})
		}
		w.Header().Set("Content-Disposition", disposition)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.CopyN(w, stream, part.Size)
}

func (h *Handler) openPart(ctx context.Context, view clipboardView, part partView) (io.ReadCloser, failure) {
	if view.Source == "received" {
		_, stream, err := localcontent.OpenReceived(ctx, h.engine, engineapi.ReceiptID(view.Ref), part.Index)
		if err != nil {
			return nil, backendFailure(err)
		}
		return stream, failure{}
	}
	if part.Kind == engineapi.PartRepresentation {
		return io.NopCloser(bytes.NewReader(view.data[part.Index])), failure{}
	}
	file := view.files[part.Index]
	stream, _, err := (localcontent.PathSource{Path: file.path}).Open(ctx)
	if err != nil {
		return nil, failure{http.StatusConflict, "clipboard_changed"}
	}
	// PathSource verifies that the opened file is the current regular file.
	// Compare it with the snapshot too, to close the gap between stat and open.
	f, ok := stream.(*os.File)
	if ok {
		info, statErr := f.Stat()
		if statErr == nil && os.SameFile(file.info, info) && info.Size() == file.info.Size() && info.ModTime().Equal(file.info.ModTime()) {
			return stream, failure{}
		}
	}
	_ = stream.Close()
	return nil, failure{http.StatusConflict, "clipboard_changed"}
}

func negotiate(raw string, parts []partView) string {
	if raw == "" {
		return "application/json"
	}
	types := []string{"application/json"}
	for _, part := range parts {
		if part.Kind == engineapi.PartRepresentation && (part.MIME == clip.Text || part.MIME == clip.PNG) {
			types = append(types, part.MIME)
		}
	}
	options := acceptOptions(raw)
	picked, best := "", 0.0
	for _, format := range types {
		if quality := acceptQuality(format, options); quality > best {
			best, picked = quality, format
		}
	}
	return picked
}

type acceptOption struct {
	format string
	q      float64
}

func acceptOptions(raw string) []acceptOption {
	var options []acceptOption
	for entry := range strings.SplitSeq(raw, ",") {
		format, params, err := mime.ParseMediaType(entry)
		if err != nil {
			continue
		}
		q := 1.0
		if value, ok := params["q"]; ok {
			q, err = strconv.ParseFloat(value, 64)
			if err != nil || !(q >= 0 && q <= 1) {
				continue
			}
		}
		options = append(options, acceptOption{format, q})
	}
	return options
}

func acceptQuality(format string, options []acceptOption) float64 {
	prefix, _, _ := strings.Cut(format, "/")
	q, best := 0.0, -1
	for _, option := range options {
		rank := -1
		switch option.format {
		case format:
			rank = 2
		case prefix + "/*":
			rank = 1
		case "*/*":
			rank = 0
		}
		if rank > best || (rank >= 0 && rank == best && option.q > q) {
			best, q = rank, option.q
		}
	}
	return q
}
