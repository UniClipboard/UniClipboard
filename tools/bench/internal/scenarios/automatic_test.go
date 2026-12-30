package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type copyPipe struct{ bytes.Buffer }

func (*copyPipe) Close() error { return nil }

type autoHistory struct{ count int }

func (h *autoHistory) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return nil, fmt.Errorf("unexpected mutation %s", req.Method)
	}
	var body string
	switch req.URL.Path {
	case "/v1/history":
		h.count++
		body = fmt.Sprintf(`{"items":[{"id":"%d"}]}`, h.count)
	case "/v1/received":
		body = "[]"
	default:
		return nil, fmt.Errorf("unexpected route %s", req.URL.Path)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAutomaticBatchUsesExternalClipboardAndChecksEveryCopy(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		const writes = "307\n308\n309\n310\n311\n312\n"
		const reads = "-307\n-308\n-309\n-310\n-311\n-312\n"
		replies := reads
		if wrong {
			replies = strings.Replace(replies, "-312", "-311", 1)
		}
		var copies, pastes copyPipe
		pair := &clipboardPair{
			sender:   &clipboardDriver{input: &copies, output: json.NewDecoder(strings.NewReader(writes))},
			receiver: &clipboardDriver{input: &pastes, output: json.NewDecoder(strings.NewReader(replies))},
		}
		// A nil sender client rejects accidental submissions through the test API.
		work, err := batchWork(pair, nil, &http.Client{Transport: &autoHistory{}}, 306)
		if err != nil {
			t.Fatal(err)
		}
		if err := work(t.Context()); (err != nil) != wrong {
			t.Fatalf("wrong=%t: %v", wrong, err)
		}
		if copies.String() != writes || pastes.String() != reads {
			t.Fatal("incomplete final batch")
		}
	}
}
