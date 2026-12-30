package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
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

func exportFile(m *mobile.Engine, body string) error {
	var req struct {
		ID   string
		FD   int
		Part string
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return errInvalidArgument
	}
	raw, err := m.RetainHistoryContent(req.ID)
	if err != nil {
		return err
	}
	var h api.ContentHandle
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return err
	}
	lease := string(h.LeaseID)
	defer func() { _ = m.ReleaseContent(lease) }()
	for _, p := range h.Content.Parts {
		if req.Part != "" && string(p.ID) != req.Part {
			continue
		}
		if req.Part == "" && p.Kind == api.PartFile {
			continue
		}
		return exportPart(m, lease, p, req.FD)
	}
	return errInvalidArgument
}

func exportPart(m *mobile.Engine, lease string, p api.PartDescriptor, fd int) error {
	src, err := m.OpenPart(lease, string(p.ID))
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := duplicate(fd)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	var n int64
	for {
		chunk, readErr := src.ReadChunk(256 << 10)
		if readErr != nil {
			return readErr
		}
		if len(chunk) == 0 {
			break
		}
		if _, err := dst.Write(chunk); err != nil {
			return err
		}
		n += int64(len(chunk))
	}
	if n != p.Size {
		return io.ErrUnexpectedEOF
	}
	return dst.Sync()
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
