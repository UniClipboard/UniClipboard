package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// ArkTS retains the picker grant and the original descriptor through the call.
// Only the duplicate enters Go. Neither paths nor binary payloads cross JSON.
func duplicate(fd int) (*os.File, error) {
	if fd <= 2 {
		return nil, errInvalidArgument
	}
	n, err := syscall.Dup(fd)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(n), "picker"), nil
}

type fileSource struct {
	fd   int
	size int64
}

func (f fileSource) Open() (mobile.FileStream, error) {
	file, err := duplicate(f.fd)
	if err != nil {
		return nil, err
	}
	return &stream{file}, nil
}
func (f fileSource) Size() int64   { return f.size }
func (fileSource) Version() string { return "" }

type stream struct{ *os.File }

func (s *stream) ReadChunk(maxBytes int) ([]byte, error) {
	b := make([]byte, maxBytes)
	n, err := s.Read(b)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return b[:n], err
}

func commit(m *mobile.Engine, body string) (string, error) {
	var req struct {
		RequestID string   `json:"request_id"`
		Text      string   `json:"text"`
		Name      string   `json:"name"`
		MIME      string   `json:"mime"`
		FD        int      `json:"fd"`
		Size      int64    `json:"size"`
		Image     bool     `json:"image"`
		LocalOnly bool     `json:"local_only"`
		Devices   []string `json:"device_ids"`
	}
	if json.Unmarshal([]byte(body), &req) != nil || req.RequestID == "" || req.LocalOnly != (len(req.Devices) == 0) {
		return "", errInvalidArgument
	}
	var raw string
	var err error
	switch {
	case req.FD > 2 && req.Image:
		raw, err = m.ImportRepresentationSource(req.MIME, "", mobile.RepresentationImportMaxBytes(), fileSource{req.FD, req.Size})
	case req.FD > 2:
		raw, err = m.ImportFileSource(req.Name, req.MIME, true, fileSource{req.FD, req.Size})
	case req.FD == 0 && req.Text != "":
		raw, err = m.ImportText(req.Text, "", "")
	default:
		return "", errInvalidArgument
	}
	if err != nil {
		return "", err
	}
	var handle api.ContentHandle
	if err := json.Unmarshal([]byte(raw), &handle); err != nil {
		return "", err
	}
	defer func() { _ = m.ReleaseContent(string(handle.LeaseID)) }()
	args := map[string]any{"request_id": req.RequestID, "lease_id": handle.LeaseID, "local_only": req.LocalOnly}
	// Local-only commits must omit selectors. An empty but present list
	// is an explicit selection and Engine rejects it for local storage.
	if !req.LocalOnly {
		args["device_ids"] = req.Devices
	}
	data, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return m.CommitContent(nil, string(data))
}

type saveRequest struct {
	ID   string
	FD   int
	Part string
}

func exportFile(s *session, body string) error {
	var req saveRequest
	src, err := s.openExport(body, &req)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := duplicate(req.FD)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	// Only truncate a regular picker destination after staging succeeds.
	target, err := dst.Stat()
	if err != nil {
		return err
	}
	if target.Mode().IsRegular() && target.Size() > 0 {
		if err := dst.Truncate(0); err != nil {
			return err
		}
	}
	n, err := io.Copy(dst, src)
	if err != nil {
		return err
	}
	if n != info.Size() {
		return io.ErrUnexpectedEOF
	}
	return dst.Sync()
}

// Resolve the exact part under one lease. An unavailable sibling in a group
// must not affect this save. The picker never receives a private path.
func (s *session) openExport(body string, req *saveRequest) (*os.File, error) {
	defer s.calls.Done()
	if json.Unmarshal([]byte(body), req) != nil || req.FD <= 2 || req.ID == "" || s.cacheDir == "" {
		return nil, errInvalidArgument
	}
	raw, err := s.engine.RetainHistoryContent(req.ID)
	if err != nil {
		return nil, err
	}
	var h api.ContentHandle
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return nil, err
	}
	lease := string(h.LeaseID)
	defer func() { _ = s.engine.ReleaseContent(lease) }()
	for _, part := range h.Content.Parts {
		image := req.Part == "" && part.Kind == api.PartRepresentation && strings.HasPrefix(part.MIME, "image/")
		file := req.Part != "" && part.Kind == api.PartFile && string(part.ID) == req.Part
		if image || file {
			return s.stagePart(lease, part)
		}
	}
	return nil, errInvalidArgument
}

// Use the mobile save cache so startup pruning covers interrupted saves.
// The open descriptor survives unlink and profile shutdown on POSIX.
func (s *session) stagePart(lease string, part api.PartDescriptor) (*os.File, error) {
	root := filepath.Join(s.cacheDir, "exports")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "save-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "content")
	n, err := s.engine.ExportPartToFile(lease, string(part.ID), path)
	if err != nil {
		return nil, err
	}
	if n != part.Size {
		return nil, io.ErrUnexpectedEOF
	}
	return os.Open(path)
}

func prepareCopy(m *mobile.Engine, body string) (string, error) {
	var req struct {
		ID        string
		Receipt   string
		ImagePath string `json:"image_path"`
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return "", errInvalidArgument
	}
	var ticket string
	var err error
	if req.Receipt != "" {
		ticket, err = m.BeginApply(`{"receipt_id":` + quoted(req.Receipt) + `,"expected_sequence":0}`)
	} else {
		ticket, err = m.BeginApplyHistory(req.ID, "", "", true)
	}
	if err != nil {
		return "", err
	}
	var t struct {
		Lease   string `json:"lease_id"`
		Token   string `json:"token"`
		Content string `json:"content_id"`
		Derive  bool   `json:"derive_png"`
	}
	if err := json.Unmarshal([]byte(ticket), &t); err != nil {
		return "", err
	}
	var result string
	if t.Derive {
		if req.ImagePath == "" {
			err = errInvalidArgument
		} else {
			err = m.DeriveClipboardPNG(ticket, req.ImagePath)
			result = `{"image":true}`
		}
	} else {
		result, err = readCopy(m, t.Content, t.Lease, req.ImagePath)
	}
	if err != nil {
		_ = finishCopy(m, `{"token":`+quoted(t.Token)+`,"lease_id":`+quoted(t.Lease)+`,"outcome":"failed"}`)
		return "", err
	}
	return `{"ticket":` + ticket + `,"preview":` + result + "}", nil
}

func readCopy(m *mobile.Engine, content, lease, imagePath string) (string, error) {
	raw, err := m.RetainContent(content)
	if err != nil {
		return "", err
	}
	var h api.ContentHandle
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return "", err
	}
	defer func() { _ = m.ReleaseContent(string(h.LeaseID)) }()
	for _, part := range h.Content.Parts {
		if part.Kind != api.PartRepresentation {
			continue
		}
		if part.MIME == engine.MimePNG && imagePath != "" {
			_, err = m.ExportPartToFile(lease, string(part.ID), imagePath)
			return `{"image":true}`, err
		}
		if part.MIME == engine.MimeText {
			return m.ReadLeasedText(lease, string(part.ID), 16<<20)
		}
	}
	return "", errors.New(`{"code":"unsupported"}`)
}

func finishCopy(m *mobile.Engine, body string) error {
	var t struct {
		Lease   string `json:"lease_id"`
		Token   string `json:"token"`
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal([]byte(body), &t) != nil || t.Lease == "" || t.Token == "" {
		return errInvalidArgument
	}
	defer func() { _ = m.ReleaseContent(t.Lease) }()
	return m.ReportApplyResult(`{"token":` + quoted(t.Token) + `,"outcome":` + quoted(t.Outcome) + `,"sequence":0}`)
}
