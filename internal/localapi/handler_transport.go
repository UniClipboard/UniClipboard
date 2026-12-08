package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// NewClientWithHandler speaks the local HTTP API to an in-process handler.
// The handler must honor request cancellation, as it would with a socket.
func NewClientWithHandler(h http.Handler) *Client {
	return &Client{hc: &http.Client{Transport: handlerTransport{h}}}
}

type handlerTransport struct{ handler http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	reader, writer := io.Pipe()
	head := make(chan *http.Response, 1)
	body := &handlerBody{PipeReader: reader, cancel: cancel}
	stop := context.AfterFunc(ctx, func() {
		_ = writer.CloseWithError(ctx.Err())
	})
	w := &handlerResponse{header: make(http.Header), head: head, writer: writer, body: body}
	go func() {
		defer stop()
		defer close(head)
		defer func() {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			_ = writer.Close()
		}()
		defer func() {
			if recover() != nil {
				_ = writer.CloseWithError(errors.New("in-process HTTP handler panicked"))
			}
		}()
		serverReq := req.Clone(ctx)
		serverReq.RequestURI = req.URL.RequestURI()
		if serverReq.Body == nil {
			serverReq.Body = http.NoBody
		}
		t.handler.ServeHTTP(w, serverReq)
		w.Flush()
		for name := range w.trailer {
			w.trailer[name] = w.header.Values(name)
		}
	}()
	select {
	case resp, ok := <-head:
		if ok {
			return resp, nil
		}
		_ = body.Close()
		return nil, errors.New("in-process HTTP handler did not return a response")
	case <-ctx.Done():
		_ = body.Close()
		return nil, ctx.Err()
	}
}

type handlerBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (b *handlerBody) Close() error {
	b.cancel()
	return b.PipeReader.Close()
}

type handlerResponse struct {
	header  http.Header
	trailer http.Header
	head    chan<- *http.Response
	writer  *io.PipeWriter
	body    io.ReadCloser
	sent    bool
}

func (w *handlerResponse) Header() http.Header { return w.header }

func (w *handlerResponse) WriteHeader(status int) {
	if w.sent {
		return
	}
	w.sent = true
	length := int64(-1)
	if value, err := strconv.ParseInt(w.header.Get("Content-Length"), 10, 64); err == nil {
		length = value
	}
	header := w.header.Clone()
	for _, values := range header.Values("Trailer") {
		for name := range strings.SplitSeq(values, ",") {
			if w.trailer == nil {
				w.trailer = make(http.Header)
			}
			name = http.CanonicalHeaderKey(strings.TrimSpace(name))
			w.trailer[name] = nil
			header.Del(name)
		}
	}
	w.head <- &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: w.body, ContentLength: length, Trailer: w.trailer,
	}
}

func (w *handlerResponse) Write(p []byte) (int, error) {
	w.Flush()
	return w.writer.Write(p)
}

func (w *handlerResponse) Flush() { w.WriteHeader(http.StatusOK) }
