//go:build unic_e2e

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

const heldLANFileSize = 5<<20 + 3

type heldLANFile struct {
	data    string
	release chan struct{}
	once    sync.Once
	active  atomic.Int64
	reads   atomic.Int64
}

func (*heldLANFile) PersistentRef() string { return "lan-file-fault-fixture" }

func (f *heldLANFile) Open(ctx context.Context) (io.ReadCloser, engineapi.FileMeta, error) {
	return &heldLANReader{Reader: strings.NewReader(f.data), ctx: ctx, file: f}, engineapi.FileMeta{Size: heldLANFileSize, Version: "fixture"}, nil
}

type heldLANReader struct {
	*strings.Reader
	ctx  context.Context
	file *heldLANFile
}

func (*heldLANReader) Close() error { return nil }

func (r *heldLANReader) ReadAt(p []byte, off int64) (int, error) {
	r.file.reads.Add(1)
	r.file.active.Add(1)
	defer r.file.active.Add(-1)
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	case <-r.file.release:
		return r.Reader.ReadAt(p, off)
	}
}

type lanFileFaultFixture struct {
	file atomic.Pointer[heldLANFile]
	mu   sync.Mutex
	drop func()
}

func lanDirectFaultFixtureRoutes(mux *http.ServeMux, n *host.Node) {
	f := &lanFileFaultFixture{}
	mux.HandleFunc("GET /test/sync/lan-file/readers", func(w http.ResponseWriter, _ *http.Request) {
		var stats struct{ Active, Reads int64 }
		if file := f.file.Load(); file != nil {
			stats.Active, stats.Reads = file.active.Load(), file.reads.Load()
		}
		_ = json.NewEncoder(w).Encode(stats)
	})
	mux.HandleFunc("POST /test/sync/lan-file/submit", func(w http.ResponseWriter, r *http.Request) {
		f.submit(w, r, n.Engine())
	})
	mux.HandleFunc("POST /test/sync/lan-file/{fault}", func(w http.ResponseWriter, r *http.Request) {
		if !f.apply(n.Engine(), r.PathValue("fault")) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

func (f *lanFileFaultFixture) submit(w http.ResponseWriter, r *http.Request, e *engine.Engine) {
	var in struct{ Peer, RequestID, Name string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || in.Peer == "" || in.RequestID == "" || in.Name == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	file := &heldLANFile{data: strings.Repeat("Z", heldLANFileSize), release: make(chan struct{})}
	f.file.Store(file)
	h, err := e.ImportContent(r.Context(), engineapi.ContentInput{Files: []engineapi.FileInput{{Name: in.Name, Size: heldLANFileSize, Source: file}}})
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	defer func() { _ = e.ReleaseContent(context.Background(), h.LeaseID) }()
	res, err := e.CommitContent(r.Context(), engineapi.CommitRequest{RequestID: engineapi.RequestID(in.RequestID), LeaseID: h.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(in.Peer)}})
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}

func (f *lanFileFaultFixture) apply(e *engine.Engine, fault string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch fault {
	case "bad-pin":
		return e.LANDirectCandidatesForE2E() == 1 && e.LANDirectCorruptPinForE2E()
	case "release-body":
		if file := f.file.Load(); file != nil {
			file.once.Do(func() { close(file.release) })
			return true
		}
	case "hold-receipt":
		if f.drop == nil {
			f.drop = e.LANDirectHoldFileReceiptForE2E()
			return f.drop != nil
		}
	case "drop-receipt":
		if f.drop != nil {
			f.drop()
			f.drop = nil
			return true
		}
	}
	return false
}
